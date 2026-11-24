#!/usr/bin/env bash
# Install a host cron job that restarts the LB stack if it is missing after reboot/crash.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENSURE="${ROOT_DIR}/scripts/ensure-lb-stack.sh"
CRON_FILE="/etc/cron.d/kalyx-lb-stack"

if [[ ! -f "${ROOT_DIR}/docker-compose.lb.yml" ]]; then
  echo "not an LB tree, skip stack watchdog" >&2
  exit 0
fi
if [[ ! -f "${ENSURE}" ]]; then
  echo "missing ${ENSURE}" >&2
  exit 1
fi
chmod +x "${ENSURE}" || true

if command -v apt-get >/dev/null 2>&1 && ! command -v cron >/dev/null 2>&1 && ! command -v crond >/dev/null 2>&1; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update >/dev/null 2>&1 || true
  apt-get install -y cron >/dev/null 2>&1 || true
fi
systemctl enable --now cron >/dev/null 2>&1 || systemctl enable --now crond >/dev/null 2>&1 || true

umask 022
cat > "${CRON_FILE}" <<EOF
SHELL=/bin/bash
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
*/10 * * * * root ${ENSURE} >/dev/null 2>&1
@reboot root sleep 120; ${ENSURE} >/dev/null 2>&1
EOF
chmod 644 "${CRON_FILE}"
echo "LB stack watchdog installed (${CRON_FILE}, every 10 minutes)"
