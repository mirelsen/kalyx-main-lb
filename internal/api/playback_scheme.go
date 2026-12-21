package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	neturl "net/url"
	"strings"

	"kalyx/internal/storage"
)

func normalizePlaybackScheme(scheme string) string {
	switch strings.ToLower(strings.TrimSpace(scheme)) {
	case "http":
		return "http"
	case "https":
		return "https"
	default:
		return ""
	}
}

func requestPlaybackScheme(r *http.Request) string {
	if r == nil {
		return "http"
	}
	proto := strings.ToLower(strings.TrimSpace(strings.Split(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), ",")[0]))
	if proto == "https" || r.TLS != nil {
		return "https"
	}
	cfVisitor := strings.TrimSpace(r.Header.Get("CF-Visitor"))
	if cfVisitor != "" {
		var cf map[string]any
		if json.Unmarshal([]byte(cfVisitor), &cf) == nil {
			if scheme, _ := cf["scheme"].(string); strings.EqualFold(strings.TrimSpace(scheme), "https") {
				return "https"
			}
		}
	}
	return "http"
}

func (s *Server) playbackSchemeFromRequest(r *http.Request) string {
	if r != nil && r.URL != nil {
		if q := normalizePlaybackScheme(r.URL.Query().Get("scheme")); q != "" {
			return q
		}
	}
	return requestPlaybackScheme(r)
}

func (s *Server) buildPublicBaseURLWithOwnerScheme(r *http.Request, ownerUserID int64, scheme string) string {
	scheme = normalizePlaybackScheme(scheme)
	if scheme == "" {
		scheme = requestPlaybackScheme(r)
	}
	mainCfg := s.readMainSettingsSnapshot()
	host := strings.TrimSpace(s.resolveStreamHostFromRequestWithOwner(r, ownerUserID))
	if normalized := storage.NormalizeDNSHostname(host); normalized != "" {
		host = normalized
	}
	if scheme == "https" && !hasLocalCertForHost(host) {
		scheme = "http"
	}
	port := strings.TrimSpace(mainCfg.StreamHTTPPort)
	defaultPort := "80"
	if scheme == "https" {
		port = strings.TrimSpace(mainCfg.StreamHTTPSPort)
		defaultPort = "443"
	}
	if port == "" {
		port = defaultPort
	}
	if port == defaultPort {
		return fmt.Sprintf("%s://%s", scheme, host)
	}
	return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, port))
}

func (s *Server) coercePlaybackTargetScheme(ctx context.Context, target, scheme string) string {
	scheme = normalizePlaybackScheme(scheme)
	target = strings.TrimSpace(target)
	if scheme == "" || target == "" {
		return target
	}
	u, err := neturl.Parse(target)
	if err != nil || u == nil || strings.TrimSpace(u.Hostname()) == "" {
		return target
	}
	if strings.EqualFold(strings.TrimSpace(u.Scheme), scheme) {
		return strings.TrimRight(target, "/")
	}
	host := strings.TrimSpace(u.Hostname())
	httpPort, httpsPort := "80", "443"
	if nodes, err := s.repo.ListLBNodes(ctx); err == nil {
		dnsHostByNodeID := map[int64]string{}
		if entries, dnsErr := s.repo.ListDNSEntries(ctx); dnsErr == nil {
			for _, entry := range entries {
				if entry.LBNodeID == nil || *entry.LBNodeID <= 0 {
					continue
				}
				if h := strings.TrimSpace(entry.Hostname); h != "" {
					if _, exists := dnsHostByNodeID[*entry.LBNodeID]; !exists {
						dnsHostByNodeID[*entry.LBNodeID] = h
					}
				}
			}
		}
		for _, node := range nodes {
			md := parseServerMetadata(node.Metadata)
			candidates := []string{
				strings.TrimSpace(dnsHostByNodeID[node.ID]),
				strings.TrimSpace(md.PublicDomain),
				strings.TrimSpace(node.PublicIP),
			}
			matched := false
			for _, candidate := range candidates {
				if strings.EqualFold(strings.TrimSpace(candidate), host) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
			if p := strings.TrimSpace(md.StreamHTTPPort); p != "" {
				httpPort = p
			}
			if p := strings.TrimSpace(md.StreamHTTPSPort); p != "" {
				httpsPort = p
			}
			break
		}
	}
	port := httpPort
	defaultPort := "80"
	if scheme == "https" {
		port = httpsPort
		defaultPort = "443"
	}
	if port == "" {
		port = defaultPort
	}
	u.Scheme = scheme
	if port == defaultPort {
		u.Host = host
	} else {
		u.Host = net.JoinHostPort(host, port)
	}
	return strings.TrimRight(u.String(), "/")
}
