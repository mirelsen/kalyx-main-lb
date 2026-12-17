package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	streamMonitorSettingsStateKey  = "stream_monitor_settings_v1"
	legacyWatchdogSettingsStateKey = "watchdog_settings_v1"
	streamMonitorProfilesStateKey  = "stream_monitor_profiles_v1"
)

type streamMonitorSettingsState struct {
	CheckEverySec            int    `json:"check_every_sec"`
	StaleAfterSec            int    `json:"stale_after_sec"`
	StartupGraceSec          int    `json:"startup_grace_sec"`
	HardRestartsBeforeSwitch int    `json:"hard_restarts_before_switch"`
	SoftRestartsBeforeSwitch int    `json:"soft_restarts_before_switch"`
	SourceCooldownSec        int    `json:"source_cooldown_sec"`
	BackoffStep1Sec          int    `json:"backoff_step1_sec"`
	BackoffStep2Sec          int    `json:"backoff_step2_sec"`
	BackoffStep3Sec          int    `json:"backoff_step3_sec"`
	BackoffMaxSec            int    `json:"backoff_max_sec"`
	ToxicAutoOnDemandEnabled bool   `json:"toxic_auto_on_demand_enabled"`
	ToxicErrorThreshold      int    `json:"toxic_error_threshold"`
	ToxicWindowSec           int    `json:"toxic_window_sec"`
	ToxicCooldownSec         int    `json:"toxic_cooldown_sec"`
	ToxicErrorNeedles        string `json:"toxic_error_needles"`
	PlayabilityProbeEnabled  bool   `json:"playability_probe_enabled"`
	PlayabilityEverySec      int    `json:"playability_every_sec"`
	PlayabilityTimeoutMs     int    `json:"playability_timeout_ms"`
	PlayabilityMaxAVSkewMs   int    `json:"playability_max_av_skew_ms"`
	SourceProbeEnabled       bool   `json:"source_probe_enabled"`
	SourceProbeEveryMin      int    `json:"source_probe_every_min"`
	SourceProbeTimeoutSec    int    `json:"source_probe_timeout_sec"`
	ApplyNonce               int64  `json:"apply_nonce"`
}

type streamMonitorProfile struct {
	ID                       string `json:"id"`
	Name                     string `json:"name"`
	Description              string `json:"description,omitempty"`
	CheckEverySec            int    `json:"check_every_sec"`
	StaleAfterSec            int    `json:"stale_after_sec"`
	StartupGraceSec          int    `json:"startup_grace_sec"`
	HardRestartsBeforeSwitch int    `json:"hard_restarts_before_switch"`
	SoftRestartsBeforeSwitch int    `json:"soft_restarts_before_switch"`
	SourceCooldownSec        int    `json:"source_cooldown_sec"`
	BackoffStep1Sec          int    `json:"backoff_step1_sec"`
	BackoffStep2Sec          int    `json:"backoff_step2_sec"`
	BackoffStep3Sec          int    `json:"backoff_step3_sec"`
	BackoffMaxSec            int    `json:"backoff_max_sec"`
	ToxicAutoOnDemandEnabled bool   `json:"toxic_auto_on_demand_enabled"`
	ToxicErrorThreshold      int    `json:"toxic_error_threshold"`
	ToxicWindowSec           int    `json:"toxic_window_sec"`
	ToxicCooldownSec         int    `json:"toxic_cooldown_sec"`
	ToxicErrorNeedles        string `json:"toxic_error_needles"`
	PlayabilityProbeEnabled  bool   `json:"playability_probe_enabled"`
	PlayabilityEverySec      int    `json:"playability_every_sec"`
	PlayabilityTimeoutMs     int    `json:"playability_timeout_ms"`
	PlayabilityMaxAVSkewMs   int    `json:"playability_max_av_skew_ms"`
	SourceProbeEnabled       bool   `json:"source_probe_enabled"`
	SourceProbeEveryMin      int    `json:"source_probe_every_min"`
	SourceProbeTimeoutSec    int    `json:"source_probe_timeout_sec"`
}

