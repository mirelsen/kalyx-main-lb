#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="${ROOT_DIR}/.env"
CONF_FILE="${ROOT_DIR}/deploy/nginx/main.generated.conf"
CERTS_DIR="${ROOT_DIR}/deploy/letsencrypt"
ACME_DIR="${ROOT_DIR}/deploy/acme"
ENABLE_SSL=""
PUBLIC_DOMAIN=""
MAIN_UI_DNS=""
MAIN_DNS_ALIASES=""
LB_DNS_ALIASES=""
UI_WHITELIST=""
GATEWAY_COUNTRY_ALLOW=""
GATEWAY_COUNTRY_DENY=""
GATEWAY_COUNTRY_STATIC_NGINX=""
GATEWAY_PATH_REDIRECT_ENABLED=""
GATEWAY_PATH_REDIRECT_URL=""
GATEWAY_PATH_REDIRECT_PATHS=""
DB_PASSWORD=""
DEPLOY_MODE=""
COMPOSE_BIN=()
COMPOSE_PROJECT_NAME="${COMPOSE_PROJECT_NAME:-kalyx}"

to_lower() {
  echo "${1:-}" | tr '[:upper:]' '[:lower:]'
}

normalize_dns_host() {
  local d
  d="$(to_lower "$(echo "${1:-}" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')")"
  d="${d#http://}"
  d="${d#https://}"
  d="${d%%/*}"
  d="${d%%\?*}"
  d="${d%%#*}"
  echo "${d}"
}

is_quick_reconcile() {
  local v
  v="$(to_lower "${KALYX_RECONCILE_QUICK:-}")"
  [[ "${v}" == "1" || "${v}" == "true" || "${v}" == "yes" || "${v}" == "y" ]]
}

is_render_only_reconcile() {
  local v
  v="$(to_lower "${KALYX_RECONCILE_RENDER_ONLY:-}")"
  [[ "${v}" == "1" || "${v}" == "true" || "${v}" == "yes" || "${v}" == "y" ]]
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
  PUBLIC_DOMAIN="$(normalize_dns_host "$(read_env_value "PUBLIC_DOMAIN")")"
  MAIN_UI_DNS="$(normalize_dns_host "$(read_env_value "MAIN_UI_DNS")")"
  MAIN_DNS_ALIASES="$(read_env_value "MAIN_DNS_ALIASES")"
  LB_DNS_ALIASES="$(read_env_value "LB_DNS_ALIASES")"
  ENABLE_SSL="$(read_env_value "ENABLE_SSL")"
  UI_WHITELIST="$(read_env_value "UI_WHITELIST")"
  GATEWAY_COUNTRY_ALLOW="$(read_env_value "GATEWAY_COUNTRY_ALLOW")"
  GATEWAY_COUNTRY_DENY="$(read_env_value "GATEWAY_COUNTRY_DENY")"
  GATEWAY_COUNTRY_STATIC_NGINX="$(to_lower "$(read_env_value "GATEWAY_COUNTRY_STATIC_NGINX")")"
  GATEWAY_PATH_REDIRECT_ENABLED="$(to_lower "$(read_env_value "GATEWAY_PATH_REDIRECT_ENABLED")")"
  GATEWAY_PATH_REDIRECT_URL="$(read_env_value "GATEWAY_PATH_REDIRECT_URL")"
  GATEWAY_PATH_REDIRECT_PATHS="$(read_env_value "GATEWAY_PATH_REDIRECT_PATHS")"
  DB_PASSWORD="$(read_env_value "DB_PASSWORD")"
  export DB_PASSWORD
}

nginx_allowlist_lines() {
  # UI_WHITELIST: comma-separated list of IP/CIDR entries.
  # Empty: allow all (no deny rules).
  local raw="${UI_WHITELIST:-}"
  raw="${raw// /}"
  if [[ -z "${raw}" ]]; then
    echo ""
    return 0
  fi
  local out=""
  IFS=',' read -r -a parts <<< "${raw}"
  for p in "${parts[@]}"; do
    if [[ -n "${p}" ]]; then
      out="${out}    allow ${p};"$'\n'
    fi
  done
  out="${out}    deny all;"$'\n'
  printf "%s" "${out}"
}

gateway_country_static_enabled() {
  case "${GATEWAY_COUNTRY_STATIC_NGINX:-}" in
    1|true|yes|y|on) return 0 ;;
    *) return 1 ;;
  esac
}

