package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/storage"
)

type toolsBackupFileItem struct {
	Name         string `json:"name"`
	SizeBytes    int64  `json:"size_bytes"`
	ModifiedAt   string `json:"modified_at"`
	DownloadPath string `json:"download_path"`
}

type backupScheduleState struct {
	IntervalHours      int    `json:"interval_hours"`
	LastRunAt          string `json:"last_run_at"`
	IncludeLBSnapshots bool   `json:"include_lb_snapshots"`
}

type mainBackupContentOptions struct {
	IncludePostgresDump bool `json:"include_postgres_dump"`
	IncludeEnvFile      bool `json:"include_env_file"`
	IncludeDataDir      bool `json:"include_data_dir"`
	IncludeMainCerts    bool `json:"include_main_certificates"`
	IncludeLBSnapshots  bool `json:"include_lb_snapshots"`
}

func defaultMainBackupContentOptions() mainBackupContentOptions {
	return mainBackupContentOptions{
		IncludePostgresDump: true,
		IncludeEnvFile:      true,
		IncludeDataDir:      true,
		IncludeMainCerts:    false,
		IncludeLBSnapshots:  true,
	}
}

func (s *Server) handleAdminToolsBackupBootstrap(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	projectDir := resolveBackupProjectDir()
	backupDir := filepath.Join(projectDir, "data", "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		http.Error(w, "failed to prepare backup dir", http.StatusInternalServerError)
		return
	}
	items, err := listToolsBackupFiles(backupDir)
	if err != nil {
		http.Error(w, "failed to list backups", http.StatusInternalServerError)
		return
	}
	schedule, _ := s.loadBackupScheduleState(r.Context())
	lastRestoreAt, _ := s.repo.GetRuntimeSecret(r.Context(), mainBackupLastRestoreSecretKey)
	nodes, _ := s.repo.ListLBNodes(r.Context())
	lbNodes := make([]map[string]any, 0, len(nodes))
	for _, node := range nodes {
		if node.ID <= 0 {
			continue
		}
		lbNodes = append(lbNodes, map[string]any{
			"id":     node.ID,
			"name":   strings.TrimSpace(node.Name),
			"status": strings.TrimSpace(node.Status),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":           items,
		"lb_nodes":        lbNodes,
		"backup_schedule": schedule,
		"last_restore_at": strings.TrimSpace(lastRestoreAt),
	})
}

func (s *Server) handleAdminToolsBackupCreate(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	req := defaultMainBackupContentOptions()
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	item, warnings, err := s.createMainBackupArchive(r.Context(), req)
	if err != nil {
		http.Error(w, "failed to create backup: "+err.Error(), http.StatusBadGateway)
		return
	}
	_ = s.saveBackupLastRunAt(r.Context(), time.Now().UTC())
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "file": item, "warnings": warnings})
}

func (s *Server) handleAdminToolsBackupDownload(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	projectDir := resolveBackupProjectDir()
	backupDir := filepath.Join(projectDir, "data", "backups")
	rawName := strings.TrimSpace(r.URL.Query().Get("file"))
	name := filepath.Base(rawName)
	if rawName == "" || rawName != name || strings.Contains(name, "..") {
		http.Error(w, "invalid file", http.StatusBadRequest)
		return
	}
	if !strings.HasSuffix(strings.ToLower(name), ".tar.gz") {
		http.Error(w, "invalid backup extension", http.StatusBadRequest)
		return
	}
	fullPath := filepath.Join(backupDir, name)
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		http.Error(w, "backup not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", name))
	http.ServeFile(w, r, fullPath)
}

func (s *Server) handleAdminToolsBackupUpload(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	projectDir := resolveBackupProjectDir()
	backupDir := filepath.Join(projectDir, "data", "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		http.Error(w, "failed to prepare backup dir", http.StatusInternalServerError)
		return
	}
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		http.Error(w, "invalid multipart payload", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("backup")
	if err != nil {
		http.Error(w, "missing backup file", http.StatusBadRequest)
		return
	}
	defer file.Close()

	origName := strings.TrimSpace(header.Filename)
	base := filepath.Base(origName)
	if base == "" || base == "." || base == ".." {
		http.Error(w, "invalid filename", http.StatusBadRequest)
		return
	}
	if !strings.HasSuffix(strings.ToLower(base), ".tar.gz") {
		http.Error(w, "backup must be .tar.gz", http.StatusBadRequest)
		return
	}
	dstPath := filepath.Join(backupDir, base)
	if _, statErr := os.Stat(dstPath); statErr == nil {
		stamp := time.Now().UTC().Format("20060102-150405")
		base = strings.TrimSuffix(base, ".tar.gz") + "-" + stamp + ".tar.gz"
		dstPath = filepath.Join(backupDir, base)
	}
	dst, err := os.Create(dstPath)
	if err != nil {
		http.Error(w, "failed to create destination file", http.StatusInternalServerError)
		return
	}
	size, copyErr := io.Copy(dst, file)
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(dstPath)
		http.Error(w, "failed to save uploaded backup", http.StatusInternalServerError)
		return
	}
	info, err := os.Stat(dstPath)
	if err != nil {
		http.Error(w, "upload saved but stat failed", http.StatusInternalServerError)
		return
	}
	if size <= 0 {
		_ = os.Remove(dstPath)
		http.Error(w, "uploaded file is empty", http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"file": toolsBackupFileItem{
			Name:         base,
			SizeBytes:    info.Size(),
			ModifiedAt:   info.ModTime().UTC().Format(time.RFC3339),
			DownloadPath: "/api/admin/tools/backup/download?file=" + url.QueryEscape(base),
		},
	})
}

