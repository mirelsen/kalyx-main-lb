package sessionmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type Store struct {
	rdb *redis.Client
}

type SessionRecord struct {
	LineID         int64  `json:"line_id"`
	StreamID       string `json:"stream_id"`
	SessionID      string `json:"session_id"`
	ClientIP       string `json:"client_ip"`
	UserAgent      string `json:"user_agent"`
	LBID           string `json:"lb_id"`
	MaxConnections int    `json:"max_connections"`
	LastSeenUnixMs int64  `json:"last_seen_unix_ms"`
	ExpiresUnixMs  int64  `json:"expires_unix_ms"`
}

type OpenOrRefreshInput struct {
	LineID         int64
	StreamID       string
	SessionID      string
	ClientIP       string
	UserAgent      string
	LBID           string
	MaxConnections int
	TTL            time.Duration
}

type OpenOrRefreshResult struct {
	Allowed     bool  `json:"allowed"`
	ActiveCount int   `json:"active_count"`
	LineID      int64 `json:"line_id"`
}

type PresenceEntry struct {
	LineID         int64 `json:"line_id"`
	ActiveCount    int   `json:"active_count"`
	Online         bool  `json:"online"`
	LastSeenUnixMs int64 `json:"last_seen_unix_ms"`
}

func NewStore(redisAddr string) *Store {
	return &Store{
		rdb: redis.NewClient(&redis.Options{Addr: redisAddr}),
	}
}

func (s *Store) Close() error {
	return s.rdb.Close()
}

func lineZSetKey(lineID int64) string {
	return "sm:line:" + strconv.FormatInt(lineID, 10) + ":sessions"
}

func sessionKey(lineID int64, sessionID string) string {
	return "sm:session:" + strconv.FormatInt(lineID, 10) + ":" + strings.TrimSpace(sessionID)
}

func lastSeenKey(lineID int64) string {
	return "sm:line:" + strconv.FormatInt(lineID, 10) + ":last_seen_ms"
}

const openOrRefreshScript = `
local lineKey = KEYS[1]
local sessKey = KEYS[2]
local lastSeenKey = KEYS[3]
local nowMs = tonumber(ARGV[1])
local expMs = tonumber(ARGV[2])
local ttlMs = tonumber(ARGV[3])
local maxConn = tonumber(ARGV[4])
local sessionID = ARGV[5]
local payload = ARGV[6]

redis.call("ZREMRANGEBYSCORE", lineKey, "-inf", nowMs)
local exists = redis.call("EXISTS", sessKey)
if exists == 1 then
	redis.call("SET", sessKey, payload, "PX", ttlMs)
	redis.call("ZADD", lineKey, expMs, sessionID)
	redis.call("PEXPIRE", lineKey, ttlMs + 10000)
	redis.call("SET", lastSeenKey, tostring(nowMs), "PX", 86400000)
	local active = redis.call("ZCARD", lineKey)
	return {1, active}
end

local activeBefore = redis.call("ZCARD", lineKey)
if activeBefore >= maxConn then
	return {0, activeBefore}
end

redis.call("SET", sessKey, payload, "PX", ttlMs)
redis.call("ZADD", lineKey, expMs, sessionID)
redis.call("PEXPIRE", lineKey, ttlMs + 10000)
redis.call("SET", lastSeenKey, tostring(nowMs), "PX", 86400000)
local activeAfter = redis.call("ZCARD", lineKey)
return {1, activeAfter}
`

const closeScript = `
local lineKey = KEYS[1]
local sessKey = KEYS[2]
local nowMs = tonumber(ARGV[1])
local sessionID = ARGV[2]
redis.call("DEL", sessKey)
redis.call("ZREMRANGEBYSCORE", lineKey, "-inf", nowMs)
redis.call("ZREM", lineKey, sessionID)
local active = redis.call("ZCARD", lineKey)
return active
`

