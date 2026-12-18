package cloudflare

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientZoneAnalyticsReadsGraphQLWithoutTheToken(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" || r.Method != http.MethodPost {
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if strings.Contains(r.URL.String(), testToken) {
			t.Fatal("token was placed in the request URL")
		}
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), testToken) {
			t.Fatal("token was copied into the body")
		}
		bodies = append(bodies, string(raw))
		if strings.Contains(string(raw), "httpRequests1dGroups") {
			writeCFJSON(w, http.StatusOK, `{"data":{"viewer":{"zones":[{"httpRequests1dGroups":[{"sum":{"requests":10,"bytes":20,"threats":1,"cachedRequests":4},"uniq":{"uniques":3}}]}]}}}`)
			return
		}
		if strings.Contains(string(raw), "firewallEventsAdaptiveGroups") {
			writeCFJSON(w, http.StatusOK, `{"data":{"viewer":{"zones":[{"firewallEventsAdaptiveGroups":[{"count":7}]}]}}}`)
			return
		}
		t.Fatalf("unexpected query %s", raw)
	}))
	defer srv.Close()
	client := NewClient(srv.Client())
	client.BaseURL = srv.URL
	got, err := client.ZoneAnalytics(t.Context(), testToken, "abc123def456")
	if err != nil {
		t.Fatal(err)
	}
	if got.Requests != 10 || got.Bytes != 20 || got.Threats != 1 || got.CachedRequests != 4 || got.Uniques != 3 || got.FirewallEvents != 7 || !got.FirewallOK {
		t.Fatalf("%+v", got)
	}
	if len(bodies) != 2 || strings.Contains(strings.Join(bodies, "\n"), "dns_records") {
		t.Fatalf("queries = %v", bodies)
	}

	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeCFJSON(w, http.StatusOK, `{"data":null,"errors":[{"message":"denied `+testToken+`"}]}`)
	})
	_, err = client.ZoneAnalytics(t.Context(), testToken, "abc123def456")
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatalf("error leaked the token: %v", err)
	}
}
