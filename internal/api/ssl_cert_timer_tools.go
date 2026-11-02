package api

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/storage"
)

const sslCertTimerSettingsStateKey = "security_ssl_cert_timer_settings_v1"

type sslCertTimerSettingsState struct {
	Enabled                bool                `json:"enabled"`
	IntervalDays           int                 `json:"interval_days"`
	IncludeLBs             bool                `json:"include_lbs"`
	AutoIntervalFromExpiry bool                `json:"auto_interval_from_expiry"`
	RenewBeforeDays        int                 `json:"renew_before_days"`
	LastExpiryCheckAt      string              `json:"last_expiry_check_at,omitempty"`
	CertExpiries           []sslCertExpiryItem `json:"cert_expiries,omitempty"`
	LastRunAt              string              `json:"last_run_at,omitempty"`
	LastStatus             string              `json:"last_status,omitempty"`
	LastDurationSec        int                 `json:"last_duration_sec,omitempty"`
	Logs                   []string            `json:"logs,omitempty"`
}

type sslCertExpiryItem struct {
	Scope     string `json:"scope"`
	Host      string `json:"host"`
	ExpiresAt string `json:"expires_at"`
	DaysLeft  int    `json:"days_left"`
	Error     string `json:"error,omitempty"`
}

func defaultSSLCertTimerSettingsState() sslCertTimerSettingsState {
	return sslCertTimerSettingsState{
		Enabled:                false,
		IntervalDays:           80,
		IncludeLBs:             true,
		AutoIntervalFromExpiry: true,
		RenewBeforeDays:        20,
		CertExpiries:           []sslCertExpiryItem{},
		Logs:                   []string{},
	}
}

func normalizeSSLCertTimerSettingsState(in sslCertTimerSettingsState) sslCertTimerSettingsState {
	out := in
	if out.IntervalDays <= 0 {
		out.IntervalDays = 80
	}
	if out.IntervalDays < 1 {
		out.IntervalDays = 1
	}
	if out.IntervalDays > 365 {
		out.IntervalDays = 365
	}
	if out.RenewBeforeDays <= 0 {
		out.RenewBeforeDays = 20
	}
	if out.RenewBeforeDays < 1 {
		out.RenewBeforeDays = 1
	}
	if out.RenewBeforeDays > 60 {
		out.RenewBeforeDays = 60
	}
	if out.LastDurationSec < 0 {
		out.LastDurationSec = 0
	}
	if out.LastStatus == "" {
		out.LastStatus = "idle"
	}
	if out.Logs == nil {
		out.Logs = []string{}
	}
	if out.CertExpiries == nil {
		out.CertExpiries = []sslCertExpiryItem{}
	}
	const maxLogs = 400
	if len(out.Logs) > maxLogs {
		out.Logs = out.Logs[len(out.Logs)-maxLogs:]
	}
	const maxCertRows = 2000
	if len(out.CertExpiries) > maxCertRows {
		out.CertExpiries = out.CertExpiries[len(out.CertExpiries)-maxCertRows:]
	}
	for i := range out.Logs {
		line := strings.TrimSpace(out.Logs[i])
		if len(line) > 900 {
			line = line[:900] + "...(truncated)"
		}
		out.Logs[i] = line
	}
	return out
}

func (s *Server) loadSSLCertTimerSettingsState(ctx context.Context) (sslCertTimerSettingsState, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, sslCertTimerSettingsStateKey)
	if err != nil {
		return sslCertTimerSettingsState{}, err
	}
	if strings.TrimSpace(raw) == "" {
		return defaultSSLCertTimerSettingsState(), nil
	}
	var state sslCertTimerSettingsState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return defaultSSLCertTimerSettingsState(), nil
	}
	return normalizeSSLCertTimerSettingsState(state), nil
}

func (s *Server) saveSSLCertTimerSettingsState(ctx context.Context, state sslCertTimerSettingsState) error {
	state = normalizeSSLCertTimerSettingsState(state)
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, sslCertTimerSettingsStateKey, string(raw))
}

func sslCertTimerDue(lastRunAt string, intervalDays int, now time.Time) bool {
	if intervalDays <= 0 {
		return false
	}
	if strings.TrimSpace(lastRunAt) == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(lastRunAt))
	if err != nil {
		return true
	}
	return now.Sub(t.UTC()) >= time.Duration(intervalDays)*24*time.Hour
}

func expiryCheckDue(lastCheckedAt string, now time.Time) bool {
	lastCheckedAt = strings.TrimSpace(lastCheckedAt)
	if lastCheckedAt == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, lastCheckedAt)
	if err != nil {
		return true
	}
	return now.Sub(t.UTC()) >= 24*time.Hour
}

func parseCertificateExpiryFromPEM(fullchainPath string) (time.Time, error) {
	raw, err := os.ReadFile(fullchainPath)
	if err != nil {
		return time.Time{}, err
	}
	for len(raw) > 0 {
		var block *pem.Block
		block, raw = pem.Decode(raw)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, certErr := x509.ParseCertificate(block.Bytes)
		if certErr != nil {
			continue
		}
		return cert.NotAfter.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("no certificate found in %s", fullchainPath)
}

func normalizeDNSHostForCert(raw string) string {
	host := strings.ToLower(strings.TrimSpace(raw))
	host = strings.Trim(host, "[]")
	if host == "" {
		return ""
	}
	if parsedIP := net.ParseIP(host); parsedIP != nil {
		return ""
	}
	if !strings.Contains(host, ".") {
		return ""
	}
	return host
}

func dnsHostsByScope(entries []storage.DNSEntry) (mainHosts []string, lbHosts map[int64][]string) {
	mainSet := map[string]struct{}{}
	lbSet := map[int64]map[string]struct{}{}
	for _, item := range entries {
		if item.ProxyNodeID != nil && *item.ProxyNodeID > 0 {
			continue
		}
		host := normalizeDNSHostForCert(item.Hostname)
		if host == "" {
			continue
		}
		if item.LBNodeID == nil || *item.LBNodeID <= 0 {
			mainSet[host] = struct{}{}
			continue
		}
		lbID := *item.LBNodeID
		if _, ok := lbSet[lbID]; !ok {
			lbSet[lbID] = map[string]struct{}{}
		}
		lbSet[lbID][host] = struct{}{}
	}
	mainHosts = make([]string, 0, len(mainSet))
	for host := range mainSet {
		mainHosts = append(mainHosts, host)
	}
	sort.Strings(mainHosts)
	lbHosts = make(map[int64][]string, len(lbSet))
	for lbID, hostSet := range lbSet {
		items := make([]string, 0, len(hostSet))
		for host := range hostSet {
			items = append(items, host)
		}
		sort.Strings(items)
		lbHosts[lbID] = items
	}
	return mainHosts, lbHosts
}

func isJunkCertLineageName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return true
	}
	if strings.Contains(n, ".bak") || strings.Contains(n, "expired") {
		return true
	}
	// Duplicate certbot lineages (e.g. kalyx-panel.com-0001) — keep the base name only.
	if strings.Contains(n, "-0001") || strings.Contains(n, "-0002") {
		return true
	}
	// Dead / leftover lineages that skew "nearest expiry" and waste ACME attempts.
	switch n {
	case "panou.kalyx.click":
		return true
	}
	return false
}

