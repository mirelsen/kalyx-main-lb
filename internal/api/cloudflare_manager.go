package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"kalyx/internal/cloudflare"
	"kalyx/internal/security"
	"kalyx/internal/storage"
)

var (
	errCFDisabled        = errors.New("cloudflare module is off")
	errCFSyncBusy        = errors.New("cloudflare sync already running")
	errCFKeyMissing      = errors.New("encryption key is not configured")
	errCFTokenUnreadable = errors.New("stored token could not be read")
	errCFInvalidToken    = errors.New("invalid token")
	errCFInvalidDomain   = errors.New("invalid domain")
	errCFAccountRequired = errors.New("Lipsește ID-ul contului Cloudflare. Copiază-l din adresa dashboard-ului, după dash.cloudflare.com/")
	errCFInvalidRecord   = errors.New("înregistrarea DNS nu este validă")
	errCFRecordMissing   = errors.New("înregistrarea nu mai este în Cloudflare")
	errCFBulkEmpty       = errors.New("alege cel puțin o înregistrare")
	errCFBulkAction      = errors.New("acțiunea în masă nu este validă")
	errCFBulkLimit       = errors.New("poți trimite cel mult 100 de înregistrări odată")
	errCFSSLMode         = errors.New("modul SSL nu este valid")
	errCFSSLLocked       = errors.New("Cloudflare nu permite modificarea modului SSL")
	errCFCacheRule       = errors.New("regula de cache nu este validă")
	errCFCacheLocked     = errors.New("regula are setări pe care panoul nu le schimbă")
	errCFCacheMissing    = errors.New("regula nu mai este în Cloudflare")
	errCFPurge           = errors.New("golirea cache-ului nu este validă")
	errCFSecurityLevel   = errors.New("nivelul de securitate nu este valid")
	errCFSecurityLocked  = errors.New("Cloudflare nu permite modificarea nivelului de securitate")
	errCFWAFRule         = errors.New("regula WAF nu este validă")
	errCFWAFLocked       = errors.New("regula are setări pe care panoul nu le schimbă")
	errCFWAFMissing      = errors.New("regula nu mai este în Cloudflare")
	errCFPoolRecord      = errors.New("doar o înregistrare A, AAAA sau CNAME poate intra în DNS Pool")
	errCFPoolTarget      = errors.New("alege MAIN sau un LB")
	errCFPoolExists      = errors.New("hostname-ul este deja în DNS Pool pe ținta aleasă")
	cfSchemaWarned       atomic.Bool
)

type cfStore interface {
	GetCFSettings(ctx context.Context) (storage.CFSettings, error)
	SaveCFSettings(ctx context.Context, enabled bool, interval int) error
	TouchCFSync(ctx context.Context, at time.Time, status, errText string) error
	ListCFAccounts(ctx context.Context) ([]storage.CFAccount, error)
	ListCFAccountSecrets(ctx context.Context) ([]storage.CFAccount, error)
	GetCFAccountSecret(ctx context.Context, id int64) (storage.CFAccount, error)
	CreateCFAccount(ctx context.Context, name, tokenEnc, hint string) (int64, error)
	UpdateCFAccountToken(ctx context.Context, id int64, tokenEnc, hint string) error
	RenameCFAccount(ctx context.Context, id int64, name string) error
	UpdateCFAccountProbe(ctx context.Context, id int64, in storage.CFAccountProbe) error
	UpdateCFAccountStatus(ctx context.Context, id int64, status, lastError string, verifiedAt *time.Time, cfAccountID, cfAccountName string) error
	DeleteCFAccount(ctx context.Context, id int64) error
	ListCFZones(ctx context.Context, accountID int64) ([]storage.CFZone, error)
	UpsertCFZone(ctx context.Context, z storage.CFZone) error
	MarkCFZonesMissing(ctx context.Context, accountID int64, seen []string) error
	ListCFAudit(ctx context.Context, limit int) ([]storage.AuditLogEntry, error)
	InsertAuditEvent(ctx context.Context, actorUserID *int64, action, targetType, targetID, ip, userAgent string, metadata map[string]any) error
	GetCFZone(ctx context.Context, id int64) (storage.CFZone, error)
	ListCFRecords(ctx context.Context, zoneID int64) ([]storage.CFRecord, error)
	GetCFRecord(ctx context.Context, id int64) (storage.CFRecord, error)
	UpsertCFRecord(ctx context.Context, item storage.CFRecord) error
	DeleteCFRecord(ctx context.Context, id int64) error
	MarkCFRecordsMissing(ctx context.Context, zoneID int64, seen []string) error
	InsertCFWarning(ctx context.Context, item storage.CFWarning) error
	GetCFWarning(ctx context.Context, id int64) (storage.CFWarning, error)
	ListCFWarnings(ctx context.Context, zoneID int64) ([]storage.CFWarning, error)
	DeleteCFWarningsForRecord(ctx context.Context, zoneID int64, cfRecordID string) error
	DismissCFWarning(ctx context.Context, id int64) error
	ListDNSEntries(ctx context.Context) ([]storage.DNSEntry, error)
	CreateDNSEntry(ctx context.Context, in storage.UpsertDNSEntryInput) (storage.DNSEntry, error)
	GetCFZoneStat(ctx context.Context, zoneID int64) (storage.CFZoneStat, error)
	SaveCFZoneStat(ctx context.Context, item storage.CFZoneStat) error
	ListLBNodes(ctx context.Context) ([]storage.LBNode, error)
	ListIPPoolEntries(ctx context.Context) ([]storage.IPPoolEntry, error)
	GetRuntimeSecret(ctx context.Context, key string) (string, error)
}