func (s *Server) handleAdminToolsBackupDelete(w http.ResponseWriter, r *http.Request) {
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
		File string `json:"file"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	name := filepath.Base(strings.TrimSpace(req.File))
	if name == "" || strings.Contains(name, "..") || !strings.HasSuffix(strings.ToLower(name), ".tar.gz") {
		http.Error(w, "invalid backup file", http.StatusBadRequest)
		return
	}
	projectDir := resolveBackupProjectDir()
	backupDir := filepath.Join(projectDir, "data", "backups")
	fullPath := filepath.Join(backupDir, name)
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	if err := os.Remove(fullPath); err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "backup not found", http.StatusNotFound)
			return
		}
		http.Error(w, "failed to delete backup", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"file":   name,
	})
}

func (s *Server) handleAdminToolsBackupSchedule(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		state, err := s.loadBackupScheduleState(r.Context())
		if err != nil {
			http.Error(w, "failed to load backup schedule", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, state)
	case http.MethodPost:
		var req struct {
			IntervalHours      int  `json:"interval_hours"`
			IncludeLBSnapshots bool `json:"include_lb_snapshots"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		state := backupScheduleState{
			IntervalHours:      clampBackupIntervalHours(req.IntervalHours),
			IncludeLBSnapshots: req.IncludeLBSnapshots,
		}
		if err := s.saveBackupScheduleState(r.Context(), state); err != nil {
			http.Error(w, "failed to save backup schedule", http.StatusInternalServerError)
			return
		}
		updated, _ := s.loadBackupScheduleState(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"status":   "ok",
			"schedule": updated,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminToolsBackupRestore(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	projectDir := resolveBackupProjectDir()
	backupDir := filepath.Join(projectDir, "data", "backups")
	var req struct {
		File  string `json:"file"`
		JobID string `json:"job_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	name := filepath.Base(strings.TrimSpace(req.File))
	if name == "" || strings.Contains(name, "..") || !strings.HasSuffix(strings.ToLower(name), ".tar.gz") {
		http.Error(w, "invalid backup file", http.StatusBadRequest)
		return
	}
	backupPath := filepath.Join(backupDir, name)
	info, err := os.Stat(backupPath)
	if err != nil || info.IsDir() {
		http.Error(w, "backup not found", http.StatusNotFound)
		return
	}
	jobID := strings.TrimSpace(req.JobID)
	if jobID == "" {
		jobID = fmt.Sprintf("backup-restore-%d", time.Now().UTC().UnixNano())
	}
	if !isSafeRestoreJobID(jobID) {
		http.Error(w, "invalid job_id", http.StatusBadRequest)
		return
	}
	jobsBaseDir := resolveRestoreJobsBaseDir(projectDir)
	jobsDir := filepath.Join(jobsBaseDir, "restore-jobs")
	jobDir := filepath.Join(jobsDir, jobID)
	if st, stErr := os.Stat(jobDir); stErr == nil && st.IsDir() {
		http.Error(w, "job_id already exists", http.StatusConflict)
		return
	}
	if err := os.MkdirAll(jobDir, 0o755); err != nil {
		http.Error(w, "failed to prepare restore job dir", http.StatusInternalServerError)
		return
	}
	monitorTail := "for p in " +
		shellSingleQuote(filepath.Join(jobDir, "restore.log")) + " " +
		shellSingleQuote(filepath.Join("/app", "deploy", "restore-jobs", jobID, "restore.log")) + " " +
		shellSingleQuote(filepath.Join("/root/kalyx", "deploy", "restore-jobs", jobID, "restore.log")) + " " +
		shellSingleQuote(filepath.Join("/app", "data", "backups", "restore-jobs", jobID, "restore.log")) + " " +
		shellSingleQuote(filepath.Join("/root/kalyx", "data", "backups", "restore-jobs", jobID, "restore.log")) +
		"; do if [ -f \"$p\" ]; then exec tail -f \"$p\"; fi; done; echo 'restore log file not found'; exit 1"
	monitorCmd := fmt.Sprintf("docker exec -it kalyx-api sh -lc %s", shellSingleQuote(monitorTail))
	job := backupRestoreJobState{
		ID:        jobID,
		Status:    "running",
		Logs:      []string{fmt.Sprintf("[%s] restore queued for %s", time.Now().UTC().Format(time.RFC3339), name)},
		File:      name,
		JobDir:    jobDir,
		Command:   monitorCmd,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.saveBackupRestoreJobState(jobDir, job); err != nil {
		http.Error(w, "failed to create restore job", http.StatusInternalServerError)
		return
	}
	if err := s.startDetachedRestoreRunner(jobID, name, jobsBaseDir); err != nil {
		job.Status = "failed"
		job.Error = err.Error()
		job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		_ = s.saveBackupRestoreJobState(jobDir, job)
		http.Error(w, "failed to start restore: "+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status": "accepted",
		"job":    job,
	})
}

func (s *Server) handleAdminToolsBackupRestoreStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	jobID := strings.TrimSpace(r.URL.Query().Get("job_id"))
	if jobID == "" {
		http.Error(w, "missing job_id", http.StatusBadRequest)
		return
	}
	projectDir := resolveBackupProjectDir()
	jobDir := filepath.Join(resolveRestoreJobsBaseDir(projectDir), "restore-jobs", jobID)
	job, err := s.loadBackupRestoreJobState(jobDir)
	if err != nil {
		jobDir, job, err = findRestoreJobState(projectDir, jobID)
	}
	if err != nil {
		http.Error(w, "job not found", http.StatusNotFound)
		return
	}
	if strings.TrimSpace(job.JobDir) == "" {
		job.JobDir = jobDir
	}
	s.enrichBackupRestoreJobState(projectDir, jobDir, &job)
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

type backupRestoreJobState struct {
	ID        string   `json:"id"`
	Status    string   `json:"status"`
	File      string   `json:"file,omitempty"`
	JobDir    string   `json:"job_dir,omitempty"`
	Command   string   `json:"command,omitempty"`
	Logs      []string `json:"logs,omitempty"`
	Error     string   `json:"error,omitempty"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
}

func (s *Server) startDetachedRestoreRunner(jobID, backupName, jobsBaseDir string) error {
	localJobsDir := filepath.Join(jobsBaseDir, "restore-jobs", jobID)
	localScriptPath := filepath.Join(localJobsDir, "run.sh")
	localLogPath := filepath.Join(localJobsDir, "restore.log")
	script := strings.TrimSpace(fmt.Sprintf(`
#!/bin/sh
set -eu
BASE_DIR="/app"
JOB_DIR=%s
BACKUP_FILE="/app/data/backups/%s"
RESTORE_NAME="%s"
LOG_FILE="$JOB_DIR/restore.log"
DONE_FILE="$JOB_DIR/done.flag"
FAILED_FILE="$JOB_DIR/failed.flag"
stamp() { date -u +"%%Y-%%m-%%dT%%H:%%M:%%SZ"; }
mkdir -p "$JOB_DIR"
touch "$LOG_FILE"
exec >>"$LOG_FILE" 2>&1
COMPOSE_CMD="docker compose -f docker-compose.yml -p kalyx"
STOP_CONTAINERS="kalyx-nginx kalyx-ui kalyx-postgres kalyx-session-manager kalyx-worker kalyx-main-agent"
START_CONTAINERS="kalyx-postgres kalyx-redis kalyx-session-manager kalyx-worker kalyx-main-agent kalyx-ui kalyx-nginx"
mark_failed() {
	code="$1"
	echo "[$(stamp)] restore failed (exit=${code})"
	for c in $START_CONTAINERS; do
		docker start "$c" >/dev/null 2>&1 || true
	done
	echo "$(stamp)" > "$FAILED_FILE"
}
trap 'rc=$?; if [ "$rc" -ne 0 ]; then mark_failed "$rc"; fi' EXIT
echo "[$(stamp)] restore started for ${RESTORE_NAME}"
TMP_RESTORE="/tmp/%s"
mkdir -p "$TMP_RESTORE"
cp -f "$BACKUP_FILE" "$TMP_RESTORE/selected-backup.tar.gz"
tar -xzf "$TMP_RESTORE/selected-backup.tar.gz" -C "$TMP_RESTORE"
cd "$BASE_DIR"
for c in $STOP_CONTAINERS; do
	docker stop "$c" >/dev/null 2>&1 || true
done
if [ -f "$TMP_RESTORE/.env" ]; then
	cp -f "$TMP_RESTORE/.env" "$BASE_DIR/.env"
fi
if [ -d "$TMP_RESTORE/data" ]; then
	rm -rf "$BASE_DIR/data"
	mkdir -p "$BASE_DIR/data"
	cp -a "$TMP_RESTORE/data/." "$BASE_DIR/data/"
fi
if [ -d "$TMP_RESTORE/deploy/letsencrypt" ]; then
	rm -rf "$BASE_DIR/deploy/letsencrypt"
	mkdir -p "$BASE_DIR/deploy/letsencrypt"
	cp -a "$TMP_RESTORE/deploy/letsencrypt/." "$BASE_DIR/deploy/letsencrypt/"
fi
if [ -d "$TMP_RESTORE/deploy/acme" ]; then
	rm -rf "$BASE_DIR/deploy/acme"
	mkdir -p "$BASE_DIR/deploy/acme"
	cp -a "$TMP_RESTORE/deploy/acme/." "$BASE_DIR/deploy/acme/"
fi
mkdir -p "$BASE_DIR/data/backups"
cp -f "$TMP_RESTORE/selected-backup.tar.gz" "$BASE_DIR/data/backups/$RESTORE_NAME"
docker start "kalyx-postgres" >/dev/null 2>&1 || true
READY=0
for i in $(seq 1 60); do
	if docker exec "kalyx-postgres" sh -lc 'pg_isready -U "${POSTGRES_USER:-kalyx}" -d "${POSTGRES_DB:-kalyx}" >/dev/null 2>&1'; then
		READY=1
		break
	fi
	sleep 2
done
if [ "$READY" != "1" ]; then
	echo "postgres not ready in time"
	exit 1
fi
if [ -f "$TMP_RESTORE/postgres.dump" ]; then
	cat "$TMP_RESTORE/postgres.dump" | docker exec -i "kalyx-postgres" sh -lc 'pg_restore -U "${POSTGRES_USER:-kalyx}" -d "${POSTGRES_DB:-kalyx}" --clean --if-exists'
fi
for c in $START_CONTAINERS; do
	docker start "$c" >/dev/null 2>&1 || true
done
RESTORED_AT="$(stamp)"
echo "[$RESTORED_AT] restored at: $RESTORED_AT"
echo "$RESTORED_AT" > "$DONE_FILE"
rm -f "$FAILED_FILE"
rm -rf "$TMP_RESTORE"
trap - EXIT
`, shellSingleQuote(localJobsDir), backupName, backupName, "kalyx-restore-"+jobID))
	normalizedScript := strings.ReplaceAll(script, "\r\n", "\n")
	normalizedScript = strings.ReplaceAll(normalizedScript, "\r", "\n")
	if err := os.WriteFile(localScriptPath, []byte(normalizedScript+"\n"), 0o755); err != nil {
		return err
	}
	bootstrapLine := fmt.Sprintf("[%s] restore bootstrap: runner launch requested\n", time.Now().UTC().Format(time.RFC3339))
	_ = os.WriteFile(localLogPath, []byte(bootstrapLine), 0o644)
	pidPath := filepath.Join(localJobsDir, "runner.pid")
	launchCmd := fmt.Sprintf(
		"set -e; chmod +x %s; nohup sh %s >> %s 2>&1 & echo $! > %s",
		shellSingleQuote(localScriptPath),
		shellSingleQuote(localScriptPath),
		shellSingleQuote(localLogPath),
		shellSingleQuote(pidPath),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if _, err := s.runMainLocalApply(ctx, launchCmd, 45*time.Second); err != nil {
		return err
	}
	return nil
}

func (s *Server) saveBackupRestoreJobState(jobDir string, state backupRestoreJobState) error {
	state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(jobDir, "job.json"), raw, 0o644)
}

func (s *Server) loadBackupRestoreJobState(jobDir string) (backupRestoreJobState, error) {
	raw, err := os.ReadFile(filepath.Join(jobDir, "job.json"))
	if err != nil {
		return backupRestoreJobState{}, err
	}
	var state backupRestoreJobState
	if err := json.Unmarshal(raw, &state); err != nil {
		return backupRestoreJobState{}, err
	}
	return state, nil
}

func (s *Server) enrichBackupRestoreJobState(projectDir, jobDir string, state *backupRestoreJobState) {
	if state == nil {
		return
	}
	logPath := filepath.Join(jobDir, "restore.log")
	state.Logs = readTailLines(logPath, 200)
	doneAtRaw, _ := os.ReadFile(filepath.Join(jobDir, "done.flag"))
	failedAtRaw, _ := os.ReadFile(filepath.Join(jobDir, "failed.flag"))
	doneAt := strings.TrimSpace(string(doneAtRaw))
	failedAt := strings.TrimSpace(string(failedAtRaw))
	if doneAt == "" {
		if restoredAt := extractRestoreCompletedAt(state.Logs); restoredAt != "" {
			doneAt = restoredAt
			_ = os.WriteFile(filepath.Join(jobDir, "done.flag"), []byte(doneAt), 0o644)
			_ = os.Remove(filepath.Join(jobDir, "failed.flag"))
		}
	}
	pidPath := filepath.Join(jobDir, "runner.pid")
	pidRaw, _ := os.ReadFile(pidPath)
	pid := strings.TrimSpace(string(pidRaw))
	if doneAt != "" {
		state.Status = "completed"
		state.Error = ""
		_ = s.repo.UpsertRuntimeSecret(context.Background(), mainBackupLastRestoreSecretKey, doneAt)
	} else if failedAt != "" {
		state.Status = "failed"
		if state.Error == "" {
			state.Error = "restore failed"
		}
	} else if pid == "" || !isBackgroundPIDRunning(pid) {
		state.Status = "failed"
		if state.Error == "" {
			state.Error = "restore runner stopped unexpectedly"
		}
	}
	state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	_ = s.saveBackupRestoreJobState(jobDir, *state)
	_ = projectDir
}

func extractRestoreCompletedAt(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		idx := strings.Index(lower, "restored at:")
		if idx < 0 {
			continue
		}
		value := strings.TrimSpace(line[idx+len("restored at:"):])
		if value != "" {
			return value
		}
	}
	return ""
}

func isBackgroundPIDRunning(pid string) bool {
	if strings.TrimSpace(pid) == "" {
		return false
	}
	cmd := exec.Command("bash", "-lc", fmt.Sprintf("ps -p %s >/dev/null 2>&1 && echo true || echo false", shellSingleQuote(pid)))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(string(out)), "true")
}

func readTailLines(path string, maxLines int) []string {
	if maxLines <= 0 {
		maxLines = 100
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	out := make([]string, 0, maxLines)
	for i := len(lines) - 1; i >= 0 && len(out) < maxLines; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func isSafeRestoreJobID(v string) bool {
	id := strings.TrimSpace(v)
	if id == "" || len(id) > 128 {
		return false
	}
	if strings.Contains(id, "..") || strings.ContainsRune(id, '/') || strings.ContainsRune(id, '\\') {
		return false
	}
	for _, ch := range id {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			continue
		}
		switch ch {
		case '-', '_', '.':
			continue
		default:
			return false
		}
	}
	return true
}

func (s *Server) createMainBackupArchive(ctx context.Context, options mainBackupContentOptions) (toolsBackupFileItem, []string, error) {
	projectDir := resolveBackupProjectDir()
	backupDir := filepath.Join(projectDir, "data", "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return toolsBackupFileItem{}, nil, err
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	archiveName := fmt.Sprintf("kalyx-backup-%s.tar.gz", stamp)
	archivePath := filepath.Join(backupDir, archiveName)

	tmpDir, err := os.MkdirTemp("", "kalyx-backup-*")
	if err != nil {
		return toolsBackupFileItem{}, nil, err
	}
	defer os.RemoveAll(tmpDir)

	warnings := make([]string, 0)
	if options.IncludePostgresDump {
		dbDumpPath := filepath.Join(tmpDir, "postgres.dump")
		if err := s.dumpMainPostgresBackup(ctx, projectDir, dbDumpPath); err != nil {
			return toolsBackupFileItem{}, nil, err
		}
	}
	if options.IncludeLBSnapshots {
		nodes, err := s.repo.ListLBNodes(ctx)
		if err != nil {
			warnings = append(warnings, "failed to list LB nodes: "+err.Error())
		} else {
			lbDir := filepath.Join(tmpDir, "lb_snapshots")
			if mkErr := os.MkdirAll(lbDir, 0o755); mkErr != nil {
				warnings = append(warnings, "failed to create lb snapshots dir: "+mkErr.Error())
			} else {
				for _, node := range nodes {
					if node.ID <= 0 {
						continue
					}
					lbName := strings.TrimSpace(node.Name)
					if lbName == "" {
						lbName = fmt.Sprintf("lb-%d", node.ID)
					}
					safeName := sanitizeBackupNamePart(lbName)
					dst := filepath.Join(lbDir, fmt.Sprintf("lb-%d-%s.tar.gz", node.ID, safeName))
					if snapErr := s.captureLBSnapshot(ctx, node, dst); snapErr != nil {
						warnings = append(warnings, fmt.Sprintf("LB %d (%s): %v", node.ID, lbName, snapErr))
					}
				}
			}
		}
	}

	manifest := map[string]any{
		"created_at":            time.Now().UTC().Format(time.RFC3339),
		"backup_options":        options,
		"lb_snapshot_warnings":  warnings,
		"main_restore_overview": "restore selected items from backup archive and restart stack",
	}
	manifestRaw, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(tmpDir, "backup_manifest.json"), manifestRaw, 0o644); err != nil {
		return toolsBackupFileItem{}, warnings, err
	}

	payload := make([]string, 0, 8)
	if options.IncludeEnvFile {
		envSrc := filepath.Join(projectDir, ".env")
		if isRegularFile(envSrc) {
			raw, readErr := os.ReadFile(envSrc)
			if readErr != nil {
				return toolsBackupFileItem{}, warnings, readErr
			}
			if writeErr := os.WriteFile(filepath.Join(tmpDir, ".env"), raw, 0o644); writeErr != nil {
				return toolsBackupFileItem{}, warnings, writeErr
			}
			payload = append(payload, ".env")
		} else {
			warnings = append(warnings, fmt.Sprintf("missing %s/.env", projectDir))
		}
	}

	if options.IncludeDataDir {
		dataSrc := filepath.Join(projectDir, "data")
		if isDirectory(dataSrc) {
			copyDataCmd := fmt.Sprintf(
				"set -e; mkdir -p %s; tar -cf - --exclude='data/backups' -C %s data | tar -xf - -C %s",
				shellSingleQuote(tmpDir),
				shellSingleQuote(projectDir),
				shellSingleQuote(tmpDir),
			)
			copyCmd := exec.CommandContext(ctx, "bash", "-lc", copyDataCmd)
			if out, copyErr := copyCmd.CombinedOutput(); copyErr != nil {
				msg := strings.TrimSpace(string(out))
				if msg == "" {
					msg = copyErr.Error()
				}
				return toolsBackupFileItem{}, warnings, fmt.Errorf("failed to stage data dir: %s", msg)
			}
			payload = append(payload, "data")
		} else {
			warnings = append(warnings, fmt.Sprintf("missing %s/data", projectDir))
		}
	}

	if options.IncludeMainCerts {
		certPaths := []string{"deploy/letsencrypt", "deploy/acme"}
		copiedAnyCerts := false
		for _, rel := range certPaths {
			srcPath := filepath.Join(projectDir, filepath.FromSlash(rel))
			if !isDirectory(srcPath) {
				continue
			}
			copyCertCmd := fmt.Sprintf(
				"set -e; mkdir -p %s; tar -cf - -C %s %s | tar -xf - -C %s",
				shellSingleQuote(tmpDir),
				shellSingleQuote(projectDir),
				shellSingleQuote(rel),
				shellSingleQuote(tmpDir),
			)
			cmd := exec.CommandContext(ctx, "bash", "-lc", copyCertCmd)
			if out, copyErr := cmd.CombinedOutput(); copyErr != nil {
				msg := strings.TrimSpace(string(out))
				if msg == "" {
					msg = copyErr.Error()
				}
				return toolsBackupFileItem{}, warnings, fmt.Errorf("failed to stage %s: %s", rel, msg)
			}
			copiedAnyCerts = true
		}
		if copiedAnyCerts {
			payload = append(payload, "deploy")
		} else {
			warnings = append(warnings, "missing deploy/letsencrypt and deploy/acme")
		}
	}

	if options.IncludePostgresDump {
		payload = append(payload, "postgres.dump")
	}
	payload = append(payload, "backup_manifest.json")
	lbDirInfo, lbDirErr := os.Stat(filepath.Join(tmpDir, "lb_snapshots"))
	if lbDirErr == nil && lbDirInfo.IsDir() {
		payload = append(payload, "lb_snapshots")
	}
	if len(payload) == 1 && payload[0] == "backup_manifest.json" {
		return toolsBackupFileItem{}, warnings, fmt.Errorf("no backup content selected")
	}
	args := make([]string, 0, 12+len(payload))
	if tarSupportsIgnoreFailedRead(ctx) {
		args = append(args, "--ignore-failed-read")
	}
	args = append(args, "--exclude=data/backups", "-czf", archivePath, "-C", tmpDir)
	args = append(args, payload...)
	log.Printf(
		"backup create: project_dir=%s payload=%s options=db:%v env:%v data:%v certs:%v include_lb:%v",
		projectDir,
		strings.Join(payload, ","),
		options.IncludePostgresDump,
		options.IncludeEnvFile,
		options.IncludeDataDir,
		options.IncludeMainCerts,
		options.IncludeLBSnapshots,
	)
	cmd := exec.CommandContext(ctx, "tar", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		if info, statErr := os.Stat(archivePath); statErr == nil && info.Size() > 0 {
			warnings = append(warnings, "tar warning: "+msg)
			log.Printf("backup create warning: tar_exit_nonzero archive_exists path=%s size=%d msg=%s", archivePath, info.Size(), msg)
		} else {
			return toolsBackupFileItem{}, warnings, fmt.Errorf("%s", msg)
		}
	}

	info, err := os.Stat(archivePath)
	if err != nil {
		return toolsBackupFileItem{}, warnings, err
	}
	item := toolsBackupFileItem{
		Name:         archiveName,
		SizeBytes:    info.Size(),
		ModifiedAt:   info.ModTime().UTC().Format(time.RFC3339),
		DownloadPath: "/api/admin/tools/backup/download?file=" + url.QueryEscape(archiveName),
	}
	return item, warnings, nil
}

func clampBackupIntervalHours(v int) int {
	if v < 0 {
		return 0
	}
	if v > 24*30 {
		return 24 * 30
	}
	return v
}

func (s *Server) loadBackupScheduleState(ctx context.Context) (backupScheduleState, error) {
	state := backupScheduleState{
		IntervalHours:      0,
		LastRunAt:          "",
		IncludeLBSnapshots: true,
	}
	rawInterval, err := s.repo.GetRuntimeSecret(ctx, mainBackupIntervalSecretKey)
	if err != nil {
		return state, err
	}
	rawLastRun, err := s.repo.GetRuntimeSecret(ctx, mainBackupLastRunSecretKey)
	if err != nil {
		return state, err
	}
	rawIncludeLB, err := s.repo.GetRuntimeSecret(ctx, mainBackupIncludeLBSecretKey)
	if err != nil {
		return state, err
	}
	if n, convErr := strconv.Atoi(strings.TrimSpace(rawInterval)); convErr == nil {
		state.IntervalHours = clampBackupIntervalHours(n)
	}
	state.LastRunAt = strings.TrimSpace(rawLastRun)
	if b, convErr := strconv.ParseBool(strings.TrimSpace(rawIncludeLB)); convErr == nil {
		state.IncludeLBSnapshots = b
	}
	return state, nil
}

func (s *Server) saveBackupScheduleState(ctx context.Context, in backupScheduleState) error {
	in.IntervalHours = clampBackupIntervalHours(in.IntervalHours)
	if err := s.repo.UpsertRuntimeSecret(ctx, mainBackupIntervalSecretKey, strconv.Itoa(in.IntervalHours)); err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, mainBackupIncludeLBSecretKey, strconv.FormatBool(in.IncludeLBSnapshots))
}

func (s *Server) saveBackupLastRunAt(ctx context.Context, at time.Time) error {
	return s.repo.UpsertRuntimeSecret(ctx, mainBackupLastRunSecretKey, at.UTC().Format(time.RFC3339))
}

func (s *Server) runBackupScheduler() {
	s.runBackupSchedulerPass(context.Background())
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.runBackupSchedulerPass(context.Background())
	}
}

