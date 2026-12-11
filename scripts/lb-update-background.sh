#!/usr/bin/env bash
# Start LB reconcile in the background so a dropped MAIN SSH session cannot cancel it.
# One reconcile at a time. Does not stop ffmpeg processes.
set -u
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT_DIR}" || exit 1
STATUS="${ROOT_DIR}/.kalyx_update.status"
LOG="${ROOT_DIR}/.kalyx_update.log"
LOCK="${ROOT_DIR}/.kalyx_update.lock"

touch "${LOCK}"
exec 9>"${LOCK}"
if command -v flock >/dev/null 2>&1; then
  if ! flock -n 9; then
    echo UPDATE_ALREADY_RUNNING=1
    exit 0
  fi
elif [[ -f "${STATUS}" ]] && grep -qx 'RUNNING' "${STATUS}"; then
  echo UPDATE_ALREADY_RUNNING=1
  exit 0
fi

echo RUNNING > "${STATUS}"
{
  echo "===== kalyx lb background update $(date -u +%Y-%m-%dT%H:%M:%SZ) ====="
} >> "${LOG}"

nohup bash -c "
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
chmod +x scripts/*.sh || true
bash scripts/reconcile.sh
rc=\$?
if [ -d .git ]; then echo LB_HEAD=\$(git rev-parse --short HEAD); else echo LB_HEAD=source_bundle; fi
if [ \"\$rc\" -eq 0 ]; then
  echo UPDATE_OK
  echo OK > '${STATUS}'
else
  echo UPDATE_FAIL rc=\$rc
  echo FAIL > '${STATUS}'
fi
" >>"${LOG}" 2>&1 &
echo UPDATE_STARTED=1
exit 0
