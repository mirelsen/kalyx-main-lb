#!/usr/bin/env bash
# Start LB reconcile in a new session so a dropped MAIN SSH session cannot cancel it.
# Docker compose exits 255 if stdin is /dev/null (the old UI SSH pipe stayed open).
# One reconcile at a time. Does not stop ffmpeg processes.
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

setsid bash -c "
set +e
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
if command -v script >/dev/null 2>&1; then
  script -q -c 'bash scripts/reconcile.sh; echo \$? > ${RC}' ${LOG}
else
  bash scripts/reconcile.sh < <(exec tail -f /dev/null) >>'${LOG}' 2>&1
  echo \$? > '${RC}'
fi
" >/dev/null 2>&1 &
echo $! > "${PIDF}"
echo UPDATE_STARTED=1
exit 0
