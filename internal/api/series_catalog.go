package api

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func episodeStoredAdded(ep map[string]any) (int64, bool) {
	if ep == nil {
		return 0, false
	}
	raw, ok := ep["added"]
	if !ok || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case float64:
		if v > 0 {
			return int64(v), true
		}
	case int:
		if v > 0 {
			return int64(v), true
		}
	case int64:
		if v > 0 {
			return v, true
		}
	case json.Number:
		n, err := v.Int64()
		if err == nil && n > 0 {
			return n, true
		}
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err == nil && n > 0 {
			return n, true
		}
	}
	return 0, false
}

func episodeAddedUnix(ep map[string]any, seriesCreated time.Time) int64 {
	if n, ok := episodeStoredAdded(ep); ok {
		return n
	}
	if !seriesCreated.IsZero() {
		return seriesCreated.Unix()
	}
	return time.Now().Unix()
}

func seriesLastModifiedUnix(created time.Time, notes string) int64 {
	best := int64(0)
	if !created.IsZero() {
		best = created.Unix()
	}
	for _, added := range seriesEpisodeAddedValues(notes) {
		if added > best {
			best = added
		}
	}
	if best <= 0 {
		return time.Now().Unix()
	}
	return best
}

func seriesEpisodeAddedValues(notes string) []int64 {
	var meta map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(notes)), &meta) != nil {
		return nil
	}
	seasons, _ := meta["seasons"].([]any)
	out := make([]int64, 0)
	for _, seasonAny := range seasons {
		season, ok := seasonAny.(map[string]any)
		if !ok {
			continue
		}
		episodes, _ := season["episodes"].([]any)
		for _, epAny := range episodes {
			ep, ok := epAny.(map[string]any)
			if !ok {
				continue
			}
			if added, ok := episodeStoredAdded(ep); ok {
				out = append(out, added)
			}
		}
	}
	return out
}

func stampNewSeriesEpisodes(oldNotes, newNotes string, now time.Time) string {
	newNotes = strings.TrimSpace(newNotes)
	if newNotes == "" || now.IsZero() {
		return newNotes
	}
	var meta map[string]any
	if json.Unmarshal([]byte(newNotes), &meta) != nil {
		return newNotes
	}
	seasons, ok := meta["seasons"].([]any)
	if !ok || len(seasons) == 0 {
		return newNotes
	}
	addedByPath, addedBySlot, knownPath, knownSlot := indexSeriesEpisodeAdded(oldNotes)
	nowUnix := strconv.FormatInt(now.Unix(), 10)
	changed := false
	for _, seasonAny := range seasons {
		season, ok := seasonAny.(map[string]any)
		if !ok {
			continue
		}
		seasonNo := anyToInt(season["season_number"])
		episodes, _ := season["episodes"].([]any)
		for _, epAny := range episodes {
			ep, ok := epAny.(map[string]any)
			if !ok {
				continue
			}
			if _, exists := episodeStoredAdded(ep); exists {
				continue
			}
			path := seriesEpisodePathKey(ep["source_url"])
			slot := seriesEpisodeSlotKey(seasonNo, anyToInt(ep["episode_number"]))
			if path != "" {
				if added, ok := addedByPath[path]; ok {
					ep["added"] = added
					changed = true
					continue
				}
				if knownPath[path] {
					continue
				}
			}
			if slot != "" {
				if added, ok := addedBySlot[slot]; ok {
					ep["added"] = added
					changed = true
					continue
				}
				if knownSlot[slot] {
					continue
				}
			}
			ep["added"] = nowUnix
			changed = true
		}
	}
	if !changed {
		return newNotes
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return newNotes
	}
	return string(raw)
}

func indexSeriesEpisodeAdded(notes string) (addedByPath map[string]string, addedBySlot map[string]string, knownPath map[string]bool, knownSlot map[string]bool) {
	addedByPath = map[string]string{}
	addedBySlot = map[string]string{}
	knownPath = map[string]bool{}
	knownSlot = map[string]bool{}
	var meta map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(notes)), &meta) != nil {
		return
	}
	seasons, _ := meta["seasons"].([]any)
	for _, seasonAny := range seasons {
		season, ok := seasonAny.(map[string]any)
		if !ok {
			continue
		}
		seasonNo := anyToInt(season["season_number"])
		episodes, _ := season["episodes"].([]any)
		for _, epAny := range episodes {
			ep, ok := epAny.(map[string]any)
			if !ok {
				continue
			}
			path := seriesEpisodePathKey(ep["source_url"])
			slot := seriesEpisodeSlotKey(seasonNo, anyToInt(ep["episode_number"]))
			if path != "" {
				knownPath[path] = true
			}
			if slot != "" {
				knownSlot[slot] = true
			}
			added, ok := episodeStoredAdded(ep)
			if !ok {
				continue
			}
			addedText := strconv.FormatInt(added, 10)
			if path != "" {
				addedByPath[path] = addedText
			}
			if slot != "" {
				addedBySlot[slot] = addedText
			}
		}
	}
	return
}

func seriesEpisodePathKey(raw any) string {
	path := normalizeAnyAbsolutePath(strings.TrimSpace(fmt.Sprint(raw)))
	if path == "<nil>" {
		return ""
	}
	return strings.ToLower(path)
}

func seriesEpisodeSlotKey(seasonNo, episodeNo int) string {
	if seasonNo <= 0 || episodeNo <= 0 {
		return ""
	}
	return strconv.Itoa(seasonNo) + ":" + strconv.Itoa(episodeNo)
}

func anyToInt(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	default:
		return 0
	}
}
