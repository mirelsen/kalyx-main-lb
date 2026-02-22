#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="${ROOT_DIR}/.env"
CONF_FILE="${ROOT_DIR}/deploy/nginx/main.conf"
CERTS_DIR="${ROOT_DIR}/deploy/letsencrypt"
ACME_DIR="${ROOT_DIR}/deploy/acme"

to_lower() {
  echo "${1:-}" | tr '[:upper:]' '[:lower:]'
}

require_env_file() {
  if [[ ! -f "${ENV_FILE}" ]]; then
    echo "Missing ${ENV_FILE}" >&2
    exit 1
  fi
}

load_env() {
  set -a
  # shellcheck disable=SC1090
  source "${ENV_FILE}"
  set +a
}

is_ssl_enabled() {
  local v
  v="$(to_lower "${ENABLE_SSL:-}")"
  [[ "${v}" == "1" || "${v}" == "true" || "${v}" == "yes" || "${v}" == "y" ]]
}

ensure_dirs() {
  mkdir -p "${CERTS_DIR}" "${ACME_DIR}" "${ROOT_DIR}/deploy/nginx"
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
  load_env
  ensure_dirs

  local domain="${PUBLIC_DOMAIN:-}"
  if [[ -z "${domain}" ]]; then
    domain="_"
  fi

  if is_ssl_enabled; then
    restore_certs_if_missing "${domain}"
    render_main_conf_ssl "${domain}"
  else
    render_main_conf_http "${domain}"
  fi

  docker compose up -d --build kalyx-api kalyx-ui nginx
}

main "$@"
