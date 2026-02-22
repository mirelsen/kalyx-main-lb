package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/config"
	"kalyx/internal/security"
	"kalyx/internal/storage"
)

type Server struct {
	cfg  config.Config
	mux  *http.ServeMux
	repo *storage.Repository
}

type Role string

const (
	RoleAdmin       Role = "ADMIN"
	RoleReseller    Role = "RESELLER"
	RoleSubreseller Role = "SUBRESELLER"
)

type RequestUser struct {
	ID              int64 `json:"id"`
	Role            Role  `json:"role"`
	OwnerResellerID int64 `json:"owner_reseller_id"`
}

type contextKey string

const requestUserKey contextKey = "requestUser"

func NewServer(cfg config.Config, repo *storage.Repository) *Server {
	s := &Server{
		cfg:  cfg,
		mux:  http.NewServeMux(),
		repo: repo,
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return loggingMiddleware(s.mux)
}

func (s *Server) routes() {
	s.mux.HandleFunc("/healthz", s.handleHealthz)
	s.mux.HandleFunc("/metrics", s.handleMetrics)

	// Xtream-like compatibility endpoints (MVP placeholders).
	s.mux.HandleFunc("/player_api.php", s.handlePlayerAPI)
	s.mux.HandleFunc("/get.php", s.handleGetM3U)
	s.mux.HandleFunc("/xmltv.php", s.handleXMLTV)

	// Opaque playlist endpoint.
	s.mux.HandleFunc("/p/", s.handleOpaquePlaylist)
	s.mux.HandleFunc("/api/internal/nodes/heartbeat", s.handleInternalNodeHeartbeat)
	s.mux.Handle("/api/auth/me", s.authMiddleware(http.HandlerFunc(s.handleAuthMe)))

	// Admin/reseller protected placeholders.
	s.mux.Handle("/api/lines", s.authMiddleware(http.HandlerFunc(s.handleLines)))
	s.mux.Handle("/api/lines/", s.authMiddleware(http.HandlerFunc(s.handleLineByID)))
	s.mux.Handle("/api/admin/revocations", s.authMiddleware(http.HandlerFunc(s.handleAdminRevocations)))
	s.mux.Handle("/api/admin/migrations", s.authMiddleware(http.HandlerFunc(s.handleAdminMigrations)))
	s.mux.Handle("/api/admin/nodes", s.authMiddleware(http.HandlerFunc(s.handleAdminNodes)))
	s.mux.Handle("/api/admin/servers", s.authMiddleware(http.HandlerFunc(s.handleAdminServers)))
	s.mux.Handle("/api/admin/servers/ffmpeg/update", s.authMiddleware(http.HandlerFunc(s.handleAdminServerFFmpegUpdate)))
	s.mux.Handle("/api/admin/dns-pool", s.authMiddleware(http.HandlerFunc(s.handleAdminDNSPool)))
	s.mux.Handle("/api/admin/dns-pool/", s.authMiddleware(http.HandlerFunc(s.handleAdminDNSPoolByID)))
	s.mux.Handle("/api/admin/ip-pool", s.authMiddleware(http.HandlerFunc(s.handleAdminIPPool)))
	s.mux.Handle("/api/admin/ip-pool/", s.authMiddleware(http.HandlerFunc(s.handleAdminIPPoolByID)))
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"app":    "kalyx-api",
		"env":    s.cfg.Env,
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(
		"# HELP kalyx_up Service health status.\n" +
			"# TYPE kalyx_up gauge\n" +
			"kalyx_up 1\n",
	))
}

func (s *Server) handlePlayerAPI(w http.ResponseWriter, r *http.Request) {
	username := r.URL.Query().Get("username")
	password := r.URL.Query().Get("password")
	if username == "" || password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing username/password"})
		return
	}
	line, err := s.repo.ValidateLineCredentials(r.Context(), username, password)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid credentials"})
		return
	}

	expDate := ""
	if line.ExpiresAt != nil {
		expDate = strconv.FormatInt(line.ExpiresAt.Unix(), 10)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"user_info": map[string]any{
			"username":        line.Username,
			"auth":            1,
			"status":          "Active",
			"exp_date":        expDate,
			"is_trial":        "0",
			"active_cons":     "0",
			"max_connections": strconv.Itoa(line.MaxConnections),
		},
		"server_info": map[string]any{
			"url":             "kalyx.local",
			"port":            "80",
			"https_port":      "443",
			"server_protocol": "http",
			"time_now":        time.Now().Format(time.RFC3339),
		},
		"available_channels": []any{},
	})
}

