package main

import (
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const (
	sessionKindLive         = "live"
	sessionKindVOD          = "vod"
	presenceDumpInterval    = 2 * time.Second
	vodSocketMissCloseAfter = 3
)

func sessionKindFromMediaPrefix(prefix string) string {
	switch strings.ToLower(strings.TrimSpace(prefix)) {
	case "movie", "series":
		return sessionKindVOD
	default:
		return sessionKindLive
	}
}

func isVODSessionKind(kind string) bool {
	return strings.EqualFold(strings.TrimSpace(kind), sessionKindVOD)
}

func normalizeSessionKind(kind string) string {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == sessionKindVOD {
		return sessionKindVOD
	}
	return sessionKindLive
}

func runPresenceDumpFromArgs(args []string) bool {
	if len(args) == 0 || strings.TrimSpace(args[0]) != "-presence-dump" {
		return false
	}
	path := defaultPresenceDumpPath
	if len(args) > 1 && strings.TrimSpace(args[1]) != "" {
		path = strings.TrimSpace(args[1])
	}
	log.Printf("kalyx-lb-presence started path=%s", path)
	runPresenceDumpLoop(path)
	return true
}

func runPresenceDumpLoop(path string) {
	listenPorts := map[int]struct{}{80: {}, 443: {}}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	writeOnce := func() {
		ips, err := readEstablishedClientIPv4Set(listenPorts)
		if err != nil {
			ips = map[string]bool{}
		}
		if err := writePresenceDumpFile(path, ips, time.Now().UTC()); err != nil {
			log.Printf("kalyx-lb-presence write failed path=%s err=%v", path, err)
		}
	}
	writeOnce()
	ticker := time.NewTicker(presenceDumpInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			writeOnce()
		case <-stop:
			return
		}
	}
}

type vodKeepaliveDecision struct {
	MissCount    int
	Refresh      bool
	CloseSession bool
}

func decideVODKeepalive(dumpOK, ipPresent bool, missCount int) vodKeepaliveDecision {
	if missCount < 0 {
		missCount = 0
	}
	if !dumpOK {
		return vodKeepaliveDecision{MissCount: 0, Refresh: false, CloseSession: false}
	}
	if ipPresent {
		return vodKeepaliveDecision{MissCount: 0, Refresh: true, CloseSession: false}
	}
	missCount++
	if missCount < vodSocketMissCloseAfter {
		return vodKeepaliveDecision{MissCount: missCount, Refresh: false, CloseSession: false}
	}
	return vodKeepaliveDecision{MissCount: 0, Refresh: false, CloseSession: true}
}
