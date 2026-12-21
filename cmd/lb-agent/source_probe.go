package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

const sourceProbeConcurrency = 4

type sourceProbeResult struct {
	StreamID  string
	Status    string
	Width     int
	Height    int
	Error     string
	CheckedAt time.Time
}

type sourceProbeJob struct {
	streamID  string
	sourceID  int64
	sourceURL string
	userAgent string
	referrer  string
	headers   map[string]string
	timeout   time.Duration
}

type sourceProbeSnapshot struct {
	SourceID  int64  `json:"source_id"`
	StreamID  int64  `json:"stream_id"`
	Status    string `json:"status"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Error     string `json:"error"`
	CheckedAt string `json:"checked_at"`
}

func (m *streamManager) runSourceProbeLoop() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		m.probeDueSources()
	}
}

func (m *streamManager) probeDueSources() {
	if hostOverloaded() {
		return
	}
	jobs := m.takeSourceProbeJobs()
	for _, job := range jobs {
		job := job
		go func() {
			defer m.finishSourceProbe(job.sourceID)
			result := probeSourceHealth(job)
			m.storeSourceProbe(job, result)
			if result.Status != "ok" {
				logSourceProbe(job, result)
			}
		}()
	}
}

func logSourceProbe(job sourceProbeJob, result sourceHealth) {
	log.Printf("source probe stream_id=%s source_id=%d status=%s detail=%s", job.streamID, job.sourceID, result.Status, result.Error)
}

func (m *streamManager) takeSourceProbeJobs() []sourceProbeJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg := normalizeWatchdogConfig(m.watchdogCfg)
	if !cfg.SourceProbeEnabled {
		return nil
	}
	if m.sourceProbes == nil {
		m.sourceProbes = map[int64]sourceProbeResult{}
	}
	if m.sourceProbeBusy == nil {
		m.sourceProbeBusy = map[int64]bool{}
	}
	free := sourceProbeConcurrency - len(m.sourceProbeBusy)
	if free <= 0 {
		return nil
	}
	now := time.Now()
	interval := time.Duration(cfg.SourceProbeEveryMin) * time.Minute
	timeout := time.Duration(cfg.SourceProbeTimeoutSec) * time.Second
	inUse := map[int64]bool{}
	for _, proc := range m.streams {
		if proc == nil || proc.currentSourceID <= 0 || proc.cmd == nil {
			continue
		}
		inUse[proc.currentSourceID] = true
	}
	type candidate struct {
		job     sourceProbeJob
		checked time.Time
	}
	candidates := make([]candidate, 0)
	for streamID, item := range m.desiredMeta {
		if !isLiveSourceProbeStream(item.StreamType, item.BouquetType) {
			continue
		}
		sources := normalizeDesiredSources(item.Sources, strings.TrimSpace(item.SourceURL))
		headers := cloneHeaderMap(item.CustomHeaders)
		for _, src := range sources {
			if src.ID <= 0 {
				continue
			}
			rawURL := strings.TrimSpace(src.SourceURL)
			if rawURL == "" || isClusterRelayURL(rawURL) {
				continue
			}
			if m.sourceProbeBusy[src.ID] || inUse[src.ID] {
				continue
			}
			checked := time.Time{}
			if prev, ok := m.sourceProbes[src.ID]; ok {
				checked = prev.CheckedAt
			}
			if !checked.IsZero() && now.Sub(checked) < interval {
				continue
			}
			candidates = append(candidates, candidate{
				checked: checked,
				job: sourceProbeJob{
					streamID:  streamID,
					sourceID:  src.ID,
					sourceURL: rawURL,
					userAgent: strings.TrimSpace(item.UserAgent),
					referrer:  strings.TrimSpace(item.HTTPReferrer),
					headers:   headers,
					timeout:   timeout,
				},
			})
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].checked.IsZero() != candidates[j].checked.IsZero() {
			return candidates[i].checked.IsZero()
		}
		if candidates[i].checked.Equal(candidates[j].checked) {
			return candidates[i].job.sourceID < candidates[j].job.sourceID
		}
		return candidates[i].checked.Before(candidates[j].checked)
	})
	if len(candidates) > free {
		candidates = candidates[:free]
	}
	out := make([]sourceProbeJob, 0, len(candidates))
	for _, item := range candidates {
		m.sourceProbeBusy[item.job.sourceID] = true
		out = append(out, item.job)
	}
	return out
}

func (m *streamManager) finishSourceProbe(sourceID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sourceProbeBusy != nil {
		delete(m.sourceProbeBusy, sourceID)
	}
}

func (m *streamManager) storeSourceProbe(job sourceProbeJob, result sourceHealth) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sourceProbes == nil {
		m.sourceProbes = map[int64]sourceProbeResult{}
	}
	status := strings.TrimSpace(result.Status)
	if status != "ok" && status != "dead" && status != "timeout" {
		status = "timeout"
	}
	m.sourceProbes[job.sourceID] = sourceProbeResult{
		StreamID:  job.streamID,
		Status:    status,
		Width:     result.Width,
		Height:    result.Height,
		Error:     strings.TrimSpace(result.Error),
		CheckedAt: time.Now(),
	}
}

func (m *streamManager) SourceProbeSnapshot() []sourceProbeSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sourceProbes) == 0 {
		return nil
	}
	out := make([]sourceProbeSnapshot, 0, len(m.sourceProbes))
	for sourceID, item := range m.sourceProbes {
		streamID, err := strconv.ParseInt(strings.TrimSpace(item.StreamID), 10, 64)
		if err != nil || streamID <= 0 || sourceID <= 0 {
			continue
		}
		checked := item.CheckedAt.UTC().Format(time.RFC3339)
		out = append(out, sourceProbeSnapshot{
			SourceID:  sourceID,
			StreamID:  streamID,
			Status:    item.Status,
			Width:     item.Width,
			Height:    item.Height,
			Error:     item.Error,
			CheckedAt: checked,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SourceID < out[j].SourceID })
	return out
}

func (m *streamManager) sourceProbeDeadLocked(sourceID int64, now time.Time) bool {
	if sourceID <= 0 || m.sourceProbes == nil {
		return false
	}
	cfg := normalizeWatchdogConfig(m.watchdogCfg)
	if !cfg.SourceProbeEnabled {
		return false
	}
	item, ok := m.sourceProbes[sourceID]
	if !ok || item.Status != "dead" || item.CheckedAt.IsZero() {
		return false
	}
	trust := time.Duration(cfg.SourceProbeEveryMin*3) * time.Minute
	if trust < 15*time.Minute {
		trust = 15 * time.Minute
	}
	return now.Sub(item.CheckedAt) <= trust
}

func (m *streamManager) retargetHonoredProbeLocked(req *startRequest, now time.Time) bool {
	if req == nil {
		return false
	}
	if !req.honorSourceProbe || req.skipAutoStart {
		return !req.skipAutoStart
	}
	if strings.TrimSpace(req.source) != "" && !m.sourceProbeDeadLocked(req.currentSourceID, now) {
		return true
	}
	dead := func(id int64) bool { return m.sourceProbeDeadLocked(id, now) }
	startIndex := req.sourceIndex
	if strings.TrimSpace(req.source) != "" && m.sourceProbeDeadLocked(req.currentSourceID, now) {
		startIndex = req.sourceIndex
	} else {
		startIndex = req.sourceIndex - 1
	}
	url, id, idx, ok := pickNextDesiredSourceWithCooldown(req.sourceOptions, startIndex, req.sourceCooldowns, now, dead)
	if !ok || strings.TrimSpace(url) == "" {
		return false
	}
	req.source = url
	req.currentSourceID = id
	req.sourceIndex = idx
	req.hostKey = sourceHostKey(url)
	return true
}

func isLiveSourceProbeStream(streamType, bouquetType string) bool {
	st := strings.ToLower(strings.TrimSpace(streamType))
	bt := strings.ToLower(strings.TrimSpace(bouquetType))
	if st == "radio" || bt == "radio" || isVODLikeStreamType(st, bt) {
		return false
	}
	return st == "live" || bt == "live"
}

func cloneHeaderMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

type sourceHealth struct {
	Status string
	Width  int
	Height int
	Error  string
}

type sourceProbePayload struct {
	Streams []struct {
		CodecType string `json:"codec_type"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
	} `json:"streams"`
}