func (s *Server) collectMainSSLCertExpiries(now time.Time, hosts []string) []sslCertExpiryItem {
	hostSet := map[string]struct{}{}
	for _, host := range hosts {
		host = normalizeDNSHostForCert(host)
		if host == "" || isJunkCertLineageName(host) {
			continue
		}
		hostSet[host] = struct{}{}
	}
	// Also discover lineages present on disk (panel/stream aliases may not be in DNS pool).
	liveDir := filepath.Join("/app", "deploy", "letsencrypt", "live")
	if entries, err := os.ReadDir(liveDir); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			// ReadDir follows the entry; broken symlinks may appear as non-dir.
			if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			if isJunkCertLineageName(name) {
				continue
			}
			host := normalizeDNSHostForCert(name)
			if host == "" || isJunkCertLineageName(host) {
				continue
			}
			hostSet[host] = struct{}{}
		}
	}
	out := make([]sslCertExpiryItem, 0, len(hostSet))
	hostsSorted := make([]string, 0, len(hostSet))
	for host := range hostSet {
		hostsSorted = append(hostsSorted, host)
	}
	sort.Strings(hostsSorted)
	for _, host := range hostsSorted {
		fullchain := filepath.Join(liveDir, host, "fullchain.pem")
		expiresAt, parseErr := parseCertificateExpiryFromPEM(fullchain)
		if parseErr != nil {
			continue
		}
		daysLeft := int(math.Floor(expiresAt.Sub(now).Hours() / 24))
		out = append(out, sslCertExpiryItem{
			Scope:     "main",
			Host:      host,
			ExpiresAt: expiresAt.Format(time.RFC3339),
			DaysLeft:  daysLeft,
		})
	}
	return out
}

func (s *Server) collectLBSSLCertExpiries(ctx context.Context, lbID int64, hosts []string, now time.Time) []sslCertExpiryItem {
	if len(hosts) == 0 {
		return nil
	}
	quotedHosts := make([]string, 0, len(hosts))
	for _, host := range hosts {
		host = normalizeDNSHostForCert(host)
		if host == "" {
			continue
		}
		quotedHosts = append(quotedHosts, shellSingleQuote(host))
	}
	if len(quotedHosts) == 0 {
		return nil
	}
	remoteBody := "set -e; cd /root/kalyx 2>/dev/null || cd \"$HOME/kalyx\" 2>/dev/null || cd /app 2>/dev/null; " +
		"for h in " + strings.Join(quotedHosts, " ") + "; do " +
		"f=\"deploy/letsencrypt/live/${h}/fullchain.pem\"; " +
		"[ -f \"$f\" ] || continue; " +
		"exp=$(openssl x509 -in \"$f\" -noout -enddate 2>/dev/null | sed \"s/notAfter=//\" || true); " +
		"[ -n \"$exp\" ] && echo \"$h|$exp\"; " +
		"done"
	out, err := s.runLBSSH(ctx, lbID, "bash -lc "+shellSingleQuote(remoteBody), 90*time.Second)
	if err != nil {
		out, err = s.runLBSSH(ctx, lbID, "bash -lc "+shellSingleQuote(remoteBody), 120*time.Second)
	}
	if err != nil {
		return nil
	}
	rows := strings.Split(strings.TrimSpace(out), "\n")
	items := make([]sslCertExpiryItem, 0, len(rows))
	for _, row := range rows {
		row = strings.TrimSpace(row)
		if row == "" {
			continue
		}
		parts := strings.SplitN(row, "|", 2)
		if len(parts) != 2 {
			continue
		}
		host := strings.TrimSpace(parts[0])
		expRaw := strings.TrimSpace(parts[1])
		if host == "" || expRaw == "" {
			continue
		}
		exp, parseErr := time.Parse("Jan 2 15:04:05 2006 MST", expRaw)
		if parseErr != nil {
			continue
		}
		expiresAt := exp.UTC()
		daysLeft := int(math.Floor(expiresAt.Sub(now).Hours() / 24))
		items = append(items, sslCertExpiryItem{
			Scope:     fmt.Sprintf("lb:%d", lbID),
			Host:      host,
			ExpiresAt: expiresAt.Format(time.RFC3339),
			DaysLeft:  daysLeft,
		})
	}
	return items
}

func (s *Server) collectAllSSLCertExpiries(ctx context.Context, includeLBs bool) []sslCertExpiryItem {
	now := time.Now().UTC()
	entries, err := s.repo.ListDNSEntries(ctx)
	if err != nil {
		return nil
	}
	mainHosts, lbHosts := dnsHostsByScope(entries)
	out := s.collectMainSSLCertExpiries(now, mainHosts)
	if !includeLBs {
		return out
	}
	for lbID, hosts := range lbHosts {
		out = append(out, s.collectLBSSLCertExpiries(ctx, lbID, hosts, now)...)
	}
	return out
}

func nearestCertExpiry(items []sslCertExpiryItem) string {
	var nearest time.Time
	for _, item := range items {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(item.ExpiresAt))
		if err != nil {
			continue
		}
		if nearest.IsZero() || t.Before(nearest) {
			nearest = t
		}
	}
	if nearest.IsZero() {
		return ""
	}
	return nearest.UTC().Format(time.RFC3339)
}

func effectiveSSLCertTimerIntervalDays(state sslCertTimerSettingsState, now time.Time, items []sslCertExpiryItem) int {
	manual := state.IntervalDays
	if manual <= 0 {
		manual = 80
	}
	if !state.AutoIntervalFromExpiry || len(items) == 0 {
		return manual
	}
	nearest := nearestCertExpiry(items)
	if nearest == "" {
		return manual
	}
	t, err := time.Parse(time.RFC3339, nearest)
	if err != nil {
		return manual
	}
	daysUntilExpiry := int(math.Floor(t.Sub(now).Hours() / 24))
	autoDays := daysUntilExpiry - state.RenewBeforeDays
	if autoDays < 1 {
		autoDays = 1
	}
	if autoDays > 365 {
		autoDays = 365
	}
	return autoDays
}

func (s *Server) refreshSSLCertExpirySnapshot(ctx context.Context, state *sslCertTimerSettingsState, reason string) {
	if state == nil {
		return
	}
	items := s.collectAllSSLCertExpiries(ctx, state.IncludeLBs)
	state.CertExpiries = items
	state.LastExpiryCheckAt = time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(reason) != "" {
		line := fmt.Sprintf("[%s] expiry check completed (%s), rows=%d", time.Now().UTC().Format(time.RFC3339), strings.TrimSpace(reason), len(items))
		state.Logs = append(state.Logs, line)
	}
	*state = normalizeSSLCertTimerSettingsState(*state)
}

