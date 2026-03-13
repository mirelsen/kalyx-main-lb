package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const ffmpegProfilesStateKey = "ffmpeg_profiles_state_v1"

type ffmpegProfileOption struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Arg     string `json:"arg"`
	Value   string `json:"value"`
	Enabled bool   `json:"enabled"`
	Phase   string `json:"phase"` // pre_input | post_input
}

type ffmpegProfile struct {
	ID        string                `json:"id"`
	Name      string                `json:"name"`
	Options   []ffmpegProfileOption `json:"options"`
	UpdatedAt string                `json:"updated_at,omitempty"`
}

type ffmpegProfilesState struct {
	Profiles        []ffmpegProfile `json:"profiles"`
	ActiveProfileID string          `json:"active_profile_id"`
	RestartNonce    int64           `json:"restart_nonce"`
	DebugLogs       bool            `json:"debug_logs"`
}

func defaultFFmpegProfileOptions() []ffmpegProfileOption {
	return []ffmpegProfileOption{
		{ID: "y", Label: "-y", Arg: "-y", Enabled: true, Phase: "pre_input"},
		{ID: "nostdin", Label: "-nostdin", Arg: "-nostdin", Enabled: true, Phase: "pre_input"},
		{ID: "hide_banner", Label: "-hide_banner", Arg: "-hide_banner", Enabled: true, Phase: "pre_input"},
		{ID: "loglevel", Label: "-loglevel", Arg: "-loglevel", Value: "warning", Enabled: true, Phase: "pre_input"},
		{ID: "err_detect", Label: "-err_detect", Arg: "-err_detect", Value: "ignore_err", Enabled: true, Phase: "pre_input"},
		{ID: "user_agent", Label: "-user_agent", Arg: "-user_agent", Value: "Kalyx", Enabled: true, Phase: "pre_input"},
		{ID: "fflags", Label: "-fflags", Arg: "-fflags", Value: "+genpts", Enabled: true, Phase: "pre_input"},
		{ID: "async", Label: "-async", Arg: "-async", Value: "1", Enabled: true, Phase: "pre_input"},
		{ID: "re", Label: "-re", Arg: "-re", Enabled: true, Phase: "pre_input"},
		{ID: "reconnect", Label: "-reconnect", Arg: "-reconnect", Value: "1", Enabled: true, Phase: "pre_input"},
		{ID: "reconnect_streamed", Label: "-reconnect_streamed", Arg: "-reconnect_streamed", Value: "1", Enabled: true, Phase: "pre_input"},
		{ID: "reconnect_delay_max", Label: "-reconnect_delay_max", Arg: "-reconnect_delay_max", Value: "5", Enabled: true, Phase: "pre_input"},
		{ID: "rw_timeout", Label: "-rw_timeout", Arg: "-rw_timeout", Value: "15000000", Enabled: true, Phase: "pre_input"},
		{ID: "probesize", Label: "-probesize", Arg: "-probesize", Value: "5000000", Enabled: true, Phase: "pre_input"},
		{ID: "analyzeduration", Label: "-analyzeduration", Arg: "-analyzeduration", Value: "5000000", Enabled: true, Phase: "pre_input"},

		{ID: "map_v", Label: "-map 0:v?", Arg: "-map", Value: "0:v?", Enabled: true, Phase: "post_input"},
		{ID: "map_a", Label: "-map 0:a?", Arg: "-map", Value: "0:a?", Enabled: true, Phase: "post_input"},
		{ID: "map_s", Label: "-map 0:s?", Arg: "-map", Value: "0:s?", Enabled: true, Phase: "post_input"},
		{ID: "vcodec", Label: "-c:v copy", Arg: "-c:v", Value: "copy", Enabled: true, Phase: "post_input"},
		{ID: "acodec", Label: "-c:a copy", Arg: "-c:a", Value: "copy", Enabled: true, Phase: "post_input"},
		{ID: "scodec", Label: "-c:s copy", Arg: "-c:s", Value: "copy", Enabled: true, Phase: "post_input"},
		{ID: "individual_header_trailer", Label: "-individual_header_trailer 0", Arg: "-individual_header_trailer", Value: "0", Enabled: true, Phase: "post_input"},
		{ID: "format", Label: "-f segment", Arg: "-f", Value: "segment", Enabled: true, Phase: "post_input"},
		{ID: "segment_format", Label: "-segment_format mpegts", Arg: "-segment_format", Value: "mpegts", Enabled: true, Phase: "post_input"},
		{ID: "segment_time", Label: "-segment_time 10", Arg: "-segment_time", Value: "10", Enabled: true, Phase: "post_input"},
		{ID: "segment_list_size", Label: "-segment_list_size 6", Arg: "-segment_list_size", Value: "6", Enabled: true, Phase: "post_input"},
		{ID: "segment_format_options", Label: "-segment_format_options ...", Arg: "-segment_format_options", Value: "mpegts_flags=+initial_discontinuity:mpegts_copyts=1", Enabled: true, Phase: "post_input"},
		{ID: "segment_list_type", Label: "-segment_list_type m3u8", Arg: "-segment_list_type", Value: "m3u8", Enabled: true, Phase: "post_input"},
		{ID: "segment_list_flags", Label: "-segment_list_flags +live+delete", Arg: "-segment_list_flags", Value: "+live+delete", Enabled: true, Phase: "post_input"},
		{ID: "segment_list", Label: "-segment_list {segment_list}", Arg: "-segment_list", Value: "{segment_list}", Enabled: true, Phase: "post_input"},
		{ID: "segment_pattern", Label: "{segment_pattern}", Arg: "", Value: "{segment_pattern}", Enabled: true, Phase: "post_input"},
	}
}