type cfAPI interface {
	ListZones(ctx context.Context, token string) ([]cloudflare.Zone, error)
	CreateZone(ctx context.Context, token string, in cloudflare.CreateZoneInput) (cloudflare.Zone, error)
	Probe(ctx context.Context, token string) (cloudflare.ProbeResult, error)
	ListDNSRecords(ctx context.Context, token, zoneID string) ([]cloudflare.DNSRecord, error)
	CreateDNSRecord(ctx context.Context, token, zoneID string, in cloudflare.DNSRecordInput) (cloudflare.DNSRecord, error)
	UpdateDNSRecord(ctx context.Context, token, zoneID, recordID string, in cloudflare.DNSRecordInput) (cloudflare.DNSRecord, error)
	DeleteDNSRecord(ctx context.Context, token, zoneID, recordID string) error
	GetSSL(ctx context.Context, token, zoneID string) (cloudflare.SSLState, error)
	SetSSLMode(ctx context.Context, token, zoneID, mode string) error
	SetSSLAutomatic(ctx context.Context, token, zoneID, mode string) error
	ListCacheRules(ctx context.Context, token, zoneID string) (cloudflare.CacheList, error)
	CreateCacheRule(ctx context.Context, token, zoneID string, in cloudflare.CacheRuleInput) (cloudflare.CacheRule, error)
	UpdateCacheRule(ctx context.Context, token, zoneID, ruleID string, in cloudflare.CacheRuleInput) (cloudflare.CacheRule, error)
	DeleteCacheRule(ctx context.Context, token, zoneID, ruleID string) error
	PurgeCache(ctx context.Context, token, zoneID string, in cloudflare.PurgeInput) error
	GetSecurityLevel(ctx context.Context, token, zoneID string) (cloudflare.SecurityLevel, error)
	SetSecurityLevel(ctx context.Context, token, zoneID, level string) error
	ListFirewallRules(ctx context.Context, token, zoneID, phase string) (cloudflare.FirewallList, error)
	CreateFirewallRule(ctx context.Context, token, zoneID, phase string, in cloudflare.FirewallRuleInput) (cloudflare.FirewallRule, error)
	UpdateFirewallRule(ctx context.Context, token, zoneID, phase, ruleID string, in cloudflare.FirewallRuleInput) (cloudflare.FirewallRule, error)
	DeleteFirewallRule(ctx context.Context, token, zoneID, phase, ruleID string) error
	ZoneAnalytics(ctx context.Context, token, zoneID string) (cloudflare.ZoneAnalytics, error)
}

type cfAccountView struct {
	ID             int64           `json:"id"`
	Name           string          `json:"name"`
	TokenHint      string          `json:"token_hint"`
	CFAccountID    string          `json:"cf_account_id"`
	CFAccountName  string          `json:"cf_account_name"`
	Permissions    json.RawMessage `json:"permissions"`
	Status         string          `json:"status"`
	LastVerifiedAt *time.Time      `json:"last_verified_at,omitempty"`
	LastError      string          `json:"last_error"`
	ZoneCount      int             `json:"zone_count"`
}

type cfSyncReport struct {
	Status   string   `json:"status"`
	Accounts int      `json:"accounts"`
	Zones    int      `json:"zones"`
	Errors   []string `json:"errors"`
}

func (s *Server) cfStore() cfStore {
	if s.cfStoreOverride != nil {
		return s.cfStoreOverride
	}
	return s.repo
}

func (s *Server) cfClient() cfAPI {
	if s.cfClientOverride != nil {
		return s.cfClientOverride
	}
	return cloudflare.NewClient(nil)
}

func (s *Server) runCloudflareSyncScheduler() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.cloudflareSyncScheduled()
	}
}

func (s *Server) cloudflareSyncScheduled() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	settings, err := s.cfStore().GetCFSettings(ctx)
	if err != nil {
		if !cfSchemaWarned.Swap(true) {
			log.Printf("cloudflare sync skipped: %s", safeCFErr(err))
		}
		return
	}
	cfSchemaWarned.Store(false)
	if !settings.Enabled {
		return
	}
	s.snapshotStaleCFStats(ctx, settings)
	interval := settings.SyncIntervalMinutes
	if interval < 1 {
		interval = 15
	}
	if settings.LastSyncAt != nil && time.Since(*settings.LastSyncAt) < time.Duration(interval)*time.Minute {
		return
	}
	_, _ = s.runCFSync(ctx, nil)
}