func truncateSSLOutputForLog(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	// Prefer the tail: docker pull noise is at the start, certbot errors are at the end.
	text = strings.Join(strings.Fields(text), " ")
	const maxLen = 480
	if len(text) > maxLen {
		return "...(truncated) " + text[len(text)-maxLen:]
	}
	return text
}

func anySSLCertNeedsRenew(items []sslCertExpiryItem, renewBeforeDays int) bool {
	if renewBeforeDays <= 0 {
		renewBeforeDays = 20
	}
	if len(items) == 0 {
		// No snapshot yet: allow renew attempt (certbot will no-op if nothing is due).
		return true
	}
	for _, item := range items {
		if item.DaysLeft <= renewBeforeDays {
			return true
		}
	}
	return false
}

func prepareLetsEncryptWebrootRenewalConfigsShell(renewBeforeDays int) string {
	if renewBeforeDays <= 0 {
		renewBeforeDays = 20
	}
	n := strconv.Itoa(renewBeforeDays)
	// Align certbot renewal window + force webroot authenticator for lineages
	// originally issued with standalone.
	// CRITICAL: never write renew_before_expiry into cli.ini — certbot treats it as a
	// CLI flag and aborts with: unrecognized arguments: --renew_before_expiry=N days
	return "mkdir -p deploy/letsencrypt/renewal deploy/acme; " +
		"rm -f deploy/letsencrypt/cli.ini; " +
		"for conf in deploy/letsencrypt/renewal/*.conf; do " +
		"[ -f \"$conf\" ] || continue; " +
		"name=$(basename \"$conf\" .conf); " +
		"case \"$name\" in *bak*|*\".expired\"*|*-0001|*-0002) continue ;; esac; " +
		"sed -i 's/^authenticator = .*/authenticator = webroot/' \"$conf\"; " +
		"if grep -qE '^[[:space:]]*renew_before_expiry[[:space:]]*=' \"$conf\"; then " +
		"sed -i 's/^[[:space:]]*renew_before_expiry[[:space:]]*=.*/renew_before_expiry = " + n + " days/' \"$conf\"; " +
		"else printf '%s\\n' 'renew_before_expiry = " + n + " days' >> \"$conf\"; fi; " +
		"if grep -qE '^[[:space:]]*webroot_path[[:space:]]*=' \"$conf\"; then " +
		"sed -i 's|^[[:space:]]*webroot_path[[:space:]]*=.*|webroot_path = /var/www/certbot,|' \"$conf\"; " +
		"else printf '%s\\n' 'webroot_path = /var/www/certbot,' >> \"$conf\"; fi; " +
		"done; "
}

func certbotRenewLoopShell(listDir, mountLetsencrypt, mountAcme string, renewBeforeDays int, skipMainOnly bool) string {
	if renewBeforeDays <= 0 {
		renewBeforeDays = 20
	}
	n := strconv.Itoa(renewBeforeDays)
	mainOnlySkip := ""
	if skipMainOnly {
		mainOnlySkip = "case \"$name\" in kalyx-panel.com|kalyxpanel.org|panou.kalyx.click) echo \"CERT_SKIP name=$name reason=main_only\"; skip=$((skip+1)); continue ;; esac; "
	}
	// listDir: path visible to this shell (/app/... inside API, or $PWD on LB)
	// mount*: host paths for docker -v (must be real host paths when run from API container)
	dnsMismatch := "if [ \"$matched\" != 1 ]; then echo \"CERT_WARN name=$name reason=dns_not_this_host days_left=$days_left trying_anyway=1\"; fi; "
	if skipMainOnly {
		dnsMismatch = "if [ \"$matched\" != 1 ]; then echo \"CERT_SKIP name=$name reason=dns_not_this_host days_left=$days_left\"; skip=$((skip+1)); continue; fi; "
	}
	return "if docker image inspect certbot/certbot:latest >/dev/null 2>&1; then echo CERTBOT_IMAGE_READY=1; " +
		"else timeout 90s docker pull certbot/certbot:latest >/tmp/kalyx-certbot-pull.log 2>&1 || { echo CERTBOT_PULL_FAILED=1; tail -n 30 /tmp/kalyx-certbot-pull.log 2>/dev/null || true; exit 1; }; echo CERTBOT_IMAGE_READY=1; fi; " +
		"rm -f \"" + listDir + "/cli.ini\" \"" + mountLetsencrypt + "/cli.ini\" 2>/dev/null || true; " +
		"ok=0; fail=0; skip=0; " +
		"host_net_img=$(docker inspect -f '{{.Image}}' kalyx-lb-nginx 2>/dev/null || docker inspect -f '{{.Image}}' kalyx-nginx 2>/dev/null || true); " +
		"host_net_img=$(printf '%s' \"$host_net_img\" | head -n1 | tr -d '[:space:]'); " +
		"host_net_ips=$(if [ -n \"$host_net_img\" ]; then docker run --rm --network host --entrypoint /bin/sh \"$host_net_img\" -c 'ip -4 -o addr show scope global 2>/dev/null | awk \"{print $4}\" | cut -d/ -f1; wget -qO- --timeout=3 http://ifconfig.me 2>/dev/null; echo; wget -qO- --timeout=3 http://api.ipify.org 2>/dev/null; echo' 2>/dev/null || true; fi); " +
		"local_ips=$( (hostname -I 2>/dev/null; ip -4 -o addr show scope global 2>/dev/null | awk '{print $4}' | cut -d/ -f1; " +
		"curl -4 -fsS --max-time 3 https://ifconfig.me 2>/dev/null; curl -4 -fsS --max-time 3 https://api.ipify.org 2>/dev/null; " +
		"printf '%s\\n' \"$host_net_ips\") " +
		"| tr ' \\t' '\\n' | grep -E '^[0-9]+\\.[0-9]+\\.[0-9]+\\.[0-9]+$' | sort -u ); " +
		"echo \"LOCAL_IPS=$(echo \"$local_ips\" | tr '\\n' ' ')\"; " +
		"shopt -s nullglob 2>/dev/null || true; " +
		"for conf in \"" + listDir + "/renewal\"/*.conf; do " +
		"[ -f \"$conf\" ] || continue; " +
		"name=$(basename \"$conf\" .conf); " +
		"case \"$name\" in *bak*|*\".expired\"*|*-0001|*-0002|panou.kalyx.click) echo \"CERT_SKIP name=$name reason=junk_lineage\"; skip=$((skip+1)); continue ;; esac; " +
		mainOnlySkip +
		"live=\"" + listDir + "/live/$name/fullchain.pem\"; " +
		"if [ ! -e \"$live\" ]; then echo \"CERT_SKIP name=$name reason=missing_live\"; skip=$((skip+1)); continue; fi; " +
		"end_epoch=$(date -d \"$(openssl x509 -in \"$live\" -noout -enddate 2>/dev/null | sed 's/notAfter=//')\" +%s 2>/dev/null || echo 0); " +
		"now_epoch=$(date +%s); " +
		"if [ \"$end_epoch\" -gt 0 ]; then days_left=$(( (end_epoch - now_epoch) / 86400 )); else days_left=0; fi; " +
		"if [ \"$days_left\" -gt " + n + " ]; then echo \"CERT_SKIP name=$name reason=not_due days_left=$days_left\"; skip=$((skip+1)); continue; fi; " +
		"matched=0; " +
		"for d in \"$name\" $(openssl x509 -in \"$live\" -noout -text 2>/dev/null | tr ',' '\\n' | sed -n 's/.*DNS://p' | tr -d ' '); do " +
		"[ -n \"$d\" ] || continue; " +
		"for a in $(getent ahostsv4 \"$d\" 2>/dev/null | awk '{print $1}' | sort -u; dig +short A \"$d\" 2>/dev/null | grep -E '^[0-9.]+$'); do " +
		"echo \"$local_ips\" | grep -qx \"$a\" && matched=1 && break; " +
		"done; " +
		"[ \"$matched\" = 1 ] && break; " +
		"done; " +
		dnsMismatch +
		"echo \"CERT_RENEW_START name=$name days_left=$days_left\"; " +
		"rm -f \"" + mountLetsencrypt + "/cli.ini\" 2>/dev/null || true; " +
		"if timeout 180s docker run --rm " +
		"-v \"" + mountLetsencrypt + ":/etc/letsencrypt\" " +
		"-v \"" + mountAcme + ":/var/www/certbot\" " +
		"certbot/certbot:latest renew --cert-name \"$name\" --webroot -w /var/www/certbot --preferred-challenges http --non-interactive >\"/tmp/kalyx-certbot-$name.log\" 2>&1; then " +
		"if grep -qiE 'not yet due|No renewals were attempted' \"/tmp/kalyx-certbot-$name.log\"; then " +
		"echo \"CERT_SKIP name=$name reason=not_due\"; skip=$((skip+1)); " +
		"else echo \"CERT_RENEW_OK name=$name\"; ok=$((ok+1)); fi; " +
		"else " +
		"rc=$?; " +
		"if grep -qiE 'rateLimited|too many certificates|too many requests' \"/tmp/kalyx-certbot-$name.log\"; then " +
		"echo \"CERT_SKIP name=$name reason=rate_limited rc=$rc\"; skip=$((skip+1)); " +
		"else echo \"CERT_RENEW_FAIL name=$name rc=$rc\"; tail -n 25 \"/tmp/kalyx-certbot-$name.log\" 2>/dev/null || true; fail=$((fail+1)); fi; " +
		"fi; " +
		"done; " +
		"echo \"CERT_RENEW_SUMMARY ok=$ok fail=$fail skip=$skip\"; " +
		"if [ \"$fail\" -gt 0 ] && [ \"$ok\" -eq 0 ]; then exit 1; fi; "
}

