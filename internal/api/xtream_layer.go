package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"kalyx/internal/storage"
)

var xtreamSymbolFallback = map[rune]string{
	0x2605:  "⭐",      // ★ -> colored star style
	0x2B50:  "⭐",      // ⭐
	0x26BD:  "⚽",      // ⚽ soccer ball
	0x2728:  "✦",      // ✨
	0x2713:  "[OK]",   // ✓
	0x2714:  "[OK]",   // ✔
	0x2716:  "[X]",    // ✖
	0x274C:  "[X]",    // ❌
	0x26A0:  "[!]",    // ⚠
	0x1F525: "[HOT]",  // 🔥
	0x1F4A5: "[BOOM]", // 💥
}

var xtreamUnicodeTokenPattern = regexp.MustCompile(`(?i)\[u\+([0-9a-f]{4,6})\]`)

func decodeUnicodeCodepointTokens(v string) string {
	if strings.TrimSpace(v) == "" {
		return v
	}
	return xtreamUnicodeTokenPattern.ReplaceAllStringFunc(v, func(token string) string {
		match := xtreamUnicodeTokenPattern.FindStringSubmatch(token)
		if len(match) != 2 {
			return token
		}
		code, err := strconv.ParseInt(match[1], 16, 32)
		if err != nil || code <= 0 {
			return token
		}
		r := rune(code)
		if !utf8.ValidRune(r) {
			return token
		}
		return string(r)
	})
}

type xtreamCategory struct {
	CategoryID   string `json:"category_id"`
	CategoryName string `json:"category_name"`
	ParentID     int    `json:"parent_id"`
}

type xtreamLiveStream struct {
	Num               int    `json:"num"`
	Name              string `json:"name"`
	StreamType        string `json:"stream_type"`
	StreamID          int64  `json:"stream_id"`
	StreamIcon        string `json:"stream_icon"`
	EPGChannelID      any    `json:"epg_channel_id"`
	Added             string `json:"added"`
	CategoryID        string `json:"category_id"`
	CustomSID         string `json:"custom_sid"`
	TVArchive         int    `json:"tv_archive"`
	DirectSource      string `json:"direct_source"`
	TVArchiveDuration int    `json:"tv_archive_duration"`
}

type xtreamVodStream struct {
	Num                int     `json:"num"`
	Name               string  `json:"name"`
	StreamType         string  `json:"stream_type"`
	StreamID           int64   `json:"stream_id"`
	StreamIcon         string  `json:"stream_icon"`
	Rating             string  `json:"rating"`
	Rating5Based       float64 `json:"rating_5based"`
	Added              string  `json:"added"`
	CategoryID         string  `json:"category_id"`
	ContainerExtension string  `json:"container_extension"`
	CustomSID          string  `json:"custom_sid"`
	DirectSource       string  `json:"direct_source"`
}

type xtreamSeriesItem struct {
	Num            int      `json:"num"`
	Name           string   `json:"name"`
	SeriesID       int64    `json:"series_id"`
	Cover          string   `json:"cover"`
	Plot           string   `json:"plot"`
	Cast           string   `json:"cast"`
	Director       string   `json:"director"`
	Genre          string   `json:"genre"`
	ReleaseDate    string   `json:"releaseDate"`
	LastModified   string   `json:"last_modified"`
	Rating         string   `json:"rating"`
	Rating5Based   float64  `json:"rating_5based"`
	BackdropPath   []string `json:"backdrop_path"`
	YoutubeTrailer string   `json:"youtube_trailer"`
	EpisodeRunTime string   `json:"episode_run_time"`
	CategoryID     string   `json:"category_id"`
}

type xtreamUserInfo struct {
	Username             string   `json:"username"`
	Password             string   `json:"password"`
	Message              string   `json:"message"`
	Auth                 int      `json:"auth"`
	Status               string   `json:"status"`
	ExpDate              string   `json:"exp_date"`
	IsTrial              string   `json:"is_trial"`
	ActiveCons           string   `json:"active_cons"`
	CreatedAt            string   `json:"created_at"`
	MaxConnections       string   `json:"max_connections"`
	AllowedOutputFormats []string `json:"allowed_output_formats"`
}

type xtreamServerInfo struct {
	URL            string `json:"url"`
	Port           string `json:"port"`
	HTTPSPort      string `json:"https_port"`
	ServerProtocol string `json:"server_protocol"`
	RTMPPort       string `json:"rtmp_port"`
	Timezone       string `json:"timezone"`
	TimestampNow   int64  `json:"timestamp_now"`
	TimeNow        string `json:"time_now"`
}

type xtreamBaseLogin struct {
	UserInfo   xtreamUserInfo   `json:"user_info"`
	ServerInfo xtreamServerInfo `json:"server_info"`
}

