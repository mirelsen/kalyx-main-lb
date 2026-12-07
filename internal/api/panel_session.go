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
	"strconv"
	"strings"
	"sync"
	"time"

	"kalyx/internal/storage"

	"github.com/redis/go-redis/v9"
)

const (
	panelSessionCookie           = "kalyx_session"
	panelCSRFCookie              = "kalyx_csrf"
	panelCSRFHeader              = "X-CSRF-Token"
	panelSessionKeyPrefix        = "kalyx:panel:sess:"
	panelCurrentPrefix           = "kalyx:panel:current:"
	panelSessionIdle             = 30 * time.Minute
	panelSessionAbsolute         = 12 * time.Hour
	adminLogoutTimeoutMaxMinutes = 10080 // 7 days
	adminLogoutNeverDuration     = 365 * 24 * time.Hour
)

// panelClaimScript publishes a reseller session and retires the previous id.
// The pointer lives outside the session prefix, so a session scan cannot treat it as a session.
const panelClaimScript = `
local previous = redis.call('GET', KEYS[2])
redis.call('SET', KEYS[1], ARGV[1], 'PX', tonumber(ARGV[2]))
redis.call('SET', KEYS[2], ARGV[3], 'PX', tonumber(ARGV[2]))
if previous and previous ~= false and previous ~= '' and previous ~= ARGV[3] then
  redis.call('DEL', ARGV[4] .. previous)
end
return 1
`

// panelAdoptScript lets one legacy session become current. A missing pointer is claimed
// with SET NX. An empty pointer is a logout tombstone and cannot be recreated here.
const panelAdoptScript = `
local current = redis.call('GET', KEYS[2])
if current == false then
  local ok = redis.call('SET', KEYS[2], ARGV[1], 'PX', tonumber(ARGV[2]), 'NX')
  if ok then return 2 end
  current = redis.call('GET', KEYS[2])
end
if current == ARGV[1] then
  redis.call('PEXPIRE', KEYS[2], tonumber(ARGV[2]))
  return 1
end
redis.call('DEL', KEYS[1])
return 0
`

// panelRefreshScript rewrites a session only while its pointer still names it.
const panelRefreshScript = `
local current = redis.call('GET', KEYS[2])
if current ~= ARGV[1] then
  redis.call('DEL', KEYS[1])
  return 0
end
redis.call('SET', KEYS[1], ARGV[3], 'PX', tonumber(ARGV[2]))
redis.call('PEXPIRE', KEYS[2], tonumber(ARGV[2]))
return 1
`

// panelRetireScript deletes one sibling only while the pointer still names the session being kept.
const panelRetireScript = `
if redis.call('GET', KEYS[2]) ~= ARGV[1] then
  return 0
end
redis.call('DEL', KEYS[1])
return 1
`

// panelLogoutScript removes one session. It clears the pointer only when that session still owns it.
const panelLogoutScript = `
local current = redis.call('GET', KEYS[2])
if current == ARGV[1] then
  redis.call('SET', KEYS[2], '', 'PX', tonumber(ARGV[2]))
end
redis.call('DEL', KEYS[1])
return 1
`

var errPanelSessionNotCurrent = errors.New("panel session is not current")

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
	CurrentBound       bool      `json:"current_bound"`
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

func clampAdminLogoutTimeoutMinutes(minutes int) int {
	if minutes < 1 {
		return 30
	}
	if minutes > adminLogoutTimeoutMaxMinutes {
		return adminLogoutTimeoutMaxMinutes
	}
	return minutes
}

func panelSessionTTLWithLimits(sess panelSession, now time.Time, idle, absolute time.Duration) time.Duration {
	if idle <= 0 {
		idle = panelSessionIdle
	}
	if absolute <= 0 {
		absolute = panelSessionAbsolute
	}
	left := sess.CreatedAt.Add(absolute).Sub(now)
	if left < idle {
		idle = left
	}
	if idle < time.Second {
		return time.Second
	}
	return idle
}

