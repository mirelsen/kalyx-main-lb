package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"kalyx/internal/config"
	"kalyx/internal/security"
	"kalyx/internal/storage"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
)

func TestAdminTelegramDestinations(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	const port uint32 = 55444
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
	if err := db.QueryRowContext(ctx, `INSERT INTO users (username, password_hash, role, status, telegram_user_id) VALUES ('admin-phones', 'hash', 'ADMIN', 'ACTIVE', 111) RETURNING id`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO panel_admin_telegram (user_id, telegram_user_id) VALUES ($1, 111)`, adminID); err != nil {
		t.Fatal(err)
	}
	resellerID := insertPanelUser(t, db, "reseller-phones", "RESELLER")
	if err := repo.SetManagedUserPassword(ctx, adminID, "local-admin-phone-password", "local-test-key"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetManagedUserPassword(ctx, resellerID, "local-admin-phone-password", "local-test-key"); err != nil {
		t.Fatal(err)
	}
	rdb := startIntegrationRedis(t)
	cipher, err := security.EncryptString("123456:local", "local-test-key")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := security.EncryptString("webhook-secret", "local-test-key")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveTelegramBot(ctx, storage.TelegramBotRecord{TokenCiphertext: cipher, WebhookSecretCiphertext: secret, BotUsername: "localbot"}); err != nil {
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
	var generation, version int64
	if err := db.QueryRowContext(ctx, `SELECT telegram_generation, session_version FROM users WHERE id = $1`, adminID).Scan(&generation, &version); err != nil {
		t.Fatal(err)
	}
	sessionID, _, err := s.issuePanelSession(ctx, admin, version)
	if err != nil {
		t.Fatal(err)
	}

	addReq := httptest.NewRequest(http.MethodPost, "/api/admin/security/telegram/destinations", strings.NewReader(`{"telegram_id":"222","label":"second"}`))
	addReq = addReq.WithContext(context.WithValue(addReq.Context(), requestUserKey, admin))
	addResp := httptest.NewRecorder()
	s.handleAdminTelegramDestinationAdd(addResp, addReq)
	if addResp.Code != http.StatusOK {
		t.Fatalf("add destination status=%d", addResp.Code)
	}
	if panelStatus(s, sessionID) != http.StatusOK {
		t.Fatal("adding a telegram id closed the admin session")
	}
	var generationAfter, versionAfter int64
	if err := db.QueryRowContext(ctx, `SELECT telegram_generation, session_version FROM users WHERE id = $1`, adminID).Scan(&generationAfter, &versionAfter); err != nil {
		t.Fatal(err)
	}
	if generationAfter != generation || versionAfter != version {
		t.Fatal("adding a telegram id changed the admin session generation")
	}
	if len(sender.codesTo(222)) != 0 || len(sender.textsTo(222)) != 1 {
		t.Fatal("the second phone did not receive only the authorization message")
	}

	sender.fail = true
	failReq := httptest.NewRequest(http.MethodPost, "/api/admin/security/telegram/destinations", strings.NewReader(`{"telegram_id":"333","label":"bad"}`))
	failReq = failReq.WithContext(context.WithValue(failReq.Context(), requestUserKey, admin))
	failResp := httptest.NewRecorder()
	s.handleAdminTelegramDestinationAdd(failResp, failReq)
	sender.fail = false
	if failResp.Code != http.StatusServiceUnavailable {
		t.Fatalf("unreachable telegram status=%d", failResp.Code)
	}
	allowed, err := repo.AdminTelegramAllowed(ctx, adminID, 333)
	if err != nil || allowed {
		t.Fatal("failed delivery kept the telegram id")
	}

	insertRecoveryCode(t, repo, adminID, "PHONE-2345-6789")
	if _, err := repo.SaveTelegramPolicy(ctx, true, storage.TelegramPolicyOff, storage.TelegramPolicyOff); err != nil {
		t.Fatal(err)
	}
	current, _, err := s.issuePanelSession(ctx, admin, version)
	if err != nil {
		t.Fatal(err)
	}
	removeReq := httptest.NewRequest(http.MethodPost, "/api/admin/security/telegram/destinations/remove", strings.NewReader(`{"telegram_id":"222"}`))
	removeReq = removeReq.WithContext(context.WithValue(removeReq.Context(), requestUserKey, admin))
	removeResp := httptest.NewRecorder()
	s.handleAdminTelegramDestinationRemove(removeResp, removeReq)
	if removeResp.Code != http.StatusOK || panelStatus(s, current) != http.StatusOK {
		t.Fatalf("remove status=%d", removeResp.Code)
	}
	lastReq := httptest.NewRequest(http.MethodPost, "/api/admin/security/telegram/destinations/remove", strings.NewReader(`{"telegram_id":"111"}`))
	lastReq = lastReq.WithContext(context.WithValue(lastReq.Context(), requestUserKey, admin))
	lastResp := httptest.NewRecorder()
	s.handleAdminTelegramDestinationRemove(lastResp, lastReq)
	if lastResp.Code != http.StatusConflict {
		t.Fatalf("last destination status=%d", lastResp.Code)
	}
	restoreReq := httptest.NewRequest(http.MethodPost, "/api/admin/security/telegram/destinations", strings.NewReader(`{"telegram_id":"222","label":"second"}`))
	restoreReq = restoreReq.WithContext(context.WithValue(restoreReq.Context(), requestUserKey, admin))
	restoreResp := httptest.NewRecorder()
	s.handleAdminTelegramDestinationAdd(restoreResp, restoreReq)
	if restoreResp.Code != http.StatusOK {
		t.Fatalf("restore destination status=%d", restoreResp.Code)
	}

	resellerForbidden := httptest.NewRequest(http.MethodPost, "/api/admin/security/telegram/destinations", strings.NewReader(`{"telegram_id":"444"}`))
	resellerForbidden = resellerForbidden.WithContext(context.WithValue(resellerForbidden.Context(), requestUserKey, RequestUser{ID: resellerID, Role: RoleReseller}))
	resellerResp := httptest.NewRecorder()
	s.handleAdminTelegramDestinationAdd(resellerResp, resellerForbidden)
	if resellerResp.Code != http.StatusForbidden {
		t.Fatalf("reseller add status=%d", resellerResp.Code)
	}

	beforeCodes := len(sender.codes())
	missingID := loginWithTelegram(t, s, "admin-phones", "local-admin-phone-password", "")
	if missingID.code != http.StatusUnauthorized || len(sender.codes()) != beforeCodes {
		t.Fatalf("missing id status=%d", missingID.code)
	}
	unknown := loginWithTelegram(t, s, "admin-phones", "local-admin-phone-password", "999")
	if unknown.code != http.StatusUnauthorized || len(sender.codes()) != beforeCodes {
		t.Fatalf("unknown id status=%d", unknown.code)
	}
	first := loginWithTelegram(t, s, "admin-phones", "local-admin-phone-password", "111")
	second := loginWithTelegram(t, s, "admin-phones", "local-admin-phone-password", "222")
	if first.code != http.StatusOK || second.code != http.StatusOK || first.kind != "otp_required" || second.kind != "otp_required" {
		t.Fatalf("directed login statuses=%d,%d", first.code, second.code)
	}
	if len(sender.codesTo(111)) != 1 || len(sender.codesTo(222)) != 1 || sender.codesTo(111)[0] == sender.codesTo(222)[0] {
		t.Fatal("login codes were not delivered separately")
	}
	resellerLogin := loginWithTelegram(t, s, "reseller-phones", "local-admin-phone-password", "111")
	if resellerLogin.code != http.StatusOK || resellerLogin.kind != "session" || resellerLogin.cookie == "" {
		t.Fatalf("reseller login status=%d kind=%s", resellerLogin.code, resellerLogin.kind)
	}
	if len(sender.codes()) != beforeCodes+2 {
		t.Fatal("reseller login sent an admin telegram code")
	}

	var wg sync.WaitGroup
	results := make([]loginCapture, 2)
	ids := []string{"111", "222"}
	wg.Add(2)
	for i := range ids {
		go func(index int) {
			defer wg.Done()
			results[index] = loginWithTelegram(t, s, "admin-phones", "local-admin-phone-password", ids[index])
		}(i)
	}
	wg.Wait()
	if results[0].code != http.StatusOK || results[1].code != http.StatusOK || len(sender.codesTo(111)) < 2 || len(sender.codesTo(222)) < 2 {
		t.Fatal("simultaneous admin logins did not reach their own phones")
	}

	hook := httptest.NewRequest(http.MethodPost, "/api/telegram/webhook", strings.NewReader(`{"update_id":41,"message":{"text":"/start","chat":{"id":555,"type":"private"}}}`))
	hook.Header.Set("X-Telegram-Bot-Api-Secret-Token", "webhook-secret")
	hookResp := httptest.NewRecorder()
	s.handleTelegramWebhook(hookResp, hook)
	if hookResp.Code != http.StatusOK || len(sender.textsTo(555)) != 1 {
		t.Fatal("start did not return the telegram id")
	}

	if err := repo.ClearAdminTelegramAccess(ctx, resellerID); err == nil {
		t.Fatal("reseller telegram recovery was accepted")
	}
	if err := RecoverAdminTelegram(ctx, repo, "reseller-phones"); err == nil {
		t.Fatal("shell recovery accepted a reseller username")
	}
	kept, err := repo.CountAdminTelegramDestinations(ctx, adminID)
	if err != nil || kept != 2 {
		t.Fatal("rejected recovery changed the admin phones")
	}
	insertRecoveryCode(t, repo, resellerID, "RESELL-2345-6789")
	if err := s.savePending(ctx, "reseller-pending", map[string]string{
		"user_id": fmt.Sprintf("%d", resellerID), "username": "reseller-phones", "role": "RESELLER", "purpose": telegramRequirementOTP,
	}); err != nil {
		t.Fatal(err)
	}
	recoveryResp := postPanelJSON(s.handlePanelRecovery, "/api/auth/recovery", `{"pending_token":"reseller-pending","code":"RESELL-2345-6789"}`)
	if recoveryResp.Code != http.StatusForbidden || unusedCodes(t, repo, resellerID) != 1 {
		t.Fatalf("reseller recovery status=%d", recoveryResp.Code)
	}
	var generationBeforeRecover, versionBeforeRecover int64
	if err := db.QueryRowContext(ctx, `SELECT telegram_generation, session_version FROM users WHERE id = $1`, adminID).Scan(&generationBeforeRecover, &versionBeforeRecover); err != nil {
		t.Fatal(err)
	}
	if err := RecoverAdminTelegram(ctx, repo, "admin-phones"); err != nil {
		t.Fatal(err)
	}
	cleared, err := repo.CountAdminTelegramDestinations(ctx, adminID)
	policyAfter, policyErr := repo.GetTelegramPolicy(ctx)
	if err != nil || policyErr != nil || cleared != 0 || !policyAfter.GlobalEnabled || policyAfter.ResellerPolicy != storage.TelegramPolicyOff {
		t.Fatal("admin recovery changed the policy or left a phone")
	}
	var generationRecovered, versionRecovered int64
	if err := db.QueryRowContext(ctx, `SELECT telegram_generation, session_version FROM users WHERE id = $1`, adminID).Scan(&generationRecovered, &versionRecovered); err != nil {
		t.Fatal(err)
	}
	if generationRecovered != generationBeforeRecover || versionRecovered != versionBeforeRecover || panelStatus(s, current) != http.StatusOK {
		t.Fatal("admin recovery closed an existing session")
	}
	codesBeforePassword := len(sender.codes())
	passwordLogin := loginWithTelegram(t, s, "admin-phones", "local-admin-phone-password", "")
	if passwordLogin.code != http.StatusOK || passwordLogin.kind != "session" || passwordLogin.cookie == "" || len(sender.codes()) != codesBeforePassword {
		t.Fatalf("admin password recovery status=%d kind=%s", passwordLogin.code, passwordLogin.kind)
	}
}

type loginCapture struct {
	cookie     string
	statusCode int
	code       int
	kind       string
}

func loginWithTelegram(t *testing.T, s *Server, username, password, telegramID string) loginCapture {
	t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":%q,"telegram_id":%q}`, username, password, telegramID)
	rr := postPanelJSON(s.handlePanelLogin, "/api/auth/login", body)
	kind, cookie := loginPayload(rr)
	return loginCapture{cookie: cookie, statusCode: rr.Code, code: rr.Code, kind: kind}
}

