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
	OwnerSourceID int64   `json:"owner_source_id"`
	OwnerUsername string  `json:"owner_username"`
	Credits       float64 `json:"credits"`
	Status        string  `json:"status"`
	LineCount     int     `json:"line_count"`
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
	Accounts      []importDBPanelPreview `json:"accounts"`
	PanelSample   []importDBPanelPreview `json:"panel_sample"`
	LineSample    []importDBLinePreview  `json:"line_sample"`
	Warnings      []string               `json:"warnings"`
}

type importDBApplyOpts struct {
	File          string
	ImportPanel   bool
	ImportLines   bool
	SkipExpired   bool
	SkipDisabled  bool
	PanelPassword string
	PanelIDs      []int64
	OrphanToAdmin bool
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
		File          string  `json:"file"`
		ImportPanel   *bool   `json:"import_panel"`
		ImportLines   *bool   `json:"import_lines"`
		SkipExpired   bool    `json:"skip_expired"`
		SkipDisabled  bool    `json:"skip_disabled"`
		PanelPassword string  `json:"panel_password"`
		PanelIDs      []int64 `json:"panel_ids"`
		OrphanToAdmin *bool   `json:"orphan_to_admin"`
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
	orphanToAdmin := true
	if req.OrphanToAdmin != nil {
		orphanToAdmin = *req.OrphanToAdmin
	}
	go s.runImportDBJob(job.ID, user.ID, importDBApplyOpts{
		File:          file,
		ImportPanel:   importPanel,
		ImportLines:   importLines,
		SkipExpired:   req.SkipExpired,
		SkipDisabled:  req.SkipDisabled,
		PanelPassword: strings.TrimSpace(req.PanelPassword),
		PanelIDs:      req.PanelIDs,
		OrphanToAdmin: orphanToAdmin,
	})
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
	kinds := xtreamGroupFlags(groups)
	byID := map[int64][]string{}
	for _, row := range reg.Rows {
		id := atoi64(mysqlRowGet(reg.Columns, row, "id"))
		byID[id] = row
	}
	adminIDs := xtreamAdminSourceIDs(reg, kinds.Admin)
	lineCountByOwner := map[int64]int{}
	now := time.Now()
	out := importDBPreview{
		Format:      "xtream-ui",
		File:        fileName,
		Accounts:    []importDBPanelPreview{},
		PanelSample: []importDBPanelPreview{},
		LineSample:  []importDBLinePreview{},
		Warnings:    []string{},
	}
	for _, row := range lines.Rows {
		username := strings.TrimSpace(mysqlRowGet(lines.Columns, row, "username"))
		if username == "" {
			continue
		}
		out.LinesTotal++
		memberID := atoi64(mysqlRowGet(lines.Columns, row, "member_id"))
		lineCountByOwner[memberID]++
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
	orphanAdminLines := lineCountByOwner[0]
	adminRowSeen := false
	for _, row := range reg.Rows {
		id := atoi64(mysqlRowGet(reg.Columns, row, "id"))
		username := strings.TrimSpace(mysqlRowGet(reg.Columns, row, "username"))
		groupID := atoi64(mysqlRowGet(reg.Columns, row, "member_group_id"))
		ownerID := atoi64(mysqlRowGet(reg.Columns, row, "owner_id"))
		if username == "" {
			continue
		}
		status := "ACTIVE"
		if mysqlRowGet(reg.Columns, row, "status") == "0" {
			status = "SUSPENDED"
		}
		if kinds.Admin[groupID] || adminIDs[id] {
			lineCount := lineCountByOwner[id]
			if !adminRowSeen {
				lineCount += orphanAdminLines
				adminRowSeen = true
			}
			item := importDBPanelPreview{
				SourceID:  id,
				Username:  username,
				Role:      "ADMIN",
				Credits:   atof(mysqlRowGet(reg.Columns, row, "credits")),
				Status:    status,
				LineCount: lineCount,
			}
			out.AdminsSkipped++
			out.Accounts = append(out.Accounts, item)
			if len(out.PanelSample) < 40 {
				out.PanelSample = append(out.PanelSample, item)
			}
			continue
		}
		if !kinds.Reseller[groupID] && groupID != 0 {
			out.Warnings = appendUniqueWarning(out.Warnings, "Skipped panel accounts that are not resellers")
			continue
		}
		parentGroup := xtreamParentGroupID(reg, byID, ownerID)
		role := xtreamPanelRole(ownerID, groupID, adminIDs, kinds, parentGroup)
		ownerName := ""
		ownerSrc := int64(0)
		if ownerID > 0 && ownerID != id && !adminIDs[ownerID] && !kinds.Admin[parentGroup] {
			ownerSrc = ownerID
			if parent := byID[ownerID]; parent != nil {
				ownerName = mysqlRowGet(reg.Columns, parent, "username")
			}
		}
		item := importDBPanelPreview{
			SourceID:      id,
			Username:      username,
			Role:          role,
			OwnerSourceID: ownerSrc,
			OwnerUsername: ownerName,
			Credits:       atof(mysqlRowGet(reg.Columns, row, "credits")),
			Status:        status,
			LineCount:     lineCountByOwner[id],
		}
		out.PanelTotal++
		if role == "SUBRESELLER" {
			out.Subresellers++
		} else {
			out.Resellers++
		}
		out.Accounts = append(out.Accounts, item)
		if len(out.PanelSample) < 40 {
			out.PanelSample = append(out.PanelSample, item)
		}
	}
	return out, nil
}

func (s *Server) runImportDBJob(jobID string, actorID int64, opts importDBApplyOpts) {
	defer func() {
		if rec := recover(); rec != nil {
			s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("panic: %v", rec))
		}
	}()
	file := opts.File
	importPanel := opts.ImportPanel
	importLines := opts.ImportLines
	skipExpired := opts.SkipExpired
	skipDisabled := opts.SkipDisabled
	panelPassword := opts.PanelPassword
	logFn := func(line string) { s.appendFFmpegUpdateLog(jobID, line) }
	logFn("Opening dump " + filepath.Base(file))
	src, err := openImportDump(file)
	if err != nil {
		s.finalizeFFmpegUpdateJob(jobID, err)
		return
	}
	tables, err := parseMysqlDumpTables(src, []string{"member_groups", "reg_users", "users", "bouquets"})
	_ = src.Close()
	if err != nil {
		s.finalizeFFmpegUpdateJob(jobID, err)
		return
	}
	reg := tables["reg_users"]
	lineTbl := tables["users"]
	groups := tables["member_groups"]
	xtreamAdultIDs := xtreamAdultBouquetIDs(tables["bouquets"])
	if len(xtreamAdultIDs) > 0 {
		logFn(fmt.Sprintf("Xtream adult bouquets detected: %d", len(xtreamAdultIDs)))
	}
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
	existingRoles, roleErr := s.repo.ListExistingUserRoles(ctx)
	if roleErr != nil {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("list panel user roles: %w", roleErr))
		return
	}
	if existingRoles == nil {
		existingRoles = map[string]string{}
	}
	existingLines, lineErr := s.repo.ListExistingLineUsernames(ctx)
	if lineErr != nil {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("list lines: %w", lineErr))
		return
	}
	if existingLines == nil {
		existingLines = map[string]int64{}
	}
	kinds := xtreamGroupFlags(groups)
	byID := map[int64][]string{}
	for _, row := range reg.Rows {
		id := atoi64(mysqlRowGet(reg.Columns, row, "id"))
		byID[id] = row
	}
	adminIDs := xtreamAdminSourceIDs(reg, kinds.Admin)
	selected := map[int64]bool{}
	for _, id := range opts.PanelIDs {
		if id > 0 {
			selected[id] = true
		}
	}
	if len(selected) == 0 {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("select at least one admin, reseller or subreseller"))
		return
	}

	type pendingPanel struct {
		SourceID int64
		Row      []string
		Role     string
		OwnerSrc int64
	}
	created := map[int64]int64{}
	adminSelected := false
	for _, row := range reg.Rows {
		id := atoi64(mysqlRowGet(reg.Columns, row, "id"))
		if !selected[id] {
			continue
		}
		username := strings.TrimSpace(mysqlRowGet(reg.Columns, row, "username"))
		groupID := atoi64(mysqlRowGet(reg.Columns, row, "member_group_id"))
		if kinds.Admin[groupID] || adminIDs[id] {
			created[id] = adminID
			adminSelected = true
			logFn("Xtream admin " + username + ": clients attach to Kalyx admin")
		}
	}
	var pending []pendingPanel
	for _, row := range reg.Rows {
		id := atoi64(mysqlRowGet(reg.Columns, row, "id"))
		if !selected[id] {
			continue
		}
		username := strings.TrimSpace(mysqlRowGet(reg.Columns, row, "username"))
		groupID := atoi64(mysqlRowGet(reg.Columns, row, "member_group_id"))
		ownerID := atoi64(mysqlRowGet(reg.Columns, row, "owner_id"))
		if username == "" {
			continue
		}
		if kinds.Admin[groupID] || adminIDs[id] {
			continue
		}
		if !kinds.Reseller[groupID] && groupID != 0 {
			continue
		}
		parentGroup := xtreamParentGroupID(reg, byID, ownerID)
		role := xtreamPanelRole(ownerID, groupID, adminIDs, kinds, parentGroup)
		ownerSrc := ownerID
		if role == "RESELLER" {
			ownerSrc = 0
		}
		if role == "SUBRESELLER" && !selected[ownerID] {
			if !opts.OrphanToAdmin {
				logFn("Skip " + username + ": owner was not selected")
				continue
			}
			role = "RESELLER"
			ownerSrc = 0
			logFn("Promote " + username + " to RESELLER under admin (owner not imported)")
		}
		pending = append(pending, pendingPanel{SourceID: id, Row: row, Role: role, OwnerSrc: ownerSrc})
	}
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
					role := strings.ToUpper(strings.TrimSpace(existingRoles[username]))
					if role == "RESELLER" || role == "SUBRESELLER" {
						created[item.SourceID] = existingID
						s.assignImportedResellerDNS(ctx, existingID, mysqlRowGet(reg.Columns, item.Row, "reseller_dns"))
						panelSkip++
						logFn("Skip existing panel user " + username)
						progress = true
						continue
					}
					if role == "CLIENT" {
						if _, hasLine := existingLines[username]; hasLine {
							panelFail++
							logFn("FAIL " + username + ": username already exists as CLIENT with a line")
							created[item.SourceID] = 0
							progress = true
							continue
						}
						status := "ACTIVE"
						if mysqlRowGet(reg.Columns, item.Row, "status") == "0" {
							status = "SUSPENDED"
						}
						hash, enc, hashErr := s.importPanelPasswordHash(mysqlRowGet(reg.Columns, item.Row, "password"), panelPassword)
						if hashErr != nil {
							panelFail++
							logFn("FAIL " + username + ": " + hashErr.Error())
							created[item.SourceID] = 0
							progress = true
							continue
						}
						ownerKalyx := adminID
						ownerName := adminName
						if item.Role == "SUBRESELLER" && item.OwnerSrc > 0 {
							parentID, ok := created[item.OwnerSrc]
							if !ok {
								continue
							}
							ownerKalyx = parentID
							ownerName, _ = s.repo.GetUsernameByID(ctx, parentID)
						}
						ownerPtr := &ownerKalyx
						if convErr := s.repo.ConvertClientToPanelUser(ctx, existingID, storage.ImportPanelUserInput{
							Username:      username,
							PasswordHash:  hash,
							PasswordEnc:   enc,
							Role:          item.Role,
							OwnerUserID:   ownerPtr,
							OwnerUsername: ownerName,
							Status:        status,
						}); convErr != nil {
							panelFail++
							logFn("FAIL " + username + ": " + convErr.Error())
							created[item.SourceID] = 0
							progress = true
							continue
						}
						created[item.SourceID] = existingID
						existingRoles[username] = item.Role
						_ = s.repo.EnsureUserCredits(ctx, existingID)
						_ = s.repo.EnsureResellerSettings(ctx, existingID)
						_ = s.repo.EnsureResellerPackageDefaults(ctx, existingID)
						credits := atof(mysqlRowGet(reg.Columns, item.Row, "credits"))
						if credits > 0 {
							_ = s.repo.AddCredits(ctx, &actorID, existingID, credits, "IMPORT_DB", map[string]any{
								"source":   "xtream-ui",
								"username": username,
							})
						}
						panelOK++
						progress = true
						logFn(fmt.Sprintf("Converted CLIENT %s to %s credits=%.2f", username, item.Role, credits))
						continue
					}
					panelFail++
					logFn("FAIL " + username + ": username already exists as " + role)
					created[item.SourceID] = 0
					progress = true
					continue
				}
				ownerKalyx := adminID
				ownerName := adminName
				if item.Role == "SUBRESELLER" && item.OwnerSrc > 0 {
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
				hash, enc, hashErr := s.importPanelPasswordHash(mysqlRowGet(reg.Columns, item.Row, "password"), panelPassword)
				if hashErr != nil {
					panelFail++
					logFn("FAIL " + username + ": " + hashErr.Error())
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
				existingRoles[username] = item.Role
				_ = s.repo.EnsureUserCredits(ctx, acc.ID)
				_ = s.repo.EnsureResellerSettings(ctx, acc.ID)
				s.assignImportedResellerDNS(ctx, acc.ID, mysqlRowGet(reg.Columns, item.Row, "reseller_dns"))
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
	} else {
		for _, item := range pending {
			username := strings.TrimSpace(mysqlRowGet(reg.Columns, item.Row, "username"))
			if existingID, exists := existingUsers[username]; exists {
				role := strings.ToUpper(strings.TrimSpace(existingRoles[username]))
				if role == "RESELLER" || role == "SUBRESELLER" {
					created[item.SourceID] = existingID
				}
			}
		}
	}

	lineOK, lineSkip, lineFail, lineAdult := 0, 0, 0, 0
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
			leftoverClientID := int64(0)
			if existingID, exists := existingUsers[username]; exists {
				role := strings.ToUpper(strings.TrimSpace(existingRoles[username]))
				if role == "CLIENT" {
					leftoverClientID = existingID
				} else {
					lineSkip++
					continue
				}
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
			if memberID == 0 {
				if !adminSelected {
					lineSkip++
					continue
				}
			} else if !selected[memberID] {
				lineSkip++
				continue
			} else if mapped, ok := created[memberID]; ok && mapped > 0 {
				ownerID = mapped
			} else if parent := byID[memberID]; parent != nil {
				existingName := strings.TrimSpace(mysqlRowGet(reg.Columns, parent, "username"))
				id, ok := existingUsers[existingName]
				role := strings.ToUpper(strings.TrimSpace(existingRoles[existingName]))
				if !ok || (role != "RESELLER" && role != "SUBRESELLER" && role != "ADMIN") {
					lineSkip++
					continue
				}
				ownerID = id
			} else {
				lineSkip++
				continue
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
			if leftoverClientID > 0 {
				_ = s.repo.ReassignClientOwner(ctx, leftoverClientID, ownerID)
				_ = s.repo.LinkLineClientUser(ctx, line.ID, leftoverClientID)
			} else if clientID, clientErr := s.repo.CreateClientUserWithCost(ctx, ownerID, username, password, bcrypt.MinCost); clientErr == nil {
				_ = s.repo.LinkLineClientUser(ctx, line.ID, clientID)
				existingUsers[username] = clientID
				existingRoles[username] = "CLIENT"
			}
			includeAdult := xtreamLineHasAdult(mysqlRowGet(lineTbl.Columns, row, "bouquet"), xtreamAdultIDs)
			if includeAdult {
				lineAdult++
			}
			s.assignImportedLineDefaultBouquets(ctx, line.ID, includeAdult)
			existingLines[username] = line.ID
			lineOK++
			if (i+1)%500 == 0 {
				logFn(fmt.Sprintf("Lines progress %d/%d (ok=%d skip=%d fail=%d)", i+1, len(lineTbl.Rows), lineOK, lineSkip, lineFail))
			}
		}
	}
	logFn("========== IMPORT SUMMARY ==========")
	logFn(fmt.Sprintf("Panel OK=%d skip=%d fail=%d", panelOK, panelSkip, panelFail))
	logFn(fmt.Sprintf("Lines OK=%d skip=%d fail=%d adult=%d", lineOK, lineSkip, lineFail, lineAdult))
	if panelFail+lineFail > 0 {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("import finished with failures panel=%d lines=%d", panelFail, lineFail))
		return
	}
	s.finalizeFFmpegUpdateJob(jobID, nil)
}

