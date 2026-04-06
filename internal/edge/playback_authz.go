package edge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
)

type PlaybackAuthorizer struct {
	rdb *redis.Client
	ttl time.Duration
}

func NewPlaybackAuthorizer(redisAddr string) *PlaybackAuthorizer {
	return NewPlaybackAuthorizerWithTTL(redisAddr, 90*time.Second)
}

func NewPlaybackAuthorizerWithTTL(redisAddr string, ttl time.Duration) *PlaybackAuthorizer {
	if ttl <= 0 {
		ttl = 90 * time.Second
	}
	rdb := redis.NewClient(&redis.Options{
		Addr: redisAddr,
	})
	return &PlaybackAuthorizer{
		rdb: rdb,
		ttl: ttl,
	}
}

func (a *PlaybackAuthorizer) Close() error {
	return a.rdb.Close()
}

func (a *PlaybackAuthorizer) Enforce(ctx context.Context, claims jwt.MapClaims, tokenString, clientIP, userAgent string) (int, error) {
	lineID, err := readInt64Claim(claims, "line_id")
	if err != nil {
		return 0, fmt.Errorf("invalid line_id: %w", err)
	}
	if blocked, blockErr := a.isLineTokenBlocked(ctx, lineID, claims); blockErr != nil {
		return 0, blockErr
	} else if blocked {
		return 0, fmt.Errorf("line sessions killed; re-auth required")
	}
	maxConn := readIntClaimOrDefault(claims, "max_connections", 1)
	if maxConn <= 0 {
		maxConn = 1
	}
	sessionID := buildSessionID(claims, tokenString, clientIP, userAgent)
	leaseKey := fmt.Sprintf("lease:%d:%s", lineID, sessionID)
	a.cleanupLegacyIPOnlyLeases(ctx, lineID, clientIP, leaseKey)

	exists, err := a.rdb.Exists(ctx, leaseKey).Result()
	if err != nil {
		return 0, err
	}
	leaseValue := strings.TrimSpace(clientIP)
	if leaseValue == "" {
		leaseValue = "1"
	}
	if exists > 0 {
		if err := a.rdb.Set(ctx, leaseKey, leaseValue, a.ttl).Err(); err != nil {
			return 0, err
		}
		active, err := a.countActiveSessions(ctx, lineID)
		return active, err
	}

	active, err := a.countActiveSessions(ctx, lineID)
	if err != nil {
		return 0, err
	}
	if active >= maxConn {
		return active, fmt.Errorf("max connections exceeded")
	}

	ok, err := a.rdb.SetNX(ctx, leaseKey, leaseValue, a.ttl).Result()
	if err != nil {
		return 0, err
	}
	if !ok {
		if err := a.rdb.Set(ctx, leaseKey, leaseValue, a.ttl).Err(); err != nil {
			return 0, err
		}
	}
	return active + 1, nil
}

// TouchSessionLease refreshes only the current session lease TTL without
// applying local max-connections checks. Global admission is handled by MAIN.
func (a *PlaybackAuthorizer) TouchSessionLease(ctx context.Context, claims jwt.MapClaims, tokenString, clientIP, userAgent string) error {
	lineID, err := readInt64Claim(claims, "line_id")
	if err != nil {
		return fmt.Errorf("invalid line_id: %w", err)
	}
	if blocked, blockErr := a.isLineTokenBlocked(ctx, lineID, claims); blockErr != nil {
		return blockErr
	} else if blocked {
		return fmt.Errorf("line sessions killed; re-auth required")
	}
	sessionID := buildSessionID(claims, tokenString, clientIP, userAgent)
	leaseKey := fmt.Sprintf("lease:%d:%s", lineID, sessionID)
	a.cleanupLegacyIPOnlyLeases(ctx, lineID, clientIP, leaseKey)
	leaseValue := strings.TrimSpace(clientIP)
	if leaseValue == "" {
		leaseValue = "1"
	}
	return a.rdb.Set(ctx, leaseKey, leaseValue, a.ttl).Err()
}