func buildMainSSLCertRenewCommand(renewBeforeDays int) string {
	// IMPORTANT:
	// - work_dir is the path inside the API container (/app) — compose file and .env are read here
	// - host_dir is the host bind source used by Docker daemon for volume mounts
	// Compose CLI cannot read /root/kalyx/... from inside the API container.
	return "set -e; " +
		"host_dir=$(docker inspect --format '{{range .Mounts}}{{if eq .Destination \"/app\"}}{{.Source}}{{end}}{{end}}' kalyx-api 2>/dev/null || true); " +
		"if [ -z \"$host_dir\" ]; then host_dir=/root/kalyx; fi; " +
		"if [ -d /app ]; then work_dir=/app; " +
		"elif [ -d \"$host_dir\" ]; then work_dir=\"$host_dir\"; " +
		"elif [ -d /root/kalyx ]; then work_dir=/root/kalyx; " +
		"elif [ -d \"$HOME/kalyx\" ]; then work_dir=\"$HOME/kalyx\"; " +
		"else echo ERROR_MAIN_REPO_DIR_NOT_FOUND=1; exit 1; fi; " +
		"cd \"$work_dir\"; f=.env; " +
		"upsert(){ k=\"$1\"; v=\"$2\"; if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; else echo \"${k}=${v}\" >> \"$f\"; fi; }; " +
		"envget(){ grep -E \"^[[:space:]]*$1[[:space:]]*=\" \"$f\" 2>/dev/null | head -n1 | sed 's/^[^=]*=//;s/^[[:space:]]*//;s/[[:space:]]*$//'; }; " +
		"orig_bind=$(envget STREAM_HTTP_BIND); " +
		"if [ -z \"$orig_bind\" ] || [ \"$orig_bind\" = \"0.0.0.0\" ]; then orig_bind=127.0.0.1; fi; " +
		"reload_nginx(){ docker exec kalyx-nginx nginx -s reload >/dev/null 2>&1 || true; }; " +
		"recreate_nginx(){ " +
		"conf=\"$work_dir/deploy/nginx/main.generated.conf\"; " +
		"if [ -d \"$conf\" ]; then echo ERROR_NGINX_CONF_IS_DIR=\"$conf\"; return 1; fi; " +
		"if [ ! -f \"$conf\" ]; then echo ERROR_NGINX_CONF_MISSING=\"$conf work=$work_dir host=$host_dir\"; return 1; fi; " +
		"bind=$(envget STREAM_HTTP_BIND); if [ -z \"$bind\" ]; then bind=0.0.0.0; fi; " +
		"http_port=$(envget STREAM_HTTP_PORT); if [ -z \"$http_port\" ]; then http_port=80; fi; " +
		"https_bind=$(envget STREAM_HTTPS_BIND); if [ -z \"$https_bind\" ]; then https_bind=0.0.0.0; fi; " +
		"https_port=$(envget STREAM_HTTPS_PORT); if [ -z \"$https_port\" ]; then https_port=443; fi; " +
		"ui_port=$(envget UI_PORT); if [ -z \"$ui_port\" ]; then ui_port=8443; fi; " +
		"if ! docker inspect kalyx-nginx >/dev/null 2>&1 && docker inspect kalyx-nginx-old >/dev/null 2>&1; then docker rename kalyx-nginx-old kalyx-nginx >/dev/null 2>&1 || true; docker start kalyx-nginx >/dev/null 2>&1 || true; fi; " +
		"image=$(docker inspect -f '{{.Image}}' kalyx-nginx 2>/dev/null | head -n1 | tr -d '[:space:]'); " +
		"net=$(docker inspect -f '{{range $k,$v := .NetworkSettings.Networks}}{{println $k}}{{end}}' kalyx-nginx 2>/dev/null | head -n1 | tr -d '[:space:]'); " +
		"if [ -z \"$image\" ]; then echo ERROR_NGINX_IMAGE_MISSING=1; return 1; fi; " +
		"if [ -z \"$net\" ]; then net=kalyx_default; fi; " +
		"docker rm -f kalyx-nginx-old >/dev/null 2>&1 || true; " +
		"docker rename kalyx-nginx kalyx-nginx-old >/dev/null 2>&1 || true; " +
		"docker stop kalyx-nginx-old >/dev/null 2>&1 || true; " +
		"docker rm -f kalyx-nginx >/dev/null 2>&1 || true; " +
		"if docker run -d --name kalyx-nginx --restart unless-stopped --network \"$net\" " +
		"-p \"${bind}:${http_port}:80\" -p \"${https_bind}:${https_port}:443\" -p \"0.0.0.0:${ui_port}:8443\" " +
		"-v \"$host_dir/deploy/nginx/main.generated.conf:/etc/nginx/http.d/default.conf:ro\" " +
		"-v \"$host_dir/data/geoip:/etc/nginx/geoip:ro\" " +
		"-v \"$host_dir/deploy/letsencrypt:/etc/letsencrypt\" " +
		"-v \"$host_dir/deploy/acme:/var/www/certbot\" " +
		"\"$image\" >/tmp/kalyx-nginx-recreate.log 2>&1; then " +
		"sleep 3; " +
		"running=$(docker inspect -f '{{.State.Running}}' kalyx-nginx 2>/dev/null || echo false); " +
		"if [ \"$running\" = \"true\" ]; then docker rm -f kalyx-nginx-old >/dev/null 2>&1 || true; echo \"NGINX_RECREATED bind=$bind\"; return 0; fi; " +
		"fi; " +
		"echo WARN_NGINX_RECREATE_FAILED=1; cat /tmp/kalyx-nginx-recreate.log 2>/dev/null || true; " +
		"docker rm -f kalyx-nginx >/dev/null 2>&1 || true; " +
		"docker rename kalyx-nginx-old kalyx-nginx >/dev/null 2>&1 || true; " +
		"docker start kalyx-nginx >/dev/null 2>&1 || true; " +
		"running=$(docker inspect -f '{{.State.Running}}' kalyx-nginx 2>/dev/null || echo false); " +
		"if [ \"$running\" != \"true\" ]; then echo ERROR_NGINX_NOT_RUNNING=1; docker logs --tail=40 kalyx-nginx 2>/dev/null || true; return 1; fi; " +
		"return 1; " +
		"}; " +
		"acme_fw_img(){ { docker inspect -f '{{.Image}}' kalyx-nginx 2>/dev/null || docker inspect -f '{{.Image}}' kalyx-lb-nginx 2>/dev/null; } | head -n1 | tr -d '[:space:]'; }; " +
		"open_acme_fw(){ img=$(acme_fw_img); if [ -z \"$img\" ]; then echo ACME_FW_OPEN_SKIP=no_image; return 0; fi; " +
		"docker run --rm --privileged --pid=host --network=host --entrypoint /bin/sh \"$img\" -c 'nsenter -t 1 -m -n iptables -C KALYX-DC -p tcp --dport 80 -j RETURN 2>/dev/null || nsenter -t 1 -m -n iptables -I KALYX-DC 1 -p tcp --dport 80 -j RETURN' >/tmp/kalyx-acme-fw.log 2>&1 && echo ACME_FW_OPEN=1 || echo ACME_FW_OPEN_SKIP=1; }; " +
		"close_acme_fw(){ img=$(acme_fw_img); if [ -z \"$img\" ]; then return 0; fi; " +
		"docker run --rm --privileged --pid=host --network=host --entrypoint /bin/sh \"$img\" -c 'while nsenter -t 1 -m -n iptables -D KALYX-DC -p tcp --dport 80 -j RETURN 2>/dev/null; do :; done' >/dev/null 2>&1 || true; echo ACME_FW_CLOSED=1; }; " +
		"restore_bind(){ close_acme_fw; upsert STREAM_HTTP_BIND \"$orig_bind\"; recreate_nginx || true; reload_nginx; }; " +
		"trap restore_bind EXIT; " +
		"upsert STREAM_HTTP_BIND 0.0.0.0; recreate_nginx; " +
		"echo \"HTTP80_BIND=$(docker port kalyx-nginx 80 2>/dev/null || true)\"; " +
		"http80=$(docker port kalyx-nginx 80 2>/dev/null || true); " +
		"case \"$http80\" in 0.0.0.0:*|[::]:*|:::*) ;; *) echo ERROR_HTTP80_NOT_PUBLIC=\"$http80\"; exit 1 ;; esac; " +
		"open_acme_fw; " +
		prepareLetsEncryptWebrootRenewalConfigsShell(renewBeforeDays) +
		"mkdir -p \"$work_dir/deploy/letsencrypt\" \"$work_dir/deploy/acme\"; " +
		"rm -f \"$work_dir/deploy/letsencrypt/cli.ini\" \"$host_dir/deploy/letsencrypt/cli.ini\" 2>/dev/null || true; " +
		certbotRenewLoopShell("$work_dir/deploy/letsencrypt", "$host_dir/deploy/letsencrypt", "$host_dir/deploy/acme", renewBeforeDays, false) +
		"reload_nginx; " +
		"trap - EXIT; restore_bind; " +
		"echo SSL_RENEW_MAIN_OK=1"
}

