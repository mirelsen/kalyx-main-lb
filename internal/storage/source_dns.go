package storage

import (
	"net"
	"net/url"
	"strings"
)

// NormalizeSourceDNS extracts a host, or host:port, from a DNS, host, or source URL.
func NormalizeSourceDNS(raw string) string {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "://") {
		parsed, err := url.Parse(raw)
		if err != nil || strings.TrimSpace(parsed.Host) == "" {
			return ""
		}
		return normalizeDNSHostPort(parsed.Hostname(), parsed.Port())
	}
	if at := strings.LastIndex(raw, "@"); at >= 0 {
		raw = raw[at+1:]
	}
	if i := strings.IndexAny(raw, "/?#"); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if host, port, err := net.SplitHostPort(raw); err == nil {
		return normalizeDNSHostPort(host, port)
	}
	return normalizeDNSHostPort(raw, "")
}

func normalizeDNSHostPort(host, port string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	port = strings.TrimSpace(port)
	if host == "" || strings.ContainsAny(host, " /\\") {
		return ""
	}
	if ip := net.ParseIP(host); ip == nil && !strings.Contains(host, ".") {
		return ""
	}
	if port == "" {
		return host
	}
	return net.JoinHostPort(host, port)
}

// SourceURLMatchesDNS reports whether a source URL uses the given DNS or host:port.
func SourceURLMatchesDNS(sourceURL, dns string) bool {
	want := NormalizeSourceDNS(dns)
	if want == "" {
		return false
	}
	wantHost, wantPort, splitErr := net.SplitHostPort(want)
	if splitErr != nil {
		wantHost = want
		wantPort = ""
	}
	gotHost, gotPort := sourceURLHostPort(sourceURL)
	if gotHost == "" || gotHost != wantHost {
		return false
	}
	if wantPort == "" {
		return true
	}
	return gotPort == wantPort
}

func sourceURLHostPort(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if parsed, err := url.Parse(raw); err == nil && strings.TrimSpace(parsed.Host) != "" {
		return strings.ToLower(parsed.Hostname()), parsed.Port()
	}
	value := raw
	if i := strings.Index(value, "://"); i >= 0 {
		value = value[i+3:]
	}
	if at := strings.LastIndex(value, "@"); at >= 0 {
		value = value[at+1:]
	}
	if i := strings.IndexAny(value, "/?#"); i >= 0 {
		value = value[:i]
	}
	value = strings.ToLower(strings.TrimSpace(value))
	if host, port, err := net.SplitHostPort(value); err == nil {
		return strings.ToLower(host), port
	}
	return value, ""
}