func (a *PlaybackAuthorizer) IsRevoked(ctx context.Context, claims jwt.MapClaims, tokenString string) (bool, error) {
	lineID, lineErr := readInt64Claim(claims, "line_id")
	if lineErr == nil && lineID > 0 {
		streamID := readInt64ClaimOrDefault(claims, "stream_id", 0)
		if streamID > 0 {
			exists, err := a.rdb.Exists(ctx, fmt.Sprintf("revoked:line_stream:%d:%d", lineID, streamID)).Result()
			if err != nil {
				return false, err
			}
			if exists > 0 {
				return true, nil
			}
		}
		exists, err := a.rdb.Exists(ctx, fmt.Sprintf("revoked:line:%d", lineID)).Result()
		if err != nil {
			return false, err
		}
		if exists > 0 {
			return true, nil
		}
	}

	if jti, _ := claims["jti"].(string); strings.TrimSpace(jti) != "" {
		exists, err := a.rdb.Exists(ctx, "revoked:jti:"+jti).Result()
		if err != nil {
			return false, err
		}
		return exists > 0, nil
	}

	hash := sha256.Sum256([]byte(tokenString))
	key := "revoked:token:" + hex.EncodeToString(hash[:])
	exists, err := a.rdb.Exists(ctx, key).Result()
	if err != nil {
		return false, err
	}
	return exists > 0, nil
}

func (a *PlaybackAuthorizer) HasActiveSession(ctx context.Context, claims jwt.MapClaims, tokenString, clientIP, userAgent string) (bool, error) {
	lineID, err := readInt64Claim(claims, "line_id")
	if err != nil {
		return false, fmt.Errorf("invalid line_id: %w", err)
	}
	if blocked, blockErr := a.isLineTokenBlocked(ctx, lineID, claims); blockErr != nil {
		return false, blockErr
	} else if blocked {
		return false, nil
	}
	sessionID := buildSessionID(claims, tokenString, clientIP, userAgent)
	leaseKey := fmt.Sprintf("lease:%d:%s", lineID, sessionID)
	exists, err := a.rdb.Exists(ctx, leaseKey).Result()
	if err != nil {
		return false, err
	}
	return exists > 0, nil
}

func (a *PlaybackAuthorizer) DropSessionLease(ctx context.Context, lineID int64, sessionID string) error {
	if lineID <= 0 || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	leaseKey := fmt.Sprintf("lease:%d:%s", lineID, strings.TrimSpace(sessionID))
	return a.rdb.Del(ctx, leaseKey).Err()
}

func (a *PlaybackAuthorizer) RevokeJTI(ctx context.Context, jti string, ttl time.Duration) error {
	key := "revoked:jti:" + strings.TrimSpace(jti)
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return a.rdb.Set(ctx, key, "1", ttl).Err()
}

func (a *PlaybackAuthorizer) RevokeToken(ctx context.Context, tokenString string, ttl time.Duration) error {
	hash := sha256.Sum256([]byte(tokenString))
	key := "revoked:token:" + hex.EncodeToString(hash[:])
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return a.rdb.Set(ctx, key, "1", ttl).Err()
}