func (s *Server) handleGetM3U(w http.ResponseWriter, r *http.Request) {
	username := r.URL.Query().Get("username")
	password := r.URL.Query().Get("password")
	if username == "" || password == "" {
		http.Error(w, "missing username/password", http.StatusBadRequest)
		return
	}
	line, err := s.repo.ValidateLineCredentials(r.Context(), username, password)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	targets, err := s.repo.ListActiveDeliveryTargets(r.Context())
	if err != nil {
		http.Error(w, "failed to resolve delivery targets", http.StatusInternalServerError)
		return
	}
	streamID := "1001"
	url, err := s.buildPlaybackURL(line, streamID, targets)
	if err != nil {
		http.Error(w, "failed to build playback url", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/x-mpegURL")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(
		"#EXTM3U\n" +
			"#EXTINF:-1 tvg-id=\"demo.live\" tvg-name=\"Kalyx Demo Live\",Kalyx Demo Live\n" +
			url + "\n",
	))
}

func (s *Server) handleXMLTV(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><tv></tv>`))
}

func (s *Server) handleOpaquePlaylist(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/p/")
	if key == "" {
		http.Error(w, "missing playlist key", http.StatusBadRequest)
		return
	}

	line, err := s.repo.ValidatePlaylistKey(r.Context(), key)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	targets, err := s.repo.ListActiveDeliveryTargets(r.Context())
	if err != nil {
		http.Error(w, "failed to resolve delivery targets", http.StatusInternalServerError)
		return
	}
	streamID := "1001"
	url, err := s.buildPlaybackURL(line, streamID, targets)
	if err != nil {
		http.Error(w, "failed to build playback url", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/x-mpegURL")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(
		"#EXTM3U\n" +
			"#EXTINF:-1 tvg-id=\"demo.live\" tvg-name=\"Kalyx Demo Live\",Kalyx Demo Live\n" +
			url + "\n",
	))
}

func (s *Server) handleInternalNodeHeartbeat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.validateInternalToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		Name          string `json:"name"`
		PublicIP      string `json:"public_ip"`
		Status        string `json:"status"`
		CapacityScore int    `json:"capacity_score"`
		Metadata      any    `json:"metadata"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	metadataJSON := `{"source":"lb-agent"}`
	if req.Metadata != nil {
		if b, err := json.Marshal(req.Metadata); err == nil && len(b) > 0 {
			metadataJSON = string(b)
		}
	}

	err := s.repo.UpsertLBHeartbeat(r.Context(), storage.HeartbeatInput{
		Name:          strings.TrimSpace(req.Name),
		PublicIP:      strings.TrimSpace(req.PublicIP),
		Status:        strings.ToUpper(strings.TrimSpace(req.Status)),
		CapacityScore: req.CapacityScore,
		Metadata:      metadataJSON,
	})
	if err != nil {
		http.Error(w, "failed to save heartbeat", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": map[string]any{
			"id":                user.ID,
			"role":              user.Role,
			"owner_reseller_id": user.OwnerResellerID,
		},
	})
}

