#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
ENV_FILE="${ROOT_DIR}/.env"
UI_LANG="ro"
COMPOSE_BIN=()
SELECTED_MODE=""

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

install_docker_if_missing() {
  if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    green "$(t "Docker este deja instalat. Sar peste pasul de instalare Docker." "Docker is already installed. Skipping Docker installation step.")"
    return 0
  fi

  yellow "$(t "Docker nu este instalat." "Docker is not installed.")"
  read -r -p "$(t "Vrei sa instalez automat Docker + Docker Compose plugin?" "Install Docker + Docker Compose plugin automatically?") [Y/n]: " install_docker
  install_docker="${install_docker:-Y}"
  install_docker="$(to_lower "${install_docker}")"
  if [[ "${install_docker}" == "n" ]]; then
    red "$(t "Instalare oprita: Docker este necesar." "Installation stopped: Docker is required.")"
    exit 1
  fi

  if command -v apt-get >/dev/null 2>&1; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y ca-certificates curl gnupg lsb-release
    install -m 0755 -d /etc/apt/keyrings

    if [[ ! -f /etc/apt/keyrings/docker.gpg ]]; then
      curl -fsSL https://download.docker.com/linux/ubuntu/gpg | gpg --dearmor -o /etc/apt/keyrings/docker.gpg
      chmod a+r /etc/apt/keyrings/docker.gpg
    fi

    local codename=""
    codename="$(. /etc/os-release && echo "${VERSION_CODENAME:-}")"
    if [[ -z "${codename}" ]]; then
      red "$(t "Nu pot detecta codename-ul distro pentru repo Docker." "Cannot detect distro codename for Docker repo.")"
      exit 1
    fi

    echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/ubuntu ${codename} stable" > /etc/apt/sources.list.d/docker.list
    apt-get update
    apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
    systemctl enable --now docker || true
  else
    red "$(t "Instalare automata Docker suportata momentan doar pe sisteme cu apt (Ubuntu/Debian)." "Automatic Docker install is currently supported only on apt-based systems (Ubuntu/Debian).")"
    exit 1
  fi

  if ! command -v docker >/dev/null 2>&1; then
    red "$(t "Docker nu s-a instalat corect." "Docker installation failed.")"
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

save_env_report() {
  local mode="$1"
  local ts
  ts="$(date +%Y%m%d_%H%M%S)"
  local out_dir="/root"
  if [[ ! -w "${out_dir}" ]]; then
    out_dir="${HOME}"
  fi
  local report_file="${out_dir}/kalyx_install_${mode}_${ts}.txt"

  {
    echo "Kalyx install report"
    echo "mode=${mode}"
    echo "generated_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo
    echo "=== .env ==="
    cat "${ENV_FILE}"
  } > "${report_file}"

  chmod 600 "${report_file}" || true
  green "$(t "Fisierul cu parametri a fost salvat in" "Parameters file saved to"): ${report_file}"
}

to_lower() {
  echo "$1" | tr '[:upper:]' '[:lower:]'
}

normalize_dns_host() {
  local d
  d="$(to_lower "$(echo "${1:-}" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')")"
  d="${d#http://}"
  d="${d#https://}"
  d="${d%%/*}"
  d="${d%%\?*}"
  echo "${d}"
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

read_env_quick() {
  local key="$1"
  if [[ ! -f "${ENV_FILE}" ]]; then
    printf ""
    return 0
  fi
  awk -F= -v k="${key}" '
    $0 ~ "^[[:space:]]*" k "[[:space:]]*=" {
      line=$0
      sub(/^[[:space:]]*[^=]+=[[:space:]]*/, "", line)
      sub(/\r$/, "", line)
      if (line ~ /^".*"$/) { line = substr(line, 2, length(line) - 2) }
      print line
      exit
    }
  ' "${ENV_FILE}"
}

nginx_allowlist_lines() {
  # UI_WHITELIST: comma-separated list of IP/CIDR entries.
  # Empty: allow all (no deny rules).
  local raw
  raw="$(read_env_quick "UI_WHITELIST")"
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

is_github_ssh_repo_url() {
  local url="$1"
  # Typical SSH formats:
  # - git@github.com:owner/repo.git
  # - ssh://git@github.com/owner/repo.git
  [[ "${url}" == git@github.com:* ]] || [[ "${url}" == ssh://git@github.com/* ]]
}

ensure_cmd_or_install_apt() {
  local cmd="$1"
  local apt_pkg="$2"
  if command -v "${cmd}" >/dev/null 2>&1; then
    return 0
  fi
  if command -v apt-get >/dev/null 2>&1; then
    yellow "$(t "Instalez pachetul lipsa" "Installing missing package"): ${apt_pkg}"
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y "${apt_pkg}"
    return 0
  fi
  red "$(t "Lipseste comanda necesara" "Missing required command"): ${cmd}"
  exit 1
}

ensure_github_ssh_key_if_needed() {
  local repo_url="$1"
  if ! is_github_ssh_repo_url "${repo_url}"; then
    return 0
  fi

  ensure_cmd_or_install_apt "ssh" "openssh-client"
  ensure_cmd_or_install_apt "ssh-keygen" "openssh-client"

  local key_file="${HOME}/.ssh/id_ed25519"
  local pub_file="${key_file}.pub"

  mkdir -p "${HOME}/.ssh"
  chmod 700 "${HOME}/.ssh" || true

  if [[ ! -f "${key_file}" || ! -f "${pub_file}" ]]; then
    echo
    yellow "$(t "Nu exista cheie SSH pe acest server pentru GitHub." "No SSH key found on this server for GitHub.")"
    green "$(t "Generez automat o cheie ed25519 (fara parola)..." "Generating an ed25519 key (no passphrase)...")"
    ssh-keygen -t ed25519 -C "kalyx@$(hostname)" -f "${key_file}" -N ""
  fi

  echo
  yellow "$(t "Adauga aceasta cheie publica in GitHub -> Settings -> SSH and GPG keys." "Add this public key in GitHub -> Settings -> SSH and GPG keys.")"
  echo "-----BEGIN GITHUB SSH PUBLIC KEY-----"
  cat "${pub_file}"
  echo "-----END GITHUB SSH PUBLIC KEY-----"
  echo
  read -r -p "$(t "Apasa ENTER dupa ce ai adaugat cheia in GitHub." "Press ENTER after you added the key in GitHub.")" _

  # Best-effort connectivity check; don't hard-fail because some environments block outbound 22.
  ssh -o StrictHostKeyChecking=accept-new -o BatchMode=yes -T git@github.com >/dev/null 2>&1 || true
}

bootstrap_repo_if_missing() {
  # This installer normally lives inside the repo. On a fresh server, users often
  # download/copy only this script first. If repo files are missing, clone into
  # a stable folder and re-exec the installer from there.
  if [[ -f "${ROOT_DIR}/docker-compose.yml" && -f "${ROOT_DIR}/scripts/reconcile.sh" ]]; then
    return 0
  fi

  echo
  yellow "$(t "Nu gasesc repo-ul Kalyx in folderul curent al scriptului." "Kalyx repo not found next to this script.")"
  yellow "$(t "O sa creez automat folderul si o sa fac git clone, apoi continui instalarea." "I will auto-create the folder and git clone, then continue installation.")"

  local install_dir
  install_dir="$(prompt_default "$(t "Folder instalare" "Install folder")" "${HOME}/kalyx")"

  local repo_url
  repo_url="$(prompt_default "$(t "Git repo URL (recomandat SSH pentru repo privat)" "Git repo URL (SSH recommended for private repo)")" "git@github.com:mirelsen/kalyx.git")"

  mkdir -p "${install_dir}"

  if command -v git >/dev/null 2>&1; then
    true
  else
    if command -v apt-get >/dev/null 2>&1; then
      yellow "$(t "Instalez git (lipseste)..." "Installing git (missing)...")"
      export DEBIAN_FRONTEND=noninteractive
      apt-get update
      apt-get install -y git
    else
      red "$(t "Lipseste comanda necesara: git" "Missing required command: git")"
      exit 1
    fi
  fi

  ensure_github_ssh_key_if_needed "${repo_url}"

  if [[ -d "${install_dir}/.git" ]]; then
    yellow "$(t "Repo-ul exista deja, fac git pull." "Repo already exists, running git pull.")"
    (cd "${install_dir}" && git pull)
  else
    green "$(t "Clonez repo-ul..." "Cloning repo...")"
    git clone "${repo_url}" "${install_dir}"
  fi

  if [[ ! -f "${install_dir}/scripts/install.sh" ]]; then
    red "$(t "Nu gasesc scripts/install.sh in repo-ul clonat." "scripts/install.sh not found in cloned repo.")"
    exit 1
  fi

  green "$(t "Pornesc instalarea din repo." "Starting installer from repo.")"
  exec bash "${install_dir}/scripts/install.sh" "$@"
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
  green "$(t "=== Pas 1/4: Alege modul de instalare ===" "=== Step 1/4: Choose installation mode ===")"
  echo "$(t "Optiunea 1 = MAIN: instaleaza API + DB + Redis + Nginx + delivery local (poate rula streamuri)." "Option 1 = MAIN: installs API + DB + Redis + Nginx + local delivery (can run streams).")"
  echo "$(t "Optiunea 2 = LB: instaleaza doar nodul de delivery (LB agent + Nginx + Redis local)." "Option 2 = LB: installs only the delivery node (LB agent + Nginx + local Redis).")"
  echo "  1) MAIN"
  echo "  2) LB"
  local choice=""
  while [[ "${choice}" != "1" && "${choice}" != "2" ]]; do
    read -r -p "$(t "Optiune" "Option") [1/2]: " choice
  done
  if [[ "${choice}" == "1" ]]; then
    SELECTED_MODE="main"
  else
    SELECTED_MODE="lb"
  fi
}

check_prereq() {
  install_docker_if_missing
  if docker compose version >/dev/null 2>&1; then
    COMPOSE_BIN=("docker" "compose")
  elif command -v docker-compose >/dev/null 2>&1; then
    COMPOSE_BIN=("docker-compose")
  else
    red "$(t "Nu exista docker compose instalat." "docker compose is not installed.")"
    exit 1
  fi
}

load_env_for_compose() {
  # docker compose does variable substitution from the process environment.
  # Export DB_PASSWORD from .env to avoid "variable is not set" warnings.
  if [[ ! -f "${ENV_FILE}" ]]; then
    return 0
  fi
  local v=""
  v="$(awk -F= '/^[[:space:]]*DB_PASSWORD[[:space:]]*=/{sub(/^[^=]*=/,""); sub(/\r$/, ""); print; exit}' "${ENV_FILE}")"
  if [[ -n "${v}" ]]; then
    export DB_PASSWORD="${v}"
  fi
}

compose_in_root() {
  load_env_for_compose
  (cd "${ROOT_DIR}" && "${COMPOSE_BIN[@]}" "$@")
}

ensure_dirs() {
  mkdir -p "${ROOT_DIR}/deploy/letsencrypt"
  mkdir -p "${ROOT_DIR}/deploy/acme"
}

render_main_nginx_conf() {
  local domain="$1"
  local ssl_enabled="$2"
  local conf_file="${ROOT_DIR}/deploy/nginx/main.generated.conf"
  local allowlist
  allowlist="$(nginx_allowlist_lines)"

  if [[ "${ssl_enabled}" == "y" ]]; then
    cat >"${conf_file}" <<EOF
limit_req_zone \$binary_remote_addr zone=api_auth:10m rate=10r/s;
limit_req_zone \$binary_remote_addr zone=playlist_req:10m rate=20r/s;
limit_req_zone \$binary_remote_addr zone=playback_req:10m rate=40r/s;
limit_conn_zone \$binary_remote_addr zone=per_ip_conn:10m;

server {
    listen 80;
    server_name ${domain};

    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    # Streaming endpoints (HTTP)
    location = /player_api.php { limit_req zone=api_auth burst=20 nodelay; proxy_pass http://kalyx-api:8080; }
    location = /panel_api.php  { limit_req zone=api_auth burst=20 nodelay; proxy_pass http://kalyx-api:8080; }
    location = /get.php        { limit_req zone=api_auth burst=20 nodelay; proxy_pass http://kalyx-api:8080; }
    location = /xmltv.php      { limit_req zone=api_auth burst=20 nodelay; proxy_pass http://kalyx-api:8080; }
    location /p/               { limit_req zone=playlist_req burst=30 nodelay; proxy_pass http://kalyx-api:8080; }
    location ~ ^/[^/]+\.[^/]+\.[^/]+/[0-9]+\.m3u8$ { limit_req zone=playback_req burst=60 nodelay; limit_conn per_ip_conn 30; proxy_pass http://kalyx-api:8080; }
    location /live/            { limit_req zone=playback_req burst=60 nodelay; limit_conn per_ip_conn 30; proxy_pass http://kalyx-api:8080; }
    location ~ ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ { limit_req zone=playback_req burst=60 nodelay; limit_conn per_ip_conn 30; rewrite ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ /live/\$1/\$2/\$3\$4 break; proxy_pass http://kalyx-api:8080; }
    location /movie/           { limit_req zone=playback_req burst=60 nodelay; limit_conn per_ip_conn 30; proxy_pass http://kalyx-api:8080; }
    location /series/          { limit_req zone=playback_req burst=60 nodelay; limit_conn per_ip_conn 30; proxy_pass http://kalyx-api:8080; }
}

server {
    listen 443 ssl;
    http2 on;
    server_name ${domain};

    ssl_certificate /etc/letsencrypt/live/${domain}/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/${domain}/privkey.pem;

    client_max_body_size 10m;

    # Streaming endpoints (HTTPS)
    location = /player_api.php { limit_req zone=api_auth burst=20 nodelay; proxy_pass http://kalyx-api:8080; }
    location = /panel_api.php  { limit_req zone=api_auth burst=20 nodelay; proxy_pass http://kalyx-api:8080; }
    location = /get.php        { limit_req zone=api_auth burst=20 nodelay; proxy_pass http://kalyx-api:8080; }
    location = /xmltv.php      { limit_req zone=api_auth burst=20 nodelay; proxy_pass http://kalyx-api:8080; }
    location /p/               { limit_req zone=playlist_req burst=30 nodelay; proxy_pass http://kalyx-api:8080; }
    location ~ ^/[^/]+\.[^/]+\.[^/]+/[0-9]+\.m3u8$ { limit_req zone=playback_req burst=60 nodelay; limit_conn per_ip_conn 30; proxy_pass http://kalyx-api:8080; }
    location /live/            { limit_req zone=playback_req burst=60 nodelay; limit_conn per_ip_conn 30; proxy_pass http://kalyx-api:8080; }
    location ~ ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ { limit_req zone=playback_req burst=60 nodelay; limit_conn per_ip_conn 30; rewrite ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ /live/\$1/\$2/\$3\$4 break; proxy_pass http://kalyx-api:8080; }
    location /movie/           { limit_req zone=playback_req burst=60 nodelay; limit_conn per_ip_conn 30; proxy_pass http://kalyx-api:8080; }
    location /series/          { limit_req zone=playback_req burst=60 nodelay; limit_conn per_ip_conn 30; proxy_pass http://kalyx-api:8080; }
}

server {
    listen 8443 ssl;
    http2 on;
    server_name ${domain};

    ssl_certificate /etc/letsencrypt/live/${domain}/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/${domain}/privkey.pem;

    client_max_body_size 10m;
${allowlist}

    # UI + Admin/API only on UI port
    location = /healthz { proxy_pass http://kalyx-api:8080; }
    location = /metrics { proxy_pass http://kalyx-api:8080; }
    location /api/      { proxy_pass http://kalyx-api:8080; }
    location /          { proxy_pass http://kalyx-ui:80; }
}
EOF
  else
    cat >"${conf_file}" <<EOF
limit_req_zone \$binary_remote_addr zone=api_auth:10m rate=10r/s;
limit_req_zone \$binary_remote_addr zone=playlist_req:10m rate=20r/s;
limit_req_zone \$binary_remote_addr zone=playback_req:10m rate=40r/s;
limit_conn_zone \$binary_remote_addr zone=per_ip_conn:10m;

server {
    listen 80;
    server_name ${domain};

    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    client_max_body_size 10m;

    location = /player_api.php {
        limit_req zone=api_auth burst=20 nodelay;
        proxy_pass http://kalyx-api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location = /panel_api.php {
        limit_req zone=api_auth burst=20 nodelay;
        proxy_pass http://kalyx-api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location = /get.php {
        limit_req zone=api_auth burst=20 nodelay;
        proxy_pass http://kalyx-api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location = /xmltv.php {
        limit_req zone=api_auth burst=20 nodelay;
        proxy_pass http://kalyx-api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location /p/ {
        limit_req zone=playlist_req burst=30 nodelay;
        proxy_pass http://kalyx-api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location ~ ^/[^/]+\.[^/]+\.[^/]+/[0-9]+\.m3u8$ {
        limit_req zone=playback_req burst=60 nodelay;
        limit_conn per_ip_conn 30;
        proxy_pass http://kalyx-api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location /live/ {
        limit_req zone=playback_req burst=60 nodelay;
        limit_conn per_ip_conn 30;
        proxy_pass http://kalyx-api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location ~ ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ {
        limit_req zone=playback_req burst=60 nodelay;
        limit_conn per_ip_conn 30;
        rewrite ^/(?!live/|movie/|series/)([^/]+)/([^/]+)/([0-9]+)(\.[A-Za-z0-9]+)?$ /live/\$1/\$2/\$3\$4 break;
        proxy_pass http://kalyx-api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location /movie/ {
        limit_req zone=playback_req burst=60 nodelay;
        limit_conn per_ip_conn 30;
        proxy_pass http://kalyx-api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }

    location /series/ {
        limit_req zone=playback_req burst=60 nodelay;
        limit_conn per_ip_conn 30;
        proxy_pass http://kalyx-api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
}

server {
    listen 8443;
    server_name ${domain};

    client_max_body_size 10m;
${allowlist}

    location = /healthz { proxy_pass http://kalyx-api:8080; }
    location = /metrics { proxy_pass http://kalyx-api:8080; }
    location /api/      { proxy_pass http://kalyx-api:8080; }
    location /          { proxy_pass http://kalyx-ui:80; }
}
EOF
  fi
}

render_lb_nginx_conf() {
  local domain="$1"
  local ssl_enabled="$2"
  local conf_file="${ROOT_DIR}/deploy/nginx/lb.conf"

  if [[ "${ssl_enabled}" == "y" ]]; then
    cat >"${conf_file}" <<EOF
server {
    listen 80;
    server_name ${domain};

    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    location / {
        return 301 https://\$host\$request_uri;
    }
}

server {
    listen 443 ssl;
    http2 on;
    server_name ${domain};

    ssl_certificate /etc/letsencrypt/live/${domain}/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/${domain}/privkey.pem;

    client_max_body_size 10m;

    location /live/ {
        auth_request /_auth;
        proxy_pass http://ffmpeg-placeholder:8080;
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
  else
    cat >"${conf_file}" <<EOF
server {
    listen 80;
    server_name ${domain};

    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    client_max_body_size 10m;

    location /live/ {
        auth_request /_auth;
        proxy_pass http://ffmpeg-placeholder:8080;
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
  fi
}

obtain_letsencrypt_cert() {
  local domain="$1"
  local email="$2"
  local compose_file="${3:-}"
  yellow "$(t "Rulez obtinerea certificatului Let's Encrypt..." "Running Let's Encrypt certificate request...")"

  # Ensure port 80 is free for standalone ACME challenge.
  if [[ -n "${compose_file}" ]]; then
    compose_in_root -f "${compose_file}" stop nginx >/dev/null 2>&1 || true
  else
    compose_in_root stop nginx >/dev/null 2>&1 || true
  fi

  docker run --rm \
    -v "${ROOT_DIR}/deploy/letsencrypt:/etc/letsencrypt" \
    -p 80:80 \
    certbot/certbot:latest certonly \
    --standalone \
    --preferred-challenges http \
    -d "${domain}" \
    --email "${email}" \
    --agree-tos \
    --no-eff-email \
    --non-interactive
}

compose_up_main() {
  compose_in_root up -d --build
}

compose_up_lb() {
  compose_in_root -f docker-compose.lb.yml up -d --build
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
  local heartbeat_interval="${15}"
  local heartbeat_timeout="${16}"
  local ffmpeg_bin="${17}"
  local ffmpeg_output_root="${18}"
  local stream_source_tpl="${19}"
  local stream_http_port="${20}"
  local stream_https_port="${21}"
  local ui_port="${22}"
  local ui_whitelist="${23}"
  local public_domain="${24}"
  local ssl_enabled="${25}"

  cat >"${ENV_FILE}" <<EOF
DEPLOY_MODE=main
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

LB_NODE_NAME=MAIN
LB_PUBLIC_IP=${lb_public_ip}
LB_ID=
MAIN_HEARTBEAT_URL=http://kalyx-api:8080/api/internal/nodes/heartbeat
MAIN_HEARTBEAT_URLS=http://kalyx-api:8080/api/internal/nodes/heartbeat
SESSION_MANAGER_URL=http://kalyx-session-manager:8091/internal/sessions
LB_DNS_ALIASES=${public_domain}
MAIN_LB_REVOKE_URL=${main_lb_revoke_url}
LB_IDLE_TIMEOUT_SEC=${idle_timeout}
PLAYBACK_SESSION_IDLE_SEC=43200
PLAYBACK_JWT_TTL_SEC=43200
VOD_PLAYBACK_JWT_TTL_SEC=14400
LB_BANDWIDTH_MBPS=1000
MAIN_BANDWIDTH_MBPS=1000
LB_HEARTBEAT_INTERVAL_SEC=${heartbeat_interval}
LB_DESIRED_SYNC_INTERVAL_SEC=60
LB_SLOT_SYNC_INTERVAL_SEC=30
LB_HEARTBEAT_TIMEOUT_SEC=${heartbeat_timeout}
FFMPEG_BIN=${ffmpeg_bin}
FFMPEG_OUTPUT_ROOT=${ffmpeg_output_root}
LB_FFMPEG_DEBUG_LOGS=false
STREAM_SOURCE_TEMPLATE=${stream_source_tpl}
STREAM_HTTP_PORT=${stream_http_port}
STREAM_HTTPS_PORT=${stream_https_port}
STREAM_HTTP_BIND=0.0.0.0
STREAM_HTTPS_BIND=0.0.0.0
UI_PORT=${ui_port}
UI_WHITELIST=${ui_whitelist}
GATEWAY_COUNTRY_ALLOW=
GATEWAY_COUNTRY_DENY=
GATEWAY_COUNTRY_STATIC_NGINX=false
GATEWAY_PATH_REDIRECT_ENABLED=false
GATEWAY_PATH_REDIRECT_URL=
GATEWAY_PATH_REDIRECT_PATHS=
PUBLIC_DOMAIN=${public_domain}
MAIN_UI_DNS=${public_domain}
MAIN_DNS_ALIASES=${public_domain}
ENABLE_SSL=${ssl_enabled}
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
  local heartbeat_interval="${11}"
  local heartbeat_timeout="${12}"
  local ffmpeg_bin="${13}"
  local ffmpeg_output_root="${14}"
  local stream_source_tpl="${15}"
  local stream_http_port="${16}"
  local stream_https_port="${17}"
  local public_domain="${18}"
  local ssl_enabled="${19}"

  cat >"${ENV_FILE}" <<EOF
DEPLOY_MODE=lb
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
MAIN_HEARTBEAT_URLS=${heartbeat_url}
LB_DNS_ALIASES=${public_domain}
MAIN_LB_REVOKE_URL=
LB_IDLE_TIMEOUT_SEC=${idle_timeout}
PLAYBACK_SESSION_IDLE_SEC=43200
PLAYBACK_JWT_TTL_SEC=43200
VOD_PLAYBACK_JWT_TTL_SEC=14400
LB_BANDWIDTH_MBPS=1000
MAIN_BANDWIDTH_MBPS=1000
LB_HEARTBEAT_INTERVAL_SEC=${heartbeat_interval}
LB_DESIRED_SYNC_INTERVAL_SEC=60
LB_SLOT_SYNC_INTERVAL_SEC=30
LB_HEARTBEAT_TIMEOUT_SEC=${heartbeat_timeout}
FFMPEG_BIN=${ffmpeg_bin}
FFMPEG_OUTPUT_ROOT=${ffmpeg_output_root}
LB_FFMPEG_DEBUG_LOGS=false
STREAM_SOURCE_TEMPLATE=${stream_source_tpl}
STREAM_HTTP_PORT=${stream_http_port}
STREAM_HTTPS_PORT=${stream_https_port}
STREAM_HTTP_BIND=0.0.0.0
STREAM_HTTPS_BIND=0.0.0.0
GATEWAY_COUNTRY_ALLOW=
GATEWAY_COUNTRY_DENY=
GATEWAY_COUNTRY_STATIC_NGINX=false
GATEWAY_PATH_REDIRECT_ENABLED=false
GATEWAY_PATH_REDIRECT_URL=
GATEWAY_PATH_REDIRECT_PATHS=
PUBLIC_DOMAIN=${public_domain}
ENABLE_SSL=${ssl_enabled}
EOF
}

main() {
  select_language
  bootstrap_repo_if_missing "$@"
  check_prereq
  ensure_dirs
  local mode
  select_mode
  mode="${SELECTED_MODE}"

  echo
  green "$(t "=== Pas 2/4: Secrete si credentiale ===" "=== Step 2/4: Secrets and credentials ===")"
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
    green "$(t "=== Pas 3/4: Configurare MAIN ===" "=== Step 3/4: MAIN configuration ===")"
    app_env="$(prompt_default "APP_ENV ($(t "mediu" "environment"))" "production")"
    app_port="$(prompt_default "APP_PORT" "8080")"
    db_password="$(prompt_secret_or_generate "DB_PASSWORD" "${auto_gen}")"
    enc_key="$(prompt_secret_or_generate "ENC_KEY" "${auto_gen}")"
    jwt_sign_key="$(prompt_secret_or_generate "JWT_SIGN_KEY" "${auto_gen}")"
    internal_api_token="$(prompt_secret_or_generate "INTERNAL_API_TOKEN" "${auto_gen}")"
    admin_username="$(prompt_default "ADMIN_USERNAME" "admin")"
    admin_password="$(prompt_secret_or_generate "ADMIN_PASSWORD" "${auto_gen}")"
    lb_node_name="MAIN"
    lb_public_ip="$(prompt_default "LB_PUBLIC_IP" "127.0.0.1")"
    lb_id=""
    heartbeat_url="http://kalyx-api:8080/api/internal/nodes/heartbeat"
    main_lb_revoke_url="$(prompt_default "MAIN_LB_REVOKE_URL" "http://kalyx-lb-agent:8080/internal/revoke")"
    public_domain="$(normalize_dns_host "$(prompt_required "$(t "PUBLIC_DOMAIN (DNS valid pentru acest server)" "PUBLIC_DOMAIN (valid DNS for this server)")")")"
    stream_http_port="$(prompt_default "$(t "STREAM_HTTP_PORT (port stream HTTP)" "STREAM_HTTP_PORT (HTTP stream port)")" "80")"
    stream_https_port="$(prompt_default "$(t "STREAM_HTTPS_PORT (port stream HTTPS)" "STREAM_HTTPS_PORT (HTTPS stream port)")" "443")"
    ui_port="$(prompt_default "$(t "UI_PORT (port panel UI/admin HTTPS)" "UI_PORT (UI/admin HTTPS port)")" "8443")"
    read -r -p "$(t "UI_WHITELIST (lista IP/CIDR separata prin virgula; gol=allow all)" "UI_WHITELIST (comma-separated IP/CIDR; empty=allow all)") []: " ui_whitelist
    read -r -p "$(t "Activez SSL Let's Encrypt?" "Enable Let's Encrypt SSL?") [Y/n]: " ssl_enabled
    ssl_enabled="${ssl_enabled:-Y}"
    ssl_enabled="$(to_lower "${ssl_enabled}")"
    if [[ "${ssl_enabled}" != "n" ]]; then
      ssl_enabled="y"
      cert_email="$(prompt_required "$(t "Email pentru Let's Encrypt" "Email for Let's Encrypt")")"
      if [[ "${stream_http_port}" != "80" ]]; then
        red "$(t "Let's Encrypt HTTP-01 necesita STREAM_HTTP_PORT=80." "Let's Encrypt HTTP-01 requires STREAM_HTTP_PORT=80.")"
        exit 1
      fi
    fi
    idle_timeout="$(prompt_default "LB_IDLE_TIMEOUT_SEC" "90")"
    heartbeat_interval="$(prompt_default "LB_HEARTBEAT_INTERVAL_SEC" "5")"
    heartbeat_timeout="$(prompt_default "LB_HEARTBEAT_TIMEOUT_SEC" "5")"
    ffmpeg_bin="$(prompt_default "FFMPEG_BIN" "ffmpeg")"
    ffmpeg_output_root="$(prompt_default "FFMPEG_OUTPUT_ROOT" "/tmp/kalyx-streams")"
    read -r -p "STREAM_SOURCE_TEMPLATE ($(t "ex:" "e.g.") udp://source/{stream_id}) []: " stream_source_tpl

    write_env_file_main \
      "${app_env}" "${app_port}" "${db_password}" "${enc_key}" "${jwt_sign_key}" \
      "${internal_api_token}" "${admin_username}" "${admin_password}" "${lb_node_name}" \
      "${lb_public_ip}" "${lb_id}" "${heartbeat_url}" "${main_lb_revoke_url}" \
      "${idle_timeout}" "${heartbeat_interval}" "${heartbeat_timeout}" "${ffmpeg_bin}" "${ffmpeg_output_root}" "${stream_source_tpl}" \
      "${stream_http_port}" "${stream_https_port}" "${ui_port}" "${ui_whitelist}" "${public_domain}" "${ssl_enabled}"

    render_main_nginx_conf "${public_domain}" "n"

    green "$(t ".env generat pentru MAIN." ".env generated for MAIN.")"
    echo "$(t "Optiune: daca alegi Y, scriptul porneste containerele MAIN acum." "Option: if you choose Y, the script starts MAIN containers now.")"
    read -r -p "$(t "Pornesc acum stack MAIN" "Start MAIN stack now") (docker compose up -d --build)? [Y/n]: " start_main
    start_main="${start_main:-Y}"
    start_main="$(to_lower "${start_main}")"
    if [[ "${start_main}" != "n" ]]; then
      if [[ "${ssl_enabled}" == "y" ]]; then
        obtain_letsencrypt_cert "${public_domain}" "${cert_email}"
        render_main_nginx_conf "${public_domain}" "y"
      else
        render_main_nginx_conf "${public_domain}" "n"
      fi
      compose_up_main
      bash "${ROOT_DIR}/scripts/reconcile-main.sh" || yellow "$(t "Reconcile MAIN a esuat; ruleaza manual scripts/reconcile-main.sh." "MAIN reconcile failed; run scripts/reconcile-main.sh manually.")"
      green "$(t "MAIN pornit." "MAIN started.")"
    fi
  else
    green "$(t "=== Pas 3/4: Configurare LB ===" "=== Step 3/4: LB configuration ===")"
    app_env="$(prompt_default "APP_ENV ($(t "mediu" "environment"))" "production")"
    app_port="$(prompt_default "APP_PORT" "8080")"
    redis_addr="$(prompt_default "REDIS_ADDR" "redis:6379")"
    jwt_sign_key="$(prompt_secret_or_generate "JWT_SIGN_KEY ($(t "trebuie sa fie acelasi ca pe MAIN; ENTER=auto" "must match MAIN; ENTER=auto"))" "${auto_gen}")"
    internal_api_token="$(prompt_secret_or_generate "INTERNAL_API_TOKEN ($(t "trebuie sa fie acelasi ca pe MAIN; ENTER=auto" "must match MAIN; ENTER=auto"))" "${auto_gen}")"
    lb_node_name="$(prompt_default "LB_NODE_NAME" "lb-1")"
    lb_public_ip="$(prompt_required "LB_PUBLIC_IP ($(t "IP public al acestui LB" "public IP of this LB"))")"
    lb_id="$(prompt_default "LB_ID" "${lb_node_name}")"
    heartbeat_url="$(prompt_required "MAIN_HEARTBEAT_URL ($(t "ex:" "e.g.") http://MAIN_IP:8080/api/internal/nodes/heartbeat)")"
    public_domain="$(normalize_dns_host "$(prompt_required "$(t "PUBLIC_DOMAIN (DNS valid pentru acest LB)" "PUBLIC_DOMAIN (valid DNS for this LB)")")")"
    stream_http_port="$(prompt_default "$(t "STREAM_HTTP_PORT (port stream HTTP)" "STREAM_HTTP_PORT (HTTP stream port)")" "80")"
    stream_https_port="$(prompt_default "$(t "STREAM_HTTPS_PORT (port stream HTTPS)" "STREAM_HTTPS_PORT (HTTPS stream port)")" "443")"
    read -r -p "$(t "Activez SSL Let's Encrypt?" "Enable Let's Encrypt SSL?") [Y/n]: " ssl_enabled
    ssl_enabled="${ssl_enabled:-Y}"
    ssl_enabled="$(to_lower "${ssl_enabled}")"
    if [[ "${ssl_enabled}" != "n" ]]; then
      ssl_enabled="y"
      cert_email="$(prompt_required "$(t "Email pentru Let's Encrypt" "Email for Let's Encrypt")")"
      if [[ "${stream_http_port}" != "80" ]]; then
        red "$(t "Let's Encrypt HTTP-01 necesita STREAM_HTTP_PORT=80." "Let's Encrypt HTTP-01 requires STREAM_HTTP_PORT=80.")"
        exit 1
      fi
    fi
    idle_timeout="$(prompt_default "LB_IDLE_TIMEOUT_SEC" "90")"
    heartbeat_interval="$(prompt_default "LB_HEARTBEAT_INTERVAL_SEC" "5")"
    heartbeat_timeout="$(prompt_default "LB_HEARTBEAT_TIMEOUT_SEC" "5")"
    ffmpeg_bin="$(prompt_default "FFMPEG_BIN" "ffmpeg")"
    ffmpeg_output_root="$(prompt_default "FFMPEG_OUTPUT_ROOT" "/tmp/kalyx-streams")"
    read -r -p "STREAM_SOURCE_TEMPLATE ($(t "ex:" "e.g.") udp://source/{stream_id}) []: " stream_source_tpl

    write_env_file_lb \
      "${app_env}" "${app_port}" "${redis_addr}" "${jwt_sign_key}" "${internal_api_token}" \
      "${lb_node_name}" "${lb_public_ip}" "${lb_id}" "${heartbeat_url}" "${idle_timeout}" \
      "${heartbeat_interval}" "${heartbeat_timeout}" "${ffmpeg_bin}" "${ffmpeg_output_root}" "${stream_source_tpl}" \
      "${stream_http_port}" "${stream_https_port}" "${public_domain}" "${ssl_enabled}"

    render_lb_nginx_conf "${public_domain}" "n"

    green "$(t ".env generat pentru LB." ".env generated for LB.")"
    bash "${ROOT_DIR}/scripts/install-lb-stack-watchdog.sh" || yellow "$(t "Watchdog LB nu s-a instalat." "LB stack watchdog was not installed.")"
    echo "$(t "Optiune: daca alegi Y, scriptul porneste containerele LB acum." "Option: if you choose Y, the script starts LB containers now.")"
    read -r -p "$(t "Pornesc acum stack LB" "Start LB stack now") (docker compose -f docker-compose.lb.yml up -d --build)? [Y/n]: " start_lb
    start_lb="${start_lb:-Y}"
    start_lb="$(to_lower "${start_lb}")"
    if [[ "${start_lb}" != "n" ]]; then
      if [[ "${ssl_enabled}" == "y" ]]; then
        obtain_letsencrypt_cert "${public_domain}" "${cert_email}" "docker-compose.lb.yml"
        render_lb_nginx_conf "${public_domain}" "y"
      else
        render_lb_nginx_conf "${public_domain}" "n"
      fi
      compose_up_lb
      green "$(t "LB pornit." "LB started.")"
    fi
  fi

  save_env_report "${mode}"

  echo
  green "$(t "=== Pas 4/4: Final ===" "=== Step 4/4: Completed ===")"
  green "$(t "Instalare interactiva finalizata." "Interactive installation completed.")"
  yellow "$(t "Recomandat: salveaza .env intr-un vault securizat." "Recommended: store .env in a secure vault.")"
}

main "$@"
