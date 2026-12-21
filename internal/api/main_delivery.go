package api

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"strings"

	"kalyx/internal/storage"
)

func isMainDeliveryNode(node storage.LBNode) bool {
	if strings.EqualFold(strings.TrimSpace(node.Name), storage.MainDeliveryNodeName) {
		return true
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(node.Metadata)), &meta); err != nil {
		return false
	}
	switch v := meta["is_main_delivery"].(type) {
	case bool:
		return v
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		return s == "true" || s == "1" || s == "t" || s == "yes"
	default:
		return false
	}
}

func (s *Server) EnsureMainDeliveryNode(ctx context.Context) error {
	if s == nil || s.repo == nil {
		return nil
	}
	publicDomain := strings.TrimSpace(s.cfg.PublicDomain)
	publicIP := strings.TrimSpace(s.cfg.LBPublicIP)
	if publicDomain != "" {
		if resolved := strings.TrimSpace(resolveHostIPv4(publicDomain)); resolved != "" {
			publicIP = resolved
		}
	}
	if publicIP == "" || net.ParseIP(publicIP) == nil {
		publicIP = "127.0.0.1"
	}
	httpEnabled := strings.TrimSpace(s.cfg.StreamHTTPBind) == "" || strings.TrimSpace(s.cfg.StreamHTTPBind) == "0.0.0.0"
	httpsEnabled := s.cfg.EnableSSL && (strings.TrimSpace(s.cfg.StreamHTTPSBind) == "" || strings.TrimSpace(s.cfg.StreamHTTPSBind) == "0.0.0.0")
	meta := map[string]any{
		"is_main_delivery":     true,
		"streams_on_demand":    false,
		"public_domain":        publicDomain,
		"enable_ssl":           s.cfg.EnableSSL,
		"stream_http_port":     strings.TrimSpace(s.cfg.StreamHTTPPort),
		"stream_https_port":    strings.TrimSpace(s.cfg.StreamHTTPSPort),
		"stream_http_enabled":  httpEnabled,
		"stream_https_enabled": httpsEnabled,
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	node, err := s.repo.EnsureMainDeliveryNode(ctx, publicIP, string(raw))
	if err != nil {
		return err
	}
	log.Printf("main delivery node ready id=%d name=%s public_ip=%s domain=%s", node.ID, node.Name, node.PublicIP, publicDomain)
	return nil
}

func (s *Server) isMainDeliveryNodeID(ctx context.Context, id int64) bool {
	if s == nil || s.repo == nil || id <= 0 {
		return false
	}
	node, err := s.repo.GetLBNodeByID(ctx, id)
	return err == nil && isMainDeliveryNode(node)
}

func (s *Server) normalizeDNSLBNodeID(ctx context.Context, lbNodeID *int64) *int64 {
	if lbNodeID == nil || *lbNodeID <= 0 {
		return lbNodeID
	}
	if s.isMainDeliveryNodeID(ctx, *lbNodeID) {
		return nil
	}
	return lbNodeID
}

func (s *Server) dnsEntryIsMainScope(ctx context.Context, entry storage.DNSEntry) bool {
	if entry.ProxyNodeID != nil && *entry.ProxyNodeID > 0 {
		return false
	}
	if entry.LBNodeID == nil || *entry.LBNodeID <= 0 {
		return true
	}
	return s.isMainDeliveryNodeID(ctx, *entry.LBNodeID)
}

func (s *Server) adoptMainDeliveryDNSEntry(ctx context.Context, entry storage.DNSEntry) storage.DNSEntry {
	if entry.ID <= 0 || entry.LBNodeID == nil || *entry.LBNodeID <= 0 {
		return entry
	}
	if !s.isMainDeliveryNodeID(ctx, *entry.LBNodeID) {
		return entry
	}
	if s.repo != nil {
		_ = s.repo.ClearDNSEntryLBNode(ctx, entry.ID)
	}
	entry.LBNodeID = nil
	entry.LBNodeName = ""
	return entry
}

func (s *Server) mainDeliveryNodeID(ctx context.Context) int64 {
	if s == nil || s.repo == nil {
		return 0
	}
	node, err := s.repo.GetMainDeliveryNode(ctx)
	if err != nil {
		return 0
	}
	return node.ID
}

func (s *Server) defaultStreamNodesForMain(ctx context.Context, nodes []storage.StreamNode) []storage.StreamNode {
	if len(nodes) > 0 {
		return nodes
	}
	nodeID := s.mainDeliveryNodeID(ctx)
	if nodeID <= 0 {
		return nodes
	}
	return []storage.StreamNode{{
		NodeID:    nodeID,
		Role:      "primary",
		IsEnabled: true,
	}}
}
