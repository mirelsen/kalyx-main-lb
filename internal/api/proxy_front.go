package api

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/storage"
)

type proxyFrontConfig struct {
	Kind              string
	LBID              int64
	UpstreamHost      string
	UpstreamSNI       string
	UpstreamHTTPPort  int
	UpstreamHTTPSPort int
	ListenHTTPPorts   []int
	ListenHTTPSPorts  []int
	TLSHosts          []string
	DisableHTTP       bool
}

func uniquePositivePorts(values ...int) []int {
	seen := map[int]bool{}
	out := make([]int, 0, len(values))
	for _, port := range values {
		if port < 1 || port > 65535 || seen[port] {
			continue
		}
		seen[port] = true
		out = append(out, port)
	}
	sort.Ints(out)
	return out
}

func parsePortOrDefault(raw string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	return normalizePortOrDefault(n, fallback)
}

func metadataInt64(metadata map[string]any, key string) int64 {
	if metadata == nil {
		return 0
	}
	if n, ok := numberFromAny(metadata[key]); ok {
		return int64(n)
	}
	return 0
}

func (s *Server) resolveProxyFrontConfig(ctx context.Context, node storage.ProxyNode, fallbackUpstream string, fallbackHTTPSPort int, tlsHost string, disableHTTP bool, forceHTTP bool) (proxyFrontConfig, error) {
	metadata := parseProxyMetadata(node.Metadata)
	cfg := proxyFrontConfig{
		Kind:              "main",
		UpstreamHTTPSPort: normalizePortOrDefault(fallbackHTTPSPort, 443),
		DisableHTTP:       disableHTTP,
	}
	if kind := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", metadata["upstream_kind"]))); kind == "lb" {
		cfg.Kind = "lb"
	}
	cfg.LBID = metadataInt64(metadata, "upstream_lb_id")
	if cfg.Kind == "lb" && cfg.LBID <= 0 {
		return cfg, fmt.Errorf("proxy lb target is required")
	}

	mainCfg := s.readMainSettingsSnapshot()
	mainHTTP := parsePortOrDefault(mainCfg.StreamHTTPPort, 80)
	mainHTTPS := parsePortOrDefault(mainCfg.StreamHTTPSPort, 443)
	cfg.UpstreamHTTPPort = mainHTTP
	if cfg.UpstreamHTTPSPort <= 0 {
		cfg.UpstreamHTTPSPort = mainHTTPS
	}

	upstreamHost := strings.TrimSpace(fallbackUpstream)
	if upstreamHost == "" {
		upstreamHost = strings.TrimSpace(fmt.Sprintf("%v", metadata["main_dns_upstream"]))
	}
	if cfg.Kind == "lb" {
		lb, err := s.repo.GetLBNodeByID(ctx, cfg.LBID)
		if err != nil {
			return cfg, fmt.Errorf("proxy lb target not found")
		}
		md := parseServerMetadata(lb.Metadata)
		upstreamHost = strings.TrimSpace(lb.PublicIP)
		if upstreamHost == "" {
			upstreamHost = strings.TrimSpace(lb.Name)
		}
		cfg.UpstreamSNI = strings.TrimSpace(md.PublicDomain)
		if cfg.UpstreamSNI == "" {
			cfg.UpstreamSNI = upstreamHost
		}
		cfg.UpstreamHTTPPort = parsePortOrDefault(md.StreamHTTPPort, 80)
		cfg.UpstreamHTTPSPort = parsePortOrDefault(md.StreamHTTPSPort, 443)
		cfg.ListenHTTPPorts = uniquePositivePorts(80, mainHTTP, cfg.UpstreamHTTPPort)
		cfg.ListenHTTPSPorts = uniquePositivePorts(443, mainHTTPS, cfg.UpstreamHTTPSPort, metadataInt(metadata, "https_port", 443))
	} else {
		if upstreamHost == "" || upstreamHost == "<nil>" {
			upstreamHost = s.resolveDefaultProxyMainUpstream(ctx)
		}
		normalized, err := normalizeProxyUpstreamHost(upstreamHost)
		if err != nil {
			return cfg, err
		}
		upstreamHost = normalized
		cfg.UpstreamHTTPPort = mainHTTP
		if port := metadataInt(metadata, "upstream_https_port", 0); port > 0 {
			cfg.UpstreamHTTPSPort = port
		} else {
			cfg.UpstreamHTTPSPort = mainHTTPS
		}
		cfg.ListenHTTPPorts = uniquePositivePorts(80, mainHTTP)
		cfg.ListenHTTPSPorts = uniquePositivePorts(443, mainHTTPS, metadataInt(metadata, "https_port", 443))
	}
	cfg.UpstreamHost = upstreamHost
	if strings.TrimSpace(cfg.UpstreamSNI) == "" {
		cfg.UpstreamSNI = upstreamHost
	}

	hosts := make([]string, 0)
	seenHost := map[string]bool{}
	addHost := func(host string) {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" || host == "<nil>" || seenHost[host] {
			return
		}
		seenHost[host] = true
		hosts = append(hosts, host)
	}
	addHost(tlsHost)
	addHost(fmt.Sprintf("%v", metadata["tls_dns_host"]))
	if entries, err := s.repo.ListDNSEntries(ctx); err == nil {
		for _, entry := range entries {
			if entry.ProxyNodeID == nil || *entry.ProxyNodeID != node.ID {
				continue
			}
			addHost(entry.Hostname)
		}
	}
	cfg.TLSHosts = hosts
	if forceHTTP {
		cfg.DisableHTTP = false
	} else if disableHTTP && len(cfg.TLSHosts) > 0 {
		cfg.DisableHTTP = true
	}
	return cfg, nil
}

