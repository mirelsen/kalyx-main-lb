package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type desiredArchiveStream struct {
	ID           string `json:"id"`
	SourceURL    string `json:"source_url"`
	ArchiveHours int    `json:"archive_hours"`
	UserAgent    string `json:"user_agent"`
	HTTPReferrer string `json:"http_referrer"`
}

type archiveProc struct {
	cancel context.CancelFunc
	cmd    *exec.Cmd
	hours  int
	source string
}

type archiveManager struct {
	mu        sync.Mutex
	ffmpegBin string
	root      string
	procs     map[string]*archiveProc
	desired   map[string]desiredArchiveStream
}

func newArchiveManager(ffmpegBin, root string) *archiveManager {
	if strings.TrimSpace(root) == "" {
		root = "/var/lib/kalyx/archive"
	}
	_ = os.MkdirAll(root, 0o755)
	m := &archiveManager{
		ffmpegBin: ffmpegBin,
		root:      root,
		procs:     map[string]*archiveProc{},
		desired:   map[string]desiredArchiveStream{},
	}
	go m.retentionLoop()
	return m
}

func (m *archiveManager) Reconcile(items []desiredArchiveStream) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := map[string]desiredArchiveStream{}
	keep := map[string]bool{}
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		if id == "" || strings.TrimSpace(item.SourceURL) == "" {
			continue
		}
		if item.ArchiveHours <= 0 {
			item.ArchiveHours = 24
		}
		next[id] = item
		keep[id] = true
		cur, exists := m.procs[id]
		if exists && cur.source == item.SourceURL && cur.hours == item.ArchiveHours {
			continue
		}
		if exists {
			cur.cancel()
			delete(m.procs, id)
		}
		if proc, err := m.startLocked(item); err != nil {
			log.Printf("archive start failed stream_id=%s err=%v", id, err)
		} else {
			m.procs[id] = proc
		}
	}
	for id, proc := range m.procs {
		if !keep[id] {
			proc.cancel()
			delete(m.procs, id)
		}
	}
	m.desired = next
}

func (m *archiveManager) startLocked(item desiredArchiveStream) (*archiveProc, error) {
	dir := filepath.Join(m.root, item.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	pattern := filepath.Join(dir, "%Y%m%d%H%M%S.ts")
	args := []string{"-hide_banner", "-nostats"}
	if strings.TrimSpace(item.UserAgent) != "" {
		args = append(args, "-user_agent", item.UserAgent)
	}
	if strings.TrimSpace(item.HTTPReferrer) != "" {
		args = append(args, "-headers", "Referer: "+item.HTTPReferrer+"\r\n")
	}
	args = append(args, "-i", item.SourceURL, "-c", "copy", "-f", "segment", "-segment_time", "10", "-strftime", "1", pattern)
	cmd := exec.CommandContext(ctx, resolveFFMPEGBin(m.ffmpegBin), args...)
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return &archiveProc{cancel: cancel, cmd: cmd, hours: item.ArchiveHours, source: item.SourceURL}, nil
}

func (m *archiveManager) retentionLoop() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		m.mu.Lock()
		desired := make(map[string]desiredArchiveStream, len(m.desired))
		for k, v := range m.desired {
			desired[k] = v
		}
		root := m.root
		m.mu.Unlock()
		for id, item := range desired {
			cutoff := time.Now().Add(-time.Duration(item.ArchiveHours) * time.Hour)
			dir := filepath.Join(root, id)
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				name := entry.Name()
				if !strings.HasSuffix(name, ".ts") {
					continue
				}
				stamp := strings.TrimSuffix(name, ".ts")
				t, err := time.ParseInLocation("20060102150405", stamp, time.Local)
				if err != nil {
					continue
				}
				if t.Before(cutoff) {
					_ = os.Remove(filepath.Join(dir, name))
				}
			}
		}
	}
}

func (m *archiveManager) Serve(w http.ResponseWriter, streamID string, startUnix, durationSec int64) {
	if durationSec <= 0 {
		durationSec = 3600
	}
	start := time.Unix(startUnix, 0)
	end := start.Add(time.Duration(durationSec) * time.Second)
	dir := filepath.Join(m.root, streamID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		http.Error(w, "archive not found", http.StatusNotFound)
		return
	}
	type seg struct {
		name string
		at   time.Time
	}
	segs := make([]seg, 0)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".ts") {
			continue
		}
		stamp := strings.TrimSuffix(entry.Name(), ".ts")
		t, err := time.ParseInLocation("20060102150405", stamp, time.Local)
		if err != nil {
			continue
		}
		if !t.Before(start) && t.Before(end) {
			segs = append(segs, seg{name: entry.Name(), at: t})
		}
	}
	sort.Slice(segs, func(i, j int) bool { return segs[i].at.Before(segs[j].at) })
	if len(segs) == 0 {
		http.Error(w, "archive window empty", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:10\n#EXT-X-PLAYLIST-TYPE:VOD\n")
	for _, s := range segs {
		_, _ = fmt.Fprintf(w, "#EXTINF:10.0,\n/archive-file/%s/%s\n", streamID, s.name)
	}
	_, _ = io.WriteString(w, "#EXT-X-ENDLIST\n")
}

func (m *archiveManager) ServeFile(w http.ResponseWriter, streamID, name string) {
	name = filepath.Base(name)
	if !strings.HasSuffix(name, ".ts") {
		http.Error(w, "invalid segment", http.StatusBadRequest)
		return
	}
	path := filepath.Join(m.root, streamID, name)
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "segment missing", http.StatusNotFound)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "video/mp2t")
	_, _ = io.Copy(w, bufio.NewReader(f))
}

func parseArchivePath(path string) (token, streamID string, startUnix, durationSec int64, ok bool) {
	// /archive/{jwt}/{stream_id}/{start}/{duration}.m3u8
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 5 {
		return "", "", 0, 0, false
	}
	token = parts[1]
	streamID = parts[2]
	startUnix, _ = strconv.ParseInt(parts[3], 10, 64)
	durRaw := strings.TrimSuffix(parts[4], ".m3u8")
	durRaw = strings.TrimSuffix(durRaw, ".ts")
	durationSec, _ = strconv.ParseInt(durRaw, 10, 64)
	if token == "" || streamID == "" || startUnix <= 0 {
		return "", "", 0, 0, false
	}
	return token, streamID, startUnix, durationSec, true
}
