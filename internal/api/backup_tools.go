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

type backupRemoteConfig struct {
	Enabled           bool   `json:"enabled"`
	Host              string `json:"host"`
	SSHPort           int    `json:"ssh_port"`
	User              string `json:"user"`
	RemotePath        string `json:"remote_path"`
	KeepLastLocal     int    `json:"keep_last_local"`
	KeepLastRemote    int    `json:"keep_last_remote"`
	LastSyncAt        string `json:"last_sync_at,omitempty"`
	LastSyncError     string `json:"last_sync_error,omitempty"`
	LastConnectAt     string `json:"last_connect_at,omitempty"`
	LastConnectStatus string `json:"last_connect_status,omitempty"`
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

func defaultBackupRemoteConfig() backupRemoteConfig {
	return backupRemoteConfig{
		Enabled:        false,
		Host:           "",
		SSHPort:        22,
		User:           "root",
		RemotePath:     "/root/kalyx/data/backups",
		KeepLastLocal:  30,
		KeepLastRemote: 30,
	}
}

func normalizeBackupRemoteConfig(in backupRemoteConfig) backupRemoteConfig {
	out := in
	out.Host = strings.TrimSpace(out.Host)
	out.User = strings.TrimSpace(out.User)
	if out.User == "" {
		out.User = "root"
	}
	if out.SSHPort <= 0 || out.SSHPort > 65535 {
		out.SSHPort = 22
	}
	out.RemotePath = strings.TrimSpace(out.RemotePath)
	if out.RemotePath == "" {
		out.RemotePath = "/root/kalyx/data/backups"
	}
	if !strings.HasPrefix(out.RemotePath, "/") {
		out.RemotePath = "/" + out.RemotePath
	}
	if out.KeepLastLocal < 0 {
		out.KeepLastLocal = 0
	}
	if out.KeepLastLocal > 200 {
		out.KeepLastLocal = 200
	}
	if out.KeepLastRemote < 0 {
		out.KeepLastRemote = 0
	}
	if out.KeepLastRemote > 200 {
		out.KeepLastRemote = 200
	}
	out.LastSyncAt = strings.TrimSpace(out.LastSyncAt)
	out.LastSyncError = strings.TrimSpace(out.LastSyncError)
	out.LastConnectAt = strings.TrimSpace(out.LastConnectAt)
	out.LastConnectStatus = strings.TrimSpace(out.LastConnectStatus)
	return out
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
	remoteCfg, _ := s.loadBackupRemoteConfig(r.Context())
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
		"remote_config":   remoteCfg,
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
	remoteCfg, _ := s.loadBackupRemoteConfig(r.Context())
	if syncWarn := s.syncBackupToRemote(r.Context(), item.Name, &remoteCfg); strings.TrimSpace(syncWarn) != "" {
		warnings = append(warnings, syncWarn)
	}
	if localRetWarn := s.enforceLocalBackupRetention(item.Name, remoteCfg.KeepLastLocal); strings.TrimSpace(localRetWarn) != "" {
		warnings = append(warnings, localRetWarn)
	}
	if remoteRetWarn := s.enforceRemoteBackupRetention(r.Context(), &remoteCfg); strings.TrimSpace(remoteRetWarn) != "" {
		warnings = append(warnings, remoteRetWarn)
	}
	_ = s.saveBackupRemoteConfig(r.Context(), remoteCfg)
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

func (s *Server) handleAdminToolsBackupRemoteConfig(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		cfg, err := s.loadBackupRemoteConfig(r.Context())
		if err != nil {
			http.Error(w, "failed to load remote backup config", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
	case http.MethodPost:
		var req backupRemoteConfig
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		cfg := normalizeBackupRemoteConfig(req)
		if err := s.saveBackupRemoteConfig(r.Context(), cfg); err != nil {
			http.Error(w, "failed to save remote backup config", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "config": cfg})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminToolsBackupRemoteConnect(w http.ResponseWriter, r *http.Request) {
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
		Host       string `json:"host"`
		SSHPort    int    `json:"ssh_port"`
		User       string `json:"user"`
		Password   string `json:"password"`
		RemotePath string `json:"remote_path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	host := strings.TrimSpace(req.Host)
	if host == "" {
		http.Error(w, "host is required", http.StatusBadRequest)
		return
	}
	sshPort := req.SSHPort
	if sshPort <= 0 || sshPort > 65535 {
		sshPort = 22
	}
	sshUser := strings.TrimSpace(req.User)
	if sshUser == "" {
		sshUser = "root"
	}
	if strings.TrimSpace(req.Password) == "" {
		http.Error(w, "password is required for first connect", http.StatusBadRequest)
		return
	}
	connectLogs, homePath, err := s.bootstrapRemoteBackupKeyAuth(r.Context(), host, sshPort, sshUser, req.Password)
	if err != nil {
		http.Error(w, "remote connect failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	cfg, _ := s.loadBackupRemoteConfig(r.Context())
	cfg.Host = host
	cfg.SSHPort = sshPort
	cfg.User = sshUser
	requestedPath := strings.TrimSpace(req.RemotePath)
	if requestedPath != "" {
		cfg.RemotePath = requestedPath
	} else if strings.TrimSpace(homePath) != "" {
		cfg.RemotePath = strings.TrimSpace(homePath)
	}
	cfg.LastConnectAt = time.Now().UTC().Format(time.RFC3339)
	cfg.LastConnectStatus = "ok"
	cfg.LastSyncError = ""
	cfg.Enabled = true
	cfg = normalizeBackupRemoteConfig(cfg)
	_ = s.saveBackupRemoteConfig(r.Context(), cfg)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"config":    cfg,
		"home_path": strings.TrimSpace(homePath),
		"logs":      connectLogs,
	})
}

func (s *Server) handleAdminToolsBackupRemoteBrowse(w http.ResponseWriter, r *http.Request) {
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
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	cfg, err := s.loadBackupRemoteConfig(r.Context())
	if err != nil {
		http.Error(w, "failed to load remote config", http.StatusInternalServerError)
		return
	}
	if strings.TrimSpace(cfg.Host) == "" {
		http.Error(w, "remote host is not configured", http.StatusBadRequest)
		return
	}
	path := strings.TrimSpace(req.Path)
	if path == "" {
		path = cfg.RemotePath
	}
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	listing, err := s.listRemoteBackupDirs(r.Context(), cfg, path)
	if err != nil {
		http.Error(w, "failed to browse remote path: "+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":   path,
		"parent": remotePathParent(path),
		"items":  listing,
	})
}

func (s *Server) handleAdminToolsBackupRemoteMkdir(w http.ResponseWriter, r *http.Request) {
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
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	basePath := strings.TrimSpace(req.Path)
	if basePath == "" {
		basePath = "/"
	}
	if !strings.HasPrefix(basePath, "/") {
		basePath = "/" + basePath
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "..") {
		http.Error(w, "invalid folder name", http.StatusBadRequest)
		return
	}
	cfg, err := s.loadBackupRemoteConfig(r.Context())
	if err != nil {
		http.Error(w, "failed to load remote config", http.StatusInternalServerError)
		return
	}
	if strings.TrimSpace(cfg.Host) == "" {
		http.Error(w, "remote host is not configured", http.StatusBadRequest)
		return
	}
	newDir := remotePathJoin(basePath, name)
	cmd := "bash -lc " + shellSingleQuote("mkdir -p "+shellSingleQuote(newDir))
	if _, err := s.runRemoteBackupSSH(r.Context(), cfg, cmd, 20*time.Second); err != nil {
		http.Error(w, "failed to create folder: "+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"path":   newDir,
	})
}

func (s *Server) handleAdminToolsBackupRemoteDownload(w http.ResponseWriter, r *http.Request) {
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
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	remotePath := strings.TrimSpace(req.Path)
	if remotePath == "" || !strings.HasPrefix(remotePath, "/") || strings.Contains(remotePath, "..") {
		http.Error(w, "invalid remote file path", http.StatusBadRequest)
		return
	}
	name := filepath.Base(remotePath)
	if name == "" || strings.Contains(name, "..") || !strings.HasSuffix(strings.ToLower(name), ".tar.gz") {
		http.Error(w, "remote file must be .tar.gz", http.StatusBadRequest)
		return
	}
	cfg, err := s.loadBackupRemoteConfig(r.Context())
	if err != nil {
		http.Error(w, "failed to load remote config", http.StatusInternalServerError)
		return
	}
	if strings.TrimSpace(cfg.Host) == "" {
		http.Error(w, "remote host is not configured", http.StatusBadRequest)
		return
	}
	checkBody := "set -e; p=" + shellSingleQuote(remotePath) + "; [ -f \"$p\" ] && echo ok || { echo missing; exit 1; }"
	if _, err := s.runRemoteBackupSSH(r.Context(), cfg, "bash -lc "+shellSingleQuote(checkBody), 20*time.Second); err != nil {
		http.Error(w, "remote file not accessible: "+err.Error(), http.StatusBadGateway)
		return
	}
	projectDir := resolveBackupProjectDir()
	backupDir := filepath.Join(projectDir, "data", "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		http.Error(w, "failed to prepare backup dir", http.StatusInternalServerError)
		return
	}
	dstName := name
	dstPath := filepath.Join(backupDir, dstName)
	if _, statErr := os.Stat(dstPath); statErr == nil {
		stamp := time.Now().UTC().Format("20060102-150405")
		baseNoExt := strings.TrimSuffix(strings.TrimSuffix(name, ".gz"), ".tar")
		dstName = fmt.Sprintf("%s-remote-%s.tar.gz", strings.TrimSpace(baseNoExt), stamp)
		dstPath = filepath.Join(backupDir, dstName)
	}
	if err := s.runRemoteBackupSCPFromRemote(r.Context(), cfg, remotePath, dstPath, 3*time.Minute); err != nil {
		http.Error(w, "remote download failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	info, statErr := os.Stat(dstPath)
	if statErr != nil || info.IsDir() {
		http.Error(w, "download completed but local file is missing", http.StatusBadGateway)
		return
	}
	cfg.LastSyncAt = time.Now().UTC().Format(time.RFC3339)
	cfg.LastSyncError = ""
	_ = s.saveBackupRemoteConfig(r.Context(), cfg)
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"file": toolsBackupFileItem{
			Name:         dstName,
			SizeBytes:    info.Size(),
			ModifiedAt:   info.ModTime().UTC().Format(time.RFC3339),
			DownloadPath: "/api/admin/tools/backup/download?file=" + url.QueryEscape(dstName),
		},
		"log": "downloaded remote backup to local: " + dstName,
	})
}

func (s *Server) handleAdminToolsBackupRemoteSync(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cfg, err := s.loadBackupRemoteConfig(r.Context())
	if err != nil {
		http.Error(w, "failed to load remote config", http.StatusInternalServerError)
		return
	}
	cfg = normalizeBackupRemoteConfig(cfg)
	if strings.TrimSpace(cfg.Host) == "" {
		http.Error(w, "remote host is not configured", http.StatusBadRequest)
		return
	}
	if !cfg.Enabled {
		cfg.Enabled = true
	}
	logs, syncErr := s.syncAllLocalBackupsToRemote(r.Context(), &cfg)
	if retWarn := s.enforceRemoteBackupRetention(r.Context(), &cfg); strings.TrimSpace(retWarn) != "" {
		logs = append(logs, retWarn)
	}
	_ = s.saveBackupRemoteConfig(r.Context(), cfg)
	status := "ok"
	if syncErr != nil {
		status = "error"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": status,
		"logs":   logs,
		"error": func() string {
			if syncErr != nil {
				return syncErr.Error()
			}
			return ""
		}(),
		"config": cfg,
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
	remoteCfg, _ := s.loadBackupRemoteConfig(ctx)
	if syncWarn := s.syncBackupToRemote(passCtx, item.Name, &remoteCfg); strings.TrimSpace(syncWarn) != "" {
		warnings = append(warnings, syncWarn)
	}
	if localRetWarn := s.enforceLocalBackupRetention(item.Name, remoteCfg.KeepLastLocal); strings.TrimSpace(localRetWarn) != "" {
		warnings = append(warnings, localRetWarn)
	}
	if remoteRetWarn := s.enforceRemoteBackupRetention(passCtx, &remoteCfg); strings.TrimSpace(remoteRetWarn) != "" {
		warnings = append(warnings, remoteRetWarn)
	}
	_ = s.saveBackupRemoteConfig(ctx, remoteCfg)
	_ = s.saveBackupLastRunAt(ctx, now)
	if len(warnings) > 0 {
		log.Printf("backup scheduler created %s with warnings: %s", item.Name, strings.Join(warnings, " | "))
		return
	}
	log.Printf("backup scheduler created %s", item.Name)
}

func (s *Server) loadBackupRemoteConfig(ctx context.Context) (backupRemoteConfig, error) {
	cfg := defaultBackupRemoteConfig()
	raw, err := s.repo.GetRuntimeSecret(ctx, mainBackupRemoteConfigSecretKey)
	if err != nil {
		return cfg, err
	}
	if strings.TrimSpace(raw) == "" {
		return cfg, nil
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return defaultBackupRemoteConfig(), nil
	}
	return normalizeBackupRemoteConfig(cfg), nil
}

func (s *Server) saveBackupRemoteConfig(ctx context.Context, cfg backupRemoteConfig) error {
	cfg = normalizeBackupRemoteConfig(cfg)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, mainBackupRemoteConfigSecretKey, string(raw))
}

func (s *Server) ensureProvisionSSHKeyExists() error {
	if err := os.MkdirAll("/app/deploy/ssh", 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(s.provisionSSHKey); os.IsNotExist(err) {
		cmd := exec.Command("ssh-keygen", "-t", "ed25519", "-N", "", "-f", s.provisionSSHKey)
		if out, runErr := cmd.CombinedOutput(); runErr != nil {
			return fmt.Errorf("ssh-keygen failed: %s", strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func (s *Server) bootstrapRemoteBackupKeyAuth(ctx context.Context, host string, sshPort int, sshUser, password string) ([]string, string, error) {
	logs := make([]string, 0, 10)
	appendLog := func(line string) {
		v := strings.TrimSpace(line)
		if v != "" {
			logs = append(logs, v)
		}
	}
	appendError := func(prefix string, out []byte, err error) ([]string, string, error) {
		msg := strings.TrimSpace(string(out))
		if msg == "" && err != nil {
			msg = err.Error()
		}
		if msg == "" {
			msg = "unknown error"
		}
		appendLog(prefix + " failed: " + msg)
		return logs, "", fmt.Errorf("%s", msg)
	}
	if err := s.ensureProvisionSSHKeyExists(); err != nil {
		return logs, "", err
	}
	appendLog("Local provisioning SSH key is ready.")
	sshTarget := strings.TrimSpace(sshUser) + "@" + strings.TrimSpace(host)
	port := strconv.Itoa(sshPort)
	pubPath := s.provisionSSHKey + ".pub"
	cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	appendLog("Connecting with password to prepare ~/.ssh on remote host.")
	cmd1 := exec.CommandContext(
		cctx,
		"sshpass", "-p", password, "ssh",
		"-o", "StrictHostKeyChecking=no",
		"-p", port, sshTarget,
		"mkdir -p ~/.ssh && chmod 700 ~/.ssh && touch ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys",
	)
	if out, err := cmd1.CombinedOutput(); err != nil {
		return appendError("password ssh init", out, err)
	}
	appendLog("Remote ~/.ssh initialized.")
	appendLog("Uploading MAIN public key to remote host.")
	cmd2 := exec.CommandContext(
		cctx,
		"sshpass", "-p", password, "scp",
		"-P", port, "-o", "StrictHostKeyChecking=no", pubPath, sshTarget+":/tmp/kalyx_main.pub",
	)
	if out, err := cmd2.CombinedOutput(); err != nil {
		return appendError("upload pub key", out, err)
	}
	appendLog("Public key uploaded.")
	appendLog("Activating key auth in remote authorized_keys.")
	cmd3 := exec.CommandContext(
		cctx,
		"sshpass", "-p", password, "ssh",
		"-o", "StrictHostKeyChecking=no",
		"-p", port, sshTarget,
		"cat /tmp/kalyx_main.pub >> ~/.ssh/authorized_keys && sort -u ~/.ssh/authorized_keys -o ~/.ssh/authorized_keys && rm -f /tmp/kalyx_main.pub",
	)
	if out, err := cmd3.CombinedOutput(); err != nil {
		return appendError("activate key auth", out, err)
	}
	appendLog("Key auth activated.")
	appendLog("Validating key-based SSH access.")
	cmd4 := exec.CommandContext(
		cctx,
		"ssh", "-i", s.provisionSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "BatchMode=yes",
		"-p", port, sshTarget,
		"echo key-auth-ok",
	)
	if out, err := cmd4.CombinedOutput(); err != nil {
		return appendError("validate key auth", out, err)
	}
	appendLog("Key auth validation successful.")
	homeCmd := exec.CommandContext(
		cctx,
		"ssh", "-i", s.provisionSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "BatchMode=yes",
		"-p", port, sshTarget,
		"printf %s \"$HOME\"",
	)
	homeOut, homeErr := homeCmd.CombinedOutput()
	homePath := strings.TrimSpace(string(homeOut))
	if homeErr != nil || homePath == "" {
		appendLog("Could not detect remote HOME; fallback will be used.")
		homePath = ""
	} else {
		appendLog("Remote HOME detected: " + homePath)
	}
	return logs, homePath, nil
}

func (s *Server) runRemoteBackupSSH(ctx context.Context, cfg backupRemoteConfig, remoteCmd string, timeout time.Duration) (string, error) {
	if err := s.ensureProvisionSSHKeyExists(); err != nil {
		return "", err
	}
	sshTarget := strings.TrimSpace(cfg.User) + "@" + strings.TrimSpace(cfg.Host)
	port := strconv.Itoa(cfg.SSHPort)
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(
		cctx,
		"ssh", "-i", s.provisionSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "BatchMode=yes",
		"-p", port, sshTarget,
		remoteCmd,
	)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s", msg)
	}
	return msg, nil
}

func (s *Server) runRemoteBackupSCP(ctx context.Context, cfg backupRemoteConfig, localPath, remotePath string, timeout time.Duration) error {
	if err := s.ensureProvisionSSHKeyExists(); err != nil {
		return err
	}
	sshTarget := strings.TrimSpace(cfg.User) + "@" + strings.TrimSpace(cfg.Host)
	port := strconv.Itoa(cfg.SSHPort)
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(
		cctx,
		"scp", "-i", s.provisionSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "BatchMode=yes",
		"-P", port,
		localPath,
		sshTarget+":"+remotePath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (s *Server) runRemoteBackupSCPFromRemote(ctx context.Context, cfg backupRemoteConfig, remotePath, localPath string, timeout time.Duration) error {
	if err := s.ensureProvisionSSHKeyExists(); err != nil {
		return err
	}
	sshTarget := strings.TrimSpace(cfg.User) + "@" + strings.TrimSpace(cfg.Host)
	port := strconv.Itoa(cfg.SSHPort)
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(
		cctx,
		"scp", "-i", s.provisionSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "BatchMode=yes",
		"-P", port,
		sshTarget+":"+remotePath,
		localPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (s *Server) listRemoteBackupDirs(ctx context.Context, cfg backupRemoteConfig, path string) ([]map[string]any, error) {
	remoteBody := fmt.Sprintf(
		"set -e; p=%s; [ -d \"$p\" ] || p=/; ls -1Ap \"$p\" 2>/dev/null || true",
		shellSingleQuote(path),
	)
	out, err := s.runRemoteBackupSSH(ctx, cfg, "bash -lc "+shellSingleQuote(remoteBody), 20*time.Second)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	items := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		v := strings.TrimSpace(line)
		if v == "" || v == "." || v == ".." {
			continue
		}
		isDir := strings.HasSuffix(v, "/")
		name := strings.TrimSuffix(v, "/")
		items = append(items, map[string]any{
			"name":   name,
			"is_dir": isDir,
			"path":   remotePathJoin(path, name),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		di := items[i]["is_dir"] == true
		dj := items[j]["is_dir"] == true
		if di != dj {
			return di
		}
		return strings.ToLower(fmt.Sprint(items[i]["name"])) < strings.ToLower(fmt.Sprint(items[j]["name"]))
	})
	return items, nil
}

func remotePathParent(path string) string {
	p := strings.TrimSpace(path)
	if p == "" || p == "/" {
		return "/"
	}
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) <= 1 {
		return "/"
	}
	return "/" + strings.Join(parts[:len(parts)-1], "/")
}

func remotePathJoin(base, name string) string {
	b := strings.TrimSuffix(strings.TrimSpace(base), "/")
	n := strings.Trim(strings.TrimSpace(name), "/")
	if b == "" {
		b = "/"
	}
	if b == "/" {
		return "/" + n
	}
	return b + "/" + n
}

func (s *Server) syncBackupToRemote(ctx context.Context, backupName string, cfg *backupRemoteConfig) string {
	if cfg == nil {
		return ""
	}
	c := normalizeBackupRemoteConfig(*cfg)
	if !c.Enabled || c.Host == "" {
		*cfg = c
		return ""
	}
	projectDir := resolveBackupProjectDir()
	localPath := filepath.Join(projectDir, "data", "backups", backupName)
	if _, err := os.Stat(localPath); err != nil {
		return "remote sync skipped: local backup file missing"
	}
	_, mkErr := s.runRemoteBackupSSH(
		ctx,
		c,
		"bash -lc "+shellSingleQuote("mkdir -p "+shellSingleQuote(c.RemotePath)),
		35*time.Second,
	)
	if mkErr != nil {
		c.LastSyncError = mkErr.Error()
		*cfg = c
		return "remote sync failed: " + mkErr.Error()
	}
	if err := s.runRemoteBackupSCP(ctx, c, localPath, remotePathJoin(c.RemotePath, backupName), 2*time.Minute); err != nil {
		c.LastSyncError = err.Error()
		*cfg = c
		return "remote sync failed: " + err.Error()
	}
	c.LastSyncAt = time.Now().UTC().Format(time.RFC3339)
	c.LastSyncError = ""
	*cfg = c
	return ""
}

func (s *Server) syncAllLocalBackupsToRemote(ctx context.Context, cfg *backupRemoteConfig) ([]string, error) {
	logs := make([]string, 0, 32)
	if cfg == nil {
		return logs, fmt.Errorf("missing remote config")
	}
	c := normalizeBackupRemoteConfig(*cfg)
	if !c.Enabled || strings.TrimSpace(c.Host) == "" {
		*cfg = c
		return logs, fmt.Errorf("remote backup is not configured")
	}
	projectDir := resolveBackupProjectDir()
	backupDir := filepath.Join(projectDir, "data", "backups")
	items, err := listToolsBackupFiles(backupDir)
	if err != nil {
		return logs, err
	}
	logs = append(logs, fmt.Sprintf("found %d local backups", len(items)))
	if len(items) == 0 {
		*cfg = c
		return logs, nil
	}
	if _, mkErr := s.runRemoteBackupSSH(
		ctx,
		c,
		"bash -lc "+shellSingleQuote("mkdir -p "+shellSingleQuote(c.RemotePath)),
		35*time.Second,
	); mkErr != nil {
		c.LastSyncError = mkErr.Error()
		*cfg = c
		return logs, mkErr
	}
	uploaded := 0
	var firstErr error
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		localPath := filepath.Join(backupDir, item.Name)
		remotePath := remotePathJoin(c.RemotePath, item.Name)
		if err := s.runRemoteBackupSCP(ctx, c, localPath, remotePath, 2*time.Minute); err != nil {
			logs = append(logs, "sync failed for "+item.Name+": "+err.Error())
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		uploaded++
		logs = append(logs, "synced "+item.Name)
	}
	c.LastSyncAt = time.Now().UTC().Format(time.RFC3339)
	if firstErr != nil {
		c.LastSyncError = firstErr.Error()
	} else {
		c.LastSyncError = ""
	}
	logs = append(logs, fmt.Sprintf("sync done: %d/%d uploaded", uploaded, len(items)))
	*cfg = c
	return logs, firstErr
}

func (s *Server) enforceLocalBackupRetention(latestBackupName string, keepLast int) string {
	if keepLast <= 0 {
		return ""
	}
	projectDir := resolveBackupProjectDir()
	backupDir := filepath.Join(projectDir, "data", "backups")
	items, err := listToolsBackupFiles(backupDir)
	if err != nil {
		return "local retention failed: " + err.Error()
	}
	if len(items) <= keepLast {
		return ""
	}
	toDelete := items[keepLast:]
	for _, item := range toDelete {
		if strings.EqualFold(strings.TrimSpace(item.Name), strings.TrimSpace(latestBackupName)) {
			continue
		}
		_ = os.Remove(filepath.Join(backupDir, item.Name))
	}
	return ""
}

func (s *Server) enforceRemoteBackupRetention(ctx context.Context, cfg *backupRemoteConfig) string {
	if cfg == nil {
		return ""
	}
	c := normalizeBackupRemoteConfig(*cfg)
	if !c.Enabled || c.Host == "" || c.KeepLastRemote <= 0 {
		*cfg = c
		return ""
	}
	remoteBody := fmt.Sprintf(
		"set -e; p=%s; [ -d \"$p\" ] || exit 0; cd \"$p\"; ls -1t *.tar.gz 2>/dev/null | tail -n +%d | xargs -r rm -f --",
		shellSingleQuote(c.RemotePath),
		c.KeepLastRemote+1,
	)
	if _, err := s.runRemoteBackupSSH(ctx, c, "bash -lc "+shellSingleQuote(remoteBody), 40*time.Second); err != nil {
		c.LastSyncError = err.Error()
		*cfg = c
		return "remote retention failed: " + err.Error()
	}
	c.LastSyncError = ""
	*cfg = c
	return ""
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
