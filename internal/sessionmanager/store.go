package sessionmanager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	StartedUnixMs  int64  `json:"started_unix_ms"`
	LastSeenUnixMs int64  `json:"last_seen_unix_ms"`
	ExpiresUnixMs  int64  `json:"expires_unix_ms"`
}

type OpenOrRefreshInput struct {
	LineID          int64
	StreamID        string
	SessionID       string
	ClientIP        string
	UserAgent       string
	LBID            string
	MaxConnections  int
	TTL             time.Duration
	AbsoluteTimeout time.Duration
	KickoutBlock    time.Duration
}

type OpenOrRefreshResult struct {
	Allowed            bool   `json:"allowed"`
	ActiveCount        int    `json:"active_count"`
	LineID             int64  `json:"line_id"`
	SessionID          string `json:"session_id"`
	Reused             bool   `json:"reused"`
	Reason             string   `json:"reason,omitempty"`
	BlockedUntilUnixMs int64    `json:"blocked_until_unix_ms,omitempty"`
	DroppedSessionIDs  []string `json:"dropped_session_ids,omitempty"`
}

type PresenceEntry struct {
	LineID         int64 `json:"line_id"`
	ActiveCount    int   `json:"active_count"`
	Online         bool  `json:"online"`
	LastSeenUnixMs int64 `json:"last_seen_unix_ms"`
}

