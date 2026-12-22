package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kalyx/internal/buildinfo"
	"kalyx/internal/config"
	"kalyx/internal/edge"
	"kalyx/internal/sessionmanager"

	"github.com/golang-jwt/jwt/v5"
)

var (
	networkSampleMu   sync.Mutex
	networkPrevRxByte uint64
	networkPrevTxByte uint64
	networkPrevAt     time.Time
)

type desiredAutoStartStream struct {
	ID                     string                `json:"id"`
	SourceURL              string                `json:"source_url"`
	Sources                []desiredStreamSource `json:"sources,omitempty"`
	UserAgent              string                `json:"user_agent"`
	HTTPReferrer           string                `json:"http_referrer"`
	CustomHeaders          map[string]string     `json:"custom_headers_json"`
	FFmpegProfileID        string                `json:"ffmpeg_profile_id"`
	OnDemandIdleTimeoutSec int                   `json:"on_demand_idle_timeout_sec"`
	StreamType             string                `json:"stream_type"`
	BouquetType            string                `json:"bouquet_type"`
}

type desiredStreamSource struct {
	ID        int64  `json:"id"`
	SourceURL string `json:"source_url"`
	Priority  int    `json:"priority"`
}

type ffmpegProfileOption struct {
	ID      string `json:"id"`
	Arg     string `json:"arg"`
	Value   string `json:"value"`
	Enabled bool   `json:"enabled"`
	Phase   string `json:"phase"` // pre_input | post_input
}

type desiredFFmpegConfig struct {
	ProfileID    string                `json:"profile_id"`
	RestartNonce int64                 `json:"restart_nonce"`
	DebugLogs    bool                  `json:"debug_logs"`
	Options      []ffmpegProfileOption `json:"options"`
	Profiles     []struct {
		ID      string                `json:"id"`
		Options []ffmpegProfileOption `json:"options"`
	} `json:"profiles"`
}

type desiredWatchdogConfig struct {
	CheckEverySec            int    `json:"check_every_sec"`
	StaleAfterSec            int    `json:"stale_after_sec"`
	StartupGraceSec          int    `json:"startup_grace_sec"`
	HardRestartsBeforeSwitch int    `json:"hard_restarts_before_switch"`
	SoftRestartsBeforeSwitch int    `json:"soft_restarts_before_switch"`
	SourceCooldownSec        int    `json:"source_cooldown_sec"`
	BackoffStep1Sec          int    `json:"backoff_step1_sec"`
	BackoffStep2Sec          int    `json:"backoff_step2_sec"`
	BackoffStep3Sec          int    `json:"backoff_step3_sec"`
	BackoffMaxSec            int    `json:"backoff_max_sec"`
	ToxicAutoOnDemandEnabled bool   `json:"toxic_auto_on_demand_enabled"`
	ToxicErrorThreshold      int    `json:"toxic_error_threshold"`
	ToxicWindowSec           int    `json:"toxic_window_sec"`
	ToxicCooldownSec         int    `json:"toxic_cooldown_sec"`
	ToxicErrorNeedles        string `json:"toxic_error_needles"`
	PlayabilityProbeEnabled  bool   `json:"playability_probe_enabled"`
	PlayabilityEverySec      int    `json:"playability_every_sec"`
	PlayabilityTimeoutMs     int    `json:"playability_timeout_ms"`
	PlayabilityMaxAVSkewMs   int    `json:"playability_max_av_skew_ms"`
	SourceProbeEnabled       bool   `json:"source_probe_enabled"`
	SourceProbeEveryMin      int    `json:"source_probe_every_min"`
	SourceProbeTimeoutSec    int    `json:"source_probe_timeout_sec"`
	ApplyNonce               int64  `json:"apply_nonce"`
}

func defaultWatchdogConfig() desiredWatchdogConfig {
	return desiredWatchdogConfig{
		CheckEverySec:            10,
		StaleAfterSec:            20,
		StartupGraceSec:          45,
		HardRestartsBeforeSwitch: 1,
		SoftRestartsBeforeSwitch: 3,
		SourceCooldownSec:        60,
		BackoffStep1Sec:          20,
		BackoffStep2Sec:          60,
		BackoffStep3Sec:          120,
		BackoffMaxSec:            300,
		ToxicAutoOnDemandEnabled: true,
		ToxicErrorThreshold:      6,
		ToxicWindowSec:           180,
		ToxicCooldownSec:         300,
		ToxicErrorNeedles:        "http 404,404 not found,http 403,403 forbidden,could not write header,dimensions not set,invalid argument,missing stream_source_template",
		PlayabilityProbeEnabled:  true,
		PlayabilityEverySec:      90,
		PlayabilityTimeoutMs:     2000,
		PlayabilityMaxAVSkewMs:   800,
		SourceProbeEnabled:       true,
		SourceProbeEveryMin:      10,
		SourceProbeTimeoutSec:    45,
		ApplyNonce:               0,
	}
}

func normalizeWatchdogConfig(in desiredWatchdogConfig) desiredWatchdogConfig {
	out := in
	clamp := func(v, minV, maxV, defV int) int {
		if v <= 0 {
			v = defV
		}
		if v < minV {
			v = minV
		}
		if v > maxV {
			v = maxV
		}
		return v
	}
	out.CheckEverySec = clamp(out.CheckEverySec, 1, 120, 10)
	out.StaleAfterSec = clamp(out.StaleAfterSec, 5, 600, 20)
	out.StartupGraceSec = clamp(out.StartupGraceSec, 5, 300, 45)
	if out.HardRestartsBeforeSwitch < 0 {
		out.HardRestartsBeforeSwitch = 0
	}
	if out.HardRestartsBeforeSwitch > 10 {
		out.HardRestartsBeforeSwitch = 10
	}
	if out.SoftRestartsBeforeSwitch < 0 {
		out.SoftRestartsBeforeSwitch = 0
	}
	if out.SoftRestartsBeforeSwitch > 20 {
		out.SoftRestartsBeforeSwitch = 20
	}
	if out.SourceCooldownSec < 0 {
		out.SourceCooldownSec = 0
	}
	if out.SourceCooldownSec > 3600 {
		out.SourceCooldownSec = 3600
	}
	out.BackoffStep1Sec = clamp(out.BackoffStep1Sec, 1, 600, 20)
	out.BackoffStep2Sec = clamp(out.BackoffStep2Sec, 1, 1200, 60)
	out.BackoffStep3Sec = clamp(out.BackoffStep3Sec, 1, 1800, 120)
	out.BackoffMaxSec = clamp(out.BackoffMaxSec, 5, 3600, 300)
	if out.BackoffStep2Sec < out.BackoffStep1Sec {
		out.BackoffStep2Sec = out.BackoffStep1Sec
	}
	if out.BackoffStep3Sec < out.BackoffStep2Sec {
		out.BackoffStep3Sec = out.BackoffStep2Sec
	}
	if out.BackoffMaxSec < out.BackoffStep3Sec {
		out.BackoffMaxSec = out.BackoffStep3Sec
	}
	if out.ToxicErrorThreshold <= 0 {
		out.ToxicErrorThreshold = 6
	}
	if out.ToxicErrorThreshold < 2 {
		out.ToxicErrorThreshold = 2
	}
	if out.ToxicErrorThreshold > 100 {
		out.ToxicErrorThreshold = 100
	}
	if out.ToxicWindowSec <= 0 {
		out.ToxicWindowSec = 180
	}
	if out.ToxicWindowSec < 30 {
		out.ToxicWindowSec = 30
	}
	if out.ToxicWindowSec > 3600 {
		out.ToxicWindowSec = 3600
	}
	if out.ToxicCooldownSec <= 0 {
		out.ToxicCooldownSec = 300
	}
	if out.ToxicCooldownSec < 30 {
		out.ToxicCooldownSec = 30
	}
	if out.ToxicCooldownSec > 21600 {
		out.ToxicCooldownSec = 21600
	}
	if strings.TrimSpace(out.ToxicErrorNeedles) == "" {
		out.ToxicErrorNeedles = defaultWatchdogConfig().ToxicErrorNeedles
	}
	// Legacy configs without playability fields keep probe enabled by default.
	if in.PlayabilityEverySec <= 0 && in.PlayabilityTimeoutMs <= 0 && in.PlayabilityMaxAVSkewMs <= 0 {
		out.PlayabilityProbeEnabled = true
	}
	out.PlayabilityEverySec = clamp(out.PlayabilityEverySec, 60, 300, 90)
	out.PlayabilityTimeoutMs = clamp(out.PlayabilityTimeoutMs, 500, 8000, 2000)
	out.PlayabilityMaxAVSkewMs = clamp(out.PlayabilityMaxAVSkewMs, 200, 5000, 800)
	if in.SourceProbeEveryMin <= 0 && in.SourceProbeTimeoutSec <= 0 {
		out.SourceProbeEnabled = true
	}
	out.SourceProbeEveryMin = clamp(out.SourceProbeEveryMin, 1, 180, 10)
	out.SourceProbeTimeoutSec = clamp(out.SourceProbeTimeoutSec, 5, 60, 45)
	return out
}

func (cfg desiredWatchdogConfig) toxicNeedles() []string {
	raw := strings.TrimSpace(cfg.ToxicErrorNeedles)
	if raw == "" {
		raw = defaultWatchdogConfig().ToxicErrorNeedles
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '|'
	})
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		item := strings.ToLower(strings.TrimSpace(part))
		if item == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

func (cfg desiredWatchdogConfig) nextBackoffDuration(level int) time.Duration {
	cfg = normalizeWatchdogConfig(cfg)
	switch {
	case level <= 1:
		return time.Duration(cfg.BackoffStep1Sec) * time.Second
	case level == 2:
		return time.Duration(cfg.BackoffStep2Sec) * time.Second
	case level == 3:
		return time.Duration(cfg.BackoffStep3Sec) * time.Second
	default:
		return time.Duration(cfg.BackoffMaxSec) * time.Second
	}
}

type heartbeatDesired struct {
	Streams       []desiredAutoStartStream
	Catalog       []desiredAutoStartStream
	Archive       []desiredArchiveStream
	FFmpeg        desiredFFmpegConfig
	StreamMonitor desiredWatchdogConfig
	Watchdog      desiredWatchdogConfig
}

type liveSessionEntry struct {
	SessionID     string    `json:"session_id"`
	JWTSessionID  string    `json:"jwt_session_id,omitempty"`
	LineID        int64     `json:"line_id"`
	StreamID      string    `json:"stream_id"`
	ClientIP      string    `json:"client_ip"`
	UserAgent     string    `json:"user_agent"`
	ServedByLB    string    `json:"served_by_lb"`
	LastSeenAt    string    `json:"last_seen_at"`
	LastRequestAt time.Time `json:"-"`
	MaxConn       int       `json:"max_connections,omitempty"`
	Kind          string    `json:"kind,omitempty"`
}

type liveSessionTracker struct {
	mu     sync.RWMutex
	items  map[string]trackedLiveSession
	ttl    time.Duration
	lbName string
}

type trackedLiveSession struct {
	SessionID    string
	JWTSessionID string
	LineID       int64
	StreamID     string
	ClientIP     string
	UserAgent    string
	MaxConn      int
	Kind         string
	LastSeen     time.Time
	LastRequest  time.Time
}

