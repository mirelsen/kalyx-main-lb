package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"kalyx/internal/cloudflare"
	"kalyx/internal/config"
	"kalyx/internal/security"
	"kalyx/internal/storage"
)

const cfTestToken = "cf-local-token-aaaa1111"
const cfReplacementToken = "cf-local-token-bbbb2222"

func TestCloudflareRejectsNonAdminBeforeStore(t *testing.T) {
	store := &fakeCFStore{}
	server := newCFServer(store, &stubCFAPI{})
	req := httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/settings", nil)
	req = withCFUser(req, RoleClient)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusForbidden || store.touched != 0 {
		t.Fatalf("status=%d touched=%d", resp.Code, store.touched)
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/sync", nil))
	if resp.Code != http.StatusForbidden || store.touched != 0 {
		t.Fatalf("anonymous status=%d touched=%d", resp.Code, store.touched)
	}
}

func TestCloudflareDisabledMakesNoRemoteCall(t *testing.T) {
	store := &fakeCFStore{}
	client := &stubCFAPI{}
	server := newCFServer(store, client)
	req := withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/sync", nil), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusConflict || client.calls != 0 {
		t.Fatalf("status=%d calls=%d", resp.Code, client.calls)
	}

	enc := mustEncryptCF(t, cfTestToken)
	store.accounts = []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111", Status: "active"}}
	store.zones = []storage.CFZone{{ID: 4, AccountID: 1, CFZoneID: "zone-1", Name: "keep.example", Status: "active"}}
	body := `{"token":"` + cfReplacementToken + `"}`
	req = withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/accounts/1", strings.NewReader(body)), RoleAdmin)
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusOK || client.calls != 0 {
		t.Fatalf("replace status=%d calls=%d", resp.Code, client.calls)
	}
	if len(store.zones) != 1 || store.zones[0].Name != "keep.example" {
		t.Fatal("replacing a token dropped an imported zone")
	}
	if store.accounts[0].TokenHint != "2222" {
		t.Fatal("token hint was not updated")
	}
	plain, err := security.DecryptString(store.accounts[0].TokenEnc, "local-test-key")
	if err != nil || plain != cfReplacementToken {
		t.Fatal("replacement token could not be read back")
	}
	assertNoCFSecret(t, resp.Body.String(), cfTestToken, cfReplacementToken, enc, store.accounts[0].TokenEnc)
	assertNoCFSecret(t, auditText(store), cfTestToken, cfReplacementToken, store.accounts[0].TokenEnc)
}

func TestCloudflareDeleteIsLocalOnly(t *testing.T) {
	enc := mustEncryptCF(t, cfTestToken)
	store := &fakeCFStore{
		accounts: []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111"}},
		zones:    []storage.CFZone{{ID: 4, AccountID: 1, CFZoneID: "zone-1", Name: "keep.example", Status: "active"}},
	}
	client := &stubCFAPI{}
	server := newCFServer(store, client)
	req := withCFUser(httptest.NewRequest(http.MethodDelete, "/api/admin/cloudflare/accounts/1", nil), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusOK || client.calls != 0 || store.markCalls != 0 {
		t.Fatalf("status=%d calls=%d marks=%d", resp.Code, client.calls, store.markCalls)
	}
	if len(store.accounts) != 0 || len(store.zones) != 0 {
		t.Fatal("local account was not removed")
	}
	if !strings.Contains(auditText(store), `"cloudflare_delete":false`) {
		t.Fatal("delete audit did not record that Cloudflare was left untouched")
	}
	assertNoCFSecret(t, resp.Body.String()+auditText(store), cfTestToken, enc)
}

func TestCloudflareSyncKeepsMissingZonesAndHidesToken(t *testing.T) {
	enc := mustEncryptCF(t, cfTestToken)
	store := &fakeCFStore{
		settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15},
		accounts: []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111"}},
		zones: []storage.CFZone{
			{ID: 4, AccountID: 1, CFZoneID: "zone-1", Name: "keep.example", Status: "active"},
			{ID: 5, AccountID: 1, CFZoneID: "zone-2", Name: "gone.example", Status: "active"},
		},
	}
	client := &stubCFAPI{zones: []cloudflare.Zone{{
		ID: "zone-1", Name: "keep.example", Status: "active", PlanName: "Free Website", PlanLegacyID: "free",
		NameServers: []string{"ada.ns.cloudflare.com"}, AccountID: "acct-1",
	}}}
	server := newCFServer(store, client)
	req := withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/sync", nil), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("status=%d", resp.Code)
	}
	if len(store.zones) != 2 {
		t.Fatal("sync deleted a zone that disappeared remotely")
	}
	var gone string
	for _, zone := range store.zones {
		if zone.CFZoneID == "zone-2" {
			gone = zone.Status
		}
	}
	if gone != "missing_remote" {
		t.Fatal("missing remote zone was not marked")
	}
	assertNoCFSecret(t, resp.Body.String()+auditText(store), cfTestToken, enc)
}

func TestCloudflareSyncFailureDoesNotMarkZonesMissing(t *testing.T) {
	enc := mustEncryptCF(t, cfTestToken)
	store := &fakeCFStore{
		settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15},
		accounts: []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111", Status: "active"}},
		zones:    []storage.CFZone{{ID: 4, AccountID: 1, CFZoneID: "zone-1", Name: "keep.example", Status: "active"}},
	}
	client := &stubCFAPI{listErr: fmt.Errorf("boom %s", cfTestToken)}
	server := newCFServer(store, client)
	req := withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/sync", nil), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusOK || store.markCalls != 0 || store.zones[0].Status != "active" {
		t.Fatalf("status=%d marks=%d zone=%s", resp.Code, store.markCalls, store.zones[0].Status)
	}
	assertNoCFSecret(t, resp.Body.String()+store.accounts[0].LastError+auditText(store), cfTestToken, enc)
}