func buildLBSSLCertRenewRemoteBody(renewBeforeDays int) string {
	// LB renew runs over SSH on the LB host, so $PWD is a real host path for docker -v.
	return "set -e; cd /root/kalyx 2>/dev/null || cd \"$HOME/kalyx\" 2>/dev/null || cd /app 2>/dev/null; f=.env; " +
		"upsert(){ k=\"$1\"; v=\"$2\"; if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; else echo \"${k}=${v}\" >> \"$f\"; fi; }; " +
		"orig_bind=$(awk -F= '/^[[:space:]]*STREAM_HTTP_BIND[[:space:]]*=/{sub(/^[^=]*=/,\"\"); gsub(/^[[:space:]]+|[[:space:]]+$/,\"\"); print; exit}' \"$f\" 2>/dev/null || true); " +
		"if [ -z \"$orig_bind\" ]; then orig_bind=127.0.0.1; fi; " +
		"reload_nginx(){ docker exec kalyx-lb-nginx nginx -s reload >/dev/null 2>&1 || docker compose -f docker-compose.lb.yml exec -T nginx nginx -s reload >/dev/null 2>&1 || docker exec nginx nginx -s reload >/dev/null 2>&1 || true; }; " +
		"recreate_nginx(){ " +
		"docker compose -f docker-compose.lb.yml up -d --no-deps --force-recreate nginx || true; " +
		"sleep 3; " +
		"docker start kalyx-lb-nginx >/dev/null 2>&1 || docker start nginx >/dev/null 2>&1 || true; " +
		"}; " +
		"open_acme_fw(){ iptables -C KALYX-DC -p tcp --dport 80 -j RETURN 2>/dev/null || iptables -I KALYX-DC 1 -p tcp --dport 80 -j RETURN 2>/dev/null || true; echo ACME_FW_OPEN=1; }; " +
		"close_acme_fw(){ while iptables -D KALYX-DC -p tcp --dport 80 -j RETURN 2>/dev/null; do :; done; echo ACME_FW_CLOSED=1; }; " +
		"restore_bind(){ close_acme_fw; upsert STREAM_HTTP_BIND \"$orig_bind\"; recreate_nginx; reload_nginx; }; " +
		"trap restore_bind EXIT; " +
		"upsert STREAM_HTTP_BIND 0.0.0.0; recreate_nginx; " +
		"echo \"HTTP80_BIND=$(docker port kalyx-lb-nginx 80 2>/dev/null || docker port nginx 80 2>/dev/null || true)\"; " +
		"open_acme_fw; " +
		prepareLetsEncryptWebrootRenewalConfigsShell(renewBeforeDays) +
		"mkdir -p deploy/letsencrypt deploy/acme; " +
		"rm -f deploy/letsencrypt/cli.ini; " +
		certbotRenewLoopShell("$PWD/deploy/letsencrypt", "$PWD/deploy/letsencrypt", "$PWD/deploy/acme", renewBeforeDays, true) +
		"reload_nginx; " +
		"trap - EXIT; restore_bind; " +
		"echo SSL_RENEW_LB_OK=1"
}

