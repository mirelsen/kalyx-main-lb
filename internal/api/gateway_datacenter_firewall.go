package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang"
	"kalyx/internal/storage"
)

const (
	datacenterFirewallDir         = "/app/data/kalyx-dc-fw"
	datacenterFirewallAllowFile   = "allow.ips"
	datacenterFirewallPrefixFile  = "deny.prefixes"
	datacenterFirewallRestoreFile = "ipset.restore"
	datacenterFirewallScriptRel   = "scripts/apply-dc-asn-firewall.sh"
)

var datacenterFirewallMu sync.Mutex

type datacenterFirewallNode struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type datacenterFirewallProtect struct {
	AllowIPs []string
	SkipASNs map[int64]string
	SSHPorts []int
}

type datacenterProtectBuilder struct {
	s     *Server
	allow map[string]struct{}
	skip  map[int64]string
	ports map[int]struct{}
}

var (
	datacenterProtectCacheMu sync.Mutex
	datacenterProtectCache   datacenterFirewallProtect
	datacenterProtectCacheAt time.Time
)

func (b *datacenterProtectBuilder) addInfraIP(raw, reason string) {
	ip := ipv4Only(raw)
	if ip == "" {
		return
	}
	b.allow[ip] = struct{}{}
	parsed := net.ParseIP(ip)
	if parsed == nil || parsed.IsPrivate() {
		return
	}
	info := b.s.lookupGeoIPInfo(ip)
	if info.ASN <= 0 {
		return
	}
	label := strings.TrimSpace(info.ISP)
	if label == "" {
		label = reason
	}
	b.skip[info.ASN] = label
}

func (b *datacenterProtectBuilder) addAllowIP(raw string) {
	if ip := ipv4Only(raw); ip != "" {
		b.allow[ip] = struct{}{}
	}
}

func (b *datacenterProtectBuilder) result() datacenterFirewallProtect {
	portList := make([]int, 0, len(b.ports))
	for p := range b.ports {
		portList = append(portList, p)
	}
	sort.Ints(portList)
	return datacenterFirewallProtect{
		AllowIPs: sortedIPs(b.allow),
		SkipASNs: b.skip,
		SSHPorts: portList,
	}
}

