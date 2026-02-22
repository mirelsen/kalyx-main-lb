#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="${ROOT_DIR}/.env"
CONF_FILE="${ROOT_DIR}/deploy/nginx/main.conf"
CERTS_DIR="${ROOT_DIR}/deploy/letsencrypt"
ACME_DIR="${ROOT_DIR}/deploy/acme"
ENABLE_SSL=""
PUBLIC_DOMAIN=""
DB_PASSWORD=""
DEPLOY_MODE=""

to_lower() {
  echo "${1:-}" | tr '[:upper:]' '[:lower:]'
}

require_env_file() {
  if [[ ! -f "${ENV_FILE}" ]]; then
    echo "Missing ${ENV_FILE}" >&2
    exit 1
  fi
}

read_env_value() {
  local key="$1"
  awk -F= -v k="${key}" '
    $0 ~ "^[[:space:]]*" k "[[:space:]]*=" {
      line=$0
      sub(/^[[:space:]]*[^=]+=[[:space:]]*/, "", line)
      sub(/\r$/, "", line)
      if (line ~ /^".*"$/) {
        line = substr(line, 2, length(line) - 2)
      }
      print line
      exit
    }
  ' "${ENV_FILE}"
}

load_env_values() {
  DEPLOY_MODE="$(to_lower "$(read_env_value "DEPLOY_MODE")")"
  PUBLIC_DOMAIN="$(read_env_value "PUBLIC_DOMAIN")"
  ENABLE_SSL="$(read_env_value "ENABLE_SSL")"
  DB_PASSWORD="$(read_env_value "DB_PASSWORD")"
  export DB_PASSWORD
}

detect_mode() {
  if [[ "${DEPLOY_MODE}" == "main" || "${DEPLOY_MODE}" == "lb" ]]; then
    echo "${DEPLOY_MODE}"
    return
  fi
  local db_url
  db_url="$(read_env_value "DATABASE_URL")"
  if [[ -n "${db_url}" ]]; then
    echo "main"
  else
    echo "lb"
  fi
}

is_ssl_enabled() {
  local v
  v="$(to_lower "${ENABLE_SSL:-}")"
  [[ "${v}" == "1" || "${v}" == "true" || "${v}" == "yes" || "${v}" == "y" ]]
}

ensure_dirs() {
  mkdir -p "${CERTS_DIR}" "${ACME_DIR}" "${ROOT_DIR}/deploy/nginx" "${ROOT_DIR}/deploy/ssh"
}

wait_for_postgres_healthy() {
  local cid=""
  local status=""
  local max_tries=45
  local try=1

  cid="$(docker compose ps -q postgres)"
  if [[ -z "${cid}" ]]; then
    echo "postgres container not found" >&2
    exit 1
  fi

  while (( try <= max_tries )); do
    status="$(docker inspect --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "${cid}")"
    if [[ "${status}" == "healthy" || "${status}" == "running" ]]; then
      return 0
    fi
    sleep 2
    try=$((try + 1))
  done

  echo "postgres did not become healthy in time" >&2
  docker compose logs --tail=80 postgres || true
  exit 1
}

wait_for_upstreams() {
  local max_tries=45
  local try=1

  while (( try <= max_tries )); do
    if docker compose exec -T nginx sh -lc 'wget -q -O- http://kalyx-api:8080/healthz >/dev/null && wget -q -O- http://kalyx-ui:80 >/dev/null'; then
      return 0
    fi
    sleep 2
    try=$((try + 1))
  done

  echo "api/ui upstream checks failed in nginx" >&2
  docker compose logs --tail=120 kalyx-api kalyx-ui nginx || true
  exit 1
}

wait_for_lb_upstreams() {
  local max_tries=45
  local try=1
  while (( try <= max_tries )); do
    if docker compose -f docker-compose.lb.yml exec -T nginx sh -lc 'wget -q -O- http://kalyx-lb-agent:8080/metrics >/dev/null'; then
      return 0
    fi
    sleep 2
    try=$((try + 1))
  done

  echo "lb upstream checks failed in nginx" >&2
  docker compose -f docker-compose.lb.yml logs --tail=120 kalyx-lb-agent nginx || true
  exit 1
}

