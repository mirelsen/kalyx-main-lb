#!/usr/bin/env bash
# Host-level ipset/iptables drop for datacenter ASN prefixes.
# Packets are dropped in INPUT/FORWARD/DOCKER-USER before they reach nginx.
set -u

ACTION="${1:-apply}"
ALLOW_FILE="${2:-/etc/kalyx/dc-asn-allow.ips}"
PREFIX_FILE="${3:-/etc/kalyx/dc-asn-deny.prefixes}"
RESTORE_FILE="${4:-}"
SSH_PORTS="${KALYX_DC_SSH_PORTS:-22}"
WEB_PORTS="${KALYX_DC_WEB_PORTS:-80,443}"

SET_ALLOW="kalyx-dc-allow"
SET_DENY="kalyx-dc-asn"
CHAIN="KALYX-DC"
STATE_DIR="/etc/kalyx"
UNIT_PATH="/etc/systemd/system/kalyx-dc-asn-firewall.service"

log() { printf '%s\n' "$*"; }

ensure_tools() {
  if command -v ipset >/dev/null 2>&1 && command -v iptables >/dev/null 2>&1; then
    return 0
  fi
  if command -v apt-get >/dev/null 2>&1; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq >/dev/null
    apt-get install -y -qq ipset iptables >/dev/null
  fi
  if ! command -v ipset >/dev/null 2>&1 || ! command -v iptables >/dev/null 2>&1; then
    echo "ipset/iptables missing" >&2
    return 1
  fi
}

remove_jumps() {
  iptables -D INPUT -j "$CHAIN" 2>/dev/null || true
  iptables -D FORWARD -j "$CHAIN" 2>/dev/null || true
  iptables -D DOCKER-USER -j "$CHAIN" 2>/dev/null || true
}

flush_chain() {
  iptables -F "$CHAIN" 2>/dev/null || true
  iptables -X "$CHAIN" 2>/dev/null || true
}

destroy_sets() {
  ipset destroy "${SET_ALLOW}-new" 2>/dev/null || true
  ipset destroy "${SET_DENY}-new" 2>/dev/null || true
  ipset destroy "$SET_ALLOW" 2>/dev/null || true
  ipset destroy "$SET_DENY" 2>/dev/null || true
}

remove_persist() {
  if [ -f "$UNIT_PATH" ]; then
    systemctl disable --now kalyx-dc-asn-firewall.service >/dev/null 2>&1 || true
    rm -f "$UNIT_PATH"
    systemctl daemon-reload >/dev/null 2>&1 || true
  fi
  rm -f "${STATE_DIR}/dc-asn-allow.ips" "${STATE_DIR}/dc-asn-deny.prefixes" "${STATE_DIR}/dc-asn.ipset" "${STATE_DIR}/apply-dc-asn-firewall.sh"
}

ensure_jump() {
  local table="$1"
  if ! iptables -nL "$table" >/dev/null 2>&1; then
    return 0
  fi
  if iptables -C "$table" -j "$CHAIN" >/dev/null 2>&1; then
    return 0
  fi
  iptables -I "$table" 1 -j "$CHAIN"
}

