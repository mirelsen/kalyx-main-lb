package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Cascade LBs whose source is another LB's /cluster-live/ output must not
// start ffmpeg. One poller pulls the parent playlist and the newest segments;
// every local viewer reads that cache.

const (
	relaySegmentKeep  = 3
	relaySegmentMax   = 12 << 20
	relayIdleStop     = 20 * time.Second
	relayPollEvery    = 450 * time.Millisecond
	relayPlaylistWait = 12 * time.Second
)

func isClusterRelayURL(raw string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(raw)), "/cluster-live/")
}

type cascadeRelay struct {
	mu     sync.Mutex
	feeds  map[string]*relayFeed
	client *http.Client
}

func newCascadeRelay() *cascadeRelay {
	return &cascadeRelay{
		feeds: map[string]*relayFeed{},
		client: &http.Client{
			Timeout: 20 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
				MaxIdleConnsPerHost: 4,
				IdleConnTimeout:     30 * time.Second,
			},
		},
	}
}

type relayFeed struct {
	id       string
	mu       sync.Mutex
	source   string
	playlist string
	seq      int64
	target   float64
	segments map[string][]byte
	order    []string
	lastHit  time.Time
	updated  time.Time
	lastErr  string
}

func (h *cascadeRelay) touch(streamID, source string) *relayFeed {
	streamID = strings.TrimSpace(streamID)
	source = strings.TrimSpace(source)
	if streamID == "" || source == "" {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	feed := h.feeds[streamID]
	if feed == nil {
		feed = &relayFeed{
			id:       streamID,
			source:   source,
			segments: map[string][]byte{},
			lastHit:  time.Now(),
		}
		h.feeds[streamID] = feed
		go h.run(feed)
		return feed
	}
	feed.mu.Lock()
	feed.source = source
	feed.lastHit = time.Now()
	feed.mu.Unlock()
	return feed
}

func (h *cascadeRelay) run(feed *relayFeed) {
	h.poll(feed)
	ticker := time.NewTicker(relayPollEvery)
	defer ticker.Stop()
	for {
		feed.mu.Lock()
		idle := time.Since(feed.lastHit) > relayIdleStop
		feed.mu.Unlock()
		if idle {
			h.mu.Lock()
			if h.feeds[feed.id] == feed {
				delete(h.feeds, feed.id)
			}
			h.mu.Unlock()
			return
		}
		h.poll(feed)
		<-ticker.C
	}
}

func (h *cascadeRelay) poll(feed *relayFeed) {
	feed.mu.Lock()
	source := feed.source
	feed.mu.Unlock()
	if source == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	body, err := h.get(ctx, source)
	cancel()
	if err != nil {
		feed.mu.Lock()
		feed.lastErr = err.Error()
		feed.mu.Unlock()
		return
	}
	parsed, err := parseRelayPlaylist(source, string(body))
	if err != nil {
		feed.mu.Lock()
		feed.lastErr = err.Error()
		feed.mu.Unlock()
		return
	}
	start := 0
	if len(parsed.segments) > 2 {
		start = len(parsed.segments) - 2
	}
	downloaded := map[string][]byte{}
	for _, seg := range parsed.segments[start:] {
		feed.mu.Lock()
		_, have := feed.segments[seg.name]
		feed.mu.Unlock()
		if have {
			continue
		}
		ctx, cancel = context.WithTimeout(context.Background(), 15*time.Second)
		blob, getErr := h.get(ctx, seg.url)
		cancel()
		if getErr != nil || len(blob) == 0 || len(blob) > relaySegmentMax {
			continue
		}
		downloaded[seg.name] = blob
	}
	feed.mu.Lock()
	feed.playlist = string(body)
	feed.seq = parsed.seq
	feed.target = parsed.target
	feed.updated = time.Now()
	feed.lastErr = ""
	for name, blob := range downloaded {
		feed.segments[name] = blob
		feed.order = append(feed.order, name)
	}
	if len(feed.order) > relaySegmentKeep+4 {
		drop := len(feed.order) - relaySegmentKeep
		for _, name := range feed.order[:drop] {
			delete(feed.segments, name)
		}
		feed.order = append([]string(nil), feed.order[drop:]...)
	}
	feed.mu.Unlock()
}

func (h *cascadeRelay) get(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, relaySegmentMax+1))
}

type relayPlaylist struct {
	segments []relaySegmentRef
	seq      int64
	target   float64
}

type relaySegmentRef struct {
	name string
	url  string
}

