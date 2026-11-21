package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kalyx/internal/config"
	"kalyx/internal/storage"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
	goredis "github.com/redis/go-redis/v9"
)

const integrationAdminPassword = "local-panel-password"

func TestTelegramPostgresRedisFlow(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	const port uint32 = 55441
	database := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().
		Username("kalyx").
		Password("kalyx").
		Database("kalyxtest").
		Port(port).
		RuntimePath(filepath.Join(dir, "runtime")).
		DataPath(filepath.Join(dir, "data")))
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
	if err := db.QueryRowContext(ctx, `INSERT INTO users (username, password_hash, role, status) VALUES ('paneladmin', 'hash', 'ADMIN', 'ACTIVE') RETURNING id`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}

	rdb := startIntegrationRedis(t)
	s := &Server{
		cfg:           config.Config{EncKey: "local-test-key", UIPort: "8443"},
		repo:          repo,
		panelSessions: newRedisPanelSessions(rdb),
		gatewayRedis:  rdb,
	}
	user := RequestUser{ID: adminID, Role: RoleAdmin}
	sessionID, _, err := s.issuePanelSession(ctx, user, 1)
	if err != nil {
		t.Fatal(err)
	}
	if status := callWithSession(s.authMiddleware(okHandler()), &http.Cookie{Name: panelSessionCookie, Value: sessionID}); status != http.StatusOK {
		t.Fatalf("session before policy change status=%d", status)
	}

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/security/telegram/policy", strings.NewReader(`{"global_enabled":true,"reseller_policy":"OFF","subreseller_policy":"OFF"}`))
	req = req.WithContext(context.WithValue(req.Context(), requestUserKey, user))
	s.handleAdminTelegramPolicy(rr, req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("enable before enrollment status=%d body=%s", rr.Code, rr.Body.String())
	}
	if _, err := repo.BindTelegram(ctx, adminID, 1001); err != nil {
		t.Fatal(err)
	}
	insertRecoveryCode(t, repo, adminID, "ABCD-EFGH-IJKL")
	sessionID, _, err = s.issuePanelSession(ctx, user, 1)
	if err != nil {
		t.Fatal(err)
	}
	if status := callWithSession(s.authMiddleware(okHandler()), &http.Cookie{Name: panelSessionCookie, Value: sessionID}); status != http.StatusOK {
		t.Fatalf("session after enrollment status=%d", status)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	inflight := make(chan int, 1)
	go func() {
		handler := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(entered)
			<-release
			w.WriteHeader(http.StatusOK)
		}))
		inflight <- callWithSession(handler, &http.Cookie{Name: panelSessionCookie, Value: sessionID})
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("authenticated request did not enter the handler")
	}
	rr = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/admin/security/telegram/policy", strings.NewReader(`{"global_enabled":true,"reseller_policy":"OPTIONAL","subreseller_policy":"REQUIRED"}`))
	req = req.WithContext(context.WithValue(req.Context(), requestUserKey, user))
	s.handleAdminTelegramPolicy(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("enable after enrollment status=%d body=%s", rr.Code, rr.Body.String())
	}
	close(release)
	if status := <-inflight; status != http.StatusOK {
		t.Fatalf("request already running status=%d", status)
	}
	if status := callWithSession(s.authMiddleware(okHandler()), &http.Cookie{Name: panelSessionCookie, Value: sessionID}); status != http.StatusUnauthorized {
		t.Fatalf("old session after required policy status=%d", status)
	}
	if keyExists(t, rdb, panelSessionKeyPrefix+sessionID) {
		t.Fatal("old session remained usable")
	}

	t.Run("staged session is unusable until commit", func(t *testing.T) {
		var stagedID string
		err := repo.ConsumeRecoveryCode(ctx, adminID, storage.RecoveryCodeHash(s.cfg.EncKey, "ABCD-EFGH-IJKL"), func() error {
			var stageErr error
			stagedID, _, stageErr = s.stagePanelSession(ctx, user, 1)
			if stageErr != nil {
				return stageErr
			}
			if keyExists(t, rdb, panelSessionKeyPrefix+stagedID) {
				t.Fatal("staged recovery wrote a live session")
			}
			if !keyExists(t, rdb, panelRecoveryStagedPrefix+stagedID) {
				t.Fatal("staged recovery session is missing")
			}
			if status := callWithSession(s.authMiddleware(okHandler()), &http.Cookie{Name: panelSessionCookie, Value: stagedID}); status != http.StatusUnauthorized {
				t.Fatalf("staged session status=%d", status)
			}
			return nil
		}, func() error { return nil }, func() error {
			return s.activateStagedPanelSession(ctx, user, stagedID)
		}, func() error {
			return s.discardStagedPanelSession(ctx, stagedID)
		})
		if err != nil {
			t.Fatal(err)
		}
		if unusedCodes(t, repo, adminID) != 0 {
			t.Fatal("successful recovery left the code unused")
		}
		if keyExists(t, rdb, panelRecoveryStagedPrefix+stagedID) {
			t.Fatal("staged key survived activation")
		}
		if status := callWithSession(s.authMiddleware(okHandler()), &http.Cookie{Name: panelSessionCookie, Value: stagedID}); status != http.StatusOK {
			t.Fatalf("activated session status=%d", status)
		}
		deletePattern(t, rdb, panelSessionKeyPrefix+"*")
	})

	t.Run("redis failure before commit keeps the code", func(t *testing.T) {
		insertRecoveryCode(t, repo, adminID, "RED1-2345-6789")
		err := repo.ConsumeRecoveryCode(ctx, adminID, storage.RecoveryCodeHash(s.cfg.EncKey, "RED1-2345-6789"), func() error {
			return errors.New("redis unavailable")
		}, func() error { return nil }, func() error { return nil }, func() error { return nil })
		if err == nil {
			t.Fatal("redis failure consumed a recovery code")
		}
		if unusedCodes(t, repo, adminID) != 1 {
			t.Fatal("code was consumed before redis accepted the staged session")
		}
		dead := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1", DialTimeout: 200 * time.Millisecond, MaxRetries: 0})
		original := s.gatewayRedis
		s.gatewayRedis = dead
		err = repo.ConsumeRecoveryCode(ctx, adminID, storage.RecoveryCodeHash(s.cfg.EncKey, "RED1-2345-6789"), func() error {
			_, _, stageErr := s.stagePanelSession(ctx, user, 1)
			return stageErr
		}, func() error { return nil }, func() error { return nil }, func() error { return nil })
		s.gatewayRedis = original
		if err == nil || unusedCodes(t, repo, adminID) != 1 {
			t.Fatalf("dead redis consumed the code: %v", err)
		}
	})

	t.Run("policy change before commit keeps the code", func(t *testing.T) {
		insertRecoveryCode(t, repo, adminID, "POL1-2345-6789")
		fields := pendingFieldsFor(t, repo, adminID, 1)
		var stagedID string
		err := repo.ConsumeRecoveryCode(ctx, adminID, storage.RecoveryCodeHash(s.cfg.EncKey, "POL1-2345-6789"), func() error {
			var stageErr error
			stagedID, _, stageErr = s.stagePanelSession(ctx, user, 1)
			return stageErr
		}, func() error {
			if _, err := db.ExecContext(ctx, `UPDATE panel_telegram_policy SET policy_epoch_global = policy_epoch_global + 1 WHERE id = 1`); err != nil {
				return err
			}
			return s.pendingStillCurrent(ctx, fields)
		}, func() error {
			t.Fatal("activation ran after a failed confirmation")
			return nil
		}, func() error {
			return s.discardStagedPanelSession(ctx, stagedID)
		})
		if err == nil || unusedCodes(t, repo, adminID) != 1 {
			t.Fatalf("policy change before commit consumed the code: %v", err)
		}
		if stagedID != "" && (keyExists(t, rdb, panelRecoveryStagedPrefix+stagedID) || keyExists(t, rdb, panelSessionKeyPrefix+stagedID)) {
			t.Fatal("failed confirmation left a session")
		}
	})

	t.Run("postgres commit failure leaves no session", func(t *testing.T) {
		insertRecoveryCode(t, repo, adminID, "COM1-2345-6789")
		forceRecoveryCommitFailure(t, db)
		var stagedID string
		activated := false
		err := repo.ConsumeRecoveryCode(ctx, adminID, storage.RecoveryCodeHash(s.cfg.EncKey, "COM1-2345-6789"), func() error {
			var stageErr error
			stagedID, _, stageErr = s.stagePanelSession(ctx, user, 1)
			return stageErr
		}, func() error { return nil }, func() error {
			activated = true
			return nil
		}, func() error {
			return s.discardStagedPanelSession(ctx, stagedID)
		})
		dropRecoveryCommitFailure(t, db)
		if err == nil || activated {
			t.Fatalf("commit failure activated a session: %v", err)
		}
		if unusedCodes(t, repo, adminID) != 1 {
			t.Fatal("failed commit consumed the recovery code")
		}
		if keyExists(t, rdb, panelRecoveryStagedPrefix+stagedID) || keyExists(t, rdb, panelSessionKeyPrefix+stagedID) {
			t.Fatal("failed commit left a session")
		}
		if status := callWithSession(s.authMiddleware(okHandler()), &http.Cookie{Name: panelSessionCookie, Value: stagedID}); status != http.StatusUnauthorized {
			t.Fatalf("commit failure session status=%d", status)
		}
	})

	t.Run("discard failure after commit failure is still not a session", func(t *testing.T) {
		insertRecoveryCode(t, repo, adminID, "DIS1-2345-6789")
		forceRecoveryCommitFailure(t, db)
		var stagedID string
		err := repo.ConsumeRecoveryCode(ctx, adminID, storage.RecoveryCodeHash(s.cfg.EncKey, "DIS1-2345-6789"), func() error {
			var stageErr error
			stagedID, _, stageErr = s.stagePanelSession(ctx, user, 1)
			return stageErr
		}, func() error { return nil }, func() error { return nil }, func() error {
			return errors.New("redis delete failed")
		})
		dropRecoveryCommitFailure(t, db)
		if err == nil || !strings.Contains(err.Error(), "redis delete failed") {
			t.Fatalf("discard error=%v", err)
		}
		if unusedCodes(t, repo, adminID) != 1 {
			t.Fatal("discard failure consumed the code")
		}
		if !keyExists(t, rdb, panelRecoveryStagedPrefix+stagedID) || keyExists(t, rdb, panelSessionKeyPrefix+stagedID) {
			t.Fatal("discard failure published a session")
		}
		if status := callWithSession(s.authMiddleware(okHandler()), &http.Cookie{Name: panelSessionCookie, Value: stagedID}); status != http.StatusUnauthorized {
			t.Fatalf("inactive staged session status=%d", status)
		}
		if err := s.discardStagedPanelSession(ctx, stagedID); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("activation failure keeps the code consumed", func(t *testing.T) {
		insertRecoveryCode(t, repo, adminID, "ACT1-2345-6789")
		originalSessions := s.panelSessions
		s.panelSessions = failSaveStore{panelSessionStore: originalSessions}
		defer func() { s.panelSessions = originalSessions }()
		var stagedID string
		err := repo.ConsumeRecoveryCode(ctx, adminID, storage.RecoveryCodeHash(s.cfg.EncKey, "ACT1-2345-6789"), func() error {
			var stageErr error
			stagedID, _, stageErr = s.stagePanelSession(ctx, user, 1)
			return stageErr
		}, func() error { return nil }, func() error {
			return s.activateStagedPanelSession(ctx, user, stagedID)
		}, func() error {
			return s.discardStagedPanelSession(ctx, stagedID)
		})
		if err == nil || unusedCodes(t, repo, adminID) != 0 {
			t.Fatalf("activation failure restored the code: %v unused=%d", err, unusedCodes(t, repo, adminID))
		}
		if keyExists(t, rdb, panelSessionKeyPrefix+stagedID) || keyExists(t, rdb, panelRecoveryStagedPrefix+stagedID) {
			t.Fatal("activation failure left a usable session")
		}
	})

	t.Run("policy change during publication grants no session", func(t *testing.T) {
		insertRecoveryCode(t, repo, adminID, "POL2-2345-6789")
		fields := pendingFieldsFor(t, repo, adminID, 1)
		var stagedID string
		err := repo.ConsumeRecoveryCode(ctx, adminID, storage.RecoveryCodeHash(s.cfg.EncKey, "POL2-2345-6789"), func() error {
			var stageErr error
			stagedID, _, stageErr = s.stagePanelSession(ctx, user, 1)
			return stageErr
		}, func() error { return nil }, func() error {
			if _, err := db.ExecContext(ctx, `UPDATE panel_telegram_policy SET policy_epoch_global = policy_epoch_global + 1 WHERE id = 1`); err != nil {
				return err
			}
			policy, err := repo.GetTelegramPolicy(ctx)
			if err != nil {
				return err
			}
			fields["epoch_global"] = strconv.FormatInt(policy.EpochGlobal, 10)
			return s.publishRecoverySession(ctx, user, fields, stagedID)
		}, func() error {
			return s.discardStagedPanelSession(ctx, stagedID)
		})
		if !errors.Is(err, errTelegramPolicyChanged) {
			t.Fatalf("publish err=%v", err)
		}
		if unusedCodes(t, repo, adminID) != 0 {
			t.Fatal("policy change after commit reactivated the code")
		}
		if keyExists(t, rdb, panelSessionKeyPrefix+stagedID) || keyExists(t, rdb, panelRecoveryStagedPrefix+stagedID) {
			t.Fatal("old policy session remained")
		}
	})

	t.Run("concurrent recovery issues one session", func(t *testing.T) {
		insertRecoveryCode(t, repo, adminID, "CON1-2345-6789")
		deletePattern(t, rdb, panelSessionKeyPrefix+"*")
		var wins atomic.Int32
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				var stagedID string
				errs[index] = repo.ConsumeRecoveryCode(ctx, adminID, storage.RecoveryCodeHash(s.cfg.EncKey, "CON1-2345-6789"), func() error {
					var stageErr error
					stagedID, _, stageErr = s.stagePanelSession(ctx, user, 1)
					return stageErr
				}, func() error { return nil }, func() error {
					if err := s.activateStagedPanelSession(ctx, user, stagedID); err != nil {
						return err
					}
					wins.Add(1)
					return nil
				}, func() error {
					return s.discardStagedPanelSession(ctx, stagedID)
				})
			}(i)
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
			} else if !errors.Is(err, storage.ErrRecoveryCodeInvalid) {
				t.Fatalf("concurrent consume err=%v", err)
			}
		}
		if ok != 1 || wins.Load() != 1 || len(sessionIDs(t, rdb)) != 1 || unusedCodes(t, repo, adminID) != 0 {
			t.Fatalf("winners=%d activations=%d sessions=%d", ok, wins.Load(), len(sessionIDs(t, rdb)))
		}
		deletePattern(t, rdb, panelSessionKeyPrefix+"*")
	})

	t.Run("pending otp cannot bypass a new policy", func(t *testing.T) {
		fields := pendingFieldsFor(t, repo, adminID, 1)
		fields["epoch_global"] = "0"
		fields["otp_hash"] = "abc"
		fields["otp_exp"] = strconv.FormatInt(time.Now().Add(time.Minute).Unix(), 10)
		fields["otp_used"] = "0"
		if err := s.savePending(ctx, "pending-policy", fields); err != nil {
			t.Fatal(err)
		}
		before := len(sessionIDs(t, rdb))
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/auth/otp", strings.NewReader(`{"pending_token":"pending-policy","code":"000000"}`))
		req.Host = "example.com"
		req.Header.Set("Origin", "https://example.com")
		s.handlePanelOTP(rr, req)
		if rr.Code != http.StatusUnauthorized || len(sessionIDs(t, rdb)) != before {
			t.Fatalf("pending otp status=%d sessions=%d", rr.Code, len(sessionIDs(t, rdb)))
		}
		if !keyExists(t, rdb, telegramPendingPrefix+"pending-policy") {
			t.Fatal("policy mismatch consumed the pending otp")
		}
	})

	t.Run("session issued during a policy change is not usable", func(t *testing.T) {
		originalSessions := s.panelSessions
		s.panelSessions = &epochBumpStore{panelSessionStore: originalSessions, bump: func() {
			if _, err := db.ExecContext(ctx, `UPDATE panel_telegram_policy SET policy_epoch_global = policy_epoch_global + 1 WHERE id = 1`); err != nil {
				t.Errorf("bump epoch: %v", err)
			}
		}}
		defer func() { s.panelSessions = originalSessions }()
		before := len(sessionIDs(t, rdb))
		_, _, err := s.issuePanelSession(ctx, user, 1)
		if !errors.Is(err, errTelegramPolicyChanged) {
			t.Fatalf("issue err=%v", err)
		}
		if len(sessionIDs(t, rdb)) != before {
			t.Fatal("session issued with the old policy remained")
		}
	})

	secrets := []string{integrationAdminPassword}
	if err := repo.SetManagedUserPassword(ctx, adminID, integrationAdminPassword, s.cfg.EncKey); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KALYX_SHELL_CONFIRM", "")
	code, err := IssueTelegramShell(ctx, "telegram-rebind", repo, rdb, "paneladmin")
	if err != nil || code == "" {
		t.Fatal(err)
	}
	secrets = append(secrets, code)
	if _, _, err := s.takeShellToken(ctx, telegramShellRebind, code, adminID+1); err == nil || !keyExists(t, rdb, telegramShellRebind) {
		t.Fatal("shell token was accepted for another user")
	}
	if err := s.consumeShellToken(ctx, telegramShellRebind, code, adminID); err != nil {
		t.Fatal(err)
	}
	if err := s.consumeShellToken(ctx, telegramShellRebind, code, adminID); err == nil {
		t.Fatal("shell token was reused")
	}
	if len(sessionIDs(t, rdb)) != 0 {
		t.Fatal("shell token created a session")
	}

	expired, err := IssueTelegramShell(ctx, "telegram-rebind", repo, rdb, "paneladmin")
	if err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, expired)
	if err := rdb.HSet(ctx, telegramShellRebind, "exp", time.Now().Add(-time.Second).Unix()).Err(); err != nil {
		t.Fatal(err)
	}
	if err := s.consumeShellToken(ctx, telegramShellRebind, expired, adminID); err == nil || keyExists(t, rdb, telegramShellRebind) {
		t.Fatal("expired shell token remained usable")
	}

	concurrent, err := IssueTelegramShell(ctx, "telegram-rebind", repo, rdb, "paneladmin")
	if err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, concurrent)
	var shellOK atomic.Int32
	var shellWG sync.WaitGroup
	for i := 0; i < 2; i++ {
		shellWG.Add(1)
		go func() {
			defer shellWG.Done()
			if s.consumeShellToken(ctx, telegramShellRebind, concurrent, adminID) == nil {
				shellOK.Add(1)
			}
		}()
	}
	shellWG.Wait()
	if shellOK.Load() != 1 || len(sessionIDs(t, rdb)) != 0 {
		t.Fatalf("concurrent shell winners=%d", shellOK.Load())
	}

	changed, err := IssueTelegramShell(ctx, "telegram-rebind", repo, rdb, "paneladmin")
	if err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, changed)
	if err := repo.SetManagedUserPassword(ctx, adminID, integrationAdminPassword+"-next", s.cfg.EncKey); err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, integrationAdminPassword+"-next")
	if err := s.consumeShellToken(ctx, telegramShellRebind, changed, adminID); err == nil || len(sessionIDs(t, rdb)) != 0 {
		t.Fatal("password change left the shell procedure usable")
	}

	current, err := IssueTelegramShell(ctx, "telegram-rebind", repo, rdb, "paneladmin")
	if err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, current)
	suspended := "SUSPENDED"
	if err := repo.UpdateManagedUser(ctx, adminID, storage.UpdateUserInput{Status: &suspended}); err != nil {
		t.Fatal(err)
	}
	if _, err := IssueTelegramShell(ctx, "telegram-rebind", repo, rdb, "paneladmin"); err == nil {
		t.Fatal("suspended admin received a shell token")
	}
	if err := s.consumeShellToken(ctx, telegramShellRebind, current, adminID); err == nil || len(sessionIDs(t, rdb)) != 0 {
		t.Fatal("suspension left the shell procedure usable")
	}
	active := "ACTIVE"
	if err := repo.UpdateManagedUser(ctx, adminID, storage.UpdateUserInput{Status: &active}); err != nil {
		t.Fatal(err)
	}

	rebind, err := IssueTelegramShell(ctx, "telegram-rebind", repo, rdb, "paneladmin")
	if err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, rebind)
	principal, err := repo.GetPanelPrincipal(ctx, adminID)
	if err != nil {
		t.Fatal(err)
	}
	fields := pendingFieldsFor(t, repo, adminID, principal.SessionVersion)
	if err := s.savePending(ctx, "pending-rebind", fields); err != nil {
		t.Fatal(err)
	}
	wrong := postPanelJSON(s.handlePanelTelegramRebind, "/api/auth/telegram/rebind", `{"pending_token":"pending-rebind","password":"wrong-password","shell_token":"`+rebind+`"}`)
	if wrong.Code != http.StatusUnauthorized || !keyExists(t, rdb, telegramShellRebind) || len(wrong.Result().Cookies()) != 0 {
		t.Fatalf("wrong password status=%d", wrong.Code)
	}
	okResp := postPanelJSON(s.handlePanelTelegramRebind, "/api/auth/telegram/rebind", `{"pending_token":"pending-rebind","password":"`+integrationAdminPassword+"-next"+`","shell_token":"`+rebind+`"}`)
	if okResp.Code != http.StatusOK || !strings.Contains(okResp.Body.String(), `"rebind_required"`) {
		t.Fatalf("rebind status=%d body=%s", okResp.Code, okResp.Body.String())
	}
	for _, cookie := range okResp.Result().Cookies() {
		if cookie.Name == panelSessionCookie && cookie.Value != "" {
			t.Fatal("shell rebind set a session cookie")
		}
	}
	if len(sessionIDs(t, rdb)) != 0 {
		t.Fatal("shell rebind created a session")
	}
	policy, err := repo.GetTelegramPolicy(ctx)
	if err != nil || !policy.GlobalEnabled {
		t.Fatal("shell rebind disabled the telegram policy")
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM panel_recovery_codes WHERE user_id = $1 AND used_at IS NULL`, adminID); err != nil {
		t.Fatal(err)
	}
	withoutCodes, err := IssueTelegramShell(ctx, "telegram-rebind", repo, rdb, "paneladmin")
	if err != nil {
		t.Fatal(err)
	}
	secrets = append(secrets, withoutCodes)
	fields = pendingFieldsFor(t, repo, adminID, principal.SessionVersion)
	if err := s.savePending(ctx, "pending-no-codes", fields); err != nil {
		t.Fatal(err)
	}
	noCodes := postPanelJSON(s.handlePanelTelegramRebind, "/api/auth/telegram/rebind", `{"pending_token":"pending-no-codes","password":"`+integrationAdminPassword+"-next"+`","shell_token":"`+withoutCodes+`"}`)
	if noCodes.Code != http.StatusOK || len(sessionIDs(t, rdb)) != 0 {
		t.Fatalf("rebind without recovery codes status=%d", noCodes.Code)
	}
	assertAuditOmitsSecrets(t, db, secrets)
}

func startIntegrationRedis(t *testing.T) *goredis.Client {
	t.Helper()
	exe := filepath.Join(os.TempDir(), "kalyx-redis-test", "redis-server.exe")
	if _, err := os.Stat(exe); err != nil {
		t.Fatal("redis-server is required for the telegram integration test")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	dir := t.TempDir()
	logFile, err := os.Create(filepath.Join(dir, "redis.log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "--bind", "127.0.0.1", "--port", strconv.Itoa(port), "--dir", dir, "--appendonly", "no", "--save", "", "--protected-mode", "yes")
	hideConsole(cmd)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(stopped)
	}()
	client := goredis.NewClient(&goredis.Options{Addr: fmt.Sprintf("127.0.0.1:%d", port)})
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if client.Ping(context.Background()).Err() == nil {
			t.Cleanup(func() {
				_ = client.FlushDB(context.Background()).Err()
				_ = client.Close()
				_ = cmd.Process.Kill()
				<-stopped
				_ = logFile.Close()
			})
			t.Logf("telegram integration redis=real 127.0.0.1:%d", port)
			return client
		}
		select {
		case <-stopped:
			body, _ := os.ReadFile(filepath.Join(dir, "redis.log"))
			t.Fatalf("redis exited: %s", body)
		default:
			time.Sleep(50 * time.Millisecond)
		}
	}
	body, _ := os.ReadFile(filepath.Join(dir, "redis.log"))
	t.Fatalf("redis did not answer: %s", body)
	return nil
}

func insertRecoveryCode(t *testing.T, repo *storage.Repository, userID int64, code string) {
	t.Helper()
	if err := repo.InsertRecoveryCodes(context.Background(), userID, []string{storage.RecoveryCodeHash("local-test-key", code)}); err != nil {
		t.Fatal(err)
	}
}

func unusedCodes(t *testing.T, repo *storage.Repository, userID int64) int {
	t.Helper()
	count, err := repo.CountUnusedRecoveryCodes(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return count
}

func pendingFieldsFor(t *testing.T, repo *storage.Repository, userID int64, version int64) map[string]string {
	t.Helper()
	policy, err := repo.GetTelegramPolicy(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"user_id": strconv.FormatInt(userID, 10), "username": "paneladmin", "role": "ADMIN", "owner": "0",
		"session_version": strconv.FormatInt(version, 10), "purpose": telegramRequirementOTP,
		"epoch_global": strconv.FormatInt(policy.EpochGlobal, 10), "epoch_role": "0",
		"attempts": "3", "resends": "3",
	}
}

func keyExists(t *testing.T, rdb *goredis.Client, key string) bool {
	t.Helper()
	count, err := rdb.Exists(context.Background(), key).Result()
	if err != nil {
		t.Fatal(err)
	}
	return count == 1
}

func sessionIDs(t *testing.T, rdb *goredis.Client) []string {
	t.Helper()
	keys, err := rdb.Keys(context.Background(), panelSessionKeyPrefix+"*").Result()
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func deletePattern(t *testing.T, rdb *goredis.Client, pattern string) {
	t.Helper()
	keys, err := rdb.Keys(context.Background(), pattern).Result()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) == 0 {
		return
	}
	if err := rdb.Del(context.Background(), keys...).Err(); err != nil {
		t.Fatal(err)
	}
}

func postPanelJSON(handler http.HandlerFunc, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Host = "example.com"
	req.Header.Set("Origin", "https://example.com")
	rr := httptest.NewRecorder()
	handler(rr, req)
	return rr
}

func forceRecoveryCommitFailure(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`
CREATE OR REPLACE FUNCTION kalyx_test_fail_commit() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'forced commit failure';
END;
$$`); err != nil {
		t.Fatal(err)
	}
	_, _ = db.Exec(`DROP TRIGGER IF EXISTS kalyx_test_fail_recovery ON panel_recovery_codes`)
	if _, err := db.Exec(`
CREATE CONSTRAINT TRIGGER kalyx_test_fail_recovery
AFTER UPDATE ON panel_recovery_codes
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW
EXECUTE FUNCTION kalyx_test_fail_commit()`); err != nil {
		t.Fatal(err)
	}
}

func dropRecoveryCommitFailure(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`DROP TRIGGER IF EXISTS kalyx_test_fail_recovery ON panel_recovery_codes`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP FUNCTION IF EXISTS kalyx_test_fail_commit()`); err != nil {
		t.Fatal(err)
	}
}

