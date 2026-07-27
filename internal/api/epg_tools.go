package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"net/http"
	neturl "net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"kalyx/internal/storage"
)

type epgMatchCandidate struct {
	TVGID       string `json:"tvg_id"`
	DisplayName string `json:"display_name"`
	Score       int    `json:"score"`
}

type xmltvNameNode struct {
	Value string `xml:",chardata"`
}

type xmltvIconNode struct {
	Src string `xml:"src,attr"`
}

type xmltvChannelNode struct {
	ID          string          `xml:"id,attr"`
	DisplayName []xmltvNameNode `xml:"display-name"`
	Icon        xmltvIconNode   `xml:"icon"`
}

type xmltvProgrammeNode struct {
	Channel  string          `xml:"channel,attr"`
	StartRaw string          `xml:"start,attr"`
	StopRaw  string          `xml:"stop,attr"`
	Title    []xmltvNameNode `xml:"title"`
	Desc     []xmltvNameNode `xml:"desc"`
	Category []xmltvNameNode `xml:"category"`
}

func (s *Server) handleAdminToolsEPGBootstrap(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sources, err := s.repo.ListEPGSources(r.Context())
	if err != nil {
		http.Error(w, "failed to list epg sources", http.StatusInternalServerError)
		return
	}
	runs, err := s.repo.ListEPGImportRuns(r.Context(), 0, 100)
	if err != nil {
		http.Error(w, "failed to list epg runs", http.StatusInternalServerError)
		return
	}
	bouquets, err := s.repo.ListBouquets(r.Context(), true, "")
	if err != nil {
		http.Error(w, "failed to list bouquets", http.StatusInternalServerError)
		return
	}
	settings, err := s.repo.GetEPGSettings(r.Context())
	if err != nil {
		http.Error(w, "failed to load epg settings", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sources":  sources,
		"runs":     runs,
		"bouquets": bouquets,
		"settings": settings,
	})
}

func (s *Server) handleAdminToolsEPGSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		settings, err := s.repo.GetEPGSettings(r.Context())
		if err != nil {
			http.Error(w, "failed to load epg settings", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, settings)
		return
	case http.MethodPut:
		var req struct {
			XMLTVShiftHours int `json:"xmltv_shift_hours"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.XMLTVShiftHours < -24 || req.XMLTVShiftHours > 24 {
			http.Error(w, "xmltv_shift_hours must be between -24 and 24", http.StatusBadRequest)
			return
		}
		settings, err := s.repo.UpsertEPGSettings(r.Context(), storage.EPGSettings{XMLTVShiftHours: req.XMLTVShiftHours})
		if err != nil {
			http.Error(w, "failed to save epg settings", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "EPG_SETTINGS_UPDATE", "epg_settings", "1", clientIP(r), r.UserAgent(), map[string]any{
			"xmltv_shift_hours": settings.XMLTVShiftHours,
		})
		writeJSON(w, http.StatusOK, settings)
		return
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
}

func (s *Server) handleAdminToolsEPGSources(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		sources, err := s.repo.ListEPGSources(r.Context())
		if err != nil {
			http.Error(w, "failed to list epg sources", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": sources})
		return
	case http.MethodPost:
		var req struct {
			Name            string `json:"name"`
			SourceURL       string `json:"source_url"`
			Enabled         bool   `json:"enabled"`
			ScheduleTimes   string `json:"schedule_times"`
			FetchTimeoutSec int    `json:"fetch_timeout_sec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		item, err := normalizeEPGSourcePayload(req.Name, req.SourceURL, req.Enabled, req.ScheduleTimes, req.FetchTimeoutSec)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		created, err := s.repo.CreateEPGSource(r.Context(), item)
		if err != nil {
			http.Error(w, "failed to create epg source", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "EPG_SOURCE_CREATE", "epg_source", strconv.FormatInt(created.ID, 10), clientIP(r), r.UserAgent(), map[string]any{
			"name":     created.Name,
			"url":      created.SourceURL,
			"enabled":  created.Enabled,
			"schedule": created.ScheduleTimes,
		})
		writeJSON(w, http.StatusOK, created)
		return
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
}

func (s *Server) handleAdminToolsEPGSourceByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/tools/epg/sources/")
	path = strings.Trim(path, "/")
	if path == "" {
		http.Error(w, "missing source id", http.StatusBadRequest)
		return
	}
	if strings.HasSuffix(path, "/run") {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		idRaw := strings.TrimSuffix(path, "/run")
		sourceID, err := strconv.ParseInt(strings.Trim(idRaw, "/"), 10, 64)
		if err != nil || sourceID <= 0 {
			http.Error(w, "invalid source id", http.StatusBadRequest)
			return
		}
		if err := s.triggerEPGImport(sourceID, "manual"); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "EPG_SOURCE_RUN_NOW", "epg_source", strconv.FormatInt(sourceID, 10), clientIP(r), r.UserAgent(), nil)
		writeJSON(w, http.StatusOK, map[string]any{"status": "queued", "source_id": sourceID})
		return
	}

	sourceID, err := strconv.ParseInt(path, 10, 64)
	if err != nil || sourceID <= 0 {
		http.Error(w, "invalid source id", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPut:
		var req struct {
			Name            string `json:"name"`
			SourceURL       string `json:"source_url"`
			Enabled         bool   `json:"enabled"`
			ScheduleTimes   string `json:"schedule_times"`
			FetchTimeoutSec int    `json:"fetch_timeout_sec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		item, err := normalizeEPGSourcePayload(req.Name, req.SourceURL, req.Enabled, req.ScheduleTimes, req.FetchTimeoutSec)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		item.ID = sourceID
		updated, err := s.repo.UpdateEPGSource(r.Context(), item)
		if err != nil {
			http.Error(w, "failed to update epg source", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "EPG_SOURCE_UPDATE", "epg_source", strconv.FormatInt(sourceID, 10), clientIP(r), r.UserAgent(), map[string]any{
			"name":     updated.Name,
			"url":      updated.SourceURL,
			"enabled":  updated.Enabled,
			"schedule": updated.ScheduleTimes,
		})
		writeJSON(w, http.StatusOK, updated)
		return
	case http.MethodDelete:
		if err := s.repo.DeleteEPGSource(r.Context(), sourceID); err != nil {
			http.Error(w, "failed to delete epg source", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "EPG_SOURCE_DELETE", "epg_source", strconv.FormatInt(sourceID, 10), clientIP(r), r.UserAgent(), nil)
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
}

func normalizeEPGSourcePayload(name string, sourceURL string, enabled bool, scheduleTimes string, fetchTimeoutSec int) (storage.EPGSource, error) {
	out := storage.EPGSource{
		Name:            strings.TrimSpace(name),
		SourceURL:       strings.TrimSpace(sourceURL),
		Enabled:         enabled,
		ScheduleTimes:   normalizeScheduleTimes(scheduleTimes),
		FetchTimeoutSec: fetchTimeoutSec,
	}
	if out.Name == "" {
		return out, fmt.Errorf("name is required")
	}
	if out.SourceURL == "" {
		return out, fmt.Errorf("source_url is required")
	}
	parsed, err := neturl.Parse(out.SourceURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return out, fmt.Errorf("invalid source_url")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return out, fmt.Errorf("source_url must use http or https")
	}
	if out.FetchTimeoutSec <= 0 || out.FetchTimeoutSec > 300 {
		out.FetchTimeoutSec = 30
	}
	return out, nil
}

func normalizeScheduleTimes(raw string) string {
	parts := strings.Split(raw, ",")
	seen := map[string]bool{}
	valid := make([]string, 0)
	for _, part := range parts {
		p := strings.TrimSpace(part)
		if len(p) != 5 || p[2] != ':' {
			continue
		}
		h, err1 := strconv.Atoi(p[0:2])
		m, err2 := strconv.Atoi(p[3:5])
		if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
			continue
		}
		norm := fmt.Sprintf("%02d:%02d", h, m)
		if !seen[norm] {
			seen[norm] = true
			valid = append(valid, norm)
		}
	}
	sort.Strings(valid)
	return strings.Join(valid, ",")
}

func (s *Server) handleAdminToolsEPGMatchPreview(w http.ResponseWriter, r *http.Request) {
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
		SourceID            int64 `json:"source_id"`
		BouquetID           int64 `json:"bouquet_id"`
		IncludeUnmappedOnly bool  `json:"include_unmapped_only"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.SourceID < 0 || req.BouquetID <= 0 {
		http.Error(w, "invalid source_id or bouquet_id", http.StatusBadRequest)
		return
	}
	channels, err := s.listEPGChannelsForMatchSource(r.Context(), req.SourceID)
	if err != nil {
		http.Error(w, "failed to list epg channels", http.StatusInternalServerError)
		return
	}
	streams, err := s.repo.ListStreamsByBouquetForEPGMatch(r.Context(), req.BouquetID)
	if err != nil {
		http.Error(w, "failed to list bouquet streams", http.StatusInternalServerError)
		return
	}
	type previewRow struct {
		StreamID       int64               `json:"stream_id"`
		StreamName     string              `json:"stream_name"`
		CurrentEPGID   string              `json:"current_epg_id"`
		IsMapped       bool                `json:"is_mapped"`
		SuggestedEPGID string              `json:"suggested_epg_id"`
		Score          int                 `json:"score"`
		Selected       bool                `json:"selected"`
		Alternatives   []epgMatchCandidate `json:"alternatives"`
	}
	channelRows := make([]epgMatchCandidate, 0, len(channels))
	seenTVG := map[string]bool{}
	for _, ch := range channels {
		tvgID := strings.TrimSpace(ch.TVGID)
		if tvgID == "" || seenTVG[tvgID] {
			continue
		}
		seenTVG[tvgID] = true
		name := strings.TrimSpace(ch.DisplayName)
		if name == "" {
			name = tvgID
		}
		channelRows = append(channelRows, epgMatchCandidate{
			TVGID:       tvgID,
			DisplayName: name,
			Score:       0,
		})
	}
	rows := make([]previewRow, 0, len(streams))
	for _, st := range streams {
		currentEPG := strings.TrimSpace(st.CurrentEPG)
		// Treat as mapped if stream already has any tvg-id assigned.
		// Matching against current source is useful for scoring, but should not
		// override the UI semantics of "already mapped".
		isMapped := currentEPG != ""
		if req.IncludeUnmappedOnly && isMapped {
			continue
		}
		cands := rankEPGCandidates(st.StreamName, channelRows)
		bestID := ""
		bestScore := 0
		if len(cands) > 0 {
			bestID = cands[0].TVGID
			bestScore = cands[0].Score
		}
		rows = append(rows, previewRow{
			StreamID:       st.StreamID,
			StreamName:     st.StreamName,
			CurrentEPGID:   currentEPG,
			IsMapped:       isMapped,
			SuggestedEPGID: bestID,
			Score:          bestScore,
			Selected:       bestScore >= 70,
			Alternatives:   cands,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":        rows,
		"all_channels": channelRows,
		"total":        len(rows),
		"source":       req.SourceID,
		"bouquet":      req.BouquetID,
	})
}

func rankEPGCandidates(streamName string, channels []epgMatchCandidate) []epgMatchCandidate {
	streamNorm := normalizeMatchName(streamName)
	if streamNorm == "" {
		return []epgMatchCandidate{}
	}
	cands := make([]epgMatchCandidate, 0, len(channels))
	for _, ch := range channels {
		nameNorm := normalizeMatchName(ch.DisplayName)
		if nameNorm == "" {
			nameNorm = normalizeMatchName(ch.TVGID)
		}
		score := scoreMatch(streamNorm, nameNorm)
		if score <= 0 {
			continue
		}
		cands = append(cands, epgMatchCandidate{
			TVGID:       ch.TVGID,
			DisplayName: ch.DisplayName,
			Score:       score,
		})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Score == cands[j].Score {
			return cands[i].DisplayName < cands[j].DisplayName
		}
		return cands[i].Score > cands[j].Score
	})
	if len(cands) > 5 {
		cands = cands[:5]
	}
	return cands
}

func normalizeMatchName(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "" {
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
	lower = replacer.Replace(lower)
	// Canonicalize common broadcaster aliases before token scoring.
	lower = regexp.MustCompile(`(?i)\bpro\s*tv\b`).ReplaceAllString(lower, " protv ")
	lower = regexp.MustCompile(`(?i)\bpro\s*7\b`).ReplaceAllString(lower, " prosieben ")
	lower = regexp.MustCompile(`(?i)\bpro\s*sieben\b`).ReplaceAllString(lower, " prosieben ")
	lower = regexp.MustCompile(`(?i)\bsat\s*1\b`).ReplaceAllString(lower, " sat1 ")
	lower = regexp.MustCompile(`(?i)\bkabel\s*1\b`).ReplaceAllString(lower, " kabel1 ")
	lower = regexp.MustCompile(`(?i)\brtl\s*2\b`).ReplaceAllString(lower, " rtl2 ")
	// Drop common technical/presentation noise from channel names.
	lower = regexp.MustCompile(`(?i)\b\d{3,4}\s*x\s*\d{3,4}\b`).ReplaceAllString(lower, " ")
	lower = regexp.MustCompile(`(?i)\b(hevc|h265|x265|x264|h264|hdr|dv|dolby|fps)\b`).ReplaceAllString(lower, " ")
	lower = regexp.MustCompile(`(?i)\b(uhd|fhd|fullhd|hd|sd|4k|2160p|1080p|720p|576p|480p)\b`).ReplaceAllString(lower, " ")
	var b strings.Builder
	space := false
	for _, r := range lower {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
			space = false
			continue
		}
		if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

func tokenWeight(token string) float64 {
	t := strings.TrimSpace(strings.ToLower(token))
	if t == "" {
		return 0
	}
	noise := map[string]bool{
		"de": true, "en": true, "ro": true, "us": true, "uk": true, "it": true,
		"sd": true, "hd": true, "fhd": true, "uhd": true, "4k": true,
		"tv": true, "vip": true, "int": true, "international": true,
		"maxx": true, "max": true, "plus": true,
	}
	if noise[t] {
		return 0
	}
	allDigits := true
	for _, r := range t {
		if !unicode.IsDigit(r) {
			allDigits = false
			break
		}
	}
	if allDigits {
		if len(t) <= 1 {
			return 0.1
		}
		return 0.25
	}
	return 1
}

func weightedTokenJaccard(leftTokens []string, rightTokens []string) float64 {
	left := map[string]float64{}
	right := map[string]float64{}
	for _, token := range leftTokens {
		w := tokenWeight(token)
		if w <= 0 {
			continue
		}
		if w > left[token] {
			left[token] = w
		}
	}
	for _, token := range rightTokens {
		w := tokenWeight(token)
		if w <= 0 {
			continue
		}
		if w > right[token] {
			right[token] = w
		}
	}
	if len(left) == 0 || len(right) == 0 {
		return 0
	}
	union := map[string]bool{}
	for t := range left {
		union[t] = true
	}
	for t := range right {
		union[t] = true
	}
	interWeight := 0.0
	unionWeight := 0.0
	for t := range union {
		lw := left[t]
		rw := right[t]
		if lw > 0 && rw > 0 {
			if lw < rw {
				interWeight += lw
			} else {
				interWeight += rw
			}
		}
		if lw > rw {
			unionWeight += lw
		} else {
			unionWeight += rw
		}
	}
	if unionWeight <= 0 {
		return 0
	}
	return interWeight / unionWeight
}

func hasCoreTokenOverlap(leftTokens []string, rightTokens []string) bool {
	leftSet := map[string]bool{}
	for _, t := range leftTokens {
		if tokenWeight(t) < 1 || len(t) < 4 {
			continue
		}
		leftSet[t] = true
	}
	if len(leftSet) == 0 {
		return false
	}
	for _, t := range rightTokens {
		if tokenWeight(t) < 1 || len(t) < 4 {
			continue
		}
		if leftSet[t] {
			return true
		}
	}
	return false
}

func scoreMatch(left string, right string) int {
	if left == "" || right == "" {
		return 0
	}
	if left == right {
		return 100
	}
	leftTokens := strings.Fields(left)
	rightTokens := strings.Fields(right)
	tokenScore := int(weightedTokenJaccard(leftTokens, rightTokens) * 100.0)
	dist := levenshteinDistance(left, right)
	maxLen := len([]rune(left))
	if r := len([]rune(right)); r > maxLen {
		maxLen = r
	}
	levScore := 0
	if maxLen > 0 {
		levScore = int((1.0 - float64(dist)/float64(maxLen)) * 100.0)
	}
	score := int(float64(tokenScore)*0.72 + float64(levScore)*0.28)
	if strings.Contains(left, right) || strings.Contains(right, left) {
		if score < 82 {
			score = 82
		}
	}
	if hasCoreTokenOverlap(leftTokens, rightTokens) {
		score += 12
	} else {
		score -= 12
	}
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	return score
}

func levenshteinDistance(a string, b string) int {
	ar := []rune(a)
	br := []rune(b)
	if len(ar) == 0 {
		return len(br)
	}
	if len(br) == 0 {
		return len(ar)
	}
	prev := make([]int, len(br)+1)
	curr := make([]int, len(br)+1)
	for j := 0; j <= len(br); j++ {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		curr[0] = i
		for j := 1; j <= len(br); j++ {
			cost := 0
			if ar[i-1] != br[j-1] {
				cost = 1
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			curr[j] = del
			if ins < curr[j] {
				curr[j] = ins
			}
			if sub < curr[j] {
				curr[j] = sub
			}
		}
		copy(prev, curr)
	}
	return prev[len(br)]
}

func (s *Server) handleAdminToolsEPGMatchApply(w http.ResponseWriter, r *http.Request) {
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
		SourceID int64 `json:"source_id"`
		Items    []struct {
			StreamID int64  `json:"stream_id"`
			EPGID    string `json:"epg_id"`
			Selected bool   `json:"selected"`
		} `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.SourceID < 0 {
		http.Error(w, "invalid source_id", http.StatusBadRequest)
		return
	}
	channels, err := s.listEPGChannelsForMatchSource(r.Context(), req.SourceID)
	if err != nil {
		http.Error(w, "failed to read epg channels", http.StatusInternalServerError)
		return
	}
	validEPG := map[string]bool{}
	for _, ch := range channels {
		validEPG[strings.TrimSpace(ch.TVGID)] = true
	}
	updates := map[int64]string{}
	for _, row := range req.Items {
		if !row.Selected || row.StreamID <= 0 {
			continue
		}
		epgID := strings.TrimSpace(row.EPGID)
		if epgID == "" || !validEPG[epgID] {
			continue
		}
		updates[row.StreamID] = epgID
	}
	updated, err := s.repo.BulkUpdateStreamsEPGID(r.Context(), updates)
	if err != nil {
		http.Error(w, "failed to update stream epg ids", http.StatusInternalServerError)
		return
	}
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "EPG_MATCH_APPLY", "stream", "", clientIP(r), r.UserAgent(), map[string]any{
		"source_id": req.SourceID,
		"updated":   updated,
	})
	writeJSON(w, http.StatusOK, map[string]any{"updated": updated})
}

func (s *Server) listEPGChannelsForMatchSource(ctx context.Context, sourceID int64) ([]storage.EPGChannel, error) {
	// source_id=0 means "all imported sources" in the Smart Matching UI.
	if sourceID > 0 {
		return s.repo.ListEPGChannelsBySource(ctx, sourceID)
	}
	sources, err := s.repo.ListEPGSources(ctx)
	if err != nil {
		return nil, err
	}
	all := make([]storage.EPGChannel, 0, 2048)
	seenTVG := map[string]bool{}
	for _, src := range sources {
		channels, chErr := s.repo.ListEPGChannelsBySource(ctx, src.ID)
		if chErr != nil {
			return nil, chErr
		}
		for _, ch := range channels {
			tvgID := strings.TrimSpace(ch.TVGID)
			if tvgID == "" || seenTVG[tvgID] {
				continue
			}
			seenTVG[tvgID] = true
			all = append(all, ch)
		}
	}
	return all, nil
}

func (s *Server) runEPGImportScheduler() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	s.runEPGImportSchedulerPass(context.Background())
	for range ticker.C {
		s.runEPGImportSchedulerPass(context.Background())
	}
}

func (s *Server) runEPGImportSchedulerPass(ctx context.Context) {
	sources, err := s.repo.ListEPGSources(ctx)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, source := range sources {
		if !source.Enabled {
			continue
		}
		if !shouldRunScheduledEPGNow(source.ScheduleTimes, source.LastRunAt, now) {
			continue
		}
		if err := s.triggerEPGImport(source.ID, "scheduled"); err != nil {
			log.Printf("epg scheduler: source=%d skip: %v", source.ID, err)
		}
	}
}

func shouldRunScheduledEPGNow(schedule string, lastRun *time.Time, now time.Time) bool {
	schedule = normalizeScheduleTimes(schedule)
	if schedule == "" {
		return false
	}
	parts := strings.Split(schedule, ",")
	for _, part := range parts {
		if len(part) != 5 {
			continue
		}
		h, err1 := strconv.Atoi(part[0:2])
		m, err2 := strconv.Atoi(part[3:5])
		if err1 != nil || err2 != nil {
			continue
		}
		if now.Hour() != h || now.Minute() != m {
			continue
		}
		if lastRun == nil {
			return true
		}
		last := lastRun.UTC()
		if last.Year() == now.Year() && last.YearDay() == now.YearDay() && last.Hour() == h && last.Minute() == m {
			return false
		}
		return true
	}
	return false
}

func (s *Server) triggerEPGImport(sourceID int64, triggerType string) error {
	if sourceID <= 0 {
		return fmt.Errorf("invalid source id")
	}
	s.epgMu.Lock()
	if s.epgRunning[sourceID] {
		s.epgMu.Unlock()
		return fmt.Errorf("source already running")
	}
	s.epgRunning[sourceID] = true
	s.epgMu.Unlock()
	go func() {
		defer func() {
			s.epgMu.Lock()
			delete(s.epgRunning, sourceID)
			s.epgMu.Unlock()
		}()
		s.runEPGImportJob(sourceID, triggerType)
	}()
	return nil
}

func (s *Server) runEPGImportJob(sourceID int64, triggerType string) {
	ctx := context.Background()
	source, err := s.repo.GetEPGSourceByID(ctx, sourceID)
	if err != nil {
		return
	}
	runID, err := s.repo.StartEPGImportRun(ctx, sourceID, triggerType)
	if err != nil {
		return
	}
	done := func(status string, msg string, channels int, programmes int) {
		_ = s.repo.FinishEPGImportRun(ctx, runID, sourceID, status, msg, channels, programmes)
	}
	xmlRaw, err := fetchEPGSourceXML(ctx, source.SourceURL, source.FetchTimeoutSec)
	if err != nil {
		done("error", err.Error(), 0, 0)
		return
	}
	channels, programmes, err := parseXMLTVContent(strings.NewReader(xmlRaw))
	if err != nil {
		done("error", err.Error(), 0, 0)
		return
	}
	insertedChannels, insertedProgrammes, err := s.repo.ReplaceEPGSourceData(ctx, sourceID, channels, programmes)
	if err != nil {
		done("error", err.Error(), 0, 0)
		return
	}
	done("ok", "import completed", insertedChannels, insertedProgrammes)
}

func fetchEPGSourceXML(ctx context.Context, sourceURL string, timeoutSec int) (string, error) {
	if timeoutSec <= 0 || timeoutSec > 300 {
		timeoutSec = 30
	}
	parsed, err := neturl.Parse(strings.TrimSpace(sourceURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid source url")
	}
	client := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "kalyx-epg-importer/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to fetch source")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("source returned status %d", resp.StatusCode)
	}
	var reader io.Reader = io.LimitReader(resp.Body, 80*1024*1024)
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Encoding")), "gzip") || strings.HasSuffix(strings.ToLower(parsed.Path), ".gz") {
		gr, err := gzip.NewReader(reader)
		if err != nil {
			return "", fmt.Errorf("failed to decode gzip xml")
		}
		defer gr.Close()
		reader = gr
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		return "", fmt.Errorf("failed to read xml content")
	}
	return string(raw), nil
}

func parseXMLTVContent(reader io.Reader) ([]storage.EPGChannel, []storage.EPGProgrammeInput, error) {
	decoder := xml.NewDecoder(reader)
	channelsByID := map[string]storage.EPGChannel{}
	programmes := make([]storage.EPGProgrammeInput, 0, 4096)
	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("xml parse error: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "channel":
			var node xmltvChannelNode
			if err := decoder.DecodeElement(&node, &start); err != nil {
				return nil, nil, fmt.Errorf("xml channel decode error: %w", err)
			}
			tvgID := strings.TrimSpace(node.ID)
			if tvgID == "" {
				continue
			}
			displayName := ""
			for _, n := range node.DisplayName {
				if strings.TrimSpace(n.Value) != "" {
					displayName = strings.TrimSpace(n.Value)
					break
				}
			}
			if displayName == "" {
				displayName = tvgID
			}
			channelsByID[tvgID] = storage.EPGChannel{
				TVGID:          tvgID,
				DisplayName:    displayName,
				NormalizedName: normalizeMatchName(displayName),
				IconURL:        strings.TrimSpace(node.Icon.Src),
			}
		case "programme":
			var node xmltvProgrammeNode
			if err := decoder.DecodeElement(&node, &start); err != nil {
				return nil, nil, fmt.Errorf("xml programme decode error: %w", err)
			}
			tvgID := strings.TrimSpace(node.Channel)
			if tvgID == "" {
				continue
			}
			startAt, err := parseXMLTVDateTime(node.StartRaw)
			if err != nil {
				continue
			}
			stopAt, err := parseXMLTVDateTime(node.StopRaw)
			if err != nil {
				continue
			}
			title := firstXMLValue(node.Title)
			description := firstXMLValue(node.Desc)
			category := firstXMLValue(node.Category)
			programmes = append(programmes, storage.EPGProgrammeInput{
				TVGID:       tvgID,
				Title:       title,
				Description: description,
				Category:    category,
				StartAt:     startAt.UTC(),
				StopAt:      stopAt.UTC(),
			})
			if _, ok := channelsByID[tvgID]; !ok {
				fallback := tvgID
				channelsByID[tvgID] = storage.EPGChannel{
					TVGID:          tvgID,
					DisplayName:    fallback,
					NormalizedName: normalizeMatchName(fallback),
				}
			}
		}
	}
	channels := make([]storage.EPGChannel, 0, len(channelsByID))
	for _, ch := range channelsByID {
		channels = append(channels, ch)
	}
	sort.SliceStable(channels, func(i, j int) bool { return channels[i].TVGID < channels[j].TVGID })
	return channels, programmes, nil
}

func parseXMLTVDateTime(raw string) (time.Time, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return time.Time{}, fmt.Errorf("empty datetime")
	}
	layouts := []string{
		"20060102150405 -0700",
		"200601021504 -0700",
		"20060102150405",
		"200601021504",
	}
	for _, layout := range layouts {
		t, err := time.Parse(layout, v)
		if err == nil {
			return t.UTC(), nil
		}
	}
	if len(v) >= 14 {
		main := v[:14]
		t, err := time.Parse("20060102150405", main)
		if err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid datetime: %s", raw)
}

func firstXMLValue(items []xmltvNameNode) string {
	for _, it := range items {
		if strings.TrimSpace(it.Value) != "" {
			return strings.TrimSpace(it.Value)
		}
	}
	return ""
}

func (s *Server) renderXMLTVFromDB(w http.ResponseWriter, r *http.Request) {
	lineID := int64(0)
	username := strings.TrimSpace(r.URL.Query().Get("username"))
	password := strings.TrimSpace(r.URL.Query().Get("password"))
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key != "" {
		ip := clientIP(r)
		geo := s.lookupGeoIPInfo(ip)
		line, err := s.repo.ValidatePlaylistKey(r.Context(), key, ip, geo.Country, geo.City, geo.ISP, "xmltv:key", r.UserAgent(), geo.ASN)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		lineID = line.ID
	} else if username != "" && password != "" {
		ip := clientIP(r)
		line, _, _, err := s.getOrValidateXtreamLine(r.Context(), username, password, ip, "", r.UserAgent(), "xmltv")
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		lineID = line.ID
	}
	streams, err := s.repo.ListXMLTVChannelsByLine(r.Context(), lineID)
	if err != nil {
		http.Error(w, "failed to load channels", http.StatusInternalServerError)
		return
	}
	settings, err := s.repo.GetEPGSettings(r.Context())
	if err != nil {
		// Fail-open with neutral shift if settings can't be read.
		settings.XMLTVShiftHours = 0
	}
	shift := time.Duration(settings.XMLTVShiftHours) * time.Hour
	absShift := shift
	if absShift < 0 {
		absShift = -absShift
	}
	type channelRow struct {
		Name string
		Logo string
	}
	channelMap := map[string]channelRow{}
	tvgIDs := make([]string, 0)
	for _, ch := range streams {
		tvgID := strings.TrimSpace(ch.EPGID)
		if tvgID == "" {
			continue
		}
		if _, ok := channelMap[tvgID]; !ok {
			channelMap[tvgID] = channelRow{
				Name: strings.TrimSpace(ch.Name),
				Logo: strings.TrimSpace(ch.LogoURL),
			}
			tvgIDs = append(tvgIDs, tvgID)
		}
	}
	now := time.Now().UTC()
	programmes, err := s.repo.ListProgrammesByTVGIDs(r.Context(), tvgIDs, now.Add(-6*time.Hour-absShift), now.Add(72*time.Hour+absShift))
	if err != nil {
		http.Error(w, "failed to load programmes", http.StatusInternalServerError)
		return
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	b.WriteString(fmt.Sprintf(`<!-- kalyx_xmltv_shift_hours=%d -->`, settings.XMLTVShiftHours))
	b.WriteString(`<tv generator-info-name="kalyx">`)
	sort.Strings(tvgIDs)
	for _, tvgID := range tvgIDs {
		ch := channelMap[tvgID]
		display := ch.Name
		if strings.TrimSpace(display) == "" {
			display = tvgID
		}
		b.WriteString(`<channel id="`)
		b.WriteString(escapeXMLAttr(tvgID))
		b.WriteString(`">`)
		b.WriteString(`<display-name>`)
		b.WriteString(escapeXMLText(display))
		b.WriteString(`</display-name>`)
		if strings.TrimSpace(ch.Logo) != "" {
			b.WriteString(`<icon src="`)
			b.WriteString(escapeXMLAttr(ch.Logo))
			b.WriteString(`"/>`)
		}
		b.WriteString(`</channel>`)
	}
	for _, pr := range programmes {
		b.WriteString(`<programme start="`)
		b.WriteString(formatXMLTVDateTimeWithShift(pr.StartAt, settings.XMLTVShiftHours))
		b.WriteString(`" stop="`)
		b.WriteString(formatXMLTVDateTimeWithShift(pr.StopAt, settings.XMLTVShiftHours))
		b.WriteString(`" channel="`)
		b.WriteString(escapeXMLAttr(pr.TVGID))
		b.WriteString(`">`)
		b.WriteString(`<title>`)
		b.WriteString(escapeXMLText(pr.Title))
		b.WriteString(`</title>`)
		if strings.TrimSpace(pr.Description) != "" {
			b.WriteString(`<desc>`)
			b.WriteString(escapeXMLText(pr.Description))
			b.WriteString(`</desc>`)
		}
		if strings.TrimSpace(pr.Category) != "" {
			b.WriteString(`<category>`)
			b.WriteString(escapeXMLText(pr.Category))
			b.WriteString(`</category>`)
		}
		b.WriteString(`</programme>`)
	}
	b.WriteString(`</tv>`)
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("X-Kalyx-EPG-Shift-Hours", strconv.Itoa(settings.XMLTVShiftHours))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

func formatXMLTVDateTimeWithShift(t time.Time, shiftHours int) string {
	shift := time.Duration(shiftHours) * time.Hour
	loc := time.FixedZone("kalyx-epg-shift", shiftHours*3600)
	// Keep wall-clock values stable while changing XMLTV timezone offset.
	// Example shift +1: 02:00 +0000 -> 02:00 +0100
	return t.Add(-shift).In(loc).Format("20060102150405 -0700")
}

func escapeXMLText(v string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(strings.TrimSpace(v))
}

func escapeXMLAttr(v string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", `'`, "&apos;").Replace(strings.TrimSpace(v))
}