func (s *Server) runSSLCertRenewCycle(ctx context.Context, trigger string) (sslCertTimerSettingsState, error) {
	s.sslCertTimerMu.Lock()
	defer s.sslCertTimerMu.Unlock()

	state, err := s.loadSSLCertTimerSettingsState(ctx)
	if err != nil {
		return sslCertTimerSettingsState{}, err
	}
	state = normalizeSSLCertTimerSettingsState(state)
	startedAt := time.Now().UTC()
	state.LastStatus = "running"
	persist := func() {
		state = normalizeSSLCertTimerSettingsState(state)
		_ = s.saveSSLCertTimerSettingsState(ctx, state)
	}
	appendLog := func(message string) {
		line := fmt.Sprintf("[%s] %s", time.Now().UTC().Format(time.RFC3339), strings.TrimSpace(message))
		state.Logs = append(state.Logs, line)
		state = normalizeSSLCertTimerSettingsState(state)
		persist()
	}
	persist()
	s.refreshSSLCertExpirySnapshot(ctx, &state, "renew-cycle")
	expiryItems := state.CertExpiries
	nearestExpiry := nearestCertExpiry(expiryItems)
	effectiveIntervalDays := effectiveSSLCertTimerIntervalDays(state, startedAt, expiryItems)
	appendLog("SSL renew cycle started, trigger=" + strings.TrimSpace(trigger))
	if nearestExpiry != "" {
		appendLog("Nearest certificate expiry: " + nearestExpiry)
	}
	appendLog("Effective renew interval days: " + strconv.Itoa(effectiveIntervalDays))
	appendLog("Renew before days: " + strconv.Itoa(state.RenewBeforeDays))

	manualTrigger := strings.EqualFold(strings.TrimSpace(trigger), "manual")
	if !manualTrigger && !anySSLCertNeedsRenew(expiryItems, state.RenewBeforeDays) {
		appendLog("No certificates within renew window; skipping webroot renew cycle")
		finishedAt := time.Now().UTC()
		state.LastRunAt = finishedAt.Format(time.RFC3339)
		state.LastDurationSec = int(finishedAt.Sub(startedAt).Seconds())
		state.LastStatus = "ok"
		if saveErr := s.saveSSLCertTimerSettingsState(ctx, state); saveErr != nil {
			return state, saveErr
		}
		return state, nil
	}

	var runErrors []string

	appendLog("MAIN renew starting")
	mainOut, mainErr := s.runMainLocalApply(ctx, buildMainSSLCertRenewCommand(state.RenewBeforeDays), 45*time.Minute)
	if mainErr != nil {
		msg := strings.TrimSpace(mainErr.Error())
		runErrors = append(runErrors, "main: "+msg)
		appendLog("MAIN error: " + msg)
	} else {
		appendLog("MAIN ok: " + firstNonEmpty(truncateSSLOutputForLog(mainOut), "renew completed"))
	}

	if state.IncludeLBs {
		nodes, listErr := s.repo.ListLBNodes(ctx)
		if listErr != nil {
			runErrors = append(runErrors, "list lbs: "+listErr.Error())
			appendLog("LB list error: " + listErr.Error())
		} else {
			lbCommand := "bash -lc " + shellSingleQuote(buildLBSSLCertRenewRemoteBody(state.RenewBeforeDays))
			renewedLBs := 0
			skippedLBs := 0
			for _, node := range nodes {
				if node.ID <= 0 {
					continue
				}
				meta := parseServerMetadata(node.Metadata)
				label := fmt.Sprintf("lb:%d", node.ID)
				if strings.TrimSpace(node.Name) != "" {
					label += " " + strings.TrimSpace(node.Name)
				}
				if !meta.EnableSSL {
					appendLog(label + " SSL disabled in LB settings; renewing cert anyway")
				}
				appendLog(label + " renew starting")
				out, runErr := s.runLBSSH(ctx, node.ID, lbCommand, 10*time.Minute)
				if runErr != nil {
					msg := strings.TrimSpace(runErr.Error())
					runErrors = append(runErrors, label+": "+msg)
					appendLog(label + " error: " + msg)
					continue
				}
				renewedLBs++
				appendLog(label + " ok: " + firstNonEmpty(truncateSSLOutputForLog(out), "renew completed"))
			}
			appendLog(fmt.Sprintf("LB renew summary: ok=%d skipped=%d", renewedLBs, skippedLBs))
		}
	} else {
		appendLog("LB renew skipped by settings")
	}

	s.refreshSSLCertExpirySnapshot(ctx, &state, "renew-cycle-done")
	finishedAt := time.Now().UTC()
	state.LastRunAt = finishedAt.Format(time.RFC3339)
	state.LastDurationSec = int(finishedAt.Sub(startedAt).Seconds())
	if len(runErrors) > 0 {
		state.LastStatus = "error"
		appendLog("SSL renew finished with errors")
	} else {
		state.LastStatus = "ok"
		appendLog("SSL renew finished successfully")
	}

	if saveErr := s.saveSSLCertTimerSettingsState(ctx, state); saveErr != nil {
		return state, saveErr
	}
	if len(runErrors) > 0 {
		return state, fmt.Errorf("%s", strings.Join(runErrors, " | "))
	}
	return state, nil
}