func parseASNNumber(raw string) int64 {
	v := strings.TrimSpace(strings.ToUpper(raw))
	v = strings.TrimPrefix(v, "AS")
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func ipv4Only(raw string) string {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil {
		return ""
	}
	v4 := ip.To4()
	if v4 == nil {
		return ""
	}
	s := v4.String()
	if s == "0.0.0.0" || s == "127.0.0.1" {
		return ""
	}
	return s
}

func sortedIPs(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for ip := range set {
		if v := ipv4Only(ip); v != "" {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

var ipv4ExtractPattern = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)

func extractIPv4sFromText(raw string) []string {
	matches := ipv4ExtractPattern.FindAllString(raw, -1)
	seen := map[string]struct{}{}
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		ip := ipv4Only(match)
		if ip == "" {
			continue
		}
		if _, ok := seen[ip]; ok {
			continue
		}
		seen[ip] = struct{}{}
		out = append(out, ip)
	}
	return out
}

func filterPrefixesAvoidingAllowIPs(prefixes, allowIPs []string) []string {
	parsed := make([]net.IP, 0, len(allowIPs))
	for _, raw := range allowIPs {
		ip := net.ParseIP(raw)
		if ip == nil {
			continue
		}
		parsed = append(parsed, ip)
	}
	if len(parsed) == 0 {
		return prefixes
	}
	out := make([]string, 0, len(prefixes))
	for _, cidr := range prefixes {
		_, ipnet, err := net.ParseCIDR(strings.TrimSpace(cidr))
		if err != nil || ipnet == nil {
			continue
		}
		hit := false
		for _, ip := range parsed {
			if ipnet.Contains(ip) {
				hit = true
				break
			}
		}
		if !hit {
			out = append(out, cidr)
		}
	}
	return out
}

func (s *Server) collectDatacenterFirewallProtectCached(ctx context.Context) datacenterFirewallProtect {
	datacenterProtectCacheMu.Lock()
	defer datacenterProtectCacheMu.Unlock()
	if datacenterProtectCache.SkipASNs != nil && time.Since(datacenterProtectCacheAt) < 30*time.Second {
		return datacenterProtectCache
	}
	protect := s.collectDatacenterFirewallProtect(ctx, false)
	datacenterProtectCache = protect
	datacenterProtectCacheAt = time.Now()
	return protect
}

func (s *Server) collectDatacenterFirewallProtect(ctx context.Context, live bool) datacenterFirewallProtect {
	if ctx == nil {
		ctx = context.Background()
	}
	b := &datacenterProtectBuilder{
		s:     s,
		allow: map[string]struct{}{},
		skip:  map[int64]string{},
		ports: map[int]struct{}{22: {}},
	}

	for _, ip := range extractIPsFromNetplan(readAllNetplanLocal()) {
		b.addInfraIP(ip, "main")
	}
	mainDNS := strings.TrimSpace(s.cfg.PublicDomain)
	if snap := s.readMainSettingsSnapshot(); strings.TrimSpace(snap.PublicDomain) != "" {
		mainDNS = strings.TrimSpace(snap.PublicDomain)
	}
	if mainDNS != "" {
		b.addInfraIP(resolveHostIPv4(mainDNS), "main")
	}
	for _, host := range []string{"api.themoviedb.org", "image.tmdb.org"} {
		for _, ip := range resolveHostIPv4All(host) {
			b.addAllowIP(ip)
		}
	}
	for _, target := range s.computeLBMainHeartbeatTargets(ctx) {
		host := parseHeartbeatHost(target)
		if host == "" {
			continue
		}
		if ip := ipv4Only(host); ip != "" {
			b.addInfraIP(ip, "heartbeat")
			continue
		}
		b.addInfraIP(resolveHostIPv4(host), "heartbeat")
	}

	var nodes []storage.LBNode
	if listed, err := s.repo.ListLBNodes(ctx); err == nil {
		nodes = listed
		for _, node := range listed {
			b.addInfraIP(node.PublicIP, "lb")
			b.addInfraIP(s.lbPublicIPForDisplay(node), "lb")
			tmp := map[string]struct{}{}
			addKnownIPsFromLBMetadata(tmp, node.Metadata)
			for ip := range tmp {
				b.addInfraIP(ip, "lb")
			}
			if node.SSHPort > 0 && node.SSHPort <= 65535 {
				b.ports[node.SSHPort] = struct{}{}
			}
		}
	}
	if entries, err := s.repo.ListIPPoolEntries(ctx); err == nil {
		for _, entry := range entries {
			b.addInfraIP(entry.IP, "ip_pool")
		}
	}
	if proxies, err := s.repo.ListProxyNodes(ctx); err == nil {
		for _, node := range proxies {
			b.addInfraIP(node.PublicIP, "proxy")
			if hostIP := ipv4Only(node.Host); hostIP != "" {
				b.addInfraIP(hostIP, "proxy")
			} else if strings.TrimSpace(node.Host) != "" && net.ParseIP(strings.TrimSpace(node.Host)) == nil {
				b.addInfraIP(resolveHostIPv4(node.Host), "proxy")
			}
			if node.SSHPort > 0 && node.SSHPort <= 65535 {
				b.ports[node.SSHPort] = struct{}{}
			}
		}
	}

	if lines, err := s.repo.ListLines(ctx, nil, 5000); err == nil {
		for _, ln := range lines {
			if !ln.RestreamProfile {
				continue
			}
			b.addAllowIP(ln.FirstIP)
			b.addAllowIP(ln.LastIP)
		}
	}
	if panelIPs, err := s.repo.ListKnownLoginIPsByRoles(ctx, []string{"ADMIN", "RESELLER", "SUBRESELLER"}, 10000); err == nil {
		for _, ip := range panelIPs {
			b.addAllowIP(ip)
		}
	}
	if rows, err := s.repo.ListSecurityRules(ctx); err == nil {
		for _, rule := range rows {
			if !rule.Enabled || !strings.EqualFold(strings.TrimSpace(rule.Action), "allow") {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(rule.RuleType)) {
			case "ip_whitelist":
				b.addAllowIP(rule.Value)
			case "asn":
				if asn := parseASNNumber(rule.Value); asn > 0 {
					b.skip[asn] = "asn_allow"
				}
			}
		}
	}

	if live {
		s.harvestLiveInfrastructureIPs(ctx, b, nodes)
	}
	return b.result()
}

const liveInfraIPProbeCmd = `bash -lc 'for f in /etc/netplan/*.yaml /etc/netplan/*.yml; do [ -f "$f" ] && cat "$f"; done; echo; ip -4 -o addr show 2>/dev/null || true'`

func (s *Server) harvestLiveInfrastructureIPs(ctx context.Context, b *datacenterProtectBuilder, nodes []storage.LBNode) {
	if out, err := s.runMainHostNetApply(ctx, "ip -4 -o addr show 2>/dev/null || true", 8*time.Second); err == nil {
		for _, ip := range extractIPv4sFromText(out) {
			b.addInfraIP(ip, "main_live")
		}
	} else if out, err := s.runMainLocalApply(ctx, "ip -4 -o addr show 2>/dev/null || true", 8*time.Second); err == nil {
		for _, ip := range extractIPv4sFromText(out) {
			b.addInfraIP(ip, "main_live")
		}
	}

	if len(nodes) == 0 {
		return
	}
	type found struct {
		ips []string
	}
	jobs := make(chan storage.LBNode)
	outCh := make(chan found, len(nodes))
	workers := 6
	if len(nodes) < workers {
		workers = len(nodes)
	}
	if workers < 1 {
		return
	}
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for node := range jobs {
				if node.ID <= 0 {
					continue
				}
				out, err := s.runLBSSH(ctx, node.ID, liveInfraIPProbeCmd, 8*time.Second)
				if err != nil {
					continue
				}
				outCh <- found{ips: extractIPv4sFromText(out)}
			}
		}()
	}
	go func() {
		for _, node := range nodes {
			jobs <- node
		}
		close(jobs)
		wg.Wait()
		close(outCh)
	}()
	for item := range outCh {
		for _, ip := range item.ips {
			b.addInfraIP(ip, "lb_live")
		}
	}
}