func (s *Server) assignImportedLineDefaultBouquets(ctx context.Context, lineID int64, includeAdult bool) {
	if lineID <= 0 {
		return
	}
	super := storage.LineSuperBouquets{MoviesEnabled: true, ShowsEnabled: true}
	_ = s.repo.UpsertLineSuperBouquets(ctx, lineID, super)
	items, err := s.repo.ListBouquets(ctx, false, "")
	if err != nil {
		return
	}
	manualIDs := make([]int64, 0, len(items))
	for _, item := range items {
		isAdult := storage.IsAdultBouquet(item)
		if isAdult && !includeAdult {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(item.ContentType)) {
		case "live", "radio":
			manualIDs = append(manualIDs, item.ID)
		}
	}
	bouquetIDs, err := s.composeLineBouquetIDs(ctx, manualIDs, super)
	if err != nil {
		return
	}
	_ = s.repo.ReplaceLineBouquets(ctx, lineID, bouquetIDs)
}

func xtreamAdultBouquetIDs(tbl *mysqlDumpTable) map[int64]bool {
	out := map[int64]bool{}
	if tbl == nil {
		return out
	}
	for _, row := range tbl.Rows {
		id := atoi64(mysqlRowGet(tbl.Columns, row, "id"))
		name := mysqlRowGet(tbl.Columns, row, "bouquet_name")
		if id > 0 && storage.IsAdultBouquetName(name, "") {
			out[id] = true
		}
	}
	return out
}