func parseRelayPlaylist(manifestURL, body string) (relayPlaylist, error) {
	base, err := neturl.Parse(strings.TrimSpace(manifestURL))
	if err != nil {
		return relayPlaylist{}, err
	}
	out := relayPlaylist{}
	for _, rawLine := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			if strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:") {
				if n, convErr := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:")), 10, 64); convErr == nil {
					out.seq = n
				}
			}
			if strings.HasPrefix(line, "#EXT-X-TARGETDURATION:") {
				if n, convErr := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:")), 64); convErr == nil && n > 0 {
					out.target = n
				}
			}
			continue
		}
		ref, parseErr := neturl.Parse(line)
		if parseErr != nil {
			continue
		}
		abs := base.ResolveReference(ref)
		name := path.Base(abs.Path)
		if name == "" || name == "." || name == "/" {
			continue
		}
		out.segments = append(out.segments, relaySegmentRef{name: name, url: abs.String()})
	}
	if len(out.segments) == 0 {
		return out, fmt.Errorf("empty relay playlist")
	}
	return out, nil
}

func rewriteRelayPlaylist(body string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for i, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		ref, err := neturl.Parse(line)
		name := line
		if err == nil && ref.Path != "" {
			name = path.Base(ref.Path)
		} else if slash := strings.LastIndex(name, "/"); slash >= 0 {
			name = name[slash+1:]
		}
		if q := strings.Index(name, "?"); q >= 0 {
			name = name[:q]
		}
		lines[i] = name
	}
	return strings.Join(lines, "\n")
}

