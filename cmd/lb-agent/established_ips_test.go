package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseProcNetTCPEndpointIPv4(t *testing.T) {
	ip, port, err := parseProcNetTCPEndpoint("0100007F:0050")
	if err != nil {
		t.Fatal(err)
	}
	if ip != "127.0.0.1" || port != 80 {
		t.Fatalf("got %s:%d", ip, port)
	}
}

func TestParseProcNetIPMappedIPv6(t *testing.T) {
	ip, err := parseProcNetIP("0000000000000000FFFF00000200000A")
	if err != nil {
		t.Fatal(err)
	}
	if ip != "10.0.0.2" {
		t.Fatalf("got %q want 10.0.0.2", ip)
	}
}

func TestNormalizePresenceIP(t *testing.T) {
	if got := normalizePresenceIP("::ffff:192.0.2.10"); got != "192.0.2.10" {
		t.Fatalf("mapped=%q", got)
	}
	if got := normalizePresenceIP("192.0.2.10:443"); got != "192.0.2.10" {
		t.Fatalf("hostport=%q", got)
	}
}

func TestPresenceDumpRoundTripAndStale(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "established-ips")
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	if err := writePresenceDumpFile(path, map[string]bool{"10.1.2.3": true, "": false}, now); err != nil {
		t.Fatal(err)
	}
	ips, ok := readPresenceDumpFile(path, now.Add(2*time.Second), presenceDumpMaxAge)
	if !ok || !ips["10.1.2.3"] {
		t.Fatalf("fresh dump missing ip ok=%v ips=%v", ok, ips)
	}
	if _, staleOK := readPresenceDumpFile(path, now.Add(20*time.Second), presenceDumpMaxAge); staleOK {
		t.Fatal("stale dump should be ignored")
	}
	if err := os.WriteFile(path, []byte("10.1.2.3\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, ok := readPresenceDumpFile(path, now, presenceDumpMaxAge); ok {
		t.Fatal("headerless dump should be ignored")
	}
}
