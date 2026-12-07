package api

import "testing"

func TestUsesDirectFilePlayback(t *testing.T) {
	if !usesDirectFilePlayback("series", "", "") {
		t.Fatal("series should use direct file playback")
	}
	if !usesDirectFilePlayback("", "vod", "") {
		t.Fatal("vod bouquet should use direct file playback")
	}
	if !usesDirectFilePlayback("", "", "direct_source") {
		t.Fatal("direct_source should use direct file playback")
	}
	if usesDirectFilePlayback("live", "live", "live") {
		t.Fatal("live should keep ffmpeg profile")
	}
}