func (f *relayFeed) waitPlaylist(ctx context.Context) (string, int64, float64, error) {
	deadline := time.Now().Add(relayPlaylistWait)
	for {
		f.mu.Lock()
		playlist := f.playlist
		seq := f.seq
		target := f.target
		lastErr := f.lastErr
		f.lastHit = time.Now()
		f.mu.Unlock()
		if strings.TrimSpace(playlist) != "" {
			return playlist, seq, target, nil
		}
		if time.Now().After(deadline) {
			if strings.TrimSpace(lastErr) != "" {
				return "", 0, 0, errors.New(lastErr)
			}
			return "", 0, 0, fmt.Errorf("relay playlist not ready")
		}
		select {
		case <-ctx.Done():
			return "", 0, 0, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (f *relayFeed) snapshot() (playlist string, seq int64, target float64, segments map[string][]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastHit = time.Now()
	copied := make(map[string][]byte, len(f.segments))
	for name, blob := range f.segments {
		copied[name] = blob
	}
	return f.playlist, f.seq, f.target, copied
}

func (m *streamManager) RelayUpstream(streamID string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.relayUpstreamLocked(streamID)
}

func (m *streamManager) relayUpstreamLocked(streamID string) (string, bool) {
	item, ok := m.desiredMeta[strings.TrimSpace(streamID)]
	if !ok {
		return "", false
	}
	sources := normalizeDesiredSources(item.Sources, strings.TrimSpace(item.SourceURL))
	sourceURL, _, _ := pickDesiredSource(sources, 0)
	sourceURL = strings.TrimSpace(sourceURL)
	if !isClusterRelayURL(sourceURL) {
		return "", false
	}
	return sourceURL, true
}

func (m *streamManager) ServeRelay(w http.ResponseWriter, r *http.Request, streamID, asset, upstream string, checkAccess func() error) error {
	if m.relay == nil {
		m.relay = newCascadeRelay()
	}
	feed := m.relay.touch(streamID, upstream)
	if feed == nil {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return fmt.Errorf("missing relay feed")
	}
	asset = strings.TrimSpace(asset)
	lower := strings.ToLower(asset)
	if strings.HasSuffix(lower, ".m3u8") {
		playlist, _, _, err := feed.waitPlaylist(r.Context())
		if err != nil {
			http.Error(w, "stream not ready", http.StatusNotFound)
			return err
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		_, err = w.Write([]byte(rewriteRelayPlaylist(playlist)))
		return err
	}
	if strings.EqualFold(asset, streamID+".ts") {
		return serveContinuousTSFromRelay(w, r, feed, checkAccess)
	}
	if strings.HasSuffix(lower, ".ts") {
		deadline := time.Now().Add(8 * time.Second)
		for {
			_, _, _, segs := feed.snapshot()
			if blob, ok := segs[asset]; ok {
				w.Header().Set("Content-Type", "video/mp2t")
				w.Header().Set("Cache-Control", "no-store")
				_, err := w.Write(blob)
				return err
			}
			if time.Now().After(deadline) || r.Context().Err() != nil {
				http.Error(w, "stream not ready", http.StatusNotFound)
				return fmt.Errorf("relay segment missing")
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	http.Error(w, "stream not ready", http.StatusNotFound)
	return fmt.Errorf("unsupported relay asset")
}

func (m *streamManager) ServeRelayCluster(w http.ResponseWriter, r *http.Request, asset, upstream, internalToken string) {
	if m.relay == nil {
		m.relay = newCascadeRelay()
	}
	streamID := ""
	if u, err := neturl.Parse(upstream); err == nil {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		for i := 0; i < len(parts)-1; i++ {
			if parts[i] == "cluster-live" {
				streamID = parts[i+1]
				break
			}
		}
	}
	feed := m.relay.touch(streamID, upstream)
	if feed == nil {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	if strings.HasSuffix(strings.ToLower(asset), ".m3u8") {
		playlist, _, _, err := feed.waitPlaylist(r.Context())
		if err != nil {
			http.Error(w, "stream not ready", http.StatusNotFound)
			return
		}
		rewritten := rewriteRelayPlaylist(playlist)
		if token := strings.TrimSpace(internalToken); token != "" {
			lines := strings.Split(rewritten, "\n")
			escaped := neturl.QueryEscape(token)
			for i, line := range lines {
				trim := strings.TrimSpace(line)
				if trim == "" || strings.HasPrefix(trim, "#") {
					continue
				}
				lines[i] = trim + "?internal_token=" + escaped
			}
			rewritten = strings.Join(lines, "\n")
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(rewritten))
		return
	}
	deadline := time.Now().Add(8 * time.Second)
	name := path.Base(asset)
	for {
		_, _, _, segs := feed.snapshot()
		if blob, ok := segs[name]; ok {
			if strings.HasSuffix(strings.ToLower(name), ".ts") {
				w.Header().Set("Content-Type", "video/mp2t")
			}
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(blob)
			return
		}
		if time.Now().After(deadline) || r.Context().Err() != nil {
			http.Error(w, "stream not ready", http.StatusNotFound)
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func serveContinuousTSFromRelay(w http.ResponseWriter, r *http.Request, feed *relayFeed, checkAccess func() error) error {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", "0")
		if r.ProtoMajor == 1 {
			w.Header().Set("Connection", "keep-alive")
		}
		w.WriteHeader(http.StatusOK)
		return nil
	}
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	lastSequence := int64(-1)
	nextAccessCheck := time.Time{}
	for {
		select {
		case <-r.Context().Done():
			return r.Context().Err()
		default:
		}
		now := time.Now()
		if checkAccess != nil && (nextAccessCheck.IsZero() || now.After(nextAccessCheck)) {
			if err := checkAccess(); err != nil {
				return context.Canceled
			}
			nextAccessCheck = now.Add(2 * time.Second)
		}
		playlist, seq, target, segs := feed.snapshot()
		if strings.TrimSpace(playlist) == "" {
			select {
			case <-r.Context().Done():
				return r.Context().Err()
			case <-time.After(400 * time.Millisecond):
			}
			continue
		}
		parsed, err := parseRelayPlaylist(feedSource(feed), playlist)
		if err != nil {
			time.Sleep(400 * time.Millisecond)
			continue
		}
		if seq > 0 {
			parsed.seq = seq
		}
		if target > 0 {
			parsed.target = target
		}
		if parsed.seq > lastSequence+1 {
			lastSequence = parsed.seq - 1
		}
		streamedAny := false
		for idx, seg := range parsed.segments {
			itemSeq := parsed.seq + int64(idx)
			if itemSeq <= lastSequence {
				continue
			}
			blob, ok := segs[seg.name]
			if !ok || len(blob) == 0 {
				continue
			}
			if _, err := w.Write(blob); err != nil {
				return err
			}
			lastSequence = itemSeq
			streamedAny = true
			if flusher != nil {
				flusher.Flush()
			}
		}
		sleepFor := 500 * time.Millisecond
		if parsed.target > 0 {
			sleepFor = time.Duration(parsed.target * 0.45 * float64(time.Second))
			if sleepFor < 350*time.Millisecond {
				sleepFor = 350 * time.Millisecond
			}
			if sleepFor > 2*time.Second {
				sleepFor = 2 * time.Second
			}
		} else if streamedAny {
			sleepFor = 300 * time.Millisecond
		}
		select {
		case <-r.Context().Done():
			return r.Context().Err()
		case <-time.After(sleepFor):
		}
	}
}

func feedSource(feed *relayFeed) string {
	feed.mu.Lock()
	defer feed.mu.Unlock()
	return feed.source
}
