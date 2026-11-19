package api

import (
	"strings"
	"testing"
	"time"
)

const xtreamPreviewDump = `
CREATE TABLE ` + "`member_groups`" + ` (
  ` + "`group_id`" + ` int(11) NOT NULL,
  ` + "`group_name`" + ` mediumtext NOT NULL,
  ` + "`group_color`" + ` varchar(7) NOT NULL,
  ` + "`is_banned`" + ` tinyint(4) NOT NULL,
  ` + "`is_admin`" + ` tinyint(4) NOT NULL,
  ` + "`is_reseller`" + ` tinyint(4) NOT NULL
) ENGINE=InnoDB;
INSERT INTO ` + "`member_groups`" + ` VALUES (1,'Channel Admin','#FF0000',0,1,0),(4,'Resellers','#FF9933',0,0,1),(5,'master reseller','',0,0,1);

CREATE TABLE ` + "`reg_users`" + ` (
  ` + "`id`" + ` int(11) NOT NULL,
  ` + "`username`" + ` varchar(50) NOT NULL,
  ` + "`password`" + ` varchar(255) NOT NULL,
  ` + "`email`" + ` varchar(255) NOT NULL,
  ` + "`ip`" + ` varchar(255) DEFAULT NULL,
  ` + "`date_registered`" + ` int(11) NOT NULL,
  ` + "`verify_key`" + ` mediumtext DEFAULT NULL,
  ` + "`last_login`" + ` int(11) DEFAULT NULL,
  ` + "`member_group_id`" + ` int(11) NOT NULL,
  ` + "`verified`" + ` int(11) NOT NULL,
  ` + "`credits`" + ` float NOT NULL,
  ` + "`notes`" + ` mediumtext DEFAULT NULL,
  ` + "`status`" + ` tinyint(2) NOT NULL,
  ` + "`default_lang`" + ` mediumtext NOT NULL,
  ` + "`reseller_dns`" + ` text NOT NULL,
  ` + "`owner_id`" + ` int(11) NOT NULL
) ENGINE=InnoDB;
INSERT INTO ` + "`reg_users`" + ` VALUES (1,'admin','$6$rounds=20000$xtreamcodes$hash','a@b.c','1.1.1.1',0,NULL,1,1,1,0,'',1,'','',0),(10,'boss','$6$rounds=20000$xtreamcodes$hash','a@b.c','1.1.1.1',0,NULL,1,5,1,100,'',1,'','',1),(11,'sub1','$6$rounds=20000$xtreamcodes$hash','a@b.c','1.1.1.1',0,NULL,1,4,1,12.5,'',1,'','dns',10);

CREATE TABLE ` + "`users`" + ` (
  ` + "`id`" + ` int(11) NOT NULL,
  ` + "`member_id`" + ` int(11) DEFAULT NULL,
  ` + "`username`" + ` varchar(255) NOT NULL,
  ` + "`password`" + ` varchar(255) NOT NULL,
  ` + "`exp_date`" + ` int(11) DEFAULT NULL,
  ` + "`admin_enabled`" + ` int(11) NOT NULL,
  ` + "`enabled`" + ` int(11) NOT NULL,
  ` + "`admin_notes`" + ` mediumtext NOT NULL,
  ` + "`reseller_notes`" + ` mediumtext NOT NULL,
  ` + "`bouquet`" + ` mediumtext NOT NULL,
  ` + "`max_connections`" + ` int(11) NOT NULL,
  ` + "`is_restreamer`" + ` tinyint(4) NOT NULL,
  ` + "`allowed_ips`" + ` mediumtext NOT NULL,
  ` + "`allowed_ua`" + ` mediumtext NOT NULL,
  ` + "`is_trial`" + ` tinyint(4) NOT NULL
) ENGINE=InnoDB;
INSERT INTO ` + "`users`" + ` VALUES (1,10,'line1','secret',1893456000,1,1,'','','[\"1\"]',2,0,'','',0),(2,11,'expired','pw',1000,1,1,'','','[]',1,0,'','',0),(3,10,'off','pw',1893456000,0,1,'','','[]',1,0,'','',0),(4,10,'trial','pw',1893456000,1,1,'','','[]',1,0,'','',1);
`