normalize_country_csv() {
  local raw="${1:-}"
  raw="$(echo "${raw}" | tr ',;' ' ')"
  local out=()
  local seen="|"
  local item=""
  for item in ${raw}; do
    item="$(echo "${item}" | tr '[:lower:]' '[:upper:]' | sed 's/[^A-Z]//g')"
    if [[ ${#item} -ne 2 ]]; then
      continue
    fi
    if [[ "${seen}" == *"|${item}|"* ]]; then
      continue
    fi
    seen="${seen}${item}|"
    out+=("${item}")
  done
  if [[ ${#out[@]} -eq 0 ]]; then
    echo ""
    return 0
  fi
  local joined=""
  local c
  for c in "${out[@]}"; do
    if [[ -n "${joined}" ]]; then
      joined="${joined}|"
    fi
    joined="${joined}${c}"
  done
  printf "%s" "${joined}"
}

gateway_country_geoip_lines() {
  if ! gateway_country_static_enabled; then
    echo ""
    return 0
  fi
  if [[ ! -f "${ROOT_DIR}/data/geoip/GeoLite2-Country.mmdb" && ! -f "${ROOT_DIR}/data/geoip/GeoIP2-Country.mmdb" ]]; then
    echo ""
    return 0
  fi
  local mmdb="/etc/nginx/geoip/GeoLite2-Country.mmdb"
  if [[ -f "${ROOT_DIR}/data/geoip/GeoIP2-Country.mmdb" ]]; then
    mmdb="/etc/nginx/geoip/GeoIP2-Country.mmdb"
  fi
  cat <<EOF
    geoip2 ${mmdb} {
        \$kalyx_geo_country_code country iso_code;
    }
EOF
}

gateway_country_guard_lines() {
  if ! gateway_country_static_enabled; then
    echo ""
    return 0
  fi
  if [[ ! -f "${ROOT_DIR}/data/geoip/GeoLite2-Country.mmdb" && ! -f "${ROOT_DIR}/data/geoip/GeoIP2-Country.mmdb" ]]; then
    echo ""
    return 0
  fi
  local allow_re
  local deny_re
  allow_re="$(normalize_country_csv "${GATEWAY_COUNTRY_ALLOW:-}")"
  deny_re="$(normalize_country_csv "${GATEWAY_COUNTRY_DENY:-}")"
  if [[ -n "${allow_re}" ]]; then
    echo "    if (\$kalyx_geo_country_code !~* \"^(${allow_re})$\") { return 403; }"
  fi
  if [[ -n "${deny_re}" ]]; then
    echo "    if (\$kalyx_geo_country_code ~* \"^(${deny_re})$\") { return 403; }"
  fi
}

gateway_path_redirect_enabled() {
  case "${GATEWAY_PATH_REDIRECT_ENABLED:-}" in
    1|true|yes|y|on) return 0 ;;
    *) return 1 ;;
  esac
}

sanitize_redirect_url() {
  local raw="${1:-}"
  raw="$(echo "${raw}" | tr -d '\r' | tr -d '\n' | sed 's/;//g' | sed "s/'//g")"
  printf "%s" "${raw}"
}

normalize_path_redirect_item() {
  local v="${1:-}"
  v="$(echo "${v}" | tr -d '\r' | tr -d '\n' | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')"
  if [[ -z "${v}" ]]; then
    echo ""
    return 0
  fi
  v="${v%%\?*}"
  v="${v%%#*}"
  v="$(echo "${v}" | sed 's|\\|/|g')"
  if [[ "${v}" != /* ]]; then
    v="/${v}"
  fi
  while [[ "${v}" == *"//"* ]]; do
    v="${v//\/\//\/}"
  done
  if [[ "${v}" != "/" ]]; then
    v="${v%/}"
  fi
  echo "${v}"
}

gateway_path_redirect_lines() {
  if ! gateway_path_redirect_enabled; then
    echo ""
    return 0
  fi
  local redirect_url
  redirect_url="$(sanitize_redirect_url "${GATEWAY_PATH_REDIRECT_URL:-}")"
  if [[ -z "${redirect_url}" ]]; then
    echo ""
    return 0
  fi
  local raw="${GATEWAY_PATH_REDIRECT_PATHS:-}"
  raw="$(echo "${raw}" | tr ',;' '\n')"
  local out=""
  local seen="|"
  local item=""
  while IFS= read -r item; do
    item="$(normalize_path_redirect_item "${item}")"
    if [[ -z "${item}" ]]; then
      continue
    fi
    if [[ "${seen}" == *"|${item}|"* ]]; then
      continue
    fi
    seen="${seen}${item}|"
    if [[ "${item}" == "/" ]]; then
      out="${out}    if (\$uri = \"/\") { return 302 ${redirect_url}; }"$'\n'
    else
      local esc
      esc="$(printf '%s' "${item}" | sed -e 's/[.[\*^$+?{}|()]/\\&/g' -e 's/\//\\\//g')"
      out="${out}    if (\$uri ~* \"^${esc}(?:/|$)\") { return 302 ${redirect_url}; }"$'\n'
    fi
  done <<< "${raw}"
  printf "%s" "${out}"
}

detect_compose_bin() {
  if docker compose version >/dev/null 2>&1; then
    COMPOSE_BIN=("docker" "compose")
    return 0
  fi

  if command -v apt-get >/dev/null 2>&1 && [[ "$(id -u)" -eq 0 ]]; then
    apt-get update >/dev/null 2>&1 || true
    DEBIAN_FRONTEND=noninteractive apt-get install -y docker-compose-plugin >/dev/null 2>&1 || \
      DEBIAN_FRONTEND=noninteractive apt-get install -y docker-compose-v2 >/dev/null 2>&1 || true
    if docker compose version >/dev/null 2>&1; then
      COMPOSE_BIN=("docker" "compose")
      return 0
    fi
  fi

  echo "docker compose plugin (v2) is required and not available" >&2
  if command -v docker-compose >/dev/null 2>&1; then
    echo "docker-compose v1 detected but unsupported for automated reconcile" >&2
  fi
  exit 1
}

compose_run() {
  # Shell STREAM_* / UI_PORT override compose .env and keep stale published ports
  # after Servers → Apply (API container still has the previous values).
  env -u STREAM_HTTP_PORT -u STREAM_HTTPS_PORT -u STREAM_HTTP_BIND -u STREAM_HTTPS_BIND -u UI_PORT \
    "${COMPOSE_BIN[@]}" --project-name "${COMPOSE_PROJECT_NAME}" "$@"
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

main_local_delivery_nginx_lines() {
  cat <<'EOF'
    location = /_lb_auth {
        internal;
        proxy_pass_request_body off;
        proxy_set_header Content-Length "";
        proxy_set_header X-Original-URI $request_uri;
        proxy_pass http://kalyx-lb-agent:8080/auth;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Client-Port $remote_port;
    }
    location ~ ^/live/[^/]+\.[^/]+\.[^/]+/ {
        auth_request /_lb_auth;
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $kalyx_real_ip;
        proxy_set_header X-Forwarded-For $kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Client-Port $remote_port;
    }
    location ~ ^/movie/[^/]+\.[^/]+\.[^/]+/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $kalyx_real_ip;
        proxy_set_header X-Forwarded-For $kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Client-Port $remote_port;
    }
    location ~ ^/series/[^/]+\.[^/]+\.[^/]+/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $kalyx_real_ip;
        proxy_set_header X-Forwarded-For $kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Client-Port $remote_port;
    }
    location /cluster-live/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $kalyx_real_ip;
        proxy_set_header X-Forwarded-For $kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Client-Port $remote_port;
    }
    location /archive/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $kalyx_real_ip;
        proxy_set_header X-Forwarded-For $kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
    location /archive-file/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $kalyx_real_ip;
        proxy_set_header X-Forwarded-For $kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
    location ^~ /__direct_media__/ {
        internal;
        alias /;
        sendfile on;
        aio threads;
        tcp_nopush on;
        open_file_cache max=1000 inactive=20s;
        open_file_cache_valid 30s;
        open_file_cache_min_uses 2;
        open_file_cache_errors on;
    }
EOF
}

inject_main_local_delivery_locations() {
  local block_file tmp line
  block_file="$(mktemp)"
  tmp="$(mktemp)"
  main_local_delivery_nginx_lines > "${block_file}"
  while IFS= read -r line || [[ -n "${line}" ]]; do
    if [[ "${line}" == *"MAIN_LOCAL_DELIVERY_PLACEHOLDER"* ]]; then
      cat "${block_file}"
    else
      printf '%s\n' "${line}"
    fi
  done < "${CONF_FILE}" > "${tmp}"
  mv "${tmp}" "${CONF_FILE}"
  rm -f "${block_file}"
}

ensure_dirs() {
  mkdir -p "${CERTS_DIR}" "${ACME_DIR}" "${ROOT_DIR}/deploy/nginx" "${ROOT_DIR}/deploy/ssh"
}

wait_for_postgres_healthy() {
  local cid=""
  local status=""
  local max_tries=45
  local try=1

  cid="$(compose_run ps -q postgres)"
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
  compose_run logs --tail=80 postgres || true
  exit 1
}

wait_for_upstreams() {
  local max_tries=45
  local try=1

  while (( try <= max_tries )); do
    if compose_run exec -T nginx sh -lc 'wget -q -O- http://kalyx-api:8080/healthz >/dev/null && wget -q -O- http://kalyx-ui:80 >/dev/null && wget -q -O- http://kalyx-lb-agent:8080/metrics >/dev/null'; then
      return 0
    fi
    sleep 2
    try=$((try + 1))
  done

  echo "api/ui upstream checks failed in nginx" >&2
  compose_run logs --tail=120 kalyx-api kalyx-ui nginx || true
  exit 1
}

ensure_lb_docker_buildx() {
  if docker buildx version >/dev/null 2>&1; then
    export BUILDX_NO_DEFAULT_ATTESTATIONS=1
    return 0
  fi
  echo "docker buildx missing; installing"
  if command -v apt-get >/dev/null 2>&1 && [[ "$(id -u)" -eq 0 ]]; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update >/dev/null 2>&1 || true
    apt-get install -y docker-buildx >/dev/null 2>&1 || apt-get install -y docker-buildx-plugin >/dev/null 2>&1 || true
  fi
  if docker buildx version >/dev/null 2>&1; then
    docker buildx version || true
    export BUILDX_NO_DEFAULT_ATTESTATIONS=1
  else
    echo "WARNING: docker buildx is still missing; building with the installed docker builder"
  fi
}

docker_build_supports_progress() {
  docker build --help 2>/dev/null | grep -Eq -- '(^|[[:space:]])--progress([[:space:]]|$)'
}

build_lb_image() {
  local dockerfile="$1"
  local tag="$2"
  echo "Building ${tag}"
  if docker_build_supports_progress; then
    docker build --progress plain -f "${ROOT_DIR}/${dockerfile}" -t "${tag}" "${ROOT_DIR}"
  else
    echo "docker build has no --progress; using the installed builder"
    docker build -f "${ROOT_DIR}/${dockerfile}" -t "${tag}" "${ROOT_DIR}"
  fi
}

build_lb_images() {
  # docker compose build on Docker 29 cancels with rc=255 and no error.
  # docker build completes the same Dockerfiles.
  # First LB install uses docker.io without buildx; --progress is unknown there.
  ensure_lb_docker_buildx
  build_lb_image services/lb-agent/Dockerfile kalyx-lb-agent:latest
  build_lb_image services/stream-monitor/Dockerfile "${COMPOSE_PROJECT_NAME}-kalyx-stream-monitor:latest"
  build_lb_image services/nginx/Dockerfile "${COMPOSE_PROJECT_NAME}-nginx:latest"
}

start_lb_presence_sidecar() {
  # Sidecar shares the lb-agent image and lives behind compose profile "presence".
  if [[ "${1:-}" == "--build" ]]; then
    build_lb_image services/lb-agent/Dockerfile kalyx-lb-agent:latest \
      && compose_run -f docker-compose.lb.yml --profile presence up -d --no-build --no-deps --force-recreate kalyx-lb-presence \
      || echo "LB presence sidecar skipped" >&2
    return 0
  fi
  if [[ "${1:-}" == "--ensure" ]]; then
    compose_run -f docker-compose.lb.yml --profile presence up -d --no-deps kalyx-lb-presence \
      || echo "LB presence sidecar skipped" >&2
    return 0
  fi
  compose_run -f docker-compose.lb.yml --profile presence up -d --no-deps --force-recreate kalyx-lb-presence \
    || echo "LB presence sidecar skipped" >&2
}

wait_for_lb_upstreams() {
  local max_tries=45
  local try=1
  while (( try <= max_tries )); do
    if compose_run -f docker-compose.lb.yml exec -T nginx sh -lc 'wget -q -O- http://kalyx-lb-agent:8080/metrics >/dev/null'; then
      return 0
    fi
    sleep 2
    try=$((try + 1))
  done

  echo "lb upstream checks failed in nginx" >&2
  compose_run -f docker-compose.lb.yml logs --tail=120 kalyx-lb-agent nginx || true
  exit 1
}

ensure_lb_ffmpeg_executable() {
  # Some deployments may carry ffmpeg without executable bit in image layers.
  # Force executable permission after container starts.
  compose_run -f docker-compose.lb.yml exec -T -u root kalyx-lb-agent sh -lc '
    if [ -f /opt/kalyx/bin/ffmpeg ]; then
      chmod 755 /opt/kalyx/bin/ffmpeg || true
    fi
  ' >/dev/null 2>&1 || true
}

cleanup_stale_recreated_main_containers() {
  # When kalyx-api triggers reconcile from inside its own container,
  # docker may rename the old container to "<id>_kalyx-api" during replace.
  # Clean up stale leftovers to keep container list tidy.
  local suffixes=("kalyx-api" "kalyx-ui" "kalyx-nginx" "kalyx-postgres" "kalyx-redis" "kalyx-session-manager" "kalyx-worker" "kalyx-main-agent")
  local suffix
  local stale
  local stale_created
  for suffix in "${suffixes[@]}"; do
    stale="$(docker ps -aq --filter "name=_${suffix}" --filter "status=exited" || true)"
    if [[ -n "${stale}" ]]; then
      # shellcheck disable=SC2086
      docker rm ${stale} >/dev/null 2>&1 || true
    fi
    stale_created="$(docker ps -aq --filter "name=_${suffix}" --filter "status=created" || true)"
    if [[ -n "${stale_created}" ]]; then
      # shellcheck disable=SC2086
      docker rm ${stale_created} >/dev/null 2>&1 || true
    fi
  done
}

# Fixed container_name values can conflict when an old container is outside the
# current compose project (or left behind after a failed recreate).
resolve_fixed_container_name_conflicts() {
  local names=("$@")
  local name
  local project
  local status
  for name in "${names[@]}"; do
    [[ -n "${name}" ]] || continue
    if ! docker inspect "${name}" >/dev/null 2>&1; then
      continue
    fi
    project="$(docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}' "${name}" 2>/dev/null || true)"
    status="$(docker inspect -f '{{.State.Status}}' "${name}" 2>/dev/null || true)"
    if [[ -z "${project}" || "${project}" != "${COMPOSE_PROJECT_NAME}" ]]; then
      echo "Removing name-conflict container (project='${project:-none}' != '${COMPOSE_PROJECT_NAME}'): ${name}"
      docker rm -f "${name}" >/dev/null 2>&1 || true
      continue
    fi
    # Same project but stuck in a non-running state still blocks recreate.
    if [[ "${status}" == "created" || "${status}" == "exited" || "${status}" == "dead" || "${status}" == "removing" ]]; then
      echo "Removing stuck container holding name: ${name} (status=${status})"
      docker rm -f "${name}" >/dev/null 2>&1 || true
    fi
  done
}

upsert_env_value() {
  local key="$1"
  local value="$2"
  if grep -qE "^[[:space:]]*${key}[[:space:]]*=" "${ENV_FILE}"; then
    sed -i "s|^[[:space:]]*${key}[[:space:]]*=.*|${key}=${value}|" "${ENV_FILE}"
  else
    printf '%s=%s\n' "${key}" "${value}" >> "${ENV_FILE}"
  fi
}

# Host port 80 answers Let's Encrypt only. The stream port stays on STREAM_HTTP_PORT.
ensure_acme_http_publish() {
  local http_port publish
  http_port="$(read_env_value STREAM_HTTP_PORT)"
  http_port="${http_port:-80}"
  if [[ "${http_port}" == "80" ]]; then
    publish="127.0.0.1:9080:9080"
  else
    publish="0.0.0.0:80:9080"
  fi
  upsert_env_value ACME_HTTP_PUBLISH "${publish}"
  export ACME_HTTP_PUBLISH="${publish}"
}

prepare_main_compose_up() {
  ensure_acme_http_publish
  cleanup_stale_recreated_main_containers
  resolve_fixed_container_name_conflicts \
    kalyx-postgres kalyx-redis kalyx-api kalyx-session-manager kalyx-worker kalyx-main-agent kalyx-lb-agent kalyx-stream-monitor kalyx-ui kalyx-nginx
}

prepare_lb_compose_up() {
  ensure_acme_http_publish
  local suffixes=("kalyx-lb-agent" "kalyx-lb-nginx" "kalyx-lb-redis" "kalyx-stream-monitor" "kalyx-lb-placeholder" "kalyx-lb-presence")
  local suffix stale stale_created
  for suffix in "${suffixes[@]}"; do
    stale="$(docker ps -aq --filter "name=_${suffix}" --filter "status=exited" || true)"
    if [[ -n "${stale}" ]]; then
      # shellcheck disable=SC2086
      docker rm ${stale} >/dev/null 2>&1 || true
    fi
    stale_created="$(docker ps -aq --filter "name=_${suffix}" --filter "status=created" || true)"
    if [[ -n "${stale_created}" ]]; then
      # shellcheck disable=SC2086
      docker rm ${stale_created} >/dev/null 2>&1 || true
    fi
  done
  resolve_fixed_container_name_conflicts \
    kalyx-lb-redis kalyx-lb-agent kalyx-stream-monitor kalyx-lb-placeholder kalyx-lb-nginx kalyx-lb-presence
}

# Prefer normal compose recreate. Only rm -f a fixed name when Docker
# reports a name conflict (avoids dropping UI/streams on every reconcile).
safe_recreate_named_service() {
  local conflict_name="$1"
  shift
  local log rc
  log="$(mktemp)"
  set +e
  compose_run "$@" >"${log}" 2>&1
  rc=$?
  set -e
  cat "${log}" || true
  if [[ "${rc}" -eq 0 ]]; then
    rm -f "${log}"
    return 0
  fi
  if grep -qiE 'already in use|Conflict' "${log}"; then
    echo "Name conflict on ${conflict_name}; freeing and retrying once..."
    docker rm -f "${conflict_name}" >/dev/null 2>&1 || true
    rm -f "${log}"
    compose_run "$@"
    return $?
  fi
  rm -f "${log}"
  return "${rc}"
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

ssl_cert_available() {
  local domain="$1"
  local fullchain="${CERTS_DIR}/live/${domain}/fullchain.pem"
  local privkey="${CERTS_DIR}/live/${domain}/privkey.pem"
  # Reject broken symlinks that previously made UI fall back to the stream
  # certificate (browser ERR_CERT_COMMON_NAME_INVALID).
  [[ -e "${fullchain}" && -e "${privkey}" && -r "${fullchain}" && -r "${privkey}" ]]
}

repair_letsencrypt_live_links() {
  local domain="$1"
  local archive_dir="${CERTS_DIR}/archive/${domain}"
  local live_dir="${CERTS_DIR}/live/${domain}"
  local latest=""
  local n=""

  if [[ -z "${domain}" || "${domain}" == "_" ]]; then
    return 1
  fi
  if [[ ! -d "${archive_dir}" ]]; then
    return 1
  fi
  latest="$(ls -1 "${archive_dir}"/fullchain*.pem 2>/dev/null | sort -V | tail -n 1 || true)"
  if [[ -z "${latest}" || ! -f "${latest}" ]]; then
    return 1
  fi
  n="$(basename "${latest}" | sed -n 's/^fullchain\([0-9][0-9]*\)\.pem$/\1/p')"
  if [[ -z "${n}" ]]; then
    return 1
  fi
  if [[ -L "${live_dir}" ]]; then
    rm -f "${live_dir}"
  fi
  mkdir -p "${live_dir}"
  ln -sfn "../../archive/${domain}/cert${n}.pem" "${live_dir}/cert.pem"
  ln -sfn "../../archive/${domain}/chain${n}.pem" "${live_dir}/chain.pem"
  ln -sfn "../../archive/${domain}/fullchain${n}.pem" "${live_dir}/fullchain.pem"
  ln -sfn "../../archive/${domain}/privkey${n}.pem" "${live_dir}/privkey.pem"
  ssl_cert_available "${domain}"
}

render_lb_conf_ssl() {
  local domain="$1"
  local lb_conf_file="${ROOT_DIR}/deploy/nginx/lb.conf"
  local cert_available="$2"
  local include_acme="$3"
  local country_guard
  local path_redirect_guard
  country_guard="$(gateway_country_guard_lines)"
  path_redirect_guard="$(gateway_path_redirect_lines)"
  cat >> "${lb_conf_file}" <<EOF
server {
    listen 80;
    server_name ${domain};

EOF
  if [[ "${include_acme}" == "1" ]]; then
    cat >> "${lb_conf_file}" <<EOF
    location /.well-known/acme-challenge/ { root /var/www/certbot; }
EOF
  fi
  cat >> "${lb_conf_file}" <<EOF

    client_max_body_size 10m;
${path_redirect_guard}
${country_guard}

    # Keep HTTP live path available even when SSL mode is enabled.
    # MAIN may temporarily route http:// when LB reports https unavailable.
    location /live/ {
        auth_request /_auth;
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location /movie/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location /series/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location ^~ /__direct_media__/ {
        internal;
        alias /;
        sendfile on;
        aio threads;
        tcp_nopush on;
        open_file_cache max=1000 inactive=20s;
        open_file_cache_valid 30s;
        open_file_cache_min_uses 2;
        open_file_cache_errors on;
    }

    location /cluster-live/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location = /_auth {
        internal;
        proxy_pass_request_body off;
        proxy_set_header Content-Length "";
        proxy_set_header X-Original-URI \$request_uri;
        proxy_pass http://kalyx-lb-agent:8080/auth;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location /metrics {
        proxy_pass http://kalyx-lb-agent:8080/metrics;
    }
}
EOF
  if [[ "${cert_available}" != "1" ]]; then
    return 0
  fi
  cat >> "${lb_conf_file}" <<EOF

server {
    listen 443 ssl;
    http2 on;
    server_name ${domain};

    ssl_certificate /etc/letsencrypt/live/${domain}/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/${domain}/privkey.pem;

    client_max_body_size 10m;
${path_redirect_guard}
${country_guard}

    location /live/ {
        auth_request /_auth;
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location /movie/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location /series/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location ^~ /__direct_media__/ {
        internal;
        alias /;
        sendfile on;
        aio threads;
        tcp_nopush on;
        open_file_cache max=1000 inactive=20s;
        open_file_cache_valid 30s;
        open_file_cache_min_uses 2;
        open_file_cache_errors on;
    }

    location /cluster-live/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location = /_auth {
        internal;
        proxy_pass_request_body off;
        proxy_set_header Content-Length "";
        proxy_set_header X-Original-URI \$request_uri;
        proxy_pass http://kalyx-lb-agent:8080/auth;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location /metrics {
        proxy_pass http://kalyx-lb-agent:8080/metrics;
    }
}
EOF
}

render_lb_conf_http() {
  local domain="$1"
  local lb_conf_file="${ROOT_DIR}/deploy/nginx/lb.conf"
  local include_acme="$2"
  local country_guard
  local path_redirect_guard
  country_guard="$(gateway_country_guard_lines)"
  path_redirect_guard="$(gateway_path_redirect_lines)"
  cat >> "${lb_conf_file}" <<EOF
server {
    listen 80;
    server_name ${domain};

EOF
  if [[ "${include_acme}" == "1" ]]; then
    cat >> "${lb_conf_file}" <<EOF
    location /.well-known/acme-challenge/ { root /var/www/certbot; }
EOF
  fi
  cat >> "${lb_conf_file}" <<EOF

    client_max_body_size 10m;
${path_redirect_guard}
${country_guard}

    location /live/ {
        auth_request /_auth;
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location /movie/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location /series/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }

    location ^~ /__direct_media__/ {
        internal;
        alias /;
        sendfile on;
        aio threads;
        tcp_nopush on;
        open_file_cache max=1000 inactive=20s;
        open_file_cache_valid 30s;
        open_file_cache_min_uses 2;
        open_file_cache_errors on;
    }

    location /cluster-live/ {
        proxy_pass http://kalyx-lb-agent:8080;
        proxy_http_version 1.1;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_max_temp_file_size 0;
        proxy_read_timeout 24h;
        send_timeout 24h;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location = /_auth {
        internal;
        proxy_pass_request_body off;
        proxy_set_header Content-Length "";
        proxy_set_header X-Original-URI \$request_uri;
        proxy_pass http://kalyx-lb-agent:8080/auth;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location /metrics {
        proxy_pass http://kalyx-lb-agent:8080/metrics;
    }
}
EOF
}

build_lb_domain_list() {
  local primary="$1"
  local aliases_raw="$2"
  local seen="|"
  local out=()
  add_domain_item() {
    local d
    d="$(normalize_dns_host "${1:-}")"
    if [[ -z "${d}" || "${d}" == "_" ]]; then
      return
    fi
    if [[ "${seen}" == *"|${d}|"* ]]; then
      return
    fi
    seen="${seen}${d}|"
    out+=("${d}")
  }
  add_domain_item "${primary}"
  local normalized="${aliases_raw//,/ }"
  for item in ${normalized}; do
    add_domain_item "${item}"
  done
  if [[ ${#out[@]} -eq 0 ]]; then
    out=("_")
  fi
  printf '%s\n' "${out[@]}"
}

build_main_domain_list() {
  local primary="$1"
  local aliases_raw="$2"
  local ui_domain="$3"
  local ui_norm
  ui_norm="$(to_lower "$(echo "${ui_domain:-}" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')")"
  mapfile -t all_domains < <(build_lb_domain_list "${primary}" "${aliases_raw}")
  local filtered=()
  local d
  local primary_norm
  primary_norm="$(to_lower "$(echo "${primary:-}" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')")"
  for d in "${all_domains[@]}"; do
    if [[ -n "${ui_norm}" && "${d}" == "${ui_norm}" ]]; then
      continue
    fi
    filtered+=("${d}")
  done
  if [[ ${#filtered[@]} -eq 0 ]]; then
    if [[ -n "${primary_norm}" && "${primary_norm}" != "_" ]]; then
      filtered=("${primary_norm}")
    else
      filtered=("_")
    fi
  fi
  printf '%s\n' "${filtered[@]}"
}

append_main_stream_http_server() {
  local stream_domain="$1"
  local country_guard
  local path_redirect_guard
  country_guard="$(gateway_country_guard_lines)"
  path_redirect_guard="$(gateway_path_redirect_lines)"
  cat >> "${CONF_FILE}" <<EOF

server {
    listen 80;
    server_name ${stream_domain};
    resolver 127.0.0.11 ipv6=off valid=10s;
    set \$api_upstream http://kalyx-api:8080;

    location /.well-known/acme-challenge/ { root /var/www/certbot; }
    client_max_body_size 10m;
${path_redirect_guard}
${country_guard}
    location = /_gateway_auth {
        internal;
        client_max_body_size 512m;
        proxy_pass \$api_upstream/api/internal/security/authz;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
        proxy_set_header X-Original-URI \$request_uri;
        proxy_set_header X-Original-Method \$request_method;
        proxy_set_header User-Agent \$http_user_agent;
        proxy_set_header Content-Length "";
        proxy_pass_request_body off;
    }
    location = /api/internal/security/authz { return 404; }

    location = /player_api.php { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location = /panel_api.php { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location = /get.php { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location = /get_xtream.php { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location = /xmltv.php { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location /info-channel-logo/ { proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location /p/ { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    MAIN_LOCAL_DELIVERY_PLACEHOLDER
    location ~ ^/[^/]+\.[^/]+\.[^/]+/[0-9]+\.(m3u8|ts)$ { proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location /live/ { proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location ~ ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ { rewrite ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ /live/\$1/\$2/\$3\$4 break; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location /movie/ { proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location /series/ { proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
}
EOF
}

append_main_stream_ssl_server() {
  local stream_domain="$1"
  local country_guard
  local path_redirect_guard
  country_guard="$(gateway_country_guard_lines)"
  path_redirect_guard="$(gateway_path_redirect_lines)"
  cat >> "${CONF_FILE}" <<EOF

server {
    listen 443 ssl;
    http2 on;
    server_name ${stream_domain};
    resolver 127.0.0.11 ipv6=off valid=10s;
    set \$api_upstream http://kalyx-api:8080;

    ssl_certificate /etc/letsencrypt/live/${stream_domain}/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/${stream_domain}/privkey.pem;

    client_max_body_size 10m;
${path_redirect_guard}
${country_guard}
    location = /_gateway_auth {
        internal;
        client_max_body_size 512m;
        proxy_pass \$api_upstream/api/internal/security/authz;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
        proxy_set_header X-Original-URI \$request_uri;
        proxy_set_header X-Original-Method \$request_method;
        proxy_set_header User-Agent \$http_user_agent;
        proxy_set_header Content-Length "";
        proxy_pass_request_body off;
    }
    location = /api/internal/security/authz { return 404; }

    location = /player_api.php { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location = /panel_api.php { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location = /get.php { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location = /get_xtream.php { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location = /xmltv.php { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location /info-channel-logo/ { proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location /p/ { auth_request /_gateway_auth; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    MAIN_LOCAL_DELIVERY_PLACEHOLDER
    location ~ ^/[^/]+\.[^/]+\.[^/]+/[0-9]+\.(m3u8|ts)$ { proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location /live/ { proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location ~ ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ { rewrite ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ /live/\$1/\$2/\$3\$4 break; proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location /movie/ { proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
    location /series/ { proxy_pass \$api_upstream; proxy_http_version 1.1; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$kalyx_real_ip; proxy_set_header X-Forwarded-For \$kalyx_forwarded_for; proxy_set_header X-Forwarded-Proto \$scheme; }
}
EOF
}

render_main_conf_ssl() {
  local stream_domain="$1"
  local ui_domain="$2"
  local ui_cert_domain="$3"
  local allowlist
  local geoip_lines
  local country_guard
  local path_redirect_guard
  allowlist="$(nginx_allowlist_lines)"
  geoip_lines="$(gateway_country_geoip_lines)"
  country_guard="$(gateway_country_guard_lines)"
  path_redirect_guard="$(gateway_path_redirect_lines)"
  cat > "${CONF_FILE}" <<EOF
${geoip_lines}
limit_req_zone \$binary_remote_addr zone=api_auth:10m rate=10r/s;
limit_req_zone \$binary_remote_addr zone=playlist_req:10m rate=20r/s;
limit_req_zone \$binary_remote_addr zone=playback_req:10m rate=40r/s;
limit_conn_zone \$binary_remote_addr zone=per_ip_conn:10m;
map \$http_x_real_ip \$kalyx_real_ip {
    default \$http_x_real_ip;
    ""      \$remote_addr;
}
map \$http_x_forwarded_for \$kalyx_forwarded_for {
    default "\$http_x_forwarded_for, \$remote_addr";
    ""      "\$remote_addr";
}

server {
    listen 9080 default_server;
    server_name _;
    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
        default_type text/plain;
    }
    location / { return 404; }
}

server {
    listen 80;
    server_name ${stream_domain};
    resolver 127.0.0.11 ipv6=off valid=10s;
    set \$api_upstream http://kalyx-api:8080;

    location /.well-known/acme-challenge/ { root /var/www/certbot; }
    client_max_body_size 10m;
${path_redirect_guard}
${country_guard}
    location = /_gateway_auth {
        internal;
        client_max_body_size 512m;
        proxy_pass \$api_upstream/api/internal/security/authz;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
        proxy_set_header X-Original-URI \$request_uri;
        proxy_set_header X-Original-Method \$request_method;
        proxy_set_header User-Agent \$http_user_agent;
        proxy_set_header Content-Length "";
        proxy_pass_request_body off;
    }
    location = /api/internal/security/authz { return 404; }

    # Streaming endpoints (HTTP). Keep HTTP playlists/live on HTTP; do not 301 to HTTPS.
    location = /player_api.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }
    location = /panel_api.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }
    location = /get.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }
    location = /get_xtream.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }
    location = /xmltv.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }
    location /info-channel-logo/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }
    location /p/ {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }
    MAIN_LOCAL_DELIVERY_PLACEHOLDER
    location ~ ^/[^/]+\.[^/]+\.[^/]+/[0-9]+\.(m3u8|ts)$ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }
    location /live/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Client-Port \$remote_port;
    }
    location ~ ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ {
        rewrite ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ /live/\$1/\$2/\$3\$4 break;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /movie/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /series/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
}

server {
    listen 443 ssl;
    http2 on;
    server_name ${stream_domain};
    resolver 127.0.0.11 ipv6=off valid=10s;
    set \$api_upstream http://kalyx-api:8080;

    ssl_certificate /etc/letsencrypt/live/${stream_domain}/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/${stream_domain}/privkey.pem;

    client_max_body_size 10m;
${path_redirect_guard}
${country_guard}
    location = /_gateway_auth {
        internal;
        client_max_body_size 512m;
        proxy_pass \$api_upstream/api/internal/security/authz;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Original-URI \$request_uri;
        proxy_set_header X-Original-Method \$request_method;
        proxy_set_header User-Agent \$http_user_agent;
        proxy_set_header Content-Length "";
        proxy_pass_request_body off;
    }
    location = /api/internal/security/authz { return 404; }

    # Streaming endpoints (HTTPS)
    location = /player_api.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location = /panel_api.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location = /get.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location = /get_xtream.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location = /xmltv.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /info-channel-logo/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /p/ {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    MAIN_LOCAL_DELIVERY_PLACEHOLDER
    location ~ ^/[^/]+\.[^/]+\.[^/]+/[0-9]+\.(m3u8|ts)$ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /live/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location ~ ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ {
        rewrite ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ /live/\$1/\$2/\$3\$4 break;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /movie/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /series/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
}

server {
    listen 8443 ssl;
    http2 on;
    server_name ${ui_domain};
    resolver 127.0.0.11 ipv6=off valid=10s;
    set \$api_upstream http://kalyx-api:8080;
    set \$ui_upstream http://kalyx-ui:80;

    ssl_certificate /etc/letsencrypt/live/${ui_cert_domain}/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/${ui_cert_domain}/privkey.pem;

    client_max_body_size 10m;
    if (\$host != ${ui_domain}) { return 421; }
${allowlist}

    location = /_gateway_auth {
        internal;
        client_max_body_size 512m;
        proxy_pass \$api_upstream/api/internal/security/authz;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Original-URI \$request_uri;
        proxy_set_header X-Original-Method \$request_method;
        proxy_set_header User-Agent \$http_user_agent;
        proxy_set_header Content-Length "";
        proxy_pass_request_body off;
    }
    location = /api/internal/security/authz { return 404; }

    # UI + Admin/API only on UI port
    location = /healthz { proxy_pass \$api_upstream; }
    location = /metrics { proxy_pass \$api_upstream; }
    location = /api/internal/ip-pool/rotate {
        auth_basic off;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header Authorization \$http_authorization;
        proxy_set_header X-Kalyx-Rotate-Token \$http_x_kalyx_rotate_token;
    }
    location = /api/internal/dns-pool/rotate {
        auth_basic off;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header Authorization \$http_authorization;
        proxy_set_header X-Kalyx-Rotate-Token \$http_x_kalyx_rotate_token;
    }
    location = /api/internal/security/lb-authz {
        auth_basic off;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header Authorization \$http_authorization;
    }
    location /api/admin/tools/import-db/ {
        auth_request /_gateway_auth;
        client_max_body_size 512m;
        proxy_read_timeout 600s;
        proxy_send_timeout 600s;
        proxy_request_buffering off;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header Authorization \$http_authorization;
    }
    location /api/ {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /          { auth_request /_gateway_auth; proxy_pass \$ui_upstream; }
}
EOF
}

render_main_conf_http() {
  local stream_domain="$1"
  local ui_domain="$2"
  local allowlist
  local geoip_lines
  local country_guard
  local path_redirect_guard
  allowlist="$(nginx_allowlist_lines)"
  geoip_lines="$(gateway_country_geoip_lines)"
  country_guard="$(gateway_country_guard_lines)"
  path_redirect_guard="$(gateway_path_redirect_lines)"
  cat > "${CONF_FILE}" <<EOF
${geoip_lines}
limit_req_zone \$binary_remote_addr zone=api_auth:10m rate=10r/s;
limit_req_zone \$binary_remote_addr zone=playlist_req:10m rate=20r/s;
limit_req_zone \$binary_remote_addr zone=playback_req:10m rate=40r/s;
limit_conn_zone \$binary_remote_addr zone=per_ip_conn:10m;
map \$http_x_real_ip \$kalyx_real_ip {
    default \$http_x_real_ip;
    ""      \$remote_addr;
}
map \$http_x_forwarded_for \$kalyx_forwarded_for {
    default "\$http_x_forwarded_for, \$remote_addr";
    ""      "\$remote_addr";
}

server {
    listen 9080 default_server;
    server_name _;
    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
        default_type text/plain;
    }
    location / { return 404; }
}

server {
    listen 80;
    server_name ${stream_domain};
    resolver 127.0.0.11 ipv6=off valid=10s;
    set \$api_upstream http://kalyx-api:8080;

    location /.well-known/acme-challenge/ { root /var/www/certbot; }
    client_max_body_size 10m;
${path_redirect_guard}
${country_guard}
    location = /_gateway_auth {
        internal;
        client_max_body_size 512m;
        proxy_pass \$api_upstream/api/internal/security/authz;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Original-URI \$request_uri;
        proxy_set_header X-Original-Method \$request_method;
        proxy_set_header User-Agent \$http_user_agent;
        proxy_set_header Content-Length "";
        proxy_pass_request_body off;
    }
    location = /api/internal/security/authz { return 404; }

    # Streaming endpoints only on streaming port(s)
    location = /player_api.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location = /panel_api.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location = /get.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location = /get_xtream.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location = /xmltv.php {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /info-channel-logo/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /p/ {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    MAIN_LOCAL_DELIVERY_PLACEHOLDER
    location ~ ^/[^/]+\.[^/]+\.[^/]+/[0-9]+\.(m3u8|ts)$ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /live/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location ~ ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ {
        rewrite ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ /live/\$1/\$2/\$3\$4 break;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /movie/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /series/ {
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
}

server {
    listen 8443;
    server_name ${ui_domain};
    resolver 127.0.0.11 ipv6=off valid=10s;
    set \$api_upstream http://kalyx-api:8080;
    set \$ui_upstream http://kalyx-ui:80;

    client_max_body_size 10m;
    if (\$host != ${ui_domain}) { return 421; }
${allowlist}

    location = /_gateway_auth {
        internal;
        client_max_body_size 512m;
        proxy_pass \$api_upstream/api/internal/security/authz;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header X-Original-URI \$request_uri;
        proxy_set_header X-Original-Method \$request_method;
        proxy_set_header User-Agent \$http_user_agent;
        proxy_set_header Content-Length "";
        proxy_pass_request_body off;
    }
    location = /api/internal/security/authz { return 404; }

    location = /healthz { proxy_pass \$api_upstream; }
    location = /metrics { proxy_pass \$api_upstream; }
    location = /api/internal/ip-pool/rotate {
        auth_basic off;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header Authorization \$http_authorization;
        proxy_set_header X-Kalyx-Rotate-Token \$http_x_kalyx_rotate_token;
    }
    location = /api/internal/dns-pool/rotate {
        auth_basic off;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header Authorization \$http_authorization;
        proxy_set_header X-Kalyx-Rotate-Token \$http_x_kalyx_rotate_token;
    }
    location = /api/internal/security/lb-authz {
        auth_basic off;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header Authorization \$http_authorization;
    }
    location /api/admin/tools/import-db/ {
        auth_request /_gateway_auth;
        client_max_body_size 512m;
        proxy_read_timeout 600s;
        proxy_send_timeout 600s;
        proxy_request_buffering off;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_set_header Authorization \$http_authorization;
    }
    location /api/ {
        auth_request /_gateway_auth;
        proxy_pass \$api_upstream;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$kalyx_real_ip;
        proxy_set_header X-Forwarded-For \$kalyx_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
    location /          { auth_request /_gateway_auth; proxy_pass \$ui_upstream; }
}
EOF
}

main() {
  require_env_file
  load_env_values
  detect_compose_bin
  ensure_dirs
  local mode
  mode="$(detect_mode)"

  if [[ "${mode}" == "lb" ]]; then
    local lb_domain="${PUBLIC_DOMAIN}"
    if [[ -z "${lb_domain}" ]]; then
      lb_domain="_"
    fi
    mapfile -t lb_domains < <(build_lb_domain_list "${lb_domain}" "${LB_DNS_ALIASES}")
    : > "${ROOT_DIR}/deploy/nginx/lb.conf"
    gateway_country_geoip_lines >> "${ROOT_DIR}/deploy/nginx/lb.conf"
    cat >> "${ROOT_DIR}/deploy/nginx/lb.conf" <<'EOF'
server {
    listen 9080 default_server;
    server_name _;
    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
        default_type text/plain;
    }
    location / { return 404; }
}
EOF
    if is_ssl_enabled; then
      local has_ssl_domain=0
      local d
      for d in "${lb_domains[@]}"; do
        restore_certs_if_missing "${d}"
      done
      for d in "${lb_domains[@]}"; do
        if ssl_cert_available "${d}"; then
          has_ssl_domain=1
          render_lb_conf_ssl "${d}" "1" "1"
        else
          echo "LB SSL enabled but certificate missing for ${d}; serving HTTP-only for this host." >&2
          render_lb_conf_http "${d}" "1"
        fi
      done
      if [[ "${has_ssl_domain}" != "1" ]]; then
        echo "LB SSL enabled but no certificate available for configured domains; serving HTTP-only." >&2
      fi
    else
      local d
      for d in "${lb_domains[@]}"; do
        render_lb_conf_http "${d}" "0"
      done
    fi
    if is_render_only_reconcile; then
      echo "LB reconcile render-only complete"
      return 0
    fi
    if is_quick_reconcile; then
      prepare_lb_compose_up
      if docker ps -a --format '{{.Names}}' | grep -qx 'kalyx-lb-nginx'; then
        if [[ "$(docker inspect -f '{{.State.Running}}' kalyx-lb-nginx 2>/dev/null || echo false)" == "true" ]]; then
          if docker exec kalyx-lb-nginx sh -lc 'nginx -t && nginx -s reload' >/dev/null 2>&1; then
            start_lb_presence_sidecar --ensure
          else
            safe_recreate_named_service kalyx-lb-nginx -f docker-compose.lb.yml up -d --remove-orphans nginx
            start_lb_presence_sidecar
          fi
        else
          safe_recreate_named_service kalyx-lb-nginx -f docker-compose.lb.yml up -d --remove-orphans nginx
          start_lb_presence_sidecar
        fi
      else
        compose_run -f docker-compose.lb.yml up -d --remove-orphans nginx
        start_lb_presence_sidecar
      fi
    else
      prepare_lb_compose_up
      if [[ "${SKIP_LB_IMAGE_BUILD:-0}" == "1" ]]; then
        echo "SKIP_LB_IMAGE_BUILD=1: restart existing images, do not rebuild from incomplete source"
        compose_run -f docker-compose.lb.yml up -d --remove-orphans redis kalyx-lb-agent kalyx-stream-monitor ffmpeg-placeholder
        safe_recreate_named_service kalyx-lb-nginx -f docker-compose.lb.yml up -d --remove-orphans nginx
        start_lb_presence_sidecar
      else
        build_lb_images
        compose_run -f docker-compose.lb.yml up -d --no-build --remove-orphans redis kalyx-lb-agent kalyx-stream-monitor ffmpeg-placeholder
        safe_recreate_named_service kalyx-lb-nginx -f docker-compose.lb.yml up -d --no-build --remove-orphans --force-recreate nginx
        start_lb_presence_sidecar
      fi
    fi
    ensure_lb_ffmpeg_executable
    wait_for_lb_upstreams
    bash "${ROOT_DIR}/scripts/install-lb-stack-watchdog.sh" || echo "LB stack watchdog install skipped" >&2
    echo "LB reconcile complete"
    return 0
  fi

  upsert_env_value LB_NODE_NAME "MAIN"
  upsert_env_value MAIN_HEARTBEAT_URL "http://kalyx-api:8080/api/internal/nodes/heartbeat"
  upsert_env_value MAIN_HEARTBEAT_URLS "http://kalyx-api:8080/api/internal/nodes/heartbeat"
  upsert_env_value SESSION_MANAGER_URL "http://kalyx-session-manager:8091/internal/sessions"
  upsert_env_value MAIN_LB_REVOKE_URL "http://kalyx-lb-agent:8080/internal/revoke"

  local stream_domain="${PUBLIC_DOMAIN}"
  if [[ -z "${stream_domain}" ]]; then
    stream_domain="_"
  fi
  local ui_domain="${MAIN_UI_DNS}"
  if [[ -z "${ui_domain}" ]]; then
    ui_domain="${stream_domain}"
  fi
  mapfile -t main_domains < <(build_main_domain_list "${stream_domain}" "${MAIN_DNS_ALIASES}" "${ui_domain}")
  local primary_stream_domain="${stream_domain}"
  if [[ ${#main_domains[@]} -gt 0 ]]; then
    primary_stream_domain="${main_domains[0]}"
  fi

  if is_ssl_enabled; then
    local d
    for d in "${main_domains[@]}"; do
      restore_certs_if_missing "${d}"
    done
    if [[ "${ui_domain}" != "${primary_stream_domain}" ]]; then
      restore_certs_if_missing "${ui_domain}"
      if ! ssl_cert_available "${ui_domain}"; then
        repair_letsencrypt_live_links "${ui_domain}" || true
      fi
    fi
    if ssl_cert_available "${primary_stream_domain}"; then
      local ui_cert_domain="${ui_domain}"
      if ! ssl_cert_available "${ui_domain}"; then
        echo "MAIN UI certificate missing/unreadable for ${ui_domain}." >&2
        if [[ "${ui_domain}" == "${primary_stream_domain}" ]]; then
          ui_cert_domain="${primary_stream_domain}"
        else
          # Never bind UI port to the stream certificate when DNS differs
          # (browser ERR_CERT_COMMON_NAME_INVALID, e.g. panel vs k2026.eu).
          echo "Refusing stream-cert fallback on UI port for ${ui_domain}." >&2
          if ! repair_letsencrypt_live_links "${ui_domain}"; then
            echo "Could not repair live links for ${ui_domain}. Check deploy/letsencrypt/live/${ui_domain}" >&2
            exit 1
          fi
          ui_cert_domain="${ui_domain}"
        fi
      fi
      render_main_conf_ssl "${primary_stream_domain}" "${ui_domain}" "${ui_cert_domain}"
    else
      echo "MAIN SSL enabled but certificate missing for ${primary_stream_domain}; falling back to HTTP nginx config." >&2
      render_main_conf_http "${primary_stream_domain}" "${ui_domain}"
    fi
    local extra_domain
    for extra_domain in "${main_domains[@]}"; do
      if [[ "${extra_domain}" == "${primary_stream_domain}" ]]; then
        continue
      fi
      append_main_stream_http_server "${extra_domain}"
      if ssl_cert_available "${extra_domain}"; then
        append_main_stream_ssl_server "${extra_domain}"
      else
        echo "MAIN stream alias ${extra_domain} has no cert; serving HTTP-only for this host." >&2
      fi
    done
  else
    render_main_conf_http "${primary_stream_domain}" "${ui_domain}"
    local extra_domain
    for extra_domain in "${main_domains[@]}"; do
      if [[ "${extra_domain}" == "${primary_stream_domain}" ]]; then
        continue
      fi
      append_main_stream_http_server "${extra_domain}"
    done
  fi

  inject_main_local_delivery_locations

  if is_render_only_reconcile; then
    echo "MAIN reconcile render-only complete"
    return 0
  fi

  if is_quick_reconcile; then
    prepare_main_compose_up
    compose_run up -d --remove-orphans kalyx-lb-agent kalyx-stream-monitor
    if docker ps -a --format '{{.Names}}' | grep -qx 'kalyx-nginx'; then
      if [[ "$(docker inspect -f '{{.State.Running}}' kalyx-nginx 2>/dev/null || echo false)" == "true" ]]; then
        docker exec kalyx-nginx sh -lc 'nginx -t && nginx -s reload' >/dev/null 2>&1 || \
          safe_recreate_named_service kalyx-nginx up -d --remove-orphans nginx
      else
        safe_recreate_named_service kalyx-nginx up -d --remove-orphans nginx
      fi
    else
      compose_run up -d --remove-orphans nginx
    fi
  else
    prepare_main_compose_up
    compose_run up -d --build --remove-orphans postgres redis kalyx-api kalyx-session-manager kalyx-worker kalyx-main-agent kalyx-lb-agent kalyx-stream-monitor kalyx-ui
    safe_recreate_named_service kalyx-nginx up -d --build --remove-orphans --force-recreate nginx
  fi
  wait_for_postgres_healthy
  wait_for_upstreams
  compose_run exec -T -u root kalyx-lb-agent sh -lc '
    if [ -f /opt/kalyx/bin/ffmpeg ]; then
      chmod 755 /opt/kalyx/bin/ffmpeg || true
    fi
  ' >/dev/null 2>&1 || true
  cleanup_stale_recreated_main_containers
  echo "MAIN reconcile complete"
}

main "$@"
