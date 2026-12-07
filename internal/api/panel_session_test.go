package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"kalyx/internal/config"
	"kalyx/internal/storage"
)

func TestPanelLoginSessionAndRoleEscalation(t *testing.T) {
	originalAuth := authenticatePanelUser
	originalLoad := loadPanelPrincipal
	t.Cleanup(func() {
		authenticatePanelUser = originalAuth
		loadPanelPrincipal = originalLoad
	})
	authenticatePanelUser = func(_ *Server, _ context.Context, username, password string) (storage.AuthUser, error) {
		if password != "secret" {
			return storage.AuthUser{}, errors.New("invalid credentials")
		}
		switch username {
		case "admin":
			return storage.AuthUser{ID: 10, Username: "admin", Role: "ADMIN", SessionVersion: 4}, nil
		case "reseller":
			return storage.AuthUser{ID: 20, Username: "reseller", Role: "RESELLER", OwnerResellerID: 20, SessionVersion: 4}, nil
		case "sub":
			return storage.AuthUser{ID: 30, Username: "sub", Role: "SUBRESELLER", OwnerResellerID: 15, SessionVersion: 4}, nil
		default:
			return storage.AuthUser{}, errors.New("invalid credentials")
		}
	}
	loadPanelPrincipal = func(_ *Server, _ context.Context, userID int64) (storage.PanelPrincipal, error) {
		switch userID {
		case 10:
			return storage.PanelPrincipal{ID: 10, Username: "admin", Role: "ADMIN", Status: "ACTIVE", SessionVersion: 4}, nil
		case 20:
			return storage.PanelPrincipal{ID: 20, Username: "reseller", Role: "RESELLER", OwnerResellerID: 20, Status: "ACTIVE", SessionVersion: 4}, nil
		case 30:
			return storage.PanelPrincipal{ID: 30, Username: "sub", Role: "SUBRESELLER", OwnerResellerID: 15, Status: "ACTIVE", SessionVersion: 4}, nil
		default:
			return storage.PanelPrincipal{}, errors.New("missing")
		}
	}

	store := newMemoryPanelSessions()
	s := &Server{panelSessions: store, cfg: config.Config{UIPort: "8443", PublicDomain: "kalyx-panel.com"}}
	protected := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := userFromContext(r.Context())
		if !ok {
			http.Error(w, "missing user", http.StatusInternalServerError)
			return
		}
		w.Header().Set("X-Test-Role", string(user.Role))
		w.Header().Set("X-Test-User-ID", strconv.FormatInt(user.ID, 10))
		w.Header().Set("X-Test-Owner", strconv.FormatInt(user.OwnerResellerID, 10))
		w.WriteHeader(http.StatusOK)
	}))

	for _, tc := range []struct {
		username string
		role     string
		userID   string
		ownerID  string
	}{
		{username: "admin", role: "ADMIN", userID: "10", ownerID: "0"},
		{username: "reseller", role: "RESELLER", userID: "20", ownerID: "20"},
		{username: "sub", role: "SUBRESELLER", userID: "30", ownerID: "15"},
	} {
		t.Run(tc.username, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"`+tc.username+`","password":"secret"}`))
			req.Host = "kalyx-panel.com"
			req.Header.Set("Origin", "https://kalyx-panel.com:8443")
			rr := httptest.NewRecorder()
			s.handlePanelLogin(rr, req)
			if rr.Code != http.StatusOK {
				t.Fatalf("login status=%d body=%s", rr.Code, rr.Body.String())
			}
			if strings.Contains(rr.Body.String(), "secret") {
				t.Fatal("login response contains the password")
			}
			sessionCookie := findCookie(rr.Result(), panelSessionCookie)
			csrfCookie := findCookie(rr.Result(), panelCSRFCookie)
			if sessionCookie == nil || !sessionCookie.HttpOnly || !sessionCookie.Secure || sessionCookie.SameSite != http.SameSiteStrictMode || sessionCookie.Path != "/" {
				t.Fatalf("session cookie=%+v", sessionCookie)
			}
			if csrfCookie == nil || csrfCookie.HttpOnly || !csrfCookie.Secure || csrfCookie.SameSite != http.SameSiteStrictMode {
				t.Fatalf("csrf cookie=%+v", csrfCookie)
			}
			var payload struct {
				CSRFToken string `json:"csrf_token"`
				User      struct {
					Role string `json:"role"`
				} `json:"user"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.User.Role != tc.role || payload.CSRFToken == "" || payload.CSRFToken != csrfCookie.Value {
				t.Fatalf("payload=%+v cookie=%s", payload, csrfCookie.Value)
			}

			getReq := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
			getReq.AddCookie(sessionCookie)
			getReq.Header.Set("X-Role", "ADMIN")
			getReq.Header.Set("X-User-ID", "1")
			getReq.Header.Set("X-Owner-Reseller-ID", "0")
			getRR := httptest.NewRecorder()
			protected.ServeHTTP(getRR, getReq)
			if getRR.Code != http.StatusOK || getRR.Header().Get("X-Test-Role") != tc.role || getRR.Header().Get("X-Test-User-ID") != tc.userID || getRR.Header().Get("X-Test-Owner") != tc.ownerID {
				t.Fatalf("identity status=%d role=%s id=%s owner=%s", getRR.Code, getRR.Header().Get("X-Test-Role"), getRR.Header().Get("X-Test-User-ID"), getRR.Header().Get("X-Test-Owner"))
			}

			postReq := httptest.NewRequest(http.MethodPost, "/api/lines", strings.NewReader(`{}`))
			postReq.Host = "kalyx-panel.com"
			postReq.Header.Set("Origin", "https://kalyx-panel.com:8443")
			postReq.AddCookie(sessionCookie)
			postRR := httptest.NewRecorder()
			protected.ServeHTTP(postRR, postReq)
			if postRR.Code != http.StatusForbidden {
				t.Fatalf("missing csrf status=%d", postRR.Code)
			}

			badOrigin := httptest.NewRequest(http.MethodPost, "/api/lines", strings.NewReader(`{}`))
			badOrigin.Host = "kalyx-panel.com"
			badOrigin.Header.Set("Origin", "https://evil.example")
			badOrigin.Header.Set(panelCSRFHeader, payload.CSRFToken)
			badOrigin.AddCookie(sessionCookie)
			badRR := httptest.NewRecorder()
			protected.ServeHTTP(badRR, badOrigin)
			if badRR.Code != http.StatusForbidden {
				t.Fatalf("bad origin status=%d", badRR.Code)
			}

			okPost := httptest.NewRequest(http.MethodPost, "/api/lines", strings.NewReader(`{}`))
			okPost.Host = "kalyx-panel.com"
			okPost.Header.Set("Origin", "https://kalyx-panel.com:8443")
			okPost.Header.Set(panelCSRFHeader, payload.CSRFToken)
			okPost.Header.Set("X-Role", "ADMIN")
			okPost.AddCookie(sessionCookie)
			okRR := httptest.NewRecorder()
			protected.ServeHTTP(okRR, okPost)
			if okRR.Code != http.StatusOK || okRR.Header().Get("X-Test-Role") != tc.role {
				t.Fatalf("csrf post status=%d role=%s", okRR.Code, okRR.Header().Get("X-Test-Role"))
			}
		})
	}
}

