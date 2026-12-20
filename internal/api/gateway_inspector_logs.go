package api

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

var gatewayInspectorCollectMu sync.Mutex

func gatewayInspectorAccessLogScript(containers []string, tailN int) string {
	if tailN < 1 {
		tailN = 100
	}
	names := make([]string, 0, len(containers))
	for _, name := range containers {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		names = append(names, name)
	}
	return fmt.Sprintf(`set +e
n=%d
run_with_timeout() {
  secs="$1"; shift
  if command -v timeout >/dev/null 2>&1; then
    timeout -k 2 "$secs" "$@" || true
  else
    "$@" || true
  fi
}
cleanup_stuck_inspector_logs() {
  ps -eo pid=,args= 2>/dev/null | awk '/[d]ocker logs --tail [0-9]+ (kalyx-lb-nginx|kalyx-nginx|nginx)[[:space:]]*$/ {print $1}' | while read -r pid; do
    [ -n "$pid" ] || continue
    kill -TERM "$pid" >/dev/null 2>&1 || true
  done
  sleep 1
  ps -eo pid=,args= 2>/dev/null | awk '/[d]ocker logs --tail [0-9]+ (kalyx-lb-nginx|kalyx-nginx|nginx)[[:space:]]*$/ {print $1}' | while read -r pid; do
    [ -n "$pid" ] || continue
    kill -KILL "$pid" >/dev/null 2>&1 || true
  done
}
cleanup_stuck_inspector_logs
for c in %s; do
  if docker ps --format '{{.Names}}' 2>/dev/null | grep -Fx "$c" >/dev/null 2>&1; then
    run_with_timeout 12 docker exec "$c" sh -lc "tail -n $n /var/log/nginx/access.log 2>/dev/null || true" || true
  fi
done
`, tailN, strings.Join(names, " "))
}

func gatewayInspectorRemoteTimeout(sshTimeout time.Duration) time.Duration {
	if sshTimeout <= 0 {
		sshTimeout = 45 * time.Second
	}
	remote := sshTimeout - 10*time.Second
	if remote < 15*time.Second {
		remote = 15 * time.Second
	}
	return remote
}

func gatewayInspectorTimedRemoteCommand(script string, timeout time.Duration) string {
	secs := int(timeout.Seconds())
	if secs < 15 {
		secs = 15
	}
	quoted := shellSingleQuote(script)
	return fmt.Sprintf("if command -v timeout >/dev/null 2>&1; then timeout -k 2 %d bash -lc %s; else bash -lc %s; fi", secs, quoted, quoted)
}