func main() {
	if runPresenceDumpFromArgs(os.Args[1:]) {
		return
	}
	cfg := config.Load()
	log.Printf("kalyx-lb-agent started env=%s", cfg.Env)
	fastHTTPClient := &http.Client{Timeout: 5 * time.Second}
	fullHTTPClient := &http.Client{Timeout: 45 * time.Second}
	httpClient := fastHTTPClient
	streams := newStreamManager(cfg)
	archives := newArchiveManager(cfg.FFMPEGBin, cfg.FFMPEGArchiveRoot)
	// Keep enforcement strict while smoothing UI presence visibility.
	enforcementTTL := 15 * time.Second
	presenceTTL := 40 * time.Second
	authz := edge.NewPlaybackAuthorizerWithTTL(cfg.RedisAddr, enforcementTTL)
	lineActivity := newLineActivityClient(cfg)
	sessionManagerURL := resolveSessionManagerURL(cfg)
	sessionManagerToken := strings.TrimSpace(cfg.SessionManagerToken)
	if sessionManagerToken == "" {
		sessionManagerToken = strings.TrimSpace(cfg.InternalAPIToken)
	}
	sessionManagerTimeout := time.Duration(cfg.SessionManagerTimeoutMS) * time.Millisecond
	sessionClient := sessionmanager.NewClient(sessionManagerURL, sessionManagerToken, sessionManagerTimeout)
	defer authz.Close()
	var rejectedSessions atomic.Int64
	liveSessions := newLiveSessionTracker(presenceTTL, strings.TrimSpace(cfg.LBNodeName))
	playbackConns := newPlaybackConnRegistry()
	type sessionRefreshEntry struct {
		ActiveCount  int
		RefreshUntil time.Time
	}
	type smKeepaliveEntry struct {
		RefreshUntil time.Time
	}
	type deniedSessionEntry struct {
		Until  time.Time
		Reason string
	}
	var sessionRefreshMu sync.Mutex
	sessionRefreshCache := map[string]sessionRefreshEntry{}
	smKeepaliveCache := map[string]smKeepaliveEntry{}
	deniedSessionCache := map[string]deniedSessionEntry{}
	sessionRefreshWindow := 2 * time.Second
	deniedSessionWindow := 2 * time.Second
	isDeniedSession := func(sessionKey string) (string, bool) {
		sessionKey = strings.TrimSpace(sessionKey)
		if sessionKey == "" {
			return "", false
		}
		now := time.Now()
		sessionRefreshMu.Lock()
		defer sessionRefreshMu.Unlock()
		entry, ok := deniedSessionCache[sessionKey]
		if !ok {
			return "", false
		}
		if now.After(entry.Until) {
			delete(deniedSessionCache, sessionKey)
			return "", false
		}
		return strings.TrimSpace(entry.Reason), true
	}
	setDeniedSession := func(sessionKey string, lineID int64, reason string) {
		sessionKey = strings.TrimSpace(sessionKey)
		if sessionKey == "" {
			return
		}
		if strings.TrimSpace(reason) == "" {
			reason = "max connections reached"
		}
		denyKeys := []string{sessionKey}
		// Overflow kill_slot uses the live presence key. Also deny the JWT
		// session so /auth and TS checks fail. Do not alias JWT deny back to
		// the live key: the same device may already hold a newer token.
		if item, ok := liveSessions.Lookup(sessionKey); ok {
			if sid := strings.TrimSpace(item.JWTSessionID); sid != "" {
				denyKeys = append(denyKeys, sid)
			}
		} else if item, ok := liveSessions.LookupByJWT(sessionKey); ok {
			if live := strings.TrimSpace(item.SessionID); live != "" {
				denyKeys = append(denyKeys, live)
			}
			if sid := strings.TrimSpace(item.JWTSessionID); sid != "" {
				denyKeys = append(denyKeys, sid)
			}
		}
		denyKeys = uniqueTrimmedStrings(denyKeys)
		until := time.Now().Add(deniedSessionWindow)
		sessionRefreshMu.Lock()
		for _, key := range denyKeys {
			delete(sessionRefreshCache, key)
			delete(smKeepaliveCache, key)
			deniedSessionCache[key] = deniedSessionEntry{
				Until:  until,
				Reason: strings.TrimSpace(reason),
			}
		}
		sessionRefreshMu.Unlock()
		killed := playbackConns.Kill(denyKeys...)
		if killed > 0 {
			log.Printf("playback drop line_id=%d keys=%v conns=%d reason=%s", lineID, denyKeys, killed, strings.TrimSpace(reason))
		}
		go func(line int64, keys []string) {
			cctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
			defer cancel()
			for _, sid := range keys {
				_ = authz.DropSessionLease(cctx, line, sid)
			}
		}(lineID, denyKeys)
	}
	clearDeniedSession := func(sessionKey string) {
		sessionKey = strings.TrimSpace(sessionKey)
		if sessionKey == "" {
			return
		}
		sessionRefreshMu.Lock()
		delete(deniedSessionCache, sessionKey)
		sessionRefreshMu.Unlock()
	}
	refreshSessionKeepalive := func(claims jwt.MapClaims, tokenString, clientIP, userAgent string) {
		cacheKey := buildSessionID(claims, tokenString, clientIP, userAgent)
		now := time.Now()
		if strings.TrimSpace(cacheKey) != "" {
			sessionRefreshMu.Lock()
			if hit, ok := smKeepaliveCache[cacheKey]; ok && now.Before(hit.RefreshUntil) {
				sessionRefreshMu.Unlock()
				return
			}
			sessionRefreshMu.Unlock()
		}
		if !(cfg.SessionManagerEnabled && sessionClient != nil && sessionClient.Enabled()) {
			return
		}
		lineID, ok := lineIDFromClaims(claims)
		if !ok || lineID <= 0 {
			return
		}
		maxConn := readIntClaimOrDefault(claims, "max_connections", 1)
		if maxConn <= 0 {
			maxConn = 1
		}
		smInput := sessionmanager.OpenOrRefreshInput{
			LineID:         lineID,
			StreamID:       streamIDFromClaims(claims),
			SessionID:      cacheKey,
			ClientIP:       strings.TrimSpace(clientIP),
			UserAgent:      strings.TrimSpace(userAgent),
			LBID:           strings.TrimSpace(cfg.LBID),
			MaxConnections: maxConn,
			TTL:            enforcementTTL,
		}
		go func(sessionKey string) {
			cctx, cancel := context.WithTimeout(context.Background(), sessionManagerTimeout)
			defer cancel()
			smResult, smErr := sessionClient.OpenOrRefresh(cctx, smInput)
			if smErr != nil {
				if cfg.SessionManagerShadow {
					log.Printf("session-manager keepalive error line_id=%d err=%v", lineID, smErr)
				}
				return
			}
			if !smResult.Allowed {
				reason := strings.TrimSpace(smResult.Reason)
				if reason == "" {
					reason = "max connections reached"
				}
				setDeniedSession(sessionKey, lineID, reason)
				return
			}
			for _, dropped := range smResult.DroppedSessionIDs {
				setDeniedSession(dropped, lineID, "overflow_trim")
			}
			clearDeniedSession(sessionKey)
			sessionRefreshMu.Lock()
			smKeepaliveCache[sessionKey] = smKeepaliveEntry{RefreshUntil: time.Now().Add(sessionRefreshWindow)}
			sessionRefreshMu.Unlock()
		}(cacheKey)
	}

	enforceLocalLease := func(ctx context.Context, claims jwt.MapClaims, tokenString, clientIP, userAgent string) (int, error) {
		cacheKey := buildSessionID(claims, tokenString, clientIP, userAgent)
		liveKey := buildLiveSessionKey(claims, clientIP, userAgent)
		for _, key := range []string{cacheKey, liveKey} {
			if reason, denied := isDeniedSession(key); denied {
				if strings.TrimSpace(reason) == "" {
					reason = "max connections exceeded"
				}
				return 0, errors.New(strings.TrimSpace(reason))
			}
		}
		now := time.Now()
		if strings.TrimSpace(cacheKey) != "" {
			sessionRefreshMu.Lock()
			if hit, ok := sessionRefreshCache[cacheKey]; ok && now.Before(hit.RefreshUntil) {
				sessionRefreshMu.Unlock()
				return hit.ActiveCount, nil
			}
			sessionRefreshMu.Unlock()
		}
		active := 1
		var err error
		if cfg.SessionManagerEnabled && sessionClient != nil && sessionClient.Enabled() {
			lineID, ok := lineIDFromClaims(claims)
			if !ok || lineID <= 0 {
				return 0, errors.New("invalid line_id")
			}
			maxConn := readIntClaimOrDefault(claims, "max_connections", 1)
			if maxConn <= 0 {
				maxConn = 1
			}
			cctx, cancel := context.WithTimeout(ctx, sessionManagerTimeout)
			smResult, smErr := sessionClient.OpenOrRefresh(cctx, sessionmanager.OpenOrRefreshInput{
				LineID:         lineID,
				StreamID:       streamIDFromClaims(claims),
				SessionID:      cacheKey,
				ClientIP:       strings.TrimSpace(clientIP),
				UserAgent:      strings.TrimSpace(userAgent),
				LBID:           strings.TrimSpace(cfg.LBID),
				MaxConnections: maxConn,
				TTL:            enforcementTTL,
			})
			cancel()
			if smErr != nil {
				if cfg.SessionManagerShadow {
					log.Printf("session-manager enforce error line_id=%d err=%v", lineID, smErr)
				}
				err = authz.TouchSessionLease(ctx, claims, tokenString, clientIP, userAgent)
			} else if !smResult.Allowed {
				reason := strings.TrimSpace(smResult.Reason)
				if reason == "" {
					reason = "max connections reached"
				}
				setDeniedSession(cacheKey, lineID, reason)
				return 0, errors.New(reason)
			} else {
				if smResult.ActiveCount > 0 {
					active = smResult.ActiveCount
				}
				for _, dropped := range smResult.DroppedSessionIDs {
					setDeniedSession(dropped, lineID, "overflow_trim")
				}
				err = authz.TouchSessionLease(ctx, claims, tokenString, clientIP, userAgent)
			}
		} else {
			active, err = authz.Enforce(ctx, claims, tokenString, clientIP, userAgent)
		}
		if err == nil && strings.TrimSpace(cacheKey) != "" {
			clearDeniedSession(cacheKey)
			clearDeniedSession(liveKey)
			sessionRefreshMu.Lock()
			sessionRefreshCache[cacheKey] = sessionRefreshEntry{
				ActiveCount:  active,
				RefreshUntil: time.Now().Add(sessionRefreshWindow),
			}
			sessionRefreshMu.Unlock()
		}
		return active, err
	}

	bindPlaybackConn := func(w http.ResponseWriter, r *http.Request, claims jwt.MapClaims, tokenString, clientIP, userAgent string) (*http.Request, uint64, func()) {
		ctx, cancel := context.WithCancel(r.Context())
		jwtSID := buildSessionID(claims, tokenString, clientIP, userAgent)
		liveKey := buildLiveSessionKey(claims, clientIP, userAgent)
		lineID, _ := lineIDFromClaims(claims)
		id := playbackConns.Register(jwtSID, liveKey, lineID, clientIP, func() {
			cancel()
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now())
		})
		return r.WithContext(ctx), id, func() {
			released := playbackConns.Release(id)
			cancel()
			if released.LiveKeyIdle {
				liveSessions.Remove(released.LiveKey)
			}
			if !released.CloseSession || sessionClient == nil || !sessionClient.Enabled() {
				return
			}
			go func(lineID int64, sessionID string) {
				cctx, closeCancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
				_, _ = sessionClient.CloseSession(cctx, lineID, sessionID)
				closeCancel()
				if authz != nil {
					dropCtx, dropCancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
					_ = authz.DropSessionLease(dropCtx, lineID, sessionID)
					dropCancel()
				}
			}(released.LineID, released.JWTSessionID)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/auth", func(w http.ResponseWriter, r *http.Request) {
		originalURI := r.Header.Get("X-Original-URI")
		if originalURI == "" {
			originalURI = r.URL.Query().Get("uri")
		}
		token := extractJWTFromURI(originalURI)
		if token == "" {
			log.Printf("auth reject: missing token uri=%q ip=%q ua=%q", originalURI, requestClientIP(r), r.UserAgent())
			http.Error(w, "missing token", http.StatusUnauthorized)
			return
		}
		clientIP := requestClientIP(r)
		claims, err := validatePlaybackJWT(token, cfg.JWTSignKey)
		if err != nil {
			// Allow seamless long watching sessions: if JWT is expired but the same
			// playback session is already active, continue and refresh its lease.
			if errors.Is(err, jwt.ErrTokenExpired) {
				expiredClaims, parseErr := parsePlaybackJWTAllowExpired(token, cfg.JWTSignKey)
				if parseErr != nil {
					log.Printf("auth reject: invalid expired token parse uri=%q ip=%q err=%v", originalURI, clientIP, parseErr)
					http.Error(w, "invalid token", http.StatusUnauthorized)
					return
				}
				active, activeErr := authz.HasActiveSession(r.Context(), expiredClaims, token, clientIP, r.UserAgent())
				if activeErr != nil || !active {
					log.Printf("auth reject: token expired uri=%q ip=%q active=%v err=%v", originalURI, clientIP, active, activeErr)
					http.Error(w, "token expired", http.StatusUnauthorized)
					return
				}
				claims = expiredClaims
			} else {
				log.Printf("auth reject: invalid token uri=%q ip=%q err=%v", originalURI, clientIP, err)
				http.Error(w, "invalid token", http.StatusUnauthorized)
				return
			}
		}
		_, streamID := extractJWTAndStreamIDFromURI(originalURI)
		if !hasRequiredClaims(claims, streamID) {
			log.Printf("auth reject: invalid claims uri=%q ip=%q stream_id_path=%q stream_id_claim=%q line_id=%v", originalURI, clientIP, streamID, streamIDFromClaims(claims), claims["line_id"])
			rejectedSessions.Add(1)
			http.Error(w, "invalid claims", http.StatusForbidden)
			return
		}
		if !userAgentMatchesClaim(claims, r.UserAgent()) {
			log.Printf("auth reject: user-agent mismatch uri=%q ip=%q", originalURI, clientIP)
			rejectedSessions.Add(1)
			http.Error(w, "user-agent locked", http.StatusForbidden)
			return
		}
		if lbClaim, _ := claims["lb_id"].(string); strings.TrimSpace(lbClaim) != "" {
			claim := strings.TrimSpace(lbClaim)
			localID := strings.TrimSpace(cfg.LBID)
			localName := strings.TrimSpace(cfg.LBNodeName)
			// Enforce lb affinity only when this LB advertises at least one stable identifier.
			if localID != "" || localName != "" {
				idMatch := localID != "" && claim == localID
				nameMatch := localName != "" && strings.EqualFold(claim, localName)
				if !idMatch && !nameMatch {
					log.Printf("auth reject: token lb mismatch claim=%q local_id=%q local_name=%q", claim, localID, localName)
					rejectedSessions.Add(1)
					http.Error(w, "token lb mismatch", http.StatusForbidden)
					return
				}
			}
		}
		revoked, err := authz.IsRevoked(r.Context(), claims, token)
		if err != nil {
			http.Error(w, "auth backend unavailable", http.StatusServiceUnavailable)
			return
		}
		if revoked {
			log.Printf("auth reject: token revoked uri=%q ip=%q", originalURI, clientIP)
			rejectedSessions.Add(1)
			http.Error(w, "token revoked", http.StatusForbidden)
			return
		}
		_, _, assetPath := extractPlaybackPathParts(originalURI)
		uriPathLower := strings.ToLower(strings.SplitN(strings.TrimSpace(originalURI), "?", 2)[0])
		isLiveSegment := strings.HasSuffix(strings.ToLower(strings.TrimSpace(assetPath)), ".ts") &&
			strings.Contains(uriPathLower, "/live/")
		assetLower := strings.ToLower(strings.TrimSpace(assetPath))
		shouldRefreshSession := assetLower == "" ||
			strings.HasSuffix(assetLower, ".m3u8") ||
			isLiveSegment ||
			strings.HasSuffix(assetLower, ".mp4") ||
			strings.HasSuffix(assetLower, ".mkv") ||
			assetLower == "film" ||
			assetLower == "series" ||
			assetLower == "stream" ||
			assetLower == "radio"
		if shouldRefreshSession {
			if _, err := enforceLocalLease(r.Context(), claims, token, clientIP, r.UserAgent()); err != nil {
				log.Printf("auth reject: max connections uri=%q ip=%q err=%v", originalURI, clientIP, err)
				rejectedSessions.Add(1)
				http.Error(w, "max connections reached", http.StatusTooManyRequests)
				return
			}
			refreshSessionKeepalive(claims, token, clientIP, r.UserAgent())
		}
		if streamID != "" {
			if !streams.IsDirectPlaybackStream(streamID) {
				if err := streams.Touch(streamID, claims); err != nil {
					http.Error(w, "stream backend unavailable", http.StatusServiceUnavailable)
					return
				}
			}
		}
		if lineActivity != nil {
			if lineID, ok := lineIDFromClaims(claims); ok && lineID > 0 {
				lineActivity.Touch(lineID, streamIDFromClaims(claims), clientIP, r.UserAgent(), strings.TrimSpace(cfg.LBNodeName))
			}
		}
		if lineID, ok := lineIDFromClaims(claims); ok && lineID > 0 {
			maxConn := readIntClaimOrDefault(claims, "max_connections", 1)
			liveSessions.TouchAdmission(
				buildLiveSessionKey(claims, clientIP, r.UserAgent()),
				lineID,
				streamIDFromClaims(claims),
				clientIP,
				r.UserAgent(),
				buildSessionID(claims, token, clientIP, r.UserAgent()),
				maxConn,
				sessionKindLive,
			)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/archive/", func(w http.ResponseWriter, r *http.Request) {
		token, streamID, startUnix, durationSec, ok := parseArchivePath(r.URL.Path)
		if !ok {
			http.Error(w, "invalid archive path", http.StatusBadRequest)
			return
		}
		if _, err := validatePlaybackJWT(token, cfg.JWTSignKey); err != nil {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
		archives.Serve(w, streamID, startUnix, durationSec)
	})
	mux.HandleFunc("/archive-file/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) < 3 {
			http.Error(w, "invalid archive file", http.StatusBadRequest)
			return
		}
		archives.ServeFile(w, parts[1], parts[2])
	})
	mux.HandleFunc("/live/", func(w http.ResponseWriter, r *http.Request) {
		token, streamIDFromPath, asset := extractPlaybackPathParts(r.URL.Path)
		if token == "" || strings.TrimSpace(asset) == "" {
			http.Error(w, "invalid live path", http.StatusBadRequest)
			return
		}
		claims, err := validatePlaybackJWT(token, cfg.JWTSignKey)
		if err != nil {
			// Mirror /auth behavior: keep already-active sessions alive even after
			// JWT exp, otherwise segment/playlist serving freezes around token TTL.
			if errors.Is(err, jwt.ErrTokenExpired) {
				clientIP := requestClientIP(r)
				expiredClaims, parseErr := parsePlaybackJWTAllowExpired(token, cfg.JWTSignKey)
				if parseErr != nil {
					http.Error(w, "invalid token", http.StatusUnauthorized)
					return
				}
				active, activeErr := authz.HasActiveSession(r.Context(), expiredClaims, token, clientIP, r.UserAgent())
				if activeErr != nil || !active {
					http.Error(w, "token expired", http.StatusUnauthorized)
					return
				}
				claims = expiredClaims
			} else {
				http.Error(w, "invalid token", http.StatusUnauthorized)
				return
			}
		}
		streamIDClaim := streamIDFromClaims(claims)
		if streamIDClaim == "" {
			http.Error(w, "invalid claims", http.StatusForbidden)
			return
		}
		if streamIDFromPath != "" && streamIDFromPath != streamIDClaim {
			http.Error(w, "stream mismatch", http.StatusForbidden)
			return
		}
		if !userAgentMatchesClaim(claims, r.UserAgent()) {
			http.Error(w, "user-agent locked", http.StatusForbidden)
			return
		}
		clientIP := requestClientIP(r)
		lineID, _ := lineIDFromClaims(claims)
		claimStreamID := streamIDFromClaims(claims)
		r, playbackID, unbindPlayback := bindPlaybackConn(w, r, claims, token, clientIP, r.UserAgent())
		defer unbindPlayback()
		markLongLivedPlayback := func() {
			if r.Method != http.MethodHead {
				playbackConns.MarkLongLived(playbackID)
			}
		}
		enforceLease := func() error {
			_, enforceErr := enforceLocalLease(r.Context(), claims, token, clientIP, r.UserAgent())
			if enforceErr == nil && lineActivity != nil && lineID > 0 {
				lineActivity.Touch(lineID, claimStreamID, clientIP, r.UserAgent(), strings.TrimSpace(cfg.LBNodeName))
			}
			if enforceErr == nil && lineID > 0 {
				maxConn := readIntClaimOrDefault(claims, "max_connections", 1)
				liveSessions.TouchAdmission(
					buildLiveSessionKey(claims, clientIP, r.UserAgent()),
					lineID,
					claimStreamID,
					clientIP,
					r.UserAgent(),
					buildSessionID(claims, token, clientIP, r.UserAgent()),
					maxConn,
					sessionKindLive,
				)
			}
			if enforceErr == nil {
				refreshSessionKeepalive(claims, token, clientIP, r.UserAgent())
				if !streams.IsDirectPlaybackStream(claimStreamID) {
					if touchErr := streams.Touch(claimStreamID, claims); touchErr != nil {
						return touchErr
					}
				}
			}
			return enforceErr
		}
		// NOTE: /live is fronted by Nginx auth_request -> /auth, which already
		// enforces gateway policy, revocation and active-session constraints for
		// each request. Keep /live minimal to reduce per-request latency.

		asset = strings.TrimSpace(filepath.Base(asset))
		if asset == "" || asset == "." || asset == ".." {
			http.Error(w, "invalid asset", http.StatusBadRequest)
			return
		}
		asset = normalizeLivePlaybackAsset(asset, streamIDClaim)
		if directSource, ok := streams.ResolveDirectPlaybackSource(streamIDClaim); ok {
			if strings.HasSuffix(strings.ToLower(asset), ".m3u8") {
				ext := preferredDirectAssetExt(directSource)
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, "/live/"+token+"/"+streamIDClaim+ext, http.StatusFound)
				return
			}
			if isDirectMediaAsset(asset) {
				markLongLivedPlayback()
				if serveDirectPlaybackSource(w, r, directSource, enforceLease) {
					return
				}
				http.Error(w, "stream unavailable", http.StatusBadGateway)
				return
			}
		}
		if upstream, relayOK := streams.RelayUpstream(streamIDClaim); relayOK {
			if strings.EqualFold(asset, streamIDClaim+".ts") || isDirectMediaAsset(asset) {
				markLongLivedPlayback()
			}
			if err := streams.ServeRelay(w, r, streamIDClaim, asset, upstream, enforceLease); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("cascade relay failed stream_id=%s asset=%s err=%v", streamIDClaim, asset, err)
			}
			return
		}
		if !streams.IsDirectPlaybackStream(streamIDClaim) {
			_ = streams.Touch(streamIDClaim, claims)
		}
		streamDir := filepath.Join(cfg.FFMPEGOutputRoot, streamIDClaim)
		target := filepath.Join(streamDir, asset)
		if strings.HasSuffix(strings.ToLower(asset), ".m3u8") {
			target = filepath.Join(streamDir, "index.m3u8")
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			// On-demand first play on foreign LBs: probe + first HLS segment
			// routinely exceeds 8s. Match /cluster-live so the player does not
			// get 404 while ffmpeg is still starting.
			deadline := time.Now().Add(25 * time.Second)
			for {
				if _, err := os.Stat(target); err == nil {
					break
				}
				if time.Now().After(deadline) {
					http.Error(w, "stream not ready", http.StatusNotFound)
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
		} else if strings.HasSuffix(asset, ".ts") {
			if strings.EqualFold(asset, streamIDClaim+".ts") {
				markLongLivedPlayback()
				if err := serveContinuousTSFromHLS(w, r, streamDir, enforceLease); err != nil && !errors.Is(err, context.Canceled) {
					log.Printf("lb ts continuous serve failed stream_id=%s err=%v", streamIDClaim, err)
					if r.Method != http.MethodHead {
						http.Error(w, "stream unavailable", http.StatusBadGateway)
					}
				}
				return
			}
			w.Header().Set("Content-Type", "video/mp2t")
		}
		if _, err := os.Stat(target); err != nil {
			http.Error(w, "stream not ready", http.StatusNotFound)
			return
		}
		http.ServeFile(w, r, target)
	})
	mux.HandleFunc("/movie/", func(w http.ResponseWriter, r *http.Request) {
		handleDirectMediaRequestViaNginx(w, r, cfg, authz, streams, lineActivity, liveSessions, enforceLocalLease, refreshSessionKeepalive, "movie", "film")
	})
	mux.HandleFunc("/series/", func(w http.ResponseWriter, r *http.Request) {
		handleDirectMediaRequestViaNginx(w, r, cfg, authz, streams, lineActivity, liveSessions, enforceLocalLease, refreshSessionKeepalive, "series", "series")
	})
	mux.HandleFunc("/cluster-live/", func(w http.ResponseWriter, r *http.Request) {
		if !validateClusterInternalToken(r, cfg.InternalAPIToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		streamID, asset := extractClusterLivePathParts(r.URL.Path)
		if streamID == "" || asset == "" {
			http.Error(w, "invalid cluster live path", http.StatusBadRequest)
			return
		}
		if upstream, relayOK := streams.RelayUpstream(streamID); relayOK {
			streams.ServeRelayCluster(w, r, asset, upstream, cfg.InternalAPIToken)
			return
		}
		if !streams.IsDirectPlaybackStream(streamID) {
			_ = streams.Touch(streamID, jwt.MapClaims{"stream_id": streamID})
		}
		asset = strings.TrimSpace(filepath.Base(asset))
		if asset == "" || asset == "." || asset == ".." {
			http.Error(w, "invalid asset", http.StatusBadRequest)
			return
		}
		if directSource, ok := streams.ResolveDirectPlaybackSource(streamID); ok {
			if strings.HasSuffix(strings.ToLower(asset), ".m3u8") {
				ext := preferredDirectAssetExt(directSource)
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, "/cluster-live/"+streamID+"/index"+ext+"?internal_token="+neturl.QueryEscape(strings.TrimSpace(cfg.InternalAPIToken)), http.StatusFound)
				return
			}
			if isDirectMediaAsset(asset) {
				if serveDirectPlaybackSource(w, r, directSource, nil) {
					return
				}
				http.Error(w, "stream unavailable", http.StatusBadGateway)
				return
			}
		}
		streamDir := filepath.Join(cfg.FFMPEGOutputRoot, streamID)
		target := filepath.Join(streamDir, asset)
		if strings.HasSuffix(strings.ToLower(asset), ".m3u8") {
			target = filepath.Join(streamDir, "index.m3u8")
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			// Cascade relay can briefly request the playlist while the source LB
			// is restarting ffmpeg. Keep a longer grace window to avoid transient
			// 404 failures that flip backup nodes offline.
			deadline := time.Now().Add(25 * time.Second)
			for {
				if _, err := os.Stat(target); err == nil {
					break
				}
				if time.Now().After(deadline) {
					http.Error(w, "stream not ready", http.StatusNotFound)
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
		} else if strings.HasSuffix(strings.ToLower(asset), ".ts") {
			w.Header().Set("Content-Type", "video/mp2t")
		}
		if _, err := os.Stat(target); err != nil {
			http.Error(w, "stream not ready", http.StatusNotFound)
			return
		}
		if strings.HasSuffix(strings.ToLower(asset), ".m3u8") {
			if err := serveClusterPlaylistWithToken(w, target, strings.TrimSpace(cfg.InternalAPIToken)); err != nil {
				http.Error(w, "stream unavailable", http.StatusBadGateway)
				return
			}
			return
		}
		http.ServeFile(w, r, target)
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		perLineCounts := liveSessions.PerLineCounts(time.Now().UTC())
		activeSessions := 0
		for _, count := range perLineCounts {
			if count > 0 {
				activeSessions += count
			}
		}
		var perLineMetrics strings.Builder
		for lineID, count := range perLineCounts {
			if lineID <= 0 || count <= 0 {
				continue
			}
			perLineMetrics.WriteString("kalyx_lb_active_sessions_per_line{line_id=\"")
			perLineMetrics.WriteString(strconv.FormatInt(lineID, 10))
			perLineMetrics.WriteString("\"} ")
			perLineMetrics.WriteString(strconv.Itoa(count))
			perLineMetrics.WriteString("\n")
		}

		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(
			"kalyx_lb_agent_up 1\n" +
				"kalyx_lb_running_streams " + strconv.Itoa(streams.Count()) + "\n" +
				"kalyx_lb_rejected_sessions " + strconv.FormatInt(rejectedSessions.Load(), 10) + "\n" +
				"kalyx_lb_active_sessions " + strconv.Itoa(activeSessions) + "\n" +
				perLineMetrics.String(),
		))
	})
	mux.HandleFunc("/internal/line-sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !validateInternalToken(r, cfg.InternalAPIToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		perLine := liveSessions.PerLineCounts(time.Now().UTC())
		type kv struct {
			lineID int64
			count  int
		}
		pairs := make([]kv, 0, len(perLine))
		for lineID, count := range perLine {
			if lineID <= 0 || count <= 0 {
				continue
			}
			pairs = append(pairs, kv{lineID: lineID, count: count})
		}
		sort.Slice(pairs, func(i, j int) bool {
			if pairs[i].count == pairs[j].count {
				return pairs[i].lineID < pairs[j].lineID
			}
			return pairs[i].count > pairs[j].count
		})
		var b strings.Builder
		for _, item := range pairs {
			b.WriteString("kalyx_lb_active_sessions_per_line{line_id=\"")
			b.WriteString(strconv.FormatInt(item.lineID, 10))
			b.WriteString("\"} ")
			b.WriteString(strconv.Itoa(item.count))
			b.WriteString("\n")
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(b.String()))
	})
	mux.HandleFunc("/internal/live-sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !validateInternalToken(r, cfg.InternalAPIToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		sessions := liveSessions.Snapshot(time.Now().UTC())
		perLine := map[string]int{}
		for _, item := range sessions {
			if item.LineID <= 0 {
				continue
			}
			perLine[strconv.FormatInt(item.LineID, 10)]++
		}
		resp := map[string]any{
			"lb":        strings.TrimSpace(cfg.LBNodeName),
			"ttl_ms":    int(liveSessions.ttl / time.Millisecond),
			"total":     len(sessions),
			"per_line":  perLine,
			"sessions":  sessions,
			"generated": time.Now().UTC().Format(time.RFC3339),
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("/internal/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !validateInternalToken(r, cfg.InternalAPIToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		var req struct {
			JTI        string `json:"jti"`
			Token      string `json:"token"`
			LineID     int64  `json:"line_id"`
			StreamID   int64  `json:"stream_id"`
			TTLSeconds int    `json:"ttl_seconds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		ttl := time.Duration(req.TTLSeconds) * time.Second
		if strings.TrimSpace(req.JTI) == "" && strings.TrimSpace(req.Token) == "" && req.LineID <= 0 {
			http.Error(w, "jti or token or line_id is required", http.StatusBadRequest)
			return
		}
		if req.LineID > 0 {
			if err := authz.RevokeLineStream(r.Context(), req.LineID, req.StreamID, ttl); err != nil {
				http.Error(w, "failed to revoke line/stream", http.StatusInternalServerError)
				return
			}
		}
		if strings.TrimSpace(req.JTI) != "" {
			if err := authz.RevokeJTI(r.Context(), req.JTI, ttl); err != nil {
				http.Error(w, "failed to revoke jti", http.StatusInternalServerError)
				return
			}
		}
		if strings.TrimSpace(req.Token) != "" {
			if err := authz.RevokeToken(r.Context(), req.Token, ttl); err != nil {
				http.Error(w, "failed to revoke token", http.StatusInternalServerError)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/internal/streams/watchdog/pass", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !validateInternalToken(r, cfg.InternalAPIToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			DryRun bool `json:"dry_run"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		stats := streams.RunWatchdogPass(req.DryRun)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(stats)
	})

	go func() {
		if err := http.ListenAndServe(":8080", mux); err != nil {
			log.Fatalf("lb-agent http server failed: %v", err)
		}
	}()

	heartbeatInterval := time.Duration(cfg.LBHeartbeatIntervalSec) * time.Second
	if heartbeatInterval <= 0 {
		heartbeatInterval = 5 * time.Second
	}
	desiredSyncInterval := time.Duration(cfg.LBDesiredSyncIntervalSec) * time.Second
	if desiredSyncInterval <= 0 {
		desiredSyncInterval = 60 * time.Second
	}
	slotSyncInterval := time.Duration(cfg.LBSlotSyncIntervalSec) * time.Second
	if slotSyncInterval <= 0 {
		slotSyncInterval = 30 * time.Second
	}
	heartbeatTicker := time.NewTicker(heartbeatInterval)
	defer heartbeatTicker.Stop()
	desiredSyncTicker := time.NewTicker(desiredSyncInterval)
	defer desiredSyncTicker.Stop()
	slotSyncTicker := time.NewTicker(slotSyncInterval)
	defer slotSyncTicker.Stop()
	sessionKeepaliveInterval := 5 * time.Second
	sessionKeepaliveTicker := time.NewTicker(sessionKeepaliveInterval)
	defer sessionKeepaliveTicker.Stop()
	cleanupTicker := time.NewTicker(10 * time.Second)
	defer cleanupTicker.Stop()
	socketMissCountBySession := map[string]int{}
	vodSocketMissCountBySession := map[string]int{}
	presenceDumpPath := strings.TrimSpace(os.Getenv("LB_PRESENCE_DUMP_PATH"))
	if presenceDumpPath == "" {
		presenceDumpPath = defaultPresenceDumpPath
	}
	var desiredSyncRunning atomic.Bool
	applyDesiredSync := func(reason string) {
		if !desiredSyncRunning.CompareAndSwap(false, true) {
			log.Printf("lb-agent desired sync skipped reason=%s previous still running", reason)
			return
		}
		defer desiredSyncRunning.Store(false)
		desired, err := sendHeartbeat(fullHTTPClient, cfg, authz, streams, liveSessions, "full")
		if err != nil {
			log.Printf("lb-agent desired sync failed reason=%s err=%v", reason, err)
			streams.EnsureDesiredAutostart()
			return
		}
		streams.SetFFmpegConfig(desired.FFmpeg)
		streams.SetWatchdogConfig(desired.StreamMonitor)
		if len(desired.Catalog) > 0 {
			streams.SetDesiredCatalog(desired.Catalog)
		}
		streams.ReconcileDesired(desired.Streams)
		archives.Reconcile(desired.Archive)
		if _, postErr := sendHeartbeat(fullHTTPClient, cfg, authz, streams, liveSessions, "full"); postErr != nil {
			log.Printf("lb-agent post-reconcile full sync failed reason=%s err=%v", reason, postErr)
		}
	}

	// Send initial full sync immediately to prime desired streams/config.
	applyDesiredSync("startup")
	if _, err := sendHeartbeat(fastHTTPClient, cfg, authz, streams, liveSessions, "fast"); err != nil {
		log.Printf("lb-agent initial fast heartbeat failed: %v", err)
	}
	if err := sendSlotSync(httpClient, cfg, liveSessions, authz, setDeniedSession); err != nil {
		log.Printf("lb-agent initial slot sync failed: %v", err)
	}
	maintainActiveSessionKeepalive(sessionClient, authz, liveSessions, playbackConns, cfg, enforcementTTL, setDeniedSession, socketMissCountBySession, vodSocketMissCountBySession, presenceDumpPath)

	go func() {
		for range desiredSyncTicker.C {
			applyDesiredSync("interval")
		}
	}()

	for {
		select {
		case <-heartbeatTicker.C:
			if _, err := sendHeartbeat(fastHTTPClient, cfg, authz, streams, liveSessions, "fast"); err != nil {
				log.Printf("lb-agent fast heartbeat failed: %v", err)
			}
		case <-slotSyncTicker.C:
			if err := sendSlotSync(httpClient, cfg, liveSessions, authz, setDeniedSession); err != nil {
				log.Printf("lb-agent slot sync failed: %v", err)
			}
		case <-sessionKeepaliveTicker.C:
			maintainActiveSessionKeepalive(sessionClient, authz, liveSessions, playbackConns, cfg, enforcementTTL, setDeniedSession, socketMissCountBySession, vodSocketMissCountBySession, presenceDumpPath)
		case <-cleanupTicker.C:
			streams.Cleanup()
		}
	}
}

func maintainActiveSessionKeepalive(
	sessionClient *sessionmanager.Client,
	authz *edge.PlaybackAuthorizer,
	liveSessions *liveSessionTracker,
	playbackConns *playbackConnRegistry,
	cfg config.Config,
	leaseTTL time.Duration,
	deny func(sessionID string, lineID int64, reason string),
	socketMissCountBySession map[string]int,
	vodSocketMissCountBySession map[string]int,
	presenceDumpPath string,
) {
	if liveSessions == nil {
		return
	}
	if leaseTTL <= 0 {
		leaseTTL = 15 * time.Second
	}
	now := time.Now().UTC()
	sessions := liveSessions.Snapshot(now)
	if len(sessions) == 0 {
		for key := range socketMissCountBySession {
			delete(socketMissCountBySession, key)
		}
		for key := range vodSocketMissCountBySession {
			delete(vodSocketMissCountBySession, key)
		}
		return
	}
	liveOnly := make([]liveSessionEntry, 0, len(sessions))
	vodOnly := make([]liveSessionEntry, 0)
	for _, session := range sessions {
		if isVODSessionKind(session.Kind) {
			vodOnly = append(vodOnly, session)
			continue
		}
		liveOnly = append(liveOnly, session)
	}
	maintainLiveSessionKeepalive(sessionClient, authz, liveSessions, playbackConns, cfg, leaseTTL, deny, socketMissCountBySession, liveOnly, presenceDumpPath, now)
	maintainVODSessionKeepalive(sessionClient, authz, liveSessions, cfg, leaseTTL, deny, vodSocketMissCountBySession, vodOnly, presenceDumpPath, now)
}

