package main

import (
	"strings"
	"sync"
)

// playbackConnRegistry tracks long-lived /live HTTP handlers so an overflow
// session can be closed immediately instead of only being dropped from Redis.
type playbackConnRegistry struct {
	mu    sync.Mutex
	next  uint64
	items map[uint64]*playbackConn
}

type playbackConn struct {
	id           uint64
	jwtSessionID string
	liveKey      string
	lineID       int64
	clientIP     string
	stop         func()
}

func newPlaybackConnRegistry() *playbackConnRegistry {
	return &playbackConnRegistry{items: map[uint64]*playbackConn{}}
}

func (r *playbackConnRegistry) Register(jwtSessionID, liveKey string, lineID int64, clientIP string, stop func()) uint64 {
	if r == nil {
		return 0
	}
	jwtSessionID = strings.TrimSpace(jwtSessionID)
	liveKey = strings.TrimSpace(liveKey)
	if jwtSessionID == "" && liveKey == "" {
		return 0
	}
	var once sync.Once
	wrapped := func() {
		once.Do(func() {
			if stop != nil {
				stop()
			}
		})
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	id := r.next
	r.items[id] = &playbackConn{
		id:           id,
		jwtSessionID: jwtSessionID,
		liveKey:      liveKey,
		lineID:       lineID,
		clientIP:     strings.TrimSpace(clientIP),
		stop:         wrapped,
	}
	return id
}

func (r *playbackConnRegistry) Unregister(id uint64) {
	if r == nil || id == 0 {
		return
	}
	r.mu.Lock()
	delete(r.items, id)
	r.mu.Unlock()
}

// Kill closes handlers whose JWT session id or live presence key matches.
// Killing by JWT id leaves other connections that share the same live key
// (same device, newer token) running. Killing by live key drops that device.
func (r *playbackConnRegistry) Kill(keys ...string) int {
	if r == nil {
		return 0
	}
	want := map[string]struct{}{}
	for _, raw := range keys {
		key := strings.TrimSpace(raw)
		if key == "" {
			continue
		}
		want[key] = struct{}{}
	}
	if len(want) == 0 {
		return 0
	}
	var toStop []func()
	r.mu.Lock()
	for id, item := range r.items {
		if item == nil {
			delete(r.items, id)
			continue
		}
		_, jwtHit := want[item.jwtSessionID]
		_, liveHit := want[item.liveKey]
		if !jwtHit && !liveHit {
			continue
		}
		toStop = append(toStop, item.stop)
		delete(r.items, id)
	}
	r.mu.Unlock()
	for _, stop := range toStop {
		if stop != nil {
			stop()
		}
	}
	return len(toStop)
}
