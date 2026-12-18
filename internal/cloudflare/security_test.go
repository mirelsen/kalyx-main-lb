package cloudflare

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientSecurityLevelAndFirewallRulesStayExplicit(t *testing.T) {
	var seen []string
	custom := ""
	rate := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			t.Fatalf("client replaced a ruleset with %s", r.URL.Path)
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
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/settings/security_level"):
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"security_level","value":"medium","editable":true}}`)
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/settings/security_level"):
			if string(raw) != `{"value":"under_attack"}` {
				t.Fatalf("security body = %s", raw)
			}
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"security_level","value":"under_attack","editable":true}}`)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/http_request_firewall_custom/entrypoint"):
			if custom == "" {
				writeCFJSON(w, http.StatusNotFound, `{"success":false,"errors":[{"code":10003,"message":"missing"}]}`)
				return
			}
			writeCFJSON(w, http.StatusOK, custom)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/http_ratelimit/entrypoint"):
			if rate == "" {
				writeCFJSON(w, http.StatusNotFound, `{"success":false,"errors":[{"code":10003,"message":"missing"}]}`)
				return
			}
			writeCFJSON(w, http.StatusOK, rate)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rulesets"):
			if strings.Contains(string(raw), `"phase":"http_request_firewall_custom"`) {
				if strings.Count(string(raw), `"block"`) != 1 || strings.Contains(string(raw), `"log"`) || strings.Contains(string(raw), "ratelimit") {
					t.Fatalf("custom rule body = %s", raw)
				}
				custom = `{"success":true,"result":{"id":"rs-waf","rules":[{"id":"waf-1","action":"block","expression":"(starts_with(http.request.uri.path, \"/login\"))","enabled":true}]}}`
				writeCFJSON(w, http.StatusOK, custom)
				return
			}
			if !strings.Contains(string(raw), `"phase":"http_ratelimit"`) || !strings.Contains(string(raw), `"cf.colo.id"`) || !strings.Contains(string(raw), `"ip.src"`) {
				t.Fatalf("rate rule body = %s", raw)
			}
			rate = `{"success":true,"result":{"id":"rs-rate","rules":[{"id":"rate-1","action":"block","expression":"(starts_with(http.request.uri.path, \"/api\"))","enabled":true,"action_parameters":{"ratelimit":{"characteristics":["cf.colo.id","ip.src"],"period":10,"requests_per_period":20,"mitigation_timeout":10}}},{"id":"rate-2","action":"block","expression":"true","enabled":true,"action_parameters":{"ratelimit":{"characteristics":["ip.src","ip.src.country"],"period":10,"requests_per_period":5,"mitigation_timeout":10}}}]}}`
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"rate-1","action":"block","expression":"(starts_with(http.request.uri.path, \"/api\"))","enabled":true,"action_parameters":{"ratelimit":{"characteristics":["cf.colo.id","ip.src"],"period":10,"requests_per_period":20,"mitigation_timeout":10}}}}`)
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/rules/rate-1"):
			if strings.Contains(string(raw), "mitigation_timeout") || !strings.Contains(string(raw), `"managed_challenge"`) {
				t.Fatalf("challenge body = %s", raw)
			}
			writeCFJSON(w, http.StatusOK, `{"success":true,"result":{"id":"rate-1","action":"managed_challenge","expression":"(starts_with(http.request.uri.path, \"/api\"))","enabled":true,"action_parameters":{"ratelimit":{"characteristics":["ip.src"],"period":10,"requests_per_period":20}}}}`)
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	client := NewClient(srv.Client())
	client.BaseURL = srv.URL

	level, err := client.GetSecurityLevel(t.Context(), testToken, "zone-1")
	if err != nil || level.Level != "medium" || !level.Editable {
		t.Fatalf("level=%+v err=%v", level, err)
	}
	if err := client.SetSecurityLevel(t.Context(), testToken, "zone-1", "attack"); err == nil {
		t.Fatal("an unknown security level was sent")
	}
	if err := client.SetSecurityLevel(t.Context(), testToken, "zone-1", "under_attack"); err != nil {
		t.Fatal(err)
	}
	created, err := client.CreateFirewallRule(t.Context(), testToken, "zone-1", PhaseFirewallCustom, FirewallRuleInput{
		Expression: `(starts_with(http.request.uri.path, "/login"))`, Action: "block", Enabled: true,
	})
	if err != nil || created.ID != "waf-1" || !created.Editable {
		t.Fatalf("created=%+v err=%v", created, err)
	}
	if _, err := client.CreateFirewallRule(t.Context(), testToken, "zone-1", PhaseFirewallCustom, FirewallRuleInput{Expression: "true", Action: "log", Enabled: true}); err == nil {
		t.Fatal("the log action was sent")
	}
	rated, err := client.CreateFirewallRule(t.Context(), testToken, "zone-1", PhaseRateLimit, FirewallRuleInput{
		Expression: `(starts_with(http.request.uri.path, "/api"))`, Action: "block", Enabled: true, Rate: true, Period: 10, Requests: 20, Mitigation: 10,
	})
	if err != nil || rated.ID != "rate-1" || rated.Requests != 20 {
		t.Fatalf("rated=%+v err=%v", rated, err)
	}
	current, err := client.ListFirewallRules(t.Context(), testToken, "zone-1", PhaseRateLimit)
	if err != nil || len(current.Rules) != 2 || current.Rules[1].Editable {
		t.Fatalf("rates=%+v err=%v", current.Rules, err)
	}
	if _, err := client.UpdateFirewallRule(t.Context(), testToken, "zone-1", PhaseRateLimit, "rate-2", FirewallRuleInput{
		Expression: "true", Action: "block", Enabled: true, Rate: true, Period: 10, Requests: 5, Mitigation: 10,
	}); err != ErrFirewallRuleLocked {
		t.Fatal("a rate rule with extra counting was rewritten")
	}
	updated, err := client.UpdateFirewallRule(t.Context(), testToken, "zone-1", PhaseRateLimit, "rate-1", FirewallRuleInput{
		Expression: `(starts_with(http.request.uri.path, "/api"))`, Action: "managed_challenge", Enabled: true, Rate: true, Period: 10, Requests: 20,
	})
	if err != nil || updated.Action != "managed_challenge" || updated.Mitigation != 0 {
		t.Fatalf("updated=%+v err=%v", updated, err)
	}
	joined := strings.Join(seen, "\n")
	if strings.Contains(joined, "/dns_records") || strings.Contains(joined, "/settings/ssl") || strings.Count(joined, `"value":"under_attack"`) != 1 {
		t.Fatalf("unexpected requests:\n%s", joined)
	}

	prev := maxRateRules
	maxRateRules = 1
	t.Cleanup(func() { maxRateRules = prev })
	before := len(seen)
	if _, err := client.CreateFirewallRule(t.Context(), testToken, "zone-1", PhaseRateLimit, FirewallRuleInput{
		Expression: "true", Action: "block", Enabled: true, Rate: true, Period: 10, Requests: 1, Mitigation: 10,
	}); err == nil || len(seen) != before+1 {
		t.Fatal("a rate rule was added after a truncated list")
	}
}
