package storage

import "testing"

func TestNormalizeDNSHostname(t *testing.T) {
	cases := map[string]string{
		"restream-panel.eu/":          "restream-panel.eu",
		" https://Restream-Panel.eu/ ": "restream-panel.eu",
		"http://cdn.example.com/path": "cdn.example.com",
		"cdn.example.com:8080":        "cdn.example.com",
		"restream-panel.eu":           "restream-panel.eu",
		"":                            "",
	}
	for in, want := range cases {
		if got := NormalizeDNSHostname(in); got != want {
			t.Fatalf("NormalizeDNSHostname(%q)=%q want %q", in, got, want)
		}
	}
}