func panelSessionExpiredWithLimits(sess panelSession, now time.Time, idle, absolute time.Duration) bool {
	if idle <= 0 {
		idle = panelSessionIdle
	}
	if absolute <= 0 {
		absolute = panelSessionAbsolute
	}
	if now.Sub(sess.CreatedAt) >= absolute {
		return true
	}
	if now.Sub(sess.LastSeen) >= idle {
		return true
	}
	return false
}

func panelSessionTTL(sess panelSession, now time.Time) time.Duration {
	return panelSessionTTLWithLimits(sess, now, panelSessionIdle, panelSessionAbsolute)
}

func panelSessionExpired(sess panelSession, now time.Time) bool {
	return panelSessionExpiredWithLimits(sess, now, panelSessionIdle, panelSessionAbsolute)
}

func (s *Server) panelIdleAndAbsolute(ctx context.Context, role Role, userID int64) (time.Duration, time.Duration) {
	if role != RoleAdmin {
		return panelSessionIdle, panelSessionAbsolute
	}
	if s == nil || s.repo == nil {
		return panelSessionIdle, panelSessionAbsolute
	}
	cfg, err := s.loadAdminProfileSettings(ctx, userID)
	if err != nil {
		return panelSessionIdle, panelSessionAbsolute
	}
	if cfg.LogoutNever {
		return adminLogoutNeverDuration, adminLogoutNeverDuration
	}
	idle := time.Duration(clampAdminLogoutTimeoutMinutes(cfg.LogoutTimeoutMinutes)) * time.Minute
	absolute := panelSessionAbsolute
	if idle > absolute {
		absolute = idle
	}
	return idle, absolute
}

func (s *Server) panelSessionTTLFor(ctx context.Context, role Role, sess panelSession, now time.Time) time.Duration {
	idle, absolute := s.panelIdleAndAbsolute(ctx, role, sess.UserID)
	return panelSessionTTLWithLimits(sess, now, idle, absolute)
}

func (s *Server) panelSessionExpiredFor(ctx context.Context, role Role, sess panelSession, now time.Time) bool {
	idle, absolute := s.panelIdleAndAbsolute(ctx, role, sess.UserID)
	return panelSessionExpiredWithLimits(sess, now, idle, absolute)
}

func (s *Server) panelCookieMaxAge(ctx context.Context, role Role, userID int64) int {
	_, absolute := s.panelIdleAndAbsolute(ctx, role, userID)
	sec := int(absolute.Seconds())
	if sec < 1 {
		return int(panelSessionAbsolute.Seconds())
	}
	return sec
}

func panelRoleLimited(role Role) bool {
	return role == RoleReseller || role == RoleSubreseller
}

func panelCurrentKey(userID int64) string {
	return panelCurrentPrefix + strconv.FormatInt(userID, 10)
}

func (s *Server) limitedSessionRedis() *redis.Client {
	store, ok := s.panelSessions.(*redisPanelSessions)
	if !ok || store == nil || store.rdb == nil {
		return nil
	}
	return store.rdb
}

func (s *Server) publishLivePanelSession(ctx context.Context, user RequestUser, id string, sess panelSession) error {
	if s.panelSessions == nil || strings.TrimSpace(id) == "" {
		return errors.New("panel session store unavailable")
	}
	sess.CurrentBound = panelRoleLimited(user.Role)
	ttl := s.panelSessionTTLFor(ctx, user.Role, sess, panelNow())
	rdb := s.limitedSessionRedis()
	if rdb == nil || !sess.CurrentBound {
		return s.panelSessions.Save(ctx, id, sess, ttl)
	}
	raw, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	_, err = rdb.Eval(ctx, panelClaimScript, []string{panelSessionKeyPrefix + id, panelCurrentKey(user.ID)}, raw, ttl.Milliseconds(), id, panelSessionKeyPrefix).Result()
	return err
}

