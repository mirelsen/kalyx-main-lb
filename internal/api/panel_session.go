package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"kalyx/internal/storage"

	"github.com/redis/go-redis/v9"
)

const (
	panelSessionCookie    = "kalyx_session"
	panelCSRFCookie       = "kalyx_csrf"
	panelCSRFHeader       = "X-CSRF-Token"
	panelSessionKeyPrefix = "kalyx:panel:sess:"
	panelSessionIdle      = 30 * time.Minute
	panelSessionAbsolute  = 12 * time.Hour
)

var panelNow = func() time.Time { return time.Now().UTC() }

type panelSession struct {
	UserID             int64     `json:"user_id"`
	SessionVersion     int64     `json:"session_version"`
	CSRFSecret         []byte    `json:"csrf_secret"`
	CreatedAt          time.Time `json:"created_at"`
	LastSeen           time.Time `json:"last_seen"`
	PolicyEpochGlobal  int64     `json:"policy_epoch_global"`
	PolicyEpochRole    int64     `json:"policy_epoch_role"`
	TelegramGeneration int64     `json:"telegram_generation"`
}

type panelSessionStore interface {
	Save(ctx context.Context, id string, sess panelSession, ttl time.Duration) error
	Get(ctx context.Context, id string) (panelSession, error)
	Delete(ctx context.Context, id string) error
}

var errPanelSessionNotFound = errors.New("panel session not found")

type memoryPanelSessions struct {
	mu   sync.Mutex
	rows map[string]panelSession
}

func newMemoryPanelSessions() *memoryPanelSessions {
	return &memoryPanelSessions{rows: map[string]panelSession{}}
}

func (m *memoryPanelSessions) Save(_ context.Context, id string, sess panelSession, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[id] = sess
	return nil
}

func (m *memoryPanelSessions) Get(_ context.Context, id string) (panelSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.rows[id]
	if !ok {
		return panelSession{}, errPanelSessionNotFound
	}
	return sess, nil
}

func (m *memoryPanelSessions) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, id)
	return nil
}

type redisPanelSessions struct {
	rdb *redis.Client
}

func newRedisPanelSessions(rdb *redis.Client) panelSessionStore {
	return &redisPanelSessions{rdb: rdb}
}

func (s *redisPanelSessions) Save(ctx context.Context, id string, sess panelSession, ttl time.Duration) error {
	if s == nil || s.rdb == nil {
		return errors.New("panel session store unavailable")
	}
	raw, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	if ttl < time.Second {
		ttl = time.Second
	}
	return s.rdb.Set(ctx, panelSessionKeyPrefix+id, raw, ttl).Err()
}

func (s *redisPanelSessions) Get(ctx context.Context, id string) (panelSession, error) {
	if s == nil || s.rdb == nil {
		return panelSession{}, errors.New("panel session store unavailable")
	}
	raw, err := s.rdb.Get(ctx, panelSessionKeyPrefix+id).Bytes()
	if errors.Is(err, redis.Nil) {
		return panelSession{}, errPanelSessionNotFound
	}
	if err != nil {
		return panelSession{}, err
	}
	var sess panelSession
	if err := json.Unmarshal(raw, &sess); err != nil {
		return panelSession{}, err
	}
	return sess, nil
}

func (s *redisPanelSessions) Delete(ctx context.Context, id string) error {
	if s == nil || s.rdb == nil {
		return errors.New("panel session store unavailable")
	}
	return s.rdb.Del(ctx, panelSessionKeyPrefix+id).Err()
}

func newPanelSessionID() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func newPanelCSRFSecret() ([]byte, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func panelCSRFToken(sessionID string, secret []byte) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(sessionID))
	return hex.EncodeToString(mac.Sum(nil))
}

func panelCSRFMatches(sessionID string, secret []byte, presented string) bool {
	expected := panelCSRFToken(sessionID, secret)
	presented = strings.TrimSpace(presented)
	return hmac.Equal([]byte(expected), []byte(presented))
}

