package main

import "testing"
import "time"

func TestPendingRuntimeStatusStaysRestartingDuringShortGap(t *testing.T) {
	now := time.Now()
	req := startRequest{
		lastOutputAt: now.Add(-20 * time.Second),
		readyAt:      now.Add(30 * time.Second),
	}
	if got := pendingRuntimeStatus(req, now); got != "restarting" {
		t.Fatalf("got %s", got)
	}
}

func TestPendingRuntimeStatusOfflineAfterMinuteWithoutVideo(t *testing.T) {
	now := time.Now()
	req := startRequest{lastOutputAt: now.Add(-61 * time.Second)}
	if got := pendingRuntimeStatus(req, now); got != "offline" {
		t.Fatalf("got %s", got)
	}
}

func TestPendingRuntimeStatusWaitsThreeMinutesWithoutFirstPicture(t *testing.T) {
	now := time.Now()
	recent := startRequest{downSince: now.Add(-30 * time.Second)}
	if got := pendingRuntimeStatus(recent, now); got != "restarting" {
		t.Fatalf("recent got %s", got)
	}
	old := startRequest{downSince: now.Add(-181 * time.Second)}
	if got := pendingRuntimeStatus(old, now); got != "offline" {
		t.Fatalf("old got %s", got)
	}
}

func TestPendingRuntimeStatusKeepsSwitchingWhileVideoIsRecent(t *testing.T) {
	now := time.Now()
	req := startRequest{
		lastOutputAt:      now.Add(-10 * time.Second),
		sourceSwitchCount: 1,
		lastSwitchAt:      now.Add(-5 * time.Second),
	}
	if got := pendingRuntimeStatus(req, now); got != "switching_source" {
		t.Fatalf("got %s", got)
	}
}
