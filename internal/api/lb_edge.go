package api

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/storage"
)

func (s *Server) runLBLiveMirrorScheduler() {
	ticker := time.NewTicker(45 * time.Second)
	defer ticker.Stop()
	s.syncLBLiveMirrors(context.Background())
	for range ticker.C {
		s.syncLBLiveMirrors(context.Background())
	}
}

func (s *Server) lbStreamsOnDemand(ctx context.Context, lbNodeID int64) bool {
	if lbNodeID <= 0 {
		return false
	}
	node, err := s.repo.GetLBNodeByID(ctx, lbNodeID)
	if err != nil {
		return false
	}
	return parseServerMetadata(node.Metadata).StreamsOnDemand
}

func (s *Server) syncLBLiveMirrors(ctx context.Context) {
	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		return
	}
	for _, node := range nodes {
		md := parseServerMetadata(node.Metadata)
		if !md.MirrorLive {
			continue
		}
		if _, syncErr := s.mirrorLiveStreamsOntoLB(ctx, node.ID, md.MirrorBouquetIDs); syncErr != nil {
			log.Printf("warning: lb live mirror failed lb_id=%d err=%v", node.ID, syncErr)
		}
	}
}

func (s *Server) mirrorLiveStreamsOntoLB(ctx context.Context, lbNodeID int64, bouquetIDs []int64) (int, error) {
	if lbNodeID <= 0 {
		return 0, fmt.Errorf("invalid lb id")
	}
	streams, err := s.repo.ListStreams(ctx, false)
	if err != nil {
		return 0, err
	}
	allowedBouquets := map[int64]bool{}
	for _, id := range bouquetIDs {
		if id > 0 {
			allowedBouquets[id] = true
		}
	}
	added := 0
	for _, stream := range streams {
		streamType := strings.ToLower(strings.TrimSpace(stream.StreamType))
		if streamType != "live" && streamType != "radio" {
			continue
		}
		if len(allowedBouquets) > 0 && !allowedBouquets[stream.BouquetID] {
			continue
		}
		changed, mirrorErr := s.ensureStreamMirroredOnLB(ctx, stream.ID, lbNodeID)
		if mirrorErr != nil {
			log.Printf("warning: mirror stream failed stream_id=%d lb_id=%d err=%v", stream.ID, lbNodeID, mirrorErr)
			continue
		}
		if changed {
			added++
		}
	}
	return added, nil
}

func (s *Server) ensureStreamMirroredOnLB(ctx context.Context, streamID, lbNodeID int64) (bool, error) {
	if streamID <= 0 || lbNodeID <= 0 {
		return false, fmt.Errorf("invalid stream or lb id")
	}
	nodes, err := s.repo.ListStreamNodes(ctx, streamID)
	if err != nil {
		return false, err
	}
	alreadyPrimary := false
	alreadyAssigned := false
	for _, node := range nodes {
		if node.NodeID != lbNodeID || !node.IsEnabled {
			continue
		}
		alreadyAssigned = true
		if strings.EqualFold(strings.TrimSpace(node.Role), "primary") {
			alreadyPrimary = true
		}
	}
	if alreadyPrimary {
		return false, nil
	}
	sourceLBNodeID := s.resolveSourceLBNodeForStream(ctx, streamID, lbNodeID)
	if sourceLBNodeID <= 0 {
		return false, nil
	}
	changed := false
	if !alreadyAssigned {
		next := append([]storage.StreamNode{}, nodes...)
		next = append(next, storage.StreamNode{
			StreamID:  streamID,
			NodeID:    lbNodeID,
			Role:      "backup",
			IsEnabled: true,
		})
		if err := s.repo.ReplaceStreamNodes(ctx, streamID, next); err != nil {
			return false, err
		}
		changed = true
	}
	if _, hasOverride, ovErr := s.repo.GetActiveStreamNodeSourceOverride(ctx, streamID, lbNodeID); ovErr != nil {
		return changed, ovErr
	} else if !hasOverride {
		templateURL := "https://{lb_host}/cluster-live/{stream_id}/index.m3u8?internal_token={internal_token}"
		templateURL = strings.ReplaceAll(templateURL, "{stream_id}", strconv.FormatInt(streamID, 10))
		templateURL = strings.ReplaceAll(templateURL, "{internal_token}", url.QueryEscape(strings.TrimSpace(s.cfg.InternalAPIToken)))
		if sourceLBHost := s.resolveLBRelayHostByID(ctx, sourceLBNodeID); sourceLBHost != "" {
			templateURL = strings.ReplaceAll(templateURL, "{lb_host}", sourceLBHost)
		}
		templateURL = addSourceLBIDMarker(strings.TrimSpace(templateURL), sourceLBNodeID)
		if strings.TrimSpace(templateURL) != "" {
			if err := s.repo.UpsertStreamNodeSourceOverride(ctx, streamID, lbNodeID, templateURL, "https", true); err != nil {
				return changed, err
			}
			changed = true
		}
	}
	return changed, nil
}

func parseMirrorBouquetIDs(raw any) []int64 {
	out := make([]int64, 0)
	seen := map[int64]bool{}
	add := func(id int64) {
		if id <= 0 || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	switch v := raw.(type) {
	case []any:
		for _, item := range v {
			if n, ok := numberFromAny(item); ok {
				add(int64(n))
			}
		}
	case []int64:
		for _, id := range v {
			add(id)
		}
	case string:
		for _, part := range strings.FieldsFunc(v, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == ';'
		}) {
			id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
			if err == nil {
				add(id)
			}
		}
	}
	return out
}