func (s *Server) adoptLegacyPanelSession(ctx context.Context, sess panelSession, sessionID string) (int, error) {
	rdb := s.limitedSessionRedis()
	if rdb == nil {
		return 1, nil
	}
	ttl := panelSessionTTL(sess, panelNow())
	code, err := rdb.Eval(ctx, panelAdoptScript, []string{panelSessionKeyPrefix + sessionID, panelCurrentKey(sess.UserID)}, sessionID, ttl.Milliseconds()).Int()
	return code, err
}

func (s *Server) refreshPanelSession(ctx context.Context, role Role, sessionID string, sess panelSession) error {
	if s.panelSessions == nil {
		return errors.New("panel session store unavailable")
	}
	if !panelRoleLimited(role) || s.limitedSessionRedis() == nil {
		return s.panelSessions.Save(ctx, sessionID, sess, s.panelSessionTTLFor(ctx, role, sess, panelNow()))
	}
	if !sess.CurrentBound {
		code, err := s.adoptLegacyPanelSession(ctx, sess, sessionID)
		if err != nil {
			return err
		}
		if code == 0 {
			return errPanelSessionNotCurrent
		}
		sess.CurrentBound = true
		s.retireOtherPanelSessions(ctx, sess.UserID, sessionID)
	}
	raw, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	ttl := s.panelSessionTTLFor(ctx, role, sess, panelNow())
	code, err := s.limitedSessionRedis().Eval(ctx, panelRefreshScript, []string{panelSessionKeyPrefix + sessionID, panelCurrentKey(sess.UserID)}, sessionID, ttl.Milliseconds(), raw).Int()
	if err != nil {
		return err
	}
	if code != 1 {
		return errPanelSessionNotCurrent
	}
	return nil
}

func (s *Server) dropPanelSession(ctx context.Context, role Role, sess panelSession, sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	if role == "" && sess.CurrentBound {
		role = RoleReseller
	}
	rdb := s.limitedSessionRedis()
	if panelRoleLimited(role) && rdb != nil {
		ttl := s.panelSessionTTLFor(ctx, role, sess, panelNow())
		_, _ = rdb.Eval(ctx, panelLogoutScript, []string{panelSessionKeyPrefix + sessionID, panelCurrentKey(sess.UserID)}, sessionID, ttl.Milliseconds()).Result()
		return
	}
	if s.panelSessions != nil {
		_ = s.panelSessions.Delete(ctx, sessionID)
	}
}

// retireOtherPanelSessions removes sibling panel sessions for one user.
// It reads only kalyx:panel:sess:* and ignores keys whose payload is not that user's session.
func (s *Server) retireOtherPanelSessions(ctx context.Context, userID int64, keepID string) {
	rdb := s.limitedSessionRedis()
	if rdb == nil || userID <= 0 || strings.TrimSpace(keepID) == "" {
		return
	}
	var cursor uint64
	for {
		keys, next, err := rdb.Scan(ctx, cursor, panelSessionKeyPrefix+"*", 100).Result()
		if err != nil {
			return
		}
		for _, key := range keys {
			id := strings.TrimPrefix(key, panelSessionKeyPrefix)
			if id == "" || id == keepID {
				continue
			}
			current, err := rdb.Get(ctx, panelCurrentKey(userID)).Result()
			if err != nil || current != keepID {
				return
			}
			raw, err := rdb.Get(ctx, key).Bytes()
			if err != nil {
				continue
			}
			var other panelSession
			if json.Unmarshal(raw, &other) != nil || other.UserID != userID {
				continue
			}
			code, err := rdb.Eval(ctx, panelRetireScript, []string{key, panelCurrentKey(userID)}, keepID).Int()
			if err != nil || code == 0 {
				return
			}
		}
		cursor = next
		if cursor == 0 {
			break
		}
	}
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
		CurrentBound:       panelRoleLimited(user.Role),
	}
	stale, err := sessionMatchesTelegramPolicy(s, ctx, user, sess)
	if err != nil {
		return "", "", err
	}
	if stale {
		return "", "", errTelegramPolicyChanged
	}
	if err := s.publishLivePanelSession(ctx, user, id, sess); err != nil {
		return "", "", err
	}
	stale, err = sessionMatchesTelegramPolicy(s, ctx, user, sess)
	if err != nil || stale {
		s.dropPanelSession(ctx, user.Role, sess, id)
		if err != nil {
			return "", "", err
		}
		return "", "", errTelegramPolicyChanged
	}
	return id, panelCSRFToken(id, secret), nil
}