func defaultFFmpegProfilesState() ffmpegProfilesState {
	return ffmpegProfilesState{
		Profiles: []ffmpegProfile{
			{
				ID:        "xtream-default",
				Name:      "Xtream-like default",
				Options:   defaultFFmpegProfileOptions(),
				UpdatedAt: time.Now().UTC().Format(time.RFC3339),
			},
		},
		ActiveProfileID: "xtream-default",
		RestartNonce:    time.Now().UTC().UnixNano(),
		DebugLogs:       false,
	}
}

func (s *Server) loadFFmpegProfilesState(ctx context.Context) (ffmpegProfilesState, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, ffmpegProfilesStateKey)
	if err != nil {
		return ffmpegProfilesState{}, err
	}
	if strings.TrimSpace(raw) == "" {
		return defaultFFmpegProfilesState(), nil
	}
	var state ffmpegProfilesState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return defaultFFmpegProfilesState(), nil
	}
	if len(state.Profiles) == 0 {
		return defaultFFmpegProfilesState(), nil
	}
	active := strings.TrimSpace(state.ActiveProfileID)
	if active == "" {
		state.ActiveProfileID = strings.TrimSpace(state.Profiles[0].ID)
	}
	if state.RestartNonce <= 0 {
		state.RestartNonce = time.Now().UTC().UnixNano()
	}
	return state, nil
}

func (s *Server) saveFFmpegProfilesState(ctx context.Context, state ffmpegProfilesState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, ffmpegProfilesStateKey, string(raw))
}

func (s *Server) currentDesiredFFmpegConfig(ctx context.Context) map[string]any {
	state, err := s.loadFFmpegProfilesState(ctx)
	if err != nil {
		state = defaultFFmpegProfilesState()
	}
	active := state.Profiles[0]
	for _, p := range state.Profiles {
		if strings.TrimSpace(p.ID) == strings.TrimSpace(state.ActiveProfileID) {
			active = p
			break
		}
	}
	return map[string]any{
		"profile_id":    strings.TrimSpace(active.ID),
		"restart_nonce": state.RestartNonce,
		"debug_logs":    state.DebugLogs,
		"options":       active.Options,
		"profiles":      state.Profiles,
	}
}