func collectBlockedDatacenterPrefixes(path string, blocked map[int64]struct{}, skip map[int64]string) ([]string, error) {
	db, err := maxminddb.Open(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	type asnRec struct {
		Number uint `maxminddb:"autonomous_system_number"`
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, 65536)
	networks := db.Networks()
	for networks.Next() {
		var rec asnRec
		ipnet, err := networks.Network(&rec)
		if err != nil || ipnet == nil || ipnet.IP.To4() == nil {
			continue
		}
		asn := int64(rec.Number)
		if asn <= 0 {
			continue
		}
		if _, ok := blocked[asn]; !ok {
			continue
		}
		if _, ok := skip[asn]; ok {
			continue
		}
		cidr := ipnet.String()
		if _, ok := seen[cidr]; ok {
			continue
		}
		seen[cidr] = struct{}{}
		out = append(out, cidr)
	}
	if err := networks.Err(); err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func writeLinesFile(path string, lines []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriterSize(f, 64*1024)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if _, err := w.WriteString(line); err != nil {
			return err
		}
		if err := w.WriteByte('\n'); err != nil {
			return err
		}
	}
	return w.Flush()
}

func writeIPSetRestoreFile(path string, allowIPs, prefixes []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriterSize(f, 64*1024)
	_, _ = w.WriteString("create kalyx-dc-allow-new hash:ip family inet maxelem 8192\n")
	for _, ip := range allowIPs {
		_, _ = w.WriteString("add kalyx-dc-allow-new ")
		_, _ = w.WriteString(ip)
		_ = w.WriteByte('\n')
	}
	_, _ = w.WriteString("create kalyx-dc-asn-new hash:net family inet maxelem 1048576\n")
	for _, cidr := range prefixes {
		_, _ = w.WriteString("add kalyx-dc-asn-new ")
		_, _ = w.WriteString(cidr)
		_ = w.WriteByte('\n')
	}
	return w.Flush()
}

func (s *Server) datacenterFirewallWebPortsCSV() string {
	ports := map[int]struct{}{80: {}, 443: {}}
	if snap := s.readMainSettingsSnapshot(); snap.UIPort != "" {
		if p, err := strconv.Atoi(strings.TrimSpace(snap.UIPort)); err == nil && p > 0 && p <= 65535 {
			ports[p] = struct{}{}
		}
	}
	list := make([]int, 0, len(ports))
	for p := range ports {
		list = append(list, p)
	}
	sort.Ints(list)
	return sshPortsCSV(list)
}

func sshPortsCSV(ports []int) string {
	if len(ports) == 0 {
		return "22"
	}
	parts := make([]string, 0, len(ports))
	for _, p := range ports {
		parts = append(parts, strconv.Itoa(p))
	}
	return strings.Join(parts, ",")
}

func (s *Server) scpFileToHost(ctx context.Context, host string, sshPort int, localPath, remotePath string, timeout time.Duration) error {
	if strings.TrimSpace(host) == "" {
		return fmt.Errorf("ssh host is missing")
	}
	if sshPort <= 0 {
		sshPort = 22
	}
	if _, err := os.Stat(s.provisionSSHKey); err != nil {
		return fmt.Errorf("missing provisioning ssh key on main")
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(
		cctx,
		"scp",
		"-O",
		"-i", s.provisionSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "BatchMode=yes",
		"-o", "PreferredAuthentications=publickey",
		"-o", "PasswordAuthentication=no",
		"-o", "ConnectTimeout=15",
		"-P", strconv.Itoa(sshPort),
		localPath,
		"root@"+host+":"+remotePath,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func (s *Server) mainHostAppPath(ctx context.Context) string {
	out, err := s.runMainLocalApply(ctx, "docker inspect -f '{{range .Mounts}}{{if eq .Destination \"/app\"}}{{.Source}}{{end}}{{end}}' kalyx-api", 15*time.Second)
	if err != nil || strings.TrimSpace(out) == "" {
		return "/root/kalyx"
	}
	return strings.TrimSpace(out)
}

func (s *Server) mainAPIImage(ctx context.Context) string {
	out, err := s.runMainLocalApply(ctx, "docker inspect -f '{{.Config.Image}}' kalyx-api", 15*time.Second)
	if err != nil || strings.TrimSpace(out) == "" {
		return "alpine:3.20"
	}
	return strings.TrimSpace(out)
}

func (s *Server) runMainHostNetApply(ctx context.Context, hostCmd string, timeout time.Duration) (string, error) {
	img := s.mainAPIImage(ctx)
	inner := "chroot /host /bin/bash -lc " + shellSingleQuote(hostCmd)
	cmd := "docker run --rm --privileged --network host -v /:/host --entrypoint /bin/bash " +
		shellSingleQuote(img) + " -lc " + shellSingleQuote(inner)
	return s.runMainLocalApply(ctx, cmd, timeout)
}

const datacenterFirewallRepairShell = `
if ! iptables -nL KALYX-DC >/dev/null 2>&1; then
  echo KALYX_DC_FW_ABSENT
  exit 0
fi
if ! iptables -C KALYX-DC -m conntrack --ctstate ESTABLISHED,RELATED -j RETURN >/dev/null 2>&1; then
  iptables -I KALYX-DC 1 -m conntrack --ctstate ESTABLISHED,RELATED -j RETURN 2>/dev/null || \
    iptables -I KALYX-DC 1 -m state --state ESTABLISHED,RELATED -j RETURN
fi
iptables -D KALYX-DC -m set --match-set kalyx-dc-asn src -j DROP 2>/dev/null || true
if ! iptables -C KALYX-DC -p tcp -m conntrack --ctstate NEW -m multiport --dports 80,443 -m set --match-set kalyx-dc-asn src -j DROP >/dev/null 2>&1; then
  iptables -A KALYX-DC -p tcp -m conntrack --ctstate NEW -m multiport --dports 80,443 -m set --match-set kalyx-dc-asn src -j DROP 2>/dev/null || \
    iptables -A KALYX-DC -p tcp -m state --state NEW -m multiport --dports 80,443 -m set --match-set kalyx-dc-asn src -j DROP
fi
echo KALYX_DC_FW_REPAIRED
`

func (s *Server) repairDatacenterFirewallIfEnabled() {
	cfg := s.loadDatacenterASNSettings(context.Background())
	if !cfg.FirewallEnabled {
		return
	}
	out, err := s.runMainHostNetApply(context.Background(), datacenterFirewallRepairShell, 30*time.Second)
	if err != nil {
		log.Printf("datacenter firewall repair failed: %v", err)
		return
	}
	log.Printf("datacenter firewall repair: %s", strings.TrimSpace(out))
}

const datacenterFirewallFlushShell = `
iptables -D INPUT -j KALYX-DC 2>/dev/null || true
iptables -D FORWARD -j KALYX-DC 2>/dev/null || true
iptables -D DOCKER-USER -j KALYX-DC 2>/dev/null || true
iptables -F KALYX-DC 2>/dev/null || true
iptables -X KALYX-DC 2>/dev/null || true
ipset destroy kalyx-dc-asn 2>/dev/null || true
ipset destroy kalyx-dc-allow 2>/dev/null || true
ipset destroy kalyx-dc-asn-new 2>/dev/null || true
ipset destroy kalyx-dc-allow-new 2>/dev/null || true
systemctl disable --now kalyx-dc-asn-firewall.service >/dev/null 2>&1 || true
rm -f /etc/systemd/system/kalyx-dc-asn-firewall.service /etc/kalyx/apply-dc-asn-firewall.sh /etc/kalyx/dc-asn.ipset /etc/kalyx/dc-asn-allow.ips /etc/kalyx/dc-asn-deny.prefixes
echo KALYX_DC_FW_REMOVED
`

func (s *Server) flushDatacenterFirewallOnMain(ctx context.Context) (string, error) {
	out, err := s.runMainHostNetApply(ctx, datacenterFirewallFlushShell, 45*time.Second)
	if err != nil {
		// Host apply can fail if docker/chroot is unavailable; still try inside the API container.
		localOut, localErr := s.runMainLocalApply(ctx, datacenterFirewallFlushShell, 20*time.Second)
		if localErr == nil {
			return localOut, nil
		}
		if strings.TrimSpace(out) != "" {
			return out, err
		}
		return localOut, localErr
	}
	return out, nil
}

func (s *Server) flushDatacenterFirewallEverywhere(ctx context.Context) []datacenterFirewallNode {
	results := make([]datacenterFirewallNode, 0, 16)
	mainOut, mainErr := s.flushDatacenterFirewallOnMain(ctx)
	mainNode := datacenterFirewallNode{Name: "MAIN", Role: "main", Status: "ok", Detail: strings.TrimSpace(mainOut)}
	if mainErr != nil {
		mainNode.Status = "error"
		mainNode.Detail = mainErr.Error()
	}
	results = append(results, mainNode)

	results = append(results, s.flushDatacenterFirewallOnRemoteNodes(ctx)...)
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Role != results[j].Role {
			order := map[string]int{"main": 0, "lb": 1, "proxy": 2}
			return order[results[i].Role] < order[results[j].Role]
		}
		return results[i].Name < results[j].Name
	})
	return results
}

func (s *Server) flushDatacenterFirewallOnRemoteNodes(ctx context.Context) []datacenterFirewallNode {
	results := make([]datacenterFirewallNode, 0, 16)
	flushCmd := "bash -lc " + shellSingleQuote(datacenterFirewallFlushShell)
	if nodes, err := s.repo.ListLBNodes(ctx); err == nil {
		type job struct {
			node storage.LBNode
		}
		jobs := make(chan job)
		outCh := make(chan datacenterFirewallNode, len(nodes))
		workers := 6
		if len(nodes) < workers {
			workers = len(nodes)
		}
		if workers < 1 {
			workers = 1
		}
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for item := range jobs {
					name := strings.TrimSpace(item.node.Name)
					if name == "" {
						name = fmt.Sprintf("LB-%d", item.node.ID)
					}
					res := datacenterFirewallNode{Name: name, Role: "lb", Status: "ok"}
					out, runErr := s.runLBSSH(ctx, item.node.ID, flushCmd, 8*time.Second)
					if runErr != nil {
						res.Status = "error"
						res.Detail = runErr.Error()
					} else {
						res.Detail = "skipped host drop; leftover flushed " + strings.TrimSpace(out)
					}
					outCh <- res
				}
			}()
		}
		go func() {
			for _, node := range nodes {
				if node.ID <= 0 {
					continue
				}
				jobs <- job{node: node}
			}
			close(jobs)
			wg.Wait()
			close(outCh)
		}()
		for res := range outCh {
			results = append(results, res)
		}
	}
	if proxies, err := s.repo.ListProxyNodes(ctx); err == nil {
		for _, node := range proxies {
			name := strings.TrimSpace(node.Name)
			if name == "" {
				name = fmt.Sprintf("PROXY-%d", node.ID)
			}
			res := datacenterFirewallNode{Name: name, Role: "proxy", Status: "ok"}
			out, runErr := s.runProxySSH(ctx, node, flushCmd, 8*time.Second)
			if runErr != nil {
				res.Status = "error"
				res.Detail = runErr.Error()
			} else {
				res.Detail = "skipped host drop; leftover flushed " + strings.TrimSpace(out)
			}
			results = append(results, res)
		}
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Role != results[j].Role {
			order := map[string]int{"main": 0, "lb": 1, "proxy": 2}
			return order[results[i].Role] < order[results[j].Role]
		}
		return results[i].Name < results[j].Name
	})
	return results
}

