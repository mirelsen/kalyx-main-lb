package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"kalyx/internal/storage"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

func TestTelegramRequirementMatrix(t *testing.T) {
	cases := []struct {
		global bool
		role   string
		policy string
		bound  bool
		want   string
	}{
		{false, "ADMIN", "", true, telegramRequirementNone},
		{true, "ADMIN", "", false, telegramRequirementEnroll},
		{true, "ADMIN", "", true, telegramRequirementOTP},
		{true, "RESELLER", "OFF", true, telegramRequirementNone},
		{true, "RESELLER", "OPTIONAL", false, telegramRequirementNone},
		{true, "RESELLER", "OPTIONAL", true, telegramRequirementOTP},
		{true, "RESELLER", "REQUIRED", false, telegramRequirementEnroll},
		{true, "SUBRESELLER", "REQUIRED", true, telegramRequirementOTP},
		{true, "CLIENT", "REQUIRED", true, telegramRequirementNone},
	}
	for _, tc := range cases {
		if got := telegramRequirement(tc.global, tc.role, tc.policy, tc.bound); got != tc.want {
			t.Fatalf("global=%v role=%s policy=%s bound=%v got %s want %s", tc.global, tc.role, tc.policy, tc.bound, got, tc.want)
		}
	}
}

func TestConcurrentOTPIssuesOneSession(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	s := &Server{panelSessions: newMemoryPanelSessions(), gatewayRedis: rdb}
	const code = "123456"
	sum := sha256.Sum256([]byte(code))
	pending := "pending-concurrent"
	if err := s.savePending(context.Background(), pending, map[string]string{
		"user_id": "7", "username": "reseller", "role": "RESELLER", "owner": "7",
		"session_version": "1", "purpose": telegramRequirementOTP, "epoch_global": "0", "epoch_role": "0",
		"attempts": "3", "resends": "3", "otp_used": "0",
		"otp_hash": hex.EncodeToString(sum[:]), "otp_exp": strconv.FormatInt(time.Now().Add(time.Minute).Unix(), 10),
	}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/auth/otp", strings.NewReader(`{"pending_token":"pending-concurrent","code":"123456"}`))
			req.Host = "example.com"
			req.Header.Set("Origin", "https://example.com")
			rr := httptest.NewRecorder()
			s.handlePanelOTP(rr, req)
			codes[index] = rr.Code
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, code := range codes {
		if code == http.StatusOK {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("successful sessions=%d statuses=%v", ok, codes)
	}
}

func TestOldSessionEpochIsRejected(t *testing.T) {
	original := sessionMatchesTelegramPolicy
	originalPrincipal := loadPanelPrincipal
	t.Cleanup(func() {
		sessionMatchesTelegramPolicy = original
		loadPanelPrincipal = originalPrincipal
	})
	loadPanelPrincipal = func(*Server, context.Context, int64) (storage.PanelPrincipal, error) {
		return storage.PanelPrincipal{ID: 1, Role: "ADMIN", Status: "ACTIVE", SessionVersion: 1}, nil
	}
	s := &Server{panelSessions: newMemoryPanelSessions()}
	sessionID := "old-session"
	if err := s.panelSessions.Save(context.Background(), sessionID, panelSession{
		UserID: 1, SessionVersion: 1, CreatedAt: time.Now().UTC(), LastSeen: time.Now().UTC(),
	}, time.Hour); err != nil {
		t.Fatal(err)
	}
	sessionMatchesTelegramPolicy = func(*Server, context.Context, RequestUser, panelSession) (bool, error) {
		return true, nil
	}
	req := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
	req.AddCookie(&http.Cookie{Name: panelSessionCookie, Value: sessionID})
	rr := httptest.NewRecorder()
	s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d", rr.Code)
	}
}

func TestPendingTokenIsNotAPanelSession(t *testing.T) {
	s := &Server{panelSessions: newMemoryPanelSessions()}
	req := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
	req.AddCookie(&http.Cookie{Name: panelSessionCookie, Value: "pending-token"})
	req.Header.Set("X-Role", "ADMIN")
	rr := httptest.NewRecorder()
	s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d", rr.Code)
	}
}

