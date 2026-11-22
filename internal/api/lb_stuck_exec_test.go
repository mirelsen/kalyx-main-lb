package api

import (
	"strings"
	"testing"
)

func TestLineMetricsCommandDiesOnItsOwn(t *testing.T) {
	cmd := lbLineMetricsRemoteCommand("Authorization: Bearer test-token")
	for _, part := range []string{"timeout -k 1 2", "docker compose", "exec -T", "kalyx-lb-agent", "--timeout=2", "--tries=1"} {
		if !strings.Contains(cmd, part) {
			t.Fatalf("metrics command missing %q: %s", part, cmd)
		}
	}
	if strings.Contains(cmd, "ffmpeg") || strings.Contains(cmd, "pkill") {
		t.Fatalf("metrics command must not stop streams: %s", cmd)
	}
}

func TestStuckExecCleanupLeavesStreamsAlone(t *testing.T) {
	cmd := lbStuckExecCleanupCommand()
	for _, part := range []string{"timeout -k 1 8", "docker-compose", "exec", "kill -KILL"} {
		if !strings.Contains(cmd, part) {
			t.Fatalf("cleanup command missing %q: %s", part, cmd)
		}
	}
	for _, forbidden := range []string{"ffmpeg", "dockerd", "nginx"} {
		if strings.Contains(cmd, forbidden) {
			t.Fatalf("cleanup command targets %s: %s", forbidden, cmd)
		}
	}
	if got := parseLeadingInt("4\nignored"); got != 4 {
		t.Fatalf("parsed %d", got)
	}
	if got := parseLeadingInt("nope"); got != 0 {
		t.Fatalf("parsed %d", got)
	}
}
