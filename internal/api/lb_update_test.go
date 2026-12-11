package api

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"kalyx/internal/storage"
)

func TestIsTransientSSHError(t *testing.T) {
	if isTransientSSHError(nil) {
		t.Fatal("nil should not be transient")
	}
	if !isTransientSSHError(fmt.Errorf("Connection reset by 45.132.182.97 port 22")) {
		t.Fatal("connection reset should be transient")
	}
	if !isTransientSSHError(fmt.Errorf("kex_exchange_identification: read: Connection reset by peer")) {
		t.Fatal("kex reset should be transient")
	}
	if isTransientSSHError(fmt.Errorf("Permission denied (publickey,password)")) {
		t.Fatal("permission denied is not transient")
	}
	if !isTransientSSHError(fmt.Errorf("exit status 255")) {
		t.Fatal("ssh exit 255 should be retried")
	}
}

func TestLBHeartbeatStale(t *testing.T) {
	fresh := storage.LBNode{LastHeartbeatAt: time.Now().UTC().Format(time.RFC3339)}
	if lbHeartbeatStale(fresh, 90*time.Second) {
		t.Fatal("fresh heartbeat should not be stale")
	}
	old := storage.LBNode{LastHeartbeatAt: time.Now().UTC().Add(-10 * time.Minute).Format("2006-01-02T15:04:05Z")}
	if !lbHeartbeatStale(old, 90*time.Second) {
		t.Fatal("old heartbeat should be stale")
	}
	if !lbHeartbeatStale(storage.LBNode{}, 90*time.Second) {
		t.Fatal("missing heartbeat should be stale")
	}
}

func TestLBRecoverStackShellDoesNotRebuildOrStopFFmpeg(t *testing.T) {
	if !strings.Contains(lbRecoverStackShell, "docker start") {
		t.Fatal("recover must docker start existing containers")
	}
	if !strings.Contains(lbRecoverStackShell, "kalyx-lb-agent") {
		t.Fatal("recover must start the agent")
	}
	if strings.Contains(lbRecoverStackShell, "kalyx-lb-presence") {
		t.Fatal("recover must not require the presence sidecar image")
	}
	if strings.Contains(lbRecoverStackShell, "docker compose build") || strings.Contains(lbRecoverStackShell, "docker stop") {
		t.Fatal("recover must not rebuild or stop containers")
	}
	if !strings.Contains(lbRecoverStackShell, "--no-build") {
		t.Fatal("compose up must not rebuild images")
	}
	if !strings.Contains(lbRecoverStackShell, "--no-recreate") {
		t.Fatal("compose up must not recreate running containers")
	}
	lower := strings.ToLower(lbRecoverStackShell)
	if strings.Contains(lower, "pkill") || strings.Contains(lower, "killall") {
		t.Fatal("recover must not kill ffmpeg")
	}
}

func TestLBUpdateKeepsAgentOnlineDuringSync(t *testing.T) {
	body, err := os.ReadFile("lb_update.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	if strings.Contains(src, "STOP_FFMPEG_BEFORE_UPDATE") {
		t.Fatal("update must not kill ffmpeg before rebuild")
	}
	if strings.Contains(src, "docker stop kalyx-lb-agent") {
		t.Fatal("update must not stop agent before source sync")
	}
	if !strings.Contains(src, "Keeping LB agent online during source sync") {
		t.Fatal("update must keep agent online during source sync")
	}
	if !strings.Contains(src, "lb-update-background.sh") {
		t.Fatal("update must start reconcile in the background")
	}
	if strings.Contains(src, "bash scripts/reconcile.sh; ") {
		t.Fatal("SSH session must not wait on reconcile.sh")
	}
}

func TestLBUpdateStartAcceptedAndStatusParse(t *testing.T) {
	if !lbUpdateStartAccepted("INFO_NO_GIT_REPO=1\nUPDATE_STARTED=1") {
		t.Fatal("started marker must be accepted")
	}
	if !lbUpdateStartAccepted("UPDATE_ALREADY_RUNNING=1") {
		t.Fatal("already-running marker must be accepted")
	}
	if lbUpdateStartAccepted("INFO_NO_GIT_REPO=1\n#0 building") {
		t.Fatal("a dropped docker build must not look like a finished start")
	}
	if parseLBUpdateStatus("STATUS=OK\n---\nUPDATE_OK") != "OK" {
		t.Fatal("expected OK status")
	}
	if parseLBUpdateStatus("STATUS=FAIL") != "FAIL" {
		t.Fatal("expected FAIL status")
	}
	if got := parseLBUpdateStatus("STATUS=RUNNING\n---\n#23 ERROR: failed to solve"); got != "RUNNING" {
		t.Fatalf("docker build log must not mark FAIL, got %q", got)
	}
}

func TestLBUpdateBackgroundScriptDetaches(t *testing.T) {
	body, err := os.ReadFile("../../scripts/lb-update-background.sh")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	if !strings.Contains(src, "setsid -f") || !strings.Contains(src, "UPDATE_STARTED=1") {
		t.Fatal("background script must setsid -f so SSH logout does not HUP reconcile")
	}
	if !strings.Contains(src, "disown") {
		t.Fatal("fallback path must disown the update job")
	}
	if !strings.Contains(src, "UPDATE_ALREADY_RUNNING=1") {
		t.Fatal("background script must refuse a second concurrent reconcile")
	}
	if strings.Contains(src, "pkill") || strings.Contains(src, "killall") {
		t.Fatal("background update must not kill ffmpeg")
	}
	if !strings.Contains(src, "COMPOSE_BAKE=false") {
		t.Fatal("background update must disable compose bake (no buildx on LBs)")
	}
	if !strings.Contains(src, "tail -f /dev/null") {
		t.Fatal("background update must keep stdin open so docker compose does not exit 255")
	}
	if strings.Contains(src, "script -q") {
		t.Fatal("script(1) PTY is tied to the SSH session and reintroduces rc=255")
	}
}

func TestLBComposeRunDisablesBake(t *testing.T) {
	body, err := os.ReadFile("../../scripts/reconcile-main.sh")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	if !strings.Contains(src, "COMPOSE_BAKE=false") {
		t.Fatal("compose_run must disable bake so LB updates do not exit 255")
	}
}

func TestLBStackWatchdogCronIsEveryMinute(t *testing.T) {
	body, err := os.ReadFile("../../scripts/install-lb-stack-watchdog.sh")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	if !strings.Contains(src, "* * * * * root") {
		t.Fatal("watchdog cron must run every minute")
	}
	if strings.Contains(src, "*/10 * * * *") {
		t.Fatal("watchdog must not stay on a 10-minute schedule")
	}
}

func TestHostComposeSkippedWhileLBIsProvisioning(t *testing.T) {
	offline := storage.LBNode{
		ID:              11,
		Status:          "OFFLINE",
		LastHeartbeatAt: time.Now().UTC().Format(time.RFC3339),
	}
	if lbNodeAcceptsHostCompose(offline) {
		t.Fatal("provisioning/offline nodes must not get docker compose from MAIN")
	}
	online := storage.LBNode{
		ID:              11,
		Status:          "ONLINE",
		LastHeartbeatAt: time.Now().UTC().Format(time.RFC3339),
	}
	if !lbNodeAcceptsHostCompose(online) {
		t.Fatal("online nodes with a fresh heartbeat should accept compose")
	}
}
