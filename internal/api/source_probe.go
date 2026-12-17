package api

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"kalyx/internal/storage"
)

func (s *Server) ingestSourceProbes(ctx context.Context, raw any) {
	if s == nil || s.repo == nil || raw == nil {
		return
	}
	rawBytes, err := json.Marshal(raw)
	if err != nil || len(rawBytes) == 0 {
		return
	}
	var rows []struct {
		SourceID  int64  `json:"source_id"`
		StreamID  int64  `json:"stream_id"`
		Status    string `json:"status"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		Error     string `json:"error"`
		CheckedAt string `json:"checked_at"`
	}
	if err := json.Unmarshal(rawBytes, &rows); err != nil {
		log.Printf("warning: source probe payload decode failed err=%v", err)
		return
	}
	if len(rows) > 1000 {
		rows = rows[:1000]
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		checkedAt := time.Time{}
		if rawTime := strings.TrimSpace(row.CheckedAt); rawTime != "" {
			if parsed, parseErr := time.Parse(time.RFC3339, rawTime); parseErr == nil {
				checkedAt = parsed.UTC()
			}
		}
		if err := s.repo.UpsertStreamSourceProbe(ctx, storage.StreamSourceProbeInput{
			SourceID:  row.SourceID,
			StreamID:  row.StreamID,
			Status:    row.Status,
			Width:     row.Width,
			Height:    row.Height,
			Error:     row.Error,
			CheckedAt: checkedAt,
		}); err != nil && ctx.Err() == nil {
			log.Printf("warning: source probe upsert failed source_id=%d stream_id=%d err=%v", row.SourceID, row.StreamID, err)
		}
	}
}
