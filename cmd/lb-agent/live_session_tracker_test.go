package main

import (
	"testing"
	"time"
)

func TestLiveSessionTrackerPreservesMaxConnAndJWT(t *testing.T) {
	tr := newLiveSessionTracker(time.Minute, "test-lb")
	tr.TouchAdmission("live:1:ip:a", 1, "10", "1.1.1.1", "ua-a", "jwt-a", 2, sessionKindLive)
	tr.Touch("live:1:ip:a", 1, "11", "1.1.1.1", "ua-a")
	item, ok := tr.Lookup("live:1:ip:a")
	if !ok {
		t.Fatal("missing session")
	}
	if item.JWTSessionID != "jwt-a" {
		t.Fatalf("jwt=%q", item.JWTSessionID)
	}
	if item.MaxConn != 2 {
		t.Fatalf("max=%d want 2", item.MaxConn)
	}
	if item.StreamID != "11" {
		t.Fatalf("stream=%q", item.StreamID)
	}
}

func TestLiveSessionTrackerLookupByJWT(t *testing.T) {
	tr := newLiveSessionTracker(time.Minute, "test-lb")
	tr.TouchAdmission("live:1:ip:b", 1, "10", "2.2.2.2", "ua-b", "jwt-b", 1, sessionKindLive)
	item, ok := tr.LookupByJWT("jwt-b")
	if !ok || item.SessionID != "live:1:ip:b" {
		t.Fatalf("lookup by jwt failed: ok=%v item=%+v", ok, item)
	}
}
