package storage

import "testing"

func TestNormalizeSourceDNS(t *testing.T) {
	cases := map[string]string{
		"Old-Domain.com":                        "old-domain.com",
		"http://old-domain.com:8080/live/1.ts":  "old-domain.com:8080",
		"https://user:secret@cdn.example.com/a": "cdn.example.com",
		"old-domain.com/path":                   "old-domain.com",
		"com":                                   "",
		"   ":                                   "",
	}
	for in, want := range cases {
		if got := NormalizeSourceDNS(in); got != want {
			t.Fatalf("NormalizeSourceDNS(%q)=%q want %q", in, got, want)
		}
	}
}

func TestSourceURLMatchesDNS(t *testing.T) {
	source := "http://user:secret@luctv3.go.ro:19994/play/a02p/index.m3u8"
	if !SourceURLMatchesDNS(source, "luctv3.go.ro") {
		t.Fatal("expected host match")
	}
	if !SourceURLMatchesDNS(source, "luctv3.go.ro:19994") {
		t.Fatal("expected host:port match")
	}
	if SourceURLMatchesDNS(source, "luctv3.go.ro:80") {
		t.Fatal("different port must not match")
	}
	if SourceURLMatchesDNS(source, "go.ro") {
		t.Fatal("parent domain must not match a different host")
	}
	if SourceURLMatchesDNS("http://other.example/live/1.ts", "luctv3.go.ro") {
		t.Fatal("other host must not match")
	}
}