func (s *Server) applyDatacenterFirewallOnMain(ctx context.Context, action, allowPath, prefixPath, restorePath, sshPorts string) (string, error) {
	hostApp := s.mainHostAppPath(ctx)
	script := filepath.ToSlash(filepath.Join(hostApp, datacenterFirewallScriptRel))
	allowHost := strings.Replace(allowPath, "/app", hostApp, 1)
	prefixHost := strings.Replace(prefixPath, "/app", hostApp, 1)
	restoreHost := strings.Replace(restorePath, "/app", hostApp, 1)
	hostCmd := "export KALYX_DC_SSH_PORTS=" + shellSingleQuote(sshPorts) +
		"; export KALYX_DC_WEB_PORTS=" + shellSingleQuote(s.datacenterFirewallWebPortsCSV()) +
		"; bash " + shellSingleQuote(script) + " " + shellSingleQuote(action) +
		" " + shellSingleQuote(allowHost) +
		" " + shellSingleQuote(prefixHost) +
		" " + shellSingleQuote(restoreHost)
	return s.runMainHostNetApply(ctx, hostCmd, 4*time.Minute)
}

func (s *Server) deployDatacenterFirewallToSSHHost(ctx context.Context, host string, sshPort int, runSSH func(remoteCmd string, timeout time.Duration) (string, error), allowPath, prefixPath, restorePath, scriptPath, sshPorts, action string) (string, error) {
	remoteDir := "/tmp/kalyx-dc-fw"
	if _, err := runSSH("bash -lc "+shellSingleQuote("mkdir -p "+remoteDir), 20*time.Second); err != nil {
		return "", err
	}
	copies := [][2]string{
		{scriptPath, remoteDir + "/apply-dc-asn-firewall.sh"},
		{allowPath, remoteDir + "/allow.ips"},
		{prefixPath, remoteDir + "/deny.prefixes"},
		{restorePath, remoteDir + "/ipset.restore"},
	}
	for _, item := range copies {
		if err := s.scpFileToHost(ctx, host, sshPort, item[0], item[1], 2*time.Minute); err != nil {
			return "", err
		}
	}
	remote := "export KALYX_DC_SSH_PORTS=" + shellSingleQuote(sshPorts) +
		"; bash " + remoteDir + "/apply-dc-asn-firewall.sh " + shellSingleQuote(action) +
		" " + remoteDir + "/allow.ips " + remoteDir + "/deny.prefixes " + remoteDir + "/ipset.restore"
	return runSSH("bash -lc "+shellSingleQuote(remote), 3*time.Minute)
}