func (s *Server) handleAdminCloudflare(w http.ResponseWriter, r *http.Request) {
	user, ok := cfAdmin(w, r)
	if !ok {
		return
	}
	parts := cfPath(r.URL.Path)
	switch {
	case len(parts) == 1 && parts[0] == "settings":
		s.cfSettings(w, r, user)
	case len(parts) == 1 && parts[0] == "sync" && r.Method == http.MethodPost:
		s.cfSyncNow(w, r, user)
	case len(parts) == 1 && parts[0] == "accounts" && r.Method == http.MethodGet:
		s.cfListAccounts(w, r)
	case len(parts) == 1 && parts[0] == "accounts" && r.Method == http.MethodPost:
		s.cfCreateAccount(w, r, user)
	case len(parts) == 2 && parts[0] == "accounts" && r.Method == http.MethodPatch:
		s.cfPatchAccount(w, r, user, parts[1])
	case len(parts) == 2 && parts[0] == "accounts" && r.Method == http.MethodDelete:
		s.cfDeleteAccount(w, r, user, parts[1])
	case len(parts) == 3 && parts[0] == "accounts" && parts[2] == "verify" && r.Method == http.MethodPost:
		s.cfVerifyAccount(w, r, user, parts[1])
	case len(parts) == 1 && parts[0] == "zones" && r.Method == http.MethodGet:
		s.cfListZones(w, r)
	case len(parts) == 1 && parts[0] == "zones" && r.Method == http.MethodPost:
		s.cfCreateZone(w, r, user)
	case len(parts) == 2 && parts[0] == "zones" && r.Method == http.MethodGet:
		s.cfGetZone(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "records" && r.Method == http.MethodPost:
		s.cfCreateRecord(w, r, user, parts[1])
	case len(parts) == 4 && parts[0] == "zones" && parts[2] == "records" && parts[3] == "bulk" && r.Method == http.MethodPost:
		s.cfBulkRecords(w, r, user, parts[1])
	case len(parts) == 4 && parts[0] == "zones" && parts[2] == "records" && r.Method == http.MethodPatch:
		s.cfUpdateRecord(w, r, user, parts[1], parts[3])
	case len(parts) == 4 && parts[0] == "zones" && parts[2] == "records" && r.Method == http.MethodDelete:
		s.cfDeleteRecord(w, r, user, parts[1], parts[3])
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "ssl" && r.Method == http.MethodGet:
		s.cfGetSSL(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "ssl" && r.Method == http.MethodPatch:
		s.cfPatchSSL(w, r, user, parts[1])
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "cache" && r.Method == http.MethodGet:
		s.cfGetCache(w, r, parts[1])
	case len(parts) == 4 && parts[0] == "zones" && parts[2] == "cache" && parts[3] == "rules" && r.Method == http.MethodPost:
		s.cfCreateCacheRule(w, r, user, parts[1])
	case len(parts) == 4 && parts[0] == "zones" && parts[2] == "cache" && parts[3] == "purge" && r.Method == http.MethodPost:
		s.cfPurgeCache(w, r, user, parts[1])
	case len(parts) == 5 && parts[0] == "zones" && parts[2] == "cache" && parts[3] == "rules" && r.Method == http.MethodPatch:
		s.cfUpdateCacheRule(w, r, user, parts[1], parts[4])
	case len(parts) == 5 && parts[0] == "zones" && parts[2] == "cache" && parts[3] == "rules" && r.Method == http.MethodDelete:
		s.cfDeleteCacheRule(w, r, user, parts[1], parts[4])
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "stats" && r.Method == http.MethodGet:
		s.cfGetStats(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "stats" && r.Method == http.MethodPost:
		s.cfRefreshStats(w, r, parts[1])
	case len(parts) == 5 && parts[0] == "zones" && parts[2] == "records" && parts[4] == "pool" && r.Method == http.MethodPost:
		s.cfAddRecordToPool(w, r, user, parts[1], parts[3])
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "security" && r.Method == http.MethodGet:
		s.cfGetSecurity(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "security" && r.Method == http.MethodPatch:
		s.cfPatchSecurity(w, r, user, parts[1])
	case len(parts) == 4 && parts[0] == "zones" && parts[2] == "security" && parts[3] == "rules" && r.Method == http.MethodPost:
		s.cfCreateFirewall(w, r, user, parts[1], cloudflare.PhaseFirewallCustom)
	case len(parts) == 4 && parts[0] == "zones" && parts[2] == "security" && parts[3] == "rates" && r.Method == http.MethodPost:
		s.cfCreateFirewall(w, r, user, parts[1], cloudflare.PhaseRateLimit)
	case len(parts) == 5 && parts[0] == "zones" && parts[2] == "security" && parts[3] == "rules" && r.Method == http.MethodPatch:
		s.cfUpdateFirewall(w, r, user, parts[1], parts[4], cloudflare.PhaseFirewallCustom)
	case len(parts) == 5 && parts[0] == "zones" && parts[2] == "security" && parts[3] == "rules" && r.Method == http.MethodDelete:
		s.cfDeleteFirewall(w, r, user, parts[1], parts[4], cloudflare.PhaseFirewallCustom)
	case len(parts) == 5 && parts[0] == "zones" && parts[2] == "security" && parts[3] == "rates" && r.Method == http.MethodPatch:
		s.cfUpdateFirewall(w, r, user, parts[1], parts[4], cloudflare.PhaseRateLimit)
	case len(parts) == 5 && parts[0] == "zones" && parts[2] == "security" && parts[3] == "rates" && r.Method == http.MethodDelete:
		s.cfDeleteFirewall(w, r, user, parts[1], parts[4], cloudflare.PhaseRateLimit)
	case len(parts) == 3 && parts[0] == "zones" && parts[2] == "sync" && r.Method == http.MethodPost:
		s.cfSyncZoneRecords(w, r, user, parts[1])
	case len(parts) == 3 && parts[0] == "warnings" && parts[2] == "dismiss" && r.Method == http.MethodPost:
		s.cfDismissWarning(w, r, user, parts[1])
	case len(parts) == 1 && parts[0] == "audit" && r.Method == http.MethodGet:
		s.cfListAudit(w, r)
	case cfKnownPath(parts):
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

func (s *Server) cfSettings(w http.ResponseWriter, r *http.Request, user RequestUser) {
	switch r.Method {
	case http.MethodGet:
		item, err := s.cfStore().GetCFSettings(r.Context())
		if err != nil {
			writeCFStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	case http.MethodPut:
		var req struct {
			Enabled             *bool `json:"enabled"`
			SyncIntervalMinutes *int  `json:"sync_interval_minutes"`
		}
		if !decodeCFJSON(w, r, &req) {
			return
		}
		current, err := s.cfStore().GetCFSettings(r.Context())
		if err != nil {
			writeCFStoreErr(w, err)
			return
		}
		enabled := current.Enabled
		interval := current.SyncIntervalMinutes
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		if req.SyncIntervalMinutes != nil {
			interval = *req.SyncIntervalMinutes
		}
		if interval < 1 || interval > 1440 {
			http.Error(w, "sync interval out of range", http.StatusBadRequest)
			return
		}
		if err := s.cfStore().SaveCFSettings(r.Context(), enabled, interval); err != nil {
			writeCFStoreErr(w, err)
			return
		}
		s.auditCF(r.Context(), &user, r, "CF_SETTINGS_UPDATE", "cloudflare", "settings", map[string]any{
			"enabled":               enabled,
			"sync_interval_minutes": interval,
		})
		item, err := s.cfStore().GetCFSettings(r.Context())
		if err != nil {
			writeCFStoreErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) cfSyncNow(w http.ResponseWriter, r *http.Request, user RequestUser) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	report, err := s.runCFSync(ctx, &user)
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) cfListAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.cfStore().ListCFAccounts(r.Context())
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	zones, err := s.cfStore().ListCFZones(r.Context(), 0)
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	counts := map[int64]int{}
	for _, zone := range zones {
		counts[zone.AccountID]++
	}
	items := make([]cfAccountView, 0, len(accounts))
	for _, acc := range accounts {
		items = append(items, cfAccountViewFrom(acc, counts[acc.ID]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) cfCreateAccount(w http.ResponseWriter, r *http.Request, user RequestUser) {
	var req struct {
		Name  string `json:"name"`
		Token string `json:"token"`
	}
	if !decodeCFJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 80 {
		http.Error(w, "invalid name", http.StatusBadRequest)
		return
	}
	token, err := normalizeCFToken(req.Token)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	enc, hint, err := s.encryptCFToken(token)
	token = ""
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	id, err := s.cfStore().CreateCFAccount(r.Context(), name, enc, hint)
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_ACCOUNT_CREATE", "cf_account", strconv.FormatInt(id, 10), map[string]any{
		"name":       name,
		"token_hint": hint,
	})
	detail := s.refreshCFAccount(r.Context(), id)
	view, err := s.loadCFAccountView(r.Context(), id)
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"account":  view,
		"verified": detail == "",
		"detail":   detail,
	})
}

func (s *Server) cfPatchAccount(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	id, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var req struct {
		Name  string `json:"name"`
		Token string `json:"token"`
	}
	if !decodeCFJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	tokenRaw := strings.TrimSpace(req.Token)
	if name == "" && tokenRaw == "" {
		http.Error(w, "nothing to update", http.StatusBadRequest)
		return
	}
	if name != "" {
		if len(name) > 80 {
			http.Error(w, "invalid name", http.StatusBadRequest)
			return
		}
		if err := s.cfStore().RenameCFAccount(r.Context(), id, name); err != nil {
			writeCFCallErr(w, err)
			return
		}
		s.auditCF(r.Context(), &user, r, "CF_ACCOUNT_RENAME", "cf_account", rawID, map[string]any{"name": name})
	}
	if tokenRaw != "" {
		token, err := normalizeCFToken(tokenRaw)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		enc, hint, err := s.encryptCFToken(token)
		token = ""
		if err != nil {
			writeCFCallErr(w, err)
			return
		}
		if err := s.cfStore().UpdateCFAccountToken(r.Context(), id, enc, hint); err != nil {
			writeCFCallErr(w, err)
			return
		}
		s.auditCF(r.Context(), &user, r, "CF_ACCOUNT_TOKEN_REPLACE", "cf_account", rawID, map[string]any{
			"token_hint": hint,
		})
	}
	detail := ""
	if tokenRaw != "" {
		detail = s.refreshCFAccount(r.Context(), id)
	}
	view, err := s.loadCFAccountView(r.Context(), id)
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account":  view,
		"verified": tokenRaw == "" || detail == "",
		"detail":   detail,
	})
}

func (s *Server) cfDeleteAccount(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	id, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	acc, err := s.cfStore().GetCFAccountSecret(r.Context(), id)
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	if err := s.cfStore().DeleteCFAccount(r.Context(), id); err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_ACCOUNT_DELETE_LOCAL", "cf_account", rawID, map[string]any{
		"name":              acc.Name,
		"token_hint":        acc.TokenHint,
		"cloudflare_delete": false,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cloudflare_delete": false})
}

func (s *Server) cfVerifyAccount(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	id, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	settings, err := s.cfStore().GetCFSettings(r.Context())
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	if !settings.Enabled {
		writeCFCallErr(w, errCFDisabled)
		return
	}
	var probe cloudflare.ProbeResult
	err = s.withCFLock(func() error {
		current, err := s.cfStore().GetCFSettings(r.Context())
		if err != nil {
			return err
		}
		if !current.Enabled {
			return errCFDisabled
		}
		acc, err := s.cfStore().GetCFAccountSecret(r.Context(), id)
		if err != nil {
			return err
		}
		probe, err = s.verifyCFAccount(r.Context(), acc)
		return err
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_ACCOUNT_VERIFY", "cf_account", rawID, map[string]any{
		"checks": cfCheckAudit(probe.Checks),
	})
	view, err := s.loadCFAccountView(r.Context(), id)
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": view, "verified": true})
}

func (s *Server) cfListZones(w http.ResponseWriter, r *http.Request) {
	items, err := s.cfStore().ListCFZones(r.Context(), 0)
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	if items == nil {
		items = []storage.CFZone{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) cfCreateZone(w http.ResponseWriter, r *http.Request, user RequestUser) {
	var req struct {
		AccountID   int64  `json:"account_id"`
		Name        string `json:"name"`
		Type        string `json:"type"`
		CFAccountID string `json:"cf_account_id"`
	}
	if !decodeCFJSON(w, r, &req) {
		return
	}
	name, err := normalizeCFZoneName(req.Name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	remoteID, err := normalizeCFAccountID(req.CFAccountID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.AccountID <= 0 {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	settings, err := s.cfStore().GetCFSettings(r.Context())
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	if !settings.Enabled {
		writeCFCallErr(w, errCFDisabled)
		return
	}
	var created storage.CFZone
	err = s.withCFLock(func() error {
		current, err := s.cfStore().GetCFSettings(r.Context())
		if err != nil {
			return err
		}
		if !current.Enabled {
			return errCFDisabled
		}
		acc, err := s.cfStore().GetCFAccountSecret(r.Context(), req.AccountID)
		if err != nil {
			return err
		}
		token, err := s.decryptCFToken(acc.TokenEnc)
		if err != nil {
			return err
		}
		accountID, err := cfRemoteAccountID(acc, remoteID)
		if err != nil {
			token = ""
			return err
		}
		zone, err := s.cfClient().CreateZone(r.Context(), token, cloudflare.CreateZoneInput{
			Name:      name,
			Type:      normalizeCFZoneType(req.Type),
			AccountID: accountID,
		})
		if err != nil {
			msg := cloudflare.RedactToken(err.Error(), token)
			token = ""
			return &cloudflare.APIError{Message: msg}
		}
		token = ""
		if strings.TrimSpace(zone.ID) == "" {
			return &cloudflare.APIError{Message: "cloudflare did not return a zone"}
		}
		synced := time.Now().UTC()
		created = storage.CFZone{
			AccountID:           acc.ID,
			CFZoneID:            zone.ID,
			Name:                zone.Name,
			Status:              zone.Status,
			Paused:              zone.Paused,
			ZoneType:            zone.Type,
			PlanName:            zone.PlanName,
			PlanLegacyID:        zone.PlanLegacyID,
			NameServers:         zone.NameServers,
			OriginalNameServers: zone.OriginalNameServers,
			LastSyncedAt:        &synced,
		}
		if created.Name == "" {
			created.Name = name
		}
		if err := s.cfStore().UpsertCFZone(r.Context(), created); err != nil {
			return err
		}
		if strings.TrimSpace(acc.CFAccountID) == "" && accountID != "" {
			status := acc.Status
			if status == "" {
				status = "active"
			}
			if err := s.cfStore().UpdateCFAccountStatus(r.Context(), acc.ID, status, "", nil, accountID, ""); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_ZONE_CREATE", "cf_zone", created.CFZoneID, map[string]any{
		"name":             created.Name,
		"status":           created.Status,
		"plan":             created.PlanName,
		"nameserver_count": len(created.NameServers),
		"account_id":       req.AccountID,
	})
	writeJSON(w, http.StatusCreated, map[string]any{"zone": created})
}

func (s *Server) cfListAudit(w http.ResponseWriter, r *http.Request) {
	items, err := s.cfStore().ListCFAudit(r.Context(), 100)
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	views := make([]map[string]any, 0, len(items))
	for _, item := range items {
		views = append(views, map[string]any{
			"id":          item.ID,
			"action":      item.Action,
			"target_type": item.TargetType,
			"target_id":   item.TargetID,
			"ip":          item.IP,
			"created_at":  item.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": views})
}

func (s *Server) runCFSync(ctx context.Context, actor *RequestUser) (cfSyncReport, error) {
	report := cfSyncReport{Status: "ok", Errors: []string{}}
	settings, err := s.cfStore().GetCFSettings(ctx)
	if err != nil {
		return report, err
	}
	if !settings.Enabled {
		return report, errCFDisabled
	}
	if !s.cfSyncMu.TryLock() {
		return report, errCFSyncBusy
	}
	defer s.cfSyncMu.Unlock()
	settings, err = s.cfStore().GetCFSettings(ctx)
	if err != nil {
		return report, err
	}
	if !settings.Enabled {
		return report, errCFDisabled
	}
	accounts, err := s.cfStore().ListCFAccountSecrets(ctx)
	if err != nil {
		return report, err
	}
	for _, acc := range accounts {
		n, syncErr := s.importCFAccountZones(ctx, acc)
		report.Accounts++
		report.Zones += n
		if syncErr != nil {
			msg := publicCFDetail(syncErr)
			report.Errors = append(report.Errors, acc.Name+": "+msg)
			_ = s.cfStore().UpdateCFAccountStatus(ctx, acc.ID, "error", msg, nil, "", "")
		}
	}
	status := "ok"
	if len(report.Errors) > 0 {
		status = "partial"
		if report.Zones == 0 {
			status = "error"
		}
	}
	report.Status = status
	errText := clipCF(strings.Join(report.Errors, "; "))
	_ = s.cfStore().TouchCFSync(ctx, time.Now().UTC(), status, errText)
	if actor != nil || status != "ok" {
		s.auditCF(ctx, actor, nil, "CF_SYNC", "cloudflare", "", map[string]any{
			"accounts": report.Accounts,
			"zones":    report.Zones,
			"status":   status,
		})
	}
	if status != "ok" {
		log.Printf("cloudflare sync %s", status)
	}
	return report, nil
}

func (s *Server) refreshCFAccount(ctx context.Context, id int64) string {
	settings, err := s.cfStore().GetCFSettings(ctx)
	if err != nil {
		return safeCFErr(err)
	}
	if !settings.Enabled {
		return "saved locally; module is off"
	}
	detail := ""
	err = s.withCFLock(func() error {
		current, err := s.cfStore().GetCFSettings(ctx)
		if err != nil {
			return err
		}
		if !current.Enabled {
			detail = "saved locally; module is off"
			return nil
		}
		acc, err := s.cfStore().GetCFAccountSecret(ctx, id)
		if err != nil {
			return err
		}
		if _, err := s.verifyCFAccount(ctx, acc); err != nil {
			detail = publicCFDetail(err)
			return nil
		}
		acc, err = s.cfStore().GetCFAccountSecret(ctx, id)
		if err != nil {
			return err
		}
		if _, err := s.importCFAccountZones(ctx, acc); err != nil {
			detail = publicCFDetail(err)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errCFSyncBusy) {
			return "token saved; cloudflare sync is busy"
		}
		return publicCFDetail(err)
	}
	return detail
}

func (s *Server) verifyCFAccount(ctx context.Context, acc storage.CFAccount) (cloudflare.ProbeResult, error) {
	token, err := s.decryptCFToken(acc.TokenEnc)
	if err != nil {
		return cloudflare.ProbeResult{}, err
	}
	probe, err := s.cfClient().Probe(ctx, token)
	if err != nil {
		msg := cloudflare.RedactToken(err.Error(), token)
		token = ""
		_ = s.cfStore().UpdateCFAccountStatus(ctx, acc.ID, "error", clipCF(msg), nil, "", "")
		return cloudflare.ProbeResult{}, &cloudflare.APIError{Message: msg}
	}
	token = ""
	raw, err := json.Marshal(probe)
	if err != nil {
		raw = []byte(`{}`)
	}
	cfID, cfName := "", ""
	if strings.TrimSpace(acc.CFAccountID) == "" && len(probe.Accounts) == 1 {
		cfID = probe.Accounts[0].ID
		cfName = probe.Accounts[0].Name
	}
	if err := s.cfStore().UpdateCFAccountProbe(ctx, acc.ID, storage.CFAccountProbe{
		CFAccountID:   cfID,
		CFAccountName: cfName,
		Status:        "active",
		Permissions:   raw,
		VerifiedAt:    time.Now().UTC(),
	}); err != nil {
		return probe, err
	}
	return probe, nil
}

func (s *Server) importCFAccountZones(ctx context.Context, acc storage.CFAccount) (int, error) {
	token, err := s.decryptCFToken(acc.TokenEnc)
	if err != nil {
		return 0, err
	}
	zones, err := s.cfClient().ListZones(ctx, token)
	if err != nil {
		msg := cloudflare.RedactToken(err.Error(), token)
		token = ""
		return 0, &cloudflare.APIError{Message: msg}
	}
	seen := make([]string, 0, len(zones))
	remoteAccountID := ""
	remoteAccountName := ""
	for _, zone := range zones {
		if remoteAccountID == "" && strings.TrimSpace(zone.AccountID) != "" {
			remoteAccountID = zone.AccountID
			remoteAccountName = zone.AccountName
		}
		if strings.TrimSpace(zone.ID) == "" || strings.TrimSpace(zone.Name) == "" {
			continue
		}
		synced := time.Now().UTC()
		row := storage.CFZone{
			AccountID:           acc.ID,
			CFZoneID:            zone.ID,
			Name:                zone.Name,
			Status:              zone.Status,
			Paused:              zone.Paused,
			ZoneType:            zone.Type,
			PlanName:            zone.PlanName,
			PlanLegacyID:        zone.PlanLegacyID,
			NameServers:         zone.NameServers,
			OriginalNameServers: zone.OriginalNameServers,
			LastSyncedAt:        &synced,
		}
		if err := s.cfStore().UpsertCFZone(ctx, row); err != nil {
			token = ""
			return len(seen), err
		}
		seen = append(seen, zone.ID)
	}
	if err := s.cfStore().MarkCFZonesMissing(ctx, acc.ID, seen); err != nil {
		token = ""
		return len(seen), err
	}
	now := time.Now().UTC()
	if err := s.cfStore().UpdateCFAccountStatus(ctx, acc.ID, "active", "", &now, remoteAccountID, remoteAccountName); err != nil {
		token = ""
		return len(seen), err
	}
	localZones, err := s.cfStore().ListCFZones(ctx, acc.ID)
	if err != nil {
		token = ""
		return len(seen), err
	}
	var recordErr string
	for _, zone := range localZones {
		if zone.Status == "missing_remote" || strings.TrimSpace(zone.CFZoneID) == "" {
			continue
		}
		if _, err := s.importCFZoneRecords(ctx, token, zone); err != nil {
			recordErr = zone.Name + ": " + cloudflare.RedactToken(err.Error(), token)
			break
		}
	}
	token = ""
	if recordErr != "" {
		return len(seen), &cloudflare.APIError{Message: clipCF(recordErr)}
	}
	return len(seen), nil
}

func (s *Server) withCFLock(fn func() error) error {
	if !s.cfSyncMu.TryLock() {
		return errCFSyncBusy
	}
	defer s.cfSyncMu.Unlock()
	return fn()
}

func (s *Server) loadCFAccountView(ctx context.Context, id int64) (cfAccountView, error) {
	acc, err := s.cfStore().GetCFAccountSecret(ctx, id)
	if err != nil {
		return cfAccountView{}, err
	}
	zones, err := s.cfStore().ListCFZones(ctx, id)
	if err != nil {
		return cfAccountView{}, err
	}
	acc.TokenEnc = ""
	return cfAccountViewFrom(acc, len(zones)), nil
}

func (s *Server) encryptCFToken(token string) (string, string, error) {
	if strings.TrimSpace(s.cfg.EncKey) == "" {
		return "", "", errCFKeyMissing
	}
	enc, err := security.EncryptString(token, s.cfg.EncKey)
	if err != nil {
		return "", "", errCFKeyMissing
	}
	return enc, cfTokenHint(token), nil
}

func (s *Server) decryptCFToken(enc string) (string, error) {
	if strings.TrimSpace(s.cfg.EncKey) == "" {
		return "", errCFKeyMissing
	}
	plain, err := security.DecryptString(enc, s.cfg.EncKey)
	if err != nil {
		return "", errCFTokenUnreadable
	}
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return "", errCFTokenUnreadable
	}
	return plain, nil
}

func (s *Server) auditCF(ctx context.Context, actor *RequestUser, r *http.Request, action, targetType, targetID string, meta map[string]any) {
	var actorID *int64
	if actor != nil && actor.ID > 0 {
		id := actor.ID
		actorID = &id
	}
	ip, ua := "", ""
	if r != nil {
		ip = clientIP(r)
		ua = r.UserAgent()
	}
	if err := s.cfStore().InsertAuditEvent(ctx, actorID, action, targetType, targetID, ip, ua, scrubCFAudit(meta)); err != nil {
		log.Printf("cloudflare audit %s failed", action)
	}
}

func cfAccountViewFrom(acc storage.CFAccount, zoneCount int) cfAccountView {
	return cfAccountView{
		ID:             acc.ID,
		Name:           acc.Name,
		TokenHint:      acc.TokenHint,
		CFAccountID:    acc.CFAccountID,
		CFAccountName:  acc.CFAccountName,
		Permissions:    cfPermissionsJSON(acc.Permissions),
		Status:         acc.Status,
		LastVerifiedAt: acc.LastVerifiedAt,
		LastError:      acc.LastError,
		ZoneCount:      zoneCount,
	}
}

func cfPermissionsJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return json.RawMessage(`{}`)
	}
	return raw
}

func cfCheckAudit(checks []cloudflare.Check) []map[string]any {
	out := make([]map[string]any, 0, len(checks))
	for _, check := range checks {
		out = append(out, map[string]any{
			"name":   check.Name,
			"ok":     check.OK,
			"status": check.Status,
		})
	}
	return out
}

func cfRemoteAccountID(acc storage.CFAccount, requested string) (string, error) {
	if requested != "" {
		return requested, nil
	}
	if strings.TrimSpace(acc.CFAccountID) != "" {
		return strings.TrimSpace(acc.CFAccountID), nil
	}
	var perms struct {
		Accounts []cloudflare.Account `json:"accounts"`
	}
	_ = json.Unmarshal(acc.Permissions, &perms)
	if len(perms.Accounts) == 1 && strings.TrimSpace(perms.Accounts[0].ID) != "" {
		return perms.Accounts[0].ID, nil
	}
	return "", errCFAccountRequired
}

func cfAdmin(w http.ResponseWriter, r *http.Request) (RequestUser, bool) {
	user, ok := userFromContext(r.Context())
	if !ok || (user.Role != RoleAdmin && user.Role != RoleReseller && user.Role != RoleSubreseller) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return RequestUser{}, false
	}
	return user, true
}

func cfPath(raw string) []string {
	path := strings.Trim(strings.TrimPrefix(raw, "/api/admin/cloudflare"), "/")
	if path == "" {
		return nil
	}
	return strings.Split(path, "/")
}

func cfKnownPath(parts []string) bool {
	if len(parts) == 1 {
		switch parts[0] {
		case "settings", "sync", "accounts", "zones", "audit":
			return true
		}
	}
	if len(parts) == 2 && parts[0] == "accounts" {
		return true
	}
	if len(parts) == 3 && parts[0] == "accounts" && parts[2] == "verify" {
		return true
	}
	if len(parts) == 2 && parts[0] == "zones" {
		return true
	}
	if len(parts) == 3 && parts[0] == "zones" && (parts[2] == "records" || parts[2] == "sync" || parts[2] == "ssl" || parts[2] == "cache" || parts[2] == "security" || parts[2] == "stats") {
		return true
	}
	if len(parts) == 4 && parts[0] == "zones" && parts[2] == "records" {
		return true
	}
	if len(parts) == 5 && parts[0] == "zones" && parts[2] == "records" && parts[4] == "pool" {
		return true
	}
	if len(parts) == 4 && parts[0] == "zones" && parts[2] == "cache" && (parts[3] == "rules" || parts[3] == "purge") {
		return true
	}
	if len(parts) == 5 && parts[0] == "zones" && parts[2] == "cache" && parts[3] == "rules" {
		return true
	}
	if len(parts) == 4 && parts[0] == "zones" && parts[2] == "security" && (parts[3] == "rules" || parts[3] == "rates") {
		return true
	}
	if len(parts) == 5 && parts[0] == "zones" && parts[2] == "security" && (parts[3] == "rules" || parts[3] == "rates") {
		return true
	}
	if len(parts) == 3 && parts[0] == "warnings" && parts[2] == "dismiss" {
		return true
	}
	return false
}

func decodeCFJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return false
	}
	return true
}

func parseCFID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid id")
	}
	return id, nil
}

func normalizeCFToken(raw string) (string, error) {
	token := strings.TrimSpace(raw)
	token = strings.TrimPrefix(token, "Bearer ")
	token = strings.TrimSpace(token)
	if len(token) < 10 || len(token) > 4096 || strings.ContainsAny(token, "\r\n\t ") {
		return "", errCFInvalidToken
	}
	return token, nil
}

func normalizeCFZoneName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.TrimSuffix(name, ".")
	if len(name) < 3 || len(name) > 253 || strings.ContainsAny(name, " /\\@") || strings.Contains(name, "://") || !strings.Contains(name, ".") {
		return "", errCFInvalidDomain
	}
	return name, nil
}

func normalizeCFZoneType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "partial", "secondary":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "full"
	}
}

func normalizeCFAccountID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", nil
	}
	if len(id) > 64 || strings.ContainsAny(id, " /\\") {
		return "", errCFAccountRequired
	}
	return id, nil
}

func cfTokenHint(token string) string {
	if len(token) <= 4 {
		return "••••"
	}
	return token[len(token)-4:]
}

func scrubCFAudit(meta map[string]any) map[string]any {
	if meta == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(meta))
	for key, value := range meta {
		lk := strings.ToLower(key)
		if lk != "token_hint" && (strings.Contains(lk, "token") || strings.Contains(lk, "authorization") || strings.Contains(lk, "password") || strings.Contains(lk, "secret") || strings.Contains(lk, "api_key")) {
			continue
		}
		if nested, ok := value.(map[string]any); ok {
			out[key] = scrubCFAudit(nested)
			continue
		}
		out[key] = value
	}
	return out
}