func TestCloudflareCreateZoneUsesMockAndStoresNameservers(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.Method == http.MethodDelete {
			t.Fatal("create zone sent a delete")
		}
		if r.Header.Get("Authorization") != "Bearer "+cfTestToken {
			t.Fatal("create zone did not use the stored token")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"result":{"id":"zone-new","name":"new.example","status":"pending","type":"full","name_servers":["ada.ns.cloudflare.com","bob.ns.cloudflare.com"],"plan":{"name":"Free Website","legacy_id":"free"}}}`))
	}))
	defer srv.Close()
	remote := cloudflare.NewClient(srv.Client())
	remote.BaseURL = srv.URL
	enc := mustEncryptCF(t, cfTestToken)
	store := &fakeCFStore{
		settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15},
		accounts: []storage.CFAccount{{ID: 3, Name: "main", TokenEnc: enc, TokenHint: "1111", CFAccountID: "acct-1"}},
	}
	server := newCFServer(store, remote)
	req := withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones", strings.NewReader(`{"account_id":3,"name":"new.example","type":"full"}`)), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusCreated {
		t.Fatalf("status=%d", resp.Code)
	}
	if len(store.zones) != 1 || store.zones[0].Status != "pending" || len(store.zones[0].NameServers) != 2 {
		t.Fatal("created zone was not stored with its nameservers")
	}
	if len(methods) != 1 || methods[0] != http.MethodPost {
		t.Fatal("create zone did not perform exactly one POST")
	}
	assertNoCFSecret(t, resp.Body.String()+auditText(store), cfTestToken, enc)
}

func TestCloudflareCreateZoneWhileOffMakesNoRemoteCall(t *testing.T) {
	client := &stubCFAPI{}
	store := &fakeCFStore{accounts: []storage.CFAccount{{ID: 3, Name: "main", TokenEnc: "enc", TokenHint: "1111", CFAccountID: "acct-1"}}}
	server := newCFServer(store, client)
	req := withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones", strings.NewReader(`{"account_id":3,"name":"new.example"}`)), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusConflict || client.calls != 0 || len(store.zones) != 0 {
		t.Fatalf("status=%d calls=%d zones=%d", resp.Code, client.calls, len(store.zones))
	}
}

func TestCloudflareAccountListAndAuditHideToken(t *testing.T) {
	secret := "stored-secret-value-zzzz9999"
	store := &fakeCFStore{accounts: []storage.CFAccount{{
		ID: 1, Name: "main", TokenEnc: secret, TokenHint: "9999", Status: "pending",
	}}}
	store.audits = []storedCFAudit{{
		Action: "CF_ACCOUNT_CREATE",
		Meta:   map[string]any{"token": secret, "token_hint": "9999"},
	}}
	server := newCFServer(store, &stubCFAPI{})
	req := withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/accounts", nil), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatal(resp.Code)
	}
	assertNoCFSecret(t, resp.Body.String(), secret)
	if !strings.Contains(resp.Body.String(), "9999") {
		t.Fatal("token hint was not returned")
	}

	req = withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/audit", nil), RoleAdmin)
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	assertNoCFSecret(t, resp.Body.String(), secret)
}

func TestCloudflareCreateAccountWhileOffStoresCiphertext(t *testing.T) {
	store := &fakeCFStore{}
	client := &stubCFAPI{}
	server := newCFServer(store, client)
	req := withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/accounts", strings.NewReader(`{"name":"main","token":"`+cfTestToken+`"}`)), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusCreated || client.calls != 0 || len(store.accounts) != 1 {
		t.Fatalf("status=%d calls=%d accounts=%d", resp.Code, client.calls, len(store.accounts))
	}
	if store.accounts[0].TokenEnc == cfTestToken || strings.Contains(store.accounts[0].TokenEnc, cfTestToken) {
		t.Fatal("token was stored in plaintext")
	}
	plain, err := security.DecryptString(store.accounts[0].TokenEnc, "local-test-key")
	if err != nil || plain != cfTestToken {
		t.Fatal("stored token did not decrypt")
	}
	assertNoCFSecret(t, resp.Body.String()+auditText(store), cfTestToken, store.accounts[0].TokenEnc)
}

func TestCloudflareRejectsAccountWithoutEncryptionKey(t *testing.T) {
	store := &fakeCFStore{}
	server := newCFServer(store, &stubCFAPI{})
	server.cfg.EncKey = ""
	req := withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/accounts", strings.NewReader(`{"name":"main","token":"`+cfTestToken+`"}`)), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusInternalServerError || len(store.accounts) != 0 {
		t.Fatalf("status=%d accounts=%d", resp.Code, len(store.accounts))
	}
	assertNoCFSecret(t, resp.Body.String(), cfTestToken)
}

func TestCloudflareSettingsIntervalAndScheduler(t *testing.T) {
	store := &fakeCFStore{}
	client := &stubCFAPI{}
	server := newCFServer(store, client)
	req := withCFUser(httptest.NewRequest(http.MethodPut, "/api/admin/cloudflare/settings", strings.NewReader(`{"sync_interval_minutes":0}`)), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusBadRequest || store.saves != 0 || client.calls != 0 {
		t.Fatalf("status=%d saves=%d calls=%d", resp.Code, store.saves, client.calls)
	}

	req = withCFUser(httptest.NewRequest(http.MethodPut, "/api/admin/cloudflare/settings", strings.NewReader(`{"enabled":false,"sync_interval_minutes":20}`)), RoleAdmin)
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusOK || store.settings.SyncIntervalMinutes != 20 || store.settings.Enabled || client.calls != 0 {
		t.Fatalf("status=%d interval=%d enabled=%v", resp.Code, store.settings.SyncIntervalMinutes, store.settings.Enabled)
	}

	server.cloudflareSyncScheduled()
	if client.calls != 0 {
		t.Fatal("scheduler called Cloudflare while the module was off")
	}
	store.settings.Enabled = true
	now := time.Now()
	store.settings.LastSyncAt = &now
	server.cloudflareSyncScheduled()
	if client.calls != 0 {
		t.Fatal("scheduler called Cloudflare before the interval elapsed")
	}
	store.settings.LastSyncAt = nil
	enc := mustEncryptCF(t, cfTestToken)
	store.accounts = []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111"}}
	client.zones = []cloudflare.Zone{{ID: "zone-1", Name: "keep.example", Status: "active", PlanLegacyID: "free"}}
	server.cloudflareSyncScheduled()
	if client.calls == 0 || store.settings.LastSyncAt == nil {
		t.Fatalf("calls=%d synced=%v", client.calls, store.settings.LastSyncAt != nil)
	}
	seen := client.calls
	server.cloudflareSyncScheduled()
	if client.calls != seen {
		t.Fatal("scheduler synced again inside the interval")
	}
}

func TestScrubCFAuditDropsSecrets(t *testing.T) {
	cleaned := scrubCFAudit(map[string]any{
		"token":         cfTestToken,
		"authorization": "Bearer " + cfTestToken,
		"token_hint":    "1111",
		"nested":        map[string]any{"api_key": cfTestToken, "name": "main"},
	})
	raw, _ := json.Marshal(cleaned)
	if strings.Contains(string(raw), cfTestToken) || cleaned["token_hint"] != "1111" {
		t.Fatal("audit scrub kept a secret or dropped the hint")
	}
	nested, _ := cleaned["nested"].(map[string]any)
	if _, ok := nested["api_key"]; ok || nested["name"] != "main" {
		t.Fatal("nested audit scrub failed")
	}
}

func TestCloudflareCreateZoneAcceptsManualAccountID(t *testing.T) {
	enc := mustEncryptCF(t, cfTestToken)
	store := &fakeCFStore{
		settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15},
		accounts: []storage.CFAccount{{ID: 3, Name: "kalyx-1", TokenEnc: enc, TokenHint: "1111", Status: "active"}},
	}
	client := &stubCFAPI{}
	server := newCFServer(store, client)
	body := `{"account_id":3,"name":"kalyx.click","type":"full","cf_account_id":"a1b2c3d4e5f60718293a4b5c6d7e8f90"}`
	req := withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones", strings.NewReader(body)), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusCreated {
		t.Fatalf("status=%d", resp.Code)
	}
	if len(client.created) != 1 || client.created[0].AccountID != "a1b2c3d4e5f60718293a4b5c6d7e8f90" || client.created[0].Name != "kalyx.click" {
		t.Fatal("manual account id was not sent to Cloudflare")
	}
	if store.accounts[0].CFAccountID != "a1b2c3d4e5f60718293a4b5c6d7e8f90" {
		t.Fatal("manual account id was not saved on the local account")
	}
	assertNoCFSecret(t, resp.Body.String(), cfTestToken, enc)
}

type stubCFAPI struct {
	zones          []cloudflare.Zone
	records        []cloudflare.DNSRecord
	recordErr      error
	listErr        error
	failRecordID   string
	calls          int
	creates        int
	updates        int
	deletes        int
	created        []cloudflare.CreateZoneInput
	recordIn       []cloudflare.DNSRecordInput
	deletedIDs     []string
	sslMode        string
	sslAuto        string
	sslLocked      bool
	sslWrites      []string
	cacheRules     []cloudflare.CacheRule
	cacheIn        []cloudflare.CacheRuleInput
	purgeIn        []cloudflare.PurgeInput
	cacheWrites    []string
	securityLevel  string
	securityLocked bool
	securityWrites []string
	firewallIn     []cloudflare.FirewallRuleInput
	statsCalls     int
	statsErr       error
}

func (s *stubCFAPI) ListZones(ctx context.Context, token string) ([]cloudflare.Zone, error) {
	s.calls++
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.zones, nil
}

func (s *stubCFAPI) CreateZone(ctx context.Context, token string, in cloudflare.CreateZoneInput) (cloudflare.Zone, error) {
	s.calls++
	s.created = append(s.created, in)
	return cloudflare.Zone{ID: "zone-new", Name: in.Name, Status: "pending", Type: in.Type, NameServers: []string{"ada.ns.cloudflare.com"}}, nil
}

func (s *stubCFAPI) ListDNSRecords(ctx context.Context, token, zoneID string) ([]cloudflare.DNSRecord, error) {
	s.calls++
	if s.recordErr != nil {
		return nil, s.recordErr
	}
	return s.records, nil
}

func (s *stubCFAPI) CreateDNSRecord(ctx context.Context, token, zoneID string, in cloudflare.DNSRecordInput) (cloudflare.DNSRecord, error) {
	s.calls++
	s.creates++
	s.recordIn = append(s.recordIn, in)
	proxied := in.Proxied
	return cloudflare.DNSRecord{ID: "rec-new", Type: in.Type, Name: in.Name, Content: in.Content, TTL: in.TTL, Proxied: proxied, Priority: in.Priority}, nil
}

func (s *stubCFAPI) UpdateDNSRecord(ctx context.Context, token, zoneID, recordID string, in cloudflare.DNSRecordInput) (cloudflare.DNSRecord, error) {
	s.calls++
	s.updates++
	s.recordIn = append(s.recordIn, in)
	if s.failRecordID != "" && recordID == s.failRecordID {
		return cloudflare.DNSRecord{}, fmt.Errorf("update failed %s", token)
	}
	proxied := in.Proxied
	return cloudflare.DNSRecord{ID: recordID, Type: in.Type, Name: in.Name, Content: in.Content, TTL: in.TTL, Proxied: proxied, Priority: in.Priority}, nil
}

func (s *stubCFAPI) GetSSL(ctx context.Context, token, zoneID string) (cloudflare.SSLState, error) {
	mode := s.sslMode
	if mode == "" {
		mode = "full"
	}
	auto := s.sslAuto
	if auto == "" {
		auto = "custom"
	}
	return cloudflare.SSLState{Mode: mode, Automatic: auto, Editable: !s.sslLocked}, nil
}

func (s *stubCFAPI) SetSSLMode(ctx context.Context, token, zoneID, mode string) error {
	s.sslWrites = append(s.sslWrites, "ssl:"+mode)
	s.sslMode = mode
	return nil
}

func (s *stubCFAPI) SetSSLAutomatic(ctx context.Context, token, zoneID, mode string) error {
	s.sslWrites = append(s.sslWrites, "automatic:"+mode)
	s.sslAuto = mode
	return nil
}

func (s *stubCFAPI) ListCacheRules(ctx context.Context, token, zoneID string) (cloudflare.CacheList, error) {
	s.cacheWrites = append(s.cacheWrites, "list")
	rules := s.cacheRules
	if rules == nil {
		rules = []cloudflare.CacheRule{}
	}
	return cloudflare.CacheList{RulesetID: "rs-1", Rules: rules}, nil
}

func (s *stubCFAPI) CreateCacheRule(ctx context.Context, token, zoneID string, in cloudflare.CacheRuleInput) (cloudflare.CacheRule, error) {
	s.cacheWrites = append(s.cacheWrites, "create")
	s.cacheIn = append(s.cacheIn, in)
	cache := in.Cache
	return cloudflare.CacheRule{ID: "rule-new", Description: in.Description, Expression: in.Expression, Enabled: in.Enabled, Cache: &cache, EdgeTTL: in.EdgeTTL, BrowserMode: in.BrowserMode, BrowserTTL: in.BrowserTTL, Editable: true}, nil
}

func (s *stubCFAPI) UpdateCacheRule(ctx context.Context, token, zoneID, ruleID string, in cloudflare.CacheRuleInput) (cloudflare.CacheRule, error) {
	s.cacheWrites = append(s.cacheWrites, "update:"+ruleID)
	s.cacheIn = append(s.cacheIn, in)
	if ruleID == "locked" {
		return cloudflare.CacheRule{}, cloudflare.ErrCacheRuleLocked
	}
	cache := in.Cache
	return cloudflare.CacheRule{ID: ruleID, Description: in.Description, Expression: in.Expression, Enabled: in.Enabled, Cache: &cache, EdgeTTL: in.EdgeTTL, BrowserMode: in.BrowserMode, Editable: true}, nil
}

func (s *stubCFAPI) DeleteCacheRule(ctx context.Context, token, zoneID, ruleID string) error {
	s.cacheWrites = append(s.cacheWrites, "delete:"+ruleID)
	if ruleID == "missing" {
		return cloudflare.ErrCacheRuleNotFound
	}
	return nil
}

func (s *stubCFAPI) GetSecurityLevel(ctx context.Context, token, zoneID string) (cloudflare.SecurityLevel, error) {
	level := s.securityLevel
	if level == "" {
		level = "medium"
	}
	return cloudflare.SecurityLevel{Level: level, Editable: !s.securityLocked}, nil
}

func (s *stubCFAPI) SetSecurityLevel(ctx context.Context, token, zoneID, level string) error {
	s.securityWrites = append(s.securityWrites, "level:"+level)
	s.securityLevel = level
	return nil
}

func (s *stubCFAPI) ListFirewallRules(ctx context.Context, token, zoneID, phase string) (cloudflare.FirewallList, error) {
	s.securityWrites = append(s.securityWrites, "list:"+phase)
	return cloudflare.FirewallList{RulesetID: "rs-sec", Rules: []cloudflare.FirewallRule{}}, nil
}

func (s *stubCFAPI) CreateFirewallRule(ctx context.Context, token, zoneID, phase string, in cloudflare.FirewallRuleInput) (cloudflare.FirewallRule, error) {
	s.securityWrites = append(s.securityWrites, "create:"+phase)
	s.firewallIn = append(s.firewallIn, in)
	return cloudflare.FirewallRule{ID: "rule-new", Description: in.Description, Expression: in.Expression, Action: in.Action, Enabled: in.Enabled, Editable: true, Period: in.Period, Requests: in.Requests, Mitigation: in.Mitigation}, nil
}

func (s *stubCFAPI) UpdateFirewallRule(ctx context.Context, token, zoneID, phase, ruleID string, in cloudflare.FirewallRuleInput) (cloudflare.FirewallRule, error) {
	s.securityWrites = append(s.securityWrites, "update:"+ruleID)
	if ruleID == "locked" {
		return cloudflare.FirewallRule{}, cloudflare.ErrFirewallRuleLocked
	}
	return cloudflare.FirewallRule{ID: ruleID, Expression: in.Expression, Action: in.Action, Enabled: in.Enabled, Editable: true}, nil
}

func (s *stubCFAPI) ZoneAnalytics(ctx context.Context, token, zoneID string) (cloudflare.ZoneAnalytics, error) {
	s.statsCalls++
	if s.statsErr != nil {
		return cloudflare.ZoneAnalytics{}, s.statsErr
	}
	return cloudflare.ZoneAnalytics{Requests: 12, Bytes: 34, Threats: 1, CachedRequests: 5, Uniques: 3, FirewallEvents: 2, FirewallOK: true, Window: "today"}, nil
}

func (s *stubCFAPI) DeleteFirewallRule(ctx context.Context, token, zoneID, phase, ruleID string) error {
	s.securityWrites = append(s.securityWrites, "delete:"+ruleID)
	if ruleID == "missing" {
		return cloudflare.ErrFirewallRuleNotFound
	}
	return nil
}

func (s *stubCFAPI) PurgeCache(ctx context.Context, token, zoneID string, in cloudflare.PurgeInput) error {
	s.cacheWrites = append(s.cacheWrites, "purge")
	s.purgeIn = append(s.purgeIn, in)
	if strings.Contains(strings.Join(in.Files, " "), token) {
		return fmt.Errorf("purge failed %s", token)
	}
	return nil
}

func (s *stubCFAPI) DeleteDNSRecord(ctx context.Context, token, zoneID, recordID string) error {
	s.calls++
	s.deletes++
	s.deletedIDs = append(s.deletedIDs, recordID)
	return nil
}

func (s *stubCFAPI) Probe(ctx context.Context, token string) (cloudflare.ProbeResult, error) {
	s.calls++
	return cloudflare.ProbeResult{
		Verified: true,
		Accounts: []cloudflare.Account{{ID: "acct-1", Name: "Main"}},
		Checks:   []cloudflare.Check{{Name: "zones.read", OK: true, Status: 200}},
	}, nil
}

type storedCFAudit struct {
	Action string
	Meta   map[string]any
}

type fakeCFStore struct {
	settings  storage.CFSettings
	accounts  []storage.CFAccount
	zones     []storage.CFZone
	records   []storage.CFRecord
	warnings  []storage.CFWarning
	dns       []storage.DNSEntry
	stats     []storage.CFZoneStat
	nodes     []storage.LBNode
	ips       []storage.IPPoolEntry
	audits    []storedCFAudit
	touched   int
	saves     int
	markCalls int
	nextID    int64
}

func (f *fakeCFStore) touch() { f.touched++ }

func (f *fakeCFStore) GetCFSettings(ctx context.Context) (storage.CFSettings, error) {
	f.touch()
	item := f.settings
	if item.SyncIntervalMinutes == 0 {
		item.SyncIntervalMinutes = 15
	}
	return item, nil
}

func (f *fakeCFStore) SaveCFSettings(ctx context.Context, enabled bool, interval int) error {
	f.touch()
	f.saves++
	if interval < 1 || interval > 1440 {
		return fmt.Errorf("sync interval out of range")
	}
	f.settings.Enabled = enabled
	f.settings.SyncIntervalMinutes = interval
	return nil
}

func (f *fakeCFStore) TouchCFSync(ctx context.Context, at time.Time, status, errText string) error {
	f.touch()
	copied := at
	f.settings.LastSyncAt = &copied
	f.settings.LastSyncStatus = status
	f.settings.LastSyncError = errText
	return nil
}

func (f *fakeCFStore) ListCFAccounts(ctx context.Context) ([]storage.CFAccount, error) {
	f.touch()
	out := make([]storage.CFAccount, len(f.accounts))
	for i, acc := range f.accounts {
		acc.TokenEnc = ""
		out[i] = acc
	}
	return out, nil
}

func (f *fakeCFStore) ListCFAccountSecrets(ctx context.Context) ([]storage.CFAccount, error) {
	f.touch()
	return append([]storage.CFAccount(nil), f.accounts...), nil
}

func (f *fakeCFStore) GetCFAccountSecret(ctx context.Context, id int64) (storage.CFAccount, error) {
	f.touch()
	idx := f.accountIndex(id)
	if idx < 0 {
		return storage.CFAccount{}, storage.ErrCFAccountNotFound
	}
	return f.accounts[idx], nil
}

func (f *fakeCFStore) CreateCFAccount(ctx context.Context, name, tokenEnc, hint string) (int64, error) {
	f.touch()
	f.nextID++
	id := f.nextID
	f.accounts = append(f.accounts, storage.CFAccount{ID: id, Name: name, TokenEnc: tokenEnc, TokenHint: hint, Status: "pending"})
	return id, nil
}

func (f *fakeCFStore) UpdateCFAccountToken(ctx context.Context, id int64, tokenEnc, hint string) error {
	f.touch()
	idx := f.accountIndex(id)
	if idx < 0 {
		return storage.ErrCFAccountNotFound
	}
	f.accounts[idx].TokenEnc = tokenEnc
	f.accounts[idx].TokenHint = hint
	f.accounts[idx].Status = "pending"
	f.accounts[idx].LastError = ""
	return nil
}

func (f *fakeCFStore) RenameCFAccount(ctx context.Context, id int64, name string) error {
	f.touch()
	idx := f.accountIndex(id)
	if idx < 0 {
		return storage.ErrCFAccountNotFound
	}
	f.accounts[idx].Name = name
	return nil
}

func (f *fakeCFStore) UpdateCFAccountProbe(ctx context.Context, id int64, in storage.CFAccountProbe) error {
	f.touch()
	idx := f.accountIndex(id)
	if idx < 0 {
		return storage.ErrCFAccountNotFound
	}
	if in.CFAccountID != "" {
		f.accounts[idx].CFAccountID = in.CFAccountID
	}
	if in.CFAccountName != "" {
		f.accounts[idx].CFAccountName = in.CFAccountName
	}
	f.accounts[idx].Status = in.Status
	f.accounts[idx].LastError = in.LastError
	f.accounts[idx].Permissions = append(json.RawMessage(nil), in.Permissions...)
	verified := in.VerifiedAt
	f.accounts[idx].LastVerifiedAt = &verified
	return nil
}

func (f *fakeCFStore) UpdateCFAccountStatus(ctx context.Context, id int64, status, lastError string, verifiedAt *time.Time, cfAccountID, cfAccountName string) error {
	f.touch()
	idx := f.accountIndex(id)
	if idx < 0 {
		return storage.ErrCFAccountNotFound
	}
	f.accounts[idx].Status = status
	f.accounts[idx].LastError = lastError
	if verifiedAt != nil {
		f.accounts[idx].LastVerifiedAt = verifiedAt
	}
	if f.accounts[idx].CFAccountID == "" && cfAccountID != "" {
		f.accounts[idx].CFAccountID = cfAccountID
	}
	if f.accounts[idx].CFAccountName == "" && cfAccountName != "" {
		f.accounts[idx].CFAccountName = cfAccountName
	}
	return nil
}

func (f *fakeCFStore) DeleteCFAccount(ctx context.Context, id int64) error {
	f.touch()
	idx := f.accountIndex(id)
	if idx < 0 {
		return storage.ErrCFAccountNotFound
	}
	f.accounts = append(f.accounts[:idx], f.accounts[idx+1:]...)
	kept := f.zones[:0]
	for _, zone := range f.zones {
		if zone.AccountID != id {
			kept = append(kept, zone)
		}
	}
	f.zones = kept
	return nil
}

func (f *fakeCFStore) ListCFZones(ctx context.Context, accountID int64) ([]storage.CFZone, error) {
	f.touch()
	out := []storage.CFZone{}
	for _, zone := range f.zones {
		if accountID == 0 || zone.AccountID == accountID {
			out = append(out, zone)
		}
	}
	return out, nil
}

func (f *fakeCFStore) UpsertCFZone(ctx context.Context, z storage.CFZone) error {
	f.touch()
	for i, zone := range f.zones {
		if zone.AccountID == z.AccountID && zone.CFZoneID == z.CFZoneID {
			z.ID = zone.ID
			f.zones[i] = z
			return nil
		}
	}
	f.nextID++
	z.ID = f.nextID
	f.zones = append(f.zones, z)
	return nil
}

func (f *fakeCFStore) MarkCFZonesMissing(ctx context.Context, accountID int64, seen []string) error {
	f.touch()
	f.markCalls++
	present := map[string]bool{}
	for _, id := range seen {
		present[id] = true
	}
	for i, zone := range f.zones {
		if zone.AccountID == accountID && !present[zone.CFZoneID] {
			f.zones[i].Status = "missing_remote"
		}
	}
	return nil
}

func (f *fakeCFStore) ListCFAudit(ctx context.Context, limit int) ([]storage.AuditLogEntry, error) {
	f.touch()
	out := make([]storage.AuditLogEntry, 0, len(f.audits))
	for i, item := range f.audits {
		out = append(out, storage.AuditLogEntry{
			ID:       int64(i + 1),
			Action:   item.Action,
			Metadata: item.Meta,
		})
	}
	return out, nil
}

func (f *fakeCFStore) InsertAuditEvent(ctx context.Context, actorUserID *int64, action, targetType, targetID, ip, userAgent string, metadata map[string]any) error {
	f.touch()
	copied := map[string]any{}
	raw, _ := json.Marshal(metadata)
	_ = json.Unmarshal(raw, &copied)
	f.audits = append(f.audits, storedCFAudit{Action: action, Meta: copied})
	return nil
}

func (f *fakeCFStore) GetCFRecord(ctx context.Context, id int64) (storage.CFRecord, error) {
	f.touch()
	for _, item := range f.records {
		if item.ID == id {
			return item, nil
		}
	}
	return storage.CFRecord{}, storage.ErrCFRecordNotFound
}

func (f *fakeCFStore) DeleteCFRecord(ctx context.Context, id int64) error {
	f.touch()
	next := f.records[:0]
	found := false
	for _, item := range f.records {
		if item.ID == id {
			found = true
			continue
		}
		next = append(next, item)
	}
	if !found {
		return storage.ErrCFRecordNotFound
	}
	f.records = next
	return nil
}

func (f *fakeCFStore) GetCFWarning(ctx context.Context, id int64) (storage.CFWarning, error) {
	f.touch()
	for _, item := range f.warnings {
		if item.ID == id {
			return item, nil
		}
	}
	return storage.CFWarning{}, storage.ErrCFWarningNotFound
}

func (f *fakeCFStore) DeleteCFWarningsForRecord(ctx context.Context, zoneID int64, cfRecordID string) error {
	f.touch()
	next := f.warnings[:0]
	for _, item := range f.warnings {
		if item.ZoneID == zoneID && item.CFRecordID == cfRecordID {
			continue
		}
		next = append(next, item)
	}
	f.warnings = next
	return nil
}

func (f *fakeCFStore) GetCFZone(ctx context.Context, id int64) (storage.CFZone, error) {
	f.touch()
	for _, zone := range f.zones {
		if zone.ID == id {
			return zone, nil
		}
	}
	return storage.CFZone{}, storage.ErrCFZoneNotFound
}

func (f *fakeCFStore) ListCFRecords(ctx context.Context, zoneID int64) ([]storage.CFRecord, error) {
	f.touch()
	out := []storage.CFRecord{}
	for _, item := range f.records {
		if item.ZoneID == zoneID {
			out = append(out, item)
		}
	}
	return out, nil
}

func (f *fakeCFStore) UpsertCFRecord(ctx context.Context, item storage.CFRecord) error {
	f.touch()
	for i, current := range f.records {
		if current.ZoneID == item.ZoneID && current.CFRecordID == item.CFRecordID {
			item.ID = current.ID
			f.records[i] = item
			return nil
		}
	}
	f.nextID++
	item.ID = f.nextID
	f.records = append(f.records, item)
	return nil
}

func (f *fakeCFStore) MarkCFRecordsMissing(ctx context.Context, zoneID int64, seen []string) error {
	f.touch()
	present := map[string]bool{}
	for _, id := range seen {
		present[id] = true
	}
	for i, item := range f.records {
		if item.ZoneID == zoneID && !present[item.CFRecordID] {
			f.records[i].Status = "missing_remote"
		}
	}
	return nil
}

func (f *fakeCFStore) InsertCFWarning(ctx context.Context, item storage.CFWarning) error {
	f.touch()
	f.nextID++
	item.ID = f.nextID
	item.CreatedAt = time.Now().UTC()
	f.warnings = append(f.warnings, item)
	return nil
}

func (f *fakeCFStore) ListCFWarnings(ctx context.Context, zoneID int64) ([]storage.CFWarning, error) {
	f.touch()
	out := []storage.CFWarning{}
	for _, item := range f.warnings {
		if item.DismissedAt != nil {
			continue
		}
		if zoneID == 0 || item.ZoneID == zoneID {
			out = append(out, item)
		}
	}
	return out, nil
}

func (f *fakeCFStore) DismissCFWarning(ctx context.Context, id int64) error {
	f.touch()
	for i, item := range f.warnings {
		if item.ID == id && item.DismissedAt == nil {
			now := time.Now().UTC()
			f.warnings[i].DismissedAt = &now
			return nil
		}
	}
	return storage.ErrCFWarningNotFound
}

func (f *fakeCFStore) CreateDNSEntry(ctx context.Context, in storage.UpsertDNSEntryInput) (storage.DNSEntry, error) {
	f.touch()
	f.nextID++
	item := storage.DNSEntry{
		ID:          f.nextID,
		Hostname:    in.Hostname,
		LBNodeID:    in.LBNodeID,
		OwnerUserID: in.OwnerUserID,
		Weight:      in.Weight,
		State:       in.State,
		Note:        in.Note,
	}
	f.dns = append(f.dns, item)
	return item, nil
}

func (f *fakeCFStore) GetCFZoneStat(ctx context.Context, zoneID int64) (storage.CFZoneStat, error) {
	f.touch()
	for _, item := range f.stats {
		if item.ZoneID == zoneID {
			return item, nil
		}
	}
	return storage.CFZoneStat{ZoneID: zoneID}, nil
}

func (f *fakeCFStore) SaveCFZoneStat(ctx context.Context, item storage.CFZoneStat) error {
	f.touch()
	for i, current := range f.stats {
		if current.ZoneID == item.ZoneID {
			f.stats[i] = item
			return nil
		}
	}
	f.stats = append(f.stats, item)
	return nil
}

func (f *fakeCFStore) ListDNSEntries(ctx context.Context) ([]storage.DNSEntry, error) {
	f.touch()
	return append([]storage.DNSEntry(nil), f.dns...), nil
}

func (f *fakeCFStore) ListLBNodes(ctx context.Context) ([]storage.LBNode, error) {
	f.touch()
	return append([]storage.LBNode(nil), f.nodes...), nil
}

func (f *fakeCFStore) ListIPPoolEntries(ctx context.Context) ([]storage.IPPoolEntry, error) {
	f.touch()
	return append([]storage.IPPoolEntry(nil), f.ips...), nil
}

func (f *fakeCFStore) GetRuntimeSecret(ctx context.Context, key string) (string, error) {
	f.touch()
	return "", nil
}

func (f *fakeCFStore) accountIndex(id int64) int {
	for i, acc := range f.accounts {
		if acc.ID == id {
			return i
		}
	}
	return -1
}

func TestCloudflareRecordsMirrorExternalChanges(t *testing.T) {
	store := &fakeCFStore{settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15}}
	enc := mustEncryptCF(t, cfTestToken)
	store.accounts = []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111", Status: "active"}}
	store.zones = []storage.CFZone{{ID: 4, AccountID: 1, CFZoneID: "zone-1", Name: "play.example", Status: "active"}}
	lbID := int64(3)
	store.nodes = []storage.LBNode{{ID: lbID, Name: "LB-3", PublicIP: "10.1.1.8"}}
	store.dns = []storage.DNSEntry{{Hostname: "play.example", LBNodeID: &lbID, State: "ACTIVE"}}
	store.ips = []storage.IPPoolEntry{{IP: "10.9.9.9"}}
	off := false
	on := true
	client := &stubCFAPI{records: []cloudflare.DNSRecord{
		{ID: "rec-main", Type: "A", Name: "panel.example", Content: "10.9.9.9", TTL: 1, Proxied: &off},
		{ID: "rec-lb", Type: "A", Name: "lb.play.example", Content: "10.1.1.8", TTL: 1, Proxied: &off},
		{ID: "rec-dns", Type: "CNAME", Name: "play.example", Content: "origin.example", TTL: 300, Proxied: &on},
	}}
	server := newCFServer(store, client)
	server.cfg.PublicDomain = "panel.example"

	req := withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/sync", nil), RoleAdmin)
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, req)
	if resp.Code != http.StatusOK || len(store.records) != 3 || len(store.warnings) != 0 {
		t.Fatalf("first import status=%d records=%d warnings=%d body=%s", resp.Code, len(store.records), len(store.warnings), resp.Body.String())
	}
	if strings.Contains(resp.Body.String(), cfTestToken) || strings.Contains(auditText(store), cfTestToken) {
		t.Fatal("sync exposed the token")
	}

	client.records = []cloudflare.DNSRecord{
		{ID: "rec-main", Type: "A", Name: "panel.example", Content: "10.9.9.9", TTL: 1, Proxied: &off},
		{ID: "rec-dns", Type: "CNAME", Name: "play.example", Content: "other.example", TTL: 300, Proxied: &on},
		{ID: "rec-new", Type: "TXT", Name: "play.example", Content: "v=spf1", TTL: 1},
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/sync", nil), RoleAdmin))
	if resp.Code != http.StatusOK {
		t.Fatal(resp.Body.String())
	}
	var changed, deleted bool
	for _, item := range store.warnings {
		if item.Kind == "changed" && item.CFRecordID == "rec-dns" {
			changed = true
		}
		if item.Kind == "deleted" && item.CFRecordID == "rec-lb" {
			deleted = true
		}
	}
	if !changed || !deleted {
		t.Fatal("external change or deletion was not warned")
	}
	var missingKept bool
	for _, item := range store.records {
		if item.CFRecordID == "rec-lb" && item.Status == "missing_remote" && item.Content == "10.1.1.8" {
			missingKept = true
		}
		if item.CFRecordID == "rec-dns" && item.Content != "other.example" {
			t.Fatal("local mirror did not follow the external value")
		}
	}
	if !missingKept {
		t.Fatal("deleted record was removed locally")
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/sync", nil), RoleAdmin))
	if len(store.warnings) != 2 {
		t.Fatal("the same external change created another warning")
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/zones/4", nil), RoleAdmin))
	body := resp.Body.String()
	if resp.Code != http.StatusOK || !strings.Contains(body, `"kind":"main"`) || !strings.Contains(body, `"label":"LB-3"`) || !strings.Contains(body, `"kind":"dns_pool"`) {
		t.Fatalf("links missing status=%d body=%s", resp.Code, body)
	}

	store.settings.Enabled = false
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/admin/cloudflare/warnings/%d/dismiss", store.warnings[0].ID), nil), RoleAdmin))
	if resp.Code != http.StatusOK {
		t.Fatalf("dismiss while off status=%d", resp.Code)
	}
	before := client.creates
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records", strings.NewReader(`{"type":"A","name":"www","content":"1.2.3.4","ttl":1,"proxied":true}`)), RoleAdmin))
	if resp.Code != http.StatusConflict || client.creates != before {
		t.Fatalf("create while off status=%d creates=%d", resp.Code, client.creates)
	}

	store.settings.Enabled = true
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records", strings.NewReader(`{"type":"A","name":"www","content":"1.2.3.4","ttl":120,"proxied":false}`)), RoleAdmin))
	if resp.Code != http.StatusCreated || client.creates != before+1 {
		t.Fatalf("create status=%d creates=%d body=%s", resp.Code, client.creates, resp.Body.String())
	}
	if len(client.recordIn) != 1 || client.recordIn[0].Name != "www.play.example" || client.recordIn[0].Proxied == nil || *client.recordIn[0].Proxied {
		t.Fatal("create did not qualify the name or send proxy off")
	}
	if strings.Contains(resp.Body.String(), cfTestToken) {
		t.Fatal("create exposed the token")
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records", strings.NewReader(`{"type":"A","name":"www","content":"1.2.3.4","ttl":120}`)), RoleClient))
	if resp.Code != http.StatusForbidden || client.creates != before+1 {
		t.Fatal("a non-admin created a record")
	}

	client.recordErr = fmt.Errorf("list failed %s", cfTestToken)
	present := 0
	for _, item := range store.records {
		if item.Status == "present" {
			present++
		}
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/sync", nil), RoleAdmin))
	if resp.Code == http.StatusOK || strings.Contains(resp.Body.String(), cfTestToken) {
		t.Fatal("a failed record list was treated as success or leaked the token")
	}
	still := 0
	for _, item := range store.records {
		if item.Status == "present" {
			still++
		}
	}
	if still != present {
		t.Fatal("a failed record list marked records missing")
	}
}

func TestCloudflareRecordEditDeleteAndDismiss(t *testing.T) {
	off := false
	store := &fakeCFStore{settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15}}
	enc := mustEncryptCF(t, cfTestToken)
	store.accounts = []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111", Status: "active"}}
	store.zones = []storage.CFZone{{ID: 4, AccountID: 1, CFZoneID: "zone-1", Name: "play.example", Status: "active"}}
	store.dns = []storage.DNSEntry{{Hostname: "keep.example", State: "ACTIVE"}}
	store.records = []storage.CFRecord{
		{ID: 9, ZoneID: 4, CFRecordID: "rec-main", Type: "A", Name: "play.example", Content: "10.9.9.9", TTL: 1, Proxied: &off, Status: "present"},
		{ID: 10, ZoneID: 4, CFRecordID: "rec-txt", Type: "TXT", Name: "cf-test.play.example", Content: "old", TTL: 1, Status: "missing_remote"},
		{ID: 11, ZoneID: 4, CFRecordID: "rec-lb", Type: "A", Name: "lb.play.example", Content: "10.1.1.8", TTL: 1, Proxied: &off, Status: "missing_remote"},
		{ID: 12, ZoneID: 4, CFRecordID: "rec-old", Type: "TXT", Name: "gone.play.example", Content: "gone", TTL: 1, Status: "missing_remote"},
	}
	store.warnings = []storage.CFWarning{
		{ID: 3, ZoneID: 4, CFRecordID: "rec-txt", Name: "cf-test.play.example", Kind: "deleted", Before: []byte(`{}`), After: []byte(`{}`), Links: []byte(`[]`)},
		{ID: 4, ZoneID: 4, CFRecordID: "rec-lb", Name: "lb.play.example", Kind: "deleted", Before: []byte(`{}`), After: []byte(`{}`), Links: []byte(`[{"kind":"lb","label":"LB-3"}]`)},
	}
	store.ips = []storage.IPPoolEntry{{IP: "10.1.1.8", LBNodeID: int64Ptr(3)}}
	store.nodes = []storage.LBNode{{ID: 3, Name: "LB-3", PublicIP: "10.1.1.8"}}
	client := &stubCFAPI{}
	server := newCFServer(store, client)
	server.cfg.PublicDomain = "panel.example"

	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/zones/4", nil), RoleAdmin))
	if resp.Code != http.StatusOK || recordExists(store, "rec-old") || !recordExists(store, "rec-txt") {
		t.Fatalf("forgotten rows status=%d old=%v txt=%v", resp.Code, recordExists(store, "rec-old"), recordExists(store, "rec-txt"))
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/warnings/3/dismiss", nil), RoleAdmin))
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"removed":true`) || recordExists(store, "rec-txt") {
		t.Fatal("closing an unlinked deletion warning kept the local row")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/warnings/4/dismiss", nil), RoleAdmin))
	if resp.Code != http.StatusOK || strings.Contains(resp.Body.String(), `"removed":true`) || !recordExists(store, "rec-lb") {
		t.Fatal("closing a linked deletion warning removed the local row")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/zones/4", nil), RoleAdmin))
	if recordExists(store, "rec-old") {
		t.Fatal("an unlinked missing row stayed after its warning was already closed")
	}
	if !recordExists(store, "rec-lb") || len(store.dns) != 1 {
		t.Fatal("cleanup changed a linked record or DNS pool")
	}

	store.settings.Enabled = false
	before := client.updates
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/zones/4/records/9", strings.NewReader(`{"type":"A","name":"play.example","content":"10.9.9.10","ttl":120,"proxied":true}`)), RoleAdmin))
	if resp.Code != http.StatusConflict || client.updates != before {
		t.Fatalf("update while off status=%d updates=%d", resp.Code, client.updates)
	}
	store.settings.Enabled = true
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/zones/4/records/9", strings.NewReader(`{"type":"A","name":"play.example","content":"10.9.9.10","ttl":120,"proxied":true}`)), RoleAdmin))
	if resp.Code != http.StatusOK || client.updates != 1 || len(client.recordIn) != 1 || client.recordIn[0].Proxied == nil || !*client.recordIn[0].Proxied {
		t.Fatalf("update status=%d body=%s", resp.Code, resp.Body.String())
	}
	var mirrored bool
	for _, item := range store.records {
		if item.CFRecordID == "rec-main" && item.Content == "10.9.9.10" && item.Proxied != nil && *item.Proxied {
			mirrored = true
		}
	}
	if !mirrored {
		t.Fatal("update did not mirror the confirmed value")
	}
	for _, item := range store.warnings {
		if item.Kind == "changed" || item.CFRecordID == "rec-main" {
			t.Fatal("update created a warning")
		}
	}
	if strings.Contains(resp.Body.String()+auditText(store), cfTestToken) {
		t.Fatal("update exposed the token")
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodDelete, "/api/admin/cloudflare/zones/4/records/9", nil), RoleClient))
	if resp.Code != http.StatusForbidden || client.deletes != 0 {
		t.Fatal("a non-admin deleted a record")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodDelete, "/api/admin/cloudflare/zones/4/records/9", nil), RoleAdmin))
	if resp.Code != http.StatusOK || client.deletes != 1 || len(client.deletedIDs) != 1 || client.deletedIDs[0] != "rec-main" || recordExists(store, "rec-main") {
		t.Fatalf("delete status=%d deletes=%d", resp.Code, client.deletes)
	}
	if len(store.dns) != 1 {
		t.Fatal("deleting a cloudflare record changed DNS pool")
	}
}

