package storage

import (
	"strings"
	"testing"
)

func TestSourceSearchTokensIncludeHostPortAndURL(t *testing.T) {
	tokens := sourceSearchTokens("http://luctv3.go.ro:19994/play/a02p/index.m3u8")
	got := map[string]bool{}
	for _, token := range tokens {
		got[token] = true
	}
	for _, token := range []string{
		"luctv3.go.ro",
		"luctv3.go.ro:19994",
		"http://luctv3.go.ro:19994",
		"http://luctv3.go.ro:19994/play/a02p/index.m3u8",
	} {
		if !got[token] {
			t.Fatalf("missing search token %q in %v", token, tokens)
		}
	}
}

func TestSourceSearchTokensRedactUserinfo(t *testing.T) {
	tokens := sourceSearchTokens("http://user:secret@luctv3.go.ro:19994/play/a02p/index.m3u8")
	joined := strings.Join(tokens, " ")
	if strings.Contains(joined, "secret") {
		t.Fatalf("search tokens leaked credentials: %v", tokens)
	}
}

func TestStripIndexM3U8FromSourceURL(t *testing.T) {
	got := StripIndexM3U8FromSourceURL("http://luctv3.go.ro:19994/play/a02p/index.m3u8")
	want := "http://luctv3.go.ro:19994/play/a02p/"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	same := "http://luctv3.go.ro:19994/play/a02p/"
	if StripIndexM3U8FromSourceURL(same) != same {
		t.Fatal("url without index.m3u8 should stay unchanged")
	}
	otherHLS := "http://other.example/live/chan/index.m3u8"
	if StripIndexM3U8FromSourceURL(otherHLS) != otherHLS {
		t.Fatal("non /play/id sources must keep index.m3u8")
	}
	cluster := "https://lb.example/cluster-live/12/index.m3u8?internal_token=x"
	if StripIndexM3U8FromSourceURL(cluster) != cluster {
		t.Fatal("cluster-live urls must not be stripped")
	}
}
