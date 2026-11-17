package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/security"
	"kalyx/internal/storage"

	"golang.org/x/crypto/bcrypt"
)

type importDBPanelPreview struct {
	SourceID      int64   `json:"source_id"`
	Username      string  `json:"username"`
	Role          string  `json:"role"`
	OwnerUsername string  `json:"owner_username"`
	Credits       float64 `json:"credits"`
	Status        string  `json:"status"`
	SkippedReason string  `json:"skipped_reason,omitempty"`
}

type importDBLinePreview struct {
	SourceID      int64  `json:"source_id"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	OwnerUsername string `json:"owner_username"`
	ExpiresAt     string `json:"expires_at,omitempty"`
	MaxConn       int    `json:"max_connections"`
	Status        string `json:"status"`
	Trial         bool   `json:"trial"`
}

type importDBPreview struct {
	Format        string                 `json:"format"`
	File          string                 `json:"file"`
	PanelTotal    int                    `json:"panel_total"`
	Resellers     int                    `json:"resellers"`
	Subresellers  int                    `json:"subresellers"`
	AdminsSkipped int                    `json:"admins_skipped"`
	LinesTotal    int                    `json:"lines_total"`
	LinesExpired  int                    `json:"lines_expired"`
	LinesDisabled int                    `json:"lines_disabled"`
	PanelSample   []importDBPanelPreview `json:"panel_sample"`
	LineSample    []importDBLinePreview  `json:"line_sample"`
	Warnings      []string               `json:"warnings"`
}

func importDBDir() string {
	dir := filepath.Join(resolveBackupProjectDir(), "data", "imports")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func (s *Server) handleAdminToolsImportDBUpload(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, "invalid multipart payload (max 512MB)", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("dump")
	if err != nil {
		http.Error(w, "missing dump file", http.StatusBadRequest)
		return
	}
	defer file.Close()
	base := filepath.Base(strings.TrimSpace(header.Filename))
	lower := strings.ToLower(base)
	if base == "" || base == "." || base == ".." {
		http.Error(w, "invalid filename", http.StatusBadRequest)
		return
	}
	if !strings.HasSuffix(lower, ".sql") && !strings.HasSuffix(lower, ".sql.gz") && !strings.HasSuffix(lower, ".gz") {
		http.Error(w, "file must be .sql or .sql.gz", http.StatusBadRequest)
		return
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	safe := strings.ReplaceAll(base, " ", "_")
	stored := stamp + "-" + safe
	dstPath := filepath.Join(importDBDir(), stored)
	dst, err := os.Create(dstPath)
	if err != nil {
		http.Error(w, "failed to save dump", http.StatusInternalServerError)
		return
	}
	size, copyErr := io.Copy(dst, file)
	_ = dst.Close()
	if copyErr != nil || size <= 0 {
		_ = os.Remove(dstPath)
		http.Error(w, "failed to save dump", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"file":       stored,
		"size_bytes": size,
	})
}

func (s *Server) handleAdminToolsImportDBPreview(w http.ResponseWriter, r *http.Request) {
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
	if err := jsonDecode(r, &req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	preview, err := previewXtreamDumpFile(req.File)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleAdminToolsImportDBApply(w http.ResponseWriter, r *http.Request) {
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
		File          string `json:"file"`
		ImportPanel   *bool  `json:"import_panel"`
		ImportLines   *bool  `json:"import_lines"`
		SkipExpired   bool   `json:"skip_expired"`
		SkipDisabled  bool   `json:"skip_disabled"`
		PanelPassword string `json:"panel_password"`
	}
	if err := jsonDecode(r, &req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	file := strings.TrimSpace(req.File)
	if file == "" {
		http.Error(w, "file is required", http.StatusBadRequest)
		return
	}
	if _, err := os.Stat(filepath.Join(importDBDir(), filepath.Base(file))); err != nil {
		http.Error(w, "dump file not found", http.StatusNotFound)
		return
	}
	job := s.newFFmpegUpdateJob("import db queued for "+filepath.Base(file), "impdb")
	importPanel := true
	importLines := true
	if req.ImportPanel != nil {
		importPanel = *req.ImportPanel
	}
	if req.ImportLines != nil {
		importLines = *req.ImportLines
	}
	go s.runImportDBJob(job.ID, user.ID, file, importPanel, importLines, req.SkipExpired, req.SkipDisabled, strings.TrimSpace(req.PanelPassword))
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id": job.ID,
		"status": job.Status,
	})
}

func (s *Server) handleAdminToolsImportDBJob(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/tools/import-db/jobs/"), "/")
	if id == "" {
		http.Error(w, "missing job id", http.StatusBadRequest)
		return
	}
	job, found := s.getFFmpegUpdateJob(id)
	if !found {
		http.Error(w, "job not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func jsonDecode(r *http.Request, dest any) error {
	return json.NewDecoder(r.Body).Decode(dest)
}

func openImportDump(file string) (io.ReadCloser, error) {
	base := filepath.Base(strings.TrimSpace(file))
	path := filepath.Join(importDBDir(), base)
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("dump file not found")
	}
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, ".gz") {
		gr, err := gzip.NewReader(f)
		if err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("invalid gzip dump: %w", err)
		}
		return struct {
			io.Reader
			io.Closer
		}{Reader: gr, Closer: closerFunc(func() error {
			_ = gr.Close()
			return f.Close()
		})}, nil
	}
	return f, nil
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

func previewXtreamDumpFile(file string) (importDBPreview, error) {
	src, err := openImportDump(file)
	if err != nil {
		return importDBPreview{}, err
	}
	defer src.Close()
	return previewXtreamDump(src, filepath.Base(file))
}

func previewXtreamDump(src io.Reader, fileName string) (importDBPreview, error) {
	tables, err := parseMysqlDumpTables(src, []string{"member_groups", "reg_users", "users"})
	if err != nil {
		return importDBPreview{}, err
	}
	reg := tables["reg_users"]
	lines := tables["users"]
	groups := tables["member_groups"]
	if reg == nil || len(reg.Rows) == 0 {
		return importDBPreview{}, fmt.Errorf("not an Xtream UI dump: missing reg_users")
	}
	if lines == nil {
		return importDBPreview{}, fmt.Errorf("not an Xtream UI dump: missing users")
	}
	_, groupIsAdmin, groupIsReseller := xtreamGroupFlags(groups)
	byID := map[int64][]string{}
	for _, row := range reg.Rows {
		id := atoi64(mysqlRowGet(reg.Columns, row, "id"))
		byID[id] = row
	}
	adminIDs := xtreamAdminSourceIDs(reg, groupIsAdmin)
	now := time.Now()
	out := importDBPreview{
		Format:      "xtream-ui",
		File:        fileName,
		PanelSample: []importDBPanelPreview{},
		LineSample:  []importDBLinePreview{},
		Warnings:    []string{},
	}
	for _, row := range reg.Rows {
		id := atoi64(mysqlRowGet(reg.Columns, row, "id"))
		username := strings.TrimSpace(mysqlRowGet(reg.Columns, row, "username"))
		groupID := atoi64(mysqlRowGet(reg.Columns, row, "member_group_id"))
		ownerID := atoi64(mysqlRowGet(reg.Columns, row, "owner_id"))
		if username == "" {
			continue
		}
		if groupIsAdmin[groupID] || adminIDs[id] {
			out.AdminsSkipped++
			continue
		}
		if !groupIsReseller[groupID] && groupID != 0 {
			out.Warnings = appendUniqueWarning(out.Warnings, "Skipped panel accounts that are not resellers")
			continue
		}
		role := "RESELLER"
		ownerName := ""
		if ownerID > 0 && ownerID != id && !adminIDs[ownerID] && !groupIsAdmin[atoi64(mysqlRowGet(reg.Columns, byID[ownerID], "member_group_id"))] {
			role = "SUBRESELLER"
			if parent := byID[ownerID]; parent != nil {
				ownerName = mysqlRowGet(reg.Columns, parent, "username")
			}
		}
		status := "ACTIVE"
		if mysqlRowGet(reg.Columns, row, "status") == "0" {
			status = "SUSPENDED"
		}
		item := importDBPanelPreview{
			SourceID:      id,
			Username:      username,
			Role:          role,
			OwnerUsername: ownerName,
			Credits:       atof(mysqlRowGet(reg.Columns, row, "credits")),
			Status:        status,
		}
		out.PanelTotal++
		if role == "SUBRESELLER" {
			out.Subresellers++
		} else {
			out.Resellers++
		}
		if len(out.PanelSample) < 40 {
			out.PanelSample = append(out.PanelSample, item)
		}
	}
	for _, row := range lines.Rows {
		username := strings.TrimSpace(mysqlRowGet(lines.Columns, row, "username"))
		if username == "" {
			continue
		}
		out.LinesTotal++
		exp := xtreamUnixTime(mysqlRowGet(lines.Columns, row, "exp_date"))
		enabled := mysqlRowGet(lines.Columns, row, "enabled") != "0"
		adminEnabled := mysqlRowGet(lines.Columns, row, "admin_enabled") != "0"
		if exp != nil && exp.Before(now) {
			out.LinesExpired++
		}
		if !enabled || !adminEnabled {
			out.LinesDisabled++
		}
		if len(out.LineSample) >= 20 {
			continue
		}
		status := xtreamLineStatus(enabled, adminEnabled, mysqlRowGet(lines.Columns, row, "is_trial") == "1", exp, now)
		ownerName := ""
		memberID := atoi64(mysqlRowGet(lines.Columns, row, "member_id"))
		if parent := byID[memberID]; parent != nil {
			ownerName = mysqlRowGet(reg.Columns, parent, "username")
		}
		expStr := ""
		if exp != nil {
			expStr = exp.UTC().Format("2006-01-02 15:04")
		}
		out.LineSample = append(out.LineSample, importDBLinePreview{
			SourceID:      atoi64(mysqlRowGet(lines.Columns, row, "id")),
			Username:      username,
			Password:      mysqlRowGet(lines.Columns, row, "password"),
			OwnerUsername: ownerName,
			ExpiresAt:     expStr,
			MaxConn:       atoi(mysqlRowGet(lines.Columns, row, "max_connections")),
			Status:        status,
			Trial:         mysqlRowGet(lines.Columns, row, "is_trial") == "1",
		})
	}
	return out, nil
}

func (s *Server) runImportDBJob(jobID string, actorID int64, file string, importPanel, importLines, skipExpired, skipDisabled bool, panelPassword string) {
	defer func() {
		if rec := recover(); rec != nil {
			s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("panic: %v", rec))
		}
	}()
	logFn := func(line string) { s.appendFFmpegUpdateLog(jobID, line) }
	logFn("Opening dump " + filepath.Base(file))
	src, err := openImportDump(file)
	if err != nil {
		s.finalizeFFmpegUpdateJob(jobID, err)
		return
	}
	tables, err := parseMysqlDumpTables(src, []string{"member_groups", "reg_users", "users"})
	_ = src.Close()
	if err != nil {
		s.finalizeFFmpegUpdateJob(jobID, err)
		return
	}
	reg := tables["reg_users"]
	lineTbl := tables["users"]
	groups := tables["member_groups"]
	if reg == nil || lineTbl == nil {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("dump is missing Xtream UI tables"))
		return
	}
	ctx := context.Background()
	adminID, err := s.repo.GetFirstAdminUserID(ctx)
	if err != nil || adminID <= 0 {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("no Kalyx admin found to attach imported accounts"))
		return
	}
	adminName, _ := s.repo.GetUsernameByID(ctx, adminID)
	existingUsers, userErr := s.repo.ListExistingUsernames(ctx)
	if userErr != nil {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("list panel users: %w", userErr))
		return
	}
	if existingUsers == nil {
		existingUsers = map[string]int64{}
	}
	existingLines, lineErr := s.repo.ListExistingLineUsernames(ctx)
	if lineErr != nil {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("list lines: %w", lineErr))
		return
	}
	if existingLines == nil {
		existingLines = map[string]int64{}
	}
	_, groupIsAdmin, groupIsReseller := xtreamGroupFlags(groups)
	byID := map[int64][]string{}
	for _, row := range reg.Rows {
		id := atoi64(mysqlRowGet(reg.Columns, row, "id"))
		byID[id] = row
	}
	adminIDs := xtreamAdminSourceIDs(reg, groupIsAdmin)

	type pendingPanel struct {
		SourceID int64
		Row      []string
		Role     string
		OwnerSrc int64
	}
	var pending []pendingPanel
	if importPanel {
		for _, row := range reg.Rows {
			id := atoi64(mysqlRowGet(reg.Columns, row, "id"))
			username := strings.TrimSpace(mysqlRowGet(reg.Columns, row, "username"))
			groupID := atoi64(mysqlRowGet(reg.Columns, row, "member_group_id"))
			ownerID := atoi64(mysqlRowGet(reg.Columns, row, "owner_id"))
			if username == "" {
				continue
			}
			if groupIsAdmin[groupID] || adminIDs[id] {
				logFn("Skip Xtream admin " + username)
				continue
			}
			if !groupIsReseller[groupID] && groupID != 0 {
				continue
			}
			role := "RESELLER"
			if ownerID > 0 && ownerID != id && !adminIDs[ownerID] {
				parentGroup := atoi64(mysqlRowGet(reg.Columns, byID[ownerID], "member_group_id"))
				if !groupIsAdmin[parentGroup] {
					role = "SUBRESELLER"
				}
			}
			pending = append(pending, pendingPanel{SourceID: id, Row: row, Role: role, OwnerSrc: ownerID})
		}
	}

	created := map[int64]int64{}
	panelOK, panelSkip, panelFail := 0, 0, 0
	if importPanel {
		logFn(fmt.Sprintf("Importing %d panel accounts", len(pending)))
		progress := true
		for progress {
			progress = false
			for _, item := range pending {
				if _, ok := created[item.SourceID]; ok {
					continue
				}
				username := strings.TrimSpace(mysqlRowGet(reg.Columns, item.Row, "username"))
				if existingID, exists := existingUsers[username]; exists {
					created[item.SourceID] = existingID
					panelSkip++
					logFn("Skip existing panel user " + username)
					progress = true
					continue
				}
				ownerKalyx := adminID
				ownerName := adminName
				if item.Role == "SUBRESELLER" {
					parentID, ok := created[item.OwnerSrc]
					if !ok {
						continue
					}
					ownerKalyx = parentID
					ownerName, _ = s.repo.GetUsernameByID(ctx, parentID)
				}
				status := "ACTIVE"
				if mysqlRowGet(reg.Columns, item.Row, "status") == "0" {
					status = "SUSPENDED"
				}
				hash := strings.TrimSpace(mysqlRowGet(reg.Columns, item.Row, "password"))
				enc := ""
				if panelPassword != "" {
					bHash, hashErr := bcrypt.GenerateFromPassword([]byte(panelPassword), bcrypt.DefaultCost)
					if hashErr != nil {
						panelFail++
						logFn("FAIL " + username + ": " + hashErr.Error())
						created[item.SourceID] = 0
						progress = true
						continue
					}
					hash = string(bHash)
					if encVal, encErr := security.EncryptString(panelPassword, s.cfg.EncKey); encErr == nil {
						enc = encVal
					}
				} else if !strings.HasPrefix(hash, "$6$") {
					panelFail++
					logFn("FAIL " + username + ": panel password is not SHA-512 crypt; set a panel password in the form")
					created[item.SourceID] = 0
					progress = true
					continue
				}
				ownerPtr := &ownerKalyx
				acc, insErr := s.repo.ImportPanelUser(ctx, storage.ImportPanelUserInput{
					Username:      username,
					PasswordHash:  hash,
					PasswordEnc:   enc,
					Role:          item.Role,
					OwnerUserID:   ownerPtr,
					OwnerUsername: ownerName,
					Status:        status,
				})
				if insErr != nil {
					panelFail++
					logFn("FAIL " + username + ": " + insErr.Error())
					created[item.SourceID] = 0
					progress = true
					continue
				}
				created[item.SourceID] = acc.ID
				existingUsers[username] = acc.ID
				_ = s.repo.EnsureUserCredits(ctx, acc.ID)
				_ = s.repo.EnsureResellerSettings(ctx, acc.ID)
				_ = s.repo.EnsureResellerPackageDefaults(ctx, acc.ID)
				credits := atof(mysqlRowGet(reg.Columns, item.Row, "credits"))
				if credits > 0 {
					_ = s.repo.AddCredits(ctx, &actorID, acc.ID, credits, "IMPORT_DB", map[string]any{
						"source":   "xtream-ui",
						"username": username,
					})
				}
				panelOK++
				progress = true
				logFn(fmt.Sprintf("OK %s %s credits=%.2f", item.Role, username, credits))
			}
		}
		for _, item := range pending {
			if _, ok := created[item.SourceID]; ok {
				continue
			}
			panelFail++
			logFn("FAIL " + mysqlRowGet(reg.Columns, item.Row, "username") + ": owner was not imported")
		}
	}

	lineOK, lineSkip, lineFail := 0, 0, 0
	if importLines {
		logFn(fmt.Sprintf("Importing %d lines", len(lineTbl.Rows)))
		now := time.Now()
		for i, row := range lineTbl.Rows {
			username := strings.TrimSpace(mysqlRowGet(lineTbl.Columns, row, "username"))
			password := mysqlRowGet(lineTbl.Columns, row, "password")
			if username == "" || password == "" {
				lineSkip++
				continue
			}
			if _, exists := existingLines[username]; exists {
				lineSkip++
				continue
			}
			if _, exists := existingUsers[username]; exists {
				lineSkip++
				continue
			}
			exp := xtreamUnixTime(mysqlRowGet(lineTbl.Columns, row, "exp_date"))
			enabled := mysqlRowGet(lineTbl.Columns, row, "enabled") != "0"
			adminEnabled := mysqlRowGet(lineTbl.Columns, row, "admin_enabled") != "0"
			if skipExpired && exp != nil && exp.Before(now) {
				lineSkip++
				continue
			}
			if skipDisabled && (!enabled || !adminEnabled) {
				lineSkip++
				continue
			}
			status := xtreamLineStatus(enabled, adminEnabled, mysqlRowGet(lineTbl.Columns, row, "is_trial") == "1", exp, now)
			memberID := atoi64(mysqlRowGet(lineTbl.Columns, row, "member_id"))
			ownerID := adminID
			if mapped, ok := created[memberID]; ok && mapped > 0 {
				ownerID = mapped
			} else if existingName := strings.TrimSpace(mysqlRowGet(reg.Columns, byID[memberID], "username")); existingName != "" {
				if id, ok := existingUsers[existingName]; ok {
					ownerID = id
				}
			}
			maxConn := atoi(mysqlRowGet(lineTbl.Columns, row, "max_connections"))
			line, insErr := s.repo.ImportLine(ctx, storage.CreateLineInput{
				OwnerResellerID: ownerID,
				Username:        username,
				Password:        password,
				ExpiresAt:       exp,
				MaxConnections:  maxConn,
				Status:          status,
			}, s.cfg.EncKey, bcrypt.MinCost)
			if insErr != nil {
				lineFail++
				if lineFail <= 30 {
					logFn("FAIL line " + username + ": " + insErr.Error())
				}
				continue
			}
			if clientID, clientErr := s.repo.CreateClientUserWithCost(ctx, ownerID, username, password, bcrypt.MinCost); clientErr == nil {
				_ = s.repo.LinkLineClientUser(ctx, line.ID, clientID)
				existingUsers[username] = clientID
			}
			existingLines[username] = line.ID
			lineOK++
			if (i+1)%500 == 0 {
				logFn(fmt.Sprintf("Lines progress %d/%d (ok=%d skip=%d fail=%d)", i+1, len(lineTbl.Rows), lineOK, lineSkip, lineFail))
			}
		}
	}
	logFn("========== IMPORT SUMMARY ==========")
	logFn(fmt.Sprintf("Panel OK=%d skip=%d fail=%d", panelOK, panelSkip, panelFail))
	logFn(fmt.Sprintf("Lines OK=%d skip=%d fail=%d", lineOK, lineSkip, lineFail))
	if panelFail+lineFail > 0 {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("import finished with failures panel=%d lines=%d", panelFail, lineFail))
		return
	}
	s.finalizeFFmpegUpdateJob(jobID, nil)
}

func xtreamGroupFlags(groups *mysqlDumpTable) (adminIDs map[int64]bool, isAdmin map[int64]bool, isReseller map[int64]bool) {
	adminIDs = map[int64]bool{}
	isAdmin = map[int64]bool{}
	isReseller = map[int64]bool{}
	if groups == nil {
		return adminIDs, isAdmin, isReseller
	}
	for _, row := range groups.Rows {
		id := atoi64(mysqlRowGet(groups.Columns, row, "group_id"))
		if mysqlRowGet(groups.Columns, row, "is_admin") != "0" && mysqlRowGet(groups.Columns, row, "is_admin") != "" {
			isAdmin[id] = true
		}
		if mysqlRowGet(groups.Columns, row, "is_reseller") != "0" && mysqlRowGet(groups.Columns, row, "is_reseller") != "" {
			isReseller[id] = true
		}
	}
	return adminIDs, isAdmin, isReseller
}

func xtreamAdminSourceIDs(reg *mysqlDumpTable, isAdmin map[int64]bool) map[int64]bool {
	out := map[int64]bool{}
	if reg == nil {
		return out
	}
	for _, row := range reg.Rows {
		id := atoi64(mysqlRowGet(reg.Columns, row, "id"))
		gid := atoi64(mysqlRowGet(reg.Columns, row, "member_group_id"))
		if isAdmin[gid] {
			out[id] = true
		}
	}
	return out
}

func xtreamUnixTime(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" || strings.EqualFold(raw, "null") {
		return nil
	}
	sec, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || sec <= 0 {
		return nil
	}
	t := time.Unix(sec, 0).UTC()
	return &t
}

func xtreamLineStatus(enabled, adminEnabled, trial bool, exp *time.Time, now time.Time) string {
	if !enabled || !adminEnabled {
		return "SUSPENDED"
	}
	if exp != nil && exp.Before(now) {
		return "EXPIRED"
	}
	if trial {
		return "DEMO"
	}
	return "ACTIVE"
}

func atoi64(v string) int64 {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

func atoi(v string) int {
	return int(atoi64(v))
}

func atof(v string) float64 {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	n, _ := strconv.ParseFloat(v, 64)
	return n
}

func appendUniqueWarning(list []string, msg string) []string {
	for _, e := range list {
		if e == msg {
			return list
		}
	}
	return append(list, msg)
}