func (s *Server) setPanelSessionCookies(w http.ResponseWriter, sessionID, csrfToken string, maxAge int) {
	if maxAge < 1 {
		maxAge = int(panelSessionAbsolute.Seconds())
	}
	http.SetCookie(w, &http.Cookie{
		Name:     panelSessionCookie,
		Value:    sessionID,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     panelCSRFCookie,
		Value:    csrfToken,
		Path:     "/",
		MaxAge:   maxAge,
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
		if user.Role == RoleAdmin {
			if cookie, err := r.Cookie(panelSessionCookie); err == nil {
				csrf := s.currentPanelCSRF(r)
				if csrf != "" {
					s.setPanelSessionCookies(w, cookie.Value, csrf, s.panelCookieMaxAge(r.Context(), user.Role, user.ID))
				}
			}
		}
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
	if errors.Is(err, errPanelSessionNotFound) {
		return RequestUser{}, http.StatusUnauthorized, false
	}
	if err != nil {
		return RequestUser{}, http.StatusServiceUnavailable, false
	}
	now := panelNow()
	principal, err := loadPanelPrincipal(s, r.Context(), sess.UserID)
	if err != nil {
		s.dropPanelSession(r.Context(), Role(""), sess, sessionID)
		return RequestUser{}, http.StatusUnauthorized, false
	}
	role := Role(strings.ToUpper(strings.TrimSpace(principal.Role)))
	if s.panelSessionExpiredFor(r.Context(), role, sess, now) {
		s.dropPanelSession(r.Context(), role, sess, sessionID)
		return RequestUser{}, http.StatusUnauthorized, false
	}
	if !panelPrincipalActive(principal) || principal.SessionVersion != sess.SessionVersion {
		s.dropPanelSession(r.Context(), role, sess, sessionID)
		return RequestUser{}, http.StatusUnauthorized, false
	}
	if !isValidRole(string(role)) {
		return RequestUser{}, http.StatusForbidden, false
	}
	currentUser := RequestUser{ID: principal.ID, Role: role, OwnerResellerID: principal.OwnerResellerID}
	// Policy is checked as the request enters. A handler that has already passed
	// this point keeps running if the policy changes; its next request is rejected.
	stale, err := sessionMatchesTelegramPolicy(s, r.Context(), currentUser, sess)
	if err != nil {
		return RequestUser{}, http.StatusServiceUnavailable, false
	}
	if stale {
		s.dropPanelSession(r.Context(), role, sess, sessionID)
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
	if err := s.refreshPanelSession(r.Context(), role, sessionID, sess); err != nil {
		if errors.Is(err, errPanelSessionNotCurrent) {
			return RequestUser{}, http.StatusUnauthorized, false
		}
		if panelRoleLimited(role) && s.limitedSessionRedis() != nil {
			return RequestUser{}, http.StatusServiceUnavailable, false
		}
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

func panelTelegramID(raw json.RawMessage) string {
	text := strings.TrimSpace(string(raw))
	text = strings.Trim(text, `"`)
	if text == "" || text == "null" {
		return ""
	}
	return text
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
		Username   string          `json:"username"`
		Password   string          `json:"password"`
		TelegramID json.RawMessage `json:"telegram_id"`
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
	s.startPanelAuthentication(w, r, user, authUser, panelTelegramID(req.TelegramID))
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
			role := Role("")
			if s.repo != nil {
				if principal, err := s.repo.GetPanelPrincipal(r.Context(), sess.UserID); err == nil {
					role = Role(strings.ToUpper(strings.TrimSpace(principal.Role)))
				}
			}
			s.dropPanelSession(r.Context(), role, sess, sessionID)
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