func loginPayload(rr *httptest.ResponseRecorder) (string, string) {
	var payload struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &payload)
	cookie := ""
	if found := findCookie(rr.Result(), panelSessionCookie); found != nil {
		cookie = found.Value
	}
	return payload.Status, cookie
}

type chatCapture struct {
	mu    sync.Mutex
	fail  bool
	items []chatMessage
}

type chatMessage struct {
	chat int64
	text string
}

func (c *chatCapture) SendMessage(_ context.Context, _ string, chatID int64, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail {
		return fmt.Errorf("telegram unavailable")
	}
	c.items = append(c.items, chatMessage{chat: chatID, text: text})
	return nil
}

func (c *chatCapture) SetWebhook(context.Context, string, string, string) error { return nil }

func (c *chatCapture) codes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, item := range c.items {
		if len(item.text) > 12 && item.text[:12] == "Kalyx code: " {
			out = append(out, item.text[12:])
		}
	}
	return out
}

func (c *chatCapture) codesTo(chat int64) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, item := range c.items {
		if item.chat == chat && len(item.text) > 12 && item.text[:12] == "Kalyx code: " {
			out = append(out, item.text[12:])
		}
	}
	return out
}

func (c *chatCapture) textsTo(chat int64) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, item := range c.items {
		if item.chat == chat {
			out = append(out, item.text)
		}
	}
	return out
}
