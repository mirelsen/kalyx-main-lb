package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	neturl "net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/storage"
)

type seriesImportTMDBCandidate struct {
	TMDBID      int64  `json:"tmdb_id"`
	Title       string `json:"title"`
	ReleaseDate string `json:"release_date"`
	Year        int    `json:"year"`
	Score       int    `json:"score"`
	PosterURL   string `json:"poster_url,omitempty"`
}

type seriesImportPreviewItem struct {
	ID              string                      `json:"id"`
	SeriesName      string                      `json:"series_name"`
	SeriesPath      string                      `json:"series_path"`
	SeasonCount     int                         `json:"season_count"`
	EpisodeCount    int                         `json:"episode_count"`
	NewEpisodeCount int                         `json:"new_episode_count"`
	Importable      bool                        `json:"importable"`
	ImportReason    string                      `json:"import_reason,omitempty"`
	Episodes        []seriesImportEpisodeItem   `json:"episodes,omitempty"`
	SeasonNumber    int                         `json:"season_number"`
	EpisodeNumber   int                         `json:"episode_number"`
	EpisodeTitle    string                      `json:"episode_title"`
	FileName        string                      `json:"file_name"`
	FilePath        string                      `json:"file_path"`
	InferredTitle   string                      `json:"inferred_title"`
	InferredYear    int                         `json:"inferred_year"`
	Selected        bool                        `json:"selected"`
	SelectedTMDBID  int64                       `json:"selected_tmdb_id"`
	Candidates      []seriesImportTMDBCandidate `json:"candidates"`
	BestTitle       string                      `json:"best_title,omitempty"`
	BestReleaseDate string                      `json:"best_release_date,omitempty"`
}

type seriesImportEpisodeItem struct {
	ID              string `json:"id"`
	FilePath        string `json:"file_path"`
	FileName        string `json:"file_name"`
	SeasonNumber    int    `json:"season_number"`
	EpisodeNumber   int    `json:"episode_number"`
	EpisodeTitle    string `json:"episode_title"`
	AlreadyImported bool   `json:"already_imported"`
}

type seriesFolderEpisodeItem struct {
	ID            string `json:"id"`
	FilePath      string `json:"file_path"`
	FileName      string `json:"file_name"`
	SeasonNumber  int    `json:"season_number"`
	EpisodeNumber int    `json:"episode_number"`
	EpisodeTitle  string `json:"episode_title"`
	Selected      bool   `json:"selected"`
}