func (s *Server) runBackupSchedulerPass(ctx context.Context) {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	now := time.Now().UTC()
	state, err := s.loadBackupScheduleState(ctx)
	if err != nil {
		return
	}
	if !cleanupDue(state.LastRunAt, state.IntervalHours, now) {
		return
	}
	passCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	autoOptions := defaultMainBackupContentOptions()
	autoOptions.IncludeLBSnapshots = state.IncludeLBSnapshots
	item, warnings, runErr := s.createMainBackupArchive(passCtx, autoOptions)
	if runErr != nil {
		log.Printf("backup scheduler warning: err=%v", runErr)
		return
	}
	_ = s.saveBackupLastRunAt(ctx, now)
	if len(warnings) > 0 {
		log.Printf("backup scheduler created %s with warnings: %s", item.Name, strings.Join(warnings, " | "))
		return
	}
	log.Printf("backup scheduler created %s", item.Name)
}

func (s *Server) dumpMainPostgresBackup(ctx context.Context, projectDir string, dstPath string) error {
	outFile, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer outFile.Close()

	var stderr bytes.Buffer
	cmd := exec.CommandContext(
		ctx,
		"docker", "compose", "-f", "docker-compose.yml", "-p", "kalyx",
		"exec", "-T", "postgres", "sh", "-lc",
		`pg_dump -U "${POSTGRES_USER:-kalyx}" -d "${POSTGRES_DB:-kalyx}" -Fc`,
	)
	cmd.Dir = projectDir
	cmd.Stdout = outFile
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func (s *Server) captureLBSnapshot(ctx context.Context, node storage.LBNode, dstPath string) error {
	host := strings.TrimSpace(node.PublicIP)
	if host == "" {
		return fmt.Errorf("missing public ip")
	}
	sshPort := node.SSHPort
	if sshPort <= 0 {
		sshPort = 22
	}
	if _, err := os.Stat(s.provisionSSHKey); err != nil {
		return fmt.Errorf("missing provisioning ssh key on main")
	}
	outFile, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer outFile.Close()

	remoteBody := strings.TrimSpace(`
set -e
cd /root/kalyx
if [ -f docker-compose.lb.yml ]; then
	tar -czf - .env docker-compose.lb.yml deploy scripts 2>/dev/null || tar -czf - .env docker-compose.lb.yml 2>/dev/null
else
	tar -czf - .env 2>/dev/null
fi
`)
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(
		cctx,
		"ssh",
		"-i", s.provisionSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-p", strconv.Itoa(sshPort),
		"root@"+host,
		"bash -lc "+shellSingleQuote(remoteBody),
	)
	var stderr bytes.Buffer
	cmd.Stdout = outFile
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func listToolsBackupFiles(backupDir string) ([]toolsBackupFileItem, error) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return nil, err
	}
	out := make([]toolsBackupFileItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := strings.TrimSpace(entry.Name())
		if !strings.HasSuffix(strings.ToLower(name), ".tar.gz") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, toolsBackupFileItem{
			Name:         name,
			SizeBytes:    info.Size(),
			ModifiedAt:   info.ModTime().UTC().Format(time.RFC3339),
			DownloadPath: "/api/admin/tools/backup/download?file=" + url.QueryEscape(name),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ModifiedAt > out[j].ModifiedAt
	})
	return out, nil
}

