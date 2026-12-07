package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/security"
	"kalyx/internal/storage"

	goredis "github.com/redis/go-redis/v9"
)

const (
	telegramPendingPrefix     = "kalyx:panel:pending:"
	telegramEnrollPrefix      = "kalyx:panel:enroll:"
	telegramUpdatePrefix      = "kalyx:panel:tg:update:"
	telegramShellBootstrap    = "kalyx:panel:shell:bootstrap"
	telegramShellRebind       = "kalyx:panel:shell:rebind"
	panelRecoveryStagedPrefix = "kalyx:panel:recovery-staged:"
	telegramOTPTTL            = 60 * time.Second
	telegramPendingTTL        = 10 * time.Minute
	telegramShellTTL          = 15 * time.Minute
	telegramWebhookOverlap    = 45 * time.Second
	telegramWebhookMaxBody    = 64 * 1024
	telegramOTPAttempts       = 3
	telegramOTPResends        = 3
	telegramRequirementNone   = "none"
	telegramRequirementOTP    = "otp"
	telegramRequirementEnroll = "enroll"
)

const telegramConsumeOTPScript = `
local used = redis.call('HGET', KEYS[1], 'otp_used')
if used == '1' then return -4 end
local stored = redis.call('HGET', KEYS[1], 'otp_hash')
if not stored or stored == false then return -1 end
local exp = tonumber(redis.call('HGET', KEYS[1], 'otp_exp') or '0')
if exp < tonumber(ARGV[2]) then return -2 end
if stored == ARGV[1] then
  redis.call('HSET', KEYS[1], 'otp_used', '1')
  redis.call('HDEL', KEYS[1], 'otp_hash')
  return 1
end
local attempts = tonumber(redis.call('HGET', KEYS[1], 'attempts') or '0') - 1
if attempts <= 0 then
  redis.call('DEL', KEYS[1])
  return -3
end
redis.call('HSET', KEYS[1], 'attempts', tostring(attempts))
return 0
`

const telegramConsumeShellScript = `
local stored = redis.call('HGET', KEYS[1], 'code_hash')
if not stored or stored == false then return '0' end
local exp = tonumber(redis.call('HGET', KEYS[1], 'exp') or '0')
if exp < tonumber(ARGV[2]) then
  redis.call('DEL', KEYS[1])
  return '-1'
end
if stored ~= ARGV[1] then return '0' end
local userID = redis.call('HGET', KEYS[1], 'user_id')
if userID ~= ARGV[3] then return '0' end
local version = redis.call('HGET', KEYS[1], 'session_version')
if not version or version == false or version == '' then
  redis.call('DEL', KEYS[1])
  return '-2'
end
redis.call('DEL', KEYS[1])
return userID .. '|' .. version
`

var errTelegramPolicyChanged = errors.New("telegram policy changed")

type telegramSender interface {
	SendMessage(ctx context.Context, token string, chatID int64, text string) error
	SetWebhook(ctx context.Context, token, webhookURL, secret string) error
}

type httpTelegramSender struct {
	client *http.Client
}

const telegramSendAttempts = 2
const telegramHTTPTimeout = 12 * time.Second

var telegramAPIBase = "https://api.telegram.org"

func newTelegramHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{
		Timeout: telegramHTTPTimeout,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if strings.HasPrefix(network, "tcp") {
					conn, err := dialer.DialContext(ctx, "tcp4", addr)
					if err == nil {
						return conn, nil
					}
					return dialer.DialContext(ctx, "tcp6", addr)
				}
				return dialer.DialContext(ctx, network, addr)
			},
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 8 * time.Second,
			IdleConnTimeout:       90 * time.Second,
		},
	}
}

func telegramBotURL(token, method string) string {
	return strings.TrimRight(telegramAPIBase, "/") + "/bot" + token + "/" + method
}

func telegramRetryable(err error, status int) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	switch status {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return err != nil
}

func (h *httpTelegramSender) postForm(ctx context.Context, token, method string, form url.Values, failMsg string) error {
	if h == nil || h.client == nil {
		return errors.New(failMsg)
	}
	var last error
	for attempt := 1; attempt <= telegramSendAttempts; attempt++ {
		status, err := h.postFormOnce(ctx, token, method, form)
		if err == nil && status < 300 {
			return nil
		}
		if err != nil {
			last = err
		} else {
			last = errors.New(failMsg)
		}
		if attempt == telegramSendAttempts || !telegramRetryable(err, status) {
			return last
		}
	}
	return last
}

func (h *httpTelegramSender) postFormOnce(ctx context.Context, token, method string, form url.Values) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, telegramBotURL(token, method), strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := h.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

func (h *httpTelegramSender) SendMessage(ctx context.Context, token string, chatID int64, text string) error {
	form := url.Values{}
	form.Set("chat_id", strconv.FormatInt(chatID, 10))
	form.Set("text", text)
	return h.postForm(ctx, token, "sendMessage", form, "telegram send failed")
}

func (h *httpTelegramSender) SetWebhook(ctx context.Context, token, webhookURL, secret string) error {
	form := url.Values{}
	form.Set("url", webhookURL)
	form.Set("secret_token", secret)
	form.Set("allowed_updates", `["message"]`)
	return h.postForm(ctx, token, "setWebhook", form, "telegram webhook failed")
}

func writePanelTelegramUnavailable(w http.ResponseWriter) {
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "telegram unavailable"})
}

var sendTelegram telegramSender = &httpTelegramSender{client: newTelegramHTTPClient()}

func telegramRequirement(globalEnabled bool, role, rolePolicy string, bound bool) string {
	role = strings.ToUpper(strings.TrimSpace(role))
	if !globalEnabled || (role != string(RoleAdmin) && role != string(RoleReseller) && role != string(RoleSubreseller)) {
		return telegramRequirementNone
	}
	if role == string(RoleAdmin) {
		if bound {
			return telegramRequirementOTP
		}
		return telegramRequirementEnroll
	}
	switch strings.ToUpper(strings.TrimSpace(rolePolicy)) {
	case storage.TelegramPolicyRequired:
		if bound {
			return telegramRequirementOTP
		}
		return telegramRequirementEnroll
	case storage.TelegramPolicyOptional:
		if bound {
			return telegramRequirementOTP
		}
		return telegramRequirementNone
	default:
		return telegramRequirementNone
	}
}