func TestPanelSessionExpiryRevocationAndAccountState(t *testing.T) {
	originalAuth := authenticatePanelUser
	originalLoad := loadPanelPrincipal
	originalNow := panelNow
	t.Cleanup(func() {
		authenticatePanelUser = originalAuth
		loadPanelPrincipal = originalLoad
		panelNow = originalNow
	})
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	panelNow = func() time.Time { return now }
	version := int64(4)
	status := "ACTIVE"
	authenticatePanelUser = func(_ *Server, _ context.Context, username, password string) (storage.AuthUser, error) {
		if username != "admin" || password != "secret" {
			return storage.AuthUser{}, errors.New("invalid credentials")
		}
		return storage.AuthUser{ID: 10, Username: "admin", Role: "ADMIN", Status: "ACTIVE", SessionVersion: 4}, nil
	}
	loadPanelPrincipal = func(_ *Server, _ context.Context, userID int64) (storage.PanelPrincipal, error) {
		if userID != 10 {
			return storage.PanelPrincipal{}, errors.New("missing")
		}
		return storage.PanelPrincipal{ID: 10, Username: "admin", Role: "ADMIN", Status: status, SessionVersion: version}, nil
	}
	store := newMemoryPanelSessions()
	s := &Server{panelSessions: store, cfg: config.Config{UIPort: "8443"}}
	protected := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	login := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"secret"}`))
	login.Host = "example.com"
	login.Header.Set("Origin", "https://example.com")
	loginRR := httptest.NewRecorder()
	s.handlePanelLogin(loginRR, login)
	if loginRR.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", loginRR.Code, loginRR.Body.String())
	}
	sessionCookie := findCookie(loginRR.Result(), panelSessionCookie)
	csrfCookie := findCookie(loginRR.Result(), panelCSRFCookie)
	if sessionCookie == nil || csrfCookie == nil {
		t.Fatal("missing cookies")
	}

	unknown := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"missing","password":"nope"}`))
	unknown.Host = "example.com"
	unknown.Header.Set("Origin", "https://example.com")
	unknownRR := httptest.NewRecorder()
	s.handlePanelLogin(unknownRR, unknown)
	wrong := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"nope"}`))
	wrong.Host = "example.com"
	wrong.Header.Set("Origin", "https://example.com")
	wrongRR := httptest.NewRecorder()
	s.handlePanelLogin(wrongRR, wrong)
	if unknownRR.Code != http.StatusUnauthorized || wrongRR.Code != http.StatusUnauthorized || unknownRR.Body.String() != wrongRR.Body.String() {
		t.Fatalf("unknown=%d %q wrong=%d %q", unknownRR.Code, unknownRR.Body.String(), wrongRR.Code, wrongRR.Body.String())
	}

	noOrigin := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"secret"}`))
	noOrigin.Host = "example.com"
	noOriginRR := httptest.NewRecorder()
	s.handlePanelLogin(noOriginRR, noOrigin)
	if noOriginRR.Code != http.StatusForbidden {
		t.Fatalf("missing origin status=%d", noOriginRR.Code)
	}

	store.mu.Lock()
	sess := store.rows[sessionCookie.Value]
	sess.LastSeen = now.Add(-panelSessionIdle)
	store.rows[sessionCookie.Value] = sess
	store.mu.Unlock()
	if code := callWithSession(protected, sessionCookie); code != http.StatusUnauthorized {
		t.Fatalf("idle status=%d", code)
	}

	store.mu.Lock()
	sess.LastSeen = now
	sess.CreatedAt = now.Add(-panelSessionAbsolute)
	store.rows[sessionCookie.Value] = sess
	store.mu.Unlock()
	if code := callWithSession(protected, sessionCookie); code != http.StatusUnauthorized {
		t.Fatalf("absolute status=%d", code)
	}

	sess.CreatedAt = now
	sess.LastSeen = now
	store.mu.Lock()
	store.rows[sessionCookie.Value] = sess
	store.mu.Unlock()
	version = 5
	if code := callWithSession(protected, sessionCookie); code != http.StatusUnauthorized {
		t.Fatalf("password revocation status=%d", code)
	}
	store.mu.Lock()
	if _, stillThere := store.rows[sessionCookie.Value]; stillThere {
		store.mu.Unlock()
		t.Fatal("revoked session was kept")
	}
	store.mu.Unlock()

	store.mu.Lock()
	store.rows[sessionCookie.Value] = sess
	store.mu.Unlock()
	version = 4
	status = "SUSPENDED"
	if code := callWithSession(protected, sessionCookie); code != http.StatusUnauthorized {
		t.Fatalf("suspended status=%d", code)
	}

	status = "ACTIVE"
	store.mu.Lock()
	store.rows[sessionCookie.Value] = sess
	store.mu.Unlock()
	_ = store.Delete(context.Background(), sessionCookie.Value)
	if code := callWithSession(protected, sessionCookie); code != http.StatusUnauthorized {
		t.Fatalf("deleted session status=%d", code)
	}

	store.mu.Lock()
	store.rows[sessionCookie.Value] = sess
	store.mu.Unlock()
	logout := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logout.Host = "example.com"
	logout.Header.Set("Origin", "https://example.com")
	logout.Header.Set(panelCSRFHeader, csrfCookie.Value)
	logout.AddCookie(sessionCookie)
	logoutRR := httptest.NewRecorder()
	s.handlePanelLogout(logoutRR, logout)
	if logoutRR.Code != http.StatusOK {
		t.Fatalf("logout status=%d body=%s", logoutRR.Code, logoutRR.Body.String())
	}
	if code := callWithSession(protected, sessionCookie); code != http.StatusUnauthorized {
		t.Fatalf("after logout status=%d", code)
	}

	otherID, err := newPanelSessionID()
	if err != nil {
		t.Fatal(err)
	}
	otherSecret, err := newPanelCSRFSecret()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(context.Background(), sessionCookie.Value, sess, time.Minute); err != nil {
		t.Fatal(err)
	}
	foreign := panelCSRFToken(otherID, otherSecret)
	cross := httptest.NewRequest(http.MethodPost, "/api/lines", strings.NewReader(`{}`))
	cross.Host = "example.com"
	cross.Header.Set("Origin", "https://example.com")
	cross.Header.Set(panelCSRFHeader, foreign)
	cross.AddCookie(sessionCookie)
	crossRR := httptest.NewRecorder()
	protected.ServeHTTP(crossRR, cross)
	if crossRR.Code != http.StatusForbidden {
		t.Fatalf("foreign csrf status=%d", crossRR.Code)
	}
}