func proxyNginxLocationBlock(upstreamURL, upstreamSNI string) string {
	return fmt.Sprintf(`
    location / {
        proxy_pass %s;
        proxy_redirect off;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $http_host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Original-Scheme $scheme;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $host;
        proxy_set_header X-Forwarded-Port $server_port;
        proxy_ssl_server_name on;
        proxy_ssl_name %s;
        proxy_pass_request_headers on;
        proxy_max_temp_file_size 0;
        proxy_connect_timeout 90s;
        proxy_send_timeout 90s;
        proxy_read_timeout 90s;
        proxy_buffer_size 4k;
        proxy_buffers 4 32k;
        proxy_busy_buffers_size 64k;
        proxy_temp_file_write_size 64k;
    }`, upstreamURL, upstreamSNI)
}

func (s *Server) applyProxyNginxConfig(ctx context.Context, node storage.ProxyNode, upstreamHost string, upstreamHTTPSPort int, tlsHost string, disableHTTP bool, httpsPort int, forceHTTP bool) (string, error) {
	front, err := s.resolveProxyFrontConfig(ctx, node, upstreamHost, upstreamHTTPSPort, tlsHost, disableHTTP, forceHTTP)
	if err != nil {
		return "", err
	}
	httpUpstream := fmt.Sprintf("http://%s:%d", front.UpstreamHost, front.UpstreamHTTPPort)
	httpsUpstream := fmt.Sprintf("https://%s:%d", front.UpstreamHost, front.UpstreamHTTPSPort)
	if front.Kind != "lb" {
		// Existing MAIN-facing proxies already send both listeners to the HTTPS upstream.
		httpUpstream = httpsUpstream
	}
	httpLocation := proxyNginxLocationBlock(httpUpstream, front.UpstreamSNI)
	httpsLocation := proxyNginxLocationBlock(httpsUpstream, front.UpstreamSNI)

	var conf strings.Builder
	if !front.DisableHTTP {
		for _, port := range front.ListenHTTPPorts {
			conf.WriteString("server {\n")
			conf.WriteString(fmt.Sprintf("    listen %d default_server;\n", port))
			conf.WriteString(fmt.Sprintf("    listen [::]:%d default_server;\n", port))
			conf.WriteString("    server_name _;\n")
			conf.WriteString("    client_max_body_size 10m;\n")
			conf.WriteString("    client_body_buffer_size 128k;\n")
			conf.WriteString("    client_body_timeout 12s;\n")
			conf.WriteString("    keepalive_timeout 15s;\n")
			conf.WriteString("    send_timeout 10s;\n")
			if port == 80 {
				conf.WriteString("    location /.well-known/acme-challenge/ {\n        root /var/www/certbot;\n        try_files $uri =404;\n    }\n")
			}
			conf.WriteString(httpLocation)
			conf.WriteString("\n}\n")
		}
	} else {
		conf.WriteString("# HTTP listener disabled by proxy settings.\n")
		conf.WriteString("server {\n    listen 80 default_server;\n    listen [::]:80 default_server;\n    server_name _;\n    location /.well-known/acme-challenge/ {\n        root /var/www/certbot;\n        try_files $uri =404;\n    }\n    location / { return 404; }\n}\n")
	}

	tlsHostsCSV := strings.Join(front.TLSHosts, " ")
	httpsPortsCSV := ""
	for i, port := range front.ListenHTTPSPorts {
		if i > 0 {
			httpsPortsCSV += " "
		}
		httpsPortsCSV += strconv.Itoa(port)
	}
	listenPorts := append([]int{}, front.ListenHTTPPorts...)
	listenPorts = append(listenPorts, front.ListenHTTPSPorts...)
	openPortsCSV := ""
	for i, port := range uniquePositivePorts(listenPorts...) {
		if i > 0 {
			openPortsCSV += " "
		}
		openPortsCSV += strconv.Itoa(port)
	}
	httpsBlock := fmt.Sprintf(`server {
    listen __HTTPS_PORT__ ssl http2;
    listen [::]:__HTTPS_PORT__ ssl http2;
    server_name __TLS_HOST__;
    ssl_certificate /etc/letsencrypt/live/__TLS_HOST__/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/__TLS_HOST__/privkey.pem;
    ssl_session_timeout 1d;
    ssl_session_cache shared:SSL:10m;
    ssl_protocols TLSv1.2 TLSv1.3;
%s
}
`, httpsLocation)

	script := fmt.Sprintf(`
set -e
mkdir -p /var/www/certbot /tmp
cat >/etc/nginx/sites-available/kalyx-proxy.conf <<'EOF'
%s
EOF
cat >/tmp/kalyx-proxy-https.tpl <<'EOF'
%s
EOF
TLS_HOSTS=%s
HTTPS_PORTS=%s
for TLS_HOST in $TLS_HOSTS; do
  if [ -f "/etc/letsencrypt/live/${TLS_HOST}/fullchain.pem" ] && [ -f "/etc/letsencrypt/live/${TLS_HOST}/privkey.pem" ]; then
    for HTTPS_PORT in $HTTPS_PORTS; do
      sed -e "s|__TLS_HOST__|${TLS_HOST}|g" -e "s|__HTTPS_PORT__|${HTTPS_PORT}|g" /tmp/kalyx-proxy-https.tpl >> /etc/nginx/sites-available/kalyx-proxy.conf
    done
  fi
done
rm -f /tmp/kalyx-proxy-https.tpl
for p in %s; do
  if command -v ufw >/dev/null 2>&1; then ufw allow ${p}/tcp >/dev/null 2>&1 || true; fi
  iptables -C INPUT -p tcp --dport ${p} -j ACCEPT >/dev/null 2>&1 || iptables -I INPUT -p tcp --dport ${p} -j ACCEPT >/dev/null 2>&1 || true
done
ln -sf /etc/nginx/sites-available/kalyx-proxy.conf /etc/nginx/sites-enabled/kalyx-proxy.conf
rm -f /etc/nginx/sites-enabled/default
nginx -t
systemctl restart nginx
echo PROXY_NGINX_OK
`, conf.String(), httpsBlock, shellSingleQuote(tlsHostsCSV), shellSingleQuote(httpsPortsCSV), openPortsCSV)

	out, runErr := s.runProxySSH(ctx, node, "bash -lc "+shellSingleQuote(script), 90*time.Second)
	if runErr != nil {
		return out, runErr
	}
	if front.Kind == "lb" && front.LBID > 0 {
		lbPorts := uniquePositivePorts(front.UpstreamHTTPPort, front.UpstreamHTTPSPort)
		lbCSV := ""
		for i, port := range lbPorts {
			if i > 0 {
				lbCSV += " "
			}
			lbCSV += strconv.Itoa(port)
		}
		lbScript := fmt.Sprintf(`
set -e
for p in %s; do
  if command -v ufw >/dev/null 2>&1; then ufw allow ${p}/tcp >/dev/null 2>&1 || true; fi
  iptables -C INPUT -p tcp --dport ${p} -j ACCEPT >/dev/null 2>&1 || iptables -I INPUT -p tcp --dport ${p} -j ACCEPT >/dev/null 2>&1 || true
done
echo LB_PORTS_OK
`, lbCSV)
		if lbOut, lbErr := s.runLBSSH(ctx, front.LBID, "bash -lc "+shellSingleQuote(lbScript), 45*time.Second); lbErr != nil {
			return strings.TrimSpace(out + "\n" + lbOut), fmt.Errorf("proxy applied but failed to open lb ports: %w", lbErr)
		} else {
			out = strings.TrimSpace(out + "\n" + lbOut)
		}
	}
	_ = httpsPort
	return out, nil
}