func (s *Server) resetStuckSSLCertTimerStatus() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s.sslCertTimerMu.Lock()
	defer s.sslCertTimerMu.Unlock()
	state, err := s.loadSSLCertTimerSettingsState(ctx)
	if err != nil {
		return
	}
	state = normalizeSSLCertTimerSettingsState(state)
	if !strings.EqualFold(strings.TrimSpace(state.LastStatus), "running") {
		return
	}
	state.LastStatus = "error"
	state.Logs = append(state.Logs, fmt.Sprintf("[%s] SSL renew reset: previous run was stuck in running after API restart", time.Now().UTC().Format(time.RFC3339)))
	state = normalizeSSLCertTimerSettingsState(state)
	_ = s.saveSSLCertTimerSettingsState(ctx, state)
	s.sslCertTimerRunning = false
	log.Printf("ssl cert timer: cleared stuck running status")
}

func (s *Server) runSSLCertTimerScheduler() {
	s.runSSLCertTimerSchedulerPass(context.Background())
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.runSSLCertTimerSchedulerPass(context.Background())
	}
}

func (s *Server) runSSLCertTimerSchedulerPass(ctx context.Context) {
	state, err := s.loadSSLCertTimerSettingsState(ctx)
	if err != nil {
		return
	}
	state = normalizeSSLCertTimerSettingsState(state)
	now := time.Now().UTC()
	if expiryCheckDue(state.LastExpiryCheckAt, now) {
		s.refreshSSLCertExpirySnapshot(ctx, &state, "daily-auto")
		_ = s.saveSSLCertTimerSettingsState(ctx, state)
	}
	if !state.Enabled {
		return
	}
	expiryItems := state.CertExpiries
	effectiveIntervalDays := effectiveSSLCertTimerIntervalDays(state, now, expiryItems)
	if !sslCertTimerDue(state.LastRunAt, effectiveIntervalDays, now) {
		return
	}
	if !anySSLCertNeedsRenew(expiryItems, state.RenewBeforeDays) {
		// Keep schedule moving without opening port 80 when nothing is near expiry.
		state.LastRunAt = now.Format(time.RFC3339)
		state.LastStatus = "ok"
		state.Logs = append(state.Logs, fmt.Sprintf("[%s] scheduler skip: no certificates within renew window", now.Format(time.RFC3339)))
		state = normalizeSSLCertTimerSettingsState(state)
		_ = s.saveSSLCertTimerSettingsState(ctx, state)
		return
	}
	passCtx, cancel := context.WithTimeout(ctx, 60*time.Minute)
	defer cancel()
	_, runErr := s.runSSLCertRenewCycle(passCtx, "scheduler")
	if runErr != nil {
		log.Printf("ssl cert timer scheduler warning: %v", runErr)
	}
}