type streamMonitorProfilesState struct {
	Items []streamMonitorProfile `json:"items"`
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
		ToxicAutoOnDemandEnabled: true,
		ToxicErrorThreshold:      6,
		ToxicWindowSec:           180,
		ToxicCooldownSec:         300,
		ToxicErrorNeedles:        "http 404,404 not found,http 403,403 forbidden,could not write header,dimensions not set,invalid argument,missing stream_source_template",
		PlayabilityProbeEnabled:  true,
		PlayabilityEverySec:      90,
		PlayabilityTimeoutMs:     2000,
		PlayabilityMaxAVSkewMs:   800,
		SourceProbeEnabled:       true,
		SourceProbeEveryMin:      10,
		SourceProbeTimeoutSec:    15,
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
	if out.HardRestartsBeforeSwitch < 0 {
		out.HardRestartsBeforeSwitch = 1
	}
	if out.HardRestartsBeforeSwitch > 10 {
		out.HardRestartsBeforeSwitch = 10
	}
	if out.SoftRestartsBeforeSwitch < 0 {
		out.SoftRestartsBeforeSwitch = 3
	}
	if out.SoftRestartsBeforeSwitch > 20 {
		out.SoftRestartsBeforeSwitch = 20
	}
	if out.SourceCooldownSec < 0 {
		out.SourceCooldownSec = 60
	}
	if out.SourceCooldownSec > 3600 {
		out.SourceCooldownSec = 3600
	}
	out.BackoffStep1Sec = clamp(out.BackoffStep1Sec, 1, 600, 20)
	out.BackoffStep2Sec = clamp(out.BackoffStep2Sec, 1, 1200, 60)
	out.BackoffStep3Sec = clamp(out.BackoffStep3Sec, 1, 1800, 120)
	out.BackoffMaxSec = clamp(out.BackoffMaxSec, 5, 3600, 300)
	out.ToxicErrorThreshold = clamp(out.ToxicErrorThreshold, 2, 100, 6)
	out.ToxicWindowSec = clamp(out.ToxicWindowSec, 30, 3600, 180)
	out.ToxicCooldownSec = clamp(out.ToxicCooldownSec, 30, 21600, 300)
	out.ToxicErrorNeedles = strings.TrimSpace(out.ToxicErrorNeedles)
	if out.ToxicErrorNeedles == "" {
		out.ToxicErrorNeedles = defaultStreamMonitorSettingsState().ToxicErrorNeedles
	}
	if in.PlayabilityEverySec <= 0 && in.PlayabilityTimeoutMs <= 0 && in.PlayabilityMaxAVSkewMs <= 0 {
		out.PlayabilityProbeEnabled = true
	}
	out.PlayabilityEverySec = clamp(out.PlayabilityEverySec, 60, 300, 90)
	out.PlayabilityTimeoutMs = clamp(out.PlayabilityTimeoutMs, 500, 8000, 2000)
	out.PlayabilityMaxAVSkewMs = clamp(out.PlayabilityMaxAVSkewMs, 200, 5000, 800)
	if in.SourceProbeEveryMin <= 0 && in.SourceProbeTimeoutSec <= 0 {
		out.SourceProbeEnabled = true
	}
	out.SourceProbeEveryMin = clamp(out.SourceProbeEveryMin, 1, 180, 10)
	out.SourceProbeTimeoutSec = clamp(out.SourceProbeTimeoutSec, 5, 60, 15)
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

func defaultStreamMonitorProfiles() []streamMonitorProfile {
	return []streamMonitorProfile{
		{
			ID:                       "profile_ok",
			Name:                     "Streamuri OK",
			Description:              "Profil eficient pentru surse stabile, cu overhead mic.",
			CheckEverySec:            20,
			StaleAfterSec:            60,
			StartupGraceSec:          90,
			HardRestartsBeforeSwitch: 3,
			SoftRestartsBeforeSwitch: 6,
			SourceCooldownSec:        30,
			BackoffStep1Sec:          15,
			BackoffStep2Sec:          45,
			BackoffStep3Sec:          90,
			BackoffMaxSec:            180,
			ToxicAutoOnDemandEnabled: true,
			ToxicErrorThreshold:      10,
			ToxicWindowSec:           300,
			ToxicCooldownSec:         180,
			ToxicErrorNeedles:        defaultStreamMonitorSettingsState().ToxicErrorNeedles,
			PlayabilityProbeEnabled:  true,
			PlayabilityEverySec:      120,
			PlayabilityTimeoutMs:     2000,
			PlayabilityMaxAVSkewMs:   800,
			SourceProbeEnabled:       true,
			SourceProbeEveryMin:      10,
			SourceProbeTimeoutSec:    15,
		},
		{
			ID:                       "profile_less_ok",
			Name:                     "Streamuri Mai Putin OK",
			Description:              "Profil balansat pentru surse cu erori periodice.",
			CheckEverySec:            12,
			StaleAfterSec:            30,
			StartupGraceSec:          60,
			HardRestartsBeforeSwitch: 2,
			SoftRestartsBeforeSwitch: 4,
			SourceCooldownSec:        90,
			BackoffStep1Sec:          30,
			BackoffStep2Sec:          90,
			BackoffStep3Sec:          180,
			BackoffMaxSec:            420,
			ToxicAutoOnDemandEnabled: true,
			ToxicErrorThreshold:      6,
			ToxicWindowSec:           180,
			ToxicCooldownSec:         300,
			ToxicErrorNeedles:        defaultStreamMonitorSettingsState().ToxicErrorNeedles,
			PlayabilityProbeEnabled:  true,
			PlayabilityEverySec:      90,
			PlayabilityTimeoutMs:     2000,
			PlayabilityMaxAVSkewMs:   800,
			SourceProbeEnabled:       true,
			SourceProbeEveryMin:      10,
			SourceProbeTimeoutSec:    15,
		},
		{
			ID:                       "profile_problematic",
			Name:                     "Streamuri Problematice",
			Description:              "Profil foarte conservator anti-storm pentru surse instabile.",
			CheckEverySec:            25,
			StaleAfterSec:            75,
			StartupGraceSec:          90,
			HardRestartsBeforeSwitch: 1,
			SoftRestartsBeforeSwitch: 2,
			SourceCooldownSec:        300,
			BackoffStep1Sec:          120,
			BackoffStep2Sec:          300,
			BackoffStep3Sec:          600,
			BackoffMaxSec:            1800,
			ToxicAutoOnDemandEnabled: true,
			ToxicErrorThreshold:      4,
			ToxicWindowSec:           120,
			ToxicCooldownSec:         600,
			ToxicErrorNeedles:        defaultStreamMonitorSettingsState().ToxicErrorNeedles,
			PlayabilityProbeEnabled:  true,
			PlayabilityEverySec:      60,
			PlayabilityTimeoutMs:     2000,
			PlayabilityMaxAVSkewMs:   700,
			SourceProbeEnabled:       true,
			SourceProbeEveryMin:      10,
			SourceProbeTimeoutSec:    15,
		},
	}
}

func normalizeStreamMonitorProfile(in streamMonitorProfile) streamMonitorProfile {
	settings := normalizeStreamMonitorSettingsState(streamMonitorSettingsState{
		CheckEverySec:            in.CheckEverySec,
		StaleAfterSec:            in.StaleAfterSec,
		StartupGraceSec:          in.StartupGraceSec,
		HardRestartsBeforeSwitch: in.HardRestartsBeforeSwitch,
		SoftRestartsBeforeSwitch: in.SoftRestartsBeforeSwitch,
		SourceCooldownSec:        in.SourceCooldownSec,
		BackoffStep1Sec:          in.BackoffStep1Sec,
		BackoffStep2Sec:          in.BackoffStep2Sec,
		BackoffStep3Sec:          in.BackoffStep3Sec,
		BackoffMaxSec:            in.BackoffMaxSec,
		ToxicAutoOnDemandEnabled: in.ToxicAutoOnDemandEnabled,
		ToxicErrorThreshold:      in.ToxicErrorThreshold,
		ToxicWindowSec:           in.ToxicWindowSec,
		ToxicCooldownSec:         in.ToxicCooldownSec,
		ToxicErrorNeedles:        in.ToxicErrorNeedles,
		PlayabilityProbeEnabled:  in.PlayabilityProbeEnabled,
		PlayabilityEverySec:      in.PlayabilityEverySec,
		PlayabilityTimeoutMs:     in.PlayabilityTimeoutMs,
		PlayabilityMaxAVSkewMs:   in.PlayabilityMaxAVSkewMs,
		SourceProbeEnabled:       in.SourceProbeEnabled,
		SourceProbeEveryMin:      in.SourceProbeEveryMin,
		SourceProbeTimeoutSec:    in.SourceProbeTimeoutSec,
		ApplyNonce:               1,
	})
	out := in
	out.ID = strings.TrimSpace(out.ID)
	out.Name = strings.TrimSpace(out.Name)
	out.Description = strings.TrimSpace(out.Description)
	out.CheckEverySec = settings.CheckEverySec
	out.StaleAfterSec = settings.StaleAfterSec
	out.StartupGraceSec = settings.StartupGraceSec
	out.HardRestartsBeforeSwitch = settings.HardRestartsBeforeSwitch
	out.SoftRestartsBeforeSwitch = settings.SoftRestartsBeforeSwitch
	out.SourceCooldownSec = settings.SourceCooldownSec
	out.BackoffStep1Sec = settings.BackoffStep1Sec
	out.BackoffStep2Sec = settings.BackoffStep2Sec
	out.BackoffStep3Sec = settings.BackoffStep3Sec
	out.BackoffMaxSec = settings.BackoffMaxSec
	out.ToxicAutoOnDemandEnabled = settings.ToxicAutoOnDemandEnabled
	out.ToxicErrorThreshold = settings.ToxicErrorThreshold
	out.ToxicWindowSec = settings.ToxicWindowSec
	out.ToxicCooldownSec = settings.ToxicCooldownSec
	out.ToxicErrorNeedles = settings.ToxicErrorNeedles
	out.PlayabilityProbeEnabled = settings.PlayabilityProbeEnabled
	out.PlayabilityEverySec = settings.PlayabilityEverySec
	out.PlayabilityTimeoutMs = settings.PlayabilityTimeoutMs
	out.PlayabilityMaxAVSkewMs = settings.PlayabilityMaxAVSkewMs
	out.SourceProbeEnabled = settings.SourceProbeEnabled
	out.SourceProbeEveryMin = settings.SourceProbeEveryMin
	out.SourceProbeTimeoutSec = settings.SourceProbeTimeoutSec
	return out
}

func (p streamMonitorProfile) toSettings() streamMonitorSettingsState {
	return normalizeStreamMonitorSettingsState(streamMonitorSettingsState{
		CheckEverySec:            p.CheckEverySec,
		StaleAfterSec:            p.StaleAfterSec,
		StartupGraceSec:          p.StartupGraceSec,
		HardRestartsBeforeSwitch: p.HardRestartsBeforeSwitch,
		SoftRestartsBeforeSwitch: p.SoftRestartsBeforeSwitch,
		SourceCooldownSec:        p.SourceCooldownSec,
		BackoffStep1Sec:          p.BackoffStep1Sec,
		BackoffStep2Sec:          p.BackoffStep2Sec,
		BackoffStep3Sec:          p.BackoffStep3Sec,
		BackoffMaxSec:            p.BackoffMaxSec,
		ToxicAutoOnDemandEnabled: p.ToxicAutoOnDemandEnabled,
		ToxicErrorThreshold:      p.ToxicErrorThreshold,
		ToxicWindowSec:           p.ToxicWindowSec,
		ToxicCooldownSec:         p.ToxicCooldownSec,
		ToxicErrorNeedles:        p.ToxicErrorNeedles,
		PlayabilityProbeEnabled:  p.PlayabilityProbeEnabled,
		PlayabilityEverySec:      p.PlayabilityEverySec,
		PlayabilityTimeoutMs:     p.PlayabilityTimeoutMs,
		PlayabilityMaxAVSkewMs:   p.PlayabilityMaxAVSkewMs,
		SourceProbeEnabled:       p.SourceProbeEnabled,
		SourceProbeEveryMin:      p.SourceProbeEveryMin,
		SourceProbeTimeoutSec:    p.SourceProbeTimeoutSec,
		ApplyNonce:               1,
	})
}

func normalizeStreamMonitorProfiles(items []streamMonitorProfile) []streamMonitorProfile {
	seen := map[string]bool{}
	out := make([]streamMonitorProfile, 0, len(items)+3)
	for _, base := range defaultStreamMonitorProfiles() {
		prof := normalizeStreamMonitorProfile(base)
		seen[prof.ID] = true
		out = append(out, prof)
	}
	for _, item := range items {
		prof := normalizeStreamMonitorProfile(item)
		if prof.ID == "" {
			continue
		}
		if prof.Name == "" {
			prof.Name = prof.ID
		}
		if seen[prof.ID] {
			for i := range out {
				if out[i].ID == prof.ID {
					out[i] = prof
					break
				}
			}
			continue
		}
		seen[prof.ID] = true
		out = append(out, prof)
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

func (s *Server) loadStreamMonitorProfilesState(ctx context.Context) (streamMonitorProfilesState, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, streamMonitorProfilesStateKey)
	if err != nil {
		return streamMonitorProfilesState{}, err
	}
	if strings.TrimSpace(raw) == "" {
		return streamMonitorProfilesState{Items: defaultStreamMonitorProfiles()}, nil
	}
	var state streamMonitorProfilesState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return streamMonitorProfilesState{Items: defaultStreamMonitorProfiles()}, nil
	}
	state.Items = normalizeStreamMonitorProfiles(state.Items)
	return state, nil
}

func (s *Server) saveStreamMonitorProfilesState(ctx context.Context, state streamMonitorProfilesState) error {
	state.Items = normalizeStreamMonitorProfiles(state.Items)
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, streamMonitorProfilesStateKey, string(raw))
}