func (s *Server) findProxyFrontForLB(ctx context.Context, lbID int64) (storage.ProxyNode, proxyFrontConfig, bool) {
	if lbID <= 0 {
		return storage.ProxyNode{}, proxyFrontConfig{}, false
	}
	nodes, err := s.repo.ListProxyNodes(ctx)
	if err != nil {
		return storage.ProxyNode{}, proxyFrontConfig{}, false
	}
	for _, node := range nodes {
		if !strings.EqualFold(strings.TrimSpace(node.Status), "ONLINE") && !strings.EqualFold(strings.TrimSpace(node.Status), "PROVISIONING") {
			// Keep OFFLINE proxies usable for redirect host if they were configured; skip ERROR.
			if strings.EqualFold(strings.TrimSpace(node.Status), "ERROR") {
				continue
			}
		}
		metadata := parseProxyMetadata(node.Metadata)
		if strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", metadata["upstream_kind"]))) != "lb" {
			continue
		}
		if metadataInt64(metadata, "upstream_lb_id") != lbID {
			continue
		}
		front, cfgErr := s.resolveProxyFrontConfig(ctx, node, "", 443, "", metadataBool(metadata, "disable_http_listener", false), false)
		if cfgErr != nil {
			continue
		}
		return node, front, true
	}
	return storage.ProxyNode{}, proxyFrontConfig{}, false
}

