package api

import "strings"

import "testing"

func TestDetachedReconcileSurvivesSSHDrop(t *testing.T) {
	start := startDetachedLBReconcileCommand()
	for _, part := range []string{"setsid", "scripts/reconcile.sh", "RECONCILE_STARTED", "/tmp/kalyx-lb-reconcile.rc"} {
		if !strings.Contains(start, part) {
			t.Fatalf("start command missing %q: %s", part, start)
		}
	}
	status, rc, tail := parseDetachedReconcilePoll("STATUS=done\nRC=0\n----\nLB reconcile complete\n")
	if status != "done" || rc != 0 || !strings.Contains(tail, "LB reconcile complete") {
		t.Fatalf("parsed status=%s rc=%d tail=%q", status, rc, tail)
	}
	if keepProvisionReconcileLogLine("4f4fb700ef54 Downloading [====>] 1.049MB") {
		t.Fatal("progress spam should be hidden")
	}
	if !keepProvisionReconcileLogLine("LB reconcile complete") {
		t.Fatal("completion line should be kept")
	}
}
