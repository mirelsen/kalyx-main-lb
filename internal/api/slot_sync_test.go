package api

import (
	"testing"
	"time"
)

func TestSlotSyncKeepCountAllowsOneExtraDuringGrace(t *testing.T) {
	now := time.Date(2026, 11, 20, 21, 0, 0, 0, time.UTC)
	keep, over := slotSyncKeepCount(1, 2, time.Time{}, now, 15*time.Second)
	if !over {
		t.Fatal("expected over-limit")
	}
	if keep != 2 {
		t.Fatalf("keep=%d want 2 during grace", keep)
	}
	keep, over = slotSyncKeepCount(1, 2, now, now.Add(14*time.Second), 15*time.Second)
	if !over || keep != 2 {
		t.Fatalf("keep=%d over=%v want keep 2 still in grace", keep, over)
	}
	keep, over = slotSyncKeepCount(1, 2, now, now.Add(15*time.Second), 15*time.Second)
	if !over || keep != 1 {
		t.Fatalf("keep=%d over=%v want keep 1 after grace", keep, over)
	}
}

func TestSlotSyncKeepCountClearsWhenBackUnderLimit(t *testing.T) {
	now := time.Date(2026, 11, 20, 21, 0, 0, 0, time.UTC)
	keep, over := slotSyncKeepCount(1, 1, now, now.Add(time.Minute), 15*time.Second)
	if over {
		t.Fatal("expected under limit")
	}
	if keep != 1 {
		t.Fatalf("keep=%d want 1", keep)
	}
}

func TestSlotSyncKeepCountFivePlusOne(t *testing.T) {
	now := time.Date(2026, 11, 20, 21, 0, 0, 0, time.UTC)
	keep, over := slotSyncKeepCount(5, 6, time.Time{}, now, 15*time.Second)
	if !over || keep != 6 {
		t.Fatalf("keep=%d over=%v want 6 during grace", keep, over)
	}
	keep, over = slotSyncKeepCount(5, 6, now, now.Add(20*time.Second), 15*time.Second)
	if !over || keep != 5 {
		t.Fatalf("keep=%d over=%v want 5 after grace", keep, over)
	}
}
