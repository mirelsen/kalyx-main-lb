package api

import (
	"strings"
	"testing"
)

func TestMainDeliveryLogCommandUsesKalyxProject(t *testing.T) {
	cmd := mainDeliveryLogCommand("lb_ffmpeg", "kalyx-lb-agent", "kalyx-lb-agent", 80)
	if !strings.Contains(cmd, "docker compose -f docker-compose.yml -p kalyx logs --tail") {
		t.Fatalf("expected compose project kalyx, got %s", cmd)
	}
	if !strings.Contains(cmd, "docker logs --tail") || !strings.Contains(cmd, "kalyx-lb-agent") {
		t.Fatalf("expected docker logs fallback, got %s", cmd)
	}
	if strings.Contains(cmd, "/var/log/nginx/error.log") {
		t.Fatalf("ffmpeg command should not include nginx files")
	}

	nginxCmd := mainDeliveryLogCommand("lb_nginx", "nginx", "kalyx-nginx", 40)
	if !strings.Contains(nginxCmd, "kalyx-nginx") || !strings.Contains(nginxCmd, "/var/log/nginx/error.log") {
		t.Fatalf("expected nginx log files, got %s", nginxCmd)
	}
}
