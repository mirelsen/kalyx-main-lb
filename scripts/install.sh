#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
ENV_FILE="${ROOT_DIR}/.env"
UI_LANG="ro"

green() { printf "\033[32m%s\033[0m\n" "$1"; }
yellow() { printf "\033[33m%s\033[0m\n" "$1"; }
red() { printf "\033[31m%s\033[0m\n" "$1"; }

t() {
  local ro="$1"
  local en="$2"
  if [[ "${UI_LANG}" == "en" ]]; then
    printf "%s" "${en}"
  else
    printf "%s" "${ro}"
  fi
}

select_language() {
  echo
  echo "Language / Limba:"
  echo "  1) Romana"
  echo "  2) English"
  local choice=""
  while [[ "${choice}" != "1" && "${choice}" != "2" ]]; do
    read -r -p "Optiune/Option [1/2]: " choice
  done
  if [[ "${choice}" == "2" ]]; then
    UI_LANG="en"
  else
    UI_LANG="ro"
  fi
}

require_cmd() {
  if ! command -v "$1" >/dev/null 2>&1; then
    red "$(t "Lipseste comanda necesara" "Missing required command"): $1"
    exit 1
  fi
}

random_secret() {
  local len="${1:-48}"
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -base64 96 | tr -d '\n/+=' | cut -c1-"${len}"
  else
    tr -dc 'A-Za-z0-9' </dev/urandom | head -c "${len}"
    echo
  fi
}

prompt_default() {
  local label="$1"
  local default="$2"
  local out=""
  read -r -p "${label} [${default}]: " out
  if [[ -z "${out}" ]]; then
    out="${default}"
  fi
  printf "%s" "${out}"
}

prompt_required() {
  local label="$1"
  local out=""
  while [[ -z "${out}" ]]; do
    read -r -p "${label}: " out
  done
  printf "%s" "${out}"
}

prompt_secret_or_generate() {
  local label="$1"
  local auto_gen="$2"
  local generated=""
  local out=""
  if [[ "${auto_gen}" == "y" ]]; then
    generated="$(random_secret 48)"
    read -r -p "${label} [ENTER = auto-generate]: " out
    if [[ -z "${out}" ]]; then
      out="${generated}"
    fi
  else
    while [[ -z "${out}" ]]; do
      read -r -p "${label}: " out
    done
  fi
  printf "%s" "${out}"
}

select_mode() {
  echo
  green "$(t "=== Kalyx installer interactiv ===" "=== Kalyx interactive installer ===")"
  echo "$(t "Alege modul de instalare:" "Choose installation mode:")"
  echo "  1) MAIN ($(t "control plane" "control plane"))"
  echo "  2) LB ($(t "nod de delivery" "delivery node"))"
  local choice=""
  while [[ "${choice}" != "1" && "${choice}" != "2" ]]; do
    read -r -p "$(t "Optiune" "Option") [1/2]: " choice
  done
  if [[ "${choice}" == "1" ]]; then
    printf "main"
  else
    printf "lb"
  fi
}

check_prereq() {
  require_cmd docker
  if docker compose version >/dev/null 2>&1; then
    COMPOSE_BIN=("docker" "compose")
  elif command -v docker-compose >/dev/null 2>&1; then
    COMPOSE_BIN=("docker-compose")
  else
    red "$(t "Nu exista docker compose instalat." "docker compose is not installed.")"
    exit 1
  fi
}

write_env_file_main() {
  local app_env="$1"
  local app_port="$2"
  local db_password="$3"
  local enc_key="$4"
  local jwt_sign_key="$5"
  local internal_api_token="$6"
  local admin_username="$7"
  local admin_password="$8"
  local lb_node_name="$9"
  local lb_public_ip="${10}"
  local lb_id="${11}"
  local heartbeat_url="${12}"
  local main_lb_revoke_url="${13}"
  local idle_timeout="${14}"
  local ffmpeg_bin="${15}"
  local ffmpeg_output_root="${16}"
  local stream_source_tpl="${17}"

  cat >"${ENV_FILE}" <<EOF
APP_ENV=${app_env}
APP_PORT=${app_port}
DATABASE_URL=postgres://kalyx:\${DB_PASSWORD}@postgres:5432/kalyx?sslmode=disable
REDIS_ADDR=redis:6379
ENC_KEY=${enc_key}
JWT_SIGN_KEY=${jwt_sign_key}
DB_PASSWORD=${db_password}
INTERNAL_API_TOKEN=${internal_api_token}

ADMIN_USERNAME=${admin_username}
ADMIN_PASSWORD=${admin_password}

LB_NODE_NAME=${lb_node_name}
LB_PUBLIC_IP=${lb_public_ip}
LB_ID=${lb_id}
MAIN_HEARTBEAT_URL=${heartbeat_url}
MAIN_LB_REVOKE_URL=${main_lb_revoke_url}
LB_IDLE_TIMEOUT_SEC=${idle_timeout}
FFMPEG_BIN=${ffmpeg_bin}
FFMPEG_OUTPUT_ROOT=${ffmpeg_output_root}
STREAM_SOURCE_TEMPLATE=${stream_source_tpl}
EOF
}

