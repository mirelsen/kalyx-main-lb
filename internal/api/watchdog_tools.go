package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const (
	streamMonitorSettingsStateKey  = "stream_monitor_settings_v1"
	legacyWatchdogSettingsStateKey = "watchdog_settings_v1"
)

type streamMonitorSettingsState struct {
	CheckEverySec            int   `json:"check_every_sec"`
	StaleAfterSec            int   `json:"stale_after_sec"`
	StartupGraceSec          int   `json:"startup_grace_sec"`
	HardRestartsBeforeSwitch int   `json:"hard_restarts_before_switch"`
	SoftRestartsBeforeSwitch int   `json:"soft_restarts_before_switch"`
	SourceCooldownSec        int   `json:"source_cooldown_sec"`
	BackoffStep1Sec          int   `json:"backoff_step1_sec"`
	BackoffStep2Sec          int   `json:"backoff_step2_sec"`
	BackoffStep3Sec          int   `json:"backoff_step3_sec"`
	BackoffMaxSec            int   `json:"backoff_max_sec"`
	ApplyNonce               int64 `json:"apply_nonce"`
}

func defaultStreamMonitorSettingsState() streamMonitorSettingsState {
	return streamMonitorSettingsState{
		CheckEverySec:            10,
		StaleAfterSec:            20,
		StartupGraceSec:          45,
		HardRestartsBeforeSwitch: 1,
		SoftRestartsBeforeSwitch: 3,
		SourceCooldownSec:        60,
		BackoffStep1Sec:          20,
		BackoffStep2Sec:          60,
		BackoffStep3Sec:          120,
		BackoffMaxSec:            300,
		ApplyNonce:               time.Now().UTC().UnixNano(),
	}
}

func normalizeStreamMonitorSettingsState(in streamMonitorSettingsState) streamMonitorSettingsState {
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
	out.CheckEverySec = clamp(out.CheckEverySec, 1, 120, 10)
	out.StaleAfterSec = clamp(out.StaleAfterSec, 5, 600, 20)
	out.StartupGraceSec = clamp(out.StartupGraceSec, 5, 300, 45)
	out.HardRestartsBeforeSwitch = clamp(out.HardRestartsBeforeSwitch, 0, 10, 1)
	out.SoftRestartsBeforeSwitch = clamp(out.SoftRestartsBeforeSwitch, 0, 20, 3)
	out.SourceCooldownSec = clamp(out.SourceCooldownSec, 0, 3600, 60)
	out.BackoffStep1Sec = clamp(out.BackoffStep1Sec, 1, 600, 20)
	out.BackoffStep2Sec = clamp(out.BackoffStep2Sec, 1, 1200, 60)
	out.BackoffStep3Sec = clamp(out.BackoffStep3Sec, 1, 1800, 120)
	out.BackoffMaxSec = clamp(out.BackoffMaxSec, 5, 3600, 300)
	if out.BackoffStep2Sec < out.BackoffStep1Sec {
		out.BackoffStep2Sec = out.BackoffStep1Sec
	}
	if out.BackoffStep3Sec < out.BackoffStep2Sec {
		out.BackoffStep3Sec = out.BackoffStep2Sec
	}
	if out.BackoffMaxSec < out.BackoffStep3Sec {
		out.BackoffMaxSec = out.BackoffStep3Sec
	}
	if out.ApplyNonce <= 0 {
		out.ApplyNonce = time.Now().UTC().UnixNano()
	}
	return out
}

func (s *Server) loadStreamMonitorSettingsState(ctx context.Context) (streamMonitorSettingsState, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, streamMonitorSettingsStateKey)
	if err != nil {
		return streamMonitorSettingsState{}, err
	}
	if strings.TrimSpace(raw) == "" {
		legacyRaw, legacyErr := s.repo.GetRuntimeSecret(ctx, legacyWatchdogSettingsStateKey)
		if legacyErr == nil && strings.TrimSpace(legacyRaw) != "" {
			raw = legacyRaw
		}
	}
	if strings.TrimSpace(raw) == "" {
		return defaultStreamMonitorSettingsState(), nil
	}
	var state streamMonitorSettingsState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return defaultStreamMonitorSettingsState(), nil
	}
	return normalizeStreamMonitorSettingsState(state), nil
}

func (s *Server) saveStreamMonitorSettingsState(ctx context.Context, state streamMonitorSettingsState) error {
	state = normalizeStreamMonitorSettingsState(state)
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	// Keep legacy key synchronized for mixed-version clusters.
	if err := s.repo.UpsertRuntimeSecret(ctx, legacyWatchdogSettingsStateKey, string(raw)); err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, streamMonitorSettingsStateKey, string(raw))
}

func (s *Server) currentDesiredStreamMonitorConfig(ctx context.Context) map[string]any {
	state, err := s.loadStreamMonitorSettingsState(ctx)
	if err != nil {
		state = defaultStreamMonitorSettingsState()
	}
	state = normalizeStreamMonitorSettingsState(state)
	return map[string]any{
		"check_every_sec":             state.CheckEverySec,
		"stale_after_sec":             state.StaleAfterSec,
		"startup_grace_sec":           state.StartupGraceSec,
		"hard_restarts_before_switch": state.HardRestartsBeforeSwitch,
		"soft_restarts_before_switch": state.SoftRestartsBeforeSwitch,
		"source_cooldown_sec":         state.SourceCooldownSec,
		"backoff_step1_sec":           state.BackoffStep1Sec,
		"backoff_step2_sec":           state.BackoffStep2Sec,
		"backoff_step3_sec":           state.BackoffStep3Sec,
		"backoff_max_sec":             state.BackoffMaxSec,
		"apply_nonce":                 state.ApplyNonce,
	}
}

func (s *Server) currentDesiredWatchdogConfig(ctx context.Context) map[string]any {
	return s.currentDesiredStreamMonitorConfig(ctx)
}

func (s *Server) handleAdminToolsStreamMonitorSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		state, err := s.loadStreamMonitorSettingsState(r.Context())
		if err != nil {
			http.Error(w, "failed to load stream monitor settings", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, normalizeStreamMonitorSettingsState(state))
	case http.MethodPost:
		var req streamMonitorSettingsState
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		req.ApplyNonce = time.Now().UTC().UnixNano()
		if err := s.saveStreamMonitorSettingsState(r.Context(), req); err != nil {
			http.Error(w, "failed to save stream monitor settings", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminToolsStreamMonitorApplyAll(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	state, err := s.loadStreamMonitorSettingsState(r.Context())
	if err != nil {
		http.Error(w, "failed to load stream monitor settings", http.StatusInternalServerError)
		return
	}
	state = normalizeStreamMonitorSettingsState(state)
	state.ApplyNonce = time.Now().UTC().UnixNano()
	if err := s.saveStreamMonitorSettingsState(r.Context(), state); err != nil {
		http.Error(w, "failed to apply stream monitor settings", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "ok",
		"apply_nonce": state.ApplyNonce,
	})
}

// Legacy aliases kept for backward compatibility with older UI/API clients.
func (s *Server) handleAdminToolsWatchdogSettings(w http.ResponseWriter, r *http.Request) {
	s.handleAdminToolsStreamMonitorSettings(w, r)
}

func (s *Server) handleAdminToolsWatchdogApplyAll(w http.ResponseWriter, r *http.Request) {
	s.handleAdminToolsStreamMonitorApplyAll(w, r)
}
