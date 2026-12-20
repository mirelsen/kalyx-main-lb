package api

import (
	"testing"

	"kalyx/internal/storage"
)

func TestExtractLineIDResetISP(t *testing.T) {
	id, err := extractLineID("/api/lines/42/reset-isp")
	if err != nil {
		t.Fatalf("extractLineID reset-isp: %v", err)
	}
	if id != 42 {
		t.Fatalf("extractLineID reset-isp id=%d", id)
	}
	killID, err := extractLineID("/api/lines/42/kill")
	if err != nil {
		t.Fatalf("extractLineID kill: %v", err)
	}
	if killID != 42 {
		t.Fatalf("extractLineID kill id=%d", killID)
	}
}

func TestPlaybackTargetHost(t *testing.T) {
	cases := map[string]string{
		"https://uk.satechisinfrezaitalia.eu:8088/live/x": "uk.satechisinfrezaitalia.eu",
		"http://straine.k2026.eu/live/x":                  "straine.k2026.eu",
		"zet10.k2026.eu:8088":                             "zet10.k2026.eu",
		"":                                                "",
	}
	for raw, want := range cases {
		if got := playbackTargetHost(raw); got != want {
			t.Fatalf("playbackTargetHost(%q)=%q want %q", raw, got, want)
		}
	}
}

func TestDisplayNameForServedByLB(t *testing.T) {
	s := &Server{}
	nodes := []storage.LBNode{
		{ID: 14, Name: "UK-EXTOSY"},
		{ID: 6, Name: "STRAINE"},
	}
	if got := s.displayNameForServedByLB(nodes, "14"); got != "UK-EXTOSY" {
		t.Fatalf("numeric lb id resolved to %q", got)
	}
	if got := s.displayNameForServedByLB(nodes, "straine"); got != "STRAINE" {
		t.Fatalf("name lb id resolved to %q", got)
	}
}