func (s *Server) handleAdminSeriesImportMultipleScan(w http.ResponseWriter, r *http.Request) {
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
		maxFiles = 2500
	}
	if maxFiles > 20000 {
		maxFiles = 20000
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
			"items":     []seriesImportPreviewItem{},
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

	allStreams, _ := s.repo.ListStreams(r.Context(), true)
	existingEpisodePaths := collectExistingSeriesEpisodePaths(allStreams)

	type groupedSeries struct {
		SeriesName    string
		SeriesPath    string
		InferredTitle string
		InferredYear  int
		Episodes      []seriesImportEpisodeItem
	}
	grouped := map[string]*groupedSeries{}
	seenSeriesTMDB := map[string][]seriesImportTMDBCandidate{}

	for _, filePath := range videoFiles {
		seriesName, seriesPath, seasonNo, episodeNo, episodeTitle := inferSeriesEpisodeFromPath(rootPath, filePath)
		if seriesName == "" {
			seriesName = cleanSeriesNameToken(filepath.Base(filepath.Dir(filePath)))
		}
		if seriesPath == "" {
			seriesPath = normalizeAnyAbsolutePath(filepath.Dir(filePath))
		}
		inferredTitle, inferredYear := inferMovieTitleYearFromPath(seriesName)
		if strings.TrimSpace(inferredTitle) == "" {
			inferredTitle = strings.TrimSpace(seriesName)
		}
		if inferredTitle == strconv.Itoa(inferredYear) {
			// Titles like "1923"/"1883" are not release years.
			inferredYear = 0
		}
		key := strings.ToLower(strings.TrimSpace(seriesPath))
		g := grouped[key]
		if g == nil {
			g = &groupedSeries{
				SeriesName:    strings.TrimSpace(seriesName),
				SeriesPath:    strings.TrimSpace(seriesPath),
				InferredTitle: strings.TrimSpace(inferredTitle),
				InferredYear:  inferredYear,
				Episodes:      make([]seriesImportEpisodeItem, 0, 8),
			}
			grouped[key] = g
		}
		pathKey := strings.ToLower(normalizeAnyAbsolutePath(filePath))
		_, alreadyImported := existingEpisodePaths[pathKey]
		g.Episodes = append(g.Episodes, seriesImportEpisodeItem{
			ID:              strconv.Itoa(len(g.Episodes) + 1),
			FilePath:        filePath,
			FileName:        strings.TrimSpace(filepath.Base(filePath)),
			SeasonNumber:    seasonNo,
			EpisodeNumber:   episodeNo,
			EpisodeTitle:    episodeTitle,
			AlreadyImported: alreadyImported,
		})
	}

	items := make([]seriesImportPreviewItem, 0, len(grouped))
	for _, g := range grouped {
		sort.SliceStable(g.Episodes, func(i, j int) bool {
			a := g.Episodes[i]
			b := g.Episodes[j]
			if a.SeasonNumber != b.SeasonNumber {
				return a.SeasonNumber < b.SeasonNumber
			}
			if a.EpisodeNumber != b.EpisodeNumber {
				return a.EpisodeNumber < b.EpisodeNumber
			}
			return strings.ToLower(a.FilePath) < strings.ToLower(b.FilePath)
		})

		seasonSet := map[int]struct{}{}
		newCount := 0
		for _, ep := range g.Episodes {
			if ep.SeasonNumber > 0 {
				seasonSet[ep.SeasonNumber] = struct{}{}
			}
			if !ep.AlreadyImported {
				newCount++
			}
		}

		cands := seenSeriesTMDB[strings.ToLower(strings.TrimSpace(g.SeriesPath))]
		if cands == nil && tmdbKey != "" && strings.TrimSpace(g.InferredTitle) != "" {
			cands = s.searchTMDBSeriesCandidatesForImport(r.Context(), tmdbKey, g.InferredTitle, g.InferredYear, lang, req.IncludeAdult)
			seenSeriesTMDB[strings.ToLower(strings.TrimSpace(g.SeriesPath))] = cands
		}
		selectedTMDBID := int64(0)
		bestTitle := ""
		bestReleaseDate := ""
		if len(cands) > 0 {
			selectedTMDBID = cands[0].TMDBID
			bestTitle = cands[0].Title
			bestReleaseDate = cands[0].ReleaseDate
		}

		firstEpisode := seriesImportEpisodeItem{}
		if len(g.Episodes) > 0 {
			firstEpisode = g.Episodes[0]
		}
		importable := newCount > 0
		importReason := ""
		if !importable {
			importReason = "all_episodes_already_imported"
		}
		items = append(items, seriesImportPreviewItem{
			ID:              strconv.Itoa(len(items) + 1),
			SeriesName:      g.SeriesName,
			SeriesPath:      g.SeriesPath,
			SeasonCount:     len(seasonSet),
			EpisodeCount:    len(g.Episodes),
			NewEpisodeCount: newCount,
			Importable:      importable,
			ImportReason:    importReason,
			Episodes:        g.Episodes,
			SeasonNumber:    firstEpisode.SeasonNumber,
			EpisodeNumber:   firstEpisode.EpisodeNumber,
			EpisodeTitle:    firstEpisode.EpisodeTitle,
			FileName:        firstEpisode.FileName,
			FilePath:        firstEpisode.FilePath,
			InferredTitle:   g.InferredTitle,
			InferredYear:    g.InferredYear,
			Selected:        importable,
			SelectedTMDBID:  selectedTMDBID,
			Candidates:      cands,
			BestTitle:       bestTitle,
			BestReleaseDate: bestReleaseDate,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		return strings.ToLower(items[i].SeriesName) < strings.ToLower(items[j].SeriesName)
	})

	importableCount := 0
	for _, item := range items {
		if item.Importable {
			importableCount++
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"scope":            scope,
		"root_path":        rootPath,
		"items":            items,
		"total":            len(items),
		"importable_total": importableCount,
		"truncated":        len(videoFiles) >= maxFiles,
		"max_files":        maxFiles,
	})
}

func (s *Server) handleAdminSeriesEpisodesScanFolder(w http.ResponseWriter, r *http.Request) {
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
		Scope      string `json:"scope"`
		RootPath   string `json:"root_path"`
		MaxFiles   int    `json:"max_files"`
		SeriesName string `json:"series_name"`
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
		maxFiles = 4000
	}
	if maxFiles > 10000 {
		maxFiles = 10000
	}
	videoFiles, err := s.listVODVideoFilesRecursively(r.Context(), lbNodeID, rootPath, maxFiles)
	if err != nil {
		http.Error(w, "failed to scan folder: "+err.Error(), http.StatusBadGateway)
		return
	}
	seriesTitle := strings.TrimSpace(req.SeriesName)
	if seriesTitle == "" {
		seriesTitle = cleanSeriesNameToken(filepath.Base(rootPath))
	}
	items := make([]seriesFolderEpisodeItem, 0, len(videoFiles))
	for _, filePath := range videoFiles {
		fileName := strings.TrimSpace(filepath.Base(filePath))
		seasonNo, episodeNo, ok := parseSeasonEpisodeFromName(fileName)
		if !ok || seasonNo <= 0 || episodeNo <= 0 {
			continue
		}
		episodeTitle := buildEpisodeTitleFromSeries(seriesTitle, seasonNo, episodeNo)
		items = append(items, seriesFolderEpisodeItem{
			ID:            strconv.Itoa(len(items) + 1),
			FilePath:      filePath,
			FileName:      fileName,
			SeasonNumber:  seasonNo,
			EpisodeNumber: episodeNo,
			EpisodeTitle:  episodeTitle,
			Selected:      true,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].SeasonNumber != items[j].SeasonNumber {
			return items[i].SeasonNumber < items[j].SeasonNumber
		}
		if items[i].EpisodeNumber != items[j].EpisodeNumber {
			return items[i].EpisodeNumber < items[j].EpisodeNumber
		}
		return strings.ToLower(items[i].FilePath) < strings.ToLower(items[j].FilePath)
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"scope":     scope,
		"root_path": rootPath,
		"items":     items,
		"total":     len(items),
		"max_files": maxFiles,
	})
}