func (s *Store) OpenOrRefresh(ctx context.Context, in OpenOrRefreshInput) (OpenOrRefreshResult, error) {
	if in.LineID <= 0 {
		return OpenOrRefreshResult{}, fmt.Errorf("invalid line_id")
	}
	if strings.TrimSpace(in.SessionID) == "" {
		return OpenOrRefreshResult{}, fmt.Errorf("missing session_id")
	}
	if in.MaxConnections <= 0 {
		in.MaxConnections = 1
	}
	if in.TTL <= 0 {
		in.TTL = 15 * time.Second
	}
	now := time.Now().UTC()
	exp := now.Add(in.TTL)
	record := SessionRecord{
		LineID:         in.LineID,
		StreamID:       strings.TrimSpace(in.StreamID),
		SessionID:      strings.TrimSpace(in.SessionID),
		ClientIP:       strings.TrimSpace(in.ClientIP),
		UserAgent:      strings.TrimSpace(in.UserAgent),
		LBID:           strings.TrimSpace(in.LBID),
		MaxConnections: in.MaxConnections,
		LastSeenUnixMs: now.UnixMilli(),
		ExpiresUnixMs:  exp.UnixMilli(),
	}
	raw, _ := json.Marshal(record)
	ttlMs := in.TTL.Milliseconds()
	if ttlMs < 1 {
		ttlMs = 1
	}
	args := []any{
		now.UnixMilli(),
		exp.UnixMilli(),
		ttlMs,
		in.MaxConnections,
		record.SessionID,
		string(raw),
	}
	cmd := s.rdb.Eval(ctx, openOrRefreshScript, []string{
		lineZSetKey(in.LineID),
		sessionKey(in.LineID, record.SessionID),
		lastSeenKey(in.LineID),
	}, args...)
	res, err := cmd.Result()
	if err != nil {
		return OpenOrRefreshResult{}, err
	}
	items, ok := res.([]any)
	if !ok || len(items) < 2 {
		return OpenOrRefreshResult{}, fmt.Errorf("invalid session manager response")
	}
	allowed := toInt64(items[0]) == 1
	active := int(toInt64(items[1]))
	if active < 0 {
		active = 0
	}
	return OpenOrRefreshResult{
		Allowed:     allowed,
		ActiveCount: active,
		LineID:      in.LineID,
	}, nil
}

func (s *Store) CloseSession(ctx context.Context, lineID int64, rawSessionID string) (int, error) {
	sessionID := strings.TrimSpace(rawSessionID)
	if lineID <= 0 || sessionID == "" {
		return 0, nil
	}
	cmd := s.rdb.Eval(ctx, closeScript, []string{
		lineZSetKey(lineID),
		sessionKey(lineID, sessionID),
	}, time.Now().UTC().UnixMilli(), sessionID)
	res, err := cmd.Result()
	if err != nil {
		return 0, err
	}
	active := int(toInt64(res))
	if active < 0 {
		active = 0
	}
	return active, nil
}

func (s *Store) ActiveCounts(ctx context.Context, lineIDs []int64) (map[int64]int, error) {
	out := map[int64]int{}
	clean := uniquePositiveLineIDs(lineIDs)
	if len(clean) == 0 {
		return out, nil
	}
	now := time.Now().UTC().UnixMilli()
	pipe := s.rdb.Pipeline()
	type row struct {
		lineID int64
		card   *redis.IntCmd
	}
	rows := make([]row, 0, len(clean))
	for _, lineID := range clean {
		key := lineZSetKey(lineID)
		pipe.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(now, 10))
		card := pipe.ZCard(ctx, key)
		rows = append(rows, row{lineID: lineID, card: card})
	}
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return nil, err
	}
	for _, item := range rows {
		value, err := item.card.Result()
		if err != nil {
			continue
		}
		if value < 0 {
			value = 0
		}
		out[item.lineID] = int(value)
	}
	return out, nil
}

func (s *Store) Presence(ctx context.Context, lineIDs []int64) (map[int64]PresenceEntry, error) {
	out := map[int64]PresenceEntry{}
	clean := uniquePositiveLineIDs(lineIDs)
	if len(clean) == 0 {
		return out, nil
	}
	counts, err := s.ActiveCounts(ctx, clean)
	if err != nil {
		return nil, err
	}
	pipe := s.rdb.Pipeline()
	lastSeenCmd := map[int64]*redis.StringCmd{}
	for _, lineID := range clean {
		lastSeenCmd[lineID] = pipe.Get(ctx, lastSeenKey(lineID))
	}
	_, _ = pipe.Exec(ctx)
	for _, lineID := range clean {
		lastSeen := int64(0)
		if cmd := lastSeenCmd[lineID]; cmd != nil {
			if value, cmdErr := cmd.Result(); cmdErr == nil {
				if parsed, convErr := strconv.ParseInt(strings.TrimSpace(value), 10, 64); convErr == nil && parsed > 0 {
					lastSeen = parsed
				}
			}
		}
		count := counts[lineID]
		out[lineID] = PresenceEntry{
			LineID:         lineID,
			ActiveCount:    count,
			Online:         count > 0,
			LastSeenUnixMs: lastSeen,
		}
	}
	return out, nil
}

func uniquePositiveLineIDs(in []int64) []int64 {
	if len(in) == 0 {
		return nil
	}
	out := make([]int64, 0, len(in))
	seen := map[int64]bool{}
	for _, v := range in {
		if v <= 0 || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func toInt64(v any) int64 {
	switch t := v.(type) {
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return int64(t)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		return n
	default:
		return 0
	}
}
