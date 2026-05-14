package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	neturl "net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"kalyx/internal/config"
)

type monitorState struct {
	startedAt            time.Time
	tickCount            atomic.Int64
	lastTickUnix         atomic.Int64
	passOKCount          atomic.Int64
	passErrorCount       atomic.Int64
	recoveredTotal       atomic.Int64
	wouldRecoverTotal    atomic.Int64
	throttledTotal       atomic.Int64
	forcedOnDemandTotal  atomic.Int64
	releasedForcedTotal  atomic.Int64
	lastPassCheckedUnix  atomic.Int64
	lastPassStatusCode   atomic.Int64
	lastPassErrorMessage atomic.Value
}

func main() {
	cfg := config.Load()
	state := &monitorState{startedAt: time.Now().UTC()}
	workers := cfg.StreamMonitorWorkers
	if workers <= 0 {
		workers = 1
	}
	tickSec := cfg.StreamMonitorTickSec
	if tickSec <= 0 {
		tickSec = 5
	}

	log.Printf(
		"kalyx-stream-monitor started enabled=%t shadow_mode=%t workers=%d tick_sec=%d lb=%s lb_agent_url=%s",
		cfg.StreamMonitorEnabled,
		cfg.StreamMonitorShadowMode,
		workers,
		tickSec,
		strings.TrimSpace(cfg.LBNodeName),
		strings.TrimSpace(cfg.StreamMonitorLBAgentURL),
	)
	if cfg.StreamMonitorEnabled && strings.TrimSpace(cfg.InternalAPIToken) == "" {
		log.Printf("stream-monitor warning: INTERNAL_API_TOKEN is empty; lb-agent watchdog endpoint auth may fail")
	}

	httpTimeout := time.Duration(cfg.StreamMonitorTimeoutMS) * time.Millisecond
	if httpTimeout <= 0 {
		httpTimeout = 4 * time.Second
	}
	client := &http.Client{Timeout: httpTimeout}
	state.lastPassErrorMessage.Store("")
	go runMonitorLoop(state, time.Duration(tickSec)*time.Second, cfg, client)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"service": "kalyx-stream-monitor",
		})
	})
	mux.HandleFunc("/internal/stream-monitor/state", func(w http.ResponseWriter, r *http.Request) {
		uptime := time.Since(state.startedAt).Round(time.Second).String()
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":                         cfg.StreamMonitorEnabled,
			"shadow_mode":                     cfg.StreamMonitorShadowMode,
			"workers":                         workers,
			"tick_sec":                        tickSec,
			"tick_count":                      state.tickCount.Load(),
			"last_tick_unix":                  state.lastTickUnix.Load(),
			"watchdog_pass_ok_total":          state.passOKCount.Load(),
			"watchdog_pass_error_total":       state.passErrorCount.Load(),
			"watchdog_recovered_total":        state.recoveredTotal.Load(),
			"watchdog_would_recover_total":    state.wouldRecoverTotal.Load(),
			"watchdog_throttled_total":        state.throttledTotal.Load(),
			"watchdog_forced_on_demand_total": state.forcedOnDemandTotal.Load(),
			"watchdog_released_forced_total":  state.releasedForcedTotal.Load(),
			"last_pass_checked_unix":          state.lastPassCheckedUnix.Load(),
			"last_pass_status_code":           state.lastPassStatusCode.Load(),
			"last_pass_error":                 strings.TrimSpace(valueToString(state.lastPassErrorMessage.Load())),
			"uptime":                          uptime,
		})
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		enabled := 0
		shadow := 0
		if cfg.StreamMonitorEnabled {
			enabled = 1
		}
		if cfg.StreamMonitorShadowMode {
			shadow = 1
		}
		lines := []string{
			"# HELP kalyx_stream_monitor_enabled Stream monitor feature flag (0/1).",
			"# TYPE kalyx_stream_monitor_enabled gauge",
			"kalyx_stream_monitor_enabled " + strconv.Itoa(enabled),
			"# HELP kalyx_stream_monitor_shadow_mode Stream monitor shadow mode (0/1).",
			"# TYPE kalyx_stream_monitor_shadow_mode gauge",
			"kalyx_stream_monitor_shadow_mode " + strconv.Itoa(shadow),
			"# HELP kalyx_stream_monitor_workers Configured monitor workers.",
			"# TYPE kalyx_stream_monitor_workers gauge",
			"kalyx_stream_monitor_workers " + strconv.Itoa(workers),
			"# HELP kalyx_stream_monitor_tick_total Periodic monitor ticks.",
			"# TYPE kalyx_stream_monitor_tick_total counter",
			"kalyx_stream_monitor_tick_total " + strconv.FormatInt(state.tickCount.Load(), 10),
			"# HELP kalyx_stream_monitor_watchdog_pass_ok_total Successful watchdog pass calls to lb-agent.",
			"# TYPE kalyx_stream_monitor_watchdog_pass_ok_total counter",
			"kalyx_stream_monitor_watchdog_pass_ok_total " + strconv.FormatInt(state.passOKCount.Load(), 10),
			"# HELP kalyx_stream_monitor_watchdog_pass_error_total Failed watchdog pass calls to lb-agent.",
			"# TYPE kalyx_stream_monitor_watchdog_pass_error_total counter",
			"kalyx_stream_monitor_watchdog_pass_error_total " + strconv.FormatInt(state.passErrorCount.Load(), 10),
			"# HELP kalyx_stream_monitor_recovered_total Recovered streams via watchdog pass.",
			"# TYPE kalyx_stream_monitor_recovered_total counter",
			"kalyx_stream_monitor_recovered_total " + strconv.FormatInt(state.recoveredTotal.Load(), 10),
			"# HELP kalyx_stream_monitor_would_recover_total Streams that would be recovered in shadow mode.",
			"# TYPE kalyx_stream_monitor_would_recover_total counter",
			"kalyx_stream_monitor_would_recover_total " + strconv.FormatInt(state.wouldRecoverTotal.Load(), 10),
			"# HELP kalyx_stream_monitor_throttled_total Throttled watchdog passes due to check interval.",
			"# TYPE kalyx_stream_monitor_throttled_total counter",
			"kalyx_stream_monitor_throttled_total " + strconv.FormatInt(state.throttledTotal.Load(), 10),
			"# HELP kalyx_stream_monitor_forced_on_demand_total Streams forced to on-demand by toxic detector.",
			"# TYPE kalyx_stream_monitor_forced_on_demand_total counter",
			"kalyx_stream_monitor_forced_on_demand_total " + strconv.FormatInt(state.forcedOnDemandTotal.Load(), 10),
			"# HELP kalyx_stream_monitor_released_forced_total Streams released from toxic forced on-demand cooldown.",
			"# TYPE kalyx_stream_monitor_released_forced_total counter",
			"kalyx_stream_monitor_released_forced_total " + strconv.FormatInt(state.releasedForcedTotal.Load(), 10),
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte(strings.Join(lines, "\n") + "\n"))
	})

	port := strings.TrimSpace(cfg.StreamMonitorPort)
	if port == "" {
		port = "8093"
	}
	server := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Printf("kalyx-stream-monitor listening on :%s", port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("stream-monitor http server failed: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Printf("stream-monitor shutdown warning: %v", err)
	}
	log.Print("kalyx-stream-monitor stopped")
}