func parseXtreamBouquetIDs(raw string) []int64 {
	raw = strings.TrimSpace(raw)
	raw = strings.Trim(raw, "[]")
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]int64, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		part = strings.Trim(part, `"'`)
		if n := atoi64(part); n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func xtreamLineHasAdult(bouquetRaw string, adultIDs map[int64]bool) bool {
	if len(adultIDs) == 0 {
		return false
	}
	for _, id := range parseXtreamBouquetIDs(bouquetRaw) {
		if adultIDs[id] {
			return true
		}
	}
	return false
}

func (s *Server) importPanelPasswordHash(sourceHash, panelPassword string) (hash string, enc string, err error) {
	hash = strings.TrimSpace(sourceHash)
	if strings.TrimSpace(panelPassword) != "" {
		bHash, hashErr := bcrypt.GenerateFromPassword([]byte(panelPassword), bcrypt.DefaultCost)
		if hashErr != nil {
			return "", "", hashErr
		}
		hash = string(bHash)
		if encVal, encErr := security.EncryptString(panelPassword, s.cfg.EncKey); encErr == nil {
			enc = encVal
		}
		return hash, enc, nil
	}
	if xtreamPanelHashUsable(hash) {
		return hash, "", nil
	}
	return "", "", fmt.Errorf("panel password is not SHA-512 crypt or bcrypt; set a panel password in the form")
}