type xtreamLineStream struct {
	ID        int64
	Name      string
	Type      string
	LogoURL   string
	EPGID     string
	BouquetID int64
	ListOrder int
	CreatedAt time.Time
}

func xtreamCatalogUnix(t time.Time) string {
	if t.IsZero() {
		return strconv.FormatInt(time.Now().Unix(), 10)
	}
	return strconv.FormatInt(t.Unix(), 10)
}

func sortXtreamVodByAddedDesc(out []xtreamVodStream) {
	sort.SliceStable(out, func(i, j int) bool {
		ii, _ := strconv.ParseInt(out[i].Added, 10, 64)
		jj, _ := strconv.ParseInt(out[j].Added, 10, 64)
		if ii != jj {
			return ii > jj
		}
		return out[i].StreamID > out[j].StreamID
	})
	for i := range out {
		out[i].Num = i + 1
	}
}

func sortXtreamSeriesByModifiedDesc(out []xtreamSeriesItem) {
	sort.SliceStable(out, func(i, j int) bool {
		ii, _ := strconv.ParseInt(out[i].LastModified, 10, 64)
		jj, _ := strconv.ParseInt(out[j].LastModified, 10, 64)
		if ii != jj {
			return ii > jj
		}
		return out[i].SeriesID > out[j].SeriesID
	})
	for i := range out {
		out[i].Num = i + 1
	}
}

func normalizeXtreamType(v string) string {
	t := strings.ToLower(strings.TrimSpace(v))
	switch t {
	case "movie", "movies", "vod":
		return "vod"
	case "series", "serial", "serials":
		return "series"
	case "live", "tv":
		return "live"
	case "radio", "radio_streams":
		return "radio"
	default:
		return t
	}
}

func xtreamDisplayText(v string) string {
	in := strings.TrimSpace(decodeUnicodeCodepointTokens(v))
	if in == "" {
		return ""
	}
	var b strings.Builder
	lastSpace := false
	for _, r := range in {
		switch r {
		case '\uFE0E', '\u200D':
			// Strip text style selector and ZWJ for better cross-client consistency.
			continue
		}
		if rep, ok := xtreamSymbolFallback[r]; ok {
			if rep != "" {
				b.WriteString(rep)
				lastSpace = strings.HasSuffix(rep, " ")
			}
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
			continue
		}
		// Keep all printable graphic runes (letters, punctuation, symbols, emoji) as-is.
		if unicode.IsSpace(r) || unicode.IsGraphic(r) {
			if unicode.IsSpace(r) {
				if lastSpace {
					continue
				}
				b.WriteByte(' ')
				lastSpace = true
			} else {
				b.WriteRune(r)
				lastSpace = false
			}
			continue
		}
		// Skip non-graphic runes.
		continue
	}
	return strings.TrimSpace(b.String())
}

