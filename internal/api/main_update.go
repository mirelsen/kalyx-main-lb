package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"kalyx/internal/buildinfo"
)

const (
	mainUpdateContainer = "kalyx-main-ui-update"
	mainUpdateFetchTTL  = 45 * time.Second
)

type mainUpdateStatus struct {
	RunningCommit  string `json:"running_commit"`
	RunningVersion string `json:"running_version"`
	RemoteCommit   string `json:"remote_commit,omitempty"`
	RemoteVersion  string `json:"remote_version,omitempty"`
	UpdateNeeded   bool   `json:"update_needed"`
	Updating       bool   `json:"updating"`
	CheckError     string `json:"check_error,omitempty"`
	LastError      string `json:"last_error,omitempty"`
}

var (
	mainUpdateFetchMu   sync.Mutex
	mainUpdateFetchedAt time.Time
	mainUpdateRemote    string
	mainUpdateFetchErr  string
)

func (s *Server) handleAdminMainUpdate(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.mainUpdateStatus(r.Context(), false))
	case http.MethodPost:
		status := s.mainUpdateStatus(r.Context(), true)
		if status.Updating {
			writeJSON(w, http.StatusAccepted, status)
			return
		}
		if !status.UpdateNeeded && status.CheckError == "" {
			writeJSON(w, http.StatusOK, status)
			return
		}
		if err := s.startMainUIUpdate(r.Context()); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		status.Updating = true
		writeJSON(w, http.StatusAccepted, status)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) mainUpdateStatus(ctx context.Context, forceFetch bool) mainUpdateStatus {
	repo := s.mainRepoDir()
	running := buildinfo.RunningCommit()
	status := mainUpdateStatus{
		RunningCommit:  running,
		RunningVersion: buildinfo.DateVersion(repo, running),
		Updating:       s.mainUIUpdateRunning(ctx),
		LastError:      readMainUpdateLastError(repo),
	}
	if status.RunningVersion == "" {
		status.RunningVersion = running
	}
	remote, fetchErr := s.mainRemoteCommit(ctx, repo, forceFetch)
	if fetchErr != "" {
		status.CheckError = fetchErr
	}
	status.RemoteCommit = remote
	if remote != "" {
		status.RemoteVersion = buildinfo.DateVersion(repo, remote)
		if status.RemoteVersion == "" {
			status.RemoteVersion = remote
		}
	}
	if remote != "" && running != "" && !buildinfo.SameVersion(running, remote) {
		status.UpdateNeeded = true
	}
	if status.Updating {
		status.UpdateNeeded = true
	}
	return status
}

func (s *Server) mainRepoDir() string {
	for _, dir := range []string{"/app", "/root/kalyx"} {
		if st, err := os.Stat(filepath.Join(dir, ".git")); err == nil && st.IsDir() {
			return dir
		}
	}
	return "/app"
}

func (s *Server) mainRemoteCommit(ctx context.Context, repo string, force bool) (string, string) {
	mainUpdateFetchMu.Lock()
	defer mainUpdateFetchMu.Unlock()
	if !force && time.Since(mainUpdateFetchedAt) < mainUpdateFetchTTL && (mainUpdateRemote != "" || mainUpdateFetchErr != "") {
		return mainUpdateRemote, mainUpdateFetchErr
	}
	hostRepo := s.mainHostAppPath(ctx)
	cmd := "cd " + shellSingleQuote(hostRepo) + " && git fetch origin main && git rev-parse --short origin/main"
	out, err := s.runMainHostNetApply(ctx, cmd, 25*time.Second)
	mainUpdateFetchedAt = time.Now()
	if err != nil {
		mainUpdateRemote = ""
		mainUpdateFetchErr = strings.TrimSpace(err.Error())
		if mainUpdateFetchErr == "" {
			mainUpdateFetchErr = "git fetch failed"
		}
		return "", mainUpdateFetchErr
	}
	remote := buildinfoShort(out)
	if remote == "" {
		mainUpdateRemote = ""
		mainUpdateFetchErr = "origin/main is empty"
		return "", mainUpdateFetchErr
	}
	mainUpdateRemote = remote
	mainUpdateFetchErr = ""
	_ = repo
	return remote, ""
}

func buildinfoShort(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.ToLower(strings.TrimSpace(lines[i]))
		if line == "" {
			continue
		}
		ok := true
		for _, ch := range line {
			if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
				ok = false
				break
			}
		}
		if ok && len(line) >= 7 {
			return line
		}
	}
	return ""
}

func (s *Server) mainUIUpdateRunning(ctx context.Context) bool {
	out, err := s.runMainLocalApply(ctx, "docker ps --filter name=^/"+mainUpdateContainer+"$ --format '{{.Names}}'", 8*time.Second)
	if err != nil {
		return false
	}
	return strings.TrimSpace(out) == mainUpdateContainer
}

func (s *Server) startMainUIUpdate(ctx context.Context) error {
	if s.mainUIUpdateRunning(ctx) {
		return nil
	}
	hostRepo := s.mainHostAppPath(ctx)
	logPath := filepath.ToSlash(filepath.Join(hostRepo, "data", "logs", "main-ui-update.log"))
	statePath := filepath.ToSlash(filepath.Join(hostRepo, "data", "logs", "main-ui-update.state"))
	script := strings.Join([]string{
		"set -e",
		"mkdir -p " + shellSingleQuote(filepath.ToSlash(filepath.Join(hostRepo, "data", "logs"))),
		"exec >>" + shellSingleQuote(logPath) + " 2>&1",
		"echo START $(date -u +%FT%TZ)",
		"cd " + shellSingleQuote(hostRepo),
		"git pull --ff-only origin main",
		"bash scripts/reconcile.sh",
		"echo OK > " + shellSingleQuote(statePath),
		"echo DONE $(date -u +%FT%TZ)",
	}, "\n")
	// If pull or reconcile fails, record the failure for the next status read.
	wrapped := "if bash -lc " + shellSingleQuote(script) + "; then exit 0; fi; echo FAIL > " + shellSingleQuote(statePath) + "; exit 1"
	img := s.mainAPIImage(ctx)
	inner := "chroot /host /bin/bash -lc " + shellSingleQuote(wrapped)
	cmd := "docker rm -f " + mainUpdateContainer + " >/dev/null 2>&1 || true; " +
		"docker run -d --rm --name " + mainUpdateContainer + " --privileged --network host -v /:/host --entrypoint /bin/bash " +
		shellSingleQuote(img) + " -lc " + shellSingleQuote(inner)
	if _, err := s.runMainLocalApply(ctx, cmd, 30*time.Second); err != nil {
		return fmt.Errorf("failed to start main update: %w", err)
	}
	_ = os.WriteFile(filepath.Join(s.mainRepoDir(), "data", "logs", "main-ui-update.state"), []byte("RUNNING\n"), 0o644)
	return nil
}

func readMainUpdateLastError(repo string) string {
	raw, err := os.ReadFile(filepath.Join(repo, "data", "logs", "main-ui-update.state"))
	if err != nil {
		return ""
	}
	state := strings.TrimSpace(string(raw))
	if state != "FAIL" {
		return ""
	}
	logRaw, logErr := os.ReadFile(filepath.Join(repo, "data", "logs", "main-ui-update.log"))
	if logErr != nil {
		return "update failed"
	}
	lines := strings.Split(strings.TrimSpace(string(logRaw)), "\n")
	if len(lines) == 0 {
		return "update failed"
	}
	last := strings.TrimSpace(lines[len(lines)-1])
	if last == "" {
		return "update failed"
	}
	if len(last) > 240 {
		last = last[len(last)-240:]
	}
	return last
}