func assertAuditOmitsSecrets(t *testing.T, db *sql.DB, secrets []string) {
	t.Helper()
	rows, err := db.Query(`SELECT COALESCE(action, ''), COALESCE(metadata::text, ''), COALESCE(user_agent, ''), COALESCE(target_id, '') FROM audit_logs`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var blob strings.Builder
	for rows.Next() {
		var action, meta, ua, target string
		if err := rows.Scan(&action, &meta, &ua, &target); err != nil {
			t.Fatal(err)
		}
		blob.WriteString(strings.ToLower(action + " " + meta + " " + ua + " " + target))
		blob.WriteByte('\n')
	}
	text := blob.String()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(text, strings.ToLower(secret)) {
			t.Fatal("audit log contains a shell or recovery secret")
		}
	}
}

type failSaveStore struct {
	panelSessionStore
}

func (f failSaveStore) Save(context.Context, string, panelSession, time.Duration) error {
	return errors.New("redis save failed")
}

type epochBumpStore struct {
	panelSessionStore
	bump func()
	once sync.Once
}

func (e *epochBumpStore) Save(ctx context.Context, id string, sess panelSession, ttl time.Duration) error {
	if err := e.panelSessionStore.Save(ctx, id, sess, ttl); err != nil {
		return err
	}
	e.once.Do(e.bump)
	return nil
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
}
