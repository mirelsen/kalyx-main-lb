package sessionmanager

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type HTTPServer struct {
	store *Store
	token string
	mux   *http.ServeMux
}

func NewHTTPServer(store *Store, token string) *HTTPServer {
	s := &HTTPServer{
		store: store,
		token: strings.TrimSpace(token),
		mux:   http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *HTTPServer) Handler() http.Handler {
	return s.mux
}

func (s *HTTPServer) routes() {
	s.mux.HandleFunc("/healthz", s.handleHealthz)
	s.mux.HandleFunc("/internal/sessions/open-or-refresh", s.handleOpenOrRefresh)
	s.mux.HandleFunc("/internal/sessions/close", s.handleClose)
	s.mux.HandleFunc("/internal/sessions/counts", s.handleCounts)
	s.mux.HandleFunc("/internal/sessions/presence", s.handlePresence)
	s.mux.HandleFunc("/internal/sessions/slots", s.handleSlots)
}

func (s *HTTPServer) isAuthorized(r *http.Request) bool {
	if s.token == "" {
		return false
	}
	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	return token != "" && token == s.token
}

func (s *HTTPServer) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *HTTPServer) handleOpenOrRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		LineID                 int64  `json:"line_id"`
		StreamID               string `json:"stream_id"`
		SessionID              string `json:"session_id"`
		ClientIP               string `json:"client_ip"`
		UserAgent              string `json:"user_agent"`
		LBID                   string `json:"lb_id"`
		MaxConnections         int    `json:"max_connections"`
		TTLSeconds             int    `json:"ttl_seconds"`
		AbsoluteTimeoutSeconds int    `json:"absolute_timeout_seconds"`
		KickoutBlockSeconds    int    `json:"kickout_block_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	ttl := time.Duration(req.TTLSeconds) * time.Second
	if req.TTLSeconds <= 0 {
		ttl = 15 * time.Second
	}
	out, err := s.store.OpenOrRefresh(r.Context(), OpenOrRefreshInput{
		LineID:          req.LineID,
		StreamID:        req.StreamID,
		SessionID:       req.SessionID,
		ClientIP:        req.ClientIP,
		UserAgent:       req.UserAgent,
		LBID:            req.LBID,
		MaxConnections:  req.MaxConnections,
		TTL:             ttl,
		AbsoluteTimeout: time.Duration(req.AbsoluteTimeoutSeconds) * time.Second,
		KickoutBlock:    time.Duration(req.KickoutBlockSeconds) * time.Second,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *HTTPServer) handleClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		LineID    int64  `json:"line_id"`
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	active, err := s.store.CloseSession(r.Context(), req.LineID, req.SessionID)
	if err != nil {
		http.Error(w, "failed to close session", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"line_id":      req.LineID,
		"active_count": active,
	})
}

func (s *HTTPServer) handleCounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	lineIDs := parseLineIDs(r.URL.Query().Get("line_ids"))
	counts, err := s.store.ActiveCounts(r.Context(), lineIDs)
	if err != nil {
		http.Error(w, "failed to read counts", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"counts": counts,
	})
}

func (s *HTTPServer) handlePresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	lineIDs := parseLineIDs(r.URL.Query().Get("line_ids"))
	presence, err := s.store.Presence(r.Context(), lineIDs)
	if err != nil {
		http.Error(w, "failed to read presence", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"presence": presence,
	})
}

func (s *HTTPServer) handleSlots(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isAuthorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	lineIDs := parseLineIDs(r.URL.Query().Get("line_ids"))
	slots, err := s.store.Slots(r.Context(), lineIDs)
	if err != nil {
		http.Error(w, "failed to read slots", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"slots": slots,
	})
}

func parseLineIDs(raw string) []int64 {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]int64, 0, len(parts))
	seen := map[int64]bool{}
	for _, part := range parts {
		n, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