func (s *Server) handleAdminToolsFFmpegProfiles(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		state, err := s.loadFFmpegProfilesState(r.Context())
		if err != nil {
			http.Error(w, "failed to load ffmpeg profiles", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, state)
	case http.MethodPost:
		var req ffmpegProfilesState
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if len(req.Profiles) == 0 {
			http.Error(w, "at least one profile is required", http.StatusBadRequest)
			return
		}
		sort.Slice(req.Profiles, func(i, j int) bool {
			return strings.TrimSpace(req.Profiles[i].Name) < strings.TrimSpace(req.Profiles[j].Name)
		})
		for i := range req.Profiles {
			req.Profiles[i].ID = strings.TrimSpace(req.Profiles[i].ID)
			if req.Profiles[i].ID == "" {
				req.Profiles[i].ID = fmt.Sprintf("profile-%d", i+1)
			}
			req.Profiles[i].Name = strings.TrimSpace(req.Profiles[i].Name)
			if req.Profiles[i].Name == "" {
				req.Profiles[i].Name = req.Profiles[i].ID
			}
			req.Profiles[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		}
		if strings.TrimSpace(req.ActiveProfileID) == "" {
			req.ActiveProfileID = req.Profiles[0].ID
		}
		req.RestartNonce = time.Now().UTC().UnixNano() // save => apply to all
		if err := s.saveFFmpegProfilesState(r.Context(), req); err != nil {
			http.Error(w, "failed to save ffmpeg profiles", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminToolsFFmpegProfilesActivate(w http.ResponseWriter, r *http.Request) {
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
		ProfileID string `json:"profile_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	profileID := strings.TrimSpace(req.ProfileID)
	if profileID == "" {
		http.Error(w, "profile_id is required", http.StatusBadRequest)
		return
	}
	state, err := s.loadFFmpegProfilesState(r.Context())
	if err != nil {
		http.Error(w, "failed to load ffmpeg profiles", http.StatusInternalServerError)
		return
	}
	found := false
	for _, p := range state.Profiles {
		if strings.TrimSpace(p.ID) == profileID {
			found = true
			break
		}
	}
	if !found {
		http.Error(w, "profile not found", http.StatusNotFound)
		return
	}
	state.ActiveProfileID = profileID
	state.RestartNonce = time.Now().UTC().UnixNano()
	if err := s.saveFFmpegProfilesState(r.Context(), state); err != nil {
		http.Error(w, "failed to activate profile", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleAdminToolsFFmpegRestartAll(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	state, err := s.loadFFmpegProfilesState(r.Context())
	if err != nil {
		http.Error(w, "failed to load ffmpeg profiles", http.StatusInternalServerError)
		return
	}
	state.RestartNonce = time.Now().UTC().UnixNano()
	if err := s.saveFFmpegProfilesState(r.Context(), state); err != nil {
		http.Error(w, "failed to set restart nonce", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleAdminToolsFFmpegLBLogs(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	lbRaw := strings.TrimSpace(r.URL.Query().Get("lb_id"))
	if lbRaw == "" {
		http.Error(w, "lb_id is required", http.StatusBadRequest)
		return
	}
	lbID, err := strconv.ParseInt(lbRaw, 10, 64)
	if err != nil || lbID <= 0 {
		http.Error(w, "invalid lb_id", http.StatusBadRequest)
		return
	}
	tail := 200
	if rawTail := strings.TrimSpace(r.URL.Query().Get("tail")); rawTail != "" {
		if v, convErr := strconv.Atoi(rawTail); convErr == nil && v > 0 && v <= 2000 {
			tail = v
		}
	}
	remoteCmd := fmt.Sprintf("bash -lc 'cd /root/kalyx && docker compose -f docker-compose.lb.yml logs --tail=%d kalyx-lb-agent 2>&1 || true'", tail)
	out, sshErr := s.runLBSSH(r.Context(), lbID, remoteCmd, 20*time.Second)
	if sshErr != nil {
		http.Error(w, "failed to fetch lb logs: "+sshErr.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"output": out,
	})
}
