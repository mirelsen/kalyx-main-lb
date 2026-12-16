package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/storage"
)

const (
	smartPreviewMatchMinScore = 86
	smartLBMatchMinScore      = 92
)

type streamToolsPreviewItem struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	SourceURL         string `json:"source_url"`
	LogoURL           string `json:"logo_url,omitempty"`
	EPGID             string `json:"epg_id,omitempty"`
	GroupTitle        string `json:"group_title,omitempty"`
	MatchedStreamID   int64  `json:"matched_stream_id,omitempty"`
	MatchedStreamName string `json:"matched_stream_name,omitempty"`
	MatchScore        int    `json:"match_score,omitempty"`
	ImportMode        string `json:"import_mode,omitempty"` // matched | new
	TargetStreamID    int64  `json:"target_stream_id,omitempty"`
}

func (s *Server) handleAdminToolsStreamToolsBootstrap(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	bouquets, err := s.repo.ListBouquets(r.Context(), true, "")
	if err != nil {
		http.Error(w, "failed to list bouquets", http.StatusInternalServerError)
		return
	}
	ffmpegState, err := s.loadFFmpegProfilesState(r.Context())
	if err != nil {
		http.Error(w, "failed to load ffmpeg profiles", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bouquets":       bouquets,
		"ffmpeg_state":   ffmpegState,
		"default_status": "active",
		"default_mode":   "on_demand",
	})
}