func TestCloudflareBulkRecords(t *testing.T) {
	off := false
	store := &fakeCFStore{settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15}}
	enc := mustEncryptCF(t, cfTestToken)
	store.accounts = []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111"}}
	store.zones = []storage.CFZone{{ID: 4, AccountID: 1, CFZoneID: "zone-1", Name: "play.example", Status: "active"}}
	store.dns = []storage.DNSEntry{{Hostname: "keep.example", State: "ACTIVE"}}
	store.records = []storage.CFRecord{
		{ID: 1, ZoneID: 4, CFRecordID: "rec-a", Type: "A", Name: "a.play.example", Content: "1.1.1.1", TTL: 1, Proxied: &off, Status: "present"},
		{ID: 2, ZoneID: 4, CFRecordID: "rec-b", Type: "A", Name: "play.example", Content: "10.9.9.9", TTL: 1, Proxied: &off, Status: "present"},
		{ID: 3, ZoneID: 4, CFRecordID: "rec-txt", Type: "TXT", Name: "txt.play.example", Content: "hello", TTL: 1, Status: "present"},
	}
	client := &stubCFAPI{}
	server := newCFServer(store, client)
	server.cfg.PublicDomain = "play.example"

	body := `{"ids":[1,2,3],"action":"proxy","proxied":true}`
	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/bulk", strings.NewReader(body)), RoleAdmin))
	if resp.Code != http.StatusOK || client.updates != 2 || !strings.Contains(resp.Body.String(), "tipul nu poate fi proxiat") {
		t.Fatalf("proxy bulk status=%d updates=%d body=%s", resp.Code, client.updates, resp.Body.String())
	}
	if strings.Contains(resp.Body.String()+auditText(store), cfTestToken) || len(store.dns) != 1 {
		t.Fatal("bulk exposed the token or changed DNS pool")
	}
	var proxiedA, proxiedB bool
	for _, item := range store.records {
		if item.CFRecordID == "rec-a" && item.Proxied != nil && *item.Proxied {
			proxiedA = true
		}
		if item.CFRecordID == "rec-b" && item.Proxied != nil && *item.Proxied {
			proxiedB = true
		}
	}
	if !proxiedA || !proxiedB || len(store.audits) != 3 {
		t.Fatal("bulk proxy did not mirror both records or did not audit each row")
	}

	store.settings.Enabled = false
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/bulk", strings.NewReader(`{"ids":[1],"action":"delete"}`)), RoleAdmin))
	if resp.Code != http.StatusConflict || client.deletes != 0 {
		t.Fatal("bulk ran while the module was off")
	}
	store.settings.Enabled = true
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/bulk", strings.NewReader(`{"ids":[1]}`)), RoleClient))
	if resp.Code != http.StatusForbidden || client.deletes != 0 {
		t.Fatal("a non-admin ran a bulk change")
	}

	client.failRecordID = "rec-b"
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/bulk", strings.NewReader(`{"ids":[1,2],"action":"ttl","ttl":120}`)), RoleAdmin))
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "update failed") {
		t.Fatalf("partial bulk status=%d body=%s", resp.Code, resp.Body.String())
	}
	var ttlA int
	var ttlB int
	for _, item := range store.records {
		if item.CFRecordID == "rec-a" {
			ttlA = item.TTL
		}
		if item.CFRecordID == "rec-b" {
			ttlB = item.TTL
		}
	}
	if ttlA != 120 || ttlB == 120 {
		t.Fatal("a failed row stopped the other row or was stored anyway")
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/bulk", strings.NewReader(`{"ids":[1,3],"action":"delete"}`)), RoleAdmin))
	if resp.Code != http.StatusOK || client.deletes != 2 || recordExists(store, "rec-a") || recordExists(store, "rec-txt") || !recordExists(store, "rec-b") {
		t.Fatalf("delete bulk deletes=%d", client.deletes)
	}
	if len(store.dns) != 1 {
		t.Fatal("bulk delete changed DNS pool")
	}
}

