package api

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestEpisodeAddedUsesStoredTimeOrSeriesCreated(t *testing.T) {
	created := time.Unix(1_700_000_000, 0).UTC()
	if got := episodeAddedUnix(map[string]any{"added": "1710000000"}, created); got != 1710000000 {
		t.Fatalf("stored added = %d", got)
	}
	if got := episodeAddedUnix(map[string]any{}, created); got != created.Unix() {
		t.Fatalf("fallback added = %d", got)
	}
}

func TestSeriesLastModifiedUsesNewestEpisode(t *testing.T) {
	created := time.Unix(1_700_000_000, 0).UTC()
	notes := `{"seasons":[{"season_number":1,"episodes":[{"episode_number":1,"added":"1700000000"},{"episode_number":2,"added":"1711111111"}]}]}`
	if got := seriesLastModifiedUnix(created, notes); got != 1711111111 {
		t.Fatalf("last modified = %d", got)
	}
	if got := seriesLastModifiedUnix(created, `{"plot":"x"}`); got != created.Unix() {
		t.Fatalf("series without episodes = %d", got)
	}
}

func TestStampNewSeriesEpisodesKeepsOldAndMarksOnlyNew(t *testing.T) {
	now := time.Unix(1_720_000_000, 0).UTC()
	oldNotes := `{"seasons":[{"season_number":1,"episodes":[{"episode_number":1,"source_url":"/home/a.mkv","added":"1700000000"},{"episode_number":2,"source_url":"/home/b.mkv"}]}]}`
	newNotes := `{"seasons":[{"season_number":1,"episodes":[{"episode_number":1,"source_url":"/home/a.mkv","title":"One"},{"episode_number":2,"source_url":"/home/b.mkv"},{"episode_number":3,"source_url":"/home/c.mkv"}]}]}`
	got := stampNewSeriesEpisodes(oldNotes, newNotes, now)
	if !strings.Contains(got, `"added":"1700000000"`) {
		t.Fatalf("lost stored added: %s", got)
	}
	if strings.Contains(got, `"source_url":"/home/b.mkv","added"`) || strings.Count(got, `"added"`) != 2 {
		t.Fatalf("old episode without a date was stamped: %s", got)
	}
	if !strings.Contains(got, `"added":"`+strconv.FormatInt(now.Unix(), 10)+`"`) {
		t.Fatalf("new episode was not stamped: %s", got)
	}
}
