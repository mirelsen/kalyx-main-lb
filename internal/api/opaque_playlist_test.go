package api

import "testing"

func TestOpaquePlaylistURLModeUsesXtreamPaths(t *testing.T) {
	if got := opaquePlaylistURLMode("", "user", "secret"); got != playlistURLModeXtreamTS {
		t.Fatalf("p/key playlist should use xtream paths, got %q", got)
	}
	if got := opaquePlaylistURLMode(playlistURLModeXtreamHLS, "user", "secret"); got != playlistURLModeXtreamHLS {
		t.Fatalf("explicit hls mode should stay, got %q", got)
	}
	if got := opaquePlaylistURLMode("", "user", ""); got != "" {
		t.Fatalf("missing password should keep token urls, got %q", got)
	}
}
