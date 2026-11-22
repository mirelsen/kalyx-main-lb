package api

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"
)

const lbStuckExecMaxAgeSec = 15

func lbLineMetricsRemoteCommand(authHeader string) string {
	wget := "wget --timeout=2 --tries=1 --header=" + shellSingleQuote(authHeader) + " -q -O- http://127.0.0.1:8080/internal/line-sessions 2>/dev/null || true"
	body := "cd /root/kalyx && timeout -k 1 2 docker compose -f docker-compose.lb.yml exec -T kalyx-lb-agent sh -lc " + shellSingleQuote(wget)
	return "bash -lc " + shellSingleQuote(body)
}

func lbStuckExecCleanupCommand() string {
	script := `
killed=0
for p in $(ps -eo pid=,etimes=,comm= | awk '$3=="docker-compose" && $2+0>` + strconv.Itoa(lbStuckExecMaxAgeSec) + ` {print $1}'); do
  cmd=$(tr "\0" " " < /proc/$p/cmdline 2>/dev/null || true)
  case "$cmd" in
    *exec*) ;;
    *) continue ;;
  esac
  ppid=$(ps -o ppid= -p "$p" 2>/dev/null | tr -d " ")
  kill -KILL "$p" 2>/dev/null || true
  if [ -n "$ppid" ]; then
    pcomm=$(ps -o comm= -p "$ppid" 2>/dev/null || true)
    if [ "$pcomm" = "docker" ]; then
      kill -KILL "$ppid" 2>/dev/null || true
    fi
  fi
  killed=$((killed+1))
done
echo $killed
`
	return "timeout -k 1 8 bash -c " + shellSingleQuote(script)
}

func (s *Server) runLBStuckExecSweeper(ctx context.Context) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sweepStuckLBExecs(ctx)
		}
	}
}

func (s *Server) sweepStuckLBExecs(ctx context.Context) {
	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		return
	}
	cmd := lbStuckExecCleanupCommand()
	for _, node := range nodes {
		if node.ID <= 0 || lbHeartbeatStale(node, 3*time.Minute) {
			continue
		}
		nodeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		out, sshErr := s.runLBSSH(nodeCtx, node.ID, cmd, 12*time.Second)
		cancel()
		if sshErr != nil {
			continue
		}
		killed := parseLeadingInt(out)
		if killed > 0 {
			log.Printf("lb stuck exec cleanup lb_id=%d killed=%d", node.ID, killed)
		}
	}
}

func parseLeadingInt(raw string) int {
	line := strings.TrimSpace(raw)
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	n, err := strconv.Atoi(line)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
