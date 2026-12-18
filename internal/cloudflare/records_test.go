package cloudflare

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientListsAndCreatesDNSRecords(t *testing.T) {
	var posted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete || r.Method == http.MethodPatch || r.Method == http.MethodPut {
			t.Fatalf("client wrote an existing record with %s", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Fatal("authorization header was not the bearer token")
		}
		if strings.Contains(r.URL.String(), testToken) {
			t.Fatal("token was placed in the request URL")
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Query().Get("page") == "2":
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":[{"id":"rec-on","type":"A","name":"www.example","content":"1.2.3.4","ttl":120,"proxied":true}],"result_info":{"page":2,"total_pages":2}}`)
		case r.Method == http.MethodGet:
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":[{"id":"rec-off","type":"A","name":"example","content":"9.9.9.9","ttl":1,"proxied":false}],"result_info":{"page":1,"total_pages":2}}`)
		case r.Method == http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			posted = string(raw)
			if strings.Contains(posted, testToken) {
				t.Fatal("token was copied into the create body")
			}
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"rec-new","type":"A","name":"www.example","content":"1.2.3.4","ttl":120,"proxied":false}}`)
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.String())
		}
	}))
	defer srv.Close()
	client := NewClient(srv.Client())
	client.BaseURL = srv.URL

	records, err := client.ListDNSRecords(t.Context(), testToken, "zone-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].Proxied == nil || *records[0].Proxied || records[1].Proxied == nil || !*records[1].Proxied {
		t.Fatal("proxy state was not kept exactly")
	}
	off := false
	created, err := client.CreateDNSRecord(t.Context(), testToken, "zone-1", DNSRecordInput{
		Type: "A", Name: "www.example", Content: "1.2.3.4", TTL: 120, Proxied: &off,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "rec-new" || created.Proxied == nil || *created.Proxied {
		t.Fatal("created record did not keep proxy off")
	}
	if !strings.Contains(posted, `"proxied":false`) {
		t.Fatal("create body omitted the admin proxy choice")
	}
}

func TestClientStopsAPartialDNSRecordList(t *testing.T) {
	previous := maxRecordPages
	maxRecordPages = 1
	t.Cleanup(func() { maxRecordPages = previous })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeCFJSON(w, http.StatusOK, `{"success":true,"result":[{"id":"rec-1","type":"A","name":"example","content":"1.2.3.4","ttl":1,"proxied":false}],"result_info":{"page":1,"total_pages":3}}`)
	}))
	defer srv.Close()
	client := NewClient(srv.Client())
	client.BaseURL = srv.URL
	if _, err := client.ListDNSRecords(t.Context(), testToken, "zone-1"); err == nil || !strings.Contains(err.Error(), "stopped before the last page") {
		t.Fatal("a truncated record list was treated as complete")
	}
}