func (s *Server) handleXtreamPlayerAPI(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.URL.Query().Get("username"))
	password := strings.TrimSpace(r.URL.Query().Get("password"))
	if username == "" || password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing username/password"})
		return
	}

	ip := clientIP(r)
	line, geo, _, err := s.getOrValidateXtreamLine(r.Context(), username, password, ip, "", r.UserAgent(), "xtream:player_api")
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid credentials"})
		return
	}

	s.insertAuditEventAsync(nil, "ENDUSER_LOGIN_PLAYER_API", "line", fmt.Sprintf("%d", line.ID), ip, r.UserAgent(), map[string]any{
		"line_id":     line.ID,
		"username":    line.Username,
		"country":     geo.Country,
		"city":        geo.City,
		"isp":         geo.ISP,
		"asn":         geo.ASN,
		"last_stream": line.LastChannel,
	})

	assignedSet := map[int64]bool{}
	bouquets := make([]storage.Bouquet, 0)
	bouquetByID := map[int64]storage.Bouquet{}
	lineStreams := make([]xtreamLineStream, 0)
	lineStreamByID := map[int64]xtreamLineStream{}
	lineDataLoaded := false
	loadLineData := func() {
		if lineDataLoaded {
			return
		}
		lineDataLoaded = true

		assignedBouquetIDs, _ := s.repo.ListLineBouquetIDs(r.Context(), line.ID)
		for _, id := range assignedBouquetIDs {
			assignedSet[id] = true
		}

		bouquets, _ = s.repo.ListBouquets(r.Context(), false, "")
		for _, b := range bouquets {
			if assignedSet[b.ID] {
				bouquetByID[b.ID] = b
			}
		}

		streamsAll, _ := s.repo.ListLinePlayableStreams(r.Context(), line.ID)
		streamsAll = s.appendInfoChannelStreamForLine(r.Context(), line, streamsAll)
		for _, it := range streamsAll {
			row := xtreamLineStream{
				ID:        it.ID,
				Name:      strings.TrimSpace(it.Name),
				Type:      strings.TrimSpace(it.Type),
				LogoURL:   strings.TrimSpace(it.LogoURL),
				EPGID:     strings.TrimSpace(it.EPGID),
				BouquetID: it.BouquetID,
				ListOrder: it.ListOrder,
				CreatedAt: it.CreatedAt,
			}
			lineStreams = append(lineStreams, row)
			lineStreamByID[row.ID] = row
		}
		bouquetOrder := make(map[int64]int, len(bouquets))
		for idx, b := range bouquets {
			// ListBouquets already returns by list_order, but keep explicit order map
			// so Xtream stream/category payloads remain deterministic.
			bouquetOrder[b.ID] = idx + 1
		}
		sort.SliceStable(lineStreams, func(i, j int) bool {
			iIsInfo := false
			jIsInfo := false
			if _, ok := infoChannelOwnerFromStreamID(strconv.FormatInt(lineStreams[i].ID, 10)); ok {
				iIsInfo = true
			}
			if _, ok := infoChannelOwnerFromStreamID(strconv.FormatInt(lineStreams[j].ID, 10)); ok {
				jIsInfo = true
			}
			if iIsInfo != jIsInfo {
				return iIsInfo
			}
			iOrder := bouquetOrder[lineStreams[i].BouquetID]
			jOrder := bouquetOrder[lineStreams[j].BouquetID]
			if iOrder == 0 {
				iOrder = 1_000_000
			}
			if jOrder == 0 {
				jOrder = 1_000_000
			}
			if iOrder != jOrder {
				return iOrder < jOrder
			}
			if lineStreams[i].BouquetID != lineStreams[j].BouquetID {
				return lineStreams[i].BouquetID < lineStreams[j].BouquetID
			}
			if lineStreams[i].ListOrder != lineStreams[j].ListOrder {
				return lineStreams[i].ListOrder < lineStreams[j].ListOrder
			}
			return lineStreams[i].ID < lineStreams[j].ID
		})
	}

	buildCategories := func(types ...string) []xtreamCategory {
		loadLineData()
		allow := map[string]bool{}
		for _, t := range types {
			allow[normalizeXtreamType(t)] = true
		}
		out := make([]xtreamCategory, 0)
		for _, b := range bouquets {
			if !assignedSet[b.ID] {
				continue
			}
			if !allow[normalizeXtreamType(b.ContentType)] {
				continue
			}
			out = append(out, xtreamCategory{
				CategoryID:   strconv.FormatInt(b.ID, 10),
				CategoryName: xtreamDisplayText(b.Name),
				ParentID:     0,
			})
		}
		return out
	}

	var (
		cachedTargets       []storage.DeliveryTarget
		cachedTargetsLoaded bool
		cachedTargetsErr    error
		directSourceByID    = map[int64]string{}
	)
	resolveDirectSource := func(streamID int64) string {
		if v, ok := directSourceByID[streamID]; ok {
			return v
		}
		if !cachedTargetsLoaded {
			cachedTargets, cachedTargetsErr = s.getActiveDeliveryTargetsCached(r.Context())
			cachedTargetsLoaded = true
		}
		if cachedTargetsErr != nil || len(cachedTargets) == 0 {
			directSourceByID[streamID] = ""
			return ""
		}
		streamIDStr := strconv.FormatInt(streamID, 10)
		playURL, playErr := s.buildPlaybackURL(r.Context(), line, streamIDStr, cachedTargets, r.UserAgent())
		if playErr != nil {
			directSourceByID[streamID] = ""
			return ""
		}
		if _, isInfoChannel := infoChannelOwnerFromStreamID(streamIDStr); isInfoChannel {
			playURL = strings.TrimSuffix(playURL, ".m3u8") + ".ts"
		}
		directSourceByID[streamID] = playURL
		return playURL
	}

	action := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("action")))
	nowUnix := strconv.FormatInt(time.Now().Unix(), 10)

	if action != "" {
		switch action {
		case "get_live_categories":
			writeJSON(w, http.StatusOK, buildCategories("live", "radio"))
			return
		case "get_radio_categories":
			writeJSON(w, http.StatusOK, buildCategories("radio"))
			return
		case "get_vod_categories":
			writeJSON(w, http.StatusOK, buildCategories("vod"))
			return
		case "get_series_categories":
			writeJSON(w, http.StatusOK, buildCategories("series"))
			return
		case "get_live_streams":
			loadLineData()
			publicBaseURL := strings.TrimSpace(s.buildRequestBaseURLWithOwner(r, line.OwnerResellerID))
			categoryFilter := strings.TrimSpace(r.URL.Query().Get("category_id"))
			out := make([]xtreamLiveStream, 0)
			const archiveDurationMinutes = 1440
			for _, st := range lineStreams {
				bt := normalizeXtreamType(bouquetByID[st.BouquetID].ContentType)
				tt := normalizeXtreamType(st.Type)
				streamIDStr := strconv.FormatInt(st.ID, 10)
				infoOwnerID, isInfoChannel := infoChannelOwnerFromStreamID(streamIDStr)
				if !isInfoChannel && !(tt == "live" || tt == "radio" || bt == "live" || bt == "radio") {
					continue
				}
				categoryID := strconv.FormatInt(st.BouquetID, 10)
				if categoryFilter != "" && categoryFilter != categoryID {
					continue
				}
				isRadio := !isInfoChannel && (tt == "radio" || bt == "radio")
				tvArchive := 0
				tvArchiveDuration := 0
				if settings, settingsErr := s.repo.GetStreamSettings(r.Context(), st.ID); settingsErr == nil && settings.ArchiveEnabled && !isRadio {
					tvArchive = 1
					if settings.ArchiveHours > 0 {
						tvArchiveDuration = settings.ArchiveHours * 60
					} else {
						tvArchiveDuration = archiveDurationMinutes
					}
				}
				var epg any
				if st.EPGID != "" {
					epg = st.EPGID
				}
				appendLive := func(streamType string) {
					streamIcon := strings.TrimSpace(st.LogoURL)
					if isInfoChannel {
						if iconURL := infoChannelLogoPublicURL(publicBaseURL, infoOwnerID, st.LogoURL); strings.TrimSpace(iconURL) != "" {
							streamIcon = iconURL
						}
					}
					out = append(out, xtreamLiveStream{
						Num:               len(out) + 1,
						Name:              xtreamDisplayText(st.Name),
						StreamType:        streamType,
						StreamID:          st.ID,
						StreamIcon:        streamIcon,
						EPGChannelID:      epg,
						Added:             nowUnix,
						CategoryID:        categoryID,
						CustomSID:         "",
						TVArchive:         tvArchive,
						DirectSource:      resolveDirectSource(st.ID),
						TVArchiveDuration: tvArchiveDuration,
					})
				}
				// Keep radio channels visible in LIVE while still allowing
				// XCIPTV's dedicated Radio tab to consume radio_streams entries.
				appendLive("live")
				if isRadio {
					appendLive("radio_streams")
				}
			}
			writeJSON(w, http.StatusOK, out)
			return
		case "get_radio_streams":
			loadLineData()
			categoryFilter := strings.TrimSpace(r.URL.Query().Get("category_id"))
			out := make([]xtreamLiveStream, 0)
			for _, st := range lineStreams {
				bt := normalizeXtreamType(bouquetByID[st.BouquetID].ContentType)
				tt := normalizeXtreamType(st.Type)
				if !(tt == "radio" || bt == "radio") {
					continue
				}
				categoryID := strconv.FormatInt(st.BouquetID, 10)
				if categoryFilter != "" && categoryFilter != categoryID {
					continue
				}
				var epg any
				if st.EPGID != "" {
					epg = st.EPGID
				}
				out = append(out, xtreamLiveStream{
					Num:               len(out) + 1,
					Name:              xtreamDisplayText(st.Name),
					StreamType:        "radio_streams",
					StreamID:          st.ID,
					StreamIcon:        st.LogoURL,
					EPGChannelID:      epg,
					Added:             nowUnix,
					CategoryID:        categoryID,
					CustomSID:         "",
					TVArchive:         0,
					DirectSource:      resolveDirectSource(st.ID),
					TVArchiveDuration: 0,
				})
			}
			writeJSON(w, http.StatusOK, out)
			return
		case "get_vod_streams":
			loadLineData()
			categoryFilter := strings.TrimSpace(r.URL.Query().Get("category_id"))
			out := make([]xtreamVodStream, 0)
			for _, st := range lineStreams {
				bt := normalizeXtreamType(bouquetByID[st.BouquetID].ContentType)
				tt := normalizeXtreamType(st.Type)
				if !(tt == "vod" || bt == "vod") {
					continue
				}
				categoryID := strconv.FormatInt(st.BouquetID, 10)
				if categoryFilter != "" && categoryFilter != categoryID {
					continue
				}
				out = append(out, xtreamVodStream{
					Num:                len(out) + 1,
					Name:               xtreamDisplayText(st.Name),
					StreamType:         "movie",
					StreamID:           st.ID,
					StreamIcon:         st.LogoURL,
					Rating:             "0",
					Rating5Based:       0.0,
					Added:              xtreamCatalogUnix(st.CreatedAt),
					CategoryID:         categoryID,
					ContainerExtension: "mp4",
					CustomSID:          "",
					DirectSource:       "",
				})
			}
			if len(out) == 0 {
				cats := buildCategories("vod")
				for _, c := range cats {
					cid, _ := strconv.ParseInt(c.CategoryID, 10, 64)
					out = append(out, xtreamVodStream{
						Num:                len(out) + 1,
						Name:               "TEMP VOD - " + xtreamDisplayText(c.CategoryName),
						StreamType:         "movie",
						StreamID:           9000000 + cid,
						StreamIcon:         "",
						Rating:             "0",
						Rating5Based:       0.0,
						Added:              nowUnix,
						CategoryID:         c.CategoryID,
						ContainerExtension: "mp4",
						CustomSID:          "",
						DirectSource:       "",
					})
				}
			}
			sortXtreamVodByAddedDesc(out)
			writeJSON(w, http.StatusOK, out)
			return
		case "get_series":
			loadLineData()
			categoryFilter := strings.TrimSpace(r.URL.Query().Get("category_id"))
			seriesRows := make([]xtreamLineStream, 0)
			for _, st := range lineStreams {
				bt := normalizeXtreamType(bouquetByID[st.BouquetID].ContentType)
				tt := normalizeXtreamType(st.Type)
				if !(tt == "series" || bt == "series") {
					continue
				}
				categoryID := strconv.FormatInt(st.BouquetID, 10)
				if categoryFilter != "" && categoryFilter != categoryID {
					continue
				}
				seriesRows = append(seriesRows, st)
			}
			seriesIDs := make([]int64, 0, len(seriesRows))
			for _, st := range seriesRows {
				seriesIDs = append(seriesIDs, st.ID)
			}
			notesByID, _ := s.repo.MapStreamNotes(r.Context(), seriesIDs)
			out := make([]xtreamSeriesItem, 0, len(seriesRows))
			for _, st := range seriesRows {
				out = append(out, xtreamSeriesItem{
					Num:            len(out) + 1,
					Name:           xtreamDisplayText(st.Name),
					SeriesID:       st.ID,
					Cover:          st.LogoURL,
					Plot:           "",
					Cast:           "",
					Director:       "",
					Genre:          "",
					ReleaseDate:    "",
					LastModified:   strconv.FormatInt(seriesLastModifiedUnix(st.CreatedAt, notesByID[st.ID]), 10),
					Rating:         "0",
					Rating5Based:   0,
					BackdropPath:   []string{},
					YoutubeTrailer: "",
					EpisodeRunTime: "",
					CategoryID:     strconv.FormatInt(st.BouquetID, 10),
				})
			}
			if len(out) == 0 {
				cats := buildCategories("series")
				for _, c := range cats {
					cid, _ := strconv.ParseInt(c.CategoryID, 10, 64)
					out = append(out, xtreamSeriesItem{
						Num:            len(out) + 1,
						Name:           "TEMP SERIES - " + xtreamDisplayText(c.CategoryName),
						SeriesID:       9100000 + cid,
						Cover:          "",
						Plot:           "",
						Cast:           "",
						Director:       "",
						Genre:          "",
						ReleaseDate:    "",
						LastModified:   nowUnix,
						Rating:         "0",
						Rating5Based:   0,
						BackdropPath:   []string{},
						YoutubeTrailer: "",
						EpisodeRunTime: "",
						CategoryID:     c.CategoryID,
					})
				}
			}
			sortXtreamSeriesByModifiedDesc(out)
			writeJSON(w, http.StatusOK, out)
			return
		case "get_vod_info":
			loadLineData()
			vodID, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("vod_id")), 10, 64)
			st := lineStreamByID[vodID]
			categoryID := ""
			if st.ID > 0 {
				categoryID = strconv.FormatInt(st.BouquetID, 10)
			}
			if categoryID == "" && vodID >= 9000000 {
				categoryID = strconv.FormatInt(vodID-9000000, 10)
			}
			name := strings.TrimSpace(st.Name)
			if name == "" {
				name = fmt.Sprintf("VOD #%d", vodID)
			}
			streamIcon := strings.TrimSpace(st.LogoURL)
			containerExt := "mp4"
			plot := ""
			director := ""
			genre := ""
			cast := ""
			releaseDate := ""
			backdrop := []string{}
			youtubeTrailer := ""
			duration := "00:00:00"
			durationSecs := 0
			rating := "0"
			rating5 := 0.0
			tmdbID := ""

			if full, err := s.repo.GetStreamByID(r.Context(), vodID); err == nil {
				if streamIcon == "" {
					streamIcon = strings.TrimSpace(full.LogoURL)
				}
				var meta map[string]any
				if strings.TrimSpace(full.Notes) != "" && json.Unmarshal([]byte(full.Notes), &meta) == nil {
					str := func(k string) string {
						if v, ok := meta[k]; ok {
							return strings.TrimSpace(fmt.Sprintf("%v", v))
						}
						return ""
					}
					plot = str("plot")
					director = str("director")
					genre = str("genres")
					cast = str("cast")
					releaseDate = str("release_date")
					youtubeTrailer = str("youtube_trailer")
					tmdbID = str("tmdb_id")
					if streamIcon == "" {
						streamIcon = str("poster_url")
					}
					if bd := str("backdrop_url"); bd != "" {
						backdrop = append(backdrop, bd)
					}
					if rt := str("runtime"); rt != "" {
						if strings.Count(rt, ":") >= 2 {
							duration = rt
							durationSecs = parseDurationToSeconds(rt)
						} else if mins, convErr := strconv.Atoi(rt); convErr == nil && mins > 0 {
							durationSecs = mins * 60
							h := mins / 60
							m := mins % 60
							duration = fmt.Sprintf("%02d:%02d:00", h, m)
						}
					}
					if rv := str("rating"); rv != "" {
						rating = rv
						if f, err := strconv.ParseFloat(rv, 64); err == nil {
							rating5 = f / 2
						}
					}
				}
			}
			if durationSecs <= 0 {
				durationSecs = parseDurationToSeconds(duration)
			}
			if rating5 <= 0 {
				if f, err := strconv.ParseFloat(rating, 64); err == nil && f > 0 {
					rating5 = f / 2
				}
			}
			if src, err := s.repo.ListStreamSources(r.Context(), vodID); err == nil && len(src) > 0 {
				first := strings.TrimSpace(src[0].SourceURL)
				if first != "" {
					ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(first)), ".")
					if ext != "" && len(ext) <= 5 {
						containerExt = ext
					}
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"info": map[string]any{
					"name":            xtreamDisplayText(name),
					"o_name":          xtreamDisplayText(name),
					"cover":           streamIcon,
					"movie_image":     streamIcon,
					"cover_big":       streamIcon,
					"plot":            plot,
					"description":     plot,
					"cast":            cast,
					"director":        director,
					"genre":           genre,
					"rating":          rating,
					"duration":        duration,
					"duration_secs":   strconv.Itoa(durationSecs),
					"release_date":    releaseDate,
					"releasedate":     releaseDate,
					"releaseDate":     releaseDate,
					"backdrop_path":   backdrop,
					"youtube_trailer": youtubeTrailer,
					"tmdb_id":         tmdbID,
					"kinopoisk_url":   "",
				},
				"movie_data": map[string]any{
					"stream_id":           vodID,
					"name":                xtreamDisplayText(name),
					"stream_icon":         streamIcon,
					"rating":              rating,
					"rating_5based":       rating5,
					"added":               xtreamCatalogUnix(st.CreatedAt),
					"category_id":         categoryID,
					"container_extension": containerExt,
				},
			})
			return
		case "get_series_info":
			loadLineData()
			seriesID, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("series_id")), 10, 64)
			st := lineStreamByID[seriesID]
			categoryID := ""
			if st.ID > 0 {
				categoryID = strconv.FormatInt(st.BouquetID, 10)
			}
			if categoryID == "" && seriesID >= 9100000 {
				categoryID = strconv.FormatInt(seriesID-9100000, 10)
			}
			name := strings.TrimSpace(st.Name)
			if name == "" {
				name = fmt.Sprintf("SERIES #%d", seriesID)
			}
			seriesCreated := st.CreatedAt
			seriesNotes := ""
			plot := ""
			director := ""
			genre := ""
			cast := ""
			cover := strings.TrimSpace(st.LogoURL)
			releaseDate := ""
			rating := "0"
			tmdbID := ""
			seasonsOut := make([]map[string]any, 0)
			episodesOut := map[string]any{}
			toInt := func(v any) int {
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
			toStr := func(v any) string {
				return strings.TrimSpace(fmt.Sprintf("%v", v))
			}
			if full, err := s.repo.GetStreamByID(r.Context(), seriesID); err == nil {
				seriesCreated = full.CreatedAt
				seriesNotes = full.Notes
				if cover == "" {
					cover = strings.TrimSpace(full.LogoURL)
				}
				var meta map[string]any
				if strings.TrimSpace(full.Notes) != "" && json.Unmarshal([]byte(full.Notes), &meta) == nil {
					str := func(k string) string {
						if v, ok := meta[k]; ok {
							return toStr(v)
						}
						return ""
					}
					plot = str("plot")
					director = str("director")
					genre = str("genres")
					cast = str("cast")
					releaseDate = str("release_date")
					rating = firstNonEmpty(str("rating"), "0")
					tmdbID = str("tmdb_id")
					if cover == "" {
						cover = str("poster_url")
					}
					if rawSeasons, ok := meta["seasons"].([]any); ok {
						type seriesSeasonBlock struct {
							Number   int
							Name     string
							AirDate  string
							Plot     string
							Episodes []map[string]any
						}
						seasonBlocks := make([]seriesSeasonBlock, 0, len(rawSeasons))
						for seasonIdx, seasonAny := range rawSeasons {
							seasonMap, ok := seasonAny.(map[string]any)
							if !ok {
								continue
							}
							seasonNo := toInt(seasonMap["season_number"])
							if seasonNo <= 0 {
								seasonNo = seasonIdx + 1
							}
							seasonName := toStr(seasonMap["name"])
							if seasonName == "" {
								seasonName = fmt.Sprintf("Season %d", seasonNo)
							}
							seasonAirDate := toStr(seasonMap["release_date"])
							seasonPlot := toStr(seasonMap["plot"])
							episodesForSeason := make([]map[string]any, 0)
							if epsRaw, ok := seasonMap["episodes"].([]any); ok {
								for _, epAny := range epsRaw {
									epMap, ok := epAny.(map[string]any)
									if !ok {
										continue
									}
									epNo := toInt(epMap["episode_number"])
									if epNo <= 0 {
										epNo = len(episodesForSeason) + 1
									}
									epTitle := toStr(epMap["title"])
									if epTitle == "" {
										epTitle = fmt.Sprintf("Episode %d", epNo)
									}
									epSource := toStr(epMap["source_url"])
									epPlot := toStr(epMap["plot"])
									epRelease := toStr(epMap["release_date"])
									epRuntime := toStr(epMap["runtime"])
									containerExt := "mp4"
									if ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(epSource)), "."); ext != "" && len(ext) <= 5 {
										containerExt = ext
									}
									episodeVirtualID := buildSeriesEpisodeVirtualID(seriesID, seasonNo, epNo)
									if episodeVirtualID <= 0 {
										episodeVirtualID = seriesID
									}
									addedUnix := strconv.FormatInt(episodeAddedUnix(epMap, seriesCreated), 10)
									epItem := map[string]any{
										"id":                  episodeVirtualID,
										"episode_num":         epNo,
										"title":               xtreamDisplayText(epTitle),
										"container_extension": containerExt,
										"direct_source":       "",
										"season":              seasonNo,
										"added":               addedUnix,
										"custom_sid":          "",
										"info": map[string]any{
											"plot":         epPlot,
											"duration":     epRuntime,
											"release_date": epRelease,
											"movie_image":  toStr(epMap["poster_url"]),
											"added":        addedUnix,
										},
									}
									episodesForSeason = append(episodesForSeason, epItem)
								}
							}
							sort.SliceStable(episodesForSeason, func(i, j int) bool {
								return toInt(episodesForSeason[i]["episode_num"]) < toInt(episodesForSeason[j]["episode_num"])
							})
							seasonBlocks = append(seasonBlocks, seriesSeasonBlock{
								Number:   seasonNo,
								Name:     seasonName,
								AirDate:  seasonAirDate,
								Plot:     seasonPlot,
								Episodes: episodesForSeason,
							})
						}
						sort.SliceStable(seasonBlocks, func(i, j int) bool {
							return seasonBlocks[i].Number < seasonBlocks[j].Number
						})
						for _, season := range seasonBlocks {
							episodesOut[strconv.Itoa(season.Number)] = season.Episodes
							seasonsOut = append(seasonsOut, map[string]any{
								"air_date":      season.AirDate,
								"episode_count": len(season.Episodes),
								"id":            season.Number,
								"name":          season.Name,
								"overview":      season.Plot,
								"season_number": season.Number,
								"cover":         cover,
								"cover_big":     cover,
							})
						}
					}
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"info": map[string]any{
					"name":          xtreamDisplayText(name),
					"plot":          plot,
					"cast":          cast,
					"director":      director,
					"genre":         genre,
					"cover":         cover,
					"releaseDate":   releaseDate,
					"rating":        rating,
					"tmdb_id":       tmdbID,
					"category_id":   categoryID,
					"last_modified": strconv.FormatInt(seriesLastModifiedUnix(seriesCreated, seriesNotes), 10),
				},
				"seasons":  seasonsOut,
				"episodes": episodesOut,
			})
			return
		case "get_short_epg", "get_simple_data_table":
			loadLineData()
			streamID, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("stream_id")), 10, 64)
			if streamID <= 0 {
				writeJSON(w, http.StatusOK, map[string]any{"epg_listings": []any{}})
				return
			}
			epgID := ""
			for _, st := range lineStreams {
				if st.ID == streamID {
					epgID = strings.TrimSpace(st.EPGID)
					break
				}
			}
			if epgID == "" {
				writeJSON(w, http.StatusOK, map[string]any{"epg_listings": []any{}})
				return
			}
			limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
			if limit <= 0 {
				if action == "get_short_epg" {
					limit = 6
				} else {
					limit = 24
				}
			}
			if limit > 200 {
				limit = 200
			}
			now := time.Now().UTC()
			lookback := now.Add(-2 * time.Hour)
			lookahead := now.Add(48 * time.Hour)
			programmes, listErr := s.repo.ListProgrammesByTVGIDs(r.Context(), []string{epgID}, lookback, lookahead)
			if listErr != nil {
				writeJSON(w, http.StatusOK, map[string]any{"epg_listings": []any{}})
				return
			}
			epgListings := make([]any, 0, limit)
			for _, p := range programmes {
				if strings.TrimSpace(p.TVGID) != epgID {
					continue
				}
				if action == "get_short_epg" && p.StopAt.UTC().Before(now) {
					continue
				}
				nowPlaying := 0
				if !p.StartAt.UTC().After(now) && p.StopAt.UTC().After(now) {
					nowPlaying = 1
				}
				title := strings.TrimSpace(p.Title)
				description := strings.TrimSpace(p.Description)
				epgListings = append(epgListings, map[string]any{
					"id":                  strconv.FormatInt(p.ID, 10),
					"epg_id":              strconv.FormatInt(p.ID, 10),
					"channel_id":          strconv.FormatInt(streamID, 10),
					"title":               base64.StdEncoding.EncodeToString([]byte(title)),
					"description":         base64.StdEncoding.EncodeToString([]byte(description)),
					"title_plain":         title,
					"description_plain":   description,
					"lang":                "",
					"start":               p.StartAt.UTC().Format("2006-01-02 15:04:05"),
					"end":                 p.StopAt.UTC().Format("2006-01-02 15:04:05"),
					"start_timestamp":     strconv.FormatInt(p.StartAt.UTC().Unix(), 10),
					"stop_timestamp":      strconv.FormatInt(p.StopAt.UTC().Unix(), 10),
					"stop_timestamp_unix": strconv.FormatInt(p.StopAt.UTC().Unix(), 10),
					"now_playing":         nowPlaying,
					"has_archive":         1,
				})
				if len(epgListings) >= limit {
					break
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"epg_listings": epgListings})
			return
		}
	}

	expDate := ""
	if line.ExpiresAt != nil {
		expDate = strconv.FormatInt(line.ExpiresAt.Unix(), 10)
	}
	serverHost, serverPort, httpsPort, proto := s.xtreamServerInfoFromRequest(r, line.OwnerResellerID)
	serverInfo := xtreamServerInfo{
		URL:            serverHost,
		Port:           serverPort,
		HTTPSPort:      httpsPort,
		ServerProtocol: proto,
		RTMPPort:       "80",
		Timezone:       "UTC",
		TimestampNow:   time.Now().Unix(),
		TimeNow:        time.Now().Format("2006-01-02 15:04:05"),
	}
	userInfo := xtreamUserInfo{
		Username:       line.Username,
		Password:       password,
		Message:        "Welcome to Kalyx Panel",
		Auth:           1,
		Status:         "Active",
		ExpDate:        expDate,
		IsTrial:        "0",
		ActiveCons:     "0",
		CreatedAt:      strconv.FormatInt(line.CreatedAt.Unix(), 10),
		MaxConnections: strconv.Itoa(line.MaxConnections),
		AllowedOutputFormats: []string{
			"m3u8",
			"ts",
			"rtmp",
		},
	}
	writeJSON(w, http.StatusOK, xtreamBaseLogin{
		UserInfo:   userInfo,
		ServerInfo: serverInfo,
	})
}