func (s *Server) handleAdminToolsStreamToolsM3UPreview(w http.ResponseWriter, r *http.Request) {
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
		M3UText   string `json:"m3u_text"`
		M3UURL    string `json:"m3u_url"`
		BouquetID int64  `json:"bouquet_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	raw := strings.TrimSpace(req.M3UText)
	if raw == "" {
		if strings.TrimSpace(req.M3UURL) == "" {
			http.Error(w, "m3u_text or m3u_url is required", http.StatusBadRequest)
			return
		}
		content, err := fetchRemoteM3U(r.Context(), strings.TrimSpace(req.M3UURL))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		raw = content
	}
	items := parseM3UItems(raw)
	streams, listErr := s.repo.ListStreams(r.Context(), true)
	if listErr == nil {
		items = applySmartStreamMatches(items, streams, req.BouquetID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}

func (s *Server) handleAdminToolsStreamToolsM3UImport(w http.ResponseWriter, r *http.Request) {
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
		Items []struct {
			ID              string `json:"id"`
			Name            string `json:"name"`
			SourceURL       string `json:"source_url"`
			LogoURL         string `json:"logo_url"`
			EPGID           string `json:"epg_id"`
			GroupTitle      string `json:"group_title"`
			Selected        bool   `json:"selected"`
			MatchedStreamID int64  `json:"matched_stream_id"`
			ImportMode      string `json:"import_mode"`
			TargetStreamID  int64  `json:"target_stream_id"`
		} `json:"items"`
		BouquetID             int64  `json:"bouquet_id"`
		CreateBouquetName     string `json:"create_bouquet_name"`
		Status                string `json:"status"`
		StreamType            string `json:"stream_type"`
		Mode                  string `json:"mode"`                // online | on_demand | direct_source
		FFmpegProfileMode     string `json:"ffmpeg_profile_mode"` // nochange | global | specific
		FFmpegProfileID       string `json:"ffmpeg_profile_id"`
		ActivateProfileGlobal bool   `json:"activate_profile_globally"`
		DeliveryMode          string `json:"delivery_mode"`        // nochange | direct | hls | pts | ts
		OnDemandMode          string `json:"on_demand_mode"`       // nochange | enable | disable
		UseCacheMode          string `json:"use_cache_mode"`       // nochange | enable | disable
		RestartOnFailMode     string `json:"restart_on_fail_mode"` // nochange | enable | disable
		TargetLBID            int64  `json:"target_lb_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if len(req.Items) == 0 {
		http.Error(w, "items are required", http.StatusBadRequest)
		return
	}
	streamType := normalizeStreamType(req.StreamType)
	if streamType == "" {
		streamType = "live"
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != "online" && mode != "on_demand" && mode != "direct_source" {
		mode = "on_demand"
	}
	targetLBID := req.TargetLBID
	status := normalizeEntityStatus(req.Status)
	if status == "" {
		status = "active"
	}
	bouquetID := req.BouquetID
	createBouquetName := strings.TrimSpace(req.CreateBouquetName)
	if createBouquetName != "" {
		contentType := "live"
		if streamType == "radio" {
			contentType = "radio"
		}
		reusedExisting := false
		if existing, listErr := s.repo.ListBouquets(r.Context(), true, contentType); listErr == nil {
			for _, item := range existing {
				if strings.EqualFold(strings.TrimSpace(item.Name), createBouquetName) {
					bouquetID = item.ID
					reusedExisting = true
					break
				}
			}
		}
		if !reusedExisting {
			bq, err := normalizeBouquetPayload(createBouquetName, "", contentType, "Imported from Stream Tools", "active")
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			created, err := s.repo.CreateBouquet(r.Context(), bq)
			if err != nil {
				http.Error(w, "failed to create bouquet", http.StatusInternalServerError)
				return
			}
			if err := s.propagateSuperBouquetToLines(r.Context(), created); err != nil {
				http.Error(w, "failed to auto-assign bouquet to super clients", http.StatusInternalServerError)
				return
			}
			bouquetID = created.ID
		}
	}
	if bouquetID <= 0 {
		http.Error(w, "bouquet_id is required", http.StatusBadRequest)
		return
	}
	if _, err := s.repo.GetBouquetByID(r.Context(), bouquetID); err != nil {
		http.Error(w, "invalid bouquet_id", http.StatusBadRequest)
		return
	}
	if mode != "direct_source" {
		if targetLBID <= 0 {
			http.Error(w, "target_lb_id is required when mode is not direct_source", http.StatusBadRequest)
			return
		}
		if _, err := s.repo.GetLBNodeByID(r.Context(), targetLBID); err != nil {
			http.Error(w, "invalid target_lb_id", http.StatusBadRequest)
			return
		}
	}

	createdCount := 0
	updatedCount := 0
	skippedCount := 0
	errorRows := make([]map[string]any, 0)

	ffmpegProfileID := strings.TrimSpace(req.FFmpegProfileID)
	ffmpegProfileMode := strings.ToLower(strings.TrimSpace(req.FFmpegProfileMode))
	if ffmpegProfileMode == "" {
		if ffmpegProfileID != "" {
			// Backward compatibility: old payload sent only ffmpeg_profile_id.
			ffmpegProfileMode = "specific"
		} else {
			ffmpegProfileMode = "nochange"
		}
	}
	if ffmpegProfileMode != "nochange" && ffmpegProfileMode != "global" && ffmpegProfileMode != "specific" {
		http.Error(w, "invalid ffmpeg_profile_mode", http.StatusBadRequest)
		return
	}
	if ffmpegProfileMode == "specific" && ffmpegProfileID == "" {
		http.Error(w, "ffmpeg_profile_id is required when ffmpeg_profile_mode is specific", http.StatusBadRequest)
		return
	}
	deliveryModeRaw := strings.ToLower(strings.TrimSpace(req.DeliveryMode))
	if deliveryModeRaw == "" {
		deliveryModeRaw = "nochange"
	}
	if deliveryModeRaw != "nochange" && normalizeDeliveryMode(deliveryModeRaw) == "" {
		http.Error(w, "invalid delivery_mode", http.StatusBadRequest)
		return
	}
	onDemandMode := strings.ToLower(strings.TrimSpace(req.OnDemandMode))
	if onDemandMode == "" {
		onDemandMode = "nochange"
	}
	if onDemandMode != "nochange" && onDemandMode != "enable" && onDemandMode != "disable" {
		http.Error(w, "invalid on_demand_mode", http.StatusBadRequest)
		return
	}
	useCacheMode := strings.ToLower(strings.TrimSpace(req.UseCacheMode))
	if useCacheMode == "" {
		useCacheMode = "nochange"
	}
	if useCacheMode != "nochange" && useCacheMode != "enable" && useCacheMode != "disable" {
		http.Error(w, "invalid use_cache_mode", http.StatusBadRequest)
		return
	}
	restartOnFailMode := strings.ToLower(strings.TrimSpace(req.RestartOnFailMode))
	if restartOnFailMode == "" {
		restartOnFailMode = "nochange"
	}
	if restartOnFailMode != "nochange" && restartOnFailMode != "enable" && restartOnFailMode != "disable" {
		http.Error(w, "invalid restart_on_fail_mode", http.StatusBadRequest)
		return
	}
	if (ffmpegProfileMode == "specific" || (req.ActivateProfileGlobal && ffmpegProfileID != "")) && ffmpegProfileID != "" {
		state, err := s.loadFFmpegProfilesState(r.Context())
		if err != nil {
			http.Error(w, "failed to load ffmpeg profiles", http.StatusInternalServerError)
			return
		}
		found := false
		for _, p := range state.Profiles {
			if strings.TrimSpace(p.ID) == ffmpegProfileID {
				found = true
				break
			}
		}
		if !found {
			http.Error(w, "ffmpeg profile not found", http.StatusBadRequest)
			return
		}
	}
	settingsModesTouched := ffmpegProfileMode != "nochange" || deliveryModeRaw != "nochange" || onDemandMode != "nochange" || useCacheMode != "nochange" || restartOnFailMode != "nochange"
	orderedStreamIDs := make([]int64, 0, len(req.Items))
	seenOrder := make(map[int64]struct{}, len(req.Items))
	remember := func(id int64) {
		if id <= 0 {
			return
		}
		if _, ok := seenOrder[id]; ok {
			return
		}
		seenOrder[id] = struct{}{}
		orderedStreamIDs = append(orderedStreamIDs, id)
	}
	for _, row := range req.Items {
		if !row.Selected {
			continue
		}
		sourceURL := strings.TrimSpace(row.SourceURL)
		if sourceURL == "" {
			skippedCount++
			continue
		}
		name := strings.TrimSpace(row.Name)
		if name == "" {
			name = sourceURL
		}
		importMode := strings.ToLower(strings.TrimSpace(row.ImportMode))
		if importMode == "" {
			if row.MatchedStreamID > 0 {
				importMode = "matched"
			} else {
				importMode = "new"
			}
		}
		targetStreamID := row.TargetStreamID
		if targetStreamID <= 0 {
			targetStreamID = row.MatchedStreamID
		}
		if importMode == "matched" && targetStreamID > 0 {
			targetStream, getErr := s.repo.GetStreamByID(r.Context(), targetStreamID)
			if getErr != nil {
				errorRows = append(errorRows, map[string]any{
					"name":             name,
					"source_url":       sourceURL,
					"target_stream_id": targetStreamID,
					"error":            "target stream not found",
				})
				continue
			}
			if targetStream.BouquetID != bouquetID {
				errorRows = append(errorRows, map[string]any{
					"name":             name,
					"source_url":       sourceURL,
					"target_stream_id": targetStreamID,
					"error":            "target stream is outside selected bouquet",
				})
				continue
			}
			if err := s.addSourceToExistingStream(r.Context(), targetStreamID, sourceURL); err != nil {
				errorRows = append(errorRows, map[string]any{
					"name":             name,
					"source_url":       sourceURL,
					"target_stream_id": targetStreamID,
					"error":            err.Error(),
				})
				continue
			}
			if mode != "direct_source" && targetLBID > 0 {
				if err := s.ensureStreamAssignedToLB(r.Context(), targetStreamID, targetLBID); err != nil {
					errorRows = append(errorRows, map[string]any{
						"name":             name,
						"source_url":       sourceURL,
						"target_stream_id": targetStreamID,
						"error":            err.Error(),
					})
					continue
				}
			}
			if settingsModesTouched {
				if err := s.applyImportModesToStreamSettings(r.Context(), targetStreamID, ffmpegProfileMode, ffmpegProfileID, deliveryModeRaw, onDemandMode, useCacheMode, restartOnFailMode); err != nil {
					errorRows = append(errorRows, map[string]any{
						"name":             name,
						"source_url":       sourceURL,
						"target_stream_id": targetStreamID,
						"error":            err.Error(),
					})
					continue
				}
			}
			updatedCount++
			remember(targetStreamID)
			continue
		}
		if mode != "direct_source" && targetLBID > 0 {
			if existingOnLBID, findErr := s.findBestMatchingStreamOnLB(r.Context(), bouquetID, targetLBID, name, strings.TrimSpace(row.EPGID)); findErr == nil && existingOnLBID > 0 {
				if err := s.addSourceToExistingStream(r.Context(), existingOnLBID, sourceURL); err != nil {
					errorRows = append(errorRows, map[string]any{
						"name":             name,
						"source_url":       sourceURL,
						"target_stream_id": existingOnLBID,
						"error":            err.Error(),
					})
					continue
				}
				if settingsModesTouched {
					if err := s.applyImportModesToStreamSettings(r.Context(), existingOnLBID, ffmpegProfileMode, ffmpegProfileID, deliveryModeRaw, onDemandMode, useCacheMode, restartOnFailMode); err != nil {
						errorRows = append(errorRows, map[string]any{
							"name":             name,
							"source_url":       sourceURL,
							"target_stream_id": existingOnLBID,
							"error":            err.Error(),
						})
						continue
					}
				}
				updatedCount++
				remember(existingOnLBID)
				continue
			}
		}

		streamID, err := s.importOrUpdateOneStream(r.Context(), importStreamInput{
			Name:            name,
			SourceURL:       sourceURL,
			LogoURL:         strings.TrimSpace(row.LogoURL),
			EPGID:           strings.TrimSpace(row.EPGID),
			BouquetID:       bouquetID,
			Status:          status,
			StreamType:      streamType,
			Mode:            mode,
			FFmpegMode:      ffmpegProfileMode,
			FFmpegProfileID: ffmpegProfileID,
			DeliveryMode:    deliveryModeRaw,
			OnDemandMode:    onDemandMode,
			UseCacheMode:    useCacheMode,
			RestartMode:     restartOnFailMode,
			PrimaryNodeID:   targetLBID,
		}, &createdCount, &updatedCount)
		if err != nil {
			errorRows = append(errorRows, map[string]any{
				"name":       name,
				"source_url": sourceURL,
				"error":      err.Error(),
			})
			continue
		}
		remember(streamID)
	}

	if req.ActivateProfileGlobal && ffmpegProfileID != "" {
		state, err := s.loadFFmpegProfilesState(r.Context())
		if err == nil {
			for _, p := range state.Profiles {
				if strings.TrimSpace(p.ID) == ffmpegProfileID {
					state.ActiveProfileID = ffmpegProfileID
					state.RestartNonce = time.Now().UTC().UnixNano()
					_ = s.saveFFmpegProfilesState(r.Context(), state)
					break
				}
			}
		}
	}

	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "STREAM_TOOLS_M3U_IMPORT", "stream", "", clientIP(r), r.UserAgent(), map[string]any{
		"created":                 createdCount,
		"updated":                 updatedCount,
		"skipped":                 skippedCount,
		"errors":                  len(errorRows),
		"activate_profile_global": req.ActivateProfileGlobal,
		"ffmpeg_profile_mode":     ffmpegProfileMode,
		"ffmpeg_profile_id":       ffmpegProfileID,
		"delivery_mode":           deliveryModeRaw,
		"on_demand_mode":          onDemandMode,
		"use_cache_mode":          useCacheMode,
		"restart_on_fail_mode":    restartOnFailMode,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"created":            createdCount,
		"updated":            updatedCount,
		"skipped":            skippedCount,
		"errors":             errorRows,
		"bouquet_id":         bouquetID,
		"ordered_stream_ids": orderedStreamIDs,
	})
}

