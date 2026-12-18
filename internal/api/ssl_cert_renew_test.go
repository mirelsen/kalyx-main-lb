package api

import (
	"strings"
	"testing"
)

func TestCertRenewKeepsTheStreamPort(t *testing.T) {
	mainCmd := buildMainSSLCertRenewCommand(20)
	lbCmd := buildLBSSLCertRenewRemoteBody(20)
	for _, cmd := range []string{mainCmd, lbCmd} {
		if strings.Contains(cmd, "STREAM_HTTP_BIND") || strings.Contains(cmd, "recreate_nginx") || strings.Contains(cmd, "ACME_FW_OPEN") {
			t.Fatalf("renew command moves the stream port or the firewall: %s", cmd)
		}
		if !strings.Contains(cmd, "certbot/certbot:latest renew") {
			t.Fatal("renew command lost certbot")
		}
	}
}