func TestPanelBasicAuthStaysTemporaryAndCannotUseRoleHeaders(t *testing.T) {
	originalAuth := authenticatePanelUser
	t.Cleanup(func() { authenticatePanelUser = originalAuth })
	authenticatePanelUser = func(_ *Server, _ context.Context, username, password string) (storage.AuthUser, error) {
		if username != "reseller" || password != "secret" {
			return storage.AuthUser{}, errors.New("invalid credentials")
		}
		return storage.AuthUser{ID: 20, Username: "reseller", Role: "RESELLER", OwnerResellerID: 20}, nil
	}
	s := &Server{}
	protected := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _ := userFromContext(r.Context())
		w.Header().Set("X-Test-Role", string(user.Role))
		w.Header().Set("X-Test-User-ID", strconv.FormatInt(user.ID, 10))
		w.WriteHeader(http.StatusOK)
	}))

	unset := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
	unset.SetBasicAuth("reseller", "secret")
	unsetRR := httptest.NewRecorder()
	protected.ServeHTTP(unsetRR, unset)
	if unsetRR.Code != http.StatusUnauthorized {
		t.Fatalf("unset basic auth status=%d", unsetRR.Code)
	}

	s.cfg.PanelBasicAuthExplicit = true
	s.cfg.PanelAllowBasicAuth = true
	req := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
	req.SetBasicAuth("reseller", "secret")
	req.Header.Set("X-Role", "ADMIN")
	req.Header.Set("X-User-ID", "1")
	rr := httptest.NewRecorder()
	protected.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || rr.Header().Get("X-Test-Role") != "RESELLER" || rr.Header().Get("X-Test-User-ID") != "20" {
		t.Fatalf("basic status=%d role=%s id=%s", rr.Code, rr.Header().Get("X-Test-Role"), rr.Header().Get("X-Test-User-ID"))
	}

	dead := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
	dead.AddCookie(&http.Cookie{Name: panelSessionCookie, Value: "not-a-session"})
	dead.SetBasicAuth("reseller", "secret")
	dead.Header.Set("X-Role", "ADMIN")
	deadRR := httptest.NewRecorder()
	protected.ServeHTTP(deadRR, dead)
	if deadRR.Code != http.StatusUnauthorized || deadRR.Header().Get("X-Test-Role") != "" {
		t.Fatalf("dead cookie fell through status=%d role=%s", deadRR.Code, deadRR.Header().Get("X-Test-Role"))
	}

	s.cfg.PanelBasicAuthExplicit = true
	s.cfg.PanelAllowBasicAuth = false
	disabled := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
	disabled.SetBasicAuth("reseller", "secret")
	disabledRR := httptest.NewRecorder()
	protected.ServeHTTP(disabledRR, disabled)
	if disabledRR.Code != http.StatusUnauthorized {
		t.Fatalf("basic disabled status=%d", disabledRR.Code)
	}
}