func (s *Server) proxyActiveDNSHost(ctx context.Context, proxyID int64) string {
	if proxyID <= 0 {
		return ""
	}
	entries, err := s.repo.ListDNSEntries(ctx)
	if err != nil {
		return ""
	}
	var fallback string
	for _, entry := range entries {
		if entry.ProxyNodeID == nil || *entry.ProxyNodeID != proxyID {
			continue
		}
		host := strings.TrimSpace(entry.Hostname)
		if host == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(entry.State), "ACTIVE") {
			return host
		}
		if fallback == "" {
			fallback = host
		}
	}
	return fallback
}

func (s *Server) applyProxyFrontToRedirect(ctx context.Context, lbID int64, host, scheme, port, defaultPort string) (string, string, string, string) {
	proxyNode, front, ok := s.findProxyFrontForLB(ctx, lbID)
	if !ok {
		return host, scheme, port, defaultPort
	}
	if proxyHost := s.proxyActiveDNSHost(ctx, proxyNode.ID); proxyHost != "" {
		host = proxyHost
	}
	if strings.EqualFold(scheme, "https") {
		if len(front.ListenHTTPSPorts) > 0 {
			port = strconv.Itoa(front.ListenHTTPSPorts[0])
			for _, candidate := range front.ListenHTTPSPorts {
				if candidate == front.UpstreamHTTPSPort {
					port = strconv.Itoa(candidate)
					break
				}
			}
		}
		defaultPort = "443"
	} else if len(front.ListenHTTPPorts) > 0 {
		port = strconv.Itoa(front.UpstreamHTTPPort)
		defaultPort = "80"
	}
	return host, scheme, port, defaultPort
}
