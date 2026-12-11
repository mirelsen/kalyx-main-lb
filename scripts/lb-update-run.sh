#!/usr/bin/env bash
set -euo pipefail

# One reconcile at a time, survives SSH hangup. Same path for every LB.
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LOCK="/tmp/kalyx-lb-update.lock"
RC="/tmp/kalyx-lb-update.rc"
LOG="/tmp/kalyx-lb-update.log"
PIDF="/tmp/kalyx-lb-update.pid"

is_running() {
  local pid
  pid="$(cat "$PIDF" 2>/dev/null || true)"
  if [ -n "${pid}" ] && kill -0 "${pid}" 2>/dev/null; then
    return 0
  fi
  if command -v flock >/dev/null 2>&1; then
    if ! flock -n "$LOCK" -c true; then
      return 0
    fi
  fi
  return 1
}

case "${1:-}" in
start)
  if is_running; then
    echo UPDATE_ALREADY_RUNNING
    exit 0
  fi
  rm -f "$RC"
  : > "$LOG"
  nohup setsid flock "$LOCK" bash -c "cd \"$ROOT_DIR\" && bash scripts/reconcile.sh; echo \$? > \"$RC\"" >>"$LOG" 2>&1 </dev/null &
  echo $! > "$PIDF"
  echo UPDATE_STARTED
  ;;
status)
  if [ -f "$RC" ]; then
    echo "RC=$(tr -d '[:space:]' < "$RC" | head -c 8)"
  else
    echo "RC="
  fi
  if is_running; then
    echo RUNNING=1
  else
    echo RUNNING=0
  fi
  if [ -d "$ROOT_DIR/.git" ]; then
    echo "LB_HEAD=$(git -C "$ROOT_DIR" rev-parse --short HEAD 2>/dev/null || echo source_bundle)"
  else
    echo LB_HEAD=source_bundle
  fi
  echo '---LOG---'
  tail -n 40 "$LOG" 2>/dev/null || true
  ;;
*)
  echo "usage: $0 start|status" >&2
  exit 2
  ;;
esac
