package main

import (
	"strings"
	"testing"
	"time"
)

func TestClampOnDemandProbeArgsRaisesSmallerProfile(t *testing.T) {
	got := clampOnDemandProbeArgs([]string{"-probesize", "512000", "-analyzeduration", "400000", "-user_agent", "Kalyx"})
	if got[1] != "20000000" || got[3] != "20000000" {
		t.Fatalf("smaller profile was not raised: %#v", got)
	}
}

func TestClampOnDemandProbeArgsCapsLargeProfile(t *testing.T) {
	got := clampOnDemandProbeArgs([]string{"-probesize", "30000000", "-analyzeduration", "30000000"})
	if got[1] != "20000000" || got[3] != "20000000" {
		t.Fatalf("large profile was not capped: %#v", got)
	}
}

func TestClampOnDemandProbeArgsAddsMissingFlags(t *testing.T) {
	got := clampOnDemandProbeArgs([]string{"-user_agent", "Kalyx"})
	joined := strings.Join(got, " ")
	if !strings.Contains(joined, "-probesize 20000000") || !strings.Contains(joined, "-analyzeduration 20000000") {
		t.Fatalf("missing probe flags: %#v", got)
	}
}

func TestChooseSegmentStartsAtNewestReadyFile(t *testing.T) {
	now := time.Now()
	files := []segmentSnapshot{
		{path: "00000.ts", size: 1000, modTime: now},
		{path: "00001.ts", size: 50, modTime: now.Add(time.Second)},
	}
	path, offset, wait := chooseSegmentToRead(files, "", 0)
	if wait || path != "00001.ts" || offset != 0 {
		t.Fatalf("cold choice = %s %d wait=%v", path, offset, wait)
	}
}

func TestChooseSegmentFinishesCurrentBeforeNewer(t *testing.T) {
	now := time.Now()
	files := []segmentSnapshot{
		{path: "00000.ts", size: 1000, modTime: now},
		{path: "00001.ts", size: 20, modTime: now.Add(time.Second)},
	}
	path, offset, wait := chooseSegmentToRead(files, "00000.ts", 400)
	if wait || path != "00000.ts" || offset != 400 {
		t.Fatalf("should finish current, got %s %d wait=%v", path, offset, wait)
	}
	path, offset, wait = chooseSegmentToRead(files, "00000.ts", 1000)
	if wait || path != "00001.ts" || offset != 0 {
		t.Fatalf("should advance, got %s %d wait=%v", path, offset, wait)
	}
}

func TestChooseSegmentWaitsUntilFirstByte(t *testing.T) {
	files := []segmentSnapshot{{path: "00000.ts", size: 0, modTime: time.Now()}}
	_, _, wait := chooseSegmentToRead(files, "", 0)
	if !wait {
		t.Fatalf("empty first segment should wait")
	}
}

func TestProbeCandidatesSkipSingleSource(t *testing.T) {
	req := startRequest{sourceOptions: []desiredStreamSource{{SourceURL: "http://a"}}}
	if got := probeCandidateIndexes(req, time.Now()); got != nil {
		t.Fatalf("single source should not be probed: %#v", got)
	}
}

func TestProbeCandidatesPreferCurrentAndSkipCooldown(t *testing.T) {
	now := time.Now()
	req := startRequest{
		sourceIndex: 1,
		sourceOptions: []desiredStreamSource{
			{SourceURL: "http://a"},
			{SourceURL: "http://b"},
			{SourceURL: "http://c"},
			{SourceURL: "http://d"},
		},
		sourceCooldowns: map[int]time.Time{2: now.Add(time.Minute)},
	}
	got := probeCandidateIndexes(req, now)
	if len(got) != 3 || got[0] != 1 || got[1] != 3 || got[2] != 0 {
		t.Fatalf("candidates = %#v", got)
	}
}