func (s *Server) resolveLBStreamMonitorProfile(ctx context.Context, lbNodeID int64) (streamMonitorProfile, bool) {
	if lbNodeID <= 0 {
		return streamMonitorProfile{}, false
	}
	node, err := s.repo.GetLBNodeByID(ctx, lbNodeID)
	if err != nil {
		return streamMonitorProfile{}, false
	}
	md := parseServerMetadata(node.Metadata)
	profileID := strings.TrimSpace(md.StreamMonitorProfileID)
	if profileID == "" {
		return streamMonitorProfile{}, false
	}
	profilesState, err := s.loadStreamMonitorProfilesState(ctx)
	if err != nil {
		return streamMonitorProfile{}, false
	}
	for _, prof := range profilesState.Items {
		if strings.EqualFold(strings.TrimSpace(prof.ID), profileID) {
			return prof, true
		}
	}
	return streamMonitorProfile{}, false
}

func (s *Server) currentDesiredStreamMonitorConfig(ctx context.Context) map[string]any {
	return s.currentDesiredStreamMonitorConfigForLB(ctx, 0)
}

func (s *Server) currentDesiredStreamMonitorConfigForLB(ctx context.Context, lbNodeID int64) map[string]any {
	state, err := s.loadStreamMonitorSettingsState(ctx)
	if err != nil {
		state = defaultStreamMonitorSettingsState()
	}
	selectedProfileID := ""
	selectedProfileName := ""
	if prof, ok := s.resolveLBStreamMonitorProfile(ctx, lbNodeID); ok {
		profState := prof.toSettings()
		state.CheckEverySec = profState.CheckEverySec
		state.StaleAfterSec = profState.StaleAfterSec
		state.StartupGraceSec = profState.StartupGraceSec
		state.HardRestartsBeforeSwitch = profState.HardRestartsBeforeSwitch
		state.SoftRestartsBeforeSwitch = profState.SoftRestartsBeforeSwitch
		state.SourceCooldownSec = profState.SourceCooldownSec
		state.BackoffStep1Sec = profState.BackoffStep1Sec
		state.BackoffStep2Sec = profState.BackoffStep2Sec
		state.BackoffStep3Sec = profState.BackoffStep3Sec
		state.BackoffMaxSec = profState.BackoffMaxSec
		state.ToxicAutoOnDemandEnabled = profState.ToxicAutoOnDemandEnabled
		state.ToxicErrorThreshold = profState.ToxicErrorThreshold
		state.ToxicWindowSec = profState.ToxicWindowSec
		state.ToxicCooldownSec = profState.ToxicCooldownSec
		state.ToxicErrorNeedles = profState.ToxicErrorNeedles
		state.PlayabilityProbeEnabled = profState.PlayabilityProbeEnabled
		state.PlayabilityEverySec = profState.PlayabilityEverySec
		state.PlayabilityTimeoutMs = profState.PlayabilityTimeoutMs
		state.PlayabilityMaxAVSkewMs = profState.PlayabilityMaxAVSkewMs
		state.SourceProbeEnabled = profState.SourceProbeEnabled
		state.SourceProbeEveryMin = profState.SourceProbeEveryMin
		state.SourceProbeTimeoutSec = profState.SourceProbeTimeoutSec
		selectedProfileID = strings.TrimSpace(prof.ID)
		selectedProfileName = strings.TrimSpace(prof.Name)
	}
	state = normalizeStreamMonitorSettingsState(state)
	return map[string]any{
		"check_every_sec":              state.CheckEverySec,
		"stale_after_sec":              state.StaleAfterSec,
		"startup_grace_sec":            state.StartupGraceSec,
		"hard_restarts_before_switch":  state.HardRestartsBeforeSwitch,
		"soft_restarts_before_switch":  state.SoftRestartsBeforeSwitch,
		"source_cooldown_sec":          state.SourceCooldownSec,
		"backoff_step1_sec":            state.BackoffStep1Sec,
		"backoff_step2_sec":            state.BackoffStep2Sec,
		"backoff_step3_sec":            state.BackoffStep3Sec,
		"backoff_max_sec":              state.BackoffMaxSec,
		"toxic_auto_on_demand_enabled": state.ToxicAutoOnDemandEnabled,
		"toxic_error_threshold":        state.ToxicErrorThreshold,
		"toxic_window_sec":             state.ToxicWindowSec,
		"toxic_cooldown_sec":           state.ToxicCooldownSec,
		"toxic_error_needles":          state.ToxicErrorNeedles,
		"playability_probe_enabled":    state.PlayabilityProbeEnabled,
		"playability_every_sec":        state.PlayabilityEverySec,
		"playability_timeout_ms":       state.PlayabilityTimeoutMs,
		"playability_max_av_skew_ms":   state.PlayabilityMaxAVSkewMs,
		"source_probe_enabled":         state.SourceProbeEnabled,
		"source_probe_every_min":       state.SourceProbeEveryMin,
		"source_probe_timeout_sec":     state.SourceProbeTimeoutSec,
		"apply_nonce":                  state.ApplyNonce,
		"profile_id":                   selectedProfileID,
		"profile_name":                 selectedProfileName,
	}
}