func (s *Server) handleAdminSeriesImportMultipleApply(w http.ResponseWriter, r *http.Request) {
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
		Scope    string                    `json:"scope"`
		Language string                    `json:"language"`
		Items    []seriesImportPreviewItem `json:"items"`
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

	allStreams, _ := s.repo.ListStreams(r.Context(), true)
	existingByKey := map[string]storage.Stream{}
	existingByTMDB := map[int64]storage.Stream{}
	existingBySeriesPath := map[string]storage.Stream{}
	for _, st := range allStreams {
		stream := st.Stream
		key := strings.ToLower(strings.TrimSpace(stream.Name)) + "|" + strconv.FormatInt(stream.BouquetID, 10)
		existingByKey[key] = stream
		var meta map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(stream.Notes)), &meta) == nil {
			if rawTMDB := strings.TrimSpace(fmt.Sprint(meta["tmdb_id"])); rawTMDB != "" {
				if parsedTMDB, err := strconv.ParseInt(rawTMDB, 10, 64); err == nil && parsedTMDB > 0 {
					existingByTMDB[parsedTMDB] = stream
				}
			}
			rawPathKey := strings.TrimSpace(fmt.Sprint(meta["series_path_key"]))
			if rawPathKey == "" {
				rawPathKey = strings.TrimSpace(fmt.Sprint(meta["series_path"]))
			}
			if rawPathKey != "" {
				existingBySeriesPath[strings.ToLower(rawPathKey)] = stream
			}
		}
	}

	type grouped struct {
		SeriesName     string
		SeriesPath     string
		SelectedTMDBID int64
		Episodes       []seriesImportEpisodeItem
	}
	groupedRows := map[string]*grouped{}
	for _, row := range req.Items {
		if !row.Selected {
			continue
		}
		if !row.Importable && len(row.Episodes) > 0 {
			skippedCount++
			continue
		}

		episodes := make([]seriesImportEpisodeItem, 0, len(row.Episodes))
		if len(row.Episodes) > 0 {
			for _, ep := range row.Episodes {
				if ep.AlreadyImported {
					continue
				}
				path := normalizeAnyAbsolutePath(ep.FilePath)
				if path == "" {
					continue
				}
				episodes = append(episodes, seriesImportEpisodeItem{
					ID:            ep.ID,
					FilePath:      path,
					FileName:      strings.TrimSpace(ep.FileName),
					SeasonNumber:  ep.SeasonNumber,
					EpisodeNumber: ep.EpisodeNumber,
					EpisodeTitle:  strings.TrimSpace(ep.EpisodeTitle),
				})
			}
		} else {
			filePath := normalizeAnyAbsolutePath(row.FilePath)
			if filePath != "" {
				episodes = append(episodes, seriesImportEpisodeItem{
					ID:            row.ID,
					FilePath:      filePath,
					FileName:      strings.TrimSpace(row.FileName),
					SeasonNumber:  row.SeasonNumber,
					EpisodeNumber: row.EpisodeNumber,
					EpisodeTitle:  strings.TrimSpace(row.EpisodeTitle),
				})
			}
		}
		if len(episodes) == 0 {
			skippedCount++
			continue
		}

		seriesPath := normalizeAnyAbsolutePath(row.SeriesPath)
		if seriesPath == "" {
			seriesPath = normalizeAnyAbsolutePath(filepath.Dir(episodes[0].FilePath))
		}
		seriesName := strings.TrimSpace(row.SeriesName)
		if seriesName == "" {
			seriesName = cleanSeriesNameToken(filepath.Base(seriesPath))
		}
		if seriesName == "" {
			seriesName = "Series Imported"
		}
		groupKey := strings.ToLower(seriesPath + "|" + seriesName)
		group := groupedRows[groupKey]
		if group == nil {
			group = &grouped{
				SeriesName:     seriesName,
				SeriesPath:     seriesPath,
				SelectedTMDBID: 0,
				Episodes:       make([]seriesImportEpisodeItem, 0, len(episodes)),
			}
			groupedRows[groupKey] = group
		}
		if group.SelectedTMDBID <= 0 && row.SelectedTMDBID > 0 {
			group.SelectedTMDBID = row.SelectedTMDBID
		}
		group.Episodes = append(group.Episodes, episodes...)
	}

	for _, g := range groupedRows {
		seriesName := strings.TrimSpace(g.SeriesName)
		seriesPath := normalizeAnyAbsolutePath(g.SeriesPath)
		seriesPathKey := strings.ToLower(seriesPath)
		tmdbID := g.SelectedTMDBID

		streamName := seriesName
		logoURL := ""
		epgID := ""
		meta := map[string]any{
			"schema":          "kalyx_series_v1",
			"source_scope":    strings.TrimSpace(req.Scope),
			"tmdb_language":   lang,
			"direct_source":   true,
			"series_path":     seriesPath,
			"series_path_key": seriesPathKey,
		}
		if tmdbID > 0 {
			epgID = strconv.FormatInt(tmdbID, 10)
			meta["tmdb_id"] = epgID
			if tmdbKey != "" {
				if details := s.fetchTMDBSeriesImportDetails(r.Context(), tmdbKey, tmdbID, lang); details != nil {
					if title := strings.TrimSpace(fmt.Sprint(details["title"])); title != "" {
						streamName = title
						meta["tmdb_results"] = title
					}
					if poster := strings.TrimSpace(fmt.Sprint(details["poster_url"])); poster != "" {
						logoURL = poster
					}
					for _, k := range []string{"backdrop_url", "overview", "release_date", "rating", "genres", "director", "country", "youtube_trailer"} {
						if v := strings.TrimSpace(fmt.Sprint(details[k])); v != "" {
							switch k {
							case "overview":
								meta["plot"] = v
							default:
								meta[k] = v
							}
						}
					}
				}
			}
		}
		bouquetName := strings.TrimSpace(streamName)
		if bouquetName == "" {
			bouquetName = seriesName
		}
		bouquetID, bqErr := s.ensureSeriesBouquetByName(r.Context(), bouquetName, bouquetCache)
		if bqErr != nil {
			errorRows = append(errorRows, map[string]any{
				"series_name": seriesName,
				"error":       bqErr.Error(),
			})
			continue
		}

		type epPayload struct {
			season int
			epNo   int
			title  string
			path   string
		}
		seasonsEpisodes := map[int][]epPayload{}
		seenEpisodePaths := map[string]struct{}{}
		firstPath := ""
		autoCounterBySeason := map[int]int{}

		sort.SliceStable(g.Episodes, func(i, j int) bool {
			if g.Episodes[i].SeasonNumber != g.Episodes[j].SeasonNumber {
				return g.Episodes[i].SeasonNumber < g.Episodes[j].SeasonNumber
			}
			if g.Episodes[i].EpisodeNumber != g.Episodes[j].EpisodeNumber {
				return g.Episodes[i].EpisodeNumber < g.Episodes[j].EpisodeNumber
			}
			return strings.ToLower(g.Episodes[i].FilePath) < strings.ToLower(g.Episodes[j].FilePath)
		})
		for _, ep := range g.Episodes {
			filePath := normalizeAnyAbsolutePath(ep.FilePath)
			if filePath == "" {
				continue
			}
			pathKey := strings.ToLower(filePath)
			if _, exists := seenEpisodePaths[pathKey]; exists {
				continue
			}
			seenEpisodePaths[pathKey] = struct{}{}
			if firstPath == "" {
				firstPath = filePath
			}
			seasonNo := ep.SeasonNumber
			if seasonNo <= 0 {
				seasonNo = 1
			}
			epNo := ep.EpisodeNumber
			if epNo <= 0 {
				autoCounterBySeason[seasonNo]++
				epNo = autoCounterBySeason[seasonNo]
			}
			title := strings.TrimSpace(ep.EpisodeTitle)
			if title == "" {
				title = fmt.Sprintf("Episode %d", epNo)
			}
			seasonsEpisodes[seasonNo] = append(seasonsEpisodes[seasonNo], epPayload{
				season: seasonNo,
				epNo:   epNo,
				title:  title,
				path:   filePath,
			})
		}
		if firstPath == "" {
			skippedCount++
			continue
		}

		existing := storage.Stream{}
		if tmdbID > 0 {
			existing = existingByTMDB[tmdbID]
		}
		if existing.ID == 0 && seriesPathKey != "" {
			existing = existingBySeriesPath[seriesPathKey]
		}
		if existing.ID == 0 {
			streamKey := strings.ToLower(strings.TrimSpace(streamName)) + "|" + strconv.FormatInt(bouquetID, 10)
			existing = existingByKey[streamKey]
		}

		if existing.ID > 0 {
			var oldMeta map[string]any
			if json.Unmarshal([]byte(strings.TrimSpace(existing.Notes)), &oldMeta) == nil {
				if rawSeasons, ok := oldMeta["seasons"].([]any); ok {
					toInt := func(v any) int {
						switch n := v.(type) {
						case float64:
							return int(n)
						case int:
							return n
						case int64:
							return int(n)
						case json.Number:
							parsed, _ := n.Int64()
							return int(parsed)
						case string:
							parsed, _ := strconv.Atoi(strings.TrimSpace(n))
							return parsed
						default:
							return 0
						}
					}
					for _, seasonAny := range rawSeasons {
						seasonMap, ok := seasonAny.(map[string]any)
						if !ok {
							continue
						}
						seasonNo := toInt(seasonMap["season_number"])
						if seasonNo <= 0 {
							continue
						}
						rawEpisodes, _ := seasonMap["episodes"].([]any)
						for _, epAny := range rawEpisodes {
							epMap, ok := epAny.(map[string]any)
							if !ok {
								continue
							}
							path := normalizeAnyAbsolutePath(strings.TrimSpace(fmt.Sprint(epMap["source_url"])))
							if path == "" {
								continue
							}
							pathKey := strings.ToLower(path)
							if _, exists := seenEpisodePaths[pathKey]; exists {
								continue
							}
							seenEpisodePaths[pathKey] = struct{}{}
							epNo := toInt(epMap["episode_number"])
							if epNo <= 0 {
								epNo = len(seasonsEpisodes[seasonNo]) + 1
							}
							title := strings.TrimSpace(fmt.Sprint(epMap["title"]))
							if title == "" {
								title = fmt.Sprintf("Episode %d", epNo)
							}
							seasonsEpisodes[seasonNo] = append(seasonsEpisodes[seasonNo], epPayload{
								season: seasonNo,
								epNo:   epNo,
								title:  title,
								path:   path,
							})
						}
					}
				}
			}
		}

		seasonKeys := make([]int, 0, len(seasonsEpisodes))
		for seasonNo := range seasonsEpisodes {
			seasonKeys = append(seasonKeys, seasonNo)
		}
		sort.Ints(seasonKeys)
		seasonsOut := make([]map[string]any, 0, len(seasonKeys))
		for _, seasonNo := range seasonKeys {
			eps := seasonsEpisodes[seasonNo]
			sort.SliceStable(eps, func(i, j int) bool {
				if eps[i].epNo != eps[j].epNo {
					return eps[i].epNo < eps[j].epNo
				}
				return strings.ToLower(eps[i].path) < strings.ToLower(eps[j].path)
			})
			episodesOut := make([]map[string]any, 0, len(eps))
			for _, ep := range eps {
				episodesOut = append(episodesOut, map[string]any{
					"id":             fmt.Sprintf("ep-s%02d-e%03d", seasonNo, ep.epNo),
					"episode_number": ep.epNo,
					"title":          ep.title,
					"source_url":     ep.path,
					"runtime":        "",
					"release_date":   "",
					"plot":           "",
					"tmdb_id":        "",
					"poster_url":     "",
				})
			}
			seasonsOut = append(seasonsOut, map[string]any{
				"id":            fmt.Sprintf("season-%02d", seasonNo),
				"season_number": seasonNo,
				"name":          fmt.Sprintf("Season %d", seasonNo),
				"release_date":  "",
				"plot":          "",
				"episodes":      episodesOut,
			})
		}
		meta["seasons"] = seasonsOut
		rawNotes, _ := json.Marshal(meta)
		oldNotes := ""
		if existing.ID > 0 {
			oldNotes = existing.Notes
		}
		notes := stampNewSeriesEpisodes(oldNotes, string(rawNotes), time.Now().UTC())
		if existing.ID > 0 {
			existing.Name = streamName
			existing.BouquetID = bouquetID
			existing.StreamType = "direct_source"
			existing.Status = "active"
			existing.LogoURL = logoURL
			existing.EPGID = epgID
			existing.Notes = notes
			if updErr := s.repo.UpdateStream(r.Context(), existing); updErr != nil {
				errorRows = append(errorRows, map[string]any{
					"series_name": seriesName,
					"error":       updErr.Error(),
				})
				continue
			}
			if srcErr := s.repo.ReplaceStreamSources(r.Context(), existing.ID, []storage.StreamSource{
				{
					SourceURL:  firstPath,
					Priority:   1,
					IsActive:   true,
					SourceType: inferSourceType(firstPath),
				},
			}); srcErr != nil {
				errorRows = append(errorRows, map[string]any{
					"series_name": seriesName,
					"error":       srcErr.Error(),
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
			existingByKey[strings.ToLower(strings.TrimSpace(streamName))+"|"+strconv.FormatInt(bouquetID, 10)] = existing
			if tmdbID > 0 {
				existingByTMDB[tmdbID] = existing
			}
			if seriesPathKey != "" {
				existingBySeriesPath[seriesPathKey] = existing
			}
			continue
		}

		item, payloadErr := normalizeStreamPayload(streamName, "direct_source", bouquetID, "active", logoURL, epgID, notes)
		if payloadErr != nil {
			errorRows = append(errorRows, map[string]any{
				"series_name": seriesName,
				"error":       payloadErr.Error(),
			})
			continue
		}
		created, crtErr := s.repo.CreateStream(r.Context(), item)
		if crtErr != nil {
			errorRows = append(errorRows, map[string]any{
				"series_name": seriesName,
				"error":       crtErr.Error(),
			})
			continue
		}
		if srcErr := s.repo.ReplaceStreamSources(r.Context(), created.ID, []storage.StreamSource{
			{
				SourceURL:  firstPath,
				Priority:   1,
				IsActive:   true,
				SourceType: inferSourceType(firstPath),
			},
		}); srcErr != nil {
			errorRows = append(errorRows, map[string]any{
				"series_name": seriesName,
				"error":       srcErr.Error(),
			})
			continue
		}
		sett := storage.StreamSettings{
			StreamID:        created.ID,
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
				_ = s.repo.ReplaceStreamNodes(r.Context(), created.ID, nodes)
			}
		}
		_, _ = s.reconcileStreamRuntime(r.Context(), created.ID, false)
		createdCount++
		existingByKey[strings.ToLower(strings.TrimSpace(streamName))+"|"+strconv.FormatInt(bouquetID, 10)] = created
		if tmdbID > 0 {
			existingByTMDB[tmdbID] = created
		}
		if seriesPathKey != "" {
			existingBySeriesPath[seriesPathKey] = created
		}
	}

	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "SERIES_IMPORT_MULTIPLE_APPLY", "stream", "", clientIP(r), r.UserAgent(), map[string]any{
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

func inferSeriesEpisodeFromPath(rootPath, filePath string) (seriesName, seriesPath string, seasonNo, episodeNo int, episodeTitle string) {
	root := normalizeAnyAbsolutePath(rootPath)
	file := normalizeAnyAbsolutePath(filePath)
	rel := strings.TrimPrefix(file, root)
	rel = strings.TrimPrefix(rel, "/")
	parts := strings.Split(strings.TrimSpace(rel), "/")
	if len(parts) == 0 {
		parts = []string{filepath.Base(file)}
	}
	fileName := strings.TrimSpace(parts[len(parts)-1])
	dirs := []string{}
	if len(parts) > 1 {
		dirs = parts[:len(parts)-1]
	}
	rootBase := cleanSeriesNameToken(filepath.Base(root))
	rootBaseLooksSeries := rootBase != "" && !looksLikeSeasonFolder(rootBase)
	if len(dirs) > 0 {
		firstDir := cleanSeriesNameToken(dirs[0])
		firstDirLooksSeason := looksLikeSeasonFolder(firstDir)
		if rootBaseLooksSeries && firstDirLooksSeason {
			// When selected root is already the show folder (e.g. /home2/1923),
			// keep series name from root instead of season subfolder.
			seriesName = rootBase
			seriesPath = root
		} else {
			seriesName = firstDir
			seriesPath = normalizeAnyAbsolutePath(root + "/" + dirs[0])
		}
	}
	if seriesName == "" {
		if rootBaseLooksSeries {
			seriesName = rootBase
		}
	}
	if seriesName == "" {
		seriesName = cleanSeriesNameToken(strings.TrimSuffix(fileName, filepath.Ext(fileName)))
	}
	if seriesPath == "" {
		if rootBaseLooksSeries {
			seriesPath = root
		} else {
			seriesPath = normalizeAnyAbsolutePath(filepath.Dir(file))
		}
	}
	seasonNo = 0
	if m := regexp.MustCompile(`(?i)\bs([0-9]{1,2})\s*e([0-9]{1,3})\b`).FindStringSubmatch(fileName); len(m) >= 3 {
		if parsedSeason, convErr := strconv.Atoi(m[1]); convErr == nil && parsedSeason > 0 {
			seasonNo = parsedSeason
		}
	} else if m := regexp.MustCompile(`(?i)\b([0-9]{1,2})x([0-9]{1,3})\b`).FindStringSubmatch(fileName); len(m) >= 3 {
		if parsedSeason, convErr := strconv.Atoi(m[1]); convErr == nil && parsedSeason > 0 {
			seasonNo = parsedSeason
		}
	}
	if seasonNo <= 0 {
		for _, d := range dirs {
			if n := extractSeasonNumber(d); n > 0 {
				seasonNo = n
				break
			}
		}
	}
	if seasonNo <= 0 {
		seasonNo = 1
	}
	episodeNo = extractEpisodeNumber(fileName)
	if seasonNo > 0 && episodeNo > 0 {
		baseTitle := strings.TrimSpace(seriesName)
		if baseTitle == "" {
			baseTitle = "Episode"
		}
		episodeTitle = fmt.Sprintf("%s S%02d E%02d", baseTitle, seasonNo, episodeNo)
	} else {
		episodeTitle, _ = inferMovieTitleYearFromPath(fileName)
		episodeTitle = regexp.MustCompile(`(?i)\bs\d{1,2}\s*e\d{1,3}\b`).ReplaceAllString(episodeTitle, " ")
		episodeTitle = regexp.MustCompile(`(?i)\b(episode|ep|e)\s*\d{1,3}\b`).ReplaceAllString(episodeTitle, " ")
		episodeTitle = strings.Join(strings.Fields(episodeTitle), " ")
		if episodeTitle == "" && episodeNo > 0 {
			episodeTitle = fmt.Sprintf("Episode %d", episodeNo)
		}
		if episodeTitle == "" {
			episodeTitle = strings.TrimSpace(strings.TrimSuffix(fileName, filepath.Ext(fileName)))
		}
	}
	return strings.TrimSpace(seriesName), strings.TrimSpace(seriesPath), seasonNo, episodeNo, strings.TrimSpace(episodeTitle)
}

func looksLikeSeasonFolder(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" {
		return false
	}
	if extractSeasonNumber(s) > 0 {
		return true
	}
	return regexp.MustCompile(`(?i)^season[\s._-]*[0-9]{1,2}$`).MatchString(s) ||
		regexp.MustCompile(`(?i)^sezon[\s._-]*[0-9]{1,2}$`).MatchString(s) ||
		regexp.MustCompile(`(?i)^s[\s._-]*[0-9]{1,2}$`).MatchString(s)
}

func cleanSeriesNameToken(v string) string {
	title, _ := inferMovieTitleYearFromPath(v)
	title = strings.TrimSpace(title)
	if title == "" {
		return strings.TrimSpace(v)
	}
	return title
}

func extractSeasonNumber(v string) int {
	s := strings.TrimSpace(v)
	if s == "" {
		return 0
	}
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`(?i)\bseason[\s._-]*([0-9]{1,2})\b`),
		regexp.MustCompile(`(?i)\bsezon[\s._-]*([0-9]{1,2})\b`),
		regexp.MustCompile(`(?i)\bsez[\s._-]*([0-9]{1,2})\b`),
		regexp.MustCompile(`(?i)\bs[\s._-]*([0-9]{1,2})\b`),
	} {
		if m := re.FindStringSubmatch(s); len(m) >= 2 {
			n, _ := strconv.Atoi(m[1])
			if n > 0 && n < 100 {
				return n
			}
		}
	}
	return 0
}

