package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

const userTimeoutSettingsStateKey = "security_user_timeout_settings_v1"

type userTimeoutSettingsState struct {
	IdleTimeoutSec     int `json:"idle_timeout_sec"`
	VodPresenceGraceSec int `json:"vod_presence_grace_sec"`
	AbsoluteTimeoutMin int `json:"absolute_timeout_min"`
	KickoutBlockSec    int `json:"kickout_block_sec"`
}

func defaultUserTimeoutSettingsState() userTimeoutSettingsState {
	return userTimeoutSettingsState{
		IdleTimeoutSec:     35,
		VodPresenceGraceSec: 180,
		AbsoluteTimeoutMin: 240,
		KickoutBlockSec:    60,
	}
}

func normalizeUserTimeoutSettingsState(in userTimeoutSettingsState) userTimeoutSettingsState {
	out := in
	clamp := func(v, minV, maxV, defV int) int {
		if v <= 0 {
			v = defV
		}
		if v < minV {
			v = minV
		}
		if v > maxV {
			v = maxV
		}
		return v
	}
	out.IdleTimeoutSec = clamp(out.IdleTimeoutSec, 5, 86400, 35)
	out.VodPresenceGraceSec = clamp(out.VodPresenceGraceSec, 30, 86400, 180)
	out.AbsoluteTimeoutMin = clamp(out.AbsoluteTimeoutMin, 1, 10080, 240)
	out.KickoutBlockSec = clamp(out.KickoutBlockSec, 0, 86400, 60)
	return out
}

func (s *Server) loadUserTimeoutSettingsState(ctx context.Context) (userTimeoutSettingsState, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, userTimeoutSettingsStateKey)
	if err != nil {
		return userTimeoutSettingsState{}, err
	}
	if raw == "" {
		return defaultUserTimeoutSettingsState(), nil
	}
	var state userTimeoutSettingsState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return defaultUserTimeoutSettingsState(), nil
	}
	return normalizeUserTimeoutSettingsState(state), nil
}

func (s *Server) saveUserTimeoutSettingsState(ctx context.Context, state userTimeoutSettingsState) error {
	state = normalizeUserTimeoutSettingsState(state)
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, userTimeoutSettingsStateKey, string(raw))
}

func (s *Server) currentUserTimeoutSettingsState(ctx context.Context) userTimeoutSettingsState {
	state, err := s.loadUserTimeoutSettingsState(ctx)
	if err != nil {
		return defaultUserTimeoutSettingsState()
	}
	return normalizeUserTimeoutSettingsState(state)
}

func (s *Server) handleAdminSecurityUserTimeout(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		state, err := s.loadUserTimeoutSettingsState(r.Context())
		if err != nil {
			http.Error(w, "failed to load user timeout settings", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, normalizeUserTimeoutSettingsState(state))
	case http.MethodPost:
		var req userTimeoutSettingsState
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if err := s.saveUserTimeoutSettingsState(r.Context(), req); err != nil {
			http.Error(w, "failed to save user timeout settings", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"updated_at": time.Now().UTC().Format(time.RFC3339),
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