func maintainLiveSessionKeepalive(
	sessionClient *sessionmanager.Client,
	authz *edge.PlaybackAuthorizer,
	liveSessions *liveSessionTracker,
	playbackConns *playbackConnRegistry,
	cfg config.Config,
	leaseTTL time.Duration,
	deny func(sessionID string, lineID int64, reason string),
	socketMissCountBySession map[string]int,
	sessions []liveSessionEntry,
	presenceDumpPath string,
	now time.Time,
) {
	if len(sessions) == 0 {
		for key := range socketMissCountBySession {
			delete(socketMissCountBySession, key)
		}
		return
	}
	establishedIPs, dumpOK := readPresenceDumpFile(presenceDumpPath, now, presenceDumpMaxAge)
	presentSessions := map[string]bool{}
	for _, session := range sessions {
		sessionID := strings.TrimSpace(session.SessionID)
		if sessionID == "" || session.LineID <= 0 {
			continue
		}
		presentSessions[sessionID] = true
		clientIP := normalizePresenceIP(session.ClientIP)
		longLived := playbackConns.HasLongLived(session.JWTSessionID, session.SessionID)
		recentRequest := liveRequestRecent(session.LastRequestAt, now, liveRequestGrace)
		decision := decideLiveKeepalive(longLived, recentRequest, dumpOK, clientIP != "" && establishedIPs[clientIP], socketMissCountBySession[sessionID])
		socketMissCountBySession[sessionID] = decision.MissCount
		if decision.CloseSession {
			delete(socketMissCountBySession, sessionID)
			closeTrackedPlaybackSession(sessionClient, authz, liveSessions, deny, session, "live_idle")
			continue
		}
		if !decision.Refresh {
			continue
		}
		refreshTrackedPlaybackSession(sessionClient, authz, liveSessions, cfg, leaseTTL, deny, session)
	}
	for sessionID := range socketMissCountBySession {
		if !presentSessions[sessionID] {
			delete(socketMissCountBySession, sessionID)
		}
	}
}

func maintainVODSessionKeepalive(
	sessionClient *sessionmanager.Client,
	authz *edge.PlaybackAuthorizer,
	liveSessions *liveSessionTracker,
	cfg config.Config,
	leaseTTL time.Duration,
	deny func(sessionID string, lineID int64, reason string),
	socketMissCountBySession map[string]int,
	sessions []liveSessionEntry,
	presenceDumpPath string,
	now time.Time,
) {
	if socketMissCountBySession == nil {
		return
	}
	if len(sessions) == 0 {
		for key := range socketMissCountBySession {
			delete(socketMissCountBySession, key)
		}
		return
	}
	establishedIPs, dumpOK := readPresenceDumpFile(presenceDumpPath, now, presenceDumpMaxAge)
	presentSessions := map[string]bool{}
	for _, session := range sessions {
		sessionID := strings.TrimSpace(session.SessionID)
		if sessionID == "" || session.LineID <= 0 {
			continue
		}
		presentSessions[sessionID] = true
		clientIP := normalizePresenceIP(session.ClientIP)
		decision := decideVODKeepalive(dumpOK, clientIP != "" && establishedIPs[clientIP], socketMissCountBySession[sessionID])
		socketMissCountBySession[sessionID] = decision.MissCount
		if decision.CloseSession {
			delete(socketMissCountBySession, sessionID)
			closeTrackedPlaybackSession(sessionClient, authz, liveSessions, deny, session, "vod_socket_gone")
			continue
		}
		if !decision.Refresh {
			continue
		}
		refreshTrackedPlaybackSession(sessionClient, authz, liveSessions, cfg, leaseTTL, deny, session)
	}
	for sessionID := range socketMissCountBySession {
		if !presentSessions[sessionID] {
			delete(socketMissCountBySession, sessionID)
		}
	}
}

func refreshTrackedPlaybackSession(
	sessionClient *sessionmanager.Client,
	authz *edge.PlaybackAuthorizer,
	liveSessions *liveSessionTracker,
	cfg config.Config,
	leaseTTL time.Duration,
	deny func(sessionID string, lineID int64, reason string),
	session liveSessionEntry,
) {
	sessionID := strings.TrimSpace(session.SessionID)
	clientIP := strings.TrimSpace(session.ClientIP)
	liveSessions.Touch(
		sessionID,
		session.LineID,
		strings.TrimSpace(session.StreamID),
		clientIP,
		strings.TrimSpace(session.UserAgent),
	)
	if sessionClient == nil || !sessionClient.Enabled() {
		return
	}
	cctx, cancel := context.WithTimeout(context.Background(), 1100*time.Millisecond)
	maxConn := session.MaxConn
	if maxConn <= 0 {
		maxConn = 1
	}
	refreshID := strings.TrimSpace(session.JWTSessionID)
	if refreshID == "" {
		refreshID = sessionID
	}
	res, keepErr := sessionClient.OpenOrRefresh(cctx, sessionmanager.OpenOrRefreshInput{
		LineID:         session.LineID,
		StreamID:       strings.TrimSpace(session.StreamID),
		SessionID:      refreshID,
		ClientIP:       clientIP,
		UserAgent:      strings.TrimSpace(session.UserAgent),
		LBID:           strings.TrimSpace(cfg.LBID),
		MaxConnections: maxConn,
		TTL:            leaseTTL,
	})
	cancel()
	if keepErr != nil {
		return
	}
	if !res.Allowed {
		reason := firstNonEmpty(strings.TrimSpace(res.Reason), "max connections reached")
		if deny != nil {
			deny(sessionID, session.LineID, reason)
			if refreshID != sessionID {
				deny(refreshID, session.LineID, reason)
			}
		}
		liveSessions.Remove(sessionID)
		return
	}
	for _, dropped := range res.DroppedSessionIDs {
		dropped = strings.TrimSpace(dropped)
		if dropped == "" || deny == nil {
			continue
		}
		deny(dropped, session.LineID, "overflow_trim")
		if item, ok := liveSessions.LookupByJWT(dropped); ok {
			liveSessions.Remove(item.SessionID)
		}
		liveSessions.Remove(dropped)
	}
}

func closeTrackedPlaybackSession(
	sessionClient *sessionmanager.Client,
	authz *edge.PlaybackAuthorizer,
	liveSessions *liveSessionTracker,
	deny func(sessionID string, lineID int64, reason string),
	session liveSessionEntry,
	reason string,
) {
	sessionID := strings.TrimSpace(session.SessionID)
	closeID := strings.TrimSpace(session.JWTSessionID)
	if closeID == "" {
		closeID = sessionID
	}
	liveSessions.Remove(sessionID)
	if sessionClient != nil && sessionClient.Enabled() {
		cctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
		_, _ = sessionClient.CloseSession(cctx, session.LineID, closeID)
		cancel()
		if closeID != sessionID && sessionID != "" {
			cctx, cancel = context.WithTimeout(context.Background(), 900*time.Millisecond)
			_, _ = sessionClient.CloseSession(cctx, session.LineID, sessionID)
			cancel()
		}
	}
	if authz != nil {
		cctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		_ = authz.DropSessionLease(cctx, session.LineID, closeID)
		cancel()
	}
	_ = reason
	_ = deny
}

func validatePlaybackJWT(tokenString, signKey string) (jwt.MapClaims, error) {
	if strings.TrimSpace(signKey) == "" {
		return nil, fmt.Errorf("missing jwt sign key")
	}

	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return []byte(signKey), nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid claims")
	}
	return claims, nil
}

func parsePlaybackJWTAllowExpired(tokenString, signKey string) (jwt.MapClaims, error) {
	if strings.TrimSpace(signKey) == "" {
		return nil, fmt.Errorf("missing jwt sign key")
	}
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return []byte(signKey), nil
	}, jwt.WithoutClaimsValidation())
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid claims")
	}
	return claims, nil
}

func extractJWTAndStreamIDFromURI(uri string) (string, string) {
	token, streamID, _ := extractPlaybackPathParts(uri)
	return token, streamID
}

func extractPlaybackPathParts(uri string) (string, string, string) {
	trimmed := strings.TrimSpace(uri)
	if trimmed == "" {
		return "", "", ""
	}
	trimmed = strings.SplitN(trimmed, "?", 2)[0]
	parts := strings.Split(trimmed, "/")
	// Supported:
	// - /live/{jwt}/{stream_id}.m3u8|.ts|/stream|/radio
	// - /movie/{jwt}/{stream_id}/film
	// - /series/{jwt}/{stream_id}/series
	for i := 0; i < len(parts)-1; i++ {
		prefix := strings.ToLower(strings.TrimSpace(parts[i]))
		if prefix == "live" {
			jwtToken := strings.TrimSpace(parts[i+1])
			asset := ""
			streamID := ""
			if i+2 < len(parts) {
				asset = strings.TrimSpace(parts[i+2])
				streamID = asset
				if dot := strings.LastIndex(streamID, "."); dot > 0 {
					streamID = strings.TrimSpace(streamID[:dot])
				}
				if i+3 < len(parts) {
					asset = strings.TrimSpace(parts[i+3])
				} else if strings.HasSuffix(strings.ToLower(strings.TrimSpace(asset)), ".ts") && strings.HasPrefix(streamID, "0") {
					// Some Xtream clients request HLS segments as /live/{jwt}/00005.ts.
					// Segment paths do not include stream_id, so rely on JWT claim stream_id.
					streamID = ""
				}
			}
			return jwtToken, strings.TrimSpace(streamID), strings.TrimSpace(strings.ToLower(asset))
		}
		if (prefix == "movie" || prefix == "series") && i+2 < len(parts) {
			jwtToken := strings.TrimSpace(parts[i+1])
			streamID := strings.TrimSpace(parts[i+2])
			if dot := strings.LastIndex(streamID, "."); dot > 0 {
				streamID = strings.TrimSpace(streamID[:dot])
			}
			asset := ""
			if i+3 < len(parts) {
				asset = strings.TrimSpace(parts[i+3])
			}
			return jwtToken, streamID, strings.TrimSpace(strings.ToLower(asset))
		}
	}
	return "", "", ""
}

func normalizeLivePlaybackAsset(asset, streamID string) string {
	asset = strings.TrimSpace(asset)
	streamID = strings.TrimSpace(streamID)
	if streamID != "" && strings.EqualFold(asset, streamID) {
		return streamID + ".ts"
	}
	return asset
}

func extractClusterLivePathParts(uri string) (string, string) {
	trimmed := strings.TrimSpace(uri)
	if trimmed == "" {
		return "", ""
	}
	u, err := neturl.ParseRequestURI(trimmed)
	if err == nil {
		trimmed = u.Path
	}
	trimmed = strings.TrimPrefix(trimmed, "/")
	parts := strings.Split(trimmed, "/")
	// Expected cluster playlist path: /cluster-live/{stream_id}/index.m3u8
	// Expected cluster segment path:  /cluster-live/{stream_id}/{segment.ts}
	if len(parts) < 3 || parts[0] != "cluster-live" {
		return "", ""
	}
	streamID := strings.TrimSpace(parts[1])
	asset := strings.Join(parts[2:], "/")
	if streamID == "" || strings.TrimSpace(asset) == "" {
		return "", ""
	}
	return streamID, asset
}

func handleDirectMediaRequestViaNginx(
	w http.ResponseWriter,
	r *http.Request,
	cfg config.Config,
	authz *edge.PlaybackAuthorizer,
	streams *streamManager,
	lineActivity *lineActivityClient,
	liveSessions *liveSessionTracker,
	enforceLocalLease func(ctx context.Context, claims jwt.MapClaims, tokenString, clientIP, userAgent string) (int, error),
	refreshSessionKeepalive func(claims jwt.MapClaims, tokenString, clientIP, userAgent string),
	prefix string,
	expectedMarker string,
) {
	token, streamIDFromPath, marker := extractJWTPrefixedMediaPathParts(r.URL.Path, prefix)
	if token == "" || streamIDFromPath == "" {
		http.Error(w, "invalid media path", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(expectedMarker) != "" && strings.TrimSpace(marker) != "" && !strings.EqualFold(strings.TrimSpace(marker), strings.TrimSpace(expectedMarker)) {
		http.Error(w, "invalid media marker", http.StatusBadRequest)
		return
	}
	claims, err := validatePlaybackJWT(token, cfg.JWTSignKey)
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			clientIP := requestClientIP(r)
			expiredClaims, parseErr := parsePlaybackJWTAllowExpired(token, cfg.JWTSignKey)
			if parseErr != nil {
				http.Error(w, "invalid token", http.StatusUnauthorized)
				return
			}
			active, activeErr := authz.HasActiveSession(r.Context(), expiredClaims, token, clientIP, r.UserAgent())
			if activeErr != nil || !active {
				http.Error(w, "token expired", http.StatusUnauthorized)
				return
			}
			claims = expiredClaims
		} else {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
	}
	streamIDClaim := streamIDFromClaims(claims)
	if streamIDClaim == "" || streamIDClaim != streamIDFromPath {
		http.Error(w, "stream mismatch", http.StatusForbidden)
		return
	}
	if !userAgentMatchesClaim(claims, r.UserAgent()) {
		http.Error(w, "user-agent locked", http.StatusForbidden)
		return
	}
	clientIP := requestClientIP(r)
	lineID, _ := lineIDFromClaims(claims)
	enforceLease := func() error {
		_, enforceErr := enforceLocalLease(r.Context(), claims, token, clientIP, r.UserAgent())
		if enforceErr == nil && lineActivity != nil && lineID > 0 {
			lineActivity.Touch(lineID, streamIDClaim, clientIP, r.UserAgent(), strings.TrimSpace(cfg.LBNodeName))
		}
		if enforceErr == nil && lineID > 0 {
			maxConn := readIntClaimOrDefault(claims, "max_connections", 1)
			liveSessions.TouchAdmission(
				buildLiveSessionKey(claims, clientIP, r.UserAgent()),
				lineID,
				streamIDClaim,
				clientIP,
				r.UserAgent(),
				buildSessionID(claims, token, clientIP, r.UserAgent()),
				maxConn,
				sessionKindFromMediaPrefix(prefix),
			)
		}
		if enforceErr == nil && refreshSessionKeepalive != nil && prefix != "movie" && prefix != "series" {
			refreshSessionKeepalive(claims, token, clientIP, r.UserAgent())
		}
		return enforceErr
	}
	directSource, ok := streams.ResolveDirectPlaybackSource(streamIDClaim)
	if !ok {
		http.Error(w, "stream unavailable", http.StatusNotFound)
		return
	}
	if serveDirectPlaybackSourceViaNginx(w, r, directSource, enforceLease) {
		return
	}
	if serveDirectPlaybackSource(w, r, directSource, enforceLease) {
		return
	}
	http.Error(w, "stream unavailable", http.StatusBadGateway)
}

func extractJWTPrefixedMediaPathParts(uri string, prefix string) (string, string, string) {
	trimmed := strings.TrimSpace(uri)
	if trimmed == "" {
		return "", "", ""
	}
	trimmed = strings.SplitN(trimmed, "?", 2)[0]
	trimmed = strings.TrimPrefix(trimmed, "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) < 3 {
		return "", "", ""
	}
	want := strings.Trim(strings.ToLower(strings.TrimSpace(prefix)), "/")
	if want == "" || strings.ToLower(strings.TrimSpace(parts[0])) != want {
		return "", "", ""
	}
	token := strings.TrimSpace(parts[1])
	streamPart := strings.TrimSpace(parts[2])
	streamID := streamPart
	marker := ""
	if dot := strings.LastIndex(streamPart, "."); dot > 0 {
		marker = strings.ToLower(strings.TrimSpace(streamPart[dot+1:]))
		streamID = strings.TrimSpace(streamPart[:dot])
	}
	if marker == "" && len(parts) >= 4 {
		marker = strings.ToLower(strings.TrimSpace(parts[3]))
	}
	if token == "" || streamID == "" {
		return "", "", ""
	}
	return token, streamID, marker
}

func serveClusterPlaylistWithToken(w http.ResponseWriter, playlistPath string, internalToken string) error {
	raw, err := os.ReadFile(playlistPath)
	if err != nil {
		return err
	}
	token := neturl.QueryEscape(strings.TrimSpace(internalToken))
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.Contains(strings.ToLower(trimmed), "internal_token=") {
			continue
		}
		sep := "?"
		if strings.Contains(trimmed, "?") {
			sep = "&"
		}
		lines[i] = trimmed + sep + "internal_token=" + token
	}
	body := strings.Join(lines, "\n")
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	_, err = w.Write([]byte(body))
	return err
}

type localHLSPlaylist struct {
	Segments          []string
	MediaSequence     int64
	TargetDurationSec float64
}

func parseLocalMediaPlaylist(path string) (localHLSPlaylist, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return localHLSPlaylist{}, err
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(content, "\n")
	out := localHLSPlaylist{
		Segments:      make([]string, 0, 8),
		MediaSequence: 0,
	}
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:") {
			value := strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"))
			if n, convErr := strconv.ParseInt(value, 10, 64); convErr == nil {
				out.MediaSequence = n
			}
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-TARGETDURATION:") {
			value := strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:"))
			if n, convErr := strconv.ParseFloat(value, 64); convErr == nil && n > 0 {
				out.TargetDurationSec = n
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		out.Segments = append(out.Segments, line)
	}
	if len(out.Segments) == 0 {
		return out, fmt.Errorf("empty media playlist")
	}
	return out, nil
}

func streamLocalSegmentFile(ctx context.Context, w http.ResponseWriter, segmentPath string) error {
	file, err := os.Open(segmentPath)
	if err != nil {
		return err
	}
	defer file.Close()
	buf := make([]byte, 64*1024)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		n, readErr := file.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return writeErr
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

type segmentSnapshot struct {
	path    string
	size    int64
	modTime time.Time
}

func listSegmentSnapshots(dir string) []segmentSnapshot {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]segmentSnapshot, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".ts") {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		out = append(out, segmentSnapshot{
			path:    filepath.Join(dir, entry.Name()),
			size:    info.Size(),
			modTime: info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].modTime.Equal(out[j].modTime) {
			return out[i].path < out[j].path
		}
		return out[i].modTime.Before(out[j].modTime)
	})
	return out
}

const mpegTSPacketSize = 188

var errLiveTSDiscontinuity = errors.New("live ts discontinuity")

func alignedTSBytes(remain int64) int64 {
	if remain < mpegTSPacketSize {
		return 0
	}
	return remain - (remain % mpegTSPacketSize)
}

func liveSegmentLost(files []segmentSnapshot, current string, offset int64) bool {
	if strings.TrimSpace(current) == "" {
		return false
	}
	for _, file := range files {
		if file.path == current {
			return file.size < offset
		}
	}
	return true
}

func newerSegmentReady(files []segmentSnapshot, currentIdx int) bool {
	for i := currentIdx + 1; i < len(files); i++ {
		if files[i].size > 0 {
			return true
		}
	}
	return false
}

// chooseSegmentToRead follows the segment ffmpeg is writing.
// A new viewer starts at the newest file that already has bytes, so the first
// packet leaves without waiting for the segment to close. A file already being
// read is finished before the reader moves to a newer one.
// Mid-stream, a missing or rewritten segment is not restarted from byte 0.
func chooseSegmentToRead(files []segmentSnapshot, current string, offset int64) (string, int64, bool) {
	if len(files) == 0 {
		return "", 0, true
	}
	newestReady := ""
	for i := len(files) - 1; i >= 0; i-- {
		if files[i].size > 0 {
			newestReady = files[i].path
			break
		}
	}
	if current == "" {
		if newestReady == "" {
			return "", 0, true
		}
		return newestReady, 0, false
	}
	var currentIdx = -1
	for i := range files {
		if files[i].path == current {
			currentIdx = i
			break
		}
	}
	if currentIdx < 0 {
		return "", 0, true
	}
	currentFile := files[currentIdx]
	if currentFile.size < offset {
		return current, offset, true
	}
	remain := currentFile.size - offset
	if remain >= mpegTSPacketSize {
		return current, offset, false
	}
	if newerSegmentReady(files, currentIdx) {
		for i := currentIdx + 1; i < len(files); i++ {
			if files[i].size > 0 {
				return files[i].path, 0, false
			}
		}
	}
	if remain > 0 {
		return current, offset, true
	}
	return current, offset, true
}

func serveContinuousTSFromHLS(w http.ResponseWriter, r *http.Request, streamDir string, checkAccess func() error) error {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", "0")
		if r.ProtoMajor == 1 {
			w.Header().Set("Connection", "keep-alive")
		}
		w.WriteHeader(http.StatusOK)
		return nil
	}
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	started := time.Now()
	sentAny := false
	current := ""
	offset := int64(0)
	nextAccessCheck := time.Time{}
	buf := make([]byte, mpegTSPacketSize*348)
	carry := make([]byte, 0, mpegTSPacketSize)
	for {
		select {
		case <-r.Context().Done():
			return r.Context().Err()
		default:
		}
		now := time.Now()
		if checkAccess != nil && (nextAccessCheck.IsZero() || now.After(nextAccessCheck)) {
			if err := checkAccess(); err != nil {
				return context.Canceled
			}
			nextAccessCheck = now.Add(2 * time.Second)
		}
		files := listSegmentSnapshots(streamDir)
		if liveSegmentLost(files, current, offset) {
			return errLiveTSDiscontinuity
		}
		nextPath, nextOffset, wait := chooseSegmentToRead(files, current, offset)
		if wait || nextPath == "" {
			if !sentAny && time.Since(started) > 20*time.Second {
				return fmt.Errorf("stream not ready")
			}
			select {
			case <-r.Context().Done():
				return r.Context().Err()
			case <-time.After(25 * time.Millisecond):
			}
			continue
		}
		if nextPath != current {
			current = nextPath
			offset = nextOffset
			carry = carry[:0]
		}
		wrote, nextOff, nextCarry, err := writeSegmentGrowth(r.Context(), w, flusher, current, offset, buf, carry)
		if err != nil {
			return err
		}
		offset = nextOff
		carry = nextCarry
		if wrote > 0 {
			sentAny = true
			continue
		}
		select {
		case <-r.Context().Done():
			return r.Context().Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func writeSegmentGrowth(ctx context.Context, w http.ResponseWriter, flusher http.Flusher, path string, offset int64, buf []byte, carry []byte) (int64, int64, []byte, error) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, offset, carry, errLiveTSDiscontinuity
		}
		return 0, offset, carry, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, offset, carry, err
	}
	if info.Size() < offset {
		return 0, offset, carry, errLiveTSDiscontinuity
	}
	if info.Size() == offset && len(carry) < mpegTSPacketSize {
		return 0, offset, carry, nil
	}
	if info.Size() > offset {
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return 0, offset, carry, err
		}
	}
	remain := info.Size() - offset
	var wrote int64
	for remain > 0 {
		select {
		case <-ctx.Done():
			return wrote, offset, carry, ctx.Err()
		default:
		}
		chunk := buf
		if int64(len(chunk)) > remain {
			chunk = chunk[:remain]
		}
		n, readErr := file.Read(chunk)
		if n > 0 {
			carry = append(carry, chunk[:n]...)
			offset += int64(n)
			remain -= int64(n)
			ready := alignedTSBytes(int64(len(carry)))
			if ready > 0 {
				if _, writeErr := w.Write(carry[:ready]); writeErr != nil {
					return wrote, offset, carry, writeErr
				}
				carry = append([]byte(nil), carry[ready:]...)
				wrote += ready
				if flusher != nil {
					flusher.Flush()
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return wrote, offset, carry, readErr
		}
	}
	return wrote, offset, carry, nil
}

func extractJWTFromURI(uri string) string {
	token, _ := extractJWTAndStreamIDFromURI(uri)
	return token
}

func uniqueTrimmedStrings(input []string) []string {
	out := make([]string, 0, len(input))
	seen := map[string]bool{}
	for _, raw := range input {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		key := strings.ToLower(item)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, item)
	}
	return out
}

func heartbeatURLCandidates(cfg config.Config) []string {
	items := make([]string, 0, 8)
	items = append(items, strings.TrimSpace(cfg.MainHeartbeatURL))
	for _, raw := range strings.Split(strings.TrimSpace(cfg.MainHeartbeatURLs), ",") {
		items = append(items, raw)
	}
	return uniqueTrimmedStrings(items)
}

func resolveSessionManagerURL(cfg config.Config) string {
	if explicit := strings.TrimSpace(cfg.SessionManagerURL); explicit != "" {
		return strings.TrimRight(explicit, "/")
	}
	for _, heartbeatURL := range heartbeatURLCandidates(cfg) {
		if derived := deriveSessionManagerURL(heartbeatURL); derived != "" {
			return derived
		}
	}
	return ""
}

func deriveSessionManagerURL(heartbeatURL string) string {
	raw := strings.TrimSpace(heartbeatURL)
	if raw == "" {
		return ""
	}
	u, err := neturl.Parse(raw)
	if err != nil {
		return ""
	}
	u.Path = "/api/internal/sessions"
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

func readIntClaimOrDefault(claims jwt.MapClaims, key string, fallback int) int {
	v, ok := claims[key]
	if !ok {
		return fallback
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int64:
		return int(t)
	case int:
		return t
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(t))
		if err != nil {
			return fallback
		}
		return parsed
	default:
		return fallback
	}
}