func extractEpisodeNumber(v string) int {
	s := strings.TrimSpace(v)
	if s == "" {
		return 0
	}
	if m := regexp.MustCompile(`(?i)\bs([0-9]{1,2})\s*e([0-9]{1,3})\b`).FindStringSubmatch(s); len(m) >= 3 {
		n, _ := strconv.Atoi(m[2])
		if n > 0 {
			return n
		}
	}
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`(?i)\bepisode[\s._-]*([0-9]{1,3})\b`),
		regexp.MustCompile(`(?i)\bep[\s._-]*([0-9]{1,3})\b`),
		regexp.MustCompile(`(?i)\be[\s._-]*([0-9]{1,3})\b`),
	} {
		if m := re.FindStringSubmatch(s); len(m) >= 2 {
			n, _ := strconv.Atoi(m[1])
			if n > 0 {
				return n
			}
		}
	}
	return 0
}

func collectExistingSeriesEpisodePaths(streams []storage.StreamListItem) map[string]struct{} {
	out := map[string]struct{}{}
	for _, row := range streams {
		notes := strings.TrimSpace(row.Notes)
		if notes == "" {
			continue
		}
		var meta map[string]any
		if json.Unmarshal([]byte(notes), &meta) != nil {
			continue
		}
		rawSeasons, ok := meta["seasons"].([]any)
		if !ok {
			continue
		}
		for _, seasonAny := range rawSeasons {
			seasonMap, ok := seasonAny.(map[string]any)
			if !ok {
				continue
			}
			rawEpisodes, _ := seasonMap["episodes"].([]any)
			for _, epAny := range rawEpisodes {
				epMap, ok := epAny.(map[string]any)
				if !ok {
					continue
				}
				path := normalizeAnyAbsolutePath(strings.TrimSpace(fmt.Sprint(epMap["source_url"])))
				if path == "" {
					continue
				}
				out[strings.ToLower(path)] = struct{}{}
			}
		}
	}
	return out
}