func writeCFStoreErr(w http.ResponseWriter, err error) {
	log.Printf("cloudflare store: %s", safeCFErr(err))
	http.Error(w, "cloudflare request failed", http.StatusInternalServerError)
}

func writeCFCallErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errCFDisabled), errors.Is(err, errCFSyncBusy):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, storage.ErrCFAccountNotFound):
		http.Error(w, "cloudflare account not found", http.StatusNotFound)
	case errors.Is(err, errCFInvalidToken), errors.Is(err, errCFInvalidDomain), errors.Is(err, errCFAccountRequired), errors.Is(err, errCFInvalidRecord), errors.Is(err, errCFBulkEmpty), errors.Is(err, errCFBulkAction), errors.Is(err, errCFBulkLimit), errors.Is(err, errCFSSLMode), errors.Is(err, errCFCacheRule), errors.Is(err, errCFPurge), errors.Is(err, errCFSecurityLevel), errors.Is(err, errCFWAFRule), errors.Is(err, errCFPoolRecord), errors.Is(err, errCFPoolTarget):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, errCFSSLLocked), errors.Is(err, errCFCacheLocked), errors.Is(err, errCFSecurityLocked), errors.Is(err, errCFWAFLocked):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, errCFRecordMissing), errors.Is(err, errCFPoolExists):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, errCFCacheMissing), errors.Is(err, errCFWAFMissing):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, storage.ErrCFZoneNotFound):
		http.Error(w, "cloudflare zone not found", http.StatusNotFound)
	case errors.Is(err, storage.ErrCFRecordNotFound):
		http.Error(w, "cloudflare record not found", http.StatusNotFound)
	case errors.Is(err, storage.ErrCFWarningNotFound):
		http.Error(w, "cloudflare warning not found", http.StatusNotFound)
	case errors.Is(err, errCFKeyMissing), errors.Is(err, errCFTokenUnreadable):
		http.Error(w, err.Error(), http.StatusInternalServerError)
	default:
		var apiErr *cloudflare.APIError
		if errors.As(err, &apiErr) {
			http.Error(w, safeCFErr(err), http.StatusBadGateway)
			return
		}
		log.Printf("cloudflare action: %s", safeCFErr(err))
		http.Error(w, "cloudflare request failed", http.StatusBadGateway)
	}
}

func publicCFDetail(err error) string {
	switch {
	case errors.Is(err, errCFTokenUnreadable), errors.Is(err, errCFKeyMissing), errors.Is(err, errCFAccountRequired), errors.Is(err, errCFDisabled):
		return err.Error()
	}
	var apiErr *cloudflare.APIError
	if errors.As(err, &apiErr) {
		return clipCF(safeCFErr(err))
	}
	return "cloudflare request failed"
}

func safeCFErr(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.Join(strings.Fields(err.Error()), " ")
	return clipCF(msg)
}

func clipCF(msg string) string {
	if len(msg) > 300 {
		return msg[:300]
	}
	return msg
}