install_chain() {
  iptables -N "$CHAIN" 2>/dev/null || iptables -F "$CHAIN"
  # Replies to connections we opened (TMDB, GeoIP, git, Docker pulls) must
  # pass even when the peer sits on a blocked datacenter ASN.
  if ! iptables -A "$CHAIN" -m conntrack --ctstate ESTABLISHED,RELATED -j RETURN 2>/dev/null; then
    iptables -A "$CHAIN" -m state --state ESTABLISHED,RELATED -j RETURN 2>/dev/null || true
  fi
  local port
  for port in ${SSH_PORTS//,/ }; do
    port="$(printf '%s' "$port" | tr -cd '0-9')"
    if [ -n "$port" ] && [ "$port" -ge 1 ] && [ "$port" -le 65535 ]; then
      iptables -A "$CHAIN" -p tcp --dport "$port" -j RETURN
    fi
  done
  iptables -A "$CHAIN" -m set --match-set "$SET_ALLOW" src -j RETURN
  # Drop only NEW inbound hits on public web ports. Blanket source-DROP
  # also killed replies from TMDB/AWS to container ephemeral ports.
  local web_csv=""
  for port in ${WEB_PORTS//,/ }; do
    port="$(printf '%s' "$port" | tr -cd '0-9')"
    if [ -n "$port" ] && [ "$port" -ge 1 ] && [ "$port" -le 65535 ]; then
      if [ -n "$web_csv" ]; then
        web_csv="${web_csv},"
      fi
      web_csv="${web_csv}${port}"
    fi
  done
  if [ -z "$web_csv" ]; then
    web_csv="80,443"
  fi
  if ! iptables -A "$CHAIN" -p tcp -m conntrack --ctstate NEW -m multiport --dports "$web_csv" -m set --match-set "$SET_DENY" src -j DROP 2>/dev/null; then
    iptables -A "$CHAIN" -p tcp -m state --state NEW -m multiport --dports "$web_csv" -m set --match-set "$SET_DENY" src -j DROP
  fi
  ensure_jump INPUT
  ensure_jump FORWARD
  ensure_jump DOCKER-USER
}

write_restore_file() {
  local dest="$1"
  {
    echo "create ${SET_ALLOW}-new hash:ip family inet maxelem 8192"
    if [ -f "$ALLOW_FILE" ]; then
      awk 'NF && $1 !~ /^#/ { print "add '"${SET_ALLOW}"'-new " $1 }' "$ALLOW_FILE"
    fi
    echo "create ${SET_DENY}-new hash:net family inet maxelem 1048576"
    if [ -f "$PREFIX_FILE" ]; then
      awk 'NF && $1 !~ /^#/ { print "add '"${SET_DENY}"'-new " $1 }' "$PREFIX_FILE"
    fi
  } >"$dest"
}

load_sets() {
  local restore="$1"
  ipset destroy "${SET_ALLOW}-new" 2>/dev/null || true
  ipset destroy "${SET_DENY}-new" 2>/dev/null || true
  if ! ipset restore -exist <"$restore"; then
    echo "ipset restore failed" >&2
    return 1
  fi
  ipset create "$SET_ALLOW" hash:ip family inet maxelem 8192 -exist
  ipset create "$SET_DENY" hash:net family inet maxelem 1048576 -exist
  ipset swap "${SET_ALLOW}-new" "$SET_ALLOW"
  ipset swap "${SET_DENY}-new" "$SET_DENY"
  ipset destroy "${SET_ALLOW}-new" 2>/dev/null || true
  ipset destroy "${SET_DENY}-new" 2>/dev/null || true
}

install_persist() {
  mkdir -p "$STATE_DIR"
  if [ -f "$ALLOW_FILE" ]; then
    cp -f "$ALLOW_FILE" "${STATE_DIR}/dc-asn-allow.ips"
  fi
  if [ -f "$PREFIX_FILE" ]; then
    cp -f "$PREFIX_FILE" "${STATE_DIR}/dc-asn-deny.prefixes"
  fi
  if [ -n "$RESTORE_FILE" ] && [ -f "$RESTORE_FILE" ]; then
    cp -f "$RESTORE_FILE" "${STATE_DIR}/dc-asn.ipset"
  fi
  cp -f "$0" "${STATE_DIR}/apply-dc-asn-firewall.sh"
  chmod 755 "${STATE_DIR}/apply-dc-asn-firewall.sh"
  cat >"$UNIT_PATH" <<EOF
[Unit]
Description=Kalyx datacenter ASN host firewall
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
Environment=KALYX_DC_SSH_PORTS=${SSH_PORTS}
Environment=KALYX_DC_WEB_PORTS=${WEB_PORTS}
ExecStart=/bin/bash ${STATE_DIR}/apply-dc-asn-firewall.sh restore ${STATE_DIR}/dc-asn-allow.ips ${STATE_DIR}/dc-asn-deny.prefixes ${STATE_DIR}/dc-asn.ipset

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl enable kalyx-dc-asn-firewall.service >/dev/null 2>&1 || true
}

count_lines() {
  local f="$1"
  if [ ! -f "$f" ]; then
    echo 0
    return
  fi
  awk 'NF && $1 !~ /^#/ { n++ } END { print n+0 }' "$f"
}

apply_now() {
  ensure_tools
  local restore="$RESTORE_FILE"
  if [ -z "$restore" ] || [ ! -f "$restore" ]; then
    restore="$(mktemp /tmp/kalyx-dc-asn.XXXXXX.ipset)"
    write_restore_file "$restore"
  fi
  load_sets "$restore"
  install_chain
  RESTORE_FILE="$restore"
  install_persist
  local allows prefixes
  allows="$(count_lines "$ALLOW_FILE")"
  prefixes="$(count_lines "$PREFIX_FILE")"
  log "KALYX_DC_FW_OK allow=${allows} prefixes=${prefixes}"
}

case "$ACTION" in
  apply|restore)
    apply_now
    ;;
  remove)
    ensure_tools || true
    remove_jumps
    flush_chain
    destroy_sets
    remove_persist
    log "KALYX_DC_FW_REMOVED"
    ;;
  *)
    echo "usage: $0 apply|restore|remove [allow.ips] [deny.prefixes] [ipset.restore]" >&2
    exit 2
    ;;
esac