func parseTMDBTVID(raw string) int64 {
	v := strings.TrimSpace(raw)
	if v == "" {
		return 0
	}
	if regexp.MustCompile(`^[0-9]{2,12}$`).MatchString(v) {
		id, _ := strconv.ParseInt(v, 10, 64)
		if id > 0 {
			return id
		}
	}
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`(?i)themoviedb\.org/tv/([0-9]+)`),
		regexp.MustCompile(`(?i)\btv/([0-9]+)\b`),
	} {
		if m := re.FindStringSubmatch(v); len(m) >= 2 {
			id, _ := strconv.ParseInt(strings.TrimSpace(m[1]), 10, 64)
			if id > 0 {
				return id
			}
		}
	}
	return 0
}

func (s *Server) searchTMDBSeriesCandidatesForImport(ctx context.Context, apiKey string, query string, year int, language string, includeAdult bool) []seriesImportTMDBCandidate {
	baseQuery := strings.TrimSpace(query)
	if baseQuery == "" {
		return []seriesImportTMDBCandidate{}
	}

	if explicitID := parseTMDBTVID(baseQuery); explicitID > 0 {
		if details := s.fetchTMDBSeriesImportDetails(ctx, apiKey, explicitID, language); details != nil {
			title := strings.TrimSpace(fmt.Sprint(details["title"]))
			release := strings.TrimSpace(fmt.Sprint(details["release_date"]))
			ry := 0
			if len(release) >= 4 {
				ry, _ = strconv.Atoi(release[:4])
			}
			return []seriesImportTMDBCandidate{
				{
					TMDBID:      explicitID,
					Title:       title,
					ReleaseDate: release,
					Year:        ry,
					Score:       100,
					PosterURL:   strings.TrimSpace(fmt.Sprint(details["poster_url"])),
				},
			}
		}
	}

	queries := []string{baseQuery}
	cleaned := cleanSeriesNameToken(baseQuery)
	if cleaned != "" && !strings.EqualFold(cleaned, baseQuery) {
		queries = append(queries, cleaned)
	}
	seenQueries := map[string]struct{}{}
	merged := map[int64]seriesImportTMDBCandidate{}
	for _, q := range queries {
		queryText := strings.TrimSpace(q)
		if queryText == "" {
			continue
		}
		queryKey := strings.ToLower(queryText)
		if _, exists := seenQueries[queryKey]; exists {
			continue
		}
		seenQueries[queryKey] = struct{}{}

		effectiveYear := year
		if queryText == strconv.Itoa(year) {
			effectiveYear = 0
		}
		values := neturl.Values{}
		values.Set("query", queryText)
		values.Set("include_adult", strconv.FormatBool(includeAdult))
		if strings.TrimSpace(language) != "" {
			values.Set("language", strings.TrimSpace(language))
		}
		if effectiveYear > 1900 {
			values.Set("first_air_date_year", strconv.Itoa(effectiveYear))
		}
		body, status, err := callTMDB(ctx, apiKey, "/search/tv", values)
		if err != nil || status < 200 || status >= 300 {
			if effectiveYear > 1900 {
				values.Del("first_air_date_year")
				body, status, err = callTMDB(ctx, apiKey, "/search/tv", values)
			}
		}
		if err != nil || status < 200 || status >= 300 {
			continue
		}
		var raw struct {
			Results []map[string]any `json:"results"`
		}
		if json.Unmarshal(body, &raw) != nil {
			continue
		}
		for _, row := range raw.Results {
			id := int64(toFloat64(row["id"]))
			if id <= 0 {
				continue
			}
			title := strings.TrimSpace(fmt.Sprint(row["name"]))
			release := strings.TrimSpace(fmt.Sprint(row["first_air_date"]))
			ry := 0
			if len(release) >= 4 {
				ry, _ = strconv.Atoi(release[:4])
			}
			score := scoreTMDBImportCandidate(baseQuery, effectiveYear, title, ry)
			posterPath := strings.TrimSpace(fmt.Sprint(row["poster_path"]))
			posterURL := ""
			if posterPath != "" && posterPath != "<nil>" {
				posterURL = fmt.Sprintf("https://image.tmdb.org/t/p/w500%s", posterPath)
			}
			current := merged[id]
			if current.TMDBID > 0 && current.Score >= score {
				continue
			}
			merged[id] = seriesImportTMDBCandidate{
				TMDBID:      id,
				Title:       title,
				ReleaseDate: release,
				Year:        ry,
				Score:       score,
				PosterURL:   posterURL,
			}
		}
	}

	out := make([]seriesImportTMDBCandidate, 0, len(merged))
	for _, item := range merged {
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score == out[j].Score {
			return out[i].Title < out[j].Title
		}
		return out[i].Score > out[j].Score
	})
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

