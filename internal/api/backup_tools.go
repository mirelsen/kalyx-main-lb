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
	var req struct {
		IncludeLBSnapshots bool `json:"include_lb_snapshots"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	item, warnings, err := s.createMainBackupArchive(r.Context(), req.IncludeLBSnapshots)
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
	backupPath := filepath.Join(backupDir, name)
	info, err := os.Stat(backupPath)
	if err != nil || info.IsDir() {
		http.Error(w, "backup not found", http.StatusNotFound)
		return
	}
	jobID := fmt.Sprintf("backup-restore-%d", time.Now().UTC().UnixNano())
	job := &ProvisionJob{
		ID:        jobID,
		Status:    "running",
		Logs:      []string{fmt.Sprintf("[%s] restore queued for %s", time.Now().UTC().Format(time.RFC3339), name)},
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	s.backupJobsMu.Lock()
	s.backupRestoreJobs[jobID] = job
	s.backupJobsMu.Unlock()
	go s.runBackupRestoreJob(jobID, name, backupPath, projectDir, backupDir)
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
	s.backupJobsMu.Lock()
	job, exists := s.backupRestoreJobs[jobID]
	var snapshot ProvisionJob
	if exists && job != nil {
		snapshot = *job
		snapshot.Logs = append([]string(nil), job.Logs...)
	}
	s.backupJobsMu.Unlock()
	if !exists || job == nil {
		http.Error(w, "job not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": snapshot})
}

func (s *Server) runBackupRestoreJob(jobID, backupName, backupPath, projectDir, backupDir string) {
	s.appendBackupRestoreJobLog(jobID, "restore started")
	restoreTmp := filepath.Join(os.TempDir(), "kalyx-restore-"+time.Now().UTC().Format("20060102-150405"))
	script := strings.TrimSpace(fmt.Sprintf(`
set -e
BACKUP_FILE=%s
RESTORE_NAME=%s
TMP_RESTORE=%s
BASE_DIR=%s
BACKUP_DIR=%s
COMPOSE_CMD="docker compose -f docker-compose.yml -p kalyx"
STOP_SERVICES="postgres kalyx-worker kalyx-main-agent"
CORE_START_SERVICES="postgres redis kalyx-session-manager kalyx-worker kalyx-main-agent kalyx-ui"
START_SERVICES="$CORE_START_SERVICES nginx"
trap '$COMPOSE_CMD up -d --no-deps $START_SERVICES >/dev/null 2>&1 || true' EXIT
mkdir -p "$TMP_RESTORE"
cp -f "$BACKUP_FILE" "$TMP_RESTORE/selected-backup.tar.gz"
tar -xzf "$TMP_RESTORE/selected-backup.tar.gz" -C "$TMP_RESTORE"
cd "$BASE_DIR"
$COMPOSE_CMD stop $STOP_SERVICES || true
if [ -f "$TMP_RESTORE/.env" ]; then
	cp -f "$TMP_RESTORE/.env" "$BASE_DIR/.env"
fi
if [ -d "$TMP_RESTORE/data" ]; then
	rm -rf "$BASE_DIR/data"
	mkdir -p "$BASE_DIR/data"
	cp -a "$TMP_RESTORE/data/." "$BASE_DIR/data/"
fi
mkdir -p "$BACKUP_DIR"
cp -f "$TMP_RESTORE/selected-backup.tar.gz" "$BACKUP_DIR/$RESTORE_NAME"
$COMPOSE_CMD up -d --no-deps postgres
READY=0
for i in $(seq 1 45); do
	if $COMPOSE_CMD exec -T postgres sh -lc 'pg_isready -U "${POSTGRES_USER:-kalyx}" -d "${POSTGRES_DB:-kalyx}" >/dev/null 2>&1'; then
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
	cat "$TMP_RESTORE/postgres.dump" | $COMPOSE_CMD exec -T postgres sh -lc 'pg_restore -U "${POSTGRES_USER:-kalyx}" -d "${POSTGRES_DB:-kalyx}" --clean --if-exists'
fi
$COMPOSE_CMD up -d --no-deps $CORE_START_SERVICES
if [ -x "$BASE_DIR/scripts/reconcile.sh" ]; then
	(
		cd "$BASE_DIR"
		chmod +x scripts/*.sh || true
		KALYX_RECONCILE_QUICK=1 KALYX_RECONCILE_RENDER_ONLY=1 bash scripts/reconcile.sh >/dev/null 2>&1 || true
	)
fi
$COMPOSE_CMD up -d --no-deps nginx
trap - EXIT
rm -rf "$TMP_RESTORE"
echo "restore completed (api container kept alive)"
`, shellSingleQuote(backupPath), shellSingleQuote(backupName), shellSingleQuote(restoreTmp), shellSingleQuote(projectDir), shellSingleQuote(backupDir)))

	s.backupMu.Lock()
	defer s.backupMu.Unlock()

	restoreCtx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	out, runErr := s.runMainLocalApply(restoreCtx, script, 20*time.Minute)
	cancel()
	if runErr != nil {
		s.appendBackupRestoreJobLog(jobID, "restore failed; attempting service recovery")
		recoverCmd := fmt.Sprintf(
			"set -e; cd %s; docker compose -f docker-compose.yml -p kalyx up -d --no-deps postgres redis kalyx-session-manager kalyx-worker kalyx-main-agent kalyx-ui; chmod +x scripts/*.sh >/dev/null 2>&1 || true; KALYX_RECONCILE_QUICK=1 KALYX_RECONCILE_RENDER_ONLY=1 bash scripts/reconcile.sh >/dev/null 2>&1 || true; docker compose -f docker-compose.yml -p kalyx up -d --no-deps nginx",
			shellSingleQuote(projectDir),
		)
		recoverCtx, recoverCancel := context.WithTimeout(context.Background(), 3*time.Minute)
		recoverOut, recoverErr := s.runMainLocalApply(recoverCtx, recoverCmd, 3*time.Minute)
		recoverCancel()
		if recoverErr != nil {
			log.Printf("restore recovery warning: failed to bring services up after restore error: %v", recoverErr)
			s.finishBackupRestoreJob(jobID, "failed", strings.TrimSpace(runErr.Error()), strings.TrimSpace(out+"\n"+recoverOut))
			return
		}
		s.finishBackupRestoreJob(jobID, "failed", strings.TrimSpace(runErr.Error()), strings.TrimSpace(out+"\n"+recoverOut))
		return
	}
	now := time.Now().UTC()
	_ = s.repo.UpsertRuntimeSecret(context.Background(), mainBackupLastRestoreSecretKey, now.Format(time.RFC3339))
	finalLog := strings.TrimSpace(out + "\nrestored at: " + now.Format(time.RFC3339))
	s.finishBackupRestoreJob(jobID, "completed", "", finalLog)
}

func (s *Server) appendBackupRestoreJobLog(jobID, line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	entry := fmt.Sprintf("[%s] %s", time.Now().UTC().Format(time.RFC3339), strings.TrimSpace(line))
	s.backupJobsMu.Lock()
	defer s.backupJobsMu.Unlock()
	job, exists := s.backupRestoreJobs[jobID]
	if !exists || job == nil {
		return
	}
	job.Logs = append(job.Logs, entry)
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
}

func (s *Server) finishBackupRestoreJob(jobID, status, errText, output string) {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	s.backupJobsMu.Lock()
	defer s.backupJobsMu.Unlock()
	job, exists := s.backupRestoreJobs[jobID]
	if !exists || job == nil {
		return
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		job.Logs = append(job.Logs, fmt.Sprintf("[%s] %s", time.Now().UTC().Format(time.RFC3339), trimmed))
	}
	job.Status = status
	job.Error = strings.TrimSpace(errText)
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
}

func (s *Server) createMainBackupArchive(ctx context.Context, includeLBSnapshots bool) (toolsBackupFileItem, []string, error) {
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

	dbDumpPath := filepath.Join(tmpDir, "postgres.dump")
	if err := s.dumpMainPostgresBackup(ctx, projectDir, dbDumpPath); err != nil {
		return toolsBackupFileItem{}, nil, err
	}

	warnings := make([]string, 0)
	if includeLBSnapshots {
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
		"include_lb_snapshots":  includeLBSnapshots,
		"lb_snapshot_warnings":  warnings,
		"main_restore_overview": "restore .env + data + postgres.dump and restart stack",
	}
	manifestRaw, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(tmpDir, "backup_manifest.json"), manifestRaw, 0o644); err != nil {
		return toolsBackupFileItem{}, warnings, err
	}

	payload := make([]string, 0, 4)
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

	if len(payload) == 0 {
		return toolsBackupFileItem{}, warnings, fmt.Errorf("missing both .env and data in %s", projectDir)
	}
	payload = append(payload, "postgres.dump", "backup_manifest.json")
	lbDirInfo, lbDirErr := os.Stat(filepath.Join(tmpDir, "lb_snapshots"))
	if lbDirErr == nil && lbDirInfo.IsDir() {
		payload = append(payload, "lb_snapshots")
	}
	args := make([]string, 0, 12+len(payload))
	if tarSupportsIgnoreFailedRead(ctx) {
		args = append(args, "--ignore-failed-read")
	}
	args = append(args, "--exclude=data/backups", "-czf", archivePath, "-C", tmpDir)
	args = append(args, payload...)
	log.Printf("backup create: project_dir=%s payload=%s include_lb=%v", projectDir, strings.Join(payload, ","), includeLBSnapshots)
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
	item, warnings, runErr := s.createMainBackupArchive(passCtx, state.IncludeLBSnapshots)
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
	candidates := make([]string, 0, 5)
	if env := strings.TrimSpace(os.Getenv("KALYX_HOME")); env != "" {
		candidates = append(candidates, env)
	}
	candidates = append(candidates, "/root/kalyx", "/app")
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