func (s *Server) startPanelAuthentication(w http.ResponseWriter, r *http.Request, user RequestUser, authUser storage.AuthUser, telegramID string) {
	if s.panelLoginLimited(r, authUser.Username) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	requirement := telegramRequirementNone
	var policy storage.TelegramPolicy
	bound := false
	if s.repo != nil {
		var err error
		policy, err = s.repo.GetTelegramPolicy(r.Context())
		if err != nil {
			http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
			return
		}
		bound, _, err = s.repo.TelegramBinding(r.Context(), user.ID)
		if err != nil {
			http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
			return
		}
		rolePolicy := ""
		if user.Role == RoleReseller {
			rolePolicy = policy.ResellerPolicy
		} else if user.Role == RoleSubreseller {
			rolePolicy = policy.SubresellerPolicy
		}
		requirement = telegramRequirement(policy.GlobalEnabled, string(user.Role), rolePolicy, bound)
	}
	forcedChat := int64(0)
	if s.repo != nil && (user.Role == RoleReseller || user.Role == RoleSubreseller) {
		enabled, chatID, err := s.repo.ResellerTelegramLogin(r.Context(), user.ID)
		if err != nil {
			http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
			return
		}
		if enabled {
			typed, parseErr := strconv.ParseInt(strings.TrimSpace(telegramID), 10, 64)
			if parseErr != nil || typed <= 0 || chatID <= 0 || typed != chatID {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			forcedChat = chatID
			requirement = telegramRequirementOTP
		}
	}
	if user.Role == RoleAdmin && requirement == telegramRequirementOTP {
		chatID, err := strconv.ParseInt(strings.TrimSpace(telegramID), 10, 64)
		if err != nil || chatID <= 0 || s.repo == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		allowed, err := s.repo.AdminTelegramAllowed(r.Context(), user.ID, chatID)
		if err != nil {
			http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
			return
		}
		if !allowed {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		forcedChat = chatID
	}
	if user.Role == RoleAdmin && requirement == telegramRequirementEnroll {
		s.finishPanelLogin(w, r, user, authUser)
		return
	}
	if requirement == telegramRequirementNone {
		s.finishPanelLogin(w, r, user, authUser)
		return
	}
	if s.gatewayRedis == nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	pendingID, err := newPanelSessionID()
	if err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	fields := map[string]string{
		"user_id":         strconv.FormatInt(user.ID, 10),
		"username":        authUser.Username,
		"role":            string(user.Role),
		"owner":           strconv.FormatInt(user.OwnerResellerID, 10),
		"session_version": strconv.FormatInt(authUser.SessionVersion, 10),
		"purpose":         requirement,
		"epoch_global":    strconv.FormatInt(policy.EpochGlobal, 10),
		"epoch_role":      strconv.FormatInt(roleEpochFor(user.Role, policy), 10),
		"attempts":        strconv.Itoa(telegramOTPAttempts),
		"resends":         strconv.Itoa(telegramOTPResends),
		"otp_used":        "0",
	}
	if forcedChat > 0 {
		fields["chat_id"] = strconv.FormatInt(forcedChat, 10)
	}
	payload := map[string]any{
		"status":        requirement + "_required",
		"pending_token": pendingID,
		"expires_in":    int(telegramPendingTTL.Seconds()),
	}
	if requirement == telegramRequirementEnroll {
		code, hash, err := newEnrollCode()
		if err != nil {
			http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
			return
		}
		fields["enroll_hash"] = hash
		if err := s.gatewayRedis.Set(r.Context(), telegramEnrollPrefix+hash, pendingID, telegramPendingTTL).Err(); err != nil {
			http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
			return
		}
		payload["status"] = "enrollment_required"
		payload["enroll_code"] = code
	}
	if err := s.savePending(r.Context(), pendingID, fields); err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	if requirement == telegramRequirementOTP {
		if err := s.sendPendingOTP(r.Context(), pendingID); err != nil {
			_ = s.gatewayRedis.Del(r.Context(), telegramPendingPrefix+pendingID).Err()
			writePanelTelegramUnavailable(w)
			return
		}
		payload["status"] = "otp_required"
		payload["expires_in"] = int(telegramOTPTTL.Seconds())
	}
	writeJSON(w, http.StatusOK, payload)
}

func roleEpochFor(role Role, policy storage.TelegramPolicy) int64 {
	switch role {
	case RoleReseller:
		return policy.EpochReseller
	case RoleSubreseller:
		return policy.EpochSubreseller
	default:
		return 0
	}
}

func (s *Server) finishPanelLogin(w http.ResponseWriter, r *http.Request, user RequestUser, authUser storage.AuthUser) {
	sessionID, csrfToken, err := s.issuePanelSession(r.Context(), user, authUser.SessionVersion)
	if err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	s.clearPanelLoginLimit(r, authUser.Username)
	s.setPanelSessionCookies(w, sessionID, csrfToken, s.panelCookieMaxAge(r.Context(), user.Role, user.ID))
	s.recordPanelLogin(r, user, authUser.Username)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "session",
		"csrf_token": csrfToken,
		"user": map[string]any{
			"id":                user.ID,
			"username":          authUser.Username,
			"role":              user.Role,
			"owner_reseller_id": user.OwnerResellerID,
		},
	})
}

func (s *Server) savePending(ctx context.Context, id string, fields map[string]string) error {
	key := telegramPendingPrefix + id
	args := make([]any, 0, len(fields)*2)
	for field, value := range fields {
		args = append(args, field, value)
	}
	if err := s.gatewayRedis.HSet(ctx, key, args...).Err(); err != nil {
		return err
	}
	return s.gatewayRedis.Expire(ctx, key, telegramPendingTTL).Err()
}

func (s *Server) pendingFields(ctx context.Context, id string) (map[string]string, error) {
	fields, err := s.gatewayRedis.HGetAll(ctx, telegramPendingPrefix+id).Result()
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return nil, errPanelSessionNotFound
	}
	return fields, nil
}

func (s *Server) sendPendingOTP(ctx context.Context, pendingID string) error {
	fields, err := s.pendingFields(ctx, pendingID)
	if err != nil {
		return err
	}
	if chatID, _ := strconv.ParseInt(fields["chat_id"], 10, 64); chatID > 0 {
		return s.storeAndSendOTP(ctx, pendingID, chatID)
	}
	userID, _ := strconv.ParseInt(fields["user_id"], 10, 64)
	chatID, bound, err := s.repo.TelegramChatID(ctx, userID)
	if err != nil || !bound || chatID == 0 {
		return errors.New("telegram chat missing")
	}
	return s.storeAndSendOTP(ctx, pendingID, chatID)
}

