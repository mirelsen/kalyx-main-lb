package main

import "testing"

func TestResolveDirectPlaybackSourceIgnoresFFmpegProfile(t *testing.T) {
	m := &streamManager{
		desiredMeta: map[string]desiredAutoStartStream{
			"475202007": {
				ID:              "475202007",
				SourceURL:       "/home2/American Gods/Season 02/S02E07.mp4",
				FFmpegProfileID: "ondemand",
				StreamType:      "series",
				BouquetType:     "series",
			},
			"21280": {
				ID:              "21280",
				SourceURL:       "/home2/Secrets.mp4",
				FFmpegProfileID: "ondemand",
				StreamType:      "direct_source",
				BouquetType:     "vod",
			},
			"100": {
				ID:              "100",
				SourceURL:       "http://example.invalid/live.ts",
				FFmpegProfileID: "ondemand",
				StreamType:      "live",
				BouquetType:     "live",
			},
		},
	}
	got, ok := m.ResolveDirectPlaybackSource("475202007")
	if !ok || got != "/home2/American Gods/Season 02/S02E07.mp4" {
		t.Fatalf("series with ondemand profile: ok=%v source=%q", ok, got)
	}
	got, ok = m.ResolveDirectPlaybackSource("21280")
	if !ok || got != "/home2/Secrets.mp4" {
		t.Fatalf("direct_source vod with ondemand profile: ok=%v source=%q", ok, got)
	}
	if _, ok = m.ResolveDirectPlaybackSource("100"); ok {
		t.Fatal("live stream must not be treated as direct file playback")
	}
}

func TestNormalizeLivePlaybackAssetAddsTSForBareStreamID(t *testing.T) {
	if got := normalizeLivePlaybackAsset("1", "1"); got != "1.ts" {
		t.Fatalf("bare stream id = %q", got)
	}
	if got := normalizeLivePlaybackAsset("1.m3u8", "1"); got != "1.m3u8" {
		t.Fatalf("m3u8 asset = %q", got)
	}
	if got := normalizeLivePlaybackAsset("00005.ts", "1"); got != "00005.ts" {
		t.Fatalf("segment asset = %q", got)
	}
}