func TestIPTVRoutesIgnorePanelSession(t *testing.T) {
	s := &Server{mux: http.NewServeMux()}
	s.routes()
	cases := []struct {
		path string
		want int
		body string
	}{
		{path: "/player_api.php", want: http.StatusBadRequest, body: "missing username/password"},
		{path: "/get.php", want: http.StatusBadRequest, body: "missing username/password"},
		{path: "/live/not-a-token/1", want: http.StatusUnauthorized, body: "invalid playback token"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("X-Role", "ADMIN")
		req.Header.Set("X-User-ID", "1")
		req.Header.Set("Authorization", "Bearer panel-session")
		rr := httptest.NewRecorder()
		s.Handler().ServeHTTP(rr, req)
		if rr.Code != tc.want || !strings.Contains(rr.Body.String(), tc.body) {
			t.Fatalf("%s status=%d body=%q", tc.path, rr.Code, rr.Body.String())
		}
	}

	lines := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
	lines.Header.Set("X-Role", "ADMIN")
	linesRR := httptest.NewRecorder()
	s.Handler().ServeHTTP(linesRR, lines)
	if linesRR.Code != http.StatusUnauthorized {
		t.Fatalf("/api/lines status=%d body=%s", linesRR.Code, linesRR.Body.String())
	}
}

func TestPanelOriginMatchesProxiedUIHost(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.Host = "kalyx-panel.com"
	req.Header.Set("Origin", "https://kalyx-panel.com:8443")
	if !panelOriginAllowed(req, "k2026.eu", "8443") {
		t.Fatal("ui port origin was rejected")
	}
	req.Header.Set("Origin", "https://kalyx-panel.com:9999")
	if panelOriginAllowed(req, "k2026.eu", "8443") {
		t.Fatal("unexpected port was accepted")
	}
	req.Header.Set("Origin", "https://evil.example:8443")
	if panelOriginAllowed(req, "k2026.eu", "8443") {
		t.Fatal("foreign origin was accepted")
	}
	req.Header.Set("Origin", "https://k2026.eu")
	if !panelOriginAllowed(req, "k2026.eu", "8443") {
		t.Fatal("public domain origin was rejected")
	}
}

func callWithSession(handler http.Handler, cookie *http.Cookie) int {
	req := httptest.NewRequest(http.MethodGet, "/api/lines", nil)
	req.AddCookie(cookie)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr.Code
}

func findCookie(resp *http.Response, name string) *http.Cookie {
	for _, cookie := range resp.Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func TestLegacyUIMutationWithSessionCookie(t *testing.T) {
	originalAuth := authenticatePanelUser
	originalLoad := loadPanelPrincipal
	t.Cleanup(func() {
		authenticatePanelUser = originalAuth
		loadPanelPrincipal = originalLoad
	})
	authenticatePanelUser = func(_ *Server, _ context.Context, username, password string) (storage.AuthUser, error) {
		if username != "reseller" || password != "secret" {
			return storage.AuthUser{}, errors.New("invalid credentials")
		}
		return storage.AuthUser{ID: 20, Username: "reseller", Role: "RESELLER", OwnerResellerID: 20, SessionVersion: 1}, nil
	}
	loadPanelPrincipal = func(_ *Server, _ context.Context, userID int64) (storage.PanelPrincipal, error) {
		if userID != 20 {
			return storage.PanelPrincipal{}, errors.New("missing")
		}
		return storage.PanelPrincipal{ID: 20, Username: "reseller", Role: "RESELLER", OwnerResellerID: 20, Status: "ACTIVE", SessionVersion: 1}, nil
	}
	s := &Server{panelSessions: newMemoryPanelSessions(), cfg: config.Config{UIPort: "8443", PanelBasicAuthExplicit: true, PanelAllowBasicAuth: true}}
	protected := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _ := userFromContext(r.Context())
		w.Header().Set("X-Test-Role", string(user.Role))
		w.WriteHeader(http.StatusOK)
	}))
	login := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"reseller","password":"secret"}`))
	login.Host = "kalyx-panel.com"
	login.Header.Set("Origin", "https://kalyx-panel.com:8443")
	loginRR := httptest.NewRecorder()
	s.handlePanelLogin(loginRR, login)
	sessionCookie := findCookie(loginRR.Result(), panelSessionCookie)
	if loginRR.Code != http.StatusOK || sessionCookie == nil {
		t.Fatalf("login status=%d", loginRR.Code)
	}

	oldTab := httptest.NewRequest(http.MethodPost, "/api/lines", strings.NewReader(`{}`))
	oldTab.Host = "kalyx-panel.com"
	oldTab.Header.Set("Origin", "https://kalyx-panel.com:8443")
	oldTab.Header.Set("X-Role", "ADMIN")
	oldTab.SetBasicAuth("reseller", "secret")
	oldTab.AddCookie(sessionCookie)
	oldRR := httptest.NewRecorder()
	protected.ServeHTTP(oldRR, oldTab)
	if oldRR.Code != http.StatusOK || oldRR.Header().Get("X-Test-Role") != "RESELLER" {
		t.Fatalf("legacy tab status=%d role=%s body=%s", oldRR.Code, oldRR.Header().Get("X-Test-Role"), oldRR.Body.String())
	}

	evil := httptest.NewRequest(http.MethodPost, "/api/lines", strings.NewReader(`{}`))
	evil.Host = "kalyx-panel.com"
	evil.Header.Set("Origin", "https://evil.example")
	evil.SetBasicAuth("reseller", "secret")
	evil.AddCookie(sessionCookie)
	evilRR := httptest.NewRecorder()
	protected.ServeHTTP(evilRR, evil)
	if evilRR.Code != http.StatusForbidden {
		t.Fatalf("foreign origin status=%d", evilRR.Code)
	}

	for _, tc := range []struct {
		name     string
		explicit bool
		allow    bool
	}{
		{name: "explicit false", explicit: true, allow: false},
		{name: "unset", explicit: false, allow: false},
	} {
		s.cfg.PanelBasicAuthExplicit = tc.explicit
		s.cfg.PanelAllowBasicAuth = tc.allow
		disabled := httptest.NewRequest(http.MethodPost, "/api/lines", strings.NewReader(`{}`))
		disabled.Host = "kalyx-panel.com"
		disabled.Header.Set("Origin", "https://kalyx-panel.com:8443")
		disabled.SetBasicAuth("reseller", "secret")
		disabled.AddCookie(sessionCookie)
		disabledRR := httptest.NewRecorder()
		protected.ServeHTTP(disabledRR, disabled)
		if disabledRR.Code != http.StatusForbidden {
			t.Fatalf("%s status=%d", tc.name, disabledRR.Code)
		}
	}
}

func TestPanelLoginRejectsBadJSON(t *testing.T) {
	s := &Server{panelSessions: newMemoryPanelSessions(), cfg: config.Config{UIPort: "8443"}}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{`))
	req.Host = "example.com"
	req.Header.Set("Origin", "https://example.com")
	rr := httptest.NewRecorder()
	s.handlePanelLogin(rr, req)
	if rr.Code != http.StatusBadRequest {
		body, _ := io.ReadAll(rr.Body)
		t.Fatalf("status=%d body=%s", rr.Code, body)
	}
}