func resolveBackupProjectDir() string {
	// Inside kalyx-api, /app is the bind-mounted host project path.
	// Prefer it over env hints to keep backup/restore artifacts visible on host.
	if isDirectory("/app") && isRegularFile(filepath.Join("/app", "docker-compose.yml")) {
		return "/app"
	}
	candidates := make([]string, 0, 5)
	if env := strings.TrimSpace(os.Getenv("KALYX_HOME")); env != "" {
		candidates = append(candidates, env)
	}
	candidates = append(candidates, "/app", "/root/kalyx")
	if wd, err := os.Getwd(); err == nil && strings.TrimSpace(wd) != "" {
		candidates = append(candidates, wd)
	}
	for _, dir := range candidates {
		if !isDirectory(dir) {
			continue
		}
		if !isRegularFile(filepath.Join(dir, "docker-compose.yml")) {
			continue
		}
		if isRegularFile(filepath.Join(dir, ".env")) || isDirectory(filepath.Join(dir, "data")) {
			return dir
		}
	}
	for _, dir := range candidates {
		if !isDirectory(dir) {
			continue
		}
		if isRegularFile(filepath.Join(dir, "docker-compose.yml")) {
			return dir
		}
	}
	for _, dir := range candidates {
		if isDirectory(dir) {
			return dir
		}
	}
	return "."
}