func panelSessionTTL(sess panelSession, now time.Time) time.Duration {
	idle := panelSessionIdle
	absolute := sess.CreatedAt.Add(panelSessionAbsolute).Sub(now)
	if absolute < idle {
		idle = absolute
	}
	if idle < time.Second {
		return time.Second
	}
	return idle
}

func panelSessionExpired(sess panelSession, now time.Time) bool {
	if now.Sub(sess.CreatedAt) >= panelSessionAbsolute {
		return true
	}
	if now.Sub(sess.LastSeen) >= panelSessionIdle {
		return true
	}
	return false
}

func (s *Server) issuePanelSession(ctx context.Context, user RequestUser, sessionVersion int64) (string, string, error) {
	if s.panelSessions == nil {
		return "", "", errors.New("panel session store unavailable")
	}
	id, err := newPanelSessionID()
	if err != nil {
		return "", "", err
	}
	secret, err := newPanelCSRFSecret()
	if err != nil {
		return "", "", err
	}
	epochGlobal, epochRole, generation, err := loadTelegramEpochs(s, ctx, user)
	if err != nil {
		return "", "", err
	}
	now := panelNow()
	sess := panelSession{
		UserID:             user.ID,
		SessionVersion:     sessionVersion,
		CSRFSecret:         secret,
		CreatedAt:          now,
		LastSeen:           now,
		PolicyEpochGlobal:  epochGlobal,
		PolicyEpochRole:    epochRole,
		TelegramGeneration: generation,
	}
	if err := s.panelSessions.Save(ctx, id, sess, panelSessionTTL(sess, now)); err != nil {
		return "", "", err
	}
	stale, err := sessionMatchesTelegramPolicy(s, ctx, user, sess)
	if err != nil || stale {
		if delErr := s.panelSessions.Delete(ctx, id); delErr != nil {
			if err != nil {
				return "", "", errors.Join(err, delErr)
			}
			return "", "", delErr
		}
		if err != nil {
			return "", "", err
		}
		return "", "", errTelegramPolicyChanged
	}
	return id, panelCSRFToken(id, secret), nil
}