func (s *Server) storeAndSendOTP(ctx context.Context, pendingID string, chatID int64) error {
	code, err := newTelegramOTP()
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(code))
	hash := hex.EncodeToString(sum[:])
	key := telegramPendingPrefix + pendingID
	exp := panelNow().Add(telegramOTPTTL).Unix()
	if err := s.gatewayRedis.HSet(ctx, key, "otp_hash", hash, "otp_exp", exp, "otp_used", "0", "chat_id", chatID).Err(); err != nil {
		return err
	}
	token, err := s.telegramBotToken(ctx)
	if err != nil {
		return err
	}
	if err := sendTelegram.SendMessage(ctx, token, chatID, "Kalyx code: "+code); err != nil {
		log.Printf("telegram otp delivery failed")
		return err
	}
	return nil
}

func newTelegramOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func newEnrollCode() (string, string, error) {
	buf := make([]byte, 5)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	code := strings.ToUpper(hex.EncodeToString(buf))
	sum := sha256.Sum256([]byte(code))
	return code, hex.EncodeToString(sum[:]), nil
}

func (s *Server) handlePanelOTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !panelOriginAllowed(r, s.cfg.PublicDomain, s.cfg.UIPort) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		PendingToken string `json:"pending_token"`
		Code         string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if s.gatewayRedis == nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	if fields, err := s.pendingFields(r.Context(), strings.TrimSpace(req.PendingToken)); err != nil || s.pendingStillCurrent(r.Context(), fields) != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(req.Code)))
	result, err := s.gatewayRedis.Eval(r.Context(), telegramConsumeOTPScript, []string{telegramPendingPrefix + strings.TrimSpace(req.PendingToken)}, hex.EncodeToString(sum[:]), panelNow().Unix()).Int()
	if err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	if result != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	fields, err := s.pendingFields(r.Context(), strings.TrimSpace(req.PendingToken))
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := s.pendingStillCurrent(r.Context(), fields); err != nil {
		_ = s.gatewayRedis.Del(r.Context(), telegramPendingPrefix+strings.TrimSpace(req.PendingToken)).Err()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	user, authUser, err := userFromPending(fields)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if fields["purpose"] == telegramRequirementEnroll || fields["purpose"] == "rebind" {
		chatID, _ := strconv.ParseInt(fields["chat_id"], 10, 64)
		if chatID == 0 || s.repo == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		generation, err := s.repo.BindTelegram(r.Context(), user.ID, chatID)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = generation
		s.auditTelegram(r, user.ID, "TELEGRAM_BOUND", authUser.Username)
	}
	sessionID, csrfToken, err := s.issuePanelSession(r.Context(), user, authUser.SessionVersion)
	if err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = s.gatewayRedis.Del(r.Context(), telegramPendingPrefix+strings.TrimSpace(req.PendingToken)).Err()
	s.setPanelSessionCookies(w, sessionID, csrfToken, s.panelCookieMaxAge(r.Context(), user.Role, user.ID))
	s.recordPanelLogin(r, user, authUser.Username)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "session",
		"csrf_token": csrfToken,
		"user": map[string]any{
			"id": user.ID, "username": authUser.Username, "role": user.Role, "owner_reseller_id": user.OwnerResellerID,
		},
	})
}

