package main

import "testing"

func TestPlaybackConnRegistryKillByJWTLeavesSameLiveKey(t *testing.T) {
	reg := newPlaybackConnRegistry()
	oldStopped := false
	newStopped := false
	oldID := reg.Register("jwt-old", "live:1:ip:a", 1, "1.1.1.1", func() { oldStopped = true })
	newID := reg.Register("jwt-new", "live:1:ip:a", 1, "1.1.1.1", func() { newStopped = true })
	if oldID == 0 || newID == 0 {
		t.Fatal("register failed")
	}
	if n := reg.Kill("jwt-old"); n != 1 {
		t.Fatalf("kill old jwt: got %d want 1", n)
	}
	if !oldStopped {
		t.Fatal("old token connection was not closed")
	}
	if newStopped {
		t.Fatal("new token on the same device was closed")
	}
	reg.Unregister(newID)
}

func TestPlaybackConnRegistryKillByLiveKeyDropsDevice(t *testing.T) {
	reg := newPlaybackConnRegistry()
	aStopped := false
	bStopped := false
	reg.Register("jwt-a", "live:1:ip:a", 1, "1.1.1.1", func() { aStopped = true })
	reg.Register("jwt-b", "live:1:ip:b", 1, "2.2.2.2", func() { bStopped = true })
	if n := reg.Kill("live:1:ip:a"); n != 1 {
		t.Fatalf("kill live a: got %d want 1", n)
	}
	if !aStopped {
		t.Fatal("overflow device was not closed")
	}
	if bStopped {
		t.Fatal("allowed second connection was closed")
	}
}

func TestPlaybackConnRegistryKillRespectsMultipleConnections(t *testing.T) {
	reg := newPlaybackConnRegistry()
	stopped := [3]bool{}
	reg.Register("jwt-1", "live:1:ip:1", 1, "1.1.1.1", func() { stopped[0] = true })
	reg.Register("jwt-2", "live:1:ip:2", 1, "2.2.2.2", func() { stopped[1] = true })
	reg.Register("jwt-3", "live:1:ip:3", 1, "3.3.3.3", func() { stopped[2] = true })
	// max_connections=2: only the overflow live key is killed.
	if n := reg.Kill("live:1:ip:1"); n != 1 {
		t.Fatalf("kill overflow: got %d want 1", n)
	}
	if !stopped[0] || stopped[1] || stopped[2] {
		t.Fatalf("stopped=%v want only first overflow closed", stopped)
	}
}
