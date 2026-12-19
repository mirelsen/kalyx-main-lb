package sessionmanager

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestOpenOrRefreshRejectsSecondConnectionOnSameIPAndUA(t *testing.T) {
	redisServer := miniredis.RunT(t)
	store := NewStore(redisServer.Addr())
	t.Cleanup(func() { _ = store.Close() })

	ctx := context.Background()
	first, err := store.OpenOrRefresh(ctx, OpenOrRefreshInput{
		LineID:         515,
		StreamID:       "735",
		SessionID:      "line:515:ip:5.146.89.166:ua:vlc",
		ClientIP:       "5.146.89.166",
		UserAgent:      "VLC/3.0.20 LibVLC/3.0.20",
		MaxConnections: 1,
		TTL:            30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !first.Allowed || first.SessionID == "" {
		t.Fatalf("first connection rejected: %+v", first)
	}

	second, err := store.OpenOrRefresh(ctx, OpenOrRefreshInput{
		LineID:         515,
		StreamID:       "741",
		SessionID:      "line:515:ip:5.146.89.166:ua:vlc:second",
		ClientIP:       "5.146.89.166",
		UserAgent:      "VLC/3.0.20 LibVLC/3.0.20",
		MaxConnections: 1,
		TTL:            30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Allowed || second.ActiveCount != 2 {
		t.Fatalf("zap overflow was rejected: %+v", second)
	}

	refresh, err := store.OpenOrRefresh(ctx, OpenOrRefreshInput{
		LineID:         515,
		StreamID:       "735",
		SessionID:      first.SessionID,
		ClientIP:       "5.146.89.166",
		UserAgent:      "VLC/3.0.20 LibVLC/3.0.20",
		LBID:           "12",
		MaxConnections: 1,
		TTL:            30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !refresh.Allowed || refresh.SessionID != first.SessionID {
		t.Fatalf("existing connection was not refreshed: %+v", refresh)
	}

	if _, err := store.CloseSession(ctx, 515, first.SessionID); err != nil {
		t.Fatal(err)
	}
	afterClose, err := store.OpenOrRefresh(ctx, OpenOrRefreshInput{
		LineID:         515,
		StreamID:       "741",
		SessionID:      "line:515:ip:5.146.89.166:ua:vlc:next",
		ClientIP:       "5.146.89.166",
		UserAgent:      "VLC/3.0.20 LibVLC/3.0.20",
		MaxConnections: 1,
		TTL:            30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !afterClose.Allowed {
		t.Fatalf("connection after the first slot closed was rejected: %+v", afterClose)
	}
}

func TestOpenOrRefreshAllowsTwoLiveConnectionsAndRejectsTheThird(t *testing.T) {
	store := newLimitTestStore(t)
	ctx := context.Background()

	first := openMain(t, store, "735", 2)
	refreshLB(t, store, first.SessionID, "735", 2)
	second := openMain(t, store, "741", 2)
	refreshLB(t, store, second.SessionID, "741", 2)

	third, err := store.OpenOrRefresh(ctx, mainInput("758", 2))
	if err != nil {
		t.Fatal(err)
	}
	if !third.Allowed || third.ActiveCount != 3 {
		t.Fatalf("third connection during zap was rejected: %+v", third)
	}
}

func TestOpenOrRefreshReusesPendingSameStream(t *testing.T) {
	store := newLimitTestStore(t)

	first := openMain(t, store, "735", 1)
	again := openMain(t, store, "735", 1)
	if !again.Allowed || !again.Reused {
		t.Fatalf("pending reopen of the same stream was rejected: %+v", again)
	}
	if again.ActiveCount != 1 {
		t.Fatalf("pending reopen used %d slots", again.ActiveCount)
	}
	if again.SessionID != first.SessionID {
		t.Fatalf("main reopen changed the session id: first=%s again=%s", first.SessionID, again.SessionID)
	}
}

func TestOpenOrRefreshRejectsSecondLivePlayerOnSameStream(t *testing.T) {
	store := newLimitTestStore(t)

	first := openMain(t, store, "735", 1)
	refreshLB(t, store, first.SessionID, "735", 1)

	second, err := store.OpenOrRefresh(context.Background(), mainInput("735", 1))
	if err != nil {
		t.Fatal(err)
	}
	if !second.Allowed || second.ActiveCount != 2 {
		t.Fatalf("second live player during the zap window was rejected: %+v", second)
	}
}

func TestOpenOrRefreshReusesStreamAfterPlayerLeaves(t *testing.T) {
	store := newLimitTestStore(t)

	first := openMain(t, store, "735", 1)
	refreshLB(t, store, first.SessionID, "735", 1)
	markSlotStale(t, store, first.SessionID)

	again := openMain(t, store, "735", 1)
	if !again.Allowed || !again.Reused || again.ActiveCount != 1 {
		t.Fatalf("reconnect after the player left was rejected: %+v", again)
	}
}

func TestOpenOrRefreshRejectsChannelChangeWhilePreviousStreamIsLive(t *testing.T) {
	store := newLimitTestStore(t)

	first := openMain(t, store, "735", 1)
	refreshLB(t, store, first.SessionID, "735", 1)

	next, err := store.OpenOrRefresh(context.Background(), mainInput("741", 1))
	if err != nil {
		t.Fatal(err)
	}
	if !next.Allowed || next.ActiveCount != 2 {
		t.Fatalf("channel change while the previous stream was still open was rejected: %+v", next)
	}
}

func TestOverflowTrimReturnsLineToMaxConnections(t *testing.T) {
	store := newLimitTestStore(t)
	ctx := context.Background()

	first := openMain(t, store, "735", 1)
	refreshLB(t, store, first.SessionID, "735", 1)
	second := openMain(t, store, "741", 1)
	refreshLB(t, store, second.SessionID, "741", 1)
	markSlotStale(t, store, first.SessionID)

	old := time.Now().UTC().Add(-13 * time.Second).UnixMilli()
	if err := store.rdb.Set(ctx, "sm:line:515:overflow_since_ms", old, 0).Err(); err != nil {
		t.Fatal(err)
	}

	refreshLB(t, store, second.SessionID, "741", 1)
	slots, err := store.Slots(ctx, []int64{515})
	if err != nil {
		t.Fatal(err)
	}
	if len(slots[515]) != 1 || slots[515][0].SessionID != second.SessionID {
		t.Fatalf("line was not trimmed back to one connection: %+v", slots[515])
	}

	reborn, err := store.OpenOrRefresh(ctx, OpenOrRefreshInput{
		LineID:         515,
		StreamID:       "735",
		SessionID:      first.SessionID,
		ClientIP:       "5.146.89.166",
		UserAgent:      "VLC/3.0.20 LibVLC/3.0.20",
		LBID:           "12",
		MaxConnections: 1,
		TTL:            30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if reborn.Allowed || reborn.Reason != "overflow_trim" {
		t.Fatalf("trimmed session came back: %+v", reborn)
	}
}

func TestLBRefreshDoesNotCreateMissingSession(t *testing.T) {
	store := newLimitTestStore(t)
	ctx := context.Background()

	first := openMain(t, store, "735", 1)
	refreshLB(t, store, first.SessionID, "735", 1)

	missing, err := store.OpenOrRefresh(ctx, OpenOrRefreshInput{
		LineID:         515,
		StreamID:       "735",
		SessionID:      "515:missing:1",
		ClientIP:       "5.146.89.166",
		UserAgent:      "VLC/3.0.20 LibVLC/3.0.20",
		LBID:           "12",
		MaxConnections: 1,
		TTL:            30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if missing.Allowed || missing.Reason != "session_missing" {
		t.Fatalf("lb created a session for a missing id: %+v", missing)
	}
	slots, err := store.Slots(ctx, []int64{515})
	if err != nil {
		t.Fatal(err)
	}
	if len(slots[515]) != 1 || slots[515][0].SessionID != first.SessionID {
		t.Fatalf("missing lb refresh changed the live session: %+v", slots[515])
	}
}

func TestCloseSessionFreesSlotForImmediateChannelChange(t *testing.T) {
	store := newLimitTestStore(t)

	first := openMain(t, store, "735", 1)
	refreshLB(t, store, first.SessionID, "735", 1)
	if _, err := store.CloseSession(context.Background(), 515, first.SessionID); err != nil {
		t.Fatal(err)
	}

	next := openMain(t, store, "741", 1)
	if !next.Allowed || next.ActiveCount != 1 {
		t.Fatalf("channel change after the stream closed was rejected: %+v", next)
	}
}

func TestOpenOrRefreshReusesSlotAfterChannelChange(t *testing.T) {
	store := newLimitTestStore(t)

	first := openMain(t, store, "735", 1)
	refreshLB(t, store, first.SessionID, "735", 1)
	markSlotStale(t, store, first.SessionID)

	next := openMain(t, store, "741", 1)
	if !next.Allowed || !next.Reused || next.ActiveCount != 1 {
		t.Fatalf("channel change after the previous stream stopped was rejected: %+v", next)
	}
}

func newLimitTestStore(t *testing.T) *Store {
	t.Helper()
	redisServer := miniredis.RunT(t)
	store := NewStore(redisServer.Addr())
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func mainInput(streamID string, maxConn int) OpenOrRefreshInput {
	return OpenOrRefreshInput{
		LineID:         515,
		StreamID:       streamID,
		SessionID:      "line:515:ip:5.146.89.166:ua:vlc",
		ClientIP:       "5.146.89.166",
		UserAgent:      "VLC/3.0.20 LibVLC/3.0.20",
		MaxConnections: maxConn,
		TTL:            30 * time.Second,
	}
}

func openMain(t *testing.T, store *Store, streamID string, maxConn int) OpenOrRefreshResult {
	t.Helper()
	out, err := store.OpenOrRefresh(context.Background(), mainInput(streamID, maxConn))
	if err != nil {
		t.Fatal(err)
	}
	if !out.Allowed || out.SessionID == "" {
		t.Fatalf("main open rejected: %+v", out)
	}
	return out
}

func refreshLB(t *testing.T, store *Store, sessionID, streamID string, maxConn int) {
	t.Helper()
	out, err := store.OpenOrRefresh(context.Background(), OpenOrRefreshInput{
		LineID:         515,
		StreamID:       streamID,
		SessionID:      sessionID,
		ClientIP:       "5.146.89.166",
		UserAgent:      "VLC/3.0.20 LibVLC/3.0.20",
		LBID:           "12",
		MaxConnections: maxConn,
		TTL:            30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Allowed || out.SessionID != sessionID {
		t.Fatalf("lb refresh failed: %+v", out)
	}
}

func markSlotStale(t *testing.T, store *Store, sessionID string) {
	t.Helper()
	staleAt := time.Now().UTC().Add(-20 * time.Second).UnixMilli()
	if err := store.rdb.HSet(context.Background(), sessionKey(515, sessionID), "last_seen_unix_ms", staleAt).Err(); err != nil {
		t.Fatal(err)
	}
}
