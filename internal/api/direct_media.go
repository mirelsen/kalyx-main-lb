package api

import "strings"

func isDirectFileContentType(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "vod", "movie", "series", "direct_source":
		return true
	default:
		return false
	}
}

func usesDirectFilePlayback(streamType, bouquetType, rawStreamType string) bool {
	return isDirectFileContentType(streamType) || isDirectFileContentType(bouquetType) || isDirectFileContentType(rawStreamType)
}