write_env_file_lb() {
  local app_env="$1"
  local app_port="$2"
  local redis_addr="$3"
  local jwt_sign_key="$4"
  local internal_api_token="$5"
  local lb_node_name="$6"
  local lb_public_ip="$7"
  local lb_id="$8"
  local heartbeat_url="$9"
  local idle_timeout="${10}"
  local ffmpeg_bin="${11}"
  local ffmpeg_output_root="${12}"
  local stream_source_tpl="${13}"

  cat >"${ENV_FILE}" <<EOF
APP_ENV=${app_env}
APP_PORT=${app_port}
DATABASE_URL=
REDIS_ADDR=${redis_addr}
ENC_KEY=
JWT_SIGN_KEY=${jwt_sign_key}
DB_PASSWORD=
INTERNAL_API_TOKEN=${internal_api_token}

ADMIN_USERNAME=admin
ADMIN_PASSWORD=

LB_NODE_NAME=${lb_node_name}
LB_PUBLIC_IP=${lb_public_ip}
LB_ID=${lb_id}
MAIN_HEARTBEAT_URL=${heartbeat_url}
MAIN_LB_REVOKE_URL=
LB_IDLE_TIMEOUT_SEC=${idle_timeout}
FFMPEG_BIN=${ffmpeg_bin}
FFMPEG_OUTPUT_ROOT=${ffmpeg_output_root}
STREAM_SOURCE_TEMPLATE=${stream_source_tpl}
EOF
}