func (s *Server) applyDatacenterFirewallToNodes(ctx context.Context, action string, allowPath, prefixPath, restorePath, scriptPath, sshPorts string) []datacenterFirewallNode {
	results := make([]datacenterFirewallNode, 0, 16)

	// Host DROP stays on MAIN only. Pushing the same ASN set onto LBs drops MAIN's
	// heartbeat replies (and any missed MAIN IP) even when SSH still works.
	mainOut, mainErr := s.applyDatacenterFirewallOnMain(ctx, action, allowPath, prefixPath, restorePath, sshPorts)
	mainNode := datacenterFirewallNode{Name: "MAIN", Role: "main", Status: "ok", Detail: strings.TrimSpace(mainOut)}
	if mainErr != nil {
		mainNode.Status = "error"
		mainNode.Detail = mainErr.Error()
	}
	results = append(results, mainNode)
	results = append(results, s.flushDatacenterFirewallOnRemoteNodes(ctx)...)

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Role != results[j].Role {
			order := map[string]int{"main": 0, "lb": 1, "proxy": 2}
			return order[results[i].Role] < order[results[j].Role]
		}
		return results[i].Name < results[j].Name
	})
	return results
}

func (s *Server) withDatacenterFirewallPaused(ctx context.Context, fn func() error) error {
	paused, err := s.pauseDatacenterFirewallIfEnabled(ctx)
	if err != nil {
		return err
	}
	callErr := fn()
	if paused {
		if resumeErr := s.resumeDatacenterFirewall(ctx); resumeErr != nil {
			log.Printf("datacenter firewall resume: %s", resumeErr.Error())
			if callErr == nil {
				return fmt.Errorf("datacenter firewall did not return: %w", resumeErr)
			}
		}
	}
	return callErr
}