func (s *Server) handleAdminSecuritySSLCertTimer(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		state, err := s.loadSSLCertTimerSettingsState(r.Context())
		if err != nil {
			http.Error(w, "failed to load ssl cert timer settings", http.StatusInternalServerError)
			return
		}
		state = normalizeSSLCertTimerSettingsState(state)
		expiryItems := state.CertExpiries
		now := time.Now().UTC()
		effectiveIntervalDays := effectiveSSLCertTimerIntervalDays(state, now, expiryItems)
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":                   state.Enabled,
			"interval_days":             state.IntervalDays,
			"include_lbs":               state.IncludeLBs,
			"auto_interval_from_expiry": state.AutoIntervalFromExpiry,
			"renew_before_days":         state.RenewBeforeDays,
			"effective_interval_days":   effectiveIntervalDays,
			"last_expiry_check_at":      state.LastExpiryCheckAt,
			"last_run_at":               state.LastRunAt,
			"last_status":               state.LastStatus,
			"last_duration_sec":         state.LastDurationSec,
			"logs":                      state.Logs,
			"cert_expiries":             expiryItems,
			"nearest_expiry_at":         nearestCertExpiry(expiryItems),
		})
	case http.MethodPost:
		var req struct {
			Enabled                *bool `json:"enabled"`
			IntervalDays           *int  `json:"interval_days"`
			IncludeLBs             *bool `json:"include_lbs"`
			AutoIntervalFromExpiry *bool `json:"auto_interval_from_expiry"`
			RenewBeforeDays        *int  `json:"renew_before_days"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		state, err := s.loadSSLCertTimerSettingsState(r.Context())
		if err != nil {
			http.Error(w, "failed to load ssl cert timer settings", http.StatusInternalServerError)
			return
		}
		if req.Enabled != nil {
			state.Enabled = *req.Enabled
		}
		if req.IntervalDays != nil {
			state.IntervalDays = *req.IntervalDays
		}
		if req.IncludeLBs != nil {
			state.IncludeLBs = *req.IncludeLBs
		}
		if req.AutoIntervalFromExpiry != nil {
			state.AutoIntervalFromExpiry = *req.AutoIntervalFromExpiry
		}
		if req.RenewBeforeDays != nil {
			state.RenewBeforeDays = *req.RenewBeforeDays
		}
		state = normalizeSSLCertTimerSettingsState(state)
		if err := s.saveSSLCertTimerSettingsState(r.Context(), state); err != nil {
			http.Error(w, "failed to save ssl cert timer settings", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UPDATE_SSL_CERT_TIMER_SETTINGS", "security", "ssl_cert_timer", clientIP(r), r.UserAgent(), map[string]any{
			"enabled":                   state.Enabled,
			"interval_days":             state.IntervalDays,
			"include_lbs":               state.IncludeLBs,
			"auto_interval_from_expiry": state.AutoIntervalFromExpiry,
			"renew_before_days":         state.RenewBeforeDays,
		})
		expiryItems := state.CertExpiries
		effectiveIntervalDays := effectiveSSLCertTimerIntervalDays(state, time.Now().UTC(), expiryItems)
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":                   state.Enabled,
			"interval_days":             state.IntervalDays,
			"include_lbs":               state.IncludeLBs,
			"auto_interval_from_expiry": state.AutoIntervalFromExpiry,
			"renew_before_days":         state.RenewBeforeDays,
			"effective_interval_days":   effectiveIntervalDays,
			"last_expiry_check_at":      state.LastExpiryCheckAt,
			"last_run_at":               state.LastRunAt,
			"last_status":               state.LastStatus,
			"last_duration_sec":         state.LastDurationSec,
			"logs":                      state.Logs,
			"cert_expiries":             expiryItems,
			"nearest_expiry_at":         nearestCertExpiry(expiryItems),
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminSecuritySSLCertTimerRefresh(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.sslCertTimerMu.Lock()
	defer s.sslCertTimerMu.Unlock()
	state, err := s.loadSSLCertTimerSettingsState(r.Context())
	if err != nil {
		http.Error(w, "failed to load ssl cert timer settings", http.StatusInternalServerError)
		return
	}
	s.refreshSSLCertExpirySnapshot(r.Context(), &state, "manual")
	if err := s.saveSSLCertTimerSettingsState(r.Context(), state); err != nil {
		http.Error(w, "failed to save ssl cert timer settings", http.StatusInternalServerError)
		return
	}
	effectiveIntervalDays := effectiveSSLCertTimerIntervalDays(state, time.Now().UTC(), state.CertExpiries)
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "REFRESH_SSL_CERT_EXPIRIES", "security", "ssl_cert_timer", clientIP(r), r.UserAgent(), map[string]any{
		"rows": len(state.CertExpiries),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":                   state.Enabled,
		"interval_days":             state.IntervalDays,
		"include_lbs":               state.IncludeLBs,
		"auto_interval_from_expiry": state.AutoIntervalFromExpiry,
		"renew_before_days":         state.RenewBeforeDays,
		"effective_interval_days":   effectiveIntervalDays,
		"last_expiry_check_at":      state.LastExpiryCheckAt,
		"last_run_at":               state.LastRunAt,
		"last_status":               state.LastStatus,
		"last_duration_sec":         state.LastDurationSec,
		"logs":                      state.Logs,
		"cert_expiries":             state.CertExpiries,
		"nearest_expiry_at":         nearestCertExpiry(state.CertExpiries),
	})
}

func (s *Server) handleAdminSecuritySSLCertTimerClearLogs(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.sslCertTimerMu.TryLock() {
		http.Error(w, "ssl renew is running", http.StatusConflict)
		return
	}
	defer s.sslCertTimerMu.Unlock()
	if s.sslCertTimerRunning {
		http.Error(w, "ssl renew is running", http.StatusConflict)
		return
	}
	state, err := s.loadSSLCertTimerSettingsState(r.Context())
	if err != nil {
		http.Error(w, "failed to load ssl cert timer settings", http.StatusInternalServerError)
		return
	}
	state = normalizeSSLCertTimerSettingsState(state)
	state.Logs = []string{}
	if err := s.saveSSLCertTimerSettingsState(r.Context(), state); err != nil {
		http.Error(w, "failed to save ssl cert timer settings", http.StatusInternalServerError)
		return
	}
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "CLEAR_SSL_CERT_TIMER_LOGS", "security", "ssl_cert_timer", clientIP(r), r.UserAgent(), map[string]any{})
	effectiveIntervalDays := effectiveSSLCertTimerIntervalDays(state, time.Now().UTC(), state.CertExpiries)
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":                   state.Enabled,
		"interval_days":             state.IntervalDays,
		"include_lbs":               state.IncludeLBs,
		"auto_interval_from_expiry": state.AutoIntervalFromExpiry,
		"renew_before_days":         state.RenewBeforeDays,
		"effective_interval_days":   effectiveIntervalDays,
		"last_expiry_check_at":      state.LastExpiryCheckAt,
		"last_run_at":               state.LastRunAt,
		"last_status":               state.LastStatus,
		"last_duration_sec":         state.LastDurationSec,
		"logs":                      state.Logs,
		"cert_expiries":             state.CertExpiries,
		"nearest_expiry_at":         nearestCertExpiry(state.CertExpiries),
	})
}

func (s *Server) handleAdminSecuritySSLCertTimerRun(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Start renew in background and return immediately.
	// The previous sync handler kept the browser request open for minutes; nginx recreate
	// during MAIN renew killed the UI connection (failed to fetch) and no new logs appeared.
	s.sslCertTimerMu.Lock()
	if s.sslCertTimerRunning {
		state, _ := s.loadSSLCertTimerSettingsState(r.Context())
		state = normalizeSSLCertTimerSettingsState(state)
		s.sslCertTimerMu.Unlock()
		effectiveIntervalDays := effectiveSSLCertTimerIntervalDays(state, time.Now().UTC(), state.CertExpiries)
		writeJSON(w, http.StatusOK, map[string]any{
			"started":                   false,
			"already_running":           true,
			"enabled":                   state.Enabled,
			"interval_days":             state.IntervalDays,
			"include_lbs":               state.IncludeLBs,
			"auto_interval_from_expiry": state.AutoIntervalFromExpiry,
			"renew_before_days":         state.RenewBeforeDays,
			"effective_interval_days":   effectiveIntervalDays,
			"last_expiry_check_at":      state.LastExpiryCheckAt,
			"last_run_at":               state.LastRunAt,
			"last_status":               state.LastStatus,
			"last_duration_sec":         state.LastDurationSec,
			"logs":                      state.Logs,
			"cert_expiries":             state.CertExpiries,
			"nearest_expiry_at":         nearestCertExpiry(state.CertExpiries),
		})
		return
	}
	s.sslCertTimerRunning = true

	state, err := s.loadSSLCertTimerSettingsState(r.Context())
	if err != nil {
		s.sslCertTimerRunning = false
		s.sslCertTimerMu.Unlock()
		http.Error(w, "failed to load ssl cert timer settings", http.StatusInternalServerError)
		return
	}
	state = normalizeSSLCertTimerSettingsState(state)
	state.LastStatus = "running"
	state.Logs = append(state.Logs, fmt.Sprintf("[%s] SSL renew queued (async manual)", time.Now().UTC().Format(time.RFC3339)))
	state = normalizeSSLCertTimerSettingsState(state)
	if saveErr := s.saveSSLCertTimerSettingsState(r.Context(), state); saveErr != nil {
		s.sslCertTimerRunning = false
		s.sslCertTimerMu.Unlock()
		http.Error(w, "failed to save ssl cert timer settings", http.StatusInternalServerError)
		return
	}
	s.sslCertTimerMu.Unlock()

	userID := user.ID
	client := clientIP(r)
	ua := r.UserAgent()
	go func() {
		defer func() {
			s.sslCertTimerMu.Lock()
			s.sslCertTimerRunning = false
			s.sslCertTimerMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
		defer cancel()
		finalState, runErr := s.runSSLCertRenewCycle(ctx, "manual")
		_ = s.repo.InsertAuditEvent(context.Background(), &userID, "RUN_SSL_CERT_TIMER_NOW", "security", "ssl_cert_timer", client, ua, map[string]any{
			"status": finalState.LastStatus,
			"async":  true,
			"error":  errString(runErr),
		})
	}()

	effectiveIntervalDays := effectiveSSLCertTimerIntervalDays(state, time.Now().UTC(), state.CertExpiries)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"started":                   true,
		"already_running":           false,
		"enabled":                   state.Enabled,
		"interval_days":             state.IntervalDays,
		"include_lbs":               state.IncludeLBs,
		"auto_interval_from_expiry": state.AutoIntervalFromExpiry,
		"renew_before_days":         state.RenewBeforeDays,
		"effective_interval_days":   effectiveIntervalDays,
		"last_expiry_check_at":      state.LastExpiryCheckAt,
		"last_run_at":               state.LastRunAt,
		"last_status":               state.LastStatus,
		"last_duration_sec":         state.LastDurationSec,
		"logs":                      state.Logs,
		"cert_expiries":             state.CertExpiries,
		"nearest_expiry_at":         nearestCertExpiry(state.CertExpiries),
	})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
