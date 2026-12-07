package main

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	presenceDumpHeaderPrefix = "# kalyx-presence-v1 ts="
	presenceDumpMaxAge       = 8 * time.Second
	defaultPresenceDumpPath  = "/var/lib/kalyx/presence/established-ips"
)

func readEstablishedClientIPv4Set(listenPorts map[int]struct{}) (map[string]bool, error) {
	out := map[string]bool{}
	if err := appendEstablishedClientIPsFromProc(out, "/proc/net/tcp", listenPorts); err != nil {
		return out, err
	}
	_ = appendEstablishedClientIPsFromProc(out, "/proc/net/tcp6", listenPorts)
	return out, nil
}

func appendEstablishedClientIPsFromProc(out map[string]bool, path string, listenPorts map[int]struct{}) error {
	if out == nil {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if first {
			first = false
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		if strings.TrimSpace(fields[3]) != "01" { // TCP_ESTABLISHED
			continue
		}
		_, localPort, localErr := parseProcNetTCPEndpoint(strings.TrimSpace(fields[1]))
		if localErr != nil {
			continue
		}
		if _, ok := listenPorts[localPort]; !ok {
			continue
		}
		remoteIP, _, remoteErr := parseProcNetTCPEndpoint(strings.TrimSpace(fields[2]))
		if remoteErr != nil {
			continue
		}
		remoteIP = normalizePresenceIP(remoteIP)
		if remoteIP == "" {
			continue
		}
		out[remoteIP] = true
	}
	return sc.Err()
}

func parseProcNetTCPEndpoint(raw string) (string, int, error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return "", 0, fmt.Errorf("invalid endpoint")
	}
	ipHex := strings.TrimSpace(parts[0])
	portHex := strings.TrimSpace(parts[1])
	port, err := strconv.ParseInt(portHex, 16, 32)
	if err != nil {
		return "", 0, err
	}
	ip, ipErr := parseProcNetIP(ipHex)
	if ipErr != nil {
		return "", 0, ipErr
	}
	return ip, int(port), nil
}

func parseProcNetIP(ipHex string) (string, error) {
	ipHex = strings.TrimSpace(ipHex)
	switch len(ipHex) {
	case 8:
		b0, err0 := strconv.ParseUint(ipHex[0:2], 16, 8)
		b1, err1 := strconv.ParseUint(ipHex[2:4], 16, 8)
		b2, err2 := strconv.ParseUint(ipHex[4:6], 16, 8)
		b3, err3 := strconv.ParseUint(ipHex[6:8], 16, 8)
		if err0 != nil || err1 != nil || err2 != nil || err3 != nil {
			return "", fmt.Errorf("invalid ip bytes")
		}
		return fmt.Sprintf("%d.%d.%d.%d", b3, b2, b1, b0), nil
	case 32:
		raw := make([]byte, 16)
		for i := 0; i < 16; i++ {
			v, err := strconv.ParseUint(ipHex[i*2:i*2+2], 16, 8)
			if err != nil {
				return "", fmt.Errorf("invalid ipv6 bytes")
			}
			raw[i] = byte(v)
		}
		// /proc/net/tcp6 stores each 32-bit group little-endian.
		for i := 0; i < 16; i += 4 {
			raw[i], raw[i+3] = raw[i+3], raw[i]
			raw[i+1], raw[i+2] = raw[i+2], raw[i+1]
		}
		ip := net.IP(raw)
		if v4 := ip.To4(); v4 != nil {
			return v4.String(), nil
		}
		return ip.String(), nil
	default:
		return "", fmt.Errorf("unsupported ip hex")
	}
}

func normalizePresenceIP(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	raw = strings.Trim(raw, "[]")
	if strings.HasPrefix(strings.ToLower(raw), "::ffff:") {
		raw = raw[7:]
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return raw
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.String()
}

func writePresenceDumpFile(path string, ips map[string]bool, now time.Time) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("empty presence dump path")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	keys := make([]string, 0, len(ips))
	for ip, ok := range ips {
		if !ok {
			continue
		}
		ip = normalizePresenceIP(ip)
		if ip == "" {
			continue
		}
		keys = append(keys, ip)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(presenceDumpHeaderPrefix)
	b.WriteString(strconv.FormatInt(now.UTC().Unix(), 10))
	b.WriteByte('\n')
	for _, ip := range keys {
		b.WriteString(ip)
		b.WriteByte('\n')
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readPresenceDumpFile(path string, now time.Time, maxAge time.Duration) (map[string]bool, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if maxAge <= 0 {
		maxAge = presenceDumpMaxAge
	}
	out := map[string]bool{}
	ts := int64(0)
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if i == 0 || strings.HasPrefix(line, "#") {
			if strings.HasPrefix(line, presenceDumpHeaderPrefix) {
				parsed, convErr := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, presenceDumpHeaderPrefix)), 10, 64)
				if convErr == nil {
					ts = parsed
				}
			}
			continue
		}
		ip := normalizePresenceIP(line)
		if ip != "" {
			out[ip] = true
		}
	}
	if ts <= 0 {
		return nil, false
	}
	written := time.Unix(ts, 0).UTC()
	if now.UTC().Sub(written) > maxAge {
		return nil, false
	}
	return out, true
}
