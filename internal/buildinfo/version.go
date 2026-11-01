package buildinfo

import (
	"os"
	"os/exec"
	"strings"
)

func CodeVersion() string {
	// Prefer live git HEAD so a stale KALYX_VERSION / VERSION stamp cannot
	// hide that MAIN moved forward. LBs usually have no .git and keep using
	// the version stamped at their last UI update.
	for _, dir := range []string{"/app", "/root/kalyx", "."} {
		if v := gitHead(dir); v != "" {
			return v
		}
	}
	if v := normalizeVersion(os.Getenv("KALYX_VERSION")); v != "" {
		return v
	}
	for _, path := range []string{"VERSION", "/app/VERSION", "/root/kalyx/VERSION"} {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if v := normalizeVersion(string(b)); v != "" {
			return v
		}
	}
	return ""
}

func PersistVersionFile(path, version string) {
	version = normalizeVersion(version)
	path = strings.TrimSpace(path)
	if version == "" || path == "" {
		return
	}
	_ = os.WriteFile(path, []byte(version+"\n"), 0o644)
}

func SameVersion(a, b string) bool {
	return normalizeVersion(a) != "" && normalizeVersion(a) == normalizeVersion(b)
}

func gitHead(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	if _, err := os.Stat(dir + "/.git"); err != nil {
		return ""
	}
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--short", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return normalizeVersion(string(out))
}

func normalizeVersion(raw string) string {
	line := strings.TrimSpace(raw)
	if line == "" {
		return ""
	}
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	return strings.ToLower(line)
}