main() {
  select_language
  check_prereq
  local mode
  mode="$(select_mode)"

  echo
  read -r -p "$(t "Vrei generare automata pentru parole/secrete?" "Auto-generate secure passwords/secrets?") [Y/n]: " auto_gen
  auto_gen="${auto_gen:-Y}"
  auto_gen="$(echo "${auto_gen}" | tr '[:upper:]' '[:lower:]')"
  if [[ "${auto_gen}" != "n" ]]; then
    auto_gen="y"
  fi

  if [[ -f "${ENV_FILE}" ]]; then
    yellow "$(t "Exista deja" "Already exists"): ${ENV_FILE}"
    read -r -p "$(t "Suprascriu fisierul .env?" "Overwrite .env file?") [y/N]: " overwrite
    overwrite="${overwrite:-N}"
    overwrite="$(echo "${overwrite}" | tr '[:upper:]' '[:lower:]')"
    if [[ "${overwrite}" != "y" ]]; then
      red "$(t "Anulat." "Cancelled.")"
      exit 1
    fi
  fi

  if [[ "${mode}" == "main" ]]; then
    green "$(t "Configurare MAIN..." "MAIN setup...")"
    app_env="$(prompt_default "APP_ENV ($(t "mediu" "environment"))" "production")"
    app_port="$(prompt_default "APP_PORT" "8080")"
    db_password="$(prompt_secret_or_generate "DB_PASSWORD" "${auto_gen}")"
    enc_key="$(prompt_secret_or_generate "ENC_KEY" "${auto_gen}")"
    jwt_sign_key="$(prompt_secret_or_generate "JWT_SIGN_KEY" "${auto_gen}")"
    internal_api_token="$(prompt_secret_or_generate "INTERNAL_API_TOKEN" "${auto_gen}")"
    admin_username="$(prompt_default "ADMIN_USERNAME" "admin")"
    admin_password="$(prompt_secret_or_generate "ADMIN_PASSWORD" "${auto_gen}")"
    lb_node_name="$(prompt_default "LB_NODE_NAME" "lb-1")"
    lb_public_ip="$(prompt_default "LB_PUBLIC_IP" "127.0.0.1")"
    lb_id="$(prompt_default "LB_ID" "lb-1")"
    heartbeat_url="$(prompt_default "MAIN_HEARTBEAT_URL" "http://kalyx-api:8080/api/internal/nodes/heartbeat")"
    main_lb_revoke_url="$(prompt_default "MAIN_LB_REVOKE_URL" "http://kalyx-lb-agent:8080/internal/revoke")"
    idle_timeout="$(prompt_default "LB_IDLE_TIMEOUT_SEC" "90")"
    ffmpeg_bin="$(prompt_default "FFMPEG_BIN" "ffmpeg")"
    ffmpeg_output_root="$(prompt_default "FFMPEG_OUTPUT_ROOT" "/tmp/kalyx-streams")"
    read -r -p "STREAM_SOURCE_TEMPLATE ($(t "ex:" "e.g.") udp://source/{stream_id}) []: " stream_source_tpl

    write_env_file_main \
      "${app_env}" "${app_port}" "${db_password}" "${enc_key}" "${jwt_sign_key}" \
      "${internal_api_token}" "${admin_username}" "${admin_password}" "${lb_node_name}" \
      "${lb_public_ip}" "${lb_id}" "${heartbeat_url}" "${main_lb_revoke_url}" \
      "${idle_timeout}" "${ffmpeg_bin}" "${ffmpeg_output_root}" "${stream_source_tpl}"

    green "$(t ".env generat pentru MAIN." ".env generated for MAIN.")"
    read -r -p "$(t "Pornesc acum stack MAIN" "Start MAIN stack now") (docker compose up -d --build)? [Y/n]: " start_main
    start_main="${start_main:-Y}"
    start_main="$(echo "${start_main}" | tr '[:upper:]' '[:lower:]')"
    if [[ "${start_main}" != "n" ]]; then
      (cd "${ROOT_DIR}" && "${COMPOSE_BIN[@]}" up -d --build)
      green "$(t "MAIN pornit." "MAIN started.")"
    fi
  else
    green "$(t "Configurare LB..." "LB setup...")"
    app_env="$(prompt_default "APP_ENV ($(t "mediu" "environment"))" "production")"
    app_port="$(prompt_default "APP_PORT" "8080")"
    redis_addr="$(prompt_default "REDIS_ADDR" "redis:6379")"
    jwt_sign_key="$(prompt_required "JWT_SIGN_KEY ($(t "trebuie sa fie acelasi ca pe MAIN" "must match MAIN"))")"
    internal_api_token="$(prompt_required "INTERNAL_API_TOKEN ($(t "trebuie sa fie acelasi ca pe MAIN" "must match MAIN"))")"
    lb_node_name="$(prompt_default "LB_NODE_NAME" "lb-1")"
    lb_public_ip="$(prompt_required "LB_PUBLIC_IP ($(t "IP public al acestui LB" "public IP of this LB"))")"
    lb_id="$(prompt_default "LB_ID" "${lb_node_name}")"
    heartbeat_url="$(prompt_required "MAIN_HEARTBEAT_URL ($(t "ex:" "e.g.") http://MAIN_IP:8080/api/internal/nodes/heartbeat)")"
    idle_timeout="$(prompt_default "LB_IDLE_TIMEOUT_SEC" "90")"
    ffmpeg_bin="$(prompt_default "FFMPEG_BIN" "ffmpeg")"
    ffmpeg_output_root="$(prompt_default "FFMPEG_OUTPUT_ROOT" "/tmp/kalyx-streams")"
    read -r -p "STREAM_SOURCE_TEMPLATE ($(t "ex:" "e.g.") udp://source/{stream_id}) []: " stream_source_tpl

    write_env_file_lb \
      "${app_env}" "${app_port}" "${redis_addr}" "${jwt_sign_key}" "${internal_api_token}" \
      "${lb_node_name}" "${lb_public_ip}" "${lb_id}" "${heartbeat_url}" "${idle_timeout}" \
      "${ffmpeg_bin}" "${ffmpeg_output_root}" "${stream_source_tpl}"

    green "$(t ".env generat pentru LB." ".env generated for LB.")"
    read -r -p "$(t "Pornesc acum stack LB" "Start LB stack now") (docker compose -f docker-compose.lb.yml up -d --build)? [Y/n]: " start_lb
    start_lb="${start_lb:-Y}"
    start_lb="$(echo "${start_lb}" | tr '[:upper:]' '[:lower:]')"
    if [[ "${start_lb}" != "n" ]]; then
      (cd "${ROOT_DIR}" && "${COMPOSE_BIN[@]}" -f docker-compose.lb.yml up -d --build)
      green "$(t "LB pornit." "LB started.")"
    fi
  fi

  echo
  green "$(t "Instalare interactiva finalizata." "Interactive installation completed.")"
  yellow "$(t "Recomandat: salveaza .env intr-un vault securizat." "Recommended: store .env in a secure vault.")"
}

main "$@"