func TestShellTokenIsSingleUseAndCreatesNoSession(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	s := &Server{panelSessions: newMemoryPanelSessions(), gatewayRedis: rdb}
	sum := sha256.Sum256([]byte("SHELL-CODE"))
	if err := rdb.HSet(context.Background(), telegramShellRebind, "code_hash", hex.EncodeToString(sum[:]), "user_id", "4", "session_version", "3", "exp", time.Now().Add(time.Minute).Unix()).Err(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.takeShellToken(context.Background(), telegramShellRebind, "SHELL-CODE", 9); err == nil || !mr.Exists(telegramShellRebind) {
		t.Fatal("token for another user was consumed")
	}
	if _, _, err := s.takeShellToken(context.Background(), telegramShellRebind, "SHELL-CODE", 4); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.takeShellToken(context.Background(), telegramShellRebind, "SHELL-CODE", 4); err == nil {
		t.Fatal("shell token was reused")
	}
	if mr.Exists(panelSessionKeyPrefix + "anything") {
		t.Fatal("shell token created a session")
	}
}

func TestTelegramRoutesDoNotIssueAdminAccess(t *testing.T) {
	mr := miniredis.RunT(t)
	s := &Server{panelSessions: newMemoryPanelSessions(), gatewayRedis: goredis.NewClient(&goredis.Options{Addr: mr.Addr()})}
	routes := []struct {
		method string
		path   string
		body   string
		h      http.Handler
	}{
		{http.MethodPost, "/api/admin/security/telegram/policy", `{"global_enabled":true}`, s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramPolicy))},
		{http.MethodPost, "/api/admin/security/telegram/bot", `{"token":"not-a-real-bot"}`, s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramBot))},
		{http.MethodPost, "/api/admin/security/telegram/reset", `{"user_id":1}`, s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramReset))},
		{http.MethodGet, "/api/admin/security/telegram", ``, s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramStatus))},
		{http.MethodPost, "/api/auth/otp", `{"pending_token":"missing","code":"000000"}`, http.HandlerFunc(s.handlePanelOTP)},
		{http.MethodPost, "/api/auth/recovery", `{"pending_token":"missing","code":"ABCD-EFGH-IJKL"}`, http.HandlerFunc(s.handlePanelRecovery)},
		{http.MethodPost, "/api/auth/telegram/rebind", `{"pending_token":"missing","password":"secret","shell_token":"secret"}`, http.HandlerFunc(s.handlePanelTelegramRebind)},
		{http.MethodPost, "/api/telegram/webhook", `{"update_id":1}`, http.HandlerFunc(s.handleTelegramWebhook)},
	}
	for _, route := range routes {
		req := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
		req.Host = "example.com"
		req.Header.Set("Origin", "https://example.com")
		req.Header.Set("Authorization", "Basic YWRtaW46cGFzc3dvcmQ=")
		req.Header.Set("X-Role", "ADMIN")
		rr := httptest.NewRecorder()
		route.h.ServeHTTP(rr, req)
		if rr.Code == http.StatusOK {
			t.Fatalf("%s %s granted access", route.method, route.path)
		}
		for _, cookie := range rr.Result().Cookies() {
			if cookie.Name == panelSessionCookie && cookie.Value != "" {
				t.Fatalf("%s issued a session", route.path)
			}
		}
	}
}

func TestWebhookRejectsStalePreviousSecret(t *testing.T) {
	record := storage.TelegramBotRecord{PreviousSecretUntil: ptrTime(time.Now().Add(-time.Second))}
	if webhookSecretWindowOpen(record, time.Now()) {
		t.Fatal("expired previous secret was accepted")
	}
	record.PreviousSecretUntil = ptrTime(time.Now().Add(30 * time.Second))
	if !webhookSecretWindowOpen(record, time.Now()) {
		t.Fatal("in-flight previous secret was rejected")
	}
}

func ptrTime(value time.Time) *time.Time { return &value }