func (a *PlaybackAuthorizer) RevokeLineStream(ctx context.Context, lineID, streamID int64, ttl time.Duration) error {
	if lineID <= 0 {
		return fmt.Errorf("line_id is required")
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	key := fmt.Sprintf("revoked:line:%d", lineID)
	if streamID > 0 {
		key = fmt.Sprintf("revoked:line_stream:%d:%d", lineID, streamID)
	}
	return a.rdb.Set(ctx, key, "1", ttl).Err()
}

func (a *PlaybackAuthorizer) countActiveSessions(ctx context.Context, lineID int64) (int, error) {
	pattern := fmt.Sprintf("lease:%d:*", lineID)
	var cursor uint64
	unique := map[string]struct{}{}
	for {
		keys, nextCursor, err := a.rdb.Scan(ctx, cursor, pattern, 200).Result()
		if err != nil {
			return 0, err
		}
		if len(keys) > 0 {
			liveKeys, ttlErr := a.filterLiveLeaseKeys(ctx, keys)
			if ttlErr != nil {
				return 0, ttlErr
			}
			if len(liveKeys) == 0 {
				cursor = nextCursor
				if cursor == 0 {
					break
				}
				continue
			}
			values, valErr := a.rdb.MGet(ctx, liveKeys...).Result()
			if valErr != nil {
				return 0, valErr
			}
			for i, key := range liveKeys {
				identity := sessionIdentityFromLease(key, values[i])
				if identity == "" {
					continue
				}
				unique[identity] = struct{}{}
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return len(unique), nil
}

func (a *PlaybackAuthorizer) ActiveSessionsMetrics(ctx context.Context, perLineLimit int) (int, map[int64]int, error) {
	if perLineLimit <= 0 {
		perLineLimit = 10
	}
	var cursor uint64
	perLineIdentities := map[int64]map[string]struct{}{}
	for {
		keys, nextCursor, err := a.rdb.Scan(ctx, cursor, "lease:*", 500).Result()
		if err != nil {
			return 0, nil, err
		}
		if len(keys) > 0 {
			liveKeys, ttlErr := a.filterLiveLeaseKeys(ctx, keys)
			if ttlErr != nil {
				return 0, nil, ttlErr
			}
			if len(liveKeys) == 0 {
				cursor = nextCursor
				if cursor == 0 {
					break
				}
				continue
			}
			values, valErr := a.rdb.MGet(ctx, liveKeys...).Result()
			if valErr != nil {
				return 0, nil, valErr
			}
			for i, key := range liveKeys {
				lineID, ok := parseLineIDFromLeaseKey(key)
				if !ok || lineID <= 0 {
					continue
				}
				identity := sessionIdentityFromLease(key, values[i])
				if identity == "" {
					continue
				}
				if perLineIdentities[lineID] == nil {
					perLineIdentities[lineID] = map[string]struct{}{}
				}
				perLineIdentities[lineID][identity] = struct{}{}
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	perLine := map[int64]int{}
	total := 0
	for lineID, bucket := range perLineIdentities {
		count := len(bucket)
		if count <= 0 {
			continue
		}
		perLine[lineID] = count
		total += count
	}

	// Keep only top N lines by active sessions to limit metrics cardinality.
	type kv struct {
		lineID int64
		count  int
	}
	var pairs []kv
	for lineID, count := range perLine {
		pairs = append(pairs, kv{lineID: lineID, count: count})
	}
	sort.Slice(pairs, func(i, j int) bool {
		return pairs[i].count > pairs[j].count
	})
	top := map[int64]int{}
	for i := 0; i < len(pairs) && i < perLineLimit; i++ {
		top[pairs[i].lineID] = pairs[i].count
	}
	return total, top, nil
}

func (a *PlaybackAuthorizer) ActiveSessionsPerLine(ctx context.Context) (int, map[int64]int, error) {
	var cursor uint64
	perLineIdentities := map[int64]map[string]struct{}{}
	for {
		keys, nextCursor, err := a.rdb.Scan(ctx, cursor, "lease:*", 500).Result()
		if err != nil {
			return 0, nil, err
		}
		if len(keys) > 0 {
			liveKeys, ttlErr := a.filterLiveLeaseKeys(ctx, keys)
			if ttlErr != nil {
				return 0, nil, ttlErr
			}
			if len(liveKeys) == 0 {
				cursor = nextCursor
				if cursor == 0 {
					break
				}
				continue
			}
			values, valErr := a.rdb.MGet(ctx, liveKeys...).Result()
			if valErr != nil {
				return 0, nil, valErr
			}
			for i, key := range liveKeys {
				lineID, ok := parseLineIDFromLeaseKey(key)
				if !ok || lineID <= 0 {
					continue
				}
				identity := sessionIdentityFromLease(key, values[i])
				if identity == "" {
					continue
				}
				if perLineIdentities[lineID] == nil {
					perLineIdentities[lineID] = map[string]struct{}{}
				}
				perLineIdentities[lineID][identity] = struct{}{}
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	perLine := map[int64]int{}
	total := 0
	for lineID, bucket := range perLineIdentities {
		count := len(bucket)
		if count <= 0 {
			continue
		}
		perLine[lineID] = count
		total += count
	}
	return total, perLine, nil
}

func (a *PlaybackAuthorizer) KillLineSessions(ctx context.Context, lineID int64) (int, error) {
	if lineID <= 0 {
		return 0, nil
	}
	pattern := fmt.Sprintf("lease:%d:*", lineID)
	var cursor uint64
	deleted := 0
	for {
		keys, nextCursor, err := a.rdb.Scan(ctx, cursor, pattern, 500).Result()
		if err != nil {
			return deleted, err
		}
		if len(keys) > 0 {
			if err := a.rdb.Del(ctx, keys...).Err(); err != nil {
				return deleted, err
			}
			deleted += len(keys)
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return deleted, nil
}

func (a *PlaybackAuthorizer) MarkLineSessionsKilled(ctx context.Context, lineID int64, ttl time.Duration) error {
	if lineID <= 0 {
		return nil
	}
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	key := fmt.Sprintf("linekill:%d", lineID)
	return a.rdb.Set(ctx, key, strconv.FormatInt(time.Now().UTC().Unix(), 10), ttl).Err()
}

func (a *PlaybackAuthorizer) IsLineKilledRecently(ctx context.Context, lineID int64, window time.Duration) (bool, error) {
	if lineID <= 0 {
		return false, nil
	}
	if window <= 0 {
		window = 60 * time.Second
	}
	key := fmt.Sprintf("linekill:%d", lineID)
	raw, err := a.rdb.Get(ctx, key).Result()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	killedAfter, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if parseErr != nil || killedAfter <= 0 {
		return false, nil
	}
	return time.Since(time.Unix(killedAfter, 0).UTC()) <= window, nil
}

var leaseIPv4Re = regexp.MustCompile(`(?:^|[^0-9])((?:\d{1,3}\.){3}\d{1,3})(?:/\d{1,2})?(?:$|[^0-9])`)

func (a *PlaybackAuthorizer) ActiveSessionIPCountsByLine(ctx context.Context, lineID int64, limit int) (map[string]int, error) {
	if lineID <= 0 {
		return map[string]int{}, nil
	}
	pattern := fmt.Sprintf("lease:%d:*", lineID)
	var cursor uint64
	counts := map[string]int{}
	for {
		keys, nextCursor, err := a.rdb.Scan(ctx, cursor, pattern, 500).Result()
		if err != nil {
			return nil, err
		}
		if len(keys) > 0 {
			liveKeys, ttlErr := a.filterLiveLeaseKeys(ctx, keys)
			if ttlErr != nil {
				return nil, ttlErr
			}
			if len(liveKeys) == 0 {
				cursor = nextCursor
				if cursor == 0 {
					break
				}
				continue
			}
			values, valErr := a.rdb.MGet(ctx, liveKeys...).Result()
			if valErr != nil {
				return nil, valErr
			}
			for i, key := range liveKeys {
				ip := extractIPFromLeaseValue(values[i])
				if ip == "" {
					ip = extractIPFromLeaseKey(key)
				}
				if ip == "" {
					continue
				}
				// Keep one logical connection per IP.
				counts[ip] = 1
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return trimIPCounts(counts, limit), nil
}

func (a *PlaybackAuthorizer) ActiveSessionIPMetrics(ctx context.Context, ipLimitPerLine int) (map[int64]map[string]int, error) {
	var cursor uint64
	perLine := map[int64]map[string]int{}
	for {
		keys, nextCursor, err := a.rdb.Scan(ctx, cursor, "lease:*", 500).Result()
		if err != nil {
			return nil, err
		}
		if len(keys) > 0 {
			liveKeys, ttlErr := a.filterLiveLeaseKeys(ctx, keys)
			if ttlErr != nil {
				return nil, ttlErr
			}
			if len(liveKeys) == 0 {
				cursor = nextCursor
				if cursor == 0 {
					break
				}
				continue
			}
			values, valErr := a.rdb.MGet(ctx, liveKeys...).Result()
			if valErr != nil {
				return nil, valErr
			}
			for i, key := range liveKeys {
				lineID, ok := parseLineIDFromLeaseKey(key)
				if !ok || lineID <= 0 {
					continue
				}
				ip := extractIPFromLeaseValue(values[i])
				if ip == "" {
					ip = extractIPFromLeaseKey(key)
				}
				if ip == "" {
					continue
				}
				if perLine[lineID] == nil {
					perLine[lineID] = map[string]int{}
				}
				// Keep one logical connection per IP.
				perLine[lineID][ip] = 1
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	if ipLimitPerLine > 0 {
		for lineID, counts := range perLine {
			perLine[lineID] = trimIPCounts(counts, ipLimitPerLine)
		}
	}
	return perLine, nil
}

func (a *PlaybackAuthorizer) CleanupDeadLeases(ctx context.Context, scanCount int) (deleted int, scanned int, err error) {
	if scanCount <= 0 {
		scanCount = 500
	}
	var cursor uint64
	for {
		keys, nextCursor, scanErr := a.rdb.Scan(ctx, cursor, "lease:*", int64(scanCount)).Result()
		if scanErr != nil {
			return deleted, scanned, scanErr
		}
		scanned += len(keys)
		if len(keys) > 0 {
			pipe := a.rdb.Pipeline()
			ttlCmds := make([]*redis.DurationCmd, len(keys))
			for i, key := range keys {
				ttlCmds[i] = pipe.PTTL(ctx, key)
			}
			if _, execErr := pipe.Exec(ctx); execErr != nil && execErr != redis.Nil {
				return deleted, scanned, execErr
			}
			stale := make([]string, 0)
			for i, cmd := range ttlCmds {
				ttl, ttlErr := cmd.Result()
				if ttlErr == redis.Nil {
					continue
				}
				if ttlErr != nil {
					return deleted, scanned, ttlErr
				}
				if ttl <= 0 {
					stale = append(stale, keys[i])
				}
			}
			if len(stale) > 0 {
				n, delErr := a.rdb.Del(ctx, stale...).Result()
				if delErr != nil {
					return deleted, scanned, delErr
				}
				deleted += int(n)
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return deleted, scanned, nil
}

func (a *PlaybackAuthorizer) filterLiveLeaseKeys(ctx context.Context, keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	pipe := a.rdb.Pipeline()
	ttlCmds := make([]*redis.DurationCmd, len(keys))
	for i, key := range keys {
		ttlCmds[i] = pipe.PTTL(ctx, key)
	}
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return nil, err
	}
	live := make([]string, 0, len(keys))
	noTTL := make([]string, 0)
	for i, cmd := range ttlCmds {
		ttl, err := cmd.Result()
		if err == redis.Nil {
			continue
		}
		if err != nil {
			return nil, err
		}
		if ttl > 0 {
			live = append(live, keys[i])
			continue
		}
		// Legacy or malformed lease key without TTL can keep users "online" forever.
		if ttl == -1 {
			noTTL = append(noTTL, keys[i])
		}
	}
	if len(noTTL) > 0 {
		_ = a.rdb.Del(ctx, noTTL...).Err()
	}
	return live, nil
}

func trimIPCounts(counts map[string]int, limit int) map[string]int {
	if limit <= 0 || len(counts) <= limit {
		return counts
	}
	type kv struct {
		ip    string
		count int
	}
	pairs := make([]kv, 0, len(counts))
	for ip, count := range counts {
		pairs = append(pairs, kv{ip: ip, count: count})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].count == pairs[j].count {
			return pairs[i].ip < pairs[j].ip
		}
		return pairs[i].count > pairs[j].count
	})
	trimmed := map[string]int{}
	for i := 0; i < len(pairs) && i < limit; i++ {
		trimmed[pairs[i].ip] = pairs[i].count
	}
	return trimmed
}

func extractIPFromLeaseValue(raw any) string {
	if raw == nil {
		return ""
	}
	switch v := raw.(type) {
	case string:
		return normalizeSessionIP(v)
	case []byte:
		return normalizeSessionIP(string(v))
	default:
		return ""
	}
}

func sessionIdentityFromLease(key string, raw any) string {
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey == "" {
		if ip := extractIPFromLeaseValue(raw); ip != "" {
			return "ip:" + ip
		}
		return ""
	}
	// Slot-based leases use unique session IDs in the key. Counting by key keeps
	// strict per-device/per-slot enforcement and avoids same-IP undercount.
	return "key:" + trimmedKey
}

func (a *PlaybackAuthorizer) isLineTokenBlocked(ctx context.Context, lineID int64, claims jwt.MapClaims) (bool, error) {
	key := fmt.Sprintf("linekill:%d", lineID)
	raw, err := a.rdb.Get(ctx, key).Result()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	killedAfter, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if parseErr != nil || killedAfter <= 0 {
		return false, nil
	}
	issuedAt := readInt64ClaimOrDefault(claims, "iat", 0)
	if issuedAt <= 0 {
		return true, nil
	}
	return issuedAt <= killedAfter, nil
}

func extractIPFromLeaseKey(key string) string {
	raw := strings.TrimSpace(key)
	if raw == "" {
		return ""
	}
	if idx := strings.LastIndex(raw, "ip:"); idx >= 0 {
		return normalizeSessionIP(raw[idx+len("ip:"):])
	}
	matches := leaseIPv4Re.FindAllStringSubmatch(raw, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		if len(matches[i]) < 2 {
			continue
		}
		if ip := normalizeSessionIP(matches[i][1]); ip != "" {
			return ip
		}
	}
	return ""
}

func normalizeSessionIP(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if strings.Contains(v, "/") {
		if ip, _, err := net.ParseCIDR(v); err == nil && ip != nil {
			return ip.String()
		}
	}
	if ip := net.ParseIP(v); ip != nil {
		return ip.String()
	}
	return ""
}

func readInt64Claim(claims jwt.MapClaims, key string) (int64, error) {
	v, ok := claims[key]
	if !ok {
		return 0, fmt.Errorf("missing claim")
	}
	switch t := v.(type) {
	case float64:
		return int64(t), nil
	case int64:
		return t, nil
	case string:
		return strconv.ParseInt(strings.TrimSpace(t), 10, 64)
	default:
		return 0, fmt.Errorf("unsupported type")
	}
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

func readInt64ClaimOrDefault(claims jwt.MapClaims, key string, fallback int64) int64 {
	v, ok := claims[key]
	if !ok {
		return fallback
	}
	switch t := v.(type) {
	case float64:
		return int64(t)
	case int64:
		return t
	case int:
		return int64(t)
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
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
	// Fallback without session_id: keep one logical session per (line_id, client_ip, token)
	// so mixed User-Agent requests from the same player don't create duplicate slots.
	if lineID, err := readInt64Claim(claims, "line_id"); err == nil && strings.TrimSpace(clientIP) != "" {
		if tok := strings.TrimSpace(tokenString); tok != "" {
			tokenHash := sha256.Sum256([]byte(tok))
			return fmt.Sprintf(
				"line:%d:ip:%s:tok:%s",
				lineID,
				strings.TrimSpace(clientIP),
				hex.EncodeToString(tokenHash[:8]),
			)
		}
		ua := strings.TrimSpace(strings.ToLower(userAgent))
		if ua == "" {
			ua = "-"
		}
		uaHash := sha256.Sum256([]byte(ua))
		return fmt.Sprintf(
			"line:%d:ip:%s:ua:%s",
			lineID,
			strings.TrimSpace(clientIP),
			hex.EncodeToString(uaHash[:8]),
		)
	}
	if jti, _ := claims["jti"].(string); strings.TrimSpace(jti) != "" {
		return jti + ":" + strings.TrimSpace(clientIP)
	}
	hash := sha256.Sum256([]byte(tokenString + "|" + clientIP))
	return hex.EncodeToString(hash[:16])
}

func (a *PlaybackAuthorizer) cleanupLegacyIPOnlyLeases(ctx context.Context, lineID int64, clientIP, currentLeaseKey string) {
	ip := strings.TrimSpace(clientIP)
	if lineID <= 0 || ip == "" {
		return
	}
	pattern := fmt.Sprintf("lease:%d:line:%d:ip:%s*", lineID, lineID, ip)
	var cursor uint64
	var toDelete []string
	for {
		keys, nextCursor, err := a.rdb.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			break
		}
		for _, key := range keys {
			k := strings.TrimSpace(key)
			if k == "" || k == currentLeaseKey {
				continue
			}
			if strings.Contains(k, ":ua:") || strings.Contains(k, ":tok:") {
				continue
			}
			toDelete = append(toDelete, k)
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	if len(toDelete) > 0 {
		_ = a.rdb.Del(ctx, toDelete...).Err()
	}
}

func parseLineIDFromLeaseKey(key string) (int64, bool) {
	parts := strings.Split(key, ":")
	if len(parts) < 3 || parts[0] != "lease" {
		return 0, false
	}
	lineID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, false
	}
	return lineID, true
}