func probeSourceHealth(job sourceProbeJob) sourceHealth {
	timeout := job.timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	source, hostHeader, err := prepareFFmpegSource(strings.TrimSpace(job.sourceURL), false)
	if err != nil || strings.TrimSpace(source) == "" {
		return sourceHealth{Status: "dead", Error: "refused"}
	}
	lower := strings.ToLower(source)
	httpSource := strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
	rwTimeout := strconv.FormatInt(timeout.Microseconds(), 10)
	args := []string{
		"-v", "error",
		"-rw_timeout", rwTimeout,
		"-probesize", "20000000",
		"-analyzeduration", "20000000",
	}
	if httpSource {
		ua := strings.TrimSpace(job.userAgent)
		if ua == "" {
			ua = "Kalyx"
		}
		args = append(args, "-user_agent", ua)
		headerLines := make([]string, 0, 4)
		if strings.TrimSpace(hostHeader) != "" {
			headerLines = append(headerLines, "Host: "+strings.TrimSpace(hostHeader))
		}
		if strings.TrimSpace(job.referrer) != "" {
			headerLines = append(headerLines, "Referer: "+strings.TrimSpace(job.referrer))
		}
		for key, val := range job.headers {
			k := strings.TrimSpace(key)
			v := strings.TrimSpace(val)
			if k == "" || v == "" {
				continue
			}
			lk := strings.ToLower(k)
			if lk == "host" || lk == "user-agent" || lk == "referer" {
				continue
			}
			headerLines = append(headerLines, k+": "+v)
		}
		if len(headerLines) > 0 {
			args = append(args, "-headers", strings.Join(headerLines, "\r\n")+"\r\n")
		}
	}
	args = append(args, "-show_entries", "stream=codec_type,width,height", "-of", "json", source)
	cmd := exec.CommandContext(ctx, resolveFFProbeBin(), args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	timedOut := ctx.Err() != nil
	if runErr != nil && (errors.Is(runErr, exec.ErrNotFound) || strings.Contains(strings.ToLower(runErr.Error()), "executable file not found")) {
		return sourceHealth{Status: "timeout", Error: "ffprobe"}
	}
	payload, parsed := parseSourceProbePayload(stdout.Bytes())
	if parsed {
		width, height, hasVideo, hasAudio := sourceProbeDimensions(payload)
		if hasVideo || hasAudio {
			return sourceHealth{Status: "ok", Width: width, Height: height}
		}
	}
	if runErr == nil && parsed {
		return sourceHealth{Status: "dead", Error: "no_video"}
	}
	status, reason := classifySourceProbeFailure(stderr.String(), runErr, timedOut)
	if status == "dead" && reason == "" {
		reason = "no_video"
	}
	return sourceHealth{Status: status, Error: reason}
}

func parseSourceProbePayload(raw []byte) (sourceProbePayload, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return sourceProbePayload{}, false
	}
	var payload sourceProbePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return sourceProbePayload{}, false
	}
	return payload, true
}