type ConnectionSlot struct {
	LineID         int64  `json:"line_id"`
	SessionID      string `json:"session_id"`
	StreamID       string `json:"stream_id"`
	ClientIP       string `json:"client_ip"`
	UserAgent      string `json:"user_agent"`
	LBID           string `json:"lb_id"`
	State          string `json:"state"`
	LastSeenUnixMs int64  `json:"last_seen_unix_ms"`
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

func sessionPrefix(lineID int64) string {
	return "sm:session:" + strconv.FormatInt(lineID, 10) + ":"
}

func sessionSeqKey(lineID int64) string {
	return "sm:line:" + strconv.FormatInt(lineID, 10) + ":session_seq"
}

func lineBlockKey(lineID int64) string {
	return "sm:line:" + strconv.FormatInt(lineID, 10) + ":kick_block_until_ms"
}

func lastSeenKey(lineID int64) string {
	return "sm:line:" + strconv.FormatInt(lineID, 10) + ":last_seen_ms"
}

const openOrRefreshScript = `
local lineKey = KEYS[1]
local candidateKey = KEYS[2]
local lastSeenKey = KEYS[3]
local seqKey = KEYS[4]
local nowMs = tonumber(ARGV[1])
local expMs = tonumber(ARGV[2])
local ttlMs = tonumber(ARGV[3])
local maxConn = tonumber(ARGV[4])
local candidateSessionID = ARGV[5]
local slotPrefix = ARGV[6]
local lineID = ARGV[7]
local streamID = ARGV[8]
local clientIP = ARGV[9]
local userAgent = ARGV[10]
local lbID = ARGV[11]
local fingerprint = ARGV[12]
local zapWindowMs = tonumber(ARGV[13])
local overflowGraceMs = tonumber(ARGV[14])
local absoluteTimeoutMs = tonumber(ARGV[15])
local kickoutBlockMs = tonumber(ARGV[16])
local lineBlockKey = ARGV[17]
local staleAfterMs = tonumber(ARGV[18])
local overflowKey = "sm:line:" .. tostring(lineID) .. ":overflow_since_ms"
local overflowClosedKey = "sm:line:" .. tostring(lineID) .. ":overflow_closed"
local droppedSIDs = {}

local function slotKey(sessionID)
	return slotPrefix .. sessionID
end

local function normUA(raw)
	if raw == false or raw == nil then
		return ""
	end
	local s = string.lower(tostring(raw))
	s = string.gsub(s, "^%s+", "")
	s = string.gsub(s, "%s+$", "")
	if s == "" or s == "-" then
		return ""
	end
	return s
end

local incomingUA = normUA(userAgent)

local function isIPv6(ip)
	if ip == nil or ip == false then
		return false
	end
	return string.find(tostring(ip), ":", 1, true) ~= nil
end

local function cleanupExpired()
	local expired = redis.call("ZRANGEBYSCORE", lineKey, "-inf", nowMs)
	for _, sid in ipairs(expired) do
		redis.call("DEL", slotKey(sid))
	end
	redis.call("ZREMRANGEBYSCORE", lineKey, "-inf", nowMs)
end

local function writeSlot(sessionID)
	local key = slotKey(sessionID)
	local startedUnixMs = redis.call("HGET", key, "started_unix_ms")
	if startedUnixMs == false or startedUnixMs == nil or tostring(startedUnixMs) == "" then
		startedUnixMs = tostring(nowMs)
	end
	redis.call("HSET", key,
		"line_id", lineID,
		"session_id", sessionID,
		"stream_id", streamID,
		"client_ip", clientIP,
		"user_agent", userAgent,
		"lb_id", lbID,
		"state", "ACTIVE",
		"started_unix_ms", tostring(startedUnixMs),
		"last_seen_unix_ms", tostring(nowMs),
		"expires_unix_ms", tostring(expMs),
		"fingerprint", fingerprint
	)
	redis.call("PEXPIRE", key, ttlMs)
	redis.call("ZADD", lineKey, expMs, sessionID)
	redis.call("PEXPIRE", lineKey, ttlMs + 10000)
	redis.call("SET", lastSeenKey, tostring(nowMs), "PX", 86400000)
end

local function dropOldestStarted()
	local ids = redis.call("ZRANGE", lineKey, 0, -1)
	local bestSID = ""
	local bestStarted = 0
	for _, sid in ipairs(ids) do
		local started = tonumber(redis.call("HGET", slotKey(sid), "started_unix_ms") or "0")
		if started <= 0 then
			started = tonumber(redis.call("HGET", slotKey(sid), "last_seen_unix_ms") or "0")
		end
		if bestSID == "" or (started > 0 and (bestStarted == 0 or started < bestStarted)) then
			bestSID = sid
			bestStarted = started
		end
	end
	if bestSID ~= "" then
		redis.call("DEL", slotKey(bestSID))
		redis.call("ZREM", lineKey, bestSID)
		table.insert(droppedSIDs, bestSID)
	end
end

local function droppedCSV()
	if #droppedSIDs == 0 then
		return ""
	end
	return table.concat(droppedSIDs, ",")
end

local function dropLeastRecent()
	local ids = redis.call("ZRANGE", lineKey, 0, -1)
	local bestSID = ""
	local bestSeen = 0
	local staleSID = ""
	local staleSeen = 0
	for _, sid in ipairs(ids) do
		local seen = tonumber(redis.call("HGET", slotKey(sid), "last_seen_unix_ms") or "0")
		if seen <= 0 then
			seen = tonumber(redis.call("HGET", slotKey(sid), "started_unix_ms") or "0")
		end
		if bestSID == "" or (seen > 0 and (bestSeen == 0 or seen < bestSeen)) then
			bestSID = sid
			bestSeen = seen
		end
		if seen > 0 and (nowMs - seen) > 5000 then
			if staleSID == "" or seen < staleSeen then
				staleSID = sid
				staleSeen = seen
			end
		end
	end
	if staleSID ~= "" then
		bestSID = staleSID
	end
	if bestSID ~= "" then
		redis.call("DEL", slotKey(bestSID))
		redis.call("ZREM", lineKey, bestSID)
		redis.call("SET", "sm:line:" .. tostring(lineID) .. ":dropped:" .. bestSID, "1", "PX", 30000)
		table.insert(droppedSIDs, bestSID)
	end
end

local function trimToMax()
	while tonumber(redis.call("ZCARD", lineKey)) > maxConn do
		dropLeastRecent()
	end
end

local function enforceOverflowGrace()
	if overflowGraceMs == nil or overflowGraceMs <= 0 then
		return
	end
	local active = redis.call("ZCARD", lineKey)
	if active < maxConn then
		-- A real slot left: allow a future overflow (zap / next extra).
		redis.call("DEL", overflowKey)
		redis.call("DEL", overflowClosedKey)
		return
	end
	if active <= maxConn then
		redis.call("DEL", overflowKey)
		return
	end
	-- active > maxConn. Keep the extra zap sessions for the grace window,
	-- then drop the ones that stopped refreshing and return to maxConn.
	local since = tonumber(redis.call("GET", overflowKey) or "0")
	if since <= 0 then
		redis.call("SET", overflowKey, tostring(nowMs), "PX", overflowGraceMs + 60000)
		return
	end
	if (nowMs - since) < overflowGraceMs then
		return
	end
	trimToMax()
	redis.call("DEL", overflowKey)
end

cleanupExpired()
enforceOverflowGrace()

if candidateSessionID ~= "" then
	for _, droppedSID in ipairs(droppedSIDs) do
		if droppedSID == candidateSessionID then
			local activeDropped = redis.call("ZCARD", lineKey)
			return {0, activeDropped, "", 0, "overflow_trim", 0, droppedCSV()}
		end
	end
end

local blockedUntilMs = tonumber(redis.call("GET", lineBlockKey) or "0")
if blockedUntilMs > nowMs then
	local activeBlocked = redis.call("ZCARD", lineKey)
	return {0, activeBlocked, "", 0, "kickout_block", blockedUntilMs}
end
if blockedUntilMs > 0 then
	redis.call("DEL", lineBlockKey)
end

if candidateSessionID ~= "" and redis.call("EXISTS", "sm:line:" .. tostring(lineID) .. ":dropped:" .. candidateSessionID) == 1 then
	local activeDropped = redis.call("ZCARD", lineKey)
	return {0, activeDropped, "", 0, "overflow_trim", 0, candidateSessionID}
end

if candidateSessionID ~= "" and redis.call("EXISTS", candidateKey) == 1 then
	writeSlot(candidateSessionID)
	local active = redis.call("ZCARD", lineKey)
	if #droppedSIDs > 0 then
		return {1, active, candidateSessionID, 1, "", 0, droppedCSV()}
	end
	return {1, active, candidateSessionID, 1}
end

local reusable = ""
local absoluteExpired = false
local sameFpNewest = ""
local sameFpNewestSeen = 0
local sameFpCount = 0
local sameFpInWindow = ""
local sameFpInWindowStarted = 0
local sameFpIDs = {}
local otherFamilyIDs = {}
local sameStreamReusable = ""
local sameStreamReusableStarted = 0
local staleFpReusable = ""
local staleFpReusableStarted = 0
local oldestSID = ""
local oldestSeen = 0
local ids = redis.call("ZRANGE", lineKey, 0, -1)
for _, sid in ipairs(ids) do
	local key = slotKey(sid)
	local lastSeenRaw = redis.call("HGET", key, "last_seen_unix_ms")
	local lastSeen = tonumber(lastSeenRaw or "0")
	local startedRaw = redis.call("HGET", key, "started_unix_ms")
	local started = tonumber(startedRaw or "0")
	if started <= 0 then
		started = lastSeen
		if started <= 0 then
			started = nowMs
		end
		redis.call("HSET", key, "started_unix_ms", tostring(started))
	end
	if absoluteTimeoutMs ~= nil and absoluteTimeoutMs > 0 and (nowMs - started) >= absoluteTimeoutMs then
		redis.call("DEL", key)
		redis.call("ZREM", lineKey, sid)
		absoluteExpired = true
	else
	if oldestSID == "" or (lastSeen > 0 and (oldestSeen == 0 or lastSeen < oldestSeen)) then
		oldestSID = sid
		oldestSeen = lastSeen
	end
	local fp = redis.call("HGET", key, "fingerprint")
	local slotUA = normUA(redis.call("HGET", key, "user_agent"))
	local slotIP = tostring(redis.call("HGET", key, "client_ip") or "")
	if fp == fingerprint then
		sameFpCount = sameFpCount + 1
		table.insert(sameFpIDs, sid)
		if lastSeen > sameFpNewestSeen then
			sameFpNewestSeen = lastSeen
			sameFpNewest = sid
		end
		-- Rapid zap: reuse a slot this same IP+UA started in the grace window.
		-- Do not use last_seen — keepalive would make all TVs behind NAT look
		-- like they are zapping.
		if overflowGraceMs ~= nil and overflowGraceMs > 0 and started > 0 and (nowMs - started) <= overflowGraceMs then
			if sameFpInWindow == "" or started > sameFpInWindowStarted then
				sameFpInWindow = sid
				sameFpInWindowStarted = started
			end
		end
		-- MAIN has no player session id. A live slot stays a separate
		-- connection. Reuse only a slot that is still waiting for the LB,
		-- or one the player has already left.
		if lbID == "" then
			local slotStream = tostring(redis.call("HGET", key, "stream_id") or "")
			local slotLB = tostring(redis.call("HGET", key, "lb_id") or "")
			local pending = slotLB == ""
			local stale = lastSeen <= 0 or (staleAfterMs ~= nil and staleAfterMs > 0 and (nowMs - lastSeen) > staleAfterMs)
			if slotStream == streamID and (pending or stale) then
				if sameStreamReusable == "" or started > sameStreamReusableStarted then
					sameStreamReusable = sid
					sameStreamReusableStarted = started
				end
			elseif stale then
				if staleFpReusable == "" or started > staleFpReusableStarted then
					staleFpReusable = sid
					staleFpReusableStarted = started
				end
			end
		end
	elseif incomingUA ~= "" and slotUA == incomingUA and isIPv6(slotIP) ~= isIPv6(clientIP) then
		table.insert(otherFamilyIDs, sid)
	end
	end
end

if absoluteExpired then
	local blockedUntil = 0
	if kickoutBlockMs ~= nil and kickoutBlockMs > 0 then
		blockedUntil = nowMs + kickoutBlockMs
		redis.call("PSETEX", lineBlockKey, kickoutBlockMs, tostring(blockedUntil))
	end
	local activeAfterKickout = redis.call("ZCARD", lineKey)
	return {0, activeAfterKickout, "", 0, "absolute_timeout", blockedUntil}
end

local function allocateSessionID()
	local seq = redis.call("INCR", seqKey)
	return lineID .. ":" .. tostring(nowMs) .. ":" .. tostring(seq)
end

-- Same player on the other IP family may reuse the slot.
-- Same IP and same user agent still count as a new connection.
if #otherFamilyIDs == 1 then
	-- Unique IPv4/IPv6 pair with the same UA (Happy Eyeballs). Ambiguous
	-- when several TVs share the UA, so only merge if exactly one match.
	reusable = otherFamilyIDs[1]
end

-- Reconnect of the same channel, or a channel change after the previous
-- stream stopped refreshing, keeps the same connection count.
if reusable == "" and lbID == "" then
	if sameStreamReusable ~= "" then
		reusable = sameStreamReusable
	elseif staleFpReusable ~= "" then
		reusable = staleFpReusable
	end
end

-- MAIN admission path rotates the concrete session_id for a reused slot and
-- replaces old lease atomically (old token/lease becomes stale).
if reusable ~= "" then
	if lbID == "" then
		local replacementSessionID = allocateSessionID()
		redis.call("DEL", slotKey(reusable))
		redis.call("ZREM", lineKey, reusable)
		table.insert(droppedSIDs, reusable)
		reusable = replacementSessionID
	end
	writeSlot(reusable)
	local active = redis.call("ZCARD", lineKey)
	if #droppedSIDs > 0 then
		return {1, active, reusable, 1, "", 0, droppedCSV()}
	end
	return {1, active, reusable, 1}
end

-- Zap may open the next channel before the previous stream disappears.
-- Allow the extra sessions now and trim back to maxConn after the grace window.
local newSessionID = allocateSessionID()
writeSlot(newSessionID)
local activeAfter = redis.call("ZCARD", lineKey)
if activeAfter > maxConn and redis.call("EXISTS", overflowKey) == 0 then
	redis.call("SET", overflowKey, tostring(nowMs), "PX", overflowGraceMs + 60000)
end
return {1, activeAfter, newSessionID, 0}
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
		StartedUnixMs:  now.UnixMilli(),
		LastSeenUnixMs: now.UnixMilli(),
		ExpiresUnixMs:  exp.UnixMilli(),
	}
	ttlMs := in.TTL.Milliseconds()
	if ttlMs < 1 {
		ttlMs = 1
	}
	fingerprint := buildFingerprint(record.ClientIP, record.UserAgent)
	const zapWindow = 8 * time.Second
	// Rapid zap may leave extra sessions open. After this window the line
	// is trimmed back to max_connections.
	const overflowGrace = 12 * time.Second
	// Longer than the LB refresh interval, shorter than the live lease TTL.
	const staleAfter = 12 * time.Second
	absoluteMs := in.AbsoluteTimeout.Milliseconds()
	if absoluteMs < 0 {
		absoluteMs = 0
	}
	kickoutMs := in.KickoutBlock.Milliseconds()
	if kickoutMs < 0 {
		kickoutMs = 0
	}
	args := []any{
		now.UnixMilli(),
		exp.UnixMilli(),
		ttlMs,
		in.MaxConnections,
		record.SessionID,
		sessionPrefix(in.LineID),
		strconv.FormatInt(in.LineID, 10),
		record.StreamID,
		record.ClientIP,
		record.UserAgent,
		record.LBID,
		fingerprint,
		zapWindow.Milliseconds(),
		overflowGrace.Milliseconds(),
		absoluteMs,
		kickoutMs,
		lineBlockKey(in.LineID),
		staleAfter.Milliseconds(),
	}
	cmd := s.rdb.Eval(ctx, openOrRefreshScript, []string{
		lineZSetKey(in.LineID),
		sessionKey(in.LineID, record.SessionID),
		lastSeenKey(in.LineID),
		sessionSeqKey(in.LineID),
	}, args...)
	res, err := cmd.Result()
	if err != nil {
		return OpenOrRefreshResult{}, err
	}
	items, ok := res.([]any)
	if !ok || len(items) < 4 {
		return OpenOrRefreshResult{}, fmt.Errorf("invalid session manager response")
	}
	allowed := toInt64(items[0]) == 1
	active := int(toInt64(items[1]))
	slotID := strings.TrimSpace(fmt.Sprintf("%v", items[2]))
	reused := toInt64(items[3]) == 1
	reason := ""
	if len(items) >= 5 {
		reason = strings.TrimSpace(fmt.Sprintf("%v", items[4]))
	}
	blockedUntilUnixMs := int64(0)
	if len(items) >= 6 {
		blockedUntilUnixMs = toInt64(items[5])
		if blockedUntilUnixMs < 0 {
			blockedUntilUnixMs = 0
		}
	}
	var dropped []string
	if len(items) >= 7 {
		raw := strings.TrimSpace(fmt.Sprintf("%v", items[6]))
		if raw != "" && raw != "<nil>" {
			for _, part := range strings.Split(raw, ",") {
				part = strings.TrimSpace(part)
				if part != "" {
					dropped = append(dropped, part)
				}
			}
		}
	}
	if active < 0 {
		active = 0
	}
	return OpenOrRefreshResult{
		Allowed:            allowed,
		ActiveCount:        active,
		LineID:             in.LineID,
		SessionID:          slotID,
		Reused:             reused,
		Reason:             reason,
		BlockedUntilUnixMs: blockedUntilUnixMs,
		DroppedSessionIDs:  dropped,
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

func (s *Store) Slots(ctx context.Context, lineIDs []int64) (map[int64][]ConnectionSlot, error) {
	out := map[int64][]ConnectionSlot{}
	clean := uniquePositiveLineIDs(lineIDs)
	if len(clean) == 0 {
		return out, nil
	}
	now := time.Now().UTC().UnixMilli()
	pipe := s.rdb.Pipeline()
	lineSlots := map[int64]*redis.StringSliceCmd{}
	for _, lineID := range clean {
		key := lineZSetKey(lineID)
		pipe.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(now, 10))
		lineSlots[lineID] = pipe.ZRange(ctx, key, 0, -1)
	}
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return nil, err
	}
	slotPipe := s.rdb.Pipeline()
	type slotMeta struct {
		lineID    int64
		sessionID string
		cmd       *redis.MapStringStringCmd
	}
	metas := make([]slotMeta, 0, len(clean)*2)
	for _, lineID := range clean {
		slotIDs, err := lineSlots[lineID].Result()
		if err != nil {
			continue
		}
		for _, sessionID := range slotIDs {
			sid := strings.TrimSpace(sessionID)
			if sid == "" {
				continue
			}
			cmd := slotPipe.HGetAll(ctx, sessionKey(lineID, sid))
			metas = append(metas, slotMeta{
				lineID:    lineID,
				sessionID: sid,
				cmd:       cmd,
			})
		}
	}
	if len(metas) == 0 {
		return out, nil
	}
	if _, err := slotPipe.Exec(ctx); err != nil && err != redis.Nil {
		return nil, err
	}
	for _, meta := range metas {
		values, err := meta.cmd.Result()
		if err != nil || len(values) == 0 {
			continue
		}
		lastSeen := parseInt64(values["last_seen_unix_ms"])
		slot := ConnectionSlot{
			LineID:         meta.lineID,
			SessionID:      strings.TrimSpace(values["session_id"]),
			StreamID:       strings.TrimSpace(values["stream_id"]),
			ClientIP:       strings.TrimSpace(values["client_ip"]),
			UserAgent:      strings.TrimSpace(values["user_agent"]),
			LBID:           strings.TrimSpace(values["lb_id"]),
			State:          strings.TrimSpace(values["state"]),
			LastSeenUnixMs: lastSeen,
		}
		if slot.SessionID == "" {
			slot.SessionID = meta.sessionID
		}
		if slot.State == "" {
			slot.State = "ACTIVE"
		}
		out[meta.lineID] = append(out[meta.lineID], slot)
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

func buildFingerprint(clientIP, userAgent string) string {
	ip := strings.TrimSpace(clientIP)
	ua := strings.TrimSpace(strings.ToLower(userAgent))
	if ua == "" {
		ua = "-"
	}
	sum := sha256.Sum256([]byte(ip + "|" + ua))
	return hex.EncodeToString(sum[:16])
}

func parseInt64(raw string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return n
}