func (s *Server) handlePanelOTPResend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !panelOriginAllowed(r, s.cfg.PublicDomain, s.cfg.UIPort) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		PendingToken string `json:"pending_token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	fields, err := s.pendingFields(r.Context(), strings.TrimSpace(req.PendingToken))
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	resends, _ := strconv.Atoi(fields["resends"])
	if resends <= 0 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	chatID, _ := strconv.ParseInt(fields["chat_id"], 10, 64)
	if chatID == 0 {
		if err := s.sendPendingOTP(r.Context(), strings.TrimSpace(req.PendingToken)); err != nil {
			writePanelTelegramUnavailable(w)
			return
		}
	} else if err := s.storeAndSendOTP(r.Context(), strings.TrimSpace(req.PendingToken), chatID); err != nil {
		writePanelTelegramUnavailable(w)
		return
	}
	_ = s.gatewayRedis.HSet(r.Context(), telegramPendingPrefix+strings.TrimSpace(req.PendingToken), "resends", resends-1, "attempts", telegramOTPAttempts).Err()
	writeJSON(w, http.StatusOK, map[string]any{"status": "resent", "expires_in": int(telegramOTPTTL.Seconds())})
}

func (s *Server) handlePanelRecovery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !panelOriginAllowed(r, s.cfg.PublicDomain, s.cfg.UIPort) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		PendingToken string `json:"pending_token"`
		Code         string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if s.gatewayRedis == nil || s.panelSessions == nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	fields, err := s.pendingFields(r.Context(), strings.TrimSpace(req.PendingToken))
	if err != nil || fields["purpose"] != telegramRequirementOTP {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if strings.ToUpper(strings.TrimSpace(fields["role"])) != string(RoleAdmin) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := s.pendingStillCurrent(r.Context(), fields); err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	user, authUser, err := userFromPending(fields)
	if err != nil || strings.TrimSpace(s.cfg.EncKey) == "" || s.repo == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var sessionID, csrfToken string
	err = s.repo.ConsumeRecoveryCode(r.Context(), user.ID, storage.RecoveryCodeHash(s.cfg.EncKey, req.Code), func() error {
		if err := s.pendingStillCurrent(r.Context(), fields); err != nil {
			return err
		}
		var stageErr error
		sessionID, csrfToken, stageErr = s.stagePanelSession(r.Context(), user, authUser.SessionVersion)
		return stageErr
	}, func() error {
		return s.pendingStillCurrent(r.Context(), fields)
	}, func() error {
		return s.publishRecoverySession(r.Context(), user, fields, sessionID)
	}, func() error {
		return s.discardStagedPanelSession(r.Context(), sessionID)
	})
	if err != nil {
		if errors.Is(err, storage.ErrRecoveryCodeInvalid) || errors.Is(err, errTelegramPolicyChanged) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = s.gatewayRedis.Del(r.Context(), telegramPendingPrefix+strings.TrimSpace(req.PendingToken)).Err()
	s.setPanelSessionCookies(w, sessionID, csrfToken, s.panelCookieMaxAge(r.Context(), user.Role, user.ID))
	s.recordPanelLogin(r, user, authUser.Username)
	s.auditTelegram(r, user.ID, "TELEGRAM_RECOVERY_USED", authUser.Username)
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "session", "csrf_token": csrfToken,
		"user": map[string]any{"id": user.ID, "username": authUser.Username, "role": user.Role, "owner_reseller_id": user.OwnerResellerID},
	})
}

func (s *Server) handlePanelTelegramRebind(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !panelOriginAllowed(r, s.cfg.PublicDomain, s.cfg.UIPort) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		PendingToken string `json:"pending_token"`
		Password     string `json:"password"`
		ShellToken   string `json:"shell_token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if s.gatewayRedis == nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	fields, err := s.pendingFields(r.Context(), strings.TrimSpace(req.PendingToken))
	if err != nil || fields["purpose"] != telegramRequirementOTP {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	authUser, err := authenticatePanelUser(s, r.Context(), fields["username"], req.Password)
	if err != nil || strconv.FormatInt(authUser.ID, 10) != fields["user_id"] {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if strings.ToUpper(authUser.Role) != string(RoleAdmin) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := s.consumeShellToken(r.Context(), telegramShellRebind, req.ShellToken, authUser.ID); err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	code, hash, err := newEnrollCode()
	if err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := s.gatewayRedis.Set(r.Context(), telegramEnrollPrefix+hash, strings.TrimSpace(req.PendingToken), telegramPendingTTL).Err(); err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := s.gatewayRedis.HSet(r.Context(), telegramPendingPrefix+strings.TrimSpace(req.PendingToken), "purpose", "rebind", "enroll_hash", hash, "otp_used", "0").Err(); err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = s.gatewayRedis.HDel(r.Context(), telegramPendingPrefix+strings.TrimSpace(req.PendingToken), "otp_hash").Err()
	s.auditTelegram(r, authUser.ID, "TELEGRAM_SHELL_REBIND_ACCEPTED", authUser.Username)
	writeJSON(w, http.StatusOK, map[string]any{"status": "rebind_required", "enroll_code": code})
}

func (s *Server) handleTelegramWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.gatewayRedis == nil || s.repo == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if !s.webhookSecretAccepted(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !s.telegramRateAllows(r) {
		w.WriteHeader(http.StatusOK)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, telegramWebhookMaxBody))
	if err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	var update struct {
		UpdateID int64 `json:"update_id"`
		Message  *struct {
			Text string `json:"text"`
			Chat struct {
				ID   int64  `json:"id"`
				Type string `json:"type"`
			} `json:"chat"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &update); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	claimed, err := s.gatewayRedis.SetNX(r.Context(), telegramUpdatePrefix+strconv.FormatInt(update.UpdateID, 10), "1", 24*time.Hour).Result()
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if !claimed || update.Message == nil || update.Message.Chat.Type != "private" {
		w.WriteHeader(http.StatusOK)
		return
	}
	code := enrollCodeFromText(update.Message.Text)
	if code == "" {
		s.replyTelegramID(r.Context(), update.Message.Chat.ID)
		w.WriteHeader(http.StatusOK)
		return
	}
	sum := sha256.Sum256([]byte(code))
	pendingID, err := s.gatewayRedis.Get(r.Context(), telegramEnrollPrefix+hex.EncodeToString(sum[:])).Result()
	if err != nil {
		w.WriteHeader(http.StatusOK)
		return
	}
	if err := s.storeAndSendOTP(r.Context(), pendingID, update.Message.Chat.ID); err != nil {
		log.Printf("telegram enroll delivery failed")
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) replyTelegramID(ctx context.Context, chatID int64) {
	if chatID <= 0 || s.repo == nil {
		return
	}
	token, err := s.telegramBotToken(ctx)
	if err != nil {
		return
	}
	_ = sendTelegram.SendMessage(ctx, token, chatID, "Kalyx ID: "+strconv.FormatInt(chatID, 10))
}

func enrollCodeFromText(text string) string {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) < 2 || !strings.HasPrefix(strings.ToLower(fields[0]), "/start") {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(fields[1]))
}

func (s *Server) handleAdminTelegramStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, _ := userFromContext(r.Context())
	if user.Role != RoleAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	policy, err := s.repo.GetTelegramPolicy(r.Context())
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	bot, err := s.repo.GetTelegramBot(r.Context())
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	accounts, err := s.repo.ListTelegramAccounts(r.Context())
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	adminID, _, _ := s.repo.SoleAdmin(r.Context())
	recovery, _ := s.repo.CountUnusedRecoveryCodes(r.Context(), adminID)
	bound, _, _ := s.repo.TelegramBinding(r.Context(), adminID)
	destinations, err := s.repo.ListAdminTelegramDestinations(r.Context(), adminID)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	destinationItems := make([]map[string]any, 0, len(destinations))
	for _, destination := range destinations {
		destinationItems = append(destinationItems, map[string]any{
			"telegram_id": strconv.FormatInt(destination.TelegramUserID, 10),
			"label":       destination.Label,
		})
	}
	items := make([]map[string]any, 0, len(accounts))
	for _, account := range accounts {
		telegramID := ""
		if account.TelegramUserID > 0 {
			telegramID = strconv.FormatInt(account.TelegramUserID, 10)
		}
		items = append(items, map[string]any{
			"id": account.ID, "username": account.Username, "role": account.Role, "status": account.Status, "bound": account.Bound,
			"telegram_id": telegramID, "otp_enabled": account.OTPEnabled,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"global_enabled": policy.GlobalEnabled, "reseller_policy": policy.ResellerPolicy, "subreseller_policy": policy.SubresellerPolicy,
		"bot_configured": bot.TokenCiphertext != "", "bot_username": bot.BotUsername,
		"admin_bound": bound, "admin_recovery_codes": recovery, "accounts": items,
		"destinations": destinationItems,
	})
}

func (s *Server) handleAdminTelegramBot(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	if r.Method != http.MethodPost || user.Role != RoleAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		Token    string `json:"token"`
		Username string `json:"username"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || strings.TrimSpace(req.Token) == "" {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(s.cfg.EncKey) == "" {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	current, _ := s.repo.GetTelegramBot(r.Context())
	secret, err := newPanelSessionID()
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	tokenCipher, err := security.EncryptString(strings.TrimSpace(req.Token), s.cfg.EncKey)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	secretCipher, err := security.EncryptString(secret, s.cfg.EncKey)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	until := panelNow().Add(telegramWebhookOverlap)
	next := storage.TelegramBotRecord{
		TokenCiphertext: tokenCipher, BotUsername: strings.TrimPrefix(strings.TrimSpace(req.Username), "@"),
		WebhookSecretCiphertext: secretCipher, PreviousSecretCiphertext: current.WebhookSecretCiphertext, PreviousSecretUntil: &until,
	}
	if err := s.repo.SaveTelegramBot(r.Context(), next); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := sendTelegram.SetWebhook(r.Context(), strings.TrimSpace(req.Token), s.telegramWebhookURL(r), secret); err != nil {
		_ = s.repo.SaveTelegramBot(r.Context(), current)
		log.Printf("telegram webhook rotation failed")
		writePanelTelegramUnavailable(w)
		return
	}
	s.auditTelegram(r, user.ID, "TELEGRAM_BOT_CONFIGURED", "")
	writeJSON(w, http.StatusOK, map[string]any{"status": "configured"})
}

func (s *Server) handleAdminTelegramPolicy(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	if r.Method != http.MethodPost || user.Role != RoleAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		GlobalEnabled     bool   `json:"global_enabled"`
		ResellerPolicy    string `json:"reseller_policy"`
		SubresellerPolicy string `json:"subreseller_policy"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	req.ResellerPolicy = normalizeTelegramPolicy(req.ResellerPolicy)
	req.SubresellerPolicy = normalizeTelegramPolicy(req.SubresellerPolicy)
	if req.GlobalEnabled {
		adminID, _, err := s.repo.SoleAdmin(r.Context())
		bound, _, bindErr := s.repo.TelegramBinding(r.Context(), adminID)
		recovery, countErr := s.repo.CountUnusedRecoveryCodes(r.Context(), adminID)
		if err != nil || bindErr != nil || countErr != nil || !bound || recovery < 1 {
			http.Error(w, "admin telegram enrollment incomplete", http.StatusConflict)
			return
		}
	}
	policy, err := s.repo.SaveTelegramPolicy(r.Context(), req.GlobalEnabled, req.ResellerPolicy, req.SubresellerPolicy)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	s.auditTelegram(r, user.ID, "TELEGRAM_POLICY_CHANGED", "")
	writeJSON(w, http.StatusOK, map[string]any{
		"global_enabled": policy.GlobalEnabled, "reseller_policy": policy.ResellerPolicy, "subreseller_policy": policy.SubresellerPolicy,
	})
}

func (s *Server) handleAdminTelegramDestinationAdd(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	if r.Method != http.MethodPost || user.Role != RoleAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		TelegramID string `json:"telegram_id"`
		Label      string `json:"label"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	chatID, err := strconv.ParseInt(strings.TrimSpace(req.TelegramID), 10, 64)
	label := strings.TrimSpace(req.Label)
	if err != nil || chatID <= 0 || len([]rune(label)) > 40 {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if err := s.repo.AddAdminTelegramDestination(r.Context(), user.ID, chatID, label); err != nil {
		if errors.Is(err, storage.ErrTelegramTaken) {
			http.Error(w, "conflict", http.StatusConflict)
			return
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	token, err := s.telegramBotToken(r.Context())
	if err != nil || sendTelegram.SendMessage(r.Context(), token, chatID, "Kalyx: acest telefon poate primi codurile de administrator.") != nil {
		_ = s.repo.RemoveAdminTelegramDestination(r.Context(), user.ID, chatID)
		writePanelTelegramUnavailable(w)
		return
	}
	s.auditTelegram(r, user.ID, "TELEGRAM_ADMIN_DESTINATION_ADDED", "")
	writeJSON(w, http.StatusOK, map[string]any{"status": "added"})
}

func (s *Server) handleAdminTelegramDestinationRemove(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	if r.Method != http.MethodPost || user.Role != RoleAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		TelegramID string `json:"telegram_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	chatID, err := strconv.ParseInt(strings.TrimSpace(req.TelegramID), 10, 64)
	if err != nil || chatID <= 0 {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	policy, err := s.repo.GetTelegramPolicy(r.Context())
	count, countErr := s.repo.CountAdminTelegramDestinations(r.Context(), user.ID)
	if err != nil || countErr != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if policy.GlobalEnabled && count <= 1 {
		http.Error(w, "conflict", http.StatusConflict)
		return
	}
	if err := s.repo.RemoveAdminTelegramDestination(r.Context(), user.ID, chatID); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	s.auditTelegram(r, user.ID, "TELEGRAM_ADMIN_DESTINATION_REMOVED", "")
	writeJSON(w, http.StatusOK, map[string]any{"status": "removed"})
}

func (s *Server) handleAdminTelegramEnrollStart(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	if r.Method != http.MethodPost || user.Role != RoleAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		Password      string `json:"password"`
		BootstrapCode string `json:"bootstrap_code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	policy, err := s.repo.GetTelegramPolicy(r.Context())
	bound, _, bindErr := s.repo.TelegramBinding(r.Context(), user.ID)
	if err != nil || bindErr != nil || policy.GlobalEnabled || bound {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	principal, err := loadPanelPrincipal(s, r.Context(), user.ID)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if _, err := authenticatePanelUser(s, r.Context(), principal.Username, req.Password); err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := s.consumeShellToken(r.Context(), telegramShellBootstrap, req.BootstrapCode, user.ID); err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.writeEnrollChallenge(w, r, user, principal.Username, principal.SessionVersion, "enroll")
}

func (s *Server) handleAccountTelegramStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, _ := userFromContext(r.Context())
	policy, err := s.repo.GetTelegramPolicy(r.Context())
	bound, _, bindErr := s.repo.TelegramBinding(r.Context(), user.ID)
	if err != nil || bindErr != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	rolePolicy := storage.TelegramPolicyOff
	if user.Role == RoleReseller {
		rolePolicy = policy.ResellerPolicy
	} else if user.Role == RoleSubreseller {
		rolePolicy = policy.SubresellerPolicy
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"global_enabled": policy.GlobalEnabled,
		"role_policy":    rolePolicy,
		"bound":          bound,
	})
}

func (s *Server) handleAccountTelegramEnrollStart(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	if r.Method != http.MethodPost || (user.Role != RoleReseller && user.Role != RoleSubreseller) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	policy, err := s.repo.GetTelegramPolicy(r.Context())
	bound, _, bindErr := s.repo.TelegramBinding(r.Context(), user.ID)
	rolePolicy := policy.ResellerPolicy
	if user.Role == RoleSubreseller {
		rolePolicy = policy.SubresellerPolicy
	}
	if err != nil || bindErr != nil || !policy.GlobalEnabled || rolePolicy == storage.TelegramPolicyOff || bound {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	principal, err := loadPanelPrincipal(s, r.Context(), user.ID)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.writeEnrollChallenge(w, r, user, principal.Username, principal.SessionVersion, "enroll")
}

func (s *Server) writeEnrollChallenge(w http.ResponseWriter, r *http.Request, user RequestUser, username string, sessionVersion int64, purpose string) {
	if s.gatewayRedis == nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	pendingID, err := newPanelSessionID()
	if err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	code, hash, err := newEnrollCode()
	if err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	policy, _ := s.repo.GetTelegramPolicy(r.Context())
	fields := map[string]string{
		"user_id": strconv.FormatInt(user.ID, 10), "username": username, "role": string(user.Role),
		"owner": strconv.FormatInt(user.OwnerResellerID, 10), "session_version": strconv.FormatInt(sessionVersion, 10),
		"purpose": purpose, "epoch_global": strconv.FormatInt(policy.EpochGlobal, 10), "epoch_role": strconv.FormatInt(roleEpochFor(user.Role, policy), 10),
		"attempts": strconv.Itoa(telegramOTPAttempts), "resends": strconv.Itoa(telegramOTPResends), "otp_used": "0", "enroll_hash": hash,
	}
	if err := s.gatewayRedis.Set(r.Context(), telegramEnrollPrefix+hash, pendingID, telegramPendingTTL).Err(); err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := s.savePending(r.Context(), pendingID, fields); err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "enrollment_required", "pending_token": pendingID, "enroll_code": code})
}

func (s *Server) handleAdminTelegramRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	if r.Method != http.MethodPost || user.Role != RoleAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	bound, _, err := s.repo.TelegramBinding(r.Context(), user.ID)
	if err != nil || !bound || strings.TrimSpace(s.cfg.EncKey) == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	codes := make([]string, 0, 8)
	hashes := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		code, err := newRecoveryCode()
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		codes = append(codes, code)
		hashes = append(hashes, storage.RecoveryCodeHash(s.cfg.EncKey, code))
	}
	if err := s.repo.InsertRecoveryCodes(r.Context(), user.ID, hashes); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	s.auditTelegram(r, user.ID, "TELEGRAM_RECOVERY_ISSUED", "")
	writeJSON(w, http.StatusOK, map[string]any{"codes": codes})
}

func (s *Server) handleAdminResellerTelegramID(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	if r.Method != http.MethodPost || user.Role != RoleAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		UserID     int64  `json:"user_id"`
		TelegramID string `json:"telegram_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || req.UserID <= 0 {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	chatID, err := strconv.ParseInt(strings.TrimSpace(req.TelegramID), 10, 64)
	if err != nil || chatID <= 0 {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	previous, _, err := s.repo.TelegramChatID(r.Context(), req.UserID)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := s.repo.SetResellerTelegramID(r.Context(), req.UserID, chatID); err != nil {
		if errors.Is(err, storage.ErrTelegramTaken) {
			http.Error(w, "conflict", http.StatusConflict)
			return
		}
		if errors.Is(err, storage.ErrResellerTelegramOnly) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	token, err := s.telegramBotToken(r.Context())
	if err != nil || sendTelegram.SendMessage(r.Context(), token, chatID, "Kalyx: acest telefon este asociat contului.") != nil {
		_ = s.repo.RestoreResellerTelegramID(r.Context(), req.UserID, previous)
		writePanelTelegramUnavailable(w)
		return
	}
	s.auditTelegram(r, user.ID, "TELEGRAM_ACCOUNT_ID_SET", strconv.FormatInt(req.UserID, 10))
	writeJSON(w, http.StatusOK, map[string]any{"status": "saved"})
}

func (s *Server) handleAdminResellerTelegramEnabled(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	if r.Method != http.MethodPost || user.Role != RoleAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		UserID  int64 `json:"user_id"`
		Enabled bool  `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || req.UserID <= 0 {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if err := s.repo.SetResellerTelegramEnabled(r.Context(), req.UserID, req.Enabled); err != nil {
		if errors.Is(err, storage.ErrResellerTelegramIDRequired) {
			http.Error(w, "conflict", http.StatusConflict)
			return
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	s.auditTelegram(r, user.ID, "TELEGRAM_ACCOUNT_OTP_SET", strconv.FormatInt(req.UserID, 10))
	writeJSON(w, http.StatusOK, map[string]any{"status": "saved"})
}

func (s *Server) handleAdminTelegramReset(w http.ResponseWriter, r *http.Request) {
	user, _ := userFromContext(r.Context())
	if r.Method != http.MethodPost || user.Role != RoleAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		UserID int64 `json:"user_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || req.UserID <= 0 || req.UserID == user.ID {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if err := s.repo.ClearTelegramBinding(r.Context(), req.UserID); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	s.auditTelegram(r, user.ID, "TELEGRAM_RESET", strconv.FormatInt(req.UserID, 10))
	writeJSON(w, http.StatusOK, map[string]any{"status": "reset"})
}

func newRecoveryCode() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	buf := make([]byte, 12)
	for i := range buf {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		buf[i] = alphabet[n.Int64()]
	}
	return string(buf[:4]) + "-" + string(buf[4:8]) + "-" + string(buf[8:]), nil
}

func (s *Server) stagePanelSession(ctx context.Context, user RequestUser, sessionVersion int64) (string, string, error) {
	if s.gatewayRedis == nil {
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
	raw, err := json.Marshal(sess)
	if err != nil {
		return "", "", err
	}
	if err := s.gatewayRedis.Set(ctx, panelRecoveryStagedPrefix+id, raw, panelSessionTTL(sess, now)).Err(); err != nil {
		return "", "", err
	}
	return id, panelCSRFToken(id, secret), nil
}

func (s *Server) activateStagedPanelSession(ctx context.Context, user RequestUser, id string) error {
	if s.gatewayRedis == nil || s.panelSessions == nil || strings.TrimSpace(id) == "" {
		return errors.New("panel session store unavailable")
	}
	raw, err := s.gatewayRedis.Get(ctx, panelRecoveryStagedPrefix+id).Bytes()
	if err != nil {
		return err
	}
	var sess panelSession
	if err := json.Unmarshal(raw, &sess); err != nil {
		return err
	}
	if err := s.publishLivePanelSession(ctx, user, id, sess); err != nil {
		return err
	}
	if err := s.gatewayRedis.Del(ctx, panelRecoveryStagedPrefix+id).Err(); err != nil {
		s.dropPanelSession(ctx, user.Role, sess, id)
		return err
	}
	return nil
}

func (s *Server) publishRecoverySession(ctx context.Context, user RequestUser, fields map[string]string, sessionID string) error {
	if err := s.pendingStillCurrent(ctx, fields); err != nil {
		return err
	}
	if err := s.activateStagedPanelSession(ctx, user, sessionID); err != nil {
		return err
	}
	sess, err := s.panelSessions.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	stale, err := sessionMatchesTelegramPolicy(s, ctx, user, sess)
	if err != nil || stale {
		s.dropPanelSession(ctx, user.Role, sess, sessionID)
		if err != nil {
			return err
		}
		return errTelegramPolicyChanged
	}
	return nil
}

func (s *Server) discardStagedPanelSession(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" || s.gatewayRedis == nil {
		return nil
	}
	return s.gatewayRedis.Del(ctx, panelRecoveryStagedPrefix+id).Err()
}

func (s *Server) pendingStillCurrent(ctx context.Context, fields map[string]string) error {
	if s.repo == nil {
		return nil
	}
	userID, _ := strconv.ParseInt(fields["user_id"], 10, 64)
	principal, err := s.repo.GetPanelPrincipal(ctx, userID)
	if err != nil {
		return err
	}
	if !panelPrincipalActive(principal) {
		return errors.New("account inactive")
	}
	if strconv.FormatInt(principal.SessionVersion, 10) != fields["session_version"] {
		return errors.New("credentials changed")
	}
	gate, err := s.repo.TelegramSessionGate(ctx, userID, fields["role"])
	if err != nil {
		return err
	}
	if strconv.FormatInt(gate.EpochGlobal, 10) != fields["epoch_global"] {
		return errors.New("policy changed")
	}
	role := strings.ToUpper(fields["role"])
	if (role == string(RoleReseller) || role == string(RoleSubreseller)) && strconv.FormatInt(gate.EpochRole, 10) != fields["epoch_role"] {
		return errors.New("policy changed")
	}
	return nil
}

func userFromPending(fields map[string]string) (RequestUser, storage.AuthUser, error) {
	userID, err := strconv.ParseInt(fields["user_id"], 10, 64)
	if err != nil || userID <= 0 {
		return RequestUser{}, storage.AuthUser{}, errors.New("pending user")
	}
	owner, _ := strconv.ParseInt(fields["owner"], 10, 64)
	version, _ := strconv.ParseInt(fields["session_version"], 10, 64)
	role := strings.ToUpper(fields["role"])
	user := RequestUser{ID: userID, Role: Role(role), OwnerResellerID: owner}
	authUser := storage.AuthUser{ID: userID, Username: fields["username"], Role: role, OwnerResellerID: owner, SessionVersion: version}
	return user, authUser, nil
}

func (s *Server) telegramBotToken(ctx context.Context) (string, error) {
	record, err := s.repo.GetTelegramBot(ctx)
	if err != nil || record.TokenCiphertext == "" {
		return "", errors.New("telegram bot missing")
	}
	return security.DecryptString(record.TokenCiphertext, s.cfg.EncKey)
}

func (s *Server) webhookSecretAccepted(r *http.Request) bool {
	presented := strings.TrimSpace(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"))
	if presented == "" || s.repo == nil {
		return false
	}
	record, err := s.repo.GetTelegramBot(r.Context())
	if err != nil {
		return false
	}
	if secretMatches(presented, record.WebhookSecretCiphertext, s.cfg.EncKey) {
		return true
	}
	if webhookSecretWindowOpen(record, panelNow()) {
		return secretMatches(presented, record.PreviousSecretCiphertext, s.cfg.EncKey)
	}
	return false
}

func webhookSecretWindowOpen(record storage.TelegramBotRecord, now time.Time) bool {
	return record.PreviousSecretUntil != nil && now.Before(*record.PreviousSecretUntil)
}

func secretMatches(presented, ciphertext, encKey string) bool {
	if ciphertext == "" || encKey == "" {
		return false
	}
	plain, err := security.DecryptString(ciphertext, encKey)
	if err != nil {
		return false
	}
	return hmac.Equal([]byte(plain), []byte(presented))
}

func (s *Server) telegramWebhookURL(r *http.Request) string {
	scheme := "https"
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); forwarded != "" {
		scheme = strings.ToLower(strings.TrimSpace(strings.Split(forwarded, ",")[0]))
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		host = strings.TrimSpace(s.cfg.PublicDomain)
	}
	if port := strings.TrimSpace(s.cfg.UIPort); port != "" && port != "443" && port != "80" && !strings.Contains(host, ":") {
		host = host + ":" + port
	}
	return scheme + "://" + host + "/api/telegram/webhook"
}

func (s *Server) takeShellToken(ctx context.Context, key, token string, userID int64) (int64, int64, error) {
	if s.gatewayRedis == nil {
		return 0, 0, errors.New("shell token rejected")
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	value, err := s.gatewayRedis.Eval(ctx, telegramConsumeShellScript, []string{key}, hex.EncodeToString(sum[:]), panelNow().Unix(), strconv.FormatInt(userID, 10)).Text()
	if err != nil {
		return 0, 0, errors.New("shell token rejected")
	}
	switch value {
	case "0", "-1", "-2":
		return 0, 0, errors.New("shell token rejected")
	}
	parts := strings.Split(value, "|")
	if len(parts) != 2 {
		return 0, 0, errors.New("shell token rejected")
	}
	gotID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || gotID != userID {
		return 0, 0, errors.New("shell token rejected")
	}
	version, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, 0, errors.New("shell token rejected")
	}
	return gotID, version, nil
}

func (s *Server) consumeShellToken(ctx context.Context, key, token string, userID int64) error {
	if s.repo == nil {
		return errors.New("shell token rejected")
	}
	_, version, err := s.takeShellToken(ctx, key, token, userID)
	if err != nil {
		s.auditShell(ctx, userID, "rejected")
		return err
	}
	adminID, _, err := s.repo.SoleAdmin(ctx)
	if err != nil || adminID != userID {
		s.auditShell(ctx, userID, "admin")
		return errors.New("shell token rejected")
	}
	principal, err := s.repo.GetPanelPrincipal(ctx, userID)
	if err != nil || !panelPrincipalActive(principal) || principal.SessionVersion != version {
		reason := "inactive"
		if err == nil && panelPrincipalActive(principal) {
			reason = "version"
		}
		s.auditShell(ctx, userID, reason)
		return errors.New("shell token rejected")
	}
	return nil
}

func (s *Server) auditShell(ctx context.Context, userID int64, reason string) {
	if s.repo == nil || userID <= 0 {
		return
	}
	_ = s.repo.InsertAuditEvent(ctx, &userID, "TELEGRAM_SHELL_REJECTED", "user", "", "", "shell", map[string]any{"reason": reason})
}

func (s *Server) panelLoginLimited(r *http.Request, username string) bool {
	if s.gatewayRedis == nil {
		return false
	}
	key := "kalyx:panel:loginfail:" + strings.ToLower(strings.TrimSpace(username))
	count, err := s.gatewayRedis.Get(r.Context(), key).Int()
	return err == nil && count >= 10
}

func (s *Server) notePanelLoginFailure(r *http.Request, username string) {
	if s.gatewayRedis == nil {
		return
	}
	key := "kalyx:panel:loginfail:" + strings.ToLower(strings.TrimSpace(username))
	count, err := s.gatewayRedis.Incr(r.Context(), key).Result()
	if err == nil && count == 1 {
		_ = s.gatewayRedis.Expire(r.Context(), key, 15*time.Minute).Err()
	}
}

func (s *Server) clearPanelLoginLimit(r *http.Request, username string) {
	if s.gatewayRedis == nil {
		return
	}
	_ = s.gatewayRedis.Del(r.Context(), "kalyx:panel:loginfail:"+strings.ToLower(strings.TrimSpace(username))).Err()
}

func (s *Server) telegramRateAllows(r *http.Request) bool {
	key := "kalyx:panel:tg:rate:" + clientIP(r)
	count, err := s.gatewayRedis.Incr(r.Context(), key).Result()
	if err != nil {
		return false
	}
	if count == 1 {
		_ = s.gatewayRedis.Expire(r.Context(), key, time.Minute).Err()
	}
	return count <= 30
}

func (s *Server) auditTelegram(r *http.Request, userID int64, action, target string) {
	if s.repo == nil {
		return
	}
	_ = s.repo.InsertAuditEvent(r.Context(), &userID, action, "user", target, clientIP(r), r.UserAgent(), map[string]any{"action": action})
}

func normalizeTelegramPolicy(value string) string {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case storage.TelegramPolicyOptional:
		return storage.TelegramPolicyOptional
	case storage.TelegramPolicyRequired:
		return storage.TelegramPolicyRequired
	default:
		return storage.TelegramPolicyOff
	}
}

func RecoverAdminTelegram(ctx context.Context, repo *storage.Repository, username string) error {
	if repo == nil {
		return errors.New("shell store unavailable")
	}
	adminID, adminName, err := repo.SoleAdmin(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(username) == "" || !strings.EqualFold(strings.TrimSpace(username), adminName) {
		return errors.New("admin username mismatch")
	}
	principal, err := repo.GetPanelPrincipal(ctx, adminID)
	if err != nil {
		return err
	}
	if status := strings.ToUpper(strings.TrimSpace(principal.Status)); status != "" && status != "ACTIVE" {
		return errors.New("admin is not active")
	}
	if err := repo.ClearAdminTelegramAccess(ctx, adminID); err != nil {
		return err
	}
	_ = repo.InsertAuditEvent(ctx, &adminID, "TELEGRAM_ADMIN_RECOVERED", "user", adminName, "", "shell", map[string]any{"command": "telegram-recover"})
	return nil
}

func IssueTelegramShell(ctx context.Context, command string, repo *storage.Repository, rdb *goredis.Client, username string) (string, error) {
	if repo == nil || rdb == nil {
		return "", errors.New("shell store unavailable")
	}
	adminID, adminName, err := repo.SoleAdmin(ctx)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(username) == "" || !strings.EqualFold(strings.TrimSpace(username), adminName) {
		return "", errors.New("admin username mismatch")
	}
	principal, err := repo.GetPanelPrincipal(ctx, adminID)
	if err != nil {
		return "", err
	}
	if status := strings.ToUpper(strings.TrimSpace(principal.Status)); status != "" && status != "ACTIVE" {
		return "", errors.New("admin is not active")
	}
	policy, err := repo.GetTelegramPolicy(ctx)
	if err != nil {
		return "", err
	}
	bound, _, err := repo.TelegramBinding(ctx, adminID)
	if err != nil {
		return "", err
	}
	key := telegramShellBootstrap
	action := "TELEGRAM_BOOTSTRAP_ISSUED"
	if command == "telegram-rebind" {
		key = telegramShellRebind
		action = "TELEGRAM_SHELL_REBIND_ISSUED"
		if !policy.GlobalEnabled {
			return "", errors.New("shell rebind requires global telegram policy")
		}
	} else {
		if policy.GlobalEnabled || bound {
			return "", errors.New("bootstrap is only available before global telegram policy")
		}
	}
	code, err := newRecoveryCode()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(code))
	if err := rdb.HSet(ctx, key, "code_hash", hex.EncodeToString(sum[:]), "user_id", strconv.FormatInt(adminID, 10), "session_version", strconv.FormatInt(principal.SessionVersion, 10), "exp", panelNow().Add(telegramShellTTL).Unix()).Err(); err != nil {
		return "", err
	}
	if err := rdb.Expire(ctx, key, telegramShellTTL).Err(); err != nil {
		return "", err
	}
	_ = repo.InsertAuditEvent(ctx, &adminID, action, "user", adminName, "", "shell", map[string]any{"command": command})
	return code, nil
}

var loadTelegramEpochs = func(s *Server, ctx context.Context, user RequestUser) (int64, int64, int64, error) {
	if s == nil || s.repo == nil {
		return 0, 0, 0, nil
	}
	gate, err := s.repo.TelegramSessionGate(ctx, user.ID, string(user.Role))
	if err != nil {
		return 0, 0, 0, err
	}
	return gate.EpochGlobal, gate.EpochRole, gate.Generation, nil
}

// sessionMatchesTelegramPolicy reports a session stamped for an older policy.
// Authentication checks it once, when the request enters. Work already inside
// a handler is not interrupted; the following request deletes the session.
var sessionMatchesTelegramPolicy = func(s *Server, ctx context.Context, user RequestUser, sess panelSession) (bool, error) {
	global, roleEpoch, generation, err := loadTelegramEpochs(s, ctx, user)
	if err != nil {
		return false, err
	}
	if s == nil || s.repo == nil {
		return false, nil
	}
	if sess.PolicyEpochGlobal != global {
		return true, nil
	}
	if (user.Role == RoleReseller || user.Role == RoleSubreseller) && sess.PolicyEpochRole != roleEpoch {
		return true, nil
	}
	if sess.TelegramGeneration != generation {
		return true, nil
	}
	return false, nil
}
