package main

import (
	"testing"
	"time"
)

func TestClassifySourceProbeFailure(t *testing.T) {
	cases := []struct {
		name     string
		stderr   string
		timedOut bool
		status   string
		reason   string
	}{
		{name: "forbidden", stderr: "Server returned 403 Forbidden", status: "dead", reason: "403"},
		{name: "missing", stderr: "HTTP error 404 Not Found", status: "dead", reason: "404"},
		{name: "refused", stderr: "dial tcp: connection refused", status: "dead", reason: "refused"},
		{name: "dns", stderr: "Failed to resolve hostname example.test", status: "dead", reason: "DNS"},
		{name: "reset", stderr: "connection reset by peer", status: "dead", reason: "reset"},
		{name: "slow", stderr: "error reading: i/o timeout", timedOut: true, status: "timeout", reason: "timeout"},
		{name: "server", stderr: "Server returned 502 Bad Gateway", status: "timeout", reason: "5xx"},
		{name: "unknown", stderr: "invalid data found when processing input", status: "timeout", reason: "timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, reason := classifySourceProbeFailure(tc.stderr, nil, tc.timedOut)
			if status != tc.status || reason != tc.reason {
				t.Fatalf("got %s/%s want %s/%s", status, reason, tc.status, tc.reason)
			}
		})
	}
}

func TestSourceProbeDeadSkipsStaleAndTimeout(t *testing.T) {
	now := time.Now()
	m := &streamManager{
		watchdogCfg: desiredWatchdogConfig{
			SourceProbeEnabled:    true,
			SourceProbeEveryMin:   10,
			SourceProbeTimeoutSec: 15,
		},
		sourceProbes: map[int64]sourceProbeResult{
			1: {Status: "dead", CheckedAt: now.Add(-2 * time.Minute)},
			2: {Status: "timeout", CheckedAt: now},
			3: {Status: "ok", CheckedAt: now},
			4: {Status: "dead", CheckedAt: now.Add(-2 * time.Hour)},
		},
	}
	if !m.sourceProbeDeadLocked(1, now) {
		t.Fatal("fresh dead source should be skipped")
	}
	if m.sourceProbeDeadLocked(2, now) || m.sourceProbeDeadLocked(3, now) || m.sourceProbeDeadLocked(4, now) || m.sourceProbeDeadLocked(0, now) {
		t.Fatal("timeout, ok, stale and unknown sources stay usable")
	}
	m.watchdogCfg.SourceProbeEnabled = false
	m.watchdogCfg.SourceProbeEveryMin = 10
	m.watchdogCfg.SourceProbeTimeoutSec = 15
	if m.sourceProbeDeadLocked(1, now) {
		t.Fatal("disabled probe must not skip sources")
	}
}

func TestRetargetSkipsDeadSource(t *testing.T) {
	now := time.Now()
	m := &streamManager{
		watchdogCfg: desiredWatchdogConfig{
			SourceProbeEnabled:    true,
			SourceProbeEveryMin:   10,
			SourceProbeTimeoutSec: 15,
		},
		sourceProbes: map[int64]sourceProbeResult{
			11: {Status: "dead", CheckedAt: now},
			12: {Status: "timeout", CheckedAt: now},
		},
	}
	req := startRequest{
		honorSourceProbe: true,
		source:           "http://dead/live",
		sourceIndex:      0,
		currentSourceID:  11,
		sourceOptions: []desiredStreamSource{
			{ID: 11, SourceURL: "http://dead/live", Priority: 1},
			{ID: 12, SourceURL: "http://slow/live", Priority: 2},
		},
	}
	if !m.retargetHonoredProbeLocked(&req, now) {
		t.Fatal("expected a usable backup")
	}
	if req.currentSourceID != 12 || req.source != "http://slow/live" {
		t.Fatalf("retarget landed on %+v", req)
	}

	req = startRequest{
		honorSourceProbe: true,
		source:           "http://dead/live",
		sourceIndex:      0,
		currentSourceID:  11,
		sourceOptions: []desiredStreamSource{
			{ID: 11, SourceURL: "http://dead/live", Priority: 1},
		},
	}
	if m.retargetHonoredProbeLocked(&req, now) {
		t.Fatal("a single dead source must not be opened")
	}
}

func TestNormalizeSourceProbeDefaults(t *testing.T) {
	legacy := normalizeWatchdogConfig(desiredWatchdogConfig{})
	if !legacy.SourceProbeEnabled || legacy.SourceProbeEveryMin != 10 || legacy.SourceProbeTimeoutSec != 45 {
		t.Fatalf("legacy config = %+v", legacy)
	}
	off := normalizeWatchdogConfig(desiredWatchdogConfig{
		SourceProbeEnabled:    false,
		SourceProbeEveryMin:   10,
		SourceProbeTimeoutSec: 20,
	})
	if off.SourceProbeEnabled || off.SourceProbeEveryMin != 10 || off.SourceProbeTimeoutSec != 20 {
		t.Fatalf("disabled config = %+v", off)
	}
}

func TestLiveSourceProbeStream(t *testing.T) {
	if !isLiveSourceProbeStream("live", "live") {
		t.Fatal("live should be probed")
	}
	if isLiveSourceProbeStream("vod", "vod") || isLiveSourceProbeStream("series", "") || isLiveSourceProbeStream("radio", "radio") {
		t.Fatal("vod, series and radio stay out of the source probe")
	}
}