func normalizeImportedResellerDNS(raw string) string {
	host := strings.TrimSpace(strings.ToLower(raw))
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	if cut := strings.IndexAny(host, "/?#"); cut >= 0 {
		host = host[:cut]
	}
	if cut := strings.Index(host, ":"); cut >= 0 {
		host = host[:cut]
	}
	host = strings.Trim(host, ".")
	if host == "" || len(host) > 253 || !strings.Contains(host, ".") {
		return ""
	}
	for _, r := range host {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			continue
		}
		return ""
	}
	return host
}

func (s *Server) assignImportedResellerDNS(ctx context.Context, userID int64, raw string) {
	dns := normalizeImportedResellerDNS(raw)
	if s == nil || s.repo == nil || userID <= 0 || dns == "" {
		return
	}
	_ = s.repo.EnsureResellerSettings(ctx, userID)
	current, err := s.repo.GetResellerSettings(ctx, userID)
	if err != nil || strings.TrimSpace(current.ResellerDNS) != "" {
		return
	}
	_ = s.repo.UpdateResellerSettings(ctx, userID, storage.UpdateResellerSettingsInput{ResellerDNS: &dns})
}

type xtreamPanelRepairCounts struct {
	Accounts  int
	Passwords int
	DNS       int
}

func xtreamPanelRepairSQL(reg *mysqlDumpTable) (string, xtreamPanelRepairCounts) {
	return xtreamPanelRepairSQLMapped(reg, nil)
}