func (s *Server) pauseDatacenterFirewallIfEnabled(ctx context.Context) (bool, error) {
	datacenterFirewallMu.Lock()
	defer datacenterFirewallMu.Unlock()
	cfg := s.loadDatacenterASNSettings(ctx)
	if !cfg.FirewallEnabled {
		return false, nil
	}
	_, err := s.applyDatacenterFirewallOnMain(ctx, "remove",
		filepath.Join(datacenterFirewallDir, datacenterFirewallAllowFile),
		filepath.Join(datacenterFirewallDir, datacenterFirewallPrefixFile),
		filepath.Join(datacenterFirewallDir, datacenterFirewallRestoreFile),
		"22")
	if err != nil {
		return false, fmt.Errorf("failed to pause datacenter firewall: %w", err)
	}
	return true, nil
}

func (s *Server) resumeDatacenterFirewall(ctx context.Context) error {
	current := s.loadDatacenterASNSettings(ctx)
	if !current.FirewallEnabled {
		return nil
	}
	if err := s.syncDatacenterFirewall(ctx, &current, true); err != nil {
		return err
	}
	return s.saveDatacenterASNSettings(ctx, current)
}

func (s *Server) syncDatacenterFirewall(ctx context.Context, cfg *datacenterASNSettings, enable bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	datacenterFirewallMu.Lock()
	defer datacenterFirewallMu.Unlock()

	protect := s.collectDatacenterFirewallProtect(ctx, enable)
	datacenterProtectCacheMu.Lock()
	datacenterProtectCache = protect
	datacenterProtectCacheAt = time.Now()
	datacenterProtectCacheMu.Unlock()
	skipASNs := make([]int64, 0, len(protect.SkipASNs))
	for asn := range protect.SkipASNs {
		skipASNs = append(skipASNs, asn)
	}
	sort.Slice(skipASNs, func(i, j int) bool { return skipASNs[i] < skipASNs[j] })

	scriptPath := "/app/" + datacenterFirewallScriptRel
	allowPath := filepath.Join(datacenterFirewallDir, datacenterFirewallAllowFile)
	prefixPath := filepath.Join(datacenterFirewallDir, datacenterFirewallPrefixFile)
	restorePath := filepath.Join(datacenterFirewallDir, datacenterFirewallRestoreFile)
	sshPorts := sshPortsCSV(protect.SSHPorts)

	if !enable {
		nodes := s.flushDatacenterFirewallEverywhere(ctx)
		cfg.FirewallEnabled = false
		cfg.FirewallStale = false
		cfg.FirewallAppliedAt = time.Now().UTC().Format(time.RFC3339)
		cfg.FirewallPrefixCount = 0
		cfg.FirewallAllowCount = 0
		cfg.FirewallSkippedASNs = skipASNs
		cfg.FirewallNodes = nodes
		return nil
	}

	blocked := map[int64]struct{}{}
	for _, item := range cfg.Items {
		if item.Blocked && item.ASN > 0 {
			blocked[item.ASN] = struct{}{}
		}
	}
	path := findDatacenterASNMMDB()
	if path == "" {
		return fmt.Errorf("GeoLite2-ASN.mmdb not found")
	}
	prefixes, err := collectBlockedDatacenterPrefixes(path, blocked, protect.SkipASNs)
	if err != nil {
		return err
	}
	prefixes = filterPrefixesAvoidingAllowIPs(prefixes, protect.AllowIPs)
	if err := writeLinesFile(allowPath, protect.AllowIPs); err != nil {
		return err
	}
	if err := writeLinesFile(prefixPath, prefixes); err != nil {
		return err
	}
	if err := writeIPSetRestoreFile(restorePath, protect.AllowIPs, prefixes); err != nil {
		return err
	}
	nodes := s.applyDatacenterFirewallToNodes(ctx, "apply", allowPath, prefixPath, restorePath, scriptPath, sshPorts)
	cfg.FirewallEnabled = true
	cfg.FirewallStale = false
	cfg.FirewallAppliedAt = time.Now().UTC().Format(time.RFC3339)
	cfg.FirewallPrefixCount = len(prefixes)
	cfg.FirewallAllowCount = len(protect.AllowIPs)
	cfg.FirewallSkippedASNs = skipASNs
	cfg.FirewallNodes = nodes
	return nil
}

