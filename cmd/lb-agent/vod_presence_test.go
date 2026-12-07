package main

import "testing"

func TestSessionKindFromMediaPrefix(t *testing.T) {
	if got := sessionKindFromMediaPrefix("movie"); got != sessionKindVOD {
		t.Fatalf("movie=%q", got)
	}
	if got := sessionKindFromMediaPrefix("series"); got != sessionKindVOD {
		t.Fatalf("series=%q", got)
	}
	if got := sessionKindFromMediaPrefix("live"); got != sessionKindLive {
		t.Fatalf("live=%q", got)
	}
}

func TestDecideVODKeepalive(t *testing.T) {
	if d := decideVODKeepalive(false, false, 4); d.Refresh || d.CloseSession || d.MissCount != 0 {
		t.Fatalf("sidecar down should not close or refresh: %+v", d)
	}
	if d := decideVODKeepalive(true, true, 2); !d.Refresh || d.CloseSession || d.MissCount != 0 {
		t.Fatalf("ip present should refresh: %+v", d)
	}
	d1 := decideVODKeepalive(true, false, 0)
	if d1.Refresh || d1.CloseSession || d1.MissCount != 1 {
		t.Fatalf("first miss: %+v", d1)
	}
	d2 := decideVODKeepalive(true, false, 1)
	if d2.CloseSession || d2.MissCount != 2 {
		t.Fatalf("second miss: %+v", d2)
	}
	d3 := decideVODKeepalive(true, false, 2)
	if !d3.CloseSession || d3.Refresh {
		t.Fatalf("third miss should close: %+v", d3)
	}
}

func TestLiveSessionTrackerPreservesVODKind(t *testing.T) {
	tr := newLiveSessionTracker(0, "test-lb")
	tr.TouchAdmission("vod:1:ip:a", 1, "99", "1.1.1.1", "ua", "jwt-v", 1, sessionKindVOD)
	tr.Touch("vod:1:ip:a", 1, "99", "1.1.1.1", "ua")
	item, ok := tr.Lookup("vod:1:ip:a")
	if !ok {
		t.Fatal("missing session")
	}
	if item.Kind != sessionKindVOD {
		t.Fatalf("kind=%q want vod", item.Kind)
	}
	if item.JWTSessionID != "jwt-v" {
		t.Fatalf("jwt=%q", item.JWTSessionID)
	}
}
