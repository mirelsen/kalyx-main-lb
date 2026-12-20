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
	if !strings.Contains(src, "bash scripts/lb-update-run.sh start") {
		t.Fatal("update must start reconcile through the shared runner")
	}
	if !strings.Contains(src, "lb-update-run.sh status") {
		t.Fatal("update must poll reconcile with short SSH so a drop cannot cancel docker")
	}
	if strings.Contains(src, "lb-update-background.sh") {
		t.Fatal("update must not use the background wrapper that returned rc=255")
	}
}

func TestLBUpdateRunScriptIsSingleFlightAndSurvivesHangup(t *testing.T) {
	body, err := os.ReadFile("../../scripts/lb-update-run.sh")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	for _, need := range []string{"flock", "nohup", "setsid -f", "systemd-run", "unset COMPOSE_BAKE", "docker buildx missing; installing", "docker-buildx-plugin", "BUILDX_NO_DEFAULT_ATTESTATIONS=1", "tail -f /dev/null", "reconcile exited 255; retrying", "scripts/reconcile.sh", "UPDATE_STARTED", "UPDATE_ALREADY_RUNNING"} {
		if !strings.Contains(src, need) {
			t.Fatalf("lb-update-run.sh must contain %q", need)
		}
	}
	if strings.Contains(src, "COMPOSE_BAKE=false") || strings.Contains(src, "DOCKER_BUILDKIT=0") {
		t.Fatal("LB update must not force the legacy builder; it exits 255 when buildx is absent")
	}
	if strings.Contains(src, "reconcile.sh </dev/null") {
		t.Fatal("closed stdin makes bake cancel with rc=255 when the first image finishes")
	}
	if strings.Contains(src, "nohup setsid ") {
		t.Fatal("setsid on a background job is already a process-group leader and dies with SSH")
	}
}

func TestParseLBUpdateStatus(t *testing.T) {
	rc, running, logTail := parseLBUpdateStatus("RC=\nRUNNING=1\nLB_HEAD=abc\n---LOG---\n#18 go build")
	if rc != "" || !running || !strings.Contains(logTail, "go build") {
		t.Fatalf("running parse got rc=%q running=%v tail=%q", rc, running, logTail)
	}
	rc, running, _ = parseLBUpdateStatus("RC=0\nRUNNING=0\n---LOG---\nok")
	if rc != "0" || running {
		t.Fatalf("done parse got rc=%q running=%v", rc, running)
	}
	rc, running, logTail = parseLBUpdateStatus("RC=\nRUNNING=1\n---LOG---\nRC=255\n#22 go build")
	if rc != "" || !running || !strings.Contains(logTail, "go build") {
		t.Fatalf("log body must not override RC header: rc=%q running=%v tail=%q", rc, running, logTail)
	}
}

func TestLBReconcileBuildsWithDockerBuild(t *testing.T) {
	body, err := os.ReadFile("../../scripts/reconcile-main.sh")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	if !strings.Contains(src, "func build_lb_images") && !strings.Contains(src, "build_lb_images()") {
		t.Fatal("LB reconcile must build images with docker build")
	}
	if !strings.Contains(src, "docker build --progress plain") {
		t.Fatal("LB images must be built with docker build, not compose build")
	}
	if !strings.Contains(src, "docker build has no --progress; using the installed builder") {
		t.Fatal("LB image build must fall back when docker build has no --progress")
	}
	if !strings.Contains(src, `docker build -f "${ROOT_DIR}/${dockerfile}"`) {
		t.Fatal("legacy docker build fallback must omit --progress")
	}
	if !strings.Contains(src, "docker buildx missing; installing") || !strings.Contains(src, "docker-buildx-plugin") {
		t.Fatal("LB reconcile must install buildx before image build")
	}
	if strings.Contains(src, "docker-compose.lb.yml up -d --build") {
		t.Fatal("LB compose up must not build; compose build exits 255 on Docker 29")
	}
}

func TestLBProvisionInstallsDockerBuildx(t *testing.T) {
	body, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(body)
	if !strings.Contains(src, "install docker if missing") {
		t.Fatal("LB provision must install docker")
	}
	if !strings.Contains(src, "docker-buildx") || !strings.Contains(src, "docker-buildx-plugin") {
		t.Fatal("LB provision must install docker buildx; docker.io alone has no --progress")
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
