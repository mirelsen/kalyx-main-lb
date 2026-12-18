package cloudflare

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

const testToken = "cf-test-token-aaaabbbbcccc"

func TestClientListsZonesProbesAndCreatesWithoutLeakingToken(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodDelete {
			t.Fatal("client sent a delete request")
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Fatal("authorization header was not the bearer token")
		}
		if strings.Contains(r.URL.String(), testToken) {
			t.Fatal("token was placed in the request URL")
		}
		switch {
		case r.URL.Path == "/zones" && r.Method == http.MethodGet && r.URL.Query().Get("per_page") == "1":
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":[{"id":"zone-1","name":"one.example","status":"active","plan":{"name":"Free Website","legacy_id":"free"}}],"result_info":{"page":1,"total_pages":1}}`)
		case r.URL.Path == "/zones" && r.Method == http.MethodGet && r.URL.Query().Get("page") == "2":
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":[{"id":"zone-2","name":"two.example","status":"pending","name_servers":["ns1.example","ns2.example"],"plan":{"name":"Pro Website","legacy_id":"pro"}}],"result_info":{"page":2,"total_pages":2}}`)
		case r.URL.Path == "/zones" && r.Method == http.MethodGet:
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":[{"id":"zone-1","name":"one.example","status":"active","plan":{"name":"Free Website","legacy_id":"free"}}],"result_info":{"page":1,"total_pages":2}}`)
		case r.URL.Path == "/zones" && r.Method == http.MethodPost:
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), testToken) {
				t.Fatal("token was copied into the create body")
			}
			var payload map[string]any
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatal(err)
			}
			if payload["name"] != "new.example" || payload["type"] != "partial" {
				t.Fatal("create zone body did not keep the requested name and type")
			}
			account, _ := payload["account"].(map[string]any)
			if account["id"] != "acct-1" {
				t.Fatal("create zone body did not include the account id")
			}
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"zone-new","name":"new.example","status":"pending","type":"partial","name_servers":["ada.ns.cloudflare.com","bob.ns.cloudflare.com"],"plan":{"name":"Free Website","legacy_id":"free"},"account":{"id":"acct-1","name":"Main"}}}`)
		case r.URL.Path == "/user/tokens/verify":
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"tok","status":"active"}}`)
		case r.URL.Path == "/accounts":
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":[{"id":"acct-1","name":"Main"}]}`)
		case strings.Contains(r.URL.Path, "/dns_records"):
			writeCFJSON(w, http.StatusForbidden, `{"success":false,"errors":[{"code":10000,"message":"denied `+testToken+`"}],"result":null}`)
		default:
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{}}`)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.Client())
	client.BaseURL = srv.URL

	zones, err := client.ListZones(t.Context(), testToken)
	if err != nil {
		t.Fatal(err)
	}
	if len(zones) != 2 || zones[0].PlanLegacyID != "free" || zones[1].PlanName != "Pro Website" {
		t.Fatal("zone list did not keep the plan reported by the API")
	}

	probe, err := client.Probe(t.Context(), testToken)
	if err != nil {
		t.Fatal(err)
	}
	var dns Check
	for _, check := range probe.Checks {
		if check.Name == "dns.read" {
			dns = check
		}
		if strings.Contains(check.Detail, testToken) {
			t.Fatal("probe detail exposed the token")
		}
	}
	if dns.OK || dns.Status != http.StatusForbidden {
		t.Fatal("dns read was not reported as denied")
	}

	created, err := client.CreateZone(t.Context(), testToken, CreateZoneInput{Name: "new.example", Type: "partial", AccountID: "acct-1"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != "pending" || len(created.NameServers) != 2 || created.PlanLegacyID != "free" {
		t.Fatal("created zone did not keep the nameservers and plan from the response")
	}
	for _, method := range methods {
		if strings.HasPrefix(method, http.MethodDelete) {
			t.Fatal("client sent a delete request")
		}
	}
}

func TestClientRedactsTokenFromError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeCFJSON(w, http.StatusUnauthorized, `{"success":false,"errors":[{"code":1000,"message":"auth failed `+testToken+`"}],"result":null}`)
	}))
	defer srv.Close()
	client := NewClient(srv.Client())
	client.BaseURL = srv.URL
	_, err := client.ListZones(t.Context(), testToken)
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatal("error exposed the token")
	}
}

func TestClientUsesMembershipWhenAccountListIsDenied(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/tokens/verify":
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"status":"active"}}`)
		case "/accounts":
			writeCFJSON(w, http.StatusForbidden, `{"success":false,"errors":[{"code":10000,"message":"denied"}],"result":null}`)
		case "/memberships":
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":[{"account":{"id":"acct-from-membership","name":"Kalyx"}}]}`)
		case "/zones":
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":[],"result_info":{"page":1,"total_pages":1}}`)
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	client := NewClient(srv.Client())
	client.BaseURL = srv.URL
	probe, err := client.Probe(t.Context(), testToken)
	if err != nil {
		t.Fatal(err)
	}
	if len(probe.Accounts) != 1 || probe.Accounts[0].ID != "acct-from-membership" {
		t.Fatal("account id was not taken from memberships")
	}
}

func TestClientStopsBeforeMarkingAPartialZoneListComplete(t *testing.T) {
	previous := maxZonePages
	maxZonePages = 1
	t.Cleanup(func() { maxZonePages = previous })

	items := make([]map[string]string, zonePageSize)
	for i := 0; i < zonePageSize; i++ {
		items[i] = map[string]string{"id": "z" + strconv.Itoa(i), "name": "z" + strconv.Itoa(i) + ".example"}
	}
	payload, err := json.Marshal(map[string]any{
		"success":     true,
		"result":      items,
		"result_info": map[string]int{"page": 1, "total_pages": 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeCFJSON(w, http.StatusOK, string(payload))
	}))
	defer srv.Close()
	client := NewClient(srv.Client())
	client.BaseURL = srv.URL
	if _, err := client.ListZones(t.Context(), testToken); err == nil {
		t.Fatal("truncated zone list was treated as complete")
	}
}

func writeCFJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}
