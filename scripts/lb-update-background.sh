#!/usr/bin/env bash
# Daemonize LB reconcile so closing MAIN SSH cannot SIGHUP docker compose.
# setsid ... & is wrong: the background job is already a process-group leader,
# setsid fails, and bash still HUP-kills it when this script exits (~20s).
# Docker compose also exits 255 if stdin hits EOF; keep a never-closing stdin.
# Does not stop ffmpeg processes.
set -u
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT_DIR}" || exit 1
LOCK="${ROOT_DIR}/.kalyx_update.lock"
LOG="/tmp/kalyx-lb-reconcile.log"
RC="/tmp/kalyx-lb-reconcile.rc"
PIDF="/tmp/kalyx-lb-reconcile.pid"

touch "${LOCK}"
exec 9>"${LOCK}"
if command -v flock >/dev/null 2>&1; then
  if ! flock -n 9; then
    echo UPDATE_ALREADY_RUNNING=1
    exit 0
  fi
fi
if [[ -f "${PIDF}" ]]; then
  oldpid="$(tr -d '\r\n' < "${PIDF}" 2>/dev/null || true)"
  if [[ -n "${oldpid}" ]] && kill -0 "${oldpid}" 2>/dev/null; then
    echo UPDATE_ALREADY_RUNNING=1
    exit 0
  fi
fi

rm -f "${RC}"
: > "${LOG}"
echo "===== kalyx lb background update $(date -u +%Y-%m-%dT%H:%M:%SZ) =====" >> "${LOG}"

run_cmd="
set +e
echo \$\$ > '${PIDF}'
cd '${ROOT_DIR}'
if [ -d .git ] && command -v git >/dev/null 2>&1; then
  git fetch origin main >/dev/null 2>&1 || true
  git checkout main >/dev/null 2>&1 || true
  git pull --ff-only origin main >/dev/null 2>&1 || true
fi
if ! docker compose version >/dev/null 2>&1; then
  apt-get update >/dev/null 2>&1 || true
  DEBIAN_FRONTEND=noninteractive apt-get install -y docker-compose-plugin >/dev/null 2>&1 || DEBIAN_FRONTEND=noninteractive apt-get install -y docker-compose-v2 >/dev/null 2>&1 || true
fi
export COMPOSE_BAKE=false
export BUILDKIT_PROGRESS=plain
export BUILDX_NO_DEFAULT_ATTESTATIONS=1
chmod +x scripts/*.sh || true
bash scripts/reconcile.sh < <(exec tail -f /dev/null) >>'${LOG}' 2>&1
echo \$? > '${RC}'
"

if setsid -f true >/dev/null 2>&1; then
  # Parent returns immediately; child is a new session, not a bash job, so no HUP on exit.
  setsid -f bash -c "${run_cmd}" >/dev/null 2>&1
else
  nohup bash -c "${run_cmd}" >/dev/null 2>&1 &
  disown || true
fi
echo UPDATE_STARTED=1
exit 0