type watchdogPassResponse struct {
	DryRun         bool   `json:"dry_run"`
	Checked        int    `json:"checked"`
	Recovered      int    `json:"recovered"`
	WouldRecover   int    `json:"would_recover"`
	ForcedOnDemand int    `json:"forced_on_demand"`
	ReleasedForced int    `json:"released_forced_on_demand"`
	Throttled      bool   `json:"throttled"`
	CheckedAt      string `json:"checked_at"`
}

func runMonitorLoop(state *monitorState, tick time.Duration, cfg config.Config, client *http.Client) {
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for now := range ticker.C {
		state.tickCount.Add(1)
		state.lastTickUnix.Store(now.UTC().Unix())
		if !cfg.StreamMonitorEnabled {
			continue
		}
		resp, statusCode, err := triggerLBWatchdogPass(client, cfg, cfg.StreamMonitorShadowMode)
		if err != nil {
			state.passErrorCount.Add(1)
			state.lastPassStatusCode.Store(int64(statusCode))
			state.lastPassErrorMessage.Store(err.Error())
			if state.passErrorCount.Load()%6 == 1 {
				log.Printf("stream-monitor: watchdog pass failed err=%v", err)
			}
			continue
		}
		state.passOKCount.Add(1)
		state.lastPassStatusCode.Store(int64(statusCode))
		state.lastPassCheckedUnix.Store(now.UTC().Unix())
		state.lastPassErrorMessage.Store("")
		if resp.Recovered > 0 {
			state.recoveredTotal.Add(int64(resp.Recovered))
		}
		if resp.WouldRecover > 0 {
			state.wouldRecoverTotal.Add(int64(resp.WouldRecover))
		}
		if resp.ForcedOnDemand > 0 {
			state.forcedOnDemandTotal.Add(int64(resp.ForcedOnDemand))
		}
		if resp.ReleasedForced > 0 {
			state.releasedForcedTotal.Add(int64(resp.ReleasedForced))
		}
		if resp.Throttled {
			state.throttledTotal.Add(1)
		}
		if resp.Recovered > 0 || resp.WouldRecover > 0 || resp.ForcedOnDemand > 0 || state.tickCount.Load()%12 == 0 {
			log.Printf(
				"stream-monitor: watchdog pass ok checked=%d recovered=%d would_recover=%d forced_on_demand=%d released_forced=%d throttled=%t dry_run=%t",
				resp.Checked,
				resp.Recovered,
				resp.WouldRecover,
				resp.ForcedOnDemand,
				resp.ReleasedForced,
				resp.Throttled,
				resp.DryRun,
			)
		}
	}
}

