package api

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func provisionSSHKeepaliveFlags(port string) []string {
	if strings.TrimSpace(port) == "" {
		port = "22"
	}
	return []string{
		"-o", "StrictHostKeyChecking=no",
		"-o", "ConnectTimeout=20",
		"-o", "ServerAliveInterval=10",
		"-o", "ServerAliveCountMax=6",
		"-p", port,
	}
}

func startDetachedLBReconcileCommand() string {
	return "bash -lc " + shellSingleQuote(strings.TrimSpace(`
set -eu
cd /root/kalyx
chmod +x scripts/*.sh
rm -f /tmp/kalyx-lb-reconcile.rc /tmp/kalyx-lb-reconcile.pid
: > /tmp/kalyx-lb-reconcile.log
setsid bash -c 'cd /root/kalyx && bash scripts/reconcile.sh >/tmp/kalyx-lb-reconcile.log 2>&1; echo $? >/tmp/kalyx-lb-reconcile.rc' </dev/null >/dev/null 2>&1 &
echo $! >/tmp/kalyx-lb-reconcile.pid
echo RECONCILE_STARTED
`))
}

func pollDetachedLBReconcileCommand() string {
	return "bash -lc " + shellSingleQuote(strings.TrimSpace(`
if [ -f /tmp/kalyx-lb-reconcile.rc ]; then
  echo STATUS=done
  echo RC=$(cat /tmp/kalyx-lb-reconcile.rc)
else
  echo STATUS=running
  echo RC=-1
fi
echo ----
tail -n 20 /tmp/kalyx-lb-reconcile.log 2>/dev/null || true
`))
}

func parseDetachedReconcilePoll(raw string) (status string, rc int, tail string) {
	status = "running"
	rc = -1
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	parts := strings.SplitN(text, "\n----\n", 2)
	head := text
	if len(parts) == 2 {
		head = parts[0]
		tail = strings.TrimSpace(parts[1])
	}
	for _, line := range strings.Split(head, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "STATUS=") {
			status = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "STATUS=")))
		}
		if strings.HasPrefix(line, "RC=") {
			n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "RC=")))
			if err == nil {
				rc = n
			}
		}
	}
	if status == "" {
		status = "running"
	}
	return status, rc, tail
}

func keepProvisionReconcileLogLine(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	low := strings.ToLower(line)
	skip := []string{
		"downloading [",
		"extracting",
		"pulling fs layer",
		"download complete",
		"pull complete",
		"waiting",
		"sha256:",
	}
	for _, s := range skip {
		if strings.Contains(low, s) {
			return false
		}
	}
	return true
}

func (s *Server) runDetachedLBReconcile(jobID string, sshOut func(label, cmd string) (string, error)) error {
	s.appendProvisionLog(jobID, "$ start lb reconcile")
	if out, err := sshOut("start lb reconcile", startDetachedLBReconcileCommand()); err != nil {
		return err
	} else if strings.TrimSpace(out) != "" {
		s.appendProvisionLog(jobID, strings.TrimSpace(out))
	}
	s.appendProvisionLog(jobID, "LB reconcile started in background; SSH drop will not stop the build")
	deadline := time.Now().Add(25 * time.Minute)
	lastTail := ""
	misses := 0
	for time.Now().Before(deadline) {
		time.Sleep(8 * time.Second)
		out, err := sshOut("poll lb reconcile", pollDetachedLBReconcileCommand())
		if err != nil {
			misses++
			if misses == 1 || misses%6 == 0 {
				s.appendProvisionLog(jobID, "SSH poll missed (build still runs on the LB)")
			}
			if misses >= 40 {
				return fmt.Errorf("lost SSH while waiting for lb reconcile")
			}
			continue
		}
		misses = 0
		status, rc, tail := parseDetachedReconcilePoll(out)
		if tail != "" && tail != lastTail {
			for _, line := range strings.Split(tail, "\n") {
				if keepProvisionReconcileLogLine(line) {
					s.appendProvisionLog(jobID, line)
				}
			}
			lastTail = tail
		}
		if status == "done" {
			if rc == 0 {
				return nil
			}
			return fmt.Errorf("lb reconcile failed rc=%d", rc)
		}
	}
	return fmt.Errorf("lb reconcile timed out")
}