func applySmartStreamMatches(items []streamToolsPreviewItem, streams []storage.StreamListItem, bouquetID int64) []streamToolsPreviewItem {
	candidates := make([]storage.StreamListItem, 0, len(streams))
	for _, st := range streams {
		if bouquetID > 0 && st.BouquetID != bouquetID {
			continue
		}
		candidates = append(candidates, st)
	}
	for i := range items {
		nameNorm := normalizeMatchName(items[i].Name)
		if nameNorm == "" {
			items[i].ImportMode = "new"
			continue
		}
		epgNorm := normalizeMatchName(items[i].EPGID)
		bestID := int64(0)
		bestName := ""
		bestNameNorm := ""
		bestScore := 0
		for _, st := range candidates {
			candidateNorm := normalizeMatchName(st.Name)
			if hasConflictingNumericTokens(nameNorm, candidateNorm) {
				continue
			}
			if hasConflictingQualityTiers(items[i].Name, st.Name) {
				continue
			}
			if hasConflictingNameExpansion(nameNorm, candidateNorm) {
				continue
			}
			score := scoreStreamNameMatch(nameNorm, candidateNorm)
			candidateEPGNorm := normalizeMatchName(st.EPGID)
			if epgNorm != "" && candidateEPGNorm != "" {
				if epgNorm == candidateEPGNorm {
					// Matching EPG IDs is a strong signal this is the same channel.
					score += 18
					if score > 100 {
						score = 100
					}
				}
			}
			if score > bestScore || (score == bestScore && score > 0 && isBetterNameMatch(nameNorm, candidateNorm, bestNameNorm)) {
				bestScore = score
				bestID = st.ID
				bestName = strings.TrimSpace(st.Name)
				bestNameNorm = candidateNorm
			}
		}
		if bestID > 0 && bestScore >= smartPreviewMatchMinScore {
			items[i].MatchedStreamID = bestID
			items[i].MatchedStreamName = bestName
			items[i].MatchScore = bestScore
			items[i].TargetStreamID = bestID
			items[i].ImportMode = "matched"
		} else {
			items[i].ImportMode = "new"
		}
	}
	return items
}

