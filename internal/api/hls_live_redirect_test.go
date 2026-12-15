package api

import "testing"

func TestPrefersHLSLiveRedirectLeavesTVAgentsOnTS(t *testing.T) {
	for _, ua := range []string{
		"Mozilla/5.0 (Web0S; Linux/SmartTV) AppleWebKit/537.36 Chrome/79.0.3945.79 Safari/537.36 WebAppManager",
		"Mozilla/5.0 (SMART-TV; LINUX; Tizen 6.0) AppleWebKit/537.36 Safari/537.36",
		"Mozilla/5.0 (WebOS; LG webOS TV) AppleWebKit/537.36 Safari/537.36 LG Browser",
		"NetCast",
	} {
		if prefersHLSLiveRedirect(ua) {
			t.Fatalf("tv user agent should keep the .ts route: %s", ua)
		}
	}
	for _, ua := range []string{"HotPlayer/1.0", "MaxPlayer", "Dart/3.0 (flutter)"} {
		if !prefersHLSLiveRedirect(ua) {
			t.Fatalf("app user agent should stay on HLS: %s", ua)
		}
	}
}