func TestAdminPanelSessionCanStaySignedIn(t *testing.T) {
	now := time.Now().UTC()
	sess := panelSession{CreatedAt: now.Add(-time.Hour), LastSeen: now.Add(-40 * time.Minute)}
	if !panelSessionExpiredWithLimits(sess, now, panelSessionIdle, panelSessionAbsolute) {
		t.Fatal("reseller idle timeout should still expire after 30 minutes")
	}
	if panelSessionExpiredWithLimits(sess, now, adminLogoutNeverDuration, adminLogoutNeverDuration) {
		t.Fatal("admin stay-signed-in should not expire after 40 idle minutes")
	}
	idle24h := 24 * time.Hour
	if panelSessionExpiredWithLimits(sess, now, idle24h, idle24h) {
		t.Fatal("admin 24h timeout should still be valid after 40 idle minutes")
	}
	if clampAdminLogoutTimeoutMinutes(1440) != 1440 {
		t.Fatal("1440 minutes should stay allowed")
	}
	if clampAdminLogoutTimeoutMinutes(20000) != adminLogoutTimeoutMaxMinutes {
		t.Fatal("timeout above 7 days should clamp")
	}
}

func TestPanelIdleAndAbsoluteKeepsResellerLimits(t *testing.T) {
	s := &Server{}
	idle, abs := s.panelIdleAndAbsolute(context.Background(), RoleReseller, 20)
	if idle != panelSessionIdle || abs != panelSessionAbsolute {
		t.Fatalf("reseller idle=%s abs=%s", idle, abs)
	}
	idle, abs = s.panelIdleAndAbsolute(context.Background(), RoleSubreseller, 30)
	if idle != panelSessionIdle || abs != panelSessionAbsolute {
		t.Fatalf("subreseller idle=%s abs=%s", idle, abs)
	}
	idle, abs = s.panelIdleAndAbsolute(context.Background(), RoleAdmin, 10)
	if idle != panelSessionIdle || abs != panelSessionAbsolute {
		t.Fatalf("admin without profile store should keep default idle=%s abs=%s", idle, abs)
	}
}
