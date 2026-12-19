package main

import "time"

const (
	liveRequestGrace         = 15 * time.Second
	liveSocketMissCloseAfter = 3
)

type liveKeepaliveDecision struct {
	MissCount    int
	Refresh      bool
	CloseSession bool
}

// decideLiveKeepalive keeps a live slot while the player is actually watching.
// Container sockets are ignored: the agent cannot see nginx client connections.
// A fresh presence dump may confirm the client IP, but playback activity is
// enough on its own so a missing dump cannot drop a live channel.
func decideLiveKeepalive(longLived, recentRequest, dumpOK, ipPresent bool, missCount int) liveKeepaliveDecision {
	if missCount < 0 {
		missCount = 0
	}
	if longLived || recentRequest || (dumpOK && ipPresent) {
		return liveKeepaliveDecision{MissCount: 0, Refresh: true, CloseSession: false}
	}
	missCount++
	if missCount < liveSocketMissCloseAfter {
		return liveKeepaliveDecision{MissCount: missCount, Refresh: false, CloseSession: false}
	}
	return liveKeepaliveDecision{MissCount: 0, Refresh: false, CloseSession: true}
}

func liveRequestRecent(lastRequest, now time.Time, grace time.Duration) bool {
	if lastRequest.IsZero() {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if grace <= 0 {
		grace = liveRequestGrace
	}
	age := now.UTC().Sub(lastRequest.UTC())
	return age >= 0 && age <= grace
}
