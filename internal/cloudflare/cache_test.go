package cloudflare

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientCacheRulesStayIndividualAndPurgeIsExplicit(t *testing.T) {
	var seen []string
	ruleset := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			t.Fatalf("client replaced the whole ruleset with %s", r.URL.Path)
		}
		if strings.Contains(r.URL.String(), testToken) {
			t.Fatal("token was placed in the request URL")
		}
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), testToken) {
			t.Fatal("token was copied into the body")
		}
		seen = append(seen, r.Method+" "+r.URL.Path+" "+string(raw))
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/http_request_cache_settings/entrypoint"):
			if ruleset == "" {
				writeCFJSON(w, http.StatusNotFound, `{"success":false,"errors":[{"code":10003,"message":"missing"}]}`)
				return
			}
			writeCFJSON(w, http.StatusOK, ruleset)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rulesets"):
			if !strings.Contains(string(raw), `"phase":"http_request_cache_settings"`) || strings.Count(string(raw), `"set_cache_settings"`) != 1 {
				t.Fatalf("first rule was not created alone: %s", raw)
			}
			ruleset = `{"success":true,"result":{"id":"rs-1","rules":[{"id":"rule-1","action":"set_cache_settings","expression":"true","description":"poze","enabled":true,"action_parameters":{"cache":true}}]}}`
			writeCFJSON(w, http.StatusOK, ruleset)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rulesets/rs-1/rules"):
			ruleset = `{"success":true,"result":{"id":"rs-1","rules":[{"id":"rule-1","action":"set_cache_settings","expression":"true","enabled":true,"action_parameters":{"cache":true,"cache_key":{"ignore_query_strings_order":true}}},{"id":"rule-2","action":"set_cache_settings","expression":"(http.host eq \"play.example\")","enabled":true,"action_parameters":{"cache":false}}]}}`
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"rule-2","action":"set_cache_settings","expression":"(http.host eq \"play.example\")","enabled":true,"action_parameters":{"cache":false}}}`)
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/rules/rule-2"):
			if !strings.Contains(string(raw), `"cache":true`) || strings.Contains(string(raw), "cache_key") {
				t.Fatalf("patch body = %s", raw)
			}
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"rule-2","action":"set_cache_settings","expression":"(http.host eq \"play.example\")","enabled":true,"action_parameters":{"cache":true,"edge_ttl":{"mode":"override_origin","default":60}}}}`)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/rules/rule-2"):
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"rule-2"}}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/purge_cache"):
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"zone-1"}}`)
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	client := NewClient(srv.Client())
	client.BaseURL = srv.URL

	list, err := client.ListCacheRules(t.Context(), testToken, "zone-1")
	if err != nil || len(list.Rules) != 0 || list.RulesetID != "" {
		t.Fatalf("empty list = %+v err=%v", list, err)
	}
	created, err := client.CreateCacheRule(t.Context(), testToken, "zone-1", CacheRuleInput{Description: "poze", Expression: "true", Enabled: true, Cache: true})
	if err != nil || created.ID != "rule-1" || created.Cache == nil || !*created.Cache {
		t.Fatalf("created=%+v err=%v", created, err)
	}
	second, err := client.CreateCacheRule(t.Context(), testToken, "zone-1", CacheRuleInput{Expression: `(http.host eq "play.example")`, Enabled: true, Cache: false})
	if err != nil || second.ID != "rule-2" || second.Cache == nil || *second.Cache {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	current, err := client.ListCacheRules(t.Context(), testToken, "zone-1")
	if err != nil || len(current.Rules) != 2 || current.Rules[0].Editable {
		t.Fatalf("list = %+v err=%v", current.Rules, err)
	}
	if _, err := client.UpdateCacheRule(t.Context(), testToken, "zone-1", "rule-1", CacheRuleInput{Expression: "true", Enabled: true, Cache: false}); err != ErrCacheRuleLocked {
		t.Fatal("a rule with extra settings was rewritten")
	}
	updated, err := client.UpdateCacheRule(t.Context(), testToken, "zone-1", "rule-2", CacheRuleInput{Expression: `(http.host eq "play.example")`, Enabled: true, Cache: true, EdgeTTL: 60})
	if err != nil || updated.EdgeTTL != 60 {
		t.Fatalf("updated=%+v err=%v", updated, err)
	}
	if err := client.DeleteCacheRule(t.Context(), testToken, "zone-1", "missing"); err != ErrCacheRuleNotFound {
		t.Fatal("a missing rule was deleted")
	}
	if err := client.DeleteCacheRule(t.Context(), testToken, "zone-1", "rule-2"); err != nil {
		t.Fatal(err)
	}
	if err := client.PurgeCache(t.Context(), testToken, "zone-1", PurgeInput{Everything: true}); err != nil {
		t.Fatal(err)
	}
	if err := client.PurgeCache(t.Context(), testToken, "zone-1", PurgeInput{Files: []string{"https://play.example/a"}}); err != nil {
		t.Fatal(err)
	}
	if err := client.PurgeCache(t.Context(), testToken, "zone-1", PurgeInput{Everything: true, Files: []string{"https://play.example/a"}}); err == nil {
		t.Fatal("a mixed purge was sent")
	}
	joined := strings.Join(seen, "\n")
	if !strings.Contains(joined, `"purge_everything":true`) || strings.Contains(joined, `"tags"`) || strings.Contains(joined, "/dns_records") {
		t.Fatalf("unexpected requests:\n%s", joined)
	}

	prev := maxCacheRules
	maxCacheRules = 1
	t.Cleanup(func() { maxCacheRules = prev })
	if _, err := client.ListCacheRules(t.Context(), testToken, "zone-1"); err == nil {
		t.Fatal("an oversized ruleset was treated as complete")
	}
	before := len(seen)
	if _, err := client.CreateCacheRule(t.Context(), testToken, "zone-1", CacheRuleInput{Expression: "true", Enabled: true, Cache: true}); err == nil {
		t.Fatal("a rule was added after a truncated list")
	}
	if len(seen) != before+1 {
		t.Fatal("create wrote to cloudflare after a truncated list")
	}
}