func buildSessionID(claims jwt.MapClaims, tokenString, clientIP, userAgent string) string {
	if sid, _ := claims["session_id"].(string); strings.TrimSpace(sid) != "" {
		return strings.TrimSpace(sid)
	}
	if lineID, ok := lineIDFromClaims(claims); ok && lineID > 0 && strings.TrimSpace(clientIP) != "" {
		ua := strings.TrimSpace(strings.ToLower(userAgent))
		if ua == "" {
			ua = "-"
		}
		uaSum := sha256.Sum256([]byte(ua))
		return fmt.Sprintf(
			"line:%d:ip:%s:ua:%s",
			lineID,
			strings.TrimSpace(clientIP),
			hex.EncodeToString(uaSum[:8]),
		)
	}
	if jti, _ := claims["jti"].(string); strings.TrimSpace(jti) != "" {
		return strings.TrimSpace(jti) + ":" + strings.TrimSpace(clientIP)
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(tokenString) + "|" + strings.TrimSpace(clientIP)))
	return hex.EncodeToString(sum[:16])
}

func buildLiveSessionKey(claims jwt.MapClaims, clientIP, userAgent string) string {
	if lineID, ok := lineIDFromClaims(claims); ok && lineID > 0 {
		ip := strings.TrimSpace(clientIP)
		ua := strings.TrimSpace(strings.ToLower(userAgent))
		if ua == "" {
			ua = "-"
		}
		uaSum := sha256.Sum256([]byte(ua))
		if ip != "" {
			return fmt.Sprintf("live:%d:ip:%s:ua:%s", lineID, ip, hex.EncodeToString(uaSum[:8]))
		}
		return fmt.Sprintf("live:%d:ua:%s", lineID, hex.EncodeToString(uaSum[:8]))
	}
	return "live:" + buildSessionID(claims, "", clientIP, userAgent)
}

func sendHeartbeat(client *http.Client, cfg config.Config, authz *edge.PlaybackAuthorizer, streams *streamManager, liveSessions *liveSessionTracker, syncMode string) (heartbeatDesired, error) {
	heartbeatURLs := heartbeatURLCandidates(cfg)
	if len(heartbeatURLs) == 0 {
		return heartbeatDesired{}, fmt.Errorf("missing MAIN_HEARTBEAT_URL")
	}
	if strings.TrimSpace(cfg.InternalAPIToken) == "" {
		return heartbeatDesired{}, fmt.Errorf("missing INTERNAL_API_TOKEN")
	}
	syncMode = strings.ToLower(strings.TrimSpace(syncMode))
	if syncMode == "" {
		syncMode = "fast"
	}

	activeSessions := 0
	if authz != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
		defer cancel()
		if total, _, err := authz.ActiveSessionsMetrics(ctx, 10); err == nil {
			activeSessions = total
		}
	}
	totalSlots := cfg.LBSlotsTotal
	if totalSlots < 0 {
		totalSlots = 0
	}
	freeSlots := totalSlots - activeSessions
	if freeSlots < 0 {
		freeSlots = 0
	}
	load1 := readLoadAverage1()
	cpuPct := 0.0
	if cores := runtime.NumCPU(); cores > 0 {
		cpuPct = math.Min((load1/float64(cores))*100.0, 100.0)
	}
	ramUsedMB, ramTotalMB := readMemInfoMB()
	diskUsedGB, diskTotalGB := readDiskInfoGB("/")
	networkInMbps, networkOutMbps := readNetworkRatesMbps()

	capacityScore := totalSlots
	if capacityScore == 0 {
		capacityScore = 100
	}

	runtimeRows := []runtimeSnapshot{}
	streamMonitorApplyNonce := int64(0)
	if syncMode != "fast" && streams != nil {
		runtimeRows = streams.RuntimeSnapshot()
		streamMonitorApplyNonce = streams.WatchdogApplyNonce()
	}
	metadata := map[string]any{
		"source":           "lb-agent",
		"sync_mode":        syncMode,
		"slots_total":      totalSlots,
		"slots_used":       activeSessions,
		"slots_free":       freeSlots,
		"open_connections": activeSessions,
		"users_online":     activeSessions,
		"network_in_mbps":  math.Round(networkInMbps*10) / 10,
		"network_out_mbps": math.Round(networkOutMbps*10) / 10,
		"cpu_percent":      math.Round(cpuPct*10) / 10,
		"code_version":     buildinfo.CodeVersion(),
	}
	if syncMode == "fast" && liveSessions != nil {
		sessions := liveSessions.Snapshot(time.Now().UTC())
		fastSessions := make([]map[string]any, 0, len(sessions))
		for _, item := range sessions {
			fastSessions = append(fastSessions, map[string]any{
				"line_id":           item.LineID,
				"slot_id":           strings.TrimSpace(item.SessionID),
				"current_stream_id": strings.TrimSpace(item.StreamID),
				"last_seen":         strings.TrimSpace(item.LastSeenAt),
			})
		}
		metadata["live_sessions"] = fastSessions
	}
	if syncMode != "fast" {
		metadata["cpu_cores"] = runtime.NumCPU()
		metadata["ram_used_mb"] = ramUsedMB
		metadata["ram_total_mb"] = ramTotalMB
		metadata["disk_used_gb"] = diskUsedGB
		metadata["disk_total_gb"] = diskTotalGB
		metadata["users_total"] = totalSlots
		metadata["users_offline"] = freeSlots
		metadata["bandwidth_mbps"] = cfg.LBBandwidthMbps
		metadata["stream_http_port"] = strings.TrimSpace(cfg.StreamHTTPPort)
		metadata["stream_https_port"] = strings.TrimSpace(cfg.StreamHTTPSPort)
		metadata["stream_http_bind"] = strings.TrimSpace(cfg.StreamHTTPBind)
		metadata["stream_https_bind"] = strings.TrimSpace(cfg.StreamHTTPSBind)
		metadata["stream_http_enabled"] = isPublicBind(cfg.StreamHTTPBind)
		metadata["stream_https_enabled"] = isPublicBind(cfg.StreamHTTPSBind)
		metadata["stream_https_cert_available"] = sslCertAvailable(cfg)
		metadata["public_domain"] = strings.TrimSpace(cfg.PublicDomain)
		metadata["enable_ssl"] = cfg.EnableSSL
		metadata["stream_monitor_apply_nonce"] = streamMonitorApplyNonce
		metadata["watchdog_apply_nonce"] = streamMonitorApplyNonce
		metadata["last_error"] = ""
		metadata["stream_runtime"] = runtimeRows
		if streams != nil {
			if probes := streams.SourceProbeSnapshot(); len(probes) > 0 {
				metadata["source_probes"] = probes
			}
		}
	}
	reportedPublicIP := strings.TrimSpace(cfg.LBPublicIP)
	if detectedIP := detectRuntimePrimaryIPv4(); detectedIP != "" {
		metadata["detected_public_ip"] = detectedIP
		if reportedPublicIP == "" || !sameIPAddress(reportedPublicIP, detectedIP) {
			reportedPublicIP = detectedIP
			metadata["public_ip_source"] = "runtime"
		} else {
			metadata["public_ip_source"] = "config"
		}
	} else if reportedPublicIP != "" {
		metadata["public_ip_source"] = "config"
	}
	payload := map[string]any{
		"lb_id":          strings.TrimSpace(cfg.LBID),
		"name":           cfg.LBNodeName,
		"public_ip":      reportedPublicIP,
		"status":         "ONLINE",
		"capacity_score": capacityScore,
		"metadata":       metadata,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return heartbeatDesired{}, err
	}

	var lastErr error
	for _, heartbeatURL := range heartbeatURLs {
		req, err := http.NewRequest(http.MethodPost, heartbeatURL, bytes.NewBuffer(body))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Authorization", "Bearer "+cfg.InternalAPIToken)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "kalyx-lb-agent/"+strconv.FormatInt(time.Now().Unix(), 10))

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			lastErr = fmt.Errorf("unexpected status %d from %s", resp.StatusCode, heartbeatURL)
			_ = resp.Body.Close()
			continue
		}
		var out struct {
			DesiredAutoStartStreamIDs []string                 `json:"desired_autostart_stream_ids"`
			DesiredAutoStartStreams   []desiredAutoStartStream `json:"desired_autostart_streams"`
			DesiredStreamCatalog      []desiredAutoStartStream `json:"desired_stream_catalog"`
			DesiredArchiveStreams     []desiredArchiveStream   `json:"desired_archive_streams"`
			DesiredFFmpeg             desiredFFmpegConfig      `json:"desired_ffmpeg"`
			DesiredStreamMonitor      desiredWatchdogConfig    `json:"desired_stream_monitor"`
			DesiredWatchdog           desiredWatchdogConfig    `json:"desired_watchdog"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if decodeErr != nil && decodeErr != io.EOF {
			lastErr = decodeErr
			continue
		}
		effectiveMonitorCfg := out.DesiredStreamMonitor
		if effectiveMonitorCfg.ApplyNonce <= 0 {
			effectiveMonitorCfg = out.DesiredWatchdog
		}
		effectiveMonitorCfg = normalizeWatchdogConfig(effectiveMonitorCfg)
		if len(out.DesiredAutoStartStreams) > 0 {
			return heartbeatDesired{
				Streams:       out.DesiredAutoStartStreams,
				Catalog:       out.DesiredStreamCatalog,
				Archive:       out.DesiredArchiveStreams,
				FFmpeg:        out.DesiredFFmpeg,
				StreamMonitor: effectiveMonitorCfg,
				Watchdog:      effectiveMonitorCfg,
			}, nil
		}
		fallback := make([]desiredAutoStartStream, 0, len(out.DesiredAutoStartStreamIDs))
		for _, id := range out.DesiredAutoStartStreamIDs {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			fallback = append(fallback, desiredAutoStartStream{ID: id})
		}
		return heartbeatDesired{
			Streams:       fallback,
			Catalog:       out.DesiredStreamCatalog,
			Archive:       out.DesiredArchiveStreams,
			FFmpeg:        out.DesiredFFmpeg,
			StreamMonitor: effectiveMonitorCfg,
			Watchdog:      effectiveMonitorCfg,
		}, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("all heartbeat targets failed")
	}
	return heartbeatDesired{}, lastErr
}

func hashUserAgent(userAgent string) string {
	normalized := strings.TrimSpace(strings.ToLower(userAgent))
	if normalized == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func sendSlotSync(client *http.Client, cfg config.Config, liveSessions *liveSessionTracker, authz *edge.PlaybackAuthorizer, deny func(string, int64, string)) error {
	if client == nil || liveSessions == nil {
		return nil
	}
	if strings.TrimSpace(cfg.InternalAPIToken) == "" {
		return fmt.Errorf("missing INTERNAL_API_TOKEN")
	}
	urls := endpointCandidatesFromHeartbeat(cfg, deriveSlotSyncURL)
	if len(urls) == 0 {
		return fmt.Errorf("missing slot-sync endpoint")
	}
	sessions := liveSessions.Snapshot(time.Now().UTC())
	slots := make([]map[string]any, 0, len(sessions))
	for _, item := range sessions {
		slots = append(slots, map[string]any{
			"line_id":           item.LineID,
			"slot_id":           strings.TrimSpace(item.SessionID),
			"current_stream_id": strings.TrimSpace(item.StreamID),
			"last_seen":         strings.TrimSpace(item.LastSeenAt),
			"lb_id":             strings.TrimSpace(cfg.LBID),
			"client_ip":         strings.TrimSpace(item.ClientIP),
			"ua_hash":           hashUserAgent(item.UserAgent),
		})
	}
	payload := map[string]any{
		"lb_id": strings.TrimSpace(cfg.LBID),
		"name":  strings.TrimSpace(cfg.LBNodeName),
		"slots": slots,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var lastErr error
	for _, endpoint := range urls {
		req, reqErr := http.NewRequest(http.MethodPost, endpoint, bytes.NewBuffer(body))
		if reqErr != nil {
			lastErr = reqErr
			continue
		}
		req.Header.Set("Authorization", "Bearer "+cfg.InternalAPIToken)
		req.Header.Set("Content-Type", "application/json")
		resp, doErr := client.Do(req)
		if doErr != nil {
			lastErr = doErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			lastErr = fmt.Errorf("slot-sync status %d", resp.StatusCode)
			_ = resp.Body.Close()
			continue
		}
		var out struct {
			Commands []struct {
				Action string `json:"action"`
				LineID int64  `json:"line_id"`
				SlotID string `json:"slot_id"`
				Reason string `json:"reason"`
			} `json:"commands"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if decodeErr != nil && decodeErr != io.EOF {
			lastErr = decodeErr
			continue
		}
		for _, cmd := range out.Commands {
			slotID := strings.TrimSpace(cmd.SlotID)
			lineID := cmd.LineID
			if slotID == "" || lineID <= 0 {
				continue
			}
			if deny != nil {
				deny(slotID, lineID, firstNonEmpty(strings.TrimSpace(cmd.Reason), "max connections reached"))
			}
			if authz != nil {
				cctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
				_ = authz.DropSessionLease(cctx, lineID, slotID)
				cancel()
			}
			liveSessions.Remove(slotID)
		}
		return nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("all slot-sync targets failed")
	}
	return lastErr
}

func readNetworkRatesMbps() (inMbps float64, outMbps float64) {
	rx, tx := readNetworkIOBytes()
	now := time.Now()
	networkSampleMu.Lock()
	defer networkSampleMu.Unlock()
	if networkPrevAt.IsZero() {
		networkPrevAt = now
		networkPrevRxByte = rx
		networkPrevTxByte = tx
		return 0, 0
	}
	deltaSec := now.Sub(networkPrevAt).Seconds()
	if deltaSec <= 0 {
		return 0, 0
	}
	var rxDelta uint64
	var txDelta uint64
	if rx >= networkPrevRxByte {
		rxDelta = rx - networkPrevRxByte
	}
	if tx >= networkPrevTxByte {
		txDelta = tx - networkPrevTxByte
	}
	networkPrevAt = now
	networkPrevRxByte = rx
	networkPrevTxByte = tx
	return (float64(rxDelta) * 8 / 1_000_000) / deltaSec, (float64(txDelta) * 8 / 1_000_000) / deltaSec
}

func readNetworkIOBytes() (rxTotal uint64, txTotal uint64) {
	raw, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0, 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		item := strings.TrimSpace(line)
		if item == "" || !strings.Contains(item, ":") {
			continue
		}
		parts := strings.SplitN(item, ":", 2)
		if len(parts) != 2 {
			continue
		}
		iface := strings.TrimSpace(parts[0])
		if iface == "" || iface == "lo" {
			continue
		}
		fields := strings.Fields(strings.TrimSpace(parts[1]))
		// Format: receive bytes ... transmit bytes ...
		if len(fields) < 9 {
			continue
		}
		rxBytes, errRx := strconv.ParseUint(fields[0], 10, 64)
		txBytes, errTx := strconv.ParseUint(fields[8], 10, 64)
		if errRx != nil || errTx != nil {
			continue
		}
		rxTotal += rxBytes
		txTotal += txBytes
	}
	return rxTotal, txTotal
}

func detectRuntimePrimaryIPv4() string {
	out, err := exec.Command("bash", "-lc", "ip -o -4 route get 1.1.1.1 2>/dev/null || true; ip -o -4 addr show scope global 2>/dev/null || true").Output()
	if err != nil {
		return ""
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return ""
	}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		for idx := 0; idx < len(fields)-1; idx++ {
			if fields[idx] != "src" {
				continue
			}
			candidate := strings.TrimSpace(fields[idx+1])
			ip := net.ParseIP(candidate)
			if ip != nil && ip.To4() != nil {
				return ip.String()
			}
		}
	}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		for idx := 0; idx < len(fields)-1; idx++ {
			if fields[idx] != "inet" {
				continue
			}
			cidr := strings.TrimSpace(fields[idx+1])
			candidate := strings.TrimSpace(strings.SplitN(cidr, "/", 2)[0])
			ip := net.ParseIP(candidate)
			if ip != nil && ip.To4() != nil {
				return ip.String()
			}
		}
	}
	return ""
}

func sameIPAddress(a, b string) bool {
	ipA := net.ParseIP(strings.TrimSpace(a))
	ipB := net.ParseIP(strings.TrimSpace(b))
	if ipA == nil || ipB == nil {
		return strings.TrimSpace(a) == strings.TrimSpace(b)
	}
	return ipA.Equal(ipB)
}

func readLoadAverage1() float64 {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	parts := strings.Fields(string(b))
	if len(parts) < 1 {
		return 0
	}
	v, err := strconv.ParseFloat(parts[0], 64)
	if err != nil {
		return 0
	}
	return v
}

func hostOverloaded() bool {
	cores := float64(runtime.NumCPU())
	if cores < 1 {
		cores = 1
	}
	return readLoadAverage1() >= cores
}

func readMemInfoMB() (used int, total int) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	var totalKB int
	var availKB int
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalKB, _ = strconv.Atoi(fields[1])
		case "MemAvailable:":
			availKB, _ = strconv.Atoi(fields[1])
		}
	}
	if totalKB == 0 {
		return 0, 0
	}
	usedKB := totalKB - availKB
	if usedKB < 0 {
		usedKB = 0
	}
	return usedKB / 1024, totalKB / 1024
}

func readDiskInfoGB(path string) (used int, total int) {
	// Aggregate all real block devices so LB nodes with multiple data disks
	// (e.g. "/" + "/home2") report combined capacity in Dashboard/Nodes.
	out, err := exec.Command("df", "-kP").Output()
	if err == nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) >= 2 {
			seenFS := map[string]struct{}{}
			totalKB := 0
			usedKB := 0
			for _, line := range lines[1:] {
				fields := strings.Fields(line)
				if len(fields) < 6 {
					continue
				}
				filesystem := strings.TrimSpace(fields[0])
				if !strings.HasPrefix(filesystem, "/dev/") {
					continue
				}
				if strings.HasPrefix(filesystem, "/dev/loop") || strings.HasPrefix(filesystem, "/dev/ram") {
					continue
				}
				if _, exists := seenFS[filesystem]; exists {
					continue
				}
				fsTotalKB, totalErr := strconv.Atoi(fields[1])
				fsUsedKB, usedErr := strconv.Atoi(fields[2])
				if totalErr != nil || usedErr != nil || fsTotalKB <= 0 {
					continue
				}
				seenFS[filesystem] = struct{}{}
				totalKB += fsTotalKB
				usedKB += fsUsedKB
			}
			if totalKB > 0 {
				return usedKB / (1024 * 1024), totalKB / (1024 * 1024)
			}
		}
	}

	// Fallback: keep legacy single-mount behavior when aggregate parsing fails.
	target := strings.TrimSpace(path)
	if target == "" {
		target = "/"
	}
	singleOut, singleErr := exec.Command("df", "-k", target).Output()
	if singleErr != nil {
		return 0, 0
	}
	lines := strings.Split(strings.TrimSpace(string(singleOut)), "\n")
	if len(lines) < 2 {
		return 0, 0
	}
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 3 {
		return 0, 0
	}
	totalKB, _ := strconv.Atoi(fields[1])
	usedKB, _ := strconv.Atoi(fields[2])
	return usedKB / (1024 * 1024), totalKB / (1024 * 1024)
}

func shouldEmitFFmpegDebugLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)

	// Very noisy transport warnings from unstable sources.
	if strings.Contains(lower, "timestamp discontinuity") || strings.Contains(lower, "packet corrupt") || strings.Contains(lower, "corrupt input packet") {
		return false
	}

	errorHints := []string{
		" error",
		"failed",
		"unable",
		"not found",
		"forbidden",
		"denied",
		"invalid",
		"timed out",
		"connection refused",
		"input/output error",
		"i/o error",
		"broken pipe",
		"no such file",
	}
	for _, hint := range errorHints {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

type streamManager struct {
	mu                  sync.Mutex
	cfg                 config.Config
	idleTimeout         time.Duration
	streams             map[string]*streamProc
	desiredMeta         map[string]desiredAutoStartStream
	desiredAutoStart    map[string]desiredAutoStartStream
	pendingStarts       map[string]startRequest
	startingStreams     map[string]bool
	restartBlockedUntil map[string]time.Time
	hostNextStart       map[string]time.Time
	startSchedulerWake  chan struct{}
	ffmpegCfg           desiredFFmpegConfig
	watchdogCfg         desiredWatchdogConfig
	cfgHash             string
	lastWatchdogRun     time.Time
	forcedOnDemandUntil map[string]time.Time
	forcedOnDemandCause map[string]string
	toxicCounters       map[string]toxicFailureCounter
	sourceProbes        map[int64]sourceProbeResult
	sourceProbeBusy     map[int64]bool
	relay               *cascadeRelay
}

type watchdogPassStats struct {
	DryRun         bool   `json:"dry_run"`
	Checked        int    `json:"checked"`
	Recovered      int    `json:"recovered"`
	WouldRecover   int    `json:"would_recover"`
	ForcedOnDemand int    `json:"forced_on_demand"`
	ReleasedForced int    `json:"released_forced_on_demand"`
	Throttled      bool   `json:"throttled"`
	CheckedAt      string `json:"checked_at"`
}

type toxicFailureCounter struct {
	WindowStart time.Time
	Count       int
}

type runtimeSnapshot struct {
	StreamID            string `json:"stream_id"`
	CurrentSourceID     int64  `json:"current_source_id"`
	RuntimeStatus       string `json:"runtime_status"`
	LastOKAt            string `json:"last_ok_at,omitempty"`
	LastOutputAt        string `json:"last_output_at,omitempty"`
	RestartCount        int    `json:"restart_count"`
	SourceFailCount     int    `json:"source_fail_count"`
	LastError           string `json:"last_error,omitempty"`
	LastSwitchAt        string `json:"last_switch_at,omitempty"`
	ForcedOnDemandUntil string `json:"forced_on_demand_until,omitempty"`
}

type streamProc struct {
	startedAt              time.Time
	lastSeen               time.Time
	idleTimeout            time.Duration
	cancel                 context.CancelFunc
	cmd                    *exec.Cmd
	outDir                 string
	auto                   bool
	streamID               string
	source                 string
	userAgent              string
	httpReferrer           string
	customHeaders          map[string]string
	ffmpegProfileID        string
	suppressRestart        bool
	dnsFallback            bool
	sourceOptions          []desiredStreamSource
	sourceIndex            int
	currentSourceID        int64
	restartCount           int
	sourceFailCount        int
	sourceSwitchCount      int
	hardFailCount          int
	softFailCount          int
	exhaustedBackoff       int
	sourceCooldowns        map[int]time.Time
	runtimeStatus          string
	lastOKAt               time.Time
	lastOutputAt           time.Time
	lastSwitchAt           time.Time
	downSince              time.Time
	lastPlayabilityCheckAt time.Time
	lastError              string
}

type startRequest struct {
	streamID          string
	source            string
	userAgent         string
	httpReferrer      string
	customHeaders     map[string]string
	ffmpegProfileID   string
	idleTimeout       time.Duration
	auto              bool
	readyAt           time.Time
	hostKey           string
	dnsFallback       bool
	sourceOptions     []desiredStreamSource
	sourceIndex       int
	currentSourceID   int64
	restartCount      int
	sourceFailCount   int
	sourceSwitchCount int
	hardFailCount     int
	softFailCount     int
	exhaustedBackoff  int
	sourceCooldowns   map[int]time.Time
	lastSwitchAt      time.Time
	lastOutputAt      time.Time
	downSince         time.Time
	lastError         string
	honorSourceProbe  bool
	skipAutoStart     bool
}

func newStreamManager(cfg config.Config) *streamManager {
	idle := time.Duration(cfg.LBIdleTimeoutSec) * time.Second
	if idle <= 0 {
		idle = 90 * time.Second
	}
	m := &streamManager{
		cfg:                 cfg,
		idleTimeout:         idle,
		streams:             map[string]*streamProc{},
		desiredMeta:         map[string]desiredAutoStartStream{},
		desiredAutoStart:    map[string]desiredAutoStartStream{},
		pendingStarts:       map[string]startRequest{},
		startingStreams:     map[string]bool{},
		restartBlockedUntil: map[string]time.Time{},
		hostNextStart:       map[string]time.Time{},
		startSchedulerWake:  make(chan struct{}, 1),
		watchdogCfg:         defaultWatchdogConfig(),
		forcedOnDemandUntil: map[string]time.Time{},
		forcedOnDemandCause: map[string]string{},
		toxicCounters:       map[string]toxicFailureCounter{},
		sourceProbes:        map[int64]sourceProbeResult{},
		sourceProbeBusy:     map[int64]bool{},
		relay:               newCascadeRelay(),
	}
	go m.runStartScheduler()
	go m.runSourceProbeLoop()
	if !externalStreamMonitorActive(cfg) {
		go m.runWatchdog()
	} else {
		log.Printf("lb-agent: internal watchdog disabled (stream-monitor active)")
	}
	return m
}

func externalStreamMonitorActive(cfg config.Config) bool {
	return cfg.StreamMonitorEnabled && !cfg.StreamMonitorShadowMode
}

func (m *streamManager) Touch(streamID string, claims jwt.MapClaims) error {
	_ = claims
	m.mu.Lock()
	defer m.mu.Unlock()
	keepAuto := m.isDesiredAutostartLocked(streamID)
	proc, exists := m.streams[streamID]
	if exists {
		if !keepAuto {
			proc.auto = false
		}
		proc.lastSeen = time.Now()
		if proc.idleTimeout <= 0 {
			proc.idleTimeout = m.idleTimeout
		}
		return nil
	}
	item := m.desiredMeta[streamID]
	if keepAuto {
		if autoItem, ok := m.desiredAutoStart[streamID]; ok {
			item = autoItem
		}
	}
	sources := normalizeDesiredSources(item.Sources, strings.TrimSpace(item.SourceURL))
	sourceURL, sourceID, sourceIdx := pickDesiredSource(sources, 0)
	if isClusterRelayURL(sourceURL) {
		return nil
	}
	req := startRequest{
		streamID:        streamID,
		source:          sourceURL,
		userAgent:       strings.TrimSpace(item.UserAgent),
		httpReferrer:    strings.TrimSpace(item.HTTPReferrer),
		customHeaders:   item.CustomHeaders,
		ffmpegProfileID: strings.TrimSpace(item.FFmpegProfileID),
		idleTimeout:     effectiveOnDemandIdleTimeout(item.OnDemandIdleTimeoutSec, m.idleTimeout),
		auto:            keepAuto,
		readyAt:         time.Now(),
		sourceOptions:   sources,
		sourceIndex:     sourceIdx,
		currentSourceID: sourceID,
	}
	m.enqueueStartLocked(req)
	return nil
}

func (m *streamManager) ReconcileDesired(desired []desiredAutoStartStream) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	desiredSet := map[string]bool{}
	catalogSet := map[string]bool{}
	for key := range m.desiredMeta {
		catalogSet[key] = true
	}
	nextDesiredMeta := map[string]desiredAutoStartStream{}
	for _, item := range desired {
		key := strings.TrimSpace(item.ID)
		if key == "" {
			continue
		}
		desiredSet[key] = true
		nextDesiredMeta[key] = item
		sources := normalizeDesiredSources(item.Sources, strings.TrimSpace(item.SourceURL))
		effectiveIdleTimeout := effectiveOnDemandIdleTimeout(item.OnDemandIdleTimeoutSec, m.idleTimeout)
		relayURL, _, _ := pickDesiredSource(sources, 0)
		if isClusterRelayURL(relayURL) {
			if proc, exists := m.streams[key]; exists && proc != nil {
				m.stopFFmpegProcess(key, proc, "cascade_relay")
				delete(m.streams, key)
			}
			delete(m.pendingStarts, key)
			delete(m.restartBlockedUntil, key)
			delete(m.startingStreams, key)
			continue
		}
		proc, exists := m.streams[key]
		if exists && proc != nil {
			proc.idleTimeout = effectiveIdleTimeout
		}
		if until, _, forced := m.forcedOnDemandStatusLocked(key, now); forced {
			if exists && proc != nil && proc.auto {
				req := m.startRequestFromProc(proc, until)
				req.auto = true
				req.honorSourceProbe = true
				m.stopFFmpegProcess(key, proc, "toxic_forced_on_demand")
				delete(m.streams, key)
				m.enqueueStartLocked(req)
			}
			if !exists {
				sourceURL, sourceID, sourceIdx := pickDesiredSource(sources, 0)
				m.enqueueStartLocked(startRequest{
					streamID:         key,
					source:           sourceURL,
					userAgent:        strings.TrimSpace(item.UserAgent),
					httpReferrer:     strings.TrimSpace(item.HTTPReferrer),
					customHeaders:    item.CustomHeaders,
					ffmpegProfileID:  strings.TrimSpace(item.FFmpegProfileID),
					idleTimeout:      effectiveIdleTimeout,
					auto:             true,
					honorSourceProbe: true,
					readyAt:          until,
					sourceOptions:    sources,
					sourceIndex:      sourceIdx,
					currentSourceID:  sourceID,
				})
			}
			continue
		}
		if exists {
			proc.auto = true
			proc.sourceOptions = sources
			preferredIdx := 0
			if idx, ok := findDesiredSourceIndex(sources, proc.currentSourceID, strings.TrimSpace(proc.source), proc.sourceIndex); ok {
				preferredIdx = idx
			}
			nextSourceURL, nextSourceID, nextSourceIdx := pickDesiredSource(sources, preferredIdx)
			nextSourceURL = strings.TrimSpace(nextSourceURL)
			proc.sourceIndex = nextSourceIdx
			proc.currentSourceID = nextSourceID
			if nextSourceURL != "" && !strings.EqualFold(strings.TrimSpace(proc.source), nextSourceURL) {
				// Apply desired source changes immediately for already-running streams.
				// Needed when a stream is reassigned to a different per-LB input.
				m.stopFFmpegProcess(key, proc, "desired_source_updated")
				delete(m.streams, key)
				delete(m.pendingStarts, key)
				delete(m.restartBlockedUntil, key)
				m.enqueueStartLocked(startRequest{
					streamID:         key,
					source:           nextSourceURL,
					userAgent:        strings.TrimSpace(item.UserAgent),
					httpReferrer:     strings.TrimSpace(item.HTTPReferrer),
					customHeaders:    item.CustomHeaders,
					ffmpegProfileID:  strings.TrimSpace(item.FFmpegProfileID),
					idleTimeout:      effectiveIdleTimeout,
					auto:             true,
					honorSourceProbe: true,
					readyAt:          time.Now(),
					sourceOptions:    sources,
					sourceIndex:      nextSourceIdx,
					currentSourceID:  nextSourceID,
				})
			}
			continue
		}
		sourceURL, sourceID, sourceIdx := pickDesiredSource(sources, 0)
		m.enqueueStartLocked(startRequest{
			streamID:         key,
			source:           sourceURL,
			userAgent:        strings.TrimSpace(item.UserAgent),
			httpReferrer:     strings.TrimSpace(item.HTTPReferrer),
			customHeaders:    item.CustomHeaders,
			ffmpegProfileID:  strings.TrimSpace(item.FFmpegProfileID),
			idleTimeout:      effectiveIdleTimeout,
			auto:             true,
			honorSourceProbe: true,
			readyAt:          time.Now(),
			sourceOptions:    sources,
			sourceIndex:      sourceIdx,
			currentSourceID:  sourceID,
		})
	}
	for streamID, proc := range m.streams {
		if desiredSet[streamID] {
			continue
		}
		if catalogSet[streamID] {
			// Keep streams that still belong to this LB catalog (e.g. on-demand
			// currently watched sessions), even if they are not autostart.
			proc.auto = false
			if item, ok := m.desiredMeta[streamID]; ok {
				proc.idleTimeout = effectiveOnDemandIdleTimeout(item.OnDemandIdleTimeoutSec, m.idleTimeout)
				proc.sourceOptions = normalizeDesiredSources(item.Sources, strings.TrimSpace(item.SourceURL))
			}
			continue
		}
		m.stopFFmpegProcess(streamID, proc, "autostart_removed")
		delete(m.streams, streamID)
		delete(m.pendingStarts, streamID)
		delete(m.restartBlockedUntil, streamID)
	}
	for streamID, req := range m.pendingStarts {
		if desiredSet[streamID] {
			continue
		}
		if catalogSet[streamID] {
			req.auto = false
			if item, ok := m.desiredMeta[streamID]; ok {
				req.idleTimeout = effectiveOnDemandIdleTimeout(item.OnDemandIdleTimeoutSec, m.idleTimeout)
				req.sourceOptions = normalizeDesiredSources(item.Sources, strings.TrimSpace(item.SourceURL))
			}
			m.pendingStarts[streamID] = req
			continue
		}
		delete(m.pendingStarts, streamID)
		delete(m.restartBlockedUntil, streamID)
	}
	// Merge autostart metadata over the catalog so Touch has source data for
	// both on-demand and autostart streams.
	if m.desiredMeta == nil {
		m.desiredMeta = map[string]desiredAutoStartStream{}
	}
	for streamID, item := range nextDesiredMeta {
		m.desiredMeta[streamID] = item
	}
	m.desiredAutoStart = nextDesiredMeta
	m.ensureDesiredAutostartLocked(now)
}

func (m *streamManager) SetDesiredCatalog(catalog []desiredAutoStartStream) {
	if len(catalog) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := make(map[string]desiredAutoStartStream, len(catalog))
	for _, item := range catalog {
		key := strings.TrimSpace(item.ID)
		if key == "" {
			continue
		}
		next[key] = item
	}
	m.desiredMeta = next
}

func (m *streamManager) isDesiredAutostartLocked(streamID string) bool {
	_, ok := m.desiredAutoStart[strings.TrimSpace(streamID)]
	return ok
}

func (m *streamManager) EnsureDesiredAutostart() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureDesiredAutostartLocked(time.Now())
}

func (m *streamManager) ensureDesiredAutostartLocked(now time.Time) {
	if len(m.desiredAutoStart) == 0 {
		return
	}
	for streamID, item := range m.desiredAutoStart {
		if strings.TrimSpace(streamID) == "" {
			continue
		}
		if _, running := m.streams[streamID]; running {
			continue
		}
		if _, pending := m.pendingStarts[streamID]; pending {
			continue
		}
		if m.startingStreams[streamID] {
			continue
		}
		if until, _, forced := m.forcedOnDemandStatusLocked(streamID, now); forced {
			if now.Before(until) {
				continue
			}
		}
		sources := normalizeDesiredSources(item.Sources, strings.TrimSpace(item.SourceURL))
		sourceURL, sourceID, sourceIdx := pickDesiredSource(sources, 0)
		if isClusterRelayURL(sourceURL) {
			continue
		}
		m.enqueueStartLocked(startRequest{
			streamID:         streamID,
			source:           sourceURL,
			userAgent:        strings.TrimSpace(item.UserAgent),
			httpReferrer:     strings.TrimSpace(item.HTTPReferrer),
			customHeaders:    item.CustomHeaders,
			ffmpegProfileID:  strings.TrimSpace(item.FFmpegProfileID),
			idleTimeout:      effectiveOnDemandIdleTimeout(item.OnDemandIdleTimeoutSec, m.idleTimeout),
			auto:             true,
			honorSourceProbe: true,
			readyAt:          now,
			sourceOptions:    sources,
			sourceIndex:      sourceIdx,
			currentSourceID:  sourceID,
		})
	}
}

func (m *streamManager) ResolveDirectPlaybackSource(streamID string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item, ok := m.desiredMeta[strings.TrimSpace(streamID)]
	if !ok {
		return "", false
	}
	if !isVODLikeStreamType(item.StreamType, item.BouquetType) {
		return "", false
	}
	sources := normalizeDesiredSources(item.Sources, strings.TrimSpace(item.SourceURL))
	sourceURL, _, _ := pickDesiredSource(sources, 0)
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return "", false
	}
	return sourceURL, true
}

func (m *streamManager) IsDirectPlaybackStream(streamID string) bool {
	_, ok := m.ResolveDirectPlaybackSource(streamID)
	return ok
}

func (m *streamManager) Cleanup() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for streamID, proc := range m.streams {
		if proc.auto {
			continue
		}
		idleTimeout := proc.idleTimeout
		if idleTimeout <= 0 {
			idleTimeout = m.idleTimeout
		}
		if now.Sub(proc.lastSeen) > idleTimeout {
			m.stopFFmpegProcess(streamID, proc, "idle_timeout")
			delete(m.streams, streamID)
			delete(m.pendingStarts, streamID)
			delete(m.restartBlockedUntil, streamID)
		}
	}
}

func (m *streamManager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.streams)
}

const (
	restartOfflineAfterOutput  = 60 * time.Second
	restartOfflineBeforeOutput = 180 * time.Second
)

func pendingRuntimeStatus(req startRequest, now time.Time) string {
	if !req.lastOutputAt.IsZero() {
		if now.Sub(req.lastOutputAt) >= restartOfflineAfterOutput {
			return "offline"
		}
	} else {
		start := req.downSince
		if start.IsZero() {
			start = now
		}
		if now.Sub(start) >= restartOfflineBeforeOutput {
			return "offline"
		}
	}
	if req.sourceSwitchCount > 0 && !req.lastSwitchAt.IsZero() && now.Sub(req.lastSwitchAt) <= 30*time.Second {
		return "switching_source"
	}
	return "restarting"
}

func (m *streamManager) RuntimeSnapshot() []runtimeSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]runtimeSnapshot, 0, len(m.streams)+len(m.pendingStarts))
	seen := map[string]bool{}
	now := time.Now()
	for streamID, proc := range m.streams {
		if proc == nil {
			continue
		}
		status := strings.TrimSpace(proc.runtimeStatus)
		if status == "" {
			status = "running"
		}
		snap := runtimeSnapshot{
			StreamID:        streamID,
			CurrentSourceID: proc.currentSourceID,
			RuntimeStatus:   status,
			RestartCount:    proc.restartCount,
			SourceFailCount: proc.sourceFailCount,
			LastError:       strings.TrimSpace(proc.lastError),
		}
		if until, _, forced := m.forcedOnDemandStatusLocked(streamID, now); forced {
			snap.RuntimeStatus = "on_demand_forced"
			snap.ForcedOnDemandUntil = until.UTC().Format(time.RFC3339)
		}
		if !proc.lastOKAt.IsZero() {
			snap.LastOKAt = proc.lastOKAt.UTC().Format(time.RFC3339)
		}
		if !proc.lastOutputAt.IsZero() {
			snap.LastOutputAt = proc.lastOutputAt.UTC().Format(time.RFC3339)
		}
		if !proc.lastSwitchAt.IsZero() {
			snap.LastSwitchAt = proc.lastSwitchAt.UTC().Format(time.RFC3339)
		}
		out = append(out, snap)
		seen[streamID] = true
	}
	for streamID, req := range m.pendingStarts {
		if seen[streamID] {
			continue
		}
		status := pendingRuntimeStatus(req, now)
		snap := runtimeSnapshot{
			StreamID:        streamID,
			CurrentSourceID: req.currentSourceID,
			RuntimeStatus:   status,
			RestartCount:    req.restartCount,
			SourceFailCount: req.sourceFailCount,
			LastError:       strings.TrimSpace(req.lastError),
		}
		if !req.lastOutputAt.IsZero() {
			snap.LastOutputAt = req.lastOutputAt.UTC().Format(time.RFC3339)
			snap.LastOKAt = snap.LastOutputAt
		}
		if until, _, forced := m.forcedOnDemandStatusLocked(streamID, now); forced {
			snap.RuntimeStatus = "on_demand_forced"
			snap.ForcedOnDemandUntil = until.UTC().Format(time.RFC3339)
		}
		if !req.lastSwitchAt.IsZero() {
			snap.LastSwitchAt = req.lastSwitchAt.UTC().Format(time.RFC3339)
		}
		out = append(out, snap)
	}
	return out
}

func (m *streamManager) applyToxicPolicyLocked(streamID string, now time.Time, lastError string) (bool, time.Time, string) {
	streamID = strings.TrimSpace(streamID)
	if streamID == "" {
		return false, time.Time{}, ""
	}
	cfg := normalizeWatchdogConfig(m.watchdogCfg)
	if !cfg.ToxicAutoOnDemandEnabled {
		return false, time.Time{}, ""
	}
	if until, reason, forced := m.forcedOnDemandStatusLocked(streamID, now); forced {
		return true, until, firstNonEmpty(reason, "toxic stream forced on-demand")
	}
	lowerErr := strings.ToLower(strings.TrimSpace(lastError))
	if lowerErr == "" {
		return false, time.Time{}, ""
	}
	matched := false
	for _, needle := range cfg.toxicNeedles() {
		if strings.Contains(lowerErr, needle) {
			matched = true
			break
		}
	}
	if !matched {
		return false, time.Time{}, ""
	}
	window := time.Duration(cfg.ToxicWindowSec) * time.Second
	cooldown := time.Duration(cfg.ToxicCooldownSec) * time.Second
	counter := m.toxicCounters[streamID]
	if counter.WindowStart.IsZero() || now.Sub(counter.WindowStart) > window {
		counter.WindowStart = now
		counter.Count = 0
	}
	counter.Count++
	if counter.Count < cfg.ToxicErrorThreshold {
		m.toxicCounters[streamID] = counter
		return false, time.Time{}, ""
	}
	until := now.Add(cooldown)
	reason := fmt.Sprintf("toxic stream auto on-demand (%d errors/%ds): %s", counter.Count, cfg.ToxicWindowSec, strings.TrimSpace(lastError))
	m.forcedOnDemandUntil[streamID] = until
	m.forcedOnDemandCause[streamID] = reason
	delete(m.toxicCounters, streamID)
	log.Printf("stream toxic quarantine stream_id=%s until=%s reason=%s", streamID, until.UTC().Format(time.RFC3339), reason)
	return true, until, reason
}

func (m *streamManager) forcedOnDemandStatusLocked(streamID string, now time.Time) (time.Time, string, bool) {
	streamID = strings.TrimSpace(streamID)
	if streamID == "" {
		return time.Time{}, "", false
	}
	until, ok := m.forcedOnDemandUntil[streamID]
	if !ok || until.IsZero() {
		return time.Time{}, "", false
	}
	if now.Before(until) {
		return until, strings.TrimSpace(m.forcedOnDemandCause[streamID]), true
	}
	delete(m.forcedOnDemandUntil, streamID)
	delete(m.forcedOnDemandCause, streamID)
	delete(m.toxicCounters, streamID)
	return time.Time{}, "", false
}

func (m *streamManager) releaseExpiredForcedOnDemandLocked(now time.Time) int {
	released := 0
	for streamID, until := range m.forcedOnDemandUntil {
		if until.IsZero() || now.Before(until) {
			continue
		}
		delete(m.forcedOnDemandUntil, streamID)
		delete(m.forcedOnDemandCause, streamID)
		delete(m.toxicCounters, streamID)
		released++
	}
	return released
}

func (m *streamManager) SetFFmpegConfig(cfg desiredFFmpegConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prev := m.ffmpegCfg
	hash := buildFFmpegConfigHash(cfg)
	restartNeeded := hash != m.cfgHash || (cfg.RestartNonce > 0 && cfg.RestartNonce != prev.RestartNonce)
	m.ffmpegCfg = cfg
	m.cfgHash = hash
	if !restartNeeded || len(m.streams) == 0 {
		return
	}
	for streamID, proc := range m.streams {
		req := m.startRequestFromProc(proc, time.Now())
		m.stopFFmpegProcess(streamID, proc, "ffmpeg_profile_updated")
		delete(m.streams, streamID)
		m.enqueueStartLocked(req)
	}
}

func (m *streamManager) SetWatchdogConfig(cfg desiredWatchdogConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.watchdogCfg = normalizeWatchdogConfig(cfg)
}

func (m *streamManager) WatchdogApplyNonce() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return normalizeWatchdogConfig(m.watchdogCfg).ApplyNonce
}

const (
	onDemandProbeSizeCeiling = 20000000
	onDemandAnalyzeCeiling   = 20000000
)

func (m *streamManager) startFFmpegProcess(streamID string, claims jwt.MapClaims, sourceOverride string, userAgent string, httpReferrer string, customHeaders map[string]string, ffmpegProfileID string, dnsFallback bool, onDemand bool) (*streamProc, error) {
	source := strings.TrimSpace(sourceOverride)
	if source == "" {
		source = renderSource(m.cfg.StreamSourceTpl, streamID)
	}
	if strings.TrimSpace(source) == "" {
		return nil, fmt.Errorf("missing STREAM_SOURCE_TEMPLATE for stream_id=%s", streamID)
	}
	ffmpegSource, hostHeader, err := prepareFFmpegSource(source, dnsFallback)
	if err != nil {
		return nil, err
	}
	usesHTTPInputOptions := strings.HasPrefix(strings.ToLower(strings.TrimSpace(ffmpegSource)), "http://") ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(ffmpegSource)), "https://")

	outDir := filepath.Join(m.cfg.FFMPEGOutputRoot, streamID)
	if n := killLeftoverFFmpegForOutputDir(outDir, nil); n > 0 {
		log.Printf("stream start killed leftover ffmpeg stream_id=%s count=%d", streamID, n)
	}
	if left := waitNoFFmpegForOutputDir(outDir, 3*time.Second); left > 0 {
		return nil, fmt.Errorf("refusing start stream_id=%s leftover ffmpeg=%d", streamID, left)
	}
	// Always wipe leftovers before start (watchdog/manual restart safety).
	cleanStreamOutputDir(outDir)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	listFile := filepath.Join(outDir, "index.m3u8")
	segmentPattern := filepath.Join(outDir, "%05d.ts")

	ctx, cancel := context.WithCancel(context.Background())
	activeCfg := resolveEffectiveFFmpegConfig(m.ffmpegCfg, strings.TrimSpace(ffmpegProfileID))
	args := buildFFmpegPreInputArgs(activeCfg, strings.TrimSpace(userAgent), usesHTTPInputOptions)
	if onDemand {
		args = clampOnDemandProbeArgs(args)
	}
	headerLines := []string{}
	if hostHeader != "" {
		headerLines = append(headerLines, "Host: "+hostHeader)
	}
	if strings.TrimSpace(httpReferrer) != "" {
		headerLines = append(headerLines, "Referer: "+strings.TrimSpace(httpReferrer))
	}
	for k, v := range customHeaders {
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		if key == "" || val == "" {
			continue
		}
		lk := strings.ToLower(key)
		if lk == "host" || lk == "user-agent" || lk == "referer" {
			continue
		}
		headerLines = append(headerLines, key+": "+val)
	}
	if usesHTTPInputOptions && len(headerLines) > 0 {
		args = append(args, "-headers", strings.Join(headerLines, "\r\n")+"\r\n")
	}
	args = append(args, "-i", ffmpegSource)
	args = append(args, buildFFmpegPostInputArgs(activeCfg, listFile, segmentPattern)...)
	ffmpegBin := resolveFFMPEGBin(m.cfg.FFMPEGBin)
	cmd := exec.CommandContext(ctx, ffmpegBin, args...)
	configureFFmpegCmd(cmd)
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	var stderrTailMu sync.Mutex
	stderrTail := make([]string, 0, 24)
	go func(stream string, r io.Reader) {
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			if (m.ffmpegCfg.DebugLogs || m.cfg.LBFFmpegDebugLogs) && shouldEmitFFmpegDebugLine(line) {
				log.Printf("ffmpeg stderr stream_id=%s line=%s", stream, line)
			}
			stderrTailMu.Lock()
			if len(stderrTail) >= 24 {
				stderrTail = stderrTail[1:]
			}
			stderrTail = append(stderrTail, line)
			stderrTailMu.Unlock()
		}
		if scanErr := scanner.Err(); scanErr != nil {
			log.Printf("ffmpeg stderr scan failed stream_id=%s err=%v", stream, scanErr)
		}
	}(streamID, stderrPipe)
	log.Printf("stream start stream_id=%s pid=%d", streamID, cmd.Process.Pid)
	go func(localCmd *exec.Cmd, localStreamID string) {
		if err := localCmd.Wait(); err != nil {
			stderrTailMu.Lock()
			tail := strings.Join(stderrTail, " | ")
			stderrTailMu.Unlock()
			if strings.TrimSpace(tail) != "" {
				log.Printf("stream process exited stream_id=%s err=%v ffmpeg_stderr=%s", localStreamID, err, tail)
			} else {
				log.Printf("stream process exited stream_id=%s err=%v", localStreamID, err)
			}
			dnsResolveErr := strings.Contains(strings.ToLower(tail), "failed to resolve hostname")
			m.mu.Lock()
			if current, ok := m.streams[localStreamID]; ok && current != nil && current.cmd == localCmd {
				if !current.suppressRestart {
					if externalStreamMonitorActive(m.cfg) {
						current.runtimeStatus = "offline"
						current.lastError = strings.TrimSpace(tail)
						if current.lastError == "" {
							current.lastError = err.Error()
						}
					} else {
						m.handleFailureLocked(localStreamID, current, time.Now(), tail, dnsResolveErr)
					}
				} else {
					delete(m.streams, localStreamID)
				}
			}
			m.mu.Unlock()
			return
		}
		log.Printf("stream process exited stream_id=%s", localStreamID)
		m.mu.Lock()
		if current, ok := m.streams[localStreamID]; ok && current != nil && current.cmd == localCmd {
			if !current.suppressRestart {
				if externalStreamMonitorActive(m.cfg) {
					current.runtimeStatus = "offline"
					current.lastError = "ffmpeg exited"
				} else {
					m.handleFailureLocked(localStreamID, current, time.Now(), "ffmpeg exited", false)
				}
			} else {
				delete(m.streams, localStreamID)
			}
		}
		m.mu.Unlock()
	}(cmd, streamID)

	_ = claims
	return &streamProc{
		startedAt:       time.Now(),
		lastSeen:        time.Now(),
		idleTimeout:     m.idleTimeout,
		cancel:          cancel,
		cmd:             cmd,
		outDir:          outDir,
		streamID:        streamID,
		source:          source,
		userAgent:       strings.TrimSpace(userAgent),
		httpReferrer:    strings.TrimSpace(httpReferrer),
		customHeaders:   customHeaders,
		ffmpegProfileID: strings.TrimSpace(ffmpegProfileID),
		dnsFallback:     dnsFallback,
	}, nil
}

