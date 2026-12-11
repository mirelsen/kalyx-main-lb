#!/usr/bin/env bash
# One reconcile at a time, for every LB.
# Do not use "setsid cmd &": that job is already a process-group leader,
# setsid fails, and the SSH session HUP-kills docker compose (~20s, rc=255).
# Leave Compose on its default BuildKit builder. Forcing the legacy builder
# makes Compose 2.40 exit 255 mid-build when the buildx CLI is absent.
set -u
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LOCK="/tmp/kalyx-lb-update.lock"
RC="/tmp/kalyx-lb-update.rc"
LOG="/tmp/kalyx-lb-update.log"
PIDF="/tmp/kalyx-lb-update.pid"
OFF="/tmp/kalyx-lb-update.off"
INNER="/tmp/kalyx-lb-update-inner.sh"
UNIT="kalyx-lb-update"

is_running() {
  if command -v systemctl >/dev/null 2>&1; then
    if systemctl is-active --quiet "${UNIT}.service"; then
      return 0
    fi
  fi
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

write_inner() {
  cat > "$INNER" << EOF
#!/usr/bin/env bash
set +e
echo \$\$ > '${PIDF}'
cd '${ROOT_DIR}' || exit 1
unset COMPOSE_BAKE DOCKER_BUILDKIT COMPOSE_DOCKER_CLI_BUILD
if ! docker buildx version >/dev/null 2>&1; then
  echo "docker buildx missing; installing"
  export DEBIAN_FRONTEND=noninteractive
  apt-get update >/dev/null 2>&1 || true
  apt-get install -y docker-buildx || apt-get install -y docker-buildx-plugin || true
fi
if ! docker buildx version >/dev/null 2>&1; then
  echo "WARNING: docker buildx is still missing"
else
  docker buildx version
fi
# Closed stdin makes bake cancel with rc=255 when the first image finishes.
# Default provenance attestation does the same on Compose 2.40.
export BUILDX_NO_DEFAULT_ATTESTATIONS=1
rc=1
attempt=1
while [ "\$attempt" -le 3 ]; do
  echo "reconcile attempt \$attempt"
  bash scripts/reconcile.sh < <(exec tail -f /dev/null) >> '${LOG}' 2>&1
  rc=\$?
  if [ "\$rc" -eq 0 ]; then
    break
  fi
  if [ "\$rc" != 255 ]; then
    break
  fi
  echo "reconcile exited 255; retrying, build cache is kept"
  attempt=\$((attempt + 1))
  sleep 3
done
echo "\$rc" > '${RC}'
exit "\$rc"
EOF
  chmod +x "$INNER"
}

case "${1:-}" in
start)
  if is_running; then
    echo UPDATE_ALREADY_RUNNING
    exit 0
  fi
  touch "$LOCK"
  rm -f "$RC" "$OFF"
  : > "$LOG"
  write_inner
  started=0
  if command -v systemd-run >/dev/null 2>&1 && command -v flock >/dev/null 2>&1; then
    systemctl reset-failed "${UNIT}.service" >/dev/null 2>&1 || true
    if systemd-run --unit="${UNIT}" --collect --quiet --no-block -- \
      flock "$LOCK" "$INNER"; then
      started=1
    fi
  fi
  if [ "$started" != 1 ]; then
    if setsid -f true >/dev/null 2>&1 && command -v flock >/dev/null 2>&1; then
      setsid -f flock "$LOCK" "$INNER" >/dev/null 2>&1 || true
    else
      nohup flock "$LOCK" "$INNER" >/dev/null 2>&1 &
      disown || true
    fi
  fi
  echo UPDATE_STARTED
  ;;
status)
  if [ -f "$RC" ]; then
    echo "RC=$(tr -cd '0-9' < "$RC" | head -c 8)"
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
  off=0
  if [ -f "$OFF" ]; then
    off="$(tr -cd '0-9' < "$OFF" | head -c 12)"
  fi
  if [ -z "${off}" ]; then
    off=0
  fi
  size=0
  if [ -f "$LOG" ]; then
    size="$(wc -c < "$LOG" | tr -cd '0-9')"
  fi
  if [ -z "${size}" ]; then
    size=0
  fi
  if [ "${size}" -gt "${off}" ]; then
    tail -c +$((off + 1)) "$LOG" 2>/dev/null || true
  fi
  echo "${size}" > "$OFF"
  ;;
*)
  echo "usage: $0 start|status" >&2
  exit 2
  ;;
esac