func (s *Server) fetchTMDBSeriesImportDetails(ctx context.Context, apiKey string, tmdbID int64, language string) map[string]any {
	if tmdbID <= 0 || strings.TrimSpace(apiKey) == "" {
		return nil
	}
	values := neturl.Values{}
	values.Set("append_to_response", "aggregate_credits,videos")
	if strings.TrimSpace(language) != "" {
		values.Set("language", strings.TrimSpace(language))
	}
	body, status, err := callTMDB(ctx, apiKey, fmt.Sprintf("/tv/%d", tmdbID), values)
	if err != nil || status < 200 || status >= 300 {
		return nil
	}
	var raw map[string]any
	if json.Unmarshal(body, &raw) != nil {
		return nil
	}
	title := strings.TrimSpace(fmt.Sprint(raw["name"]))
	overview := strings.TrimSpace(fmt.Sprint(raw["overview"]))
	releaseDate := strings.TrimSpace(fmt.Sprint(raw["first_air_date"]))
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
	if creators, ok := raw["created_by"].([]any); ok && len(creators) > 0 {
		names := make([]string, 0, len(creators))
		for _, c := range creators {
			if m, mok := c.(map[string]any); mok {
				name := strings.TrimSpace(fmt.Sprint(m["name"]))
				if name != "" && name != "<nil>" {
					names = append(names, name)
				}
			}
		}
		director = strings.Join(names, ", ")
	}
	country := ""
	if arr, ok := raw["origin_country"].([]any); ok {
		names := make([]string, 0, len(arr))
		for _, c := range arr {
			n := strings.TrimSpace(fmt.Sprint(c))
			if n != "" && n != "<nil>" {
				names = append(names, n)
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
		"rating":          fmt.Sprintf("%.1f", voteAverage),
		"poster_url":      posterURL,
		"backdrop_url":    backdropURL,
		"genres":          strings.Join(genres, ", "),
		"director":        director,
		"country":         country,
		"youtube_trailer": trailer,
	}
}

func (s *Server) ensureSeriesBouquetByName(ctx context.Context, name string, cache map[string]int64) (int64, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return 0, fmt.Errorf("invalid bouquet name")
	}
	if id, ok := cache[key]; ok && id > 0 {
		return id, nil
	}
	item, err := normalizeBouquetPayload(name, "", "series", "Imported from Series Import Multiple", "active")
	if err != nil {
		return 0, err
	}
	bouquets, err := s.repo.ListBouquets(ctx, true, "series")
	if err != nil {
		return 0, err
	}
	if id, ok := matchingBouquetID(bouquets, name, item.URLName); ok {
		cache[key] = id
		return id, nil
	}
	created, err := s.repo.CreateBouquet(ctx, item)
	if err != nil {
		if again, listErr := s.repo.ListBouquets(ctx, true, "series"); listErr == nil {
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

func parseSeasonEpisodeFromName(name string) (int, int, bool) {
	base := strings.TrimSpace(strings.TrimSuffix(name, filepath.Ext(name)))
	if base == "" {
		return 0, 0, false
	}
	if m := regexp.MustCompile(`(?i)s([0-9]{1,2})[\s._-]*e([0-9]{1,3})`).FindStringSubmatch(base); len(m) >= 3 {
		seasonNo, _ := strconv.Atoi(m[1])
		episodeNo, _ := strconv.Atoi(m[2])
		if seasonNo > 0 && episodeNo > 0 {
			return seasonNo, episodeNo, true
		}
	}
	if m := regexp.MustCompile(`(?i)\b([0-9]{1,2})x([0-9]{1,3})\b`).FindStringSubmatch(base); len(m) >= 3 {
		seasonNo, _ := strconv.Atoi(m[1])
		episodeNo, _ := strconv.Atoi(m[2])
		if seasonNo > 0 && episodeNo > 0 {
			return seasonNo, episodeNo, true
		}
	}
	return 0, 0, false
}

func buildEpisodeTitleFromName(name string, seasonNo int, episodeNo int) string {
	base := strings.TrimSpace(strings.TrimSuffix(name, filepath.Ext(name)))
	base = regexp.MustCompile(`(?i)s[0-9]{1,2}[\s._-]*e[0-9]{1,3}`).ReplaceAllString(base, " ")
	base = regexp.MustCompile(`(?i)\b[0-9]{1,2}x[0-9]{1,3}\b`).ReplaceAllString(base, " ")
	base = regexp.MustCompile(`(?i)\b(1080p|720p|2160p|4k|x264|x265|h264|h265|hevc|bluray|brrip|webrip|web-dl|hdrip|dvdrip|aac|dts)\b`).ReplaceAllString(base, " ")
	base = strings.ReplaceAll(base, ".", " ")
	base = strings.ReplaceAll(base, "_", " ")
	base = strings.ReplaceAll(base, "-", " ")
	base = strings.Join(strings.Fields(base), " ")
	if base == "" {
		return fmt.Sprintf("Episode %d", episodeNo)
	}
	return fmt.Sprintf("%s S%02dE%02d", base, seasonNo, episodeNo)
}

func buildEpisodeTitleFromSeries(seriesName string, seasonNo int, episodeNo int) string {
	base := strings.TrimSpace(seriesName)
	if base == "" {
		base = "Series"
	}
	return fmt.Sprintf("%s S%02dE%02d", base, seasonNo, episodeNo)
}