func TestPreviewXtreamDumpRolesAndLines(t *testing.T) {
	preview, err := previewXtreamDump(strings.NewReader(xtreamPreviewDump), "sample.sql")
	if err != nil {
		t.Fatal(err)
	}
	if preview.Format != "xtream-ui" {
		t.Fatalf("format=%q", preview.Format)
	}
	if preview.AdminsSkipped != 1 {
		t.Fatalf("admins=%d", preview.AdminsSkipped)
	}
	if preview.Resellers != 1 || preview.Subresellers != 1 {
		t.Fatalf("resellers=%d subs=%d", preview.Resellers, preview.Subresellers)
	}
	if preview.LinesTotal != 4 || preview.LinesExpired != 1 || preview.LinesDisabled != 1 {
		t.Fatalf("lines total=%d expired=%d disabled=%d", preview.LinesTotal, preview.LinesExpired, preview.LinesDisabled)
	}
	if len(preview.Accounts) != 2 {
		t.Fatalf("accounts=%d", len(preview.Accounts))
	}
	byUser := map[string]importDBPanelPreview{}
	for _, row := range preview.Accounts {
		byUser[row.Username] = row
	}
	if byUser["boss"].Role != "RESELLER" || byUser["boss"].Credits != 100 || byUser["boss"].LineCount != 3 {
		t.Fatalf("boss=%+v", byUser["boss"])
	}
	if byUser["sub1"].Role != "SUBRESELLER" || byUser["sub1"].OwnerUsername != "boss" || byUser["sub1"].OwnerSourceID != 10 || byUser["sub1"].LineCount != 1 {
		t.Fatalf("sub1=%+v", byUser["sub1"])
	}
	lineByUser := map[string]importDBLinePreview{}
	for _, row := range preview.LineSample {
		lineByUser[row.Username] = row
	}
	if lineByUser["line1"].OwnerUsername != "boss" || lineByUser["line1"].Password != "secret" || lineByUser["line1"].MaxConn != 2 {
		t.Fatalf("line1=%+v", lineByUser["line1"])
	}
	if lineByUser["expired"].Status != "EXPIRED" {
		t.Fatalf("expired=%+v", lineByUser["expired"])
	}
	if lineByUser["off"].Status != "SUSPENDED" {
		t.Fatalf("off=%+v", lineByUser["off"])
	}
	if lineByUser["trial"].Status != "DEMO" || !lineByUser["trial"].Trial {
		t.Fatalf("trial=%+v", lineByUser["trial"])
	}
}

func TestParseXtreamBouquetIDsAndAdult(t *testing.T) {
	got := parseXtreamBouquetIDs(`["1","75"]`)
	if len(got) != 2 || got[0] != 1 || got[1] != 75 {
		t.Fatalf("quoted json=%v", got)
	}
	got = parseXtreamBouquetIDs("[1,75]")
	if len(got) != 2 || got[0] != 1 || got[1] != 75 {
		t.Fatalf("plain json=%v", got)
	}
	adult := xtreamAdultBouquetIDs(&mysqlDumpTable{
		Columns: []string{"id", "bouquet_name"},
		Rows: [][]string{
			{"1", "ROMANIA"},
			{"75", "⭐XXX +18⭐"},
		},
	})
	if !adult[75] || adult[1] {
		t.Fatalf("adult map=%v", adult)
	}
	if !xtreamLineHasAdult(`["1","75"]`, adult) {
		t.Fatal("line with xxx bouquet should be adult")
	}
	if xtreamLineHasAdult(`[1]`, adult) {
		t.Fatal("line without xxx bouquet should not be adult")
	}
}

func TestXtreamPanelHashUsable(t *testing.T) {
	if !xtreamPanelHashUsable("$6$rounds=20000$xtreamcodes$hash") {
		t.Fatal("sha512 crypt should be usable")
	}
	if !xtreamPanelHashUsable("$2y$10$abcdefghijklmnopqrstuu123456789012345678901") {
		t.Fatal("bcrypt $2y$ should be usable")
	}
	if xtreamPanelHashUsable("plaintext") {
		t.Fatal("plaintext should not be usable")
	}
}

func TestXtreamPanelRole(t *testing.T) {
	adminIDs := map[int64]bool{1: true}
	groupIsAdmin := map[int64]bool{1: true}
	if xtreamPanelRole(10, 0, adminIDs, groupIsAdmin, 0) != "RESELLER" {
		t.Fatal("no owner should be reseller under admin")
	}
	if xtreamPanelRole(10, 1, adminIDs, groupIsAdmin, 1) != "RESELLER" {
		t.Fatal("child of xtream admin should be reseller")
	}
	if xtreamPanelRole(11, 10, adminIDs, groupIsAdmin, 5) != "SUBRESELLER" {
		t.Fatal("child of reseller should be subreseller")
	}
}

func TestXtreamLineStatus(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	if got := xtreamLineStatus(false, true, false, &future, now); got != "SUSPENDED" {
		t.Fatalf("disabled=%s", got)
	}
	if got := xtreamLineStatus(true, true, false, &past, now); got != "EXPIRED" {
		t.Fatalf("expired=%s", got)
	}
	if got := xtreamLineStatus(true, true, true, &future, now); got != "DEMO" {
		t.Fatalf("trial=%s", got)
	}
	if got := xtreamLineStatus(true, true, false, &future, now); got != "ACTIVE" {
		t.Fatalf("active=%s", got)
	}
}