func (s *Server) xtreamServerInfoFromRequest(r *http.Request, ownerUserID int64) (host, port, httpsPort, protocol string) {
	host = s.resolveStreamHostFromRequestWithOwner(r, ownerUserID)
	if host == "" {
		host = "localhost"
	}
	protocol = "http"
	forwardedProto := strings.TrimSpace(strings.Split(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), ",")[0])
	if strings.EqualFold(forwardedProto, "https") || r.TLS != nil {
		protocol = "https"
	}
	if protocol == "https" && !hasLocalCertForHost(host) {
		protocol = "http"
	}
	// Keep Xtream server_info aligned with the externally reachable scheme so
	// clients that rely on server_protocol/port do not force plain-http:80.
	if protocol == "https" {
		port = "443"
		httpsPort = "443"
	} else {
		port = "80"
		httpsPort = "443"
	}
	return host, port, httpsPort, protocol
}

func parseDurationToSeconds(raw string) int {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0
	}
	if strings.Count(value, ":") >= 2 {
		parts := strings.Split(value, ":")
		if len(parts) >= 3 {
			h, errH := strconv.Atoi(strings.TrimSpace(parts[0]))
			m, errM := strconv.Atoi(strings.TrimSpace(parts[1]))
			s, errS := strconv.Atoi(strings.TrimSpace(parts[2]))
			if errH == nil && errM == nil && errS == nil {
				return (h * 3600) + (m * 60) + s
			}
		}
	}
	if n, err := strconv.Atoi(value); err == nil && n > 0 {
		// Legacy runtime values are often in minutes.
		return n * 60
	}
	return 0
}