func resolveEffectiveFFmpegConfig(cfg desiredFFmpegConfig, profileID string) desiredFFmpegConfig {
	target := strings.TrimSpace(profileID)
	if target == "" {
		target = strings.TrimSpace(cfg.ProfileID)
	}
	if target == "" {
		return cfg
	}
	for _, p := range cfg.Profiles {
		if strings.TrimSpace(p.ID) != target {
			continue
		}
		next := cfg
		next.Options = p.Options
		next.ProfileID = target
		return next
	}
	return cfg
}

func buildFFmpegConfigHash(cfg desiredFFmpegConfig) string {
	raw, _ := json.Marshal(cfg)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func buildFFmpegPreInputArgs(cfg desiredFFmpegConfig, streamUserAgent string, usesHTTPInputOptions bool) []string {
	options := cfg.Options
	if len(options) == 0 {
		options = defaultFFmpegProfileOptions()
	}
	out := []string{}
	hasUserAgent := false
	effectiveUserAgent := strings.TrimSpace(streamUserAgent)
	if effectiveUserAgent == "" {
		effectiveUserAgent = "Kalyx"
	}
	for _, opt := range options {
		if !opt.Enabled || strings.TrimSpace(opt.Phase) != "pre_input" {
			continue
		}
		arg := strings.TrimSpace(opt.Arg)
		if arg == "" {
			continue
		}
		val := strings.TrimSpace(opt.Value)
		if opt.ID == "user_agent" && strings.TrimSpace(streamUserAgent) != "" {
			val = strings.TrimSpace(streamUserAgent)
		}
		if opt.ID == "user_agent" || strings.EqualFold(arg, "-user_agent") {
			if !usesHTTPInputOptions {
				continue
			}
			hasUserAgent = true
		}
		out = append(out, arg)
		if val != "" {
			out = append(out, val)
		}
	}
	// Safety net: some origins (e.g. Cloudflare-protected) reject empty/default UA.
	// Always send a sane UA even if profile accidentally removed/disabled user_agent.
	if usesHTTPInputOptions && !hasUserAgent {
		out = append(out, "-user_agent", effectiveUserAgent)
	}
	return out
}

func buildFFmpegPostInputArgs(cfg desiredFFmpegConfig, listFile string, segmentPattern string) []string {
	options := cfg.Options
	if len(options) == 0 {
		options = defaultFFmpegProfileOptions()
	}
	out := []string{}
	outputPattern := segmentPattern
	muxFormat := "segment"
	hasSegmentWrap := false
	for _, opt := range options {
		if !opt.Enabled || strings.TrimSpace(opt.Phase) != "post_input" {
			continue
		}
		arg := strings.TrimSpace(opt.Arg)
		val := strings.TrimSpace(opt.Value)
		val = strings.ReplaceAll(val, "{segment_list}", listFile)
		val = strings.ReplaceAll(val, "{segment_pattern}", segmentPattern)
		if strings.TrimSpace(opt.ID) == "segment_list_flags" {
			val = normalizeSegmentListFlags(val)
		}
		if strings.EqualFold(arg, "-f") && strings.TrimSpace(val) != "" {
			muxFormat = strings.ToLower(strings.TrimSpace(val))
		}
		if strings.EqualFold(arg, "-segment_wrap") {
			hasSegmentWrap = true
		}
		// Keep output file argument LAST, otherwise ffmpeg reports:
		// "Trailing options were found on the commandline."
		if strings.TrimSpace(opt.ID) == "segment_pattern" || (arg == "" && val != "") {
			if val != "" {
				outputPattern = val
			}
			continue
		}
		if arg != "" {
			out = append(out, arg)
		}
		if val != "" {
			out = append(out, val)
		}
	}
	if strings.TrimSpace(outputPattern) == "" {
		outputPattern = segmentPattern
	}
	if muxFormat == "segment" && !hasSegmentWrap {
		// Segment muxer keeps writing new files forever unless wrap is set.
		// Keep a bounded ring of segment files to prevent disk fill.
		out = append(out, "-segment_wrap", "24")
	}
	out = append(out, outputPattern)
	return out
}

func normalizeSegmentListFlags(raw string) string {
	v := strings.TrimSpace(strings.ToLower(raw))
	if v == "" {
		return ""
	}
	v = strings.ReplaceAll(v, "+", ",")
	parts := strings.Split(v, ",")
	allow := map[string]bool{
		"live":  true,
		"cache": true,
	}
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || !allow[p] || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return strings.Join(out, "+")
}

func defaultFFmpegProfileOptions() []ffmpegProfileOption {
	return []ffmpegProfileOption{
		{ID: "y", Arg: "-y", Enabled: true, Phase: "pre_input"},
		{ID: "nostdin", Arg: "-nostdin", Enabled: true, Phase: "pre_input"},
		{ID: "hide_banner", Arg: "-hide_banner", Enabled: true, Phase: "pre_input"},
		{ID: "loglevel", Arg: "-loglevel", Value: "warning", Enabled: true, Phase: "pre_input"},
		{ID: "err_detect", Arg: "-err_detect", Value: "ignore_err", Enabled: false, Phase: "pre_input"},
		{ID: "user_agent", Arg: "-user_agent", Value: "Kalyx", Enabled: true, Phase: "pre_input"},
		{ID: "fflags", Arg: "-fflags", Value: "+genpts", Enabled: false, Phase: "pre_input"},
		{ID: "async", Arg: "-async", Value: "1", Enabled: false, Phase: "pre_input"},
		{ID: "re", Arg: "-re", Enabled: false, Phase: "pre_input"},
		{ID: "reconnect", Arg: "-reconnect", Value: "1", Enabled: true, Phase: "pre_input"},
		{ID: "reconnect_streamed", Arg: "-reconnect_streamed", Value: "1", Enabled: true, Phase: "pre_input"},
		{ID: "reconnect_delay_max", Arg: "-reconnect_delay_max", Value: "5", Enabled: true, Phase: "pre_input"},
		{ID: "rw_timeout", Arg: "-rw_timeout", Value: "15000000", Enabled: true, Phase: "pre_input"},
		{ID: "probesize", Arg: "-probesize", Value: "20000000", Enabled: true, Phase: "pre_input"},
		{ID: "analyzeduration", Arg: "-analyzeduration", Value: "20000000", Enabled: true, Phase: "pre_input"},

		{ID: "map_v", Arg: "-map", Value: "0:v?", Enabled: true, Phase: "post_input"},
		{ID: "map_a", Arg: "-map", Value: "0:a?", Enabled: true, Phase: "post_input"},
		{ID: "map_s", Arg: "-map", Value: "0:s?", Enabled: true, Phase: "post_input"},
		{ID: "vcodec", Arg: "-c:v", Value: "copy", Enabled: true, Phase: "post_input"},
		{ID: "acodec", Arg: "-c:a", Value: "copy", Enabled: true, Phase: "post_input"},
		{ID: "scodec", Arg: "-c:s", Value: "copy", Enabled: true, Phase: "post_input"},
		{ID: "individual_header_trailer", Arg: "-individual_header_trailer", Value: "0", Enabled: false, Phase: "post_input"},
		{ID: "format", Arg: "-f", Value: "segment", Enabled: true, Phase: "post_input"},
		{ID: "segment_format", Arg: "-segment_format", Value: "mpegts", Enabled: true, Phase: "post_input"},
		{ID: "segment_time", Arg: "-segment_time", Value: "10", Enabled: true, Phase: "post_input"},
		{ID: "segment_list_size", Arg: "-segment_list_size", Value: "6", Enabled: true, Phase: "post_input"},
		{ID: "segment_wrap", Arg: "-segment_wrap", Value: "24", Enabled: true, Phase: "post_input"},
		{ID: "segment_format_options", Arg: "-segment_format_options", Value: "mpegts_flags=+initial_discontinuity:mpegts_copyts=1", Enabled: true, Phase: "post_input"},
		{ID: "segment_list_type", Arg: "-segment_list_type", Value: "m3u8", Enabled: true, Phase: "post_input"},
		{ID: "segment_list_flags", Arg: "-segment_list_flags", Value: "live", Enabled: true, Phase: "post_input"},
		{ID: "segment_list", Arg: "-segment_list", Value: "{segment_list}", Enabled: true, Phase: "post_input"},
		{ID: "segment_pattern", Arg: "", Value: "{segment_pattern}", Enabled: true, Phase: "post_input"},
	}
}

func resolveFFMPEGBin(configured string) string {
	candidates := []string{
		strings.TrimSpace(configured),
		"/opt/kalyx/bin/ffmpeg",
		"/kalyx/bin/ffmpeg",
		"ffmpeg",
	}
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		if !strings.Contains(candidate, "/") {
			return candidate
		}
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		if info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return "ffmpeg"
}

func resolveFFProbeBin() string {
	ffmpegBin := resolveFFMPEGBin("")
	dir := filepath.Dir(ffmpegBin)
	candidates := []string{
		filepath.Join(dir, "ffprobe"),
		"/opt/kalyx/bin/ffprobe",
		"/kalyx/bin/ffprobe",
		"ffprobe",
	}
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		if !strings.Contains(candidate, string(filepath.Separator)) && !strings.Contains(candidate, "/") {
			if path, err := exec.LookPath(candidate); err == nil {
				return path
			}
			continue
		}
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		if info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return "ffprobe"
}

func cleanStreamOutputDir(outDir string) {
	outDir = strings.TrimSpace(outDir)
	if outDir == "" || outDir == "." || outDir == string(filepath.Separator) {
		return
	}
	for attempt := 0; attempt < 6; attempt++ {
		_ = os.RemoveAll(outDir)
		if _, err := os.Stat(outDir); os.IsNotExist(err) {
			return
		}
		// Retry briefly: ffmpeg may still hold segment files right after Kill.
		time.Sleep(time.Duration(40*(attempt+1)) * time.Millisecond)
	}
	// Best-effort file-level wipe if directory itself cannot be removed yet.
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(outDir, entry.Name()))
	}
}