func (s *Server) handleAdminSecurityGatewayDatacenterASNFirewall(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
		Apply   bool  `json:"apply"`
		Remove  bool  `json:"remove"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	current := s.loadDatacenterASNSettings(r.Context())
	enable := current.FirewallEnabled
	if req.Enabled != nil {
		enable = *req.Enabled
	}
	if req.Remove {
		enable = false
	}
	if req.Apply {
		enable = true
	}
	if err := s.syncDatacenterFirewall(r.Context(), &current, enable); err != nil {
		http.Error(w, "failed to update datacenter firewall: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.saveDatacenterASNSettings(r.Context(), current); err != nil {
		http.Error(w, "failed to save datacenter ASN list", http.StatusInternalServerError)
		return
	}
	action := "firewall_remove"
	if enable {
		action = "firewall_apply"
	}
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UPDATE_GATEWAY_DATACENTER_ASN", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
		"action":       action,
		"prefix_count": current.FirewallPrefixCount,
		"allow_count":  current.FirewallAllowCount,
		"skipped_asns": current.FirewallSkippedASNs,
		"nodes":        current.FirewallNodes,
	})
	s.writeDatacenterASNResponse(w, current)
}

func (s *Server) handleAdminSecurityGatewayDatacenterASNUnblockAll(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	current := s.loadDatacenterASNSettings(r.Context())
	current.Enabled = false
	current.FirewallEnabled = false
	current.FirewallStale = false
	current.TimerEnabled = false
	current.TimerLastStatus = "idle"
	current.Items = []datacenterASNItem{}
	if err := s.saveDatacenterASNSettings(r.Context(), current); err != nil {
		http.Error(w, "failed to save datacenter ASN list", http.StatusInternalServerError)
		return
	}
	s.invalidateGatewayPolicyCache()
	nodes := s.flushDatacenterFirewallEverywhere(r.Context())
	current.FirewallNodes = nodes
	current.FirewallPrefixCount = 0
	current.FirewallAllowCount = 0
	current.FirewallAppliedAt = time.Now().UTC().Format(time.RFC3339)
	_ = s.saveDatacenterASNSettings(r.Context(), current)
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UPDATE_GATEWAY_DATACENTER_ASN", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
		"action": "unblock_all",
		"count":  len(current.Items),
		"nodes":  nodes,
	})
	s.writeDatacenterASNResponse(w, current)
}

func annotateDatacenterASNItems(items []datacenterASNItem, skip map[int64]string) []datacenterASNItem {
	out := make([]datacenterASNItem, 0, len(items))
	for _, item := range items {
		_, item.Protected = skip[item.ASN]
		out = append(out, item)
	}
	return out
}
