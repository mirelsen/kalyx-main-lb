package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"kalyx/internal/config"
	"kalyx/internal/security"
	"kalyx/internal/storage"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

func TestResellerTelegramID(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	const port uint32 = 55445
	database := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().
		Username("kalyx").Password("kalyx").Database("kalyxtest").Port(port).
		RuntimePath(filepath.Join(dir, "runtime")).DataPath(filepath.Join(dir, "data")))
	if err := database.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Stop() })
	db, err := storage.OpenPostgres(ctx, fmt.Sprintf("postgres://kalyx:kalyx@127.0.0.1:%d/kalyxtest?sslmode=disable", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := storage.RunMigrations(ctx, db, filepath.Join("..", "..", "db", "migrations")); err != nil {
		t.Fatal(err)
	}
	repo := storage.NewRepository(db)
	var adminID int64
	if err := db.QueryRowContext(ctx, `INSERT INTO users (username, password_hash, role, status, telegram_user_id) VALUES ('admin-one-phone', 'hash', 'ADMIN', 'ACTIVE', 111) RETURNING id`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO panel_admin_telegram (user_id, telegram_user_id) VALUES ($1, 111)`, adminID); err != nil {
		t.Fatal(err)
	}
	resellerID := insertPanelUser(t, db, "reseller-one-phone", "RESELLER")
	otherID := insertPanelUser(t, db, "reseller-other-phone", "RESELLER")
	subID := insertPanelUser(t, db, "sub-one-phone", "SUBRESELLER")
	for _, id := range []int64{resellerID, otherID, subID} {
		if err := repo.SetManagedUserPassword(ctx, id, "local-reseller-phone-password", "local-test-key"); err != nil {
			t.Fatal(err)
		}
	}
	rdb := startIntegrationRedis(t)
	cipher, err := security.EncryptString("123456:local", "local-test-key")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveTelegramBot(ctx, storage.TelegramBotRecord{TokenCiphertext: cipher, BotUsername: "localbot"}); err != nil {
		t.Fatal(err)
	}
	sender := &chatCapture{}
	previous := sendTelegram
	sendTelegram = sender
	t.Cleanup(func() { sendTelegram = previous })
	s := &Server{
		cfg:           config.Config{EncKey: "local-test-key", UIPort: "8443"},
		repo:          repo,
		panelSessions: newRedisPanelSessions(rdb),
		gatewayRedis:  rdb,
		geoIPCache:    map[string]geoIPLookupInfo{},
	}
	admin := RequestUser{ID: adminID, Role: RoleAdmin}
	open := loginWithTelegram(t, s, "reseller-one-phone", "local-reseller-phone-password", "777")
	if open.code != http.StatusOK || open.kind != "session" || len(sender.codes()) != 0 {
		t.Fatalf("disabled reseller status=%d kind=%s", open.code, open.kind)
	}
	var generation, version int64
	if err := db.QueryRowContext(ctx, `SELECT telegram_generation, session_version FROM users WHERE id = $1`, resellerID).Scan(&generation, &version); err != nil {
		t.Fatal(err)
	}
	sessionID, _, err := s.issuePanelSession(ctx, RequestUser{ID: resellerID, Role: RoleReseller}, version)
	if err != nil {
		t.Fatal(err)
	}
	enableEarly := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/enabled", fmt.Sprintf(`{"user_id":%d,"enabled":true}`, resellerID))
	if enableEarly.Code != http.StatusConflict {
		t.Fatalf("enable without id status=%d", enableEarly.Code)
	}
	sender.fail = true
	failed := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/id", fmt.Sprintf(`{"user_id":%d,"telegram_id":"777"}`, resellerID))
	sender.fail = false
	if failed.Code != http.StatusServiceUnavailable {
		t.Fatalf("unreachable phone status=%d", failed.Code)
	}
	kept, _, err := repo.TelegramChatID(ctx, resellerID)
	if err != nil || kept != 0 {
		t.Fatal("failed delivery stored a telegram id")
	}
	saved := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/id", fmt.Sprintf(`{"user_id":%d,"telegram_id":"777"}`, resellerID))
	if saved.Code != http.StatusOK || len(sender.textsTo(777)) != 1 || len(sender.codesTo(777)) != 0 {
		t.Fatalf("save id status=%d", saved.Code)
	}
	var generationAfter, versionAfter int64
	if err := db.QueryRowContext(ctx, `SELECT telegram_generation, session_version FROM users WHERE id = $1`, resellerID).Scan(&generationAfter, &versionAfter); err != nil {
		t.Fatal(err)
	}
	if generationAfter != generation || versionAfter != version || panelStatus(s, sessionID) != http.StatusOK {
		t.Fatal("saving the telegram id closed the reseller session")
	}
	var adminGeneration, adminVersion int64
	if err := db.QueryRowContext(ctx, `SELECT telegram_generation, session_version FROM users WHERE id = $1`, adminID).Scan(&adminGeneration, &adminVersion); err != nil {
		t.Fatal(err)
	}
	taken := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/id", fmt.Sprintf(`{"user_id":%d,"telegram_id":"111"}`, otherID))
	if taken.Code != http.StatusOK || len(sender.textsTo(111)) != 1 {
		t.Fatalf("admin phone on reseller status=%d", taken.Code)
	}
	var adminColumn int64
	var allowlist int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(telegram_user_id, 0) FROM users WHERE id = $1`, adminID).Scan(&adminColumn); err != nil || adminColumn != 0 {
		t.Fatal("admin phone stayed on the admin user row")
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM panel_admin_telegram WHERE user_id = $1 AND telegram_user_id = 111`, adminID).Scan(&allowlist); err != nil || allowlist != 1 {
		t.Fatal("admin phone left the admin allowlist")
	}
	allowed, err := repo.AdminTelegramAllowed(ctx, adminID, 111)
	if err != nil || !allowed {
		t.Fatal("admin can no longer use the shared phone")
	}
	var adminGenerationAfter, adminVersionAfter int64
	if err := db.QueryRowContext(ctx, `SELECT telegram_generation, session_version FROM users WHERE id = $1`, adminID).Scan(&adminGenerationAfter, &adminVersionAfter); err != nil {
		t.Fatal(err)
	}
	if adminGenerationAfter != adminGeneration || adminVersionAfter != adminVersion {
		t.Fatal("sharing the admin phone closed the admin account")
	}
	second := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/id", fmt.Sprintf(`{"user_id":%d,"telegram_id":"111"}`, subID))
	if second.Code != http.StatusConflict {
		t.Fatalf("second reseller with admin phone status=%d", second.Code)
	}
	if err := repo.AddAdminTelegramDestination(ctx, adminID, 777, ""); err != nil {
		t.Fatal("admin could not keep the reseller phone")
	}
	shared := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/id", fmt.Sprintf(`{"user_id":%d,"telegram_id":"777"}`, otherID))
	if shared.Code != http.StatusConflict {
		t.Fatalf("shared phone status=%d", shared.Code)
	}
	otherSaved := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/id", fmt.Sprintf(`{"user_id":%d,"telegram_id":"888"}`, otherID))
	subSaved := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/id", fmt.Sprintf(`{"user_id":%d,"telegram_id":"999"}`, subID))
	enabled := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/enabled", fmt.Sprintf(`{"user_id":%d,"enabled":true}`, resellerID))
	otherEnabled := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/enabled", fmt.Sprintf(`{"user_id":%d,"enabled":true}`, otherID))
	subEnabled := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/enabled", fmt.Sprintf(`{"user_id":%d,"enabled":true}`, subID))
	if otherSaved.Code != http.StatusOK || subSaved.Code != http.StatusOK || enabled.Code != http.StatusOK || otherEnabled.Code != http.StatusOK || subEnabled.Code != http.StatusOK {
		t.Fatal("account telegram setup failed")
	}
	if panelStatus(s, sessionID) != http.StatusOK {
		t.Fatal("enabling 2FA closed the reseller session")
	}
	before := len(sender.codes())
	missing := loginWithTelegram(t, s, "reseller-one-phone", "local-reseller-phone-password", "")
	wrong := loginWithTelegram(t, s, "reseller-one-phone", "local-reseller-phone-password", "888")
	if missing.code != http.StatusUnauthorized || wrong.code != http.StatusUnauthorized || len(sender.codes()) != before {
		t.Fatalf("foreign id statuses=%d,%d", missing.code, wrong.code)
	}
	own := loginWithTelegram(t, s, "reseller-one-phone", "local-reseller-phone-password", "777")
	sub := loginWithTelegram(t, s, "sub-one-phone", "local-reseller-phone-password", "999")
	if own.code != http.StatusOK || own.kind != "otp_required" || sub.code != http.StatusOK || sub.kind != "otp_required" {
		t.Fatalf("own id statuses=%d,%d", own.code, sub.code)
	}
	if len(sender.codesTo(777)) != 1 || len(sender.codesTo(999)) != 1 || len(sender.codesTo(888)) != 0 {
		t.Fatal("login code was not sent only to the account phone")
	}
	resellerCall := resellerTelegramRequest(t, s, RequestUser{ID: resellerID, Role: RoleReseller}, http.MethodPost, "/api/admin/security/telegram/accounts/id", fmt.Sprintf(`{"user_id":%d,"telegram_id":"123"}`, otherID))
	if resellerCall.Code != http.StatusForbidden {
		t.Fatalf("reseller set id status=%d", resellerCall.Code)
	}
	disabled := resellerTelegramRequest(t, s, admin, http.MethodPost, "/api/admin/security/telegram/accounts/enabled", fmt.Sprintf(`{"user_id":%d,"enabled":false}`, resellerID))
	if disabled.Code != http.StatusOK || panelStatus(s, sessionID) != http.StatusOK {
		t.Fatalf("disable status=%d", disabled.Code)
	}
	codesBefore := len(sender.codes())
	passwordAgain := loginWithTelegram(t, s, "reseller-one-phone", "local-reseller-phone-password", "")
	if passwordAgain.code != http.StatusOK || passwordAgain.kind != "session" || len(sender.codes()) != codesBefore {
		t.Fatalf("disabled login status=%d kind=%s", passwordAgain.code, passwordAgain.kind)
	}
	var still int64
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(telegram_user_id, 0) FROM users WHERE id = $1`, resellerID).Scan(&still); err != nil || still != 777 {
		t.Fatal("disabling 2FA removed the telegram id")
	}
	policy, err := repo.GetTelegramPolicy(ctx)
	if err != nil || policy.GlobalEnabled || policy.ResellerPolicy != storage.TelegramPolicyOff || policy.SubresellerPolicy != storage.TelegramPolicyOff {
		t.Fatal("reseller setup changed the telegram policy")
	}
}

func resellerTelegramRequest(t *testing.T, s *Server, user RequestUser, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), requestUserKey, user))
	rr := httptest.NewRecorder()
	switch path {
	case "/api/admin/security/telegram/accounts/id":
		s.handleAdminResellerTelegramID(rr, req)
	default:
		s.handleAdminResellerTelegramEnabled(rr, req)
	}
	return rr
}