func (s *Server) handleAdminRevocations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var req struct {
		JTI        string `json:"jti"`
		Token      string `json:"token"`
		TTLSeconds int    `json:"ttl_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.JTI) == "" && strings.TrimSpace(req.Token) == "" {
		http.Error(w, "jti or token is required", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(s.cfg.MainLBRevokeURL) == "" || strings.TrimSpace(s.cfg.InternalAPIToken) == "" {
		http.Error(w, "revocation bridge not configured", http.StatusServiceUnavailable)
		return
	}

	payload, err := json.Marshal(req)
	if err != nil {
		http.Error(w, "failed to encode payload", http.StatusInternalServerError)
		return
	}
	outReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, s.cfg.MainLBRevokeURL, bytes.NewBuffer(payload))
	if err != nil {
		http.Error(w, "failed to create request", http.StatusInternalServerError)
		return
	}
	outReq.Header.Set("Authorization", "Bearer "+s.cfg.InternalAPIToken)
	outReq.Header.Set("Content-Type", "application/json")

	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(outReq)
	if err != nil {
		http.Error(w, "lb revoke endpoint unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		http.Error(w, "lb revoke rejected request", http.StatusBadGateway)
		return
	}

	_ = s.repo.InsertAudit(
		r.Context(),
		user.ID,
		"REVOKE_PLAYBACK_TOKEN",
		"revocation",
		0,
		clientIP(r),
		r.UserAgent(),
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "revoked",
	})
}

func (s *Server) handleAdminMigrations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	items, err := s.repo.ListMigrationHistory(r.Context())
	if err != nil {
		http.Error(w, "failed to read migration history", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}

func (s *Server) handleAdminNodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	items, err := s.repo.ListLBNodes(r.Context())
	if err != nil {
		http.Error(w, "failed to list lb nodes", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}

type AdminServerItem struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Role            string `json:"role"`
	DNS             string `json:"dns"`
	PublicIP        string `json:"public_ip"`
	Status          string `json:"status"`
	CPUCores        int    `json:"cpu_cores"`
	CPUPercent      string `json:"cpu_percent"`
	RAMUsedMB       int    `json:"ram_used_mb"`
	RAMTotalMB      int    `json:"ram_total_mb"`
	DiskUsedGB      int    `json:"disk_used_gb"`
	DiskTotalGB     int    `json:"disk_total_gb"`
	SlotsUsed       int    `json:"slots_used"`
	SlotsFree       int    `json:"slots_free"`
	SlotsTotal      int    `json:"slots_total"`
	LastHeartbeatAt string `json:"last_heartbeat_at,omitempty"`
}

func (s *Server) handleAdminServers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	nodes, err := s.repo.ListLBNodes(r.Context())
	if err != nil {
		http.Error(w, "failed to list lb nodes", http.StatusInternalServerError)
		return
	}
	dnsEntries, err := s.repo.ListDNSEntries(r.Context())
	if err != nil {
		http.Error(w, "failed to list dns entries", http.StatusInternalServerError)
		return
	}
	capacity, err := s.repo.GetLineCapacityMetrics(r.Context())
	if err != nil {
		http.Error(w, "failed to read line capacity", http.StatusInternalServerError)
		return
	}

	dnsByNode := map[int64][]string{}
	for _, d := range dnsEntries {
		host := strings.TrimSpace(d.Hostname)
		if host == "" {
			continue
		}
		dnsByNode[d.LBNodeID] = append(dnsByNode[d.LBNodeID], host)
	}
	for id := range dnsByNode {
		sort.Strings(dnsByNode[id])
	}

	mainDNS := strings.TrimSpace(s.cfg.PublicDomain)
	if mainDNS == "" {
		mainDNS = strings.TrimSpace(r.Host)
	}
	mainIP := resolveHostIPv4(mainDNS)
	mainCores := runtime.NumCPU()
	mainCPUPercent := calculateCPUPercent(mainCores)
	mainRAMUsed, mainRAMTotal := readMemInfoMB()
	mainDiskUsed, mainDiskTotal := readDiskInfoGB("/")
	mainSlotsTotal := s.cfg.MainSlotsTotal
	if mainSlotsTotal <= 0 {
		mainSlotsTotal = capacity.SlotsTotal
	}
	mainSlotsUsed := capacity.SlotsUsed
	if mainSlotsUsed < 0 {
		mainSlotsUsed = 0
	}
	mainSlotsFree := mainSlotsTotal - mainSlotsUsed
	if mainSlotsFree < 0 {
		mainSlotsFree = 0
	}

	items := []AdminServerItem{
		{
			ID:              "main",
			Name:            "Main Server",
			Role:            "MAIN",
			DNS:             mainDNS,
			PublicIP:        mainIP,
			Status:          "ACTIVE",
			CPUCores:        mainCores,
			CPUPercent:      fmt.Sprintf("%.1f%%", mainCPUPercent),
			RAMUsedMB:       mainRAMUsed,
			RAMTotalMB:      mainRAMTotal,
			DiskUsedGB:      mainDiskUsed,
			DiskTotalGB:     mainDiskTotal,
			SlotsUsed:       mainSlotsUsed,
			SlotsFree:       mainSlotsFree,
			SlotsTotal:      mainSlotsTotal,
			LastHeartbeatAt: "local",
		},
	}

	for _, n := range nodes {
		md := parseServerMetadata(n.Metadata)
		dns := strings.Join(dnsByNode[n.ID], ", ")
		slotsTotal := md.SlotsTotal
		if slotsTotal <= 0 {
			slotsTotal = n.CapacityScore
		}
		if slotsTotal < 0 {
			slotsTotal = 0
		}
		slotsUsed := md.SlotsUsed
		if slotsUsed < 0 {
			slotsUsed = 0
		}
		slotsFree := md.SlotsFree
		if slotsFree < 0 && slotsTotal > 0 {
			slotsFree = slotsTotal - slotsUsed
		}
		if slotsFree < 0 {
			slotsFree = 0
		}
		items = append(items, AdminServerItem{
			ID:              fmt.Sprintf("lb:%d", n.ID),
			Name:            n.Name,
			Role:            "LB",
			DNS:             dns,
			PublicIP:        n.PublicIP,
			Status:          mapNodeStatus(n.Status),
			CPUCores:        md.CPUCores,
			CPUPercent:      md.CPUPercent,
			RAMUsedMB:       md.RAMUsedMB,
			RAMTotalMB:      md.RAMTotalMB,
			DiskUsedGB:      md.DiskUsedGB,
			DiskTotalGB:     md.DiskTotalGB,
			SlotsUsed:       slotsUsed,
			SlotsFree:       slotsFree,
			SlotsTotal:      slotsTotal,
			LastHeartbeatAt: n.LastHeartbeatAt,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}

func (s *Server) handleAdminServerFFmpegUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ServerID string `json:"server_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.TrimSpace(req.ServerID)
	if target == "" {
		target = "main"
	}
	command := "git pull && bash scripts/reconcile.sh"
	if strings.HasPrefix(target, "lb:") {
		command = "git pull && bash scripts/reconcile.sh"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "queued",
		"message": "Run the command on target server to apply ffmpeg binary update.",
		"command": command,
	})
}

