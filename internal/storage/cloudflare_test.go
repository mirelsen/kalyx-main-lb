package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"

	"kalyx/internal/security"
)

func TestCloudflareStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := startCloudflarePostgres(t)
	if err := RunMigrations(ctx, db, filepath.Join("..", "..", "db", "migrations")); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(db)
	if _, err := db.ExecContext(ctx, `INSERT INTO dns_entries (hostname, state) VALUES ('keep.example', 'ACTIVE')`); err != nil {
		t.Fatal(err)
	}

	settings, err := repo.GetCFSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if settings.Enabled || settings.SyncIntervalMinutes != 15 {
		t.Fatalf("default enabled=%v interval=%d", settings.Enabled, settings.SyncIntervalMinutes)
	}
	const token = "cf-store-token-aaaa1111"
	const replacement = "cf-store-token-bbbb2222"
	enc, err := security.EncryptString(token, "local-test-key")
	if err != nil {
		t.Fatal(err)
	}
	id, err := repo.CreateCFAccount(ctx, "main", enc, "1111")
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := db.QueryRowContext(ctx, `SELECT token_enc FROM cf_accounts WHERE id = $1`, id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == token || strings.Contains(stored, token) {
		t.Fatal("token was stored in plaintext")
	}
	plain, err := security.DecryptString(stored, "local-test-key")
	if err != nil || plain != token {
		t.Fatal("stored token did not decrypt")
	}
	listed, err := repo.ListCFAccounts(ctx)
	if err != nil || len(listed) != 1 || listed[0].TokenEnc != "" {
		t.Fatal("public account list exposed the ciphertext")
	}

	synced := time.Now().UTC()
	for _, zone := range []CFZone{
		{AccountID: id, CFZoneID: "zone-1", Name: "keep.example", Status: "active", PlanName: "Free Website", PlanLegacyID: "free", NameServers: []string{"ada.ns.cloudflare.com"}, LastSyncedAt: &synced},
		{AccountID: id, CFZoneID: "zone-2", Name: "gone.example", Status: "active", LastSyncedAt: &synced},
	} {
		if err := repo.UpsertCFZone(ctx, zone); err != nil {
			t.Fatal(err)
		}
	}
	next, err := security.EncryptString(replacement, "local-test-key")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateCFAccountToken(ctx, id, next, "2222"); err != nil {
		t.Fatal(err)
	}
	zones, err := repo.ListCFZones(ctx, id)
	if err != nil || len(zones) != 2 {
		t.Fatal("replacing the token changed the imported zones")
	}
	var keptNameserver bool
	for _, zone := range zones {
		if zone.CFZoneID == "zone-1" && len(zone.NameServers) == 1 && zone.NameServers[0] == "ada.ns.cloudflare.com" {
			keptNameserver = true
		}
	}
	if !keptNameserver {
		t.Fatal("replacing the token changed the imported nameservers")
	}
	if err := repo.MarkCFZonesMissing(ctx, id, []string{"zone-1"}); err != nil {
		t.Fatal(err)
	}
	zones, err = repo.ListCFZones(ctx, id)
	if err != nil || len(zones) != 2 {
		t.Fatal("missing remote mark deleted a zone")
	}
	var gone string
	for _, zone := range zones {
		if zone.CFZoneID == "zone-2" {
			gone = zone.Status
		}
	}
	if gone != "missing_remote" {
		t.Fatal("missing zone was not marked")
	}
	var zoneID int64
	for _, zone := range zones {
		if zone.CFZoneID == "zone-1" {
			zoneID = zone.ID
		}
	}
	off := false
	if err := repo.UpsertCFRecord(ctx, CFRecord{
		ZoneID: zoneID, CFRecordID: "rec-1", Type: "A", Name: "keep.example",
		Content: "1.2.3.4", TTL: 1, Proxied: &off, Status: "present",
	}); err != nil {
		t.Fatal(err)
	}
	records, err := repo.ListCFRecords(ctx, zoneID)
	if err != nil || len(records) != 1 || records[0].Proxied == nil || *records[0].Proxied {
		t.Fatal("imported proxy state was not stored exactly")
	}
	if err := repo.MarkCFRecordsMissing(ctx, zoneID, nil); err != nil {
		t.Fatal(err)
	}
	records, err = repo.ListCFRecords(ctx, zoneID)
	if err != nil || len(records) != 1 || records[0].Status != "missing_remote" {
		t.Fatal("a missing dns record was deleted instead of kept")
	}
	if err := repo.InsertCFWarning(ctx, CFWarning{
		ZoneID: zoneID, CFRecordID: "rec-1", Name: "keep.example", Kind: "deleted",
		Before: []byte(`{"name":"keep.example"}`), After: []byte(`{}`), Links: []byte(`[{"kind":"dns_pool","label":"DNS Pool"}]`),
	}); err != nil {
		t.Fatal(err)
	}
	warnings, err := repo.ListCFWarnings(ctx, zoneID)
	if err != nil || len(warnings) != 1 {
		t.Fatal("warning was not stored")
	}
	if err := repo.DismissCFWarning(ctx, warnings[0].ID); err != nil {
		t.Fatal(err)
	}
	warnings, err = repo.ListCFWarnings(ctx, zoneID)
	if err != nil || len(warnings) != 0 {
		t.Fatal("dismissed warning stayed open")
	}
	got, err := repo.GetCFRecord(ctx, records[0].ID)
	if err != nil || got.CFRecordID != "rec-1" {
		t.Fatal("stored record could not be loaded")
	}
	if err := repo.DeleteCFWarningsForRecord(ctx, zoneID, "rec-1"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteCFRecord(ctx, records[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetCFRecord(ctx, records[0].ID); !errors.Is(err, ErrCFRecordNotFound) {
		t.Fatal("deleted record was still stored")
	}
	if err := repo.DeleteCFAccount(ctx, id); err != nil {
		t.Fatal(err)
	}
	zones, err = repo.ListCFZones(ctx, 0)
	if err != nil || len(zones) != 0 {
		t.Fatal("local zones remained after the local account delete")
	}
	var dnsCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM dns_entries`).Scan(&dnsCount); err != nil {
		t.Fatal(err)
	}
	if dnsCount != 1 {
		t.Fatal("cloudflare account delete changed DNS pool")
	}
	var recordCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cf_records`).Scan(&recordCount); err != nil {
		t.Fatal(err)
	}
	if recordCount != 0 {
		t.Fatal("local account delete left dns record rows behind")
	}
}

func startCloudflarePostgres(t *testing.T) *sql.DB {
	t.Helper()
	var last error
	for port := uint32(55480); port < 55490; port++ {
		dir := t.TempDir()
		database := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().
			Username("kalyx").Password("kalyx").Database("kalyxtest").Port(port).
			RuntimePath(filepath.Join(dir, "runtime")).DataPath(filepath.Join(dir, "data")))
		if err := database.Start(); err != nil {
			last = err
			continue
		}
		db, err := OpenPostgres(context.Background(), fmt.Sprintf("postgres://kalyx:kalyx@127.0.0.1:%d/kalyxtest?sslmode=disable", port))
		if err != nil {
			_ = database.Stop()
			last = err
			continue
		}
		t.Cleanup(func() {
			_ = db.Close()
			_ = database.Stop()
		})
		return db
	}
	t.Fatal(last)
	return nil
}