restore_certs_if_missing() {
  local domain="$1"
  if [[ -d "${CERTS_DIR}/live/${domain}" ]]; then
    return 0
  fi
  if [[ -d "/etc/letsencrypt/live/${domain}" ]]; then
    cp -a /etc/letsencrypt/. "${CERTS_DIR}/"
  fi
}

render_main_conf_ssl() {
  local domain="$1"
  cat > "${CONF_FILE}" <<EOF
limit_req_zone \$binary_remote_addr zone=api_auth:10m rate=10r/s;
limit_req_zone \$binary_remote_addr zone=playlist_req:10m rate=20r/s;
limit_req_zone \$binary_remote_addr zone=playback_req:10m rate=40r/s;
limit_conn_zone \$binary_remote_addr zone=per_ip_conn:10m;

server {
    listen 80;
    server_name ${domain};

    location /.well-known/acme-challenge/ { root /var/www/certbot; }
    location / { return 301 https://\$host\$request_uri; }
}

server {
    listen 443 ssl;
    http2 on;
    server_name ${domain};

    ssl_certificate /etc/letsencrypt/live/${domain}/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/${domain}/privkey.pem;

    client_max_body_size 10m;

    location = /player_api.php { proxy_pass http://kalyx-api:8080; }
    location = /get.php        { proxy_pass http://kalyx-api:8080; }
    location /p/               { proxy_pass http://kalyx-api:8080; }
    location /live/            { proxy_pass http://kalyx-api:8080; }
    location = /healthz        { proxy_pass http://kalyx-api:8080; }
    location = /metrics        { proxy_pass http://kalyx-api:8080; }
    location /api/             { proxy_pass http://kalyx-api:8080; }
    location /                 { proxy_pass http://kalyx-ui:80; }
}
EOF
}

render_main_conf_http() {
  local domain="$1"
  cat > "${CONF_FILE}" <<EOF
limit_req_zone \$binary_remote_addr zone=api_auth:10m rate=10r/s;
limit_req_zone \$binary_remote_addr zone=playlist_req:10m rate=20r/s;
limit_req_zone \$binary_remote_addr zone=playback_req:10m rate=40r/s;
limit_conn_zone \$binary_remote_addr zone=per_ip_conn:10m;

server {
    listen 80;
    server_name ${domain};

    client_max_body_size 10m;

    location = /player_api.php { proxy_pass http://kalyx-api:8080; }
    location = /get.php        { proxy_pass http://kalyx-api:8080; }
    location /p/               { proxy_pass http://kalyx-api:8080; }
    location /live/            { proxy_pass http://kalyx-api:8080; }
    location = /healthz        { proxy_pass http://kalyx-api:8080; }
    location = /metrics        { proxy_pass http://kalyx-api:8080; }
    location /api/             { proxy_pass http://kalyx-api:8080; }
    location /                 { proxy_pass http://kalyx-ui:80; }
}
EOF
}

main() {
  require_env_file
  load_env_values
  ensure_dirs
  local mode
  mode="$(detect_mode)"

  if [[ "${mode}" == "lb" ]]; then
    docker compose -f docker-compose.lb.yml up -d --build --force-recreate redis kalyx-lb-agent ffmpeg-placeholder nginx
    wait_for_lb_upstreams
    echo "LB reconcile complete"
    return 0
  fi

  local domain="${PUBLIC_DOMAIN}"
  if [[ -z "${domain}" ]]; then
    domain="_"
  fi

  if is_ssl_enabled; then
    restore_certs_if_missing "${domain}"
    render_main_conf_ssl "${domain}"
  else
    render_main_conf_http "${domain}"
  fi

  docker compose up -d --build --force-recreate postgres redis kalyx-api kalyx-ui nginx
  wait_for_postgres_healthy
  wait_for_upstreams
  echo "MAIN reconcile complete"
}

main "$@"
