package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/storage"
)

type vodImportTMDBCandidate struct {
	TMDBID      int64  `json:"tmdb_id"`
	Title       string `json:"title"`
	ReleaseDate string `json:"release_date"`
	Year        int    `json:"year"`
	Score       int    `json:"score"`
	PosterURL   string `json:"poster_url,omitempty"`
}

type vodImportPreviewItem struct {
	ID              string                   `json:"id"`
	FolderName      string                   `json:"folder_name"`
	FolderPath      string                   `json:"folder_path"`
	FileName        string                   `json:"file_name"`
	FilePath        string                   `json:"file_path"`
	InferredTitle   string                   `json:"inferred_title"`
	InferredYear    int                      `json:"inferred_year"`
	Selected        bool                     `json:"selected"`
	SelectedTMDBID  int64                    `json:"selected_tmdb_id"`
	Candidates      []vodImportTMDBCandidate `json:"candidates"`
	BestTitle       string                   `json:"best_title,omitempty"`
	BestReleaseDate string                   `json:"best_release_date,omitempty"`
}

func (s *Server) handleAdminVODImportMultipleScan(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || user.Role == RoleClient {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Scope        string `json:"scope"`
		RootPath     string `json:"root_path"`
		Language     string `json:"language"`
		MaxFiles     int    `json:"max_files"`
		IncludeAdult bool   `json:"include_adult"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	scope, lbNodeID, scopeErr := s.resolveDNSNodeScope(r.Context(), strings.TrimSpace(req.Scope))
	if scopeErr != nil {
		http.Error(w, "invalid scope", http.StatusBadRequest)
		return
	}
	rootPath := normalizeAnyAbsolutePath(req.RootPath)
	if rootPath == "" {
		http.Error(w, "root_path is required and must be absolute", http.StatusBadRequest)
		return
	}
	maxFiles := req.MaxFiles
	if maxFiles <= 0 {
		maxFiles = 1200
	}
	if maxFiles > 5000 {
		maxFiles = 5000
	}
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "ro-RO"
	}

	videoFiles, err := s.listVODVideoFilesRecursively(r.Context(), lbNodeID, rootPath, maxFiles)
	if err != nil {
		http.Error(w, "failed to scan folder: "+err.Error(), http.StatusBadGateway)
		return
	}
	if len(videoFiles) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"scope":     scope,
			"root_path": rootPath,
			"items":     []vodImportPreviewItem{},
			"total":     0,
			"truncated": false,
			"max_files": maxFiles,
		})
		return
	}

	tmdbKey := ""
	if cfg, cfgErr := s.loadTMDBConfig(r.Context()); cfgErr == nil {
		tmdbKey = strings.TrimSpace(cfg.APIKey)
	}

	items := make([]vodImportPreviewItem, 0, len(videoFiles))
	for i, filePath := range videoFiles {
		folderPath := normalizeAnyAbsolutePath(filepath.Dir(filePath))
		folderName := strings.TrimSpace(filepath.Base(folderPath))
		if folderName == "" || folderName == "." || folderName == string(filepath.Separator) {
			folderName = "VOD Imported"
		}
		fileName := strings.TrimSpace(filepath.Base(filePath))
		title, year := inferMovieTitleYearFromPath(filePath)
		cands := []vodImportTMDBCandidate{}
		selectedTMDBID := int64(0)
		bestTitle := ""
		bestReleaseDate := ""
		if tmdbKey != "" && strings.TrimSpace(title) != "" {
			cands = s.searchTMDBCandidatesForImport(r.Context(), tmdbKey, title, year, lang, req.IncludeAdult)
			if len(cands) > 0 {
				selectedTMDBID = cands[0].TMDBID
				bestTitle = cands[0].Title
				bestReleaseDate = cands[0].ReleaseDate
			}
		}
		items = append(items, vodImportPreviewItem{
			ID:              strconv.Itoa(i + 1),
			FolderName:      folderName,
			FolderPath:      folderPath,
			FileName:        fileName,
			FilePath:        filePath,
			InferredTitle:   title,
			InferredYear:    year,
			Selected:        true,
			SelectedTMDBID:  selectedTMDBID,
			Candidates:      cands,
			BestTitle:       bestTitle,
			BestReleaseDate: bestReleaseDate,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"scope":     scope,
		"root_path": rootPath,
		"items":     items,
		"total":     len(items),
		"truncated": len(items) >= maxFiles,
		"max_files": maxFiles,
	})
}

func (s *Server) handleAdminVODImportMultipleApply(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || user.Role == RoleClient {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Scope    string                 `json:"scope"`
		Language string                 `json:"language"`
		Items    []vodImportPreviewItem `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if len(req.Items) == 0 {
		http.Error(w, "items are required", http.StatusBadRequest)
		return
	}
	_, lbNodeID, scopeErr := s.resolveDNSNodeScope(r.Context(), strings.TrimSpace(req.Scope))
	if scopeErr != nil {
		http.Error(w, "invalid scope", http.StatusBadRequest)
		return
	}

	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "ro-RO"
	}
	tmdbKey := ""
	if cfg, cfgErr := s.loadTMDBConfig(r.Context()); cfgErr == nil {
		tmdbKey = strings.TrimSpace(cfg.APIKey)
	}

	createdCount := 0
	updatedCount := 0
	skippedCount := 0
	errorRows := make([]map[string]any, 0)
	bouquetCache := map[string]int64{}

	for _, row := range req.Items {
		if !row.Selected {
			continue
		}
		filePath := normalizeAnyAbsolutePath(row.FilePath)
		if filePath == "" {
			skippedCount++
			continue
		}
		folderName := strings.TrimSpace(row.FolderName)
		if folderName == "" {
			folderName = strings.TrimSpace(filepath.Base(filepath.Dir(filePath)))
		}
		if folderName == "" || folderName == "." || folderName == "/" || folderName == `\` {
			folderName = "VOD Imported"
		}
		bouquetID, bqErr := s.ensureVODBouquetByName(r.Context(), folderName, bouquetCache)
		if bqErr != nil {
			errorRows = append(errorRows, map[string]any{
				"file_path": filePath,
				"error":     bqErr.Error(),
			})
			continue
		}

		meta := map[string]any{
			"schema":        "kalyx_vod_v1",
			"category_type": "vod",
			"source_scope":  strings.TrimSpace(req.Scope),
			"tmdb_language": lang,
			"direct_source": true,
		}
		streamName := strings.TrimSpace(row.InferredTitle)
		if streamName == "" {
			streamName = strings.TrimSpace(strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath)))
		}
		if streamName == "" {
			streamName = strings.TrimSpace(filepath.Base(filePath))
		}
		logoURL := ""
		epgID := ""
		tmdbID := row.SelectedTMDBID
		if tmdbID > 0 {
			epgID = strconv.FormatInt(tmdbID, 10)
			meta["tmdb_id"] = epgID
			if tmdbKey != "" {
				if details := s.fetchTMDBImportDetails(r.Context(), tmdbKey, tmdbID, lang); details != nil {
					if title := strings.TrimSpace(fmt.Sprint(details["title"])); title != "" {
						streamName = title
						meta["tmdb_results"] = title
					}
					if poster := strings.TrimSpace(fmt.Sprint(details["poster_url"])); poster != "" {
						logoURL = poster
					}
					if backdrop := strings.TrimSpace(fmt.Sprint(details["backdrop_url"])); backdrop != "" {
						meta["backdrop_url"] = backdrop
					}
					if overview := strings.TrimSpace(fmt.Sprint(details["overview"])); overview != "" {
						meta["plot"] = overview
					}
					if rel := strings.TrimSpace(fmt.Sprint(details["release_date"])); rel != "" {
						meta["release_date"] = rel
					}
					if runtime := strings.TrimSpace(fmt.Sprint(details["runtime"])); runtime != "" {
						meta["runtime"] = runtime
					}
					if rating := strings.TrimSpace(fmt.Sprint(details["vote_average"])); rating != "" {
						meta["rating"] = rating
					}
					if genres := strings.TrimSpace(fmt.Sprint(details["genres"])); genres != "" {
						meta["genres"] = genres
					}
					if director := strings.TrimSpace(fmt.Sprint(details["director"])); director != "" {
						meta["director"] = director
					}
					if country := strings.TrimSpace(fmt.Sprint(details["country"])); country != "" {
						meta["country"] = country
					}
					if trailer := strings.TrimSpace(fmt.Sprint(details["youtube_trailer"])); trailer != "" {
						meta["youtube_trailer"] = trailer
					}
				}
			}
		}
		rawNotes, _ := json.Marshal(meta)
		notes := string(rawNotes)

		existing, exactErr := s.repo.GetStreamByExactSourceURL(r.Context(), filePath)
		if exactErr == nil && existing.ID > 0 {
			existing.Name = streamName
			existing.BouquetID = bouquetID
			existing.StreamType = "direct_source"
			existing.Status = "active"
			existing.LogoURL = logoURL
			existing.EPGID = epgID
			existing.Notes = notes
			if updErr := s.repo.UpdateStream(r.Context(), existing); updErr != nil {
				errorRows = append(errorRows, map[string]any{
					"file_path": filePath,
					"error":     updErr.Error(),
				})
				continue
			}
			if srcErr := s.repo.ReplaceStreamSources(r.Context(), existing.ID, []storage.StreamSource{
				{
					SourceURL:  filePath,
					Priority:   1,
					IsActive:   true,
					SourceType: inferSourceType(filePath),
				},
			}); srcErr != nil {
				errorRows = append(errorRows, map[string]any{
					"file_path": filePath,
					"error":     srcErr.Error(),
				})
				continue
			}
			sett := storage.StreamSettings{
				StreamID:        existing.ID,
				DeliveryMode:    "direct",
				OnDemand:        true,
				UseCache:        false,
				RestartOnFail:   true,
				ProbeTimeoutSec: 5,
				ReadTimeoutSec:  10,
			}
			_ = s.repo.UpsertStreamSettings(r.Context(), sett)
			if lbNodeID != nil && *lbNodeID > 0 {
				nodes, _ := normalizeStreamNodesPayload([]storage.StreamNode{
					{NodeID: *lbNodeID, Role: "primary", IsEnabled: true},
				})
				if len(nodes) > 0 {
					_ = s.repo.ReplaceStreamNodes(r.Context(), existing.ID, nodes)
				}
			}
			_, _ = s.reconcileStreamRuntime(r.Context(), existing.ID, false)
			updatedCount++
			continue
		}
		if exactErr != nil && exactErr != sql.ErrNoRows {
			errorRows = append(errorRows, map[string]any{
				"file_path": filePath,
				"error":     exactErr.Error(),
			})
			continue
		}

		item, payloadErr := normalizeStreamPayload(streamName, "direct_source", bouquetID, "active", logoURL, epgID, notes)
		if payloadErr != nil {
			errorRows = append(errorRows, map[string]any{
				"file_path": filePath,
				"error":     payloadErr.Error(),
			})
			continue
		}
		created, crtErr := s.repo.CreateStream(r.Context(), item)
		if crtErr != nil {
			errorRows = append(errorRows, map[string]any{
				"file_path": filePath,
				"error":     crtErr.Error(),
			})
			continue
		}
		streamID := created.ID
		if srcErr := s.repo.ReplaceStreamSources(r.Context(), streamID, []storage.StreamSource{
			{
				SourceURL:  filePath,
				Priority:   1,
				IsActive:   true,
				SourceType: inferSourceType(filePath),
			},
		}); srcErr != nil {
			errorRows = append(errorRows, map[string]any{
				"file_path": filePath,
				"error":     srcErr.Error(),
			})
			continue
		}
		sett := storage.StreamSettings{
			StreamID:        streamID,
			DeliveryMode:    "direct",
			OnDemand:        true,
			UseCache:        false,
			RestartOnFail:   true,
			ProbeTimeoutSec: 5,
			ReadTimeoutSec:  10,
		}
		_ = s.repo.UpsertStreamSettings(r.Context(), sett)
		if lbNodeID != nil && *lbNodeID > 0 {
			nodes, _ := normalizeStreamNodesPayload([]storage.StreamNode{
				{NodeID: *lbNodeID, Role: "primary", IsEnabled: true},
			})
			if len(nodes) > 0 {
				_ = s.repo.ReplaceStreamNodes(r.Context(), streamID, nodes)
			}
		}
		_, _ = s.reconcileStreamRuntime(r.Context(), streamID, false)
		createdCount++

	}

	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "VOD_IMPORT_MULTIPLE_APPLY", "stream", "", clientIP(r), r.UserAgent(), map[string]any{
		"scope":   strings.TrimSpace(req.Scope),
		"created": createdCount,
		"updated": updatedCount,
		"skipped": skippedCount,
		"errors":  len(errorRows),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"created": createdCount,
		"updated": updatedCount,
		"skipped": skippedCount,
		"errors":  errorRows,
	})
}

func normalizeAnyAbsolutePath(raw string) string {
	p := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if p == "" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		return ""
	}
	return filepath.Clean(p)
}

func isVideoPath(path string) bool {
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(path)))
	switch ext {
	case ".mp4", ".mkv", ".ts", ".m2ts", ".mov", ".avi", ".mpg", ".mpeg", ".wmv", ".flv", ".webm":
		return true
	default:
		return false
	}
}

func (s *Server) listVODVideoFilesRecursively(ctx context.Context, lbNodeID *int64, rootPath string, maxFiles int) ([]string, error) {
	out := make([]string, 0)
	if lbNodeID == nil {
		err := filepath.WalkDir(rootPath, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d == nil || d.IsDir() {
				return nil
			}
			if !isVideoPath(path) {
				return nil
			}
			out = append(out, normalizeAnyAbsolutePath(path))
			if len(out) >= maxFiles {
				return fmt.Errorf("__STOP__")
			}
			return nil
		})
		if err != nil && err.Error() != "__STOP__" {
			return nil, err
		}
	} else {
		pQuoted := shellSingleQuote(rootPath)
		maxQ := strconv.Itoa(maxFiles)
		inner := "set -e; p=" + pQuoted + "; [ -d \"$p\" ] || { echo __ERR__not_dir; exit 7; }; " +
			"find \"$p\" -type f \\( -iname '*.mp4' -o -iname '*.mkv' -o -iname '*.ts' -o -iname '*.m2ts' -o -iname '*.mov' -o -iname '*.avi' -o -iname '*.mpg' -o -iname '*.mpeg' -o -iname '*.wmv' -o -iname '*.flv' -o -iname '*.webm' \\) 2>/dev/null | head -n " + maxQ
		innerQuoted := shellSingleQuote(inner)
		remoteBody := "set -e; " +
			"if [ -f /root/kalyx/docker-compose.lb.yml ] && command -v docker >/dev/null 2>&1; then " +
			"cd /root/kalyx; " +
			"if docker compose -f docker-compose.lb.yml ps --services 2>/dev/null | while read -r s; do [ \"$s\" = \"kalyx-lb-agent\" ] && exit 0; done; then " +
			"docker compose -f docker-compose.lb.yml exec -T kalyx-lb-agent sh -lc " + innerQuoted + "; exit 0; fi; fi; " +
			"if command -v docker >/dev/null 2>&1; then docker exec kalyx-lb-agent sh -lc " + innerQuoted + "; exit 0; fi; " +
			"echo __ERR__lb_agent_container_unavailable; exit 8"
		raw, err := s.runLBSSH(ctx, *lbNodeID, "bash -lc "+shellSingleQuote(remoteBody), 90*time.Second)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(raw, "\n") {
			p := normalizeAnyAbsolutePath(line)
			if p == "" || strings.HasPrefix(strings.TrimSpace(line), "__ERR__") {
				continue
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out, nil
}

func inferMovieTitleYearFromPath(pathValue string) (string, int) {
	filename := filepath.Base(strings.TrimSpace(pathValue))
	year := 0
	if m := regexpMustYear().FindStringSubmatch(filename); len(m) >= 2 {
		y, _ := strconv.Atoi(strings.TrimSpace(m[1]))
		if y >= 1900 && y <= 2100 {
			year = y
		}
	}
	title := strings.TrimSpace(filename)
	title = strings.TrimSuffix(title, filepath.Ext(title))
	title = strings.NewReplacer(".", " ", "_", " ", "-", " ", "(", " ", ")", " ", "[", " ", "]", " ").Replace(title)
	title = regexpMustJunk().ReplaceAllString(title, " ")
	if year > 0 {
		title = strings.ReplaceAll(title, strconv.Itoa(year), " ")
	}
	title = strings.Join(strings.Fields(title), " ")
	return strings.TrimSpace(title), year
}

func regexpMustYear() *regexp.Regexp {
	return regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
}

func regexpMustJunk() *regexp.Regexp {
	return regexp.MustCompile(`(?i)\b(1080p|720p|2160p|4k|x264|x265|h264|h265|hevc|bluray|brrip|webrip|web-dl|hdrip|dvdrip|aac|dts|yify|rarbg)\b`)
}

func (s *Server) searchTMDBCandidatesForImport(ctx context.Context, apiKey string, query string, year int, language string, includeAdult bool) []vodImportTMDBCandidate {
	values := neturl.Values{}
	values.Set("query", strings.TrimSpace(query))
	values.Set("include_adult", strconv.FormatBool(includeAdult))
	if strings.TrimSpace(language) != "" {
		values.Set("language", strings.TrimSpace(language))
	}
	if year > 1900 {
		values.Set("year", strconv.Itoa(year))
	}
	body, status, err := callTMDB(ctx, apiKey, "/search/movie", values)
	if err != nil || status < 200 || status >= 300 {
		if year > 1900 {
			values.Del("year")
			body, status, err = callTMDB(ctx, apiKey, "/search/movie", values)
		}
	}
	if err != nil || status < 200 || status >= 300 {
		return []vodImportTMDBCandidate{}
	}
	var raw struct {
		Results []map[string]any `json:"results"`
	}
	if json.Unmarshal(body, &raw) != nil {
		return []vodImportTMDBCandidate{}
	}
	cands := make([]vodImportTMDBCandidate, 0, len(raw.Results))
	for _, row := range raw.Results {
		id := int64(toFloat64(row["id"]))
		if id <= 0 {
			continue
		}
		title := strings.TrimSpace(fmt.Sprint(row["title"]))
		release := strings.TrimSpace(fmt.Sprint(row["release_date"]))
		ry := 0
		if len(release) >= 4 {
			ry, _ = strconv.Atoi(release[:4])
		}
		score := scoreTMDBImportCandidate(strings.TrimSpace(query), year, title, ry)
		posterPath := strings.TrimSpace(fmt.Sprint(row["poster_path"]))
		posterURL := ""
		if posterPath != "" && posterPath != "<nil>" {
			posterURL = fmt.Sprintf("https://image.tmdb.org/t/p/w500%s", posterPath)
		}
		cands = append(cands, vodImportTMDBCandidate{
			TMDBID:      id,
			Title:       title,
			ReleaseDate: release,
			Year:        ry,
			Score:       score,
			PosterURL:   posterURL,
		})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Score == cands[j].Score {
			return cands[i].Title < cands[j].Title
		}
		return cands[i].Score > cands[j].Score
	})
	if len(cands) > 8 {
		cands = cands[:8]
	}
	return cands
}

func scoreTMDBImportCandidate(expectedTitle string, expectedYear int, title string, year int) int {
	q := normalizeMatchName(expectedTitle)
	t := normalizeMatchName(title)
	base := scoreMatch(q, t)
	if expectedYear > 1900 && year > 1900 {
		if expectedYear == year {
			base += 20
		} else if absInt(expectedYear-year) == 1 {
			base += 8
		}
	}
	if base > 100 {
		base = 100
	}
	if base < 0 {
		base = 0
	}
	return base
}

func toFloat64(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case json.Number:
		f, _ := t.Float64()
		return f
	default:
		return 0
	}
}

func (s *Server) fetchTMDBImportDetails(ctx context.Context, apiKey string, tmdbID int64, language string) map[string]any {
	if tmdbID <= 0 || strings.TrimSpace(apiKey) == "" {
		return nil
	}
	values := neturl.Values{}
	values.Set("append_to_response", "credits,videos")
	if strings.TrimSpace(language) != "" {
		values.Set("language", strings.TrimSpace(language))
	}
	body, status, err := callTMDB(ctx, apiKey, fmt.Sprintf("/movie/%d", tmdbID), values)
	if err != nil || status < 200 || status >= 300 {
		return nil
	}
	var raw map[string]any
	if json.Unmarshal(body, &raw) != nil {
		return nil
	}
	title := strings.TrimSpace(fmt.Sprint(raw["title"]))
	overview := strings.TrimSpace(fmt.Sprint(raw["overview"]))
	releaseDate := strings.TrimSpace(fmt.Sprint(raw["release_date"]))
	runtime := int64(toFloat64(raw["runtime"]))
	voteAverage := toFloat64(raw["vote_average"])
	posterPath := strings.TrimSpace(fmt.Sprint(raw["poster_path"]))
	backdropPath := strings.TrimSpace(fmt.Sprint(raw["backdrop_path"]))
	posterURL := ""
	backdropURL := ""
	if posterPath != "" && posterPath != "<nil>" {
		posterURL = fmt.Sprintf("https://image.tmdb.org/t/p/w500%s", posterPath)
	}
	if backdropPath != "" && backdropPath != "<nil>" {
		backdropURL = fmt.Sprintf("https://image.tmdb.org/t/p/w780%s", backdropPath)
	}
	genres := []string{}
	if arr, ok := raw["genres"].([]any); ok {
		for _, g := range arr {
			if m, mok := g.(map[string]any); mok {
				name := strings.TrimSpace(fmt.Sprint(m["name"]))
				if name != "" && name != "<nil>" {
					genres = append(genres, name)
				}
			}
		}
	}
	director := ""
	if credits, ok := raw["credits"].(map[string]any); ok {
		if crew, ok := credits["crew"].([]any); ok {
			for _, c := range crew {
				m, mok := c.(map[string]any)
				if !mok {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(fmt.Sprint(m["job"])), "director") {
					director = strings.TrimSpace(fmt.Sprint(m["name"]))
					break
				}
			}
		}
	}
	country := ""
	if countries, ok := raw["production_countries"].([]any); ok {
		names := make([]string, 0, len(countries))
		for _, c := range countries {
			m, mok := c.(map[string]any)
			if !mok {
				continue
			}
			name := strings.TrimSpace(fmt.Sprint(m["name"]))
			if name != "" && name != "<nil>" {
				names = append(names, name)
			}
		}
		country = strings.Join(names, ", ")
	}
	trailer := ""
	if videos, ok := raw["videos"].(map[string]any); ok {
		if results, ok := videos["results"].([]any); ok {
			for _, v := range results {
				m, mok := v.(map[string]any)
				if !mok {
					continue
				}
				if !strings.EqualFold(strings.TrimSpace(fmt.Sprint(m["site"])), "YouTube") {
					continue
				}
				if !strings.EqualFold(strings.TrimSpace(fmt.Sprint(m["type"])), "Trailer") {
					continue
				}
				key := strings.TrimSpace(fmt.Sprint(m["key"]))
				if key != "" && key != "<nil>" {
					trailer = "https://www.youtube.com/watch?v=" + key
					break
				}
			}
		}
	}
	return map[string]any{
		"title":           title,
		"overview":        overview,
		"release_date":    releaseDate,
		"runtime":         runtime,
		"vote_average":    voteAverage,
		"poster_url":      posterURL,
		"backdrop_url":    backdropURL,
		"genres":          strings.Join(genres, ", "),
		"director":        director,
		"country":         country,
		"youtube_trailer": trailer,
	}
}

func matchingBouquetID(bouquets []storage.Bouquet, name, urlName string) (int64, bool) {
	name = strings.TrimSpace(name)
	urlName = strings.TrimSpace(urlName)
	for _, bq := range bouquets {
		if name != "" && strings.EqualFold(strings.TrimSpace(bq.Name), name) {
			return bq.ID, true
		}
	}
	for _, bq := range bouquets {
		if urlName != "" && strings.EqualFold(strings.TrimSpace(bq.URLName), urlName) {
			return bq.ID, true
		}
	}
	return 0, false
}

func (s *Server) ensureVODBouquetByName(ctx context.Context, name string, cache map[string]int64) (int64, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return 0, fmt.Errorf("invalid bouquet name")
	}
	if id, ok := cache[key]; ok && id > 0 {
		return id, nil
	}
	item, err := normalizeBouquetPayload(name, "", "vod", "Imported from VOD Import Multiple", "active")
	if err != nil {
		return 0, err
	}
	bouquets, err := s.repo.ListBouquets(ctx, true, "vod")
	if err != nil {
		return 0, err
	}
	if id, ok := matchingBouquetID(bouquets, name, item.URLName); ok {
		cache[key] = id
		return id, nil
	}
	created, err := s.repo.CreateBouquet(ctx, item)
	if err != nil {
		if again, listErr := s.repo.ListBouquets(ctx, true, "vod"); listErr == nil {
			if id, ok := matchingBouquetID(again, name, item.URLName); ok {
				cache[key] = id
				return id, nil
			}
		}
		return 0, err
	}
	if err := s.propagateSuperBouquetToLines(ctx, created); err != nil {
		return 0, err
	}
	cache[key] = created.ID
	return created.ID, nil
}