func waitFFmpegProcessRelease(cmd *exec.Cmd, timeout time.Duration) {
	if cmd == nil || cmd.Process == nil || timeout <= 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cmd.ProcessState != nil {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func killLeftoverFFmpegForOutputDir(outDir string, keepPIDs map[int]bool) int {
	if runtime.GOOS != "linux" {
		return 0
	}
	outDir = filepath.Clean(strings.TrimSpace(outDir))
	if outDir == "" || outDir == "." || outDir == "/" {
		return 0
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	killed := 0
	for _, ent := range entries {
		pid, convErr := strconv.Atoi(ent.Name())
		if convErr != nil || pid <= 1 {
			continue
		}
		if keepPIDs[pid] {
			continue
		}
		comm, _ := os.ReadFile("/proc/" + ent.Name() + "/comm")
		if !strings.Contains(strings.ToLower(string(comm)), "ffmpeg") {
			continue
		}
		cmdline, readErr := os.ReadFile("/proc/" + ent.Name() + "/cmdline")
		if readErr != nil {
			continue
		}
		args := strings.ReplaceAll(string(cmdline), "\x00", " ")
		if !strings.Contains(args, outDir) {
			continue
		}
		proc, findErr := os.FindProcess(pid)
		if findErr != nil {
			continue
		}
		if killErr := proc.Kill(); killErr == nil {
			killed++
		}
	}
	return killed
}

func ffmpegPIDsForOutputDir(outDir string, keepPIDs map[int]bool) []int {
	if runtime.GOOS != "linux" {
		return nil
	}
	outDir = filepath.Clean(strings.TrimSpace(outDir))
	if outDir == "" || outDir == "." || outDir == "/" {
		return nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	out := make([]int, 0, 4)
	for _, ent := range entries {
		pid, convErr := strconv.Atoi(ent.Name())
		if convErr != nil || pid <= 1 {
			continue
		}
		if keepPIDs[pid] {
			continue
		}
		comm, _ := os.ReadFile("/proc/" + ent.Name() + "/comm")
		if !strings.Contains(strings.ToLower(string(comm)), "ffmpeg") {
			continue
		}
		cmdline, readErr := os.ReadFile("/proc/" + ent.Name() + "/cmdline")
		if readErr != nil {
			continue
		}
		args := strings.ReplaceAll(string(cmdline), "\x00", " ")
		if !strings.Contains(args, outDir) {
			continue
		}
		out = append(out, pid)
	}
	return out
}

func waitNoFFmpegForOutputDir(outDir string, timeout time.Duration) int {
	deadline := time.Now().Add(timeout)
	for {
		pids := ffmpegPIDsForOutputDir(outDir, nil)
		if len(pids) == 0 {
			return 0
		}
		if time.Now().After(deadline) {
			return len(pids)
		}
		for _, pid := range pids {
			if proc, err := os.FindProcess(pid); err == nil {
				_ = proc.Kill()
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
}

func isKalyxFFmpegCmdline(args string) bool {
	args = strings.ToLower(args)
	return strings.Contains(args, "/kalyx-streams") ||
		strings.Contains(args, "kalyx-streams/") ||
		strings.Contains(args, "/tmp/kalyx-streams")
}

func countKalyxFFmpegProcesses() int {
	if runtime.GOOS != "linux" {
		return 0
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	n := 0
	for _, ent := range entries {
		if _, convErr := strconv.Atoi(ent.Name()); convErr != nil {
			continue
		}
		comm, _ := os.ReadFile("/proc/" + ent.Name() + "/comm")
		if strings.TrimSpace(strings.ToLower(string(comm))) != "ffmpeg" {
			continue
		}
		cmdline, readErr := os.ReadFile("/proc/" + ent.Name() + "/cmdline")
		if readErr != nil {
			continue
		}
		args := strings.ReplaceAll(string(cmdline), "\x00", " ")
		if isKalyxFFmpegCmdline(args) {
			n++
		}
	}
	return n
}

func (m *streamManager) stopFFmpegProcess(streamID string, proc *streamProc, reason string) {
	if proc != nil {
		proc.suppressRestart = true
	}
	if proc != nil && proc.cancel != nil {
		proc.cancel()
	}
	var cmd *exec.Cmd
	if proc != nil && proc.cmd != nil && proc.cmd.Process != nil {
		killFFmpegCmd(proc.cmd)
		cmd = proc.cmd
	}
	outDir := ""
	if proc != nil {
		outDir = strings.TrimSpace(proc.outDir)
	}
	if outDir == "" && strings.TrimSpace(streamID) != "" {
		outDir = filepath.Join(m.cfg.FFMPEGOutputRoot, strings.TrimSpace(streamID))
	}
	go func() {
		waitFFmpegProcessRelease(cmd, 2*time.Second)
		keepPIDs := map[int]bool{}
		m.mu.Lock()
		current := m.streams[strings.TrimSpace(streamID)]
		skipClean := current != nil && current.cmd != nil && current.cmd != cmd
		if skipClean && current.cmd.Process != nil {
			keepPIDs[current.cmd.Process.Pid] = true
		}
		m.mu.Unlock()
		if n := killLeftoverFFmpegForOutputDir(outDir, keepPIDs); n > 0 {
			log.Printf("stream stop killed leftover ffmpeg stream_id=%s count=%d", streamID, n)
		}
		if !skipClean {
			cleanStreamOutputDir(outDir)
		}
	}()
	log.Printf("stream stop stream_id=%s reason=%s", streamID, reason)
}

func (m *streamManager) runStartScheduler() {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	ensureTicker := time.NewTicker(5 * time.Second)
	defer ensureTicker.Stop()
	for {
		select {
		case <-ticker.C:
			m.dispatchStartQueue()
		case <-m.startSchedulerWake:
			m.dispatchStartQueue()
		case <-ensureTicker.C:
			m.EnsureDesiredAutostart()
			m.dispatchStartQueue()
		}
	}
}

func (m *streamManager) runWatchdog() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		_ = m.RunWatchdogPass(false)
	}
}

func (m *streamManager) RunWatchdogPass(dryRun bool) watchdogPassStats {
	now := time.Now()
	m.mu.Lock()
	stats := watchdogPassStats{
		DryRun:    dryRun,
		CheckedAt: now.UTC().Format(time.RFC3339),
	}
	cfg := normalizeWatchdogConfig(m.watchdogCfg)
	stats.ReleasedForced = m.releaseExpiredForcedOnDemandLocked(now)
	if !m.lastWatchdogRun.IsZero() && now.Sub(m.lastWatchdogRun) < time.Duration(cfg.CheckEverySec)*time.Second {
		stats.Throttled = true
		m.mu.Unlock()
		return stats
	}
	m.lastWatchdogRun = now
	staleAfter := time.Duration(cfg.StaleAfterSec) * time.Second
	startupGrace := time.Duration(cfg.StartupGraceSec) * time.Second
	playabilityEvery := time.Duration(cfg.PlayabilityEverySec) * time.Second
	overload := hostOverloaded()
	type playabilityCandidate struct {
		streamID string
		outDir   string
	}
	playabilityCandidates := make([]playabilityCandidate, 0, 8)
	const maxPlayabilityProbesPerPass = 8

	for streamID, proc := range m.streams {
		if proc == nil {
			continue
		}
		stats.Checked++
		hasProc := proc.cmd != nil && proc.cmd.Process != nil
		processExited := hasProc && proc.cmd.ProcessState != nil && proc.cmd.ProcessState.Exited()
		if !hasProc || processExited {
			reason := strings.TrimSpace(proc.lastError)
			if reason == "" {
				reason = "ffmpeg process missing"
				if processExited {
					reason = "ffmpeg process exited"
				}
			}
			if overload {
				stats.Throttled = true
				continue
			}
			if dryRun {
				proc.runtimeStatus = "offline"
				proc.lastError = reason
				stats.WouldRecover++
			} else {
				if m.handleFailureLocked(streamID, proc, now, reason, false) {
					stats.ForcedOnDemand++
				}
				stats.Recovered++
			}
			continue
		}
		latestOutput, hasPlaylist, hasSegments := streamOutputState(proc.outDir)
		age := now.Sub(proc.startedAt)
		if proc.startedAt.IsZero() {
			age = startupGrace
		}
		if !latestOutput.IsZero() {
			proc.lastOutputAt = latestOutput
		}
		if age < startupGrace {
			if !latestOutput.IsZero() {
				proc.lastOKAt = latestOutput
				proc.lastOutputAt = latestOutput
				proc.downSince = time.Time{}
				proc.runtimeStatus = "running"
				proc.lastError = ""
				proc.sourceFailCount = 0
				proc.hardFailCount = 0
				proc.softFailCount = 0
				proc.exhaustedBackoff = 0
			}
			continue
		}
		failureReason := ""
		if !hasPlaylist && !hasSegments && latestOutput.IsZero() {
			failureReason = "watchdog: segment freeze/no output files"
		} else if latestOutput.IsZero() {
			failureReason = "watchdog: temporary timeout/output timestamp missing"
		} else if now.Sub(latestOutput) > staleAfter {
			failureReason = "watchdog: stale output/segment freeze"
		}
		if failureReason != "" {
			if overload {
				stats.Throttled = true
				continue
			}
			if dryRun {
				proc.runtimeStatus = "degraded"
				proc.lastError = failureReason
				stats.WouldRecover++
			} else {
				if m.handleFailureLocked(streamID, proc, now, failureReason, false) {
					stats.ForcedOnDemand++
				}
				stats.Recovered++
			}
			continue
		}
		proc.lastOKAt = latestOutput
		proc.downSince = time.Time{}
		proc.runtimeStatus = "running"
		proc.lastError = ""
		proc.sourceFailCount = 0
		proc.hardFailCount = 0
		proc.softFailCount = 0
		proc.exhaustedBackoff = 0

		if !overload && cfg.PlayabilityProbeEnabled && len(playabilityCandidates) < maxPlayabilityProbesPerPass {
			due := proc.lastPlayabilityCheckAt.IsZero() || now.Sub(proc.lastPlayabilityCheckAt) >= playabilityEvery
			if due && strings.TrimSpace(proc.outDir) != "" {
				proc.lastPlayabilityCheckAt = now
				playabilityCandidates = append(playabilityCandidates, playabilityCandidate{
					streamID: streamID,
					outDir:   proc.outDir,
				})
			}
		}
	}
	m.mu.Unlock()

	if len(playabilityCandidates) == 0 {
		return stats
	}
	if overload {
		return stats
	}

	type playabilityResult struct {
		streamID string
		reason   string
	}
	failed := make([]playabilityResult, 0)
	for _, candidate := range playabilityCandidates {
		reason, bad := probeLatestSegmentPlayability(
			candidate.outDir,
			time.Duration(cfg.PlayabilityTimeoutMs)*time.Millisecond,
			cfg.PlayabilityMaxAVSkewMs,
		)
		if bad && strings.TrimSpace(reason) != "" {
			failed = append(failed, playabilityResult{streamID: candidate.streamID, reason: reason})
		}
	}
	if len(failed) == 0 {
		return stats
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range failed {
		proc := m.streams[item.streamID]
		if proc == nil {
			continue
		}
		if dryRun {
			proc.runtimeStatus = "degraded"
			proc.lastError = item.reason
			stats.WouldRecover++
			continue
		}
		if m.handleFailureLocked(item.streamID, proc, time.Now(), item.reason, false) {
			stats.ForcedOnDemand++
		}
		stats.Recovered++
	}
	return stats
}

func (m *streamManager) dispatchStartQueue() {
	if n := countKalyxFFmpegProcesses(); n > 320 {
		log.Printf("lb-agent start queue paused kalyx_ffmpeg_count=%d", n)
		return
	}
	m.mu.Lock()
	now := time.Now()
	type candidate struct {
		streamID string
		req      startRequest
	}
	candidates := make([]candidate, 0, len(m.pendingStarts))
	for streamID, req := range m.pendingStarts {
		if _, ok := m.streams[streamID]; ok {
			delete(m.pendingStarts, streamID)
			continue
		}
		if m.startingStreams[streamID] {
			continue
		}
		if req.auto {
			if until, _, forced := m.forcedOnDemandStatusLocked(streamID, now); forced {
				if req.readyAt.Before(until) {
					req.readyAt = until
					m.pendingStarts[streamID] = req
				}
				continue
			}
		}
		if until, ok := m.restartBlockedUntil[streamID]; ok && now.Before(until) {
			req.readyAt = until
			m.pendingStarts[streamID] = req
			continue
		}
		if now.Before(req.readyAt) {
			continue
		}
		hostKey := strings.TrimSpace(req.hostKey)
		if hostKey == "" {
			hostKey = "_default"
		}
		// Viewer-triggered (on-demand) starts skip the per-host stagger so the
		// player is not stuck behind autostart/reconcile from the same provider.
		// Source failover for an already-assigned stream also skips stagger.
		if req.auto && req.sourceSwitchCount == 0 {
			if nextAt, ok := m.hostNextStart[hostKey]; ok && now.Before(nextAt) {
				continue
			}
		}
		candidates = append(candidates, candidate{streamID: streamID, req: req})
	}
	if len(candidates) == 0 {
		m.mu.Unlock()
		return
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].req.auto != candidates[j].req.auto {
			return !candidates[i].req.auto
		}
		iSwitch := candidates[i].req.sourceSwitchCount > 0
		jSwitch := candidates[j].req.sourceSwitchCount > 0
		if iSwitch != jSwitch {
			return iSwitch
		}
		if candidates[i].req.readyAt.Equal(candidates[j].req.readyAt) {
			return candidates[i].streamID < candidates[j].streamID
		}
		return candidates[i].req.readyAt.Before(candidates[j].req.readyAt)
	})
	// Start strictly one stream at a time to avoid DNS resolver spikes.
	selected := candidates[0]
	delete(m.pendingStarts, selected.streamID)
	m.startingStreams[selected.streamID] = true
	host := strings.TrimSpace(selected.req.hostKey)
	if host == "" {
		host = "_default"
	}
	if selected.req.auto {
		m.hostNextStart[host] = now.Add(1500 * time.Millisecond)
	}
	m.mu.Unlock()
	go m.startQueuedStream(selected.req)
}

func (m *streamManager) handleFailureLocked(streamID string, proc *streamProc, now time.Time, lastError string, dnsFallback bool) bool {
	if proc == nil {
		return false
	}
	proc.lastError = strings.TrimSpace(lastError)
	req := m.startRequestFromProc(proc, now.Add(4*time.Second))
	req.dnsFallback = req.dnsFallback || dnsFallback
	status := m.applyFailurePolicyLocked(&req, now, lastError, dnsFallback)
	wasForced := false
	if status != "switching_source" {
		if toxicForced, until, reason := m.applyToxicPolicyLocked(streamID, now, lastError); toxicForced {
			status = "on_demand_forced"
			req.readyAt = until
			proc.lastError = reason
			wasForced = true
		}
	}
	proc.runtimeStatus = status

	m.stopFFmpegProcess(streamID, proc, "watchdog_recovery")
	delete(m.streams, streamID)
	m.restartBlockedUntil[streamID] = req.readyAt
	req.honorSourceProbe = true
	if req.auto && !req.skipAutoStart {
		m.enqueueStartLocked(req)
	}
	return wasForced
}

func clampOnDemandProbeArgs(args []string) []string {
	seenProbe := false
	seenAnalyze := false
	out := make([]string, 0, len(args)+4)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if (arg == "-probesize" || arg == "-analyzeduration") && i+1 < len(args) {
			ceiling := int64(onDemandProbeSizeCeiling)
			if arg == "-analyzeduration" {
				ceiling = onDemandAnalyzeCeiling
				seenAnalyze = true
			} else {
				seenProbe = true
			}
			out = append(out, arg, strconv.FormatInt(ceiling, 10))
			i++
			continue
		}
		out = append(out, arg)
	}
	if !seenProbe {
		out = append(out, "-probesize", strconv.Itoa(onDemandProbeSizeCeiling))
	}
	if !seenAnalyze {
		out = append(out, "-analyzeduration", strconv.Itoa(onDemandAnalyzeCeiling))
	}
	return out
}

func probeCandidateIndexes(req startRequest, now time.Time) []int {
	n := len(req.sourceOptions)
	if n < 2 {
		return nil
	}
	start := req.sourceIndex
	if start < 0 || start >= n {
		start = 0
	}
	out := make([]int, 0, 3)
	for step := 0; step < n && len(out) < 3; step++ {
		idx := (start + step) % n
		if until, cooling := req.sourceCooldowns[idx]; cooling && until.After(now) {
			continue
		}
		if strings.TrimSpace(req.sourceOptions[idx].SourceURL) == "" {
			continue
		}
		out = append(out, idx)
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

func (m *streamManager) precheckStartSource(req *startRequest) {
	if req == nil {
		return
	}
	now := time.Now()
	candidates := probeCandidateIndexes(*req, now)
	if len(candidates) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	type probeResult struct {
		idx int
		ok  bool
	}
	results := make(chan probeResult, len(candidates))
	for _, idx := range candidates {
		idx := idx
		src := req.sourceOptions[idx]
		go func() {
			ok := probeSourcePlayable(ctx, src.SourceURL, req.userAgent, req.httpReferrer, req.customHeaders)
			results <- probeResult{idx: idx, ok: ok}
		}()
	}
	preferred := candidates[0]
	preferredDone := false
	preferredOK := false
	alt := -1
	pending := len(candidates)
	for pending > 0 {
		select {
		case res := <-results:
			pending--
			if res.idx == preferred {
				preferredDone = true
				preferredOK = res.ok
			} else if res.ok && (alt < 0 || res.idx < alt) {
				alt = res.idx
			}
			if preferredOK {
				return
			}
			if preferredDone && alt >= 0 {
				m.usePrecheckedSource(req, alt)
				return
			}
		case <-ctx.Done():
			pending = 0
		}
	}
	if !preferredOK && alt >= 0 {
		m.usePrecheckedSource(req, alt)
	}
}

func (m *streamManager) usePrecheckedSource(req *startRequest, idx int) {
	if req == nil || idx < 0 || idx >= len(req.sourceOptions) {
		return
	}
	src := req.sourceOptions[idx]
	url := strings.TrimSpace(src.SourceURL)
	if url == "" || idx == req.sourceIndex {
		return
	}
	log.Printf("stream source precheck stream_id=%s from_index=%d to_index=%d", req.streamID, req.sourceIndex, idx)
	req.source = url
	req.sourceIndex = idx
	req.currentSourceID = src.ID
}

func probeSourcePlayable(ctx context.Context, rawURL, userAgent, referrer string, headers map[string]string) bool {
	source, hostHeader, err := prepareFFmpegSource(strings.TrimSpace(rawURL), false)
	if err != nil || strings.TrimSpace(source) == "" {
		return false
	}
	lower := strings.ToLower(source)
	httpSource := strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
	args := []string{
		"-v", "error",
		"-rw_timeout", "3000000",
		"-probesize", "500000",
		"-analyzeduration", "500000",
	}
	if httpSource {
		ua := strings.TrimSpace(userAgent)
		if ua == "" {
			ua = "Kalyx"
		}
		args = append(args, "-user_agent", ua)
		headerLines := make([]string, 0, 4)
		if strings.TrimSpace(hostHeader) != "" {
			headerLines = append(headerLines, "Host: "+strings.TrimSpace(hostHeader))
		}
		if strings.TrimSpace(referrer) != "" {
			headerLines = append(headerLines, "Referer: "+strings.TrimSpace(referrer))
		}
		for key, val := range headers {
			k := strings.TrimSpace(key)
			v := strings.TrimSpace(val)
			if k == "" || v == "" {
				continue
			}
			lk := strings.ToLower(k)
			if lk == "host" || lk == "user-agent" || lk == "referer" {
				continue
			}
			headerLines = append(headerLines, k+": "+v)
		}
		if len(headerLines) > 0 {
			args = append(args, "-headers", strings.Join(headerLines, "\r\n")+"\r\n")
		}
	}
	args = append(args, "-show_entries", "stream=codec_type", "-of", "csv=p=0", source)
	cmd := exec.CommandContext(ctx, resolveFFProbeBin(), args...)
	out, err := cmd.Output()
	if err != nil && ctx.Err() != nil {
		return false
	}
	text := strings.ToLower(string(out))
	return strings.Contains(text, "video") || strings.Contains(text, "audio")
}

func (m *streamManager) startQueuedStream(req startRequest) {
	if !req.auto {
		m.precheckStartSource(&req)
	}
	if req.honorSourceProbe {
		m.mu.Lock()
		ok := m.retargetHonoredProbeLocked(&req, time.Now())
		if !ok {
			delete(m.startingStreams, req.streamID)
			m.mu.Unlock()
			log.Printf("stream start skipped dead sources stream_id=%s", req.streamID)
			return
		}
		m.mu.Unlock()
	}
	started, err := m.startFFmpegProcess(
		req.streamID,
		jwt.MapClaims{},
		strings.TrimSpace(req.source),
		strings.TrimSpace(req.userAgent),
		strings.TrimSpace(req.httpReferrer),
		req.customHeaders,
		strings.TrimSpace(req.ffmpegProfileID),
		req.dnsFallback,
		!req.auto,
	)
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.startingStreams, req.streamID)
	if err != nil {
		log.Printf("stream start failed stream_id=%s err=%v", req.streamID, err)
		now := time.Now()
		status := m.applyFailurePolicyLocked(&req, now, err.Error(), false)
		if status != "switching_source" {
			if forced, until, _ := m.applyToxicPolicyLocked(req.streamID, now, err.Error()); forced {
				req.readyAt = until
			}
		}
		blockUntil := req.readyAt
		m.restartBlockedUntil[req.streamID] = blockUntil
		if req.auto && !req.skipAutoStart {
			req.readyAt = blockUntil
			m.enqueueStartLocked(req)
		}
		return
	}
	delete(m.restartBlockedUntil, req.streamID)
	started.auto = req.auto
	started.idleTimeout = req.idleTimeout
	started.startedAt = time.Now()
	started.lastSeen = time.Now()
	started.sourceOptions = cloneDesiredSources(req.sourceOptions)
	started.sourceIndex = req.sourceIndex
	started.currentSourceID = req.currentSourceID
	started.restartCount = req.restartCount
	started.sourceFailCount = req.sourceFailCount
	started.sourceSwitchCount = req.sourceSwitchCount
	started.hardFailCount = req.hardFailCount
	started.softFailCount = req.softFailCount
	started.exhaustedBackoff = req.exhaustedBackoff
	started.sourceCooldowns = cloneSourceCooldownMap(req.sourceCooldowns)
	started.lastSwitchAt = req.lastSwitchAt
	started.downSince = req.downSince
	started.runtimeStatus = "running"
	started.lastOKAt = time.Now()
	detectedOutput := detectLastOutputTime(started.outDir)
	if detectedOutput.After(req.lastOutputAt) {
		started.lastOutputAt = detectedOutput
	} else {
		started.lastOutputAt = req.lastOutputAt
	}
	if !started.lastOutputAt.IsZero() && time.Since(started.lastOutputAt) < restartOfflineAfterOutput {
		started.downSince = time.Time{}
	}
	started.lastError = ""
	m.streams[req.streamID] = started
}

func (m *streamManager) applyFailurePolicyLocked(req *startRequest, now time.Time, lastError string, dnsFallback bool) string {
	if req == nil {
		return "offline"
	}
	cfg := normalizeWatchdogConfig(m.watchdogCfg)
	kind := classifyWatchdogFailure(lastError, dnsFallback)
	req.restartCount++
	req.sourceFailCount++
	req.readyAt = now.Add(4 * time.Second)
	if req.sourceCooldowns == nil {
		req.sourceCooldowns = map[int]time.Time{}
	}
	if kind == "hard" {
		req.hardFailCount++
		req.softFailCount = 0
	} else {
		req.softFailCount++
		req.hardFailCount = 0
	}
	shouldSwitch := false
	if kind == "hard" {
		// 403/404/refused: do not retry the same URL; jump to the next source.
		shouldSwitch = true
	} else {
		shouldSwitch = req.softFailCount > cfg.SoftRestartsBeforeSwitch
	}
	if m.sourceProbeDeadLocked(req.currentSourceID, now) {
		shouldSwitch = true
	}
	if !shouldSwitch {
		return "restarting"
	}
	failedIdx := req.sourceIndex
	if failedIdx >= 0 && cfg.SourceCooldownSec > 0 {
		req.sourceCooldowns[failedIdx] = now.Add(time.Duration(cfg.SourceCooldownSec) * time.Second)
	}
	nextURL, nextSourceID, nextIdx, hasNext := pickNextDesiredSourceWithCooldown(req.sourceOptions, req.sourceIndex, req.sourceCooldowns, now, func(id int64) bool {
		return m.sourceProbeDeadLocked(id, now)
	})
	if hasNext {
		req.source = nextURL
		req.currentSourceID = nextSourceID
		req.sourceIndex = nextIdx
		req.sourceFailCount = 0
		req.hardFailCount = 0
		req.softFailCount = 0
		req.exhaustedBackoff = 0
		req.sourceSwitchCount++
		req.lastSwitchAt = now
		req.readyAt = now.Add(time.Second)
		delete(m.toxicCounters, req.streamID)
		return "switching_source"
	}
	if m.sourceProbeDeadLocked(req.currentSourceID, now) {
		req.skipAutoStart = true
		req.readyAt = now.Add(time.Minute)
		return "offline"
	}
	req.sourceFailCount = 0
	req.hardFailCount = 0
	req.softFailCount = 0
	req.exhaustedBackoff++
	req.readyAt = now.Add(cfg.nextBackoffDuration(req.exhaustedBackoff))
	return "offline"
}

func classifyWatchdogFailure(lastError string, dnsFallback bool) string {
	lower := strings.ToLower(strings.TrimSpace(lastError))
	if dnsFallback ||
		strings.Contains(lower, "dns") ||
		strings.Contains(lower, "resolve host") ||
		strings.Contains(lower, "failed to resolve") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "http 403") ||
		strings.Contains(lower, "403 forbidden") ||
		strings.Contains(lower, "http 404") ||
		strings.Contains(lower, "404 not found") ||
		strings.Contains(lower, "input/output error") ||
		strings.Contains(lower, "i/o error") {
		return "hard"
	}
	if strings.Contains(lower, "stale output") ||
		strings.Contains(lower, "segment freeze") ||
		strings.Contains(lower, "temporary timeout") ||
		strings.Contains(lower, "timed out") ||
		strings.Contains(lower, "output timestamp missing") ||
		strings.Contains(lower, "hls sequence reset") ||
		strings.Contains(lower, "playability") {
		return "soft"
	}
	return "soft"
}

func pickNextDesiredSourceWithCooldown(sources []desiredStreamSource, currentIndex int, cooldowns map[int]time.Time, now time.Time, dead func(int64) bool) (string, int64, int, bool) {
	if len(sources) == 0 {
		return "", 0, currentIndex, false
	}
	total := len(sources)
	for step := 1; step <= total; step++ {
		idx := (currentIndex + step) % total
		if idx == currentIndex {
			continue
		}
		src := sources[idx]
		url := strings.TrimSpace(src.SourceURL)
		if url == "" {
			continue
		}
		if dead != nil && src.ID > 0 && dead(src.ID) {
			continue
		}
		if until, ok := cooldowns[idx]; ok && now.Before(until) {
			continue
		}
		return url, src.ID, idx, true
	}
	return "", 0, currentIndex, false
}

func sourceHostKey(rawSource string) string {
	source := strings.TrimSpace(rawSource)
	if source == "" {
		return "_default"
	}
	u, err := neturl.Parse(source)
	if err != nil {
		return "_default"
	}
	host := strings.TrimSpace(strings.ToLower(u.Hostname()))
	if host == "" {
		return "_default"
	}
	return host
}

func cloneDesiredSources(in []desiredStreamSource) []desiredStreamSource {
	if len(in) == 0 {
		return nil
	}
	out := make([]desiredStreamSource, 0, len(in))
	for _, src := range in {
		url := strings.TrimSpace(src.SourceURL)
		if url == "" {
			continue
		}
		out = append(out, desiredStreamSource{
			ID:        src.ID,
			SourceURL: url,
			Priority:  src.Priority,
		})
	}
	return out
}

func cloneSourceCooldownMap(in map[int]time.Time) map[int]time.Time {
	if len(in) == 0 {
		return nil
	}
	out := make(map[int]time.Time, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func normalizeDesiredSources(in []desiredStreamSource, fallback string) []desiredStreamSource {
	out := cloneDesiredSources(in)
	if len(out) == 0 {
		fallback = strings.TrimSpace(fallback)
		if fallback != "" {
			out = append(out, desiredStreamSource{ID: 0, SourceURL: fallback, Priority: 1})
		}
	}
	return out
}

func effectiveOnDemandIdleTimeout(overrideSec int, fallback time.Duration) time.Duration {
	if overrideSec > 0 {
		return time.Duration(overrideSec) * time.Second
	}
	if fallback > 0 {
		return fallback
	}
	return 90 * time.Second
}

func isVODLikeStreamType(streamType string, bouquetType string) bool {
	st := strings.ToLower(strings.TrimSpace(streamType))
	bt := strings.ToLower(strings.TrimSpace(bouquetType))
	switch st {
	case "vod", "movie", "series", "direct_source":
		return true
	}
	switch bt {
	case "vod", "movie", "series":
		return true
	}
	return false
}

func isHTTPSourceURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isDirectMediaAsset(asset string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(asset))) {
	case ".mp4", ".mkv", ".avi", ".mpg", ".mpeg", ".mov", ".m4v", ".webm":
		return true
	default:
		return false
	}
}

func preferredDirectAssetExt(source string) string {
	trimmed := strings.TrimSpace(source)
	if isHTTPSourceURL(trimmed) {
		if parsed, err := neturl.Parse(trimmed); err == nil {
			ext := strings.ToLower(strings.TrimSpace(filepath.Ext(parsed.Path)))
			if ext != "" && ext != "." {
				return ext
			}
		}
	} else {
		ext := strings.ToLower(strings.TrimSpace(filepath.Ext(trimmed)))
		if ext != "" && ext != "." {
			return ext
		}
	}
	return ".mp4"
}

type authzReadSeeker struct {
	base      *os.File
	check     func() error
	nextCheck time.Time
	interval  time.Duration
}

func (r *authzReadSeeker) Read(p []byte) (int, error) {
	if r.check != nil {
		now := time.Now()
		if r.nextCheck.IsZero() || now.After(r.nextCheck) {
			if err := r.check(); err != nil {
				return 0, context.Canceled
			}
			r.nextCheck = now.Add(r.interval)
		}
	}
	return r.base.Read(p)
}

func (r *authzReadSeeker) Seek(offset int64, whence int) (int64, error) {
	return r.base.Seek(offset, whence)
}

func serveDirectPlaybackSource(w http.ResponseWriter, r *http.Request, source string, checkAccess func() error) bool {
	source = strings.TrimSpace(source)
	if source == "" {
		return false
	}
	if isHTTPSourceURL(source) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, source, http.StatusFound)
		return true
	}
	if !filepath.IsAbs(source) {
		return false
	}
	info, err := os.Stat(source)
	if err != nil || info.IsDir() {
		return false
	}
	if checkAccess != nil {
		if err := checkAccess(); err != nil {
			return false
		}
	}
	switch strings.ToLower(filepath.Ext(source)) {
	case ".mp4", ".m4v":
		w.Header().Set("Content-Type", "video/mp4")
	case ".mkv":
		w.Header().Set("Content-Type", "video/x-matroska")
	case ".avi":
		w.Header().Set("Content-Type", "video/x-msvideo")
	case ".mpg", ".mpeg":
		w.Header().Set("Content-Type", "video/mpeg")
	case ".webm":
		w.Header().Set("Content-Type", "video/webm")
	}
	f, openErr := os.Open(source)
	if openErr != nil {
		return false
	}
	defer f.Close()
	reader := &authzReadSeeker{
		base:      f,
		check:     checkAccess,
		interval:  2 * time.Second,
		nextCheck: time.Time{},
	}
	http.ServeContent(w, r, filepath.Base(source), info.ModTime(), reader)
	return true
}

func buildNginxInternalAccelPath(source string) (string, bool) {
	clean := filepath.Clean(strings.TrimSpace(source))
	if clean == "" || !filepath.IsAbs(clean) {
		return "", false
	}
	normalized := filepath.ToSlash(clean)
	if !strings.HasPrefix(normalized, "/") {
		return "", false
	}
	parts := strings.Split(strings.TrimPrefix(normalized, "/"), "/")
	if len(parts) == 0 {
		return "", false
	}
	escaped := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || part == "." || part == ".." {
			return "", false
		}
		escaped = append(escaped, neturl.PathEscape(part))
	}
	return "/__direct_media__/" + strings.Join(escaped, "/"), true
}

func serveDirectPlaybackSourceViaNginx(w http.ResponseWriter, r *http.Request, source string, checkAccess func() error) bool {
	source = strings.TrimSpace(source)
	if source == "" || isHTTPSourceURL(source) {
		return false
	}
	if !filepath.IsAbs(source) {
		return false
	}
	info, err := os.Stat(source)
	if err != nil || info.IsDir() {
		return false
	}
	if checkAccess != nil {
		if err := checkAccess(); err != nil {
			return false
		}
	}
	internalPath, ok := buildNginxInternalAccelPath(source)
	if !ok {
		return false
	}
	switch strings.ToLower(filepath.Ext(source)) {
	case ".mp4", ".m4v":
		w.Header().Set("Content-Type", "video/mp4")
	case ".mkv":
		w.Header().Set("Content-Type", "video/x-matroska")
	case ".avi":
		w.Header().Set("Content-Type", "video/x-msvideo")
	case ".mpg", ".mpeg":
		w.Header().Set("Content-Type", "video/mpeg")
	case ".webm":
		w.Header().Set("Content-Type", "video/webm")
	}
	w.Header().Set("X-Accel-Redirect", internalPath)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	return true
}

func pickDesiredSource(sources []desiredStreamSource, preferredIndex int) (string, int64, int) {
	if len(sources) == 0 {
		return "", 0, 0
	}
	if preferredIndex < 0 || preferredIndex >= len(sources) {
		preferredIndex = 0
	}
	src := sources[preferredIndex]
	return strings.TrimSpace(src.SourceURL), src.ID, preferredIndex
}

func findDesiredSourceIndex(sources []desiredStreamSource, currentSourceID int64, currentSourceURL string, currentSourceIndex int) (int, bool) {
	if len(sources) == 0 {
		return 0, false
	}
	if currentSourceID > 0 {
		for i, src := range sources {
			if src.ID == currentSourceID && strings.TrimSpace(src.SourceURL) != "" {
				return i, true
			}
		}
	}
	currentSourceURL = strings.TrimSpace(currentSourceURL)
	if currentSourceURL != "" {
		for i, src := range sources {
			if strings.EqualFold(strings.TrimSpace(src.SourceURL), currentSourceURL) {
				return i, true
			}
		}
	}
	if currentSourceIndex >= 0 && currentSourceIndex < len(sources) && strings.TrimSpace(sources[currentSourceIndex].SourceURL) != "" {
		return currentSourceIndex, true
	}
	return 0, false
}

func detectLastOutputTime(outDir string) time.Time {
	latest, _, _ := streamOutputState(outDir)
	if !latest.IsZero() {
		return latest
	}
	return time.Now()
}

func streamOutputState(outDir string) (latest time.Time, playlistUpdated bool, segmentUpdated bool) {
	indexPath := filepath.Join(outDir, "index.m3u8")
	if info, err := os.Stat(indexPath); err == nil {
		t := info.ModTime()
		playlistUpdated = true
		if t.After(latest) {
			latest = t
		}
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return latest, playlistUpdated, segmentUpdated
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".ts") {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		segmentUpdated = true
		t := info.ModTime()
		if t.After(latest) {
			latest = t
		}
	}
	return latest, playlistUpdated, segmentUpdated
}

func newestSegmentPath(outDir string) string {
	outDir = strings.TrimSpace(outDir)
	if outDir == "" {
		return ""
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return ""
	}
	var bestPath string
	var bestTime time.Time
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".ts") {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		if bestPath == "" || info.ModTime().After(bestTime) {
			bestPath = filepath.Join(outDir, entry.Name())
			bestTime = info.ModTime()
		}
	}
	return bestPath
}

type ffprobeStreamInfo struct {
	CodecType string `json:"codec_type"`
	CodecName string `json:"codec_name"`
	Channels  int    `json:"channels"`
	StartTime string `json:"start_time"`
}

type ffprobePayload struct {
	Streams []ffprobeStreamInfo `json:"streams"`
}

