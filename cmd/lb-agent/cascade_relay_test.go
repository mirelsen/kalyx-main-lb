package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRewriteRelayPlaylistKeepsPlayerOnCascade(t *testing.T) {
	body := "#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:10\n#EXTINF:2.0,\nseg10.ts?internal_token=secret\nhttps://parent.example/cluster-live/7/seg11.ts?internal_token=secret\n"
	out := rewriteRelayPlaylist(body)
	if strings.Contains(out, "parent.example") || strings.Contains(out, "internal_token") {
		t.Fatalf("playlist leaked upstream: %s", out)
	}
	if !strings.Contains(out, "seg10.ts") || !strings.Contains(out, "seg11.ts") {
		t.Fatalf("missing segment names: %s", out)
	}
}

func TestRelayPullsParentSegmentOnce(t *testing.T) {
	var playlistHits atomic.Int32
	var segmentHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			playlistHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:4\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nseg4.ts\n")
			return
		}
		segmentHits.Add(1)
		_, _ = w.Write([]byte("mpegts-bytes"))
	}))
	defer srv.Close()

	hub := newCascadeRelay()
	feed := hub.touch("7", srv.URL+"/cluster-live/7/index.m3u8?internal_token=t")
	deadline := time.Now().Add(3 * time.Second)
	var blob []byte
	for time.Now().Before(deadline) {
		_, _, _, segs := feed.snapshot()
		if got, ok := segs["seg4.ts"]; ok {
			blob = got
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if string(blob) != "mpegts-bytes" {
		t.Fatalf("segment = %q", blob)
	}
	_, _, _, again := feed.snapshot()
	if string(again["seg4.ts"]) != "mpegts-bytes" {
		t.Fatal("second read missed cache")
	}
	if segmentHits.Load() != 1 {
		t.Fatalf("segment fetches = %d, want 1", segmentHits.Load())
	}
}

func TestIsClusterRelayURL(t *testing.T) {
	if !isClusterRelayURL("https://lb.example/cluster-live/12/index.m3u8?internal_token=x") {
		t.Fatal("expected relay url")
	}
	if isClusterRelayURL("https://provider.example/live/stream.ts") {
		t.Fatal("provider url is not a cascade relay")
	}
}