func TestCloudflareSSLModeNeedsConfirmationOnTheServer(t *testing.T) {
	store := &fakeCFStore{settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15}}
	enc := mustEncryptCF(t, cfTestToken)
	store.accounts = []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111"}}
	store.zones = []storage.CFZone{{ID: 4, AccountID: 1, CFZoneID: "zone-1", Name: "play.example", Status: "active"}}
	store.dns = []storage.DNSEntry{{Hostname: "keep.example", State: "ACTIVE"}}
	client := &stubCFAPI{sslMode: "full", sslAuto: "auto"}
	server := newCFServer(store, client)

	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/zones/4/ssl", nil), RoleClient))
	if resp.Code != http.StatusForbidden || len(client.sslWrites) != 0 {
		t.Fatal("a non-admin read the ssl mode")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/zones/4/ssl", strings.NewReader(`{"mode":"origin_pull"}`)), RoleAdmin))
	if resp.Code != http.StatusBadRequest || len(client.sslWrites) != 0 {
		t.Fatal("an unsupported ssl mode was sent")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/zones/4/ssl", strings.NewReader(`{"mode":"strict"}`)), RoleAdmin))
	if resp.Code != http.StatusOK || strings.Join(client.sslWrites, ",") != "automatic:custom,ssl:strict" {
		t.Fatalf("writes=%v body=%s", client.sslWrites, resp.Body.String())
	}
	if strings.Contains(resp.Body.String()+auditText(store), cfTestToken) || len(store.dns) != 1 {
		t.Fatal("ssl update exposed the token or changed DNS pool")
	}

	store.settings.Enabled = false
	before := len(client.sslWrites)
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/zones/4/ssl", nil), RoleAdmin))
	if resp.Code != http.StatusConflict || len(client.sslWrites) != before {
		t.Fatal("ssl was read while the module was off")
	}
}

func TestCloudflareCacheRulesAndPurgeNeedConfirmation(t *testing.T) {
	store := &fakeCFStore{settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15}}
	enc := mustEncryptCF(t, cfTestToken)
	store.accounts = []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111"}}
	store.zones = []storage.CFZone{{ID: 4, AccountID: 1, CFZoneID: "zone-1", Name: "play.example", Status: "active"}}
	store.dns = []storage.DNSEntry{{Hostname: "keep.example", State: "ACTIVE"}}
	client := &stubCFAPI{}
	server := newCFServer(store, client)

	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/zones/4/cache", nil), RoleClient))
	if resp.Code != http.StatusForbidden || len(client.cacheWrites) != 0 {
		t.Fatal("a non-admin read the cache rules")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/cache/rules", strings.NewReader(`{"match":"host","host":"not a host","cache":true}`)), RoleAdmin))
	if resp.Code != http.StatusBadRequest || len(client.cacheWrites) != 0 {
		t.Fatal("an invalid cache rule was sent")
	}
	files := make([]string, 101)
	for i := range files {
		files[i] = fmt.Sprintf("https://play.example/%d", i)
	}
	rawFiles, _ := json.Marshal(map[string]any{"files": files})
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/cache/purge", strings.NewReader(string(rawFiles))), RoleAdmin))
	if resp.Code != http.StatusBadRequest || len(client.purgeIn) != 0 {
		t.Fatal("a purge above the request cap was sent")
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/cache/rules", strings.NewReader(`{"description":"poze","match":"host","host":"play.example","cache":true,"edge_ttl":120,"browser_mode":"bypass","enabled":true}`)), RoleAdmin))
	if resp.Code != http.StatusOK || len(client.cacheIn) != 1 || client.cacheIn[0].Expression != `(http.host eq "play.example")` || !client.cacheIn[0].Cache || client.cacheIn[0].EdgeTTL != 120 || client.cacheIn[0].BrowserMode != "bypass" {
		t.Fatalf("create status=%d body=%s in=%+v", resp.Code, resp.Body.String(), client.cacheIn)
	}
	if strings.Contains(resp.Body.String()+auditText(store), cfTestToken) || len(store.dns) != 1 || store.audits[len(store.audits)-1].Action != "CF_CACHE_RULE_CREATE" {
		t.Fatal("cache create exposed the token or changed DNS pool")
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/zones/4/cache/rules/locked", strings.NewReader(`{"match":"all","cache":false}`)), RoleAdmin))
	if resp.Code != http.StatusConflict || store.audits[len(store.audits)-1].Action == "CF_CACHE_RULE_UPDATE" {
		t.Fatal("a locked cache rule was saved")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodDelete, "/api/admin/cloudflare/zones/4/cache/rules/missing", nil), RoleAdmin))
	if resp.Code != http.StatusNotFound {
		t.Fatal("a missing cache rule was deleted")
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/cache/purge", strings.NewReader(`{"everything":true,"files":["https://play.example/a"]}`)), RoleAdmin))
	if resp.Code != http.StatusBadRequest || len(client.purgeIn) != 0 {
		t.Fatal("a mixed purge was sent")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/cache/purge", strings.NewReader(`{"everything":true}`)), RoleAdmin))
	if resp.Code != http.StatusOK || len(client.purgeIn) != 1 || !client.purgeIn[0].Everything || store.audits[len(store.audits)-1].Action != "CF_CACHE_PURGE" || len(store.dns) != 1 {
		t.Fatalf("purge status=%d writes=%v", resp.Code, client.purgeIn)
	}

	store.settings.Enabled = false
	before := len(client.purgeIn)
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/cache/purge", strings.NewReader(`{"everything":true}`)), RoleAdmin))
	if resp.Code != http.StatusConflict || len(client.purgeIn) != before {
		t.Fatal("cache was purged while the module was off")
	}
}

func TestCloudflareSecurityNeedsConfirmationAndDoesNotStartUnderAttack(t *testing.T) {
	store := &fakeCFStore{settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15}}
	enc := mustEncryptCF(t, cfTestToken)
	store.accounts = []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111"}}
	store.zones = []storage.CFZone{{ID: 4, AccountID: 1, CFZoneID: "zone-1", Name: "play.example", Status: "active"}}
	store.dns = []storage.DNSEntry{{Hostname: "keep.example", State: "ACTIVE"}}
	client := &stubCFAPI{}
	server := newCFServer(store, client)

	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/zones/4/security", nil), RoleClient))
	if resp.Code != http.StatusForbidden || len(client.securityWrites) != 0 {
		t.Fatal("a non-admin read the security settings")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/zones/4/security", strings.NewReader(`{"level":"attack"}`)), RoleAdmin))
	if resp.Code != http.StatusBadRequest || len(client.securityWrites) != 0 {
		t.Fatal("an unknown security level was sent")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/zones/4/security", strings.NewReader(`{"level":"medium"}`)), RoleAdmin))
	if resp.Code != http.StatusOK || len(client.securityWrites) != 0 {
		t.Fatal("the current security level was written again")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/sync", nil), RoleAdmin))
	if strings.Contains(strings.Join(client.securityWrites, ","), "under_attack") || len(store.dns) != 1 {
		t.Fatal("sync turned on under attack or changed DNS pool")
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/zones/4/security", strings.NewReader(`{"level":"under_attack"}`)), RoleAdmin))
	if resp.Code != http.StatusOK || strings.Join(client.securityWrites, ",") != "level:under_attack" {
		t.Fatalf("writes=%v body=%s", client.securityWrites, resp.Body.String())
	}
	if strings.Contains(resp.Body.String()+auditText(store), cfTestToken) || store.audits[len(store.audits)-1].Action != "CF_SECURITY_LEVEL" || len(store.dns) != 1 {
		t.Fatal("under attack exposed the token or changed DNS pool")
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/security/rules", strings.NewReader(`{"match":"path","path":"/login","action":"log"}`)), RoleAdmin))
	if resp.Code != http.StatusBadRequest {
		t.Fatal("the log action was accepted")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/security/rules", strings.NewReader(`{"description":"login","match":"path","path":"/login","action":"block","enabled":true}`)), RoleAdmin))
	if resp.Code != http.StatusOK || len(client.firewallIn) != 1 || client.firewallIn[0].Expression != `(starts_with(http.request.uri.path, "/login"))` || client.firewallIn[0].Action != "block" || client.firewallIn[0].Rate {
		t.Fatalf("waf status=%d in=%+v", resp.Code, client.firewallIn)
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/security/rates", strings.NewReader(`{"match":"path","path":"/api","action":"block","period":11,"requests":20,"mitigation":10}`)), RoleAdmin))
	if resp.Code != http.StatusBadRequest || len(client.firewallIn) != 1 {
		t.Fatal("an unsupported rate period was sent")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/security/rates", strings.NewReader(`{"match":"path","path":"/api","action":"block","period":10,"requests":20,"mitigation":10}`)), RoleAdmin))
	if resp.Code != http.StatusOK || len(client.firewallIn) != 2 || !client.firewallIn[1].Rate || client.firewallIn[1].Period != 10 || client.firewallIn[1].Requests != 20 {
		t.Fatalf("rate in=%+v", client.firewallIn)
	}
	if store.audits[len(store.audits)-1].Action != "CF_RATE_RULE_CREATE" || len(store.dns) != 1 {
		t.Fatal("rate create changed DNS pool")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/zones/4/security/rules/locked", strings.NewReader(`{"match":"path","path":"/login","action":"block"}`)), RoleAdmin))
	if resp.Code != http.StatusConflict || store.audits[len(store.audits)-1].Action == "CF_WAF_RULE_UPDATE" {
		t.Fatal("a locked waf rule was saved")
	}

	store.settings.Enabled = false
	before := len(client.securityWrites)
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPatch, "/api/admin/cloudflare/zones/4/security", strings.NewReader(`{"level":"high"}`)), RoleAdmin))
	if resp.Code != http.StatusConflict || len(client.securityWrites) != before {
		t.Fatal("security changed while the module was off")
	}
}

func recordExists(store *fakeCFStore, cfID string) bool {
	for _, item := range store.records {
		if item.CFRecordID == cfID {
			return true
		}
	}
	return false
}

func int64Ptr(v int64) *int64 { return &v }

func TestCloudflareStatsPoolAndStaffAccess(t *testing.T) {
	enc := mustEncryptCF(t, cfTestToken)
	store := &fakeCFStore{
		settings: storage.CFSettings{Enabled: true, SyncIntervalMinutes: 15},
		accounts: []storage.CFAccount{{ID: 1, Name: "main", TokenEnc: enc, TokenHint: "1111"}},
		zones:    []storage.CFZone{{ID: 4, AccountID: 1, CFZoneID: "abc123def456", Name: "play.example", Status: "active"}},
		records: []storage.CFRecord{
			{ID: 9, ZoneID: 4, Type: "A", Name: "play.example", Content: "1.2.3.4", Status: "present"},
			{ID: 10, ZoneID: 4, Type: "TXT", Name: "txt.play.example", Content: "v", Status: "present"},
		},
		nodes: []storage.LBNode{{ID: 6, Name: "filme"}},
	}
	client := &stubCFAPI{}
	server := newCFServer(store, client)

	resp := httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/settings", nil), RoleReseller))
	if resp.Code != http.StatusForbidden {
		t.Fatalf("reseller settings %d", resp.Code)
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/zones/4", nil), RoleSubreseller))
	if resp.Code != http.StatusForbidden {
		t.Fatalf("subreseller zone %d %s", resp.Code, resp.Body.String())
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/settings", nil), RoleClient))
	if resp.Code != http.StatusForbidden {
		t.Fatalf("client settings %d", resp.Code)
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/zones/4/stats", nil), RoleAdmin))
	if resp.Code != http.StatusOK || client.statsCalls != 0 {
		t.Fatalf("stats read status=%d calls=%d", resp.Code, client.statsCalls)
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/stats", nil), RoleAdmin))
	if resp.Code != http.StatusOK || client.statsCalls != 1 || !strings.Contains(resp.Body.String(), `"requests":12`) || strings.Contains(resp.Body.String(), cfTestToken) {
		t.Fatalf("refresh %d calls=%d %s", resp.Code, client.statsCalls, resp.Body.String())
	}

	store.settings.Enabled = false
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodGet, "/api/admin/cloudflare/zones/4/stats", nil), RoleAdmin))
	if resp.Code != http.StatusOK || client.statsCalls != 1 || !strings.Contains(resp.Body.String(), `"requests":12`) {
		t.Fatal("module off hid the snapshot")
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/stats", nil), RoleAdmin))
	if resp.Code != http.StatusConflict || client.statsCalls != 1 {
		t.Fatalf("off refresh status=%d calls=%d", resp.Code, client.statsCalls)
	}

	store.settings.Enabled = true
	client.statsErr = fmt.Errorf("graphql down %s", cfTestToken)
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/stats", nil), RoleAdmin))
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"requests":12`) || !strings.Contains(resp.Body.String(), "graphql down") || strings.Contains(resp.Body.String(), cfTestToken) {
		t.Fatalf("failed refresh %s", resp.Body.String())
	}

	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/9/pool", strings.NewReader(`{"target":"main"}`)), RoleReseller))
	if resp.Code != http.StatusForbidden || len(store.dns) != 0 {
		t.Fatalf("reseller pool %d %+v", resp.Code, store.dns)
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/9/pool", strings.NewReader(`{"target":"main"}`)), RoleAdmin))
	if resp.Code != http.StatusOK || len(store.dns) != 1 || store.dns[0].Hostname != "play.example" || store.dns[0].LBNodeID != nil || store.dns[0].State != "DISABLED" || store.dns[0].OwnerUserID != nil {
		t.Fatalf("main pool %d %+v", resp.Code, store.dns)
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/9/pool", strings.NewReader(`{"target":"lb","lb_node_id":6}`)), RoleSubreseller))
	if resp.Code != http.StatusForbidden || len(store.dns) != 1 {
		t.Fatalf("subreseller pool %d %+v", resp.Code, store.dns)
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/9/pool", strings.NewReader(`{"target":"lb","lb_node_id":6}`)), RoleAdmin))
	if resp.Code != http.StatusOK || len(store.dns) != 2 || store.dns[1].LBNodeID == nil || *store.dns[1].LBNodeID != 6 || store.dns[1].OwnerUserID != nil {
		t.Fatalf("lb pool %d %+v", resp.Code, store.dns)
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/9/pool", strings.NewReader(`{"target":"main"}`)), RoleAdmin))
	if resp.Code != http.StatusConflict {
		t.Fatalf("duplicate %d", resp.Code)
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/10/pool", strings.NewReader(`{"target":"main"}`)), RoleAdmin))
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("txt %d", resp.Code)
	}
	resp = httptest.NewRecorder()
	server.handleAdminCloudflare(resp, withCFUser(httptest.NewRequest(http.MethodPost, "/api/admin/cloudflare/zones/4/records/9/pool", strings.NewReader(`{"target":"lb","lb_node_id":6}`)), RoleClient))
	if resp.Code != http.StatusForbidden || client.statsCalls != 2 {
		t.Fatalf("client pool %d calls=%d", resp.Code, client.statsCalls)
	}
	found := false
	for _, item := range store.audits {
		if item.Action == "CF_DNS_POOL_ADD" && item.Meta["dns_pool_write"] == true {
			found = true
		}
	}
	if !found {
		t.Fatal("pool write was not audited")
	}
	if strings.Contains(auditText(store), cfTestToken) {
		t.Fatal("audit exposed the token")
	}
}

func newCFServer(store *fakeCFStore, client cfAPI) *Server {
	return &Server{
		cfg:              config.Config{EncKey: "local-test-key"},
		cfStoreOverride:  store,
		cfClientOverride: client,
	}
}

func withCFUser(req *http.Request, role Role) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), requestUserKey, RequestUser{ID: 7, Role: role}))
}

func mustEncryptCF(t *testing.T, token string) string {
	t.Helper()
	enc, err := security.EncryptString(token, "local-test-key")
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func auditText(store *fakeCFStore) string {
	raw, _ := json.Marshal(store.audits)
	return string(raw)
}

func assertNoCFSecret(t *testing.T, body string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(body, secret) {
			t.Fatal("a cloudflare token was exposed")
		}
	}
}
