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
	if second.Allowed || second.Reason != "max_connections" {
		t.Fatalf("second connection on the same IP and UA was allowed: %+v", second)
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
