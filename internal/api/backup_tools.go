package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
		"items":    items,
		"lb_nodes": lbNodes,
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
	projectDir := resolveBackupProjectDir()
	backupDir := filepath.Join(projectDir, "data", "backups")
	var req struct {
		IncludeLBSnapshots bool `json:"include_lb_snapshots"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		http.Error(w, "failed to prepare backup dir", http.StatusInternalServerError)
		return
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	archiveName := fmt.Sprintf("kalyx-backup-%s.tar.gz", stamp)
	archivePath := filepath.Join(backupDir, archiveName)

	tmpDir, err := os.MkdirTemp("", "kalyx-backup-*")
	if err != nil {
		http.Error(w, "failed to create temp dir", http.StatusInternalServerError)
		return
	}
	defer os.RemoveAll(tmpDir)

	dbDumpPath := filepath.Join(tmpDir, "postgres.dump")
	if err := s.dumpMainPostgresBackup(r.Context(), projectDir, dbDumpPath); err != nil {
		http.Error(w, "failed to dump postgres: "+err.Error(), http.StatusBadGateway)
		return
	}

	warnings := make([]string, 0)
	if req.IncludeLBSnapshots {
		nodes, err := s.repo.ListLBNodes(r.Context())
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
					if snapErr := s.captureLBSnapshot(r.Context(), node, dst); snapErr != nil {
						warnings = append(warnings, fmt.Sprintf("LB %d (%s): %v", node.ID, lbName, snapErr))
					}
				}
			}
		}
	}

	manifest := map[string]any{
		"created_at":            time.Now().UTC().Format(time.RFC3339),
		"include_lb_snapshots":  req.IncludeLBSnapshots,
		"lb_snapshot_warnings":  warnings,
		"main_restore_overview": "restore .env + data + postgres.dump and restart stack",
	}
	manifestRaw, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(tmpDir, "backup_manifest.json"), manifestRaw, 0o644); err != nil {
		http.Error(w, "failed to write backup manifest", http.StatusInternalServerError)
		return
	}

	args := []string{"--exclude=data/backups", "-czf", archivePath, "-C", projectDir}
	payload := make([]string, 0, 2)
	if isRegularFile(filepath.Join(projectDir, ".env")) {
		payload = append(payload, ".env")
	} else {
		warnings = append(warnings, fmt.Sprintf("missing %s/.env", projectDir))
	}
	if isDirectory(filepath.Join(projectDir, "data")) {
		payload = append(payload, "data")
	} else {
		warnings = append(warnings, fmt.Sprintf("missing %s/data", projectDir))
	}
	if len(payload) == 0 {
		http.Error(w, "failed to pack backup: missing both .env and data in "+projectDir, http.StatusBadGateway)
		return
	}
	args = append(args, payload...)
	args = append(args, "-C", tmpDir, "postgres.dump", "backup_manifest.json")
	lbDirInfo, lbDirErr := os.Stat(filepath.Join(tmpDir, "lb_snapshots"))
	if lbDirErr == nil && lbDirInfo.IsDir() {
		args = append(args, "-C", tmpDir, "lb_snapshots")
	}
	cmd := exec.CommandContext(r.Context(), "tar", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		http.Error(w, "failed to pack backup: "+msg, http.StatusBadGateway)
		return
	}

	info, err := os.Stat(archivePath)
	if err != nil {
		http.Error(w, "backup created but stat failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"file": toolsBackupFileItem{
			Name:         archiveName,
			SizeBytes:    info.Size(),
			ModifiedAt:   info.ModTime().UTC().Format(time.RFC3339),
			DownloadPath: "/api/admin/tools/backup/download?file=" + url.QueryEscape(archiveName),
		},
		"warnings": warnings,
	})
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
	restoreTmp := filepath.Join(os.TempDir(), "kalyx-restore-"+time.Now().UTC().Format("20060102-150405"))
	script := strings.TrimSpace(fmt.Sprintf(`
set -e
BACKUP_FILE=%s
RESTORE_NAME=%s
TMP_RESTORE=%s
BASE_DIR=%s
BACKUP_DIR=%s
mkdir -p "$TMP_RESTORE"
cp -f "$BACKUP_FILE" "$TMP_RESTORE/selected-backup.tar.gz"
tar -xzf "$TMP_RESTORE/selected-backup.tar.gz" -C "$TMP_RESTORE"
cd "$BASE_DIR"
docker compose down || true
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
docker compose up -d postgres
READY=0
for i in $(seq 1 45); do
	if docker compose exec -T postgres sh -lc 'pg_isready -U "${POSTGRES_USER:-kalyx}" -d "${POSTGRES_DB:-kalyx}" >/dev/null 2>&1'; then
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
	cat "$TMP_RESTORE/postgres.dump" | docker compose exec -T postgres sh -lc 'pg_restore -U "${POSTGRES_USER:-kalyx}" -d "${POSTGRES_DB:-kalyx}" --clean --if-exists'
fi
docker compose up -d
rm -rf "$TMP_RESTORE"
echo "restore completed"
`, shellSingleQuote(backupPath), shellSingleQuote(name), shellSingleQuote(restoreTmp), shellSingleQuote(projectDir), shellSingleQuote(backupDir)))

	out, runErr := s.runMainLocalApply(r.Context(), script, 12*time.Minute)
	if runErr != nil {
		http.Error(w, "restore failed: "+runErr.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"file":   name,
		"output": strings.TrimSpace(out),
	})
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
