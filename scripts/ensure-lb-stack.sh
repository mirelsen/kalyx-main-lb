#!/usr/bin/env bash
# Bring the LB compose stack back if Docker lost the containers after a crash.
# Never rebuilds images. Never touches ffmpeg by name.
set -u
if command -v flock >/dev/null 2>&1; then
  exec 9>/run/kalyx-ensure-lb-stack.lock
  flock -n 9 || exit 0
fi

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT_DIR}" || exit 0

[[ -f docker-compose.lb.yml ]] || exit 0
if [[ -f .env ]]; then
  mode="$(awk -F= '
    $0 ~ /^[[:space:]]*DEPLOY_MODE[[:space:]]*=/ {
      line=$0
      sub(/^[[:space:]]*[^=]+=[[:space:]]*/, "", line)
      gsub(/\r/, "", line)
      gsub(/"/, "", line)
      print tolower(line)
      exit
    }
  ' .env)"
  if [[ -n "${mode}" && "${mode}" != "lb" ]]; then
    exit 0
  fi
fi

command -v docker >/dev/null 2>&1 || exit 0
docker info >/dev/null 2>&1 || exit 0

if docker ps --format '{{.Names}}' 2>/dev/null | grep -qx 'kalyx-lb-agent'; then
  exit 0
fi

docker start kalyx-lb-redis kalyx-lb-placeholder kalyx-lb-nginx kalyx-lb-agent kalyx-stream-monitor >/dev/null 2>&1 || true
if command -v timeout >/dev/null 2>&1; then
  timeout -k 15 90 docker compose -f docker-compose.lb.yml up -d --no-build --no-recreate redis kalyx-lb-agent kalyx-stream-monitor ffmpeg-placeholder nginx >/dev/null 2>&1 || true
else
  docker compose -f docker-compose.lb.yml up -d --no-build --no-recreate redis kalyx-lb-agent kalyx-stream-monitor ffmpeg-placeholder nginx >/dev/null 2>&1 || true
fi
exit 0
