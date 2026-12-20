package api

import (
	"strings"
	"testing"
	"time"
)

func TestGatewayInspectorAccessLogScriptAvoidsDockerLogs(t *testing.T) {
	script := gatewayInspectorAccessLogScript([]string{"kalyx-lb-nginx", "nginx"}, 4000)
	for _, part := range []string{
		"n=4000",
		"timeout -k 2",
		"docker exec",
		"/var/log/nginx/access.log",
		"kalyx-lb-nginx nginx",
		"cleanup_stuck_inspector_logs",
	} {
		if !strings.Contains(script, part) {
			t.Fatalf("inspector script missing %q:\n%s", part, script)
		}
	}
	if strings.Contains(script, "docker logs --tail \"$n\"") {
		t.Fatalf("inspector script must not call docker logs for collection:\n%s", script)
	}
}

func TestGatewayInspectorTimedRemoteCommandHasTimeout(t *testing.T) {
	cmd := gatewayInspectorTimedRemoteCommand("echo ok", 35*time.Second)
	for _, part := range []string{"timeout -k 2 35", "bash -lc", "echo ok"} {
		if !strings.Contains(cmd, part) {
			t.Fatalf("timed command missing %q: %s", part, cmd)
		}
	}
	if got := gatewayInspectorRemoteTimeout(45 * time.Second); got != 35*time.Second {
		t.Fatalf("remote timeout = %s", got)
	}
}
