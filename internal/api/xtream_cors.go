package api

import (
	"net/http"
	"strings"
)

func isXtreamCORSPath(path string) bool {
	switch gatewayPathOnly(path) {
	case "/player_api.php", "/panel_api.php", "/get.php", "/get_xtream.php", "/xmltv.php":
		return true
	default:
		return false
	}
}

func setXtreamCORSHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Origin, X-Requested-With, Content-Type, Accept")
}

func withXtreamCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		setXtreamCORSHeaders(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next(w, r)
	}
}

func xtreamCORSOriginalMethod(r *http.Request) string {
	method := strings.TrimSpace(r.Header.Get("X-Original-Method"))
	if method == "" {
		method = r.Method
	}
	return method
}