func isBetterNameMatch(sourceNorm string, candidateNorm string, currentBestNorm string) bool {
	if sourceNorm == "" {
		return false
	}
	// Prefer exact normalized name when available.
	candExact := candidateNorm == sourceNorm
	bestExact := currentBestNorm == sourceNorm
	if candExact != bestExact {
		return candExact
	}

	sourceTier := detectQualityTier(sourceNorm)
	candTier := detectQualityTier(candidateNorm)
	bestTier := detectQualityTier(currentBestNorm)

	// If source has no quality marker, prefer candidate without quality marker.
	if sourceTier == "" {
		candNoTier := candTier == ""
		bestNoTier := bestTier == ""
		if candNoTier != bestNoTier {
			return candNoTier
		}
	} else {
		// If source has quality marker, prefer same marker.
		candSameTier := candTier == sourceTier
		bestSameTier := bestTier == sourceTier
		if candSameTier != bestSameTier {
			return candSameTier
		}
	}

	sourceCore := removeQualityTokens(sourceNorm)
	candCore := removeQualityTokens(candidateNorm)
	bestCore := removeQualityTokens(currentBestNorm)
	candCoreExact := sourceCore != "" && candCore == sourceCore
	bestCoreExact := sourceCore != "" && bestCore == sourceCore
	if candCoreExact != bestCoreExact {
		return candCoreExact
	}

	// Prefer closer token length (less extra words).
	sourceTokens := len(strings.Fields(sourceNorm))
	candDelta := absInt(len(strings.Fields(candidateNorm)) - sourceTokens)
	bestDelta := absInt(len(strings.Fields(currentBestNorm)) - sourceTokens)
	if candDelta != bestDelta {
		return candDelta < bestDelta
	}
	return candidateNorm < currentBestNorm
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func scoreStreamNameMatch(sourceNorm string, candidateNorm string) int {
	base := scoreMatch(sourceNorm, candidateNorm)
	if base <= 0 {
		return 0
	}
	sourceTier := detectQualityTier(sourceNorm)
	candidateTier := detectQualityTier(candidateNorm)
	sourceCore := removeQualityTokens(sourceNorm)
	candidateCore := removeQualityTokens(candidateNorm)
	if sourceCore != "" && candidateCore != "" && sourceCore == candidateCore {
		base += 12
	}
	// Quality markers are often noisy in playlist names; keep only a mild preference.
	if sourceTier != "" && candidateTier != "" && sourceTier == candidateTier {
		base += 4
	}
	if base < 0 {
		return 0
	}
	if base > 100 {
		return 100
	}
	return base
}

func detectQualityTier(normName string) string {
	tokens := strings.Fields(normName)
	contains := func(v string) bool {
		for _, t := range tokens {
			if t == v {
				return true
			}
		}
		return false
	}
	if contains("uhd") || contains("4k") || contains("2160p") {
		return "uhd"
	}
	if contains("fhd") || contains("fullhd") || contains("1080p") {
		return "fhd"
	}
	if contains("hd") || contains("720p") {
		return "hd"
	}
	if contains("sd") || contains("576p") || contains("480p") {
		return "sd"
	}
	return ""
}

func removeQualityTokens(normName string) string {
	tokens := strings.Fields(normName)
	out := make([]string, 0, len(tokens))
	for _, t := range tokens {
		switch t {
		case "uhd", "4k", "2160p", "fhd", "fullhd", "1080p", "hd", "720p", "sd", "576p", "480p":
			continue
		default:
			out = append(out, t)
		}
	}
	return strings.Join(out, " ")
}

func isQualityFamilyClose(sourceTier string, candidateTier string) bool {
	if sourceTier == "" || candidateTier == "" {
		return false
	}
	// Treat HD/FHD/UHD variants as closer alternatives than generic or SD.
	switch sourceTier {
	case "uhd":
		return candidateTier == "fhd" || candidateTier == "hd"
	case "fhd":
		return candidateTier == "uhd" || candidateTier == "hd"
	case "hd":
		return candidateTier == "fhd" || candidateTier == "uhd"
	case "sd":
		return candidateTier == "hd"
	default:
		return false
	}
}

func extractNumericTokens(normName string) map[string]bool {
	out := map[string]bool{}
	for _, t := range strings.Fields(normName) {
		if t == "" {
			continue
		}
		isDigits := true
		for _, r := range t {
			if r < '0' || r > '9' {
				isDigits = false
				break
			}
		}
		if isDigits {
			n := 0
			for _, r := range t {
				n = n*10 + int(r-'0')
			}
			// Ignore large technical numbers (resolution/bitrate-style).
			if n >= 100 {
				continue
			}
			out[t] = true
		}
	}
	return out
}

func hasConflictingNumericTokens(sourceNorm string, candidateNorm string) bool {
	sourceNums := extractNumericTokens(sourceNorm)
	candidateNums := extractNumericTokens(candidateNorm)
	if len(sourceNums) == 0 || len(candidateNums) == 0 {
		return false
	}
	if len(sourceNums) != len(candidateNums) {
		return true
	}
	for token := range sourceNums {
		if !candidateNums[token] {
			return true
		}
	}
	return false
}

func hasConflictingQualityTiers(sourceNorm string, candidateNorm string) bool {
	sourceTier := detectQualityTierRaw(sourceNorm)
	candidateTier := detectQualityTierRaw(candidateNorm)
	if sourceTier == "" && candidateTier == "" {
		return false
	}
	// Keep channel variants separated by quality tier:
	// FHD<->FHD, 4K/UHD<->4K/UHD, etc.
	if sourceTier == "" || candidateTier == "" {
		return true
	}
	return sourceTier != candidateTier
}

func detectQualityTierRaw(rawName string) string {
	norm := strings.ToLower(strings.TrimSpace(rawName))
	if norm == "" {
		return ""
	}
	replacer := strings.NewReplacer(
		"ă", "a", "â", "a", "î", "i", "ș", "s", "ş", "s", "ț", "t", "ţ", "t",
		"á", "a", "à", "a", "ä", "a", "ã", "a", "å", "a",
		"é", "e", "è", "e", "ë", "e",
		"í", "i", "ì", "i", "ï", "i",
		"ó", "o", "ò", "o", "ö", "o", "õ", "o",
		"ú", "u", "ù", "u", "ü", "u",
	)
	norm = replacer.Replace(norm)
	norm = strings.Join(strings.Fields(norm), " ")
	hasWord := func(word string) bool {
		return strings.Contains(" "+norm+" ", " "+word+" ")
	}
	if hasWord("uhd") || hasWord("4k") || hasWord("2160p") {
		return "uhd"
	}
	if hasWord("fhd") || hasWord("fullhd") || hasWord("1080p") {
		return "fhd"
	}
	if hasWord("hd") || hasWord("720p") {
		return "hd"
	}
	if hasWord("sd") || hasWord("576p") || hasWord("480p") {
		return "sd"
	}
	return ""
}

func hasConflictingNameExpansion(sourceNorm string, candidateNorm string) bool {
	if sourceNorm == "" || candidateNorm == "" || sourceNorm == candidateNorm {
		return false
	}
	left := strings.Fields(removeQualityTokens(sourceNorm))
	right := strings.Fields(removeQualityTokens(candidateNorm))
	if len(left) == 0 || len(right) == 0 || len(left) == len(right) {
		return false
	}
	shorter := left
	longer := right
	if len(left) > len(right) {
		shorter = right
		longer = left
	}
	// If one normalized name is just an expansion of the other with extra suffix/prefix words,
	// treat as a different channel variant (e.g. "LIVE MIREASA" vs "LIVE MIREASA PLUS").
	if isTokenSubsequence(shorter, longer) {
		extra := diffTokenMultiset(longer, shorter)
		// Ignore common region/market tags often appended in playlists,
		// e.g. "ANTENA 1 FHD" vs "ANTENA 1 FHD ROMANIA".
		for _, tok := range extra {
			if !isNameExpansionNoiseToken(tok) {
				return true
			}
		}
		return false
	}
	return false
}

func isTokenSubsequence(needle []string, haystack []string) bool {
	if len(needle) == 0 || len(needle) >= len(haystack) {
		return false
	}
	i := 0
	for _, tok := range haystack {
		if i < len(needle) && tok == needle[i] {
			i++
		}
	}
	return i == len(needle)
}

func diffTokenMultiset(full []string, subset []string) []string {
	if len(full) == 0 {
		return nil
	}
	counts := map[string]int{}
	for _, tok := range subset {
		t := strings.TrimSpace(tok)
		if t == "" {
			continue
		}
		counts[t]++
	}
	out := make([]string, 0, len(full))
	for _, tok := range full {
		t := strings.TrimSpace(tok)
		if t == "" {
			continue
		}
		if counts[t] > 0 {
			counts[t]--
			continue
		}
		out = append(out, t)
	}
	return out
}

func isNameExpansionNoiseToken(token string) bool {
	t := strings.TrimSpace(strings.ToLower(token))
	if t == "" {
		return true
	}
	allDigits := true
	n := 0
	for _, r := range t {
		if r < '0' || r > '9' {
			allDigits = false
			break
		}
		n = n*10 + int(r-'0')
	}
	// Treat pure technical numerics as noise (e.g. 720/1080/1280/1920/2160).
	if allDigits && n >= 100 {
		return true
	}
	noise := map[string]bool{
		"ro": true, "rom": true, "romania": true, "md": true, "moldova": true,
		"bg": true, "bulgaria": true, "rs": true, "serbia": true, "hr": true, "croatia": true,
		"hu": true, "hungary": true, "cz": true, "czech": true, "sk": true, "slovakia": true,
		"pl": true, "poland": true, "de": true, "germany": true, "at": true, "austria": true,
		"ch": true, "swiss": true, "fr": true, "france": true, "it": true, "italy": true,
		"es": true, "spain": true, "pt": true, "portugal": true, "uk": true, "us": true, "usa": true,
		"eu": true, "europe": true, "world": true, "global": true,
		"tv": true, "channel": true,
	}
	return noise[t]
}

func (s *Server) addSourceToExistingStream(ctx context.Context, streamID int64, sourceURL string) error {
	sourceURL = strings.TrimSpace(sourceURL)
	if streamID <= 0 || sourceURL == "" {
		return fmt.Errorf("invalid target stream or source url")
	}
	return s.repo.UpsertStreamSource(ctx, streamID, sourceURL, inferSourceType(sourceURL))
}

type importStreamInput struct {
	Name            string
	SourceURL       string
	LogoURL         string
	EPGID           string
	BouquetID       int64
	Status          string
	StreamType      string
	Mode            string
	FFmpegMode      string
	FFmpegProfileID string
	DeliveryMode    string
	OnDemandMode    string
	UseCacheMode    string
	RestartMode     string
	PrimaryNodeID   int64
}

func (s *Server) importOrUpdateOneStream(ctx context.Context, in importStreamInput, createdCount *int, updatedCount *int) (int64, error) {
	existing, err := s.repo.GetStreamByExactSourceURL(ctx, in.SourceURL)
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	creating := err == sql.ErrNoRows
	if !creating && in.PrimaryNodeID > 0 && in.Mode != "direct_source" {
		hasNode, hasNodeErr := s.streamHasEnabledLBNode(ctx, existing.ID, in.PrimaryNodeID)
		if hasNodeErr != nil {
			return 0, hasNodeErr
		}
		// Avoid cross-LB pollution: exact source match on another LB should not update that stream.
		if !hasNode {
			creating = true
		}
	}

	streamType := in.StreamType
	deliveryMode := "direct"
	onDemand := in.Mode == "on_demand"
	if in.Mode == "direct_source" {
		streamType = "direct_source"
		deliveryMode = "direct"
		onDemand = true
	}

	settings := storage.StreamSettings{
		DeliveryMode:    deliveryMode,
		OnDemand:        onDemand,
		UseCache:        false,
		RestartOnFail:   true,
		ProbeTimeoutSec: 5,
		ReadTimeoutSec:  10,
	}
	if streamType == "live" {
		settings.FFmpegProfileID = strings.TrimSpace(in.FFmpegProfileID)
	}

	var streamID int64
	if creating {
		item, err := normalizeStreamPayload(in.Name, streamType, in.BouquetID, in.Status, in.LogoURL, in.EPGID, "Imported from Stream Tools")
		if err != nil {
			return 0, err
		}
		created, err := s.repo.CreateStream(ctx, item)
		if err != nil {
			return 0, err
		}
		streamID = created.ID
		*createdCount = *createdCount + 1
	} else {
		existing.Name = strings.TrimSpace(in.Name)
		existing.StreamType = streamType
		existing.BouquetID = in.BouquetID
		existing.Status = in.Status
		if logo := strings.TrimSpace(in.LogoURL); logo != "" {
			existing.LogoURL = logo
		}
		if epg := strings.TrimSpace(in.EPGID); epg != "" {
			existing.EPGID = epg
		}
		if err := s.repo.UpdateStream(ctx, existing); err != nil {
			return 0, err
		}
		streamID = existing.ID
		currentSettings, settingsErr := s.repo.GetStreamSettings(ctx, streamID)
		if settingsErr == nil {
			settings = currentSettings
			settings.DeliveryMode = deliveryMode
			settings.OnDemand = onDemand
			if streamType == "live" && strings.TrimSpace(in.FFmpegProfileID) != "" {
				settings.FFmpegProfileID = strings.TrimSpace(in.FFmpegProfileID)
			}
		}
		*updatedCount = *updatedCount + 1
	}
	if err := applyImportModesToSettings(&settings, in.FFmpegMode, strings.TrimSpace(in.FFmpegProfileID), in.DeliveryMode, in.OnDemandMode, in.UseCacheMode, in.RestartMode); err != nil {
		return 0, err
	}

	sources, err := normalizeStreamSourcesPayload([]storage.StreamSource{
		{
			SourceURL:  in.SourceURL,
			Priority:   1,
			IsActive:   true,
			SourceType: inferSourceType(in.SourceURL),
		},
	})
	if err != nil {
		return 0, err
	}
	if creating {
		if err := s.repo.ReplaceStreamSources(ctx, streamID, sources); err != nil {
			return 0, err
		}
	} else {
		if err := s.repo.UpsertStreamSource(ctx, streamID, in.SourceURL, inferSourceType(in.SourceURL)); err != nil {
			return 0, err
		}
	}
	settings.StreamID = streamID
	if err := s.repo.UpsertStreamSettings(ctx, settings); err != nil {
		return 0, err
	}
	if in.PrimaryNodeID > 0 && in.Mode != "direct_source" {
		if err := s.ensureStreamAssignedToLB(ctx, streamID, in.PrimaryNodeID); err != nil {
			return 0, err
		}
	}
	_, _ = s.reconcileStreamRuntime(ctx, streamID, false)
	return streamID, nil
}

func applyImportModesToSettings(settings *storage.StreamSettings, ffmpegMode string, ffmpegProfileID string, deliveryMode string, onDemandMode string, useCacheMode string, restartMode string) error {
	if settings == nil {
		return fmt.Errorf("missing stream settings")
	}
	switch strings.ToLower(strings.TrimSpace(ffmpegMode)) {
	case "", "nochange":
	case "global":
		settings.FFmpegProfileID = ""
	case "specific":
		if strings.TrimSpace(ffmpegProfileID) == "" {
			return fmt.Errorf("ffmpeg_profile_id is required when ffmpeg_profile_mode is specific")
		}
		settings.FFmpegProfileID = strings.TrimSpace(ffmpegProfileID)
	default:
		return fmt.Errorf("invalid ffmpeg_profile_mode")
	}
	deliveryRaw := strings.ToLower(strings.TrimSpace(deliveryMode))
	if deliveryRaw != "" && deliveryRaw != "nochange" {
		normalized := normalizeDeliveryMode(deliveryRaw)
		if normalized == "" {
			return fmt.Errorf("invalid delivery_mode")
		}
		settings.DeliveryMode = normalized
	}
	switch strings.ToLower(strings.TrimSpace(onDemandMode)) {
	case "", "nochange":
	case "enable":
		settings.OnDemand = true
	case "disable":
		settings.OnDemand = false
	default:
		return fmt.Errorf("invalid on_demand_mode")
	}
	switch strings.ToLower(strings.TrimSpace(useCacheMode)) {
	case "", "nochange":
	case "enable":
		settings.UseCache = true
	case "disable":
		settings.UseCache = false
	default:
		return fmt.Errorf("invalid use_cache_mode")
	}
	switch strings.ToLower(strings.TrimSpace(restartMode)) {
	case "", "nochange":
	case "enable":
		settings.RestartOnFail = true
	case "disable":
		settings.RestartOnFail = false
	default:
		return fmt.Errorf("invalid restart_on_fail_mode")
	}
	return nil
}

func (s *Server) applyImportModesToStreamSettings(ctx context.Context, streamID int64, ffmpegMode string, ffmpegProfileID string, deliveryMode string, onDemandMode string, useCacheMode string, restartMode string) error {
	if streamID <= 0 {
		return fmt.Errorf("invalid stream id")
	}
	settings, err := s.repo.GetStreamSettings(ctx, streamID)
	if err != nil {
		if ensureErr := s.repo.EnsureDefaultStreamSettings(ctx, streamID); ensureErr != nil {
			return ensureErr
		}
		settings, err = s.repo.GetStreamSettings(ctx, streamID)
		if err != nil {
			return err
		}
	}
	if err := applyImportModesToSettings(&settings, ffmpegMode, ffmpegProfileID, deliveryMode, onDemandMode, useCacheMode, restartMode); err != nil {
		return err
	}
	return s.repo.UpsertStreamSettings(ctx, settings)
}

func (s *Server) streamHasEnabledLBNode(ctx context.Context, streamID int64, lbNodeID int64) (bool, error) {
	if streamID <= 0 || lbNodeID <= 0 {
		return false, nil
	}
	nodes, err := s.repo.ListStreamNodes(ctx, streamID)
	if err != nil {
		return false, err
	}
	for _, n := range nodes {
		if n.NodeID == lbNodeID && n.IsEnabled {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) ensureStreamAssignedToLB(ctx context.Context, streamID int64, lbNodeID int64) error {
	if streamID <= 0 || lbNodeID <= 0 {
		return fmt.Errorf("invalid stream or lb id")
	}
	nodes, err := s.repo.ListStreamNodes(ctx, streamID)
	if err != nil {
		return err
	}
	for i := range nodes {
		if nodes[i].NodeID == lbNodeID {
			nodes[i].IsEnabled = true
			if strings.TrimSpace(nodes[i].Role) == "" {
				nodes[i].Role = "backup"
			}
			return s.repo.ReplaceStreamNodes(ctx, streamID, nodes)
		}
	}
	nodes = append(nodes, storage.StreamNode{
		NodeID:    lbNodeID,
		Role:      "backup",
		IsEnabled: true,
	})
	return s.repo.ReplaceStreamNodes(ctx, streamID, nodes)
}

func (s *Server) findBestMatchingStreamOnLB(ctx context.Context, bouquetID int64, lbNodeID int64, streamName string, streamEPGID string) (int64, error) {
	if bouquetID <= 0 || lbNodeID <= 0 {
		return 0, nil
	}
	nameNorm := normalizeMatchName(streamName)
	if nameNorm == "" {
		return 0, nil
	}
	epgNorm := normalizeMatchName(streamEPGID)
	streams, err := s.repo.ListStreams(ctx, true)
	if err != nil {
		return 0, err
	}
	bestID := int64(0)
	bestScore := 0
	bestNameNorm := ""
	for _, st := range streams {
		if st.BouquetID != bouquetID {
			continue
		}
		hasNode, nodeErr := s.streamHasEnabledLBNode(ctx, st.ID, lbNodeID)
		if nodeErr != nil || !hasNode {
			continue
		}
		candidateNorm := normalizeMatchName(st.Name)
		if hasConflictingNumericTokens(nameNorm, candidateNorm) {
			continue
		}
		if hasConflictingQualityTiers(streamName, st.Name) {
			continue
		}
		if hasConflictingNameExpansion(nameNorm, candidateNorm) {
			continue
		}
		score := scoreStreamNameMatch(nameNorm, candidateNorm)
		candidateEPGNorm := normalizeMatchName(st.EPGID)
		if epgNorm != "" && candidateEPGNorm != "" {
			if epgNorm == candidateEPGNorm {
				score += 18
				if score > 100 {
					score = 100
				}
			}
		}
		if score > bestScore || (score == bestScore && score > 0 && isBetterNameMatch(nameNorm, candidateNorm, bestNameNorm)) {
			bestID = st.ID
			bestScore = score
			bestNameNorm = candidateNorm
		}
	}
	if bestID > 0 && bestScore >= smartLBMatchMinScore {
		return bestID, nil
	}
	return 0, nil
}

func fetchRemoteM3U(ctx context.Context, rawURL string) (string, error) {
	parsed, err := neturl.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid m3u_url")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("m3u_url must use http or https")
	}
	client := &http.Client{Timeout: 12 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "kalyx-stream-tools/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to fetch m3u_url")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("m3u_url returned status %d", resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, 10*1024*1024)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return "", fmt.Errorf("failed to read m3u_url response")
	}
	return string(raw), nil
}

func parseM3UItems(raw string) []streamToolsPreviewItem {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	out := make([]streamToolsPreviewItem, 0)
	lastMeta := ""
	index := 0
	for _, line := range lines {
		item := strings.TrimSpace(line)
		if item == "" {
			continue
		}
		if strings.HasPrefix(item, "#EXTINF") {
			lastMeta = item
			continue
		}
		if strings.HasPrefix(item, "#") {
			continue
		}
		name, logoURL, epgID, groupTitle := parseEXTINFMeta(lastMeta)
		if name == "" {
			name = item
		}
		index++
		out = append(out, streamToolsPreviewItem{
			ID:         strconv.Itoa(index),
			Name:       name,
			SourceURL:  item,
			LogoURL:    logoURL,
			EPGID:      epgID,
			GroupTitle: groupTitle,
		})
		lastMeta = ""
	}
	return out
}

func parseEXTINFMeta(line string) (name string, logoURL string, epgID string, groupTitle string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return "", "", "", ""
	}
	epgID = attrValue(trimmed, "tvg-id")
	logoURL = attrValue(trimmed, "tvg-logo")
	groupTitle = attrValue(trimmed, "group-title")
	if idx := strings.LastIndex(trimmed, ","); idx >= 0 && idx+1 < len(trimmed) {
		name = strings.TrimSpace(trimmed[idx+1:])
	}
	return strings.TrimSpace(name), strings.TrimSpace(logoURL), strings.TrimSpace(epgID), strings.TrimSpace(groupTitle)
}

