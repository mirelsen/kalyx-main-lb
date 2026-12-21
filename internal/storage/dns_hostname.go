package storage

import (
	"net"
	"strings"
)

// NormalizeDNSHostname strips scheme, path, query and trailing slash from a DNS value.
func NormalizeDNSHostname(raw string) string {
	host := strings.ToLower(strings.TrimSpace(raw))
	if host == "" {
		return ""
	}
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimSpace(host)
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host = host[:i]
	}
	host = strings.TrimSpace(host)
	host = strings.Trim(host, ".")
	if host == "" {
		return ""
	}
	if parsedHost, _, err := net.SplitHostPort(host); err == nil && strings.TrimSpace(parsedHost) != "" {
		host = parsedHost
	}
	return strings.Trim(strings.TrimSpace(host), "[]")
}

func normalizeDNSEntryHostname(item *DNSEntry) {
	if item == nil {
		return
	}
	item.Hostname = NormalizeDNSHostname(item.Hostname)
}