func (s *Server) setPanelSessionCookies(w http.ResponseWriter, sessionID, csrfToken string) {
	http.SetCookie(w, &http.Cookie{
		Name:     panelSessionCookie,
		Value:    sessionID,
		Path:     "/",
		MaxAge:   int(panelSessionAbsolute.Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     panelCSRFCookie,
		Value:    csrfToken,
		Path:     "/",
		MaxAge:   int(panelSessionAbsolute.Seconds()),
		HttpOnly: false,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

func clearPanelSessionCookies(w http.ResponseWriter) {
	expired := time.Unix(0, 0).UTC()
	http.SetCookie(w, &http.Cookie{
		Name:     panelSessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  expired,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     panelCSRFCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  expired,
		HttpOnly: false,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

func panelRequestHost(r *http.Request) string {
	host := strings.TrimSpace(r.Host)
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); forwarded != "" {
		host = strings.TrimSpace(strings.Split(forwarded, ",")[0])
	}
	return host
}

func panelOriginAllowed(r *http.Request, publicDomain, uiPort string) bool {
	raw := strings.TrimSpace(r.Header.Get("Origin"))
	if raw == "" {
		if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
			if parsed, err := url.Parse(ref); err == nil && parsed.Scheme != "" && parsed.Host != "" {
				raw = parsed.Scheme + "://" + parsed.Host
			}
		}
	}
	if raw == "" {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return false
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return false
	}
	requestHost := panelRequestHost(r)
	if requestHost != "" && strings.EqualFold(parsed.Host, requestHost) {
		return true
	}
	if hostMatchesPanel(parsed.Hostname(), requestHost, publicDomain) && panelOriginPortAllowed(parsed, requestHost, uiPort) {
		return true
	}
	return false
}

func hostMatchesPanel(originHost, requestHost, publicDomain string) bool {
	originHost = strings.TrimSpace(strings.ToLower(originHost))
	if originHost == "" {
		return false
	}
	if requestHost != "" && originHost == strings.ToLower(hostnameOnly(requestHost)) {
		return true
	}
	publicDomain = strings.ToLower(hostnameOnly(publicDomain))
	return publicDomain != "" && originHost == publicDomain
}

func hostnameOnly(hostport string) string {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func panelOriginPortAllowed(origin *url.URL, requestHost, uiPort string) bool {
	port := origin.Port()
	if port == "" {
		return true
	}
	if _, requestPort, err := net.SplitHostPort(strings.TrimSpace(requestHost)); err == nil && requestPort != "" && port == requestPort {
		return true
	}
	uiPort = strings.TrimSpace(uiPort)
	if uiPort != "" && port == uiPort {
		return true
	}
	if origin.Scheme == "https" && port == "443" {
		return true
	}
	if origin.Scheme == "http" && port == "80" {
		return true
	}
	return false
}

func panelMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

var loadPanelPrincipal = func(s *Server, ctx context.Context, userID int64) (storage.PanelPrincipal, error) {
	if s.repo == nil {
		return storage.PanelPrincipal{}, errors.New("panel user store unavailable")
	}
	return s.repo.GetPanelPrincipal(ctx, userID)
}

func (s *Server) authenticatePanelRequest(w http.ResponseWriter, r *http.Request) (RequestUser, bool) {
	if cookie, err := r.Cookie(panelSessionCookie); err == nil && strings.TrimSpace(cookie.Value) != "" {
		user, status, ok := s.authenticatePanelSession(r, strings.TrimSpace(cookie.Value))
		if !ok {
			message := "unauthorized"
			if status == http.StatusForbidden {
				message = "forbidden"
			}
			http.Error(w, message, status)
			return RequestUser{}, false
		}
		s.touchPanelLogin(r, user.ID)
		return user, true
	}
	user, ok, err := s.authenticatePanelBasic(r)
	if errors.Is(err, errPanelRoleRejected) {
		http.Error(w, "invalid role", http.StatusForbidden)
		return RequestUser{}, false
	}
	if err != nil || !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return RequestUser{}, false
	}
	if panelMutatingMethod(r.Method) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		referer := strings.TrimSpace(r.Header.Get("Referer"))
		if (origin != "" || referer != "") && !panelOriginAllowed(r, s.cfg.PublicDomain, s.cfg.UIPort) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return RequestUser{}, false
		}
	}
	s.touchPanelLogin(r, user.ID)
	return user, true
}

func (s *Server) authenticatePanelSession(r *http.Request, sessionID string) (RequestUser, int, bool) {
	if s.panelSessions == nil {
		return RequestUser{}, http.StatusUnauthorized, false
	}
	sess, err := s.panelSessions.Get(r.Context(), sessionID)
	if err != nil {
		return RequestUser{}, http.StatusUnauthorized, false
	}
	now := panelNow()
	if panelSessionExpired(sess, now) {
		_ = s.panelSessions.Delete(r.Context(), sessionID)
		return RequestUser{}, http.StatusUnauthorized, false
	}
	principal, err := loadPanelPrincipal(s, r.Context(), sess.UserID)
	if err != nil {
		_ = s.panelSessions.Delete(r.Context(), sessionID)
		return RequestUser{}, http.StatusUnauthorized, false
	}
	if !panelPrincipalActive(principal) || principal.SessionVersion != sess.SessionVersion {
		_ = s.panelSessions.Delete(r.Context(), sessionID)
		return RequestUser{}, http.StatusUnauthorized, false
	}
	role := strings.ToUpper(strings.TrimSpace(principal.Role))
	if !isValidRole(role) {
		return RequestUser{}, http.StatusForbidden, false
	}
	currentUser := RequestUser{ID: principal.ID, Role: Role(role), OwnerResellerID: principal.OwnerResellerID}
	// Policy is checked as the request enters. A handler that has already passed
	// this point keeps running if the policy changes; its next request is rejected.
	stale, err := sessionMatchesTelegramPolicy(s, r.Context(), currentUser, sess)
	if err != nil {
		return RequestUser{}, http.StatusServiceUnavailable, false
	}
	if stale {
		_ = s.panelSessions.Delete(r.Context(), sessionID)
		return RequestUser{}, http.StatusUnauthorized, false
	}
	if panelMutatingMethod(r.Method) {
		originOK := panelOriginAllowed(r, s.cfg.PublicDomain, s.cfg.UIPort)
		csrfOK := panelCSRFMatches(sessionID, sess.CSRFSecret, r.Header.Get(panelCSRFHeader))
		legacySameUser := s.allowLegacyBasicMutation(r, principal.ID, originOK)
		if !((originOK && csrfOK) || legacySameUser) {
			return RequestUser{}, http.StatusForbidden, false
		}
	}
	sess.LastSeen = now
	if err := s.panelSessions.Save(r.Context(), sessionID, sess, panelSessionTTL(sess, now)); err != nil {
		log.Printf("panel session refresh failed: %v", err)
	}
	return RequestUser{
		ID:              principal.ID,
		Role:            Role(role),
		OwnerResellerID: principal.OwnerResellerID,
	}, http.StatusOK, true
}

func panelPrincipalActive(principal storage.PanelPrincipal) bool {
	status := strings.ToUpper(strings.TrimSpace(principal.Status))
	return status == "" || status == "ACTIVE"
}

func (s *Server) touchPanelLogin(r *http.Request, userID int64) {
	if s.repo == nil || userID <= 0 {
		return
	}
	_ = s.repo.TouchUserLogin(r.Context(), userID, clientIP(r))
}

func (s *Server) currentPanelCSRF(r *http.Request) string {
	cookie, err := r.Cookie(panelSessionCookie)
	if err != nil || s.panelSessions == nil {
		return ""
	}
	sess, err := s.panelSessions.Get(r.Context(), strings.TrimSpace(cookie.Value))
	if err != nil {
		return ""
	}
	return panelCSRFToken(strings.TrimSpace(cookie.Value), sess.CSRFSecret)
}

func (s *Server) handlePanelLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !panelOriginAllowed(r, s.cfg.PublicDomain, s.cfg.UIPort) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	authUser, err := authenticatePanelUser(s, r.Context(), strings.TrimSpace(req.Username), req.Password)
	if err != nil {
		s.notePanelLoginFailure(r, req.Username)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	user, err := requestUserFromAuth(authUser)
	if err != nil {
		http.Error(w, "invalid role", http.StatusForbidden)
		return
	}
	s.startPanelAuthentication(w, r, user, authUser)
}

func (s *Server) handlePanelLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cookie, err := r.Cookie(panelSessionCookie)
	sessionID := ""
	if err == nil {
		sessionID = strings.TrimSpace(cookie.Value)
	}
	if sessionID != "" && s.panelSessions != nil {
		sess, getErr := s.panelSessions.Get(r.Context(), sessionID)
		if getErr == nil {
			if !panelOriginAllowed(r, s.cfg.PublicDomain, s.cfg.UIPort) || !panelCSRFMatches(sessionID, sess.CSRFSecret, r.Header.Get(panelCSRFHeader)) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			_ = s.panelSessions.Delete(r.Context(), sessionID)
		}
	}
	clearPanelSessionCookies(w)
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) recordPanelLogin(r *http.Request, user RequestUser, username string) {
	if s.repo == nil {
		return
	}
	ip := clientIP(r)
	geo := s.lookupGeoIPInfo(ip)
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "PANEL_LOGIN", "user", strings.TrimSpace(username), ip, r.UserAgent(), map[string]any{
		"username": username,
		"role":     user.Role,
		"city":     geo.City,
		"country":  geo.Country,
		"asn":      geo.ASN,
		"isp":      geo.ISP,
	})
	s.touchPanelLogin(r, user.ID)
}
