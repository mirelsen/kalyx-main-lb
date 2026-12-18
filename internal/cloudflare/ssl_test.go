package cloudflare

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientReadsAndSetsSSLWithoutTouchingOtherSettings(t *testing.T) {
	var patched []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete || r.Method == http.MethodPut {
			t.Fatalf("client used %s", r.Method)
		}
		if strings.Contains(r.URL.String(), testToken) {
			t.Fatal("token was placed in the request URL")
		}
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/settings/ssl"):
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"ssl","value":"full","editable":true}}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/settings/ssl_automatic_mode"):
			writeCFJSON(w, http.StatusNotFound, `{"success":false,"errors":[{"code":10000,"message":"missing"}]}`)
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/settings/ssl"):
			raw, _ := io.ReadAll(r.Body)
			patched = append(patched, string(raw))
			if strings.Contains(string(raw), testToken) {
				t.Fatal("token was copied into the ssl body")
			}
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"ssl","value":"strict","editable":true}}`)
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	client := NewClient(srv.Client())
	client.BaseURL = srv.URL
	state, err := client.GetSSL(t.Context(), testToken, "zone-1")
	if err != nil || state.Mode != "full" || state.Automatic != "" || !state.Editable {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	if err := client.SetSSLMode(t.Context(), testToken, "zone-1", "strict"); err != nil {
		t.Fatal(err)
	}
	if len(patched) != 1 || !strings.Contains(patched[0], `"value":"strict"`) {
		t.Fatal("ssl mode was not sent")
	}
	if err := client.SetSSLMode(t.Context(), testToken, "zone-1", "origin_pull"); err == nil {
		t.Fatal("an enterprise-only mode was accepted")
	}
}
