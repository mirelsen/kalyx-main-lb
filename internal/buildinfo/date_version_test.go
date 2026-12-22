package buildinfo

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDateVersionUsesDayAndSameDaySuffix(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test")
	first := commitAt(t, dir, "one", "2026-12-22T10:00:00+02:00")
	second := commitAt(t, dir, "two", "2026-12-22T18:00:00+02:00")
	third := commitAt(t, dir, "three", "2026-12-23T09:00:00+02:00")

	if got := DateVersion(dir, first); got != "221226" {
		t.Fatalf("first = %q", got)
	}
	if got := DateVersion(dir, second); got != "221226.1" {
		t.Fatalf("second = %q", got)
	}
	if got := DateVersion(dir, third); got != "231226" {
		t.Fatalf("third = %q", got)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_COMMITTER_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_EMAIL=test@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v (%s)", args, err, out)
	}
}

func commitAt(t *testing.T, dir, name, stamp string) string {
	t.Helper()
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", name+".txt")
	cmd := exec.Command("git", "commit", "-m", name)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_COMMITTER_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("commit: %v (%s)", err, out)
	}
	head, err := GitOutput(dir, "rev-parse", "--short", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return head
}
