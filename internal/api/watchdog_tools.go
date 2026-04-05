package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const watchdogSettingsStateKey = "watchdog_settings_v1"

type watchdogSettingsState struct {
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

func defaultWatchdogSettingsState() watchdogSettingsState {
	return watchdogSettingsState{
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

func normalizeWatchdogSettingsState(in watchdogSettingsState) watchdogSettingsState {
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

func (s *Server) loadWatchdogSettingsState(ctx context.Context) (watchdogSettingsState, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, watchdogSettingsStateKey)
	if err != nil {
		return watchdogSettingsState{}, err
	}
	if strings.TrimSpace(raw) == "" {
		return defaultWatchdogSettingsState(), nil
	}
	var state watchdogSettingsState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return defaultWatchdogSettingsState(), nil
	}
	return normalizeWatchdogSettingsState(state), nil
}

func (s *Server) saveWatchdogSettingsState(ctx context.Context, state watchdogSettingsState) error {
	state = normalizeWatchdogSettingsState(state)
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, watchdogSettingsStateKey, string(raw))
}

func (s *Server) currentDesiredWatchdogConfig(ctx context.Context) map[string]any {
	state, err := s.loadWatchdogSettingsState(ctx)
	if err != nil {
		state = defaultWatchdogSettingsState()
	}
	state = normalizeWatchdogSettingsState(state)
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

func (s *Server) handleAdminToolsWatchdogSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		state, err := s.loadWatchdogSettingsState(r.Context())
		if err != nil {
			http.Error(w, "failed to load watchdog settings", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, normalizeWatchdogSettingsState(state))
	case http.MethodPost:
		var req watchdogSettingsState
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		req.ApplyNonce = time.Now().UTC().UnixNano()
		if err := s.saveWatchdogSettingsState(r.Context(), req); err != nil {
			http.Error(w, "failed to save watchdog settings", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminToolsWatchdogApplyAll(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	state, err := s.loadWatchdogSettingsState(r.Context())
	if err != nil {
		http.Error(w, "failed to load watchdog settings", http.StatusInternalServerError)
		return
	}
	state = normalizeWatchdogSettingsState(state)
	state.ApplyNonce = time.Now().UTC().UnixNano()
	if err := s.saveWatchdogSettingsState(r.Context(), state); err != nil {
		http.Error(w, "failed to apply watchdog settings", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "ok",
		"apply_nonce": state.ApplyNonce,
	})
}