func triggerLBWatchdogPass(client *http.Client, cfg config.Config, dryRun bool) (watchdogPassResponse, int, error) {
	if client == nil {
		return watchdogPassResponse{}, 0, fmt.Errorf("nil http client")
	}
	base := strings.TrimSpace(cfg.StreamMonitorLBAgentURL)
	if base == "" {
		base = "http://kalyx-lb-agent:8080"
	}
	u, err := neturl.Parse(base)
	if err != nil {
		return watchdogPassResponse{}, 0, fmt.Errorf("invalid STREAM_MONITOR_LB_AGENT_URL: %w", err)
	}
	u.Path = "/internal/streams/watchdog/pass"
	payload, _ := json.Marshal(map[string]any{"dry_run": dryRun})
	req, err := http.NewRequest(http.MethodPost, u.String(), bytes.NewBuffer(payload))
	if err != nil {
		return watchdogPassResponse{}, 0, err
	}
	if token := strings.TrimSpace(cfg.InternalAPIToken); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "kalyx-stream-monitor")
	resp, err := client.Do(req)
	if err != nil {
		return watchdogPassResponse{}, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return watchdogPassResponse{}, resp.StatusCode, fmt.Errorf("lb-agent returned status %d", resp.StatusCode)
	}
	var out watchdogPassResponse
	if decodeErr := json.NewDecoder(resp.Body).Decode(&out); decodeErr != nil {
		return watchdogPassResponse{}, resp.StatusCode, decodeErr
	}
	return out, resp.StatusCode, nil
}

func valueToString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("stream-monitor: failed to encode response: %v", err)
	}
}