func sourceProbeDimensions(payload sourceProbePayload) (width, height int, hasVideo, hasAudio bool) {
	for _, stream := range payload.Streams {
		switch strings.ToLower(strings.TrimSpace(stream.CodecType)) {
		case "video":
			hasVideo = true
			if width == 0 && stream.Width > 0 && stream.Height > 0 {
				width = stream.Width
				height = stream.Height
			}
		case "audio":
			hasAudio = true
		}
	}
	return width, height, hasVideo, hasAudio
}

func classifySourceProbeFailure(stderr string, runErr error, timedOut bool) (string, string) {
	text := strings.ToLower(stderr)
	if runErr != nil {
		text += " " + strings.ToLower(runErr.Error())
	}
	switch {
	case strings.Contains(text, "403 forbidden"), strings.Contains(text, "server returned 403"), strings.Contains(text, "http error 403"), strings.Contains(text, "http 403"):
		return "dead", "403"
	case strings.Contains(text, "401 unauthorized"), strings.Contains(text, "server returned 401"), strings.Contains(text, "http error 401"), strings.Contains(text, "http 401"):
		return "dead", "401"
	case strings.Contains(text, "404 not found"), strings.Contains(text, "server returned 404"), strings.Contains(text, "http error 404"), strings.Contains(text, "http 404"):
		return "dead", "404"
	case strings.Contains(text, "connection refused"):
		return "dead", "refused"
	case strings.Contains(text, "no such host"), strings.Contains(text, "failed to resolve"), strings.Contains(text, "could not resolve"), strings.Contains(text, "name or service not known"):
		return "dead", "DNS"
	case strings.Contains(text, "connection reset"), strings.Contains(text, "broken pipe"):
		return "dead", "reset"
	}
	if timedOut || strings.Contains(text, "timed out") || strings.Contains(text, "timeout") || strings.Contains(text, "i/o timeout") || strings.Contains(text, "deadline exceeded") {
		return "timeout", "timeout"
	}
	if strings.Contains(text, "server returned 5") || strings.Contains(text, "http error 5") {
		return "timeout", "5xx"
	}
	return "timeout", "timeout"
}