func resolveBackupHostProjectDir(projectDir string) (string, error) {
	cmd := exec.Command("bash", "-lc", "docker inspect --format '{{range .Mounts}}{{if eq .Destination \"/app\"}}{{.Source}}{{end}}{{end}}' kalyx-api 2>/dev/null || true")
	out, err := cmd.CombinedOutput()
	hostDir := strings.TrimSpace(string(out))
	if hostDir != "" {
		return hostDir, nil
	}
	if isDirectory(projectDir) && isRegularFile(filepath.Join(projectDir, "docker-compose.yml")) {
		return projectDir, nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect api mount failed: %s", strings.TrimSpace(string(out)))
	}
	return "", fmt.Errorf("host project directory not found")
}

func resolveRestoreJobsBaseDir(projectDir string) string {
	if isDirectory("/app/deploy") {
		return filepath.Join("/app", "deploy")
	}
	if isDirectory(filepath.Join(projectDir, "deploy")) {
		return filepath.Join(projectDir, "deploy")
	}
	if isDirectory("/app") {
		return filepath.Join("/app", "data", "backups")
	}
	return filepath.Join(projectDir, "data", "backups")
}

func findRestoreJobState(projectDir, jobID string) (string, backupRestoreJobState, error) {
	candidates := []string{
		filepath.Join("/app", "deploy", "restore-jobs", jobID),
		filepath.Join("/root/kalyx", "deploy", "restore-jobs", jobID),
		filepath.Join("/app", "data", "backups", "restore-jobs", jobID),
		filepath.Join("/root/kalyx", "data", "backups", "restore-jobs", jobID),
		filepath.Join(projectDir, "data", "backups", "restore-jobs", jobID),
	}
	for _, dir := range candidates {
		job, err := loadBackupRestoreJobStateFromDir(dir)
		if err == nil {
			return dir, job, nil
		}
	}
	return "", backupRestoreJobState{}, os.ErrNotExist
}

func loadBackupRestoreJobStateFromDir(jobDir string) (backupRestoreJobState, error) {
	raw, err := os.ReadFile(filepath.Join(jobDir, "job.json"))
	if err != nil {
		return backupRestoreJobState{}, err
	}
	var state backupRestoreJobState
	if err := json.Unmarshal(raw, &state); err != nil {
		return backupRestoreJobState{}, err
	}
	return state, nil
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.Mode().IsRegular()
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}

func tarSupportsIgnoreFailedRead(ctx context.Context) bool {
	cmd := exec.CommandContext(ctx, "tar", "--help")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "ignore-failed-read")
}

func sanitizeBackupNamePart(in string) string {
	normalized := strings.TrimSpace(strings.ToLower(in))
	if normalized == "" {
		return "node"
	}
	var b strings.Builder
	b.Grow(len(normalized))
	for _, r := range normalized {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		switch r {
		case '-', '_', '.':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-_.")
	if out == "" {
		return "node"
	}
	return out
}