func parseStartTimeSeconds(raw string) (float64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "N/A" {
		return 0, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// probeLatestSegmentPlayability returns (reason, bad).
// On tool/timeout errors it returns ("", false) so we do not restart the fleet.
func probeLatestSegmentPlayability(outDir string, timeout time.Duration, maxSkewMs int) (string, bool) {
	segment := newestSegmentPath(outDir)
	if segment == "" {
		return "", false
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, resolveFFProbeBin(),
		"-v", "quiet",
		"-print_format", "json",
		"-show_streams",
		"-analyzeduration", "500000",
		"-probesize", "500000",
		segment,
	)
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	var payload ffprobePayload
	if err := json.Unmarshal(out, &payload); err != nil {
		return "", false
	}
	if len(payload.Streams) == 0 {
		return "watchdog: playability no streams in latest segment", true
	}

	var hasVideo bool
	var hasAudio bool
	var audioStart float64
	var videoStart float64
	var audioStartOK bool
	var videoStartOK bool
	for _, st := range payload.Streams {
		switch strings.ToLower(strings.TrimSpace(st.CodecType)) {
		case "video":
			hasVideo = true
			if v, ok := parseStartTimeSeconds(st.StartTime); ok {
				videoStart = v
				videoStartOK = true
			}
			if strings.TrimSpace(st.CodecName) == "" {
				return "watchdog: playability video codec missing", true
			}
		case "audio":
			hasAudio = true
			if st.Channels <= 0 {
				codec := strings.TrimSpace(st.CodecName)
				if codec == "" {
					codec = "unknown"
				}
				return fmt.Sprintf("watchdog: playability toxic audio (%s, 0 channels)", codec), true
			}
			if v, ok := parseStartTimeSeconds(st.StartTime); ok {
				audioStart = v
				audioStartOK = true
			}
		}
	}
	if hasVideo && hasAudio && audioStartOK && videoStartOK {
		skewMs := math.Abs(audioStart-videoStart) * 1000
		if maxSkewMs > 0 && skewMs > float64(maxSkewMs) {
			return fmt.Sprintf("watchdog: playability A/V desync (%.0fms)", skewMs), true
		}
	}
	return "", false
}

func (m *streamManager) startRequestFromProc(proc *streamProc, readyAt time.Time) startRequest {
	custom := map[string]string{}
	for k, v := range proc.customHeaders {
		custom[k] = v
	}
	req := startRequest{
		streamID:          strings.TrimSpace(proc.streamID),
		source:            strings.TrimSpace(proc.source),
		userAgent:         strings.TrimSpace(proc.userAgent),
		httpReferrer:      strings.TrimSpace(proc.httpReferrer),
		customHeaders:     custom,
		ffmpegProfileID:   strings.TrimSpace(proc.ffmpegProfileID),
		idleTimeout:       proc.idleTimeout,
		auto:              proc.auto,
		readyAt:           readyAt,
		dnsFallback:       false,
		sourceOptions:     cloneDesiredSources(proc.sourceOptions),
		sourceIndex:       proc.sourceIndex,
		currentSourceID:   proc.currentSourceID,
		restartCount:      proc.restartCount,
		sourceFailCount:   proc.sourceFailCount,
		sourceSwitchCount: proc.sourceSwitchCount,
		hardFailCount:     proc.hardFailCount,
		softFailCount:     proc.softFailCount,
		exhaustedBackoff:  proc.exhaustedBackoff,
		sourceCooldowns:   cloneSourceCooldownMap(proc.sourceCooldowns),
		lastSwitchAt:      proc.lastSwitchAt,
		lastOutputAt:      proc.lastOutputAt,
		downSince:         proc.downSince,
		lastError:         strings.TrimSpace(proc.lastError),
	}
	if req.downSince.IsZero() {
		req.downSince = time.Now()
	}
	req.hostKey = sourceHostKey(req.source)
	return req
}

func (m *streamManager) enqueueStartLocked(req startRequest) {
	if strings.TrimSpace(req.streamID) == "" {
		return
	}
	if _, running := m.streams[req.streamID]; running {
		return
	}
	blockedUntil := m.restartBlockedUntil[req.streamID]
	if req.readyAt.IsZero() || req.readyAt.Before(time.Now()) {
		req.readyAt = time.Now()
	}
	if !blockedUntil.IsZero() && req.readyAt.Before(blockedUntil) {
		req.readyAt = blockedUntil
	}
	if req.idleTimeout <= 0 {
		req.idleTimeout = m.idleTimeout
	}
	if strings.TrimSpace(req.source) == "" {
		if item, ok := m.desiredMeta[req.streamID]; ok {
			req.sourceOptions = normalizeDesiredSources(item.Sources, strings.TrimSpace(item.SourceURL))
			selectedURL, selectedID, selectedIdx := pickDesiredSource(req.sourceOptions, req.sourceIndex)
			req.source = selectedURL
			req.currentSourceID = selectedID
			req.sourceIndex = selectedIdx
			if strings.TrimSpace(req.userAgent) == "" {
				req.userAgent = strings.TrimSpace(item.UserAgent)
			}
			if strings.TrimSpace(req.httpReferrer) == "" {
				req.httpReferrer = strings.TrimSpace(item.HTTPReferrer)
			}
			if len(req.customHeaders) == 0 {
				req.customHeaders = item.CustomHeaders
			}
			if strings.TrimSpace(req.ffmpegProfileID) == "" {
				req.ffmpegProfileID = strings.TrimSpace(item.FFmpegProfileID)
			}
			if req.idleTimeout <= 0 {
				req.idleTimeout = effectiveOnDemandIdleTimeout(item.OnDemandIdleTimeoutSec, m.idleTimeout)
			}
		}
	}
	if strings.TrimSpace(req.source) == "" && len(req.sourceOptions) > 0 {
		selectedURL, selectedID, selectedIdx := pickDesiredSource(req.sourceOptions, req.sourceIndex)
		req.source = selectedURL
		req.currentSourceID = selectedID
		req.sourceIndex = selectedIdx
	}
	if strings.TrimSpace(req.source) == "" {
		req.source = renderSource(m.cfg.StreamSourceTpl, req.streamID)
	}
	req.hostKey = sourceHostKey(req.source)
	if req.downSince.IsZero() {
		req.downSince = time.Now()
	}
	if existing, ok := m.pendingStarts[req.streamID]; ok {
		if existing.readyAt.Before(req.readyAt) {
			req.readyAt = existing.readyAt
		}
		if len(req.sourceOptions) == 0 {
			req.sourceOptions = cloneDesiredSources(existing.sourceOptions)
		}
		if req.currentSourceID <= 0 {
			req.currentSourceID = existing.currentSourceID
		}
		if req.sourceIndex < 0 {
			req.sourceIndex = existing.sourceIndex
		}
		if req.restartCount < existing.restartCount {
			req.restartCount = existing.restartCount
		}
		if req.sourceFailCount < existing.sourceFailCount {
			req.sourceFailCount = existing.sourceFailCount
		}
		if req.sourceSwitchCount < existing.sourceSwitchCount {
			req.sourceSwitchCount = existing.sourceSwitchCount
		}
		if req.hardFailCount < existing.hardFailCount {
			req.hardFailCount = existing.hardFailCount
		}
		if req.softFailCount < existing.softFailCount {
			req.softFailCount = existing.softFailCount
		}
		if req.exhaustedBackoff < existing.exhaustedBackoff {
			req.exhaustedBackoff = existing.exhaustedBackoff
		}
		if len(req.sourceCooldowns) == 0 {
			req.sourceCooldowns = cloneSourceCooldownMap(existing.sourceCooldowns)
		}
		if req.lastSwitchAt.IsZero() {
			req.lastSwitchAt = existing.lastSwitchAt
		}
		if existing.lastOutputAt.After(req.lastOutputAt) {
			req.lastOutputAt = existing.lastOutputAt
		}
		if !existing.downSince.IsZero() && (req.downSince.IsZero() || existing.downSince.Before(req.downSince)) {
			req.downSince = existing.downSince
		}
		if strings.TrimSpace(req.lastError) == "" {
			req.lastError = existing.lastError
		}
		if req.idleTimeout <= 0 {
			req.idleTimeout = existing.idleTimeout
		}
		if existing.honorSourceProbe {
			req.honorSourceProbe = true
		}
	}
	if req.honorSourceProbe && (req.skipAutoStart || !m.retargetHonoredProbeLocked(&req, time.Now())) {
		return
	}
	m.pendingStarts[req.streamID] = req
	select {
	case m.startSchedulerWake <- struct{}{}:
	default:
	}
}

func renderSource(tpl, streamID string) string {
	return strings.TrimSpace(strings.ReplaceAll(tpl, "{stream_id}", streamID))
}

func prepareFFmpegSource(raw string, forceResolveIP bool) (string, string, error) {
	src := strings.TrimSpace(raw)
	if src == "" {
		return "", "", fmt.Errorf("empty source")
	}
	if !forceResolveIP {
		// Default mode: keep original source hostname for providers that require DNS-based routing.
		return src, "", nil
	}
	u, err := neturl.Parse(src)
	if err != nil || strings.TrimSpace(u.Host) == "" {
		return src, "", nil
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" || net.ParseIP(host) != nil {
		return src, "", nil
	}
	ip, err := resolveHostIPv4(host)
	if err != nil {
		return "", "", fmt.Errorf("resolve source host %s: %w", host, err)
	}
	originalHost := strings.TrimSpace(u.Host)
	port := strings.TrimSpace(u.Port())
	if port != "" {
		u.Host = net.JoinHostPort(ip, port)
	} else {
		u.Host = ip
	}
	switch strings.ToLower(strings.TrimSpace(u.Scheme)) {
	case "http", "https":
		return u.String(), originalHost, nil
	default:
		return u.String(), "", nil
	}
}

func resolveHostIPv4(host string) (string, error) {
	tryLookup := func(resolver *net.Resolver) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		items, err := resolver.LookupIPAddr(ctx, host)
		if err != nil {
			return "", err
		}
		var firstAny string
		for _, item := range items {
			txt := strings.TrimSpace(item.IP.String())
			if txt == "" {
				continue
			}
			if firstAny == "" {
				firstAny = txt
			}
			if v4 := item.IP.To4(); v4 != nil {
				return v4.String(), nil
			}
		}
		if firstAny != "" {
			return firstAny, nil
		}
		return "", fmt.Errorf("no records")
	}
	if ip, err := tryLookup(net.DefaultResolver); err == nil {
		return ip, nil
	}
	for _, dnsAddr := range []string{"1.1.1.1:53", "8.8.8.8:53"} {
		resolver := &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
				dialer := &net.Dialer{Timeout: 1500 * time.Millisecond}
				return dialer.DialContext(ctx, "udp", dnsAddr)
			},
		}
		if ip, err := tryLookup(resolver); err == nil {
			return ip, nil
		}
	}
	return "", fmt.Errorf("resolution failed")
}

func hasRequiredClaims(claims jwt.MapClaims, streamID string) bool {
	lineID, ok := claims["line_id"]
	if !ok {
		return false
	}
	switch v := lineID.(type) {
	case float64:
		if int64(v) <= 0 {
			return false
		}
	case int64:
		if v <= 0 {
			return false
		}
	default:
		return false
	}

	claimStream := streamIDFromClaims(claims)
	if claimStream == "" {
		return false
	}
	if strings.TrimSpace(streamID) != "" && claimStream != streamID {
		return false
	}
	return true
}

func streamIDFromClaims(claims jwt.MapClaims) string {
	claimStream, _ := claims["stream_id"].(string)
	return strings.TrimSpace(claimStream)
}

func userAgentMatchesClaim(claims jwt.MapClaims, userAgent string) bool {
	expected, _ := claims["ua_hash"].(string)
	expected = strings.TrimSpace(strings.ToLower(expected))
	if expected == "" {
		return true
	}
	normalized := strings.TrimSpace(strings.ToLower(userAgent))
	if normalized == "" {
		return false
	}
	sum := sha256.Sum256([]byte(normalized))
	return expected == hex.EncodeToString(sum[:])
}

func lineIDFromClaims(claims jwt.MapClaims) (int64, bool) {
	v, ok := claims["line_id"]
	if !ok {
		return 0, false
	}
	switch t := v.(type) {
	case float64:
		return int64(t), int64(t) > 0
	case int64:
		return t, t > 0
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		if err != nil || parsed <= 0 {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

func requestClientIP(r *http.Request) string {
	if v := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0]); v != "" {
		return v
	}
	if v := strings.TrimSpace(r.Header.Get("X-Real-IP")); v != "" {
		return v
	}
	hostPart := strings.Split(r.RemoteAddr, ":")
	if len(hostPart) > 0 {
		return hostPart[0]
	}
	return ""
}

func newLiveSessionTracker(ttl time.Duration, lbName string) *liveSessionTracker {
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	return &liveSessionTracker{
		items:  map[string]trackedLiveSession{},
		ttl:    ttl,
		lbName: strings.TrimSpace(lbName),
	}
}

func (t *liveSessionTracker) Touch(sessionID string, lineID int64, streamID string, clientIP string, userAgent string) {
	t.touch(sessionID, lineID, streamID, clientIP, userAgent, "", 0, "", false)
}

func (t *liveSessionTracker) TouchAdmission(sessionID string, lineID int64, streamID, clientIP, userAgent, jwtSessionID string, maxConn int, kind string) {
	t.touch(sessionID, lineID, streamID, clientIP, userAgent, jwtSessionID, maxConn, kind, true)
}

func (t *liveSessionTracker) touch(sessionID string, lineID int64, streamID, clientIP, userAgent, jwtSessionID string, maxConn int, kind string, fromRequest bool) {
	if t == nil || lineID <= 0 {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	now := time.Now().UTC()
	t.mu.Lock()
	t.pruneLocked(now)
	prev, ok := t.items[sessionID]
	jwtSessionID = strings.TrimSpace(jwtSessionID)
	if jwtSessionID == "" && ok {
		jwtSessionID = prev.JWTSessionID
	}
	if maxConn <= 0 && ok && prev.MaxConn > 0 {
		maxConn = prev.MaxConn
	}
	if maxConn <= 0 {
		maxConn = 1
	}
	kind = strings.TrimSpace(kind)
	if kind == "" && ok {
		kind = prev.Kind
	}
	kind = normalizeSessionKind(kind)
	lastRequest := time.Time{}
	if ok {
		lastRequest = prev.LastRequest
	}
	if fromRequest {
		lastRequest = now
	}
	t.items[sessionID] = trackedLiveSession{
		SessionID:    sessionID,
		JWTSessionID: jwtSessionID,
		LineID:       lineID,
		StreamID:     strings.TrimSpace(streamID),
		ClientIP:     strings.TrimSpace(clientIP),
		UserAgent:    strings.TrimSpace(userAgent),
		MaxConn:      maxConn,
		Kind:         kind,
		LastSeen:     now,
		LastRequest:  lastRequest,
	}
	t.mu.Unlock()
}

func (t *liveSessionTracker) Lookup(sessionID string) (trackedLiveSession, bool) {
	if t == nil {
		return trackedLiveSession{}, false
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return trackedLiveSession{}, false
	}
	t.mu.RLock()
	item, ok := t.items[sessionID]
	t.mu.RUnlock()
	return item, ok
}

func (t *liveSessionTracker) LookupByJWT(jwtSessionID string) (trackedLiveSession, bool) {
	if t == nil {
		return trackedLiveSession{}, false
	}
	jwtSessionID = strings.TrimSpace(jwtSessionID)
	if jwtSessionID == "" {
		return trackedLiveSession{}, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, item := range t.items {
		if strings.TrimSpace(item.JWTSessionID) == jwtSessionID {
			return item, true
		}
	}
	return trackedLiveSession{}, false
}

func (t *liveSessionTracker) Snapshot(now time.Time) []liveSessionEntry {
	if t == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	t.mu.Lock()
	t.pruneLocked(now)
	out := make([]liveSessionEntry, 0, len(t.items))
	for _, item := range t.items {
		out = append(out, liveSessionEntry{
			SessionID:     item.SessionID,
			JWTSessionID:  item.JWTSessionID,
			LineID:        item.LineID,
			StreamID:      item.StreamID,
			ClientIP:      item.ClientIP,
			UserAgent:     item.UserAgent,
			ServedByLB:    t.lbName,
			LastSeenAt:    item.LastSeen.Format(time.RFC3339),
			LastRequestAt: item.LastRequest,
			MaxConn:       item.MaxConn,
			Kind:          item.Kind,
		})
	}
	t.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].LineID == out[j].LineID {
			return out[i].SessionID < out[j].SessionID
		}
		return out[i].LineID < out[j].LineID
	})
	return out
}

func (t *liveSessionTracker) PerLineCounts(now time.Time) map[int64]int {
	sessions := t.Snapshot(now)
	out := map[int64]int{}
	for _, item := range sessions {
		if item.LineID <= 0 {
			continue
		}
		out[item.LineID]++
	}
	return out
}

func (t *liveSessionTracker) Total(now time.Time) int {
	return len(t.Snapshot(now))
}

func (t *liveSessionTracker) Remove(sessionID string) {
	if t == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	t.mu.Lock()
	delete(t.items, sessionID)
	t.mu.Unlock()
}

func (t *liveSessionTracker) pruneLocked(now time.Time) {
	expireBefore := now.Add(-t.ttl)
	for key, item := range t.items {
		if item.LastSeen.Before(expireBefore) {
			delete(t.items, key)
		}
	}
}

func validateInternalToken(r *http.Request, expected string) bool {
	if strings.TrimSpace(expected) == "" {
		return false
	}
	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	return token != "" && token == expected
}

func validateClusterInternalToken(r *http.Request, expected string) bool {
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return false
	}
	queryToken := strings.TrimSpace(r.URL.Query().Get("internal_token"))
	if queryToken != "" && queryToken == expected {
		return true
	}
	headerToken := strings.TrimSpace(r.Header.Get("X-Internal-Token"))
	if headerToken != "" && headerToken == expected {
		return true
	}
	bearer := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	return bearer != "" && bearer == expected
}

func isPublicBind(bind string) bool {
	v := strings.TrimSpace(bind)
	if v == "" {
		return true
	}
	switch v {
	case "127.0.0.1", "localhost", "::1":
		return false
	default:
		return true
	}
}

func sslCertAvailable(cfg config.Config) bool {
	if !cfg.EnableSSL {
		return false
	}
	domain := strings.TrimSpace(cfg.PublicDomain)
	if domain == "" {
		return false
	}
	fullchain := filepath.Join("/etc/letsencrypt/live", domain, "fullchain.pem")
	privkey := filepath.Join("/etc/letsencrypt/live", domain, "privkey.pem")
	if _, err := os.Stat(fullchain); err != nil {
		return false
	}
	if _, err := os.Stat(privkey); err != nil {
		return false
	}
	return true
}

type gatewayPolicyClient struct {
	urls            []string
	preferredIdx    int
	token           string
	http            *http.Client
	mu              sync.Mutex
	cache           map[string]gatewayPolicyCacheEntry
	cacheTTL        time.Duration
	denyTTL         time.Duration
	sessionCache    map[string]time.Time
	sessionCacheTTL time.Duration
}

type lineActivityClient struct {
	urls         []string
	preferredIdx int
	token        string
	lbName       string
	http         *http.Client
	mu           sync.Mutex
	lastTouch    map[int64]time.Time
}

type gatewayPolicyCacheEntry struct {
	Allowed   bool
	Reason    string
	ExpiresAt time.Time
}

func newGatewayPolicyClient(cfg config.Config) *gatewayPolicyClient {
	urls := endpointCandidatesFromHeartbeat(cfg, deriveGatewayPolicyURL)
	return &gatewayPolicyClient{
		urls:  urls,
		token: strings.TrimSpace(cfg.InternalAPIToken),
		http: &http.Client{
			Timeout: 1200 * time.Millisecond,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // internal token-auth channel
			},
		},
		cache:           map[string]gatewayPolicyCacheEntry{},
		cacheTTL:        2 * time.Second,
		denyTTL:         2 * time.Second,
		sessionCache:    map[string]time.Time{},
		sessionCacheTTL: 30 * time.Minute,
	}
}

func endpointCandidatesFromHeartbeat(cfg config.Config, derive func(string) string) []string {
	heartbeatURLs := heartbeatURLCandidates(cfg)
	out := make([]string, 0, len(heartbeatURLs))
	for _, heartbeatURL := range heartbeatURLs {
		if endpoint := strings.TrimSpace(derive(heartbeatURL)); endpoint != "" {
			out = append(out, endpoint)
		}
	}
	return uniqueTrimmedStrings(out)
}

type indexedURL struct {
	idx int
	url string
}

func orderedIndexedURLs(urls []string, preferred int) []indexedURL {
	if len(urls) == 0 {
		return nil
	}
	if preferred < 0 || preferred >= len(urls) {
		preferred = 0
	}
	out := make([]indexedURL, 0, len(urls))
	for offset := 0; offset < len(urls); offset++ {
		idx := (preferred + offset) % len(urls)
		out = append(out, indexedURL{idx: idx, url: urls[idx]})
	}
	return out
}

func deriveGatewayPolicyURL(heartbeatURL string) string {
	raw := strings.TrimSpace(heartbeatURL)
	if raw == "" {
		return ""
	}
	u, err := neturl.Parse(raw)
	if err != nil {
		return ""
	}
	u.Path = "/api/internal/security/lb-authz"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func deriveLineActivityURL(heartbeatURL string) string {
	raw := strings.TrimSpace(heartbeatURL)
	if raw == "" {
		return ""
	}
	u, err := neturl.Parse(raw)
	if err != nil {
		return ""
	}
	u.Path = "/api/internal/lines/activity"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func deriveSlotSyncURL(heartbeatURL string) string {
	raw := strings.TrimSpace(heartbeatURL)
	if raw == "" {
		return ""
	}
	u, err := neturl.Parse(raw)
	if err != nil {
		return ""
	}
	u.Path = "/api/internal/nodes/slot-sync"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func newLineActivityClient(cfg config.Config) *lineActivityClient {
	urls := endpointCandidatesFromHeartbeat(cfg, deriveLineActivityURL)
	token := strings.TrimSpace(cfg.InternalAPIToken)
	if len(urls) == 0 || token == "" {
		return nil
	}
	return &lineActivityClient{
		urls:      urls,
		token:     token,
		lbName:    strings.TrimSpace(cfg.LBNodeName),
		http:      &http.Client{Timeout: 900 * time.Millisecond},
		lastTouch: map[int64]time.Time{},
	}
}

func (c *lineActivityClient) Touch(lineID int64, streamID, clientIP, userAgent, servedBy string) {
	if c == nil || lineID <= 0 {
		return
	}
	if strings.TrimSpace(servedBy) == "" {
		servedBy = c.lbName
	}
	now := time.Now()
	c.mu.Lock()
	last := c.lastTouch[lineID]
	if now.Sub(last) < 2*time.Second {
		c.mu.Unlock()
		return
	}
	c.lastTouch[lineID] = now
	c.mu.Unlock()

	go func() {
		payload := map[string]any{
			"line_id":    lineID,
			"stream_id":  strings.TrimSpace(streamID),
			"client_ip":  strings.TrimSpace(clientIP),
			"user_agent": strings.TrimSpace(userAgent),
			"served_by":  strings.TrimSpace(servedBy),
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return
		}

		c.mu.Lock()
		candidates := orderedIndexedURLs(c.urls, c.preferredIdx)
		c.mu.Unlock()
		success := false
		for _, target := range candidates {
			req, reqErr := http.NewRequest(http.MethodPost, target.url, bytes.NewBuffer(body))
			if reqErr != nil {
				continue
			}
			req.Header.Set("Authorization", "Bearer "+c.token)
			req.Header.Set("Content-Type", "application/json")
			resp, doErr := c.http.Do(req)
			if doErr != nil {
				continue
			}
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				success = true
				_ = resp.Body.Close()
				c.mu.Lock()
				c.preferredIdx = target.idx
				c.mu.Unlock()
				break
			}
			_ = resp.Body.Close()
		}
		if !success {
			c.mu.Lock()
			delete(c.lastTouch, lineID)
			c.mu.Unlock()
		}
	}()
}

func (c *gatewayPolicyClient) cacheKey(ip, method, path, userAgent string) string {
	return strings.TrimSpace(ip) + "|" + strings.TrimSpace(method) + "|" + strings.TrimSpace(path) + "|" + strings.TrimSpace(userAgent)
}

func (c *gatewayPolicyClient) getFromCache(key string) (gatewayPolicyCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item, ok := c.cache[key]
	if !ok {
		return gatewayPolicyCacheEntry{}, false
	}
	if time.Now().After(item.ExpiresAt) {
		delete(c.cache, key)
		return gatewayPolicyCacheEntry{}, false
	}
	return item, true
}

func (c *gatewayPolicyClient) setCache(key string, allowed bool, reason string) {
	ttl := c.cacheTTL
	if !allowed {
		ttl = c.denyTTL
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cache[key] = gatewayPolicyCacheEntry{
		Allowed:   allowed,
		Reason:    reason,
		ExpiresAt: time.Now().Add(ttl),
	}
}

func (c *gatewayPolicyClient) getSessionAllow(sessionKey string) bool {
	if strings.TrimSpace(sessionKey) == "" {
		return false
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	expiresAt, ok := c.sessionCache[sessionKey]
	if !ok {
		return false
	}
	if now.After(expiresAt) {
		delete(c.sessionCache, sessionKey)
		return false
	}
	// Sliding session cache: keep active sessions hot.
	c.sessionCache[sessionKey] = now.Add(c.sessionCacheTTL)
	return true
}

func (c *gatewayPolicyClient) setSessionAllow(sessionKey string) {
	if strings.TrimSpace(sessionKey) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessionCache[sessionKey] = time.Now().Add(c.sessionCacheTTL)
}

func (c *gatewayPolicyClient) Allow(ctx context.Context, ip, method, path, userAgent, sessionKey string) (bool, string, error) {
	if len(c.urls) == 0 || strings.TrimSpace(c.token) == "" {
		return true, "", nil
	}
	// If this client/IP session was already authorized recently, skip re-auth call to MAIN.
	if c.getSessionAllow(sessionKey) {
		return true, "", nil
	}
	key := c.cacheKey(ip, method, path, userAgent)
	if cached, ok := c.getFromCache(key); ok {
		if cached.Allowed {
			c.setSessionAllow(sessionKey)
		}
		return cached.Allowed, cached.Reason, nil
	}

	payload, err := json.Marshal(map[string]any{
		"ip":         strings.TrimSpace(ip),
		"path":       strings.TrimSpace(path),
		"method":     strings.TrimSpace(method),
		"user_agent": strings.TrimSpace(userAgent),
	})
	if err != nil {
		return true, "", err
	}
	c.mu.Lock()
	candidates := orderedIndexedURLs(c.urls, c.preferredIdx)
	c.mu.Unlock()
	var lastErr error
	for _, target := range candidates {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, target.url, bytes.NewBuffer(payload))
		if reqErr != nil {
			lastErr = reqErr
			continue
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Content-Type", "application/json")
		resp, doErr := c.http.Do(req)
		if doErr != nil {
			lastErr = doErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("gateway policy rejected with status %d", resp.StatusCode)
			_ = resp.Body.Close()
			continue
		}
		var out struct {
			Allow  bool   `json:"allow"`
			Reason string `json:"reason"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if decodeErr != nil {
			lastErr = decodeErr
			continue
		}
		c.mu.Lock()
		c.preferredIdx = target.idx
		c.mu.Unlock()
		c.setCache(key, out.Allow, out.Reason)
		if out.Allow {
			c.setSessionAllow(sessionKey)
		}
		return out.Allow, out.Reason, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no gateway policy endpoint available")
	}
	return true, "", lastErr
}