func (s *Server) handleAdminDNSPool(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		items, err := s.repo.ListDNSEntries(r.Context())
		if err != nil {
			http.Error(w, "failed to list dns pool", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req struct {
			Hostname      string     `json:"hostname"`
			LBNodeID      int64      `json:"lb_node_id"`
			Weight        int        `json:"weight"`
			State         string     `json:"state"`
			CooldownUntil *time.Time `json:"cooldown_until"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		item, err := s.repo.CreateDNSEntry(r.Context(), storage.UpsertDNSEntryInput{
			Hostname:      strings.TrimSpace(req.Hostname),
			LBNodeID:      req.LBNodeID,
			Weight:        req.Weight,
			State:         strings.ToUpper(strings.TrimSpace(req.State)),
			CooldownUntil: req.CooldownUntil,
		})
		if err != nil {
			http.Error(w, "failed to create dns pool entry", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminDNSPoolByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	id, err := extractID(r.URL.Path, "/api/admin/dns-pool/")
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if r.Method != http.MethodPatch {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Hostname      string     `json:"hostname"`
		LBNodeID      int64      `json:"lb_node_id"`
		Weight        int        `json:"weight"`
		State         string     `json:"state"`
		CooldownUntil *time.Time `json:"cooldown_until"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	err = s.repo.UpdateDNSEntry(r.Context(), id, storage.UpsertDNSEntryInput{
		Hostname:      strings.TrimSpace(req.Hostname),
		LBNodeID:      req.LBNodeID,
		Weight:        req.Weight,
		State:         strings.ToUpper(strings.TrimSpace(req.State)),
		CooldownUntil: req.CooldownUntil,
	})
	if err != nil {
		http.Error(w, "failed to update dns pool entry", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "updated"})
}

func (s *Server) handleAdminIPPool(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		items, err := s.repo.ListIPPoolEntries(r.Context())
		if err != nil {
			http.Error(w, "failed to list ip pool", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req struct {
			Label         string     `json:"label"`
			IP            string     `json:"ip"`
			Port          int        `json:"port"`
			LBNodeID      *int64     `json:"lb_node_id"`
			Weight        int        `json:"weight"`
			State         string     `json:"state"`
			CooldownUntil *time.Time `json:"cooldown_until"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		item, err := s.repo.CreateIPPoolEntry(r.Context(), storage.UpsertIPPoolInput{
			Label:         strings.TrimSpace(req.Label),
			IP:            strings.TrimSpace(req.IP),
			Port:          req.Port,
			LBNodeID:      req.LBNodeID,
			Weight:        req.Weight,
			State:         strings.ToUpper(strings.TrimSpace(req.State)),
			CooldownUntil: req.CooldownUntil,
			Metadata:      `{"source":"admin_api"}`,
		})
		if err != nil {
			http.Error(w, "failed to create ip pool entry", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminIPPoolByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	id, err := extractID(r.URL.Path, "/api/admin/ip-pool/")
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if r.Method != http.MethodPatch {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Label         string     `json:"label"`
		IP            string     `json:"ip"`
		Port          int        `json:"port"`
		LBNodeID      *int64     `json:"lb_node_id"`
		Weight        int        `json:"weight"`
		State         string     `json:"state"`
		CooldownUntil *time.Time `json:"cooldown_until"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	err = s.repo.UpdateIPPoolEntry(r.Context(), id, storage.UpsertIPPoolInput{
		Label:         strings.TrimSpace(req.Label),
		IP:            strings.TrimSpace(req.IP),
		Port:          req.Port,
		LBNodeID:      req.LBNodeID,
		Weight:        req.Weight,
		State:         strings.ToUpper(strings.TrimSpace(req.State)),
		CooldownUntil: req.CooldownUntil,
		Metadata:      `{"source":"admin_api_patch"}`,
	})
	if err != nil {
		http.Error(w, "failed to update ip pool entry", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "updated"})
}

func (s *Server) handleLines(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	switch r.Method {
	case http.MethodGet:
		scope := ownerScope(user)
		lines, err := s.repo.ListLines(r.Context(), scope)
		if err != nil {
			http.Error(w, "failed to list lines", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"items": lines,
			"scope": map[string]any{
				"role":              user.Role,
				"owner_reseller_id": user.OwnerResellerID,
			},
		})
	case http.MethodPost:
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			OwnerResellerID int64      `json:"owner_reseller_id"`
			Username        string     `json:"username"`
			Password        string     `json:"password"`
			ExpiresAt       *time.Time `json:"expires_at"`
			MaxConnections  int        `json:"max_connections"`
			Test24h         bool       `json:"test_24h"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Username) == "" || strings.TrimSpace(req.Password) == "" {
			http.Error(w, "username and password are required", http.StatusBadRequest)
			return
		}
		if req.Test24h {
			t := time.Now().Add(24 * time.Hour)
			req.ExpiresAt = &t
		}
		if req.ExpiresAt != nil && !isAllowedExpiry(*req.ExpiresAt) {
			http.Error(w, "expires_at exceeds max 1 year", http.StatusBadRequest)
			return
		}
		ownerID := resolveOwnerResellerID(user, req.OwnerResellerID)
		line, playlistKey, err := s.repo.CreateLine(r.Context(), storage.CreateLineInput{
			OwnerResellerID: ownerID,
			Username:        strings.TrimSpace(req.Username),
			Password:        req.Password,
			ExpiresAt:       req.ExpiresAt,
			MaxConnections:  req.MaxConnections,
		}, s.cfg.EncKey)
		if err != nil {
			http.Error(w, "failed to create line", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"line":         line,
			"playlist_key": playlistKey,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleLineByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	lineID, err := extractLineID(r.URL.Path)
	if err != nil {
		http.Error(w, "invalid line id", http.StatusBadRequest)
		return
	}
	ownerID, err := s.repo.GetLineOwner(r.Context(), lineID)
	if err != nil {
		http.Error(w, "line not found", http.StatusNotFound)
		return
	}
	if !canAccessLine(user, ownerID) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	if strings.HasSuffix(r.URL.Path, "/password") && r.Method == http.MethodGet {
		if !canShowPassword(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		password, err := s.repo.GetLinePassword(r.Context(), lineID, s.cfg.EncKey)
		if err != nil {
			http.Error(w, "line not found", http.StatusNotFound)
			return
		}
		_ = s.repo.InsertAudit(
			r.Context(),
			user.ID,
			"SHOW_PASSWORD",
			"line",
			lineID,
			clientIP(r),
			r.UserAgent(),
		)
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id":  lineID,
			"password": password,
		})
		return
	}
	if strings.HasSuffix(r.URL.Path, "/extend") && r.Method == http.MethodPost {
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			Months  int  `json:"months"`
			Test24h bool `json:"test_24h"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.Test24h && req.Months > 0 {
			http.Error(w, "choose either test_24h or months", http.StatusBadRequest)
			return
		}
		if !req.Test24h && !isAllowedMonths(req.Months) {
			http.Error(w, "months must be one of: 1,2,3,6,12", http.StatusBadRequest)
			return
		}
		if err := s.repo.ExtendLine(r.Context(), lineID, req.Months, req.Test24h); err != nil {
			http.Error(w, "failed to extend line", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAudit(
			r.Context(),
			user.ID,
			"EXTEND_LINE",
			"line",
			lineID,
			clientIP(r),
			r.UserAgent(),
		)
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id": lineID,
			"message": "line extended",
		})
		return
	}

	switch r.Method {
	case http.MethodPatch:
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			Status         *string    `json:"status"`
			ExpiresAt      *time.Time `json:"expires_at"`
			MaxConnections *int       `json:"max_connections"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.MaxConnections != nil && *req.MaxConnections <= 0 {
			http.Error(w, "max_connections must be > 0", http.StatusBadRequest)
			return
		}
		if req.ExpiresAt != nil && !isAllowedExpiry(*req.ExpiresAt) {
			http.Error(w, "expires_at exceeds max 1 year", http.StatusBadRequest)
			return
		}
		if req.Status != nil {
			normalized := strings.ToUpper(strings.TrimSpace(*req.Status))
			if normalized != "ACTIVE" && normalized != "SUSPENDED" && normalized != "EXPIRED" {
				http.Error(w, "invalid status", http.StatusBadRequest)
				return
			}
			req.Status = &normalized
		}
		if err := s.repo.UpdateLine(r.Context(), lineID, storage.UpdateLineInput{
			Status:         req.Status,
			ExpiresAt:      req.ExpiresAt,
			MaxConnections: req.MaxConnections,
		}); err != nil {
			http.Error(w, "failed to update line", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id": lineID,
			"message": "line updated",
		})
	case http.MethodDelete:
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if err := s.repo.DisableLine(r.Context(), lineID); err != nil {
			http.Error(w, "failed to disable line", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id": lineID,
			"message": "line disabled",
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		if username, password, ok := r.BasicAuth(); ok {
			authUser, err := s.repo.AuthenticateUser(r.Context(), username, password)
			if err == nil {
				role := strings.ToUpper(strings.TrimSpace(authUser.Role))
				if !isValidRole(role) {
					http.Error(w, "invalid role", http.StatusForbidden)
					return
				}
				user := RequestUser{
					ID:              authUser.ID,
					Role:            Role(role),
					OwnerResellerID: authUser.OwnerResellerID,
				}
				ctx := context.WithValue(r.Context(), requestUserKey, user)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}

		// Temporary fallback for local development until dedicated login endpoint is added.
		role := strings.ToUpper(strings.TrimSpace(r.Header.Get("X-Role")))
		if !isValidRole(role) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ownerID, _ := strconv.ParseInt(strings.TrimSpace(r.Header.Get("X-Owner-Reseller-ID")), 10, 64)
		userID, _ := strconv.ParseInt(strings.TrimSpace(r.Header.Get("X-User-ID")), 10, 64)
		user := RequestUser{ID: userID, Role: Role(role), OwnerResellerID: ownerID}
		ctx := context.WithValue(r.Context(), requestUserKey, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func userFromContext(ctx context.Context) (RequestUser, bool) {
	user, ok := ctx.Value(requestUserKey).(RequestUser)
	return user, ok
}

func canManageLines(user RequestUser) bool {
	return user.Role == RoleAdmin || user.Role == RoleReseller || user.Role == RoleSubreseller
}

func isAdmin(user RequestUser) bool {
	return user.Role == RoleAdmin
}

func canShowPassword(user RequestUser) bool {
	return canManageLines(user)
}

func canAccessLine(user RequestUser, lineOwnerID int64) bool {
	if user.Role == RoleAdmin {
		return true
	}
	return resolveOwnerResellerID(user, 0) == lineOwnerID
}

func isAllowedExpiry(expiresAt time.Time) bool {
	now := time.Now()
	if expiresAt.Before(now) {
		return false
	}
	max := now.Add(365 * 24 * time.Hour)
	return expiresAt.Before(max) || expiresAt.Equal(max)
}

func isAllowedMonths(v int) bool {
	return v == 1 || v == 2 || v == 3 || v == 6 || v == 12
}

func isValidRole(role string) bool {
	return role == string(RoleAdmin) || role == string(RoleReseller) || role == string(RoleSubreseller)
}

func ownerScope(user RequestUser) *int64 {
	if user.Role == RoleAdmin {
		return nil
	}
	owner := resolveOwnerResellerID(user, 0)
	return &owner
}

func resolveOwnerResellerID(user RequestUser, requested int64) int64 {
	if user.Role == RoleAdmin {
		if requested > 0 {
			return requested
		}
		return user.ID
	}
	if user.OwnerResellerID > 0 {
		return user.OwnerResellerID
	}
	return user.ID
}

func extractLineID(path string) (int64, error) {
	trimmed := strings.TrimPrefix(path, "/api/lines/")
	trimmed = strings.TrimSuffix(trimmed, "/password")
	trimmed = strings.TrimSuffix(trimmed, "/extend")
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		return 0, fmt.Errorf("missing line id")
	}
	id, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func extractID(path string, prefix string) (int64, error) {
	trimmed := strings.TrimPrefix(path, prefix)
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		return 0, fmt.Errorf("missing id")
	}
	return strconv.ParseInt(trimmed, 10, 64)
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("method=%s path=%s duration_ms=%d", r.Method, r.URL.Path, time.Since(start).Milliseconds())
	})
}

func clientIP(r *http.Request) string {
	forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0])
	if forwarded != "" {
		return forwarded
	}
	host := strings.TrimSpace(strings.Split(r.RemoteAddr, ":")[0])
	return host
}

func (s *Server) validateInternalToken(r *http.Request) bool {
	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if s.cfg.InternalAPIToken == "" {
		return false
	}
	return token != "" && token == s.cfg.InternalAPIToken
}

func (s *Server) buildPlaybackURL(line storage.Line, streamID string, targets []storage.DeliveryTarget) (string, error) {
	target := selectStickyWeightedTarget(line.ID, streamID, targets)
	jwtToken, err := security.SignPlaybackJWT(
		s.cfg.JWTSignKey,
		line.ID,
		streamID,
		line.MaxConnections,
		target.LBID,
	)
	if err != nil {
		return "", err
	}
	scheme := "http"
	if s.cfg.EnableSSL {
		scheme = "https"
	}
	address := s.resolvePublicAddress(target.Address, s.cfg.EnableSSL)
	return scheme + "://" + address + "/live/" + jwtToken + "/" + streamID + ".m3u8", nil
}

func selectStickyWeightedTarget(lineID int64, streamID string, targets []storage.DeliveryTarget) storage.DeliveryTarget {
	if len(targets) == 0 {
		return storage.DeliveryTarget{Address: "localhost", Weight: 1}
	}
	ordered := make([]storage.DeliveryTarget, len(targets))
	copy(ordered, targets)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Address == ordered[j].Address {
			return ordered[i].LBID < ordered[j].LBID
		}
		return ordered[i].Address < ordered[j].Address
	})

	totalWeight := 0
	for _, t := range ordered {
		w := t.Weight
		if w <= 0 {
			w = 1
		}
		totalWeight += w
	}
	if totalWeight <= 0 {
		return ordered[0]
	}

	h := fnv.New32a()
	_, _ = h.Write([]byte(fmt.Sprintf("%d:%s", lineID, streamID)))
	pick := int(h.Sum32()) % totalWeight
	cursor := 0
	for _, t := range ordered {
		w := t.Weight
		if w <= 0 {
			w = 1
		}
		cursor += w
		if pick < cursor {
			return t
		}
	}
	return ordered[len(ordered)-1]
}

func (s *Server) resolvePublicAddress(address string, sslEnabled bool) string {
	addr := strings.TrimSpace(address)
	port := s.cfg.StreamHTTPPort
	defaultPort := "80"
	if sslEnabled {
		port = s.cfg.StreamHTTPSPort
		defaultPort = "443"
	}
	if strings.TrimSpace(port) == "" {
		port = defaultPort
	}

	if addr == "" || addr == "localhost" {
		host := strings.TrimSpace(s.cfg.PublicDomain)
		if host == "" {
			host = "localhost"
		}
		if port == defaultPort {
			return host
		}
		return net.JoinHostPort(host, port)
	}

	// If target already contains explicit port, keep it as is.
	if _, _, err := net.SplitHostPort(addr); err == nil {
		return addr
	}
	if strings.HasPrefix(addr, "[") && strings.Contains(addr, "]:") {
		return addr
	}

	if port == defaultPort {
		return addr
	}
	return net.JoinHostPort(addr, port)
}

type serverMetadata struct {
	CPUCores    int
	CPUPercent  string
	RAMUsedMB   int
	RAMTotalMB  int
	DiskUsedGB  int
	DiskTotalGB int
	SlotsUsed   int
	SlotsFree   int
	SlotsTotal  int
}

func parseServerMetadata(raw string) serverMetadata {
	out := serverMetadata{
		CPUPercent: "-",
		SlotsFree:  -1,
	}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return out
	}
	if n, ok := numberFromAny(v["cpu_cores"]); ok {
		out.CPUCores = n
	}
	if p, ok := floatFromAny(v["cpu_percent"]); ok {
		out.CPUPercent = fmt.Sprintf("%.1f%%", p)
	}
	if n, ok := numberFromAny(v["ram_used_mb"]); ok {
		out.RAMUsedMB = n
	}
	if n, ok := numberFromAny(v["ram_total_mb"]); ok {
		out.RAMTotalMB = n
	}
	if n, ok := numberFromAny(v["disk_used_gb"]); ok {
		out.DiskUsedGB = n
	}
	if n, ok := numberFromAny(v["disk_total_gb"]); ok {
		out.DiskTotalGB = n
	}
	if n, ok := numberFromAny(v["slots_used"]); ok {
		out.SlotsUsed = n
	}
	if n, ok := numberFromAny(v["slots_free"]); ok {
		out.SlotsFree = n
	}
	if n, ok := numberFromAny(v["slots_total"]); ok {
		out.SlotsTotal = n
	}
	return out
}

func numberFromAny(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		return int(t), true
	case int:
		return t, true
	case int64:
		return int(t), true
	case json.Number:
		i, err := t.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}

func floatFromAny(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func mapNodeStatus(status string) string {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "ONLINE", "ACTIVE":
		return "ACTIVE"
	case "OFFLINE", "DISABLED":
		return "OFFLINE"
	default:
		return "COOLDOWN"
	}
}

func calculateCPUPercent(cores int) float64 {
	if cores <= 0 {
		return 0
	}
	load1 := readLoadAverage1()
	return math.Min((load1/float64(cores))*100.0, 100.0)
}

func readLoadAverage1() float64 {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	parts := strings.Fields(string(b))
	if len(parts) < 1 {
		return 0
	}
	f, err := strconv.ParseFloat(parts[0], 64)
	if err != nil {
		return 0
	}
	return f
}

func readMemInfoMB() (used int, total int) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	var totalKB int
	var availKB int
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalKB, _ = strconv.Atoi(fields[1])
		case "MemAvailable:":
			availKB, _ = strconv.Atoi(fields[1])
		}
	}
	if totalKB <= 0 {
		return 0, 0
	}
	usedKB := totalKB - availKB
	if usedKB < 0 {
		usedKB = 0
	}
	return usedKB / 1024, totalKB / 1024
}

func readDiskInfoGB(path string) (used int, total int) {
	target := strings.TrimSpace(path)
	if target == "" {
		target = "/"
	}
	used, total, ok := readDiskFromTarget(target)
	if ok {
		return used, total
	}
	if target != "/" {
		used, total, ok = readDiskFromTarget("/")
		if ok {
			return used, total
		}
	}
	return 0, 0
}

func readDiskFromTarget(target string) (used int, total int, ok bool) {
	out, err := exec.Command("df", "-k", target).Output()
	if err != nil {
		return 0, 0, false
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return 0, 0, false
	}
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 3 {
		return 0, 0, false
	}
	totalKB, err1 := strconv.Atoi(fields[1])
	usedKB, err2 := strconv.Atoi(fields[2])
	if err1 != nil || err2 != nil || totalKB <= 0 || usedKB < 0 {
		return 0, 0, false
	}
	return usedKB / (1024 * 1024), totalKB / (1024 * 1024), true
}

func resolveHostIPv4(host string) string {
	h := strings.TrimSpace(host)
	if h == "" {
		return "-"
	}
	if ip := net.ParseIP(h); ip != nil {
		return h
	}
	ips, err := net.LookupIP(h)
	if err != nil || len(ips) == 0 {
		return "-"
	}
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
	}
	return ips[0].String()
}