func xtreamPanelRepairSQLMapped(reg *mysqlDumpTable, kalyxByXtream map[string]string) (string, xtreamPanelRepairCounts) {
	var counts xtreamPanelRepairCounts
	if reg == nil {
		return "", counts
	}
	seen := map[string]bool{}
	var b strings.Builder
	b.WriteString("BEGIN;\n")
	for _, row := range reg.Rows {
		username := strings.TrimSpace(mysqlRowGet(reg.Columns, row, "username"))
		key := strings.ToLower(username)
		if username == "" || seen[key] {
			continue
		}
		target := username
		if kalyxByXtream != nil {
			mapped, ok := kalyxByXtream[key]
			if !ok {
				continue
			}
			target = mapped
		}
		seen[key] = true
		counts.Accounts++
		userSQL := sqlLiteral(target)
		if hash := strings.TrimSpace(mysqlRowGet(reg.Columns, row, "password")); xtreamPanelHashUsable(hash) {
			counts.Passwords++
			fmt.Fprintf(&b, `UPDATE users SET password_hash = %s, password_enc = '', session_version = session_version + 1 WHERE lower(username) = lower(%s) AND role IN ('RESELLER', 'SUBRESELLER') AND password_hash IS DISTINCT FROM %s;
`, sqlLiteral(hash), userSQL, sqlLiteral(hash))
		}
		if dns := normalizeImportedResellerDNS(mysqlRowGet(reg.Columns, row, "reseller_dns")); dns != "" {
			counts.DNS++
			fmt.Fprintf(&b, `INSERT INTO reseller_settings (user_id, reseller_dns)
SELECT id, %s FROM users WHERE lower(username) = lower(%s) AND role IN ('RESELLER', 'SUBRESELLER')
ON CONFLICT (user_id) DO UPDATE SET reseller_dns = EXCLUDED.reseller_dns, updated_at = NOW()
WHERE reseller_settings.reseller_dns = '';
`, sqlLiteral(dns), userSQL)
		}
	}
	b.WriteString("COMMIT;\n")
	return b.String(), counts
}

func sqlLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func xtreamPanelHashUsable(hash string) bool {
	h := strings.TrimSpace(hash)
	return strings.HasPrefix(h, "$6$") ||
		strings.HasPrefix(h, "$2a$") ||
		strings.HasPrefix(h, "$2b$") ||
		strings.HasPrefix(h, "$2y$")
}

type xtreamGroupKinds struct {
	Admin    map[int64]bool
	Reseller map[int64]bool
	Master   map[int64]bool
	Sub      map[int64]bool
}

func xtreamNormalizeGroupName(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.ReplaceAll(n, "_", " ")
	n = strings.ReplaceAll(n, "-", " ")
	return strings.Join(strings.Fields(n), " ")
}

func xtreamIsMasterResellerGroup(name string) bool {
	n := xtreamNormalizeGroupName(name)
	if n == "" {
		return false
	}
	compact := strings.ReplaceAll(n, " ", "")
	if strings.Contains(compact, "masterreseller") {
		return true
	}
	return strings.Contains(n, "master") && strings.Contains(n, "reseller")
}

func xtreamIsSubresellerGroup(name string) bool {
	n := xtreamNormalizeGroupName(name)
	compact := strings.ReplaceAll(n, " ", "")
	return strings.Contains(compact, "subreseller")
}

func xtreamGroupFlags(groups *mysqlDumpTable) xtreamGroupKinds {
	out := xtreamGroupKinds{
		Admin:    map[int64]bool{},
		Reseller: map[int64]bool{},
		Master:   map[int64]bool{},
		Sub:      map[int64]bool{},
	}
	if groups == nil {
		return out
	}
	for _, row := range groups.Rows {
		id := atoi64(mysqlRowGet(groups.Columns, row, "group_id"))
		if id == 0 {
			id = atoi64(mysqlRowGet(groups.Columns, row, "id"))
		}
		if id == 0 {
			continue
		}
		name := mysqlRowGet(groups.Columns, row, "group_name")
		adminFlag := mysqlRowGet(groups.Columns, row, "is_admin")
		resellerFlag := mysqlRowGet(groups.Columns, row, "is_reseller")
		isAdminFlag := adminFlag != "0" && adminFlag != ""
		isResellerFlag := resellerFlag != "0" && resellerFlag != ""
		if xtreamIsMasterResellerGroup(name) {
			out.Master[id] = true
			out.Reseller[id] = true
			continue
		}
		if xtreamIsSubresellerGroup(name) {
			out.Sub[id] = true
			out.Reseller[id] = true
			continue
		}
		if isAdminFlag && !isResellerFlag {
			out.Admin[id] = true
			continue
		}
		if isResellerFlag {
			out.Reseller[id] = true
		}
	}
	return out
}

func xtreamPanelRole(ownerID, ownGroupID int64, adminIDs map[int64]bool, kinds xtreamGroupKinds, parentGroupID int64) string {
	if kinds.Sub[ownGroupID] {
		if ownerID <= 0 || adminIDs[ownerID] || kinds.Admin[parentGroupID] {
			return "RESELLER"
		}
		return "SUBRESELLER"
	}
	if ownerID <= 0 || adminIDs[ownerID] || kinds.Admin[parentGroupID] || kinds.Master[parentGroupID] {
		return "RESELLER"
	}
	return "SUBRESELLER"
}

func xtreamParentGroupID(reg *mysqlDumpTable, byID map[int64][]string, ownerID int64) int64 {
	if ownerID <= 0 || reg == nil {
		return 0
	}
	parent := byID[ownerID]
	if parent == nil {
		return 0
	}
	return atoi64(mysqlRowGet(reg.Columns, parent, "member_group_id"))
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