func (s *Server) currentDesiredWatchdogConfig(ctx context.Context) map[string]any {
	return s.currentDesiredWatchdogConfigForLB(ctx, 0)
}

func (s *Server) currentDesiredWatchdogConfigForLB(ctx context.Context, lbNodeID int64) map[string]any {
	return s.currentDesiredStreamMonitorConfigForLB(ctx, lbNodeID)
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

func (s *Server) handleAdminToolsStreamMonitorProfiles(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		state, err := s.loadStreamMonitorProfilesState(r.Context())
		if err != nil {
			http.Error(w, "failed to load stream monitor profiles", http.StatusInternalServerError)
			return
		}
		nodes, _ := s.repo.ListLBNodes(r.Context())
		assignments := map[string]string{}
		for _, node := range nodes {
			md := parseServerMetadata(node.Metadata)
			if profID := strings.TrimSpace(md.StreamMonitorProfileID); profID != "" {
				assignments[strings.TrimSpace(node.Name)] = profID
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"items":                  state.Items,
			"lb_profile_assignments": assignments,
		})
	case http.MethodPost:
		var req struct {
			ID          string                     `json:"id"`
			Name        string                     `json:"name"`
			Description string                     `json:"description"`
			Settings    streamMonitorSettingsState `json:"settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		req.Name = strings.TrimSpace(req.Name)
		req.ID = strings.TrimSpace(req.ID)
		req.Description = strings.TrimSpace(req.Description)
		if req.Name == "" {
			http.Error(w, "profile name is required", http.StatusBadRequest)
			return
		}
		if req.ID == "" {
			req.ID = strings.ToLower(strings.ReplaceAll(req.Name, " ", "_"))
			req.ID = strings.Trim(req.ID, "_")
		}
		if req.ID == "" {
			req.ID = "profile_" + strconv.FormatInt(time.Now().UTC().Unix(), 10)
		}
		state, err := s.loadStreamMonitorProfilesState(r.Context())
		if err != nil {
			http.Error(w, "failed to load stream monitor profiles", http.StatusInternalServerError)
			return
		}
		nextProfile := normalizeStreamMonitorProfile(streamMonitorProfile{
			ID:                       req.ID,
			Name:                     req.Name,
			Description:              req.Description,
			CheckEverySec:            req.Settings.CheckEverySec,
			StaleAfterSec:            req.Settings.StaleAfterSec,
			StartupGraceSec:          req.Settings.StartupGraceSec,
			HardRestartsBeforeSwitch: req.Settings.HardRestartsBeforeSwitch,
			SoftRestartsBeforeSwitch: req.Settings.SoftRestartsBeforeSwitch,
			SourceCooldownSec:        req.Settings.SourceCooldownSec,
			BackoffStep1Sec:          req.Settings.BackoffStep1Sec,
			BackoffStep2Sec:          req.Settings.BackoffStep2Sec,
			BackoffStep3Sec:          req.Settings.BackoffStep3Sec,
			BackoffMaxSec:            req.Settings.BackoffMaxSec,
			ToxicAutoOnDemandEnabled: req.Settings.ToxicAutoOnDemandEnabled,
			ToxicErrorThreshold:      req.Settings.ToxicErrorThreshold,
			ToxicWindowSec:           req.Settings.ToxicWindowSec,
			ToxicCooldownSec:         req.Settings.ToxicCooldownSec,
			ToxicErrorNeedles:        req.Settings.ToxicErrorNeedles,
			PlayabilityProbeEnabled:  req.Settings.PlayabilityProbeEnabled,
			PlayabilityEverySec:      req.Settings.PlayabilityEverySec,
			PlayabilityTimeoutMs:     req.Settings.PlayabilityTimeoutMs,
			PlayabilityMaxAVSkewMs:   req.Settings.PlayabilityMaxAVSkewMs,
			SourceProbeEnabled:       req.Settings.SourceProbeEnabled,
			SourceProbeEveryMin:      req.Settings.SourceProbeEveryMin,
			SourceProbeTimeoutSec:    req.Settings.SourceProbeTimeoutSec,
		})
		replaced := false
		for i := range state.Items {
			if strings.EqualFold(strings.TrimSpace(state.Items[i].ID), nextProfile.ID) {
				state.Items[i] = nextProfile
				replaced = true
				break
			}
		}
		if !replaced {
			state.Items = append(state.Items, nextProfile)
		}
		if err := s.saveStreamMonitorProfilesState(r.Context(), state); err != nil {
			http.Error(w, "failed to save stream monitor profile", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"profile": nextProfile,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminToolsStreamMonitorApplyLBProfile(w http.ResponseWriter, r *http.Request) {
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
		LBID      int64  `json:"lb_id"`
		ProfileID string `json:"profile_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	req.ProfileID = strings.TrimSpace(req.ProfileID)
	if req.LBID <= 0 || req.ProfileID == "" {
		http.Error(w, "lb_id and profile_id are required", http.StatusBadRequest)
		return
	}
	profilesState, err := s.loadStreamMonitorProfilesState(r.Context())
	if err != nil {
		http.Error(w, "failed to load stream monitor profiles", http.StatusInternalServerError)
		return
	}
	profileExists := false
	for _, prof := range profilesState.Items {
		if strings.EqualFold(strings.TrimSpace(prof.ID), req.ProfileID) {
			profileExists = true
			req.ProfileID = strings.TrimSpace(prof.ID)
			break
		}
	}
	if !profileExists {
		http.Error(w, "profile not found", http.StatusBadRequest)
		return
	}
	if err := s.repo.MergeLBNodeMetadataByID(r.Context(), req.LBID, map[string]any{
		"stream_monitor_profile_id": req.ProfileID,
	}); err != nil {
		http.Error(w, "failed to update lb stream monitor profile", http.StatusInternalServerError)
		return
	}
	state, err := s.loadStreamMonitorSettingsState(r.Context())
	if err == nil {
		state = normalizeStreamMonitorSettingsState(state)
		state.ApplyNonce = time.Now().UTC().UnixNano()
		_ = s.saveStreamMonitorSettingsState(r.Context(), state)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":      "ok",
			"apply_nonce": state.ApplyNonce,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// Legacy aliases kept for backward compatibility with older UI/API clients.
func (s *Server) handleAdminToolsWatchdogSettings(w http.ResponseWriter, r *http.Request) {
	s.handleAdminToolsStreamMonitorSettings(w, r)
}

func (s *Server) handleAdminToolsWatchdogApplyAll(w http.ResponseWriter, r *http.Request) {
	s.handleAdminToolsStreamMonitorApplyAll(w, r)
}
