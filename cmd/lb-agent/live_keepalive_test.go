package main

import (
	"testing"
	"time"
)

func TestDecideLiveKeepaliveKeepsWatchingSessions(t *testing.T) {
	if d := decideLiveKeepalive(true, false, false, false, 4); !d.Refresh || d.CloseSession || d.MissCount != 0 {
		t.Fatalf("long-lived playback should stay open: %+v", d)
	}
	if d := decideLiveKeepalive(false, true, false, false, 4); !d.Refresh || d.CloseSession || d.MissCount != 0 {
		t.Fatalf("recent live request should stay open: %+v", d)
	}
	if d := decideLiveKeepalive(false, false, true, true, 2); !d.Refresh || d.CloseSession || d.MissCount != 0 {
		t.Fatalf("presence dump hit should stay open: %+v", d)
	}
}

func TestDecideLiveKeepaliveClosesOnlyAfterPlayerLeaves(t *testing.T) {
	d1 := decideLiveKeepalive(false, false, false, false, 0)
	if d1.Refresh || d1.CloseSession || d1.MissCount != 1 {
		t.Fatalf("first idle miss: %+v", d1)
	}
	d2 := decideLiveKeepalive(false, false, true, false, 1)
	if d2.Refresh || d2.CloseSession || d2.MissCount != 2 {
		t.Fatalf("second idle miss: %+v", d2)
	}
	d3 := decideLiveKeepalive(false, false, false, false, 2)
	if d3.Refresh || !d3.CloseSession || d3.MissCount != 0 {
		t.Fatalf("idle session should close after the player left: %+v", d3)
	}
}

func TestLiveRequestRecent(t *testing.T) {
	now := time.Date(2026, 12, 19, 16, 0, 0, 0, time.UTC)
	if liveRequestRecent(time.Time{}, now, liveRequestGrace) {
		t.Fatal("zero request time should not count as recent")
	}
	if !liveRequestRecent(now.Add(-5*time.Second), now, liveRequestGrace) {
		t.Fatal("request inside grace should be recent")
	}
	if liveRequestRecent(now.Add(-20*time.Second), now, liveRequestGrace) {
		t.Fatal("stale request should not be recent")
	}
}