func attrValue(line string, attr string) string {
	attr = strings.TrimSpace(attr)
	if attr == "" {
		return ""
	}
	if value := attrQuotedValueByQuote(line, attr, '"'); value != "" {
		return value
	}
	if value := attrQuotedValueByQuote(line, attr, '\''); value != "" {
		return value
	}
	return ""
}

func attrQuotedValueByQuote(line string, attr string, quote rune) string {
	needle := attr + "=" + string(quote)
	idx := strings.Index(strings.ToLower(line), strings.ToLower(needle))
	if idx < 0 {
		return ""
	}
	start := idx + len(needle)
	if start >= len(line) {
		return ""
	}
	endRel := strings.IndexRune(line[start:], quote)
	if endRel < 0 {
		return ""
	}
	return strings.TrimSpace(line[start : start+endRel])
}

func inferSourceType(sourceURL string) string {
	u := strings.ToLower(strings.TrimSpace(sourceURL))
	switch {
	case strings.HasPrefix(u, "https://"):
		return "https"
	case strings.HasPrefix(u, "http://"):
		return "http"
	case strings.HasPrefix(u, "udp://"):
		return "udp"
	case strings.HasPrefix(u, "rtmp://"):
		return "rtmp"
	case strings.HasPrefix(u, "rtp://"):
		return "rtp"
	default:
		return "http"
	}
}
