package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func (s *Server) handleTimeshiftRedirect(w http.ResponseWriter, r *http.Request) {
	// Xtream: /timeshift/{user}/{pass}/{duration_min}/{start}/{stream_id}[.ts|.m3u8]
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 6 {
		http.Error(w, "invalid timeshift path", http.StatusBadRequest)
		return
	}
	username := strings.TrimSpace(parts[1])
	password := strings.TrimSpace(parts[2])
	durationMin, _ := strconv.Atoi(strings.TrimSpace(parts[3]))
	startRaw := strings.TrimSpace(parts[4])
	streamPart := strings.TrimSpace(parts[5])
	streamPart = strings.TrimSuffix(streamPart, ".ts")
	streamPart = strings.TrimSuffix(streamPart, ".m3u8")
	if username == "" || password == "" || streamPart == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ip := clientIP(r)
	line, _, _, err := s.getOrValidateXtreamLine(r.Context(), username, password, ip, "", r.UserAgent(), "playback:timeshift")
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	streamID, _ := strconv.ParseInt(streamPart, 10, 64)
	settings, err := s.repo.GetStreamSettings(r.Context(), streamID)
	if err != nil || !settings.ArchiveEnabled {
		http.Error(w, "archive unavailable", http.StatusNotFound)
		return
	}
	startUnix := parseXtreamTimeshiftStart(startRaw)
	if durationMin <= 0 {
		durationMin = 60
	}
	durationSec := durationMin * 60
	target := ""
	if settings.ArchiveNodeID != nil && *settings.ArchiveNodeID > 0 {
		target = strings.TrimSpace(s.resolveLBRelayHostByID(r.Context(), *settings.ArchiveNodeID))
	}
	if target == "" {
		targets, terr := s.getActiveDeliveryTargetsCached(r.Context())
		if terr == nil {
			geo := s.lookupGeoIPInfo(ip)
			target = strings.TrimSpace(s.resolveLiveRedirectTargetFallback(r.Context(), line.ID, streamPart, targets, geo.Country, requestPlaybackScheme(r)))
		}
	}
	if target == "" {
		http.Error(w, "archive route unavailable", http.StatusServiceUnavailable)
		return
	}
	s.recordLineServedByPlaybackTarget(line.ID, target)
	token, err := s.issueLeasePlaybackToken(r.Context(), jwt.MapClaims{"archive": 1}, line.ID, streamPart, target, ip, r.UserAgent())
	if err != nil {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	redirect := strings.TrimRight(target, "/") + "/archive/" + token + "/" + streamPart + "/" + strconv.FormatInt(startUnix, 10) + "/" + strconv.Itoa(durationSec) + ".m3u8"
	http.Redirect(w, r, redirect, http.StatusFound)
}

func parseXtreamTimeshiftStart(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 1_000_000 {
		return n
	}
	layouts := []string{
		"2006-01-02:15-04",
		"2006-01-02:15-04-05",
		"2006-01-02-15:04:05",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, raw, time.UTC); err == nil {
			return t.Unix()
		}
	}
	return time.Now().UTC().Add(-1 * time.Hour).Unix()
}

func (s *Server) desiredArchivePayloads(ctx context.Context, ctxLB int64) []map[string]any {
	if ctxLB <= 0 {
		return []map[string]any{}
	}
	ids, err := s.repo.ListArchiveStreamIDsByLBNodeID(ctx, ctxLB)
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		settings, settingsErr := s.repo.GetStreamSettings(ctx, id)
		sourceURL := ""
		sources, srcErr := s.repo.ListStreamSources(ctx, id)
		if srcErr == nil {
			for _, src := range sources {
				if src.IsActive && strings.TrimSpace(src.SourceURL) != "" {
					sourceURL = strings.TrimSpace(src.SourceURL)
					break
				}
			}
		}
		hours := 24
		if settingsErr == nil && settings.ArchiveHours > 0 {
			hours = settings.ArchiveHours
		}
		ua := ""
		ref := ""
		if settingsErr == nil {
			ua = strings.TrimSpace(settings.UserAgent)
			ref = strings.TrimSpace(settings.HTTPReferrer)
		}
		out = append(out, map[string]any{
			"id":            strconv.FormatInt(id, 10),
			"source_url":    sourceURL,
			"archive_hours": hours,
			"user_agent":    ua,
			"http_referrer": ref,
		})
	}
	return out
}
