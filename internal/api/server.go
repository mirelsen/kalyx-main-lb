package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kalyx/internal/buildinfo"
	"kalyx/internal/config"
	"kalyx/internal/edge"
	"kalyx/internal/monitor"
	"kalyx/internal/security"
	"kalyx/internal/sessionmanager"
	"kalyx/internal/storage"

	"github.com/golang-jwt/jwt/v5"
	"github.com/oschwald/geoip2-golang"
	"github.com/oschwald/maxminddb-golang"
	"github.com/redis/go-redis/v9"
)

type Server struct {
	cfg                 config.Config
	mux                 *http.ServeMux
	repo                *storage.Repository
	provisionMu         sync.Mutex
	provisionJobs       map[string]*ProvisionJob
	ffmpegUpdateMu      sync.Mutex
	ffmpegUpdateJobs    map[string]*ProvisionJob
	ffmpegBulkJobID     string
	provisionSSHKey     string
	networkMu           sync.Mutex
	networkPrevRx       uint64
	networkPrevTx       uint64
	networkPrevAt       time.Time
	dnsRotateMu         sync.Mutex
	cfSyncMu            sync.Mutex
	cfStoreOverride     cfStore
	cfClientOverride    cfAPI
	geoIPUpdateMu       sync.Mutex
	geoIPReadersMu      sync.RWMutex
	geoIPReaders        map[string]*geoip2.Reader
	geoIPCacheMu        sync.RWMutex
	geoIPCache          map[string]geoIPLookupInfo
	geoCatalogMu        sync.RWMutex
	geoCountryCatalog   []gatewayGeoContinent
	geoCatalogLoaded    time.Time
	playbackAuthz       *edge.PlaybackAuthorizer
	gatewayRedis        *redis.Client
	panelSessions       panelSessionStore
	gatewayPolicyMu     sync.RWMutex
	gatewayPolicy       gatewayPolicyCache
	xtreamAuthMu        sync.RWMutex
	xtreamAuthCache     map[string]xtreamAuthSession
	deliveryMu          sync.RWMutex
	deliveryCache       []storage.DeliveryTarget
	deliveryLoadedAt    time.Time
	liveRedirectMu      sync.RWMutex
	liveRedirectCache   map[string]liveRedirectTargetCacheEntry
	streamViewersMu     sync.RWMutex
	streamViewers       map[int64]int
	streamViewersAt     time.Time
	sessionCountsMu     sync.RWMutex
	sessionCounts       map[int64]int
	sessionCountsAt     map[int64]time.Time
	slotSyncMu          sync.Mutex
	lbSlotSnapshots     map[string]map[string]slotSyncSnapshotEntry
	slotOverflowMu      sync.Mutex
	slotOverflowSince   map[int64]time.Time
	statusMonitor       *monitor.Engine
	userMonitor         *monitor.UserPresenceEngine
	sessionClient       *sessionmanager.Client
	epgMu               sync.Mutex
	epgRunning          map[int64]bool
	diskCleanupMu       sync.Mutex
	sslCertTimerMu      sync.Mutex
	sslCertTimerRunning bool
	backupMu            sync.Mutex
	backupJobsMu        sync.Mutex
	backupRestoreJobs   map[string]*ProvisionJob
}

type gatewayPolicyCache struct {
	LoadedAt time.Time
	Policy   gatewayPolicy
}

type geoIPLookupInfo struct {
	City      string
	Country   string
	ASN       int64
	ISP       string
	CheckedAt time.Time
}

type gatewayGeoCountry struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type gatewayGeoContinent struct {
	Code      string              `json:"code"`
	Name      string              `json:"name"`
	Countries []gatewayGeoCountry `json:"countries"`
}

type xtreamAuthSession struct {
	Line     storage.Line
	LastSeen time.Time
}

type liveRedirectTargetCacheEntry struct {
	Target   string
	LoadedAt time.Time
}

type ProvisionJob struct {
	ID        string   `json:"id"`
	Status    string   `json:"status"`
	Logs      []string `json:"logs"`
	Error     string   `json:"error,omitempty"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
}

type Role string

const (
	RoleAdmin       Role = "ADMIN"
	RoleReseller    Role = "RESELLER"
	RoleSubreseller Role = "SUBRESELLER"
	RoleClient      Role = "CLIENT"
)

const MaxConnectionsNonAdmin = 3

const (
	mainDiskCleanupIntervalSecretKey = "main_disk_cleanup_interval_hours"
	mainDiskCleanupLastRunSecretKey  = "main_disk_cleanup_last_run_at"
	mainBackupIntervalSecretKey      = "main_backup_interval_hours"
	mainBackupLastRunSecretKey       = "main_backup_last_run_at"
	mainBackupIncludeLBSecretKey     = "main_backup_include_lb_snapshots"
	mainBackupLastRestoreSecretKey   = "main_backup_last_restore_at"
	mainBackupRemoteConfigSecretKey  = "main_backup_remote_config_v1"
)

type RequestUser struct {
	ID              int64 `json:"id"`
	Role            Role  `json:"role"`
	OwnerResellerID int64 `json:"owner_reseller_id"`
}

type contextKey string

const requestUserKey contextKey = "requestUser"

func NewServer(cfg config.Config, repo *storage.Repository) *Server {
	gatewayRedis := redis.NewClient(&redis.Options{Addr: cfg.RedisAddr})
	s := &Server{
		cfg:               cfg,
		mux:               http.NewServeMux(),
		repo:              repo,
		provisionJobs:     map[string]*ProvisionJob{},
		ffmpegUpdateJobs:  map[string]*ProvisionJob{},
		provisionSSHKey:   "/app/deploy/ssh/main_lb_ed25519",
		geoIPReaders:      map[string]*geoip2.Reader{},
		geoIPCache:        map[string]geoIPLookupInfo{},
		geoCountryCatalog: []gatewayGeoContinent{},
		playbackAuthz:     edge.NewPlaybackAuthorizerWithTTL(cfg.RedisAddr, time.Duration(cfg.PlaybackSessionIdleSec)*time.Second),
		gatewayRedis:      gatewayRedis,
		panelSessions:     newRedisPanelSessions(gatewayRedis),
		xtreamAuthCache:   map[string]xtreamAuthSession{},
		liveRedirectCache: map[string]liveRedirectTargetCacheEntry{},
		streamViewers:     map[int64]int{},
		sessionCounts:     map[int64]int{},
		sessionCountsAt:   map[int64]time.Time{},
		lbSlotSnapshots:   map[string]map[string]slotSyncSnapshotEntry{},
		slotOverflowSince: map[int64]time.Time{},
		epgRunning:        map[int64]bool{},
		backupRestoreJobs: map[string]*ProvisionJob{},
	}
	sessionToken := strings.TrimSpace(cfg.SessionManagerToken)
	if sessionToken == "" {
		sessionToken = strings.TrimSpace(cfg.InternalAPIToken)
	}
	sessionTimeout := time.Duration(cfg.SessionManagerTimeoutMS) * time.Millisecond
	sessionURL := strings.TrimSpace(cfg.SessionManagerURL)
	if sessionURL == "" {
		sessionURL = "http://kalyx-session-manager:8091/internal/sessions"
	}
	s.sessionClient = sessionmanager.NewClient(sessionURL, sessionToken, sessionTimeout)
	if ver := buildinfo.CodeVersion(); ver != "" {
		buildinfo.PersistVersionFile("/app/VERSION", ver)
	}
	_ = buildinfo.CaptureRunningCommit()
	s.routes()
	go s.runDNSRotateScheduler()
	go s.runLBLiveMirrorScheduler()
	go s.runGeoIPUpdateScheduler()
	go s.runAuditLogsRetentionScheduler()
	go s.runEPGImportScheduler()
	go s.runPlaybackLeaseCleanupScheduler()
	go s.runDiskCleanupScheduler()
	go s.runSSLCertTimerScheduler()
	go s.resetStuckSSLCertTimerStatus()
	go s.runBackupScheduler()
	go s.runDatacenterASNTimerScheduler()
	go s.repairDatacenterFirewallIfEnabled()
	go s.runCloudflareSyncScheduler()
	s.statusMonitor = monitor.NewEngine(
		monitor.EngineConfig{
			PollInterval:   2 * time.Second,
			RequestTimeout: 3 * time.Second,
			MaxSnapshotAge: 6 * time.Second,
		},
		func(ctx context.Context) ([]monitor.LBNode, error) {
			nodes, err := s.repo.ListLBNodes(ctx)
			if err != nil {
				return nil, err
			}
			out := make([]monitor.LBNode, 0, len(nodes))
			for _, node := range nodes {
				if !lbNodeAcceptsHostCompose(node) {
					continue
				}
				out = append(out, monitor.LBNode{ID: node.ID})
			}
			return out, nil
		},
		func(ctx context.Context, lbID int64) (string, error) {
			return s.fetchLBLineMetricsRaw(ctx, lbID)
		},
	)
	go s.statusMonitor.Run(context.Background())
	go s.runLBStuckExecSweeper(context.Background())
	s.userMonitor = monitor.NewUserPresenceEngine(
		monitor.UserPresenceConfig{
			PollInterval:   3 * time.Second,
			RequestTimeout: time.Duration(cfg.SessionManagerTimeoutMS) * time.Millisecond,
			MaxSnapshotAge: 15 * time.Second,
			OfflineGrace:   18 * time.Second,
		},
		func(ctx context.Context) ([]int64, error) {
			lines, err := s.repo.ListLines(ctx, nil, 0)
			if err != nil {
				return nil, err
			}
			out := make([]int64, 0, len(lines))
			now := time.Now().UTC()
			for _, line := range lines {
				status := strings.ToUpper(strings.TrimSpace(line.Status))
				if status != "ACTIVE" && status != "DEMO" {
					continue
				}
				if line.ExpiresAt != nil && line.ExpiresAt.UTC().Before(now) {
					continue
				}
				if line.ID > 0 {
					out = append(out, line.ID)
				}
			}
			return out, nil
		},
		func(ctx context.Context, lineIDs []int64) (map[int64][]sessionmanager.ConnectionSlot, error) {
			if s.sessionClient == nil || !s.sessionClient.Enabled() {
				return map[int64][]sessionmanager.ConnectionSlot{}, fmt.Errorf("session manager disabled")
			}
			return s.sessionClient.Slots(ctx, lineIDs)
		},
	)
	go s.userMonitor.Run(context.Background())
	return s
}

func (s *Server) Handler() http.Handler {
	return loggingMiddleware(s.mux)
}

func (s *Server) routes() {
	s.mux.HandleFunc("/healthz", s.handleHealthz)
	s.mux.HandleFunc("/metrics", s.handleMetrics)

	// Xtream-like compatibility endpoints (MVP placeholders).
	s.mux.HandleFunc("/player_api.php", withXtreamCORS(s.handleXtreamPlayerAPI))
	s.mux.HandleFunc("/panel_api.php", withXtreamCORS(s.handleXtreamPlayerAPI))
	s.mux.HandleFunc("/get.php", withXtreamCORS(s.handleGetM3U))
	s.mux.HandleFunc("/get_xtream.php", withXtreamCORS(s.handleGetM3U))
	s.mux.HandleFunc("/xmltv.php", withXtreamCORS(s.handleXMLTV))

	// Opaque playlist endpoint.
	s.mux.HandleFunc("/p/", s.handleOpaquePlaylist)
	s.mux.HandleFunc("/live/", s.handleLiveRedirect)
	s.mux.HandleFunc("/timeshift/", s.handleTimeshiftRedirect)
	s.mux.HandleFunc("/movie/", s.handleMovieRedirect)
	s.mux.HandleFunc("/series/", s.handleSeriesRedirect)
	s.mux.HandleFunc("/", s.handleRootPlaybackRedirect)
	s.mux.HandleFunc("/api/internal/nodes/heartbeat", s.handleInternalNodeHeartbeat)
	s.mux.HandleFunc("/api/internal/nodes/slot-sync", s.handleInternalNodeSlotSync)
	s.mux.HandleFunc("/api/internal/lines/activity", s.handleInternalLineActivity)
	s.mux.HandleFunc("/api/internal/sessions/open-or-refresh", s.handleInternalSessionOpenOrRefresh)
	s.mux.HandleFunc("/api/internal/sessions/close", s.handleInternalSessionClose)
	s.mux.HandleFunc("/api/internal/sessions/counts", s.handleInternalSessionCounts)
	s.mux.HandleFunc("/api/internal/sessions/presence", s.handleInternalSessionPresence)
	s.mux.HandleFunc("/api/internal/ip-pool/rotate", s.handleInternalIPPoolRotate)
	s.mux.HandleFunc("/api/internal/dns-pool/rotate", s.handleInternalDNSPoolRotate)
	s.mux.HandleFunc("/api/auth/login", s.handlePanelLogin)
	s.mux.HandleFunc("/api/auth/logout", s.handlePanelLogout)
	s.mux.HandleFunc("/api/auth/otp", s.handlePanelOTP)
	s.mux.HandleFunc("/api/auth/otp/resend", s.handlePanelOTPResend)
	s.mux.HandleFunc("/api/auth/recovery", s.handlePanelRecovery)
	s.mux.HandleFunc("/api/auth/telegram/rebind", s.handlePanelTelegramRebind)
	s.mux.Handle("/api/auth/telegram/status", s.authMiddleware(http.HandlerFunc(s.handleAccountTelegramStatus)))
	s.mux.Handle("/api/auth/telegram/enroll/start", s.authMiddleware(http.HandlerFunc(s.handleAccountTelegramEnrollStart)))
	s.mux.HandleFunc("/api/telegram/webhook", s.handleTelegramWebhook)
	s.mux.Handle("/api/auth/me", s.authMiddleware(http.HandlerFunc(s.handleAuthMe)))
	s.mux.Handle("/api/admin/security/telegram", s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramStatus)))
	s.mux.Handle("/api/admin/security/telegram/bot", s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramBot)))
	s.mux.Handle("/api/admin/security/telegram/policy", s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramPolicy)))
	s.mux.Handle("/api/admin/security/telegram/enroll/start", s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramEnrollStart)))
	s.mux.Handle("/api/admin/security/telegram/destinations", s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramDestinationAdd)))
	s.mux.Handle("/api/admin/security/telegram/destinations/remove", s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramDestinationRemove)))
	s.mux.Handle("/api/admin/security/telegram/accounts/id", s.authMiddleware(http.HandlerFunc(s.handleAdminResellerTelegramID)))
	s.mux.Handle("/api/admin/security/telegram/accounts/enabled", s.authMiddleware(http.HandlerFunc(s.handleAdminResellerTelegramEnabled)))
	s.mux.Handle("/api/admin/security/telegram/recovery-codes", s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramRecoveryCodes)))
	s.mux.Handle("/api/admin/security/telegram/reset", s.authMiddleware(http.HandlerFunc(s.handleAdminTelegramReset)))

	// Admin/reseller protected placeholders.
	s.mux.Handle("/api/lines", s.authMiddleware(http.HandlerFunc(s.handleLines)))
	s.mux.Handle("/api/lines/", s.authMiddleware(http.HandlerFunc(s.handleLineByID)))
	s.mux.Handle("/api/streams", s.authMiddleware(http.HandlerFunc(s.handleStreams)))
	s.mux.Handle("/api/streams/", s.authMiddleware(http.HandlerFunc(s.handleStreamByID)))
	s.mux.Handle("/api/admin/streams/bulk", s.authMiddleware(http.HandlerFunc(s.handleAdminStreamsBulk)))
	s.mux.Handle("/api/admin/streams/reorder", s.authMiddleware(http.HandlerFunc(s.handleAdminStreamsReorder)))
	s.mux.Handle("/api/admin/bouquets/reorder", s.authMiddleware(http.HandlerFunc(s.handleAdminBouquetsReorder)))
	s.mux.Handle("/api/bouquets", s.authMiddleware(http.HandlerFunc(s.handleBouquets)))
	s.mux.Handle("/api/bouquets/", s.authMiddleware(http.HandlerFunc(s.handleBouquetByID)))
	s.mux.Handle("/api/admin/revocations", s.authMiddleware(http.HandlerFunc(s.handleAdminRevocations)))
	s.mux.Handle("/api/admin/migrations", s.authMiddleware(http.HandlerFunc(s.handleAdminMigrations)))
	s.mux.Handle("/api/admin/nodes", s.authMiddleware(http.HandlerFunc(s.handleAdminNodes)))
	s.mux.Handle("/api/admin/servers", s.authMiddleware(http.HandlerFunc(s.handleAdminServers)))
	s.mux.Handle("/api/admin/main/update", s.authMiddleware(http.HandlerFunc(s.handleAdminMainUpdate)))
	s.mux.Handle("/api/admin/servers/ffmpeg/update", s.authMiddleware(http.HandlerFunc(s.handleAdminServerFFmpegUpdate)))
	s.mux.Handle("/api/admin/servers/ffmpeg/update/", s.authMiddleware(http.HandlerFunc(s.handleAdminServerFFmpegUpdateByID)))
	s.mux.Handle("/api/admin/servers/reboot", s.authMiddleware(http.HandlerFunc(s.handleAdminServerReboot)))
	s.mux.Handle("/api/admin/servers/restart-containers", s.authMiddleware(http.HandlerFunc(s.handleAdminServerRestartContainers)))
	s.mux.Handle("/api/admin/servers/recover-stack", s.authMiddleware(http.HandlerFunc(s.handleAdminServerRecoverStack)))
	s.mux.Handle("/api/admin/servers/provision-lb", s.authMiddleware(http.HandlerFunc(s.handleAdminProvisionLB)))
	s.mux.Handle("/api/admin/servers/provision-lb/", s.authMiddleware(http.HandlerFunc(s.handleAdminProvisionLBByID)))
	s.mux.Handle("/api/admin/servers/", s.authMiddleware(http.HandlerFunc(s.handleAdminServerByID)))
	s.mux.Handle("/api/admin/proxies", s.authMiddleware(http.HandlerFunc(s.handleAdminProxies)))
	s.mux.Handle("/api/admin/proxies/provision", s.authMiddleware(http.HandlerFunc(s.handleAdminProvisionProxy)))
	s.mux.Handle("/api/admin/proxies/provision/", s.authMiddleware(http.HandlerFunc(s.handleAdminProvisionProxyByID)))
	s.mux.Handle("/api/admin/proxies/reboot", s.authMiddleware(http.HandlerFunc(s.handleAdminProxyReboot)))
	s.mux.Handle("/api/admin/proxies/exec-logs", s.authMiddleware(http.HandlerFunc(s.handleAdminProxyExecLogs)))
	s.mux.Handle("/api/admin/proxies/apply-settings", s.authMiddleware(http.HandlerFunc(s.handleAdminProxyApplySettings)))
	s.mux.Handle("/api/admin/proxies/install-cert", s.authMiddleware(http.HandlerFunc(s.handleAdminProxyInstallCert)))
	s.mux.Handle("/api/admin/proxies/", s.authMiddleware(http.HandlerFunc(s.handleAdminProxyByID)))
	s.mux.Handle("/api/admin/settings/main", s.authMiddleware(http.HandlerFunc(s.handleAdminSettingsMain)))
	s.mux.Handle("/api/admin/settings/lb", s.authMiddleware(http.HandlerFunc(s.handleAdminSettingsLB)))
	s.mux.Handle("/api/admin/settings/lb-name", s.authMiddleware(http.HandlerFunc(s.handleAdminSettingsLBName)))
	s.mux.Handle("/api/admin/settings/command", s.authMiddleware(http.HandlerFunc(s.handleAdminSettingsCommand)))
	s.mux.Handle("/api/admin/settings/apply", s.authMiddleware(http.HandlerFunc(s.handleAdminSettingsApply)))
	s.mux.Handle("/api/admin/settings/cleanup", s.authMiddleware(http.HandlerFunc(s.handleAdminSettingsCleanup)))
	s.mux.Handle("/api/admin/tools/geoip/catalog", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsGeoIPCatalog)))
	s.mux.Handle("/api/admin/tools/geoip/download", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsGeoIPDownload)))
	s.mux.Handle("/api/admin/tools/geoip/auto-update", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsGeoIPAutoUpdate)))
	s.mux.Handle("/api/admin/tools/geoip/credentials", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsGeoIPCredentials)))
	s.mux.Handle("/api/admin/tools/geoip/files", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsGeoIPFiles)))
	s.mux.Handle("/api/admin/tools/ffmpeg/profiles", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsFFmpegProfiles)))
	s.mux.Handle("/api/admin/tools/ffmpeg/profiles/activate", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsFFmpegProfilesActivate)))
	s.mux.Handle("/api/admin/tools/ffmpeg/restart-all", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsFFmpegRestartAll)))
	s.mux.Handle("/api/admin/tools/ffmpeg/lb-logs", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsFFmpegLBLogs)))
	s.mux.Handle("/api/admin/tools/stream-tools/bootstrap", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsStreamToolsBootstrap)))
	s.mux.Handle("/api/admin/tools/stream-tools/m3u/preview", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsStreamToolsM3UPreview)))
	s.mux.Handle("/api/admin/tools/stream-tools/m3u/import", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsStreamToolsM3UImport)))
	s.mux.Handle("/api/admin/tools/info-channel/bootstrap", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsInfoChannelBootstrap)))
	s.mux.Handle("/api/admin/tools/info-channel/template", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsInfoChannelTemplate)))
	s.mux.Handle("/api/admin/tools/info-channel/upload-logo", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsInfoChannelUploadLogo)))
	s.mux.Handle("/api/admin/tools/info-channel/upload-background", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsInfoChannelUploadBackground)))
	s.mux.HandleFunc("/info-channel-logo/", s.handleInfoChannelLogo)
	s.mux.Handle("/api/admin/tools/news", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsNews)))
	s.mux.Handle("/api/panel/news", s.authMiddleware(http.HandlerFunc(s.handlePanelNews)))
	s.mux.Handle("/api/admin/tools/stream-monitor/settings", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsStreamMonitorSettings)))
	s.mux.Handle("/api/admin/tools/stream-monitor/apply-all", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsStreamMonitorApplyAll)))
	s.mux.Handle("/api/admin/tools/stream-monitor/profiles", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsStreamMonitorProfiles)))
	s.mux.Handle("/api/admin/tools/stream-monitor/profiles/apply-lb", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsStreamMonitorApplyLBProfile)))
	s.mux.Handle("/api/admin/tools/watchdog/settings", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsWatchdogSettings)))
	s.mux.Handle("/api/admin/tools/watchdog/apply-all", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsWatchdogApplyAll)))
	s.mux.Handle("/api/admin/tools/backup/bootstrap", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupBootstrap)))
	s.mux.Handle("/api/admin/tools/backup/create", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupCreate)))
	s.mux.Handle("/api/admin/tools/backup/download", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupDownload)))
	s.mux.Handle("/api/admin/tools/backup/upload", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupUpload)))
	s.mux.Handle("/api/admin/tools/backup/delete", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupDelete)))
	s.mux.Handle("/api/admin/tools/backup/schedule", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupSchedule)))
	s.mux.Handle("/api/admin/tools/backup/remote/config", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupRemoteConfig)))
	s.mux.Handle("/api/admin/tools/backup/remote/connect", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupRemoteConnect)))
	s.mux.Handle("/api/admin/tools/backup/remote/browse", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupRemoteBrowse)))
	s.mux.Handle("/api/admin/tools/backup/remote/mkdir", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupRemoteMkdir)))
	s.mux.Handle("/api/admin/tools/backup/remote/download", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupRemoteDownload)))
	s.mux.Handle("/api/admin/tools/backup/remote/sync", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupRemoteSync)))
	s.mux.Handle("/api/admin/tools/backup/restore", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupRestore)))
	s.mux.Handle("/api/admin/tools/backup/restore/status", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsBackupRestoreStatus)))
	s.mux.Handle("/api/admin/tools/import-db/upload", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsImportDBUpload)))
	s.mux.Handle("/api/admin/tools/import-db/preview", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsImportDBPreview)))
	s.mux.Handle("/api/admin/tools/import-db/apply", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsImportDBApply)))
	s.mux.Handle("/api/admin/tools/import-db/jobs/", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsImportDBJob)))
	s.mux.Handle("/api/admin/tools/epg/bootstrap", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsEPGBootstrap)))
	s.mux.Handle("/api/admin/tools/epg/settings", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsEPGSettings)))
	s.mux.Handle("/api/admin/tools/epg/sources", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsEPGSources)))
	s.mux.Handle("/api/admin/tools/epg/sources/", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsEPGSourceByID)))
	s.mux.Handle("/api/admin/tools/epg/match/preview", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsEPGMatchPreview)))
	s.mux.Handle("/api/admin/tools/epg/match/apply", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsEPGMatchApply)))
	s.mux.Handle("/api/admin/tools/tmdb/credentials", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsTMDBCredentials)))
	s.mux.Handle("/api/admin/tools/tmdb/test", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsTMDBTest)))
	s.mux.Handle("/api/admin/tools/tmdb/search", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsTMDBSearch)))
	s.mux.Handle("/api/admin/tools/tmdb/details", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsTMDBDetails)))
	s.mux.Handle("/api/admin/tools/xtream/shape-debug", s.authMiddleware(http.HandlerFunc(s.handleAdminToolsXtreamShapeDebug)))
	s.mux.Handle("/api/admin/profile", s.authMiddleware(http.HandlerFunc(s.handleAdminProfile)))
	s.mux.Handle("/api/admin/logs/geoip", s.authMiddleware(http.HandlerFunc(s.handleAdminLogsGeoIP)))
	s.mux.Handle("/api/admin/logs/auth", s.authMiddleware(http.HandlerFunc(s.handleAdminLogsAuth)))
	s.mux.Handle("/api/admin/logs/credits", s.authMiddleware(http.HandlerFunc(s.handleAdminLogsCredits)))
	s.mux.Handle("/api/admin/logs/clients", s.authMiddleware(http.HandlerFunc(s.handleAdminLogsClients)))
	s.mux.Handle("/api/admin/logs/endusers", s.authMiddleware(http.HandlerFunc(s.handleAdminLogsEndUsers)))
	s.mux.Handle("/api/admin/logs/system", s.authMiddleware(http.HandlerFunc(s.handleAdminLogsSystem)))
	s.mux.Handle("/api/admin/logs/settings", s.authMiddleware(http.HandlerFunc(s.handleAdminLogsSettings)))
	s.mux.Handle("/api/admin/logs/cleanup", s.authMiddleware(http.HandlerFunc(s.handleAdminLogsCleanup)))
	s.mux.Handle("/api/admin/security/gateway/rules", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayRules)))
	s.mux.Handle("/api/admin/security/gateway/whitelist", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayWhitelist)))
	s.mux.Handle("/api/admin/security/gateway/deploy-countries", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayDeployCountries)))
	s.mux.Handle("/api/admin/security/gateway/path-redirect", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayPathRedirect)))
	s.mux.Handle("/api/admin/security/gateway/deploy-path-redirect", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayDeployPathRedirect)))
	s.mux.Handle("/api/admin/security/gateway/deploy-user-agents", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayDeployUserAgents)))
	s.mux.Handle("/api/admin/security/gateway/country-catalog", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayCountryCatalog)))
	s.mux.Handle("/api/admin/security/gateway/datacenter-asn", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayDatacenterASN)))
	s.mux.Handle("/api/admin/security/gateway/datacenter-asn/scan", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayDatacenterASNScan)))
	s.mux.Handle("/api/admin/security/gateway/datacenter-asn/unblock", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayDatacenterASNUnblock)))
	s.mux.Handle("/api/admin/security/gateway/datacenter-asn/reblock", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayDatacenterASNReblock)))
	s.mux.Handle("/api/admin/security/gateway/datacenter-asn/firewall", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayDatacenterASNFirewall)))
	s.mux.Handle("/api/admin/security/gateway/datacenter-asn/unblock-all", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayDatacenterASNUnblockAll)))
	s.mux.Handle("/api/admin/security/gateway/datacenter-asn/timer", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayDatacenterASNTimer)))
	s.mux.Handle("/api/admin/security/gateway/traffic", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayTraffic)))
	s.mux.Handle("/api/admin/security/gateway/bans", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayBans)))
	s.mux.Handle("/api/admin/security/gateway/bans/", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityGatewayBanByID)))
	s.mux.Handle("/api/admin/security/user-find", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityUserFind)))
	s.mux.Handle("/api/admin/security/user-timeout", s.authMiddleware(http.HandlerFunc(s.handleAdminSecurityUserTimeout)))
	s.mux.Handle("/api/admin/security/ssl-cert-timer", s.authMiddleware(http.HandlerFunc(s.handleAdminSecuritySSLCertTimer)))
	s.mux.Handle("/api/admin/security/ssl-cert-timer/run", s.authMiddleware(http.HandlerFunc(s.handleAdminSecuritySSLCertTimerRun)))
	s.mux.Handle("/api/admin/security/ssl-cert-timer/refresh", s.authMiddleware(http.HandlerFunc(s.handleAdminSecuritySSLCertTimerRefresh)))
	s.mux.Handle("/api/admin/security/ssl-cert-timer/clear-logs", s.authMiddleware(http.HandlerFunc(s.handleAdminSecuritySSLCertTimerClearLogs)))
	s.mux.Handle("/api/admin/users", s.authMiddleware(http.HandlerFunc(s.handleAdminUsers)))
	s.mux.Handle("/api/admin/users/", s.authMiddleware(http.HandlerFunc(s.handleAdminUserByID)))
	s.mux.Handle("/api/admin/packages/catalog", s.authMiddleware(http.HandlerFunc(s.handleAdminPackagesCatalog)))
	s.mux.Handle("/api/admin/packages/catalog/", s.authMiddleware(http.HandlerFunc(s.handleAdminPackagesCatalog)))
	s.mux.Handle("/api/admin/dns-pool", s.authMiddleware(http.HandlerFunc(s.handleAdminDNSPool)))
	s.mux.Handle("/api/admin/dns-pool/rotate", s.authMiddleware(http.HandlerFunc(s.handleAdminDNSPoolRotate)))
	s.mux.Handle("/api/admin/dns-pool/install-cert", s.authMiddleware(http.HandlerFunc(s.handleAdminDNSPoolInstallCert)))
	s.mux.Handle("/api/admin/dns-pool/cert-status", s.authMiddleware(http.HandlerFunc(s.handleAdminDNSPoolCertStatus)))
	s.mux.Handle("/api/admin/dns-pool/ui-dns", s.authMiddleware(http.HandlerFunc(s.handleAdminDNSPoolUIDNS)))
	s.mux.Handle("/api/admin/dns-pool/", s.authMiddleware(http.HandlerFunc(s.handleAdminDNSPoolByID)))
	s.mux.Handle("/api/admin/dns-pool/rotate-settings", s.authMiddleware(http.HandlerFunc(s.handleAdminDNSPoolRotateSettings)))
	s.mux.Handle("/api/admin/vod/file-browser", s.authMiddleware(http.HandlerFunc(s.handleAdminVODFileBrowser)))
	s.mux.Handle("/api/admin/vod/import-multiple/scan", s.authMiddleware(http.HandlerFunc(s.handleAdminVODImportMultipleScan)))
	s.mux.Handle("/api/admin/vod/import-multiple/apply", s.authMiddleware(http.HandlerFunc(s.handleAdminVODImportMultipleApply)))
	s.mux.Handle("/api/admin/series/import-multiple/scan", s.authMiddleware(http.HandlerFunc(s.handleAdminSeriesImportMultipleScan)))
	s.mux.Handle("/api/admin/series/import-multiple/apply", s.authMiddleware(http.HandlerFunc(s.handleAdminSeriesImportMultipleApply)))
	s.mux.Handle("/api/admin/series/episodes/scan-folder", s.authMiddleware(http.HandlerFunc(s.handleAdminSeriesEpisodesScanFolder)))
	s.mux.Handle("/api/admin/ip-pool/system-discovery", s.authMiddleware(http.HandlerFunc(s.handleAdminIPPoolSystemDiscovery)))
	s.mux.Handle("/api/admin/ip-pool/import-system", s.authMiddleware(http.HandlerFunc(s.handleAdminIPPoolImportSystem)))
	s.mux.Handle("/api/admin/ip-pool/rotate-token", s.authMiddleware(http.HandlerFunc(s.handleAdminIPPoolRotateToken)))
	s.mux.Handle("/api/admin/ip-pool", s.authMiddleware(http.HandlerFunc(s.handleAdminIPPool)))
	s.mux.Handle("/api/admin/ip-pool/", s.authMiddleware(http.HandlerFunc(s.handleAdminIPPoolByID)))
	s.mux.Handle("/api/admin/cloudflare", s.authMiddleware(http.HandlerFunc(s.handleAdminCloudflare)))
	s.mux.Handle("/api/admin/cloudflare/", s.authMiddleware(http.HandlerFunc(s.handleAdminCloudflare)))
	s.mux.Handle("/api/admin/credits", s.authMiddleware(http.HandlerFunc(s.handleAdminCredits)))
	s.mux.Handle("/api/admin/credits/transfer", s.authMiddleware(http.HandlerFunc(s.handleAdminCreditsTransfer)))
	s.mux.Handle("/api/admin/line-pricing", s.authMiddleware(http.HandlerFunc(s.handleAdminLinePricing)))
	s.mux.HandleFunc("/api/internal/security/authz", s.handleInternalSecurityAuthz)
	s.mux.HandleFunc("/api/internal/security/lb-authz", s.handleInternalSecurityLBAuthz)
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"app":    "kalyx-api",
		"env":    s.cfg.Env,
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(
		"# HELP kalyx_up Service health status.\n" +
			"# TYPE kalyx_up gauge\n" +
			"kalyx_up 1\n",
	))
}

func (s *Server) handlePlayerAPI(w http.ResponseWriter, r *http.Request) {
	type xtreamCategory struct {
		CategoryID   string `json:"category_id"`
		CategoryName string `json:"category_name"`
		ParentID     int    `json:"parent_id"`
	}
	type xtreamLiveStream struct {
		Num               int    `json:"num"`
		Name              string `json:"name"`
		StreamType        string `json:"stream_type"`
		StreamID          int64  `json:"stream_id"`
		StreamIcon        string `json:"stream_icon"`
		EPGChannelID      any    `json:"epg_channel_id"`
		Added             string `json:"added"`
		CategoryID        string `json:"category_id"`
		CustomSID         string `json:"custom_sid"`
		TVArchive         int    `json:"tv_archive"`
		DirectSource      string `json:"direct_source"`
		TVArchiveDuration int    `json:"tv_archive_duration"`
	}
	type xtreamVodStream struct {
		Num                int    `json:"num"`
		Name               string `json:"name"`
		StreamType         string `json:"stream_type"`
		StreamID           int64  `json:"stream_id"`
		StreamIcon         string `json:"stream_icon"`
		Rating             string `json:"rating"`
		Rating5Based       any    `json:"rating_5based"`
		Added              string `json:"added"`
		CategoryID         string `json:"category_id"`
		ContainerExtension string `json:"container_extension"`
		CustomSID          string `json:"custom_sid"`
		DirectSource       string `json:"direct_source"`
	}
	type xtreamSeriesItem struct {
		Num            int      `json:"num"`
		Name           string   `json:"name"`
		SeriesID       int64    `json:"series_id"`
		Cover          string   `json:"cover"`
		Plot           string   `json:"plot"`
		Cast           string   `json:"cast"`
		Director       string   `json:"director"`
		Genre          string   `json:"genre"`
		ReleaseDate    string   `json:"releaseDate"`
		LastMod        string   `json:"last_modified"`
		Rating         string   `json:"rating"`
		Rating5        float64  `json:"rating_5based"`
		BackdropPath   []string `json:"backdrop_path"`
		YouTubeTrailer string   `json:"youtube_trailer"`
		EpisodeRunTime string   `json:"episode_run_time"`
		CategoryID     string   `json:"category_id"`
	}
	type xtreamVodInfoResponse struct {
		Info      map[string]any `json:"info"`
		MovieData map[string]any `json:"movie_data"`
	}
	type xtreamSeriesInfoResponse struct {
		Info     map[string]any   `json:"info"`
		Seasons  []map[string]any `json:"seasons"`
		Episodes map[string]any   `json:"episodes"`
	}
	type xtreamUserInfo struct {
		Username             string   `json:"username"`
		Password             string   `json:"password"`
		Message              string   `json:"message"`
		Auth                 int      `json:"auth"`
		Status               string   `json:"status"`
		ExpDate              string   `json:"exp_date"`
		IsTrial              string   `json:"is_trial"`
		ActiveCons           string   `json:"active_cons"`
		CreatedAt            string   `json:"created_at"`
		MaxConnections       string   `json:"max_connections"`
		AllowedOutputFormats []string `json:"allowed_output_formats"`
	}
	type xtreamServerInfo struct {
		URL            string `json:"url"`
		Port           string `json:"port"`
		HTTPSPort      string `json:"https_port"`
		ServerProtocol string `json:"server_protocol"`
		RTMPPort       string `json:"rtmp_port"`
		Timezone       string `json:"timezone"`
		TimestampNow   int64  `json:"timestamp_now"`
		TimeNow        string `json:"time_now"`
	}
	type xtreamBaseLogin struct {
		UserInfo   xtreamUserInfo   `json:"user_info"`
		ServerInfo xtreamServerInfo `json:"server_info"`
	}

	username := r.URL.Query().Get("username")
	password := r.URL.Query().Get("password")
	if username == "" || password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing username/password"})
		return
	}
	ip := clientIP(r)
	geo := s.lookupGeoIPInfo(ip)
	line, err := s.repo.ValidateLineCredentials(r.Context(), username, password, ip, geo.Country, geo.City, geo.ISP, "", r.UserAgent(), geo.ASN)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid credentials"})
		return
	}

	expDate := ""
	if line.ExpiresAt != nil {
		expDate = strconv.FormatInt(line.ExpiresAt.Unix(), 10)
	}
	_ = s.repo.InsertAuditEvent(r.Context(), nil, "ENDUSER_LOGIN_PLAYER_API", "line", fmt.Sprintf("%d", line.ID), ip, r.UserAgent(), map[string]any{
		"line_id":     line.ID,
		"username":    line.Username,
		"country":     geo.Country,
		"city":        geo.City,
		"isp":         geo.ISP,
		"asn":         geo.ASN,
		"last_stream": line.LastChannel,
	})
	streams, _ := s.repo.ListLinePlayableStreams(r.Context(), line.ID)
	streams = s.appendInfoChannelStreamForLine(r.Context(), line, streams)
	action := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("action")))
	logXtreamResponse := func(actionName string, payload any) {
		total := 0
		missingCategoryID := 0
		missingParentID := 0
		switch v := payload.(type) {
		case []xtreamCategory:
			total = len(v)
			for _, c := range v {
				cid := strings.TrimSpace(fmt.Sprintf("%v", c.CategoryID))
				if cid == "" || cid == "0" {
					missingCategoryID++
				}
				if c.ParentID != 0 {
					missingParentID++
				}
			}
		case []xtreamLiveStream:
			total = len(v)
			for _, it := range v {
				cid := strings.TrimSpace(fmt.Sprintf("%v", it.CategoryID))
				if cid == "" || cid == "0" {
					missingCategoryID++
				}
			}
		case []xtreamVodStream:
			total = len(v)
			for _, it := range v {
				cid := strings.TrimSpace(fmt.Sprintf("%v", it.CategoryID))
				if cid == "" || cid == "0" {
					missingCategoryID++
				}
			}
		case []xtreamSeriesItem:
			total = len(v)
			for _, it := range v {
				cid := strings.TrimSpace(fmt.Sprintf("%v", it.CategoryID))
				if cid == "" || cid == "0" {
					missingCategoryID++
				}
			}
		case map[string]any:
			total = len(v)
		default:
			total = 1
		}
		log.Printf(
			"xtream action=%s user=%s count=%d missing_category_id=%d missing_parent_id=%d",
			actionName,
			line.Username,
			total,
			missingCategoryID,
			missingParentID,
		)
	}
	allBouquets, _ := s.repo.ListBouquets(r.Context(), false, "")
	normalizeBouquetType := func(raw string) string {
		ct := strings.ToLower(strings.TrimSpace(raw))
		switch ct {
		case "movie", "movies", "vod":
			return "vod"
		case "series", "serial", "serials":
			return "series"
		case "radio":
			return "radio"
		case "live", "tv":
			return "live"
		default:
			return ct
		}
	}
	normalizeStreamType := func(raw string) string {
		ct := strings.ToLower(strings.TrimSpace(raw))
		switch ct {
		case "movie", "movies", "vod":
			return "vod"
		case "series", "serial", "serials":
			return "series"
		case "radio":
			return "radio"
		case "live", "tv":
			return "live"
		default:
			return ct
		}
	}
	bouquetTypeByID := map[int64]string{}
	for _, b := range allBouquets {
		bouquetTypeByID[b.ID] = normalizeBouquetType(b.ContentType)
	}
	buildCategories := func(contentTypes ...string) []map[string]any {
		allowed := map[string]bool{}
		for _, ct := range contentTypes {
			allowed[normalizeBouquetType(ct)] = true
		}
		out := make([]map[string]any, 0)
		for _, b := range allBouquets {
			ct := normalizeBouquetType(b.ContentType)
			if !allowed[ct] {
				continue
			}
			out = append(out, map[string]any{
				"category_id":   strconv.FormatInt(b.ID, 10),
				"category_name": b.Name,
				"parent_id":     0,
			})
		}
		return out
	}
	forwardedHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if forwardedHost == "" {
		forwardedHost = strings.TrimSpace(r.Host)
	}
	forwardedHost = strings.TrimSpace(strings.Split(forwardedHost, ",")[0])
	serverHost := forwardedHost
	if h, _, err := net.SplitHostPort(forwardedHost); err == nil && strings.TrimSpace(h) != "" {
		serverHost = strings.TrimSpace(h)
	}
	if serverHost == "" {
		serverHost = strings.TrimSpace(s.cfg.PublicDomain)
	}
	if serverHost == "" {
		serverHost = "localhost"
	}
	serverProtocol := "http"
	forwardedProto := strings.TrimSpace(strings.Split(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), ",")[0])
	if strings.EqualFold(forwardedProto, "https") || r.TLS != nil {
		serverProtocol = "https"
	} else {
		cfVisitor := strings.TrimSpace(r.Header.Get("CF-Visitor"))
		if cfVisitor != "" {
			var cf map[string]any
			if json.Unmarshal([]byte(cfVisitor), &cf) == nil {
				if scheme, _ := cf["scheme"].(string); strings.EqualFold(strings.TrimSpace(scheme), "https") {
					serverProtocol = "https"
				}
			}
		}
	}
	serverPort := "80"
	httpsPort := "443"
	hostHadPort := false
	forwardedPort := strings.TrimSpace(strings.Split(strings.TrimSpace(r.Header.Get("X-Forwarded-Port")), ",")[0])
	if _, port, err := net.SplitHostPort(forwardedHost); err == nil && strings.TrimSpace(port) != "" {
		hostHadPort = true
		if serverProtocol == "https" {
			httpsPort = strings.TrimSpace(port)
		} else {
			serverPort = strings.TrimSpace(port)
		}
	}
	if forwardedPort != "" {
		hostHadPort = true
		if serverProtocol == "https" {
			httpsPort = forwardedPort
		} else {
			serverPort = forwardedPort
		}
	}
	mainStreamCfg := s.readMainSettingsSnapshot()
	if !hostHadPort {
		if p := strings.TrimSpace(mainStreamCfg.StreamHTTPPort); p != "" {
			serverPort = p
		}
		if p := strings.TrimSpace(mainStreamCfg.StreamHTTPSPort); p != "" {
			httpsPort = p
		}
	}
	// Follow the inbound line: HTTP stays HTTP, HTTPS stays HTTPS.
	xtreamServerProtocol := serverProtocol
	if strings.TrimSpace(serverPort) == "" {
		serverPort = "80"
	}
	if strings.TrimSpace(httpsPort) == "" {
		httpsPort = "443"
	}
	userInfo := xtreamUserInfo{
		Username:       line.Username,
		Password:       password,
		Message:        "Welcome to Kalyx Panel",
		Auth:           1,
		Status:         "Active",
		ExpDate:        expDate,
		IsTrial:        "0",
		ActiveCons:     "0",
		CreatedAt:      strconv.FormatInt(line.CreatedAt.Unix(), 10),
		MaxConnections: strconv.Itoa(line.MaxConnections),
		AllowedOutputFormats: []string{
			"m3u8",
			"ts",
			"rtmp",
		},
	}
	serverInfo := xtreamServerInfo{
		URL:            serverHost,
		Port:           serverPort,
		HTTPSPort:      httpsPort,
		ServerProtocol: xtreamServerProtocol,
		RTMPPort:       "80",
		Timezone:       "UTC",
		TimestampNow:   time.Now().Unix(),
		// Xtream clients often expect classic datetime format, not RFC3339.
		TimeNow: time.Now().Format("2006-01-02 15:04:05"),
	}
	if action != "" {
		switch action {
		case "get_live_categories":
			raw := make([]map[string]any, 0)
			for _, b := range allBouquets {
				ct := normalizeBouquetType(b.ContentType)
				if ct != "live" && ct != "radio" {
					continue
				}
				raw = append(raw, map[string]any{
					"category_id":   strconv.FormatInt(b.ID, 10),
					"category_name": b.Name,
					"parent_id":     0,
				})
			}
			out := make([]xtreamCategory, 0, len(raw))
			for _, c := range raw {
				out = append(out, xtreamCategory{
					CategoryID:   fmt.Sprintf("%v", c["category_id"]),
					CategoryName: fmt.Sprintf("%v", c["category_name"]),
					ParentID:     0,
				})
			}
			logXtreamResponse(action, out)
			writeJSON(w, http.StatusOK, out)
			return
		case "get_vod_categories":
			raw := buildCategories("vod")
			out := make([]xtreamCategory, 0, len(raw))
			for _, c := range raw {
				out = append(out, xtreamCategory{
					CategoryID:   fmt.Sprintf("%v", c["category_id"]),
					CategoryName: fmt.Sprintf("%v", c["category_name"]),
					ParentID:     0,
				})
			}
			logXtreamResponse(action, out)
			writeJSON(w, http.StatusOK, out)
			return
		case "get_series_categories":
			raw := buildCategories("series")
			out := make([]xtreamCategory, 0, len(raw))
			for _, c := range raw {
				out = append(out, xtreamCategory{
					CategoryID:   fmt.Sprintf("%v", c["category_id"]),
					CategoryName: fmt.Sprintf("%v", c["category_name"]),
					ParentID:     0,
				})
			}
			logXtreamResponse(action, out)
			writeJSON(w, http.StatusOK, out)
			return
		case "get_live_streams":
			publicBaseURL := strings.TrimSpace(s.buildRequestBaseURLWithOwner(r, line.OwnerResellerID))
			var categoryFilter int64
			if raw := strings.TrimSpace(r.URL.Query().Get("category_id")); raw != "" {
				categoryFilter, _ = strconv.ParseInt(raw, 10, 64)
			}
			// Build explicit bouquet_id -> category_id mapping for LIVE/RADIO.
			// XCIPTV may send streams to Favorites when category_id is missing/0.
			liveCategoryMap := map[int64]string{}
			defaultLiveCategoryID := ""
			for _, b := range allBouquets {
				ct := normalizeBouquetType(b.ContentType)
				if ct != "live" && ct != "radio" {
					continue
				}
				cid := strconv.FormatInt(b.ID, 10)
				liveCategoryMap[b.ID] = cid
				if defaultLiveCategoryID == "" {
					defaultLiveCategoryID = cid
				}
			}
			out := make([]xtreamLiveStream, 0, len(streams))
			for _, ch := range streams {
				streamIDStr := strconv.FormatInt(ch.ID, 10)
				infoOwnerID, isInfoChannel := infoChannelOwnerFromStreamID(streamIDStr)
				chType := normalizeStreamType(ch.Type)
				if !isInfoChannel && chType != "live" && chType != "radio" && chType != "tv" {
					continue
				}
				resolvedCategoryID := liveCategoryMap[ch.BouquetID]
				if strings.TrimSpace(resolvedCategoryID) == "" || resolvedCategoryID == "0" {
					resolvedCategoryID = defaultLiveCategoryID
				}
				if strings.TrimSpace(resolvedCategoryID) == "" || resolvedCategoryID == "0" {
					// No valid category mapping available; avoid returning broken rows.
					continue
				}
				if categoryFilter > 0 {
					filterAsString := strconv.FormatInt(categoryFilter, 10)
					if resolvedCategoryID != filterAsString {
						continue
					}
				}
				var epgVal any
				if trimmed := strings.TrimSpace(ch.EPGID); trimmed != "" {
					epgVal = trimmed
				} else {
					epgVal = nil
				}
				isRadio := !isInfoChannel && (chType == "radio" || bouquetTypeByID[ch.BouquetID] == "radio")
				appendLive := func(streamType string) {
					streamIcon := strings.TrimSpace(ch.LogoURL)
					if isInfoChannel {
						if iconURL := infoChannelLogoPublicURL(publicBaseURL, infoOwnerID, ch.LogoURL); strings.TrimSpace(iconURL) != "" {
							streamIcon = iconURL
						}
					}
					out = append(out, xtreamLiveStream{
						Num:          len(out) + 1,
						Name:         ch.Name,
						StreamType:   streamType,
						StreamID:     ch.ID,
						StreamIcon:   streamIcon,
						EPGChannelID: epgVal,
						Added:        strconv.FormatInt(time.Now().Unix(), 10),
						CategoryID:   resolvedCategoryID,
						CustomSID:    "",
						TVArchive:    0,
						// Keep Xtream behavior close to reference panels: direct_source is often blank.
						DirectSource:      "",
						TVArchiveDuration: 0,
					})
				}
				if isInfoChannel {
					appendLive("live")
					continue
				}
				// Keep radio channels visible in LIVE while preserving the
				// dedicated RADIO behavior in XCIPTV.
				appendLive("live")
				if isRadio {
					appendLive("radio_streams")
				}
			}
			logXtreamResponse(action, out)
			writeJSON(w, http.StatusOK, out)
			return
		case "get_vod_streams":
			raw := buildCategories("vod")
			var categoryFilter string
			if v := strings.TrimSpace(r.URL.Query().Get("category_id")); v != "" {
				categoryFilter = v
			}
			out := make([]xtreamVodStream, 0)
			now := strconv.FormatInt(time.Now().Unix(), 10)
			num := 0
			for _, ch := range streams {
				ctype := normalizeStreamType(ch.Type)
				btype := bouquetTypeByID[ch.BouquetID]
				if ctype != "vod" && btype != "vod" {
					continue
				}
				cid := strconv.FormatInt(ch.BouquetID, 10)
				if strings.TrimSpace(cid) == "" || cid == "0" {
					continue
				}
				if categoryFilter != "" && categoryFilter != cid {
					continue
				}
				num++
				out = append(out, xtreamVodStream{
					Num:                num,
					Name:               ch.Name,
					StreamType:         "movie",
					StreamID:           ch.ID,
					StreamIcon:         ch.LogoURL,
					Rating:             "0",
					Rating5Based:       json.Number("0.0"),
					Added:              xtreamCatalogUnix(ch.CreatedAt),
					CategoryID:         cid,
					ContainerExtension: "mp4",
					CustomSID:          "",
					DirectSource:       "",
				})
			}
			if len(out) == 0 {
				for i, c := range raw {
					cid := fmt.Sprintf("%v", c["category_id"])
					if categoryFilter != "" && categoryFilter != cid {
						continue
					}
					name := fmt.Sprintf("TEMP VOD - %v", c["category_name"])
					streamID, _ := strconv.ParseInt(cid, 10, 64)
					out = append(out, xtreamVodStream{
						Num:                i + 1,
						Name:               name,
						StreamType:         "movie",
						StreamID:           9000000 + streamID,
						StreamIcon:         "",
						Rating:             "0",
						Rating5Based:       json.Number("0.0"),
						Added:              now,
						CategoryID:         cid,
						ContainerExtension: "mp4",
						CustomSID:          "",
						DirectSource:       "",
					})
				}
			}
			sort.SliceStable(out, func(i, j int) bool {
				ii, _ := strconv.ParseInt(out[i].Added, 10, 64)
				jj, _ := strconv.ParseInt(out[j].Added, 10, 64)
				if ii != jj {
					return ii > jj
				}
				return out[i].StreamID > out[j].StreamID
			})
			for i := range out {
				out[i].Num = i + 1
			}
			logXtreamResponse(action, out)
			writeJSON(w, http.StatusOK, out)
			return
		case "get_series":
			raw := buildCategories("series")
			var categoryFilter string
			if v := strings.TrimSpace(r.URL.Query().Get("category_id")); v != "" {
				categoryFilter = v
			}
			type seriesCatalogRow struct {
				stream storage.PlayableStream
				cid    string
			}
			seriesRows := make([]seriesCatalogRow, 0)
			now := strconv.FormatInt(time.Now().Unix(), 10)
			for _, ch := range streams {
				ctype := normalizeStreamType(ch.Type)
				btype := bouquetTypeByID[ch.BouquetID]
				if ctype != "series" && btype != "series" {
					continue
				}
				cid := strconv.FormatInt(ch.BouquetID, 10)
				if strings.TrimSpace(cid) == "" || cid == "0" {
					continue
				}
				if categoryFilter != "" && categoryFilter != cid {
					continue
				}
				seriesRows = append(seriesRows, seriesCatalogRow{stream: ch, cid: cid})
			}
			seriesIDs := make([]int64, 0, len(seriesRows))
			for _, row := range seriesRows {
				seriesIDs = append(seriesIDs, row.stream.ID)
			}
			notesByID, _ := s.repo.MapStreamNotes(r.Context(), seriesIDs)
			out := make([]xtreamSeriesItem, 0, len(seriesRows))
			for _, row := range seriesRows {
				ch := row.stream
				out = append(out, xtreamSeriesItem{
					Num:            len(out) + 1,
					Name:           ch.Name,
					SeriesID:       ch.ID,
					Cover:          ch.LogoURL,
					CategoryID:     row.cid,
					Plot:           "",
					Cast:           "",
					Director:       "",
					Genre:          "",
					ReleaseDate:    "",
					LastMod:        strconv.FormatInt(seriesLastModifiedUnix(ch.CreatedAt, notesByID[ch.ID]), 10),
					Rating:         "0",
					Rating5:        0,
					BackdropPath:   []string{},
					YouTubeTrailer: "",
					EpisodeRunTime: "",
				})
			}
			if len(out) == 0 {
				for i, c := range raw {
					cid := fmt.Sprintf("%v", c["category_id"])
					if categoryFilter != "" && categoryFilter != cid {
						continue
					}
					name := fmt.Sprintf("TEMP SERIES - %v", c["category_name"])
					seriesID, _ := strconv.ParseInt(cid, 10, 64)
					out = append(out, xtreamSeriesItem{
						Num:            i + 1,
						Name:           name,
						SeriesID:       9100000 + seriesID,
						Cover:          "",
						CategoryID:     cid,
						Plot:           "",
						Cast:           "",
						Director:       "",
						Genre:          "",
						ReleaseDate:    "",
						LastMod:        now,
						Rating:         "0",
						Rating5:        0,
						BackdropPath:   []string{},
						YouTubeTrailer: "",
						EpisodeRunTime: "",
					})
				}
			}
			sort.SliceStable(out, func(i, j int) bool {
				ii, _ := strconv.ParseInt(out[i].LastMod, 10, 64)
				jj, _ := strconv.ParseInt(out[j].LastMod, 10, 64)
				if ii != jj {
					return ii > jj
				}
				return out[i].SeriesID > out[j].SeriesID
			})
			for i := range out {
				out[i].Num = i + 1
			}
			logXtreamResponse(action, out)
			writeJSON(w, http.StatusOK, out)
			return
		case "get_vod_info":
			vodIDRaw := strings.TrimSpace(r.URL.Query().Get("vod_id"))
			vodID, _ := strconv.ParseInt(vodIDRaw, 10, 64)
			vodCategoryID := ""
			for _, ch := range streams {
				if ch.ID == vodID {
					vodCategoryID = strconv.FormatInt(ch.BouquetID, 10)
					break
				}
			}
			if vodID >= 9000000 {
				derived := vodID - 9000000
				if derived > 0 {
					vodCategoryID = strconv.FormatInt(derived, 10)
				}
			}
			out := xtreamVodInfoResponse{
				Info: map[string]any{
					"name":          fmt.Sprintf("TEMP VOD #%d", vodID),
					"plot":          "",
					"cast":          "",
					"director":      "",
					"genre":         "",
					"duration":      "00:00:00",
					"releaseDate":   "",
					"backdrop_path": []string{},
				},
				MovieData: map[string]any{
					"stream_id":           vodID,
					"name":                fmt.Sprintf("TEMP VOD #%d", vodID),
					"stream_icon":         "",
					"rating":              "0",
					"rating_5based":       0,
					"container_extension": "mp4",
					"category_id":         vodCategoryID,
				},
			}
			logXtreamResponse(action, out)
			writeJSON(w, http.StatusOK, out)
			return
		case "get_series_info":
			seriesIDRaw := strings.TrimSpace(r.URL.Query().Get("series_id"))
			seriesID, _ := strconv.ParseInt(seriesIDRaw, 10, 64)
			var selectedSeries storage.PlayableStream
			seriesCategoryID := ""
			for _, ch := range streams {
				if ch.ID == seriesID {
					selectedSeries = ch
					seriesCategoryID = strconv.FormatInt(ch.BouquetID, 10)
					break
				}
			}
			if seriesID >= 9100000 {
				derived := seriesID - 9100000
				if derived > 0 {
					seriesCategoryID = strconv.FormatInt(derived, 10)
				}
			}
			name := strings.TrimSpace(selectedSeries.Name)
			if name == "" {
				name = fmt.Sprintf("TEMP SERIES #%d", seriesID)
			}
			plot := ""
			director := ""
			genre := ""
			cast := ""
			cover := strings.TrimSpace(selectedSeries.LogoURL)
			releaseDate := ""
			rating := "0"
			tmdbID := ""
			seasonsOut := make([]map[string]any, 0)
			episodesOut := map[string]any{}
			toInt := func(v any) int {
				switch t := v.(type) {
				case float64:
					return int(t)
				case int:
					return t
				case int64:
					return int(t)
				case json.Number:
					n, _ := t.Int64()
					return int(n)
				case string:
					n, _ := strconv.Atoi(strings.TrimSpace(t))
					return n
				default:
					return 0
				}
			}
			toStr := func(v any) string {
				return strings.TrimSpace(fmt.Sprintf("%v", v))
			}
			seriesCreated := selectedSeries.CreatedAt
			seriesNotes := ""
			if full, err := s.repo.GetStreamByID(r.Context(), seriesID); err == nil {
				seriesCreated = full.CreatedAt
				seriesNotes = full.Notes
				if cover == "" {
					cover = strings.TrimSpace(full.LogoURL)
				}
				var meta map[string]any
				if strings.TrimSpace(full.Notes) != "" && json.Unmarshal([]byte(full.Notes), &meta) == nil {
					str := func(k string) string {
						if v, ok := meta[k]; ok {
							return toStr(v)
						}
						return ""
					}
					plot = str("plot")
					director = str("director")
					genre = str("genres")
					cast = str("cast")
					releaseDate = str("release_date")
					rating = firstNonEmpty(str("rating"), "0")
					tmdbID = str("tmdb_id")
					if cover == "" {
						cover = str("poster_url")
					}
					if rawSeasons, ok := meta["seasons"].([]any); ok {
						type seasonBlock struct {
							Number   int
							Name     string
							AirDate  string
							Plot     string
							Episodes []map[string]any
						}
						seasonBlocks := make([]seasonBlock, 0, len(rawSeasons))
						for seasonIdx, seasonAny := range rawSeasons {
							seasonMap, ok := seasonAny.(map[string]any)
							if !ok {
								continue
							}
							seasonNo := toInt(seasonMap["season_number"])
							if seasonNo <= 0 {
								seasonNo = seasonIdx + 1
							}
							seasonName := toStr(seasonMap["name"])
							if seasonName == "" {
								seasonName = fmt.Sprintf("Season %d", seasonNo)
							}
							seasonAirDate := toStr(seasonMap["release_date"])
							seasonPlot := toStr(seasonMap["plot"])
							episodesForSeason := make([]map[string]any, 0)
							if epsRaw, ok := seasonMap["episodes"].([]any); ok {
								for _, epAny := range epsRaw {
									epMap, ok := epAny.(map[string]any)
									if !ok {
										continue
									}
									epNo := toInt(epMap["episode_number"])
									if epNo <= 0 {
										epNo = len(episodesForSeason) + 1
									}
									epTitle := toStr(epMap["title"])
									if epTitle == "" {
										epTitle = fmt.Sprintf("Episode %d", epNo)
									}
									epSource := toStr(epMap["source_url"])
									epPlot := toStr(epMap["plot"])
									epRelease := toStr(epMap["release_date"])
									epRuntime := toStr(epMap["runtime"])
									containerExt := "mp4"
									if ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(epSource)), "."); ext != "" && len(ext) <= 5 {
										containerExt = ext
									}
									episodeVirtualID := buildSeriesEpisodeVirtualID(seriesID, seasonNo, epNo)
									if episodeVirtualID <= 0 {
										episodeVirtualID = seriesID
									}
									addedUnix := strconv.FormatInt(episodeAddedUnix(epMap, seriesCreated), 10)
									epItem := map[string]any{
										"id":                  episodeVirtualID,
										"episode_num":         epNo,
										"title":               xtreamDisplayText(epTitle),
										"container_extension": containerExt,
										"direct_source":       "",
										"season":              seasonNo,
										"added":               addedUnix,
										"custom_sid":          "",
										"info": map[string]any{
											"plot":         epPlot,
											"duration":     epRuntime,
											"release_date": epRelease,
											"movie_image":  toStr(epMap["poster_url"]),
											"added":        addedUnix,
										},
									}
									episodesForSeason = append(episodesForSeason, epItem)
								}
							}
							sort.SliceStable(episodesForSeason, func(i, j int) bool {
								return toInt(episodesForSeason[i]["episode_num"]) < toInt(episodesForSeason[j]["episode_num"])
							})
							seasonBlocks = append(seasonBlocks, seasonBlock{
								Number:   seasonNo,
								Name:     seasonName,
								AirDate:  seasonAirDate,
								Plot:     seasonPlot,
								Episodes: episodesForSeason,
							})
						}
						sort.SliceStable(seasonBlocks, func(i, j int) bool {
							return seasonBlocks[i].Number < seasonBlocks[j].Number
						})
						for _, season := range seasonBlocks {
							episodesOut[strconv.Itoa(season.Number)] = season.Episodes
							seasonsOut = append(seasonsOut, map[string]any{
								"air_date":      season.AirDate,
								"episode_count": len(season.Episodes),
								"id":            season.Number,
								"name":          season.Name,
								"overview":      season.Plot,
								"season_number": season.Number,
								"cover":         cover,
								"cover_big":     cover,
							})
						}
					}
				}
			}
			out := xtreamSeriesInfoResponse{
				Info: map[string]any{
					"name":          xtreamDisplayText(name),
					"plot":          plot,
					"cast":          cast,
					"director":      director,
					"genre":         genre,
					"cover":         cover,
					"releaseDate":   releaseDate,
					"rating":        rating,
					"tmdb_id":       tmdbID,
					"category_id":   seriesCategoryID,
					"last_modified": strconv.FormatInt(seriesLastModifiedUnix(seriesCreated, seriesNotes), 10),
				},
				Seasons:  seasonsOut,
				Episodes: episodesOut,
			}
			logXtreamResponse(action, out)
			writeJSON(w, http.StatusOK, out)
			return
		case "get_short_epg", "get_simple_data_table":
			out := map[string]any{
				"epg_listings": []any{},
			}
			logXtreamResponse(action, out)
			writeJSON(w, http.StatusOK, out)
			return
		}
	}

	baseResp := xtreamBaseLogin{
		UserInfo:   userInfo,
		ServerInfo: serverInfo,
	}
	logXtreamResponse("base_login", map[string]any{
		"user_info":   baseResp.UserInfo,
		"server_info": baseResp.ServerInfo,
	})
	writeJSON(w, http.StatusOK, baseResp)
}

func (s *Server) handleAdminToolsXtreamShapeDebug(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	username := strings.TrimSpace(r.URL.Query().Get("username"))
	password := strings.TrimSpace(r.URL.Query().Get("password"))
	if username == "" || password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "missing username/password",
		})
		return
	}
	ua := strings.TrimSpace(r.URL.Query().Get("ua"))
	if ua == "" {
		ua = "Dalvik/2.1.0 (Linux; U; Android 7.1.2; AFTMM Build/NS6711)"
	}
	query := neturl.Values{}
	query.Set("username", username)
	query.Set("password", password)
	reqPath := "/player_api.php?" + query.Encode()
	req := httptest.NewRequest(http.MethodGet, reqPath, nil)
	req.Header.Set("User-Agent", ua)
	if h := strings.TrimSpace(r.Host); h != "" {
		req.Host = h
	}
	if fp := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); fp != "" {
		req.Header.Set("X-Forwarded-Proto", fp)
	}
	if fport := strings.TrimSpace(r.Header.Get("X-Forwarded-Port")); fport != "" {
		req.Header.Set("X-Forwarded-Port", fport)
	}
	rec := httptest.NewRecorder()
	s.handlePlayerAPI(rec, req)
	rawBody := strings.TrimSpace(rec.Body.String())
	if rec.Code != http.StatusOK {
		writeJSON(w, http.StatusOK, map[string]any{
			"status_code": rec.Code,
			"raw_body":    rawBody,
		})
		return
	}
	decoder := json.NewDecoder(strings.NewReader(rawBody))
	decoder.UseNumber()
	var parsed map[string]any
	if err := decoder.Decode(&parsed); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"status_code": rec.Code,
			"raw_body":    rawBody,
			"parse_error": err.Error(),
		})
		return
	}
	userInfo, _ := parsed["user_info"].(map[string]any)
	serverInfo, _ := parsed["server_info"].(map[string]any)

	userRequired := []string{"auth", "status", "exp_date", "is_trial", "active_cons", "created_at", "max_connections", "allowed_output_formats"}
	serverRequired := []string{"url", "port", "https_port", "server_protocol", "rtmp_port", "timezone", "timestamp_now", "time_now"}

	userChecks := map[string]any{
		"auth_is_1":              valueAsInt(userInfo["auth"]) == 1,
		"status_is_active":       strings.EqualFold(strings.TrimSpace(fmt.Sprintf("%v", userInfo["status"])), "active"),
		"exp_date_is_ts_string":  isTimestampString(userInfo["exp_date"]),
		"allowed_formats_is_arr": isStringArray(userInfo["allowed_output_formats"]),
	}
	serverChecks := map[string]any{
		"url_non_empty":            strings.TrimSpace(fmt.Sprintf("%v", serverInfo["url"])) != "",
		"timestamp_now_is_numeric": isNumericValue(serverInfo["timestamp_now"]),
		"time_now_fmt_ok":          isClassicDateTime(serverInfo["time_now"]),
		"port_protocol_coherent":   isPortProtocolCoherent(serverInfo),
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status_code": rec.Code,
		"top_level": map[string]any{
			"keys":         mapKeys(parsed),
			"missing_keys": missingKeys(parsed, []string{"user_info", "server_info"}),
			"extra_keys":   extraKeys(parsed, []string{"user_info", "server_info"}),
		},
		"user_info": map[string]any{
			"keys":          mapKeys(userInfo),
			"required_keys": userRequired,
			"missing_keys":  missingKeys(userInfo, userRequired),
			"extra_keys":    extraKeys(userInfo, userRequired),
			"type_map":      mapTypeMap(userInfo),
			"value_checks":  userChecks,
		},
		"server_info": map[string]any{
			"keys":          mapKeys(serverInfo),
			"required_keys": serverRequired,
			"missing_keys":  missingKeys(serverInfo, serverRequired),
			"extra_keys":    extraKeys(serverInfo, serverRequired),
			"type_map":      mapTypeMap(serverInfo),
			"value_checks":  serverChecks,
		},
		"sample_response": parsed,
	})
}

func mapKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func missingKeys(m map[string]any, required []string) []string {
	out := make([]string, 0)
	for _, k := range required {
		if _, ok := m[k]; !ok {
			out = append(out, k)
		}
	}
	return out
}

func extraKeys(m map[string]any, required []string) []string {
	allowed := map[string]bool{}
	for _, k := range required {
		allowed[k] = true
	}
	out := make([]string, 0)
	for k := range m {
		if !allowed[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func mapTypeMap(m map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = jsonTypeName(v)
	}
	return out
}

func jsonTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "bool"
	case json.Number:
		return "number"
	case float64, float32, int, int64, int32, uint, uint64, uint32:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func valueAsInt(v any) int64 {
	switch t := v.(type) {
	case int:
		return int64(t)
	case int64:
		return t
	case float64:
		return int64(t)
	case json.Number:
		i, _ := t.Int64()
		return i
	default:
		n, _ := strconv.ParseInt(strings.TrimSpace(fmt.Sprintf("%v", v)), 10, 64)
		return n
	}
}

func isTimestampString(v any) bool {
	s := strings.TrimSpace(fmt.Sprintf("%v", v))
	if s == "" {
		return false
	}
	_, err := strconv.ParseInt(s, 10, 64)
	return err == nil
}

func isStringArray(v any) bool {
	arr, ok := v.([]any)
	if !ok {
		return false
	}
	if len(arr) == 0 {
		return false
	}
	for _, it := range arr {
		if _, ok := it.(string); !ok {
			return false
		}
	}
	return true
}

func isNumericValue(v any) bool {
	switch v.(type) {
	case float64, float32, int, int64, int32, uint, uint64, uint32, json.Number:
		return true
	default:
		return false
	}
}

func isClassicDateTime(v any) bool {
	s := strings.TrimSpace(fmt.Sprintf("%v", v))
	if s == "" {
		return false
	}
	_, err := time.Parse("2006-01-02 15:04:05", s)
	return err == nil
}

func isPortProtocolCoherent(serverInfo map[string]any) bool {
	proto := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", serverInfo["server_protocol"])))
	port := strings.TrimSpace(fmt.Sprintf("%v", serverInfo["port"]))
	httpsPort := strings.TrimSpace(fmt.Sprintf("%v", serverInfo["https_port"]))
	if proto == "https" {
		return port != "" && (port == httpsPort || port == "443")
	}
	if proto == "http" {
		return port != ""
	}
	return false
}

func (s *Server) handleGetM3U(w http.ResponseWriter, r *http.Request) {
	username := r.URL.Query().Get("username")
	password := r.URL.Query().Get("password")
	if username == "" || password == "" {
		http.Error(w, "missing username/password", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	geo := s.lookupGeoIPInfo(ip)
	line, err := s.repo.ValidateLineCredentials(r.Context(), username, password, ip, geo.Country, geo.City, geo.ISP, "playlist:m3u", r.UserAgent(), geo.ASN)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	scheme := s.playbackSchemeFromRequest(r)
	publicBase := s.buildPublicBaseURLWithOwnerScheme(r, line.OwnerResellerID, scheme)
	opts := playlistRenderOptions{
		EPGURL:         s.buildXMLTVURLWithUserFromRequestWithOwner(r, line.Username, password, line.OwnerResellerID),
		PublicBaseURL:  publicBase,
		XtreamUsername: line.Username,
		XtreamPassword: strings.TrimSpace(password),
		UserAgent:      r.UserAgent(),
	}
	compatMode := playlistCompatModeFromRequest(r)
	if compatMode != "" {
		opts.URLMode = compatMode
	}
	playlist, err := s.renderLinePlaylistM3U(r.Context(), line, opts)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = s.repo.InsertAuditEvent(r.Context(), nil, "ENDUSER_LOGIN_M3U", "line", fmt.Sprintf("%d", line.ID), ip, r.UserAgent(), map[string]any{
		"line_id":     line.ID,
		"username":    line.Username,
		"country":     geo.Country,
		"city":        geo.City,
		"isp":         geo.ISP,
		"asn":         geo.ASN,
		"last_stream": line.LastChannel,
	})

	filename := fmt.Sprintf("tv_channels_%s_plus.m3u", sanitizeDownloadFilenamePart(line.Username))
	writeInlineM3UResponse(w, r, playlist, filename, "application/octet-stream")
}

func (s *Server) handleXMLTV(w http.ResponseWriter, r *http.Request) {
	s.renderXMLTVFromDB(w, r)
}

func (s *Server) handleOpaquePlaylist(w http.ResponseWriter, r *http.Request) {
	key, ok := extractOpaquePlaylistKeyFromPath(r.URL.Path)
	if !ok {
		http.Error(w, "missing playlist key", http.StatusBadRequest)
		return
	}

	ip := clientIP(r)
	geo := s.lookupGeoIPInfo(ip)
	line, err := s.repo.ValidatePlaylistKey(r.Context(), key, ip, geo.Country, geo.City, geo.ISP, "playlist:key", r.UserAgent(), geo.ASN)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	linePassword := ""
	if pass, passErr := s.repo.GetLinePassword(r.Context(), line.ID, s.cfg.EncKey); passErr == nil {
		linePassword = strings.TrimSpace(pass)
	}
	scheme := s.playbackSchemeFromRequest(r)
	publicBase := s.buildPublicBaseURLWithOwnerScheme(r, line.OwnerResellerID, scheme)
	opts := playlistRenderOptions{
		EPGURL:         s.buildXMLTVURLWithKeyFromRequestWithOwner(r, key, line.OwnerResellerID),
		PublicBaseURL:  publicBase,
		XtreamUsername: line.Username,
		XtreamPassword: linePassword,
		UserAgent:      r.UserAgent(),
	}
	if compatMode := playlistCompatModeFromRequest(r); compatMode != "" {
		opts.URLMode = compatMode
	}
	playlist, err := s.renderLinePlaylistM3U(r.Context(), line, opts)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = s.repo.InsertAuditEvent(r.Context(), nil, "ENDUSER_LOGIN_PLAYLIST_KEY", "line", fmt.Sprintf("%d", line.ID), ip, r.UserAgent(), map[string]any{
		"line_id":     line.ID,
		"username":    line.Username,
		"country":     geo.Country,
		"city":        geo.City,
		"isp":         geo.ISP,
		"asn":         geo.ASN,
		"last_stream": line.LastChannel,
	})

	filename := fmt.Sprintf("tv_channels_%s_plus.m3u", sanitizeDownloadFilenamePart(key))
	writeInlineM3UResponse(w, r, playlist, filename, "application/octet-stream")
}

func (s *Server) handleLiveRedirect(w http.ResponseWriter, r *http.Request) {
	// Xtream-compatible path has priority: /live/{username}/{password}/{stream_id}.{ext}
	xtreamUser, xtreamPass, xtreamStreamID := extractXtreamCredentialsAndStreamIDFromLivePath(r.URL.Path)
	if xtreamUser != "" && xtreamPass != "" && xtreamStreamID != "" {
		ip := clientIP(r)
		line, geo, _, err := s.getOrValidateXtreamLine(r.Context(), xtreamUser, xtreamPass, ip, "", r.UserAgent(), "playback:xtream-live-path")
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !line.RestreamProfile {
			if err := s.enforceGatewayPolicyOnMain(r.Context(), ip, r.URL.Path, r.Method, r.UserAgent()); err != nil {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		if tpl, ok := s.resolveInfoChannelTemplateForLineStream(r.Context(), line, xtreamStreamID); ok {
			if err := s.serveInfoChannelPlayback(w, r, line, tpl); err != nil {
				log.Printf("info channel playback failed line_id=%d stream_id=%s source=xtream_live_path err=%v", line.ID, xtreamStreamID, err)
				http.Error(w, "info channel unavailable", http.StatusServiceUnavailable)
			}
			return
		}
		targets, err := s.getActiveDeliveryTargetsCached(r.Context())
		if err != nil || len(targets) == 0 {
			http.Error(w, "stream route unavailable", http.StatusServiceUnavailable)
			return
		}
		target := strings.TrimSpace(s.resolveLiveRedirectTargetFallback(r.Context(), line.ID, xtreamStreamID, targets, geo.Country, requestPlaybackScheme(r)))
		if target == "" {
			http.Error(w, "stream route unavailable", http.StatusServiceUnavailable)
			return
		}
		s.recordLineServedByPlaybackTarget(line.ID, target)
		s.prewarmLBLiveStream(target, xtreamStreamID)
		leasedToken, leaseErr := s.issueLeasePlaybackToken(r.Context(), jwt.MapClaims{}, line.ID, xtreamStreamID, target, ip, r.UserAgent())
		if leaseErr != nil || strings.TrimSpace(leasedToken) == "" {
			log.Printf("enduser reject: max connections line_id=%d stream_id=%s ip=%s err=%v source=xtream", line.ID, xtreamStreamID, ip, leaseErr)
			s.insertAuditEventAsync(nil, "ENDUSER_CONNECTION_LIMIT_REJECT", "line", fmt.Sprintf("%d", line.ID), ip, r.UserAgent(), map[string]any{
				"line_id":   line.ID,
				"stream_id": xtreamStreamID,
				"reason":    strings.TrimSpace(fmt.Sprintf("%v", leaseErr)),
				"source":    "xtream_live_path",
			})
			http.Error(w, "max connections reached", http.StatusTooManyRequests)
			return
		}
		redirectURL := target + "/live/" + leasedToken + "/" + xtreamStreamID + ".m3u8"
		ext := strings.ToLower(strings.TrimSpace(extractXtreamLivePathExtension(r.URL.Path)))
		if ext == "stream" || ext == "radio" || ext == "m3u8" {
			// .m3u8, .stream and .radio stay HLS.
		} else if ext == "" || ext == "ts" {
			redirectTS := target + "/live/" + leasedToken + "/" + xtreamStreamID + ".ts"
			s.insertAuditEventAsync(nil, "ENDUSER_STREAM_REDIRECT", "line", fmt.Sprintf("%d", line.ID), ip, r.UserAgent(), map[string]any{
				"line_id":      line.ID,
				"stream_id":    xtreamStreamID,
				"redirect_url": redirectTS,
				"source":       "xtream_live_path_ts_redirect_lb",
				"country":      geo.Country,
				"city":         geo.City,
				"isp":          geo.ISP,
				"asn":          geo.ASN,
			})
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, redirectTS, http.StatusFound)
			return
		}
		if mediaExt := normalizeDirectMediaExt(ext); mediaExt != "" {
			redirectURL = target + "/live/" + leasedToken + "/" + xtreamStreamID + mediaExt
		}
		s.insertAuditEventAsync(nil, "ENDUSER_STREAM_REDIRECT", "line", fmt.Sprintf("%d", line.ID), ip, r.UserAgent(), map[string]any{
			"line_id":      line.ID,
			"stream_id":    xtreamStreamID,
			"redirect_url": redirectURL,
			"source":       "xtream_live_path",
			"country":      geo.Country,
			"city":         geo.City,
			"isp":          geo.ISP,
			"asn":          geo.ASN,
		})
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, redirectURL, http.StatusFound)
		return
	}

	token, streamID := extractJWTAndStreamIDFromLivePath(r.URL.Path)
	if token == "" {
		token = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	if token == "" {
		token = strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}
	if token == "" {
		http.Error(w, "missing playback token", http.StatusUnauthorized)
		return
	}
	claims, err := security.ValidatePlaybackJWT(token, s.cfg.JWTSignKey)
	if err != nil {
		// Keep long-running playback resilient: if JWT is expired but this
		// device/session already has an active lease, allow redirect flow.
		if errors.Is(err, jwt.ErrTokenExpired) && s.playbackAuthz != nil {
			expiredClaims, parseErr := parsePlaybackJWTAllowExpired(token, s.cfg.JWTSignKey)
			if parseErr != nil {
				http.Error(w, "invalid playback token", http.StatusUnauthorized)
				return
			}
			active, activeErr := s.playbackAuthz.HasActiveSession(r.Context(), expiredClaims, token, clientIP(r), r.UserAgent())
			if activeErr == nil && active {
				claims = expiredClaims
			} else {
				http.Error(w, "playback token expired", http.StatusUnauthorized)
				return
			}
		} else {
			http.Error(w, "invalid playback token", http.StatusUnauthorized)
			return
		}
	}
	claimStream, _ := claims["stream_id"].(string)
	claimStream = strings.TrimSpace(claimStream)
	if streamID == "" {
		streamID = claimStream
	}
	if streamID == "" || claimStream == "" || claimStream != streamID {
		http.Error(w, "invalid stream token claims", http.StatusForbidden)
		return
	}
	lineID, ok := int64Claim(claims, "line_id")
	if !ok || lineID <= 0 {
		http.Error(w, "invalid stream token claims", http.StatusForbidden)
		return
	}
	ip := clientIP(r)
	lineForPolicy, lineForPolicyErr := s.repo.GetLineByID(r.Context(), lineID)
	if lineForPolicyErr != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !lineForPolicy.RestreamProfile {
		if err := s.enforceGatewayPolicyOnMain(r.Context(), ip, r.URL.Path, r.Method, r.UserAgent()); err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}
	if err := s.enforceLivePlaybackPolicyForLine(r.Context(), lineID, streamID, ip, r.UserAgent()); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if ownerID, ok := infoChannelOwnerFromStreamID(streamID); ok && ownerID > 0 {
		if line, lineErr := s.repo.GetLineByID(r.Context(), lineID); lineErr == nil {
			if tpl, matched := s.resolveInfoChannelTemplateForLineStream(r.Context(), line, streamID); matched {
				if err := s.serveInfoChannelPlayback(w, r, line, tpl); err != nil {
					log.Printf("info channel playback failed line_id=%d stream_id=%s source=jwt_live_path err=%v", line.ID, streamID, err)
					http.Error(w, "info channel unavailable", http.StatusServiceUnavailable)
				}
				return
			}
		}
	}
	lbClaim, _ := claims["lb_id"].(string)
	lbBaseClaim, _ := claims["lb_base_url"].(string)
	geo := s.lookupGeoIPInfo(ip)
	playbackScheme := requestPlaybackScheme(r)
	target, resolveErr := s.resolveLiveRedirectTargetCached(r.Context(), streamID, strings.TrimSpace(lbClaim), geo.Country, playbackScheme)
	target = strings.TrimSpace(target)
	if resolveErr != nil || target == "" {
		// Backward fallback for older tokens when resolver cannot provide a target.
		target = strings.TrimSpace(lbBaseClaim)
	}
	target = s.coercePlaybackTargetScheme(r.Context(), target, playbackScheme)
	if target == "" {
		http.Error(w, "stream route unavailable", http.StatusServiceUnavailable)
		return
	}
	s.recordLineServedByPlaybackTarget(lineID, target)
	s.prewarmLBLiveStream(target, streamID)
	tokenForTarget := token
	if leasedToken, leaseErr := s.issueLeasePlaybackToken(r.Context(), claims, lineID, streamID, target, ip, r.UserAgent()); leaseErr == nil && strings.TrimSpace(leasedToken) != "" {
		tokenForTarget = leasedToken
	} else if leaseErr != nil {
		log.Printf("enduser reject: max connections line_id=%d stream_id=%s ip=%s err=%v", lineID, streamID, ip, leaseErr)
		s.insertAuditEventAsync(nil, "ENDUSER_CONNECTION_LIMIT_REJECT", "line", fmt.Sprintf("%d", lineID), ip, r.UserAgent(), map[string]any{
			"line_id":   lineID,
			"stream_id": streamID,
			"reason":    strings.TrimSpace(leaseErr.Error()),
		})
		http.Error(w, "max connections reached", http.StatusTooManyRequests)
		return
	}
	redirectURL := target + "/live/" + tokenForTarget + "/" + streamID + ".m3u8"
	tokenExt := strings.ToLower(strings.TrimSpace(extractJWTLivePathExtension(r.URL.Path)))
	if tokenExt == "stream" || tokenExt == "radio" || tokenExt == "m3u8" {
		// .m3u8, .stream and .radio stay HLS.
	} else if tokenExt == "" || tokenExt == "ts" {
		redirectTS := target + "/live/" + tokenForTarget + "/" + streamID + ".ts"
		s.insertAuditEventAsync(nil, "ENDUSER_STREAM_REDIRECT", "line", fmt.Sprintf("%d", lineID), ip, r.UserAgent(), map[string]any{
			"line_id":        lineID,
			"stream_id":      streamID,
			"redirect_url":   redirectTS,
			"redirect_lb_id": strings.TrimSpace(lbClaim),
			"redirect_base":  target,
			"source":         "jwt_live_path_ts_redirect_lb",
			"country":        geo.Country,
			"city":           geo.City,
			"isp":            geo.ISP,
			"asn":            geo.ASN,
		})
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, redirectTS, http.StatusFound)
		return
	}
	if mediaExt := normalizeDirectMediaExt(tokenExt); mediaExt != "" {
		redirectURL = target + "/live/" + tokenForTarget + "/" + streamID + mediaExt
	}
	s.insertAuditEventAsync(nil, "ENDUSER_STREAM_REDIRECT", "line", fmt.Sprintf("%d", lineID), ip, r.UserAgent(), map[string]any{
		"line_id":        lineID,
		"stream_id":      streamID,
		"redirect_url":   redirectURL,
		"redirect_lb_id": strings.TrimSpace(lbClaim),
		"redirect_base":  target,
		"source":         "jwt_live_path",
		"country":        geo.Country,
		"city":           geo.City,
		"isp":            geo.ISP,
		"asn":            geo.ASN,
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, redirectURL, http.StatusFound)
}

func (s *Server) prewarmLBLiveStream(target, streamID string) {
	target = strings.TrimRight(strings.TrimSpace(target), "/")
	streamID = strings.TrimSpace(streamID)
	token := strings.TrimSpace(s.cfg.InternalAPIToken)
	if target == "" || streamID == "" || token == "" {
		return
	}
	wakeURL := target + "/cluster-live/" + streamID + "/index.m3u8?internal_token=" + neturl.QueryEscape(token)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, wakeURL, nil)
		if err != nil {
			return
		}
		resp, err := (&http.Client{Timeout: 1500 * time.Millisecond}).Do(req)
		if resp != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 256))
			_ = resp.Body.Close()
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("lb on-demand prewarm failed stream_id=%s err=%v", streamID, err)
		}
	}()
}

func (s *Server) proxyHLSAsMPEGTS(w http.ResponseWriter, r *http.Request, manifestURL string) error {
	manifestURL = strings.TrimSpace(manifestURL)
	if manifestURL == "" {
		return fmt.Errorf("missing manifest URL")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", "0")
		if r.ProtoMajor == 1 {
			w.Header().Set("Connection", "keep-alive")
		}
		w.WriteHeader(http.StatusOK)
		return nil
	}
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	client := &http.Client{Timeout: 15 * time.Second}
	currentManifestURL := manifestURL
	lastSequence := int64(-1)
	for {
		select {
		case <-r.Context().Done():
			return r.Context().Err()
		default:
		}
		playlist, err := fetchHLSPlaylist(r.Context(), client, currentManifestURL, r.UserAgent())
		if err != nil {
			return err
		}
		if strings.TrimSpace(playlist.VariantManifestURL) != "" {
			currentManifestURL = playlist.VariantManifestURL
			continue
		}
		if len(playlist.Segments) == 0 {
			time.Sleep(700 * time.Millisecond)
			continue
		}
		if playlist.MediaSequence > lastSequence+1 {
			lastSequence = playlist.MediaSequence - 1
		}
		streamedAny := false
		for idx, segmentURL := range playlist.Segments {
			seq := playlist.MediaSequence + int64(idx)
			if seq <= lastSequence {
				continue
			}
			if err := streamSingleHLSSegment(r.Context(), client, w, segmentURL, r.UserAgent()); err != nil {
				return err
			}
			lastSequence = seq
			streamedAny = true
			if flusher != nil {
				flusher.Flush()
			}
		}
		sleepFor := 700 * time.Millisecond
		if playlist.TargetDurationSec > 0 {
			sleepFor = time.Duration(float64(playlist.TargetDurationSec) * 0.45 * float64(time.Second))
			if sleepFor < 500*time.Millisecond {
				sleepFor = 500 * time.Millisecond
			}
			if sleepFor > 3*time.Second {
				sleepFor = 3 * time.Second
			}
		} else if streamedAny {
			sleepFor = 500 * time.Millisecond
		}
		select {
		case <-r.Context().Done():
			return r.Context().Err()
		case <-time.After(sleepFor):
		}
	}
}

type hlsPlaylist struct {
	Segments           []string
	MediaSequence      int64
	TargetDurationSec  float64
	VariantManifestURL string
}

func fetchHLSPlaylist(ctx context.Context, client *http.Client, manifestURL string, userAgent string) (hlsPlaylist, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return hlsPlaylist{}, err
	}
	if strings.TrimSpace(userAgent) != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	req.Header.Set("Accept", "*/*")
	resp, err := client.Do(req)
	if err != nil {
		return hlsPlaylist{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return hlsPlaylist{}, fmt.Errorf("manifest status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return hlsPlaylist{}, err
	}
	return parseHLSPlaylist(manifestURL, string(body))
}

func parseHLSPlaylist(manifestURL string, body string) (hlsPlaylist, error) {
	base, err := neturl.Parse(strings.TrimSpace(manifestURL))
	if err != nil {
		return hlsPlaylist{}, err
	}
	playlist := hlsPlaylist{
		Segments:      make([]string, 0),
		MediaSequence: 0,
	}
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	nextLineIsVariantURI := false
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:") {
			value := strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"))
			if n, convErr := strconv.ParseInt(value, 10, 64); convErr == nil {
				playlist.MediaSequence = n
			}
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-TARGETDURATION:") {
			value := strings.TrimSpace(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:"))
			if n, convErr := strconv.ParseFloat(value, 64); convErr == nil && n > 0 {
				playlist.TargetDurationSec = n
			}
			continue
		}
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			nextLineIsVariantURI = true
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		ref, parseErr := neturl.Parse(line)
		if parseErr != nil {
			continue
		}
		abs := base.ResolveReference(ref).String()
		if nextLineIsVariantURI {
			playlist.VariantManifestURL = abs
			return playlist, nil
		}
		playlist.Segments = append(playlist.Segments, abs)
	}
	if len(playlist.Segments) == 0 {
		return playlist, fmt.Errorf("empty media playlist")
	}
	return playlist, nil
}

func streamSingleHLSSegment(ctx context.Context, client *http.Client, w http.ResponseWriter, segmentURL string, userAgent string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, segmentURL, nil)
	if err != nil {
		return err
	}
	if strings.TrimSpace(userAgent) != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	req.Header.Set("Accept", "*/*")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("segment status %d", resp.StatusCode)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

func (s *Server) handleMovieRedirect(w http.ResponseWriter, r *http.Request) {
	// Xtream username/password must win over the JWT shape check. A username
	// with two dots, such as Coco.Santander.Pers, otherwise looks like a token
	// and movie playback returns 503 before credentials are read.
	if xtreamMediaPathHasPriority(r.URL.Path, "movie") {
		s.handleXtreamMediaRedirectByPath(w, r, "movie", "playback:xtream-movie-path")
		return
	}
	if token, streamID, _ := extractJWTAndStreamIDFromPrefixedMediaPath(r.URL.Path, "movie"); token != "" && streamID != "" {
		if s.redirectJWTMediaTokenPath(w, r, token, streamID, "movie") {
			return
		}
		http.Error(w, "stream route unavailable", http.StatusServiceUnavailable)
		return
	}
	s.handleXtreamMediaRedirectByPath(w, r, "movie", "playback:xtream-movie-path")
}

func (s *Server) handleSeriesRedirect(w http.ResponseWriter, r *http.Request) {
	if xtreamMediaPathHasPriority(r.URL.Path, "series") {
		s.handleXtreamMediaRedirectByPath(w, r, "series", "playback:xtream-series-path")
		return
	}
	if token, streamID, _ := extractJWTAndStreamIDFromPrefixedMediaPath(r.URL.Path, "series"); token != "" && streamID != "" {
		if s.redirectJWTMediaTokenPath(w, r, token, streamID, "series") {
			return
		}
		http.Error(w, "stream route unavailable", http.StatusServiceUnavailable)
		return
	}
	s.handleXtreamMediaRedirectByPath(w, r, "series", "playback:xtream-series-path")
}

// xtreamMediaPathHasPriority keeps /movie/user/pass/123.mp4 on the credential
// path. JWT marker paths such as /movie/{jwt}/{id}/film stay on the token path
// because the last segment is not a numeric stream id.
func xtreamMediaPathHasPriority(path string, prefix string) bool {
	username, password, streamID := extractXtreamCredentialsAndStreamIDFromPath(path, prefix)
	if username == "" || password == "" || streamID == "" {
		return false
	}
	for _, ch := range streamID {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func (s *Server) redirectJWTMediaTokenPath(w http.ResponseWriter, r *http.Request, token string, streamID string, pathPrefix string) bool {
	token = strings.TrimSpace(token)
	streamID = strings.TrimSpace(streamID)
	pathPrefix = strings.Trim(strings.ToLower(strings.TrimSpace(pathPrefix)), "/")
	if token == "" || streamID == "" || pathPrefix == "" {
		return false
	}
	claims, err := security.ValidatePlaybackJWT(token, s.cfg.JWTSignKey)
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) && s.playbackAuthz != nil {
			expiredClaims, parseErr := parsePlaybackJWTAllowExpired(token, s.cfg.JWTSignKey)
			if parseErr != nil {
				return false
			}
			active, activeErr := s.playbackAuthz.HasActiveSession(r.Context(), expiredClaims, token, clientIP(r), r.UserAgent())
			if activeErr != nil || !active {
				return false
			}
			claims = expiredClaims
		} else {
			return false
		}
	}
	claimStream, _ := claims["stream_id"].(string)
	claimStream = strings.TrimSpace(claimStream)
	if claimStream == "" || claimStream != streamID {
		return false
	}
	lineID, ok := int64Claim(claims, "line_id")
	if !ok || lineID <= 0 {
		return false
	}
	if pathPrefix == "movie" || pathPrefix == "series" {
		// Keep presence/online status fresh for VOD/SERIES sessions without
		// switching to short-lived lease JWTs that may interrupt playback start.
		maxConn := 1
		if claimMax, ok := int64Claim(claims, "max_connections"); ok && claimMax > 0 {
			maxConn = int(claimMax)
		}
		s.touchPlaybackPresenceSession(r.Context(), claims, lineID, streamID, maxConn, clientIP(r), r.UserAgent(), pathPrefix)
	}
	lbClaim, _ := claims["lb_id"].(string)
	lbBaseClaim, _ := claims["lb_base_url"].(string)
	playbackScheme := requestPlaybackScheme(r)
	target := ""
	// Keep movie/series pinned to the LB encoded in the token because direct
	// sources are LB-local; live resolver may pick a different node and return 404.
	if pathPrefix == "movie" || pathPrefix == "series" {
		target = strings.TrimSpace(lbBaseClaim)
	}
	if target == "" {
		geo := s.lookupGeoIPInfo(clientIP(r))
		resolved, resolveErr := s.resolveLiveRedirectTargetCached(r.Context(), streamID, strings.TrimSpace(lbClaim), geo.Country, playbackScheme)
		target = strings.TrimSpace(resolved)
		if resolveErr != nil || target == "" {
			target = strings.TrimSpace(lbBaseClaim)
		}
	}
	target = s.coercePlaybackTargetScheme(r.Context(), target, playbackScheme)
	if target == "" {
		return false
	}
	s.recordLineServedByPlaybackTarget(lineID, target)
	tokenForTarget := token
	// Movie/series keep the long VOD TTL. The LB token must carry the MAIN
	// session_id so refresh finds the slot already opened here.
	if pathPrefix == "movie" || pathPrefix == "series" {
		vodToken, vodErr := s.issueVODPlaybackToken(r.Context(), claims, lineID, streamID, target, clientIP(r), r.UserAgent())
		if vodErr != nil {
			reason := strings.TrimSpace(vodErr.Error())
			if reason == "max connections reached" || reason == "max_connections" {
				http.Error(w, "max connections reached", http.StatusTooManyRequests)
				return true
			}
			return false
		}
		if strings.TrimSpace(vodToken) != "" {
			tokenForTarget = vodToken
		}
	} else if leasedToken, leaseErr := s.issueLeasePlaybackToken(r.Context(), claims, lineID, streamID, target, clientIP(r), r.UserAgent()); leaseErr == nil && strings.TrimSpace(leasedToken) != "" {
		tokenForTarget = leasedToken
	} else if leaseErr != nil {
		return false
	}
	redirectURL := strings.TrimRight(target, "/") + "/" + pathPrefix + "/" + tokenForTarget + "/" + streamID
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, redirectURL, http.StatusFound)
	return true
}

func (s *Server) handleXtreamMediaRedirectByPath(w http.ResponseWriter, r *http.Request, prefix string, auditSource string) {
	username, password, streamID := extractXtreamCredentialsAndStreamIDFromPath(r.URL.Path, prefix)
	if username == "" || password == "" || streamID == "" {
		http.Error(w, "missing media credentials", http.StatusUnauthorized)
		return
	}
	ip := clientIP(r)
	line, geo, _, err := s.getOrValidateXtreamLine(r.Context(), username, password, ip, "", r.UserAgent(), auditSource)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if prefix == "movie" || prefix == "series" {
		// Best-effort session touch so panel online/offline reflects active VOD watch.
		s.touchPlaybackPresenceSession(r.Context(), nil, line.ID, streamID, line.MaxConnections, ip, r.UserAgent(), prefix)
	}
	targets, err := s.getActiveDeliveryTargetsCached(r.Context())
	if err != nil || len(targets) == 0 {
		http.Error(w, "stream route unavailable", http.StatusServiceUnavailable)
		return
	}
	playURL, err := s.buildPlaybackURL(r.Context(), line, streamID, targets, r.UserAgent())
	if err != nil {
		http.Error(w, "stream route unavailable", http.StatusServiceUnavailable)
		return
	}
	if sid, convErr := strconv.ParseInt(strings.TrimSpace(streamID), 10, 64); convErr == nil && sid > 0 {
		if prefix == "movie" || prefix == "series" {
			if directURL, directErr := s.buildTokenizedDirectMediaURL(r.Context(), line, sid, prefix, targets, r.UserAgent(), ""); directErr == nil && strings.TrimSpace(directURL) != "" {
				playURL = directURL
			}
		}
	}
	scheme := requestPlaybackScheme(r)
	playURL = rewritePlaylistURLWithPublicBase(playURL, s.buildPublicBaseURLWithOwnerScheme(r, line.OwnerResellerID, scheme))
	playURL = s.coercePlaybackTargetScheme(r.Context(), playURL, scheme)
	s.insertAuditEventAsync(nil, "ENDUSER_STREAM_REDIRECT", "line", fmt.Sprintf("%d", line.ID), ip, r.UserAgent(), map[string]any{
		"line_id":      line.ID,
		"stream_id":    streamID,
		"redirect_url": playURL,
		"source":       auditSource,
		"country":      geo.Country,
		"city":         geo.City,
		"isp":          geo.ISP,
		"asn":          geo.ASN,
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, playURL, http.StatusFound)
}

func (s *Server) touchPlaybackPresenceSession(ctx context.Context, claims jwt.MapClaims, lineID int64, streamID string, maxConnections int, clientIPAddr string, userAgent string, mediaType string) {
	if lineID <= 0 || strings.TrimSpace(streamID) == "" {
		return
	}
	if !s.cfg.SessionManagerEnabled || s.sessionClient == nil || !s.sessionClient.Enabled() {
		return
	}
	if maxConnections <= 0 {
		maxConnections = 1
	}
	timeoutSettings := s.currentUserTimeoutSettingsState(ctx)
	ttl := time.Duration(timeoutSettings.IdleTimeoutSec) * time.Second
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	normalizedMediaType := strings.ToLower(strings.TrimSpace(mediaType))
	if (normalizedMediaType == "movie" || normalizedMediaType == "series") && timeoutSettings.VodPresenceGraceSec > 0 {
		vodTTL := time.Duration(timeoutSettings.VodPresenceGraceSec) * time.Second
		if vodTTL > ttl {
			ttl = vodTTL
		}
	}
	sessionID := s.buildMainSessionID(lineID, clientIPAddr, userAgent, claims)
	cctx, cancel := context.WithTimeout(ctx, time.Duration(s.cfg.SessionManagerTimeoutMS)*time.Millisecond)
	defer cancel()
	_, _ = s.sessionClient.OpenOrRefresh(cctx, sessionmanager.OpenOrRefreshInput{
		LineID:          lineID,
		StreamID:        strings.TrimSpace(streamID),
		SessionID:       sessionID,
		ClientIP:        strings.TrimSpace(clientIPAddr),
		UserAgent:       strings.TrimSpace(userAgent),
		LBID:            "",
		MaxConnections:  maxConnections,
		TTL:             ttl,
		AbsoluteTimeout: time.Duration(timeoutSettings.AbsoluteTimeoutMin) * time.Minute,
		KickoutBlock:    time.Duration(timeoutSettings.KickoutBlockSec) * time.Second,
	})
}

func vodMetaDirectPlaybackEnabled(rawNotes string) bool {
	input := strings.TrimSpace(rawNotes)
	if input == "" {
		return true
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(input), &meta); err != nil {
		return true
	}
	profileID := strings.TrimSpace(fmt.Sprintf("%v", meta["transcoding_profile"]))
	if profileID != "" && !strings.EqualFold(profileID, "Transcoding Disabled") {
		return false
	}
	if v, ok := meta["direct_source"]; ok {
		switch t := v.(type) {
		case bool:
			return t
		case string:
			normalized := strings.ToLower(strings.TrimSpace(t))
			if normalized == "false" || normalized == "0" || normalized == "no" {
				return false
			}
		}
	}
	return true
}

const (
	playlistURLModeXtreamTS  = "xtream_ts"
	playlistURLModeXtreamHLS = "xtream_hls"
)

type playlistRenderOptions struct {
	EPGURL         string
	URLMode        string
	PublicBaseURL  string
	XtreamUsername string
	XtreamPassword string
	UserAgent      string
}

func playlistCompatModeFromRequest(r *http.Request) string {
	if r == nil || r.URL == nil {
		return ""
	}
	path := strings.TrimSpace(strings.ToLower(r.URL.Path))
	compat := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("compat")))
	output := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("output")))
	if compat == "xtream_hls" || compat == "hls" || output == "m3u8" || output == "hls" {
		return playlistURLModeXtreamHLS
	}
	if path == "/get_xtream.php" || compat == "xtream_raw" || compat == "xtream_ts" || output == "ts" || output == "mpegts" {
		return playlistURLModeXtreamTS
	}
	return ""
}

func (s *Server) renderLinePlaylistM3U(ctx context.Context, line storage.Line, opts playlistRenderOptions) (string, error) {
	streams, err := s.repo.ListLinePlayableStreams(ctx, line.ID)
	if err != nil {
		return "", fmt.Errorf("failed to read line streams")
	}
	streams = s.appendInfoChannelStreamForLine(ctx, line, streams)
	bouquets, err := s.repo.ListBouquets(ctx, false, "")
	if err != nil {
		return "", fmt.Errorf("failed to read bouquets")
	}
	bouquetNameByID := make(map[int64]string, len(bouquets))
	bouquetTypeByID := make(map[int64]string, len(bouquets))
	bouquetOrder := make(map[int64]int, len(bouquets))
	for _, b := range bouquets {
		name := strings.TrimSpace(b.Name)
		if name == "" {
			name = "Ungrouped"
		}
		bouquetNameByID[b.ID] = name
		bouquetTypeByID[b.ID] = normalizeContentType(b.ContentType)
		bouquetOrder[b.ID] = len(bouquetOrder) + 1
	}
	// Keep M3U ordering deterministic and aligned with Xtream `get_live_streams`.
	sort.SliceStable(streams, func(i, j int) bool {
		iIsInfo := false
		jIsInfo := false
		if _, ok := infoChannelOwnerFromStreamID(strconv.FormatInt(streams[i].ID, 10)); ok {
			iIsInfo = true
		}
		if _, ok := infoChannelOwnerFromStreamID(strconv.FormatInt(streams[j].ID, 10)); ok {
			jIsInfo = true
		}
		if iIsInfo != jIsInfo {
			return iIsInfo
		}
		iOrder := bouquetOrder[streams[i].BouquetID]
		jOrder := bouquetOrder[streams[j].BouquetID]
		if iOrder == 0 {
			iOrder = 1_000_000
		}
		if jOrder == 0 {
			jOrder = 1_000_000
		}
		if iOrder != jOrder {
			return iOrder < jOrder
		}
		if streams[i].BouquetID != streams[j].BouquetID {
			return streams[i].BouquetID < streams[j].BouquetID
		}
		if streams[i].ListOrder != streams[j].ListOrder {
			return streams[i].ListOrder < streams[j].ListOrder
		}
		return streams[i].ID < streams[j].ID
	})
	targets, err := s.getActiveDeliveryTargetsCached(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to resolve delivery targets")
	}
	builder := strings.Builder{}
	if strings.TrimSpace(opts.EPGURL) != "" {
		safeEPGURL := sanitizeM3UAttr(opts.EPGURL)
		builder.WriteString(fmt.Sprintf("#EXTM3U tvg-url=\"%s\" url-tvg=\"%s\" x-tvg-url=\"%s\"\n", safeEPGURL, safeEPGURL, safeEPGURL))
	} else {
		builder.WriteString("#EXTM3U\n")
	}
	buildURLByType := func(streamType string, streamID int64) (string, error) {
		idStr := strconv.FormatInt(streamID, 10)
		normType := normalizeContentType(streamType)
		if normType == "vod" || normType == "movie" || normType == "series" {
			if (opts.URLMode == playlistURLModeXtreamTS || opts.URLMode == playlistURLModeXtreamHLS) &&
				strings.TrimSpace(opts.PublicBaseURL) != "" &&
				strings.TrimSpace(opts.XtreamUsername) != "" &&
				strings.TrimSpace(opts.XtreamPassword) != "" {
				base := strings.TrimRight(strings.TrimSpace(opts.PublicBaseURL), "/")
				username := neturl.PathEscape(strings.TrimSpace(opts.XtreamUsername))
				password := neturl.PathEscape(strings.TrimSpace(opts.XtreamPassword))
				if normType == "series" {
					return fmt.Sprintf("%s/series/%s/%s/%s", base, username, password, idStr), nil
				}
				return fmt.Sprintf("%s/movie/%s/%s/%s", base, username, password, idStr), nil
			}
			return s.buildTokenizedDirectMediaURL(ctx, line, streamID, normType, targets, opts.UserAgent, opts.PublicBaseURL)
		}
		if (opts.URLMode == playlistURLModeXtreamTS || opts.URLMode == playlistURLModeXtreamHLS) &&
			strings.TrimSpace(opts.PublicBaseURL) != "" &&
			strings.TrimSpace(opts.XtreamUsername) != "" &&
			strings.TrimSpace(opts.XtreamPassword) != "" {
			base := strings.TrimRight(strings.TrimSpace(opts.PublicBaseURL), "/")
			username := neturl.PathEscape(strings.TrimSpace(opts.XtreamUsername))
			password := neturl.PathEscape(strings.TrimSpace(opts.XtreamPassword))
			if opts.URLMode == playlistURLModeXtreamHLS {
				return fmt.Sprintf("%s/live/%s/%s/%s.m3u8", base, username, password, idStr), nil
			}
			return fmt.Sprintf("%s/live/%s/%s/%s", base, username, password, idStr), nil
		}
		url, err := s.buildPlaybackURL(ctx, line, idStr, targets, opts.UserAgent)
		if err != nil {
			return "", err
		}
		url = playlistJWTLiveRootURL(url)
		url = rewritePlaylistURLWithPublicBase(url, opts.PublicBaseURL)
		return url, nil
	}
	for _, stream := range streams {
		streamID := strconv.FormatInt(stream.ID, 10)
		if ownerID, isInfoChannel := infoChannelOwnerFromStreamID(streamID); isInfoChannel {
			if iconURL := infoChannelLogoPublicURL(strings.TrimSpace(opts.PublicBaseURL), ownerID, stream.LogoURL); strings.TrimSpace(iconURL) != "" {
				stream.LogoURL = iconURL
			}
		}
		epgID := strings.TrimSpace(stream.EPGID)
		logo := strings.TrimSpace(stream.LogoURL)
		name := strings.TrimSpace(stream.Name)
		if name == "" {
			name = "Channel " + streamID
		}
		bouquetType := strings.TrimSpace(bouquetTypeByID[stream.BouquetID])
		streamType := strings.ToLower(strings.TrimSpace(stream.Type))
		effectiveType := normalizeContentType(streamType)
		if effectiveType == "" {
			effectiveType = normalizeContentType(bouquetType)
		}
		if effectiveType == "" {
			effectiveType = "live"
		}
		groupTitle := strings.TrimSpace(bouquetNameByID[stream.BouquetID])
		extraAttrs := make([]string, 0, 2)
		isRadio := effectiveType == "radio"
		if isRadio {
			if groupTitle == "" || strings.EqualFold(groupTitle, "Ungrouped") {
				groupTitle = "Radio"
			}
			extraAttrs = append(extraAttrs, `tvg-type="radio"`, `radio="true"`)
		}
		if groupTitle == "" {
			groupTitle = "Ungrouped"
		}
		isSeries := effectiveType == "series"
		if isSeries {
			if full, fullErr := s.repo.GetStreamByID(ctx, stream.ID); fullErr == nil {
				var meta map[string]any
				if strings.TrimSpace(full.Notes) != "" && json.Unmarshal([]byte(full.Notes), &meta) == nil {
					rawSeasons, _ := meta["seasons"].([]any)
					addedEpisodes := 0
					seenEpisodeIDs := map[int64]bool{}
					toInt := func(v any) int {
						switch t := v.(type) {
						case float64:
							return int(t)
						case int:
							return t
						case int64:
							return int(t)
						case json.Number:
							n, _ := t.Int64()
							return int(n)
						case string:
							n, _ := strconv.Atoi(strings.TrimSpace(t))
							return n
						default:
							return 0
						}
					}
					toStr := func(v any) string {
						return strings.TrimSpace(fmt.Sprintf("%v", v))
					}
					type seasonEpisodeRef struct {
						SeasonNo int
						Episode  map[string]any
					}
					sortedSeasonEpisodes := make([]seasonEpisodeRef, 0)
					for seasonIdx, seasonAny := range rawSeasons {
						seasonMap, ok := seasonAny.(map[string]any)
						if !ok {
							continue
						}
						seasonNo := toInt(seasonMap["season_number"])
						if seasonNo <= 0 {
							seasonNo = seasonIdx + 1
						}
						epsRaw, _ := seasonMap["episodes"].([]any)
						for epIdx, epAny := range epsRaw {
							epMap, ok := epAny.(map[string]any)
							if !ok {
								continue
							}
							episodeNo := toInt(epMap["episode_number"])
							if episodeNo <= 0 {
								episodeNo = epIdx + 1
							}
							epMap["episode_number"] = episodeNo
							episodeID := buildSeriesEpisodeVirtualID(stream.ID, seasonNo, episodeNo)
							if episodeID <= 0 || seenEpisodeIDs[episodeID] {
								continue
							}
							seenEpisodeIDs[episodeID] = true
							sortedSeasonEpisodes = append(sortedSeasonEpisodes, seasonEpisodeRef{
								SeasonNo: seasonNo,
								Episode:  epMap,
							})
						}
					}
					sort.SliceStable(sortedSeasonEpisodes, func(i, j int) bool {
						if sortedSeasonEpisodes[i].SeasonNo != sortedSeasonEpisodes[j].SeasonNo {
							return sortedSeasonEpisodes[i].SeasonNo < sortedSeasonEpisodes[j].SeasonNo
						}
						left := toInt(sortedSeasonEpisodes[i].Episode["episode_number"])
						right := toInt(sortedSeasonEpisodes[j].Episode["episode_number"])
						return left < right
					})
					for _, ref := range sortedSeasonEpisodes {
						seasonNo := ref.SeasonNo
						epMap := ref.Episode
						episodeNo := toInt(epMap["episode_number"])
						episodeID := buildSeriesEpisodeVirtualID(stream.ID, seasonNo, episodeNo)
						if episodeID <= 0 {
							continue
						}
						episodeName := fmt.Sprintf("%s S%02dE%02d", name, seasonNo, episodeNo)
						if title := toStr(epMap["title"]); title != "" {
							compact := strings.TrimSpace(fmt.Sprintf("S%02dE%02d", seasonNo, episodeNo))
							if !strings.Contains(strings.ToUpper(title), strings.ToUpper(compact)) {
								episodeName = episodeName + " - " + title
							}
						}
						url, urlErr := buildURLByType("series", episodeID)
						if urlErr != nil {
							continue
						}
						attrs := []string{
							fmt.Sprintf(`tvg-id="%s"`, sanitizeM3UAttr(epgID)),
							fmt.Sprintf(`tvg-name="%s"`, sanitizeM3UAttr(episodeName)),
							fmt.Sprintf(`tvg-logo="%s"`, sanitizeM3UAttr(logo)),
							fmt.Sprintf(`group-title="%s"`, sanitizeM3UAttr(groupTitle)),
						}
						builder.WriteString("#EXTINF:-1 " + strings.Join(attrs, " ") + "," + sanitizeM3UTitle(episodeName) + "\n")
						builder.WriteString(url + "\n")
						addedEpisodes++
					}
					if addedEpisodes > 0 {
						continue
					}
				}
			}
		}
		url, err := buildURLByType(effectiveType, stream.ID)
		if err != nil {
			continue
		}
		attrs := []string{
			fmt.Sprintf(`tvg-id="%s"`, sanitizeM3UAttr(epgID)),
			fmt.Sprintf(`tvg-name="%s"`, sanitizeM3UAttr(name)),
			fmt.Sprintf(`tvg-logo="%s"`, sanitizeM3UAttr(logo)),
			fmt.Sprintf(`group-title="%s"`, sanitizeM3UAttr(groupTitle)),
		}
		attrs = append(attrs, extraAttrs...)
		builder.WriteString("#EXTINF:-1 " + strings.Join(attrs, " ") + "," + sanitizeM3UTitle(name) + "\n")
		builder.WriteString(url + "\n")
	}
	return normalizeM3ULineEndingsCRLF(builder.String()), nil
}

func normalizeM3ULineEndingsCRLF(content string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	return strings.ReplaceAll(normalized, "\n", "\r\n")
}

func writeInlineM3UResponse(w http.ResponseWriter, r *http.Request, playlist string, filename string, contentType string) {
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	if strings.TrimSpace(filename) != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=\"%s\"", filename))
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", "0")
		if r.ProtoMajor == 1 {
			w.Header().Set("Connection", "keep-alive")
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(playlist))
}

func (s *Server) buildPlaylistPlaybackURL(ctx context.Context, line storage.Line, stream storage.PlayableStream, targets []storage.DeliveryTarget, opts playlistRenderOptions) (string, error) {
	streamID := strconv.FormatInt(stream.ID, 10)
	streamType := normalizeContentType(stream.Type)
	if streamType == "vod" || streamType == "movie" || streamType == "series" {
		if (opts.URLMode == playlistURLModeXtreamTS || opts.URLMode == playlistURLModeXtreamHLS) &&
			strings.TrimSpace(opts.PublicBaseURL) != "" &&
			strings.TrimSpace(opts.XtreamUsername) != "" &&
			strings.TrimSpace(opts.XtreamPassword) != "" {
			base := strings.TrimRight(strings.TrimSpace(opts.PublicBaseURL), "/")
			username := neturl.PathEscape(strings.TrimSpace(opts.XtreamUsername))
			password := neturl.PathEscape(strings.TrimSpace(opts.XtreamPassword))
			if streamType == "series" {
				return fmt.Sprintf("%s/series/%s/%s/%s", base, username, password, streamID), nil
			}
			return fmt.Sprintf("%s/movie/%s/%s/%s", base, username, password, streamID), nil
		}
		return s.buildTokenizedDirectMediaURL(ctx, line, stream.ID, streamType, targets, opts.UserAgent, opts.PublicBaseURL)
	}
	if (opts.URLMode == playlistURLModeXtreamTS || opts.URLMode == playlistURLModeXtreamHLS) &&
		strings.TrimSpace(opts.PublicBaseURL) != "" &&
		strings.TrimSpace(opts.XtreamUsername) != "" &&
		strings.TrimSpace(opts.XtreamPassword) != "" {
		base := strings.TrimRight(strings.TrimSpace(opts.PublicBaseURL), "/")
		username := neturl.PathEscape(strings.TrimSpace(opts.XtreamUsername))
		password := neturl.PathEscape(strings.TrimSpace(opts.XtreamPassword))
		if opts.URLMode == playlistURLModeXtreamHLS {
			return fmt.Sprintf("%s/live/%s/%s/%s.m3u8", base, username, password, streamID), nil
		}
		return fmt.Sprintf("%s/live/%s/%s/%s", base, username, password, streamID), nil
	}
	url, err := s.buildPlaybackURL(ctx, line, streamID, targets, opts.UserAgent)
	if err != nil {
		return "", err
	}
	url = playlistJWTLiveRootURL(url)
	if _, isInfoChannel := infoChannelOwnerFromStreamID(streamID); isInfoChannel {
		url = strings.TrimSuffix(url, ".m3u8") + ".ts"
	}
	url = rewritePlaylistURLWithPublicBase(url, opts.PublicBaseURL)
	return url, nil
}

func rewritePlaylistURLWithPublicBase(raw string, publicBaseURL string) string {
	trimmedRaw := strings.TrimSpace(raw)
	trimmedBase := strings.TrimSpace(publicBaseURL)
	if trimmedRaw == "" || trimmedBase == "" {
		return raw
	}
	targetURL, err := neturl.Parse(trimmedRaw)
	if err != nil || targetURL == nil {
		return raw
	}
	baseURL, err := neturl.Parse(trimmedBase)
	if err != nil || baseURL == nil {
		return raw
	}
	if strings.TrimSpace(baseURL.Scheme) == "" || strings.TrimSpace(baseURL.Host) == "" {
		return raw
	}
	targetURL.Scheme = baseURL.Scheme
	targetURL.Host = baseURL.Host
	return targetURL.String()
}

func playlistTokenRootURL(raw string) string {
	u, err := neturl.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return raw
	}
	path := strings.TrimSpace(u.Path)
	if !strings.HasPrefix(path, "/live/") {
		return raw
	}
	rest := strings.TrimPrefix(path, "/live/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return raw
	}
	token := strings.TrimSpace(parts[0])
	streamPart := strings.TrimSpace(parts[1])
	if token == "" || streamPart == "" {
		return raw
	}
	u.Path = "/" + token + "/" + streamPart
	return u.String()
}

func playlistJWTLiveNamedURL(raw string, marker string) string {
	u, err := neturl.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return raw
	}
	path := strings.TrimSpace(u.Path)
	if !strings.HasPrefix(path, "/live/") {
		return raw
	}
	rest := strings.TrimPrefix(path, "/live/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return raw
	}
	token := strings.TrimSpace(parts[0])
	streamPart := strings.TrimSpace(parts[1])
	if token == "" || streamPart == "" {
		return raw
	}
	if dot := strings.LastIndex(streamPart, "."); dot > 0 {
		streamPart = strings.TrimSpace(streamPart[:dot])
	}
	if streamPart == "" {
		return raw
	}
	kind := strings.ToLower(strings.TrimSpace(marker))
	if kind == "" {
		kind = "stream"
	}
	u.Path = "/live/" + token + "/" + streamPart + "/" + kind
	return u.String()
}

func playlistJWTLiveRootURL(raw string) string {
	u, err := neturl.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return raw
	}
	path := strings.TrimSpace(u.Path)
	if !strings.HasPrefix(path, "/live/") {
		return raw
	}
	rest := strings.TrimPrefix(path, "/live/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return raw
	}
	token := strings.TrimSpace(parts[0])
	streamPart := strings.TrimSpace(parts[1])
	if token == "" || streamPart == "" {
		return raw
	}
	streamPart = strings.TrimSuffix(streamPart, ".m3u8")
	streamPart = strings.TrimSuffix(streamPart, ".ts")
	if streamPart == "" {
		return raw
	}
	u.Path = "/live/" + token + "/" + streamPart
	return u.String()
}

func playlistJWTLiveTSURL(raw string) string {
	u, err := neturl.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return raw
	}
	path := strings.TrimSpace(u.Path)
	if !strings.HasPrefix(path, "/live/") {
		return raw
	}
	rest := strings.TrimPrefix(path, "/live/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return raw
	}
	token := strings.TrimSpace(parts[0])
	streamPart := strings.TrimSpace(parts[1])
	if token == "" || streamPart == "" {
		return raw
	}
	streamPart = strings.TrimSuffix(streamPart, ".m3u8")
	streamPart = strings.TrimSuffix(streamPart, ".ts")
	if streamPart == "" {
		return raw
	}
	u.Path = "/live/" + token + "/" + streamPart + ".ts"
	return u.String()
}

func playlistJWTLiveAssetURL(raw string, assetExt string) string {
	return playlistJWTPrefixedAssetURL(raw, "live", assetExt)
}

func playlistJWTPrefixedRootURL(raw string, pathPrefix string) string {
	u, err := neturl.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return raw
	}
	path := strings.TrimSpace(u.Path)
	prefix := strings.Trim(strings.TrimSpace(pathPrefix), "/")
	if prefix == "" {
		prefix = "movie"
	}
	prefixPath := "/" + prefix + "/"
	if !strings.HasPrefix(path, prefixPath) {
		return raw
	}
	rest := strings.TrimPrefix(path, prefixPath)
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return raw
	}
	token := strings.TrimSpace(parts[0])
	streamPart := strings.TrimSpace(parts[1])
	if token == "" || streamPart == "" {
		return raw
	}
	if dot := strings.LastIndex(streamPart, "."); dot > 0 {
		streamPart = strings.TrimSpace(streamPart[:dot])
	}
	if streamPart == "" {
		return raw
	}
	u.Path = prefixPath + token + "/" + streamPart
	return u.String()
}

func playlistJWTPrefixedAssetURL(raw string, pathPrefix string, assetExt string) string {
	u, err := neturl.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return raw
	}
	path := strings.TrimSpace(u.Path)
	prefix := strings.Trim(strings.TrimSpace(pathPrefix), "/")
	if prefix == "" {
		prefix = "live"
	}
	prefixPath := "/" + prefix + "/"
	if !strings.HasPrefix(path, prefixPath) {
		return raw
	}
	rest := strings.TrimPrefix(path, prefixPath)
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return raw
	}
	token := strings.TrimSpace(parts[0])
	streamPart := strings.TrimSpace(parts[1])
	if token == "" || streamPart == "" {
		return raw
	}
	if dot := strings.LastIndex(streamPart, "."); dot > 0 {
		streamPart = strings.TrimSpace(streamPart[:dot])
	}
	if streamPart == "" {
		return raw
	}
	normalized := normalizeDirectMediaExt(assetExt)
	if normalized == "" {
		normalized = ".mp4"
	}
	u.Path = prefixPath + token + "/" + streamPart + normalized
	return u.String()
}

func normalizeDirectMediaExt(ext string) string {
	e := strings.ToLower(strings.TrimSpace(ext))
	if e == "" {
		return ""
	}
	if !strings.HasPrefix(e, ".") {
		e = "." + e
	}
	switch e {
	case ".mp4", ".mkv", ".avi", ".mpg", ".mpeg", ".mov", ".m4v", ".webm":
		return e
	default:
		return ""
	}
}

func extractDirectMediaExtFromSourceURL(raw string) string {
	candidate := strings.TrimSpace(raw)
	if candidate == "" {
		return ""
	}
	if parsed, err := neturl.Parse(candidate); err == nil && parsed != nil && strings.TrimSpace(parsed.Path) != "" {
		candidate = parsed.Path
	}
	return normalizeDirectMediaExt(filepath.Ext(strings.TrimSpace(candidate)))
}

func (s *Server) resolveStreamDirectMediaExt(ctx context.Context, streamID int64, streamType string) string {
	canonicalID := streamID
	if normalizeContentType(streamType) == "series" {
		if seriesID, _, _, ok := parseSeriesEpisodeVirtualID(streamID); ok && seriesID > 0 {
			canonicalID = seriesID
		}
	}
	if canonicalID > 0 {
		if sources, err := s.repo.ListStreamSources(ctx, canonicalID); err == nil {
			for _, src := range sources {
				if ext := extractDirectMediaExtFromSourceURL(src.SourceURL); ext != "" {
					return ext
				}
			}
		}
	}
	return ".mp4"
}

func (s *Server) buildTokenizedDirectMediaURL(ctx context.Context, line storage.Line, streamID int64, streamType string, targets []storage.DeliveryTarget, userAgent string, publicBaseURL string) (string, error) {
	normType := normalizeContentType(streamType)
	pathPrefix := "movie"
	if normType == "series" {
		pathPrefix = "series"
	}
	if scopedTarget, ok := s.resolveScopedDirectMediaTarget(ctx, streamID, streamType, targets); ok {
		targets = []storage.DeliveryTarget{scopedTarget}
	}
	playURL, err := s.buildPlaybackURLWithTargetPathAndTTL(ctx, line, strconv.FormatInt(streamID, 10), targets, false, userAgent, pathPrefix, s.vodPlaybackJWTTTL())
	if err != nil {
		return "", err
	}
	out := playlistJWTPrefixedRootURL(playURL, pathPrefix)
	return rewritePlaylistURLWithPublicBase(out, publicBaseURL), nil
}

func (s *Server) resolveScopedDirectMediaTarget(ctx context.Context, streamID int64, streamType string, targets []storage.DeliveryTarget) (storage.DeliveryTarget, bool) {
	if streamID <= 0 || len(targets) == 0 {
		return storage.DeliveryTarget{}, false
	}
	canonicalID := streamID
	if normalizeContentType(streamType) == "series" {
		if seriesID, _, _, ok := parseSeriesEpisodeVirtualID(streamID); ok && seriesID > 0 {
			canonicalID = seriesID
		}
	}
	stream, err := s.repo.GetStreamByID(ctx, canonicalID)
	if err != nil {
		return storage.DeliveryTarget{}, false
	}
	notes := strings.TrimSpace(stream.Notes)
	if notes == "" {
		return storage.DeliveryTarget{}, false
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(notes), &meta); err != nil {
		return storage.DeliveryTarget{}, false
	}
	rawScope := strings.TrimSpace(fmt.Sprintf("%v", meta["source_scope"]))
	if rawScope == "" || strings.EqualFold(rawScope, "main") {
		return storage.DeliveryTarget{}, false
	}
	scope := strings.ToLower(rawScope)
	var lbID int64
	if strings.HasPrefix(scope, "lb:") {
		parsed, parseErr := parseLBServerID(scope)
		if parseErr != nil {
			return storage.DeliveryTarget{}, false
		}
		lbID = parsed
	} else {
		parsed, resolveErr := s.resolveLBNodeIDByName(ctx, scope)
		if resolveErr != nil {
			return storage.DeliveryTarget{}, false
		}
		lbID = parsed
	}
	node, err := s.repo.GetLBNodeByID(ctx, lbID)
	if err != nil {
		return storage.DeliveryTarget{}, false
	}
	lbName := strings.TrimSpace(node.Name)
	if lbName == "" {
		return storage.DeliveryTarget{}, false
	}
	for _, t := range targets {
		if strings.EqualFold(strings.TrimSpace(t.LBID), lbName) {
			return t, true
		}
	}
	return storage.DeliveryTarget{}, false
}

func (s *Server) handleRootPlaybackRedirect(w http.ResponseWriter, r *http.Request) {
	token, streamID := extractJWTAndStreamIDFromLivePath(r.URL.Path)
	if token == "" || streamID == "" {
		http.NotFound(w, r)
		return
	}
	ext := strings.ToLower(strings.TrimSpace(extractJWTLivePathExtension(r.URL.Path)))
	if ext == "" {
		ext = "m3u8"
	}
	clone := r.Clone(r.Context())
	clone.URL.Path = "/live/" + token + "/" + streamID + "." + ext
	s.handleLiveRedirect(w, clone)
}

func deriveSeriesM3UMeta(name string) (string, string, string) {
	seriesTitle := strings.TrimSpace(name)
	season := ""
	episode := ""
	re := regexp.MustCompile(`(?i)\bS(\d{1,2})E(\d{1,3})\b`)
	match := re.FindStringSubmatch(seriesTitle)
	if len(match) == 3 {
		if n, err := strconv.Atoi(match[1]); err == nil && n >= 0 {
			season = strconv.Itoa(n)
		}
		if n, err := strconv.Atoi(match[2]); err == nil && n >= 0 {
			episode = strconv.Itoa(n)
		}
		seriesTitle = strings.TrimSpace(strings.Replace(seriesTitle, match[0], "", 1))
	}
	if seriesTitle == "" {
		seriesTitle = strings.TrimSpace(name)
	}
	return seriesTitle, season, episode
}

func sanitizeM3UAttr(v string) string {
	v = strings.TrimSpace(v)
	v = strings.ReplaceAll(v, `"`, `'`)
	return strings.ReplaceAll(v, "\n", " ")
}

func sanitizeM3UTitle(v string) string {
	v = strings.TrimSpace(v)
	v = strings.ReplaceAll(v, "\n", " ")
	return strings.ReplaceAll(v, "\r", " ")
}

func sanitizeDownloadFilenamePart(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "playlist"
	}
	// Keep filenames portable across browsers/apps/filesystems.
	v = regexp.MustCompile(`[^a-zA-Z0-9._-]+`).ReplaceAllString(v, "_")
	v = strings.Trim(v, "._-")
	if v == "" {
		return "playlist"
	}
	return v
}

func (s *Server) handleInternalNodeHeartbeat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.validateInternalToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		LBID          string `json:"lb_id"`
		Name          string `json:"name"`
		PublicIP      string `json:"public_ip"`
		Status        string `json:"status"`
		CapacityScore int    `json:"capacity_score"`
		Metadata      any    `json:"metadata"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	metadataJSON := `{"source":"lb-agent"}`
	metadataMap := map[string]any{}
	if req.Metadata != nil {
		if b, err := json.Marshal(req.Metadata); err == nil && len(b) > 0 {
			metadataJSON = string(b)
			_ = json.Unmarshal(b, &metadataMap)
		}
	}
	syncMode := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", metadataMap["sync_mode"])))

	lbNodeID := int64(0)
	if parsedID, parseErr := strconv.ParseInt(strings.TrimSpace(req.LBID), 10, 64); parseErr == nil && parsedID > 0 {
		lbNodeID = parsedID
	}
	err := s.repo.UpsertLBHeartbeat(r.Context(), storage.HeartbeatInput{
		LBNodeID:      lbNodeID,
		Name:          strings.TrimSpace(req.Name),
		PublicIP:      strings.TrimSpace(req.PublicIP),
		Status:        strings.ToUpper(strings.TrimSpace(req.Status)),
		CapacityScore: req.CapacityScore,
		Metadata:      metadataJSON,
	})
	if err != nil {
		http.Error(w, "failed to save heartbeat", http.StatusInternalServerError)
		return
	}
	ctx := r.Context()
	if syncMode != "fast" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(r.Context()), 45*time.Second)
		defer cancel()
	}
	currentLBNodeID := int64(0)
	currentLBNodeName := strings.TrimSpace(req.Name)
	if lbNodeID > 0 {
		if node, nodeErr := s.repo.GetLBNodeByID(ctx, lbNodeID); nodeErr == nil {
			currentLBNodeID = node.ID
			if name := strings.TrimSpace(node.Name); name != "" {
				currentLBNodeName = name
			}
		}
	}
	if currentLBNodeID == 0 {
		if node, nodeErr := s.repo.GetLBNodeByName(ctx, strings.TrimSpace(req.Name)); nodeErr == nil {
			currentLBNodeID = node.ID
			if name := strings.TrimSpace(node.Name); name != "" {
				currentLBNodeName = name
			}
		}
	}
	if currentLBNodeID > 0 {
		if node, nodeErr := s.repo.GetLBNodeByID(ctx, currentLBNodeID); nodeErr == nil && isMainDeliveryNode(node) {
			_ = s.repo.MergeLBNodeMetadataByID(ctx, currentLBNodeID, map[string]any{
				"is_main_delivery":  true,
				"streams_on_demand": false,
				"public_domain":     strings.TrimSpace(s.cfg.PublicDomain),
			})
		}
	}
	if currentLBNodeID > 0 {
		if syncErr := s.syncLBPublicIPFromActivePoolByLBNodeID(ctx, currentLBNodeID); syncErr != nil {
			log.Printf("warning: failed to sync lb public ip from active pool lb_node_id=%d err=%v", currentLBNodeID, syncErr)
		}
	}
	if currentLBNodeID > 0 && syncMode != "fast" {
		if rawRuntime, ok := metadataMap["stream_runtime"]; ok {
			type runtimeHeartbeatRow struct {
				StreamID        string `json:"stream_id"`
				CurrentSourceID int64  `json:"current_source_id"`
				RuntimeStatus   string `json:"runtime_status"`
				LastOKAt        string `json:"last_ok_at"`
				LastOutputAt    string `json:"last_output_at"`
				RestartCount    int    `json:"restart_count"`
				SourceFailCount int    `json:"source_fail_count"`
				LastError       string `json:"last_error"`
				LastSwitchAt    string `json:"last_switch_at"`
			}
			rawBytes, _ := json.Marshal(rawRuntime)
			var rtRows []runtimeHeartbeatRow
			if err := json.Unmarshal(rawBytes, &rtRows); err == nil {
				seen := map[int64]bool{}
				keep := make([]int64, 0, len(rtRows))
				parseTime := func(raw string) *time.Time {
					raw = strings.TrimSpace(raw)
					if raw == "" {
						return nil
					}
					t, parseErr := time.Parse(time.RFC3339, raw)
					if parseErr != nil {
						return nil
					}
					u := t.UTC()
					return &u
				}
				runtimeComplete := true
				for _, row := range rtRows {
					if ctx.Err() != nil {
						runtimeComplete = false
						break
					}
					streamID, convErr := strconv.ParseInt(strings.TrimSpace(row.StreamID), 10, 64)
					if convErr != nil || streamID <= 0 {
						continue
					}
					if !seen[streamID] {
						seen[streamID] = true
						keep = append(keep, streamID)
					}
					status := strings.ToLower(strings.TrimSpace(row.RuntimeStatus))
					if status == "" {
						status = "running"
					}
					currentSourceID := int64(row.CurrentSourceID)
					var currentSourcePtr *int64
					if currentSourceID > 0 {
						currentSourcePtr = &currentSourceID
					}
					lastOutputAt := parseTime(row.LastOutputAt)
					lastSeenAt := lastOutputAt
					if lastSeenAt == nil {
						lastSeenAt = parseTime(row.LastOKAt)
					}
					if rtErr := s.repo.UpsertNodeStreamRuntime(ctx, currentLBNodeID, storage.StreamRuntimeInput{
						NodeID:          currentLBNodeID,
						CurrentSourceID: currentSourcePtr,
						IsRunning:       status == "running",
						RuntimeStatus:   status,
						LastOKAt:        parseTime(row.LastOKAt),
						LastOutputAt:    lastOutputAt,
						RestartCount:    row.RestartCount,
						SourceFailCount: row.SourceFailCount,
						LastSwitchAt:    parseTime(row.LastSwitchAt),
						LastError:       strings.TrimSpace(row.LastError),
						LastSeenAt:      lastSeenAt,
					}, streamID); rtErr != nil {
						if ctx.Err() != nil {
							runtimeComplete = false
							break
						}
						log.Printf("warning: failed runtime upsert lb_node_id=%d stream_id=%d err=%v", currentLBNodeID, streamID, rtErr)
					}
				}
				if runtimeComplete && ctx.Err() == nil {
					_ = s.repo.MarkNodeRuntimeOfflineExcept(ctx, currentLBNodeID, keep, "missing in lb runtime heartbeat")
				} else {
					log.Printf("warning: skipped mark-missing runtime because full heartbeat was interrupted lb_node_id=%d kept=%d err=%v", currentLBNodeID, len(keep), ctx.Err())
				}
			}
		}
		if rawProbes, ok := metadataMap["source_probes"]; ok {
			s.ingestSourceProbes(ctx, rawProbes)
		}
	}
	if syncMode == "fast" {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":    "ok",
			"sync_mode": "fast",
		})
		return
	}
	relayHosts := s.lbRelayHosts(ctx)
	buildDesiredStreamPayloads := func(ids []int64) []map[string]any {
		out := make([]map[string]any, 0, len(ids))
		records, recErr := s.repo.ListDesiredStreamBuildData(ctx, ids, currentLBNodeID)
		if recErr != nil {
			log.Printf("warning: failed to batch-load desired stream payloads lb_node_id=%d count=%d err=%v", currentLBNodeID, len(ids), recErr)
			records = map[int64]storage.DesiredStreamBuildData{}
		}
		nodesByStream, nodesErr := s.repo.ListStreamNodesByStreamIDs(ctx, ids)
		if nodesErr != nil {
			log.Printf("warning: failed to batch-load stream nodes lb_node_id=%d count=%d err=%v", currentLBNodeID, len(ids), nodesErr)
			nodesByStream = map[int64][]storage.StreamNode{}
		}
		for _, id := range ids {
			idStr := strconv.FormatInt(id, 10)
			sourceURL := ""
			activeSources := make([]map[string]any, 0)
			userAgent := ""
			httpReferrer := ""
			customHeaders := map[string]string{}
			ffmpegProfileID := ""
			onDemandIdleTimeoutSec := 0
			streamType := ""
			bouquetType := ""
			streamNotes := ""
			rec := records[id]
			streamType = normalizeContentType(rec.StreamType)
			bouquetType = normalizeContentType(rec.BouquetType)
			streamNotes = strings.TrimSpace(rec.Notes)
			userAgent = strings.TrimSpace(rec.UserAgent)
			httpReferrer = strings.TrimSpace(rec.HTTPReferrer)
			ffmpegProfileID = strings.TrimSpace(rec.FFmpegProfileID)
			if usesDirectFilePlayback(streamType, bouquetType, rec.StreamType) {
				// Movie/series files are served as files, not transcoded. Sending a
				// profile like "ondemand" makes older LB agents return stream unavailable.
				ffmpegProfileID = ""
			}
			onDemandIdleTimeoutSec = rec.OnDemandIdleTimeoutSec
			for k, v := range rec.CustomHeaders {
				key := strings.TrimSpace(k)
				val := strings.TrimSpace(v)
				if key == "" || val == "" {
					continue
				}
				customHeaders[key] = val
			}

			if overrideURL := strings.TrimSpace(rec.OverrideURL); overrideURL != "" {
				markerLBID := sourceLBIDFromRelayURL(overrideURL)
				overrideURL = s.resolveDynamicRelaySourceURLWithHosts(ctx, overrideURL, id, relayHosts)
				if strings.Contains(strings.ToLower(overrideURL), "/cluster-live/") && !strings.Contains(overrideURL, "{lb_host}") {
					sourceLBNodeID := markerLBID
					if sourceLBNodeID <= 0 || sourceLBNodeID == currentLBNodeID {
						sourceLBNodeID = pickSourceLBNodeID(nodesByStream[id], currentLBNodeID)
					}
					if sourceLBHost := relayHosts[sourceLBNodeID]; sourceLBHost != "" {
						overrideURL = rewriteURLHost(overrideURL, sourceLBHost)
					}
				}
				if overrideURL != "" {
					activeSources = append(activeSources, map[string]any{
						// Keep source id empty for node-level override sources.
						// stream_runtime.current_source_id references stream_sources(id),
						// while override IDs come from stream_node_source_overrides.
						"id":         0,
						"source_url": overrideURL,
						"priority":   1,
					})
					sourceURL = overrideURL
				}
			}
			if len(activeSources) == 0 {
				for _, src := range rec.Sources {
					if !src.IsActive || strings.TrimSpace(src.SourceURL) == "" {
						continue
					}
					srcURL := s.resolveDynamicRelaySourceURLWithHosts(ctx, strings.TrimSpace(src.SourceURL), id, relayHosts)
					activeSources = append(activeSources, map[string]any{
						"id":         src.ID,
						"source_url": srcURL,
						"priority":   src.Priority,
					})
					if len(activeSources) == 1 {
						sourceURL = srcURL
					}
				}
			}
			out = append(out, map[string]any{
				"id":                         idStr,
				"source_url":                 sourceURL,
				"sources":                    activeSources,
				"user_agent":                 userAgent,
				"http_referrer":              httpReferrer,
				"custom_headers_json":        customHeaders,
				"ffmpeg_profile_id":          ffmpegProfileID,
				"on_demand_idle_timeout_sec": onDemandIdleTimeoutSec,
				"stream_type":                streamType,
				"bouquet_type":               bouquetType,
			})
			if streamType == "series" || bouquetType == "series" {
				var meta map[string]any
				if streamNotes != "" && json.Unmarshal([]byte(streamNotes), &meta) == nil {
					rawSeasons, _ := meta["seasons"].([]any)
					seenEpisodeIDs := map[int64]bool{}
					toInt := func(v any) int {
						switch t := v.(type) {
						case float64:
							return int(t)
						case int:
							return t
						case int64:
							return int(t)
						case json.Number:
							n, _ := t.Int64()
							return int(n)
						case string:
							n, _ := strconv.Atoi(strings.TrimSpace(t))
							return n
						default:
							return 0
						}
					}
					for seasonIdx, seasonAny := range rawSeasons {
						seasonMap, ok := seasonAny.(map[string]any)
						if !ok {
							continue
						}
						seasonNo := toInt(seasonMap["season_number"])
						if seasonNo <= 0 {
							seasonNo = seasonIdx + 1
						}
						epsRaw, _ := seasonMap["episodes"].([]any)
						for epIdx, epAny := range epsRaw {
							epMap, ok := epAny.(map[string]any)
							if !ok {
								continue
							}
							episodeNo := toInt(epMap["episode_number"])
							if episodeNo <= 0 {
								episodeNo = epIdx + 1
							}
							source := strings.TrimSpace(fmt.Sprintf("%v", epMap["source_url"]))
							if source == "" {
								continue
							}
							episodeVirtualID := buildSeriesEpisodeVirtualID(id, seasonNo, episodeNo)
							if episodeVirtualID <= 0 || seenEpisodeIDs[episodeVirtualID] {
								continue
							}
							seenEpisodeIDs[episodeVirtualID] = true
							out = append(out, map[string]any{
								"id":         strconv.FormatInt(episodeVirtualID, 10),
								"source_url": source,
								"sources": []map[string]any{
									{
										"id":         0,
										"source_url": source,
										"priority":   1,
									},
								},
								"user_agent":                 userAgent,
								"http_referrer":              httpReferrer,
								"custom_headers_json":        customHeaders,
								"ffmpeg_profile_id":          ffmpegProfileID,
								"on_demand_idle_timeout_sec": onDemandIdleTimeoutSec,
								"stream_type":                "series",
								"bouquet_type":               "series",
							})
						}
					}
				}
			}
		}
		return out
	}

	var (
		desiredIDs []int64
		desiredErr error
	)
	if currentLBNodeID > 0 {
		desiredIDs, desiredErr = s.repo.ListAutoStartStreamIDsByLBNodeID(ctx, currentLBNodeID)
	} else {
		desiredIDs, desiredErr = s.repo.ListAutoStartStreamIDsByLBName(ctx, strings.TrimSpace(currentLBNodeName))
	}
	if desiredErr != nil {
		log.Printf("warning: failed to list autostart streams for lb=%s err=%v", strings.TrimSpace(currentLBNodeName), desiredErr)
	}
	if currentLBNodeID > 0 && s.lbStreamsOnDemand(ctx, currentLBNodeID) {
		desiredIDs = nil
	}
	desired := make([]string, 0, len(desiredIDs))
	for _, id := range desiredIDs {
		idStr := strconv.FormatInt(id, 10)
		desired = append(desired, idStr)
	}
	desiredStreams := buildDesiredStreamPayloads(desiredIDs)

	var (
		catalogIDs []int64
		catalogErr error
	)
	if currentLBNodeID > 0 {
		catalogIDs, catalogErr = s.repo.ListSourceBackedStreamIDsByLBNodeID(ctx, currentLBNodeID)
	} else {
		catalogIDs, catalogErr = s.repo.ListSourceBackedStreamIDsByLBName(ctx, strings.TrimSpace(currentLBNodeName))
	}
	if catalogErr != nil {
		log.Printf("warning: failed to list source-backed streams for lb=%s err=%v", strings.TrimSpace(currentLBNodeName), catalogErr)
	}
	desiredCatalog := buildDesiredStreamPayloads(catalogIDs)
	desiredFFmpeg := s.currentDesiredFFmpegConfig(ctx)
	if currentLBNodeID > 0 {
		if node, nodeErr := s.repo.GetLBNodeByID(ctx, currentLBNodeID); nodeErr == nil {
			if md := parseServerMetadata(node.Metadata); md.FFmpegDebugLogs != nil {
				desiredFFmpeg["debug_logs"] = *md.FFmpegDebugLogs
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":                       "ok",
		"desired_autostart_stream_ids": desired,
		"desired_autostart_streams":    desiredStreams,
		"desired_stream_catalog":       desiredCatalog,
		"desired_archive_streams":      s.desiredArchivePayloads(ctx, currentLBNodeID),
		"desired_ffmpeg":               desiredFFmpeg,
		"desired_stream_monitor":       s.currentDesiredStreamMonitorConfigForLB(ctx, currentLBNodeID),
		"desired_watchdog":             s.currentDesiredWatchdogConfigForLB(ctx, currentLBNodeID),
	})
}

const sourceLBIDMarkerParam = "k_source_lb_id"

func addSourceLBIDMarker(raw string, sourceLBID int64) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || sourceLBID <= 0 {
		return trimmed
	}
	u, err := neturl.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	q := u.Query()
	q.Set(sourceLBIDMarkerParam, strconv.FormatInt(sourceLBID, 10))
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Server) resolveDynamicRelaySourceURL(ctx context.Context, raw string, streamID int64) string {
	return s.resolveDynamicRelaySourceURLWithHosts(ctx, raw, streamID, nil)
}

func (s *Server) resolveDynamicRelaySourceURLWithHosts(ctx context.Context, raw string, streamID int64, relayHosts map[int64]string) string {
	resolved := strings.TrimSpace(raw)
	if resolved == "" {
		return ""
	}
	sourceLBID := sourceLBIDFromRelayURL(resolved)
	resolved = stripSourceLBIDMarker(resolved)
	if sourceLBID > 0 && strings.Contains(resolved, "{lb_host}") {
		sourceHost := ""
		if relayHosts != nil {
			sourceHost = relayHosts[sourceLBID]
		} else {
			sourceHost = s.resolveLBRelayHostByID(ctx, sourceLBID)
		}
		if sourceHost != "" {
			resolved = strings.ReplaceAll(resolved, "{lb_host}", sourceHost)
		}
	}
	if streamID > 0 {
		resolved = strings.ReplaceAll(resolved, "{stream_id}", strconv.FormatInt(streamID, 10))
		resolved = strings.ReplaceAll(resolved, "{id}", strconv.FormatInt(streamID, 10))
	}
	if strings.Contains(resolved, "{internal_token}") {
		resolved = strings.ReplaceAll(resolved, "{internal_token}", neturl.QueryEscape(strings.TrimSpace(s.cfg.InternalAPIToken)))
	}
	return strings.TrimSpace(resolved)
}

func (s *Server) lbRelayHosts(ctx context.Context) map[int64]string {
	out := map[int64]string{}
	if s == nil || s.repo == nil {
		return out
	}
	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		return out
	}
	for _, node := range nodes {
		if host := lbRelayHost(node); host != "" {
			out[node.ID] = host
		}
	}
	return out
}

func lbRelayHost(node storage.LBNode) string {
	meta := parseServerMetadata(node.Metadata)
	host := strings.TrimSpace(strings.ToLower(meta.PublicDomain))
	if host == "" {
		host = strings.TrimSpace(strings.ToLower(node.PublicIP))
	}
	return host
}

func relayURLQuery(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if i := strings.Index(trimmed, "?"); i >= 0 && i+1 < len(trimmed) {
		return trimmed[i+1:]
	}
	return ""
}

func sourceLBIDFromRelayURL(raw string) int64 {
	values, err := neturl.ParseQuery(relayURLQuery(raw))
	if err != nil {
		return 0
	}
	parsedID, parseErr := strconv.ParseInt(strings.TrimSpace(values.Get(sourceLBIDMarkerParam)), 10, 64)
	if parseErr != nil || parsedID <= 0 {
		return 0
	}
	return parsedID
}

func stripSourceLBIDMarker(raw string) string {
	trimmed := strings.TrimSpace(raw)
	queryIndex := strings.Index(trimmed, "?")
	if queryIndex < 0 {
		return trimmed
	}
	parts := strings.Split(trimmed[queryIndex+1:], "&")
	kept := make([]string, 0, len(parts))
	removed := false
	for _, part := range parts {
		key := part
		if eq := strings.Index(part, "="); eq >= 0 {
			key = part[:eq]
		}
		if key == sourceLBIDMarkerParam {
			removed = true
			continue
		}
		if part != "" {
			kept = append(kept, part)
		}
	}
	if !removed {
		return trimmed
	}
	if len(kept) == 0 {
		return trimmed[:queryIndex]
	}
	return trimmed[:queryIndex] + "?" + strings.Join(kept, "&")
}

func pickSourceLBNodeID(nodes []storage.StreamNode, targetLBID int64) int64 {
	for _, n := range nodes {
		if n.IsEnabled && n.NodeID != targetLBID && strings.EqualFold(strings.TrimSpace(n.Role), "primary") {
			return n.NodeID
		}
	}
	for _, n := range nodes {
		if n.IsEnabled && n.NodeID != targetLBID {
			return n.NodeID
		}
	}
	return 0
}

func (s *Server) resolveLBRelayHostByID(ctx context.Context, lbNodeID int64) string {
	if lbNodeID <= 0 {
		return ""
	}
	node, err := s.repo.GetLBNodeByID(ctx, lbNodeID)
	if err != nil {
		return ""
	}
	return lbRelayHost(node)
}

func (s *Server) resolveSourceLBNodeForStream(ctx context.Context, streamID, targetLBID int64) int64 {
	if streamID <= 0 {
		return 0
	}
	nodes, err := s.repo.ListStreamNodes(ctx, streamID)
	if err != nil {
		return 0
	}
	return pickSourceLBNodeID(nodes, targetLBID)
}

func rewriteURLHost(raw, host string) string {
	trimmed := strings.TrimSpace(raw)
	host = strings.TrimSpace(host)
	if trimmed == "" || host == "" {
		return trimmed
	}
	u, err := neturl.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	if u.Scheme == "" {
		return trimmed
	}
	u.Host = host
	return u.String()
}

func (s *Server) handleInternalLineActivity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.validateInternalToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		LineID    int64  `json:"line_id"`
		StreamID  string `json:"stream_id"`
		ClientIP  string `json:"client_ip"`
		UserAgent string `json:"user_agent"`
		ServedBy  string `json:"served_by"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.LineID <= 0 {
		http.Error(w, "invalid line_id", http.StatusBadRequest)
		return
	}
	if err := s.repo.MarkLinePlaybackActivity(
		r.Context(),
		req.LineID,
		strings.TrimSpace(req.StreamID),
		strings.TrimSpace(req.ClientIP),
		strings.TrimSpace(req.UserAgent),
		strings.TrimSpace(req.ServedBy),
	); err != nil {
		http.Error(w, "failed to save line activity", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleInternalIPPoolRotate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.validateRotateToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		Node   string `json:"node"`   // main | lb:<id>
		Family string `json:"family"` // ipv4 | ipv6
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	node := strings.ToLower(strings.TrimSpace(req.Node))
	if node == "" {
		node = "main"
	}
	family, err := parseIPFamily(strings.TrimSpace(req.Family))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var lbNodeID *int64
	if node != "main" {
		var lbID int64
		if strings.HasPrefix(node, "lb:") {
			parsedID, parseErr := parseLBServerID(node)
			if parseErr != nil {
				http.Error(w, "invalid node", http.StatusBadRequest)
				return
			}
			lbID = parsedID
		} else {
			parsedID, resolveErr := s.resolveLBNodeIDByName(r.Context(), node)
			if resolveErr != nil {
				http.Error(w, "invalid node", http.StatusBadRequest)
				return
			}
			lbID = parsedID
		}
		lbNodeID = &lbID
	}
	next, previous, rotateErr := s.repo.RotateNextIPPoolEntry(r.Context(), lbNodeID, family)
	if rotateErr != nil {
		http.Error(w, rotateErr.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"node":     node,
		"family":   map[int]string{4: "ipv4", 6: "ipv6"}[family],
		"previous": previous,
		"active":   next,
	})
}

func (s *Server) handleInternalDNSPoolRotate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.validateRotateToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		Node string `json:"node"` // main | lb:<id> | lb-name
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	node := strings.ToLower(strings.TrimSpace(req.Node))
	if node == "" {
		node = "main"
	}

	scope, lbNodeID, scopeErr := s.resolveDNSNodeScope(r.Context(), node)
	if scopeErr != nil {
		http.Error(w, "invalid node", http.StatusBadRequest)
		return
	}

	next, previous, rotateErr := s.rotateDNSScope(r.Context(), scope, lbNodeID)
	if rotateErr != nil {
		http.Error(w, rotateErr.Error(), http.StatusBadRequest)
		return
	}
	next = s.adoptMainDeliveryDNSEntry(r.Context(), next)
	if syncErr := s.syncPublicDomainToDNSEntry(r.Context(), next); syncErr != nil {
		log.Printf("warning: dns rotate sync failed scope=%s hostname=%s err=%v", scope, strings.TrimSpace(next.Hostname), syncErr)
	}
	_ = s.repo.TouchDNSRotateSetting(r.Context(), scope, time.Now().UTC())
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"node":     scope,
		"previous": previous,
		"active":   next,
	})
}

func (s *Server) resolveLBNodeIDByName(ctx context.Context, nodeName string) (int64, error) {
	target := strings.ToLower(strings.TrimSpace(nodeName))
	if target == "" {
		return 0, fmt.Errorf("invalid lb node name")
	}
	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		return 0, err
	}
	for _, n := range nodes {
		if strings.ToLower(strings.TrimSpace(n.Name)) == target {
			return n.ID, nil
		}
	}
	return 0, fmt.Errorf("lb node not found")
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	username := ""
	if s.repo != nil {
		if n, err := s.repo.GetUsernameByID(r.Context(), user.ID); err == nil {
			username = strings.TrimSpace(n)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"csrf_token": s.currentPanelCSRF(r),
		"user": map[string]any{
			"id":                user.ID,
			"username":          username,
			"role":              user.Role,
			"owner_reseller_id": user.OwnerResellerID,
		},
	})
}

func (s *Server) handleAdminRevocations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var req struct {
		JTI        string `json:"jti"`
		Token      string `json:"token"`
		Username   string `json:"username"`
		LineID     int64  `json:"line_id"`
		StreamID   int64  `json:"stream_id"`
		TTLSeconds int    `json:"ttl_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username != "" {
		line, lineErr := s.repo.GetLineByUsername(r.Context(), req.Username)
		if lineErr != nil {
			http.Error(w, "username not found", http.StatusBadRequest)
			return
		}
		req.LineID = line.ID
	}
	if req.LineID > 0 && req.StreamID <= 0 {
		http.Error(w, "stream_id is required when username/line_id is provided", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.JTI) == "" && strings.TrimSpace(req.Token) == "" && req.LineID <= 0 {
		http.Error(w, "jti or token or username/line_id is required", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(s.cfg.MainLBRevokeURL) == "" || strings.TrimSpace(s.cfg.InternalAPIToken) == "" {
		http.Error(w, "revocation bridge not configured", http.StatusServiceUnavailable)
		return
	}

	payload, err := json.Marshal(req)
	if err != nil {
		http.Error(w, "failed to encode payload", http.StatusInternalServerError)
		return
	}
	if err := s.dispatchRevocationToLBs(r.Context(), payload); err != nil {
		http.Error(w, "lb revoke endpoint unavailable: "+err.Error(), http.StatusBadGateway)
		log.Printf("warning: revocation dispatch failed: %v", err)
		return
	}

	_ = s.repo.InsertAudit(
		r.Context(),
		user.ID,
		"REVOKE_PLAYBACK_TOKEN",
		"revocation",
		0,
		clientIP(r),
		r.UserAgent(),
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "revoked",
		"username":  req.Username,
		"line_id":   req.LineID,
		"stream_id": req.StreamID,
	})
}

func (s *Server) postRevocationToURL(ctx context.Context, targetURL string, payload []byte) error {
	u := strings.TrimSpace(targetURL)
	if u == "" {
		return fmt.Errorf("empty revoke url")
	}
	outReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewBuffer(payload))
	if err != nil {
		return err
	}
	outReq.Header.Set("Authorization", "Bearer "+s.cfg.InternalAPIToken)
	outReq.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(outReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return fmt.Errorf("status=%d %s", resp.StatusCode, msg)
	}
	return nil
}

func (s *Server) postRevocationToLBBySSH(ctx context.Context, lbID int64, payload []byte) error {
	var req struct {
		JTI        string `json:"jti"`
		Token      string `json:"token"`
		LineID     int64  `json:"line_id"`
		StreamID   int64  `json:"stream_id"`
		TTLSeconds int    `json:"ttl_seconds"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return fmt.Errorf("invalid revoke payload: %w", err)
	}
	ttl := req.TTLSeconds
	if ttl <= 0 {
		ttl = 86400
	}
	redisArgs := make([]string, 0, 4)
	if jti := strings.TrimSpace(req.JTI); jti != "" {
		redisArgs = append(redisArgs, "revoked:jti:"+jti)
	}
	if token := strings.TrimSpace(req.Token); token != "" {
		sum := sha256.Sum256([]byte(token))
		redisArgs = append(redisArgs, "revoked:token:"+hex.EncodeToString(sum[:]))
	}
	if req.LineID > 0 {
		if req.StreamID > 0 {
			redisArgs = append(redisArgs, fmt.Sprintf("revoked:line_stream:%d:%d", req.LineID, req.StreamID))
		} else {
			redisArgs = append(redisArgs, fmt.Sprintf("revoked:line:%d", req.LineID))
		}
	}
	if len(redisArgs) == 0 {
		return fmt.Errorf("empty revoke payload")
	}
	cmdParts := make([]string, 0, len(redisArgs))
	for _, key := range redisArgs {
		quotedKey := shellSingleQuote(key)
		cmdParts = append(cmdParts, "docker exec kalyx-lb-redis redis-cli SET "+quotedKey+" 1 EX "+strconv.Itoa(ttl)+" >/dev/null")
	}
	remoteBody := "set -e; " + strings.Join(cmdParts, "; ")
	_, err := s.runLBSSH(ctx, lbID, "bash -lc "+shellSingleQuote(remoteBody), 20*time.Second)
	return err
}

func (s *Server) dispatchRevocationToLBs(ctx context.Context, payload []byte) error {
	attempted := 0
	succeeded := 0
	errs := make([]string, 0, 8)

	primaryURL := strings.TrimSpace(s.cfg.MainLBRevokeURL)
	if primaryURL != "" {
		attempted++
		if err := s.postRevocationToURL(ctx, primaryURL, payload); err != nil {
			errs = append(errs, "primary url: "+err.Error())
		} else {
			succeeded++
		}
	}

	nodes, nodesErr := s.repo.ListLBNodes(ctx)
	if nodesErr != nil {
		errs = append(errs, "list lb nodes: "+nodesErr.Error())
	} else {
		for _, node := range nodes {
			if node.ID <= 0 {
				continue
			}
			attempted++
			if err := s.postRevocationToLBBySSH(ctx, node.ID, payload); err != nil {
				errs = append(errs, fmt.Sprintf("lb %d: %v", node.ID, err))
				continue
			}
			succeeded++
		}
	}

	if attempted == 0 {
		return fmt.Errorf("no revoke path available")
	}
	if succeeded == 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (s *Server) handleAdminMigrations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	items, err := s.repo.ListMigrationHistory(r.Context())
	if err != nil {
		http.Error(w, "failed to read migration history", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}

func (s *Server) handleAdminNodes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	items, err := s.repo.ListLBNodes(r.Context())
	if err != nil {
		http.Error(w, "failed to list lb nodes", http.StatusInternalServerError)
		return
	}
	filtered := make([]storage.LBNode, 0, len(items))
	for _, item := range items {
		if isMainDeliveryNode(item) {
			continue
		}
		filtered = append(filtered, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": filtered,
		"count": len(filtered),
	})
}

type AdminServerItem struct {
	ID                      string `json:"id"`
	Name                    string `json:"name"`
	Role                    string `json:"role"`
	DNS                     string `json:"dns"`
	DNSUI                   string `json:"dns_ui,omitempty"`
	DNSStream               string `json:"dns_stream,omitempty"`
	DNSActive               string `json:"dns_active,omitempty"`
	PublicIP                string `json:"public_ip"`
	Status                  string `json:"status"`
	HeartbeatOnline         bool   `json:"heartbeat_online"`
	OfflineReason           string `json:"offline_reason,omitempty"`
	LastError               string `json:"last_error,omitempty"`
	SSHPort                 int    `json:"ssh_port"`
	StreamHTTPPort          string `json:"stream_http_port"`
	StreamHTTPSPort         string `json:"stream_https_port"`
	StreamHTTPEnabled       bool   `json:"stream_http_enabled"`
	StreamHTTPSEnabled      bool   `json:"stream_https_enabled"`
	CPUCores                int    `json:"cpu_cores"`
	CPUPercent              string `json:"cpu_percent"`
	RAMUsedMB               int    `json:"ram_used_mb"`
	RAMTotalMB              int    `json:"ram_total_mb"`
	DiskUsedGB              int    `json:"disk_used_gb"`
	DiskTotalGB             int    `json:"disk_total_gb"`
	SlotsUsed               int    `json:"slots_used"`
	SlotsFree               int    `json:"slots_free"`
	SlotsTotal              int    `json:"slots_total"`
	NetworkInMbps           string `json:"network_in_mbps"`
	NetworkOutMbps          string `json:"network_out_mbps"`
	BandwidthMbps           int    `json:"bandwidth_mbps"`
	OpenConnections         int    `json:"open_connections"`
	OpenConnectionsMax      int    `json:"open_connections_max"`
	UsersTotal              int    `json:"users_total"`
	UsersOnline             int    `json:"users_online"`
	UsersOffline            int    `json:"users_offline"`
	UsersAllTotal           int    `json:"users_all_total"`
	StreamsTotal            int    `json:"streams_total"`
	StreamsOnline           int    `json:"streams_online"`
	StreamsOffline          int    `json:"streams_offline"`
	StreamsOnDemand         int    `json:"streams_on_demand"`
	PingMs                  int    `json:"ping_ms"`
	StreamMonitorApplyNonce int64  `json:"stream_monitor_apply_nonce,omitempty"`
	WatchdogApplyNonce      int64  `json:"watchdog_apply_nonce,omitempty"`
	LastHeartbeatAt         string `json:"last_heartbeat_at,omitempty"`
	CodeVersion             string `json:"code_version,omitempty"`
	UpdateNeeded            bool   `json:"update_needed,omitempty"`
	DeliveryNodeID          int64  `json:"delivery_node_id,omitempty"`
}

func (s *Server) handleAdminServers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	nodes, err := s.repo.ListLBNodes(r.Context())
	if err != nil {
		http.Error(w, "failed to list lb nodes", http.StatusInternalServerError)
		return
	}
	dnsEntries, err := s.repo.ListDNSEntries(r.Context())
	if err != nil {
		http.Error(w, "failed to list dns entries", http.StatusInternalServerError)
		return
	}
	capacity, err := s.repo.GetLineCapacityMetrics(r.Context())
	if err != nil {
		http.Error(w, "failed to read line capacity", http.StatusInternalServerError)
		return
	}
	allLines, err := s.repo.ListLines(r.Context(), nil, 0)
	if err != nil {
		http.Error(w, "failed to read lines", http.StatusInternalServerError)
		return
	}
	lineIDs := make([]int64, 0, len(allLines))
	for _, line := range allLines {
		if line.ID > 0 {
			lineIDs = append(lineIDs, line.ID)
		}
	}
	sessionCounts := map[int64]int{}
	if counts, countsErr := s.fetchSessionCounts(r.Context(), lineIDs); countsErr == nil {
		sessionCounts = counts
	}
	slotsByLine := map[int64][]sessionmanager.ConnectionSlot{}
	slotsLoaded := false
	if slots, slotsErr := s.fetchSessionSlots(r.Context(), lineIDs); slotsErr == nil {
		slotsByLine = slots
		slotsLoaded = true
	}
	lbOpenConnectionsByID := map[int64]int{}
	lbUsersOnlineByID := map[int64]int{}
	if slotsLoaded && len(nodes) > 0 {
		lbLookup := map[string]int64{}
		for _, node := range nodes {
			if node.ID <= 0 {
				continue
			}
			idKey := strconv.FormatInt(node.ID, 10)
			lbLookup[idKey] = node.ID
			nameKey := strings.ToLower(strings.TrimSpace(node.Name))
			if nameKey != "" {
				lbLookup[nameKey] = node.ID
			}
		}
		for lineID, slots := range slotsByLine {
			if lineID <= 0 || len(slots) == 0 {
				continue
			}
			seenLineOnLB := map[int64]struct{}{}
			for _, slot := range slots {
				rawLBID := strings.TrimSpace(slot.LBID)
				if rawLBID == "" {
					continue
				}
				resolvedLBID := int64(0)
				if parsed, parseErr := strconv.ParseInt(rawLBID, 10, 64); parseErr == nil && parsed > 0 {
					if mapped, ok := lbLookup[strconv.FormatInt(parsed, 10)]; ok && mapped > 0 {
						resolvedLBID = mapped
					}
				}
				if resolvedLBID <= 0 {
					if mapped, ok := lbLookup[strings.ToLower(rawLBID)]; ok && mapped > 0 {
						resolvedLBID = mapped
					}
				}
				if resolvedLBID <= 0 {
					continue
				}
				lbOpenConnectionsByID[resolvedLBID]++
				seenLineOnLB[resolvedLBID] = struct{}{}
			}
			for lbNodeID := range seenLineOnLB {
				lbUsersOnlineByID[lbNodeID]++
			}
		}
	}
	mainOpenConnections := 0
	mainUsersOnline := 0
	for _, line := range allLines {
		active := sessionCounts[line.ID]
		if active < 0 {
			active = 0
		}
		mainOpenConnections += active
		if active > 0 {
			mainUsersOnline++
		}
	}
	mainUsersTotal := len(allLines)
	mainUsersOffline := mainUsersTotal - mainUsersOnline
	if mainUsersOffline < 0 {
		mainUsersOffline = 0
	}
	mainConnectionsMax := 0
	for _, line := range allLines {
		maxConn := int(line.MaxConnections)
		if maxConn < 0 {
			maxConn = 0
		}
		mainConnectionsMax += maxConn
	}

	dnsByNode := map[int64][]string{}
	for _, d := range dnsEntries {
		host := strings.TrimSpace(d.Hostname)
		if host == "" || d.LBNodeID == nil || !strings.EqualFold(strings.TrimSpace(d.State), "ACTIVE") {
			continue
		}
		nodeID := *d.LBNodeID
		dnsByNode[nodeID] = append(dnsByNode[nodeID], host)
	}
	for id := range dnsByNode {
		sort.Strings(dnsByNode[id])
	}

	mainDNS := strings.TrimSpace(s.cfg.PublicDomain)
	if mainDNS == "" {
		mainDNS = strings.TrimSpace(r.Host)
	}
	mainSettings := s.readMainSettingsSnapshot()
	if strings.TrimSpace(mainSettings.PublicDomain) != "" {
		mainDNS = strings.TrimSpace(mainSettings.PublicDomain)
	}
	mainUIDNS, _ := s.repo.GetRuntimeSecret(r.Context(), "main_ui_dns")
	mainUIDNS = strings.TrimSpace(mainUIDNS)
	if mainUIDNS == "" {
		mainUIDNS = mainDNS
	}
	mainIP := resolveHostIPv4(mainDNS)
	mainCores := runtime.NumCPU()
	mainCPUPercent := calculateCPUPercent(mainCores)
	mainRAMUsed, mainRAMTotal := readMemInfoMB()
	mainDiskUsed, mainDiskTotal := readDiskInfoGB("/")
	mainNetworkIn, mainNetworkOut := s.sampleMainNetworkMbps()
	timeoutSec := effectiveLBHeartbeatTimeoutSec(s.cfg)
	now := time.Now().UTC()
	mainSlotsTotal := s.cfg.MainSlotsTotal
	if mainSlotsTotal <= 0 {
		mainSlotsTotal = capacity.SlotsTotal
	}
	mainSlotsUsed := capacity.SlotsUsed
	if mainSlotsUsed < 0 {
		mainSlotsUsed = 0
	}
	mainSlotsFree := mainSlotsTotal - mainSlotsUsed
	if mainSlotsFree < 0 {
		mainSlotsFree = 0
	}
	mainPingMS := probePingMs("127.0.0.1")
	mainVersion := buildinfo.CodeVersion()
	mainDeliveryNodeID := s.mainDeliveryNodeID(r.Context())
	mainMonitorNonce := int64(0)
	mainWatchdogNonce := int64(0)
	mainHeartbeatAt := "local"
	if mainDeliveryNodeID > 0 {
		for _, n := range nodes {
			if n.ID != mainDeliveryNodeID {
				continue
			}
			md := parseServerMetadata(n.Metadata)
			mainMonitorNonce = md.StreamMonitorApplyNonce
			mainWatchdogNonce = md.WatchdogApplyNonce
			if mainMonitorNonce <= 0 {
				mainMonitorNonce = mainWatchdogNonce
			}
			if strings.TrimSpace(n.LastHeartbeatAt) != "" {
				mainHeartbeatAt = strings.TrimSpace(n.LastHeartbeatAt)
			}
			break
		}
	}
	mainStreamsTotal, mainStreamsOnline, mainStreamsOffline, mainStreamsOnDemand := 0, 0, 0, 0
	if mainDeliveryNodeID > 0 {
		if counts, countsErr := s.repo.GetLBStreamRuntimeCounts(r.Context(), mainDeliveryNodeID); countsErr == nil {
			mainStreamsTotal = counts.Total
			mainStreamsOnline = counts.Online
			mainStreamsOffline = counts.Offline
			mainStreamsOnDemand = counts.OnDemand
		}
	}

	items := []AdminServerItem{
		{
			ID:                      "main",
			Name:                    "Main Server",
			Role:                    "MAIN",
			DNS:                     mainDNS,
			DNSUI:                   mainUIDNS,
			DNSStream:               mainDNS,
			DNSActive:               mainDNS,
			PublicIP:                mainIP,
			Status:                  "ONLINE",
			HeartbeatOnline:         true,
			SSHPort:                 22,
			StreamHTTPPort:          mainSettings.StreamHTTPPort,
			StreamHTTPSPort:         mainSettings.StreamHTTPSPort,
			StreamHTTPEnabled:       mainSettings.StreamHTTPEnabled,
			StreamHTTPSEnabled:      mainSettings.StreamHTTPSEnabled,
			CPUCores:                mainCores,
			CPUPercent:              fmt.Sprintf("%.1f%%", mainCPUPercent),
			RAMUsedMB:               mainRAMUsed,
			RAMTotalMB:              mainRAMTotal,
			DiskUsedGB:              mainDiskUsed,
			DiskTotalGB:             mainDiskTotal,
			SlotsUsed:               mainSlotsUsed,
			SlotsFree:               mainSlotsFree,
			SlotsTotal:              mainSlotsTotal,
			NetworkInMbps:           fmt.Sprintf("%.1f", mainNetworkIn),
			NetworkOutMbps:          fmt.Sprintf("%.1f", mainNetworkOut),
			BandwidthMbps:           mainSettings.BandwidthMbps,
			OpenConnections:         mainOpenConnections,
			OpenConnectionsMax:      mainConnectionsMax,
			UsersTotal:              mainUsersTotal,
			UsersOnline:             mainUsersOnline,
			UsersOffline:            mainUsersOffline,
			UsersAllTotal:           mainUsersTotal,
			StreamsTotal:            mainStreamsTotal,
			StreamsOnline:           mainStreamsOnline,
			StreamsOffline:          mainStreamsOffline,
			StreamsOnDemand:         mainStreamsOnDemand,
			PingMs:                  mainPingMS,
			StreamMonitorApplyNonce: mainMonitorNonce,
			WatchdogApplyNonce:      mainWatchdogNonce,
			LastHeartbeatAt:         mainHeartbeatAt,
			CodeVersion:             mainVersion,
			UpdateNeeded:            false,
			DeliveryNodeID:          mainDeliveryNodeID,
		},
	}

	for _, n := range nodes {
		if isMainDeliveryNode(n) {
			continue
		}
		md := parseServerMetadata(n.Metadata)
		dns := ""
		if entries := dnsByNode[n.ID]; len(entries) > 0 {
			dns = entries[0]
		}
		slotsTotal := md.SlotsTotal
		if slotsTotal <= 0 {
			slotsTotal = n.CapacityScore
		}
		if slotsTotal < 0 {
			slotsTotal = 0
		}
		slotsUsed := md.SlotsUsed
		if slotsUsed < 0 {
			slotsUsed = 0
		}
		slotsFree := md.SlotsFree
		if slotsFree < 0 && slotsTotal > 0 {
			slotsFree = slotsTotal - slotsUsed
		}
		if slotsFree < 0 {
			slotsFree = 0
		}
		heartbeatOnline, offlineReason := computeHeartbeatState(now, n.LastHeartbeatAt, n.Status, timeoutSec, md.LastError)
		effectiveStatus := "OFFLINE"
		if heartbeatOnline {
			effectiveStatus = "ONLINE"
		}
		usersTotal := firstPositive(md.UsersTotal, slotsTotal)
		usersOnline := firstPositive(md.UsersOnline, 0)
		if slotsLoaded {
			usersOnline = lbUsersOnlineByID[n.ID]
		}
		if usersOnline <= 0 && slotsUsed > 0 {
			usersOnline = slotsUsed
		}
		openConnections := firstPositive(md.OpenConnections, slotsUsed)
		if slotsLoaded {
			openConnections = lbOpenConnectionsByID[n.ID]
		}
		usersOffline := usersTotal - usersOnline
		if usersOffline < 0 {
			usersOffline = 0
		}
		streamCounts, streamErr := s.repo.GetLBStreamRuntimeCounts(r.Context(), n.ID)
		if streamErr != nil {
			streamCounts = storage.LBStreamRuntimeCounts{}
		}
		publicIP := s.lbPublicIPForDisplay(n)
		pingTarget := firstNonEmpty(publicIP, strings.TrimSpace(dns), strings.TrimSpace(n.Name))
		pingMS := probePingMs(pingTarget)
		items = append(items, AdminServerItem{
			ID:                      fmt.Sprintf("lb:%d", n.ID),
			Name:                    n.Name,
			Role:                    "LB",
			DNS:                     dns,
			DNSActive:               dns,
			PublicIP:                publicIP,
			Status:                  effectiveStatus,
			HeartbeatOnline:         heartbeatOnline,
			OfflineReason:           offlineReason,
			LastError:               md.LastError,
			SSHPort:                 n.SSHPort,
			StreamHTTPPort:          firstNonEmpty(md.StreamHTTPPort, "80"),
			StreamHTTPSPort:         firstNonEmpty(md.StreamHTTPSPort, "443"),
			StreamHTTPEnabled:       firstNonNilBool(md.StreamHTTPEnabled, true),
			StreamHTTPSEnabled:      firstNonNilBool(md.StreamHTTPSEnabled, true),
			CPUCores:                md.CPUCores,
			CPUPercent:              md.CPUPercent,
			RAMUsedMB:               md.RAMUsedMB,
			RAMTotalMB:              md.RAMTotalMB,
			DiskUsedGB:              md.DiskUsedGB,
			DiskTotalGB:             md.DiskTotalGB,
			SlotsUsed:               slotsUsed,
			SlotsFree:               slotsFree,
			SlotsTotal:              slotsTotal,
			NetworkInMbps:           fmt.Sprintf("%.1f", md.NetworkInMbps),
			NetworkOutMbps:          fmt.Sprintf("%.1f", md.NetworkOutMbps),
			BandwidthMbps:           firstPositive(md.BandwidthMbps, s.cfg.LBBandwidthMbps),
			OpenConnections:         openConnections,
			UsersTotal:              usersTotal,
			UsersOnline:             usersOnline,
			UsersOffline:            usersOffline,
			StreamsTotal:            streamCounts.Total,
			StreamsOnline:           streamCounts.Online,
			StreamsOffline:          streamCounts.Offline,
			StreamsOnDemand:         streamCounts.OnDemand,
			PingMs:                  pingMS,
			StreamMonitorApplyNonce: md.StreamMonitorApplyNonce,
			WatchdogApplyNonce:      md.WatchdogApplyNonce,
			LastHeartbeatAt:         n.LastHeartbeatAt,
			CodeVersion:             md.CodeVersion,
			UpdateNeeded:            mainVersion != "" && !buildinfo.SameVersion(md.CodeVersion, mainVersion),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"count": len(items),
	})
}

func (s *Server) handleAdminServerFFmpegUpdate(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet {
		if job, found := s.currentFFmpegBulkJob(); found {
			writeJSON(w, http.StatusOK, job)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "idle"})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ServerID string `json:"server_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.TrimSpace(req.ServerID)
	if target == "" {
		target = "main"
	}
	if target == "all" || target == "lb:all" {
		if job, found := s.currentFFmpegBulkJob(); found && job.Status == "running" {
			writeJSON(w, http.StatusAccepted, map[string]any{
				"job_id": job.ID,
				"status": job.Status,
			})
			return
		}
		job := s.newFFmpegUpdateJob("bulk lb update queued", "lbupdbulk")
		s.setFFmpegBulkJobID(job.ID)
		go s.runBulkLBUpdateJob(job.ID)
		writeJSON(w, http.StatusAccepted, map[string]any{
			"job_id": job.ID,
			"status": job.Status,
		})
		return
	}
	if strings.HasPrefix(target, "lb:") {
		job := s.newFFmpegUpdateJob("lb update queued for "+target, "lbupd")
		go s.runFFmpegUpdateJob(job.ID, target)
		writeJSON(w, http.StatusAccepted, map[string]any{
			"job_id": job.ID,
			"status": job.Status,
		})
		return
	}
	command := "git pull && bash scripts/reconcile.sh"
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "queued",
		"mode":    "manual",
		"message": "Run the command on target server to apply ffmpeg binary update.",
		"command": command,
	})
}

func (s *Server) handleAdminServerReboot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ServerID string `json:"server_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.TrimSpace(req.ServerID)
	if target == "" {
		target = "main"
	}
	if target == "main" {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "queued",
			"mode":    "manual",
			"message": "MAIN reboot must be executed on host. Run command below on MAIN host shell.",
			"command": "sudo reboot",
		})
		return
	}
	lbID, err := parseLBServerID(target)
	if err != nil {
		http.Error(w, "invalid lb server id", http.StatusBadRequest)
		return
	}
	remoteBody := "nohup sh -c 'sleep 2; (systemctl reboot || reboot || shutdown -r now)' >/dev/null 2>&1 & echo reboot-scheduled"
	out, runErr := s.runLBSSH(r.Context(), lbID, "bash -lc "+shellSingleQuote(remoteBody), 20*time.Second)
	if runErr != nil && !isExpectedSSHDisconnect(runErr) {
		http.Error(w, "failed to reboot lb via ssh: "+runErr.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "queued",
		"mode":             "ssh",
		"message":          "LB reboot scheduled.",
		"executed_command": remoteBody,
		"output":           strings.TrimSpace(out),
	})
}

func (s *Server) handleAdminServerRestartContainers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ServerID string `json:"server_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.TrimSpace(req.ServerID)
	if target == "" {
		target = "main"
	}
	if target == "main" {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "queued",
			"mode":    "manual",
			"message": "MAIN container restart must be executed on host. Run command below on MAIN host shell.",
			"command": "cd /root/kalyx && (docker compose restart || docker-compose restart)",
		})
		return
	}
	lbID, err := parseLBServerID(target)
	if err != nil {
		http.Error(w, "invalid lb server id", http.StatusBadRequest)
		return
	}
	remoteBody := strings.TrimSpace(`
set -e
cd /root/kalyx 2>/dev/null || cd "$HOME/kalyx"
if docker compose version >/dev/null 2>&1; then
  docker compose -f docker-compose.lb.yml restart
elif command -v docker-compose >/dev/null 2>&1; then
  docker-compose -f docker-compose.lb.yml restart
else
  echo DOCKER_COMPOSE_V2_REQUIRED
  exit 1
fi
echo lb-containers-restarted
`)
	out, runErr := s.runLBSSH(r.Context(), lbID, "bash -lc "+shellSingleQuote(remoteBody), 2*time.Minute)
	if runErr != nil {
		http.Error(w, "failed to restart lb containers via ssh: "+runErr.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "queued",
		"mode":             "ssh",
		"message":          "LB containers restarted.",
		"executed_command": remoteBody,
		"output":           strings.TrimSpace(out),
	})
}

func (s *Server) handleAdminServerRecoverStack(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ServerID string `json:"server_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.TrimSpace(req.ServerID)
	if target == "" || target == "main" {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "queued",
			"mode":    "manual",
			"message": "MAIN stack recover must be executed on host. Run command below on MAIN host shell.",
			"command": "cd /root/kalyx && docker start kalyx-postgres kalyx-redis kalyx-api kalyx-ui kalyx-nginx kalyx-session-manager kalyx-worker kalyx-main-agent >/dev/null 2>&1 || true",
		})
		return
	}
	lbID, err := parseLBServerID(target)
	if err != nil {
		http.Error(w, "invalid lb server id", http.StatusBadRequest)
		return
	}
	var logs []string
	if recErr := s.recoverDeadLBAgent(r.Context(), lbID, func(line string) {
		line = strings.TrimSpace(line)
		if line != "" {
			logs = append(logs, line)
		}
	}); recErr != nil {
		http.Error(w, "failed to recover lb stack via ssh: "+recErr.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "ok",
		"mode":             "ssh",
		"message":          "LB stack recover started (docker start, no rebuild).",
		"executed_command": lbRecoverStackShell,
		"output":           strings.Join(logs, "\n"),
	})
}

func isExpectedSSHDisconnect(err error) bool {
	if err == nil {
		return false
	}
	raw := strings.ToLower(strings.TrimSpace(err.Error()))
	if raw == "" {
		return false
	}
	return strings.Contains(raw, "connection closed") ||
		strings.Contains(raw, "connection reset by peer") ||
		strings.Contains(raw, "broken pipe") ||
		strings.Contains(raw, "exit status 255")
}

func (s *Server) selectLBTLSDomain(ctx context.Context, lbID int64) (string, bool, error) {
	node, err := s.repo.GetLBNodeByID(ctx, lbID)
	if err != nil {
		return "", false, err
	}
	entries, err := s.repo.ListDNSEntries(ctx)
	if err == nil {
		var activeHost string
		var anyHost string
		for _, e := range entries {
			if e.LBNodeID == nil || *e.LBNodeID != lbID {
				continue
			}
			host := strings.TrimSpace(e.Hostname)
			if host == "" {
				continue
			}
			if anyHost == "" {
				anyHost = host
			}
			if strings.EqualFold(strings.TrimSpace(e.State), "ACTIVE") && activeHost == "" {
				activeHost = host
			}
		}
		candidate := activeHost
		if candidate == "" {
			candidate = anyHost
		}
		if isLetsEncryptCapableHost(candidate) {
			return candidate, true, nil
		}
	}
	fallback := strings.TrimSpace(node.PublicIP)
	if fallback == "" {
		fallback = strings.TrimSpace(node.Name)
	}
	if fallback == "" {
		return "", false, fmt.Errorf("missing fallback host for lb:%d", lbID)
	}
	fallback = strings.ReplaceAll(fallback, " ", "")
	return fallback, false, nil
}

func isLetsEncryptCapableHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil {
		return false
	}
	re := regexp.MustCompile(`^[a-z0-9.-]+$`)
	if !re.MatchString(host) {
		return false
	}
	return strings.Contains(host, ".")
}

func (s *Server) detectMainRepoOriginURL() string {
	candidates := []string{"/app", "."}
	for _, dir := range candidates {
		out, err := exec.Command("git", "-C", dir, "config", "--get", "remote.origin.url").CombinedOutput()
		if err != nil {
			continue
		}
		v := strings.TrimSpace(string(out))
		if v != "" {
			return normalizeRepoURLForRemote(v)
		}
	}
	return "https://github.com/mirelsen/kalyx.git"
}

func normalizeRepoURLForRemote(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "https://github.com/mirelsen/kalyx.git"
	}
	// Convert GitHub SSH URLs to HTTPS so LB update works without SSH keys.
	if strings.HasPrefix(v, "git@github.com:") {
		return "https://github.com/" + strings.TrimPrefix(v, "git@github.com:")
	}
	if strings.HasPrefix(v, "ssh://git@github.com/") {
		return "https://github.com/" + strings.TrimPrefix(v, "ssh://git@github.com/")
	}
	return v
}

func sanitizeForShellSingleQuoted(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	// Keep command simple and avoid quote breakouts for inserted literals.
	return strings.ReplaceAll(s, "'", "")
}

func (s *Server) handleAdminServerByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/servers/"), "/")
	if id == "" {
		http.Error(w, "missing server id", http.StatusBadRequest)
		return
	}
	if id == "main" {
		http.Error(w, "main server cannot be deleted", http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(id, "lb:") {
		http.Error(w, "unsupported server id", http.StatusBadRequest)
		return
	}
	raw := strings.TrimPrefix(id, "lb:")
	lbID, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || lbID <= 0 {
		http.Error(w, "invalid lb id", http.StatusBadRequest)
		return
	}

	// Best-effort uninstall via SSH, then always remove from DB.
	// An unreachable host (failed install, wrong IP, closed port) must still
	// be deletable from the panel so it can be provisioned again.
	node, err := s.repo.GetLBNodeByID(r.Context(), lbID)
	if err != nil {
		http.Error(w, "failed to find lb node", http.StatusInternalServerError)
		return
	}
	if isMainDeliveryNode(node) {
		http.Error(w, "main server cannot be deleted", http.StatusBadRequest)
		return
	}
	host := strings.TrimSpace(node.PublicIP)
	sshPort := node.SSHPort
	if sshPort <= 0 {
		sshPort = 22
	}
	if host != "" {
		if _, statErr := os.Stat(s.provisionSSHKey); statErr == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			sshTarget := "root@" + host
			remoteCmd := "bash -lc 'set -e; " +
				"cd \"$HOME/kalyx\" 2>/dev/null || cd /root/kalyx 2>/dev/null || true; " +
				"compose(){ if docker compose version >/dev/null 2>&1; then docker compose \"$@\"; elif command -v docker-compose >/dev/null 2>&1; then docker-compose \"$@\"; else return 0; fi; }; " +
				"if [ -f docker-compose.lb.yml ]; then compose -f docker-compose.lb.yml down -v --remove-orphans || true; fi; " +
				"if [ -f docker-compose.yml ]; then compose down -v --remove-orphans || true; fi; " +
				"rm -rf \"$HOME/kalyx\" /root/kalyx || true; " +
				"echo UNINSTALL_OK'"
			cmd := exec.CommandContext(ctx,
				"ssh",
				"-i", s.provisionSSHKey,
				"-o", "StrictHostKeyChecking=no",
				"-o", "BatchMode=yes",
				"-o", "ConnectTimeout=8",
				"-p", strconv.Itoa(sshPort),
				sshTarget,
				remoteCmd,
			)
			if out, sshErr := cmd.CombinedOutput(); sshErr != nil {
				msg := strings.TrimSpace(string(out))
				if msg == "" {
					msg = sshErr.Error()
				}
				log.Printf("lb delete: ssh uninstall skipped lb_id=%d host=%s err=%s", lbID, host, msg)
			}
			cancel()
		}
	}

	if err := s.repo.DeleteLBNodeByID(r.Context(), lbID); err != nil {
		http.Error(w, "failed to delete lb node", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminProvisionLB(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	var req struct {
		Host       string `json:"host"`
		SSHPort    int    `json:"ssh_port"`
		NewSSHPort int    `json:"new_ssh_port"`
		RootPass   string `json:"root_password"`
		LBNodeName string `json:"lb_node_name"`
		LBPublicIP string `json:"lb_public_ip"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	req.Host = strings.TrimSpace(req.Host)
	req.RootPass = strings.TrimSpace(req.RootPass)
	req.LBNodeName = strings.TrimSpace(req.LBNodeName)
	req.LBPublicIP = strings.TrimSpace(req.LBPublicIP)
	if req.Host == "" || req.RootPass == "" {
		http.Error(w, "host and root_password are required", http.StatusBadRequest)
		return
	}
	if req.SSHPort <= 0 {
		req.SSHPort = 22
	}
	if req.NewSSHPort < 0 || req.NewSSHPort > 65535 {
		http.Error(w, "invalid new_ssh_port", http.StatusBadRequest)
		return
	}
	if req.LBNodeName == "" {
		req.LBNodeName = "lb-" + strings.ReplaceAll(req.Host, ".", "-")
	}
	if req.LBPublicIP == "" {
		req.LBPublicIP = req.Host
	}

	job := s.newProvisionJob()
	go s.runProvisionLB(job.ID, req.Host, req.SSHPort, req.NewSSHPort, req.RootPass, req.LBNodeName, req.LBPublicIP)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id": job.ID,
		"status": job.Status,
	})
}

func (s *Server) handleAdminProvisionLBByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/servers/provision-lb/"), "/")
	if id == "" {
		http.Error(w, "missing job id", http.StatusBadRequest)
		return
	}
	job, found := s.getProvisionJob(id)
	if !found {
		http.Error(w, "job not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleAdminProxies(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		items, err := s.repo.ListProxyNodes(r.Context())
		if err != nil {
			http.Error(w, "failed to list proxy nodes", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req struct {
			Name            string         `json:"name"`
			Host            string         `json:"host"`
			PublicIP        string         `json:"public_ip"`
			SSHPort         int            `json:"ssh_port"`
			Status          string         `json:"status"`
			MainDNSUpstream string         `json:"main_dns_upstream"`
			Metadata        map[string]any `json:"metadata"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		req.Name = strings.TrimSpace(req.Name)
		req.Host = strings.TrimSpace(req.Host)
		req.PublicIP = strings.TrimSpace(req.PublicIP)
		req.MainDNSUpstream = strings.TrimSpace(req.MainDNSUpstream)
		if req.Name == "" || req.Host == "" {
			http.Error(w, "name and host are required", http.StatusBadRequest)
			return
		}
		metadata := map[string]any{}
		for k, v := range req.Metadata {
			metadata[k] = v
		}
		if req.MainDNSUpstream != "" {
			upstreamHost, err := normalizeProxyUpstreamHost(req.MainDNSUpstream)
			if err != nil {
				http.Error(w, "invalid main_dns_upstream", http.StatusBadRequest)
				return
			}
			metadata["main_dns_upstream"] = upstreamHost
		}
		payload, _ := json.Marshal(metadata)
		item, err := s.repo.UpsertProxyNode(r.Context(), storage.UpsertProxyNodeInput{
			Name:     req.Name,
			Host:     req.Host,
			PublicIP: req.PublicIP,
			SSHPort:  req.SSHPort,
			Status:   strings.ToUpper(strings.TrimSpace(req.Status)),
			Metadata: string(payload),
		})
		if err != nil {
			http.Error(w, "failed to upsert proxy node", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminProxyByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	id, err := extractID(r.URL.Path, "/api/admin/proxies/")
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodGet:
		item, err := s.repo.GetProxyNodeByID(r.Context(), id)
		if err != nil {
			http.Error(w, "proxy node not found", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, item)
	case http.MethodPatch:
		item, err := s.repo.GetProxyNodeByID(r.Context(), id)
		if err != nil {
			http.Error(w, "proxy node not found", http.StatusNotFound)
			return
		}
		var req struct {
			Name               *string        `json:"name"`
			Host               *string        `json:"host"`
			PublicIP           *string        `json:"public_ip"`
			SSHPort            *int           `json:"ssh_port"`
			Status             *string        `json:"status"`
			MainDNSUpstream    *string        `json:"main_dns_upstream"`
			SetMainDNSUpstream bool           `json:"set_main_dns_upstream"`
			Metadata           map[string]any `json:"metadata"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		metadata := parseProxyMetadata(item.Metadata)
		for k, v := range req.Metadata {
			metadata[k] = v
		}
		if req.SetMainDNSUpstream {
			if req.MainDNSUpstream == nil || strings.TrimSpace(*req.MainDNSUpstream) == "" {
				delete(metadata, "main_dns_upstream")
			} else {
				upstreamHost, err := normalizeProxyUpstreamHost(*req.MainDNSUpstream)
				if err != nil {
					http.Error(w, "invalid main_dns_upstream", http.StatusBadRequest)
					return
				}
				metadata["main_dns_upstream"] = upstreamHost
			}
		}
		metadataPayload, _ := json.Marshal(metadata)
		next := storage.UpsertProxyNodeInput{
			Name:     item.Name,
			Host:     item.Host,
			PublicIP: item.PublicIP,
			SSHPort:  item.SSHPort,
			Status:   item.Status,
			Metadata: string(metadataPayload),
		}
		if req.Name != nil {
			next.Name = strings.TrimSpace(*req.Name)
		}
		if req.Host != nil {
			next.Host = strings.TrimSpace(*req.Host)
		}
		if req.PublicIP != nil {
			next.PublicIP = strings.TrimSpace(*req.PublicIP)
		}
		if req.SSHPort != nil {
			next.SSHPort = *req.SSHPort
		}
		if req.Status != nil {
			next.Status = strings.ToUpper(strings.TrimSpace(*req.Status))
		}
		if err := s.repo.UpdateProxyNode(r.Context(), id, next); err != nil {
			http.Error(w, "failed to update proxy node", http.StatusBadRequest)
			return
		}
		updated, err := s.repo.GetProxyNodeByID(r.Context(), id)
		if err != nil {
			http.Error(w, "failed to read proxy node", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, updated)
	case http.MethodDelete:
		node, err := s.repo.GetProxyNodeByID(r.Context(), id)
		if err != nil {
			http.Error(w, "proxy node not found", http.StatusNotFound)
			return
		}
		remoteBody := "set -e; systemctl stop nginx >/dev/null 2>&1 || true; rm -f /etc/nginx/sites-enabled/kalyx-proxy.conf /etc/nginx/sites-available/kalyx-proxy.conf; nginx -t >/dev/null 2>&1 && systemctl reload nginx >/dev/null 2>&1 || true; echo UNINSTALL_OK"
		if _, runErr := s.runProxySSH(r.Context(), node, "bash -lc "+shellSingleQuote(remoteBody), 40*time.Second); runErr != nil {
			http.Error(w, "uninstall via ssh failed: "+runErr.Error(), http.StatusBadGateway)
			return
		}
		if err := s.repo.DeleteProxyNodeByID(r.Context(), id); err != nil {
			http.Error(w, "failed to delete proxy node", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminProvisionProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		Host              string `json:"host"`
		SSHPort           int    `json:"ssh_port"`
		NewSSHPort        int    `json:"new_ssh_port"`
		RootPass          string `json:"root_password"`
		ProxyName         string `json:"proxy_name"`
		ProxyPublicIP     string `json:"proxy_public_ip"`
		MainDNSUpstream   string `json:"main_dns_upstream"`
		UpstreamKind      string `json:"upstream_kind"`
		UpstreamLBID      int64  `json:"upstream_lb_id"`
		UpstreamHTTPSPort int    `json:"upstream_https_port"`
		DisableHTTP       bool   `json:"disable_http_listener"`
		HTTPSPort         int    `json:"https_port"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	req.Host = strings.TrimSpace(req.Host)
	req.RootPass = strings.TrimSpace(req.RootPass)
	req.ProxyName = strings.TrimSpace(req.ProxyName)
	req.ProxyPublicIP = strings.TrimSpace(req.ProxyPublicIP)
	req.MainDNSUpstream = strings.TrimSpace(req.MainDNSUpstream)
	if req.Host == "" || req.RootPass == "" {
		http.Error(w, "host and root_password are required", http.StatusBadRequest)
		return
	}
	if req.SSHPort <= 0 {
		req.SSHPort = 22
	}
	if req.NewSSHPort < 0 || req.NewSSHPort > 65535 {
		http.Error(w, "invalid new_ssh_port", http.StatusBadRequest)
		return
	}
	if req.ProxyName == "" {
		req.ProxyName = "proxy-" + strings.ReplaceAll(req.Host, ".", "-")
	}
	if req.ProxyPublicIP == "" {
		req.ProxyPublicIP = req.Host
	}
	upstreamHost := strings.TrimSpace(req.MainDNSUpstream)
	if upstreamHost == "" {
		upstreamHost = s.resolveDefaultProxyMainUpstream(r.Context())
	}
	upstreamHost, err := normalizeProxyUpstreamHost(upstreamHost)
	if err != nil {
		http.Error(w, "invalid main_dns_upstream", http.StatusBadRequest)
		return
	}
	upstreamHTTPSPort := normalizePortOrDefault(req.UpstreamHTTPSPort, 443)
	httpsPort := normalizePortOrDefault(req.HTTPSPort, 443)
	upstreamKind := strings.ToLower(strings.TrimSpace(req.UpstreamKind))
	if upstreamKind != "lb" {
		upstreamKind = "main"
	}
	if upstreamKind == "lb" && req.UpstreamLBID <= 0 {
		http.Error(w, "upstream_lb_id is required", http.StatusBadRequest)
		return
	}
	job := s.newProvisionJob()
	go s.runProvisionProxy(job.ID, req.Host, req.SSHPort, req.NewSSHPort, req.RootPass, req.ProxyName, req.ProxyPublicIP, upstreamHost, upstreamHTTPSPort, req.DisableHTTP, httpsPort, upstreamKind, req.UpstreamLBID)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id":              job.ID,
		"status":              job.Status,
		"main_dns_upstream":   upstreamHost,
		"upstream_https_port": upstreamHTTPSPort,
		"disable_http":        req.DisableHTTP,
		"https_port":          httpsPort,
	})
}

func (s *Server) handleAdminProvisionProxyByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/proxies/provision/"), "/")
	if id == "" {
		http.Error(w, "missing job id", http.StatusBadRequest)
		return
	}
	job, found := s.getProvisionJob(id)
	if !found {
		http.Error(w, "job not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleAdminProxyReboot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ProxyID int64 `json:"proxy_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.ProxyID <= 0 {
		http.Error(w, "invalid proxy_id", http.StatusBadRequest)
		return
	}
	node, err := s.repo.GetProxyNodeByID(r.Context(), req.ProxyID)
	if err != nil {
		http.Error(w, "proxy node not found", http.StatusNotFound)
		return
	}
	remoteBody := "nohup sh -c 'sleep 2; (systemctl reboot || reboot || shutdown -r now)' >/dev/null 2>&1 & echo reboot-scheduled"
	out, runErr := s.runProxySSH(r.Context(), node, "bash -lc "+shellSingleQuote(remoteBody), 20*time.Second)
	if runErr != nil && !isExpectedSSHDisconnect(runErr) {
		http.Error(w, "failed to reboot proxy via ssh: "+runErr.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "queued",
		"mode":             "ssh",
		"message":          "Proxy reboot scheduled.",
		"executed_command": remoteBody,
		"output":           strings.TrimSpace(out),
	})
}

func (s *Server) handleAdminProxyExecLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ProxyID int64 `json:"proxy_id"`
		Lines   int   `json:"lines"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.ProxyID <= 0 {
		http.Error(w, "invalid proxy_id", http.StatusBadRequest)
		return
	}
	if req.Lines <= 0 {
		req.Lines = 120
	}
	if req.Lines > 2000 {
		req.Lines = 2000
	}
	node, err := s.repo.GetProxyNodeByID(r.Context(), req.ProxyID)
	if err != nil {
		http.Error(w, "proxy node not found", http.StatusNotFound)
		return
	}
	remoteBody := fmt.Sprintf("set -e; n=%d; echo '=== /var/log/nginx/error.log ==='; tail -n \"$n\" /var/log/nginx/error.log 2>/dev/null || true; echo; echo '=== /var/log/nginx/access.log ==='; tail -n \"$n\" /var/log/nginx/access.log 2>/dev/null || true", req.Lines)
	out, runErr := s.runProxySSH(r.Context(), node, "bash -lc "+shellSingleQuote(remoteBody), 30*time.Second)
	if runErr != nil {
		http.Error(w, "failed to read proxy logs: "+runErr.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"proxy_id": req.ProxyID,
		"lines":    req.Lines,
		"output":   out,
	})
}

func (s *Server) handleAdminProxyApplySettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ProxyID              int64  `json:"proxy_id"`
		MainDNSUpstream      string `json:"main_dns_upstream"`
		UseMainStreamDNS     bool   `json:"use_main_stream_dns"`
		UpstreamKind         string `json:"upstream_kind"`
		UpstreamLBID         int64  `json:"upstream_lb_id"`
		SetUpstreamTarget    bool   `json:"set_upstream_target"`
		UpstreamHTTPSPort    int    `json:"upstream_https_port"`
		SetUpstreamHTTPSPort bool   `json:"set_upstream_https_port"`
		DisableHTTPListener  bool   `json:"disable_http_listener"`
		SetDisableHTTP       bool   `json:"set_disable_http_listener"`
		HTTPSPort            int    `json:"https_port"`
		SetHTTPSPort         bool   `json:"set_https_port"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.ProxyID <= 0 {
		http.Error(w, "invalid proxy_id", http.StatusBadRequest)
		return
	}
	node, err := s.repo.GetProxyNodeByID(r.Context(), req.ProxyID)
	if err != nil {
		http.Error(w, "proxy node not found", http.StatusNotFound)
		return
	}
	metadata := parseProxyMetadata(node.Metadata)
	upstream := strings.TrimSpace(req.MainDNSUpstream)
	if req.UseMainStreamDNS {
		upstream = s.resolveDefaultProxyMainUpstream(r.Context())
	}
	if upstream == "" {
		upstream = strings.TrimSpace(fmt.Sprintf("%v", metadata["main_dns_upstream"]))
	}
	if upstream == "" {
		upstream = s.resolveDefaultProxyMainUpstream(r.Context())
	}
	upstream, err = normalizeProxyUpstreamHost(upstream)
	if err != nil {
		http.Error(w, "invalid main_dns_upstream", http.StatusBadRequest)
		return
	}
	metadata["main_dns_upstream"] = upstream
	upstreamHTTPSPort := metadataInt(metadata, "upstream_https_port", 443)
	if req.SetUpstreamHTTPSPort {
		upstreamHTTPSPort = normalizePortOrDefault(req.UpstreamHTTPSPort, 443)
	}
	metadata["upstream_https_port"] = upstreamHTTPSPort
	disableHTTP := metadataBool(metadata, "disable_http_listener", false)
	if req.SetDisableHTTP {
		disableHTTP = req.DisableHTTPListener
	}
	metadata["disable_http_listener"] = disableHTTP
	httpsPort := metadataInt(metadata, "https_port", 443)
	if req.SetHTTPSPort {
		httpsPort = normalizePortOrDefault(req.HTTPSPort, 443)
	}
	metadata["https_port"] = httpsPort
	if req.SetUpstreamTarget {
		kind := strings.ToLower(strings.TrimSpace(req.UpstreamKind))
		if kind != "lb" {
			kind = "main"
		}
		metadata["upstream_kind"] = kind
		if kind == "lb" {
			if req.UpstreamLBID <= 0 {
				http.Error(w, "upstream_lb_id is required", http.StatusBadRequest)
				return
			}
			if _, lbErr := s.repo.GetLBNodeByID(r.Context(), req.UpstreamLBID); lbErr != nil {
				http.Error(w, "upstream lb not found", http.StatusBadRequest)
				return
			}
			metadata["upstream_lb_id"] = req.UpstreamLBID
			metadata["provision_mode"] = "proxy-to-lb-stream"
		} else {
			delete(metadata, "upstream_lb_id")
			metadata["provision_mode"] = "proxy-to-main-stream"
		}
	}
	tlsHost := strings.TrimSpace(fmt.Sprintf("%v", metadata["tls_dns_host"]))
	if tlsHost == "<nil>" {
		tlsHost = ""
	}
	metadataPayload, _ := json.Marshal(metadata)
	if err := s.repo.UpdateProxyNode(r.Context(), node.ID, storage.UpsertProxyNodeInput{
		Name:     node.Name,
		Host:     node.Host,
		PublicIP: node.PublicIP,
		SSHPort:  node.SSHPort,
		Status:   node.Status,
		Metadata: string(metadataPayload),
	}); err != nil {
		http.Error(w, "failed to persist proxy settings", http.StatusInternalServerError)
		return
	}
	node, _ = s.repo.GetProxyNodeByID(r.Context(), node.ID)
	out, runErr := s.applyProxyNginxConfig(r.Context(), node, upstream, upstreamHTTPSPort, tlsHost, disableHTTP, httpsPort, false)
	if runErr != nil {
		http.Error(w, "failed to apply proxy settings: "+runErr.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":                "ok",
		"proxy_id":              node.ID,
		"main_dns_upstream":     upstream,
		"upstream_https_port":   upstreamHTTPSPort,
		"disable_http_listener": disableHTTP,
		"https_port":            httpsPort,
		"tls_dns_host":          tlsHost,
		"output":                out,
	})
}

func (s *Server) handleAdminProxyInstallCert(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ProxyID    int64 `json:"proxy_id"`
		DNSEntryID int64 `json:"dns_entry_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.ProxyID <= 0 || req.DNSEntryID <= 0 {
		http.Error(w, "proxy_id and dns_entry_id are required", http.StatusBadRequest)
		return
	}
	node, err := s.repo.GetProxyNodeByID(r.Context(), req.ProxyID)
	if err != nil {
		http.Error(w, "proxy node not found", http.StatusNotFound)
		return
	}
	dnsEntry, err := s.repo.GetDNSEntryByID(r.Context(), req.DNSEntryID)
	if err != nil {
		http.Error(w, "dns entry not found", http.StatusNotFound)
		return
	}
	if dnsEntry.ProxyNodeID == nil || *dnsEntry.ProxyNodeID != req.ProxyID {
		http.Error(w, "dns entry is not attached to selected proxy", http.StatusBadRequest)
		return
	}
	dnsHost := strings.TrimSpace(dnsEntry.Hostname)
	if !isLetsEncryptCapableHost(dnsHost) {
		http.Error(w, "dns hostname is not valid for letsencrypt", http.StatusBadRequest)
		return
	}
	metadata := parseProxyMetadata(node.Metadata)
	upstream := strings.TrimSpace(fmt.Sprintf("%v", metadata["main_dns_upstream"]))
	if upstream == "" || upstream == "<nil>" {
		upstream = s.resolveDefaultProxyMainUpstream(r.Context())
	}
	upstream, err = normalizeProxyUpstreamHost(upstream)
	if err != nil {
		http.Error(w, "invalid proxy upstream", http.StatusBadRequest)
		return
	}
	upstreamHTTPSPort := metadataInt(metadata, "upstream_https_port", 443)
	disableHTTP := metadataBool(metadata, "disable_http_listener", false)
	httpsPort := metadataInt(metadata, "https_port", 443)
	if _, runErr := s.applyProxyNginxConfig(r.Context(), node, upstream, upstreamHTTPSPort, "", disableHTTP, httpsPort, true); runErr != nil {
		http.Error(w, "failed to prepare nginx http config: "+runErr.Error(), http.StatusBadGateway)
		return
	}
	certCmd := strings.TrimSpace(fmt.Sprintf(`
set -e
export DEBIAN_FRONTEND=noninteractive
HOST=%s
if ! command -v certbot >/dev/null 2>&1; then
  apt-get -o Dpkg::Lock::Timeout=120 -y update
  apt-get -o Dpkg::Lock::Timeout=120 -y install certbot
fi
mkdir -p /var/www/certbot
certbot certonly --webroot -w /var/www/certbot -d "$HOST" --register-unsafely-without-email --agree-tos --non-interactive --keep-until-expiring
`, shellSingleQuote(dnsHost)))
	out, runErr := s.runProxySSH(r.Context(), node, "bash -lc "+shellSingleQuote(certCmd), 3*time.Minute)
	if runErr != nil {
		http.Error(w, "failed to install cert: "+runErr.Error(), http.StatusBadGateway)
		return
	}
	metadata["main_dns_upstream"] = upstream
	metadata["upstream_https_port"] = upstreamHTTPSPort
	metadata["disable_http_listener"] = disableHTTP
	metadata["https_port"] = httpsPort
	metadata["tls_dns_host"] = dnsHost
	metadata["tls_enabled"] = true
	metadataPayload, _ := json.Marshal(metadata)
	if err := s.repo.UpdateProxyNode(r.Context(), node.ID, storage.UpsertProxyNodeInput{
		Name:     node.Name,
		Host:     node.Host,
		PublicIP: node.PublicIP,
		SSHPort:  node.SSHPort,
		Status:   node.Status,
		Metadata: string(metadataPayload),
	}); err != nil {
		http.Error(w, "failed to persist cert metadata", http.StatusInternalServerError)
		return
	}
	updatedNode, _ := s.repo.GetProxyNodeByID(r.Context(), node.ID)
	applyOut, applyErr := s.applyProxyNginxConfig(r.Context(), updatedNode, upstream, upstreamHTTPSPort, dnsHost, disableHTTP, httpsPort, false)
	if applyErr != nil {
		http.Error(w, "cert installed but failed to enable tls config: "+applyErr.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":                "ok",
		"proxy_id":              node.ID,
		"dns_entry_id":          dnsEntry.ID,
		"dns_host":              dnsHost,
		"main_dns_upstream":     upstream,
		"upstream_https_port":   upstreamHTTPSPort,
		"disable_http_listener": disableHTTP,
		"https_port":            httpsPort,
		"cert_output":           out,
		"apply_output":          applyOut,
	})
}

func (s *Server) handleAdminDNSPool(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		items, err := s.repo.ListDNSEntries(r.Context())
		if err != nil {
			http.Error(w, "failed to list dns pool", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req struct {
			Hostname      string     `json:"hostname"`
			LBNodeID      *int64     `json:"lb_node_id"`
			ProxyNodeID   *int64     `json:"proxy_node_id"`
			OwnerUserID   *int64     `json:"owner_user_id"`
			State         string     `json:"state"`
			CooldownUntil *time.Time `json:"cooldown_until"`
			Note          string     `json:"note"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		ownerUserID, ownerErr := s.normalizeDNSOwnerUserID(r.Context(), req.OwnerUserID)
		if ownerErr != nil {
			http.Error(w, ownerErr.Error(), http.StatusBadRequest)
			return
		}
		req.LBNodeID = s.normalizeDNSLBNodeID(r.Context(), req.LBNodeID)
		if scopeErr := s.validateDNSOwnershipScope(r.Context(), 0, ownerUserID, req.LBNodeID, req.ProxyNodeID); scopeErr != nil {
			http.Error(w, scopeErr.Error(), http.StatusBadRequest)
			return
		}
		hostname := storage.NormalizeDNSHostname(req.Hostname)
		if hostname == "" {
			http.Error(w, "hostname is required", http.StatusBadRequest)
			return
		}
		item, err := s.repo.CreateDNSEntry(r.Context(), storage.UpsertDNSEntryInput{
			Hostname:       hostname,
			LBNodeID:       req.LBNodeID,
			ProxyNodeID:    req.ProxyNodeID,
			OwnerUserID:    ownerUserID,
			OwnerUserIDSet: req.OwnerUserID != nil,
			Weight:         1,
			State:          strings.ToUpper(strings.TrimSpace(req.State)),
			CooldownUntil:  req.CooldownUntil,
			Note:           req.Note,
		})
		if err != nil {
			http.Error(w, "failed to create dns pool entry", http.StatusBadRequest)
			return
		}
		if strings.EqualFold(strings.TrimSpace(item.State), "ACTIVE") {
			item = s.adoptMainDeliveryDNSEntry(r.Context(), item)
			_ = s.repo.ActivateDNSEntryUnique(r.Context(), item.ID)
			if active, getErr := s.repo.GetDNSEntryByID(r.Context(), item.ID); getErr == nil {
				active = s.adoptMainDeliveryDNSEntry(r.Context(), active)
				if syncErr := s.syncPublicDomainToDNSEntry(r.Context(), active); syncErr != nil {
					log.Printf("warning: dns create sync failed id=%d hostname=%s err=%v", item.ID, strings.TrimSpace(active.Hostname), syncErr)
				}
			}
		}
		writeJSON(w, http.StatusCreated, item)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) normalizeDNSOwnerUserID(ctx context.Context, ownerUserID *int64) (*int64, error) {
	if ownerUserID == nil || *ownerUserID <= 0 {
		return nil, nil
	}
	owner, err := s.repo.GetUserByID(ctx, *ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("owner user not found")
	}
	role := strings.ToUpper(strings.TrimSpace(owner.Role))
	if role != string(RoleReseller) && role != string(RoleSubreseller) {
		return nil, fmt.Errorf("owner must be reseller/subreseller")
	}
	id := owner.ID
	return &id, nil
}

func (s *Server) validateDNSOwnershipScope(ctx context.Context, entryID int64, ownerUserID *int64, lbNodeID *int64, proxyNodeID *int64) error {
	if ownerUserID == nil {
		return nil
	}
	if lbNodeID != nil && *lbNodeID > 0 {
		return fmt.Errorf("ownership can be set only on MAIN/PROXY dns entries")
	}
	if entryID > 0 {
		entry, err := s.repo.GetDNSEntryByID(ctx, entryID)
		if err != nil {
			return err
		}
		if entry.LBNodeID != nil && *entry.LBNodeID > 0 {
			return fmt.Errorf("ownership can be set only on MAIN/PROXY dns entries")
		}
	}
	return nil
}

func (s *Server) handleAdminDNSPoolByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	id, err := extractID(r.URL.Path, "/api/admin/dns-pool/")
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodDelete {
		if err := s.repo.DeleteDNSEntry(r.Context(), id); err != nil {
			http.Error(w, "failed to delete dns pool entry", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "deleted"})
		return
	}
	if r.Method != http.MethodPatch {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Hostname       string     `json:"hostname"`
		LBNodeID       *int64     `json:"lb_node_id"`
		ProxyNodeID    *int64     `json:"proxy_node_id"`
		OwnerUserID    *int64     `json:"owner_user_id"`
		SetOwnerUserID bool       `json:"set_owner_user_id"`
		State          string     `json:"state"`
		CooldownUntil  *time.Time `json:"cooldown_until"`
		Note           *string    `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	ownerUserID, ownerErr := s.normalizeDNSOwnerUserID(r.Context(), req.OwnerUserID)
	if ownerErr != nil {
		http.Error(w, ownerErr.Error(), http.StatusBadRequest)
		return
	}
	req.LBNodeID = s.normalizeDNSLBNodeID(r.Context(), req.LBNodeID)
	if scopeErr := s.validateDNSOwnershipScope(r.Context(), id, ownerUserID, req.LBNodeID, req.ProxyNodeID); scopeErr != nil {
		http.Error(w, scopeErr.Error(), http.StatusBadRequest)
		return
	}
	normalizedState := strings.ToUpper(strings.TrimSpace(req.State))
	if strings.TrimSpace(req.Hostname) != "" {
		req.Hostname = storage.NormalizeDNSHostname(req.Hostname)
		if req.Hostname == "" {
			http.Error(w, "invalid hostname", http.StatusBadRequest)
			return
		}
	}
	if req.Note != nil && strings.TrimSpace(req.Hostname) == "" && req.LBNodeID == nil && req.ProxyNodeID == nil && req.OwnerUserID == nil && !req.SetOwnerUserID && req.CooldownUntil == nil && normalizedState == "" {
		if err := s.repo.SetDNSEntryNote(r.Context(), id, *req.Note); err != nil {
			http.Error(w, "failed to update dns note", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "updated"})
		return
	}
	isStateOnlyPatch := strings.TrimSpace(req.Hostname) == "" &&
		req.LBNodeID == nil &&
		req.ProxyNodeID == nil &&
		req.OwnerUserID == nil &&
		!req.SetOwnerUserID &&
		req.CooldownUntil == nil &&
		normalizedState != ""
	if isStateOnlyPatch {
		if normalizedState == "ACTIVE" {
			if current, getErr := s.repo.GetDNSEntryByID(r.Context(), id); getErr == nil {
				_ = s.adoptMainDeliveryDNSEntry(r.Context(), current)
			}
			if err := s.repo.ActivateDNSEntryUnique(r.Context(), id); err != nil {
				http.Error(w, "failed to activate dns pool entry", http.StatusInternalServerError)
				return
			}
			if active, getErr := s.repo.GetDNSEntryByID(r.Context(), id); getErr == nil {
				active = s.adoptMainDeliveryDNSEntry(r.Context(), active)
				if syncErr := s.syncPublicDomainToDNSEntry(r.Context(), active); syncErr != nil {
					http.Error(w, "dns activated but failed to sync target host: "+syncErr.Error(), http.StatusBadGateway)
					return
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "updated"})
			return
		}
		if normalizedState == "DISABLED" {
			if err := s.repo.SetDNSEntryState(r.Context(), id, "DISABLED"); err != nil {
				http.Error(w, "failed to disable dns pool entry", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "updated"})
			return
		}
	}
	err = s.repo.UpdateDNSEntry(r.Context(), id, storage.UpsertDNSEntryInput{
		Hostname:       req.Hostname,
		LBNodeID:       req.LBNodeID,
		ProxyNodeID:    req.ProxyNodeID,
		OwnerUserID:    ownerUserID,
		OwnerUserIDSet: req.SetOwnerUserID,
		Weight:         1,
		State:          normalizedState,
		CooldownUntil:  req.CooldownUntil,
	})
	if err != nil {
		http.Error(w, "failed to update dns pool entry", http.StatusInternalServerError)
		return
	}
	if normalizedState == "ACTIVE" {
		if current, getErr := s.repo.GetDNSEntryByID(r.Context(), id); getErr == nil {
			_ = s.adoptMainDeliveryDNSEntry(r.Context(), current)
		}
		_ = s.repo.ActivateDNSEntryUnique(r.Context(), id)
		if active, getErr := s.repo.GetDNSEntryByID(r.Context(), id); getErr == nil {
			active = s.adoptMainDeliveryDNSEntry(r.Context(), active)
			if syncErr := s.syncPublicDomainToDNSEntry(r.Context(), active); syncErr != nil {
				http.Error(w, "dns activated but failed to sync target host: "+syncErr.Error(), http.StatusBadGateway)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "updated"})
}

func (s *Server) handleAdminDNSPoolRotate(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Node string `json:"node"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	scope, lbNodeID, scopeErr := s.resolveDNSNodeScope(r.Context(), req.Node)
	if scopeErr != nil {
		http.Error(w, "invalid node", http.StatusBadRequest)
		return
	}
	next, previous, rotateErr := s.rotateDNSScope(r.Context(), scope, lbNodeID)
	if rotateErr != nil {
		http.Error(w, rotateErr.Error(), http.StatusBadRequest)
		return
	}
	next = s.adoptMainDeliveryDNSEntry(r.Context(), next)
	if syncErr := s.syncPublicDomainToDNSEntry(r.Context(), next); syncErr != nil {
		http.Error(w, "dns rotated but failed to sync target host: "+syncErr.Error(), http.StatusBadGateway)
		return
	}
	_ = s.repo.TouchDNSRotateSetting(r.Context(), scope, time.Now().UTC())
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"node":     scope,
		"previous": previous,
		"active":   next,
	})
}

func (s *Server) rotateDNSScope(ctx context.Context, scope string, lbNodeID *int64) (storage.DNSEntry, *storage.DNSEntry, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	if strings.HasPrefix(scope, "proxy:") {
		proxyID, err := strconv.ParseInt(strings.TrimPrefix(scope, "proxy:"), 10, 64)
		if err != nil || proxyID <= 0 {
			return storage.DNSEntry{}, nil, fmt.Errorf("invalid proxy scope")
		}
		next, previous, rotErr := s.repo.RotateNextProxyDNSEntry(ctx, proxyID)
		if rotErr != nil {
			return next, previous, rotErr
		}
		if node, nodeErr := s.repo.GetProxyNodeByID(ctx, proxyID); nodeErr == nil {
			metadata := parseProxyMetadata(node.Metadata)
			upstream := strings.TrimSpace(fmt.Sprintf("%v", metadata["main_dns_upstream"]))
			tlsHost := strings.TrimSpace(next.Hostname)
			_, _ = s.applyProxyNginxConfig(ctx, node, upstream, metadataInt(metadata, "upstream_https_port", 443), tlsHost, metadataBool(metadata, "disable_http_listener", false), metadataInt(metadata, "https_port", 443), false)
		}
		return next, previous, nil
	}
	return s.rotateNextDNSEntryForScope(ctx, lbNodeID)
}

func (s *Server) rotateNextDNSEntryForScope(ctx context.Context, lbNodeID *int64) (storage.DNSEntry, *storage.DNSEntry, error) {
	// LB rotate keeps existing behavior.
	if lbNodeID != nil {
		return s.repo.RotateNextDNSEntry(ctx, lbNodeID, nil)
	}

	// MAIN rotate must never select the DNS currently used for UI.
	uiDNS := strings.TrimSpace(strings.ToLower(s.readMainSettingsSnapshot().MainUIDNS))
	if uiDNS == "" {
		if v, err := s.repo.GetRuntimeSecret(ctx, "main_ui_dns"); err == nil {
			uiDNS = strings.TrimSpace(strings.ToLower(v))
		}
	}

	entries, err := s.repo.ListDNSEntries(ctx)
	if err != nil {
		return storage.DNSEntry{}, nil, err
	}
	scopeItems := make([]storage.DNSEntry, 0, len(entries))
	eligible := make([]storage.DNSEntry, 0, len(entries))
	var current *storage.DNSEntry
	for i := range entries {
		item := entries[i]
		if !s.dnsEntryIsMainScope(ctx, item) {
			continue
		}
		if item.OwnerUserID != nil {
			continue
		}
		scopeItems = append(scopeItems, item)
		if strings.EqualFold(strings.TrimSpace(item.State), "ACTIVE") {
			cp := item
			if current == nil || cp.ID < current.ID {
				current = &cp
			}
		}
		if uiDNS != "" && strings.EqualFold(strings.TrimSpace(item.Hostname), uiDNS) {
			continue
		}
		eligible = append(eligible, item)
	}
	if len(scopeItems) == 0 {
		return storage.DNSEntry{}, nil, fmt.Errorf("no dns entries available for selected node")
	}
	if len(eligible) == 0 {
		return storage.DNSEntry{}, current, fmt.Errorf("no rotatable main dns entries available (ui dns is reserved)")
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i].ID < eligible[j].ID })

	afterID := int64(0)
	if current != nil {
		afterID = current.ID
	}
	next := eligible[0]
	for _, item := range eligible {
		if item.ID > afterID {
			next = item
			break
		}
	}
	if current != nil && current.ID == next.ID {
		return next, current, nil
	}
	if err := s.repo.ActivateDNSEntryUnique(ctx, next.ID); err != nil {
		return storage.DNSEntry{}, current, err
	}
	updated, getErr := s.repo.GetDNSEntryByID(ctx, next.ID)
	if getErr == nil {
		next = updated
	}
	return next, current, nil
}

func (s *Server) buildLBDNSAliasesCSV(ctx context.Context, lbID int64, preferredHost string) string {
	if lbID <= 0 {
		return strings.TrimSpace(strings.ToLower(preferredHost))
	}
	items, err := s.repo.ListDNSEntries(ctx)
	if err != nil {
		return strings.TrimSpace(strings.ToLower(preferredHost))
	}
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	add := func(raw string) {
		host := strings.TrimSpace(strings.ToLower(raw))
		if host == "" || seen[host] {
			return
		}
		seen[host] = true
		out = append(out, host)
	}
	add(preferredHost)
	for _, item := range items {
		if item.LBNodeID == nil || *item.LBNodeID != lbID {
			continue
		}
		if item.OwnerUserID != nil {
			continue
		}
		add(item.Hostname)
	}
	return strings.Join(out, ",")
}

func (s *Server) buildMainDNSAliasesCSV(ctx context.Context, preferredHost string) string {
	items, err := s.repo.ListDNSEntries(ctx)
	if err != nil {
		return strings.TrimSpace(strings.ToLower(preferredHost))
	}
	mainCfg := s.readMainSettingsSnapshot()
	uiDNS := strings.TrimSpace(strings.ToLower(mainCfg.MainUIDNS))
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	add := func(raw string) {
		host := strings.TrimSpace(strings.ToLower(raw))
		if host == "" || host == uiDNS || seen[host] {
			return
		}
		seen[host] = true
		out = append(out, host)
	}
	add(preferredHost)
	for _, item := range items {
		if !s.dnsEntryIsMainScope(ctx, item) {
			continue
		}
		add(item.Hostname)
	}
	return strings.Join(out, ",")
}

func (s *Server) syncMainDNSAliasesOnly(ctx context.Context) error {
	mainCfg := s.readMainSettingsSnapshot()
	preferredHost := strings.TrimSpace(strings.ToLower(mainCfg.PublicDomain))
	if preferredHost == "" {
		preferredHost = strings.TrimSpace(strings.ToLower(s.cfg.PublicDomain))
	}
	mainAliasesCSV := s.buildMainDNSAliasesCSV(ctx, preferredHost)
	quotedMainAliases := shellSingleQuote(mainAliasesCSV)
	mainBody := "set -e; cd /app; f=.env; " +
		"upsert(){ k=\"$1\"; v=\"$2\"; if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; else echo \"${k}=${v}\" >> \"$f\"; fi; }; " +
		"upsert MAIN_DNS_ALIASES \"${DNS_ALIASES}\"; chmod +x scripts/*.sh; KALYX_RECONCILE_QUICK=1 bash scripts/reconcile.sh"
	mainCmd := "bash -lc " + shellSingleQuote("DNS_ALIASES="+quotedMainAliases+"; "+mainBody)
	_, err := s.runMainLocalApply(ctx, mainCmd, 6*time.Minute)
	return err
}

func (s *Server) handleAdminDNSPoolInstallCert(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		DNSEntryID int64 `json:"dns_entry_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.DNSEntryID <= 0 {
		http.Error(w, "dns_entry_id is required", http.StatusBadRequest)
		return
	}
	entry, err := s.repo.GetDNSEntryByID(r.Context(), req.DNSEntryID)
	if err != nil {
		http.Error(w, "dns entry not found", http.StatusNotFound)
		return
	}
	hostname := storage.NormalizeDNSHostname(entry.Hostname)
	if hostname == "" || strings.Contains(hostname, " ") {
		http.Error(w, "invalid hostname", http.StatusBadRequest)
		return
	}

	const certbotChooseAccount = "le_account=; " +
		"if [ -d \"$le_root/renewal\" ]; then le_account=$(awk -F= '/^[[:space:]]*account[[:space:]]*=/{v=$2; gsub(/[[:space:]]/,\"\",v); if(v!=\"\"){print v; exit}}' \"$le_root\"/renewal/*.conf 2>/dev/null || true); fi; " +
		"if [ -z \"$le_account\" ] && [ -d \"$le_root/accounts\" ]; then le_account=$(find \"$le_root/accounts\" -mindepth 3 -maxdepth 3 -type d -printf '%T@ %f\\n' 2>/dev/null | sort -n | tail -1 | awk '{print $2}'); fi; " +
		"case \"$le_account\" in ''|*[!A-Za-z0-9]*) le_account=;; esac; " +
		"acc_args=; if [ -n \"$le_account\" ]; then acc_args=\"--account $le_account\"; echo CERTBOT_ACCOUNT=$le_account; fi; "
	const certCommandBodyMain = "set -e; " +
		"repo_dir=$(docker inspect --format '{{range .Mounts}}{{if eq .Destination \"/app\"}}{{.Source}}{{end}}{{end}}' kalyx-api 2>/dev/null || true); " +
		"if [ -z \"$repo_dir\" ]; then repo_dir=/root/kalyx; fi; " +
		"mkdir -p \"$repo_dir/deploy/letsencrypt\" \"$repo_dir/deploy/acme\"; " +
		"le_root=\"$repo_dir/deploy/letsencrypt\"; " +
		certbotChooseAccount +
		"docker run --rm -v \"$repo_dir/deploy/letsencrypt:/etc/letsencrypt\" -v \"$repo_dir/deploy/acme:/var/www/certbot\" certbot/certbot:latest certonly --webroot -w /var/www/certbot --preferred-challenges http -d ${DNS_HOST} $acc_args --register-unsafely-without-email --agree-tos --non-interactive"
	const certCommandBodyLB = "set -e; " +
		"mkdir -p deploy/letsencrypt deploy/acme; " +
		"le_root=\"$PWD/deploy/letsencrypt\"; " +
		certbotChooseAccount +
		"docker run --rm -v \"$PWD/deploy/letsencrypt:/etc/letsencrypt\" -v \"$PWD/deploy/acme:/var/www/certbot\" certbot/certbot:latest certonly --webroot -w /var/www/certbot --preferred-challenges http -d ${DNS_HOST} $acc_args --register-unsafely-without-email --agree-tos --non-interactive"

	dnsHostQuoted := shellSingleQuote(hostname)
	output := ""
	if entry.LBNodeID != nil && *entry.LBNodeID > 0 && !s.isMainDeliveryNodeID(r.Context(), *entry.LBNodeID) {
		lbID := *entry.LBNodeID
		node, nodeErr := s.repo.GetLBNodeByID(r.Context(), lbID)
		if nodeErr != nil {
			http.Error(w, "failed to load target lb node", http.StatusBadRequest)
			return
		}
		nodeMeta := parseServerMetadata(node.Metadata)
		if !nodeMeta.EnableSSL {
			http.Error(w, "ssl is disabled on target lb; enable SSL in LB settings first, then install certificate", http.StatusBadRequest)
			return
		}
		remoteCmd := "bash -lc " + shellSingleQuote("cd /root/kalyx; DNS_HOST="+dnsHostQuoted+"; "+certCommandBodyLB)
		out, runErr := s.runLBSSH(r.Context(), lbID, remoteCmd, 8*time.Minute)
		if runErr != nil {
			http.Error(w, "failed to install cert on lb: "+runErr.Error(), http.StatusBadGateway)
			return
		}
		output = out
		writeJSON(w, http.StatusOK, map[string]any{
			"status":   "ok",
			"scope":    fmt.Sprintf("lb:%d", lbID),
			"hostname": hostname,
			"output":   output,
		})
		return
	}

	mainCmd := "cd /app; DNS_HOST=" + dnsHostQuoted + "; " + certCommandBodyMain
	var out string
	runErr := s.withDatacenterFirewallPaused(r.Context(), func() error {
		var err error
		out, err = s.runMainLocalApply(r.Context(), "bash -lc "+shellSingleQuote(mainCmd), 8*time.Minute)
		return err
	})
	if runErr != nil {
		http.Error(w, "failed to install cert on main: "+runErr.Error(), http.StatusBadGateway)
		return
	}
	if syncErr := s.syncMainDNSAliasesOnly(r.Context()); syncErr != nil {
		http.Error(w, "cert installed but failed to refresh main aliases: "+syncErr.Error(), http.StatusBadGateway)
		return
	}
	output = out
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"scope":    "main",
		"hostname": hostname,
		"output":   output,
	})
}

func (s *Server) handleAdminDNSPoolCertStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		DNSEntryIDs []int64 `json:"dns_entry_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	items, err := s.repo.ListDNSEntries(r.Context())
	if err != nil {
		http.Error(w, "failed to list dns pool", http.StatusInternalServerError)
		return
	}

	filteredIDs := make(map[int64]struct{}, len(req.DNSEntryIDs))
	for _, id := range req.DNSEntryIDs {
		if id > 0 {
			filteredIDs[id] = struct{}{}
		}
	}
	entries := make([]storage.DNSEntry, 0, len(items))
	for _, item := range items {
		if len(filteredIDs) > 0 {
			if _, ok := filteredIDs[item.ID]; !ok {
				continue
			}
		}
		entries = append(entries, item)
	}

	type certStatusItem struct {
		DNSEntryID int64  `json:"dns_entry_id"`
		Hostname   string `json:"hostname"`
		Scope      string `json:"scope"`
		Installed  bool   `json:"installed"`
		Error      string `json:"error,omitempty"`
	}
	out := make([]certStatusItem, 0, len(entries))
	lbGroups := make(map[int64][]storage.DNSEntry)
	proxyGroups := make(map[int64][]storage.DNSEntry)

	for _, item := range entries {
		scope := "main"
		if item.ProxyNodeID != nil && *item.ProxyNodeID > 0 {
			scope = fmt.Sprintf("proxy:%d", *item.ProxyNodeID)
			proxyGroups[*item.ProxyNodeID] = append(proxyGroups[*item.ProxyNodeID], item)
		} else if item.LBNodeID != nil && *item.LBNodeID > 0 && !s.isMainDeliveryNodeID(r.Context(), *item.LBNodeID) {
			scope = fmt.Sprintf("lb:%d", *item.LBNodeID)
			lbGroups[*item.LBNodeID] = append(lbGroups[*item.LBNodeID], item)
		}
		out = append(out, certStatusItem{
			DNSEntryID: item.ID,
			Hostname:   item.Hostname,
			Scope:      scope,
			Installed:  false,
		})
	}

	for idx := range out {
		if out[idx].Scope != "main" {
			continue
		}
		host := strings.ToLower(strings.TrimSpace(out[idx].Hostname))
		if host == "" {
			continue
		}
		fullchain := filepath.Join("/app", "deploy", "letsencrypt", "live", host, "fullchain.pem")
		privkey := filepath.Join("/app", "deploy", "letsencrypt", "live", host, "privkey.pem")
		if statA, errA := os.Stat(fullchain); errA == nil && statA.Size() > 0 {
			if statB, errB := os.Stat(privkey); errB == nil && statB.Size() > 0 {
				out[idx].Installed = true
			}
		}
	}

	for lbID, group := range lbGroups {
		hosts := make([]string, 0, len(group))
		hostToIndexes := map[string][]int{}
		for idx := range out {
			if out[idx].Scope != fmt.Sprintf("lb:%d", lbID) {
				continue
			}
			host := strings.ToLower(strings.TrimSpace(out[idx].Hostname))
			if host == "" {
				continue
			}
			hosts = append(hosts, host)
			hostToIndexes[host] = append(hostToIndexes[host], idx)
		}
		if len(hosts) == 0 {
			continue
		}
		quoted := make([]string, 0, len(hosts))
		seen := map[string]struct{}{}
		for _, h := range hosts {
			if _, ok := seen[h]; ok {
				continue
			}
			seen[h] = struct{}{}
			quoted = append(quoted, shellSingleQuote(h))
		}
		remoteBody := "set -e; cd /root/kalyx 2>/dev/null || cd \"$HOME/kalyx\" 2>/dev/null || cd /app 2>/dev/null; for h in " + strings.Join(quoted, " ") + "; do " +
			"if [ -s \"deploy/letsencrypt/live/${h}/fullchain.pem\" ] && [ -s \"deploy/letsencrypt/live/${h}/privkey.pem\" ]; then echo \"${h}=1\"; else echo \"${h}=0\"; fi; " +
			"done"
		outText, runErr := s.runLBSSH(r.Context(), lbID, "bash -lc "+shellSingleQuote(remoteBody), 90*time.Second)
		if runErr != nil {
			outText, runErr = s.runLBSSH(r.Context(), lbID, "bash -lc "+shellSingleQuote(remoteBody), 120*time.Second)
		}
		if runErr != nil {
			errText := runErr.Error()
			if errText == "" {
				errText = "failed to check cert"
			}
			for _, idx := range hostToIndexes {
				for _, i := range idx {
					out[i].Error = errText
				}
			}
			continue
		}
		lines := strings.Split(outText, "\n")
		for _, raw := range lines {
			line := strings.TrimSpace(raw)
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "=", 2)
			if len(parts) != 2 {
				continue
			}
			host := strings.ToLower(strings.TrimSpace(parts[0]))
			has := strings.TrimSpace(parts[1]) == "1"
			for _, i := range hostToIndexes[host] {
				out[i].Installed = has
				out[i].Error = ""
			}
		}
	}
	for proxyID, group := range proxyGroups {
		hosts := make([]string, 0, len(group))
		hostToIndexes := map[string][]int{}
		scope := fmt.Sprintf("proxy:%d", proxyID)
		for idx := range out {
			if out[idx].Scope != scope {
				continue
			}
			host := strings.ToLower(strings.TrimSpace(out[idx].Hostname))
			if host == "" {
				continue
			}
			hosts = append(hosts, host)
			hostToIndexes[host] = append(hostToIndexes[host], idx)
		}
		if len(hosts) == 0 {
			continue
		}
		node, nodeErr := s.repo.GetProxyNodeByID(r.Context(), proxyID)
		if nodeErr != nil {
			errText := "failed to find proxy node"
			for _, idx := range hostToIndexes {
				for _, i := range idx {
					out[i].Error = errText
				}
			}
			continue
		}
		quoted := make([]string, 0, len(hosts))
		seen := map[string]struct{}{}
		for _, h := range hosts {
			if _, ok := seen[h]; ok {
				continue
			}
			seen[h] = struct{}{}
			quoted = append(quoted, shellSingleQuote(h))
		}
		remoteBody := "set -e; for h in " + strings.Join(quoted, " ") + "; do " +
			"if [ -s \"/etc/letsencrypt/live/${h}/fullchain.pem\" ] && [ -s \"/etc/letsencrypt/live/${h}/privkey.pem\" ]; then echo \"${h}=1\"; else echo \"${h}=0\"; fi; " +
			"done"
		outText, runErr := s.runProxySSH(r.Context(), node, "bash -lc "+shellSingleQuote(remoteBody), 45*time.Second)
		if runErr != nil {
			errText := runErr.Error()
			if errText == "" {
				errText = "failed to check cert"
			}
			for _, idx := range hostToIndexes {
				for _, i := range idx {
					out[i].Error = errText
				}
			}
			continue
		}
		lines := strings.Split(outText, "\n")
		for _, raw := range lines {
			line := strings.TrimSpace(raw)
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "=", 2)
			if len(parts) != 2 {
				continue
			}
			host := strings.ToLower(strings.TrimSpace(parts[0]))
			has := strings.TrimSpace(parts[1]) == "1"
			for _, i := range hostToIndexes[host] {
				out[i].Installed = has
				out[i].Error = ""
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"items":      out,
		"checked_at": time.Now().UTC().Format(time.RFC3339),
	})
}

type vodBrowseEntry struct {
	Name  string
	Path  string
	IsDir bool
}

func (s *Server) listMainDeliveryAgentPath(ctx context.Context, targetPath string) ([]vodBrowseEntry, error) {
	pathQuoted := shellSingleQuote(targetPath)
	innerListBody := "set -e; p=" + pathQuoted + "; " +
		"[ -d \"$p\" ] || { echo \"__ERR__not_dir\"; exit 6; }; " +
		"cd \"$p\"; " +
		"for n in .* *; do " +
		"[ \"$n\" = \".\" ] && continue; [ \"$n\" = \"..\" ] && continue; [ -e \"$n\" ] || continue; " +
		"if [ -d \"$n\" ]; then printf \"d\\t%s\\n\" \"$n\"; else printf \"f\\t%s\\n\" \"$n\"; fi; " +
		"done"
	cmd := "docker exec kalyx-lb-agent sh -lc " + shellSingleQuote(innerListBody)
	out, err := s.runMainLocalApply(ctx, cmd, 20*time.Second)
	if err != nil {
		return nil, err
	}
	listed := make([]vodBrowseEntry, 0)
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "__ERR__") {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimSpace(parts[1])
		if name == "" || name == "." || name == ".." {
			continue
		}
		listed = append(listed, vodBrowseEntry{
			Name:  name,
			Path:  filepath.Join(targetPath, name),
			IsDir: strings.TrimSpace(parts[0]) == "d",
		})
	}
	return listed, nil
}

func (s *Server) handleAdminVODFileBrowser(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || user.Role == RoleClient {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Scope string `json:"scope"` // main | lb:<id> | lb-name
		Path  string `json:"path"`  // absolute path on selected node
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	scope, lbNodeID, scopeErr := s.resolveDNSNodeScope(r.Context(), strings.TrimSpace(req.Scope))
	if scopeErr != nil {
		http.Error(w, "invalid scope", http.StatusBadRequest)
		return
	}
	roots := defaultVODBrowseRoots()
	targetPath, normalizeErr := normalizeVODBrowsePath(strings.TrimSpace(req.Path), roots)
	if normalizeErr != nil {
		http.Error(w, normalizeErr.Error(), http.StatusBadRequest)
		return
	}

	type vodFileEntry struct {
		Name  string `json:"name"`
		Path  string `json:"path"`
		IsDir bool   `json:"is_dir"`
	}
	entries := make([]vodFileEntry, 0)
	addEntry := func(name, fullPath string, isDir bool) {
		entries = append(entries, vodFileEntry{
			Name:  name,
			Path:  fullPath,
			IsDir: isDir,
		})
	}

	if lbNodeID == nil {
		dirEntries, err := os.ReadDir(targetPath)
		if err != nil {
			listed, listErr := s.listMainDeliveryAgentPath(r.Context(), targetPath)
			if listErr != nil {
				http.Error(w, "failed to list path on main: "+err.Error(), http.StatusBadGateway)
				return
			}
			for _, item := range listed {
				addEntry(item.Name, item.Path, item.IsDir)
			}
		} else {
			for _, item := range dirEntries {
				name := strings.TrimSpace(item.Name())
				if name == "" || name == "." || name == ".." {
					continue
				}
				addEntry(name, filepath.Join(targetPath, name), item.IsDir())
			}
		}
	} else {
		pathQuoted := shellSingleQuote(targetPath)
		innerListBody := "set -e; p=" + pathQuoted + "; " +
			"[ -d \"$p\" ] || { echo \"__ERR__not_dir\"; exit 6; }; " +
			"cd \"$p\"; " +
			"for n in .* *; do " +
			"[ \"$n\" = \".\" ] && continue; [ \"$n\" = \"..\" ] && continue; [ -e \"$n\" ] || continue; " +
			"if [ -d \"$n\" ]; then printf \"d\\t%s\\n\" \"$n\"; else printf \"f\\t%s\\n\" \"$n\"; fi; " +
			"done"
		innerQuoted := shellSingleQuote(innerListBody)
		remoteBody := "set -e; " +
			"if [ -f /root/kalyx/docker-compose.lb.yml ] && command -v docker >/dev/null 2>&1; then " +
			"cd /root/kalyx; " +
			"if docker compose -f docker-compose.lb.yml ps --services 2>/dev/null | while read -r s; do [ \"$s\" = \"kalyx-lb-agent\" ] && exit 0; done; then " +
			"docker compose -f docker-compose.lb.yml exec -T kalyx-lb-agent sh -lc " + innerQuoted + "; " +
			"exit 0; " +
			"fi; " +
			"fi; " +
			"if command -v docker >/dev/null 2>&1; then " +
			"docker exec kalyx-lb-agent sh -lc " + innerQuoted + "; " +
			"exit 0; " +
			"fi; " +
			"echo __ERR__lb_agent_container_unavailable; exit 7"
		out, err := s.runLBSSH(r.Context(), *lbNodeID, "bash -lc "+shellSingleQuote(remoteBody), 40*time.Second)
		if err != nil {
			http.Error(w, "failed to list path on lb: "+err.Error(), http.StatusBadGateway)
			return
		}
		for _, raw := range strings.Split(out, "\n") {
			line := strings.TrimSpace(raw)
			if line == "" || strings.HasPrefix(line, "__ERR__") {
				continue
			}
			parts := strings.SplitN(line, "\t", 2)
			if len(parts) != 2 {
				continue
			}
			tp := strings.TrimSpace(parts[0])
			name := strings.TrimSpace(parts[1])
			if name == "" || name == "." || name == ".." {
				continue
			}
			addEntry(name, filepath.Join(targetPath, name), tp == "d")
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parentPath := filepath.Dir(targetPath)
	if !isAllowedVODBrowsePath(parentPath, roots) {
		parentPath = targetPath
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"scope":   scope,
		"path":    targetPath,
		"parent":  parentPath,
		"roots":   roots,
		"entries": entries,
	})
}

func (s *Server) handleAdminDNSPoolUIDNS(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	const key = "main_ui_dns"
	switch r.Method {
	case http.MethodGet:
		v, err := s.repo.GetRuntimeSecret(r.Context(), key)
		if err != nil {
			http.Error(w, "failed to load ui dns", http.StatusInternalServerError)
			return
		}
		if strings.TrimSpace(v) == "" {
			current := s.readMainSettingsSnapshot()
			v = strings.TrimSpace(current.PublicDomain)
		}
		if strings.TrimSpace(v) == "" {
			v = strings.TrimSpace(s.cfg.PublicDomain)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ui_dns": v,
		})
	case http.MethodPost:
		var req struct {
			UIDNS string `json:"ui_dns"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		value := storage.NormalizeDNSHostname(req.UIDNS)
		if value != "" && strings.Contains(value, " ") {
			http.Error(w, "invalid ui_dns", http.StatusBadRequest)
			return
		}
		if value == "" {
			http.Error(w, "ui_dns is required", http.StatusBadRequest)
			return
		}
		entries, listErr := s.repo.ListDNSEntries(r.Context())
		if listErr != nil {
			http.Error(w, "failed to validate ui dns", http.StatusInternalServerError)
			return
		}
		allowed := false
		for _, entry := range entries {
			if !s.dnsEntryIsMainScope(r.Context(), entry) {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(entry.Hostname), value) {
				continue
			}
			fullchain := filepath.Join("/app", "deploy", "letsencrypt", "live", value, "fullchain.pem")
			privkey := filepath.Join("/app", "deploy", "letsencrypt", "live", value, "privkey.pem")
			if statA, errA := os.Stat(fullchain); errA == nil && statA.Size() > 0 {
				if statB, errB := os.Stat(privkey); errB == nil && statB.Size() > 0 {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			http.Error(w, "ui_dns must be a MAIN DNS pool entry with installed certificate", http.StatusBadRequest)
			return
		}
		if err := s.repo.UpsertRuntimeSecret(r.Context(), key, value); err != nil {
			http.Error(w, "failed to save ui dns", http.StatusInternalServerError)
			return
		}
		heartbeatTargets := s.computeLBMainHeartbeatTargets(r.Context())
		upsertBody := "set -e; cd /app; f=.env; " +
			"upsert(){ k=\"$1\"; v=\"$2\"; if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; else echo \"${k}=${v}\" >> \"$f\"; fi; }; " +
			"upsert MAIN_UI_DNS ${UI_DNS}"
		uiDNSQuoted := shellSingleQuote(value)
		applyCmd := "bash -lc " + shellSingleQuote("UI_DNS="+uiDNSQuoted+"; "+upsertBody)
		if _, runErr := s.runMainLocalApply(r.Context(), applyCmd, 45*time.Second); runErr != nil {
			http.Error(w, "failed to apply ui dns on main: "+runErr.Error(), http.StatusInternalServerError)
			return
		}
		go func(selectedUIDNS string) {
			reconcileCmd := "bash -lc " + shellSingleQuote("set -e; cd /app; chmod +x scripts/*.sh; KALYX_RECONCILE_QUICK=1 bash scripts/reconcile.sh")
			if _, runErr := s.runMainLocalApply(context.Background(), reconcileCmd, 6*time.Minute); runErr != nil {
				log.Printf("warning: failed to reconcile after main ui dns=%q: %v", selectedUIDNS, runErr)
			}
		}(value)
		go s.propagateMainHeartbeatTargetsToAllLBs(heartbeatTargets)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":    "ok",
			"ui_dns":    value,
			"applying":  true,
			"scope":     "main",
			"operation": "ui_dns_update",
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminDNSPoolRotateSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		items, err := s.repo.ListDNSRotateSettings(r.Context())
		if err != nil {
			http.Error(w, "failed to list dns rotate settings", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req struct {
			NodeScope       string `json:"node_scope"`
			Enabled         bool   `json:"enabled"`
			IntervalMinutes int    `json:"interval_minutes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		rawScope := strings.TrimSpace(strings.ToLower(req.NodeScope))
		if rawScope == "" {
			http.Error(w, "node_scope is required", http.StatusBadRequest)
			return
		}
		scope, _, scopeErr := s.resolveDNSNodeScope(r.Context(), rawScope)
		if scopeErr != nil {
			http.Error(w, "invalid node_scope", http.StatusBadRequest)
			return
		}
		if req.IntervalMinutes < 0 {
			req.IntervalMinutes = 0
		}
		if err := s.repo.UpsertDNSRotateSetting(r.Context(), scope, req.Enabled, req.IntervalMinutes); err != nil {
			http.Error(w, "failed to save dns rotate setting", http.StatusInternalServerError)
			return
		}
		if req.Enabled && req.IntervalMinutes > 0 {
			_ = s.repo.TouchDNSRotateSetting(r.Context(), scope, time.Now().UTC())
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":           "ok",
			"node_scope":       scope,
			"enabled":          req.Enabled,
			"interval_minutes": req.IntervalMinutes,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminToolsGeoIPCatalog(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Username string `json:"username"` // MaxMind Account ID
		Password string `json:"password"` // MaxMind License Key
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	accountID := strings.TrimSpace(req.Username)
	licenseKey := strings.TrimSpace(req.Password)
	if accountID == "" || licenseKey == "" {
		cfg, err := s.loadGeoIPAutoUpdateConfig(r.Context())
		if err == nil {
			if accountID == "" || (licenseKey == "" && strings.TrimSpace(cfg.AccountID) != "") {
				accountID = strings.TrimSpace(cfg.AccountID)
			}
			if licenseKey == "" {
				licenseKey = strings.TrimSpace(cfg.LicenseKey)
			}
		}
	}
	if accountID == "" || licenseKey == "" {
		http.Error(w, "username and password are required (or save credentials first)", http.StatusBadRequest)
		return
	}
	if err := validateMaxMindCredentials(accountID, licenseKey); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	type editionProbe struct {
		ID     string `json:"id"`
		Format string `json:"format"` // mmdb | csv
		Tier   string `json:"tier"`   // geolite | geoip2
	}
	type probeResult struct {
		ID         string `json:"id"`
		Format     string `json:"format"`
		Tier       string `json:"tier"`
		Filename   string `json:"filename,omitempty"`
		URL        string `json:"url"`
		Available  bool   `json:"available"`
		HTTPStatus int    `json:"http_status"`
		Error      string `json:"error,omitempty"`
	}

	probes := []editionProbe{
		// Free GeoLite (typically available on free and paid accounts).
		{ID: "GeoLite2-Country", Format: "mmdb", Tier: "geolite"},
		{ID: "GeoLite2-City", Format: "mmdb", Tier: "geolite"},
		{ID: "GeoLite2-ASN", Format: "mmdb", Tier: "geolite"},
		{ID: "GeoLite2-Country-CSV", Format: "csv", Tier: "geolite"},
		{ID: "GeoLite2-City-CSV", Format: "csv", Tier: "geolite"},
		{ID: "GeoLite2-ASN-CSV", Format: "csv", Tier: "geolite"},
		// Paid GeoIP2 (available only if subscription is active).
		{ID: "GeoIP2-Country", Format: "mmdb", Tier: "geoip2"},
		{ID: "GeoIP2-City", Format: "mmdb", Tier: "geoip2"},
		{ID: "GeoIP2-Enterprise", Format: "mmdb", Tier: "geoip2"},
		{ID: "GeoIP2-ISP", Format: "mmdb", Tier: "geoip2"},
		{ID: "GeoIP2-Connection-Type", Format: "mmdb", Tier: "geoip2"},
		{ID: "GeoIP2-Domain", Format: "mmdb", Tier: "geoip2"},
		{ID: "GeoIP2-Country-CSV", Format: "csv", Tier: "geoip2"},
		{ID: "GeoIP2-City-CSV", Format: "csv", Tier: "geoip2"},
	}

	results := make([]probeResult, 0, len(probes))
	for _, p := range probes {
		url := maxMindDownloadURL(p.ID, p.Format)
		statusCode, err := probeMaxMindDownload(r.Context(), url, accountID, licenseKey)
		item := probeResult{
			ID:         p.ID,
			Format:     p.Format,
			Tier:       p.Tier,
			URL:        url,
			HTTPStatus: statusCode,
		}
		if strings.EqualFold(p.Format, "mmdb") {
			item.Filename = fmt.Sprintf("%s.mmdb", p.ID)
		}
		if err != nil {
			item.Error = err.Error()
		}
		item.Available = statusCode >= 200 && statusCode < 300
		results = append(results, item)
	}

	hasAnyAvailable := false
	for _, x := range results {
		if x.Available {
			hasAnyAvailable = true
			break
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":            "ok",
		"results":           results,
		"has_any_available": hasAnyAvailable,
		"notes": []string{
			"MaxMind API authentication for downloads uses Account ID + License Key (Basic Auth).",
			"GeoLite databases are free (with account and limits); GeoIP2 databases require paid subscription.",
			"This check uses HEAD requests on official download permalinks, so it does not consume full file bandwidth.",
		},
		"docs": map[string]string{
			"updating":       "https://www.maxmind.com/en/license_key_login",
			"download-guide": "https://support.maxmind.com/hc/en-us/articles/4408216129947-Download-and-Update-Databases",
		},
	})
}

func maxMindDownloadURL(editionID, format string) string {
	suffix := "tar.gz"
	if strings.EqualFold(strings.TrimSpace(format), "csv") {
		suffix = "zip"
	}
	return fmt.Sprintf("https://download.maxmind.com/geoip/databases/%s/download?suffix=%s", editionID, suffix)
}

func probeMaxMindDownload(ctx context.Context, url, accountID, licenseKey string) (int, error) {
	statusCode, _, err := fetchMaxMindDownloadHeaders(ctx, url, accountID, licenseKey)
	return statusCode, err
}

func fetchMaxMindDownloadHeaders(ctx context.Context, url, accountID, licenseKey string) (int, geoIPEditionRemoteMeta, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return 0, geoIPEditionRemoteMeta{}, err
	}
	req.SetBasicAuth(accountID, licenseKey)
	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, geoIPEditionRemoteMeta{}, err
	}
	defer resp.Body.Close()
	meta := geoIPEditionRemoteMeta{
		ETag:         strings.TrimSpace(resp.Header.Get("ETag")),
		LastModified: strings.TrimSpace(resp.Header.Get("Last-Modified")),
		CheckedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if clRaw := strings.TrimSpace(resp.Header.Get("Content-Length")); clRaw != "" {
		if cl, parseErr := strconv.ParseInt(clRaw, 10, 64); parseErr == nil && cl > 0 {
			meta.ContentLength = cl
		}
	}
	return resp.StatusCode, meta, nil
}

func maxMindMetaEquivalent(prev, curr geoIPEditionRemoteMeta) bool {
	if prev.ETag != "" && curr.ETag != "" && prev.ETag == curr.ETag {
		return true
	}
	if prev.LastModified != "" && curr.LastModified != "" && prev.LastModified == curr.LastModified &&
		prev.ContentLength > 0 && curr.ContentLength > 0 && prev.ContentLength == curr.ContentLength {
		return true
	}
	return false
}

func validateMaxMindCredentials(accountID, licenseKey string) error {
	id := strings.TrimSpace(accountID)
	key := strings.TrimSpace(licenseKey)
	if id == "" || key == "" {
		return fmt.Errorf("account id and license key are required")
	}
	for _, ch := range id {
		if ch < '0' || ch > '9' {
			return fmt.Errorf("maxmind account id must be numeric")
		}
	}
	// MaxMind license keys are long random tokens; reject obvious panel passwords.
	if len(key) < 16 {
		return fmt.Errorf("invalid maxmind license key (too short)")
	}
	if strings.ContainsAny(key, " \t\r\n") {
		return fmt.Errorf("invalid maxmind license key (contains spaces)")
	}
	return nil
}

type geoIPAutoUpdateConfig struct {
	Enabled       bool     `json:"enabled"`
	RunHour       int      `json:"run_hour"`
	IntervalHours int      `json:"interval_hours"`
	AccountID     string   `json:"account_id"`
	LicenseKey    string   `json:"license_key"`
	EditionIDs    []string `json:"edition_ids"`
	LastRunAt     string   `json:"last_run_at,omitempty"`
}

type geoIPEditionRemoteMeta struct {
	ETag          string `json:"etag,omitempty"`
	LastModified  string `json:"last_modified,omitempty"`
	ContentLength int64  `json:"content_length,omitempty"`
	CheckedAt     string `json:"checked_at,omitempty"`
}

type geoIPDownloadMetaStore struct {
	Editions map[string]geoIPEditionRemoteMeta `json:"editions"`
}

func (s *Server) handleAdminToolsGeoIPDownload(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Username      string   `json:"username"`
		Password      string   `json:"password"`
		EditionIDs    []string `json:"edition_ids"`
		Force         bool     `json:"force"`
		SaveForAuto   bool     `json:"save_for_auto_update"`
		EnableAuto    bool     `json:"enable_auto_update"`
		IntervalHours int      `json:"interval_hours"`
		RunHour       int      `json:"run_hour"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	accountID := strings.TrimSpace(req.Username)
	licenseKey := strings.TrimSpace(req.Password)
	if accountID == "" || licenseKey == "" {
		cfg, err := s.loadGeoIPAutoUpdateConfig(r.Context())
		if err == nil {
			if accountID == "" || (licenseKey == "" && strings.TrimSpace(cfg.AccountID) != "") {
				accountID = strings.TrimSpace(cfg.AccountID)
			}
			if licenseKey == "" {
				licenseKey = strings.TrimSpace(cfg.LicenseKey)
			}
		}
	}
	if accountID == "" || licenseKey == "" {
		http.Error(w, "username and password are required (or save credentials first)", http.StatusBadRequest)
		return
	}
	if err := validateMaxMindCredentials(accountID, licenseKey); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	editionIDs := sanitizeMMDBEditionIDs(req.EditionIDs)
	if len(editionIDs) == 0 {
		http.Error(w, "at least one mmdb edition is required", http.StatusBadRequest)
		return
	}

	destDir := "/app/data/geoip"
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		http.Error(w, "failed to prepare geoip directory", http.StatusInternalServerError)
		return
	}

	type dlResult struct {
		EditionID string `json:"edition_id"`
		Filename  string `json:"filename,omitempty"`
		Path      string `json:"path,omitempty"`
		Status    string `json:"status"`
		Error     string `json:"error,omitempty"`
	}
	metaStore, _ := s.loadGeoIPDownloadMeta(r.Context())
	metaChanged := false
	results := make([]dlResult, 0, len(editionIDs))
	downloadedCount := 0
	skippedCount := 0
	errorCount := 0
	for _, editionID := range editionIDs {
		item := dlResult{
			EditionID: editionID,
			Status:    "ok",
		}
		remoteStatus, remoteMeta, probeErr := fetchMaxMindDownloadHeaders(r.Context(), maxMindDownloadURL(editionID, "mmdb"), accountID, licenseKey)
		if !req.Force && probeErr == nil && remoteStatus >= 200 && remoteStatus < 300 {
			if prevMeta, ok := metaStore.Editions[editionID]; ok && maxMindMetaEquivalent(prevMeta, remoteMeta) {
				item.Status = "skipped"
				item.Error = "already up to date"
				skippedCount++
				results = append(results, item)
				continue
			}
		}
		path, downloadedMeta, err := downloadMaxMindMMDB(r.Context(), accountID, licenseKey, editionID, destDir)
		if err != nil {
			item.Status = "error"
			item.Error = err.Error()
			errorCount++
		} else {
			item.Path = path
			item.Filename = filepath.Base(path)
			downloadedCount++
			if remoteMeta.ETag == "" && remoteMeta.LastModified == "" && remoteMeta.ContentLength == 0 {
				remoteMeta = downloadedMeta
			}
			if remoteMeta.ETag != "" || remoteMeta.LastModified != "" || remoteMeta.ContentLength > 0 {
				metaStore.Editions[editionID] = remoteMeta
				metaChanged = true
			}
		}
		results = append(results, item)
	}
	if metaChanged {
		_ = s.saveGeoIPDownloadMeta(r.Context(), metaStore)
	}
	if downloadedCount > 0 {
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "GEOIP_UPDATE", "GEOIP", "", clientIP(r), r.UserAgent(), map[string]any{
			"mode":             "manual",
			"downloaded_count": downloadedCount,
			"skipped_count":    skippedCount,
			"error_count":      errorCount,
			"edition_ids":      editionIDs,
		})
	}

	if req.SaveForAuto {
		cfg := geoIPAutoUpdateConfig{
			Enabled:       req.EnableAuto,
			RunHour:       clampRunHour(req.RunHour),
			IntervalHours: req.IntervalHours,
			AccountID:     accountID,
			LicenseKey:    licenseKey,
			EditionIDs:    editionIDs,
		}
		if cfg.IntervalHours < 0 {
			cfg.IntervalHours = 0
		}
		_ = s.saveGeoIPAutoUpdateConfig(r.Context(), cfg)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"results": results,
	})
}

func (s *Server) handleAdminToolsGeoIPAutoUpdate(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		cfg, err := s.loadGeoIPAutoUpdateConfig(r.Context())
		if err != nil {
			http.Error(w, "failed to load geoip auto-update config", http.StatusInternalServerError)
			return
		}
		// Never expose raw credentials in API response.
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":         cfg.Enabled,
			"run_hour":        cfg.RunHour,
			"interval_hours":  cfg.IntervalHours,
			"edition_ids":     cfg.EditionIDs,
			"last_run_at":     cfg.LastRunAt,
			"has_credentials": strings.TrimSpace(cfg.AccountID) != "" && strings.TrimSpace(cfg.LicenseKey) != "",
		})
	case http.MethodPost:
		var req struct {
			Enabled       bool     `json:"enabled"`
			RunHour       int      `json:"run_hour"`
			IntervalHours int      `json:"interval_hours"`
			EditionIDs    []string `json:"edition_ids"`
			Username      string   `json:"username"`
			Password      string   `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		cfg, err := s.loadGeoIPAutoUpdateConfig(r.Context())
		if err != nil {
			http.Error(w, "failed to load geoip auto-update config", http.StatusInternalServerError)
			return
		}
		cfg.Enabled = req.Enabled
		cfg.RunHour = clampRunHour(req.RunHour)
		cfg.IntervalHours = req.IntervalHours
		if cfg.IntervalHours < 0 {
			cfg.IntervalHours = 0
		}
		if len(req.EditionIDs) > 0 {
			cfg.EditionIDs = sanitizeMMDBEditionIDs(req.EditionIDs)
		}
		if v := strings.TrimSpace(req.Username); v != "" {
			cfg.AccountID = v
		}
		if v := strings.TrimSpace(req.Password); v != "" {
			cfg.LicenseKey = v
		}
		if err := s.saveGeoIPAutoUpdateConfig(r.Context(), cfg); err != nil {
			http.Error(w, "failed to save geoip auto-update config", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":         "ok",
			"enabled":        cfg.Enabled,
			"run_hour":       cfg.RunHour,
			"interval_hours": cfg.IntervalHours,
			"edition_ids":    cfg.EditionIDs,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminToolsGeoIPCredentials(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		cfg, err := s.loadGeoIPAutoUpdateConfig(r.Context())
		if err != nil {
			http.Error(w, "failed to load geoip credentials", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"has_credentials": strings.TrimSpace(cfg.AccountID) != "" && strings.TrimSpace(cfg.LicenseKey) != "",
			"account_id":      cfg.AccountID,
		})
	case http.MethodPost:
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		accountID := strings.TrimSpace(req.Username)
		licenseKey := strings.TrimSpace(req.Password)
		if accountID == "" || licenseKey == "" {
			http.Error(w, "username and password are required", http.StatusBadRequest)
			return
		}
		if err := validateMaxMindCredentials(accountID, licenseKey); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		cfg, err := s.loadGeoIPAutoUpdateConfig(r.Context())
		if err != nil {
			http.Error(w, "failed to load geoip config", http.StatusInternalServerError)
			return
		}
		cfg.AccountID = accountID
		cfg.LicenseKey = licenseKey
		if err := s.saveGeoIPAutoUpdateConfig(r.Context(), cfg); err != nil {
			http.Error(w, "failed to save geoip credentials", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":          "ok",
			"has_credentials": true,
			"account_id":      accountID,
		})
	case http.MethodDelete:
		cfg, err := s.loadGeoIPAutoUpdateConfig(r.Context())
		if err != nil {
			http.Error(w, "failed to load geoip config", http.StatusInternalServerError)
			return
		}
		cfg.AccountID = ""
		cfg.LicenseKey = ""
		cfg.Enabled = false
		if err := s.saveGeoIPAutoUpdateConfig(r.Context(), cfg); err != nil {
			http.Error(w, "failed to delete geoip credentials", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":          "ok",
			"has_credentials": false,
			"account_id":      "",
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminToolsGeoIPFiles(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	destDir := "/app/data/geoip"
	entries, err := os.ReadDir(destDir)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusOK, map[string]any{"files": []any{}})
			return
		}
		http.Error(w, "failed to list geoip files", http.StatusInternalServerError)
		return
	}
	type fileItem struct {
		Name       string `json:"name"`
		Path       string `json:"path"`
		SizeBytes  int64  `json:"size_bytes"`
		ModifiedAt string `json:"modified_at"`
	}
	files := make([]fileItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := strings.TrimSpace(entry.Name())
		if !strings.HasSuffix(strings.ToLower(name), ".mmdb") {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		item := fileItem{
			Name:       name,
			Path:       filepath.Join(destDir, name),
			SizeBytes:  info.Size(),
			ModifiedAt: info.ModTime().UTC().Format(time.RFC3339),
		}
		files = append(files, item)
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].ModifiedAt > files[j].ModifiedAt
	})
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

type tmdbConfig struct {
	APIKey    string `json:"api_key"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func validateTMDBAPIKey(raw string) error {
	key := strings.TrimSpace(raw)
	if key == "" {
		return fmt.Errorf("tmdb api key is required")
	}
	if len(key) < 16 || len(key) > 128 {
		return fmt.Errorf("invalid tmdb api key length")
	}
	if strings.ContainsAny(key, " \t\r\n") {
		return fmt.Errorf("invalid tmdb api key (contains spaces)")
	}
	return nil
}

func tmdbAPIKeyPreview(raw string) string {
	key := strings.TrimSpace(raw)
	if len(key) <= 8 {
		return key
	}
	return fmt.Sprintf("%s...%s", key[:4], key[len(key)-4:])
}

func (s *Server) handleAdminToolsTMDBCredentials(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		cfg, err := s.loadTMDBConfig(r.Context())
		if err != nil {
			http.Error(w, "failed to load tmdb credentials", http.StatusInternalServerError)
			return
		}
		key := strings.TrimSpace(cfg.APIKey)
		writeJSON(w, http.StatusOK, map[string]any{
			"has_api_key":  key != "",
			"api_key_hint": tmdbAPIKeyPreview(key),
		})
	case http.MethodPost:
		var req struct {
			APIKey string `json:"api_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		key := strings.TrimSpace(req.APIKey)
		if err := validateTMDBAPIKey(key); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		cfg := tmdbConfig{
			APIKey:    key,
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if err := s.saveTMDBConfig(r.Context(), cfg); err != nil {
			http.Error(w, "failed to save tmdb credentials", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":       "ok",
			"has_api_key":  true,
			"api_key_hint": tmdbAPIKeyPreview(key),
		})
	case http.MethodDelete:
		if err := s.saveTMDBConfig(r.Context(), tmdbConfig{}); err != nil {
			http.Error(w, "failed to delete tmdb credentials", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":       "ok",
			"has_api_key":  false,
			"api_key_hint": "",
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminToolsTMDBTest(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		APIKey string `json:"api_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	key := strings.TrimSpace(req.APIKey)
	if key == "" {
		cfg, err := s.loadTMDBConfig(r.Context())
		if err == nil {
			key = strings.TrimSpace(cfg.APIKey)
		}
	}
	if err := validateTMDBAPIKey(key); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	body, status, err := callTMDB(r.Context(), key, "/configuration", nil)
	if err != nil {
		http.Error(w, "tmdb request failed: "+redactSecretURL(err), http.StatusBadGateway)
		return
	}
	if status < 200 || status >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		if snippet != "" {
			http.Error(w, fmt.Sprintf("tmdb test failed: http %d - %s", status, snippet), http.StatusBadRequest)
			return
		}
		http.Error(w, fmt.Sprintf("tmdb test failed: http %d", status), http.StatusBadRequest)
		return
	}
	var payload struct {
		Images map[string]any `json:"images"`
	}
	_ = json.Unmarshal(body, &payload)
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"images": payload.Images,
	})
}

func (s *Server) handleAdminToolsTMDBSearch(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		APIKey           string `json:"api_key"`
		Query            string `json:"query"`
		MediaType        string `json:"media_type"`
		Language         string `json:"language"`
		Page             int    `json:"page"`
		Year             int    `json:"year"`
		FirstAirDateYear int    `json:"first_air_date_year"`
		IncludeAdult     bool   `json:"include_adult"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		http.Error(w, "query is required", http.StatusBadRequest)
		return
	}
	mediaType := strings.ToLower(strings.TrimSpace(req.MediaType))
	switch mediaType {
	case "", "multi":
		mediaType = "multi"
	case "movie", "tv":
	default:
		http.Error(w, "invalid media_type (allowed: multi, movie, tv)", http.StatusBadRequest)
		return
	}
	key := strings.TrimSpace(req.APIKey)
	if key == "" {
		cfg, err := s.loadTMDBConfig(r.Context())
		if err == nil {
			key = strings.TrimSpace(cfg.APIKey)
		}
	}
	if err := validateTMDBAPIKey(key); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	values := neturl.Values{}
	values.Set("query", query)
	values.Set("include_adult", strconv.FormatBool(req.IncludeAdult))
	if strings.TrimSpace(req.Language) != "" {
		values.Set("language", strings.TrimSpace(req.Language))
	}
	if req.Page > 0 {
		values.Set("page", strconv.Itoa(req.Page))
	}
	if req.Year > 0 {
		values.Set("year", strconv.Itoa(req.Year))
	}
	if req.FirstAirDateYear > 0 {
		values.Set("first_air_date_year", strconv.Itoa(req.FirstAirDateYear))
	}

	body, status, err := callTMDB(r.Context(), key, fmt.Sprintf("/search/%s", mediaType), values)
	if err != nil {
		http.Error(w, "tmdb search failed: "+redactSecretURL(err), http.StatusBadGateway)
		return
	}
	if status < 200 || status >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		if snippet != "" {
			http.Error(w, fmt.Sprintf("tmdb search failed: http %d - %s", status, snippet), http.StatusBadRequest)
			return
		}
		http.Error(w, fmt.Sprintf("tmdb search failed: http %d", status), http.StatusBadRequest)
		return
	}

	var raw struct {
		Page         int                      `json:"page"`
		TotalPages   int                      `json:"total_pages"`
		TotalResults int                      `json:"total_results"`
		Results      []map[string]interface{} `json:"results"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		http.Error(w, "invalid tmdb response", http.StatusBadGateway)
		return
	}

	items := make([]map[string]any, 0, len(raw.Results))
	for _, row := range raw.Results {
		id, _ := row["id"].(float64)
		voteAvg, _ := row["vote_average"].(float64)
		voteCount, _ := row["vote_count"].(float64)
		popularity, _ := row["popularity"].(float64)
		posterPath, _ := row["poster_path"].(string)
		backdropPath, _ := row["backdrop_path"].(string)
		title, _ := row["title"].(string)
		if title == "" {
			title, _ = row["name"].(string)
		}
		media, _ := row["media_type"].(string)
		if media == "" {
			media = mediaType
		}
		item := map[string]any{
			"tmdb_id":           int64(id),
			"media_type":        media,
			"title":             title,
			"original_title":    row["original_title"],
			"name":              row["name"],
			"original_name":     row["original_name"],
			"overview":          row["overview"],
			"vote_average":      voteAvg,
			"vote_count":        int64(voteCount),
			"popularity":        popularity,
			"release_date":      row["release_date"],
			"first_air_date":    row["first_air_date"],
			"poster_path":       posterPath,
			"backdrop_path":     backdropPath,
			"poster_url":        "",
			"backdrop_url":      "",
			"original_language": row["original_language"],
		}
		if posterPath != "" {
			item["poster_url"] = fmt.Sprintf("https://image.tmdb.org/t/p/w500%s", posterPath)
		}
		if backdropPath != "" {
			item["backdrop_url"] = fmt.Sprintf("https://image.tmdb.org/t/p/w780%s", backdropPath)
		}
		items = append(items, item)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"page":          raw.Page,
		"total_pages":   raw.TotalPages,
		"total_results": raw.TotalResults,
		"items":         items,
	})
}

func (s *Server) handleAdminToolsTMDBDetails(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		APIKey   string `json:"api_key"`
		TMDBID   int64  `json:"tmdb_id"`
		Media    string `json:"media_type"`
		Language string `json:"language"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.TMDBID <= 0 {
		http.Error(w, "tmdb_id is required", http.StatusBadRequest)
		return
	}
	mediaType := strings.ToLower(strings.TrimSpace(req.Media))
	switch mediaType {
	case "", "movie":
		mediaType = "movie"
	case "tv":
	default:
		http.Error(w, "invalid media_type (allowed: movie, tv)", http.StatusBadRequest)
		return
	}
	key := strings.TrimSpace(req.APIKey)
	if key == "" {
		cfg, err := s.loadTMDBConfig(r.Context())
		if err == nil {
			key = strings.TrimSpace(cfg.APIKey)
		}
	}
	if err := validateTMDBAPIKey(key); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	values := neturl.Values{}
	values.Set("append_to_response", "credits,videos")
	if strings.TrimSpace(req.Language) != "" {
		values.Set("language", strings.TrimSpace(req.Language))
	}

	body, status, err := callTMDB(r.Context(), key, fmt.Sprintf("/%s/%d", mediaType, req.TMDBID), values)
	if err != nil {
		http.Error(w, "tmdb details failed: "+redactSecretURL(err), http.StatusBadGateway)
		return
	}
	if status < 200 || status >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		if snippet != "" {
			http.Error(w, fmt.Sprintf("tmdb details failed: http %d - %s", status, snippet), http.StatusBadRequest)
			return
		}
		http.Error(w, fmt.Sprintf("tmdb details failed: http %d", status), http.StatusBadRequest)
		return
	}

	var raw struct {
		ID           int64   `json:"id"`
		Title        string  `json:"title"`
		Name         string  `json:"name"`
		Overview     string  `json:"overview"`
		ReleaseDate  string  `json:"release_date"`
		FirstAirDate string  `json:"first_air_date"`
		Runtime      int     `json:"runtime"`
		VoteAverage  float64 `json:"vote_average"`
		PosterPath   string  `json:"poster_path"`
		BackdropPath string  `json:"backdrop_path"`
		Genres       []struct {
			Name string `json:"name"`
		} `json:"genres"`
		ProductionCountries []struct {
			Name string `json:"name"`
		} `json:"production_countries"`
		Credits struct {
			Crew []struct {
				Job  string `json:"job"`
				Name string `json:"name"`
			} `json:"crew"`
		} `json:"credits"`
		Videos struct {
			Results []struct {
				Site     string `json:"site"`
				Type     string `json:"type"`
				Key      string `json:"key"`
				Official bool   `json:"official"`
			} `json:"results"`
		} `json:"videos"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		http.Error(w, "invalid tmdb details response", http.StatusBadGateway)
		return
	}
	// Fallback requested by product flow: when Romanian plot is missing,
	// fetch English overview and use it only for plot text.
	requestedLang := strings.ToLower(strings.TrimSpace(req.Language))
	if (requestedLang == "ro" || strings.HasPrefix(requestedLang, "ro-")) && strings.TrimSpace(raw.Overview) == "" {
		fallbackValues := neturl.Values{}
		fallbackValues.Set("language", "en-US")
		fallbackBody, fallbackStatus, fallbackErr := callTMDB(r.Context(), key, fmt.Sprintf("/%s/%d", mediaType, req.TMDBID), fallbackValues)
		if fallbackErr == nil && fallbackStatus >= 200 && fallbackStatus < 300 {
			var fallback struct {
				Overview string `json:"overview"`
			}
			if json.Unmarshal(fallbackBody, &fallback) == nil && strings.TrimSpace(fallback.Overview) != "" {
				raw.Overview = strings.TrimSpace(fallback.Overview)
			}
		}
	}

	directors := make([]string, 0)
	for _, c := range raw.Credits.Crew {
		if strings.EqualFold(strings.TrimSpace(c.Job), "Director") {
			n := strings.TrimSpace(c.Name)
			if n != "" {
				directors = append(directors, n)
			}
		}
	}
	if len(directors) > 3 {
		directors = directors[:3]
	}
	director := strings.Join(directors, ", ")

	genres := make([]string, 0, len(raw.Genres))
	for _, g := range raw.Genres {
		n := strings.TrimSpace(g.Name)
		if n != "" {
			genres = append(genres, n)
		}
	}
	countries := make([]string, 0, len(raw.ProductionCountries))
	for _, c := range raw.ProductionCountries {
		n := strings.TrimSpace(c.Name)
		if n != "" {
			countries = append(countries, n)
		}
	}
	releaseDate := strings.TrimSpace(raw.ReleaseDate)
	if releaseDate == "" {
		releaseDate = strings.TrimSpace(raw.FirstAirDate)
	}
	title := strings.TrimSpace(raw.Title)
	if title == "" {
		title = strings.TrimSpace(raw.Name)
	}

	youtubeTrailer := ""
	for _, v := range raw.Videos.Results {
		if strings.EqualFold(strings.TrimSpace(v.Site), "YouTube") &&
			strings.EqualFold(strings.TrimSpace(v.Type), "Trailer") &&
			strings.TrimSpace(v.Key) != "" {
			youtubeTrailer = "https://www.youtube.com/watch?v=" + strings.TrimSpace(v.Key)
			if v.Official {
				break
			}
		}
	}

	posterURL := ""
	if strings.TrimSpace(raw.PosterPath) != "" {
		posterURL = fmt.Sprintf("https://image.tmdb.org/t/p/w500%s", strings.TrimSpace(raw.PosterPath))
	}
	backdropURL := ""
	if strings.TrimSpace(raw.BackdropPath) != "" {
		backdropURL = fmt.Sprintf("https://image.tmdb.org/t/p/w780%s", strings.TrimSpace(raw.BackdropPath))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"tmdb_id":         raw.ID,
		"media_type":      mediaType,
		"title":           title,
		"overview":        strings.TrimSpace(raw.Overview),
		"release_date":    releaseDate,
		"runtime":         raw.Runtime,
		"vote_average":    raw.VoteAverage,
		"poster_url":      posterURL,
		"backdrop_url":    backdropURL,
		"genres":          strings.Join(genres, ", "),
		"country":         strings.Join(countries, ", "),
		"director":        director,
		"youtube_trailer": youtubeTrailer,
		"language":        strings.TrimSpace(req.Language),
	})
}

var secretURLQueryRe = regexp.MustCompile(`(?i)(api_key|access_token|token|authorization)=[^&\s"]+`)

func redactSecretURL(err error) string {
	if err == nil {
		return ""
	}
	return secretURLQueryRe.ReplaceAllString(err.Error(), "${1}=REDACTED")
}

var tmdbHTTPClient = &http.Client{
	Timeout: 12 * time.Second,
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			d := net.Dialer{Timeout: 8 * time.Second}
			return d.DialContext(ctx, "tcp4", addr)
		},
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		ForceAttemptHTTP2:     false,
	},
}

func callTMDB(ctx context.Context, apiKey, endpointPath string, params neturl.Values) ([]byte, int, error) {
	values := neturl.Values{}
	for key, v := range params {
		values[key] = append([]string(nil), v...)
	}
	values.Set("api_key", strings.TrimSpace(apiKey))
	url := fmt.Sprintf("https://api.themoviedb.org/3%s?%s", endpointPath, values.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := tmdbHTTPClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%s", redactSecretURL(err))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	return body, resp.StatusCode, nil
}

type adminProfileSettings struct {
	Email                string `json:"email"`
	LogoutTimeoutMinutes int    `json:"logout_timeout_minutes"`
	LogoutNever          bool   `json:"logout_never"`
	IconDataURL          string `json:"icon_data_url"`
	UpdatedAt            string `json:"updated_at,omitempty"`
}

func (s *Server) handleAdminProfile(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		cfg, err := s.loadAdminProfileSettings(r.Context(), user.ID)
		if err != nil {
			http.Error(w, "failed to load admin profile", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, cfg)
	case http.MethodPatch:
		cfg, err := s.loadAdminProfileSettings(r.Context(), user.ID)
		if err != nil {
			http.Error(w, "failed to load admin profile", http.StatusInternalServerError)
			return
		}
		var req struct {
			Email                *string `json:"email"`
			LogoutTimeoutMinutes *int    `json:"logout_timeout_minutes"`
			LogoutNever          *bool   `json:"logout_never"`
			IconDataURL          *string `json:"icon_data_url"`
			Password             *string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.Email != nil {
			cfg.Email = strings.TrimSpace(*req.Email)
		}
		if req.LogoutNever != nil {
			cfg.LogoutNever = *req.LogoutNever
		}
		if req.LogoutTimeoutMinutes != nil {
			minutes := *req.LogoutTimeoutMinutes
			if minutes < 1 {
				minutes = 1
			}
			if minutes > adminLogoutTimeoutMaxMinutes {
				minutes = adminLogoutTimeoutMaxMinutes
			}
			cfg.LogoutTimeoutMinutes = minutes
		}
		if req.IconDataURL != nil {
			icon, err := sanitizeAdminIconDataURL(*req.IconDataURL)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			cfg.IconDataURL = icon
		}
		if req.Password != nil && strings.TrimSpace(*req.Password) != "" {
			if err := s.repo.SetManagedUserPassword(r.Context(), user.ID, strings.TrimSpace(*req.Password), s.cfg.EncKey); err != nil {
				http.Error(w, "failed to update password", http.StatusBadRequest)
				return
			}
		}
		cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		if err := s.saveAdminProfileSettings(r.Context(), user.ID, cfg); err != nil {
			http.Error(w, "failed to save admin profile", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UPDATE_ADMIN_PROFILE", "user", fmt.Sprintf("%d", user.ID), clientIP(r), r.UserAgent(), map[string]any{
			"email_set":       cfg.Email != "",
			"icon_set":        cfg.IconDataURL != "",
			"timeout_minutes": cfg.LogoutTimeoutMinutes,
			"logout_never":    cfg.LogoutNever,
		})
		writeJSON(w, http.StatusOK, cfg)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

type gatewayPolicy struct {
	CountryAllow      []storage.SecurityRule
	CountryDeny       []storage.SecurityRule
	ASNAllow          []storage.SecurityRule
	ASNDeny           []storage.SecurityRule
	DatacenterASNDeny map[string]struct{}
	InfraAllowIPs     map[string]struct{}
	ISPAllow          []storage.SecurityRule
	ISPDeny           []storage.SecurityRule
	UAAllow           []storage.SecurityRule
	UADeny            []storage.SecurityRule
	RateRules         []storage.SecurityRule
	WhitelistIPs      map[string]struct{}
}

func (s *Server) invalidateGatewayPolicyCache() {
	s.gatewayPolicyMu.Lock()
	defer s.gatewayPolicyMu.Unlock()
	s.gatewayPolicy = gatewayPolicyCache{}
}

func (s *Server) loadGatewayPolicyCached(ctx context.Context, force bool) (gatewayPolicy, error) {
	s.gatewayPolicyMu.RLock()
	cache := s.gatewayPolicy
	s.gatewayPolicyMu.RUnlock()
	if !force && !cache.LoadedAt.IsZero() && time.Since(cache.LoadedAt) < 5*time.Second {
		return cache.Policy, nil
	}
	rows, err := s.repo.ListSecurityRules(ctx)
	if err != nil {
		return gatewayPolicy{}, err
	}
	next := gatewayPolicy{
		CountryAllow: []storage.SecurityRule{},
		CountryDeny:  []storage.SecurityRule{},
		ASNAllow:     []storage.SecurityRule{},
		ASNDeny:      []storage.SecurityRule{},
		ISPAllow:     []storage.SecurityRule{},
		ISPDeny:      []storage.SecurityRule{},
		UAAllow:      []storage.SecurityRule{},
		UADeny:       []storage.SecurityRule{},
		RateRules:    []storage.SecurityRule{},
		WhitelistIPs: map[string]struct{}{},
	}
	for _, rule := range rows {
		if !rule.Enabled {
			continue
		}
		ruleType := strings.ToLower(strings.TrimSpace(rule.RuleType))
		action := strings.ToLower(strings.TrimSpace(rule.Action))
		target := strings.ToLower(strings.TrimSpace(rule.Target))
		if target == "" {
			target = "both"
		}
		rule.Target = target
		value := strings.TrimSpace(rule.Value)
		switch ruleType {
		case "country":
			country := strings.ToUpper(value)
			if country == "" {
				continue
			}
			rule.Value = country
			if action == "allow" {
				next.CountryAllow = append(next.CountryAllow, rule)
			} else if action == "deny" {
				next.CountryDeny = append(next.CountryDeny, rule)
			}
		case "asn":
			if value == "" {
				continue
			}
			rule.Value = value
			if action == "allow" {
				next.ASNAllow = append(next.ASNAllow, rule)
			} else if action == "deny" {
				next.ASNDeny = append(next.ASNDeny, rule)
			}
		case "isp":
			if value == "" {
				continue
			}
			rule.Value = strings.ToLower(value)
			if action == "allow" {
				next.ISPAllow = append(next.ISPAllow, rule)
			} else if action == "deny" {
				next.ISPDeny = append(next.ISPDeny, rule)
			}
		case "user_agent":
			if value == "" {
				continue
			}
			rule.Value = strings.ToLower(value)
			if action == "allow" {
				next.UAAllow = append(next.UAAllow, rule)
			} else if action == "deny" {
				next.UADeny = append(next.UADeny, rule)
			}
		case "ip_whitelist":
			if action != "allow" {
				continue
			}
			if ip := ipv4Only(value); ip != "" {
				next.WhitelistIPs[ip] = struct{}{}
			}
		case "rate_limit":
			if rule.Threshold <= 0 || rule.WindowSeconds <= 0 {
				continue
			}
			if strings.TrimSpace(rule.Scope) == "" {
				rule.Scope = "/"
			}
			if rule.BanSeconds <= 0 {
				rule.BanSeconds = 300
			}
			next.RateRules = append(next.RateRules, rule)
		}
	}
	next.DatacenterASNDeny = s.datacenterASNDenySet(ctx)
	next.InfraAllowIPs = map[string]struct{}{}
	for _, ip := range s.collectDatacenterFirewallProtectCached(ctx).AllowIPs {
		if v := ipv4Only(ip); v != "" {
			next.InfraAllowIPs[v] = struct{}{}
		}
	}
	s.gatewayPolicyMu.Lock()
	s.gatewayPolicy = gatewayPolicyCache{
		LoadedAt: time.Now(),
		Policy:   next,
	}
	s.gatewayPolicyMu.Unlock()
	return next, nil
}

func gatewayRuleAppliesToSource(target, source string) bool {
	t := strings.ToLower(strings.TrimSpace(target))
	s := strings.ToLower(strings.TrimSpace(source))
	if s == "" {
		s = "main"
	}
	switch t {
	case "", "both", "all", "global":
		return true
	case "main":
		return s == "main"
	case "lb":
		return s == "lb"
	default:
		return true
	}
}

func rulesContainsExactValue(rules []storage.SecurityRule, candidate, source string) bool {
	c := strings.TrimSpace(candidate)
	if c == "" {
		return false
	}
	for _, r := range rules {
		if !gatewayRuleAppliesToSource(r.Target, source) {
			continue
		}
		if strings.TrimSpace(r.Value) == c {
			return true
		}
	}
	return false
}

func hasApplicableRules(rules []storage.SecurityRule, source string) bool {
	for _, r := range rules {
		if gatewayRuleAppliesToSource(r.Target, source) {
			return true
		}
	}
	return false
}

func rulesContainsSubstringAny(rules []storage.SecurityRule, candidate, source string) bool {
	if candidate == "" {
		return false
	}
	lc := strings.ToLower(candidate)
	for _, r := range rules {
		if !gatewayRuleAppliesToSource(r.Target, source) {
			continue
		}
		v := strings.ToLower(strings.TrimSpace(r.Value))
		if v == "" {
			continue
		}
		if strings.Contains(lc, v) {
			return true
		}
	}
	return false
}

func gatewayBanRedisKey(ip string) string {
	return "gateway:ban:ip:" + strings.TrimSpace(ip)
}

type gatewayTempBanInfo struct {
	Why   string `json:"why"`
	Scope string `json:"scope,omitempty"`
	Limit string `json:"limit,omitempty"`
	Ban   int    `json:"ban,omitempty"`
}

func compactGatewayBanWhy(reason string) string {
	switch strings.TrimSpace(reason) {
	case "", "ip_temporarily_banned":
		return "rate_limit"
	case "rate_limit_exceeded":
		return "rate_limit"
	default:
		return strings.TrimSpace(reason)
	}
}

func formatGatewayTempBanReason(info gatewayTempBanInfo) string {
	why := compactGatewayBanWhy(info.Why)
	parts := []string{"temp_ban:" + why}
	if scope := strings.TrimSpace(info.Scope); scope != "" && scope != "/" {
		parts = append(parts, scope)
	}
	if limit := strings.TrimSpace(info.Limit); limit != "" {
		parts = append(parts, limit)
	}
	return strings.Join(parts, " ")
}

func parseGatewayTempBanInfo(raw string) gatewayTempBanInfo {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "1" {
		return gatewayTempBanInfo{}
	}
	var info gatewayTempBanInfo
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		return gatewayTempBanInfo{}
	}
	return info
}

func gatewayRateRedisKey(ruleID int64, ip string) string {
	return fmt.Sprintf("gateway:rate:%d:%s", ruleID, strings.TrimSpace(ip))
}

func (s *Server) logGatewayDeny(ctx context.Context, ruleType, reason, ip, path, method, userAgent string, geo geoIPLookupInfo, ruleID *int64, meta map[string]any) {
	rawMeta := "{}"
	if len(meta) > 0 {
		if b, err := json.Marshal(meta); err == nil {
			rawMeta = string(b)
		}
	}
	var asn *int64
	if geo.ASN > 0 {
		v := geo.ASN
		asn = &v
	}
	_ = s.repo.InsertSecurityLog(ctx, storage.SecurityLog{
		Decision:  "deny",
		Reason:    reason,
		IP:        ip,
		Country:   geo.Country,
		ASN:       asn,
		ISP:       geo.ISP,
		UserAgent: userAgent,
		Path:      path,
		Method:    method,
		RuleType:  ruleType,
		RuleID:    ruleID,
		Metadata:  json.RawMessage(rawMeta),
	})
}

type gatewayDecision struct {
	Allowed bool
	Reason  string
}

func geoASNPtr(geo geoIPLookupInfo) *int64 {
	if geo.ASN <= 0 {
		return nil
	}
	v := geo.ASN
	return &v
}

func (s *Server) applyGatewayBan(ctx context.Context, ban storage.SecurityBan, ttl time.Duration, why, limitLabel string) {
	ip := strings.TrimSpace(ban.IP)
	if ip == "" {
		return
	}
	if ttl <= 0 {
		ttl = time.Hour
	}
	if ban.ExpiresAt.IsZero() {
		ban.ExpiresAt = time.Now().UTC().Add(ttl)
	}
	ban.Active = true
	if strings.TrimSpace(ban.Scope) == "" {
		ban.Scope = "/"
	}
	if s.gatewayRedis != nil {
		info := gatewayTempBanInfo{
			Why:   compactGatewayBanWhy(why),
			Scope: ban.Scope,
			Limit: strings.TrimSpace(limitLabel),
			Ban:   int(ttl / time.Second),
		}
		payload := `{"why":"deny"}`
		if encoded, encErr := json.Marshal(info); encErr == nil {
			payload = string(encoded)
		}
		_ = s.gatewayRedis.Set(ctx, gatewayBanRedisKey(ip), payload, ttl).Err()
	}
	if existing, err := s.repo.GetActiveSecurityBanByIP(ctx, ip); err == nil && existing != nil {
		return
	}
	if _, err := s.repo.InsertSecurityBan(ctx, ban); err != nil {
		log.Printf("failed to insert security ban ip=%s reason=%s err=%v", ip, ban.Reason, err)
	}
}

func (s *Server) applyGatewayDenyBan(ctx context.Context, ip, reason, userAgent string, geo geoIPLookupInfo) {
	s.applyGatewayBan(ctx, storage.SecurityBan{
		IP:        ip,
		Scope:     "/",
		Reason:    strings.TrimSpace(reason),
		Country:   geo.Country,
		ASN:       geoASNPtr(geo),
		ISP:       geo.ISP,
		UserAgent: userAgent,
	}, time.Hour, reason, "")
}

func (s *Server) evaluateGatewayAccess(ctx context.Context, ip, path, method, userAgent, source string) (gatewayDecision, error) {
	ip = strings.TrimSpace(ip)
	path = strings.TrimSpace(path)
	method = strings.TrimSpace(method)
	userAgent = strings.TrimSpace(userAgent)
	source = strings.TrimSpace(source)
	if path == "" {
		path = "/"
	}
	if method == "" {
		method = http.MethodGet
	}
	if ip == "" {
		return gatewayDecision{Allowed: true}, nil
	}

	policy, err := s.loadGatewayPolicyCached(ctx, false)
	if err != nil {
		return gatewayDecision{}, err
	}
	if gatewayWhitelistAllows(policy, ip) {
		return gatewayDecision{Allowed: true}, nil
	}

	if s.gatewayRedis != nil {
		banRaw, banErr := s.gatewayRedis.Get(ctx, gatewayBanRedisKey(ip)).Result()
		if banErr == nil && strings.TrimSpace(banRaw) != "" {
			info := parseGatewayTempBanInfo(banRaw)
			if strings.TrimSpace(info.Why) == "" {
				if stored, lookupErr := s.repo.GetActiveSecurityBanByIP(ctx, ip); lookupErr == nil && stored != nil {
					info.Why = compactGatewayBanWhy(stored.Reason)
					if strings.TrimSpace(info.Scope) == "" {
						info.Scope = stored.Scope
					}
				}
			}
			if strings.TrimSpace(info.Why) == "" {
				info.Why = "rate_limit"
			}
			reason := formatGatewayTempBanReason(info)
			geo := s.lookupGeoIPInfo(ip)
			s.logGatewayDeny(ctx, "ban", reason, ip, path, method, userAgent, geo, nil, map[string]any{
				"source": source,
				"why":    info.Why,
				"scope":  info.Scope,
				"limit":  info.Limit,
			})
			return gatewayDecision{Allowed: false, Reason: reason}, nil
		}
	}

	geo := s.lookupGeoIPInfo(ip)
	country := strings.ToUpper(strings.TrimSpace(geo.Country))
	asn := ""
	if geo.ASN > 0 {
		asn = strconv.FormatInt(geo.ASN, 10)
	}
	isp := strings.TrimSpace(geo.ISP)

	if hasApplicableRules(policy.CountryAllow, source) && !rulesContainsExactValue(policy.CountryAllow, country, source) {
		s.logGatewayDeny(ctx, "country", "country_not_allowed", ip, path, method, userAgent, geo, nil, map[string]any{"source": source})
		s.applyGatewayDenyBan(ctx, ip, "country_not_allowed", userAgent, geo)
		return gatewayDecision{Allowed: false, Reason: "country_not_allowed"}, nil
	}
	if country != "" && rulesContainsExactValue(policy.CountryDeny, country, source) {
		s.logGatewayDeny(ctx, "country", "country_denied", ip, path, method, userAgent, geo, nil, map[string]any{"source": source})
		s.applyGatewayDenyBan(ctx, ip, "country_denied", userAgent, geo)
		return gatewayDecision{Allowed: false, Reason: "country_denied"}, nil
	}
	if hasApplicableRules(policy.ASNAllow, source) && !rulesContainsExactValue(policy.ASNAllow, asn, source) {
		s.logGatewayDeny(ctx, "asn", "asn_not_allowed", ip, path, method, userAgent, geo, nil, map[string]any{"source": source})
		s.applyGatewayDenyBan(ctx, ip, "asn_not_allowed", userAgent, geo)
		return gatewayDecision{Allowed: false, Reason: "asn_not_allowed"}, nil
	}
	if asn != "" && !rulesContainsExactValue(policy.ASNAllow, asn, source) {
		if _, infra := policy.InfraAllowIPs[ipv4Only(ip)]; !infra {
			if _, ok := policy.DatacenterASNDeny[asn]; ok {
				s.logGatewayDeny(ctx, "asn", "asn_datacenter_denied", ip, path, method, userAgent, geo, nil, map[string]any{"source": source})
				s.applyGatewayDenyBan(ctx, ip, "asn_datacenter_denied", userAgent, geo)
				return gatewayDecision{Allowed: false, Reason: "asn_datacenter_denied"}, nil
			}
		}
		if rulesContainsExactValue(policy.ASNDeny, asn, source) {
			s.logGatewayDeny(ctx, "asn", "asn_denied", ip, path, method, userAgent, geo, nil, map[string]any{"source": source})
			s.applyGatewayDenyBan(ctx, ip, "asn_denied", userAgent, geo)
			return gatewayDecision{Allowed: false, Reason: "asn_denied"}, nil
		}
	}
	if hasApplicableRules(policy.ISPAllow, source) && !rulesContainsSubstringAny(policy.ISPAllow, isp, source) {
		s.logGatewayDeny(ctx, "isp", "isp_not_allowed", ip, path, method, userAgent, geo, nil, map[string]any{"source": source})
		s.applyGatewayDenyBan(ctx, ip, "isp_not_allowed", userAgent, geo)
		return gatewayDecision{Allowed: false, Reason: "isp_not_allowed"}, nil
	}
	if rulesContainsSubstringAny(policy.ISPDeny, isp, source) {
		s.logGatewayDeny(ctx, "isp", "isp_denied", ip, path, method, userAgent, geo, nil, map[string]any{"source": source})
		s.applyGatewayDenyBan(ctx, ip, "isp_denied", userAgent, geo)
		return gatewayDecision{Allowed: false, Reason: "isp_denied"}, nil
	}
	if hasApplicableRules(policy.UAAllow, source) && !rulesContainsSubstringAny(policy.UAAllow, userAgent, source) {
		s.logGatewayDeny(ctx, "user_agent", "ua_not_allowed", ip, path, method, userAgent, geo, nil, map[string]any{"source": source})
		s.applyGatewayDenyBan(ctx, ip, "ua_not_allowed", userAgent, geo)
		return gatewayDecision{Allowed: false, Reason: "ua_not_allowed"}, nil
	}
	if rulesContainsSubstringAny(policy.UADeny, userAgent, source) {
		s.logGatewayDeny(ctx, "user_agent", "ua_denied", ip, path, method, userAgent, geo, nil, map[string]any{"source": source})
		s.applyGatewayDenyBan(ctx, ip, "ua_denied", userAgent, geo)
		return gatewayDecision{Allowed: false, Reason: "ua_denied"}, nil
	}

	if s.gatewayRedis != nil {
		for _, rule := range policy.RateRules {
			if !gatewayRuleAppliesToSource(rule.Target, source) {
				continue
			}
			scope := strings.TrimSpace(rule.Scope)
			if scope == "" {
				scope = "/"
			}
			if !strings.HasPrefix(path, scope) {
				continue
			}
			key := gatewayRateRedisKey(rule.ID, ip)
			count, incrErr := s.gatewayRedis.Incr(ctx, key).Result()
			if incrErr != nil {
				continue
			}
			if count == 1 {
				_ = s.gatewayRedis.Expire(ctx, key, time.Duration(rule.WindowSeconds)*time.Second).Err()
			}
			if int(count) <= rule.Threshold {
				continue
			}
			banTTL := time.Duration(rule.BanSeconds) * time.Second
			if banTTL <= 0 {
				banTTL = 5 * time.Minute
			}
			ruleID := rule.ID
			limitLabel := fmt.Sprintf("%d/%ds", rule.Threshold, rule.WindowSeconds)
			s.applyGatewayBan(ctx, storage.SecurityBan{
				IP:           ip,
				Scope:        scope,
				Reason:       "rate_limit_exceeded",
				Country:      geo.Country,
				ASN:          geoASNPtr(geo),
				ISP:          geo.ISP,
				UserAgent:    userAgent,
				SourceRuleID: &ruleID,
			}, banTTL, "rate_limit", limitLabel)
			firstReason := strings.TrimSpace("rate_limit_exceeded " + strings.TrimSpace(scope) + " " + limitLabel)
			s.logGatewayDeny(ctx, "rate_limit", firstReason, ip, path, method, userAgent, geo, &ruleID, map[string]any{
				"source":         source,
				"scope":          scope,
				"threshold":      rule.Threshold,
				"window_seconds": rule.WindowSeconds,
				"ban_seconds":    rule.BanSeconds,
				"count":          count,
			})
			return gatewayDecision{Allowed: false, Reason: firstReason}, nil
		}
	}
	return gatewayDecision{Allowed: true}, nil
}

func (s *Server) isValidInternalBearer(r *http.Request) bool {
	expected := strings.TrimSpace(s.cfg.InternalAPIToken)
	if expected == "" {
		return false
	}
	token := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer "))
	return token != "" && token == expected
}

var gatewayAccessLogLineRe = regexp.MustCompile(`^(\S+)\s+-\s+(\S+)\s+\[([^\]]+)\]\s+"([A-Z]+)\s+([^"]+?)\s+HTTP/[0-9.]+"\s+(\d{3})\s+(\d+)\s+"([^"]*)"\s+"([^"]*)"(?:\s+"([^"]*)")?$`)

var dockerComposePrefixRe = regexp.MustCompile(`^[a-zA-Z0-9_.-]+\s+\|\s+`)
var dockerTimestampPrefixRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T[0-9:.+-]+Z?\s+`)

func normalizeGatewayLogLine(raw string) string {
	line := strings.TrimSpace(raw)
	if line == "" {
		return ""
	}
	// docker compose logs prefixes lines with: "<service>  | ..."
	line = dockerComposePrefixRe.ReplaceAllString(line, "")
	// Some setups prepend RFC3339 timestamps on log lines.
	line = dockerTimestampPrefixRe.ReplaceAllString(line, "")
	return strings.TrimSpace(line)
}

type gatewayTrafficRow struct {
	ID           string `json:"id"`
	Source       string `json:"source"`      // main | lb
	SourceName   string `json:"source_name"` // MAIN | LB name
	Timestamp    string `json:"timestamp"`
	IP           string `json:"ip"`
	User         string `json:"user"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	Status       int    `json:"status"`
	Bytes        int64  `json:"bytes"`
	Referer      string `json:"referer"`
	UserAgent    string `json:"user_agent"`
	Country      string `json:"country"`
	ASN          int64  `json:"asn"`
	ISP          string `json:"isp"`
	IsStreamPath bool   `json:"is_stream_path"`
}

type gatewayTrafficRowInternal struct {
	row   gatewayTrafficRow
	at    time.Time
	valid bool
}

func gatewayTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "y", "on":
		return true
	default:
		return false
	}
}

func normalizeKnownIP(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "[") && strings.Contains(v, "]") {
		if host, _, err := net.SplitHostPort(v); err == nil {
			v = host
		}
	}
	if ip := net.ParseIP(v); ip != nil {
		return ip.String()
	}
	if host, _, err := net.SplitHostPort(v); err == nil {
		if ip := net.ParseIP(strings.TrimSpace(host)); ip != nil {
			return ip.String()
		}
	}
	if strings.Count(v, ":") == 1 {
		if host, _, ok := strings.Cut(v, ":"); ok {
			if ip := net.ParseIP(strings.TrimSpace(host)); ip != nil {
				return ip.String()
			}
		}
	}
	return ""
}

func addKnownIPToSet(set map[string]struct{}, raw string) {
	if set == nil {
		return
	}
	v := strings.TrimSpace(raw)
	if slash := strings.Index(v, "/"); slash > 0 {
		v = strings.TrimSpace(v[:slash])
	}
	ip := normalizeKnownIP(v)
	if ip == "" || ip == "0.0.0.0" || ip == "::" || ip == "127.0.0.1" || ip == "::1" {
		return
	}
	set[ip] = struct{}{}
}

func addKnownIPsFromLBMetadata(set map[string]struct{}, raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return
	}
	for _, key := range []string{"detected_public_ip", "public_ip"} {
		if value, ok := meta[key]; ok {
			addKnownIPToSet(set, fmt.Sprint(value))
		}
	}
}

func (s *Server) collectGatewayKnownIPs(ctx context.Context) (map[string]struct{}, []string) {
	known := make(map[string]struct{}, 1024)
	warnings := make([]string, 0, 3)

	lines, err := s.repo.ListLines(ctx, nil, 5000)
	if err != nil {
		warnings = append(warnings, "known_ips lines: "+err.Error())
	} else {
		for _, ln := range lines {
			addKnownIPToSet(known, ln.LastIP)
			addKnownIPToSet(known, ln.FirstIP)
		}
	}

	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		warnings = append(warnings, "known_ips lb_nodes: "+err.Error())
	} else {
		for _, node := range nodes {
			addKnownIPToSet(known, node.PublicIP)
			addKnownIPToSet(known, s.lbPublicIPForDisplay(node))
			addKnownIPsFromLBMetadata(known, node.Metadata)
		}
	}

	poolEntries, err := s.repo.ListIPPoolEntries(ctx)
	if err != nil {
		warnings = append(warnings, "known_ips ip_pool: "+err.Error())
	} else {
		for _, entry := range poolEntries {
			addKnownIPToSet(known, entry.IP)
		}
	}

	mainDNS := strings.TrimSpace(s.cfg.PublicDomain)
	if snap := s.readMainSettingsSnapshot(); strings.TrimSpace(snap.PublicDomain) != "" {
		mainDNS = strings.TrimSpace(snap.PublicDomain)
	}
	if mainDNS != "" {
		addKnownIPToSet(known, resolveHostIPv4(mainDNS))
	}
	for _, ip := range extractIPsFromNetplan(readAllNetplanLocal()) {
		addKnownIPToSet(known, ip)
	}

	proxies, err := s.repo.ListProxyNodes(ctx)
	if err != nil {
		warnings = append(warnings, "known_ips proxy_nodes: "+err.Error())
	} else {
		for _, node := range proxies {
			addKnownIPToSet(known, node.PublicIP)
			addKnownIPToSet(known, node.Host)
		}
	}
	panelLoginIPs, err := s.repo.ListKnownLoginIPsByRoles(ctx, []string{"ADMIN", "RESELLER", "SUBRESELLER"}, 10000)
	if err != nil {
		warnings = append(warnings, "known_ips panel_logins: "+err.Error())
	} else {
		for _, ip := range panelLoginIPs {
			addKnownIPToSet(known, ip)
		}
	}
	return known, warnings
}

func isGatewayStreamPath(path string) bool {
	pathLower := strings.ToLower(strings.TrimSpace(path))
	if pathLower == "" {
		return false
	}
	if strings.HasPrefix(pathLower, "/live/") ||
		strings.HasPrefix(pathLower, "/timeshift/") ||
		strings.HasPrefix(pathLower, "/movie/") ||
		strings.HasPrefix(pathLower, "/series/") ||
		strings.HasPrefix(pathLower, "/p/") ||
		pathLower == "/player_api.php" ||
		pathLower == "/panel_api.php" ||
		pathLower == "/get.php" ||
		pathLower == "/get_xtream.php" ||
		pathLower == "/xmltv.php" ||
		(strings.HasPrefix(pathLower, "/") && (strings.HasSuffix(pathLower, ".m3u8") || strings.HasSuffix(pathLower, ".ts"))) {
		return true
	}
	return false
}

func gatewayPathOnly(path string) string {
	p := strings.ToLower(strings.TrimSpace(path))
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	return p
}

func isGatewayControlPlanePath(path string) bool {
	p := gatewayPathOnly(path)
	if p == "" {
		return false
	}
	if strings.HasPrefix(p, "/api/internal/") || strings.HasPrefix(p, "/internal/") {
		return true
	}
	return isGatewayKnownControlPlaneTraffic(p, "")
}

func isGatewayPanelPath(path string) bool {
	p := gatewayPathOnly(path)
	if p == "" || p == "/" || p == "/login" || p == "/index.html" || p == "/favicon.ico" {
		return true
	}
	if strings.HasPrefix(p, "/api/admin") || strings.HasPrefix(p, "/assets/") || strings.HasPrefix(p, "/static/") {
		return true
	}
	if strings.HasPrefix(p, "/.") || strings.Contains(p, "..") {
		return false
	}
	if strings.HasSuffix(p, ".php") || strings.HasSuffix(p, ".json") || strings.HasSuffix(p, ".env") {
		return false
	}
	if strings.HasPrefix(p, "/api/") {
		return false
	}
	return true
}

func isGatewayDatacenterProbePath(path string) bool {
	p := gatewayPathOnly(path)
	switch p {
	case "/cloud_ips", "/.env", "/.git", "/.git/config", "/wp-login.php", "/xmlrpc.php",
		"/actuator", "/server-status", "/phpmyadmin", "/admin.php", "/config.json":
		return true
	}
	if strings.HasPrefix(p, "/.") {
		return true
	}
	if strings.Contains(p, "wp-admin") || strings.Contains(p, "phpmyadmin") {
		return true
	}
	return false
}

func (s *Server) denyDatacenterASNOnly(ctx context.Context, ip, path, method, userAgent, source string) bool {
	policy, err := s.loadGatewayPolicyCached(ctx, false)
	if err != nil || len(policy.DatacenterASNDeny) == 0 {
		return false
	}
	ip = ipv4Only(ip)
	if ip == "" {
		return false
	}
	if _, ok := policy.WhitelistIPs[ip]; ok {
		return false
	}
	if _, ok := policy.InfraAllowIPs[ip]; ok {
		return false
	}
	geo := s.lookupGeoIPInfo(ip)
	if geo.ASN <= 0 {
		return false
	}
	asn := strconv.FormatInt(geo.ASN, 10)
	if rulesContainsExactValue(policy.ASNAllow, asn, source) {
		return false
	}
	if _, ok := policy.DatacenterASNDeny[asn]; !ok {
		return false
	}
	s.logGatewayDeny(ctx, "asn", "asn_datacenter_denied", ip, path, method, userAgent, geo, nil, map[string]any{"source": source, "scope": "probe"})
	s.applyGatewayDenyBan(ctx, ip, "asn_datacenter_denied", userAgent, geo)
	return true
}

func isGatewayKnownControlPlaneTraffic(path string, userAgent string) bool {
	pathLower := strings.ToLower(strings.TrimSpace(path))
	uaLower := strings.ToLower(strings.TrimSpace(userAgent))
	if pathLower != "" {
		if strings.HasPrefix(pathLower, "/api/internal/nodes/heartbeat") ||
			strings.HasPrefix(pathLower, "/api/internal/sessions/") ||
			strings.HasPrefix(pathLower, "/internal/line-sessions") ||
			strings.HasPrefix(pathLower, "/internal/live-sessions") ||
			strings.HasPrefix(pathLower, "/internal/streams/watchdog/pass") {
			return true
		}
	}
	if uaLower == "" {
		return false
	}
	knownPrefixes := []string{
		"kalyx-lb-agent",
		"kalyx-stream-monitor",
		"kalyx-main-agent",
		"kalyx-agent",
	}
	for _, prefix := range knownPrefixes {
		if strings.HasPrefix(uaLower, prefix) {
			return true
		}
	}
	return false
}

func parseGatewayAccessLogLine(line, source, sourceName string) (gatewayTrafficRowInternal, bool) {
	line = normalizeGatewayLogLine(line)
	m := gatewayAccessLogLineRe.FindStringSubmatch(line)
	if len(m) == 0 {
		return gatewayTrafficRowInternal{}, false
	}
	status, _ := strconv.Atoi(strings.TrimSpace(m[6]))
	bytesOut, _ := strconv.ParseInt(strings.TrimSpace(m[7]), 10, 64)
	tsRaw := strings.TrimSpace(m[3])
	var parsedAt time.Time
	if tsRaw != "" {
		if t, err := time.Parse("02/Jan/2006:15:04:05 -0700", tsRaw); err == nil {
			parsedAt = t
		}
	}
	path := strings.TrimSpace(m[5])
	ip := strings.TrimSpace(m[1])
	method := strings.TrimSpace(m[4])
	ua := strings.TrimSpace(m[9])
	id := fmt.Sprintf("%s|%s|%s|%d", source, ip, path, status)
	if !parsedAt.IsZero() {
		id = fmt.Sprintf("%s|%d", id, parsedAt.Unix())
	}
	out := gatewayTrafficRow{
		ID:           id,
		Source:       source,
		SourceName:   sourceName,
		Timestamp:    tsRaw,
		IP:           ip,
		User:         strings.TrimSpace(m[2]),
		Method:       method,
		Path:         path,
		Status:       status,
		Bytes:        bytesOut,
		Referer:      strings.TrimSpace(m[8]),
		UserAgent:    ua,
		IsStreamPath: isGatewayStreamPath(path),
	}
	return gatewayTrafficRowInternal{
		row:   out,
		at:    parsedAt,
		valid: !parsedAt.IsZero(),
	}, true
}

func (s *Server) parseGatewayTrafficFromOutput(output, source, sourceName string) []gatewayTrafficRowInternal {
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	out := make([]gatewayTrafficRowInternal, 0, len(lines))
	for _, line := range lines {
		if row, ok := parseGatewayAccessLogLine(line, source, sourceName); ok {
			out = append(out, row)
		}
	}
	return out
}

func (s *Server) shouldBypassGatewayForRestreamPath(ctx context.Context, rawPath string) bool {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return false
	}
	parsedPath := rawPath
	if u, err := neturl.ParseRequestURI(rawPath); err == nil {
		parsedPath = strings.TrimSpace(u.Path)
	}
	if key, ok := extractOpaquePlaylistKeyFromPath(parsedPath); ok {
		if line, err := s.repo.GetLineByPlaylistKey(ctx, key); err == nil && line.RestreamProfile {
			return true
		}
	}
	jwtToken, _ := extractJWTAndStreamIDFromLivePath(parsedPath)
	if strings.TrimSpace(jwtToken) == "" {
		return false
	}
	claims, err := security.ValidatePlaybackJWT(jwtToken, s.cfg.JWTSignKey)
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			if expiredClaims, parseErr := parsePlaybackJWTAllowExpired(jwtToken, s.cfg.JWTSignKey); parseErr == nil {
				claims = expiredClaims
			} else {
				return false
			}
		} else {
			return false
		}
	}
	lineID, ok := int64Claim(claims, "line_id")
	if !ok || lineID <= 0 {
		return false
	}
	line, err := s.repo.GetLineByID(ctx, lineID)
	return err == nil && line.RestreamProfile
}

func (s *Server) handleInternalSecurityAuthz(w http.ResponseWriter, r *http.Request) {
	ip := strings.TrimSpace(clientIP(r))
	path := strings.TrimSpace(r.Header.Get("X-Original-URI"))
	if path == "" {
		path = strings.TrimSpace(r.URL.Query().Get("path"))
	}
	origMethod := xtreamCORSOriginalMethod(r)
	xtreamPreflight := strings.EqualFold(origMethod, http.MethodOptions) && isXtreamCORSPath(path)
	if r.Method != http.MethodGet && r.Method != http.MethodPost && !(r.Method == http.MethodOptions && xtreamPreflight) {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if xtreamPreflight {
		writeJSON(w, http.StatusOK, map[string]any{"status": "allow"})
		return
	}
	if isGatewayControlPlanePath(path) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "allow"})
		return
	}
	// Keep panel UI and panel API reachable even if gateway security rules/temporary bans trigger.
	// Apply full gateway policy only to public delivery routes. Probe paths from
	// datacenter ASNs (including the same ASN as an LB) are denied here.
	if !isGatewayStreamPath(path) {
		if isGatewayPanelPath(path) && !isGatewayDatacenterProbePath(path) {
			writeJSON(w, http.StatusOK, map[string]any{"status": "allow"})
			return
		}
		if s.denyDatacenterASNOnly(r.Context(), ip, path, r.Method, r.UserAgent(), "main") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "allow"})
		return
	}
	if s.shouldBypassGatewayForRestreamPath(r.Context(), path) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "allow"})
		return
	}
	method := strings.TrimSpace(r.Header.Get("X-Original-Method"))
	if method == "" {
		method = r.Method
	}
	userAgent := strings.TrimSpace(r.Header.Get("User-Agent"))
	decision, err := s.evaluateGatewayAccess(r.Context(), ip, path, method, userAgent, "main")
	if err != nil {
		http.Error(w, "policy service unavailable", http.StatusServiceUnavailable)
		return
	}
	if !decision.Allowed {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "allow"})
}

func (s *Server) handleInternalSecurityLBAuthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.isValidInternalBearer(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		IP        string `json:"ip"`
		Path      string `json:"path"`
		Method    string `json:"method"`
		UserAgent string `json:"user_agent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if isGatewayControlPlanePath(req.Path) {
		writeJSON(w, http.StatusOK, map[string]any{
			"allow":  true,
			"reason": "control_plane",
		})
		return
	}
	if s.shouldBypassGatewayForRestreamPath(r.Context(), req.Path) {
		writeJSON(w, http.StatusOK, map[string]any{
			"allow":  true,
			"reason": "restream_profile",
		})
		return
	}
	if !isGatewayStreamPath(req.Path) {
		if s.denyDatacenterASNOnly(r.Context(), req.IP, req.Path, req.Method, req.UserAgent, "lb") {
			writeJSON(w, http.StatusOK, map[string]any{
				"allow":  false,
				"reason": "asn_datacenter_denied",
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"allow":  true,
			"reason": "not_delivery_path",
		})
		return
	}
	decision, err := s.evaluateGatewayAccess(
		r.Context(),
		strings.TrimSpace(req.IP),
		strings.TrimSpace(req.Path),
		strings.TrimSpace(req.Method),
		strings.TrimSpace(req.UserAgent),
		"lb",
	)
	if err != nil {
		http.Error(w, "policy service unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"allow":  decision.Allowed,
		"reason": decision.Reason,
	})
}

func (s *Server) handleAdminSecurityGatewayRules(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		items, err := s.repo.ListSecurityRules(r.Context())
		if err != nil {
			http.Error(w, "failed to list security rules", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req struct {
			Items []storage.SecurityRule `json:"items"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		for i := range req.Items {
			req.Items[i].RuleType = strings.ToLower(strings.TrimSpace(req.Items[i].RuleType))
			req.Items[i].Action = strings.ToLower(strings.TrimSpace(req.Items[i].Action))
			req.Items[i].Target = strings.ToLower(strings.TrimSpace(req.Items[i].Target))
			if req.Items[i].Target == "" {
				req.Items[i].Target = "both"
			}
			if req.Items[i].Target != "main" && req.Items[i].Target != "lb" && req.Items[i].Target != "both" {
				http.Error(w, "invalid target (allowed: main, lb, both)", http.StatusBadRequest)
				return
			}
			req.Items[i].Value = strings.TrimSpace(req.Items[i].Value)
			req.Items[i].Scope = strings.TrimSpace(req.Items[i].Scope)
			if req.Items[i].Scope == "" {
				req.Items[i].Scope = "global"
			}
			if req.Items[i].RuleType == "rate_limit" {
				if req.Items[i].Threshold <= 0 || req.Items[i].WindowSeconds <= 0 {
					http.Error(w, "invalid rate_limit rule (threshold/window_seconds must be > 0)", http.StatusBadRequest)
					return
				}
				if req.Items[i].BanSeconds <= 0 {
					req.Items[i].BanSeconds = 300
				}
				if req.Items[i].Action == "" {
					req.Items[i].Action = "ban"
				}
			}
		}
		if err := s.repo.ReplaceSecurityRules(r.Context(), req.Items); err != nil {
			http.Error(w, "failed to save security rules", http.StatusInternalServerError)
			return
		}
		s.invalidateGatewayPolicyCache()
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UPDATE_GATEWAY_SECURITY_RULES", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
			"rules_count": len(req.Items),
		})
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func normalizeGatewayCountryList(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, raw := range values {
		v := strings.ToUpper(strings.TrimSpace(raw))
		if len(v) != 2 {
			continue
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func collectGatewayCountryRules(items []storage.SecurityRule, target string) ([]string, []string) {
	allows := []string{}
	denies := []string{}
	for _, item := range items {
		if !item.Enabled {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(item.RuleType), "country") {
			continue
		}
		if !gatewayRuleAppliesToSource(strings.TrimSpace(item.Target), target) {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(item.Action)) {
		case "allow":
			allows = append(allows, item.Value)
		case "deny":
			denies = append(denies, item.Value)
		}
	}
	return normalizeGatewayCountryList(allows), normalizeGatewayCountryList(denies)
}

func buildGatewayQuickReconcileCommand() string {
	return "bash -lc 'set -e; cd /app 2>/dev/null || cd \"$HOME/kalyx\" 2>/dev/null || cd /root/kalyx; chmod +x scripts/*.sh; KALYX_RECONCILE_QUICK=1 bash scripts/reconcile.sh'"
}

func buildGatewayCountryApplyCommand(allowCSV, denyCSV string) string {
	allowCSV = strings.ReplaceAll(strings.TrimSpace(allowCSV), "'", "")
	denyCSV = strings.ReplaceAll(strings.TrimSpace(denyCSV), "'", "")
	var b strings.Builder
	b.WriteString("bash -lc 'set -e; cd /app 2>/dev/null || cd \"$HOME/kalyx\" 2>/dev/null || cd /root/kalyx; f=.env; ")
	b.WriteString("upsert(){ k=\"$1\"; v=\"$2\"; ")
	b.WriteString("if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then ")
	b.WriteString("sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; ")
	b.WriteString("else echo \"${k}=${v}\" >> \"$f\"; fi; }; ")
	b.WriteString("upsert GATEWAY_COUNTRY_ALLOW " + allowCSV + "; ")
	b.WriteString("upsert GATEWAY_COUNTRY_DENY " + denyCSV + "; ")
	b.WriteString("upsert GATEWAY_COUNTRY_STATIC_NGINX true; ")
	b.WriteString("chmod +x scripts/*.sh; KALYX_RECONCILE_QUICK=1 bash scripts/reconcile.sh'")
	return b.String()
}

func (s *Server) handleAdminSecurityGatewayDeployCountries(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		Target string `json:"target"` // main | lbs | both
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.ToLower(strings.TrimSpace(req.Target))
	if target == "" {
		target = "main"
	}
	if target != "main" && target != "lbs" && target != "both" {
		http.Error(w, "invalid target (allowed: main, lbs, both)", http.StatusBadRequest)
		return
	}
	items, err := s.repo.ListSecurityRules(r.Context())
	if err != nil {
		http.Error(w, "failed to list security rules", http.StatusInternalServerError)
		return
	}

	mainAllow, mainDeny := collectGatewayCountryRules(items, "main")
	lbAllow, lbDeny := collectGatewayCountryRules(items, "lb")
	mainCmd := buildGatewayCountryApplyCommand(strings.Join(mainAllow, ","), strings.Join(mainDeny, ","))
	lbCmd := buildGatewayCountryApplyCommand(strings.Join(lbAllow, ","), strings.Join(lbDeny, ","))

	result := map[string]any{
		"target": target,
	}
	if target == "main" || target == "both" {
		out, runErr := s.runMainLocalApply(r.Context(), mainCmd, 180*time.Second)
		if runErr != nil {
			http.Error(w, "failed to deploy gateway country rules on main: "+runErr.Error(), http.StatusBadGateway)
			return
		}
		result["main"] = map[string]any{
			"allow_count": len(mainAllow),
			"deny_count":  len(mainDeny),
			"output":      out,
		}
	}
	if target == "lbs" || target == "both" {
		nodes, listErr := s.repo.ListLBNodes(r.Context())
		if listErr != nil {
			http.Error(w, "failed to list lb nodes", http.StatusInternalServerError)
			return
		}
		lbResults := make([]map[string]any, 0, len(nodes))
		for _, node := range nodes {
			if node.ID <= 0 {
				continue
			}
			out, runErr := s.runLBSSH(r.Context(), node.ID, lbCmd, 180*time.Second)
			item := map[string]any{
				"lb_id":       node.ID,
				"lb_name":     strings.TrimSpace(node.Name),
				"allow_count": len(lbAllow),
				"deny_count":  len(lbDeny),
			}
			if runErr != nil {
				item["status"] = "error"
				item["error"] = runErr.Error()
			} else {
				item["status"] = "ok"
				item["output"] = out
			}
			lbResults = append(lbResults, item)
		}
		result["lbs"] = lbResults
	}
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "DEPLOY_GATEWAY_COUNTRY_RULES", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
		"target":      target,
		"main_allow":  len(mainAllow),
		"main_deny":   len(mainDeny),
		"lb_allow":    len(lbAllow),
		"lb_deny":     len(lbDeny),
		"rules_count": len(items),
	})
	writeJSON(w, http.StatusOK, result)
}

type gatewayPathRedirectSettings struct {
	Enabled     bool     `json:"enabled"`
	RedirectURL string   `json:"redirect_url"`
	Paths       []string `json:"paths"`
}

func normalizeGatewayRedirectURL(raw string) string {
	v := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r", ""), "\n", ""))
	v = strings.ReplaceAll(v, ";", "")
	return v
}

func normalizeGatewayRedirectPaths(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, raw := range values {
		parts := strings.FieldsFunc(strings.ReplaceAll(strings.ReplaceAll(raw, "\r", "\n"), ",", "\n"), func(r rune) bool {
			return r == '\n' || r == ';'
		})
		for _, part := range parts {
			v := strings.TrimSpace(strings.ReplaceAll(part, "\\", "/"))
			if v == "" {
				continue
			}
			if strings.Contains(v, "://") {
				if parsed, err := neturl.Parse(v); err == nil {
					v = parsed.Path
				}
			}
			if idx := strings.IndexAny(v, "?#"); idx >= 0 {
				v = v[:idx]
			}
			if v == "" {
				v = "/"
			}
			if !strings.HasPrefix(v, "/") {
				v = "/" + v
			}
			for strings.Contains(v, "//") {
				v = strings.ReplaceAll(v, "//", "/")
			}
			if len(v) > 1 && strings.HasSuffix(v, "/") {
				v = strings.TrimSuffix(v, "/")
			}
			if v == "" {
				v = "/"
			}
			if _, ok := seen[v]; ok {
				continue
			}
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

func (s *Server) loadGatewayPathRedirectSettings(ctx context.Context) (gatewayPathRedirectSettings, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, "gateway_path_redirect_settings")
	if err != nil {
		return gatewayPathRedirectSettings{}, nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return gatewayPathRedirectSettings{}, nil
	}
	var cfg gatewayPathRedirectSettings
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return gatewayPathRedirectSettings{}, nil
	}
	cfg.RedirectURL = normalizeGatewayRedirectURL(cfg.RedirectURL)
	cfg.Paths = normalizeGatewayRedirectPaths(cfg.Paths)
	return cfg, nil
}

func (s *Server) saveGatewayPathRedirectSettings(ctx context.Context, cfg gatewayPathRedirectSettings) error {
	cfg.RedirectURL = normalizeGatewayRedirectURL(cfg.RedirectURL)
	cfg.Paths = normalizeGatewayRedirectPaths(cfg.Paths)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, "gateway_path_redirect_settings", string(raw))
}

func buildGatewayPathRedirectApplyCommand(cfg gatewayPathRedirectSettings) string {
	redirectURL := strings.ReplaceAll(strings.TrimSpace(cfg.RedirectURL), "'", "")
	pathsCSV := strings.ReplaceAll(strings.Join(normalizeGatewayRedirectPaths(cfg.Paths), ","), "'", "")
	enabled := "false"
	if cfg.Enabled {
		enabled = "true"
	}
	var b strings.Builder
	b.WriteString("bash -lc 'set -e; cd /app 2>/dev/null || cd \"$HOME/kalyx\" 2>/dev/null || cd /root/kalyx; f=.env; ")
	b.WriteString("upsert(){ k=\"$1\"; v=\"$2\"; ")
	b.WriteString("if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then ")
	b.WriteString("sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; ")
	b.WriteString("else echo \"${k}=${v}\" >> \"$f\"; fi; }; ")
	b.WriteString("upsert GATEWAY_PATH_REDIRECT_ENABLED " + enabled + "; ")
	b.WriteString("upsert GATEWAY_PATH_REDIRECT_URL " + redirectURL + "; ")
	b.WriteString("upsert GATEWAY_PATH_REDIRECT_PATHS " + pathsCSV + "; ")
	b.WriteString("chmod +x scripts/*.sh; KALYX_RECONCILE_QUICK=1 bash scripts/reconcile.sh'")
	return b.String()
}

func (s *Server) handleAdminSecurityGatewayPathRedirect(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		cfg, err := s.loadGatewayPathRedirectSettings(r.Context())
		if err != nil {
			http.Error(w, "failed to load gateway path redirect settings", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, cfg)
	case http.MethodPost:
		var req struct {
			Enabled     bool     `json:"enabled"`
			RedirectURL string   `json:"redirect_url"`
			Paths       []string `json:"paths"`
			PathsText   string   `json:"paths_text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		pathsInput := append([]string{}, req.Paths...)
		if strings.TrimSpace(req.PathsText) != "" {
			pathsInput = append(pathsInput, req.PathsText)
		}
		cfg := gatewayPathRedirectSettings{
			Enabled:     req.Enabled,
			RedirectURL: normalizeGatewayRedirectURL(req.RedirectURL),
			Paths:       normalizeGatewayRedirectPaths(pathsInput),
		}
		if cfg.Enabled {
			lc := strings.ToLower(cfg.RedirectURL)
			if !strings.HasPrefix(lc, "http://") && !strings.HasPrefix(lc, "https://") {
				http.Error(w, "redirect_url must start with http:// or https://", http.StatusBadRequest)
				return
			}
			if len(cfg.Paths) == 0 {
				http.Error(w, "at least one path is required when redirect is enabled", http.StatusBadRequest)
				return
			}
		}
		if err := s.saveGatewayPathRedirectSettings(r.Context(), cfg); err != nil {
			http.Error(w, "failed to save gateway path redirect settings", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UPDATE_GATEWAY_PATH_REDIRECT_SETTINGS", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
			"enabled":    cfg.Enabled,
			"path_count": len(cfg.Paths),
		})
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminSecurityGatewayDeployPathRedirect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		Target string `json:"target"` // main | lbs | both
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.ToLower(strings.TrimSpace(req.Target))
	if target == "" {
		target = "main"
	}
	if target != "main" && target != "lbs" && target != "both" {
		http.Error(w, "invalid target (allowed: main, lbs, both)", http.StatusBadRequest)
		return
	}
	cfg, err := s.loadGatewayPathRedirectSettings(r.Context())
	if err != nil {
		http.Error(w, "failed to load path redirect settings", http.StatusInternalServerError)
		return
	}
	cmd := buildGatewayPathRedirectApplyCommand(cfg)
	result := map[string]any{
		"target":       target,
		"enabled":      cfg.Enabled,
		"path_count":   len(cfg.Paths),
		"redirect_url": cfg.RedirectURL,
	}
	if target == "main" || target == "both" {
		out, runErr := s.runMainLocalApply(r.Context(), cmd, 180*time.Second)
		if runErr != nil {
			http.Error(w, "failed to deploy gateway path redirect on main: "+runErr.Error(), http.StatusBadGateway)
			return
		}
		result["main"] = map[string]any{
			"status": "ok",
			"output": out,
		}
	}
	if target == "lbs" || target == "both" {
		nodes, listErr := s.repo.ListLBNodes(r.Context())
		if listErr != nil {
			http.Error(w, "failed to list lb nodes", http.StatusInternalServerError)
			return
		}
		lbResults := make([]map[string]any, 0, len(nodes))
		for _, node := range nodes {
			if node.ID <= 0 {
				continue
			}
			out, runErr := s.runLBSSH(r.Context(), node.ID, cmd, 180*time.Second)
			item := map[string]any{
				"lb_id":   node.ID,
				"lb_name": strings.TrimSpace(node.Name),
			}
			if runErr != nil {
				item["status"] = "error"
				item["error"] = runErr.Error()
			} else {
				item["status"] = "ok"
				item["output"] = out
			}
			lbResults = append(lbResults, item)
		}
		result["lbs"] = lbResults
	}
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "DEPLOY_GATEWAY_PATH_REDIRECT", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
		"target":       target,
		"enabled":      cfg.Enabled,
		"path_count":   len(cfg.Paths),
		"redirect_url": cfg.RedirectURL,
	})
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleAdminSecurityGatewayDeployUserAgents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		Target string `json:"target"` // main | lbs | both
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.ToLower(strings.TrimSpace(req.Target))
	if target == "" {
		target = "main"
	}
	if target != "main" && target != "lbs" && target != "both" {
		http.Error(w, "invalid target (allowed: main, lbs, both)", http.StatusBadRequest)
		return
	}
	items, err := s.repo.ListSecurityRules(r.Context())
	if err != nil {
		http.Error(w, "failed to list security rules", http.StatusInternalServerError)
		return
	}
	countRules := func(source, action string) int {
		n := 0
		for _, item := range items {
			if !item.Enabled {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(item.RuleType), "user_agent") {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(item.Action), action) {
				continue
			}
			if !gatewayRuleAppliesToSource(strings.TrimSpace(item.Target), source) {
				continue
			}
			if strings.TrimSpace(item.Value) == "" {
				continue
			}
			n++
		}
		return n
	}
	mainAllowCount := countRules("main", "allow")
	mainDenyCount := countRules("main", "deny")
	lbAllowCount := countRules("lb", "allow")
	lbDenyCount := countRules("lb", "deny")

	cmd := buildGatewayQuickReconcileCommand()
	result := map[string]any{
		"target": target,
	}
	if target == "main" || target == "both" {
		out, runErr := s.runMainLocalApply(r.Context(), cmd, 180*time.Second)
		if runErr != nil {
			http.Error(w, "failed to deploy gateway user agent rules on main: "+runErr.Error(), http.StatusBadGateway)
			return
		}
		result["main"] = map[string]any{
			"allow_count": mainAllowCount,
			"deny_count":  mainDenyCount,
			"output":      out,
		}
	}
	if target == "lbs" || target == "both" {
		nodes, listErr := s.repo.ListLBNodes(r.Context())
		if listErr != nil {
			http.Error(w, "failed to list lb nodes", http.StatusInternalServerError)
			return
		}
		lbResults := make([]map[string]any, 0, len(nodes))
		for _, node := range nodes {
			if node.ID <= 0 {
				continue
			}
			out, runErr := s.runLBSSH(r.Context(), node.ID, cmd, 180*time.Second)
			item := map[string]any{
				"lb_id":       node.ID,
				"lb_name":     strings.TrimSpace(node.Name),
				"allow_count": lbAllowCount,
				"deny_count":  lbDenyCount,
			}
			if runErr != nil {
				item["status"] = "error"
				item["error"] = runErr.Error()
			} else {
				item["status"] = "ok"
				item["output"] = out
			}
			lbResults = append(lbResults, item)
		}
		result["lbs"] = lbResults
	}
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "DEPLOY_GATEWAY_USER_AGENT_RULES", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
		"target":      target,
		"main_allow":  mainAllowCount,
		"main_deny":   mainDenyCount,
		"lb_allow":    lbAllowCount,
		"lb_deny":     lbDenyCount,
		"rules_count": len(items),
	})
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleAdminSecurityGatewayCountryCatalog(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	items, err := s.loadGatewayGeoCountryCatalog(r.Context())
	if err != nil {
		http.Error(w, "failed to load geoip country catalog", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": len(items),
	})
}

type gatewayInspectorQuery struct {
	Scope          string
	OnlySuspicious bool
	HideKnownIPs   bool
	Limit          int
	TailN          int
	SSHTimeout     time.Duration
	ApplyLimit     bool
}

func (s *Server) collectGatewayInspectorRows(ctx context.Context, q gatewayInspectorQuery) (items []gatewayTrafficRow, warnings []string) {
	gatewayInspectorCollectMu.Lock()
	defer gatewayInspectorCollectMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	limit := q.Limit
	if limit < 1 {
		limit = 200
	}
	if limit > 5000 {
		limit = 5000
	}
	tailN := q.TailN
	if tailN <= 0 {
		tailN = limit * 4
	}
	if tailN < 100 {
		tailN = 100
	}
	if tailN > 20000 {
		tailN = 20000
	}
	scope := strings.ToLower(strings.TrimSpace(q.Scope))
	switch scope {
	case "main", "lb", "lbs", "both":
	default:
		scope = "both"
	}
	sshTimeout := q.SSHTimeout
	if sshTimeout <= 0 {
		sshTimeout = 45 * time.Second
	}

	includeMain := scope == "main" || scope == "both"
	includeLBs := scope == "lb" || scope == "lbs" || scope == "both"
	rows := make([]gatewayTrafficRowInternal, 0, limit*2)
	warnings = make([]string, 0, 4)
	knownIPs := make(map[string]struct{})
	if q.HideKnownIPs {
		collected, knownWarnings := s.collectGatewayKnownIPs(ctx)
		knownIPs = collected
		if len(knownWarnings) > 0 {
			warnings = append(warnings, knownWarnings...)
		}
	}

	if includeMain {
		mainBody := gatewayInspectorAccessLogScript([]string{"kalyx-nginx", "nginx"}, tailN)
		out, runErr := s.runMainLocalApply(ctx, gatewayInspectorTimedRemoteCommand(mainBody, gatewayInspectorRemoteTimeout(sshTimeout)), sshTimeout)
		if runErr != nil {
			warnings = append(warnings, "main: "+runErr.Error())
		} else {
			rows = append(rows, s.parseGatewayTrafficFromOutput(out, "main", "MAIN")...)
		}
	}
	if includeLBs {
		nodes, err := s.repo.ListLBNodes(ctx)
		if err != nil {
			warnings = append(warnings, "failed to list lb nodes: "+err.Error())
		} else {
			type lbLogResult struct {
				name string
				rows []gatewayTrafficRowInternal
				err  error
			}
			outCh := make(chan lbLogResult, len(nodes))
			var wg sync.WaitGroup
			for _, node := range nodes {
				if node.ID <= 0 {
					continue
				}
				wg.Add(1)
				go func(node storage.LBNode) {
					defer wg.Done()
					name := strings.TrimSpace(node.Name)
					remoteBody := gatewayInspectorAccessLogScript([]string{"kalyx-lb-nginx", "nginx"}, tailN)
					out, runErr := s.runLBSSH(ctx, node.ID, gatewayInspectorTimedRemoteCommand(remoteBody, gatewayInspectorRemoteTimeout(sshTimeout)), sshTimeout)
					if runErr != nil {
						outCh <- lbLogResult{name: name, err: runErr}
						return
					}
					outCh <- lbLogResult{name: name, rows: s.parseGatewayTrafficFromOutput(out, "lb", name)}
				}(node)
			}
			go func() {
				wg.Wait()
				close(outCh)
			}()
			for item := range outCh {
				if item.err != nil {
					warnings = append(warnings, fmt.Sprintf("lb %s: %v", item.name, item.err))
					continue
				}
				rows = append(rows, item.rows...)
			}
		}
	}

	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].valid && rows[j].valid {
			return rows[i].at.After(rows[j].at)
		}
		if rows[i].valid {
			return true
		}
		if rows[j].valid {
			return false
		}
		return rows[i].row.ID > rows[j].row.ID
	})
	seen := make(map[string]struct{}, len(rows))
	items = make([]gatewayTrafficRow, 0, limit)
	geoCache := make(map[string]geoIPLookupInfo)
	for _, wrapped := range rows {
		row := wrapped.row
		id := strings.TrimSpace(row.ID)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if q.OnlySuspicious && (row.IsStreamPath || isGatewayKnownControlPlaneTraffic(row.Path, row.UserAgent)) {
			continue
		}
		if q.HideKnownIPs {
			if ip := normalizeKnownIP(row.IP); ip != "" {
				if _, ok := knownIPs[ip]; ok {
					continue
				}
			}
		}
		if row.IP != "" && row.IP != "-" {
			if info, ok := geoCache[row.IP]; ok {
				row.Country = info.Country
				row.ASN = info.ASN
				row.ISP = info.ISP
			} else {
				info := s.lookupGeoIPInfo(row.IP)
				row.Country = info.Country
				row.ASN = info.ASN
				row.ISP = info.ISP
				geoCache[row.IP] = info
			}
		}
		items = append(items, row)
		if q.ApplyLimit && len(items) >= limit {
			break
		}
	}
	return items, warnings
}

func (s *Server) handleAdminSecurityGatewayTraffic(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
	onlySuspicious := gatewayTruthy(r.URL.Query().Get("only_suspicious"))
	hideKnownIPs := gatewayTruthy(r.URL.Query().Get("hide_known_ips"))
	items, warnings := s.collectGatewayInspectorRows(r.Context(), gatewayInspectorQuery{
		Scope:          scope,
		OnlySuspicious: onlySuspicious,
		HideKnownIPs:   hideKnownIPs,
		Limit:          limit,
		SSHTimeout:     45 * time.Second,
		ApplyLimit:     true,
	})
	if items == nil {
		items = []gatewayTrafficRow{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"limit":           limit,
		"scope":           scope,
		"only_suspicious": onlySuspicious,
		"hide_known_ips":  hideKnownIPs,
		"items":           items,
		"warnings":        warnings,
	})
}

func (s *Server) handleAdminSecurityUserFind(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Query string `json:"query"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	raw := strings.TrimSpace(req.Query)
	if raw == "" {
		http.Error(w, "query is required", http.StatusBadRequest)
		return
	}
	extracted := parseSecurityUserFindQuery(raw)
	resolveByID := func(lineID int64) (*storage.Line, error) {
		if lineID <= 0 {
			return nil, nil
		}
		ln, err := s.repo.GetLineByID(r.Context(), lineID)
		if err != nil {
			return nil, err
		}
		return &ln, nil
	}
	resolveByUsername := func(username string) (*storage.Line, error) {
		username = strings.TrimSpace(username)
		if username == "" {
			return nil, nil
		}
		ln, err := s.repo.GetLineByUsername(r.Context(), username)
		if err != nil {
			return nil, err
		}
		return &ln, nil
	}
	resolveByPlaylistKey := func(key string) (*storage.Line, error) {
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, nil
		}
		ln, err := s.repo.GetLineByPlaylistKey(r.Context(), key)
		if err != nil {
			return nil, err
		}
		return &ln, nil
	}

	var (
		found     *storage.Line
		matchedBy string
	)
	if found == nil && extracted.LineID > 0 {
		if ln, err := resolveByID(extracted.LineID); err == nil && ln != nil {
			found = ln
			matchedBy = "line_id"
		}
	}
	if found == nil && extracted.Username != "" {
		if ln, err := resolveByUsername(extracted.Username); err == nil && ln != nil {
			found = ln
			matchedBy = "username"
		}
	}
	if found == nil && extracted.PlaylistKey != "" {
		if ln, err := resolveByPlaylistKey(extracted.PlaylistKey); err == nil && ln != nil {
			found = ln
			matchedBy = "playlist_key"
		}
	}
	if found == nil && extracted.JWTToken != "" {
		if claims, err := security.ValidatePlaybackJWT(extracted.JWTToken, s.cfg.JWTSignKey); err == nil {
			if lineID, ok := int64Claim(claims, "line_id"); ok && lineID > 0 {
				if ln, err := resolveByID(lineID); err == nil && ln != nil {
					found = ln
					matchedBy = "jwt_line_id"
				}
			}
		} else if claims, err := parsePlaybackJWTAllowExpired(extracted.JWTToken, s.cfg.JWTSignKey); err == nil {
			if lineID, ok := int64Claim(claims, "line_id"); ok && lineID > 0 {
				if ln, err := resolveByID(lineID); err == nil && ln != nil {
					found = ln
					matchedBy = "jwt_line_id_expired"
				}
			}
		}
	}
	if found == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": "line not found",
			"extracted": map[string]any{
				"line_id":      extracted.LineID,
				"username":     extracted.Username,
				"password":     extracted.Password,
				"playlist_key": extracted.PlaylistKey,
				"jwt_found":    extracted.JWTToken != "",
			},
		})
		return
	}
	password, passErr := s.repo.GetLinePassword(r.Context(), found.ID, s.cfg.EncKey)
	if passErr != nil {
		password = ""
	}
	passwordProvided := strings.TrimSpace(extracted.Password)
	passwordMatches := true
	if passwordProvided != "" && password != "" {
		passwordMatches = passwordProvided == password
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"matched_by": matchedBy,
		"line":       found,
		"password":   password,
		"password_match": map[string]any{
			"checked": passwordProvided != "",
			"value":   passwordMatches,
		},
		"extracted": map[string]any{
			"line_id":      extracted.LineID,
			"username":     extracted.Username,
			"password":     extracted.Password,
			"playlist_key": extracted.PlaylistKey,
			"jwt_found":    extracted.JWTToken != "",
		},
	})
}

func (s *Server) handleAdminSecurityGatewayBans(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	items, err := s.repo.ListRecentSecurityBans(r.Context(), limit)
	if err != nil {
		log.Printf("failed to list security bans: %v", err)
		http.Error(w, "failed to list security bans", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAdminSecurityGatewayBanByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rawID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/admin/security/gateway/bans/"))
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "invalid ban id", http.StatusBadRequest)
		return
	}
	ban, err := s.repo.GetSecurityBanByID(r.Context(), id)
	if err != nil {
		http.Error(w, "failed to read ban", http.StatusInternalServerError)
		return
	}
	if ban == nil {
		http.Error(w, "ban not found", http.StatusNotFound)
		return
	}
	if s.gatewayRedis != nil && strings.TrimSpace(ban.IP) != "" {
		_ = s.gatewayRedis.Del(r.Context(), gatewayBanRedisKey(ban.IP)).Err()
	}
	if err := s.repo.DeactivateSecurityBan(r.Context(), id); err != nil {
		http.Error(w, "failed to deactivate ban", http.StatusInternalServerError)
		return
	}
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UNBAN_GATEWAY_IP", "security", fmt.Sprintf("%d", id), clientIP(r), r.UserAgent(), map[string]any{
		"ip": ban.IP,
	})
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleAdminLogsGeoIP(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit := 300
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	if limit <= 0 {
		limit = 300
	}
	if limit > 1000 {
		limit = 1000
	}
	items, err := s.repo.ListAuditLogsByActionPrefix(r.Context(), "GEOIP_", limit)
	if err != nil {
		http.Error(w, "failed to list geoip logs", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAdminLogsAuth(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	items, err := s.repo.ListAuditLogsByActionPrefix(r.Context(), "PANEL_LOGIN", 400)
	if err != nil {
		http.Error(w, "failed to list auth logs", http.StatusInternalServerError)
		return
	}
	usernameByID := map[int64]string{}
	resolveName := func(id int64) string {
		if id <= 0 {
			return ""
		}
		if cached, ok := usernameByID[id]; ok {
			return cached
		}
		name := ""
		if n, getErr := s.repo.GetUsernameByID(r.Context(), id); getErr == nil {
			name = strings.TrimSpace(n)
		}
		usernameByID[id] = name
		return name
	}
	for i := range items {
		meta := items[i].Metadata
		if meta == nil {
			meta = map[string]any{}
			items[i].Metadata = meta
		}
		existing := ""
		if raw, ok := meta["username"]; ok && raw != nil {
			existing = strings.TrimSpace(fmt.Sprintf("%v", raw))
			if strings.EqualFold(existing, "<nil>") {
				existing = ""
			}
		}
		if existing != "" {
			continue
		}
		userID, _ := strconv.ParseInt(strings.TrimSpace(items[i].TargetID), 10, 64)
		if userID <= 0 && items[i].ActorUserID != nil {
			userID = *items[i].ActorUserID
		}
		if name := resolveName(userID); name != "" {
			meta["username"] = name
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAdminLogsCredits(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || (user.Role != RoleAdmin && user.Role != RoleReseller && user.Role != RoleSubreseller) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var scopeUserID *int64
	if user.Role == RoleAdmin {
		if raw := strings.TrimSpace(r.URL.Query().Get("user_id")); raw != "" {
			if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
				scopeUserID = &parsed
			}
		}
	} else {
		scopeUserID = &user.ID
	}
	items, err := s.repo.ListCreditLedger(r.Context(), scopeUserID, 500)
	if err != nil {
		http.Error(w, "failed to list credit logs", http.StatusInternalServerError)
		return
	}
	usernameByID := map[int64]string{}
	resolveName := func(id int64) string {
		if id <= 0 {
			return "-"
		}
		if cached, ok := usernameByID[id]; ok {
			return cached
		}
		name := fmt.Sprintf("#%d", id)
		if u, getErr := s.repo.GetUserByID(r.Context(), id); getErr == nil {
			candidate := strings.TrimSpace(u.Username)
			if candidate != "" {
				name = candidate
			}
		}
		usernameByID[id] = name
		return name
	}
	filtered := make([]storage.CreditLedgerEntry, 0, len(items))
	for _, item := range items {
		if strings.Contains(strings.ToUpper(strings.TrimSpace(item.Action)), "_REFUND") {
			continue
		}
		if item.Metadata == nil {
			item.Metadata = map[string]any{}
		}
		fromLabel := "SYSTEM"
		if item.FromUserID != nil {
			fromLabel = resolveName(*item.FromUserID)
		}
		toLabel := "CONSUMED"
		if item.ToUserID != nil {
			toLabel = resolveName(*item.ToUserID)
		}
		item.Metadata["from_label"] = fromLabel
		item.Metadata["to_label"] = toLabel
		filtered = append(filtered, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": filtered})
}

func (s *Server) handleAdminLogsClients(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit := 500
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	if limit <= 0 {
		limit = 500
	}
	if limit > 1000 {
		limit = 1000
	}
	items, err := s.repo.ListAuditLogsByActionPrefix(r.Context(), "CLIENT_LINE_", limit)
	if err != nil {
		http.Error(w, "failed to list client logs", http.StatusInternalServerError)
		return
	}
	usernameByID := map[int64]string{}
	resolveName := func(id int64) string {
		if id <= 0 {
			return "-"
		}
		if cached, ok := usernameByID[id]; ok {
			return cached
		}
		name := fmt.Sprintf("#%d", id)
		if u, getErr := s.repo.GetUserByID(r.Context(), id); getErr == nil {
			candidate := strings.TrimSpace(u.Username)
			if candidate != "" {
				name = candidate
			}
		}
		usernameByID[id] = name
		return name
	}
	for i := range items {
		if items[i].Metadata == nil {
			items[i].Metadata = map[string]any{}
		}
		assignedTo := strings.TrimSpace(fmt.Sprintf("%v", items[i].Metadata["owner_username"]))
		if assignedTo == "" || assignedTo == "<nil>" {
			rawOwnerID := strings.TrimSpace(fmt.Sprintf("%v", items[i].Metadata["owner_user_id"]))
			if rawOwnerID != "" && rawOwnerID != "<nil>" {
				if ownerID, parseErr := strconv.ParseInt(rawOwnerID, 10, 64); parseErr == nil && ownerID > 0 {
					assignedTo = resolveName(ownerID)
				}
			}
		}
		if assignedTo == "" || assignedTo == "<nil>" {
			assignedTo = "-"
		}
		items[i].Metadata["assigned_to"] = assignedTo
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAdminLogsEndUsers(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	beforeID := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("before_id")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			beforeID = n
		}
	}
	username := strings.TrimSpace(r.URL.Query().Get("username"))
	if len(username) > 80 {
		username = username[:80]
	}
	items, hasMore, err := s.repo.ListAuditLogsByActionPrefixPaged(r.Context(), "ENDUSER_", username, beforeID, limit)
	if err != nil {
		http.Error(w, "failed to list end-user logs", http.StatusInternalServerError)
		return
	}
	lineUsernameByID := map[int64]string{}
	streamNameByID := map[int64]string{}
	resolveLineUsername := func(lineID int64) string {
		if lineID <= 0 {
			return ""
		}
		if cached, ok := lineUsernameByID[lineID]; ok {
			return cached
		}
		ln, lineErr := s.repo.GetLineByID(r.Context(), lineID)
		if lineErr != nil {
			lineUsernameByID[lineID] = ""
			return ""
		}
		name := strings.TrimSpace(ln.Username)
		lineUsernameByID[lineID] = name
		return name
	}
	resolveStreamName := func(streamID int64) string {
		if streamID <= 0 {
			return ""
		}
		if cached, ok := streamNameByID[streamID]; ok {
			return cached
		}
		if baseSeriesID, seasonNo, episodeNo, isVirtualEpisode := parseSeriesEpisodeVirtualID(streamID); isVirtualEpisode {
			baseName, ok := streamNameByID[baseSeriesID]
			if !ok {
				base, baseErr := s.repo.GetStreamByID(r.Context(), baseSeriesID)
				if baseErr == nil {
					baseName = strings.TrimSpace(base.Name)
				}
				streamNameByID[baseSeriesID] = baseName
			}
			name := ""
			if baseName != "" {
				name = fmt.Sprintf("%s S%02dE%02d", baseName, seasonNo, episodeNo)
			} else {
				name = fmt.Sprintf("Series S%02dE%02d", seasonNo, episodeNo)
			}
			streamNameByID[streamID] = name
			return name
		}
		stream, streamErr := s.repo.GetStreamByID(r.Context(), streamID)
		if streamErr != nil {
			streamNameByID[streamID] = ""
			return ""
		}
		name := strings.TrimSpace(stream.Name)
		streamNameByID[streamID] = name
		return name
	}
	parseAnyInt64 := func(v any) int64 {
		switch t := v.(type) {
		case float64:
			return int64(t)
		case int64:
			return t
		case int:
			return int64(t)
		case json.Number:
			n, _ := t.Int64()
			return n
		case string:
			n, _ := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
			return n
		default:
			return 0
		}
	}
	for i := range items {
		meta := items[i].Metadata
		if meta == nil {
			meta = map[string]any{}
			items[i].Metadata = meta
		}
		lineID, _ := strconv.ParseInt(strings.TrimSpace(items[i].TargetID), 10, 64)
		if lineID <= 0 {
			lineID = parseAnyInt64(meta["line_id"])
		}
		existingUsername := ""
		if rawUser, hasUser := meta["username"]; hasUser && rawUser != nil {
			existingUsername = strings.TrimSpace(fmt.Sprintf("%v", rawUser))
			if strings.EqualFold(existingUsername, "<nil>") {
				existingUsername = ""
			}
		}
		if existingUsername == "" {
			if username := resolveLineUsername(lineID); username != "" {
				meta["username"] = username
			}
		}
		streamRaw := parseAnyInt64(meta["stream_id"])
		if streamRaw <= 0 {
			streamRaw = parseAnyInt64(meta["last_stream"])
		}
		if streamRaw > 0 {
			if streamName := resolveStreamName(streamRaw); streamName != "" {
				meta["last_stream"] = streamName
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":     items,
		"has_more":  hasMore,
		"page_size": limit,
		"before_id": beforeID,
		"username":  username,
	})
}

type auditLogsSettings struct {
	GeoIP    auditLogsTabSettings `json:"geoip"`
	Auth     auditLogsTabSettings `json:"auth"`
	Credits  auditLogsTabSettings `json:"credits"`
	Clients  auditLogsTabSettings `json:"clients"`
	EndUsers auditLogsTabSettings `json:"endusers"`
	System   auditLogsTabSettings `json:"system"`
}

type auditLogsTabSettings struct {
	RetentionDays int    `json:"retention_days"`
	NeverDelete   bool   `json:"never_delete"`
	LastCleanupAt string `json:"last_cleanup_at,omitempty"`
}

func defaultAuditLogsSettings() auditLogsSettings {
	return auditLogsSettings{
		GeoIP:    auditLogsTabSettings{RetentionDays: 30},
		Auth:     auditLogsTabSettings{RetentionDays: 30},
		Credits:  auditLogsTabSettings{RetentionDays: 30},
		Clients:  auditLogsTabSettings{RetentionDays: 30},
		EndUsers: auditLogsTabSettings{RetentionDays: 30},
		System:   auditLogsTabSettings{RetentionDays: 30},
	}
}

func normalizeAuditLogsTabSettings(tab auditLogsTabSettings) auditLogsTabSettings {
	if tab.NeverDelete {
		return tab
	}
	if tab.RetentionDays < 1 {
		tab.RetentionDays = 30
	}
	if tab.RetentionDays > 3650 {
		tab.RetentionDays = 3650
	}
	return tab
}

func (cfg auditLogsSettings) forScope(scope string) (auditLogsTabSettings, bool) {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "geoip":
		return cfg.GeoIP, true
	case "auth":
		return cfg.Auth, true
	case "credits":
		return cfg.Credits, true
	case "clients":
		return cfg.Clients, true
	case "endusers":
		return cfg.EndUsers, true
	case "system":
		return cfg.System, true
	default:
		return auditLogsTabSettings{}, false
	}
}

func (cfg *auditLogsSettings) setForScope(scope string, tab auditLogsTabSettings) bool {
	tab = normalizeAuditLogsTabSettings(tab)
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "geoip":
		cfg.GeoIP = tab
		return true
	case "auth":
		cfg.Auth = tab
		return true
	case "credits":
		cfg.Credits = tab
		return true
	case "clients":
		cfg.Clients = tab
		return true
	case "endusers":
		cfg.EndUsers = tab
		return true
	case "system":
		cfg.System = tab
		return true
	default:
		return false
	}
}

func auditLogScopeActionPrefix(scope string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "geoip":
		return "GEOIP_", true
	case "auth":
		return "PANEL_LOGIN", true
	case "credits":
		return "CREDIT_", true
	case "clients":
		return "CLIENT_LINE_", true
	case "endusers":
		return "ENDUSER_", true
	default:
		return "", false
	}
}

func (s *Server) handleAdminLogsSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		cfg, err := s.loadAuditLogsSettings(r.Context())
		if err != nil {
			http.Error(w, "failed to load logs settings", http.StatusInternalServerError)
			return
		}
		scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
		if scope == "" {
			scope = "geoip"
		}
		tab, ok := cfg.forScope(scope)
		if !ok {
			http.Error(w, "invalid scope", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"scope":           scope,
			"retention_days":  tab.RetentionDays,
			"never_delete":    tab.NeverDelete,
			"last_cleanup_at": tab.LastCleanupAt,
		})
	case http.MethodPost:
		var req struct {
			Scope         string `json:"scope"`
			RetentionDays int    `json:"retention_days"`
			NeverDelete   bool   `json:"never_delete"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		scope := strings.ToLower(strings.TrimSpace(req.Scope))
		if scope == "" {
			scope = "geoip"
		}
		cfg, err := s.loadAuditLogsSettings(r.Context())
		if err != nil {
			http.Error(w, "failed to load logs settings", http.StatusInternalServerError)
			return
		}
		tab, ok := cfg.forScope(scope)
		if !ok {
			http.Error(w, "invalid scope", http.StatusBadRequest)
			return
		}
		tab.NeverDelete = req.NeverDelete
		tab.RetentionDays = req.RetentionDays
		cfg.setForScope(scope, tab)
		if err := s.saveAuditLogsSettings(r.Context(), cfg); err != nil {
			http.Error(w, "failed to save logs settings", http.StatusInternalServerError)
			return
		}
		tab, _ = cfg.forScope(scope)
		writeJSON(w, http.StatusOK, map[string]any{
			"scope":           scope,
			"retention_days":  tab.RetentionDays,
			"never_delete":    tab.NeverDelete,
			"last_cleanup_at": tab.LastCleanupAt,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminLogsCleanup(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Scope string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if scope == "" {
		scope = "all"
	}
	var deleted int64
	switch scope {
	case "geoip":
		prefix, _ := auditLogScopeActionPrefix(scope)
		n, err := s.repo.DeleteAuditLogsByActionPrefix(r.Context(), prefix)
		if err != nil {
			http.Error(w, "failed to cleanup geoip logs", http.StatusInternalServerError)
			return
		}
		deleted = n
	case "auth":
		prefix, _ := auditLogScopeActionPrefix(scope)
		n, err := s.repo.DeleteAuditLogsByActionPrefix(r.Context(), prefix)
		if err != nil {
			http.Error(w, "failed to cleanup auth logs", http.StatusInternalServerError)
			return
		}
		deleted = n
	case "credits":
		n, err := s.repo.DeleteCreditLedger(r.Context())
		if err != nil {
			http.Error(w, "failed to cleanup credits logs", http.StatusInternalServerError)
			return
		}
		deleted = n
	case "clients":
		prefix, _ := auditLogScopeActionPrefix(scope)
		n, err := s.repo.DeleteAuditLogsByActionPrefix(r.Context(), prefix)
		if err != nil {
			http.Error(w, "failed to cleanup client logs", http.StatusInternalServerError)
			return
		}
		deleted = n
	case "endusers":
		prefix, _ := auditLogScopeActionPrefix(scope)
		n, err := s.repo.DeleteAuditLogsByActionPrefix(r.Context(), prefix)
		if err != nil {
			http.Error(w, "failed to cleanup end-user logs", http.StatusInternalServerError)
			return
		}
		deleted = n
	case "system":
		n, err := s.cleanupSystemLogs(r.Context())
		if err != nil && n == 0 {
			http.Error(w, "failed to cleanup system logs", http.StatusInternalServerError)
			return
		}
		deleted = n
	case "all":
		g, err := s.repo.DeleteAuditLogsByActionPrefix(r.Context(), "GEOIP_")
		if err != nil {
			http.Error(w, "failed to cleanup logs", http.StatusInternalServerError)
			return
		}
		a, err := s.repo.DeleteAuditLogsByActionPrefix(r.Context(), "PANEL_LOGIN")
		if err != nil {
			http.Error(w, "failed to cleanup logs", http.StatusInternalServerError)
			return
		}
		c, err := s.repo.DeleteCreditLedger(r.Context())
		if err != nil {
			http.Error(w, "failed to cleanup logs", http.StatusInternalServerError)
			return
		}
		cl, err := s.repo.DeleteAuditLogsByActionPrefix(r.Context(), "CLIENT_LINE_")
		if err != nil {
			http.Error(w, "failed to cleanup logs", http.StatusInternalServerError)
			return
		}
		eu, err := s.repo.DeleteAuditLogsByActionPrefix(r.Context(), "ENDUSER_")
		if err != nil {
			http.Error(w, "failed to cleanup logs", http.StatusInternalServerError)
			return
		}
		sys, _ := s.cleanupSystemLogs(r.Context())
		deleted = g + a + c + cl + eu + sys
	default:
		http.Error(w, "invalid scope", http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"scope":   scope,
		"deleted": deleted,
	})
}

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || (user.Role != RoleAdmin && user.Role != RoleReseller) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		var roleFilter *string
		if raw := strings.TrimSpace(r.URL.Query().Get("role")); raw != "" {
			v := strings.ToUpper(raw)
			roleFilter = &v
		}
		var ownerFilter *int64
		if user.Role == RoleReseller {
			ownerFilter = &user.ID
		} else if raw := strings.TrimSpace(r.URL.Query().Get("owner_user_id")); raw != "" {
			if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
				ownerFilter = &parsed
			}
		}
		items, err := s.repo.ListUsers(r.Context(), roleFilter, ownerFilter, 500)
		if err != nil {
			http.Error(w, "failed to list users", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req struct {
			Username    string `json:"username"`
			Password    string `json:"password"`
			Role        string `json:"role"`
			OwnerUserID int64  `json:"owner_user_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		role := strings.ToUpper(strings.TrimSpace(req.Role))
		if role != string(RoleAdmin) && role != string(RoleReseller) && role != string(RoleSubreseller) && role != string(RoleClient) {
			http.Error(w, "invalid role", http.StatusBadRequest)
			return
		}
		var ownerUserID *int64
		var ownerUsername string
		if role == string(RoleAdmin) {
			if !isAdmin(user) {
				http.Error(w, "only admin can create admin", http.StatusForbidden)
				return
			}
			adminOwnerID := user.ID
			ownerUserID = &adminOwnerID
			if adminInfo, err := s.repo.GetUserByID(r.Context(), user.ID); err == nil {
				ownerUsername = strings.TrimSpace(adminInfo.Username)
			}
		} else if role == string(RoleReseller) {
			if !isAdmin(user) {
				http.Error(w, "only admin can create reseller", http.StatusForbidden)
				return
			}
			adminOwnerID := user.ID
			ownerUserID = &adminOwnerID
			if adminInfo, err := s.repo.GetUserByID(r.Context(), user.ID); err == nil {
				ownerUsername = strings.TrimSpace(adminInfo.Username)
			}
		} else {
			owner := req.OwnerUserID
			if user.Role == RoleReseller {
				owner = user.ID
			}
			if owner <= 0 {
				http.Error(w, "owner_user_id is required", http.StatusBadRequest)
				return
			}
			ownerInfo, err := s.repo.GetUserByID(r.Context(), owner)
			if err != nil {
				http.Error(w, "owner user not found", http.StatusNotFound)
				return
			}
			if user.Role == RoleReseller && ownerInfo.ID != user.ID {
				http.Error(w, "forbidden owner", http.StatusForbidden)
				return
			}
			ownerUserID = &owner
			ownerUsername = ownerInfo.Username
		}
		item, err := s.repo.CreateManagedUser(r.Context(), storage.CreateUserInput{
			Username:      strings.TrimSpace(req.Username),
			Password:      req.Password,
			Role:          role,
			OwnerUserID:   ownerUserID,
			OwnerUsername: ownerUsername,
			Status:        "ACTIVE",
		}, s.cfg.EncKey)
		if errors.Is(err, storage.ErrAdminExists) {
			http.Error(w, "admin already exists", http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, "failed to create user", http.StatusBadRequest)
			return
		}
		if role == string(RoleReseller) || role == string(RoleSubreseller) {
			_ = s.repo.EnsureUserCredits(r.Context(), item.ID)
			_ = s.repo.EnsureResellerSettings(r.Context(), item.ID)
			_ = s.repo.EnsureResellerPackageDefaults(r.Context(), item.ID)
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "CREATE_USER", "user", fmt.Sprintf("%d", item.ID), clientIP(r), r.UserAgent(), map[string]any{
			"role": role,
		})
		writeJSON(w, http.StatusCreated, item)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminUserByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || (user.Role != RoleAdmin && user.Role != RoleReseller && user.Role != RoleSubreseller) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/settings") {
		s.handleAdminUserSettings(w, r, user)
		return
	}
	if user.Role == RoleSubreseller {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/password") {
		s.handleAdminUserPassword(w, r, user)
		return
	}
	userID, err := extractID(r.URL.Path, "/api/admin/users/")
	if err != nil {
		http.Error(w, "invalid user id", http.StatusBadRequest)
		return
	}
	target, err := s.repo.GetUserByID(r.Context(), userID)
	if err != nil {
		http.Error(w, "user not found", http.StatusNotFound)
		return
	}
	if user.Role == RoleReseller && target.OwnerUserID != user.ID {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodPatch:
		var req struct {
			Status *string `json:"status"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if err := s.repo.UpdateManagedUser(r.Context(), userID, storage.UpdateUserInput{Status: req.Status}); err != nil {
			http.Error(w, "failed to update user", http.StatusBadRequest)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UPDATE_USER", "user", fmt.Sprintf("%d", userID), clientIP(r), r.UserAgent(), map[string]any{
			"status": req.Status,
		})
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	case http.MethodDelete:
		if strings.ToUpper(strings.TrimSpace(target.Role)) == string(RoleReseller) && !isAdmin(user) {
			http.Error(w, "reseller delete is admin-only", http.StatusForbidden)
			return
		}
		if err := s.repo.DeleteManagedUser(r.Context(), userID); err != nil {
			log.Printf("failed to delete managed user id=%d err=%v", userID, err)
			http.Error(w, "failed to delete user", http.StatusBadRequest)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "DELETE_USER", "user", fmt.Sprintf("%d", userID), clientIP(r), r.UserAgent(), map[string]any{
			"role": target.Role,
		})
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminUserPassword(w http.ResponseWriter, r *http.Request, actor RequestUser) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/admin/users/")
	trimmed = strings.TrimSuffix(trimmed, "/password")
	trimmed = strings.Trim(trimmed, "/")
	userID, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || userID <= 0 {
		http.Error(w, "invalid user id", http.StatusBadRequest)
		return
	}
	target, err := s.repo.GetUserByID(r.Context(), userID)
	if err != nil {
		http.Error(w, "user not found", http.StatusNotFound)
		return
	}
	if actor.Role == RoleReseller && target.OwnerUserID != actor.ID {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		password, err := s.repo.GetManagedUserPassword(r.Context(), userID, s.cfg.EncKey)
		if err != nil {
			http.Error(w, "password unavailable, set a new password first", http.StatusBadRequest)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &actor.ID, "SHOW_PASSWORD", "user", fmt.Sprintf("%d", userID), clientIP(r), r.UserAgent(), map[string]any{
			"target_role": target.Role,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"user_id":   userID,
			"username":  target.Username,
			"password":  password,
			"user_role": target.Role,
		})
	case http.MethodPatch:
		var req struct {
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Password) == "" {
			http.Error(w, "password is required", http.StatusBadRequest)
			return
		}
		if err := s.repo.SetManagedUserPassword(r.Context(), userID, req.Password, s.cfg.EncKey); err != nil {
			http.Error(w, "failed to update password", http.StatusBadRequest)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &actor.ID, "UPDATE_USER_PASSWORD", "user", fmt.Sprintf("%d", userID), clientIP(r), r.UserAgent(), map[string]any{
			"target_role": target.Role,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminUserSettings(w http.ResponseWriter, r *http.Request, actor RequestUser) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/admin/users/")
	trimmed = strings.TrimSuffix(trimmed, "/settings")
	trimmed = strings.Trim(trimmed, "/")
	userID, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || userID <= 0 {
		http.Error(w, "invalid user id", http.StatusBadRequest)
		return
	}
	target, err := s.repo.GetUserByID(r.Context(), userID)
	if err != nil {
		http.Error(w, "user not found", http.StatusNotFound)
		return
	}
	targetRole := strings.ToUpper(strings.TrimSpace(target.Role))
	if targetRole != string(RoleReseller) && targetRole != string(RoleSubreseller) {
		http.Error(w, "settings available only for reseller/subreseller", http.StatusBadRequest)
		return
	}
	if actor.Role == RoleReseller && target.ID != actor.ID && target.OwnerUserID != actor.ID {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if actor.Role == RoleSubreseller && target.ID != actor.ID {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		settings, err := s.repo.GetResellerSettings(r.Context(), userID)
		if err != nil {
			http.Error(w, "failed to load settings", http.StatusInternalServerError)
			return
		}
		packages, err := s.repo.ListResellerPackageCredits(r.Context(), userID)
		if err != nil {
			http.Error(w, "failed to load package overrides", http.StatusInternalServerError)
			return
		}
		balance, _ := s.repo.GetUserCredits(r.Context(), userID)
		linePrice, _ := s.repo.GetLinePrice(r.Context(), userID)
		writeJSON(w, http.StatusOK, map[string]any{
			"user":       target,
			"settings":   settings,
			"packages":   packages,
			"credits":    balance,
			"line_price": linePrice,
		})
	case http.MethodPatch:
		var req struct {
			Email                   *string    `json:"email"`
			MemberGroup             *string    `json:"member_group"`
			ResellerDNS             *string    `json:"reseller_dns"`
			Verified                *bool      `json:"verified"`
			CreditExpirationEnabled *bool      `json:"credit_expiration_enabled"`
			CreditExpireAt          *time.Time `json:"credit_expire_at"`
			PackageOverrideEnabled  *bool      `json:"package_override_enabled"`
			AllowMainPlaylistDNS    *bool      `json:"allow_main_playlist_dns"`
			Notes                   *string    `json:"notes"`
			PackageOverrides        []struct {
				PackageCode     string   `json:"package_code"`
				OverrideCredits *float64 `json:"override_credits"`
			} `json:"package_overrides"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		for _, item := range req.PackageOverrides {
			code := strings.TrimSpace(item.PackageCode)
			if code == "" {
				continue
			}
			if err := s.repo.UpsertResellerPackageOverride(r.Context(), userID, code, item.OverrideCredits); err != nil {
				http.Error(w, "failed to save package override", http.StatusBadRequest)
				return
			}
		}
		settingsInput := storage.UpdateResellerSettingsInput{
			Email:                   req.Email,
			MemberGroup:             req.MemberGroup,
			ResellerDNS:             req.ResellerDNS,
			Verified:                req.Verified,
			CreditExpirationEnabled: req.CreditExpirationEnabled,
			CreditExpireAt:          req.CreditExpireAt,
			PackageOverrideEnabled:  req.PackageOverrideEnabled,
			Notes:                   req.Notes,
		}
		if isAdmin(actor) {
			settingsInput.AllowMainPlaylistDNS = req.AllowMainPlaylistDNS
		}
		err = s.repo.UpdateResellerSettings(r.Context(), userID, settingsInput)
		if err != nil {
			http.Error(w, "failed to save settings", http.StatusBadRequest)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &actor.ID, "UPDATE_RESELLER_SETTINGS", "user", fmt.Sprintf("%d", userID), clientIP(r), r.UserAgent(), map[string]any{
			"target_role": targetRole,
		})
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminPackagesCatalog(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/admin/packages/catalog")
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		switch r.Method {
		case http.MethodGet:
			includeInactive := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("include_inactive")), "1")
			items, err := s.repo.ListLinePackageCatalog(r.Context(), includeInactive)
			if err != nil {
				http.Error(w, "failed to load package catalog", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": items})
		case http.MethodPost:
			var req struct {
				PackageCode         string  `json:"package_code"`
				PackageName         string  `json:"package_name"`
				DurationHours       int     `json:"duration_hours"`
				MaxConnections      int     `json:"max_connections"`
				ConnectionIncrement int     `json:"connection_increment"`
				DefaultCredits      float64 `json:"default_credits"`
				AllowCreate         *bool   `json:"allow_create"`
				AllowExtend         *bool   `json:"allow_extend"`
				SortOrder           *int    `json:"sort_order"`
				Active              *bool   `json:"active"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			in := storage.UpsertLinePackageCatalogInput{
				PackageCode:         strings.TrimSpace(req.PackageCode),
				PackageName:         strings.TrimSpace(req.PackageName),
				DurationHours:       req.DurationHours,
				MaxConnections:      req.MaxConnections,
				ConnectionIncrement: req.ConnectionIncrement,
				DefaultCredits:      req.DefaultCredits,
				AllowCreate:         req.AllowCreate == nil || *req.AllowCreate,
				AllowExtend:         req.AllowExtend == nil || *req.AllowExtend,
				SortOrder:           1000,
				Active:              req.Active == nil || *req.Active,
			}
			if req.SortOrder != nil {
				in.SortOrder = *req.SortOrder
			}
			if err := s.repo.UpsertLinePackageCatalog(r.Context(), in); err != nil {
				http.Error(w, "failed to save package catalog item: "+err.Error(), http.StatusBadRequest)
				return
			}
			_ = s.syncPackageCatalogDefaultsToAllUsers(r.Context())
			writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}

	packageCode := strings.TrimSpace(trimmed)
	if packageCode == "" {
		http.Error(w, "invalid package code", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPatch:
		current, err := s.repo.GetLinePackageCatalogByCode(r.Context(), packageCode)
		if err != nil {
			http.Error(w, "package not found", http.StatusNotFound)
			return
		}
		var req struct {
			PackageName         *string  `json:"package_name"`
			DurationHours       *int     `json:"duration_hours"`
			MaxConnections      *int     `json:"max_connections"`
			ConnectionIncrement *int     `json:"connection_increment"`
			DefaultCredits      *float64 `json:"default_credits"`
			AllowCreate         *bool    `json:"allow_create"`
			AllowExtend         *bool    `json:"allow_extend"`
			SortOrder           *int     `json:"sort_order"`
			Active              *bool    `json:"active"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		in := storage.UpsertLinePackageCatalogInput{
			PackageCode:         current.PackageCode,
			PackageName:         current.PackageName,
			DurationHours:       current.DurationHours,
			MaxConnections:      current.MaxConnections,
			ConnectionIncrement: current.ConnectionIncrement,
			DefaultCredits:      current.DefaultCredits,
			AllowCreate:         current.AllowCreate,
			AllowExtend:         current.AllowExtend,
			SortOrder:           current.SortOrder,
			Active:              current.Active,
		}
		if req.PackageName != nil {
			in.PackageName = strings.TrimSpace(*req.PackageName)
		}
		if req.DurationHours != nil {
			in.DurationHours = *req.DurationHours
		}
		if req.MaxConnections != nil {
			in.MaxConnections = *req.MaxConnections
		}
		if req.ConnectionIncrement != nil {
			in.ConnectionIncrement = *req.ConnectionIncrement
		}
		if req.DefaultCredits != nil {
			in.DefaultCredits = *req.DefaultCredits
		}
		if req.AllowCreate != nil {
			in.AllowCreate = *req.AllowCreate
		}
		if req.AllowExtend != nil {
			in.AllowExtend = *req.AllowExtend
		}
		if req.SortOrder != nil {
			in.SortOrder = *req.SortOrder
		}
		if req.Active != nil {
			in.Active = *req.Active
		}
		if err := s.repo.UpsertLinePackageCatalog(r.Context(), in); err != nil {
			http.Error(w, "failed to update package: "+err.Error(), http.StatusBadRequest)
			return
		}
		_ = s.syncPackageCatalogDefaultsToAllUsers(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	case http.MethodDelete:
		if err := s.repo.DeleteLinePackageCatalog(r.Context(), packageCode); err != nil {
			http.Error(w, "failed to delete package", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) syncPackageCatalogDefaultsToAllUsers(ctx context.Context) error {
	roles := []string{string(RoleReseller), string(RoleSubreseller)}
	for _, role := range roles {
		roleCopy := role
		users, err := s.repo.ListUsers(ctx, &roleCopy, nil, 2000)
		if err != nil {
			return err
		}
		for _, item := range users {
			if item.ID <= 0 {
				continue
			}
			_ = s.repo.EnsureResellerPackageDefaults(ctx, item.ID)
		}
	}
	return nil
}

func (s *Server) handleAdminCredits(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || (user.Role != RoleAdmin && user.Role != RoleReseller && user.Role != RoleSubreseller) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		targetUserID := user.ID
		if user.Role == RoleAdmin {
			if raw := strings.TrimSpace(r.URL.Query().Get("user_id")); raw != "" {
				if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
					targetUserID = parsed
				}
			}
		}
		balance, err := s.repo.GetUserCredits(r.Context(), targetUserID)
		if err != nil {
			http.Error(w, "failed to load credits", http.StatusInternalServerError)
			return
		}
		ledger, _ := s.repo.ListCreditLedger(r.Context(), &targetUserID, 200)
		writeJSON(w, http.StatusOK, map[string]any{
			"user_id": targetUserID,
			"balance": balance,
			"ledger":  ledger,
		})
	case http.MethodPost:
		if user.Role != RoleAdmin {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			UserID int64   `json:"user_id"`
			Amount float64 `json:"amount"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.UserID <= 0 || req.Amount == 0 {
			http.Error(w, "user_id is required and amount must be non-zero", http.StatusBadRequest)
			return
		}
		target, err := s.repo.GetUserByID(r.Context(), req.UserID)
		if err != nil {
			http.Error(w, "target user not found", http.StatusNotFound)
			return
		}
		role := strings.ToUpper(strings.TrimSpace(target.Role))
		if role != string(RoleReseller) && role != string(RoleSubreseller) {
			http.Error(w, "credits allowed only for reseller/subreseller", http.StatusBadRequest)
			return
		}
		actorID := user.ID
		action := "ADMIN_CREDIT_TOPUP"
		auditAction := "CREDIT_TOPUP"
		if req.Amount < 0 {
			action = "ADMIN_CREDIT_DEBIT"
			auditAction = "CREDIT_DEBIT"
		}
		if err := s.repo.AddCredits(r.Context(), &actorID, req.UserID, req.Amount, action, map[string]any{
			"target_role":      role,
			"requested_amount": req.Amount,
		}); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, auditAction, "user", fmt.Sprintf("%d", req.UserID), clientIP(r), r.UserAgent(), map[string]any{
			"amount": req.Amount,
		})
		balance, _ := s.repo.GetUserCredits(r.Context(), req.UserID)
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "balance": balance})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminCreditsTransfer(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || (user.Role != RoleAdmin && user.Role != RoleReseller) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ToUserID int64   `json:"to_user_id"`
		Amount   float64 `json:"amount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.ToUserID <= 0 || req.Amount == 0 {
		http.Error(w, "to_user_id is required and amount must be non-zero", http.StatusBadRequest)
		return
	}
	target, err := s.repo.GetUserByID(r.Context(), req.ToUserID)
	if err != nil {
		http.Error(w, "target user not found", http.StatusNotFound)
		return
	}
	if strings.ToUpper(strings.TrimSpace(target.Role)) != string(RoleSubreseller) {
		http.Error(w, "transfer target must be subreseller", http.StatusBadRequest)
		return
	}
	if user.Role == RoleReseller && target.OwnerUserID != user.ID {
		http.Error(w, "target subreseller not owned by reseller", http.StatusForbidden)
		return
	}
	fromUserID := user.ID
	if user.Role == RoleAdmin {
		if target.OwnerUserID <= 0 {
			http.Error(w, "subreseller has no owner reseller", http.StatusBadRequest)
			return
		}
		fromUserID = target.OwnerUserID
	}
	transferAmount := req.Amount
	transferFromUserID := fromUserID
	transferToUserID := req.ToUserID
	transferMode := "reseller_to_subreseller"
	if transferAmount < 0 {
		transferAmount = -transferAmount
		transferFromUserID = req.ToUserID
		transferToUserID = fromUserID
		transferMode = "subreseller_to_reseller"
	}
	if err := s.repo.CreditTransfer(r.Context(), user.ID, transferFromUserID, transferToUserID, transferAmount, map[string]any{
		"mode":             transferMode,
		"requested_amount": req.Amount,
	}); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "CREDIT_TRANSFER", "user", fmt.Sprintf("%d", req.ToUserID), clientIP(r), r.UserAgent(), map[string]any{
		"from_user_id": transferFromUserID,
		"to_user_id":   transferToUserID,
		"amount":       req.Amount,
		"mode":         transferMode,
	})
	balanceTo, _ := s.repo.GetUserCredits(r.Context(), req.ToUserID)
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "to_balance": balanceTo})
}

func (s *Server) handleAdminLinePricing(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || (user.Role != RoleAdmin && user.Role != RoleReseller && user.Role != RoleSubreseller) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		targetUserID := user.ID
		if user.Role == RoleAdmin {
			if raw := strings.TrimSpace(r.URL.Query().Get("user_id")); raw != "" {
				if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
					targetUserID = parsed
				}
			}
		}
		price, err := s.repo.GetLinePrice(r.Context(), targetUserID)
		if err != nil {
			http.Error(w, "failed to load line price", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"user_id": targetUserID, "price": price})
	case http.MethodPost:
		var req struct {
			UserID int64   `json:"user_id"`
			Price  float64 `json:"price"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.Price <= 0 {
			http.Error(w, "price must be > 0", http.StatusBadRequest)
			return
		}
		targetUserID := user.ID
		if user.Role == RoleAdmin && req.UserID > 0 {
			targetUserID = req.UserID
		}
		if user.Role == RoleReseller && req.UserID > 0 && req.UserID != user.ID {
			target, err := s.repo.GetUserByID(r.Context(), req.UserID)
			if err != nil || target.OwnerUserID != user.ID {
				http.Error(w, "invalid target for reseller pricing", http.StatusForbidden)
				return
			}
			targetUserID = req.UserID
		}
		if err := s.repo.SetLinePrice(r.Context(), targetUserID, req.Price); err != nil {
			http.Error(w, "failed to save line price", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "LINE_PRICE_UPDATE", "user", fmt.Sprintf("%d", targetUserID), clientIP(r), r.UserAgent(), map[string]any{
			"price": req.Price,
		})
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "user_id": targetUserID, "price": req.Price})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) runGeoIPUpdateScheduler() {
	// Trigger a pass on startup so we don't miss today's window after restarts.
	s.runGeoIPUpdateSchedulerPass(context.Background())
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.runGeoIPUpdateSchedulerPass(context.Background())
	}
}

func (s *Server) runAuditLogsRetentionScheduler() {
	s.runAuditLogsRetentionPass(context.Background())
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		s.runAuditLogsRetentionPass(context.Background())
	}
}

func (s *Server) runPlaybackLeaseCleanupScheduler() {
	if s.playbackAuthz == nil {
		return
	}
	runPass := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		deleted, scanned, err := s.playbackAuthz.CleanupDeadLeases(ctx, 500)
		if err != nil {
			return
		}
		if deleted > 0 {
			log.Printf("playback lease cleanup: deleted=%d scanned=%d", deleted, scanned)
		}
	}
	// Startup pass to clean legacy/stale sessions quickly after deploy.
	runPass()
	ticker := time.NewTicker(3 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		runPass()
	}
}

func (s *Server) runAuditLogsRetentionPass(ctx context.Context) {
	cfg, err := s.loadAuditLogsSettings(ctx)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, scope := range []string{"geoip", "auth", "credits", "clients", "endusers"} {
		tab, ok := cfg.forScope(scope)
		if !ok || tab.NeverDelete {
			continue
		}
		if t, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(tab.LastCleanupAt)); parseErr == nil {
			y1, m1, d1 := now.Date()
			y2, m2, d2 := t.UTC().Date()
			if y1 == y2 && m1 == m2 && d1 == d2 {
				continue
			}
		}
		if scope == "credits" {
			if _, err := s.repo.DeleteCreditLedgerOlderThanDays(ctx, tab.RetentionDays); err != nil {
				continue
			}
		} else {
			prefix, ok := auditLogScopeActionPrefix(scope)
			if !ok {
				continue
			}
			if _, err := s.repo.DeleteAuditLogsByActionPrefixOlderThanDays(ctx, prefix, tab.RetentionDays); err != nil {
				continue
			}
		}
		tab.LastCleanupAt = now.Format(time.RFC3339)
		cfg.setForScope(scope, tab)
	}
	if tab, ok := cfg.forScope("system"); ok && !tab.NeverDelete {
		shouldRun := true
		if t, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(tab.LastCleanupAt)); parseErr == nil {
			shouldRun = now.Sub(t.UTC()) >= time.Duration(tab.RetentionDays)*24*time.Hour
		}
		if shouldRun {
			if _, err := s.cleanupSystemLogs(ctx); err == nil {
				tab.LastCleanupAt = now.Format(time.RFC3339)
				cfg.setForScope("system", tab)
			}
		}
	}
	_ = s.saveAuditLogsSettings(ctx, cfg)
}

func (s *Server) runGeoIPUpdateSchedulerPass(ctx context.Context) {
	s.geoIPUpdateMu.Lock()
	defer s.geoIPUpdateMu.Unlock()

	cfg, err := s.loadGeoIPAutoUpdateConfig(ctx)
	if err != nil {
		return
	}
	if !cfg.Enabled {
		return
	}
	if strings.TrimSpace(cfg.AccountID) == "" || strings.TrimSpace(cfg.LicenseKey) == "" || len(cfg.EditionIDs) == 0 {
		return
	}
	now := time.Now()
	runHour := clampRunHour(cfg.RunHour)
	// Run once per day at or after run_hour; avoids missing updates if service restarts later.
	if now.Hour() < runHour {
		return
	}
	if t, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(cfg.LastRunAt)); parseErr == nil {
		local := t.In(now.Location())
		y1, m1, d1 := now.Date()
		y2, m2, d2 := local.Date()
		if y1 == y2 && m1 == m2 && d1 == d2 {
			return // already ran today
		}
	}

	destDir := "/app/data/geoip"
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return
	}
	metaStore, _ := s.loadGeoIPDownloadMeta(ctx)
	metaChanged := false
	downloadedCount := 0
	skippedCount := 0
	errorCount := 0
	for _, editionID := range sanitizeMMDBEditionIDs(cfg.EditionIDs) {
		remoteStatus, remoteMeta, probeErr := fetchMaxMindDownloadHeaders(ctx, maxMindDownloadURL(editionID, "mmdb"), cfg.AccountID, cfg.LicenseKey)
		if probeErr == nil && remoteStatus >= 200 && remoteStatus < 300 {
			if prevMeta, ok := metaStore.Editions[editionID]; ok && maxMindMetaEquivalent(prevMeta, remoteMeta) {
				skippedCount++
				continue
			}
		}
		_, downloadedMeta, dlErr := downloadMaxMindMMDB(ctx, cfg.AccountID, cfg.LicenseKey, editionID, destDir)
		if dlErr != nil {
			errorCount++
			continue
		}
		downloadedCount++
		if remoteMeta.ETag == "" && remoteMeta.LastModified == "" && remoteMeta.ContentLength == 0 {
			remoteMeta = downloadedMeta
		}
		if remoteMeta.ETag != "" || remoteMeta.LastModified != "" || remoteMeta.ContentLength > 0 {
			metaStore.Editions[editionID] = remoteMeta
			metaChanged = true
		}
	}
	if metaChanged {
		_ = s.saveGeoIPDownloadMeta(ctx, metaStore)
	}
	if downloadedCount > 0 {
		_ = s.repo.InsertAuditEvent(ctx, nil, "GEOIP_AUTO_UPDATE", "GEOIP", "", "", "", map[string]any{
			"mode":             "auto",
			"downloaded_count": downloadedCount,
			"skipped_count":    skippedCount,
			"error_count":      errorCount,
			"edition_ids":      sanitizeMMDBEditionIDs(cfg.EditionIDs),
		})
	}
	cfg.LastRunAt = now.UTC().Format(time.RFC3339)
	_ = s.saveGeoIPAutoUpdateConfig(ctx, cfg)
}

func (s *Server) loadAdminProfileSettings(ctx context.Context, userID int64) (adminProfileSettings, error) {
	key := fmt.Sprintf("admin_profile_settings_%d", userID)
	raw, err := s.repo.GetRuntimeSecret(ctx, key)
	if err != nil {
		return adminProfileSettings{}, err
	}
	cfg := adminProfileSettings{
		Email:                "",
		LogoutTimeoutMinutes: 30,
		IconDataURL:          "",
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return cfg, nil
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return adminProfileSettings{
			Email:                "",
			LogoutTimeoutMinutes: 30,
			IconDataURL:          "",
		}, nil
	}
	cfg.LogoutTimeoutMinutes = clampAdminLogoutTimeoutMinutes(cfg.LogoutTimeoutMinutes)
	return cfg, nil
}

func (s *Server) loadAuditLogsSettings(ctx context.Context) (auditLogsSettings, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, "audit_logs_settings")
	if err != nil {
		return auditLogsSettings{}, err
	}
	cfg := defaultAuditLogsSettings()
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return cfg, nil
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		var legacy struct {
			RetentionDays int    `json:"retention_days"`
			LastCleanupAt string `json:"last_cleanup_at,omitempty"`
		}
		if legacyErr := json.Unmarshal([]byte(raw), &legacy); legacyErr != nil {
			return defaultAuditLogsSettings(), nil
		}
		legacyTab := normalizeAuditLogsTabSettings(auditLogsTabSettings{
			RetentionDays: legacy.RetentionDays,
			LastCleanupAt: legacy.LastCleanupAt,
		})
		cfg.GeoIP = legacyTab
		cfg.Auth = legacyTab
		cfg.Credits = legacyTab
		cfg.Clients = legacyTab
		cfg.EndUsers = legacyTab
		return cfg, nil
	}
	cfg.GeoIP = normalizeAuditLogsTabSettings(cfg.GeoIP)
	cfg.Auth = normalizeAuditLogsTabSettings(cfg.Auth)
	cfg.Credits = normalizeAuditLogsTabSettings(cfg.Credits)
	cfg.Clients = normalizeAuditLogsTabSettings(cfg.Clients)
	cfg.EndUsers = normalizeAuditLogsTabSettings(cfg.EndUsers)
	return cfg, nil
}

func (s *Server) saveAuditLogsSettings(ctx context.Context, cfg auditLogsSettings) error {
	cfg.GeoIP = normalizeAuditLogsTabSettings(cfg.GeoIP)
	cfg.Auth = normalizeAuditLogsTabSettings(cfg.Auth)
	cfg.Credits = normalizeAuditLogsTabSettings(cfg.Credits)
	cfg.Clients = normalizeAuditLogsTabSettings(cfg.Clients)
	cfg.EndUsers = normalizeAuditLogsTabSettings(cfg.EndUsers)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, "audit_logs_settings", string(raw))
}

func (s *Server) saveAdminProfileSettings(ctx context.Context, userID int64, cfg adminProfileSettings) error {
	if cfg.LogoutTimeoutMinutes < 1 {
		cfg.LogoutTimeoutMinutes = 1
	}
	if cfg.LogoutTimeoutMinutes > adminLogoutTimeoutMaxMinutes {
		cfg.LogoutTimeoutMinutes = adminLogoutTimeoutMaxMinutes
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("admin_profile_settings_%d", userID)
	return s.repo.UpsertRuntimeSecret(ctx, key, string(raw))
}

func sanitizeAdminIconDataURL(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	validPrefix := strings.HasPrefix(v, "data:image/png;base64,") ||
		strings.HasPrefix(v, "data:image/jpeg;base64,") ||
		strings.HasPrefix(v, "data:image/webp;base64,")
	if !validPrefix {
		return "", fmt.Errorf("icon must be png, jpeg, or webp")
	}
	idx := strings.Index(v, ",")
	if idx <= 0 || idx >= len(v)-1 {
		return "", fmt.Errorf("invalid icon data")
	}
	payload := v[idx+1:]
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("invalid base64 icon data")
	}
	if len(decoded) > 1024*1024 {
		return "", fmt.Errorf("icon too large (max 1MB)")
	}
	return v, nil
}

func (s *Server) loadGeoIPAutoUpdateConfig(ctx context.Context) (geoIPAutoUpdateConfig, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, "geoip_auto_update_config")
	if err != nil {
		return geoIPAutoUpdateConfig{}, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return geoIPAutoUpdateConfig{}, nil
	}
	var cfg geoIPAutoUpdateConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return geoIPAutoUpdateConfig{}, nil
	}
	if cfg.RunHour < 0 || cfg.RunHour > 23 {
		// Backward compatibility with older interval-only config.
		if cfg.IntervalHours > 0 {
			cfg.RunHour = 3
		} else {
			cfg.RunHour = 0
		}
	}
	cfg.EditionIDs = sanitizeMMDBEditionIDs(cfg.EditionIDs)
	return cfg, nil
}

func (s *Server) saveGeoIPAutoUpdateConfig(ctx context.Context, cfg geoIPAutoUpdateConfig) error {
	cfg.EditionIDs = sanitizeMMDBEditionIDs(cfg.EditionIDs)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, "geoip_auto_update_config", string(raw))
}

func (s *Server) loadGeoIPDownloadMeta(ctx context.Context) (geoIPDownloadMetaStore, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, "geoip_download_meta")
	if err != nil {
		return geoIPDownloadMetaStore{Editions: map[string]geoIPEditionRemoteMeta{}}, nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return geoIPDownloadMetaStore{Editions: map[string]geoIPEditionRemoteMeta{}}, nil
	}
	var store geoIPDownloadMetaStore
	if err := json.Unmarshal([]byte(raw), &store); err != nil {
		return geoIPDownloadMetaStore{Editions: map[string]geoIPEditionRemoteMeta{}}, nil
	}
	if store.Editions == nil {
		store.Editions = map[string]geoIPEditionRemoteMeta{}
	}
	return store, nil
}

func (s *Server) saveGeoIPDownloadMeta(ctx context.Context, store geoIPDownloadMetaStore) error {
	if store.Editions == nil {
		store.Editions = map[string]geoIPEditionRemoteMeta{}
	}
	raw, err := json.Marshal(store)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, "geoip_download_meta", string(raw))
}

func (s *Server) loadTMDBConfig(ctx context.Context) (tmdbConfig, error) {
	raw, err := s.repo.GetRuntimeSecret(ctx, "tmdb_config")
	if err != nil {
		return tmdbConfig{}, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return tmdbConfig{}, nil
	}
	var cfg tmdbConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return tmdbConfig{}, nil
	}
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	return cfg, nil
}

func (s *Server) saveTMDBConfig(ctx context.Context, cfg tmdbConfig) error {
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, "tmdb_config", string(raw))
}

func sanitizeMMDBEditionIDs(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		id := strings.TrimSpace(v)
		if id == "" {
			continue
		}
		if strings.HasSuffix(strings.ToUpper(id), "-CSV") {
			continue // we only allow MMDB editions for auto-download in this phase
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func clampRunHour(v int) int {
	if v < 0 {
		return 0
	}
	if v > 23 {
		return 23
	}
	return v
}

func downloadMaxMindMMDB(ctx context.Context, accountID, licenseKey, editionID, destDir string) (string, geoIPEditionRemoteMeta, error) {
	url := maxMindDownloadURL(editionID, "mmdb")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", geoIPEditionRemoteMeta{}, err
	}
	req.SetBasicAuth(accountID, licenseKey)
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return "", geoIPEditionRemoteMeta{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(rawBody))
		if msg != "" {
			return "", geoIPEditionRemoteMeta{}, fmt.Errorf("download failed: http %d - %s", resp.StatusCode, msg)
		}
		return "", geoIPEditionRemoteMeta{}, fmt.Errorf("download failed: http %d", resp.StatusCode)
	}
	meta := geoIPEditionRemoteMeta{
		ETag:         strings.TrimSpace(resp.Header.Get("ETag")),
		LastModified: strings.TrimSpace(resp.Header.Get("Last-Modified")),
		CheckedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	if clRaw := strings.TrimSpace(resp.Header.Get("Content-Length")); clRaw != "" {
		if cl, parseErr := strconv.ParseInt(clRaw, 10, 64); parseErr == nil && cl > 0 {
			meta.ContentLength = cl
		}
	}

	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return "", geoIPEditionRemoteMeta{}, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", geoIPEditionRemoteMeta{}, err
		}
		if hdr == nil || hdr.Typeflag != tar.TypeReg {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(hdr.Name), ".mmdb") {
			continue
		}
		filename := filepath.Base(hdr.Name)
		if strings.TrimSpace(filename) == "" || filename == "." || filename == "/" {
			filename = fmt.Sprintf("%s.mmdb", editionID)
		}
		finalPath := filepath.Join(destDir, filename)
		tmpPath := finalPath + ".tmp"
		f, err := os.Create(tmpPath)
		if err != nil {
			return "", geoIPEditionRemoteMeta{}, err
		}
		if _, err := io.Copy(f, tr); err != nil {
			f.Close()
			_ = os.Remove(tmpPath)
			return "", geoIPEditionRemoteMeta{}, err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return "", geoIPEditionRemoteMeta{}, err
		}
		if err := os.Rename(tmpPath, finalPath); err != nil {
			_ = os.Remove(tmpPath)
			return "", geoIPEditionRemoteMeta{}, err
		}
		return finalPath, meta, nil
	}
	return "", geoIPEditionRemoteMeta{}, fmt.Errorf("mmdb file not found in archive")
}

func (s *Server) handleAdminIPPool(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		items, err := s.repo.ListIPPoolEntries(r.Context())
		if err != nil {
			http.Error(w, "failed to list ip pool", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req struct {
			Label         string     `json:"label"`
			IP            string     `json:"ip"`
			Port          int        `json:"port"`
			LBNodeID      *int64     `json:"lb_node_id"`
			Weight        int        `json:"weight"`
			State         string     `json:"state"`
			CooldownUntil *time.Time `json:"cooldown_until"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		item, err := s.repo.CreateIPPoolEntry(r.Context(), storage.UpsertIPPoolInput{
			Label:         strings.TrimSpace(req.Label),
			IP:            strings.TrimSpace(req.IP),
			Port:          req.Port,
			LBNodeID:      req.LBNodeID,
			Weight:        req.Weight,
			State:         strings.ToUpper(strings.TrimSpace(req.State)),
			CooldownUntil: req.CooldownUntil,
			Metadata:      `{"source":"admin_api"}`,
		})
		if err != nil {
			http.Error(w, "failed to create ip pool entry", http.StatusBadRequest)
			return
		}
		if strings.EqualFold(strings.TrimSpace(item.State), "ACTIVE") {
			if actErr := s.repo.ActivateIPPoolEntryUnique(r.Context(), item.ID); actErr == nil {
				item.State = "ACTIVE"
				if syncErr := s.syncLBPublicIPFromActiveIPPoolEntry(r.Context(), item.ID); syncErr != nil {
					http.Error(w, "failed to sync lb ip from active ip pool entry", http.StatusInternalServerError)
					return
				}
			}
		}
		writeJSON(w, http.StatusCreated, item)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

type SystemIPDiscoveryItem struct {
	ServerID  string            `json:"server_id"`
	Name      string            `json:"name"`
	Role      string            `json:"role"`
	IPs       []string          `json:"ips"`
	IPSources map[string]string `json:"ip_sources,omitempty"`
	UIDomain  string            `json:"ui_domain,omitempty"`
	UIPort    string            `json:"ui_port,omitempty"`
	Error     string            `json:"error,omitempty"`
}

func (s *Server) handleAdminIPPoolSystemDiscovery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	out := []SystemIPDiscoveryItem{}

	mainCfg := s.readMainSettingsSnapshot()
	mainDomain := strings.TrimSpace(mainCfg.PublicDomain)
	if mainDomain == "" {
		mainDomain = strings.TrimSpace(s.cfg.PublicDomain)
	}
	mainIPs, mainSources, mainErr := s.discoverIPsFromNetplanLocal(mainDomain)
	mainItem := SystemIPDiscoveryItem{
		ServerID:  "main",
		Name:      "Main Server",
		Role:      "MAIN",
		IPs:       ensureStringSlice(mainIPs),
		IPSources: mainSources,
		UIDomain:  mainDomain,
		UIPort:    strings.TrimSpace(mainCfg.UIPort),
	}
	if mainErr != nil {
		mainItem.Error = mainErr.Error()
	}
	out = append(out, mainItem)

	nodes, err := s.repo.ListLBNodes(r.Context())
	if err != nil {
		http.Error(w, "failed to list lb nodes", http.StatusInternalServerError)
		return
	}
	filteredNodes := make([]storage.LBNode, 0, len(nodes))
	for _, node := range nodes {
		if isMainDeliveryNode(node) {
			continue
		}
		filteredNodes = append(filteredNodes, node)
	}
	nodes = filteredNodes
	lbItems := make([]SystemIPDiscoveryItem, len(nodes))
	var wg sync.WaitGroup
	for idx, node := range nodes {
		wg.Add(1)
		go func(i int, n storage.LBNode) {
			defer wg.Done()
			id := fmt.Sprintf("lb:%d", n.ID)
			nodeCtx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
			defer cancel()
			ips, ipSources, ipErr := s.discoverIPsFromLB(nodeCtx, n.ID)
			item := SystemIPDiscoveryItem{
				ServerID:  id,
				Name:      n.Name,
				Role:      "LB",
				IPs:       ensureStringSlice(ips),
				IPSources: ipSources,
			}
			if ipErr != nil {
				item.Error = ipErr.Error()
			}
			lbItems[i] = item
		}(idx, node)
	}
	wg.Wait()
	out = append(out, lbItems...)
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleAdminIPPoolImportSystem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ServerID string `json:"server_id"` // main | lb:<id> | all
		Family   string `json:"family"`    // optional: ipv4 | ipv6
		Port     int    `json:"port"`
		Weight   int    `json:"weight"`
		State    string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.TrimSpace(req.ServerID)
	if target == "" {
		target = "all"
	}
	if req.Port <= 0 {
		req.Port = 80
	}
	if req.Weight <= 0 {
		req.Weight = 1
	}
	req.State = strings.ToUpper(strings.TrimSpace(req.State))
	if req.State == "" {
		req.State = "ACTIVE"
	}
	req.Family = strings.ToLower(strings.TrimSpace(req.Family))
	familyFilter := 0
	if req.Family != "" {
		parsedFamily, familyErr := parseIPFamily(req.Family)
		if familyErr != nil {
			http.Error(w, familyErr.Error(), http.StatusBadRequest)
			return
		}
		familyFilter = parsedFamily
	}

	discovery, err := s.buildSystemIPDiscovery(r.Context(), target)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	existing, err := s.repo.ListIPPoolEntries(r.Context())
	if err != nil {
		http.Error(w, "failed to list existing ip pool entries", http.StatusInternalServerError)
		return
	}
	existingKeys := map[string]bool{}
	for _, e := range existing {
		existingKeys[buildPoolKey(e.IP, e.LBNodeID)] = true
	}

	created := 0
	skipped := 0
	for _, item := range discovery {
		var lbNodeID *int64
		if strings.HasPrefix(item.ServerID, "lb:") {
			parsedID, parseErr := parseLBServerID(item.ServerID)
			if parseErr == nil {
				lbNodeID = &parsedID
			}
		}
		serverSlug := sanitizeLabelSegment(item.Name)
		if serverSlug == "" {
			serverSlug = strings.ReplaceAll(item.ServerID, ":", "-")
		}
		for _, ip := range item.IPs {
			if familyFilter == 4 && strings.Contains(ip, ":") {
				continue
			}
			if familyFilter == 6 && !strings.Contains(ip, ":") {
				continue
			}
			key := buildPoolKey(ip, lbNodeID)
			if existingKeys[key] {
				skipped++
				continue
			}
			label := fmt.Sprintf("%s-auto-%s", serverSlug, strings.ReplaceAll(ip, ".", "-"))
			createdItem, createErr := s.repo.CreateIPPoolEntry(r.Context(), storage.UpsertIPPoolInput{
				Label:    label,
				IP:       ip,
				Port:     req.Port,
				LBNodeID: lbNodeID,
				Weight:   req.Weight,
				State:    req.State,
				Metadata: `{"source":"system_ip_import","mode":"netplan"}`,
			})
			if createErr != nil {
				http.Error(w, "failed to import system ip: "+createErr.Error(), http.StatusBadRequest)
				return
			}
			if strings.EqualFold(req.State, "ACTIVE") {
				// Ensure exactly one ACTIVE IP per node+family.
				_ = s.repo.ActivateIPPoolEntryUnique(r.Context(), createdItem.ID)
				if syncErr := s.syncLBPublicIPFromActiveIPPoolEntry(r.Context(), createdItem.ID); syncErr != nil {
					http.Error(w, "failed to sync lb ip from active ip pool entry", http.StatusInternalServerError)
					return
				}
			}
			existingKeys[key] = true
			created++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"created": created,
		"skipped": skipped,
	})
}

func (s *Server) handleAdminIPPoolRotateToken(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	const key = "ip_pool_rotate_token"
	switch r.Method {
	case http.MethodGet:
		token, err := s.repo.GetRuntimeSecret(r.Context(), key)
		if err != nil {
			http.Error(w, "failed to load rotate token", http.StatusInternalServerError)
			return
		}
		source := "db"
		if strings.TrimSpace(token) == "" {
			token = strings.TrimSpace(s.cfg.RotateAPIToken)
			source = "env"
			if token == "" {
				token = strings.TrimSpace(s.cfg.InternalAPIToken)
				source = "internal_fallback"
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"token":  token,
			"source": source,
		})
	case http.MethodPost:
		token, err := generateSecureToken(32)
		if err != nil {
			http.Error(w, "failed to generate rotate token", http.StatusInternalServerError)
			return
		}
		if err := s.repo.UpsertRuntimeSecret(r.Context(), key, token); err != nil {
			http.Error(w, "failed to save rotate token", http.StatusInternalServerError)
			return
		}
		// Keep in-memory fallback in sync without requiring restart.
		s.cfg.RotateAPIToken = token
		writeJSON(w, http.StatusOK, map[string]any{
			"token":  token,
			"source": "db",
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminIPPoolByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	id, err := extractID(r.URL.Path, "/api/admin/ip-pool/")
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodDelete {
		if err := s.repo.DeleteIPPoolEntry(r.Context(), id); err != nil {
			http.Error(w, "failed to delete ip pool entry", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "deleted"})
		return
	}
	if r.Method != http.MethodPatch {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Label         string     `json:"label"`
		IP            string     `json:"ip"`
		Port          int        `json:"port"`
		LBNodeID      *int64     `json:"lb_node_id"`
		Weight        int        `json:"weight"`
		State         string     `json:"state"`
		CooldownUntil *time.Time `json:"cooldown_until"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	normalizedState := strings.ToUpper(strings.TrimSpace(req.State))
	isStateOnlyPatch := strings.TrimSpace(req.Label) == "" &&
		strings.TrimSpace(req.IP) == "" &&
		req.Port == 0 &&
		req.LBNodeID == nil &&
		req.Weight == 0 &&
		req.CooldownUntil == nil &&
		normalizedState != ""

	if isStateOnlyPatch {
		if normalizedState == "ACTIVE" {
			if err := s.repo.ActivateIPPoolEntryUnique(r.Context(), id); err != nil {
				http.Error(w, "failed to activate ip pool entry", http.StatusInternalServerError)
				return
			}
			if syncErr := s.syncLBPublicIPFromActiveIPPoolEntry(r.Context(), id); syncErr != nil {
				http.Error(w, "failed to sync lb ip from active ip pool entry", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "updated"})
			return
		}
		if normalizedState == "DISABLED" {
			if err := s.repo.SetIPPoolEntryState(r.Context(), id, "DISABLED"); err != nil {
				http.Error(w, "failed to disable ip pool entry", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "updated"})
			return
		}
	}

	err = s.repo.UpdateIPPoolEntry(r.Context(), id, storage.UpsertIPPoolInput{
		Label:         strings.TrimSpace(req.Label),
		IP:            strings.TrimSpace(req.IP),
		Port:          req.Port,
		LBNodeID:      req.LBNodeID,
		Weight:        req.Weight,
		State:         normalizedState,
		CooldownUntil: req.CooldownUntil,
		Metadata:      `{"source":"admin_api_patch"}`,
	})
	if err != nil {
		http.Error(w, "failed to update ip pool entry", http.StatusInternalServerError)
		return
	}
	if normalizedState == "ACTIVE" {
		_ = s.repo.ActivateIPPoolEntryUnique(r.Context(), id)
		if syncErr := s.syncLBPublicIPFromActiveIPPoolEntry(r.Context(), id); syncErr != nil {
			http.Error(w, "failed to sync lb ip from active ip pool entry", http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "updated"})
}

func (s *Server) syncLBPublicIPFromActiveIPPoolEntry(ctx context.Context, entryID int64) error {
	if entryID <= 0 {
		return nil
	}
	item, err := s.repo.GetIPPoolEntryByID(ctx, entryID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(item.State), "ACTIVE") {
		return nil
	}
	if item.LBNodeID == nil || *item.LBNodeID <= 0 {
		return nil
	}
	ip := strings.TrimSpace(item.IP)
	parsed := net.ParseIP(ip)
	if parsed == nil || parsed.To4() == nil {
		return nil
	}
	return s.repo.SetLBNodePublicIPByID(ctx, *item.LBNodeID, ip)
}

func (s *Server) syncLBPublicIPFromActivePoolByLBNodeID(ctx context.Context, lbNodeID int64) error {
	if lbNodeID <= 0 {
		return nil
	}
	ip, err := s.repo.GetActiveIPv4IPPoolIPByLBNodeID(ctx, lbNodeID)
	if err != nil {
		return err
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return nil
	}
	return s.repo.SetLBNodePublicIPByID(ctx, lbNodeID, ip)
}

func (s *Server) handleAdminSettingsMain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	current := s.readMainSettingsSnapshot()
	cleanupIntervalHours, cleanupLastRunAt, _ := s.loadMainDiskCleanupSettings(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"public_domain":        strings.TrimSpace(current.PublicDomain),
		"enable_ssl":           current.EnableSSL,
		"stream_http_port":     strings.TrimSpace(current.StreamHTTPPort),
		"stream_https_port":    strings.TrimSpace(current.StreamHTTPSPort),
		"stream_http_enabled":  current.StreamHTTPEnabled,
		"stream_https_enabled": current.StreamHTTPSEnabled,
		"slots_total":          current.SlotsTotal,
		"bandwidth_mbps":       current.BandwidthMbps,
		"ui_port":              strings.TrimSpace(current.UIPort),
		"ui_whitelist":         strings.TrimSpace(current.UIWhitelist),
		"ui_external_port":     strings.TrimSpace(current.UIPort),
		"ui_container_port":    "8443",
		"stream_container_ports": map[string]string{
			"http":  "80",
			"https": "443",
		},
		"cleanup_interval_hours": cleanupIntervalHours,
		"cleanup_last_run_at":    strings.TrimSpace(cleanupLastRunAt),
	})
}

func (s *Server) handleAdminSettingsLB(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	nodes, err := s.repo.ListLBNodes(r.Context())
	if err != nil {
		http.Error(w, "failed to list lb nodes", http.StatusInternalServerError)
		return
	}
	// We store ssh_port in lb_nodes.metadata (implemented in provisioning step).
	type Item struct {
		ID                 string  `json:"id"`
		Name               string  `json:"name"`
		PublicIP           string  `json:"public_ip"`
		SSHPort            int     `json:"ssh_port"`
		SSHUseDDNS         bool    `json:"ssh_use_ddns"`
		SSHDDNSHost        string  `json:"ssh_ddns_host"`
		StreamHTTPPort     string  `json:"stream_http_port"`
		StreamHTTPSPort    string  `json:"stream_https_port"`
		StreamHTTPEnabled  bool    `json:"stream_http_enabled"`
		StreamHTTPSEnabled bool    `json:"stream_https_enabled"`
		FFmpegDebugLogs    bool    `json:"ffmpeg_debug_logs"`
		SlotsTotal         int     `json:"slots_total"`
		BandwidthMbps      int     `json:"bandwidth_mbps"`
		LBCountryRoutes    string  `json:"lb_country_routes"`
		StreamsOnDemand    bool    `json:"streams_on_demand"`
		MirrorLive         bool    `json:"mirror_live"`
		MirrorBouquetIDs   []int64 `json:"mirror_bouquet_ids"`
		HeartbeatOnline    bool    `json:"heartbeat_online"`
		OfflineReason      string  `json:"offline_reason,omitempty"`
		LastError          string  `json:"last_error,omitempty"`
		PublicDomain       string  `json:"public_domain"`
		EnableSSL          bool    `json:"enable_ssl"`
		CleanupIntervalHrs int     `json:"cleanup_interval_hours"`
		CleanupLastRunAt   string  `json:"cleanup_last_run_at,omitempty"`
		LastSeen           string  `json:"last_heartbeat_at,omitempty"`
		Status             string  `json:"status"`
		Metadata           any     `json:"metadata,omitempty"`
	}
	var out []Item
	timeoutSec := effectiveLBHeartbeatTimeoutSec(s.cfg)
	now := time.Now().UTC()
	ffmpegState, ffmpegErr := s.loadFFmpegProfilesState(r.Context())
	globalDebugLogs := false
	if ffmpegErr == nil {
		globalDebugLogs = ffmpegState.DebugLogs
	}
	for _, n := range nodes {
		if isMainDeliveryNode(n) {
			continue
		}
		md := parseServerMetadata(n.Metadata)
		heartbeatOnline, offlineReason := computeHeartbeatState(now, n.LastHeartbeatAt, n.Status, timeoutSec, md.LastError)
		out = append(out, Item{
			ID:                 fmt.Sprintf("lb:%d", n.ID),
			Name:               n.Name,
			PublicIP:           n.PublicIP,
			SSHPort:            n.SSHPort,
			SSHUseDDNS:         md.SSHUseDDNS,
			SSHDDNSHost:        md.SSHDDNSHost,
			StreamHTTPPort:     firstNonEmpty(md.StreamHTTPPort, "80"),
			StreamHTTPSPort:    firstNonEmpty(md.StreamHTTPSPort, "443"),
			StreamHTTPEnabled:  firstNonNilBool(md.StreamHTTPEnabled, true),
			StreamHTTPSEnabled: firstNonNilBool(md.StreamHTTPSEnabled, true),
			FFmpegDebugLogs:    firstNonNilBool(md.FFmpegDebugLogs, globalDebugLogs),
			SlotsTotal:         firstPositive(md.SlotsTotal, n.CapacityScore),
			BandwidthMbps:      firstPositive(md.BandwidthMbps, s.cfg.LBBandwidthMbps),
			LBCountryRoutes:    strings.Join(md.RouteCountries, "\n"),
			StreamsOnDemand:    md.StreamsOnDemand,
			MirrorLive:         md.MirrorLive,
			MirrorBouquetIDs:   md.MirrorBouquetIDs,
			HeartbeatOnline:    heartbeatOnline,
			OfflineReason:      offlineReason,
			LastError:          md.LastError,
			PublicDomain:       md.PublicDomain,
			EnableSSL:          md.EnableSSL,
			CleanupIntervalHrs: md.DiskCleanupIntervalHours,
			CleanupLastRunAt:   strings.TrimSpace(md.DiskCleanupLastRunAt),
			LastSeen:           n.LastHeartbeatAt,
			Status:             mapNodeStatus(n.Status),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleAdminSettingsLBName(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ServerID   string `json:"server_id"`    // lb:<id>
		LBNodeName string `json:"lb_node_name"` // required
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.TrimSpace(req.ServerID)
	if target == "" || target == "main" {
		http.Error(w, "invalid lb server id", http.StatusBadRequest)
		return
	}
	lbID, err := parseLBServerID(target)
	if err != nil {
		http.Error(w, "invalid lb server id", http.StatusBadRequest)
		return
	}
	nextName := strings.TrimSpace(req.LBNodeName)
	if nextName == "" {
		http.Error(w, "lb node name is required", http.StatusBadRequest)
		return
	}
	if err := s.repo.SetLBNodeNameByID(r.Context(), lbID, nextName); err != nil {
		http.Error(w, "failed to update lb name: "+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":       "updated",
		"server_id":    target,
		"lb_node_name": nextName,
	})
}

func (s *Server) handleAdminSettingsCommand(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ServerID           string  `json:"server_id"` // main | lb:<id>
		LBNodeName         string  `json:"lb_node_name"`
		SSHUseDDNS         *bool   `json:"ssh_use_ddns"`
		SSHDDNSHost        string  `json:"ssh_ddns_host"`
		PublicDomain       string  `json:"public_domain"`
		EnableSSL          *bool   `json:"enable_ssl"`
		StreamHTTPPort     string  `json:"stream_http_port"`
		StreamHTTPSPort    string  `json:"stream_https_port"`
		StreamHTTPEnabled  *bool   `json:"stream_http_enabled"`
		StreamHTTPSEnabled *bool   `json:"stream_https_enabled"`
		FFmpegDebugLogs    *bool   `json:"ffmpeg_debug_logs"`
		LBCountryRoutes    string  `json:"lb_country_routes"`
		StreamsOnDemand    *bool   `json:"streams_on_demand"`
		MirrorLive         *bool   `json:"mirror_live"`
		MirrorBouquetIDs   []int64 `json:"mirror_bouquet_ids"`
		SlotsTotal         int     `json:"slots_total"`
		BandwidthMbps      int     `json:"bandwidth_mbps"`
		UIPort             string  `json:"ui_port"`
		UIWhitelist        string  `json:"ui_whitelist"`
		CleanupIntervalHrs int     `json:"cleanup_interval_hours"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.TrimSpace(req.ServerID)
	if target == "" {
		target = "main"
	}
	upserts := buildSettingsUpserts(
		target,
		req.LBNodeName,
		req.PublicDomain,
		req.EnableSSL,
		req.StreamHTTPPort,
		req.StreamHTTPSPort,
		req.StreamHTTPEnabled,
		req.StreamHTTPSEnabled,
		req.FFmpegDebugLogs,
		req.SlotsTotal,
		req.BandwidthMbps,
		req.UIPort,
		req.UIWhitelist,
	)
	cmd := buildSettingsApplyCommand(upserts)

	writeJSON(w, http.StatusOK, map[string]any{
		"server_id": target,
		"command":   cmd,
		"note":      "Run on target server to apply .env changes + reconcile.",
	})
}

func (s *Server) handleAdminSettingsApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ServerID           string  `json:"server_id"` // main | lb:<id>
		LBNodeName         string  `json:"lb_node_name"`
		SSHUseDDNS         *bool   `json:"ssh_use_ddns"`
		SSHDDNSHost        string  `json:"ssh_ddns_host"`
		PublicDomain       string  `json:"public_domain"`
		EnableSSL          *bool   `json:"enable_ssl"`
		StreamHTTPPort     string  `json:"stream_http_port"`
		StreamHTTPSPort    string  `json:"stream_https_port"`
		StreamHTTPEnabled  *bool   `json:"stream_http_enabled"`
		StreamHTTPSEnabled *bool   `json:"stream_https_enabled"`
		FFmpegDebugLogs    *bool   `json:"ffmpeg_debug_logs"`
		LBCountryRoutes    string  `json:"lb_country_routes"`
		StreamsOnDemand    *bool   `json:"streams_on_demand"`
		MirrorLive         *bool   `json:"mirror_live"`
		MirrorBouquetIDs   []int64 `json:"mirror_bouquet_ids"`
		SlotsTotal         int     `json:"slots_total"`
		BandwidthMbps      int     `json:"bandwidth_mbps"`
		UIPort             string  `json:"ui_port"`
		UIWhitelist        string  `json:"ui_whitelist"`
		CleanupIntervalHrs int     `json:"cleanup_interval_hours"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.TrimSpace(req.ServerID)
	if target == "" {
		target = "main"
	}
	upserts := buildSettingsUpserts(
		target,
		req.LBNodeName,
		req.PublicDomain,
		req.EnableSSL,
		req.StreamHTTPPort,
		req.StreamHTTPSPort,
		req.StreamHTTPEnabled,
		req.StreamHTTPSEnabled,
		req.FFmpegDebugLogs,
		req.SlotsTotal,
		req.BandwidthMbps,
		req.UIPort,
		req.UIWhitelist,
	)
	if target == "main" {
		localCmd := buildSettingsMainContainerApplyCommand(upserts)
		out, err := s.runMainLocalApply(r.Context(), localCmd, 180*time.Second)
		if err != nil {
			http.Error(w, "failed to apply settings on main: "+err.Error(), http.StatusBadGateway)
			return
		}
		if err := s.saveMainDiskCleanupIntervalHours(r.Context(), req.CleanupIntervalHrs); err != nil {
			log.Printf("warning: failed to persist main disk cleanup interval err=%v", err)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":           "applied",
			"mode":             "local",
			"message":          "Settings applied on MAIN from UI.",
			"executed_command": localCmd,
			"output":           out,
		})
		return
	}
	lbID, err := parseLBServerID(target)
	if err != nil {
		http.Error(w, "invalid lb server id", http.StatusBadRequest)
		return
	}
	remoteCmd := buildSettingsRemoteApplyCommand(upserts)
	out, err := s.runLBSSH(r.Context(), lbID, remoteCmd, 120*time.Second)
	if err != nil {
		_ = s.repo.MergeLBNodeMetadataByID(r.Context(), lbID, map[string]any{
			"last_error": strings.TrimSpace(err.Error()),
		})
		http.Error(w, "failed to apply settings via ssh: "+err.Error(), http.StatusBadGateway)
		return
	}
	metadataPatch := map[string]any{
		"stream_http_port":  firstNonEmpty(strings.TrimSpace(req.StreamHTTPPort), "80"),
		"stream_https_port": firstNonEmpty(strings.TrimSpace(req.StreamHTTPSPort), "443"),
		"last_error":        "",
	}
	if req.SSHUseDDNS != nil {
		metadataPatch["ssh_use_ddns"] = *req.SSHUseDDNS
	}
	if req.SSHUseDDNS != nil || strings.TrimSpace(req.SSHDDNSHost) != "" {
		metadataPatch["ssh_ddns_host"] = strings.TrimSpace(req.SSHDDNSHost)
	}
	if req.SlotsTotal > 0 {
		metadataPatch["slots_total"] = req.SlotsTotal
	}
	if req.BandwidthMbps > 0 {
		metadataPatch["bandwidth_mbps"] = req.BandwidthMbps
	}
	if req.StreamHTTPEnabled != nil {
		metadataPatch["stream_http_enabled"] = *req.StreamHTTPEnabled
	}
	if req.StreamHTTPSEnabled != nil {
		metadataPatch["stream_https_enabled"] = *req.StreamHTTPSEnabled
	}
	if req.FFmpegDebugLogs != nil {
		metadataPatch["ffmpeg_debug_logs"] = *req.FFmpegDebugLogs
	}
	if routes := normalizeGatewayCountryList(strings.FieldsFunc(strings.TrimSpace(req.LBCountryRoutes), func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';' || r == ' ' || r == '\t'
	})); len(routes) > 0 {
		metadataPatch["route_countries"] = strings.Join(routes, ",")
	} else if strings.TrimSpace(req.LBCountryRoutes) == "" {
		metadataPatch["route_countries"] = ""
	}
	if req.StreamsOnDemand != nil {
		metadataPatch["streams_on_demand"] = *req.StreamsOnDemand
	}
	if req.MirrorLive != nil {
		metadataPatch["mirror_live"] = *req.MirrorLive
	}
	if req.MirrorBouquetIDs != nil {
		metadataPatch["mirror_bouquet_ids"] = req.MirrorBouquetIDs
	}
	if strings.TrimSpace(req.PublicDomain) != "" {
		metadataPatch["public_domain"] = strings.TrimSpace(req.PublicDomain)
	}
	if req.EnableSSL != nil {
		metadataPatch["enable_ssl"] = *req.EnableSSL
	}
	metadataPatch["disk_cleanup_interval_hours"] = clampDiskCleanupIntervalHours(req.CleanupIntervalHrs)
	if err := s.repo.MergeLBNodeMetadataByID(r.Context(), lbID, metadataPatch); err != nil {
		log.Printf("warning: failed to persist lb metadata after apply lb_id=%d err=%v", lbID, err)
	}
	if nextName := strings.TrimSpace(req.LBNodeName); nextName != "" {
		if err := s.repo.SetLBNodeNameByID(r.Context(), lbID, nextName); err != nil {
			log.Printf("warning: failed to persist lb name after apply lb_id=%d name=%q err=%v", lbID, nextName, err)
		}
	}
	if req.MirrorLive != nil && *req.MirrorLive {
		if _, mirrorErr := s.mirrorLiveStreamsOntoLB(r.Context(), lbID, req.MirrorBouquetIDs); mirrorErr != nil {
			log.Printf("warning: lb live mirror after apply failed lb_id=%d err=%v", lbID, mirrorErr)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "applied",
		"mode":             "ssh",
		"message":          "Settings applied on LB via SSH.",
		"executed_command": remoteCmd,
		"output":           out,
	})
}

func (s *Server) handleAdminSettingsCleanup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req struct {
		ServerID            string `json:"server_id"` // main | lb:<id>
		CleanupIntervalHrs  *int   `json:"cleanup_interval_hours,omitempty"`
		OrphanClientsAction string `json:"orphan_clients_action,omitempty"` // dry_run | apply
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	target := strings.TrimSpace(req.ServerID)
	if target == "" {
		target = "main"
	}
	orphanAction := strings.ToLower(strings.TrimSpace(req.OrphanClientsAction))
	if orphanAction != "" {
		if target != "main" {
			http.Error(w, "orphan clients cleanup is available only on main", http.StatusBadRequest)
			return
		}
		startedAt := time.Now().UTC()
		var (
			report storage.OrphanClientCleanupReport
			err    error
		)
		switch orphanAction {
		case "dry_run":
			report, err = s.repo.PreviewOrphanClientCleanup(r.Context())
		case "apply":
			report, err = s.repo.ApplyOrphanClientCleanup(r.Context())
		default:
			http.Error(w, "invalid orphan_clients_action", http.StatusBadRequest)
			return
		}
		if err != nil {
			http.Error(w, "failed orphan client cleanup: "+err.Error(), http.StatusBadGateway)
			return
		}
		eventName := "ORPHAN_CLIENT_CLEANUP_DRY_RUN"
		if orphanAction == "apply" {
			eventName = "ORPHAN_CLIENT_CLEANUP_APPLY"
		}
		auditMeta := map[string]any{
			"action":                     orphanAction,
			"orphans_before":             report.OrphansBefore,
			"relink_candidates":          report.RelinkCandidates,
			"relinked":                   report.Relinked,
			"delete_candidates":          report.DeleteCandidates,
			"deleted":                    report.Deleted,
			"orphans_after":              report.OrphansAfter,
			"ambiguous_orphan_usernames": report.AmbiguousOrphanUsernames,
			"ambiguous_unassigned_lines": report.AmbiguousLineUsernames,
			"duration_ms":                time.Since(startedAt).Milliseconds(),
		}
		if len(report.RelinkedItems) > 0 {
			sampleCap := len(report.RelinkedItems)
			if sampleCap > 25 {
				sampleCap = 25
			}
			sample := make([]map[string]any, 0, sampleCap)
			for i, item := range report.RelinkedItems {
				if i >= 25 {
					break
				}
				sample = append(sample, map[string]any{
					"user_id":  item.UserID,
					"line_id":  item.LineID,
					"username": item.Username,
				})
			}
			auditMeta["relinked_sample"] = sample
		}
		if len(report.DeletedUserIDs) > 0 {
			idCap := len(report.DeletedUserIDs)
			if idCap > 50 {
				idCap = 50
			}
			ids := make([]int64, 0, idCap)
			for i, id := range report.DeletedUserIDs {
				if i >= 50 {
					break
				}
				ids = append(ids, id)
			}
			auditMeta["deleted_ids_sample"] = ids
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, eventName, "system", "orphan_clients", clientIP(r), r.UserAgent(), auditMeta)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"server_id":  target,
			"action":     orphanAction,
			"report":     report,
			"logs":       buildOrphanClientCleanupLogs(report, orphanAction == "apply"),
			"ran_at":     startedAt.Format(time.RFC3339),
			"elapsed_ms": time.Since(startedAt).Milliseconds(),
		})
		return
	}
	if req.CleanupIntervalHrs != nil {
		interval := clampDiskCleanupIntervalHours(*req.CleanupIntervalHrs)
		switch {
		case target == "main":
			if err := s.saveMainDiskCleanupIntervalHours(r.Context(), interval); err != nil {
				http.Error(w, "failed to save cleanup interval on main: "+err.Error(), http.StatusBadGateway)
				return
			}
		case strings.HasPrefix(strings.ToLower(target), "lb:"):
			lbID, err := parseLBServerID(target)
			if err != nil {
				http.Error(w, "invalid lb server id", http.StatusBadRequest)
				return
			}
			if err := s.repo.MergeLBNodeMetadataByID(r.Context(), lbID, map[string]any{
				"disk_cleanup_interval_hours": interval,
			}); err != nil {
				http.Error(w, "failed to save cleanup interval on lb: "+err.Error(), http.StatusBadGateway)
				return
			}
		default:
			http.Error(w, "invalid server id", http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":                 "saved",
			"server_id":              target,
			"cleanup_interval_hours": interval,
		})
		return
	}
	now := time.Now().UTC()
	switch {
	case target == "main":
		freedKB, logsDeleted, runErr := s.runMainDiskCleanup(r.Context())
		if runErr != nil && freedKB == 0 && logsDeleted == 0 {
			http.Error(w, "cleanup failed on main: "+runErr.Error(), http.StatusBadGateway)
			return
		}
		if err := s.saveMainDiskCleanupLastRunAt(r.Context(), now); err != nil {
			log.Printf("warning: failed to persist main cleanup last run err=%v", err)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":          "ok",
			"server_id":       target,
			"freed_kb":        max(0, int(freedKB)),
			"freed_mb":        max(0, int(freedKB/1024)),
			"docker_logs":     max(0, int(logsDeleted)),
			"last_cleanup_at": now.Format(time.RFC3339),
			"warning":         errorString(runErr),
		})
		return
	case strings.HasPrefix(strings.ToLower(target), "lb:"):
		lbID, err := parseLBServerID(target)
		if err != nil {
			http.Error(w, "invalid lb server id", http.StatusBadRequest)
			return
		}
		freedKB, logsDeleted, runErr := s.runLBDiskCleanup(r.Context(), lbID)
		if runErr != nil && freedKB == 0 && logsDeleted == 0 {
			_ = s.repo.MergeLBNodeMetadataByID(r.Context(), lbID, map[string]any{
				"last_error": strings.TrimSpace(runErr.Error()),
			})
			http.Error(w, "cleanup failed on lb: "+runErr.Error(), http.StatusBadGateway)
			return
		}
		patch := map[string]any{
			"disk_cleanup_last_run_at": now.Format(time.RFC3339),
			"last_error":               "",
		}
		if runErr != nil {
			patch["last_error"] = strings.TrimSpace(runErr.Error())
		}
		if err := s.repo.MergeLBNodeMetadataByID(r.Context(), lbID, patch); err != nil {
			log.Printf("warning: failed to persist lb cleanup metadata lb_id=%d err=%v", lbID, err)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":          "ok",
			"server_id":       target,
			"freed_kb":        max(0, int(freedKB)),
			"freed_mb":        max(0, int(freedKB/1024)),
			"docker_logs":     max(0, int(logsDeleted)),
			"last_cleanup_at": now.Format(time.RFC3339),
			"warning":         errorString(runErr),
		})
		return
	default:
		http.Error(w, "invalid server id", http.StatusBadRequest)
		return
	}
}

func buildOrphanClientCleanupLogs(report storage.OrphanClientCleanupReport, applied bool) []string {
	logs := []string{
		fmt.Sprintf("Orphans before: %d", report.OrphansBefore),
		fmt.Sprintf("Relink candidates (strict 1-to-1): %d", report.RelinkCandidates),
		fmt.Sprintf("Ambiguous orphan usernames skipped: %d", report.AmbiguousOrphanUsernames),
		fmt.Sprintf("Ambiguous unassigned line usernames skipped: %d", report.AmbiguousLineUsernames),
	}
	if applied {
		logs = append(logs,
			fmt.Sprintf("Relinked pairs: %d", report.Relinked),
			fmt.Sprintf("Delete candidates after relink: %d", report.DeleteCandidates),
			fmt.Sprintf("Deleted orphan CLIENT users: %d", report.Deleted),
			fmt.Sprintf("Orphans after cleanup: %d", report.OrphansAfter),
		)
	} else {
		logs = append(logs,
			fmt.Sprintf("Would relink pairs: %d", report.Relinked),
			fmt.Sprintf("Would delete orphan CLIENT users: %d", report.DeleteCandidates),
			"Dry-run only: no DB changes applied.",
		)
	}
	if len(report.RelinkedItems) > 0 {
		limit := len(report.RelinkedItems)
		if limit > 20 {
			limit = 20
		}
		logs = append(logs, fmt.Sprintf("Relink sample (%d):", limit))
		for i := 0; i < limit; i++ {
			item := report.RelinkedItems[i]
			logs = append(logs, fmt.Sprintf("- user_id=%d username=%s -> line_id=%d", item.UserID, item.Username, item.LineID))
		}
		if len(report.RelinkedItems) > limit {
			logs = append(logs, fmt.Sprintf("... and %d more relink entries", len(report.RelinkedItems)-limit))
		}
	}
	if applied && len(report.DeletedUserIDs) > 0 {
		limit := len(report.DeletedUserIDs)
		if limit > 25 {
			limit = 25
		}
		ids := make([]string, 0, limit)
		for i := 0; i < limit; i++ {
			ids = append(ids, strconv.FormatInt(report.DeletedUserIDs[i], 10))
		}
		logs = append(logs, "Deleted user IDs sample: "+strings.Join(ids, ", "))
		if len(report.DeletedUserIDs) > limit {
			logs = append(logs, fmt.Sprintf("... and %d more deleted IDs", len(report.DeletedUserIDs)-limit))
		}
	}
	return logs
}

func buildSettingsUpserts(
	target string,
	lbNodeName string,
	publicDomain string,
	enableSSL *bool,
	streamHTTPPort string,
	streamHTTPSPort string,
	streamHTTPEnabled *bool,
	streamHTTPSEnabled *bool,
	ffmpegDebugLogs *bool,
	slotsTotal int,
	bandwidthMbps int,
	uiPort string,
	uiWhitelist string,
) map[string]string {
	upserts := map[string]string{}
	if target != "main" && strings.TrimSpace(lbNodeName) != "" {
		upserts["LB_NODE_NAME"] = strings.TrimSpace(lbNodeName)
	}
	if strings.TrimSpace(publicDomain) != "" {
		upserts["PUBLIC_DOMAIN"] = strings.TrimSpace(publicDomain)
	}
	if strings.TrimSpace(streamHTTPPort) != "" {
		upserts["STREAM_HTTP_PORT"] = strings.TrimSpace(streamHTTPPort)
	}
	if strings.TrimSpace(streamHTTPSPort) != "" {
		upserts["STREAM_HTTPS_PORT"] = strings.TrimSpace(streamHTTPSPort)
	}
	if streamHTTPEnabled != nil {
		if *streamHTTPEnabled {
			upserts["STREAM_HTTP_BIND"] = "0.0.0.0"
		} else {
			upserts["STREAM_HTTP_BIND"] = "127.0.0.1"
		}
	}
	if streamHTTPSEnabled != nil {
		if *streamHTTPSEnabled {
			upserts["STREAM_HTTPS_BIND"] = "0.0.0.0"
		} else {
			upserts["STREAM_HTTPS_BIND"] = "127.0.0.1"
		}
	}
	if target != "main" && ffmpegDebugLogs != nil {
		if *ffmpegDebugLogs {
			upserts["LB_FFMPEG_DEBUG_LOGS"] = "true"
		} else {
			upserts["LB_FFMPEG_DEBUG_LOGS"] = "false"
		}
	}
	if enableSSL != nil {
		if *enableSSL {
			upserts["ENABLE_SSL"] = "true"
		} else {
			upserts["ENABLE_SSL"] = "false"
		}
	}
	if slotsTotal > 0 {
		if target == "main" {
			upserts["MAIN_SLOTS_TOTAL"] = strconv.Itoa(slotsTotal)
		} else {
			upserts["LB_SLOTS_TOTAL"] = strconv.Itoa(slotsTotal)
		}
	}
	if bandwidthMbps > 0 {
		if target == "main" {
			upserts["MAIN_BANDWIDTH_MBPS"] = strconv.Itoa(bandwidthMbps)
		} else {
			upserts["LB_BANDWIDTH_MBPS"] = strconv.Itoa(bandwidthMbps)
		}
	}
	if target == "main" {
		if strings.TrimSpace(uiPort) != "" {
			upserts["UI_PORT"] = strings.TrimSpace(uiPort)
		}
		upserts["UI_WHITELIST"] = strings.TrimSpace(uiWhitelist)
	}
	return upserts
}

func buildSettingsApplyCommand(upserts map[string]string) string {
	var b strings.Builder
	b.WriteString("cd ~/kalyx && bash -lc 'set -e; f=.env; ")
	b.WriteString("upsert(){ k=\"$1\"; v=\"$2\"; ")
	b.WriteString("if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then ")
	b.WriteString("sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; ")
	b.WriteString("else echo \"${k}=${v}\" >> \"$f\"; fi; }; ")
	for k, v := range upserts {
		v = strings.ReplaceAll(v, "'", "")
		b.WriteString(fmt.Sprintf("upsert %s %s; ", k, v))
	}
	b.WriteString("chmod +x scripts/*.sh; bash scripts/reconcile.sh'")
	return b.String()
}

func buildSettingsRemoteApplyCommand(upserts map[string]string) string {
	var b strings.Builder
	b.WriteString("bash -lc 'set -e; cd \"$HOME/kalyx\" 2>/dev/null || cd /root/kalyx; f=.env; ")
	b.WriteString("upsert(){ k=\"$1\"; v=\"$2\"; ")
	b.WriteString("if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then ")
	b.WriteString("sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; ")
	b.WriteString("else echo \"${k}=${v}\" >> \"$f\"; fi; }; ")
	for k, v := range upserts {
		v = strings.ReplaceAll(v, "'", "")
		b.WriteString(fmt.Sprintf("upsert %s %s; ", k, v))
	}
	b.WriteString("if command -v git >/dev/null 2>&1; then ")
	b.WriteString("git fetch origin main >/dev/null 2>&1 || true; ")
	b.WriteString("git checkout main >/dev/null 2>&1 || true; ")
	b.WriteString("git pull --ff-only origin main >/dev/null 2>&1 || true; ")
	b.WriteString("fi; ")
	b.WriteString("if ! docker compose version >/dev/null 2>&1; then apt-get update >/dev/null 2>&1 || true; DEBIAN_FRONTEND=noninteractive apt-get install -y docker-compose-plugin >/dev/null 2>&1 || DEBIAN_FRONTEND=noninteractive apt-get install -y docker-compose-v2 >/dev/null 2>&1 || true; fi; ")
	b.WriteString("chmod +x scripts/*.sh; bash scripts/reconcile.sh; echo SETTINGS_APPLIED'")
	return b.String()
}

func buildSettingsMainContainerApplyCommand(upserts map[string]string) string {
	var b strings.Builder
	b.WriteString("set -e; cd /app; f=.env; ")
	b.WriteString("upsert(){ k=\"$1\"; v=\"$2\"; ")
	b.WriteString("if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then ")
	b.WriteString("sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; ")
	b.WriteString("else echo \"${k}=${v}\" >> \"$f\"; fi; }; ")
	for k, v := range upserts {
		v = strings.ReplaceAll(v, "'", "")
		b.WriteString(fmt.Sprintf("upsert %s %s; ", k, v))
	}
	b.WriteString("chmod +x scripts/*.sh; ")
	b.WriteString("mkdir -p /app/data/logs; : > /app/data/logs/settings-apply-main.log; ")
	b.WriteString("unset STREAM_HTTP_PORT STREAM_HTTPS_PORT STREAM_HTTP_BIND STREAM_HTTPS_BIND UI_PORT; ")
	b.WriteString("docker compose --project-name kalyx run --rm --no-deps -d kalyx-api ")
	b.WriteString("bash -lc 'cd /app; export DB_PASSWORD=\"$(awk -F= '\\''/^[[:space:]]*DB_PASSWORD[[:space:]]*=/{sub(/^[^=]*=/,\"\\\"\");print;exit}'\\'' .env)\"; bash scripts/reconcile.sh >> /app/data/logs/settings-apply-main.log 2>&1'; ")
	b.WriteString("echo SETTINGS_APPLIED_MAIN_QUEUED")
	return b.String()
}

func parseLBServerID(serverID string) (int64, error) {
	id := strings.TrimSpace(serverID)
	if !strings.HasPrefix(id, "lb:") {
		return 0, fmt.Errorf("invalid lb server id")
	}
	lbID, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(id, "lb:")), 10, 64)
	if err != nil || lbID <= 0 {
		return 0, fmt.Errorf("invalid lb server id")
	}
	return lbID, nil
}

func parseIPFamily(v string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "ipv4", "4":
		return 4, nil
	case "ipv6", "6":
		return 6, nil
	default:
		return 0, fmt.Errorf("invalid family (use ipv4 or ipv6)")
	}
}

func (s *Server) buildSystemIPDiscovery(ctx context.Context, target string) ([]SystemIPDiscoveryItem, error) {
	mode := strings.ToLower(strings.TrimSpace(target))
	switch mode {
	case "main":
		mainCfg := s.readMainSettingsSnapshot()
		mainDomain := strings.TrimSpace(mainCfg.PublicDomain)
		if mainDomain == "" {
			mainDomain = strings.TrimSpace(s.cfg.PublicDomain)
		}
		ips, ipSources, err := s.discoverIPsFromNetplanLocal(mainDomain)
		item := SystemIPDiscoveryItem{
			ServerID:  "main",
			Name:      "Main Server",
			Role:      "MAIN",
			IPs:       ensureStringSlice(ips),
			IPSources: ipSources,
			UIDomain:  mainDomain,
			UIPort:    strings.TrimSpace(mainCfg.UIPort),
		}
		if err != nil {
			item.Error = err.Error()
		}
		return []SystemIPDiscoveryItem{item}, nil
	case "all":
		items := []SystemIPDiscoveryItem{}
		mainCfg := s.readMainSettingsSnapshot()
		mainDomain := strings.TrimSpace(mainCfg.PublicDomain)
		if mainDomain == "" {
			mainDomain = strings.TrimSpace(s.cfg.PublicDomain)
		}
		mainIPs, mainSources, mainErr := s.discoverIPsFromNetplanLocal(mainDomain)
		mainItem := SystemIPDiscoveryItem{
			ServerID:  "main",
			Name:      "Main Server",
			Role:      "MAIN",
			IPs:       ensureStringSlice(mainIPs),
			IPSources: mainSources,
			UIDomain:  mainDomain,
			UIPort:    strings.TrimSpace(mainCfg.UIPort),
		}
		if mainErr != nil {
			mainItem.Error = mainErr.Error()
		}
		items = append(items, mainItem)
		nodes, err := s.repo.ListLBNodes(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to list lb nodes")
		}
		for _, n := range nodes {
			if isMainDeliveryNode(n) {
				continue
			}
			ips, ipSources, ipErr := s.discoverIPsFromLB(ctx, n.ID)
			item := SystemIPDiscoveryItem{
				ServerID:  fmt.Sprintf("lb:%d", n.ID),
				Name:      n.Name,
				Role:      "LB",
				IPs:       ensureStringSlice(ips),
				IPSources: ipSources,
			}
			if ipErr != nil {
				item.Error = ipErr.Error()
			}
			items = append(items, item)
		}
		return items, nil
	default:
		if !strings.HasPrefix(mode, "lb:") {
			return nil, fmt.Errorf("invalid server_id")
		}
		lbID, err := parseLBServerID(mode)
		if err != nil {
			return nil, fmt.Errorf("invalid server_id")
		}
		node, err := s.repo.GetLBNodeByID(ctx, lbID)
		if err != nil {
			return nil, fmt.Errorf("lb node not found")
		}
		ips, ipSources, ipErr := s.discoverIPsFromLB(ctx, lbID)
		item := SystemIPDiscoveryItem{
			ServerID:  mode,
			Name:      node.Name,
			Role:      "LB",
			IPs:       ensureStringSlice(ips),
			IPSources: ipSources,
		}
		if ipErr != nil {
			item.Error = ipErr.Error()
		}
		return []SystemIPDiscoveryItem{item}, nil
	}
}

func (s *Server) discoverIPsFromLB(ctx context.Context, lbID int64) ([]string, map[string]string, error) {
	const splitMarker = "__KALYX_NETPLAN_RUNTIME_SPLIT__"
	remoteBody := strings.TrimSpace(
		"for f in /etc/netplan/*.yaml /etc/netplan/*.yml; do [ -f \"$f\" ] && cat \"$f\"; done; " +
			"echo " + splitMarker + "; " +
			"ip -o -4 addr show scope global 2>/dev/null; " +
			"ip -o -6 addr show scope global 2>/dev/null; " +
			"ip -6 route 2>/dev/null",
	)
	combinedOut, combinedErr := s.runLBSSH(ctx, lbID, "bash -lc "+shellSingleQuote(remoteBody), 20*time.Second)

	netplanRaw := combinedOut
	runtimeRaw := combinedOut
	if strings.Contains(combinedOut, splitMarker) {
		parts := strings.SplitN(combinedOut, splitMarker, 2)
		netplanRaw = strings.TrimSpace(parts[0])
		if len(parts) > 1 {
			runtimeRaw = strings.TrimSpace(parts[1])
		} else {
			runtimeRaw = ""
		}
	}
	netplanIPs := extractIPsFromNetplan(netplanRaw)
	runtimeIPs := mergeUniqueSortedIP(
		extractIPsFromIPAddrOutput(runtimeRaw),
		extractIPsFromRouteOutput(runtimeRaw),
	)
	merged := mergeUniqueSortedIP(netplanIPs, runtimeIPs)
	sources := map[string]string{}
	for _, ip := range netplanIPs {
		sources[ip] = "yaml"
	}
	for _, ip := range runtimeIPs {
		if _, ok := sources[ip]; !ok {
			sources[ip] = "dhcp"
		}
	}
	if len(merged) > 0 {
		return merged, sources, nil
	}
	fallbackPoolIPs := s.listActiveLBPoolIPs(ctx, lbID)
	if len(fallbackPoolIPs) > 0 {
		for _, ip := range fallbackPoolIPs {
			if _, ok := sources[ip]; !ok {
				sources[ip] = "pool_active"
			}
		}
		return mergeUniqueSortedIP(fallbackPoolIPs), sources, nil
	}
	if combinedErr != nil {
		return []string{}, sources, fmt.Errorf("failed lb ip discovery")
	}
	return []string{}, sources, nil
}

func (s *Server) listActiveLBPoolIPs(ctx context.Context, lbID int64) []string {
	if lbID <= 0 {
		return []string{}
	}
	items, err := s.repo.ListIPPoolEntries(ctx)
	if err != nil {
		return []string{}
	}
	ips := make([]string, 0, 4)
	for _, item := range items {
		if item.LBNodeID == nil || *item.LBNodeID != lbID {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(item.State), "ACTIVE") {
			continue
		}
		ip := strings.TrimSpace(item.IP)
		if net.ParseIP(ip) == nil {
			continue
		}
		ips = append(ips, ip)
	}
	return mergeUniqueSortedIP(ips)
}

func (s *Server) discoverIPsFromNetplanLocal(mainDomain string) ([]string, map[string]string, error) {
	raw := readAllNetplanLocal()
	netplanIPs := extractIPsFromNetplan(raw)

	sources := map[string]string{}
	for _, ip := range netplanIPs {
		sources[ip] = "yaml"
	}

	needV4 := netplanHasDHCP4(raw) && countIPsByFamily(netplanIPs, 4) == 0
	needV6 := netplanHasDHCP6(raw) && countIPsByFamily(netplanIPs, 6) == 0
	extraIPs := []string{}

	if needV4 || needV6 {
		runtimeIPs := s.discoverMainRuntimeIPsFromHost()
		if needV4 {
			for _, ip := range filterIPsByFamily(runtimeIPs, 4) {
				sources[ip] = "dhcp"
				extraIPs = append(extraIPs, ip)
			}
		}
		if needV6 {
			for _, ip := range filterIPsByFamily(runtimeIPs, 6) {
				sources[ip] = "dhcp"
				extraIPs = append(extraIPs, ip)
			}
		}

		// If host runtime probing yields nothing, fallback to PUBLIC_DOMAIN resolution.
		if (needV4 && countIPsByFamily(extraIPs, 4) == 0) || (needV6 && countIPsByFamily(extraIPs, 6) == 0) {
			domainIPs := resolveDomainIPs(strings.TrimSpace(mainDomain))
			if needV4 {
				for _, ip := range filterIPsByFamily(domainIPs, 4) {
					sources[ip] = "dhcp"
					extraIPs = append(extraIPs, ip)
				}
			}
			if needV6 {
				for _, ip := range filterIPsByFamily(domainIPs, 6) {
					sources[ip] = "dhcp"
					extraIPs = append(extraIPs, ip)
				}
			}
		}
	}

	merged := mergeUniqueSortedIP(netplanIPs, extraIPs)
	if len(merged) > 0 {
		return merged, sources, nil
	}
	if needV4 || needV6 {
		return []string{}, sources, fmt.Errorf("dhcp enabled in netplan, but runtime/domain fallback returned no usable ip")
	}
	return []string{}, sources, fmt.Errorf("no ip addresses discovered from host netplan")
}

func extractIPsFromNetplan(raw string) []string {
	// Parse only values defined under "addresses:" blocks to avoid route/gateway/broadcast values.
	lines := strings.Split(raw, "\n")
	cidrRe := regexp.MustCompile(`\b([0-9A-Fa-f:.]+/\d{1,3})\b`)
	all := []string{}
	inAddresses := false
	addressesIndent := -1
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := countLeadingSpaces(line)

		if strings.HasPrefix(trimmed, "addresses:") {
			inAddresses = true
			addressesIndent = indent
			matches := cidrRe.FindAllString(trimmed, -1)
			for _, m := range matches {
				all = append(all, m)
			}
			continue
		}

		if inAddresses {
			if indent <= addressesIndent && !strings.HasPrefix(trimmed, "-") {
				inAddresses = false
				addressesIndent = -1
				// continue and let this line be processed by subsequent iterations.
			} else {
				matches := cidrRe.FindAllString(trimmed, -1)
				for _, m := range matches {
					all = append(all, m)
				}
				continue
			}
		}
	}

	seen := map[string]bool{}
	out := []string{}
	for _, item := range all {
		ip := strings.TrimSpace(strings.SplitN(item, "/", 2)[0])
		if !isValidIP(ip) || seen[ip] {
			continue
		}
		seen[ip] = true
		out = append(out, ip)
	}
	sort.Strings(out)
	return out
}

func readAllNetplanLocal() string {
	roots := []string{"/host-etc-netplan", "/etc/netplan"}
	collected := []string{}
	seen := map[string]bool{}
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := strings.ToLower(strings.TrimSpace(e.Name()))
			if !strings.HasSuffix(name, ".yaml") && !strings.HasSuffix(name, ".yml") {
				continue
			}
			full := root + "/" + e.Name()
			if seen[full] {
				continue
			}
			seen[full] = true
			raw, readErr := os.ReadFile(full)
			if readErr != nil {
				continue
			}
			collected = append(collected, string(raw))
		}
	}
	return strings.Join(collected, "\n")
}

func countLeadingSpaces(v string) int {
	n := 0
	for _, ch := range v {
		if ch == ' ' {
			n++
			continue
		}
		if ch == '\t' {
			n += 2
			continue
		}
		break
	}
	return n
}

func netplanHasDHCP4(raw string) bool {
	re := regexp.MustCompile(`(?mi)^\s*dhcp4:\s*(true|yes|on|1)\s*$`)
	return re.MatchString(raw)
}

func netplanHasDHCP6(raw string) bool {
	re := regexp.MustCompile(`(?mi)^\s*dhcp6:\s*(true|yes|on|1)\s*$`)
	return re.MatchString(raw)
}

func resolveDomainIPs(rawHost string) []string {
	host := strings.TrimSpace(rawHost)
	if host == "" {
		return []string{}
	}
	if strings.Contains(host, "://") {
		if u, err := neturl.Parse(host); err == nil && strings.TrimSpace(u.Host) != "" {
			host = strings.TrimSpace(u.Host)
		}
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = strings.TrimSpace(h)
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return []string{}
	}
	resolved, err := net.LookupIP(host)
	if err != nil {
		return []string{}
	}
	out := []string{}
	seen := map[string]bool{}
	for _, ip := range resolved {
		v4 := ip.To4()
		s := ""
		if v4 != nil {
			s = strings.TrimSpace(v4.String())
		} else {
			s = strings.TrimSpace(ip.String())
		}
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func (s *Server) discoverMainRuntimeIPsFromHost() []string {
	// Best effort: query host network namespace via Docker.
	cctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		cctx,
		"docker",
		"run",
		"--rm",
		"--network",
		"host",
		"alpine:3.20",
		"sh",
		"-lc",
		"ip -o -4 addr show scope global 2>/dev/null; ip -o -6 addr show scope global 2>/dev/null; ip -6 route 2>/dev/null",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		parsed := mergeUniqueSortedIP(extractIPsFromIPAddrOutput(string(out)), extractIPsFromRouteOutput(string(out)))
		if len(parsed) > 0 {
			return parsed
		}
	}

	// Fallback to local container namespace (may show bridge/container IP).
	fallbackCmd := exec.CommandContext(cctx, "bash", "-lc", "ip -o -4 addr show scope global 2>/dev/null; ip -o -6 addr show scope global 2>/dev/null; ip -6 route 2>/dev/null")
	fallbackOut, fallbackErr := fallbackCmd.CombinedOutput()
	if fallbackErr != nil {
		return []string{}
	}
	return mergeUniqueSortedIP(
		extractIPsFromIPAddrOutput(string(fallbackOut)),
		extractIPsFromRouteOutput(string(fallbackOut)),
	)
}

func extractIPsFromIPAddrOutput(raw string) []string {
	// Example line:
	// 2: eth0    inet 203.0.113.10/24 brd 203.0.113.255 scope global eth0
	lineRe := regexp.MustCompile(`(?m)^\d+:\s+([^\s:]+)\s+inet6?\s+([0-9A-Fa-f:.]+)/\d{1,3}\b`)
	matches := lineRe.FindAllStringSubmatch(raw, -1)
	seen := map[string]bool{}
	out := []string{}
	for _, m := range matches {
		if len(m) < 3 {
			continue
		}
		iface := strings.TrimSpace(m[1])
		ip := strings.TrimSpace(m[2])
		if !isPublicFacingInterface(iface) || !isValidIP(ip) || seen[ip] {
			continue
		}
		seen[ip] = true
		out = append(out, ip)
	}
	sort.Strings(out)
	return out
}

func extractIPsFromRouteOutput(raw string) []string {
	re := regexp.MustCompile(`\bsrc\s+([0-9A-Fa-f:.]+)\b`)
	matches := re.FindAllStringSubmatch(raw, -1)
	seen := map[string]bool{}
	out := []string{}
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		ip := strings.TrimSpace(m[1])
		if !isValidIP(ip) || seen[ip] {
			continue
		}
		seen[ip] = true
		out = append(out, ip)
	}
	sort.Strings(out)
	return out
}

func isValidIP(ip string) bool {
	return net.ParseIP(strings.TrimSpace(ip)) != nil
}

func sanitizeLabelSegment(v string) string {
	raw := strings.ToLower(strings.TrimSpace(v))
	raw = strings.ReplaceAll(raw, " ", "-")
	raw = strings.ReplaceAll(raw, "_", "-")
	var b strings.Builder
	for _, ch := range raw {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' {
			b.WriteRune(ch)
		}
	}
	return strings.Trim(b.String(), "-")
}

func buildPoolKey(ip string, lbNodeID *int64) string {
	scope := "main"
	if lbNodeID != nil {
		scope = strconv.FormatInt(*lbNodeID, 10)
	}
	return scope + "|" + strings.TrimSpace(ip)
}

func mergeUniqueSortedIP(groups ...[]string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, group := range groups {
		for _, ip := range group {
			ip = strings.TrimSpace(ip)
			if !isValidIP(ip) || seen[ip] {
				continue
			}
			seen[ip] = true
			out = append(out, ip)
		}
	}
	sort.Strings(out)
	return out
}

func filterIPsByFamily(ips []string, family int) []string {
	out := []string{}
	for _, ip := range ips {
		parsed := net.ParseIP(strings.TrimSpace(ip))
		if parsed == nil {
			continue
		}
		if family == 4 && parsed.To4() != nil {
			out = append(out, strings.TrimSpace(ip))
		}
		if family == 6 && parsed.To4() == nil {
			out = append(out, strings.TrimSpace(ip))
		}
	}
	return mergeUniqueSortedIP(out)
}

func countIPsByFamily(ips []string, family int) int {
	return len(filterIPsByFamily(ips, family))
}

func ensureStringSlice(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func isPublicFacingInterface(iface string) bool {
	v := strings.ToLower(strings.TrimSpace(iface))
	switch {
	case v == "":
		return false
	case strings.HasPrefix(v, "lo"),
		strings.HasPrefix(v, "docker"),
		strings.HasPrefix(v, "br-"),
		strings.HasPrefix(v, "veth"),
		strings.HasPrefix(v, "tun"),
		strings.HasPrefix(v, "tap"),
		strings.HasPrefix(v, "cni"),
		strings.HasPrefix(v, "flannel"),
		strings.HasPrefix(v, "kube"):
		return false
	default:
		return true
	}
}

func (s *Server) lbPublicIPForDisplay(node storage.LBNode) string {
	stored := strings.TrimSpace(node.PublicIP)
	md := parseServerMetadata(node.Metadata)
	if !md.SSHUseDDNS {
		return stored
	}
	host := strings.TrimSpace(md.SSHDDNSHost)
	if host == "" {
		return stored
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	resolved := strings.TrimSpace(resolveHostIPv4(host))
	if resolved == "" || resolved == "-" {
		return stored
	}
	return resolved
}

func (s *Server) lbSSHTarget(node storage.LBNode) (host string, sshPort int, err error) {
	md := parseServerMetadata(node.Metadata)
	host = strings.TrimSpace(node.PublicIP)
	if md.SSHUseDDNS {
		if ddns := strings.TrimSpace(md.SSHDDNSHost); ddns != "" {
			host = ddns
		}
	}
	if host == "" {
		return "", 0, fmt.Errorf("lb ssh target is missing")
	}
	sshPort = node.SSHPort
	if sshPort <= 0 {
		sshPort = 22
	}
	return host, sshPort, nil
}

func kalyxSourceBundleTarArgs(bundlePath string) []string {
	return []string{
		"-czf", bundlePath, "-C", "/app",
		"--exclude=.git",
		"--exclude=.env",
		"--exclude=data",
		"--exclude=bin/ffmpeg-full",
		"--exclude=bin/ffprobe-full",
		"--exclude=bin/youtube",
		"--exclude=bin/youtube-dl",
		"--exclude=ui/node_modules",
		".",
	}
}

func (s *Server) syncLBSourceBundle(ctx context.Context, lbID int64) error {
	return s.syncLBSourceBundleResilient(ctx, lbID, nil)
}

func (s *Server) runLBSSH(ctx context.Context, lbID int64, remoteCmd string, timeout time.Duration) (string, error) {
	return s.runLBSSHOpts(ctx, lbID, remoteCmd, timeout, 0)
}

func (s *Server) runProxySSH(ctx context.Context, node storage.ProxyNode, remoteCmd string, timeout time.Duration) (string, error) {
	host := strings.TrimSpace(node.PublicIP)
	if host == "" {
		host = strings.TrimSpace(node.Host)
	}
	if host == "" {
		return "", fmt.Errorf("proxy host is missing")
	}
	sshPort := node.SSHPort
	if sshPort <= 0 {
		sshPort = 22
	}
	if _, err := os.Stat(s.provisionSSHKey); err != nil {
		return "", fmt.Errorf("missing provisioning ssh key on main")
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(
		cctx,
		"ssh",
		"-i", s.provisionSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "BatchMode=yes",
		"-o", "PreferredAuthentications=publickey",
		"-o", "PasswordAuthentication=no",
		"-o", "ConnectionAttempts=1",
		"-o", "ConnectTimeout=8",
		"-o", "ServerAliveInterval=5",
		"-o", "ServerAliveCountMax=1",
		"-p", strconv.Itoa(sshPort),
		"root@"+host,
		remoteCmd,
	)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s", msg)
	}
	return msg, nil
}

func parseProxyMetadata(raw string) map[string]any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func normalizeProxyUpstreamHost(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("upstream host is required")
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	parsed, err := neturl.Parse(value)
	if err != nil {
		return "", err
	}
	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return "", fmt.Errorf("invalid upstream host")
	}
	return host, nil
}

func normalizePortOrDefault(raw int, fallback int) int {
	if raw >= 1 && raw <= 65535 {
		return raw
	}
	return fallback
}

func metadataInt(m map[string]any, key string, fallback int) int {
	raw := strings.TrimSpace(fmt.Sprintf("%v", m[key]))
	if raw == "" || raw == "<nil>" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return normalizePortOrDefault(v, fallback)
}

func metadataBool(m map[string]any, key string, fallback bool) bool {
	raw := strings.TrimSpace(strings.ToLower(fmt.Sprintf("%v", m[key])))
	if raw == "" || raw == "<nil>" {
		return fallback
	}
	switch raw {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func boolToShellFlag(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func (s *Server) resolveDefaultProxyMainUpstream(ctx context.Context) string {
	entries, err := s.repo.ListDNSEntries(ctx)
	if err == nil {
		var fallback string
		for _, item := range entries {
			if item.LBNodeID != nil || item.ProxyNodeID != nil {
				continue
			}
			hostname := strings.TrimSpace(item.Hostname)
			if hostname == "" {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(item.State), "ACTIVE") {
				return hostname
			}
			if fallback == "" {
				fallback = hostname
			}
		}
		if fallback != "" {
			return fallback
		}
	}
	return strings.TrimSpace(s.cfg.PublicDomain)
}

func (s *Server) runMainLocalApply(ctx context.Context, cmdLine string, timeout time.Duration) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "bash", "-lc", cmdLine)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s", msg)
	}
	return msg, nil
}

func (s *Server) cleanupSystemLogs(ctx context.Context) (int64, error) {
	var total int64
	var firstErr error

	mainDeleted, err := s.cleanupMainDockerLogs(ctx)
	if err != nil {
		firstErr = err
	} else {
		total += mainDeleted
	}

	nodes, listErr := s.repo.ListLBNodes(ctx)
	if listErr == nil {
		for _, node := range nodes {
			if node.ID <= 0 || isMainDeliveryNode(node) {
				continue
			}
			n, lbErr := s.cleanupLBDockerLogs(ctx, node.ID)
			if lbErr != nil {
				if firstErr == nil {
					firstErr = lbErr
				}
				continue
			}
			total += n
		}
	} else if firstErr == nil {
		firstErr = listErr
	}

	return total, firstErr
}

func (s *Server) cleanupMainDockerLogs(ctx context.Context) (int64, error) {
	cmd := "cd /app && " +
		"count=0; " +
		"for svc in kalyx-api nginx postgres kalyx-ui redis kalyx-lb-agent kalyx-stream-monitor; do " +
		"for cid in $(docker compose ps -q \"$svc\" 2>/dev/null); do " +
		"lp=$(docker inspect --format='{{.LogPath}}' \"$cid\" 2>/dev/null || true); " +
		"[ -n \"$lp\" ] || continue; " +
		"dir=$(dirname \"$lp\"); base=$(basename \"$lp\"); " +
		"docker run --rm -v \"$dir:/logdir\" alpine:3.20 sh -lc ': > \"/logdir/$base\"' >/dev/null 2>&1 && count=$((count+1)) || true; " +
		"done; done; echo \"$count\""
	out, err := s.runMainLocalApply(ctx, cmd, 40*time.Second)
	if err != nil {
		return 0, err
	}
	return parseTrailingInt64(out), nil
}

func (s *Server) cleanupLBDockerLogs(ctx context.Context, lbID int64) (int64, error) {
	remoteBody := "cd /root/kalyx && " +
		"count=0; " +
		"for svc in kalyx-lb-agent kalyx-stream-monitor nginx redis ffmpeg-placeholder; do " +
		"for cid in $(docker compose -f docker-compose.lb.yml ps -q \"$svc\" 2>/dev/null); do " +
		"lp=$(docker inspect --format={{.LogPath}} \"$cid\" 2>/dev/null || true); " +
		"[ -n \"$lp\" ] || continue; " +
		"dir=$(dirname \"$lp\"); base=$(basename \"$lp\"); " +
		"docker run --rm -v \"$dir:/logdir\" alpine:3.20 sh -lc \": > /logdir/$base\" >/dev/null 2>&1 && count=$((count+1)) || true; " +
		"done; done; echo \"$count\""
	remoteCmd := "bash -lc " + shellSingleQuote(remoteBody)
	out, err := s.runLBSSH(ctx, lbID, remoteCmd, 45*time.Second)
	if err != nil {
		return 0, err
	}
	return parseTrailingInt64(out), nil
}

func parseTrailingInt64(raw string) int64 {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if v, err := strconv.ParseInt(line, 10, 64); err == nil && v >= 0 {
			return v
		}
	}
	return 0
}

func clampDiskCleanupIntervalHours(v int) int {
	if v < 0 {
		return 0
	}
	if v > 24*30 {
		return 24 * 30
	}
	return v
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return strings.TrimSpace(err.Error())
}

func (s *Server) loadMainDiskCleanupSettings(ctx context.Context) (int, string, error) {
	intervalRaw, err := s.repo.GetRuntimeSecret(ctx, mainDiskCleanupIntervalSecretKey)
	if err != nil {
		return 0, "", err
	}
	lastRaw, lastErr := s.repo.GetRuntimeSecret(ctx, mainDiskCleanupLastRunSecretKey)
	if lastErr != nil {
		return 0, "", lastErr
	}
	interval := 0
	if v, convErr := strconv.Atoi(strings.TrimSpace(intervalRaw)); convErr == nil {
		interval = clampDiskCleanupIntervalHours(v)
	}
	return interval, strings.TrimSpace(lastRaw), nil
}

func (s *Server) saveMainDiskCleanupIntervalHours(ctx context.Context, interval int) error {
	interval = clampDiskCleanupIntervalHours(interval)
	return s.repo.UpsertRuntimeSecret(ctx, mainDiskCleanupIntervalSecretKey, strconv.Itoa(interval))
}

func (s *Server) saveMainDiskCleanupLastRunAt(ctx context.Context, at time.Time) error {
	return s.repo.UpsertRuntimeSecret(ctx, mainDiskCleanupLastRunSecretKey, at.UTC().Format(time.RFC3339))
}

func buildDiskCleanupCommand(baseDir string) string {
	remoteBody := "set -e; " +
		"cd " + baseDir + " 2>/dev/null || cd /app 2>/dev/null || cd /root/kalyx 2>/dev/null || true; " +
		"before=$(df -Pk / 2>/dev/null | awk \"NR==2{print \\$3}\"); " +
		"docker builder prune -af >/dev/null 2>&1 || true; " +
		"docker buildx prune -af --all >/dev/null 2>&1 || true; " +
		"docker image prune -af >/dev/null 2>&1 || true; " +
		"docker container prune -f >/dev/null 2>&1 || true; " +
		"docker network prune -f >/dev/null 2>&1 || true; " +
		"journalctl --vacuum-time=7d >/dev/null 2>&1 || true; " +
		"after=$(df -Pk / 2>/dev/null | awk \"NR==2{print \\$3}\"); " +
		"freed=0; " +
		"if [ -n \"$before\" ] && [ -n \"$after\" ]; then freed=$((before-after)); fi; " +
		"if [ \"$freed\" -lt 0 ]; then freed=0; fi; " +
		"echo \"$freed\""
	return "bash -lc " + shellSingleQuote(remoteBody)
}

func (s *Server) runMainDiskCleanup(ctx context.Context) (int64, int64, error) {
	logsDeleted, logsErr := s.cleanupMainDockerLogs(ctx)
	out, cmdErr := s.runMainLocalApply(ctx, buildDiskCleanupCommand("/app"), 3*time.Minute)
	freedKB := parseTrailingInt64(out)
	if cmdErr != nil && logsErr != nil {
		return freedKB, logsDeleted, fmt.Errorf("%s; %s", logsErr.Error(), cmdErr.Error())
	}
	if cmdErr != nil {
		return freedKB, logsDeleted, cmdErr
	}
	if logsErr != nil {
		return freedKB, logsDeleted, logsErr
	}
	return freedKB, logsDeleted, nil
}

func (s *Server) runLBDiskCleanup(ctx context.Context, lbID int64) (int64, int64, error) {
	logsDeleted, logsErr := s.cleanupLBDockerLogs(ctx, lbID)
	out, cmdErr := s.runLBSSH(ctx, lbID, buildDiskCleanupCommand("/root/kalyx"), 3*time.Minute)
	freedKB := parseTrailingInt64(out)
	if cmdErr != nil && logsErr != nil {
		return freedKB, logsDeleted, fmt.Errorf("%s; %s", logsErr.Error(), cmdErr.Error())
	}
	if cmdErr != nil {
		return freedKB, logsDeleted, cmdErr
	}
	if logsErr != nil {
		return freedKB, logsDeleted, logsErr
	}
	return freedKB, logsDeleted, nil
}

func cleanupDue(lastRunAt string, intervalHours int, now time.Time) bool {
	if intervalHours <= 0 {
		return false
	}
	lastRunAt = strings.TrimSpace(lastRunAt)
	if lastRunAt == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, lastRunAt)
	if err != nil {
		return true
	}
	return now.Sub(t.UTC()) >= time.Duration(intervalHours)*time.Hour
}

func (s *Server) runDiskCleanupScheduler() {
	s.runDiskCleanupSchedulerPass(context.Background())
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.runDiskCleanupSchedulerPass(context.Background())
	}
}

func (s *Server) runDiskCleanupSchedulerPass(ctx context.Context) {
	s.diskCleanupMu.Lock()
	defer s.diskCleanupMu.Unlock()

	now := time.Now().UTC()
	mainIntervalHours, mainLastRunAt, mainErr := s.loadMainDiskCleanupSettings(ctx)
	if mainErr == nil && cleanupDue(mainLastRunAt, mainIntervalHours, now) {
		passCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		freedKB, logsDeleted, runErr := s.runMainDiskCleanup(passCtx)
		cancel()
		if runErr == nil || freedKB > 0 || logsDeleted > 0 {
			_ = s.saveMainDiskCleanupLastRunAt(ctx, now)
		}
		if runErr != nil {
			log.Printf("disk cleanup scheduler: main warning freed_kb=%d logs=%d err=%v", freedKB, logsDeleted, runErr)
		} else {
			log.Printf("disk cleanup scheduler: main cleaned freed_kb=%d logs=%d", freedKB, logsDeleted)
		}
	}

	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		return
	}
	for _, node := range nodes {
		if node.ID <= 0 {
			continue
		}
		md := parseServerMetadata(node.Metadata)
		if !cleanupDue(md.DiskCleanupLastRunAt, md.DiskCleanupIntervalHours, now) {
			continue
		}
		passCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		freedKB, logsDeleted, runErr := s.runLBDiskCleanup(passCtx, node.ID)
		cancel()
		patch := map[string]any{
			"disk_cleanup_last_run_at": now.Format(time.RFC3339),
		}
		if runErr != nil {
			patch["last_error"] = strings.TrimSpace(runErr.Error())
			log.Printf("disk cleanup scheduler: lb_id=%d warning freed_kb=%d logs=%d err=%v", node.ID, freedKB, logsDeleted, runErr)
		} else {
			patch["last_error"] = ""
			log.Printf("disk cleanup scheduler: lb_id=%d cleaned freed_kb=%d logs=%d", node.ID, freedKB, logsDeleted)
		}
		_ = s.repo.MergeLBNodeMetadataByID(ctx, node.ID, patch)
	}
}

func (s *Server) killLineSessionsOnLBs(ctx context.Context, lineID int64) (int, error) {
	if lineID <= 0 {
		return 0, nil
	}
	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		return 0, err
	}
	total := 0
	var firstErr error
	blockTTL := time.Duration(s.cfg.PlaybackJWTTTLSec) * time.Second
	if blockTTL <= 0 {
		blockTTL = 12 * time.Hour
	}
	blockTTLSeconds := int64(blockTTL / time.Second)
	if blockTTLSeconds <= 0 {
		blockTTLSeconds = 43200
	}
	for _, node := range nodes {
		if node.ID <= 0 || isMainDeliveryNode(node) {
			continue
		}
		remoteCmd := fmt.Sprintf("bash -lc 'cd /root/kalyx && svc=$(docker compose -f docker-compose.lb.yml ps --services | awk \"/kalyx-redis|redis/{print; exit}\"); [ -n \"$svc\" ] || { echo 0; exit 0; }; docker compose -f docker-compose.lb.yml exec -T \"$svc\" sh -lc \"keys=$(redis-cli --raw --scan --pattern \\\"lease:%d:*\\\"); if [ -n \\\"$keys\\\" ]; then count=$(printf %%s\\\\n \\\"$keys\\\" | sed \\\"/^$/d\\\" | wc -l); printf %%s\\\\n \\\"$keys\\\" | xargs -r redis-cli DEL >/dev/null; else count=0; fi; redis-cli SETEX \\\"linekill:%d\\\" %d \\\"$(date +%%s)\\\" >/dev/null; echo $count\"'", lineID, lineID, blockTTLSeconds)
		cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		out, sshErr := s.runLBSSH(cctx, node.ID, remoteCmd, 8*time.Second)
		cancel()
		if sshErr != nil {
			if firstErr == nil {
				firstErr = sshErr
			}
			continue
		}
		total += int(parseTrailingInt64(out))
	}
	return total, firstErr
}

func sanitizeIPv4List(in map[string]int) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for raw := range in {
		ip := strings.TrimSpace(raw)
		parsed := net.ParseIP(ip)
		if parsed == nil || parsed.To4() == nil {
			continue
		}
		clean := parsed.String()
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

func (s *Server) terminateLineSocketsOnLBs(ctx context.Context, ips []string) {
	if len(ips) == 0 {
		return
	}
	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		return
	}
	for _, node := range nodes {
		if node.ID <= 0 {
			continue
		}
		parts := make([]string, 0, len(ips))
		for _, ip := range ips {
			parts = append(parts, shellSingleQuote(ip))
		}
		remoteCmd := "bash -lc 'for ip in " + strings.Join(parts, " ") + "; do ss -K src \"$ip\" dport = :443 >/dev/null 2>&1 || true; ss -K src \"$ip\" dport = :80 >/dev/null 2>&1 || true; done; echo socket_kill_done'"
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = s.runLBSSH(cctx, node.ID, remoteCmd, 6*time.Second)
		cancel()
	}
}

func (s *Server) fetchLBLineMetricsRaw(ctx context.Context, lbID int64) (string, error) {
	if lbID <= 0 {
		return "", fmt.Errorf("invalid lb id")
	}
	internalToken := strings.TrimSpace(s.cfg.InternalAPIToken)
	if internalToken == "" {
		return "", fmt.Errorf("missing internal api token")
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	authHeader := "Authorization: Bearer " + internalToken
	remoteCmd := lbLineMetricsRemoteCommand(authHeader)
	return s.runLBSSH(cctx, lbID, remoteCmd, 8*time.Second)
}

func (s *Server) getLBActiveSessionsByLineCached(ctx context.Context) (map[int64]int, error) {
	_ = ctx
	if s.statusMonitor != nil {
		if snapshot, ok := s.statusMonitor.Snapshot(); ok {
			return snapshot, nil
		}
		// Prevent ONLINE/OFFLINE flapping on short monitor poll gaps.
		if snapshot, ok := s.statusMonitor.SnapshotWithAge(lbMonitorStaleGrace); ok {
			return snapshot, nil
		}
	}
	return map[int64]int{}, fmt.Errorf("lb monitor snapshot unavailable")
}

func (s *Server) getActiveViewerCountsByStreamCached(ctx context.Context) (map[int64]int, error) {
	now := time.Now().UTC()
	s.streamViewersMu.RLock()
	if len(s.streamViewers) > 0 && now.Sub(s.streamViewersAt) <= streamViewersCacheTTL {
		out := make(map[int64]int, len(s.streamViewers))
		for k, v := range s.streamViewers {
			out[k] = v
		}
		s.streamViewersMu.RUnlock()
		return out, nil
	}
	s.streamViewersMu.RUnlock()

	lines, err := s.repo.ListLines(ctx, nil, 0)
	if err != nil {
		return nil, err
	}

	lineIDs := make([]int64, 0, len(lines))
	for _, line := range lines {
		if line.ID > 0 {
			lineIDs = append(lineIDs, line.ID)
		}
	}
	perLine, _ := s.fetchSessionCounts(ctx, lineIDs)

	viewers := map[int64]int{}
	for _, line := range lines {
		active := perLine[line.ID]
		if active <= 0 {
			continue
		}
		streamID, convErr := strconv.ParseInt(strings.TrimSpace(line.LastChannel), 10, 64)
		if convErr != nil || streamID <= 0 {
			continue
		}
		viewers[streamID] += active
	}

	s.streamViewersMu.Lock()
	s.streamViewers = make(map[int64]int, len(viewers))
	for k, v := range viewers {
		s.streamViewers[k] = v
	}
	s.streamViewersAt = now
	s.streamViewersMu.Unlock()

	out := make(map[int64]int, len(viewers))
	for k, v := range viewers {
		out[k] = v
	}
	return out, nil
}

func (s *Server) handleStreams(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case http.MethodGet:
		includeDisabled := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("include_disabled")), "1")
		includeNodes := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("include_nodes")), "1")
		items, err := s.repo.ListStreams(r.Context(), includeDisabled && isAdmin(user))
		if err != nil {
			http.Error(w, "failed to list streams", http.StatusInternalServerError)
			return
		}
		if viewersByStream, viewersErr := s.getActiveViewerCountsByStreamCached(r.Context()); viewersErr == nil {
			for i := range items {
				if viewers := viewersByStream[items[i].ID]; viewers > 0 {
					items[i].RuntimeViewers = viewers
					items[i].Running = true
					items[i].RuntimeStatus = "running"
				}
			}
		}
		if includeNodes && isAdmin(user) {
			type streamWithNodes struct {
				storage.StreamListItem
				StreamNodes []storage.StreamNode `json:"stream_nodes"`
			}
			withNodes := make([]streamWithNodes, 0, len(items))
			for i := range items {
				nodes, nodesErr := s.repo.ListStreamNodes(r.Context(), items[i].ID)
				if nodesErr != nil {
					http.Error(w, "failed to list stream nodes", http.StatusInternalServerError)
					return
				}
				withNodes = append(withNodes, streamWithNodes{
					StreamListItem: items[i],
					StreamNodes:    nodes,
				})
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": withNodes})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		if !isAdmin(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			Name       string                  `json:"name"`
			StreamType string                  `json:"stream_type"`
			BouquetID  int64                   `json:"bouquet_id"`
			Status     string                  `json:"status"`
			LogoURL    string                  `json:"logo_url"`
			EPGID      string                  `json:"epg_id"`
			Notes      string                  `json:"notes"`
			Sources    []storage.StreamSource  `json:"sources"`
			Settings   *storage.StreamSettings `json:"settings"`
			Nodes      []storage.StreamNode    `json:"nodes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		streamItem, err := normalizeStreamPayload(req.Name, req.StreamType, req.BouquetID, req.Status, req.LogoURL, req.EPGID, stampNewSeriesEpisodes("", req.Notes, time.Now().UTC()))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if _, err := s.repo.GetBouquetByID(r.Context(), streamItem.BouquetID); err != nil {
			http.Error(w, "invalid bouquet_id", http.StatusBadRequest)
			return
		}
		sources, err := normalizeStreamSourcesPayload(req.Sources)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if len(sources) == 0 {
			http.Error(w, "at least one source is required", http.StatusBadRequest)
			return
		}
		nodes, err := normalizeStreamNodesPayload(req.Nodes)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		nodes = s.defaultStreamNodesForMain(r.Context(), nodes)
		if err := validateStreamNodeIDs(r.Context(), s.repo, nodes); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		created, err := s.repo.CreateStream(r.Context(), streamItem)
		if err != nil {
			http.Error(w, "failed to create stream", http.StatusInternalServerError)
			return
		}
		if len(sources) > 0 {
			if err := s.repo.ReplaceStreamSources(r.Context(), created.ID, sources); err != nil {
				http.Error(w, "failed to save stream sources", http.StatusInternalServerError)
				return
			}
		}
		if req.Settings != nil {
			settings, err := normalizeStreamSettingsPayload(*req.Settings, created.ID)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := s.repo.UpsertStreamSettings(r.Context(), settings); err != nil {
				http.Error(w, "failed to save stream settings", http.StatusInternalServerError)
				return
			}
		} else {
			if err := s.repo.EnsureDefaultStreamSettings(r.Context(), created.ID); err != nil {
				http.Error(w, "failed to initialize stream settings", http.StatusInternalServerError)
				return
			}
		}
		if len(nodes) > 0 {
			if err := s.repo.ReplaceStreamNodes(r.Context(), created.ID, nodes); err != nil {
				http.Error(w, "failed to save stream nodes", http.StatusInternalServerError)
				return
			}
		}
		if _, err := s.reconcileStreamRuntime(r.Context(), created.ID, false); err != nil {
			http.Error(w, "failed to initialize stream runtime", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"stream": created})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAdminStreamsBulk(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Action                  string   `json:"action"` // update | delete
		StreamIDs               []int64  `json:"stream_ids"`
		FFmpegProfileMode       string   `json:"ffmpeg_profile_mode"` // nochange | global | specific
		FFmpegProfileID         string   `json:"ffmpeg_profile_id"`
		DeliveryMode            string   `json:"delivery_mode"`               // nochange | direct | hls | pts | ts
		OnDemandMode            string   `json:"on_demand_mode"`              // nochange | enable | disable
		OnDemandIdleTimeoutMode string   `json:"on_demand_idle_timeout_mode"` // nochange | default | specific
		OnDemandIdleTimeoutSec  int      `json:"on_demand_idle_timeout_sec"`
		ProbeTimeoutMode        string   `json:"probe_timeout_mode"` // nochange | default | specific
		ProbeTimeoutSec         int      `json:"probe_timeout_sec"`
		ReadTimeoutMode         string   `json:"read_timeout_mode"` // nochange | default | specific
		ReadTimeoutSec          int      `json:"read_timeout_sec"`
		UseCacheMode            string   `json:"use_cache_mode"`         // nochange | enable | disable
		RestartOnFailMode       string   `json:"restart_on_fail_mode"`   // nochange | enable | disable
		ScheduledRestartMode    string   `json:"scheduled_restart_mode"` // nochange | enable | disable
		ScheduledRestartTime    string   `json:"scheduled_restart_time"`
		ScheduledRestartDays    []string `json:"scheduled_restart_days"`
		SourceReplaceFind       string   `json:"source_replace_find"`
		SourceReplaceWith       string   `json:"source_replace_with"`
		SourceStripIndexM3U8    bool     `json:"source_strip_index_m3u8"`
		SourceDeleteDNS         string   `json:"source_delete_dns"`
		TargetLBID              int64    `json:"target_lb_id"`
		TargetLBRole            string   `json:"target_lb_role"`    // primary | backup
		SourceCloneMode         string   `json:"source_clone_mode"` // nochange | append_template | replace_template | append_primary_lb_template | replace_primary_lb_template
		SourceTemplateURL       string   `json:"source_template_url"`
		SourceTemplateType      string   `json:"source_template_type"` // http | https | udp | rtmp | rtp | ts
		SourceLBID              int64    `json:"source_lb_id"`
		DestinationLBID         int64    `json:"destination_lb_id"`
		DestinationLBRole       string   `json:"destination_lb_role"` // primary | backup
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "update"
	}
	if action != "update" && action != "delete" && action != "lb_reassign" {
		http.Error(w, "invalid action", http.StatusBadRequest)
		return
	}
	targetIDs := make([]int64, 0, len(req.StreamIDs))
	seen := map[int64]bool{}
	for _, id := range req.StreamIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		targetIDs = append(targetIDs, id)
	}
	if len(targetIDs) == 0 {
		http.Error(w, "stream_ids is required", http.StatusBadRequest)
		return
	}

	ffMode := strings.ToLower(strings.TrimSpace(req.FFmpegProfileMode))
	if ffMode == "" {
		ffMode = "nochange"
	}
	if ffMode != "nochange" && ffMode != "global" && ffMode != "specific" {
		http.Error(w, "invalid ffmpeg_profile_mode", http.StatusBadRequest)
		return
	}
	deliveryModeRaw := strings.ToLower(strings.TrimSpace(req.DeliveryMode))
	if deliveryModeRaw == "" {
		deliveryModeRaw = "nochange"
	}
	if deliveryModeRaw != "nochange" && normalizeDeliveryMode(deliveryModeRaw) == "" {
		http.Error(w, "invalid delivery_mode", http.StatusBadRequest)
		return
	}
	onDemandMode := strings.ToLower(strings.TrimSpace(req.OnDemandMode))
	if onDemandMode == "" {
		onDemandMode = "nochange"
	}
	if onDemandMode != "nochange" && onDemandMode != "enable" && onDemandMode != "disable" {
		http.Error(w, "invalid on_demand_mode", http.StatusBadRequest)
		return
	}
	onDemandIdleTimeoutMode := strings.ToLower(strings.TrimSpace(req.OnDemandIdleTimeoutMode))
	if onDemandIdleTimeoutMode == "" {
		onDemandIdleTimeoutMode = "nochange"
	}
	if onDemandIdleTimeoutMode != "nochange" && onDemandIdleTimeoutMode != "default" && onDemandIdleTimeoutMode != "specific" {
		http.Error(w, "invalid on_demand_idle_timeout_mode", http.StatusBadRequest)
		return
	}
	if onDemandIdleTimeoutMode == "specific" {
		if req.OnDemandIdleTimeoutSec <= 0 {
			http.Error(w, "on_demand_idle_timeout_sec must be > 0 when mode is specific", http.StatusBadRequest)
			return
		}
	}
	probeTimeoutMode := strings.ToLower(strings.TrimSpace(req.ProbeTimeoutMode))
	if probeTimeoutMode == "" {
		probeTimeoutMode = "nochange"
	}
	if probeTimeoutMode != "nochange" && probeTimeoutMode != "default" && probeTimeoutMode != "specific" {
		http.Error(w, "invalid probe_timeout_mode", http.StatusBadRequest)
		return
	}
	if probeTimeoutMode == "specific" && req.ProbeTimeoutSec <= 0 {
		http.Error(w, "probe_timeout_sec must be > 0 when mode is specific", http.StatusBadRequest)
		return
	}
	readTimeoutMode := strings.ToLower(strings.TrimSpace(req.ReadTimeoutMode))
	if readTimeoutMode == "" {
		readTimeoutMode = "nochange"
	}
	if readTimeoutMode != "nochange" && readTimeoutMode != "default" && readTimeoutMode != "specific" {
		http.Error(w, "invalid read_timeout_mode", http.StatusBadRequest)
		return
	}
	if readTimeoutMode == "specific" && req.ReadTimeoutSec <= 0 {
		http.Error(w, "read_timeout_sec must be > 0 when mode is specific", http.StatusBadRequest)
		return
	}
	useCacheMode := strings.ToLower(strings.TrimSpace(req.UseCacheMode))
	if useCacheMode == "" {
		useCacheMode = "nochange"
	}
	if useCacheMode != "nochange" && useCacheMode != "enable" && useCacheMode != "disable" {
		http.Error(w, "invalid use_cache_mode", http.StatusBadRequest)
		return
	}
	restartOnFailMode := strings.ToLower(strings.TrimSpace(req.RestartOnFailMode))
	if restartOnFailMode == "" {
		restartOnFailMode = "nochange"
	}
	if restartOnFailMode != "nochange" && restartOnFailMode != "enable" && restartOnFailMode != "disable" {
		http.Error(w, "invalid restart_on_fail_mode", http.StatusBadRequest)
		return
	}
	scheduledRestartMode := strings.ToLower(strings.TrimSpace(req.ScheduledRestartMode))
	if scheduledRestartMode == "" {
		scheduledRestartMode = "nochange"
	}
	if scheduledRestartMode != "nochange" && scheduledRestartMode != "enable" && scheduledRestartMode != "disable" {
		http.Error(w, "invalid scheduled_restart_mode", http.StatusBadRequest)
		return
	}
	scheduledRestartTime := strings.TrimSpace(req.ScheduledRestartTime)
	if scheduledRestartMode == "enable" && scheduledRestartTime == "" {
		http.Error(w, "scheduled_restart_time is required when scheduled_restart_mode is enable", http.StatusBadRequest)
		return
	}
	scheduledRestartDays, scheduledRestartDaysErr := normalizeScheduledRestartDays(req.ScheduledRestartDays)
	if scheduledRestartDaysErr != nil {
		http.Error(w, scheduledRestartDaysErr.Error(), http.StatusBadRequest)
		return
	}
	ffProfileID := strings.TrimSpace(req.FFmpegProfileID)
	if action == "update" && ffMode == "specific" {
		if ffProfileID == "" {
			http.Error(w, "ffmpeg_profile_id is required when ffmpeg_profile_mode is specific", http.StatusBadRequest)
			return
		}
		state, err := s.loadFFmpegProfilesState(r.Context())
		if err != nil {
			http.Error(w, "failed to load ffmpeg profiles", http.StatusInternalServerError)
			return
		}
		found := false
		for _, p := range state.Profiles {
			if strings.TrimSpace(p.ID) == ffProfileID {
				found = true
				break
			}
		}
		if !found {
			http.Error(w, "ffmpeg profile not found", http.StatusBadRequest)
			return
		}
	}

	findText := req.SourceReplaceFind
	hasReplace := findText != ""
	hasStripIndexM3U8 := req.SourceStripIndexM3U8
	deleteDNS := storage.NormalizeSourceDNS(req.SourceDeleteDNS)
	if strings.TrimSpace(req.SourceDeleteDNS) != "" && deleteDNS == "" {
		http.Error(w, "invalid source dns", http.StatusBadRequest)
		return
	}
	hasDeleteDNS := deleteDNS != ""
	hasSourceRewrite := hasReplace || hasStripIndexM3U8 || hasDeleteDNS
	targetLBID := req.TargetLBID
	targetLBRole := strings.ToLower(strings.TrimSpace(req.TargetLBRole))
	if targetLBRole == "" {
		targetLBRole = "backup"
	}
	if targetLBRole != "primary" && targetLBRole != "backup" {
		http.Error(w, "invalid target_lb_role", http.StatusBadRequest)
		return
	}
	sourceCloneMode := strings.ToLower(strings.TrimSpace(req.SourceCloneMode))
	if sourceCloneMode == "" {
		sourceCloneMode = "nochange"
	}
	if sourceCloneMode != "nochange" &&
		sourceCloneMode != "append_template" &&
		sourceCloneMode != "replace_template" &&
		sourceCloneMode != "append_primary_lb_template" &&
		sourceCloneMode != "replace_primary_lb_template" {
		http.Error(w, "invalid source_clone_mode", http.StatusBadRequest)
		return
	}
	sourceTemplateURL := strings.TrimSpace(req.SourceTemplateURL)
	sourceTemplateType := strings.ToLower(strings.TrimSpace(req.SourceTemplateType))
	if sourceTemplateType == "" {
		sourceTemplateType = "http"
	}
	if sourceTemplateType != "http" && sourceTemplateType != "https" && sourceTemplateType != "udp" && sourceTemplateType != "rtmp" && sourceTemplateType != "rtp" && sourceTemplateType != "ts" {
		http.Error(w, "invalid source_template_type", http.StatusBadRequest)
		return
	}
	if (sourceCloneMode == "append_primary_lb_template" || sourceCloneMode == "replace_primary_lb_template") && sourceTemplateURL == "" {
		sourceTemplateURL = "https://{lb_host}/cluster-live/{stream_id}/index.m3u8?internal_token={internal_token}"
	}
	if sourceCloneMode != "nochange" {
		if sourceTemplateURL == "" {
			http.Error(w, "source_template_url is required when source_clone_mode is set", http.StatusBadRequest)
			return
		}
		if !strings.Contains(sourceTemplateURL, "{stream_id}") {
			http.Error(w, "source_template_url must include {stream_id}", http.StatusBadRequest)
			return
		}
	}
	sourceLBID := req.SourceLBID
	destinationLBID := req.DestinationLBID
	destinationLBRole := strings.ToLower(strings.TrimSpace(req.DestinationLBRole))
	if destinationLBRole == "" {
		destinationLBRole = "backup"
	}
	if destinationLBRole != "primary" && destinationLBRole != "backup" {
		http.Error(w, "invalid destination_lb_role", http.StatusBadRequest)
		return
	}
	needsLBValidation := targetLBID > 0 || sourceLBID > 0 || destinationLBID > 0
	validLBIDs := map[int64]bool{}
	if needsLBValidation {
		lbNodes, lbErr := s.repo.ListLBNodes(r.Context())
		if lbErr != nil {
			http.Error(w, "failed to list lb nodes", http.StatusInternalServerError)
			return
		}
		for _, n := range lbNodes {
			if n.ID > 0 {
				validLBIDs[n.ID] = true
			}
		}
	}
	if targetLBID > 0 && !validLBIDs[targetLBID] {
		http.Error(w, "target lb node not found", http.StatusBadRequest)
		return
	}
	if sourceLBID > 0 && !validLBIDs[sourceLBID] {
		http.Error(w, "source lb node not found", http.StatusBadRequest)
		return
	}
	if destinationLBID > 0 && !validLBIDs[destinationLBID] {
		http.Error(w, "destination lb node not found", http.StatusBadRequest)
		return
	}
	if action == "lb_reassign" {
		if sourceLBID <= 0 {
			http.Error(w, "source_lb_id is required for lb_reassign", http.StatusBadRequest)
			return
		}
		if destinationLBID > 0 && destinationLBID == sourceLBID {
			http.Error(w, "destination_lb_id must be different from source_lb_id", http.StatusBadRequest)
			return
		}
	}
	if action == "update" &&
		ffMode == "nochange" &&
		deliveryModeRaw == "nochange" &&
		onDemandMode == "nochange" &&
		onDemandIdleTimeoutMode == "nochange" &&
		probeTimeoutMode == "nochange" &&
		readTimeoutMode == "nochange" &&
		useCacheMode == "nochange" &&
		restartOnFailMode == "nochange" &&
		scheduledRestartMode == "nochange" &&
		!hasSourceRewrite &&
		targetLBID <= 0 &&
		sourceCloneMode == "nochange" {
		http.Error(w, "nothing to update", http.StatusBadRequest)
		return
	}

	type bulkErr struct {
		StreamID int64  `json:"stream_id"`
		Error    string `json:"error"`
	}
	resp := struct {
		Status          string    `json:"status"`
		Matched         int       `json:"matched"`
		Deleted         int       `json:"deleted"`
		DeletedOrphaned int       `json:"deleted_orphaned"`
		UpdatedSettings int       `json:"updated_settings"`
		UpdatedSources  int       `json:"updated_sources"`
		UpdatedNodes    int       `json:"updated_nodes"`
		Errors          []bulkErr `json:"errors"`
	}{
		Status:  "ok",
		Matched: len(targetIDs),
		Errors:  []bulkErr{},
	}

	for _, streamID := range targetIDs {
		if action == "delete" {
			if err := s.repo.DeleteStream(r.Context(), streamID); err != nil {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: err.Error()})
				continue
			}
			resp.Deleted++
			continue
		}
		if action == "lb_reassign" {
			nodes, err := s.repo.ListStreamNodes(r.Context(), streamID)
			if err != nil {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to load stream nodes"})
				continue
			}
			nextNodes := make([]storage.StreamNode, 0, len(nodes)+1)
			for _, n := range nodes {
				if n.NodeID == sourceLBID {
					continue
				}
				nextNodes = append(nextNodes, n)
			}
			if destinationLBID > 0 {
				foundDest := false
				for i := range nextNodes {
					if nextNodes[i].NodeID == destinationLBID {
						nextNodes[i].IsEnabled = true
						nextNodes[i].Role = destinationLBRole
						foundDest = true
						break
					}
				}
				if !foundDest {
					nextNodes = append(nextNodes, storage.StreamNode{
						NodeID:    destinationLBID,
						Role:      destinationLBRole,
						IsEnabled: true,
					})
				}
			}
			enabledCount := 0
			for _, n := range nextNodes {
				if n.IsEnabled {
					enabledCount++
				}
			}
			if enabledCount <= 0 {
				if err := s.repo.DeleteStream(r.Context(), streamID); err != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: err.Error()})
					continue
				}
				resp.Deleted++
				resp.DeletedOrphaned++
				continue
			}
			if err := s.repo.ReplaceStreamNodes(r.Context(), streamID, nextNodes); err != nil {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to update stream nodes"})
				continue
			}
			resp.UpdatedNodes++
			_, _ = s.reconcileStreamRuntime(r.Context(), streamID, false)
			continue
		}

		settingsTouched := false
		if ffMode != "nochange" || deliveryModeRaw != "nochange" || onDemandMode != "nochange" || onDemandIdleTimeoutMode != "nochange" || probeTimeoutMode != "nochange" || readTimeoutMode != "nochange" || useCacheMode != "nochange" || restartOnFailMode != "nochange" || scheduledRestartMode != "nochange" {
			settings, err := s.repo.GetStreamSettings(r.Context(), streamID)
			if err != nil {
				_ = s.repo.EnsureDefaultStreamSettings(r.Context(), streamID)
				settings, err = s.repo.GetStreamSettings(r.Context(), streamID)
			}
			if err != nil {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to load stream settings"})
				continue
			}
			switch ffMode {
			case "global":
				settings.FFmpegProfileID = ""
			case "specific":
				settings.FFmpegProfileID = ffProfileID
			}
			if deliveryModeRaw != "nochange" {
				settings.DeliveryMode = normalizeDeliveryMode(deliveryModeRaw)
			}
			if onDemandMode != "nochange" {
				settings.OnDemand = onDemandMode == "enable"
			}
			if onDemandIdleTimeoutMode != "nochange" {
				if onDemandIdleTimeoutMode == "default" {
					settings.OnDemandIdleTimeoutSec = 0
				} else {
					settings.OnDemandIdleTimeoutSec = req.OnDemandIdleTimeoutSec
				}
			}
			if probeTimeoutMode != "nochange" {
				if probeTimeoutMode == "default" {
					settings.ProbeTimeoutSec = 0
				} else {
					settings.ProbeTimeoutSec = req.ProbeTimeoutSec
				}
			}
			if readTimeoutMode != "nochange" {
				if readTimeoutMode == "default" {
					settings.ReadTimeoutSec = 0
				} else {
					settings.ReadTimeoutSec = req.ReadTimeoutSec
				}
			}
			if useCacheMode != "nochange" {
				settings.UseCache = useCacheMode == "enable"
			}
			if restartOnFailMode != "nochange" {
				settings.RestartOnFail = restartOnFailMode == "enable"
			}
			if scheduledRestartMode != "nochange" {
				if scheduledRestartMode == "enable" {
					settings.ScheduledRestartEnabled = true
					settings.ScheduledRestartTime = scheduledRestartTime
					settings.ScheduledRestartDays = scheduledRestartDays
				} else {
					settings.ScheduledRestartEnabled = false
					settings.ScheduledRestartTime = ""
					settings.ScheduledRestartDays = nil
				}
			}
			if err := s.repo.UpsertStreamSettings(r.Context(), settings); err != nil {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to update stream settings"})
				continue
			}
			resp.UpdatedSettings++
			settingsTouched = true
		}

		sourcesTouched := false
		if hasDeleteDNS {
			sources, err := s.repo.ListStreamSources(r.Context(), streamID)
			if err != nil {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to load stream sources"})
				continue
			}
			kept := make([]storage.StreamSource, 0, len(sources))
			removed := 0
			for _, src := range sources {
				if storage.SourceURLMatchesDNS(src.SourceURL, deleteDNS) {
					removed++
					continue
				}
				kept = append(kept, src)
			}
			if removed > 0 && len(kept) == 0 {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "stream would be left without a source"})
				continue
			}
			overrides, overrideErr := s.repo.ListStreamNodeSourceOverrides(r.Context(), streamID)
			if overrideErr != nil {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to load stream source overrides"})
				continue
			}
			removedOverrides := 0
			for _, override := range overrides {
				if !storage.SourceURLMatchesDNS(override.SourceURL, deleteDNS) {
					continue
				}
				if err := s.repo.DeleteStreamNodeSourceOverride(r.Context(), streamID, override.NodeID); err != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to delete stream source override"})
					removedOverrides = -1
					break
				}
				removedOverrides++
			}
			if removedOverrides < 0 {
				continue
			}
			if removed > 0 {
				for i := range kept {
					kept[i].Priority = i + 1
				}
				normalized, normErr := normalizeStreamSourcesPayload(kept)
				if normErr != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: normErr.Error()})
					continue
				}
				if err := s.repo.ReplaceStreamSources(r.Context(), streamID, normalized); err != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to update stream sources"})
					continue
				}
			}
			if removed > 0 || removedOverrides > 0 {
				resp.UpdatedSources++
				sourcesTouched = true
			}
		}
		if hasSourceRewrite && !hasDeleteDNS {
			sources, err := s.repo.ListStreamSources(r.Context(), streamID)
			if err != nil {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to load stream sources"})
				continue
			}
			changed := false
			for i := range sources {
				next := sources[i].SourceURL
				if hasStripIndexM3U8 {
					next = storage.StripIndexM3U8FromSourceURL(next)
				}
				if hasReplace {
					next = strings.ReplaceAll(next, req.SourceReplaceFind, req.SourceReplaceWith)
				}
				if next != sources[i].SourceURL {
					sources[i].SourceURL = next
					changed = true
				}
			}
			if changed {
				normalized, normErr := normalizeStreamSourcesPayload(sources)
				if normErr != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: normErr.Error()})
					continue
				}
				if len(normalized) == 0 {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "at least one source is required"})
					continue
				}
				if err := s.repo.ReplaceStreamSources(r.Context(), streamID, normalized); err != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to update stream sources"})
					continue
				}
				resp.UpdatedSources++
				sourcesTouched = true
			}
		}
		if sourceCloneMode != "nochange" {
			templateURL := sourceTemplateURL
			isPrimaryLBCloneMode := sourceCloneMode == "append_primary_lb_template" || sourceCloneMode == "replace_primary_lb_template"
			sourceLBNodeID := int64(0)
			if isPrimaryLBCloneMode && targetLBID <= 0 {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "target lb node is required for primary lb source clone mode"})
				continue
			}
			if isPrimaryLBCloneMode {
				// Safety guard: force internal relay template in primary-LB clone modes.
				// This avoids accidental legacy /live/user/pass templates that cause 401.
				templateLower := strings.ToLower(strings.TrimSpace(templateURL))
				if templateLower == "" || strings.Contains(templateLower, "/live/user/pass/") {
					templateURL = "https://{lb_host}/cluster-live/{stream_id}/index.m3u8?internal_token={internal_token}"
				}
				if strings.Contains(templateURL, "/cluster-live/") && !strings.Contains(templateURL, "{internal_token}") && !strings.Contains(strings.ToLower(templateURL), "internal_token=") {
					sep := "?"
					if strings.Contains(templateURL, "?") {
						sep = "&"
					}
					templateURL += sep + "internal_token={internal_token}"
				}
			}
			if isPrimaryLBCloneMode {
				streamNodes, err := s.repo.ListStreamNodes(r.Context(), streamID)
				if err != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to resolve primary lb node"})
					continue
				}
				for _, n := range streamNodes {
					if n.IsEnabled && n.NodeID != targetLBID && strings.EqualFold(strings.TrimSpace(n.Role), "primary") {
						sourceLBNodeID = n.NodeID
						break
					}
				}
				if sourceLBNodeID <= 0 {
					for _, n := range streamNodes {
						if n.IsEnabled && n.NodeID != targetLBID {
							sourceLBNodeID = n.NodeID
							break
						}
					}
				}
				if sourceLBNodeID <= 0 {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "no enabled source lb found (different from target lb)"})
					continue
				}
				sourceLBNode, err := s.repo.GetLBNodeByID(r.Context(), sourceLBNodeID)
				if err != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to load source primary lb node"})
					continue
				}
				sourceLBMeta := parseServerMetadata(sourceLBNode.Metadata)
				sourceLBHost := strings.TrimSpace(strings.ToLower(sourceLBMeta.PublicDomain))
				if sourceLBHost == "" {
					sourceLBHost = strings.TrimSpace(strings.ToLower(sourceLBNode.PublicIP))
				}
				if sourceLBHost == "" {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "source primary lb has no public domain/ip configured"})
					continue
				}
				if strings.HasPrefix(templateURL, "/") {
					templateURL = "https://{lb_host}" + templateURL
				}
				if strings.Contains(templateURL, "{lb_host}") {
					templateURL = strings.ReplaceAll(templateURL, "{lb_host}", sourceLBHost)
				}
			}
			templateURL = strings.ReplaceAll(templateURL, "{stream_id}", strconv.FormatInt(streamID, 10))
			templateURL = strings.ReplaceAll(templateURL, "{id}", strconv.FormatInt(streamID, 10))
			templateURL = strings.ReplaceAll(templateURL, "{stream_name_slug}", normalizeSlug(fmt.Sprintf("stream-%d", streamID)))
			templateURL = strings.ReplaceAll(templateURL, "{internal_token}", neturl.QueryEscape(strings.TrimSpace(s.cfg.InternalAPIToken)))
			if isPrimaryLBCloneMode && sourceLBNodeID > 0 {
				templateURL = addSourceLBIDMarker(templateURL, sourceLBNodeID)
			}
			templateURL = strings.TrimSpace(templateURL)
			if templateURL == "" {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "resolved source template URL is empty"})
				continue
			}
			if isPrimaryLBCloneMode {
				if err := s.repo.UpsertStreamNodeSourceOverride(r.Context(), streamID, targetLBID, templateURL, sourceTemplateType, true); err != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to save lb-specific source override"})
					continue
				}
				resp.UpdatedSources++
				sourcesTouched = true
			} else if sourceCloneMode == "append_template" {
				if err := s.repo.UpsertStreamSource(r.Context(), streamID, templateURL, sourceTemplateType); err != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to append template source"})
					continue
				}
				resp.UpdatedSources++
				sourcesTouched = true
			} else {
				normalized, normErr := normalizeStreamSourcesPayload([]storage.StreamSource{
					{
						SourceURL:  templateURL,
						Priority:   1,
						IsActive:   true,
						SourceType: sourceTemplateType,
					},
				})
				if normErr != nil || len(normalized) == 0 {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "invalid template source"})
					continue
				}
				if err := s.repo.ReplaceStreamSources(r.Context(), streamID, normalized); err != nil {
					resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to replace sources with template"})
					continue
				}
				resp.UpdatedSources++
				sourcesTouched = true
			}
		}
		nodesTouched := false
		if targetLBID > 0 {
			nodes, err := s.repo.ListStreamNodes(r.Context(), streamID)
			if err != nil {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to load stream nodes"})
				continue
			}
			found := false
			for i := range nodes {
				if nodes[i].NodeID == targetLBID {
					nodes[i].IsEnabled = true
					nodes[i].Role = targetLBRole
					found = true
					break
				}
			}
			if !found {
				nodes = append(nodes, storage.StreamNode{
					NodeID:    targetLBID,
					Role:      targetLBRole,
					IsEnabled: true,
				})
			}
			if err := s.repo.ReplaceStreamNodes(r.Context(), streamID, nodes); err != nil {
				resp.Errors = append(resp.Errors, bulkErr{StreamID: streamID, Error: "failed to update stream nodes"})
				continue
			}
			resp.UpdatedNodes++
			nodesTouched = true
		}

		if settingsTouched || sourcesTouched || nodesTouched {
			_, _ = s.reconcileStreamRuntime(r.Context(), streamID, false)
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAdminStreamsReorder(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		StreamIDs []int64 `json:"stream_ids"`
		BouquetID int64   `json:"bouquet_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	orderedIDs := make([]int64, 0, len(req.StreamIDs))
	seen := map[int64]bool{}
	for _, id := range req.StreamIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		orderedIDs = append(orderedIDs, id)
	}
	if len(orderedIDs) == 0 {
		http.Error(w, "stream_ids is required", http.StatusBadRequest)
		return
	}
	if req.BouquetID > 0 {
		if _, err := s.repo.GetBouquetByID(r.Context(), req.BouquetID); err != nil {
			http.Error(w, "invalid bouquet_id", http.StatusBadRequest)
			return
		}
		updated, err := s.repo.ApplyBouquetStreamOrder(r.Context(), req.BouquetID, orderedIDs)
		if err != nil {
			http.Error(w, "failed to reorder streams", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"updated": updated,
		})
		return
	}
	if err := s.repo.ReorderStreams(r.Context(), orderedIDs); err != nil {
		http.Error(w, "failed to reorder streams", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"updated": len(orderedIDs),
	})
}

func (s *Server) handleAdminBouquetsReorder(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BouquetIDs []int64 `json:"bouquet_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	orderedIDs := make([]int64, 0, len(req.BouquetIDs))
	seen := map[int64]bool{}
	for _, id := range req.BouquetIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		orderedIDs = append(orderedIDs, id)
	}
	if len(orderedIDs) == 0 {
		http.Error(w, "bouquet_ids is required", http.StatusBadRequest)
		return
	}
	if err := s.repo.ReorderBouquets(r.Context(), orderedIDs); err != nil {
		http.Error(w, "failed to reorder bouquets", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"updated": len(orderedIDs),
	})
}

func (s *Server) handleStreamByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	path := strings.TrimSpace(r.URL.Path)
	if strings.HasSuffix(path, "/restart") {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !isAdmin(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		idRaw := strings.TrimSuffix(path, "/restart")
		streamID, err := extractID(idRaw, "/api/streams/")
		if err != nil {
			http.Error(w, "invalid stream id", http.StatusBadRequest)
			return
		}
		rotated, rotateErr := s.rotateStreamSourceOnManualRestart(r.Context(), streamID)
		if rotateErr != nil {
			log.Printf("warning: failed to rotate stream source on manual restart stream_id=%d err=%v", streamID, rotateErr)
		}
		decision, err := s.reconcileStreamRuntime(r.Context(), streamID, true)
		if err != nil {
			http.Error(w, "failed to restart stream", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":    "ok",
			"stream_id": streamID,
			"running":   decision.Running,
			"reason":    decision.Reason,
			"rotated":   rotated,
		})
		return
	}
	if strings.HasSuffix(path, "/viewers") {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		idRaw := strings.TrimSuffix(path, "/viewers")
		streamID, err := extractID(idRaw, "/api/streams/")
		if err != nil {
			http.Error(w, "invalid stream id", http.StatusBadRequest)
			return
		}
		lines, err := s.repo.ListLines(r.Context(), nil, 0)
		if err != nil {
			log.Printf("failed to list lines: %v", err)
			http.Error(w, "failed to list lines", http.StatusInternalServerError)
			return
		}
		if user.Role != RoleAdmin {
			allowed := map[int64]bool{user.ID: true}
			if user.Role == RoleReseller {
				subIDs, _ := s.repo.ListSubresellerIDsByOwner(r.Context(), user.ID)
				for _, sid := range subIDs {
					allowed[sid] = true
				}
			}
			filtered := make([]storage.Line, 0, len(lines))
			for _, ln := range lines {
				if allowed[ln.OwnerResellerID] {
					filtered = append(filtered, ln)
				}
			}
			lines = filtered
		}
		lineIDs := make([]int64, 0, len(lines))
		for _, line := range lines {
			if line.ID > 0 {
				lineIDs = append(lineIDs, line.ID)
			}
		}
		if len(lineIDs) > 0 {
			if counts, err := s.fetchSessionCounts(r.Context(), lineIDs); err == nil {
				for i := range lines {
					lines[i].ActiveSessions = counts[lines[i].ID]
				}
			}
		}
		for i := range lines {
			if lines[i].ActiveSessions < 0 {
				lines[i].ActiveSessions = 0
			}
		}

		items := make([]map[string]any, 0)
		for _, ln := range lines {
			if ln.ActiveSessions <= 0 {
				continue
			}
			lastCh := strings.TrimSpace(ln.LastChannel)
			chID, convErr := strconv.ParseInt(lastCh, 10, 64)
			if convErr != nil || chID != streamID {
				continue
			}
			ipCounts := map[string]int{}
			ip := normalizeDisplayIP(ln.LastIP)
			if ip == "" {
				ip = normalizeDisplayIP(ln.FirstIP)
			}
			if ip != "" {
				ipCounts[ip] = 1
			}
			if len(ipCounts) == 0 {
				asn := int64(0)
				if ln.FirstASN != nil {
					asn = *ln.FirstASN
				}
				items = append(items, map[string]any{
					"line_id":         ln.ID,
					"username":        ln.Username,
					"ip":              "",
					"isp":             strings.TrimSpace(ln.FirstISP),
					"asn":             asn,
					"active_sessions": ln.ActiveSessions,
				})
				continue
			}
			for _, entry := range sortIPCountPairs(ipCounts) {
				geo := s.lookupGeoIPInfo(entry.IP)
				asn := geo.ASN
				if asn == 0 && ln.FirstASN != nil {
					asn = *ln.FirstASN
				}
				isp := strings.TrimSpace(geo.ISP)
				if isp == "" {
					isp = strings.TrimSpace(ln.FirstISP)
				}
				items = append(items, map[string]any{
					"line_id":         ln.ID,
					"username":        ln.Username,
					"ip":              entry.IP,
					"isp":             isp,
					"asn":             asn,
					"active_sessions": entry.Count,
				})
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"stream_id": streamID,
			"items":     items,
		})
		return
	}
	streamID, err := extractID(path, "/api/streams/")
	if err != nil {
		http.Error(w, "invalid stream id", http.StatusBadRequest)
		return
	}
	item, err := s.repo.GetStreamByID(r.Context(), streamID)
	if err != nil {
		http.Error(w, "stream not found", http.StatusNotFound)
		return
	}

	switch r.Method {
	case http.MethodGet:
		sources, _ := s.repo.ListStreamSources(r.Context(), streamID)
		settings, settingsErr := s.repo.GetStreamSettings(r.Context(), streamID)
		if settingsErr != nil {
			_ = s.repo.EnsureDefaultStreamSettings(r.Context(), streamID)
			settings, _ = s.repo.GetStreamSettings(r.Context(), streamID)
		}
		nodes, _ := s.repo.ListStreamNodes(r.Context(), streamID)
		nodeRoleByID := map[int64]string{}
		for i := range nodes {
			if !strings.EqualFold(strings.TrimSpace(nodes[i].Role), "backup") {
				nodeRoleByID[nodes[i].NodeID] = strings.ToLower(strings.TrimSpace(nodes[i].Role))
				continue
			}
			override, hasOverride, ovErr := s.repo.GetActiveStreamNodeSourceOverride(r.Context(), streamID, nodes[i].NodeID)
			if ovErr != nil || !hasOverride {
				nodeRoleByID[nodes[i].NodeID] = strings.ToLower(strings.TrimSpace(nodes[i].Role))
				continue
			}
			overrideURL := s.resolveDynamicRelaySourceURL(r.Context(), strings.TrimSpace(override.SourceURL), streamID)
			if strings.Contains(strings.ToLower(overrideURL), "/cluster-live/") {
				// Keep internal storage role as "backup", but expose "cascade"
				// in stream editor so UI reflects the configured behavior.
				nodes[i].Role = "cascade"
			}
			nodeRoleByID[nodes[i].NodeID] = strings.ToLower(strings.TrimSpace(nodes[i].Role))
		}
		runtimeRows, _ := s.repo.ListStreamRuntime(r.Context(), streamID)
		for i := range runtimeRows {
			override, hasOverride, ovErr := s.repo.GetActiveStreamNodeSourceOverride(r.Context(), streamID, runtimeRows[i].NodeID)
			if ovErr != nil || !hasOverride {
				continue
			}
			overrideURL := s.resolveDynamicRelaySourceURL(r.Context(), strings.TrimSpace(override.SourceURL), streamID)
			if strings.Contains(strings.ToLower(overrideURL), "/cluster-live/") && !strings.Contains(overrideURL, "{lb_host}") {
				sourceLBNodeID := s.resolveSourceLBNodeForStream(r.Context(), streamID, runtimeRows[i].NodeID)
				if sourceLBHost := s.resolveLBRelayHostByID(r.Context(), sourceLBNodeID); sourceLBHost != "" {
					overrideURL = rewriteURLHost(overrideURL, sourceLBHost)
				}
			}
			if strings.TrimSpace(overrideURL) != "" {
				runtimeRows[i].CurrentSource = strings.TrimSpace(overrideURL)
			}
		}
		if viewersByStream, viewersErr := s.getActiveViewerCountsByStreamCached(r.Context()); viewersErr == nil {
			if viewers := viewersByStream[streamID]; viewers > 0 {
				appliedByServedBy := false
				servedByCounts := map[string]int{}
				lines, linesErr := s.repo.ListLines(r.Context(), nil, 0)
				if linesErr == nil && len(lines) > 0 {
					if user.Role != RoleAdmin {
						allowed := map[int64]bool{user.ID: true}
						if user.Role == RoleReseller {
							subIDs, _ := s.repo.ListSubresellerIDsByOwner(r.Context(), user.ID)
							for _, sid := range subIDs {
								allowed[sid] = true
							}
						}
						filtered := make([]storage.Line, 0, len(lines))
						for _, ln := range lines {
							if allowed[ln.OwnerResellerID] {
								filtered = append(filtered, ln)
							}
						}
						lines = filtered
					}
					lineIDs := make([]int64, 0, len(lines))
					for _, ln := range lines {
						if ln.ID > 0 {
							lineIDs = append(lineIDs, ln.ID)
						}
					}
					if counts, countsErr := s.fetchSessionCounts(r.Context(), lineIDs); countsErr == nil {
						for i := range lines {
							lines[i].ActiveSessions = counts[lines[i].ID]
						}
					}
					for _, ln := range lines {
						if ln.ActiveSessions <= 0 {
							continue
						}
						chID, convErr := strconv.ParseInt(strings.TrimSpace(ln.LastChannel), 10, 64)
						if convErr != nil || chID != streamID {
							continue
						}
						servedBy := strings.TrimSpace(strings.ToLower(ln.LastServedBy))
						if servedBy == "" {
							continue
						}
						servedByCounts[servedBy] += ln.ActiveSessions
					}
				}
				if len(servedByCounts) > 0 {
					assigned := 0
					for i := range runtimeRows {
						nodeName := strings.TrimSpace(strings.ToLower(runtimeRows[i].NodeName))
						count := servedByCounts[nodeName]
						runtimeRows[i].ViewerCount = count
						if count > 0 {
							assigned += count
							if strings.TrimSpace(runtimeRows[i].RuntimeStatus) == "" || strings.EqualFold(runtimeRows[i].RuntimeStatus, "offline") {
								runtimeRows[i].RuntimeStatus = "running"
							}
							runtimeRows[i].IsRunning = true
						}
					}
					appliedByServedBy = assigned > 0
				}
				if !appliedByServedBy {
					targetIdx := -1
					for i := range runtimeRows {
						if strings.EqualFold(strings.TrimSpace(nodeRoleByID[runtimeRows[i].NodeID]), "primary") {
							targetIdx = i
							break
						}
					}
					if targetIdx < 0 {
						for i := range runtimeRows {
							if strings.EqualFold(strings.TrimSpace(nodeRoleByID[runtimeRows[i].NodeID]), "cascade") {
								continue
							}
							targetIdx = i
							break
						}
					}
					if targetIdx < 0 && len(runtimeRows) > 0 {
						targetIdx = 0
					}
					for i := range runtimeRows {
						// Do not duplicate stream viewers on all LB rows.
						// Keep cascade rows at zero and pin aggregate viewers to one target row.
						if i == targetIdx {
							if viewers > runtimeRows[i].ViewerCount {
								runtimeRows[i].ViewerCount = viewers
							}
							if strings.TrimSpace(runtimeRows[i].RuntimeStatus) == "" || strings.EqualFold(runtimeRows[i].RuntimeStatus, "offline") {
								runtimeRows[i].RuntimeStatus = "running"
							}
							runtimeRows[i].IsRunning = true
							continue
						}
						if strings.EqualFold(strings.TrimSpace(nodeRoleByID[runtimeRows[i].NodeID]), "cascade") {
							runtimeRows[i].ViewerCount = 0
						}
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"stream":   item,
			"sources":  sources,
			"settings": settings,
			"nodes":    nodes,
			"runtime":  runtimeRows,
		})
	case http.MethodPatch:
		if !isAdmin(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			Name       *string                 `json:"name"`
			StreamType *string                 `json:"stream_type"`
			BouquetID  *int64                  `json:"bouquet_id"`
			Status     *string                 `json:"status"`
			LogoURL    *string                 `json:"logo_url"`
			EPGID      *string                 `json:"epg_id"`
			Notes      *string                 `json:"notes"`
			Sources    *[]storage.StreamSource `json:"sources"`
			Settings   *storage.StreamSettings `json:"settings"`
			Nodes      *[]storage.StreamNode   `json:"nodes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		name := item.Name
		streamType := item.StreamType
		bouquetID := item.BouquetID
		status := item.Status
		logoURL := item.LogoURL
		epgID := item.EPGID
		notes := item.Notes
		if req.Name != nil {
			name = *req.Name
		}
		if req.StreamType != nil {
			streamType = *req.StreamType
		}
		if req.BouquetID != nil {
			bouquetID = *req.BouquetID
		}
		if req.Status != nil {
			status = *req.Status
		}
		if req.LogoURL != nil {
			logoURL = *req.LogoURL
		}
		if req.EPGID != nil {
			epgID = *req.EPGID
		}
		if req.Notes != nil {
			notes = stampNewSeriesEpisodes(item.Notes, *req.Notes, time.Now().UTC())
		}
		normalized, normErr := normalizeStreamPayload(name, streamType, bouquetID, status, logoURL, epgID, notes)
		if normErr != nil {
			http.Error(w, normErr.Error(), http.StatusBadRequest)
			return
		}
		if _, err := s.repo.GetBouquetByID(r.Context(), normalized.BouquetID); err != nil {
			http.Error(w, "invalid bouquet_id", http.StatusBadRequest)
			return
		}
		normalized.ID = streamID
		if err := s.repo.UpdateStream(r.Context(), normalized); err != nil {
			http.Error(w, "failed to update stream", http.StatusInternalServerError)
			return
		}
		if req.Sources != nil {
			sources, err := normalizeStreamSourcesPayload(*req.Sources)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if len(sources) == 0 {
				http.Error(w, "at least one source is required", http.StatusBadRequest)
				return
			}
			if err := s.repo.ReplaceStreamSources(r.Context(), streamID, sources); err != nil {
				http.Error(w, "failed to update stream sources", http.StatusInternalServerError)
				return
			}
		}
		if req.Settings != nil {
			settings, err := normalizeStreamSettingsPayload(*req.Settings, streamID)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := s.repo.UpsertStreamSettings(r.Context(), settings); err != nil {
				http.Error(w, "failed to update stream settings", http.StatusInternalServerError)
				return
			}
		}
		if req.Nodes != nil {
			cascadeTargetLBIDs := map[int64]bool{}
			for _, rawNode := range *req.Nodes {
				if rawNode.NodeID <= 0 {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(rawNode.Role), "cascade") && rawNode.IsEnabled {
					cascadeTargetLBIDs[rawNode.NodeID] = true
				}
			}
			nodes, err := normalizeStreamNodesPayload(*req.Nodes)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := validateStreamNodeIDs(r.Context(), s.repo, nodes); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := s.repo.ReplaceStreamNodes(r.Context(), streamID, nodes); err != nil {
				http.Error(w, "failed to update stream nodes", http.StatusInternalServerError)
				return
			}
			for targetLBID := range cascadeTargetLBIDs {
				sourceLBNodeID := s.resolveSourceLBNodeForStream(r.Context(), streamID, targetLBID)
				if sourceLBNodeID <= 0 {
					continue
				}
				templateURL := "https://{lb_host}/cluster-live/{stream_id}/index.m3u8?internal_token={internal_token}"
				templateURL = strings.ReplaceAll(templateURL, "{stream_id}", strconv.FormatInt(streamID, 10))
				templateURL = strings.ReplaceAll(templateURL, "{id}", strconv.FormatInt(streamID, 10))
				templateURL = strings.ReplaceAll(templateURL, "{stream_name_slug}", normalizeSlug(fmt.Sprintf("stream-%d", streamID)))
				templateURL = strings.ReplaceAll(templateURL, "{internal_token}", neturl.QueryEscape(strings.TrimSpace(s.cfg.InternalAPIToken)))
				if sourceLBHost := s.resolveLBRelayHostByID(r.Context(), sourceLBNodeID); sourceLBHost != "" {
					templateURL = strings.ReplaceAll(templateURL, "{lb_host}", sourceLBHost)
				}
				templateURL = addSourceLBIDMarker(strings.TrimSpace(templateURL), sourceLBNodeID)
				if strings.TrimSpace(templateURL) == "" {
					continue
				}
				_ = s.repo.UpsertStreamNodeSourceOverride(r.Context(), streamID, targetLBID, templateURL, "https", true)
			}
		}
		if _, err := s.reconcileStreamRuntime(r.Context(), streamID, false); err != nil {
			http.Error(w, "failed to refresh stream runtime", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	case http.MethodDelete:
		if !isAdmin(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if err := s.repo.DeleteStream(r.Context(), streamID); err != nil {
			http.Error(w, "failed to delete stream", http.StatusInternalServerError)
			return
		}
		s.cleanupEmptySeriesBouquet(r.Context(), item.BouquetID)
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) cleanupEmptySeriesBouquet(ctx context.Context, bouquetID int64) {
	if bouquetID <= 0 {
		return
	}
	bouquet, err := s.repo.GetBouquetByID(ctx, bouquetID)
	if err != nil {
		return
	}
	if normalizeContentType(bouquet.ContentType) != "series" {
		return
	}
	streams, err := s.repo.ListStreams(ctx, true)
	if err != nil {
		log.Printf("warning: failed to check series bouquet usage bouquet_id=%d err=%v", bouquetID, err)
		return
	}
	for _, stream := range streams {
		if stream.BouquetID == bouquetID {
			return
		}
	}
	if err := s.repo.DeleteBouquet(ctx, bouquetID); err != nil {
		log.Printf("warning: failed to delete empty series bouquet bouquet_id=%d err=%v", bouquetID, err)
	}
}

func (s *Server) handleLines(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	switch r.Method {
	case http.MethodGet:
		includeConnectionSlots := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("include_connection_slots")), "1")
		limit := 200
		if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
			if strings.EqualFold(raw, "all") {
				limit = 0
			} else if v, parseErr := strconv.Atoi(raw); parseErr == nil {
				limit = v
			}
		}
		lines, err := s.repo.ListLines(r.Context(), nil, limit)
		if err != nil {
			log.Printf("failed to list lines: %v", err)
			http.Error(w, "failed to list lines", http.StatusInternalServerError)
			return
		}
		if user.Role != RoleAdmin {
			allowed := map[int64]bool{user.ID: true}
			if user.Role == RoleReseller {
				subIDs, _ := s.repo.ListSubresellerIDsByOwner(r.Context(), user.ID)
				for _, sid := range subIDs {
					allowed[sid] = true
				}
			}
			filtered := make([]storage.Line, 0, len(lines))
			for _, ln := range lines {
				if allowed[ln.OwnerResellerID] {
					filtered = append(filtered, ln)
				}
			}
			lines = filtered
		}
		lineIDs := make([]int64, 0, len(lines))
		for _, line := range lines {
			if line.ID > 0 {
				lineIDs = append(lineIDs, line.ID)
			}
		}
		if len(lineIDs) > 0 {
			if counts, err := s.fetchSessionCounts(r.Context(), lineIDs); err == nil {
				for i := range lines {
					lines[i].ActiveSessions = counts[lines[i].ID]
					lines[i].ActiveSlotCount = lines[i].ActiveSessions
				}
			}
		}
		slotsByLine := map[int64][]sessionmanager.ConnectionSlot{}
		if len(lineIDs) > 0 {
			if slots, err := s.fetchSessionSlots(r.Context(), lineIDs); err == nil {
				slotsByLine = slots
				for i := range lines {
					slotRows := slotsByLine[lines[i].ID]
					if len(slotRows) == 0 {
						continue
					}
					var latest sessionmanager.ConnectionSlot
					hasLatest := false
					streamLastSeen := map[string]int64{}
					for _, slot := range slotRows {
						streamID := strings.TrimSpace(slot.StreamID)
						if streamID == "" {
							continue
						}
						if !hasLatest || slot.LastSeenUnixMs > latest.LastSeenUnixMs {
							latest = slot
							hasLatest = true
						}
						if prev, ok := streamLastSeen[streamID]; !ok || slot.LastSeenUnixMs > prev {
							streamLastSeen[streamID] = slot.LastSeenUnixMs
						}
					}
					if hasLatest {
						lines[i].LastChannel = strings.TrimSpace(latest.StreamID)
					}
					if len(streamLastSeen) > 0 {
						type streamRow struct {
							ID       string
							LastSeen int64
						}
						streamRows := make([]streamRow, 0, len(streamLastSeen))
						for streamID, lastSeen := range streamLastSeen {
							streamRows = append(streamRows, streamRow{ID: streamID, LastSeen: lastSeen})
						}
						sort.SliceStable(streamRows, func(a, b int) bool {
							if streamRows[a].LastSeen == streamRows[b].LastSeen {
								return streamRows[a].ID < streamRows[b].ID
							}
							return streamRows[a].LastSeen > streamRows[b].LastSeen
						})
						lines[i].ActiveChannels = make([]string, 0, len(streamRows))
						for _, row := range streamRows {
							if strings.TrimSpace(row.ID) != "" {
								lines[i].ActiveChannels = append(lines[i].ActiveChannels, strings.TrimSpace(row.ID))
							}
						}
					}
				}
			}
		}
		if presenceByLine, ok := s.fetchUserMonitorSnapshot(); ok {
			for i := range lines {
				presence, exists := presenceByLine[lines[i].ID]
				if !exists {
					continue
				}
				if presence.ActiveCount >= 0 {
					// Use monitor telemetry as additive signal only; never downgrade
					// active session counts coming from LB/session manager.
					if presence.ActiveCount > lines[i].ActiveSessions {
						lines[i].ActiveSessions = presence.ActiveCount
						lines[i].ActiveSlotCount = presence.ActiveCount
					}
				}
				if presence.CurrentStreamID > 0 && strings.TrimSpace(lines[i].LastChannel) == "" {
					lines[i].LastChannel = strconv.FormatInt(presence.CurrentStreamID, 10)
				}
			}
		}
		for i := range lines {
			if lines[i].ActiveSessions < 0 {
				lines[i].ActiveSessions = 0
			}
			if lines[i].ActiveSlotCount < 0 {
				lines[i].ActiveSlotCount = 0
			}
		}
		lbNodesForDisplay, _ := s.repo.ListLBNodes(r.Context())
		if includeConnectionSlots && len(lineIDs) > 0 {
			for i := range lines {
				slotRows := slotsByLine[lines[i].ID]
				if len(slotRows) == 0 {
					continue
				}
				lines[i].ConnectionSlots = make([]storage.LineConnectionSlot, 0, len(slotRows))
				for _, slot := range slotRows {
					lines[i].ConnectionSlots = append(lines[i].ConnectionSlots, storage.LineConnectionSlot{
						SessionID:      strings.TrimSpace(slot.SessionID),
						StreamID:       strings.TrimSpace(slot.StreamID),
						ClientIP:       normalizeDisplayIP(slot.ClientIP),
						UserAgent:      strings.TrimSpace(slot.UserAgent),
						ServedByLB:     s.displayNameForServedByLB(lbNodesForDisplay, slot.LBID),
						State:          strings.TrimSpace(slot.State),
						LastSeenUnixMs: slot.LastSeenUnixMs,
					})
				}
			}
		}
		for i := range lines {
			slotRows := slotsByLine[lines[i].ID]
			if len(slotRows) == 0 {
				continue
			}
			var latest sessionmanager.ConnectionSlot
			hasLatest := false
			for _, slot := range slotRows {
				if strings.TrimSpace(slot.LBID) == "" {
					continue
				}
				if !hasLatest || slot.LastSeenUnixMs > latest.LastSeenUnixMs {
					latest = slot
					hasLatest = true
				}
			}
			if !hasLatest {
				continue
			}
			if name := s.displayNameForServedByLB(lbNodesForDisplay, latest.LBID); name != "" {
				lines[i].LastServedBy = name
			}
		}
		streamNameCache := map[int64]string{}
		for i := range lines {
			lines[i].FirstIP = normalizeDisplayIP(lines[i].FirstIP)
			lines[i].LastIP = normalizeDisplayIP(lines[i].LastIP)
			lines[i].FirstISP = strings.TrimSpace(lines[i].FirstISP)
			currentGeoIP := lines[i].LastIP
			if currentGeoIP == "" {
				currentGeoIP = lines[i].FirstIP
			}
			if lines[i].ActiveSessions > 0 {
				slotRows := slotsByLine[lines[i].ID]
				if len(slotRows) > 0 {
					type activeNetRow struct {
						IP       string
						ISP      string
						LastSeen int64
					}
					byIP := map[string]activeNetRow{}
					for _, slot := range slotRows {
						ip := normalizeDisplayIP(slot.ClientIP)
						if ip == "" {
							continue
						}
						isp := strings.TrimSpace(s.lookupGeoIPInfo(ip).ISP)
						if isp == "" {
							isp = lines[i].FirstISP
						}
						row := activeNetRow{IP: ip, ISP: isp, LastSeen: slot.LastSeenUnixMs}
						if prev, ok := byIP[ip]; !ok || row.LastSeen > prev.LastSeen {
							byIP[ip] = row
						}
					}
					if len(byIP) > 0 {
						rows := make([]activeNetRow, 0, len(byIP))
						for _, row := range byIP {
							rows = append(rows, row)
						}
						sort.SliceStable(rows, func(a, b int) bool {
							if rows[a].LastSeen == rows[b].LastSeen {
								return rows[a].IP < rows[b].IP
							}
							return rows[a].LastSeen > rows[b].LastSeen
						})
						for _, row := range rows {
							lines[i].ActiveIPs = append(lines[i].ActiveIPs, row.IP)
							lines[i].ActiveISPs = append(lines[i].ActiveISPs, row.ISP)
						}
						currentGeoIP = rows[0].IP
					}
				}
				if len(lines[i].ActiveIPs) == 0 {
					fallbackIP := lines[i].LastIP
					if fallbackIP == "" {
						fallbackIP = lines[i].FirstIP
					}
					if fallbackIP != "" {
						lines[i].ActiveIPs = append(lines[i].ActiveIPs, fallbackIP)
						isp := strings.TrimSpace(s.lookupGeoIPInfo(fallbackIP).ISP)
						if isp == "" {
							isp = lines[i].FirstISP
						}
						lines[i].ActiveISPs = append(lines[i].ActiveISPs, isp)
						currentGeoIP = fallbackIP
					}
				}
			}
			if currentGeoIP != "" {
				geo := s.lookupGeoIPInfo(currentGeoIP)
				if country := strings.TrimSpace(strings.ToUpper(geo.Country)); country != "" {
					lines[i].FirstCountry = country
				}
				if city := strings.TrimSpace(geo.City); city != "" {
					lines[i].FirstCity = city
				}
			}
			resolveStreamName := func(raw string) string {
				raw = strings.TrimSpace(raw)
				if raw == "" {
					return ""
				}
				streamID, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || streamID <= 0 {
					return raw
				}
				name, ok := streamNameCache[streamID]
				if !ok {
					if baseSeriesID, seasonNo, episodeNo, isVirtualEpisode := parseSeriesEpisodeVirtualID(streamID); isVirtualEpisode {
						baseName, hasBaseName := streamNameCache[baseSeriesID]
						if !hasBaseName {
							stream, streamErr := s.repo.GetStreamByID(r.Context(), baseSeriesID)
							if streamErr == nil {
								baseName = strings.TrimSpace(stream.Name)
							}
							streamNameCache[baseSeriesID] = baseName
						}
						if baseName != "" {
							name = fmt.Sprintf("%s S%02dE%02d", baseName, seasonNo, episodeNo)
						} else {
							name = fmt.Sprintf("Series S%02dE%02d", seasonNo, episodeNo)
						}
						streamNameCache[streamID] = name
					} else {
						stream, streamErr := s.repo.GetStreamByID(r.Context(), streamID)
						if streamErr != nil {
							streamNameCache[streamID] = ""
							return ""
						}
						name = strings.TrimSpace(stream.Name)
						streamNameCache[streamID] = name
					}
				}
				return strings.TrimSpace(name)
			}

			if resolved := resolveStreamName(lines[i].LastChannel); resolved != "" {
				lines[i].LastChannel = resolved
			}
			if len(lines[i].ActiveChannels) > 0 {
				seen := map[string]struct{}{}
				resolved := make([]string, 0, len(lines[i].ActiveChannels))
				for _, raw := range lines[i].ActiveChannels {
					name := resolveStreamName(raw)
					if name == "" {
						continue
					}
					if _, ok := seen[name]; ok {
						continue
					}
					seen[name] = struct{}{}
					resolved = append(resolved, name)
				}
				lines[i].ActiveChannels = resolved
			}
			for j := range lines[i].ConnectionSlots {
				if name := resolveStreamName(lines[i].ConnectionSlots[j].StreamID); name != "" {
					lines[i].ConnectionSlots[j].StreamID = name
				}
			}
		}
		mainCfg := s.readMainSettingsSnapshot()
		defaultStreamDNS := strings.TrimSpace(mainCfg.PublicDomain)
		if defaultStreamDNS == "" {
			defaultStreamDNS = strings.TrimSpace(s.cfg.PublicDomain)
		}
		mainUIDNS := strings.TrimSpace(mainCfg.MainUIDNS)
		if mainUIDNS == "" {
			if secret, err := s.repo.GetRuntimeSecret(r.Context(), "main_ui_dns"); err == nil {
				mainUIDNS = strings.TrimSpace(secret)
			}
		}
		for i := range lines {
			if strings.TrimSpace(lines[i].StreamDNSHost) == "" {
				ownerID := int64(lines[i].OwnerResellerID)
				if ownerID > 0 {
					if ownerHost := s.resolveOwnerAssignedStreamHost(r.Context(), ownerID, mainUIDNS); strings.TrimSpace(ownerHost) != "" {
						lines[i].StreamDNSHost = strings.TrimSpace(ownerHost)
						continue
					}
				}
				lines[i].StreamDNSHost = defaultStreamDNS
			}
		}
		response := map[string]any{
			"items": lines,
			"scope": map[string]any{
				"role":              user.Role,
				"owner_reseller_id": user.OwnerResellerID,
			},
			"default_stream_dns": defaultStreamDNS,
		}
		if canManageLines(user) {
			if dnsEntries, dnsErr := s.repo.ListDNSEntries(r.Context()); dnsErr == nil {
				streamDNSOptions := make([]map[string]any, 0)
				for _, entry := range dnsEntries {
					if entry.ProxyNodeID == nil || *entry.ProxyNodeID <= 0 {
						continue
					}
					if !strings.EqualFold(strings.TrimSpace(entry.State), "ACTIVE") {
						continue
					}
					host := strings.TrimSpace(entry.Hostname)
					if host == "" {
						continue
					}
					streamDNSOptions = append(streamDNSOptions, map[string]any{
						"id":            entry.ID,
						"hostname":      host,
						"proxy_node_id": *entry.ProxyNodeID,
						"proxy_name":    strings.TrimSpace(entry.ProxyNodeName),
					})
				}
				response["stream_dns_options"] = streamDNSOptions
			}
		}
		writeJSON(w, http.StatusOK, response)
	case http.MethodPost:
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			OwnerResellerID   int64      `json:"owner_reseller_id"`
			Username          string     `json:"username"`
			Password          string     `json:"password"`
			ExpiresAt         *time.Time `json:"expires_at"`
			MaxConnections    int        `json:"max_connections"`
			Test24h           bool       `json:"test_24h"`
			Demo              bool       `json:"demo"`
			PackageCode       string     `json:"package_code"`
			UnlimitedNoExpiry bool       `json:"unlimited_no_expiry"`
			BouquetIDs        []int64    `json:"bouquet_ids"`
			SuperMovies       *bool      `json:"super_movies"`
			SuperShows        *bool      `json:"super_shows"`
			PlaylistLockMode  string     `json:"playlist_lock_mode"`
			RestreamProfile   bool       `json:"restream_profile"`
			StreamDNSEntryID  *int64     `json:"stream_dns_entry_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.Username) == "" || strings.TrimSpace(req.Password) == "" {
			http.Error(w, "username and password are required", http.StatusBadRequest)
			return
		}
		if req.Test24h {
			t := time.Now().Add(24 * time.Hour)
			req.ExpiresAt = &t
		}
		if req.Demo {
			req.Test24h = true
			t := time.Now().Add(24 * time.Hour)
			req.ExpiresAt = &t
		}
		if req.ExpiresAt != nil && !isAllowedExpiry(*req.ExpiresAt) {
			http.Error(w, "expires_at must be in the future", http.StatusBadRequest)
			return
		}
		if req.RestreamProfile && user.Role != RoleAdmin {
			http.Error(w, "only admin can create restream profile lines", http.StatusForbidden)
			return
		}
		if req.UnlimitedNoExpiry && user.Role != RoleAdmin {
			http.Error(w, "only admin can create unlimited-expiry lines", http.StatusForbidden)
			return
		}
		if req.MaxConnections <= 0 {
			req.MaxConnections = 1
		}
		if user.Role != RoleAdmin && req.MaxConnections > MaxConnectionsNonAdmin {
			req.MaxConnections = MaxConnectionsNonAdmin
		}
		ownerID := resolveOwnerResellerID(user, req.OwnerResellerID)
		if user.Role == RoleReseller && ownerID != user.ID {
			targetOwner, ownerErr := s.repo.GetUserByID(r.Context(), ownerID)
			if ownerErr != nil || strings.ToUpper(strings.TrimSpace(targetOwner.Role)) != string(RoleSubreseller) || targetOwner.OwnerUserID != user.ID {
				http.Error(w, "invalid owner selection for reseller", http.StatusForbidden)
				return
			}
		}
		if user.Role == RoleSubreseller && ownerID != user.ID {
			http.Error(w, "subreseller can create only own lines", http.StatusForbidden)
			return
		}
		pkgCode := strings.TrimSpace(req.PackageCode)
		if pkgCode != "" {
			pkgSpec, pkgErr := s.repo.GetLinePackageCatalogByCode(r.Context(), pkgCode)
			if pkgErr != nil || !pkgSpec.Active || !pkgSpec.AllowCreate {
				http.Error(w, "invalid package_code", http.StatusBadRequest)
				return
			}
			req.MaxConnections = pkgSpec.MaxConnections
			if pkgSpec.DurationHours > 0 {
				expiresAt := time.Now().UTC().Add(time.Duration(pkgSpec.DurationHours) * time.Hour)
				req.ExpiresAt = &expiresAt
			}
			if strings.EqualFold(pkgCode, "demo_24h") {
				req.Demo = true
				req.Test24h = true
			}
		}
		if req.UnlimitedNoExpiry {
			// Admin override: keep package/max connections, ignore any expiry duration.
			req.ExpiresAt = nil
		}
		role, roleErr := s.repo.GetUserRole(r.Context(), ownerID)
		if roleErr != nil {
			http.Error(w, "invalid owner", http.StatusBadRequest)
			return
		}
		normalizedOwnerRole := strings.ToUpper(strings.TrimSpace(role))
		if (normalizedOwnerRole == string(RoleReseller) || normalizedOwnerRole == string(RoleSubreseller)) && !req.Demo {
			balance, balErr := s.repo.GetUserCredits(r.Context(), ownerID)
			if balErr != nil {
				http.Error(w, "failed to read credits balance", http.StatusInternalServerError)
				return
			}
			if balance <= 0 {
				http.Error(w, "insufficient credits: balance is 0", http.StatusBadRequest)
				return
			}
		}
		var debitedAmount float64
		if !req.Demo && (normalizedOwnerRole == string(RoleReseller) || normalizedOwnerRole == string(RoleSubreseller)) {
			price, priceErr := s.repo.GetLinePackagePrice(r.Context(), ownerID, strings.TrimSpace(req.PackageCode))
			if priceErr != nil {
				http.Error(w, "failed to resolve line price", http.StatusInternalServerError)
				return
			}
			var actorID *int64
			if user.ID > 0 {
				actorID = &user.ID
			}
			if consumeErr := s.repo.ConsumeCreditsForLine(r.Context(), actorID, ownerID, price, "LINE_CREATE_DEBIT", map[string]any{
				"line_username": strings.TrimSpace(req.Username),
				"package_code":  strings.TrimSpace(req.PackageCode),
			}); consumeErr != nil {
				http.Error(w, consumeErr.Error(), http.StatusBadRequest)
				return
			}
			debitedAmount = price
		}
		lineStatus := "ACTIVE"
		if req.Demo {
			lineStatus = "DEMO"
		}
		if req.RestreamProfile {
			req.PlaylistLockMode = "off"
		}
		cleanBouquetIDs := uniquePositiveInt64(req.BouquetIDs)
		manualLineBouquetIDs := make([]int64, 0, len(cleanBouquetIDs))
		if len(cleanBouquetIDs) > 0 {
			for _, bouquetID := range cleanBouquetIDs {
				bouquet, err := s.repo.GetBouquetByID(r.Context(), bouquetID)
				if err != nil || !canAccessBouquet(user, bouquet) {
					http.Error(w, "invalid or forbidden bouquet in bouquet_ids", http.StatusBadRequest)
					return
				}
				contentType := normalizeContentType(bouquet.ContentType)
				if contentType == "vod" || contentType == "series" {
					continue
				}
				manualLineBouquetIDs = append(manualLineBouquetIDs, bouquetID)
			}
		}
		if user.Role != RoleAdmin && req.StreamDNSEntryID != nil {
			http.Error(w, "only admin can set stream_dns_entry_id", http.StatusForbidden)
			return
		}

		streamDNSEntryID, streamDNSErr := s.normalizeLineStreamDNSEntryID(r.Context(), req.StreamDNSEntryID, req.StreamDNSEntryID != nil)
		if streamDNSErr != nil {
			http.Error(w, streamDNSErr.Error(), http.StatusBadRequest)
			return
		}
		line, playlistKey, err := s.repo.CreateLine(r.Context(), storage.CreateLineInput{
			OwnerResellerID:  ownerID,
			Username:         strings.TrimSpace(req.Username),
			Password:         req.Password,
			ExpiresAt:        req.ExpiresAt,
			MaxConnections:   req.MaxConnections,
			Status:           lineStatus,
			PlaylistLockMode: req.PlaylistLockMode,
			RestreamProfile:  req.RestreamProfile,
			StreamDNSEntryID: streamDNSEntryID,
		}, s.cfg.EncKey)
		if err != nil {
			http.Error(w, "failed to create line", http.StatusInternalServerError)
			return
		}
		super := storage.LineSuperBouquets{
			MoviesEnabled: true,
			ShowsEnabled:  true,
		}
		if req.SuperMovies != nil {
			super.MoviesEnabled = *req.SuperMovies
		}
		if req.SuperShows != nil {
			super.ShowsEnabled = *req.SuperShows
		}
		if err := s.repo.UpsertLineSuperBouquets(r.Context(), line.ID, super); err != nil {
			http.Error(w, "failed to save line super bouquets", http.StatusInternalServerError)
			return
		}
		finalBouquetIDs, err := s.composeLineBouquetIDs(r.Context(), manualLineBouquetIDs, super)
		if err != nil {
			http.Error(w, "failed to compose line bouquets", http.StatusInternalServerError)
			return
		}
		if err := s.repo.ReplaceLineBouquets(r.Context(), line.ID, finalBouquetIDs); err != nil {
			http.Error(w, "failed to assign bouquets", http.StatusInternalServerError)
			return
		}
		clientUserID, clientErr := s.repo.CreateClientUser(r.Context(), ownerID, strings.TrimSpace(req.Username), req.Password)
		if clientErr == nil {
			_ = s.repo.LinkLineClientUser(r.Context(), line.ID, clientUserID)
			line.ClientUserID = &clientUserID
		}
		loggedPackageCode := strings.TrimSpace(req.PackageCode)
		if req.Demo || strings.EqualFold(lineStatus, "DEMO") {
			loggedPackageCode = "demo"
		}
		createdByName := fmt.Sprintf("#%d", user.ID)
		if actor, actorErr := s.repo.GetUserByID(r.Context(), user.ID); actorErr == nil && strings.TrimSpace(actor.Username) != "" {
			createdByName = strings.TrimSpace(actor.Username)
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "CLIENT_LINE_CREATE", "line", fmt.Sprintf("%d", line.ID), clientIP(r), r.UserAgent(), map[string]any{
			"line_id":         line.ID,
			"line_username":   line.Username,
			"owner_user_id":   ownerID,
			"owner_username":  line.OwnerUsername,
			"package_code":    loggedPackageCode,
			"credits_used":    debitedAmount,
			"created_by_id":   user.ID,
			"created_by_name": createdByName,
			"created_by_role": user.Role,
		})
		writeJSON(w, http.StatusCreated, map[string]any{
			"line":         line,
			"playlist_key": playlistKey,
			"credits_used": debitedAmount,
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) normalizeLineStreamDNSEntryID(ctx context.Context, streamDNSEntryID *int64, set bool) (*int64, error) {
	if !set {
		return nil, nil
	}
	if streamDNSEntryID == nil || *streamDNSEntryID <= 0 {
		return nil, nil
	}
	entry, err := s.repo.GetDNSEntryByID(ctx, *streamDNSEntryID)
	if err != nil {
		return nil, fmt.Errorf("stream_dns_entry_id not found")
	}
	if entry.ProxyNodeID == nil || *entry.ProxyNodeID <= 0 {
		return nil, fmt.Errorf("stream_dns_entry_id must reference a proxy DNS entry")
	}
	if !strings.EqualFold(strings.TrimSpace(entry.State), "ACTIVE") {
		return nil, fmt.Errorf("stream_dns_entry_id must be ACTIVE")
	}
	id := entry.ID
	return &id, nil
}

func (s *Server) handleLineByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	lineID, err := extractLineID(r.URL.Path)
	if err != nil {
		http.Error(w, "invalid line id", http.StatusBadRequest)
		return
	}
	ownerID, err := s.repo.GetLineOwner(r.Context(), lineID)
	if err != nil {
		http.Error(w, "line not found", http.StatusNotFound)
		return
	}
	switch user.Role {
	case RoleAdmin:
		// allowed
	case RoleReseller:
		if ownerID != user.ID {
			targetOwner, ownerErr := s.repo.GetUserByID(r.Context(), ownerID)
			if ownerErr != nil || strings.ToUpper(strings.TrimSpace(targetOwner.Role)) != string(RoleSubreseller) || targetOwner.OwnerUserID != user.ID {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
	case RoleSubreseller:
		if ownerID != user.ID {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	default:
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	if strings.HasSuffix(r.URL.Path, "/password") {
		if !canShowPassword(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodGet:
			password, err := s.repo.GetLinePassword(r.Context(), lineID, s.cfg.EncKey)
			if err != nil {
				http.Error(w, "line not found", http.StatusNotFound)
				return
			}
			_ = s.repo.InsertAudit(
				r.Context(),
				user.ID,
				"SHOW_PASSWORD",
				"line",
				lineID,
				clientIP(r),
				r.UserAgent(),
			)
			writeJSON(w, http.StatusOK, map[string]any{
				"line_id":  lineID,
				"password": password,
			})
			return
		case http.MethodPatch:
			var req struct {
				Password string `json:"password"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			if strings.TrimSpace(req.Password) == "" {
				http.Error(w, "password is required", http.StatusBadRequest)
				return
			}
			if err := s.repo.SetLinePassword(r.Context(), lineID, req.Password, s.cfg.EncKey); err != nil {
				http.Error(w, "failed to update line password", http.StatusInternalServerError)
				return
			}
			_ = s.repo.InsertAudit(
				r.Context(),
				user.ID,
				"UPDATE_LINE_PASSWORD",
				"line",
				lineID,
				clientIP(r),
				r.UserAgent(),
			)
			writeJSON(w, http.StatusOK, map[string]any{
				"line_id": lineID,
				"status":  "ok",
			})
			return
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
	}
	if strings.HasSuffix(r.URL.Path, "/playlist/m3u") && r.Method == http.MethodGet {
		keyPlain, err := s.repo.GetLinePlaylistKeyPlain(r.Context(), lineID, s.cfg.EncKey)
		if err != nil {
			http.Error(w, "playlist key unavailable; regenerate first", http.StatusBadRequest)
			return
		}
		line, err := s.repo.ValidatePlaylistKey(r.Context(), keyPlain, clientIP(r), "", "", "", "playlist:download", r.UserAgent(), 0)
		if err != nil {
			http.Error(w, "line not available for playlist", http.StatusBadRequest)
			return
		}
		linePassword := ""
		if pass, passErr := s.repo.GetLinePassword(r.Context(), lineID, s.cfg.EncKey); passErr == nil {
			linePassword = strings.TrimSpace(pass)
		}
		scheme := s.playbackSchemeFromRequest(r)
		publicBase := s.playlistBaseOverride(r, line.OwnerResellerID, scheme, s.buildPublicBaseURLWithOwnerScheme(r, line.OwnerResellerID, scheme))
		opts := playlistRenderOptions{
			EPGURL:         s.buildXMLTVURLWithKeyFromRequestWithOwner(r, keyPlain, line.OwnerResellerID),
			PublicBaseURL:  publicBase,
			XtreamUsername: line.Username,
			XtreamPassword: linePassword,
			UserAgent:      r.UserAgent(),
		}
		if compatMode := playlistCompatModeFromRequest(r); compatMode != "" {
			opts.URLMode = compatMode
		}
		playlist, err := s.renderLinePlaylistM3U(r.Context(), line, opts)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/x-mpegURL; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.m3u\"", line.Username))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(playlist))
		return
	}
	if strings.HasSuffix(r.URL.Path, "/playlist-key") && r.Method == http.MethodGet {
		keyPlain, err := s.repo.GetLinePlaylistKeyPlain(r.Context(), lineID, s.cfg.EncKey)
		if err != nil {
			http.Error(w, "playlist key unavailable; regenerate first", http.StatusBadRequest)
			return
		}
		httpsBase := s.buildPublicBaseURLWithOwnerScheme(r, ownerID, "https")
		httpBase := s.buildPublicBaseURLWithOwnerScheme(r, ownerID, "http")
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id":            lineID,
			"playlist_key":       keyPlain,
			"playlist_url":       httpsBase + "/p/" + keyPlain,
			"playlist_url_https": httpsBase + "/p/" + keyPlain,
			"playlist_url_http":  httpBase + "/p/" + keyPlain,
			"base_url_https":     httpsBase,
			"base_url_http":      httpBase,
			"dns_choices":        s.playlistDNSChoices(r.Context(), ownerID, isAdmin(user)),
		})
		return
	}
	if strings.HasSuffix(r.URL.Path, "/playlist-key/regenerate") && r.Method == http.MethodPost {
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		keyPlain, err := s.repo.RegenerateLinePlaylistKey(r.Context(), lineID, s.cfg.EncKey)
		if err != nil {
			http.Error(w, "failed to regenerate playlist key", http.StatusInternalServerError)
			return
		}
		httpsBase := s.buildPublicBaseURLWithOwnerScheme(r, ownerID, "https")
		httpBase := s.buildPublicBaseURLWithOwnerScheme(r, ownerID, "http")
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id":            lineID,
			"playlist_key":       keyPlain,
			"playlist_url":       httpsBase + "/p/" + keyPlain,
			"playlist_url_https": httpsBase + "/p/" + keyPlain,
			"playlist_url_http":  httpBase + "/p/" + keyPlain,
			"base_url_https":     httpsBase,
			"base_url_http":      httpBase,
		})
		return
	}
	if strings.HasSuffix(r.URL.Path, "/extend") && r.Method == http.MethodPost {
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			Months      int    `json:"months"`
			Test24h     bool   `json:"test_24h"`
			PackageCode string `json:"package_code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		packageCode := strings.TrimSpace(req.PackageCode)
		connectionIncrement := 0
		durationHours := 0
		if packageCode != "" {
			pkgSpec, pkgErr := s.repo.GetLinePackageCatalogByCode(r.Context(), packageCode)
			if pkgErr != nil || !pkgSpec.Active || !pkgSpec.AllowExtend {
				http.Error(w, "invalid package_code", http.StatusBadRequest)
				return
			}
			durationHours = pkgSpec.DurationHours
			req.Months = 0
			req.Test24h = false
			connectionIncrement = pkgSpec.ConnectionIncrement
		}
		if req.Test24h && req.Months > 0 {
			http.Error(w, "choose either test_24h or months", http.StatusBadRequest)
			return
		}
		if durationHours <= 0 && !req.Test24h && !isAllowedMonths(req.Months) && !(req.Months == 0 && connectionIncrement > 0) {
			http.Error(w, "months must be one of: 1,2,3,6,12", http.StatusBadRequest)
			return
		}
		lineInfo, lineErr := s.repo.GetLineByID(r.Context(), lineID)
		if lineErr != nil {
			http.Error(w, "failed to load line", http.StatusInternalServerError)
			return
		}
		if user.Role != RoleAdmin && connectionIncrement > 0 {
			remaining := MaxConnectionsNonAdmin - lineInfo.MaxConnections
			if remaining <= 0 {
				if req.Months == 0 && !req.Test24h {
					http.Error(w, fmt.Sprintf("max connections limit for reseller/subreseller is %d", MaxConnectionsNonAdmin), http.StatusBadRequest)
					return
				}
				connectionIncrement = 0
			} else if connectionIncrement > remaining {
				connectionIncrement = remaining
			}
		}
		isDemoLine := strings.EqualFold(strings.TrimSpace(lineInfo.Status), "DEMO")
		// Any successful extension of a demo line upgrades it to a paid/active line.
		promoteToActive := isDemoLine
		effectivePackageCode := strings.TrimSpace(packageCode)
		if effectivePackageCode == "" {
			effectivePackageCode = resolveLineExtendPackageCode(req.Months, req.Test24h, connectionIncrement)
		}
		var debitedAmount float64
		if !strings.EqualFold(effectivePackageCode, "demo_24h") {
			role, roleErr := s.repo.GetUserRole(r.Context(), ownerID)
			if roleErr != nil {
				http.Error(w, "invalid owner", http.StatusBadRequest)
				return
			}
			normalizedOwnerRole := strings.ToUpper(strings.TrimSpace(role))
			if normalizedOwnerRole == string(RoleReseller) || normalizedOwnerRole == string(RoleSubreseller) {
				price := 0.0
				if effectivePackageCode != "" {
					resolvedPrice, priceErr := s.repo.GetLinePackagePrice(r.Context(), ownerID, effectivePackageCode)
					if priceErr != nil {
						http.Error(w, "failed to resolve extend package price", http.StatusInternalServerError)
						return
					}
					price = resolvedPrice
				}
				if price <= 0 {
					basePrice, baseErr := s.repo.GetLinePrice(r.Context(), ownerID)
					if baseErr != nil {
						http.Error(w, "failed to resolve extend line price", http.StatusInternalServerError)
						return
					}
					price = basePrice
				}
				if price <= 0 {
					http.Error(w, "invalid extend price", http.StatusBadRequest)
					return
				}
				var actorID *int64
				if user.ID > 0 {
					actorID = &user.ID
				}
				if consumeErr := s.repo.ConsumeCreditsForLine(r.Context(), actorID, ownerID, price, "LINE_EXTEND_DEBIT", map[string]any{
					"line_id":      lineID,
					"package_code": effectivePackageCode,
				}); consumeErr != nil {
					http.Error(w, consumeErr.Error(), http.StatusBadRequest)
					return
				}
				debitedAmount = price
			}
		}
		if err := s.repo.ExtendLine(r.Context(), lineID, req.Months, req.Test24h, connectionIncrement, promoteToActive, durationHours); err != nil {
			http.Error(w, "failed to extend line", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAudit(
			r.Context(),
			user.ID,
			"EXTEND_LINE",
			"line",
			lineID,
			clientIP(r),
			r.UserAgent(),
		)
		loggedPackageCode := effectivePackageCode
		if strings.EqualFold(loggedPackageCode, "demo_24h") {
			loggedPackageCode = "demo"
		}
		if loggedPackageCode == "" && req.Test24h {
			loggedPackageCode = "demo"
		}
		extendedByName := fmt.Sprintf("#%d", user.ID)
		if actor, actorErr := s.repo.GetUserByID(r.Context(), user.ID); actorErr == nil && strings.TrimSpace(actor.Username) != "" {
			extendedByName = strings.TrimSpace(actor.Username)
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "CLIENT_LINE_EXTEND", "line", fmt.Sprintf("%d", lineID), clientIP(r), r.UserAgent(), map[string]any{
			"line_id":          lineID,
			"owner_user_id":    ownerID,
			"package_code":     loggedPackageCode,
			"credits_used":     debitedAmount,
			"extended_by_id":   user.ID,
			"extended_by_name": extendedByName,
			"extended_by_role": user.Role,
			"months":           req.Months,
			"test_24h":         req.Test24h,
			"duration_hours":   durationHours,
			"connections_add":  connectionIncrement,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id":      lineID,
			"credits_used": debitedAmount,
			"package_code": packageCode,
			"message":      "line extended",
		})
		return
	}
	if strings.HasSuffix(r.URL.Path, "/kill") && r.Method == http.MethodPost {
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if s.playbackAuthz == nil {
			http.Error(w, "playback session manager unavailable", http.StatusServiceUnavailable)
			return
		}
		activeIPs := []string{}
		ctxIPs, cancelIPs := context.WithTimeout(r.Context(), 1500*time.Millisecond)
		if ipCounts, ipErr := s.playbackAuthz.ActiveSessionIPCountsByLine(ctxIPs, lineID, 32); ipErr == nil {
			activeIPs = sanitizeIPv4List(ipCounts)
		}
		cancelIPs()
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		deleted, err := s.playbackAuthz.KillLineSessions(ctx, lineID)
		cancel()
		if err != nil {
			http.Error(w, "failed to kill sessions", http.StatusInternalServerError)
			return
		}
		blockTTL := time.Duration(s.cfg.PlaybackJWTTTLSec) * time.Second
		if blockTTL <= 0 {
			blockTTL = 12 * time.Hour
		}
		ctxBlock, cancelBlock := context.WithTimeout(r.Context(), 1200*time.Millisecond)
		_ = s.playbackAuthz.MarkLineSessionsKilled(ctxBlock, lineID, blockTTL)
		cancelBlock()
		ctxLB, cancelLB := context.WithTimeout(r.Context(), 12*time.Second)
		lbDeleted, _ := s.killLineSessionsOnLBs(ctxLB, lineID)
		cancelLB()
		if len(activeIPs) > 0 {
			ctxSock, cancelSock := context.WithTimeout(r.Context(), 8*time.Second)
			s.terminateLineSocketsOnLBs(ctxSock, activeIPs)
			cancelSock()
		}
		s.xtreamAuthMu.Lock()
		for cacheKey, cached := range s.xtreamAuthCache {
			if cached.Line.ID == lineID {
				delete(s.xtreamAuthCache, cacheKey)
			}
		}
		s.xtreamAuthMu.Unlock()
		_ = s.repo.InsertAudit(
			r.Context(),
			user.ID,
			"KILL_LINE_SESSIONS",
			"line",
			lineID,
			clientIP(r),
			r.UserAgent(),
		)
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id":         lineID,
			"killed_sessions": deleted + lbDeleted,
			"killed_main":     deleted,
			"killed_lb":       lbDeleted,
			"message":         "sessions cleared",
		})
		return
	}
	if strings.HasSuffix(r.URL.Path, "/reset-isp") && r.Method == http.MethodPost {
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if err := s.repo.ResetLineISP(r.Context(), lineID); err != nil {
			http.Error(w, "failed to reset isp", http.StatusInternalServerError)
			return
		}
		s.clearXtreamAuthCacheForLine(lineID)
		_ = s.repo.InsertAudit(
			r.Context(),
			user.ID,
			"RESET_LINE_ISP",
			"line",
			lineID,
			clientIP(r),
			r.UserAgent(),
		)
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id": lineID,
			"message": "isp reset",
		})
		return
	}
	if strings.HasSuffix(r.URL.Path, "/bouquets") {
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodGet:
			ids, err := s.repo.ListLineBouquetIDs(r.Context(), lineID)
			if err != nil {
				http.Error(w, "failed to list line bouquets", http.StatusInternalServerError)
				return
			}
			super, err := s.repo.GetLineSuperBouquets(r.Context(), lineID)
			if err != nil {
				http.Error(w, "failed to load line super bouquets", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"bouquet_ids": ids,
				"super_bouquets": map[string]bool{
					"movies": super.MoviesEnabled,
					"shows":  super.ShowsEnabled,
				},
			})
			return
		case http.MethodPost:
			var req struct {
				BouquetIDs  []int64 `json:"bouquet_ids"`
				SuperMovies *bool   `json:"super_movies"`
				SuperShows  *bool   `json:"super_shows"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			cleanIDs := uniquePositiveInt64(req.BouquetIDs)
			manualLineBouquetIDs := make([]int64, 0, len(cleanIDs))
			for _, bouquetID := range cleanIDs {
				bouquet, err := s.repo.GetBouquetByID(r.Context(), bouquetID)
				if err != nil {
					http.Error(w, "invalid bouquet id in list", http.StatusBadRequest)
					return
				}
				if !canAccessBouquet(user, bouquet) {
					http.Error(w, "forbidden bouquet assignment", http.StatusForbidden)
					return
				}
				contentType := normalizeContentType(bouquet.ContentType)
				if contentType == "vod" || contentType == "series" {
					continue
				}
				manualLineBouquetIDs = append(manualLineBouquetIDs, bouquetID)
			}
			super, err := s.repo.GetLineSuperBouquets(r.Context(), lineID)
			if err != nil {
				http.Error(w, "failed to load line super bouquets", http.StatusInternalServerError)
				return
			}
			if req.SuperMovies != nil {
				super.MoviesEnabled = *req.SuperMovies
			}
			if req.SuperShows != nil {
				super.ShowsEnabled = *req.SuperShows
			}
			if err := s.repo.UpsertLineSuperBouquets(r.Context(), lineID, super); err != nil {
				http.Error(w, "failed to save line super bouquets", http.StatusInternalServerError)
				return
			}
			finalIDs, err := s.composeLineBouquetIDs(r.Context(), manualLineBouquetIDs, super)
			if err != nil {
				http.Error(w, "failed to compose line bouquets", http.StatusInternalServerError)
				return
			}
			if err := s.repo.ReplaceLineBouquets(r.Context(), lineID, finalIDs); err != nil {
				http.Error(w, "failed to assign line bouquets", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
			return
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
	}

	switch r.Method {
	case http.MethodPatch:
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			OwnerResellerID     *int64     `json:"owner_reseller_id"`
			Username            *string    `json:"username"`
			Status              *string    `json:"status"`
			ExpiresAt           *time.Time `json:"expires_at"`
			SetExpiresAt        bool       `json:"set_expires_at"`
			MaxConnections      *int       `json:"max_connections"`
			AllowedASN          []int64    `json:"allowed_asn"`
			Notes               *string    `json:"notes"`
			ISPLockEnabled      *bool      `json:"isp_lock_enabled"`
			ASNLockEnabled      *bool      `json:"asn_lock_enabled"`
			UALockEnabled       *bool      `json:"ua_lock_enabled"`
			UALockRebind        *bool      `json:"ua_lock_rebind_pending"`
			PlaylistLockMode    *string    `json:"playlist_lock_mode"`
			RestreamProfile     *bool      `json:"restream_profile"`
			StreamDNSEntryID    *int64     `json:"stream_dns_entry_id"`
			SetStreamDNSEntryID bool       `json:"set_stream_dns_entry_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if req.Username != nil && strings.TrimSpace(*req.Username) == "" {
			http.Error(w, "username is required", http.StatusBadRequest)
			return
		}
		if req.MaxConnections != nil && *req.MaxConnections <= 0 {
			http.Error(w, "max_connections must be > 0", http.StatusBadRequest)
			return
		}
		if req.MaxConnections != nil && user.Role != RoleAdmin && *req.MaxConnections > MaxConnectionsNonAdmin {
			limited := MaxConnectionsNonAdmin
			req.MaxConnections = &limited
		}
		if (req.ExpiresAt != nil || req.SetExpiresAt) && user.Role != RoleAdmin {
			http.Error(w, "reseller/subreseller cannot edit expiration date directly; use Extend action", http.StatusForbidden)
			return
		}
		if req.ExpiresAt != nil && !isAllowedExpiry(*req.ExpiresAt) {
			http.Error(w, "expires_at must be in the future", http.StatusBadRequest)
			return
		}
		if req.SetStreamDNSEntryID && user.Role != RoleAdmin {
			http.Error(w, "only admin can set stream_dns_entry_id", http.StatusForbidden)
			return
		}
		if req.RestreamProfile != nil && user.Role != RoleAdmin {
			http.Error(w, "only admin can modify restream profile", http.StatusForbidden)
			return
		}
		var targetOwnerID *int64
		if req.OwnerResellerID != nil {
			if user.Role != RoleAdmin {
				http.Error(w, "only admin can reassign line owner", http.StatusForbidden)
				return
			}
			resolvedOwnerID := resolveOwnerResellerID(user, *req.OwnerResellerID)
			targetOwner, ownerErr := s.repo.GetUserByID(r.Context(), resolvedOwnerID)
			if ownerErr != nil {
				http.Error(w, "invalid owner", http.StatusBadRequest)
				return
			}
			targetRole := strings.ToUpper(strings.TrimSpace(targetOwner.Role))
			if targetRole != string(RoleAdmin) && targetRole != string(RoleReseller) && targetRole != string(RoleSubreseller) {
				http.Error(w, "invalid owner role", http.StatusBadRequest)
				return
			}
			targetOwnerID = &resolvedOwnerID
		}
		if req.Status != nil {
			normalized := strings.ToUpper(strings.TrimSpace(*req.Status))
			if normalized != "ACTIVE" && normalized != "DEMO" && normalized != "SUSPENDED" && normalized != "EXPIRED" && normalized != "BANNED" {
				http.Error(w, "invalid status", http.StatusBadRequest)
				return
			}
			req.Status = &normalized
		}
		var allowedASN *[]int64
		if req.AllowedASN != nil {
			clean := make([]int64, 0, len(req.AllowedASN))
			seen := map[int64]bool{}
			for _, asn := range req.AllowedASN {
				if asn <= 0 || seen[asn] {
					continue
				}
				seen[asn] = true
				clean = append(clean, asn)
			}
			allowedASN = &clean
		}
		if req.RestreamProfile != nil && *req.RestreamProfile {
			off := "off"
			disabled := false
			req.PlaylistLockMode = &off
			req.ISPLockEnabled = &disabled
			req.ASNLockEnabled = &disabled
			req.UALockEnabled = &disabled
			req.UALockRebind = &disabled
		}
		streamDNSEntryID, streamDNSErr := s.normalizeLineStreamDNSEntryID(r.Context(), req.StreamDNSEntryID, req.SetStreamDNSEntryID)
		if streamDNSErr != nil {
			http.Error(w, streamDNSErr.Error(), http.StatusBadRequest)
			return
		}
		if current, lineErr := s.repo.GetLineByID(r.Context(), lineID); lineErr == nil {
			nextStatus := strings.TrimSpace(current.Status)
			if req.Status != nil {
				nextStatus = strings.TrimSpace(*req.Status)
			}
			nextExpire := current.ExpiresAt
			if req.SetExpiresAt {
				nextExpire = req.ExpiresAt
			}
			if shouldPromoteDemoToActive(nextStatus, nextExpire, time.Now()) {
				active := "ACTIVE"
				req.Status = &active
			}
		}
		if err := s.repo.UpdateLine(r.Context(), lineID, storage.UpdateLineInput{
			OwnerResellerID:   targetOwnerID,
			Username:          req.Username,
			Status:            req.Status,
			ExpiresAt:         req.ExpiresAt,
			ExpiresAtSet:      req.SetExpiresAt,
			MaxConnections:    req.MaxConnections,
			AllowedASN:        allowedASN,
			Notes:             req.Notes,
			ISPLockEnabled:    req.ISPLockEnabled,
			ASNLockEnabled:    req.ASNLockEnabled,
			UALockEnabled:     req.UALockEnabled,
			UALockRebind:      req.UALockRebind,
			PlaylistLockMode:  req.PlaylistLockMode,
			RestreamProfile:   req.RestreamProfile,
			StreamDNSEntryID:  streamDNSEntryID,
			StreamDNSEntrySet: req.SetStreamDNSEntryID,
		}); err != nil {
			http.Error(w, "failed to update line", http.StatusInternalServerError)
			return
		}
		// Keep lock toggles effective immediately for Xtream auth flows.
		if req.UALockEnabled != nil || req.UALockRebind != nil {
			s.xtreamAuthMu.Lock()
			for cacheKey, cached := range s.xtreamAuthCache {
				if cached.Line.ID == lineID {
					delete(s.xtreamAuthCache, cacheKey)
				}
			}
			s.xtreamAuthMu.Unlock()
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id": lineID,
			"message": "line updated",
		})
	case http.MethodDelete:
		if !canManageLines(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		lineUsername := fmt.Sprintf("#%d", lineID)
		if uname, getErr := s.repo.GetLineUsername(r.Context(), lineID); getErr == nil && strings.TrimSpace(uname) != "" {
			lineUsername = strings.TrimSpace(uname)
		}
		ownerUsername := "-"
		if owner, ownerErr := s.repo.GetUserByID(r.Context(), ownerID); ownerErr == nil && strings.TrimSpace(owner.Username) != "" {
			ownerUsername = strings.TrimSpace(owner.Username)
		}
		deletedByName := fmt.Sprintf("#%d", user.ID)
		if actor, actorErr := s.repo.GetUserByID(r.Context(), user.ID); actorErr == nil && strings.TrimSpace(actor.Username) != "" {
			deletedByName = strings.TrimSpace(actor.Username)
		}
		if err := s.repo.DeleteLine(r.Context(), lineID); err != nil {
			http.Error(w, "failed to delete line", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAudit(
			r.Context(),
			user.ID,
			"DELETE_LINE",
			"line",
			lineID,
			clientIP(r),
			r.UserAgent(),
		)
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "CLIENT_LINE_DELETE", "line", fmt.Sprintf("%d", lineID), clientIP(r), r.UserAgent(), map[string]any{
			"line_id":         lineID,
			"line_username":   lineUsername,
			"owner_user_id":   ownerID,
			"owner_username":  ownerUsername,
			"deleted_by_id":   user.ID,
			"deleted_by_name": deletedByName,
			"deleted_by_role": user.Role,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"line_id": lineID,
			"message": "line deleted",
		})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleBouquets(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !canManageLines(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		includeDisabled := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("include_disabled")), "1")
		contentType := normalizeContentType(r.URL.Query().Get("content_type"))
		items, err := s.repo.ListBouquets(r.Context(), includeDisabled && isAdmin(user), contentType)
		if err != nil {
			http.Error(w, "failed to list bouquets", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		if !isAdmin(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			Name        string `json:"name"`
			URLName     string `json:"url_name"`
			ContentType string `json:"content_type"`
			Description string `json:"description"`
			Status      string `json:"status"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		item, err := normalizeBouquetPayload(req.Name, req.URLName, req.ContentType, req.Description, req.Status)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		created, err := s.repo.CreateBouquet(r.Context(), item)
		if err != nil {
			http.Error(w, "failed to create bouquet", http.StatusInternalServerError)
			return
		}
		if err := s.propagateSuperBouquetToLines(r.Context(), created); err != nil {
			http.Error(w, "failed to auto-assign bouquet to super clients", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"bouquet": created})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleBouquetByID(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !canManageLines(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	path := strings.TrimSpace(r.URL.Path)
	if strings.HasSuffix(path, "/items") {
		s.handleBouquetItems(w, r, user)
		return
	}
	id, err := extractID(path, "/api/bouquets/")
	if err != nil {
		http.Error(w, "invalid bouquet id", http.StatusBadRequest)
		return
	}
	item, err := s.repo.GetBouquetByID(r.Context(), id)
	if err != nil {
		http.Error(w, "bouquet not found", http.StatusNotFound)
		return
	}
	if !canAccessBouquet(user, item) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		bouquetItems, _ := s.repo.ListBouquetItems(r.Context(), id)
		writeJSON(w, http.StatusOK, map[string]any{
			"bouquet": item,
			"items":   bouquetItems,
		})
	case http.MethodPatch:
		if !canModifyBouquet(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			Name        *string `json:"name"`
			URLName     *string `json:"url_name"`
			ContentType *string `json:"content_type"`
			Description *string `json:"description"`
			Status      *string `json:"status"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		name := item.Name
		urlName := item.URLName
		contentType := item.ContentType
		description := item.Description
		status := item.Status
		if req.Name != nil {
			name = *req.Name
		}
		if req.URLName != nil {
			urlName = *req.URLName
		}
		if req.ContentType != nil {
			contentType = *req.ContentType
		}
		if req.Description != nil {
			description = *req.Description
		}
		if req.Status != nil {
			status = *req.Status
		}
		normalized, normErr := normalizeBouquetPayload(name, urlName, contentType, description, status)
		if normErr != nil {
			http.Error(w, normErr.Error(), http.StatusBadRequest)
			return
		}
		normalized.ID = id
		if err := s.repo.UpdateBouquet(r.Context(), normalized); err != nil {
			http.Error(w, "failed to update bouquet", http.StatusInternalServerError)
			return
		}
		if err := s.propagateSuperBouquetToLines(r.Context(), normalized); err != nil {
			http.Error(w, "failed to auto-assign bouquet to super clients", http.StatusInternalServerError)
			return
		}
		if !strings.EqualFold(strings.TrimSpace(item.Status), strings.TrimSpace(normalized.Status)) {
			updatedStreamIDs, streamStatusErr := s.repo.UpdateStreamsStatusByBouquet(r.Context(), id, normalized.Status)
			if streamStatusErr != nil {
				http.Error(w, "failed to update bouquet streams status", http.StatusInternalServerError)
				return
			}
			for _, streamID := range updatedStreamIDs {
				if _, rtErr := s.reconcileStreamRuntime(r.Context(), streamID, false); rtErr != nil {
					log.Printf("warning: failed to reconcile stream runtime after bouquet status change bouquet_id=%d stream_id=%d err=%v", id, streamID, rtErr)
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	case http.MethodDelete:
		if !canModifyBouquet(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if err := s.repo.DeleteBouquet(r.Context(), id); err != nil {
			http.Error(w, "failed to delete bouquet", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleBouquetItems(w http.ResponseWriter, r *http.Request, user RequestUser) {
	idRaw := strings.TrimSuffix(strings.TrimSpace(r.URL.Path), "/items")
	id, err := extractID(idRaw, "/api/bouquets/")
	if err != nil {
		http.Error(w, "invalid bouquet id", http.StatusBadRequest)
		return
	}
	bouquet, err := s.repo.GetBouquetByID(r.Context(), id)
	if err != nil {
		http.Error(w, "bouquet not found", http.StatusNotFound)
		return
	}
	if !canAccessBouquet(user, bouquet) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		items, err := s.repo.ListBouquetItems(r.Context(), id)
		if err != nil {
			http.Error(w, "failed to list bouquet items", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		if !canModifyBouquet(user) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var req struct {
			Items []storage.BouquetItem `json:"items"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		items := make([]storage.BouquetItem, 0, len(req.Items))
		for _, it := range req.Items {
			contentType := normalizeContentType(it.ContentType)
			if contentType == "" || it.ContentID <= 0 {
				continue
			}
			items = append(items, storage.BouquetItem{
				ContentType: contentType,
				ContentID:   it.ContentID,
			})
		}
		if err := s.repo.ReplaceBouquetItems(r.Context(), id, items); err != nil {
			http.Error(w, "failed to update bouquet items", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func canAccessBouquet(user RequestUser, bouquet storage.Bouquet) bool {
	if isAdmin(user) {
		return true
	}
	return canManageLines(user) && strings.EqualFold(strings.TrimSpace(bouquet.Status), "active")
}

func canModifyBouquet(user RequestUser) bool {
	return isAdmin(user)
}

func superBouquetTypeFromContentType(contentType string) string {
	switch normalizeContentType(contentType) {
	case "vod":
		return "movies"
	case "series":
		return "shows"
	default:
		return ""
	}
}

func (s *Server) composeLineBouquetIDs(ctx context.Context, manualBouquetIDs []int64, super storage.LineSuperBouquets) ([]int64, error) {
	out := make([]int64, 0, len(manualBouquetIDs)+24)
	out = append(out, uniquePositiveInt64(manualBouquetIDs)...)
	if super.MoviesEnabled {
		vodIDs, err := s.repo.ListActiveBouquetIDsByType(ctx, "vod")
		if err != nil {
			return nil, err
		}
		out = append(out, vodIDs...)
	}
	if super.ShowsEnabled {
		seriesIDs, err := s.repo.ListActiveBouquetIDsByType(ctx, "series")
		if err != nil {
			return nil, err
		}
		out = append(out, seriesIDs...)
	}
	return uniquePositiveInt64(out), nil
}

func (s *Server) propagateSuperBouquetToLines(ctx context.Context, b storage.Bouquet) error {
	contentType := strings.ToLower(strings.TrimSpace(b.ContentType))
	superType := superBouquetTypeFromContentType(contentType)
	if superType == "" {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(b.Status), "active") {
		return nil
	}
	return s.repo.AddBouquetToLinesBySuperType(ctx, b.ID, superType)
}

func normalizeBouquetPayload(name, urlName, contentType, description, status string) (storage.Bouquet, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return storage.Bouquet{}, fmt.Errorf("name is required")
	}
	normalizedURLName := normalizeSlug(urlName)
	if normalizedURLName == "" {
		normalizedURLName = normalizeSlug(name)
	}
	if normalizedURLName == "" {
		return storage.Bouquet{}, fmt.Errorf("invalid url_name")
	}
	normalizedType := normalizeContentType(contentType)
	if normalizedType == "" {
		return storage.Bouquet{}, fmt.Errorf("invalid content_type")
	}
	normalizedStatus := normalizeEntityStatus(status)
	if normalizedStatus == "" {
		return storage.Bouquet{}, fmt.Errorf("invalid status")
	}
	return storage.Bouquet{
		Name:        name,
		URLName:     normalizedURLName,
		ContentType: normalizedType,
		Description: strings.TrimSpace(description),
		Status:      normalizedStatus,
	}, nil
}

type streamRuntimeDecision struct {
	Running bool
	Reason  string
}

func (s *Server) rotateStreamSourceOnManualRestart(ctx context.Context, streamID int64) (bool, error) {
	sources, err := s.repo.ListStreamSources(ctx, streamID)
	if err != nil {
		return false, err
	}
	active := make([]storage.StreamSource, 0, len(sources))
	inactive := make([]storage.StreamSource, 0, len(sources))
	for _, src := range sources {
		if src.IsActive && strings.TrimSpace(src.SourceURL) != "" {
			active = append(active, src)
			continue
		}
		inactive = append(inactive, src)
	}
	if len(active) <= 1 {
		return false, nil
	}
	currentSourceID := int64(0)
	if runtimeRows, rtErr := s.repo.ListStreamRuntime(ctx, streamID); rtErr == nil {
		for _, row := range runtimeRows {
			if row.IsRunning && row.CurrentSourceID != nil && *row.CurrentSourceID > 0 {
				currentSourceID = *row.CurrentSourceID
				break
			}
		}
		if currentSourceID <= 0 {
			for _, row := range runtimeRows {
				if row.CurrentSourceID != nil && *row.CurrentSourceID > 0 {
					currentSourceID = *row.CurrentSourceID
					break
				}
			}
		}
	}
	currentIdx := 0
	if currentSourceID > 0 {
		for idx, src := range active {
			if src.ID == currentSourceID {
				currentIdx = idx
				break
			}
		}
	}
	nextIdx := (currentIdx + 1) % len(active)
	if nextIdx == currentIdx {
		return false, nil
	}
	rotatedActive := append([]storage.StreamSource{}, active[nextIdx:]...)
	rotatedActive = append(rotatedActive, active[:nextIdx]...)
	rebuilt := make([]storage.StreamSource, 0, len(sources))
	rebuilt = append(rebuilt, rotatedActive...)
	rebuilt = append(rebuilt, inactive...)
	for i := range rebuilt {
		rebuilt[i].Priority = i + 1
	}
	if err := s.repo.ReplaceStreamSources(ctx, streamID, rebuilt); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Server) reconcileStreamRuntime(ctx context.Context, streamID int64, forceRestart bool) (streamRuntimeDecision, error) {
	item, err := s.repo.GetStreamByID(ctx, streamID)
	if err != nil {
		return streamRuntimeDecision{}, err
	}
	settings, err := s.repo.GetStreamSettings(ctx, streamID)
	if err != nil {
		if err := s.repo.EnsureDefaultStreamSettings(ctx, streamID); err != nil {
			return streamRuntimeDecision{}, err
		}
		settings, err = s.repo.GetStreamSettings(ctx, streamID)
		if err != nil {
			return streamRuntimeDecision{}, err
		}
	}
	sources, err := s.repo.ListStreamSources(ctx, streamID)
	if err != nil {
		return streamRuntimeDecision{}, err
	}
	nodes, err := s.repo.ListStreamNodes(ctx, streamID)
	if err != nil {
		return streamRuntimeDecision{}, err
	}
	existingRuntimeRows, _ := s.repo.ListStreamRuntime(ctx, streamID)
	existingRuntimeByNodeID := make(map[int64]storage.StreamRuntime, len(existingRuntimeRows))
	for _, row := range existingRuntimeRows {
		existingRuntimeByNodeID[row.NodeID] = row
	}

	var activeSourceID *int64
	for _, src := range sources {
		if !src.IsActive || strings.TrimSpace(src.SourceURL) == "" {
			continue
		}
		v := src.ID
		activeSourceID = &v
		break
	}
	hasEnabledNode := false
	for _, node := range nodes {
		if node.IsEnabled {
			hasEnabledNode = true
			break
		}
	}

	running := false
	reason := ""
	if strings.EqualFold(strings.TrimSpace(item.Status), "disabled") {
		reason = "stream disabled"
	} else if settings.OnDemand {
		reason = "on_demand enabled"
	} else if activeSourceID == nil {
		reason = "no active sources"
	} else if !hasEnabledNode {
		reason = "no enabled nodes"
	} else {
		running = true
		if forceRestart {
			reason = "restarted"
		}
	}

	now := time.Now().UTC()
	runtimeRows := make([]storage.StreamRuntimeInput, 0, len(nodes))
	for _, node := range nodes {
		nodeRunning := running && node.IsEnabled
		lastError := ""
		runtimeStatus := "running"
		prev := existingRuntimeByNodeID[node.NodeID]
		if !nodeRunning {
			if !node.IsEnabled {
				lastError = "node disabled"
			} else {
				lastError = reason
			}
			runtimeStatus = "offline"
		}
		var seenAt *time.Time
		var lastOKAt *time.Time
		var lastOutputAt *time.Time
		if nodeRunning {
			t := now
			seenAt = &t
			lastOKAt = &t
			lastOutputAt = &t
		}
		restartCount := prev.RestartCount
		if forceRestart && node.IsEnabled {
			restartCount++
		}
		sourceFailCount := prev.SourceFailCount
		if node.IsEnabled && activeSourceID == nil {
			sourceFailCount++
		}
		lastSwitchAt := prev.LastSwitchAt
		runtimeRows = append(runtimeRows, storage.StreamRuntimeInput{
			NodeID:          node.NodeID,
			CurrentSourceID: activeSourceID,
			IsRunning:       nodeRunning,
			RuntimeStatus:   runtimeStatus,
			LastOKAt:        lastOKAt,
			LastOutputAt:    lastOutputAt,
			RestartCount:    restartCount,
			SourceFailCount: sourceFailCount,
			LastSwitchAt:    lastSwitchAt,
			LastError:       lastError,
			LastSeenAt:      seenAt,
		})
	}
	if err := s.repo.ReplaceStreamRuntime(ctx, streamID, runtimeRows); err != nil {
		return streamRuntimeDecision{}, err
	}
	return streamRuntimeDecision{Running: running, Reason: reason}, nil
}

func normalizeStreamPayload(name, streamType string, bouquetID int64, status, logoURL, epgID, notes string) (storage.Stream, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return storage.Stream{}, fmt.Errorf("name is required")
	}
	normalizedType := normalizeStreamType(streamType)
	if normalizedType == "" {
		return storage.Stream{}, fmt.Errorf("invalid stream_type")
	}
	if bouquetID <= 0 {
		return storage.Stream{}, fmt.Errorf("invalid bouquet_id")
	}
	normalizedStatus := normalizeEntityStatus(status)
	if normalizedStatus == "" {
		return storage.Stream{}, fmt.Errorf("invalid status")
	}
	return storage.Stream{
		Name:       name,
		StreamType: normalizedType,
		BouquetID:  bouquetID,
		Status:     normalizedStatus,
		LogoURL:    strings.TrimSpace(logoURL),
		EPGID:      strings.TrimSpace(epgID),
		Notes:      strings.TrimSpace(notes),
	}, nil
}

func normalizeStreamSourcesPayload(input []storage.StreamSource) ([]storage.StreamSource, error) {
	if len(input) == 0 {
		return []storage.StreamSource{}, nil
	}
	out := make([]storage.StreamSource, 0, len(input))
	seenPriority := map[int]bool{}
	for i, src := range input {
		sourceURL := strings.TrimSpace(src.SourceURL)
		if sourceURL == "" {
			continue
		}
		sourceType := normalizeStreamSourceType(src.SourceType)
		if sourceType == "" {
			return nil, fmt.Errorf("invalid source_type at index %d", i)
		}
		priority := src.Priority
		if priority <= 0 {
			priority = i + 1
		}
		if seenPriority[priority] {
			return nil, fmt.Errorf("duplicate source priority: %d", priority)
		}
		seenPriority[priority] = true
		out = append(out, storage.StreamSource{
			SourceURL:  sourceURL,
			Priority:   priority,
			IsActive:   src.IsActive,
			SourceType: sourceType,
		})
	}
	return out, nil
}

func normalizeStreamSettingsPayload(in storage.StreamSettings, streamID int64) (storage.StreamSettings, error) {
	mode := normalizeDeliveryMode(in.DeliveryMode)
	if mode == "" {
		return storage.StreamSettings{}, fmt.Errorf("invalid delivery_mode")
	}
	probeTimeout := in.ProbeTimeoutSec
	if probeTimeout <= 0 {
		probeTimeout = 5
	}
	readTimeout := in.ReadTimeoutSec
	if readTimeout <= 0 {
		readTimeout = 10
	}
	onDemandIdleTimeoutSec := in.OnDemandIdleTimeoutSec
	if onDemandIdleTimeoutSec < 0 {
		onDemandIdleTimeoutSec = 0
	}
	scheduledTime := strings.TrimSpace(in.ScheduledRestartTime)
	if in.ScheduledRestartEnabled && scheduledTime == "" {
		return storage.StreamSettings{}, fmt.Errorf("scheduled_restart_time is required when scheduled_restart_enabled is true")
	}
	scheduledDays, scheduledDaysErr := normalizeScheduledRestartDays(in.ScheduledRestartDays)
	if scheduledDaysErr != nil {
		return storage.StreamSettings{}, scheduledDaysErr
	}
	customHeaders := map[string]string{}
	for key, value := range in.CustomHeaders {
		k := strings.TrimSpace(key)
		if k == "" {
			continue
		}
		customHeaders[k] = strings.TrimSpace(value)
	}
	archiveHours := in.ArchiveHours
	if archiveHours <= 0 {
		archiveHours = 24
	}
	if archiveHours > 24*14 {
		archiveHours = 24 * 14
	}
	var archiveNodeID *int64
	if in.ArchiveNodeID != nil && *in.ArchiveNodeID > 0 {
		v := *in.ArchiveNodeID
		archiveNodeID = &v
	}
	if in.ArchiveEnabled && archiveNodeID == nil {
		return storage.StreamSettings{}, fmt.Errorf("archive_node_id is required when archive is enabled")
	}
	return storage.StreamSettings{
		StreamID:                streamID,
		DeliveryMode:            mode,
		FFmpegProfileID:         strings.TrimSpace(in.FFmpegProfileID),
		OnDemand:                in.OnDemand,
		OnDemandIdleTimeoutSec:  onDemandIdleTimeoutSec,
		UseCache:                in.UseCache,
		RestartOnFail:           in.RestartOnFail,
		ScheduledRestartEnabled: in.ScheduledRestartEnabled,
		ScheduledRestartTime:    scheduledTime,
		ScheduledRestartDays:    scheduledDays,
		ProbeTimeoutSec:         probeTimeout,
		ReadTimeoutSec:          readTimeout,
		UserAgent:               strings.TrimSpace(in.UserAgent),
		HTTPReferrer:            strings.TrimSpace(in.HTTPReferrer),
		CustomHeaders:           customHeaders,
		ArchiveEnabled:          in.ArchiveEnabled,
		ArchiveHours:            archiveHours,
		ArchiveNodeID:           archiveNodeID,
	}, nil
}

func normalizeScheduledRestartDays(days []string) ([]string, error) {
	if len(days) == 0 {
		return nil, nil
	}
	allowed := map[string]bool{
		"mon": true,
		"tue": true,
		"wed": true,
		"thu": true,
		"fri": true,
		"sat": true,
		"sun": true,
	}
	order := []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}
	seen := map[string]bool{}
	for _, day := range days {
		normalized := strings.ToLower(strings.TrimSpace(day))
		if normalized == "" {
			continue
		}
		if !allowed[normalized] {
			return nil, fmt.Errorf("invalid scheduled_restart_days value: %s", day)
		}
		seen[normalized] = true
	}
	out := make([]string, 0, len(seen))
	for _, day := range order {
		if seen[day] {
			out = append(out, day)
		}
	}
	return out, nil
}

func normalizeStreamNodesPayload(input []storage.StreamNode) ([]storage.StreamNode, error) {
	if len(input) == 0 {
		return []storage.StreamNode{}, nil
	}
	out := make([]storage.StreamNode, 0, len(input))
	seen := map[int64]bool{}
	for i, node := range input {
		if node.NodeID <= 0 {
			return nil, fmt.Errorf("invalid node_id at index %d", i)
		}
		if seen[node.NodeID] {
			return nil, fmt.Errorf("duplicate node_id: %d", node.NodeID)
		}
		seen[node.NodeID] = true
		role := normalizeStreamNodeRole(node.Role)
		if role == "" {
			return nil, fmt.Errorf("invalid node role at index %d", i)
		}
		out = append(out, storage.StreamNode{
			NodeID:    node.NodeID,
			Role:      role,
			IsEnabled: node.IsEnabled,
		})
	}
	return out, nil
}

func validateStreamNodeIDs(ctx context.Context, repo *storage.Repository, nodes []storage.StreamNode) error {
	if len(nodes) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(nodes))
	for _, node := range nodes {
		ids = append(ids, node.NodeID)
	}
	return repo.ValidateLBNodeIDs(ctx, ids)
}

func normalizeStreamType(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "live", "radio", "direct_source", "ts_source":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return ""
	}
}

func normalizeStreamSourceType(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "http", "https", "udp", "rtmp", "rtp", "ts":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return ""
	}
}

func normalizeDeliveryMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "direct", "hls", "pts", "ts":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return ""
	}
}

func normalizeStreamNodeRole(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "primary", "backup":
		return strings.ToLower(strings.TrimSpace(v))
	case "cascade":
		// Cascade behaves as backup delivery with LB-specific relay override.
		return "backup"
	default:
		return ""
	}
}

func normalizeContentType(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "live", "vod", "series", "radio":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return ""
	}
}

func normalizeEntityStatus(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "active", "disabled":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return ""
	}
}

func normalizeSlug(v string) string {
	v = strings.TrimSpace(strings.ToLower(v))
	if v == "" {
		return ""
	}
	v = strings.ReplaceAll(v, " ", "-")
	v = regexp.MustCompile(`[^a-z0-9-]+`).ReplaceAllString(v, "-")
	v = regexp.MustCompile(`-+`).ReplaceAllString(v, "-")
	v = strings.Trim(v, "-")
	return v
}

func uniquePositiveInt64(input []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(input))
	for _, id := range input {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func normalizeHostFromRequest(raw string) string {
	host := strings.TrimSpace(strings.Split(strings.TrimSpace(raw), ",")[0])
	if host == "" {
		return ""
	}
	if parsedHost, _, err := net.SplitHostPort(host); err == nil && strings.TrimSpace(parsedHost) != "" {
		return strings.Trim(strings.TrimSpace(parsedHost), "[]")
	}
	return strings.Trim(strings.TrimSpace(host), "[]")
}

func hasLocalCertForHost(host string) bool {
	h := storage.NormalizeDNSHostname(host)
	if h == "" {
		return false
	}
	fullchain := filepath.Join("/app", "deploy", "letsencrypt", "live", h, "fullchain.pem")
	privkey := filepath.Join("/app", "deploy", "letsencrypt", "live", h, "privkey.pem")
	if a, err := os.Stat(fullchain); err == nil && a.Size() > 0 {
		if b, err := os.Stat(privkey); err == nil && b.Size() > 0 {
			return true
		}
	}
	return false
}

func (s *Server) resolveDNSOwnerCandidates(ctx context.Context, ownerUserID int64) []int64 {
	if ownerUserID <= 0 {
		return nil
	}
	owner, err := s.repo.GetUserByID(ctx, ownerUserID)
	if err != nil {
		return []int64{ownerUserID}
	}
	candidates := []int64{owner.ID}
	role := strings.ToUpper(strings.TrimSpace(owner.Role))
	// For subreseller-owned lines, prefer own DNS, then fallback to parent reseller DNS.
	if role == string(RoleSubreseller) && owner.OwnerUserID > 0 {
		candidates = append(candidates, owner.OwnerUserID)
	}
	return candidates
}

type playlistDNSChoice struct {
	Hostname string `json:"hostname"`
	Note     string `json:"note,omitempty"`
	Owner    string `json:"owner,omitempty"`
	State    string `json:"state"`
	Active   bool   `json:"active"`
}

func filterPlaylistDNSChoices(entries []storage.DNSEntry, ownerCandidates []int64, uiHost string, mainPool bool) []playlistDNSChoice {
	uiHost = storage.NormalizeDNSHostname(uiHost)
	eligible := func(entry storage.DNSEntry) (string, bool) {
		if entry.LBNodeID != nil || entry.ProxyNodeID != nil {
			return "", false
		}
		host := storage.NormalizeDNSHostname(entry.Hostname)
		uiHostNorm := storage.NormalizeDNSHostname(uiHost)
		if host == "" || (uiHostNorm != "" && strings.EqualFold(host, uiHostNorm)) {
			return "", false
		}
		return host, true
	}
	ownerID := int64(0)
	if !mainPool {
		for _, id := range ownerCandidates {
			if id <= 0 {
				continue
			}
			for _, entry := range entries {
				host, ok := eligible(entry)
				if !ok || host == "" {
					continue
				}
				if entry.OwnerUserID != nil && *entry.OwnerUserID == id {
					ownerID = id
					break
				}
			}
			if ownerID > 0 {
				break
			}
		}
		if ownerID == 0 {
			return nil
		}
	}
	out := make([]playlistDNSChoice, 0)
	seen := map[string]bool{}
	for _, entry := range entries {
		host, ok := eligible(entry)
		if !ok {
			continue
		}
		if mainPool {
			if entry.OwnerUserID != nil && *entry.OwnerUserID > 0 {
				continue
			}
		} else if entry.OwnerUserID == nil || *entry.OwnerUserID != ownerID {
			continue
		}
		key := strings.ToLower(host)
		if seen[key] {
			continue
		}
		seen[key] = true
		state := strings.ToUpper(strings.TrimSpace(entry.State))
		out = append(out, playlistDNSChoice{
			Hostname: host,
			Note:     strings.TrimSpace(entry.Note),
			Owner:    strings.TrimSpace(entry.OwnerUsername),
			State:    state,
			Active:   state == "ACTIVE",
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		return strings.ToLower(out[i].Hostname) < strings.ToLower(out[j].Hostname)
	})
	return out
}

func mergePlaylistDNSChoices(primary, extra []playlistDNSChoice) []playlistDNSChoice {
	out := make([]playlistDNSChoice, 0, len(primary)+len(extra))
	seen := map[string]bool{}
	add := func(choice playlistDNSChoice) {
		key := strings.ToLower(strings.TrimSpace(choice.Hostname))
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, choice)
	}
	for _, choice := range primary {
		add(choice)
	}
	for _, choice := range extra {
		add(choice)
	}
	return out
}

func playlistDNSChoiceMatches(choices []playlistDNSChoice, requestHost string) string {
	requestHost = strings.ToLower(strings.TrimSpace(requestHost))
	if requestHost == "" {
		return ""
	}
	for _, choice := range choices {
		if strings.EqualFold(choice.Hostname, requestHost) {
			return strings.TrimSpace(choice.Hostname)
		}
	}
	return ""
}

func playlistDNSChoiceHost(choices []playlistDNSChoice, requestHost string) string {
	requestHost = strings.ToLower(strings.TrimSpace(requestHost))
	active := ""
	for _, choice := range choices {
		if requestHost != "" && strings.EqualFold(choice.Hostname, requestHost) {
			return strings.TrimSpace(choice.Hostname)
		}
		if choice.Active && active == "" {
			active = strings.TrimSpace(choice.Hostname)
		}
	}
	if active != "" {
		return active
	}
	if len(choices) > 0 {
		return strings.TrimSpace(choices[0].Hostname)
	}
	return ""
}

func pickOwnerAssignedDNSHost(entries []storage.DNSEntry, ownerIDs []int64, uiHost string) string {
	uiHost = strings.TrimSpace(uiHost)
	for _, ownerID := range ownerIDs {
		if ownerID <= 0 {
			continue
		}
		firstOwned := ""
		for _, entry := range entries {
			if entry.LBNodeID != nil {
				continue
			}
			if entry.OwnerUserID == nil || *entry.OwnerUserID != ownerID {
				continue
			}
			host := storage.NormalizeDNSHostname(entry.Hostname)
			if host == "" {
				continue
			}
			if uiHost != "" && strings.EqualFold(host, storage.NormalizeDNSHostname(uiHost)) {
				continue
			}
			if firstOwned == "" {
				firstOwned = host
			}
			if strings.EqualFold(strings.TrimSpace(entry.State), "ACTIVE") {
				return host
			}
		}
		if firstOwned != "" {
			return firstOwned
		}
	}
	return ""
}

func (s *Server) resolveOwnerAssignedStreamHost(ctx context.Context, ownerUserID int64, uiHost string) string {
	if ownerUserID <= 0 {
		return ""
	}
	candidates := s.resolveDNSOwnerCandidates(ctx, ownerUserID)
	if len(candidates) <= 0 {
		return ""
	}
	entries, err := s.repo.ListDNSEntries(ctx)
	if err != nil {
		return ""
	}
	return pickOwnerAssignedDNSHost(entries, candidates, uiHost)
}

func (s *Server) mainUIDNS(ctx context.Context) string {
	mainCfg := s.readMainSettingsSnapshot()
	uiHost := storage.NormalizeDNSHostname(mainCfg.MainUIDNS)
	if uiHost == "" && ctx != nil {
		if secret, err := s.repo.GetRuntimeSecret(ctx, "main_ui_dns"); err == nil {
			uiHost = storage.NormalizeDNSHostname(secret)
		}
	}
	return uiHost
}

func allPlaylistDNSChoices(entries []storage.DNSEntry, uiHost string, preferredOwnerIDs []int64) []playlistDNSChoice {
	uiHost = storage.NormalizeDNSHostname(uiHost)
	type rankedChoice struct {
		choice  playlistDNSChoice
		ownerID int64
	}
	out := make([]rankedChoice, 0)
	seen := map[string]bool{}
	for _, entry := range entries {
		if entry.LBNodeID != nil || entry.ProxyNodeID != nil {
			continue
		}
		host := storage.NormalizeDNSHostname(entry.Hostname)
		if host == "" || (uiHost != "" && strings.EqualFold(host, uiHost)) {
			continue
		}
		key := strings.ToLower(host)
		if seen[key] {
			continue
		}
		seen[key] = true
		state := strings.ToUpper(strings.TrimSpace(entry.State))
		ownerID := int64(0)
		if entry.OwnerUserID != nil && *entry.OwnerUserID > 0 {
			ownerID = *entry.OwnerUserID
		}
		out = append(out, rankedChoice{
			ownerID: ownerID,
			choice: playlistDNSChoice{
				Hostname: host,
				Note:     strings.TrimSpace(entry.Note),
				Owner:    strings.TrimSpace(entry.OwnerUsername),
				State:    state,
				Active:   state == "ACTIVE",
			},
		})
	}
	rank := func(ownerID int64) int {
		if ownerID > 0 {
			for i, id := range preferredOwnerIDs {
				if id == ownerID {
					return i
				}
			}
			return 2000
		}
		return 1000
	}
	sort.SliceStable(out, func(i, j int) bool {
		left := rank(out[i].ownerID)
		right := rank(out[j].ownerID)
		if left != right {
			return left < right
		}
		if left >= 2000 && !strings.EqualFold(out[i].choice.Owner, out[j].choice.Owner) {
			return strings.ToLower(out[i].choice.Owner) < strings.ToLower(out[j].choice.Owner)
		}
		if out[i].choice.Active != out[j].choice.Active {
			return out[i].choice.Active
		}
		return strings.ToLower(out[i].choice.Hostname) < strings.ToLower(out[j].choice.Hostname)
	})
	choices := make([]playlistDNSChoice, 0, len(out))
	for _, item := range out {
		choices = append(choices, item.choice)
	}
	return choices
}

func (s *Server) playlistDNSChoices(ctx context.Context, lineOwnerID int64, includeAll bool) []playlistDNSChoice {
	entries, err := s.repo.ListDNSEntries(ctx)
	if err != nil {
		return nil
	}
	uiHost := s.mainUIDNS(ctx)
	if includeAll {
		return allPlaylistDNSChoices(entries, uiHost, s.resolveDNSOwnerCandidates(ctx, lineOwnerID))
	}
	if lineOwnerID > 0 {
		if owner, ownerErr := s.repo.GetUserByID(ctx, lineOwnerID); ownerErr == nil {
			role := strings.ToUpper(strings.TrimSpace(owner.Role))
			if role == string(RoleReseller) || role == string(RoleSubreseller) {
				owned := filterPlaylistDNSChoices(entries, s.resolveDNSOwnerCandidates(ctx, lineOwnerID), uiHost, false)
				allowMain := false
				if settings, settingsErr := s.repo.GetResellerSettings(ctx, lineOwnerID); settingsErr == nil {
					allowMain = settings.AllowMainPlaylistDNS
				}
				if !allowMain {
					return owned
				}
				return mergePlaylistDNSChoices(owned, filterPlaylistDNSChoices(entries, nil, uiHost, true))
			}
		}
	}
	return filterPlaylistDNSChoices(entries, nil, uiHost, true)
}

func (s *Server) playlistBaseOverride(r *http.Request, lineOwnerID int64, scheme, fallback string) string {
	if r == nil || r.URL == nil {
		return fallback
	}
	host := storage.NormalizeDNSHostname(r.URL.Query().Get("dns_host"))
	if host == "" {
		return fallback
	}
	includeAll := false
	if user, ok := userFromContext(r.Context()); ok && isAdmin(user) {
		includeAll = true
	}
	for _, choice := range s.playlistDNSChoices(r.Context(), lineOwnerID, includeAll) {
		if strings.EqualFold(choice.Hostname, host) {
			return s.playlistBaseForHost(choice.Hostname, scheme)
		}
	}
	return fallback
}

func (s *Server) playlistBaseForHost(host, scheme string) string {
	if normalized := storage.NormalizeDNSHostname(host); normalized != "" {
		host = normalized
	} else {
		host = strings.TrimSpace(host)
	}
	scheme = normalizePlaybackScheme(scheme)
	if scheme == "" {
		scheme = "https"
	}
	if scheme == "https" && !hasLocalCertForHost(host) {
		scheme = "http"
	}
	mainCfg := s.readMainSettingsSnapshot()
	port := strings.TrimSpace(mainCfg.StreamHTTPPort)
	defaultPort := "80"
	if scheme == "https" {
		port = strings.TrimSpace(mainCfg.StreamHTTPSPort)
		defaultPort = "443"
	}
	if port == "" {
		port = defaultPort
	}
	if port == defaultPort {
		return fmt.Sprintf("%s://%s", scheme, host)
	}
	return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, port))
}

func (s *Server) resolveStreamHostFromRequestWithOwner(r *http.Request, ownerUserID int64) string {
	mainCfg := s.readMainSettingsSnapshot()
	streamHost := storage.NormalizeDNSHostname(mainCfg.PublicDomain)
	if streamHost == "" {
		streamHost = storage.NormalizeDNSHostname(s.cfg.PublicDomain)
	}
	uiHost := storage.NormalizeDNSHostname(s.mainUIDNS(r.Context()))
	requestHost := normalizeHostFromRequest(r.Header.Get("X-Forwarded-Host"))
	if requestHost == "" {
		requestHost = normalizeHostFromRequest(r.Host)
	}
	if match := playlistDNSChoiceMatches(s.playlistDNSChoices(r.Context(), ownerUserID, true), requestHost); match != "" {
		return match
	}
	if chosen := playlistDNSChoiceHost(s.playlistDNSChoices(r.Context(), ownerUserID, false), ""); chosen != "" {
		return chosen
	}
	if ownerHost := s.resolveOwnerAssignedStreamHost(r.Context(), ownerUserID, uiHost); ownerHost != "" {
		return ownerHost
	}
	requestHost = normalizeHostFromRequest(r.Header.Get("X-Forwarded-Host"))
	if requestHost == "" {
		requestHost = normalizeHostFromRequest(r.Host)
	}
	allowedStreamHosts := map[string]bool{}
	if streamHost != "" {
		allowedStreamHosts[strings.ToLower(streamHost)] = true
	}
	if entries, err := s.repo.ListDNSEntries(r.Context()); err == nil {
		for _, entry := range entries {
			if entry.LBNodeID != nil {
				continue
			}
			if entry.OwnerUserID != nil {
				continue
			}
			host := strings.TrimSpace(entry.Hostname)
			if host == "" {
				continue
			}
			if strings.EqualFold(host, uiHost) {
				continue
			}
			if mainCfg.EnableSSL && !hasLocalCertForHost(host) {
				continue
			}
			allowedStreamHosts[strings.ToLower(host)] = true
		}
	}
	requestHostLower := strings.ToLower(strings.TrimSpace(requestHost))
	if requestHostLower != "" && requestHostLower != strings.ToLower(uiHost) && allowedStreamHosts[requestHostLower] {
		return requestHost
	}
	if streamHost != "" {
		return streamHost
	}
	if requestHost != "" {
		return requestHost
	}
	return "localhost"
}

func (s *Server) resolveStreamHostFromRequest(r *http.Request) string {
	return s.resolveStreamHostFromRequestWithOwner(r, 0)
}

func (s *Server) buildRequestBaseURLWithOwner(r *http.Request, ownerUserID int64) string {
	return s.buildPublicBaseURLWithOwnerScheme(r, ownerUserID, s.playbackSchemeFromRequest(r))
}

func (s *Server) buildRequestBaseURL(r *http.Request) string {
	return s.buildRequestBaseURLWithOwner(r, 0)
}

func (s *Server) buildPlaylistURLFromRequestWithOwner(r *http.Request, key string, ownerUserID int64) string {
	return s.buildRequestBaseURLWithOwner(r, ownerUserID) + "/p/" + key
}

func (s *Server) buildPlaylistURLFromRequest(r *http.Request, key string) string {
	return s.buildPlaylistURLFromRequestWithOwner(r, key, 0)
}

func (s *Server) buildXMLTVURLWithUserFromRequestWithOwner(r *http.Request, username, password string, ownerUserID int64) string {
	base := s.buildRequestBaseURLWithOwner(r, ownerUserID) + "/xmltv.php"
	q := neturl.Values{}
	q.Set("username", strings.TrimSpace(username))
	q.Set("password", strings.TrimSpace(password))
	return base + "?" + q.Encode()
}

func (s *Server) buildXMLTVURLWithUserFromRequest(r *http.Request, username, password string) string {
	return s.buildXMLTVURLWithUserFromRequestWithOwner(r, username, password, 0)
}

func (s *Server) buildXMLTVURLWithKeyFromRequestWithOwner(r *http.Request, key string, ownerUserID int64) string {
	base := s.buildRequestBaseURLWithOwner(r, ownerUserID) + "/xmltv.php"
	q := neturl.Values{}
	q.Set("key", strings.TrimSpace(key))
	return base + "?" + q.Encode()
}

func (s *Server) buildXMLTVURLWithKeyFromRequest(r *http.Request, key string) string {
	return s.buildXMLTVURLWithKeyFromRequestWithOwner(r, key, 0)
}

func (s *Server) runDNSRotateScheduler() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		s.runDNSRotateSchedulerPass(context.Background())
	}
}

func (s *Server) runDNSRotateSchedulerPass(ctx context.Context) {
	s.dnsRotateMu.Lock()
	defer s.dnsRotateMu.Unlock()

	settings, err := s.repo.ListDNSRotateSettings(ctx)
	if err != nil {
		return
	}

	now := time.Now().UTC()
	for _, setting := range settings {
		if !setting.Enabled || setting.IntervalMinutes <= 0 {
			continue
		}
		interval := time.Duration(setting.IntervalMinutes) * time.Minute
		if setting.LastRotatedAt != nil && now.Sub(setting.LastRotatedAt.UTC()) < interval {
			continue
		}
		scope, lbNodeID, parseErr := s.resolveDNSNodeScope(ctx, setting.NodeScope)
		if parseErr != nil {
			continue
		}
		if _, _, rotErr := s.rotateDNSScope(ctx, scope, lbNodeID); rotErr != nil {
			continue
		}
		var scopeActive *storage.DNSEntry
		items, listErr := s.repo.ListDNSEntries(ctx)
		if listErr == nil {
			for i := range items {
				item := items[i]
				if !strings.EqualFold(strings.TrimSpace(item.State), "ACTIVE") {
					continue
				}
				if strings.HasPrefix(scope, "proxy:") {
					proxyID, _ := strconv.ParseInt(strings.TrimPrefix(scope, "proxy:"), 10, 64)
					if item.ProxyNodeID != nil && *item.ProxyNodeID == proxyID {
						scopeActive = &item
						break
					}
					continue
				}
				if lbNodeID == nil && item.LBNodeID == nil && item.ProxyNodeID == nil {
					if item.OwnerUserID != nil {
						continue
					}
					scopeActive = &item
					break
				}
				if lbNodeID != nil && item.LBNodeID != nil && *item.LBNodeID == *lbNodeID {
					scopeActive = &item
					break
				}
			}
		}
		if scopeActive != nil {
			if syncErr := s.syncPublicDomainToDNSEntry(ctx, *scopeActive); syncErr != nil {
				log.Printf("warning: dns scheduler sync failed scope=%s hostname=%s err=%v", setting.NodeScope, strings.TrimSpace(scopeActive.Hostname), syncErr)
			}
		}
		_ = s.repo.TouchDNSRotateSetting(ctx, setting.NodeScope, now)
	}
}

func (s *Server) syncPublicDomainToDNSEntry(ctx context.Context, entry storage.DNSEntry) error {
	if entry.ProxyNodeID != nil && *entry.ProxyNodeID > 0 {
		// Proxy DNS activation must never mutate MAIN/LB PUBLIC_DOMAIN env.
		return nil
	}
	if entry.OwnerUserID != nil && *entry.OwnerUserID > 0 {
		// Ownership-only DNS entries must not mutate MAIN/LB PUBLIC_DOMAIN env.
		return nil
	}
	hostname := storage.NormalizeDNSHostname(entry.Hostname)
	if hostname == "" {
		return fmt.Errorf("empty hostname")
	}
	quotedHost := shellSingleQuote(hostname)
	if entry.LBNodeID != nil && *entry.LBNodeID > 0 && !s.isMainDeliveryNodeID(ctx, *entry.LBNodeID) {
		lbID := *entry.LBNodeID
		aliasesCSV := s.buildLBDNSAliasesCSV(ctx, lbID, hostname)
		quotedAliases := shellSingleQuote(aliasesCSV)
		remoteBody := "set -e; cd /root/kalyx; f=.env; " +
			"upsert(){ k=\"$1\"; v=\"$2\"; if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; else echo \"${k}=${v}\" >> \"$f\"; fi; }; " +
			"upsert PUBLIC_DOMAIN ${DNS_HOST}; upsert LB_DNS_ALIASES \"${DNS_ALIASES}\"; chmod +x scripts/*.sh; KALYX_RECONCILE_QUICK=1 bash scripts/reconcile.sh"
		remoteCmd := "bash -lc " + shellSingleQuote("DNS_HOST="+quotedHost+"; DNS_ALIASES="+quotedAliases+"; "+remoteBody)
		_, err := s.runLBSSH(ctx, lbID, remoteCmd, 6*time.Minute)
		return err
	}

	mainAliasesCSV := s.buildMainDNSAliasesCSV(ctx, hostname)
	quotedMainAliases := shellSingleQuote(mainAliasesCSV)
	mainBody := "set -e; cd /app; f=.env; " +
		"upsert(){ k=\"$1\"; v=\"$2\"; if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; else echo \"${k}=${v}\" >> \"$f\"; fi; }; " +
		"upsert PUBLIC_DOMAIN ${DNS_HOST}; upsert MAIN_UI_DNS ${DNS_HOST}; upsert MAIN_DNS_ALIASES \"${DNS_ALIASES}\"; chmod +x scripts/*.sh; KALYX_RECONCILE_QUICK=1 bash scripts/reconcile.sh"
	mainCmd := "bash -lc " + shellSingleQuote("DNS_HOST="+quotedHost+"; DNS_ALIASES="+quotedMainAliases+"; "+mainBody)
	_ = s.repo.UpsertRuntimeSecret(ctx, "main_ui_dns", hostname)
	go func(selectedHost, cmd string) {
		if _, err := s.runMainLocalApply(context.Background(), cmd, 6*time.Minute); err != nil {
			log.Printf("warning: failed to apply rotated public domain=%q: %v", selectedHost, err)
		}
	}(hostname, mainCmd)
	return nil
}

func (s *Server) resolveDNSNodeScope(ctx context.Context, nodeScope string) (string, *int64, error) {
	scope := strings.TrimSpace(strings.ToLower(nodeScope))
	if scope == "" || scope == "main" {
		return "main", nil, nil
	}
	if strings.HasPrefix(scope, "lb:") {
		lbID, err := parseLBServerID(scope)
		if err != nil {
			return "", nil, err
		}
		return scope, &lbID, nil
	}
	if strings.HasPrefix(scope, "proxy:") {
		proxyID, err := strconv.ParseInt(strings.TrimPrefix(scope, "proxy:"), 10, 64)
		if err != nil || proxyID <= 0 {
			return "", nil, fmt.Errorf("invalid proxy scope")
		}
		if _, proxyErr := s.repo.GetProxyNodeByID(ctx, proxyID); proxyErr != nil {
			return "", nil, proxyErr
		}
		return fmt.Sprintf("proxy:%d", proxyID), nil, nil
	}
	lbID, err := s.resolveLBNodeIDByName(ctx, scope)
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("lb:%d", lbID), &lbID, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

var authenticatePanelUser = func(s *Server, ctx context.Context, username, password string) (storage.AuthUser, error) {
	return s.repo.AuthenticateUser(ctx, username, password)
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.authenticatePanelRequest(w, r)
		if !ok {
			return
		}
		ctx := context.WithValue(r.Context(), requestUserKey, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func userFromContext(ctx context.Context) (RequestUser, bool) {
	user, ok := ctx.Value(requestUserKey).(RequestUser)
	return user, ok
}

func canManageLines(user RequestUser) bool {
	return user.Role == RoleAdmin || user.Role == RoleReseller || user.Role == RoleSubreseller
}

func isAdmin(user RequestUser) bool {
	return user.Role == RoleAdmin
}

func canShowPassword(user RequestUser) bool {
	return canManageLines(user)
}

func canAccessLine(user RequestUser, lineOwnerID int64) bool {
	if user.Role == RoleAdmin {
		return true
	}
	return resolveOwnerResellerID(user, 0) == lineOwnerID
}

func isAllowedExpiry(expiresAt time.Time) bool {
	now := time.Now()
	if expiresAt.Before(now) {
		return false
	}
	return true
}

func shouldPromoteDemoToActive(status string, expiresAt *time.Time, now time.Time) bool {
	if !strings.EqualFold(strings.TrimSpace(status), "DEMO") {
		return false
	}
	if expiresAt == nil {
		return true
	}
	return expiresAt.After(now.Add(24 * time.Hour))
}

func isAllowedMonths(v int) bool {
	return v == 1 || v == 2 || v == 3 || v == 6 || v == 12
}

func resolveLineExtendPackage(code string) (months int, test24h bool, connectionIncrement int, ok bool) {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "demo_24h", "full_24h":
		return 0, true, 0, true
	case "full_1m":
		return 1, false, 0, true
	case "full_1m_2conn":
		return 1, false, 2, true
	case "add_1conn":
		return 0, false, 1, true
	case "add_2conn":
		return 0, false, 2, true
	case "full_2m":
		return 2, false, 0, true
	case "full_3m":
		return 3, false, 0, true
	case "full_6m":
		return 6, false, 0, true
	case "full_6m_2conn":
		return 6, false, 2, true
	case "full_6m_3conn":
		return 6, false, 3, true
	case "full_1y":
		return 12, false, 0, true
	case "full_1y_2conn":
		return 12, false, 2, true
	case "full_1y_3conn":
		return 12, false, 3, true
	default:
		return 0, false, 0, false
	}
}

func resolveLineExtendPackageCode(months int, test24h bool, connectionIncrement int) string {
	if test24h {
		if connectionIncrement >= 2 {
			return "add_2conn"
		}
		if connectionIncrement == 1 {
			return "add_1conn"
		}
		return "full_24h"
	}
	switch {
	case months == 1 && connectionIncrement == 2:
		return "full_1m_2conn"
	case months == 6 && connectionIncrement == 2:
		return "full_6m_2conn"
	case months == 6 && connectionIncrement == 3:
		return "full_6m_3conn"
	case months == 12 && connectionIncrement == 2:
		return "full_1y_2conn"
	case months == 12 && connectionIncrement == 3:
		return "full_1y_3conn"
	case months == 1:
		return "full_1m"
	case months == 2:
		return "full_2m"
	case months == 3:
		return "full_3m"
	case months == 6:
		return "full_6m"
	case months == 12:
		return "full_1y"
	case connectionIncrement >= 2:
		return "add_2conn"
	case connectionIncrement == 1:
		return "add_1conn"
	default:
		return ""
	}
}

func isValidRole(role string) bool {
	return role == string(RoleAdmin) || role == string(RoleReseller) || role == string(RoleSubreseller) || role == string(RoleClient)
}

func ownerScope(user RequestUser) *int64 {
	if user.Role == RoleAdmin {
		return nil
	}
	owner := resolveOwnerResellerID(user, 0)
	return &owner
}

func resolveOwnerResellerID(user RequestUser, requested int64) int64 {
	if user.Role == RoleAdmin {
		if requested > 0 {
			return requested
		}
		return user.ID
	}
	if user.Role == RoleSubreseller {
		return user.ID
	}
	if user.Role == RoleReseller {
		if requested > 0 {
			return requested
		}
		return user.ID
	}
	return user.ID
}

func extractLineID(path string) (int64, error) {
	trimmed := strings.TrimPrefix(path, "/api/lines/")
	trimmed = strings.TrimSuffix(trimmed, "/password")
	trimmed = strings.TrimSuffix(trimmed, "/extend")
	trimmed = strings.TrimSuffix(trimmed, "/kill")
	trimmed = strings.TrimSuffix(trimmed, "/reset-isp")
	trimmed = strings.TrimSuffix(trimmed, "/bouquets")
	trimmed = strings.TrimSuffix(trimmed, "/playlist/m3u")
	trimmed = strings.TrimSuffix(trimmed, "/playlist-key/regenerate")
	trimmed = strings.TrimSuffix(trimmed, "/playlist-key")
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		return 0, fmt.Errorf("missing line id")
	}
	id, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func extractID(path string, prefix string) (int64, error) {
	trimmed := strings.TrimPrefix(path, prefix)
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		return 0, fmt.Errorf("missing id")
	}
	return strconv.ParseInt(trimmed, 10, 64)
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		duration := time.Since(start).Milliseconds()
		if r.URL.Path == "/player_api.php" {
			q := r.URL.Query()
			safe := neturl.Values{}
			for key, vals := range q {
				if strings.EqualFold(key, "password") {
					safe.Set(key, "***")
					continue
				}
				for _, v := range vals {
					safe.Add(key, v)
				}
			}
			log.Printf(
				"method=%s path=%s action=%s query=%s ua=%q duration_ms=%d",
				r.Method,
				r.URL.Path,
				strings.TrimSpace(q.Get("action")),
				safe.Encode(),
				strings.TrimSpace(r.UserAgent()),
				duration,
			)
			return
		}
		log.Printf("method=%s path=%s duration_ms=%d", r.Method, r.URL.Path, duration)
	})
}

type ipCountPair struct {
	IP    string
	Count int
}

func sortIPCountPairs(counts map[string]int) []ipCountPair {
	out := make([]ipCountPair, 0, len(counts))
	for ip, count := range counts {
		ip = normalizeDisplayIP(ip)
		if ip == "" {
			continue
		}
		out = append(out, ipCountPair{IP: ip, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count == out[j].Count {
			return out[i].IP < out[j].IP
		}
		return out[i].Count > out[j].Count
	})
	return out
}

func normalizeDisplayIP(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if strings.Contains(v, "/") {
		if ip, _, err := net.ParseCIDR(v); err == nil && ip != nil {
			return ip.String()
		}
	}
	if ip := net.ParseIP(v); ip != nil {
		return ip.String()
	}
	if host, _, err := net.SplitHostPort(v); err == nil {
		host = strings.TrimSpace(host)
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
	}
	return v
}

func clientIP(r *http.Request) string {
	normalize := func(raw string) string {
		v := strings.TrimSpace(raw)
		if v == "" {
			return ""
		}
		if strings.Contains(v, "/") {
			if ip, _, err := net.ParseCIDR(v); err == nil && ip != nil {
				return ip.String()
			}
		}
		if ip := net.ParseIP(v); ip != nil {
			return ip.String()
		}
		if host, _, err := net.SplitHostPort(v); err == nil {
			host = strings.TrimSpace(host)
			if ip := net.ParseIP(host); ip != nil {
				return ip.String()
			}
		}
		return ""
	}
	pickBest := func(raw string) string {
		firstValid := ""
		for _, part := range strings.Split(strings.TrimSpace(raw), ",") {
			ipRaw := normalize(part)
			if ipRaw == "" {
				continue
			}
			if firstValid == "" {
				firstValid = ipRaw
			}
			ip := net.ParseIP(ipRaw)
			if ip == nil {
				continue
			}
			// Prefer globally routable IP when chain includes private proxy hops.
			if ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
				return ipRaw
			}
		}
		return firstValid
	}
	for _, key := range []string{
		"CF-Connecting-IP",
		"X-Forwarded-For",
		"X-Real-IP",
		"True-Client-IP",
		"X-Client-IP",
	} {
		if ip := pickBest(r.Header.Get(key)); ip != "" {
			return ip
		}
	}
	if ip := pickBest(r.RemoteAddr); ip != "" {
		return ip
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (s *Server) lookupGeoIPContext(ipRaw string) (string, int64) {
	info := s.lookupGeoIPInfo(ipRaw)
	return info.Country, info.ASN
}

func (s *Server) lookupGeoIPInfo(ipRaw string) geoIPLookupInfo {
	ipRaw = strings.TrimSpace(ipRaw)
	if ipRaw == "" {
		return geoIPLookupInfo{}
	}
	ip := net.ParseIP(ipRaw)
	if ip == nil {
		return geoIPLookupInfo{}
	}
	key := ip.String()
	now := time.Now().UTC()
	s.geoIPCacheMu.RLock()
	cached, ok := s.geoIPCache[key]
	s.geoIPCacheMu.RUnlock()
	if ok && now.Sub(cached.CheckedAt) <= 15*time.Minute {
		return cached
	}

	out := geoIPLookupInfo{}
	if db := s.getGeoIPReader([]string{
		"/app/data/geoip/GeoLite2-ASN.mmdb",
		"/app/data/geoip/GeoIP2-ISP.mmdb",
		"/app/data/geoip/GeoIP2-Connection-Type.mmdb",
	}); db != nil {
		if rec, err := db.ASN(ip); err == nil && rec != nil {
			out.ASN = int64(rec.AutonomousSystemNumber)
			out.ISP = strings.TrimSpace(rec.AutonomousSystemOrganization)
		}
	}
	if db := s.getGeoIPReader([]string{
		"/app/data/geoip/GeoIP2-ISP.mmdb",
	}); db != nil {
		if rec, err := db.ISP(ip); err == nil && rec != nil {
			if v := strings.TrimSpace(rec.ISP); v != "" {
				out.ISP = v
			} else if v := strings.TrimSpace(rec.Organization); v != "" {
				out.ISP = v
			}
		}
	}
	if db := s.getGeoIPReader([]string{
		"/app/data/geoip/GeoLite2-City.mmdb",
		"/app/data/geoip/GeoIP2-City.mmdb",
	}); db != nil {
		if rec, err := db.City(ip); err == nil && rec != nil {
			if len(rec.City.Names) > 0 {
				if v := strings.TrimSpace(rec.City.Names["en"]); v != "" {
					out.City = v
				}
			}
			if out.City == "" {
				for _, v := range rec.City.Names {
					name := strings.TrimSpace(v)
					if name != "" {
						out.City = name
						break
					}
				}
			}
			if out.Country == "" {
				out.Country = strings.TrimSpace(strings.ToUpper(rec.Country.IsoCode))
			}
		}
	}
	if db := s.getGeoIPReader([]string{
		"/app/data/geoip/GeoLite2-Country.mmdb",
		"/app/data/geoip/GeoIP2-Country.mmdb",
	}); db != nil {
		if rec, err := db.Country(ip); err == nil && rec != nil {
			out.Country = strings.TrimSpace(strings.ToUpper(rec.Country.IsoCode))
		}
	}
	out.CheckedAt = now
	s.geoIPCacheMu.Lock()
	if len(s.geoIPCache) > 20000 {
		s.geoIPCache = map[string]geoIPLookupInfo{}
	}
	s.geoIPCache[key] = out
	s.geoIPCacheMu.Unlock()
	return out
}

func (s *Server) getGeoIPReader(paths []string) *geoip2.Reader {
	for _, p := range paths {
		path := strings.TrimSpace(p)
		if path == "" {
			continue
		}
		s.geoIPReadersMu.RLock()
		if db, ok := s.geoIPReaders[path]; ok && db != nil {
			s.geoIPReadersMu.RUnlock()
			return db
		}
		s.geoIPReadersMu.RUnlock()
		if _, err := os.Stat(path); err != nil {
			continue
		}
		db, err := geoip2.Open(path)
		if err != nil {
			continue
		}
		s.geoIPReadersMu.Lock()
		if existing, ok := s.geoIPReaders[path]; ok && existing != nil {
			s.geoIPReadersMu.Unlock()
			_ = db.Close()
			return existing
		}
		s.geoIPReaders[path] = db
		s.geoIPReadersMu.Unlock()
		return db
	}
	return nil
}

func preferredGeoName(names map[string]string, fallbackCode string) string {
	if len(names) > 0 {
		if v := strings.TrimSpace(names["en"]); v != "" {
			return v
		}
		keys := make([]string, 0, len(names))
		for k := range names {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if v := strings.TrimSpace(names[k]); v != "" {
				return v
			}
		}
	}
	return strings.TrimSpace(fallbackCode)
}

func (s *Server) loadGatewayGeoCountryCatalog(ctx context.Context) ([]gatewayGeoContinent, error) {
	now := time.Now().UTC()
	s.geoCatalogMu.RLock()
	if len(s.geoCountryCatalog) > 0 && now.Sub(s.geoCatalogLoaded) <= 12*time.Hour {
		out := make([]gatewayGeoContinent, len(s.geoCountryCatalog))
		copy(out, s.geoCountryCatalog)
		s.geoCatalogMu.RUnlock()
		return out, nil
	}
	s.geoCatalogMu.RUnlock()

	_ = ctx
	dbPath := ""
	for _, p := range []string{
		"/app/data/geoip/GeoLite2-Country.mmdb",
		"/app/data/geoip/GeoIP2-Country.mmdb",
	} {
		if _, err := os.Stat(p); err == nil {
			dbPath = p
			break
		}
	}
	if dbPath == "" {
		return nil, fmt.Errorf("country geoip database not found")
	}
	reader, err := maxminddb.Open(dbPath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	type countryRecord struct {
		Continent struct {
			Code  string            `maxminddb:"code"`
			Names map[string]string `maxminddb:"names"`
		} `maxminddb:"continent"`
		Country struct {
			ISOCode string            `maxminddb:"iso_code"`
			Names   map[string]string `maxminddb:"names"`
		} `maxminddb:"country"`
	}

	continents := map[string]gatewayGeoContinent{}
	countryByContinent := map[string]map[string]string{}
	networks := reader.Networks(maxminddb.SkipAliasedNetworks)
	for networks.Next() {
		var rec countryRecord
		_, err := networks.Network(&rec)
		if err != nil {
			continue
		}
		contCode := strings.ToUpper(strings.TrimSpace(rec.Continent.Code))
		countryCode := strings.ToUpper(strings.TrimSpace(rec.Country.ISOCode))
		if contCode == "" || countryCode == "" {
			continue
		}
		if _, ok := countryByContinent[contCode]; !ok {
			countryByContinent[contCode] = map[string]string{}
		}
		if _, ok := continents[contCode]; !ok {
			continents[contCode] = gatewayGeoContinent{
				Code:      contCode,
				Name:      preferredGeoName(rec.Continent.Names, contCode),
				Countries: []gatewayGeoCountry{},
			}
		}
		if _, exists := countryByContinent[contCode][countryCode]; !exists {
			countryByContinent[contCode][countryCode] = preferredGeoName(rec.Country.Names, countryCode)
		}
	}
	if err := networks.Err(); err != nil {
		return nil, err
	}

	out := make([]gatewayGeoContinent, 0, len(continents))
	for contCode, cont := range continents {
		countries := make([]gatewayGeoCountry, 0, len(countryByContinent[contCode]))
		for code, name := range countryByContinent[contCode] {
			countries = append(countries, gatewayGeoCountry{
				Code: code,
				Name: name,
			})
		}
		sort.Slice(countries, func(i, j int) bool {
			if countries[i].Name == countries[j].Name {
				return countries[i].Code < countries[j].Code
			}
			return countries[i].Name < countries[j].Name
		})
		cont.Countries = countries
		out = append(out, cont)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Code < out[j].Code
		}
		return out[i].Name < out[j].Name
	})

	s.geoCatalogMu.Lock()
	s.geoCountryCatalog = make([]gatewayGeoContinent, len(out))
	copy(s.geoCountryCatalog, out)
	s.geoCatalogLoaded = now
	s.geoCatalogMu.Unlock()
	return out, nil
}

func (s *Server) validateInternalToken(r *http.Request) bool {
	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if s.cfg.InternalAPIToken == "" {
		return false
	}
	return token != "" && token == s.cfg.InternalAPIToken
}

func (s *Server) validateRotateToken(r *http.Request) bool {
	token := strings.TrimSpace(r.Header.Get("X-Kalyx-Rotate-Token"))
	if token == "" {
		token = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	if token == "" {
		token = strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}
	if token == "" {
		return false
	}

	candidates := []string{}
	addCandidate := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		for _, c := range candidates {
			if c == v {
				return
			}
		}
		candidates = append(candidates, v)
	}

	if dbToken, err := s.repo.GetRuntimeSecret(r.Context(), "ip_pool_rotate_token"); err == nil {
		addCandidate(dbToken)
	}
	bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if dbToken, err := s.repo.GetRuntimeSecret(bgCtx, "ip_pool_rotate_token"); err == nil {
		addCandidate(dbToken)
	}
	addCandidate(s.cfg.RotateAPIToken)
	addCandidate(s.cfg.InternalAPIToken)

	for _, c := range candidates {
		if token == c {
			return true
		}
	}
	return false
}

func generateSecureToken(size int) (string, error) {
	if size <= 0 {
		size = 32
	}
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Server) buildPlaybackURL(ctx context.Context, line storage.Line, streamID string, targets []storage.DeliveryTarget, userAgent string) (string, error) {
	return s.buildPlaybackURLWithTargetMode(ctx, line, streamID, targets, false, userAgent)
}

func (s *Server) buildPlaybackURLDirect(ctx context.Context, line storage.Line, streamID string, targets []storage.DeliveryTarget, userAgent string) (string, error) {
	return s.buildPlaybackURLWithTargetMode(ctx, line, streamID, targets, true, userAgent)
}

func (s *Server) buildPlaybackURLWithTargetMode(ctx context.Context, line storage.Line, streamID string, targets []storage.DeliveryTarget, directTarget bool, userAgent string) (string, error) {
	return s.buildPlaybackURLWithTargetPathAndTTL(
		ctx,
		line,
		streamID,
		targets,
		directTarget,
		userAgent,
		"live",
		time.Duration(s.cfg.PlaybackJWTTTLSec)*time.Second,
	)
}

func (s *Server) buildPlaybackURLWithTargetPathAndTTL(ctx context.Context, line storage.Line, streamID string, targets []storage.DeliveryTarget, directTarget bool, userAgent string, pathPrefix string, jwtTTL time.Duration) (string, error) {
	target := selectStickyWeightedTarget(line.ID, streamID, targets)
	lbBaseURL := s.lbBaseURLFromDeliveryTarget(target)
	uaHash := ""
	if line.UALockEnabled {
		bindUA := strings.TrimSpace(line.FirstUserAgent)
		if bindUA == "" {
			bindUA = strings.TrimSpace(userAgent)
		}
		uaHash = security.PlaybackUserAgentHash(bindUA)
	}
	if jwtTTL <= 0 {
		jwtTTL = time.Duration(s.cfg.PlaybackJWTTTLSec) * time.Second
	}
	jwtToken, err := security.SignPlaybackJWT(
		s.cfg.JWTSignKey,
		line.ID,
		streamID,
		line.MaxConnections,
		target.LBID,
		lbBaseURL,
		uaHash,
		jwtTTL,
	)
	if err != nil {
		return "", err
	}
	mainCfg := s.readMainSettingsSnapshot()
	sslEnabled := mainCfg.EnableSSL
	scheme := "http"
	if sslEnabled {
		scheme = "https"
	}
	address := s.resolvePublicAddress("", sslEnabled)
	if !directTarget {
		if streamHost, _, streamErr := s.repo.ResolveLineStreamDNSHost(ctx, line.ID); streamErr == nil && strings.TrimSpace(streamHost) != "" {
			useSSL := sslEnabled && hasLocalCertForHost(streamHost)
			address = s.resolvePublicAddress(strings.TrimSpace(streamHost), useSSL)
			if !useSSL {
				scheme = "http"
			}
		} else if ownerHost := s.resolveOwnerAssignedStreamHost(ctx, line.OwnerResellerID, ""); strings.TrimSpace(ownerHost) != "" {
			useSSL := sslEnabled && hasLocalCertForHost(ownerHost)
			address = s.resolvePublicAddress(strings.TrimSpace(ownerHost), useSSL)
			if !useSSL {
				scheme = "http"
			}
		}
	}
	if directTarget {
		address = s.resolvePublicAddress(strings.TrimSpace(target.Address), sslEnabled)
	}
	prefix := strings.Trim(strings.TrimSpace(pathPrefix), "/")
	if prefix == "" {
		prefix = "live"
	}
	return scheme + "://" + address + "/" + prefix + "/" + jwtToken + "/" + streamID + ".m3u8", nil
}

func (s *Server) vodPlaybackJWTTTL() time.Duration {
	ttlSec := s.cfg.VODPlaybackJWTTTLSec
	if ttlSec <= 0 {
		ttlSec = s.cfg.PlaybackJWTTTLSec
	}
	if ttlSec <= 0 {
		ttlSec = 14400
	}
	return time.Duration(ttlSec) * time.Second
}

func (s *Server) buildXtreamFastPlaybackURL(ctx context.Context, line storage.Line, streamID string, targets []storage.DeliveryTarget, userAgent string) (string, error) {
	target := selectStickyWeightedTarget(line.ID, streamID, targets)
	lbID := strings.TrimSpace(target.LBID)
	lbBaseURL := strings.TrimSpace(s.lbBaseURLFromDeliveryTarget(target))
	// Prefer stream-aware routing for Xtream direct redirects, so we pick the LB
	// where this stream is assigned/running instead of generic weighted selection.
	fastScheme := "http"
	if s.cfg.EnableSSL {
		fastScheme = "https"
	}
	if resolved, err := s.resolveLiveRedirectTargetCached(ctx, streamID, lbID, line.FirstCountry, fastScheme); err == nil && strings.TrimSpace(resolved) != "" {
		lbBaseURL = strings.TrimSpace(resolved)
		// Keep lb_id optional in this path to avoid strict mismatch when target is
		// resolved dynamically by stream assignment/runtime.
		lbID = ""
	}
	if lbBaseURL == "" {
		return "", fmt.Errorf("no lb target available")
	}
	uaHash := ""
	if line.UALockEnabled {
		bindUA := strings.TrimSpace(line.FirstUserAgent)
		if bindUA == "" {
			bindUA = strings.TrimSpace(userAgent)
		}
		uaHash = security.PlaybackUserAgentHash(bindUA)
	}
	jwtToken, err := security.SignPlaybackJWT(
		s.cfg.JWTSignKey,
		line.ID,
		streamID,
		line.MaxConnections,
		lbID,
		lbBaseURL,
		uaHash,
		time.Duration(s.cfg.PlaybackJWTTTLSec)*time.Second,
	)
	if err != nil {
		return "", err
	}
	return lbBaseURL + "/live/" + jwtToken + "/" + streamID + ".m3u8", nil
}

func playbackTargetHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	parsed, err := neturl.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	return strings.TrimSuffix(host, ".")
}

func (s *Server) clearXtreamAuthCacheForLine(lineID int64) {
	if lineID <= 0 {
		return
	}
	s.xtreamAuthMu.Lock()
	for cacheKey, cached := range s.xtreamAuthCache {
		if cached.Line.ID == lineID {
			delete(s.xtreamAuthCache, cacheKey)
		}
	}
	s.xtreamAuthMu.Unlock()
}

func (s *Server) lbNameByID(nodes []storage.LBNode, lbID int64) string {
	if lbID <= 0 {
		return ""
	}
	for _, node := range nodes {
		if node.ID == lbID {
			return strings.TrimSpace(node.Name)
		}
	}
	return ""
}

func (s *Server) displayNameForServedByLB(nodes []storage.LBNode, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
		if name := s.lbNameByID(nodes, parsed); name != "" {
			return name
		}
	}
	for _, node := range nodes {
		if strings.EqualFold(strings.TrimSpace(node.Name), raw) {
			return strings.TrimSpace(node.Name)
		}
	}
	return raw
}

func (s *Server) servedByNameForPlaybackTarget(ctx context.Context, target string) string {
	host := playbackTargetHost(target)
	if host == "" {
		return ""
	}
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return "main"
	}
	mainHost := strings.ToLower(strings.TrimSpace(s.readMainSettingsSnapshot().PublicDomain))
	if mainHost == "" {
		mainHost = strings.ToLower(strings.TrimSpace(s.cfg.PublicDomain))
	}
	if mainHost != "" && host == strings.TrimSuffix(mainHost, ".") {
		return "main"
	}
	nodes, _ := s.repo.ListLBNodes(ctx)
	if entries, err := s.repo.ListDNSEntries(ctx); err == nil {
		for _, entry := range entries {
			if !strings.EqualFold(strings.TrimSpace(entry.Hostname), host) {
				continue
			}
			if name := strings.TrimSpace(entry.LBNodeName); name != "" {
				return name
			}
			if entry.LBNodeID != nil {
				if name := s.lbNameByID(nodes, *entry.LBNodeID); name != "" {
					return name
				}
			}
			if entry.ProxyNodeID != nil && *entry.ProxyNodeID > 0 {
				if name := s.lbNameForProxyNode(ctx, nodes, *entry.ProxyNodeID); name != "" {
					return name
				}
			}
		}
	}
	for _, node := range nodes {
		md := parseServerMetadata(node.Metadata)
		if strings.EqualFold(strings.TrimSpace(md.PublicDomain), host) || strings.EqualFold(strings.TrimSpace(node.PublicIP), host) {
			if name := strings.TrimSpace(node.Name); name != "" {
				return name
			}
		}
	}
	if proxies, err := s.repo.ListProxyNodes(ctx); err == nil {
		for _, proxy := range proxies {
			if strings.EqualFold(strings.TrimSpace(proxy.Host), host) || strings.EqualFold(strings.TrimSpace(proxy.PublicIP), host) {
				if name := s.lbNameForProxyNode(ctx, nodes, proxy.ID); name != "" {
					return name
				}
			}
		}
	}
	if targets, err := s.getActiveDeliveryTargetsCached(ctx); err == nil {
		for _, item := range targets {
			if playbackTargetHost(item.Address) != host && playbackTargetHost(s.lbBaseURLFromDeliveryTarget(item)) != host {
				continue
			}
			if name := strings.TrimSpace(item.LBID); name != "" {
				return name
			}
			return "main"
		}
	}
	return ""
}

func (s *Server) lbNameForProxyNode(ctx context.Context, nodes []storage.LBNode, proxyID int64) string {
	if proxyID <= 0 {
		return ""
	}
	proxies, err := s.repo.ListProxyNodes(ctx)
	if err != nil {
		return ""
	}
	for _, proxy := range proxies {
		if proxy.ID != proxyID {
			continue
		}
		metadata := parseProxyMetadata(proxy.Metadata)
		if strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", metadata["upstream_kind"]))) != "lb" {
			return ""
		}
		return s.lbNameByID(nodes, metadataInt64(metadata, "upstream_lb_id"))
	}
	return ""
}

func (s *Server) recordLineServedByPlaybackTarget(lineID int64, target string) {
	if s == nil || s.repo == nil || lineID <= 0 || strings.TrimSpace(target) == "" {
		return
	}
	go func(lineID int64, target string) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		name := s.servedByNameForPlaybackTarget(ctx, target)
		if name == "" {
			return
		}
		_ = s.repo.SetLineServedBy(ctx, lineID, name)
	}(lineID, target)
}

func (s *Server) lbBaseURLFromDeliveryTarget(target storage.DeliveryTarget) string {
	addr := strings.TrimSpace(target.Address)
	if addr == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(addr), "http://") || strings.HasPrefix(strings.ToLower(addr), "https://") {
		return strings.TrimRight(addr, "/")
	}
	if host, port, err := net.SplitHostPort(addr); err == nil {
		host = strings.Trim(strings.TrimSpace(host), "[]")
		port = strings.TrimSpace(port)
		if port == "443" {
			return "https://" + strings.TrimRight(addr, "/")
		}
		if port == "80" {
			return "http://" + strings.TrimRight(addr, "/")
		}
		if strings.TrimSpace(target.LBID) != "" && host != "" && net.ParseIP(host) == nil {
			return "https://" + strings.TrimRight(addr, "/")
		}
	}
	// For LB DNS hostnames, prefer HTTPS by default.
	if strings.TrimSpace(target.LBID) != "" && net.ParseIP(addr) == nil && strings.Contains(addr, ".") {
		return "https://" + strings.TrimRight(addr, "/")
	}
	if s.cfg.EnableSSL {
		return "https://" + strings.TrimRight(addr, "/")
	}
	return "http://" + strings.TrimRight(addr, "/")
}

func extractJWTAndStreamIDFromLivePath(path string) (string, string) {
	trimmed := strings.TrimSpace(path)
	trimmed = strings.TrimPrefix(trimmed, "/")
	parts := strings.Split(trimmed, "/")
	// Expected: live/{jwt}/{stream_id}.m3u8
	if len(parts) >= 3 && parts[0] == "live" {
		token := strings.TrimSpace(parts[1])
		streamID := strings.TrimSpace(parts[2])
		if dot := strings.Index(streamID, "."); dot > 0 {
			streamID = strings.TrimSpace(streamID[:dot])
		}
		return token, streamID
	}
	// Also support token-first playlist style: {jwt}/{stream_id}.m3u8
	if len(parts) >= 2 && strings.Contains(parts[0], ".") {
		token := strings.TrimSpace(parts[0])
		streamID := strings.TrimSpace(parts[1])
		if dot := strings.Index(streamID, "."); dot > 0 {
			streamID = strings.TrimSpace(streamID[:dot])
		}
		return token, streamID
	}
	return "", ""
}

func extractJWTAndStreamIDFromPrefixedMediaPath(path string, prefix string) (string, string, string) {
	trimmed := strings.TrimSpace(path)
	trimmed = strings.TrimPrefix(trimmed, "/")
	parts := strings.Split(trimmed, "/")
	prefix = strings.Trim(strings.ToLower(strings.TrimSpace(prefix)), "/")
	if prefix == "" {
		return "", "", ""
	}
	// Expected:
	// - {prefix}/{jwt}/{stream_id}.{ext}
	// - {prefix}/{jwt}/{stream_id}/{marker}
	if len(parts) >= 3 && strings.ToLower(strings.TrimSpace(parts[0])) == prefix {
		token := strings.TrimSpace(parts[1])
		streamPart := strings.TrimSpace(parts[2])
		streamID := streamPart
		assetHint := ""
		if dot := strings.LastIndex(streamPart, "."); dot > 0 && dot < len(streamPart)-1 {
			assetHint = streamPart[dot+1:]
			streamID = strings.TrimSpace(streamPart[:dot])
		}
		if assetHint == "" && len(parts) >= 4 {
			assetHint = strings.ToLower(strings.TrimSpace(parts[3]))
		}
		if strings.Count(token, ".") == 2 && streamID != "" {
			return token, streamID, assetHint
		}
	}
	return "", "", ""
}

func extractJWTLivePathExtension(path string) string {
	trimmed := strings.TrimSpace(path)
	trimmed = strings.TrimPrefix(trimmed, "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) >= 3 && strings.TrimSpace(parts[0]) == "live" {
		if len(parts) >= 4 {
			marker := strings.ToLower(strings.TrimSpace(parts[3]))
			if marker != "" {
				return marker
			}
		}
		streamPart := strings.TrimSpace(parts[2])
		if dot := strings.LastIndex(streamPart, "."); dot > 0 && dot < len(streamPart)-1 {
			return strings.ToLower(strings.TrimSpace(streamPart[dot+1:]))
		}
		return ""
	}
	if len(parts) >= 2 && strings.Contains(parts[0], ".") {
		if len(parts) >= 3 {
			marker := strings.ToLower(strings.TrimSpace(parts[2]))
			if marker != "" {
				return marker
			}
		}
		streamPart := strings.TrimSpace(parts[1])
		if dot := strings.LastIndex(streamPart, "."); dot > 0 && dot < len(streamPart)-1 {
			return strings.ToLower(strings.TrimSpace(streamPart[dot+1:]))
		}
		return ""
	}
	return ""
}

func parsePlaybackJWTAllowExpired(tokenString, signKey string) (jwt.MapClaims, error) {
	if strings.TrimSpace(signKey) == "" {
		return nil, fmt.Errorf("missing jwt sign key")
	}
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return []byte(signKey), nil
	}, jwt.WithoutClaimsValidation())
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid claims")
	}
	return claims, nil
}

func extractOpaquePlaylistKeyFromPath(path string) (string, bool) {
	trimmed := strings.TrimSpace(path)
	if !strings.HasPrefix(trimmed, "/p/") {
		return "", false
	}
	rest := strings.TrimPrefix(trimmed, "/p/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return "", false
	}
	if strings.HasSuffix(rest, "/playlist.m3u") {
		rest = strings.TrimSuffix(rest, "/playlist.m3u")
		rest = strings.Trim(rest, "/")
	}
	if rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	return rest, true
}

func extractXtreamCredentialsAndStreamIDFromLivePath(path string) (string, string, string) {
	return extractXtreamCredentialsAndStreamIDFromPath(path, "live")
}

func extractXtreamCredentialsAndStreamIDFromPath(path string, prefix string) (string, string, string) {
	trimmed := strings.TrimSpace(path)
	trimmed = strings.TrimPrefix(trimmed, "/")
	parts := strings.Split(trimmed, "/")
	// Expected:
	// - {prefix}/{username}/{password}/{stream_id}.{ext}
	// - {prefix}/{username}/{password}/{stream_id}/{marker}
	if len(parts) >= 4 && parts[0] == prefix {
		username := strings.TrimSpace(parts[1])
		password := strings.TrimSpace(parts[2])
		streamPart := strings.TrimSpace(parts[3])
		streamID := streamPart
		if dot := strings.Index(streamPart, "."); dot > 0 {
			streamID = strings.TrimSpace(streamPart[:dot])
		}
		if username != "" && password != "" && streamID != "" {
			return username, password, streamID
		}
	}
	return "", "", ""
}

type securityUserFindExtract struct {
	LineID      int64
	Username    string
	Password    string
	PlaylistKey string
	JWTToken    string
}

func decodeSecurityUserFindValue(raw string) string {
	trimmed := strings.Trim(strings.TrimSpace(raw), `"'`)
	if trimmed == "" {
		return ""
	}
	if val, err := neturl.QueryUnescape(trimmed); err == nil && strings.TrimSpace(val) != "" {
		trimmed = strings.TrimSpace(val)
	}
	if val, err := neturl.PathUnescape(trimmed); err == nil && strings.TrimSpace(val) != "" {
		trimmed = strings.TrimSpace(val)
	}
	return strings.Trim(trimmed, `"'`)
}

func parseSecurityUserFindQuery(raw string) securityUserFindExtract {
	input := strings.TrimSpace(raw)
	out := securityUserFindExtract{}
	if input == "" {
		return out
	}
	if n, err := strconv.ParseInt(input, 10, 64); err == nil && n > 0 {
		out.LineID = n
	}
	userRe := regexp.MustCompile(`(?i)(?:\?|&|\\u0026)username=([^&\s]+)`)
	passRe := regexp.MustCompile(`(?i)(?:\?|&|\\u0026)password=([^&\s]+)`)
	if m := userRe.FindStringSubmatch(input); len(m) == 2 {
		out.Username = decodeSecurityUserFindValue(m[1])
	}
	if m := passRe.FindStringSubmatch(input); len(m) == 2 {
		out.Password = decodeSecurityUserFindValue(m[1])
	}
	playlistKeyRe := regexp.MustCompile(`(?i)/p/([A-Za-z0-9_-]+)`)
	if m := playlistKeyRe.FindStringSubmatch(input); len(m) == 2 {
		out.PlaylistKey = strings.TrimSpace(m[1])
	}
	urlRe := regexp.MustCompile(`(?i)https?://[^\s"'<>]+`)
	for _, token := range append(urlRe.FindAllString(input, -1), strings.Fields(input)...) {
		candidate := strings.TrimSpace(strings.Trim(token, `"'`))
		if candidate == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(candidate), "http://") || strings.HasPrefix(strings.ToLower(candidate), "https://") {
			if parsed, err := neturl.Parse(candidate); err == nil && parsed != nil {
				if out.Username == "" || out.Password == "" {
					if u, p, _ := extractXtreamCredentialsAndStreamIDFromPath(parsed.Path, "live"); u != "" && p != "" {
						if out.Username == "" {
							out.Username = decodeSecurityUserFindValue(u)
						}
						if out.Password == "" {
							out.Password = decodeSecurityUserFindValue(p)
						}
					}
					if u, p, _ := extractXtreamCredentialsAndStreamIDFromPath(parsed.Path, "movie"); u != "" && p != "" {
						if out.Username == "" {
							out.Username = decodeSecurityUserFindValue(u)
						}
						if out.Password == "" {
							out.Password = decodeSecurityUserFindValue(p)
						}
					}
					if u, p, _ := extractXtreamCredentialsAndStreamIDFromPath(parsed.Path, "series"); u != "" && p != "" {
						if out.Username == "" {
							out.Username = decodeSecurityUserFindValue(u)
						}
						if out.Password == "" {
							out.Password = decodeSecurityUserFindValue(p)
						}
					}
				}
				if out.JWTToken == "" {
					if jwtToken, _ := extractJWTAndStreamIDFromLivePath(parsed.Path); strings.TrimSpace(jwtToken) != "" {
						out.JWTToken = strings.TrimSpace(jwtToken)
					}
				}
				if out.PlaylistKey == "" {
					if k, ok := extractOpaquePlaylistKeyFromPath(parsed.Path); ok {
						out.PlaylistKey = strings.TrimSpace(k)
					}
				}
			}
		} else {
			if out.JWTToken == "" {
				if jwtToken, _ := extractJWTAndStreamIDFromLivePath(candidate); strings.TrimSpace(jwtToken) != "" {
					out.JWTToken = strings.TrimSpace(jwtToken)
				}
			}
			if out.PlaylistKey == "" {
				if k, ok := extractOpaquePlaylistKeyFromPath(candidate); ok {
					out.PlaylistKey = strings.TrimSpace(k)
				}
			}
		}
		if out.JWTToken == "" {
			if strings.Count(candidate, ".") == 2 && !strings.Contains(candidate, "/") && len(candidate) > 32 {
				out.JWTToken = strings.TrimSpace(candidate)
			}
		}
	}
	if out.JWTToken == "" {
		jwtRe := regexp.MustCompile(`([A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)`)
		if m := jwtRe.FindStringSubmatch(input); len(m) == 2 {
			out.JWTToken = strings.TrimSpace(m[1])
		}
	}
	return out
}

func extractXtreamLivePathExtension(path string) string {
	trimmed := strings.TrimSpace(path)
	trimmed = strings.TrimPrefix(trimmed, "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) < 4 || strings.TrimSpace(parts[0]) != "live" {
		return ""
	}
	if len(parts) >= 5 {
		marker := strings.TrimSpace(strings.ToLower(parts[4]))
		if marker != "" {
			return marker
		}
	}
	lastPart := strings.TrimSpace(parts[3])
	dot := strings.LastIndex(lastPart, ".")
	if dot <= 0 || dot >= len(lastPart)-1 {
		return ""
	}
	return strings.TrimSpace(strings.ToLower(lastPart[dot+1:]))
}

const (
	xtreamAuthCacheMaxSize   = 20000
	xtreamAuthCacheTTL       = 12 * time.Hour
	deliveryCacheTTL         = 4 * time.Second
	liveRedirectCacheTTL     = 3 * time.Second
	liveRedirectCacheMaxSize = 10000
	lbMonitorStaleGrace      = 12 * time.Second
	streamViewersCacheTTL    = 8 * time.Second
)

func xtreamAuthCacheKey(username, password, ip, userAgent string) string {
	raw := strings.TrimSpace(username) + "\x00" + password + "\x00" + strings.TrimSpace(ip) + "\x00" + strings.TrimSpace(strings.ToLower(userAgent))
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (s *Server) getOrValidateXtreamLine(ctx context.Context, username, password, ip, lastChannel, userAgent, _ string) (storage.Line, geoIPLookupInfo, bool, error) {
	geo := s.lookupGeoIPInfo(ip)
	key := xtreamAuthCacheKey(username, password, ip, userAgent)

	s.xtreamAuthMu.RLock()
	session, ok := s.xtreamAuthCache[key]
	s.xtreamAuthMu.RUnlock()
	if ok {
		if time.Since(session.LastSeen) <= xtreamAuthCacheTTL {
			if s.playbackAuthz != nil && session.Line.ID > 0 {
				checkCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
				blocked, blockErr := s.playbackAuthz.IsLineKilledRecently(checkCtx, session.Line.ID, 90*time.Second)
				cancel()
				if blockErr == nil && blocked {
					return storage.Line{}, geo, false, fmt.Errorf("line temporarily blocked after kill")
				}
			}
			s.xtreamAuthMu.Lock()
			if fresh, exists := s.xtreamAuthCache[key]; exists {
				fresh.LastSeen = time.Now().UTC()
				s.xtreamAuthCache[key] = fresh
			}
			s.xtreamAuthMu.Unlock()
			return session.Line, geo, true, nil
		}
		s.xtreamAuthMu.Lock()
		delete(s.xtreamAuthCache, key)
		s.xtreamAuthMu.Unlock()
	}

	line, err := s.repo.ValidateLineCredentials(ctx, username, password, ip, geo.Country, geo.City, geo.ISP, lastChannel, userAgent, geo.ASN)
	if err != nil {
		return storage.Line{}, geo, false, err
	}
	if s.playbackAuthz != nil && line.ID > 0 {
		checkCtx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
		blocked, blockErr := s.playbackAuthz.IsLineKilledRecently(checkCtx, line.ID, 90*time.Second)
		cancel()
		if blockErr == nil && blocked {
			return storage.Line{}, geo, false, fmt.Errorf("line temporarily blocked after kill")
		}
	}

	s.xtreamAuthMu.Lock()
	if len(s.xtreamAuthCache) >= xtreamAuthCacheMaxSize {
		s.xtreamAuthCache = map[string]xtreamAuthSession{}
	}
	s.xtreamAuthCache[key] = xtreamAuthSession{
		Line:     line,
		LastSeen: time.Now().UTC(),
	}
	s.xtreamAuthMu.Unlock()

	return line, geo, false, nil
}

func (s *Server) getActiveDeliveryTargetsCached(ctx context.Context) ([]storage.DeliveryTarget, error) {
	now := time.Now().UTC()
	s.deliveryMu.RLock()
	if len(s.deliveryCache) > 0 && now.Sub(s.deliveryLoadedAt) <= deliveryCacheTTL {
		out := make([]storage.DeliveryTarget, len(s.deliveryCache))
		copy(out, s.deliveryCache)
		s.deliveryMu.RUnlock()
		return out, nil
	}
	s.deliveryMu.RUnlock()

	targets, err := s.repo.ListActiveDeliveryTargets(ctx)
	if err != nil {
		return nil, err
	}
	targets = s.filterPreferredDeliveryTargets(targets)
	s.deliveryMu.Lock()
	s.deliveryCache = make([]storage.DeliveryTarget, len(targets))
	copy(s.deliveryCache, targets)
	s.deliveryLoadedAt = now
	s.deliveryMu.Unlock()
	return targets, nil
}

func liveRedirectCacheKey(streamIDRaw, fallbackLBID string, preferredCountry string, scheme string) string {
	return strings.TrimSpace(streamIDRaw) + "|" + strings.ToLower(strings.TrimSpace(fallbackLBID)) + "|" + strings.ToUpper(strings.TrimSpace(preferredCountry)) + "|" + normalizePlaybackScheme(scheme)
}

func (s *Server) resolveLiveRedirectTargetCached(ctx context.Context, streamIDRaw string, fallbackLBID string, preferredCountry string, preferredScheme string) (string, error) {
	preferredScheme = normalizePlaybackScheme(preferredScheme)
	key := liveRedirectCacheKey(streamIDRaw, fallbackLBID, preferredCountry, preferredScheme)
	now := time.Now().UTC()

	s.liveRedirectMu.RLock()
	if entry, ok := s.liveRedirectCache[key]; ok {
		if strings.TrimSpace(entry.Target) != "" && now.Sub(entry.LoadedAt) <= liveRedirectCacheTTL {
			target := entry.Target
			s.liveRedirectMu.RUnlock()
			return target, nil
		}
	}
	s.liveRedirectMu.RUnlock()

	target, err := s.resolveLiveRedirectTarget(ctx, streamIDRaw, fallbackLBID, preferredCountry, preferredScheme)
	if err != nil || strings.TrimSpace(target) == "" {
		return target, err
	}

	s.liveRedirectMu.Lock()
	if len(s.liveRedirectCache) >= liveRedirectCacheMaxSize {
		s.liveRedirectCache = map[string]liveRedirectTargetCacheEntry{}
	}
	s.liveRedirectCache[key] = liveRedirectTargetCacheEntry{
		Target:   strings.TrimSpace(target),
		LoadedAt: now,
	}
	s.liveRedirectMu.Unlock()
	return target, nil
}

func (s *Server) resolveLiveRedirectTargetFallback(ctx context.Context, lineID int64, streamID string, targets []storage.DeliveryTarget, preferredCountry string, preferredScheme string) string {
	streamID = strings.TrimSpace(streamID)
	if streamID == "" || len(targets) == 0 {
		return ""
	}
	selected := selectStickyWeightedTarget(lineID, streamID, targets)
	fallbackLBID := strings.TrimSpace(selected.LBID)
	fallbackBase := strings.TrimSpace(s.lbBaseURLFromDeliveryTarget(selected))
	if resolved, err := s.resolveLiveRedirectTargetCached(ctx, streamID, fallbackLBID, preferredCountry, preferredScheme); err == nil && strings.TrimSpace(resolved) != "" {
		return strings.TrimSpace(resolved)
	}
	if fallbackBase != "" {
		return s.coercePlaybackTargetScheme(ctx, fallbackBase, preferredScheme)
	}
	return s.coercePlaybackTargetScheme(ctx, strings.TrimSpace(s.lbBaseURLFromDeliveryTarget(targets[0])), preferredScheme)
}

func (s *Server) filterPreferredDeliveryTargets(targets []storage.DeliveryTarget) []storage.DeliveryTarget {
	if len(targets) == 0 {
		return targets
	}
	if !s.cfg.EnableSSL {
		return targets
	}
	dnsTargets := make([]storage.DeliveryTarget, 0, len(targets))
	for _, t := range targets {
		if isDNSDeliveryTarget(t) {
			dnsTargets = append(dnsTargets, t)
		}
	}
	if len(dnsTargets) > 0 {
		return dnsTargets
	}
	return targets
}

func isDNSDeliveryTarget(target storage.DeliveryTarget) bool {
	if strings.TrimSpace(target.LBID) == "" {
		return false
	}
	addr := strings.TrimSpace(target.Address)
	if addr == "" {
		return false
	}
	if strings.HasPrefix(strings.ToLower(addr), "http://") || strings.HasPrefix(strings.ToLower(addr), "https://") {
		if u, err := neturl.Parse(addr); err == nil {
			addr = strings.TrimSpace(u.Host)
		}
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		addr = strings.Trim(strings.TrimSpace(host), "[]")
	}
	addr = strings.Trim(strings.TrimSpace(addr), "[]")
	if addr == "" {
		return false
	}
	return net.ParseIP(addr) == nil && strings.Contains(addr, ".")
}

func (s *Server) insertAuditEventAsync(actorID *int64, event, entityType, entityID, ip, userAgent string, metadata map[string]any) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.repo.InsertAuditEvent(ctx, actorID, event, entityType, entityID, ip, userAgent, metadata)
	}()
}

func (s *Server) signRetargetedPlaybackToken(ctx context.Context, claims jwt.MapClaims, lineID int64, streamID string, targetBaseURL string) (string, error) {
	targetBaseURL = strings.TrimSpace(targetBaseURL)
	if lineID <= 0 || strings.TrimSpace(streamID) == "" || targetBaseURL == "" {
		return "", fmt.Errorf("invalid retarget token input")
	}
	maxConn := 1
	if lineID > 0 {
		if line, err := s.repo.GetLineByID(ctx, lineID); err == nil && line.MaxConnections > 0 {
			maxConn = line.MaxConnections
		}
	}
	if maxConn <= 0 {
		if claimMax, ok := int64Claim(claims, "max_connections"); ok && claimMax > 0 {
			maxConn = int(claimMax)
		}
	}
	uaHash, _ := claims["ua_hash"].(string)
	return security.SignPlaybackJWT(
		s.cfg.JWTSignKey,
		lineID,
		strings.TrimSpace(streamID),
		maxConn,
		"", // leave lb_id empty to avoid mismatch on stream-aware retarget
		targetBaseURL,
		strings.TrimSpace(uaHash),
		time.Duration(s.cfg.PlaybackJWTTTLSec)*time.Second,
	)
}

func (s *Server) issueLeasePlaybackToken(ctx context.Context, claims jwt.MapClaims, lineID int64, streamID string, targetBaseURL string, clientIP string, userAgent string) (string, error) {
	targetBaseURL = strings.TrimSpace(targetBaseURL)
	if lineID <= 0 || strings.TrimSpace(streamID) == "" || targetBaseURL == "" {
		return "", fmt.Errorf("invalid lease token input")
	}
	maxConn := 1
	if line, err := s.repo.GetLineByID(ctx, lineID); err == nil && line.MaxConnections > 0 {
		maxConn = line.MaxConnections
	} else if claimMax, ok := int64Claim(claims, "max_connections"); ok && claimMax > 0 {
		maxConn = int(claimMax)
	}
	if maxConn <= 0 {
		maxConn = 1
	}
	leaseTTL := 15 * time.Second
	timeoutSettings := s.currentUserTimeoutSettingsState(ctx)
	if timeoutSettings.IdleTimeoutSec > 0 {
		leaseTTL = time.Duration(timeoutSettings.IdleTimeoutSec) * time.Second
	}
	sessionID, admitErr := s.admitMainPlaybackSession(ctx, claims, lineID, streamID, clientIP, userAgent, maxConn, leaseTTL, timeoutSettings)
	if admitErr != nil {
		return "", admitErr
	}
	uaHash, _ := claims["ua_hash"].(string)
	return security.SignPlaybackJWTWithExtraClaims(
		s.cfg.JWTSignKey,
		lineID,
		strings.TrimSpace(streamID),
		maxConn,
		"",
		targetBaseURL,
		strings.TrimSpace(uaHash),
		leaseTTL,
		map[string]any{
			"lease":      1,
			"session_id": sessionID,
		},
	)
}

func (s *Server) issueVODPlaybackToken(ctx context.Context, claims jwt.MapClaims, lineID int64, streamID string, targetBaseURL string, clientIP string, userAgent string) (string, error) {
	targetBaseURL = strings.TrimSpace(targetBaseURL)
	if lineID <= 0 || strings.TrimSpace(streamID) == "" || targetBaseURL == "" {
		return "", fmt.Errorf("invalid vod token input")
	}
	maxConn := 1
	if line, err := s.repo.GetLineByID(ctx, lineID); err == nil && line.MaxConnections > 0 {
		maxConn = line.MaxConnections
	} else if claimMax, ok := int64Claim(claims, "max_connections"); ok && claimMax > 0 {
		maxConn = int(claimMax)
	}
	if maxConn <= 0 {
		maxConn = 1
	}
	timeoutSettings := s.currentUserTimeoutSettingsState(ctx)
	sessionTTL := time.Duration(timeoutSettings.IdleTimeoutSec) * time.Second
	if sessionTTL <= 0 {
		sessionTTL = 15 * time.Second
	}
	if timeoutSettings.VodPresenceGraceSec > 0 {
		vodTTL := time.Duration(timeoutSettings.VodPresenceGraceSec) * time.Second
		if vodTTL > sessionTTL {
			sessionTTL = vodTTL
		}
	}
	sessionID, admitErr := s.admitMainPlaybackSession(ctx, claims, lineID, streamID, clientIP, userAgent, maxConn, sessionTTL, timeoutSettings)
	if admitErr != nil {
		return "", admitErr
	}
	ttl := s.vodPlaybackJWTTTL()
	if exp, ok := int64Claim(claims, "exp"); ok && exp > 0 {
		remaining := time.Until(time.Unix(exp, 0))
		if remaining > 0 && remaining < ttl {
			ttl = remaining
		}
	}
	uaHash, _ := claims["ua_hash"].(string)
	lbID, _ := claims["lb_id"].(string)
	return security.SignPlaybackJWTWithExtraClaims(
		s.cfg.JWTSignKey,
		lineID,
		strings.TrimSpace(streamID),
		maxConn,
		strings.TrimSpace(lbID),
		targetBaseURL,
		strings.TrimSpace(uaHash),
		ttl,
		map[string]any{
			"session_id": sessionID,
		},
	)
}

func (s *Server) admitMainPlaybackSession(ctx context.Context, claims jwt.MapClaims, lineID int64, streamID string, clientIP string, userAgent string, maxConn int, ttl time.Duration, timeoutSettings userTimeoutSettingsState) (string, error) {
	sessionID := s.buildMainSessionID(lineID, clientIP, userAgent, claims)
	if s.cfg.SessionManagerEnabled && s.sessionClient != nil && s.sessionClient.Enabled() {
		input := sessionmanager.OpenOrRefreshInput{
			LineID:          lineID,
			StreamID:        strings.TrimSpace(streamID),
			SessionID:       sessionID,
			ClientIP:        strings.TrimSpace(clientIP),
			UserAgent:       strings.TrimSpace(userAgent),
			LBID:            "",
			MaxConnections:  maxConn,
			TTL:             ttl,
			AbsoluteTimeout: time.Duration(timeoutSettings.AbsoluteTimeoutMin) * time.Minute,
			KickoutBlock:    time.Duration(timeoutSettings.KickoutBlockSec) * time.Second,
		}
		var res sessionmanager.OpenOrRefreshResult
		for attempt := 0; attempt < 8; attempt++ {
			cctx, cancel := context.WithTimeout(ctx, time.Duration(s.cfg.SessionManagerTimeoutMS)*time.Millisecond)
			var err error
			res, err = s.sessionClient.OpenOrRefresh(cctx, input)
			cancel()
			if err != nil {
				return "", fmt.Errorf("lease admission unavailable")
			}
			if res.Allowed {
				break
			}
			reason := strings.TrimSpace(res.Reason)
			if reason != "max_connections" || attempt == 7 {
				if reason != "" {
					return "", errors.New(reason)
				}
				return "", fmt.Errorf("max connections reached")
			}
			timer := time.NewTimer(40 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", ctx.Err()
			case <-timer.C:
			}
		}
		if !res.Allowed {
			return "", fmt.Errorf("max connections reached")
		}
		if strings.TrimSpace(res.SessionID) != "" {
			sessionID = strings.TrimSpace(res.SessionID)
		}
	}
	return sessionID, nil
}

func (s *Server) buildMainSessionID(lineID int64, clientIP string, userAgent string, claims jwt.MapClaims) string {
	ip := strings.TrimSpace(clientIP)
	ua := strings.TrimSpace(strings.ToLower(userAgent))
	if ua == "" {
		ua = "-"
	}
	uaHash := sha256.Sum256([]byte(ua))
	seedSource := ""
	if claims != nil {
		if sid, _ := claims["session_id"].(string); strings.TrimSpace(sid) != "" {
			seedSource = "sid:" + strings.TrimSpace(sid)
		} else if jti, _ := claims["jti"].(string); strings.TrimSpace(jti) != "" {
			seedSource = "jti:" + strings.TrimSpace(jti)
		} else if iat, ok := int64Claim(claims, "iat"); ok && iat > 0 {
			// iat groups all links generated in the same playlist/token batch,
			// keeping zap smooth while separating distinct login sessions.
			seedSource = fmt.Sprintf("iat:%d", iat)
		}
	}
	seedHash := ""
	if seedSource != "" {
		sum := sha256.Sum256([]byte(seedSource))
		seedHash = hex.EncodeToString(sum[:6])
	}
	if ip == "" {
		if seedHash != "" {
			return fmt.Sprintf("line:%d:ua:%s:seed:%s", lineID, hex.EncodeToString(uaHash[:8]), seedHash)
		}
		return fmt.Sprintf("line:%d:ua:%s", lineID, hex.EncodeToString(uaHash[:8]))
	}
	if seedHash != "" {
		return fmt.Sprintf("line:%d:ip:%s:ua:%s:seed:%s", lineID, ip, hex.EncodeToString(uaHash[:8]), seedHash)
	}
	return fmt.Sprintf("line:%d:ip:%s:ua:%s", lineID, ip, hex.EncodeToString(uaHash[:8]))
}

func (s *Server) enforceGatewayPolicyOnMain(ctx context.Context, ip, path, method, userAgent string) error {
	decision, err := s.evaluateGatewayAccess(
		ctx,
		strings.TrimSpace(ip),
		strings.TrimSpace(path),
		strings.TrimSpace(method),
		strings.TrimSpace(userAgent),
		"main",
	)
	if err != nil {
		return err
	}
	if !decision.Allowed {
		return fmt.Errorf("gateway policy denied")
	}
	return nil
}

func normalizeLinePlaylistLockMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "strict":
		return "strict"
	case "soft":
		return "soft"
	case "isp":
		return "isp"
	default:
		return "none"
	}
}

func (s *Server) enforceLivePlaybackPolicyForLine(ctx context.Context, lineID int64, streamID, ip, userAgent string) error {
	if lineID <= 0 {
		return fmt.Errorf("invalid line")
	}
	line, err := s.repo.GetLineByID(ctx, lineID)
	if err != nil {
		return err
	}
	status := strings.ToUpper(strings.TrimSpace(line.Status))
	if status != "ACTIVE" && status != "DEMO" {
		return fmt.Errorf("line inactive")
	}
	if line.ExpiresAt != nil && time.Now().After(*line.ExpiresAt) {
		return fmt.Errorf("line expired")
	}
	if line.RestreamProfile {
		geo := s.lookupGeoIPInfo(strings.TrimSpace(ip))
		return s.repo.ApplyLineLoginMetadata(
			ctx,
			line.ID,
			strings.TrimSpace(ip),
			geo.Country,
			geo.City,
			geo.ISP,
			geo.ASN,
			strings.TrimSpace(streamID),
			strings.TrimSpace(userAgent),
		)
	}
	geo := s.lookupGeoIPInfo(strings.TrimSpace(ip))
	lockMode := normalizeLinePlaylistLockMode(line.PlaylistLockMode)
	if lockMode == "strict" {
		boundIP := strings.TrimSpace(line.FirstIP)
		currentIP := strings.TrimSpace(ip)
		if boundIP != "" && currentIP != "" && boundIP != currentIP {
			return fmt.Errorf("playlist ip locked")
		}
	}
	if lockMode == "soft" {
		boundCountry := strings.TrimSpace(strings.ToUpper(line.FirstCountry))
		currentCountry := strings.TrimSpace(strings.ToUpper(geo.Country))
		if boundCountry != "" && currentCountry != "" && boundCountry != currentCountry {
			return fmt.Errorf("playlist country soft-lock mismatch")
		}
	}
	if lockMode == "isp" {
		boundISP := strings.TrimSpace(line.FirstISP)
		currentISP := strings.TrimSpace(geo.ISP)
		if boundISP != "" && currentISP != "" && !strings.EqualFold(boundISP, currentISP) {
			return fmt.Errorf("playlist isp lock mismatch")
		}
	}
	return s.repo.ApplyLineLoginMetadata(
		ctx,
		line.ID,
		strings.TrimSpace(ip),
		geo.Country,
		geo.City,
		geo.ISP,
		geo.ASN,
		strings.TrimSpace(streamID),
		strings.TrimSpace(userAgent),
	)
}

func int64Claim(claims map[string]any, key string) (int64, bool) {
	v, ok := claims[key]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	case json.Number:
		out, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return out, true
	default:
		return 0, false
	}
}

func (s *Server) resolveLiveRedirectTarget(ctx context.Context, streamIDRaw string, fallbackLBID string, preferredCountry string, preferredScheme string) (string, error) {
	nodes, nodesErr := s.repo.ListLBNodes(ctx)
	if nodesErr != nil {
		return "", fmt.Errorf("no active lb target")
	}
	cascadeNodeByID := map[int64]bool{}
	nodeByID := make(map[int64]storage.LBNode, len(nodes))
	nodeByName := make(map[string]storage.LBNode, len(nodes))
	for _, node := range nodes {
		nodeByID[node.ID] = node
		nameKey := strings.ToLower(strings.TrimSpace(node.Name))
		if nameKey != "" {
			nodeByName[nameKey] = node
		}
	}
	preferredCountry = strings.ToUpper(strings.TrimSpace(preferredCountry))
	preferredNodeByID := map[int64]bool{}
	if preferredCountry != "" {
		for _, node := range nodes {
			md := parseServerMetadata(node.Metadata)
			for _, code := range md.RouteCountries {
				if code == preferredCountry {
					preferredNodeByID[node.ID] = true
					break
				}
			}
		}
	}

	activeDNSHostByNodeID := map[int64]string{}
	if dnsEntries, dnsErr := s.repo.ListDNSEntries(ctx); dnsErr == nil {
		for _, entry := range dnsEntries {
			if entry.LBNodeID == nil || *entry.LBNodeID <= 0 {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(entry.State), "ACTIVE") {
				continue
			}
			host := strings.TrimSpace(entry.Hostname)
			if host == "" {
				continue
			}
			if _, exists := activeDNSHostByNodeID[*entry.LBNodeID]; !exists {
				activeDNSHostByNodeID[*entry.LBNodeID] = host
			}
		}
	}

	resolveFromNode := func(node storage.LBNode, allowCascade bool) (string, bool) {
		if cascadeNodeByID[node.ID] && !allowCascade {
			// Default behavior: avoid routing end-users directly to cascade nodes.
			// Exception: country-preferred pass may explicitly allow cascade nodes.
			return "", false
		}
		if !strings.EqualFold(strings.TrimSpace(node.Status), "ONLINE") {
			return "", false
		}
		host := strings.TrimSpace(activeDNSHostByNodeID[node.ID])
		md := parseServerMetadata(node.Metadata)
		if host == "" {
			host = strings.TrimSpace(md.PublicDomain)
		}
		if host == "" {
			host = strings.TrimSpace(node.PublicIP)
		}
		if host == "" {
			return "", false
		}
		httpsEnabled := s.cfg.EnableSSL
		if md.EnableSSL {
			httpsEnabled = true
		}
		if md.StreamHTTPSEnabled != nil {
			httpsEnabled = *md.StreamHTTPSEnabled
		}

		httpEnabled := true
		if md.StreamHTTPEnabled != nil {
			httpEnabled = *md.StreamHTTPEnabled
		}
		if !httpsEnabled && !httpEnabled {
			return "", false
		}

		wantScheme := normalizePlaybackScheme(preferredScheme)
		useHTTPS := false
		switch wantScheme {
		case "http":
			if !httpEnabled {
				return "", false
			}
		case "https":
			if !httpsEnabled {
				return "", false
			}
			useHTTPS = true
		default:
			if httpsEnabled {
				useHTTPS = true
			} else if !httpEnabled {
				return "", false
			}
		}

		scheme := "http"
		defaultPort := "80"
		port := strings.TrimSpace(md.StreamHTTPPort)
		if port == "" {
			port = defaultPort
		}
		if useHTTPS {
			scheme = "https"
			defaultPort = "443"
			port = strings.TrimSpace(md.StreamHTTPSPort)
			if port == "" {
				port = defaultPort
			}
		}
		host, scheme, port, defaultPort = s.applyProxyFrontToRedirect(ctx, node.ID, host, scheme, port, defaultPort)
		addr := host
		if port != "" && port != defaultPort {
			addr = net.JoinHostPort(host, port)
		}
		return scheme + "://" + addr, true
	}

	streamID, err := strconv.ParseInt(strings.TrimSpace(streamIDRaw), 10, 64)
	if err != nil || streamID <= 0 {
		return "", fmt.Errorf("invalid stream id")
	}
	streamNodes, nodesErr := s.repo.ListStreamNodes(ctx, streamID)
	if nodesErr == nil {
		for _, sn := range streamNodes {
			if !sn.IsEnabled || sn.NodeID <= 0 || !strings.EqualFold(strings.TrimSpace(sn.Role), "backup") {
				continue
			}
			override, hasOverride, ovErr := s.repo.GetActiveStreamNodeSourceOverride(ctx, streamID, sn.NodeID)
			if ovErr != nil || !hasOverride {
				continue
			}
			overrideURL := s.resolveDynamicRelaySourceURL(ctx, strings.TrimSpace(override.SourceURL), streamID)
			if strings.Contains(strings.ToLower(overrideURL), "/cluster-live/") {
				cascadeNodeByID[sn.NodeID] = true
			}
		}
	}

	// Country route wins before a running primary/backup. Cascade nodes do not
	// run ffmpeg, so they are online+assigned rather than runtime-running.
	if len(preferredNodeByID) > 0 && nodesErr == nil {
		for _, sn := range streamNodes {
			if !sn.IsEnabled || sn.NodeID <= 0 || !preferredNodeByID[sn.NodeID] {
				continue
			}
			node, ok := nodeByID[sn.NodeID]
			if !ok {
				continue
			}
			if out, ok := resolveFromNode(node, true); ok {
				return out, nil
			}
		}
	}

	if runtimeRows, rtErr := s.repo.ListStreamRuntime(ctx, streamID); rtErr == nil {
		if len(preferredNodeByID) > 0 {
			for _, row := range runtimeRows {
				if !row.IsRunning || row.NodeID <= 0 || !preferredNodeByID[row.NodeID] {
					continue
				}
				node, ok := nodeByID[row.NodeID]
				if !ok {
					continue
				}
				if out, ok := resolveFromNode(node, true); ok {
					return out, nil
				}
			}
		}
		for _, row := range runtimeRows {
			if !row.IsRunning || row.NodeID <= 0 {
				continue
			}
			if cascadeNodeByID[row.NodeID] {
				continue
			}
			node, ok := nodeByID[row.NodeID]
			if !ok {
				continue
			}
			if out, ok := resolveFromNode(node, false); ok {
				return out, nil
			}
		}
	}

	// Fallback for on-demand or fresh streams: use assigned stream nodes.
	if nodesErr == nil {
		for _, sn := range streamNodes {
			if !sn.IsEnabled || sn.NodeID <= 0 {
				continue
			}
			if cascadeNodeByID[sn.NodeID] {
				continue
			}
			node, ok := nodeByID[sn.NodeID]
			if !ok {
				continue
			}
			if out, ok := resolveFromNode(node, false); ok {
				return out, nil
			}
		}
	}

	// Legacy fallback affinity only after stream-aware resolution paths.
	if fallbackKey := strings.ToLower(strings.TrimSpace(fallbackLBID)); fallbackKey != "" {
		if node, ok := nodeByName[fallbackKey]; ok {
			if out, okResolve := resolveFromNode(node, false); okResolve {
				return out, nil
			}
		}
	}

	for _, node := range nodes {
		if out, ok := resolveFromNode(node, false); ok {
			return out, nil
		}
	}
	return "", fmt.Errorf("no active lb target")
}

func selectStickyWeightedTarget(lineID int64, streamID string, targets []storage.DeliveryTarget) storage.DeliveryTarget {
	if len(targets) == 0 {
		return storage.DeliveryTarget{Address: "localhost", Weight: 1}
	}
	ordered := make([]storage.DeliveryTarget, len(targets))
	copy(ordered, targets)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Address == ordered[j].Address {
			return ordered[i].LBID < ordered[j].LBID
		}
		return ordered[i].Address < ordered[j].Address
	})

	totalWeight := 0
	for _, t := range ordered {
		w := t.Weight
		if w <= 0 {
			w = 1
		}
		totalWeight += w
	}
	if totalWeight <= 0 {
		return ordered[0]
	}

	h := fnv.New32a()
	_, _ = h.Write([]byte(fmt.Sprintf("%d:%s", lineID, streamID)))
	pick := int(h.Sum32()) % totalWeight
	cursor := 0
	for _, t := range ordered {
		w := t.Weight
		if w <= 0 {
			w = 1
		}
		cursor += w
		if pick < cursor {
			return t
		}
	}
	return ordered[len(ordered)-1]
}

func (s *Server) resolvePublicAddress(address string, sslEnabled bool) string {
	addr := strings.TrimSpace(address)
	mainCfg := s.readMainSettingsSnapshot()
	port := strings.TrimSpace(mainCfg.StreamHTTPPort)
	defaultPort := "80"
	if sslEnabled {
		port = strings.TrimSpace(mainCfg.StreamHTTPSPort)
		defaultPort = "443"
	}
	if strings.TrimSpace(port) == "" {
		port = defaultPort
	}

	if addr == "" || addr == "localhost" {
		host := strings.TrimSpace(mainCfg.PublicDomain)
		if host == "" {
			host = strings.TrimSpace(s.cfg.PublicDomain)
		}
		if host == "" {
			host = "localhost"
		}
		if port == defaultPort {
			return host
		}
		return net.JoinHostPort(host, port)
	}

	// If target already contains explicit port, keep it as is.
	if _, _, err := net.SplitHostPort(addr); err == nil {
		return addr
	}
	if strings.HasPrefix(addr, "[") && strings.Contains(addr, "]:") {
		return addr
	}

	if port == defaultPort {
		return addr
	}
	return net.JoinHostPort(addr, port)
}

func defaultVODBrowseRoots() []string {
	return []string{"/home", "/home2", "/mnt", "/media"}
}

func isAllowedVODBrowsePath(p string, roots []string) bool {
	p = strings.TrimSpace(filepath.Clean(strings.ReplaceAll(p, "\\", "/")))
	if p == "" {
		return false
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	for _, root := range roots {
		r := strings.TrimSpace(filepath.Clean(strings.ReplaceAll(root, "\\", "/")))
		if r == "" {
			continue
		}
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

func normalizeVODBrowsePath(raw string, roots []string) (string, error) {
	path := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if path == "" {
		if len(roots) == 0 {
			return "", fmt.Errorf("no browse roots configured")
		}
		return roots[0], nil
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	path = filepath.Clean(path)
	if !isAllowedVODBrowsePath(path, roots) {
		return "", fmt.Errorf("path is outside allowed roots (%s)", strings.Join(roots, ", "))
	}
	return path, nil
}

func shellSingleQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "'\"'\"'") + "'"
}

type serverMetadata struct {
	CPUCores                 int
	CPUPercent               string
	RAMUsedMB                int
	RAMTotalMB               int
	DiskUsedGB               int
	DiskTotalGB              int
	SlotsUsed                int
	SlotsFree                int
	SlotsTotal               int
	OpenConnections          int
	UsersTotal               int
	UsersOnline              int
	UsersOffline             int
	NetworkInMbps            float64
	NetworkOutMbps           float64
	BandwidthMbps            int
	SSHPort                  int
	SSHUseDDNS               bool
	SSHDDNSHost              string
	StreamHTTPPort           string
	StreamHTTPSPort          string
	StreamHTTPEnabled        *bool
	StreamHTTPSEnabled       *bool
	FFmpegDebugLogs          *bool
	PublicDomain             string
	EnableSSL                bool
	RouteCountries           []string
	StreamsOnDemand          bool
	MirrorLive               bool
	MirrorBouquetIDs         []int64
	DiskCleanupIntervalHours int
	DiskCleanupLastRunAt     string
	StreamMonitorApplyNonce  int64
	StreamMonitorProfileID   string
	WatchdogApplyNonce       int64
	LastError                string
	CodeVersion              string
}

func parseServerMetadata(raw string) serverMetadata {
	out := serverMetadata{
		CPUPercent: "-",
		SlotsFree:  -1,
	}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return out
	}
	if n, ok := numberFromAny(v["cpu_cores"]); ok {
		out.CPUCores = n
	}
	if p, ok := floatFromAny(v["cpu_percent"]); ok {
		out.CPUPercent = fmt.Sprintf("%.1f%%", p)
	}
	if n, ok := numberFromAny(v["ram_used_mb"]); ok {
		out.RAMUsedMB = n
	}
	if n, ok := numberFromAny(v["ram_total_mb"]); ok {
		out.RAMTotalMB = n
	}
	if n, ok := numberFromAny(v["disk_used_gb"]); ok {
		out.DiskUsedGB = n
	}
	if n, ok := numberFromAny(v["disk_total_gb"]); ok {
		out.DiskTotalGB = n
	}
	if n, ok := numberFromAny(v["slots_used"]); ok {
		out.SlotsUsed = n
	}
	if n, ok := numberFromAny(v["slots_free"]); ok {
		out.SlotsFree = n
	}
	if n, ok := numberFromAny(v["slots_total"]); ok {
		out.SlotsTotal = n
	}
	if n, ok := numberFromAny(v["open_connections"]); ok {
		out.OpenConnections = n
	}
	if n, ok := numberFromAny(v["users_total"]); ok {
		out.UsersTotal = n
	}
	if n, ok := numberFromAny(v["users_online"]); ok {
		out.UsersOnline = n
	}
	if n, ok := numberFromAny(v["users_offline"]); ok {
		out.UsersOffline = n
	}
	if f, ok := floatFromAny(v["network_in_mbps"]); ok {
		out.NetworkInMbps = f
	}
	if f, ok := floatFromAny(v["network_out_mbps"]); ok {
		out.NetworkOutMbps = f
	}
	if n, ok := numberFromAny(v["bandwidth_mbps"]); ok {
		out.BandwidthMbps = n
	}
	if n, ok := numberFromAny(v["ssh_port"]); ok {
		out.SSHPort = n
	}
	if b, ok := boolFromAny(v["ssh_use_ddns"]); ok {
		out.SSHUseDDNS = b
	}
	if s, ok := stringFromAny(v["ssh_ddns_host"]); ok {
		out.SSHDDNSHost = strings.TrimSpace(s)
	} else if s, ok := stringFromAny(v["ssh_host"]); ok {
		// Backward compatibility for older metadata keys.
		out.SSHDDNSHost = strings.TrimSpace(s)
	}
	if s, ok := stringFromAny(v["stream_http_port"]); ok {
		out.StreamHTTPPort = strings.TrimSpace(s)
	}
	if s, ok := stringFromAny(v["stream_https_port"]); ok {
		out.StreamHTTPSPort = strings.TrimSpace(s)
	}
	if b, ok := boolFromAny(v["stream_http_enabled"]); ok {
		out.StreamHTTPEnabled = boolPtr(b)
	} else if s, ok := stringFromAny(v["stream_http_bind"]); ok {
		b := isPublicBind(s)
		out.StreamHTTPEnabled = boolPtr(b)
	}
	if b, ok := boolFromAny(v["stream_https_enabled"]); ok {
		out.StreamHTTPSEnabled = boolPtr(b)
	} else if s, ok := stringFromAny(v["stream_https_bind"]); ok {
		b := isPublicBind(s)
		out.StreamHTTPSEnabled = boolPtr(b)
	}
	if b, ok := boolFromAny(v["ffmpeg_debug_logs"]); ok {
		out.FFmpegDebugLogs = boolPtr(b)
	}
	if s, ok := stringFromAny(v["public_domain"]); ok {
		out.PublicDomain = strings.TrimSpace(s)
	}
	if b, ok := boolFromAny(v["enable_ssl"]); ok {
		out.EnableSSL = b
	}
	if b, ok := boolFromAny(v["streams_on_demand"]); ok {
		out.StreamsOnDemand = b
	}
	if b, ok := boolFromAny(v["mirror_live"]); ok {
		out.MirrorLive = b
	}
	if rawMirror, ok := v["mirror_bouquet_ids"]; ok {
		out.MirrorBouquetIDs = parseMirrorBouquetIDs(rawMirror)
	}
	if rawRoutes, ok := v["route_countries"]; ok {
		switch t := rawRoutes.(type) {
		case string:
			out.RouteCountries = normalizeGatewayCountryList(strings.FieldsFunc(t, func(r rune) bool {
				return r == '\n' || r == '\r' || r == ',' || r == ';' || r == ' ' || r == '\t'
			}))
		case []any:
			values := make([]string, 0, len(t))
			for _, item := range t {
				if s, ok := stringFromAny(item); ok {
					values = append(values, s)
				}
			}
			out.RouteCountries = normalizeGatewayCountryList(values)
		}
	}
	if n, ok := numberFromAny(v["disk_cleanup_interval_hours"]); ok {
		out.DiskCleanupIntervalHours = clampDiskCleanupIntervalHours(n)
	}
	if s, ok := stringFromAny(v["disk_cleanup_last_run_at"]); ok {
		out.DiskCleanupLastRunAt = strings.TrimSpace(s)
	}
	if n, ok := numberFromAny(v["watchdog_apply_nonce"]); ok {
		out.WatchdogApplyNonce = int64(n)
	}
	if n, ok := numberFromAny(v["stream_monitor_apply_nonce"]); ok {
		out.StreamMonitorApplyNonce = int64(n)
	}
	if s, ok := stringFromAny(v["stream_monitor_profile_id"]); ok {
		out.StreamMonitorProfileID = strings.TrimSpace(s)
	}
	if out.StreamMonitorApplyNonce <= 0 {
		out.StreamMonitorApplyNonce = out.WatchdogApplyNonce
	}
	if out.WatchdogApplyNonce <= 0 {
		out.WatchdogApplyNonce = out.StreamMonitorApplyNonce
	}
	if s, ok := stringFromAny(v["last_error"]); ok {
		out.LastError = strings.TrimSpace(s)
	}
	if s, ok := stringFromAny(v["code_version"]); ok {
		out.CodeVersion = strings.TrimSpace(s)
	} else if s, ok := stringFromAny(v["git_head"]); ok {
		out.CodeVersion = strings.TrimSpace(s)
	}
	return out
}

func numberFromAny(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		return int(t), true
	case int:
		return t, true
	case int64:
		return int(t), true
	case json.Number:
		i, err := t.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	default:
		return 0, false
	}
}

func floatFromAny(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func stringFromAny(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case json.Number:
		return t.String(), true
	default:
		return "", false
	}
}

func boolFromAny(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		raw := strings.ToLower(strings.TrimSpace(t))
		if raw == "" {
			return false, false
		}
		return raw == "1" || raw == "true" || raw == "yes" || raw == "y", true
	default:
		return false, false
	}
}

type settingsSnapshot struct {
	PublicDomain       string
	MainUIDNS          string
	EnableSSL          bool
	StreamHTTPPort     string
	StreamHTTPSPort    string
	StreamHTTPBind     string
	StreamHTTPSBind    string
	StreamHTTPEnabled  bool
	StreamHTTPSEnabled bool
	SlotsTotal         int
	BandwidthMbps      int
	UIPort             string
	UIWhitelist        string
}

func (s *Server) readMainSettingsSnapshot() settingsSnapshot {
	out := settingsSnapshot{
		PublicDomain:    storage.NormalizeDNSHostname(s.cfg.PublicDomain),
		MainUIDNS:       storage.NormalizeDNSHostname(s.cfg.PublicDomain),
		EnableSSL:       s.cfg.EnableSSL,
		StreamHTTPPort:  firstNonEmpty(strings.TrimSpace(s.cfg.StreamHTTPPort), "80"),
		StreamHTTPSPort: firstNonEmpty(strings.TrimSpace(s.cfg.StreamHTTPSPort), "443"),
		StreamHTTPBind:  firstNonEmpty(strings.TrimSpace(s.cfg.StreamHTTPBind), "0.0.0.0"),
		StreamHTTPSBind: firstNonEmpty(strings.TrimSpace(s.cfg.StreamHTTPSBind), "0.0.0.0"),
		SlotsTotal:      s.cfg.MainSlotsTotal,
		BandwidthMbps:   s.cfg.MainBandwidthMbps,
		UIPort:          firstNonEmpty(strings.TrimSpace(s.cfg.UIPort), "8443"),
		UIWhitelist:     strings.TrimSpace(s.cfg.UIWhitelist),
	}
	out.StreamHTTPEnabled = isPublicBind(out.StreamHTTPBind)
	out.StreamHTTPSEnabled = isPublicBind(out.StreamHTTPSBind)
	envMap, err := parseDotEnvFile("/app/.env")
	if err != nil {
		return out
	}
	if v := storage.NormalizeDNSHostname(envMap["PUBLIC_DOMAIN"]); v != "" {
		out.PublicDomain = v
	}
	if v := storage.NormalizeDNSHostname(envMap["MAIN_UI_DNS"]); v != "" {
		out.MainUIDNS = v
	}
	if v := strings.TrimSpace(envMap["STREAM_HTTP_PORT"]); v != "" {
		out.StreamHTTPPort = v
	}
	if v := strings.TrimSpace(envMap["STREAM_HTTPS_PORT"]); v != "" {
		out.StreamHTTPSPort = v
	}
	if v := strings.TrimSpace(envMap["STREAM_HTTP_BIND"]); v != "" {
		out.StreamHTTPBind = v
		out.StreamHTTPEnabled = isPublicBind(v)
	}
	if v := strings.TrimSpace(envMap["STREAM_HTTPS_BIND"]); v != "" {
		out.StreamHTTPSBind = v
		out.StreamHTTPSEnabled = isPublicBind(v)
	}
	if v := strings.TrimSpace(envMap["MAIN_SLOTS_TOTAL"]); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 0 {
			out.SlotsTotal = parsed
		}
	}
	if v := strings.TrimSpace(envMap["MAIN_BANDWIDTH_MBPS"]); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			out.BandwidthMbps = parsed
		}
	}
	if v := strings.TrimSpace(envMap["UI_PORT"]); v != "" {
		out.UIPort = v
	}
	if v, ok := envMap["UI_WHITELIST"]; ok {
		out.UIWhitelist = strings.TrimSpace(v)
	}
	if v, ok := envMap["ENABLE_SSL"]; ok {
		if parsed, valid := boolFromAny(v); valid {
			out.EnableSSL = parsed
		}
	}
	if strings.TrimSpace(out.MainUIDNS) == "" {
		out.MainUIDNS = strings.TrimSpace(out.PublicDomain)
	}
	return out
}

func parseDotEnvFile(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	lines := strings.Split(string(raw), "\n")
	for _, line := range lines {
		item := strings.TrimSpace(line)
		if item == "" || strings.HasPrefix(item, "#") {
			continue
		}
		if strings.HasPrefix(item, "export ") {
			item = strings.TrimSpace(strings.TrimPrefix(item, "export "))
		}
		parts := strings.SplitN(item, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		if key == "" {
			continue
		}
		value = strings.Trim(value, `"'`)
		out[key] = value
	}
	return out, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

const (
	seriesEpisodeVirtualSeriesW          = int64(100000)
	seriesEpisodeVirtualSeasonW          = int64(1000)
	seriesEpisodeLegacyVirtualBase int64 = 9000000000000
)

func buildSeriesEpisodeVirtualID(seriesID int64, seasonNo int, episodeNo int) int64 {
	if seriesID <= 0 || seasonNo <= 0 || episodeNo <= 0 {
		return 0
	}
	if seasonNo > 99 || episodeNo > 999 {
		return 0
	}
	return (seriesID * seriesEpisodeVirtualSeriesW) + int64(seasonNo)*seriesEpisodeVirtualSeasonW + int64(episodeNo)
}

func parseSeriesEpisodeVirtualID(virtualID int64) (seriesID int64, seasonNo int, episodeNo int, ok bool) {
	decode := func(rest int64) (int64, int, int, bool) {
		if rest <= 0 {
			return 0, 0, 0, false
		}
		sid := rest / seriesEpisodeVirtualSeriesW
		rem := rest % seriesEpisodeVirtualSeriesW
		if sid <= 0 {
			return 0, 0, 0, false
		}
		sn := int(rem / seriesEpisodeVirtualSeasonW)
		en := int(rem % seriesEpisodeVirtualSeasonW)
		if sn <= 0 || sn > 99 || en <= 0 || en > 999 {
			return 0, 0, 0, false
		}
		return sid, sn, en, true
	}
	if sid, sn, en, ok := decode(virtualID); ok {
		return sid, sn, en, true
	}
	if virtualID > seriesEpisodeLegacyVirtualBase {
		return decode(virtualID - seriesEpisodeLegacyVirtualBase)
	}
	return 0, 0, 0, false
}

func boolPtr(v bool) *bool {
	return &v
}

func firstNonNilBool(v *bool, fallback bool) bool {
	if v == nil {
		return fallback
	}
	return *v
}

func isPublicBind(bind string) bool {
	v := strings.TrimSpace(bind)
	if v == "" {
		return true
	}
	switch v {
	case "127.0.0.1", "localhost", "::1":
		return false
	default:
		return true
	}
}

func firstPositive(value int, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

func computeHeartbeatState(now time.Time, lastHeartbeatAt string, reportedStatus string, timeoutSec int, lastError string) (bool, string) {
	status := strings.ToUpper(strings.TrimSpace(reportedStatus))
	if status == "OFFLINE" {
		if strings.TrimSpace(lastError) != "" {
			return false, strings.TrimSpace(lastError)
		}
		return false, "node reported offline"
	}
	ts := strings.TrimSpace(lastHeartbeatAt)
	if ts == "" {
		if strings.TrimSpace(lastError) != "" {
			return false, strings.TrimSpace(lastError)
		}
		return false, "no heartbeat received"
	}
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return false, "invalid heartbeat timestamp"
	}
	if timeoutSec <= 0 {
		timeoutSec = 5
	}
	if now.Sub(t) > time.Duration(timeoutSec)*time.Second {
		if strings.TrimSpace(lastError) != "" {
			return false, strings.TrimSpace(lastError)
		}
		return false, "heartbeat timeout"
	}
	return true, ""
}

func effectiveLBHeartbeatTimeoutSec(cfg config.Config) int {
	interval := cfg.LBHeartbeatIntervalSec
	if interval <= 0 {
		interval = 5
	}
	timeout := cfg.LBHeartbeatTimeoutSec
	if timeout <= 0 {
		timeout = interval + 2
	}
	minSafe := interval + 2
	if minSafe < 10 {
		minSafe = 10
	}
	if timeout < minSafe {
		timeout = minSafe
	}
	return timeout
}

func (s *Server) sampleMainNetworkMbps() (float64, float64) {
	rxBytes, txBytes := readNetworkIOBytes()
	now := time.Now()
	s.networkMu.Lock()
	defer s.networkMu.Unlock()
	if s.networkPrevAt.IsZero() {
		s.networkPrevAt = now
		s.networkPrevRx = rxBytes
		s.networkPrevTx = txBytes
		return 0, 0
	}
	deltaSec := now.Sub(s.networkPrevAt).Seconds()
	if deltaSec <= 0 {
		return 0, 0
	}
	var rxDelta uint64
	var txDelta uint64
	if rxBytes >= s.networkPrevRx {
		rxDelta = rxBytes - s.networkPrevRx
	}
	if txBytes >= s.networkPrevTx {
		txDelta = txBytes - s.networkPrevTx
	}
	s.networkPrevAt = now
	s.networkPrevRx = rxBytes
	s.networkPrevTx = txBytes
	return (float64(rxDelta) * 8 / 1_000_000) / deltaSec, (float64(txDelta) * 8 / 1_000_000) / deltaSec
}

func readNetworkIOBytes() (uint64, uint64) {
	raw, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0, 0
	}
	var rxTotal uint64
	var txTotal uint64
	for _, line := range strings.Split(string(raw), "\n") {
		item := strings.TrimSpace(line)
		if item == "" || !strings.Contains(item, ":") {
			continue
		}
		parts := strings.SplitN(item, ":", 2)
		if len(parts) != 2 {
			continue
		}
		iface := strings.TrimSpace(parts[0])
		if iface == "" || iface == "lo" {
			continue
		}
		fields := strings.Fields(strings.TrimSpace(parts[1]))
		if len(fields) < 9 {
			continue
		}
		rxBytes, errRx := strconv.ParseUint(fields[0], 10, 64)
		txBytes, errTx := strconv.ParseUint(fields[8], 10, 64)
		if errRx != nil || errTx != nil {
			continue
		}
		rxTotal += rxBytes
		txTotal += txBytes
	}
	return rxTotal, txTotal
}

func mapNodeStatus(status string) string {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "ONLINE", "ACTIVE":
		return "ACTIVE"
	case "OFFLINE", "DISABLED":
		return "OFFLINE"
	default:
		return "COOLDOWN"
	}
}

func calculateCPUPercent(cores int) float64 {
	if cores <= 0 {
		return 0
	}
	load1 := readLoadAverage1()
	return math.Min((load1/float64(cores))*100.0, 100.0)
}

func readLoadAverage1() float64 {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	parts := strings.Fields(string(b))
	if len(parts) < 1 {
		return 0
	}
	f, err := strconv.ParseFloat(parts[0], 64)
	if err != nil {
		return 0
	}
	return f
}

func readMemInfoMB() (used int, total int) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	var totalKB int
	var availKB int
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalKB, _ = strconv.Atoi(fields[1])
		case "MemAvailable:":
			availKB, _ = strconv.Atoi(fields[1])
		}
	}
	if totalKB <= 0 {
		return 0, 0
	}
	usedKB := totalKB - availKB
	if usedKB < 0 {
		usedKB = 0
	}
	return usedKB / 1024, totalKB / 1024
}

func readDiskInfoGB(path string) (used int, total int) {
	target := strings.TrimSpace(path)
	if target == "" {
		target = "/"
	}
	used, total, ok := readDiskFromTarget(target)
	if ok {
		return used, total
	}
	if target != "/" {
		used, total, ok = readDiskFromTarget("/")
		if ok {
			return used, total
		}
	}
	return 0, 0
}

func readDiskFromTarget(target string) (used int, total int, ok bool) {
	out, err := exec.Command("df", "-k", target).Output()
	if err != nil {
		return 0, 0, false
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return 0, 0, false
	}
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 3 {
		return 0, 0, false
	}
	totalKB, err1 := strconv.Atoi(fields[1])
	usedKB, err2 := strconv.Atoi(fields[2])
	if err1 != nil || err2 != nil || totalKB <= 0 || usedKB < 0 {
		return 0, 0, false
	}
	return usedKB / (1024 * 1024), totalKB / (1024 * 1024), true
}

func resolveHostIPv4(host string) string {
	h := strings.TrimSpace(host)
	if h == "" {
		return "-"
	}
	if ip := net.ParseIP(h); ip != nil {
		return h
	}
	ips, err := net.LookupIP(h)
	if err != nil || len(ips) == 0 {
		return "-"
	}
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
	}
	return ips[0].String()
}

func resolveHostIPv4All(host string) []string {
	h := strings.TrimSpace(host)
	if h == "" {
		return nil
	}
	if ip := ipv4Only(h); ip != "" {
		return []string{ip}
	}
	ips, err := net.LookupIP(h)
	if err != nil || len(ips) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		v := ipv4Only(ip.String())
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

var pingTimeRegex = regexp.MustCompile(`time[=<]\s*([0-9]+(?:\.[0-9]+)?)\s*ms`)

func probePingMs(host string) int {
	target := strings.TrimSpace(host)
	if target == "" || target == "-" {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ping", "-n", "-c", "1", "-W", "1", target).CombinedOutput()
	if err != nil {
		return 0
	}
	match := pingTimeRegex.FindStringSubmatch(string(out))
	if len(match) != 2 {
		return 0
	}
	v, convErr := strconv.ParseFloat(strings.TrimSpace(match[1]), 64)
	if convErr != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return int(math.Round(v))
}

func shouldReplaceInternalHeartbeatURL(raw string) bool {
	u := strings.TrimSpace(raw)
	if u == "" {
		return true
	}
	parsed, err := neturl.Parse(u)
	if err != nil {
		// Invalid URL should be replaced by a generated safe one.
		return true
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return true
	}
	if host == "kalyx-api" || host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	if strings.HasSuffix(host, ".local") {
		return true
	}
	return false
}

func parseHeartbeatHost(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return ""
	}
	parsed, err := neturl.Parse(u)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Hostname())
}

func buildHeartbeatURLForHost(scheme, defaultPort, uiPort, host string) string {
	h := strings.TrimSpace(host)
	if h == "" {
		return ""
	}
	base := scheme + "://" + h
	if strings.TrimSpace(uiPort) != "" && strings.TrimSpace(uiPort) != defaultPort {
		base = base + ":" + strings.TrimSpace(uiPort)
	}
	return base + "/api/internal/nodes/heartbeat"
}

func (s *Server) computeLBMainHeartbeatTargets(ctx context.Context) []string {
	mainHeartbeatURL := strings.TrimSpace(s.cfg.MainHeartbeatURL)
	mainCfg := s.readMainSettingsSnapshot()
	scheme := "http"
	defaultPort := "80"
	if mainCfg.EnableSSL {
		scheme = "https"
		defaultPort = "443"
	}
	uiPort := strings.TrimSpace(mainCfg.UIPort)
	if uiPort == "" {
		uiPort = "8443"
	}

	addHost := func(out *[]string, seen map[string]bool, host string) {
		h := strings.TrimSpace(host)
		if h == "" {
			return
		}
		key := strings.ToLower(h)
		if seen[key] {
			return
		}
		seen[key] = true
		*out = append(*out, h)
	}

	hosts := make([]string, 0, 8)
	seen := map[string]bool{}
	// Control-plane endpoints are exposed on UI ingress; prefer UI DNS first.
	addHost(&hosts, seen, strings.TrimSpace(mainCfg.MainUIDNS))
	if fallbackUIDNS, err := s.repo.GetRuntimeSecret(ctx, "main_ui_dns"); err == nil {
		addHost(&hosts, seen, fallbackUIDNS)
	}
	if !shouldReplaceInternalHeartbeatURL(mainHeartbeatURL) {
		if explicitHost := parseHeartbeatHost(mainHeartbeatURL); explicitHost != "" {
			addHost(&hosts, seen, explicitHost)
		}
	}
	if len(hosts) == 0 {
		addHost(&hosts, seen, strings.TrimSpace(mainCfg.PublicDomain))
		addHost(&hosts, seen, strings.TrimSpace(s.cfg.PublicDomain))
	}

	if len(hosts) == 0 {
		if entries, err := s.repo.ListDNSEntries(ctx); err == nil {
			for _, entry := range entries {
				if entry.LBNodeID != nil || !strings.EqualFold(strings.TrimSpace(entry.State), "ACTIVE") {
					continue
				}
				host := strings.TrimSpace(entry.Hostname)
				if host == "" {
					continue
				}
				if mainCfg.EnableSSL && !hasLocalCertForHost(host) {
					continue
				}
				addHost(&hosts, seen, host)
			}
		}
	}

	out := make([]string, 0, len(hosts))
	for _, host := range hosts {
		if built := buildHeartbeatURLForHost(scheme, defaultPort, uiPort, host); built != "" {
			out = append(out, built)
		}
	}
	if len(out) == 0 && mainHeartbeatURL != "" {
		return []string{mainHeartbeatURL}
	}
	return out
}

func (s *Server) propagateMainHeartbeatTargetsToAllLBs(targets []string) {
	if len(targets) == 0 {
		return
	}
	mainHeartbeatURL := strings.ReplaceAll(strings.TrimSpace(targets[0]), "'", "")
	mainHeartbeatURLs := strings.ReplaceAll(strings.TrimSpace(strings.Join(targets, ",")), "'", "")
	if mainHeartbeatURL == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		log.Printf("warning: ui dns heartbeat sync: failed to list lb nodes: %v", err)
		return
	}
	quotedHB := shellSingleQuote(mainHeartbeatURL)
	quotedHBs := shellSingleQuote(mainHeartbeatURLs)
	remoteBody := "set -e; repo_dir=\"$HOME/kalyx\"; " +
		"if [ ! -d \"$repo_dir\" ]; then repo_dir=/root/kalyx; fi; " +
		"cd \"$repo_dir\"; f=.env; " +
		"upsert(){ k=\"$1\"; v=\"$2\"; if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; else echo \"${k}=${v}\" >> \"$f\"; fi; }; " +
		"upsert MAIN_HEARTBEAT_URL \"${HB_URL}\"; upsert MAIN_HEARTBEAT_URLS \"${HB_URLS}\"; " +
		"docker compose -f docker-compose.lb.yml up -d --no-deps --force-recreate kalyx-lb-agent >/dev/null 2>&1 || " +
		"docker compose -f docker-compose.lb.yml restart kalyx-lb-agent >/dev/null 2>&1 || true"
	for _, node := range nodes {
		if node.ID <= 0 {
			continue
		}
		payload := "HB_URL=" + quotedHB + "; HB_URLS=" + quotedHBs + "; " + remoteBody
		cmd := "bash -lc " + shellSingleQuote(payload)
		if _, runErr := s.runLBSSH(ctx, node.ID, cmd, 75*time.Second); runErr != nil {
			log.Printf("warning: ui dns heartbeat sync failed on lb=%d (%s): %v", node.ID, strings.TrimSpace(node.Name), runErr)
		}
	}
}

func (s *Server) computeLBMainHeartbeatURL(ctx context.Context) string {
	targets := s.computeLBMainHeartbeatTargets(ctx)
	if len(targets) > 0 {
		return targets[0]
	}
	return strings.TrimSpace(s.cfg.MainHeartbeatURL)
}

func (s *Server) handleAdminServerFFmpegUpdateByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/servers/ffmpeg/update/"), "/")
	if id == "" {
		http.Error(w, "missing job id", http.StatusBadRequest)
		return
	}
	job, found := s.getFFmpegUpdateJob(id)
	if !found {
		http.Error(w, "job not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) newFFmpegUpdateJob(initialLog string, prefix string) *ProvisionJob {
	id := fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	now := time.Now().UTC().Format(time.RFC3339)
	first := strings.TrimSpace(initialLog)
	if first == "" {
		first = "Update job created"
	}
	job := &ProvisionJob{
		ID:        id,
		Status:    "running",
		Logs:      []string{first},
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.ffmpegUpdateMu.Lock()
	s.ffmpegUpdateJobs[id] = job
	s.ffmpegUpdateMu.Unlock()
	return job
}

func (s *Server) getFFmpegUpdateJob(id string) (ProvisionJob, bool) {
	s.ffmpegUpdateMu.Lock()
	defer s.ffmpegUpdateMu.Unlock()
	j, ok := s.ffmpegUpdateJobs[id]
	if !ok {
		return ProvisionJob{}, false
	}
	clone := *j
	clone.Logs = append([]string{}, j.Logs...)
	return clone, true
}

func (s *Server) appendFFmpegUpdateLog(jobID string, line string) {
	s.ffmpegUpdateMu.Lock()
	defer s.ffmpegUpdateMu.Unlock()
	j, ok := s.ffmpegUpdateJobs[jobID]
	if !ok {
		return
	}
	stamp := time.Now().UTC().Format("15:04:05")
	j.Logs = append(j.Logs, "["+stamp+"] "+line)
	if len(j.Logs) > 900 {
		j.Logs = j.Logs[len(j.Logs)-900:]
	}
	j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
}

func (s *Server) finalizeFFmpegUpdateJob(jobID string, err error) {
	s.ffmpegUpdateMu.Lock()
	defer s.ffmpegUpdateMu.Unlock()
	j, ok := s.ffmpegUpdateJobs[jobID]
	if !ok {
		return
	}
	if err != nil {
		j.Status = "failed"
		j.Error = err.Error()
	} else {
		j.Status = "success"
	}
	j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
}

func (s *Server) runFFmpegUpdateJob(jobID string, target string) {
	defer func() {
		if r := recover(); r != nil {
			s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("panic: %v", r))
		}
	}()
	target = strings.TrimSpace(target)
	if target == "" {
		target = "main"
	}
	s.appendFFmpegUpdateLog(jobID, "Start update for "+target)
	if !strings.HasPrefix(target, "lb:") {
		command := "git pull && bash scripts/reconcile.sh"
		s.appendFFmpegUpdateLog(jobID, "Manual mode for non-LB target")
		s.appendFFmpegUpdateLog(jobID, "$ "+command)
		s.finalizeFFmpegUpdateJob(jobID, nil)
		return
	}
	lbID, err := parseLBServerID(target)
	if err != nil {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("invalid lb server id"))
		return
	}
	if err := s.updateOneLB(context.Background(), jobID, lbID); err != nil {
		s.finalizeFFmpegUpdateJob(jobID, err)
		return
	}
	s.finalizeFFmpegUpdateJob(jobID, nil)
}

func (s *Server) newProvisionJob() *ProvisionJob {
	id := fmt.Sprintf("lb-%d", time.Now().UnixNano())
	now := time.Now().UTC().Format(time.RFC3339)
	job := &ProvisionJob{
		ID:        id,
		Status:    "running",
		Logs:      []string{"Provision job created"},
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.provisionMu.Lock()
	s.provisionJobs[id] = job
	s.provisionMu.Unlock()
	return job
}

func (s *Server) getProvisionJob(id string) (ProvisionJob, bool) {
	s.provisionMu.Lock()
	defer s.provisionMu.Unlock()
	j, ok := s.provisionJobs[id]
	if !ok {
		return ProvisionJob{}, false
	}
	clone := *j
	clone.Logs = append([]string{}, j.Logs...)
	return clone, true
}

func (s *Server) appendProvisionLog(jobID string, line string) {
	s.provisionMu.Lock()
	defer s.provisionMu.Unlock()
	j, ok := s.provisionJobs[jobID]
	if !ok {
		return
	}
	stamp := time.Now().UTC().Format("15:04:05")
	j.Logs = append(j.Logs, "["+stamp+"] "+line)
	if len(j.Logs) > 600 {
		j.Logs = j.Logs[len(j.Logs)-600:]
	}
	j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
}

func (s *Server) finalizeProvisionJob(jobID string, err error) {
	s.provisionMu.Lock()
	defer s.provisionMu.Unlock()
	j, ok := s.provisionJobs[jobID]
	if !ok {
		return
	}
	if err != nil {
		j.Status = "failed"
		j.Error = err.Error()
	} else {
		j.Status = "success"
	}
	j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
}

func (s *Server) runProvisionLB(jobID string, host string, sshPort int, newSSHPort int, rootPassword, lbNodeName, lbPublicIP string) {
	defer func() {
		if r := recover(); r != nil {
			s.finalizeProvisionJob(jobID, fmt.Errorf("panic: %v", r))
		}
	}()

	run := func(label string, args ...string) error {
		s.appendProvisionLog(jobID, "$ "+label)
		cmd := exec.Command(args[0], args[1:]...)
		out, err := cmd.CombinedOutput()
		if len(out) > 0 {
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				if strings.TrimSpace(line) != "" {
					s.appendProvisionLog(jobID, line)
				}
			}
		}
		if err != nil {
			return fmt.Errorf("%s failed: %w", label, err)
		}
		return nil
	}

	sshTarget := "root@" + host
	sshPortStr := strconv.Itoa(sshPort)
	useKeyAuth := false

	// Ensure the LB node exists in DB early, so we can persist ssh_port and show it in UI.
	_ = s.repo.UpsertLBHeartbeat(context.Background(), storage.HeartbeatInput{
		Name:          lbNodeName,
		PublicIP:      lbPublicIP,
		Status:        "OFFLINE",
		CapacityScore: 0,
		Metadata:      "{}",
	})

	if err := os.MkdirAll("/app/deploy/ssh", 0o700); err != nil {
		s.finalizeProvisionJob(jobID, fmt.Errorf("prepare ssh dir: %w", err))
		return
	}
	if _, err := os.Stat(s.provisionSSHKey); os.IsNotExist(err) {
		if err := run("generate provisioning ssh key", "ssh-keygen", "-t", "ed25519", "-N", "", "-f", s.provisionSSHKey); err != nil {
			s.finalizeProvisionJob(jobID, err)
			return
		}
	}
	pubPath := s.provisionSSHKey + ".pub"

	if err := run(
		"connect by password",
		"sshpass", "-p", rootPassword, "ssh", "-o", "StrictHostKeyChecking=no", "-p", sshPortStr, sshTarget,
		"mkdir -p /root/.ssh && chmod 700 /root/.ssh && touch /root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys",
	); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := run(
		"upload public key",
		"sshpass", "-p", rootPassword, "scp", "-P", sshPortStr, "-o", "StrictHostKeyChecking=no", pubPath, sshTarget+":/tmp/kalyx_main.pub",
	); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := run(
		"activate key auth",
		"sshpass", "-p", rootPassword, "ssh", "-o", "StrictHostKeyChecking=no", "-p", sshPortStr, sshTarget,
		"printf '\\n' >> /root/.ssh/authorized_keys && cat /tmp/kalyx_main.pub >> /root/.ssh/authorized_keys && sed -i 's/\\r$//' /root/.ssh/authorized_keys && awk 'NF && !seen[$0]++' /root/.ssh/authorized_keys > /root/.ssh/authorized_keys.tmp && mv /root/.ssh/authorized_keys.tmp /root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys && rm -f /tmp/kalyx_main.pub",
	); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := run(
		"validate key auth",
		"ssh", "-i", s.provisionSSHKey, "-o", "StrictHostKeyChecking=no", "-o", "BatchMode=yes", "-p", sshPortStr, sshTarget,
		"echo key-auth-ok",
	); err == nil {
		useKeyAuth = true
	} else {
		s.appendProvisionLog(jobID, "Key auth unavailable, continuing with password auth for this run")
	}

	remoteSSH := func(label string, remoteCmd string) error {
		args := provisionSSHKeepaliveFlags(sshPortStr)
		if useKeyAuth {
			cmd := append([]string{"ssh", "-i", s.provisionSSHKey, "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes"}, args...)
			cmd = append(cmd, sshTarget, remoteCmd)
			return run(label, cmd...)
		}
		cmd := append([]string{"sshpass", "-p", rootPassword, "ssh"}, args...)
		cmd = append(cmd, sshTarget, remoteCmd)
		return run(label, cmd...)
	}
	remoteSSHOut := func(label string, remoteCmd string) (string, error) {
		args := provisionSSHKeepaliveFlags(sshPortStr)
		var cmdArgs []string
		if useKeyAuth {
			cmdArgs = append([]string{"ssh", "-i", s.provisionSSHKey, "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes"}, args...)
		} else {
			cmdArgs = append([]string{"sshpass", "-p", rootPassword, "ssh"}, args...)
		}
		cmdArgs = append(cmdArgs, sshTarget, remoteCmd)
		cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
		out, err := cmd.CombinedOutput()
		msg := strings.TrimSpace(string(out))
		if err != nil {
			if msg == "" {
				msg = err.Error()
			}
			return msg, fmt.Errorf("%s failed: %w", label, err)
		}
		return msg, nil
	}
	remoteSCP := func(label string, localPath string, remotePath string) error {
		if useKeyAuth {
			return run(label, "scp", "-i", s.provisionSSHKey, "-o", "StrictHostKeyChecking=no", "-P", sshPortStr, localPath, sshTarget+":"+remotePath)
		}
		return run(label, "sshpass", "-p", rootPassword, "scp", "-P", sshPortStr, "-o", "StrictHostKeyChecking=no", localPath, sshTarget+":"+remotePath)
	}

	// Optional: add an extra SSH port (keeps 22 open, just adds a new Port line).
	if newSSHPort > 0 && newSSHPort != sshPort {
		newPortStr := strconv.Itoa(newSSHPort)
		cmd := fmt.Sprintf("bash -lc 'set -e; p=%s; if command -v ufw >/dev/null 2>&1; then ufw allow ${p}/tcp >/dev/null 2>&1 || true; fi; if ! grep -qE \"^[[:space:]]*Port[[:space:]]+22[[:space:]]*$\" /etc/ssh/sshd_config; then echo \"Port 22\" >> /etc/ssh/sshd_config; fi; if ! grep -qE \"^[[:space:]]*Port[[:space:]]+${p}[[:space:]]*$\" /etc/ssh/sshd_config; then echo \"Port ${p}\" >> /etc/ssh/sshd_config; fi; systemctl restart ssh 2>/dev/null || systemctl restart sshd 2>/dev/null || service ssh restart 2>/dev/null || true; sleep 2' ", newPortStr)
		if err := remoteSSH("configure ssh port", cmd); err != nil {
			s.appendProvisionLog(jobID, "SSH port change failed; continuing on original port")
		} else if err := run(
			"validate ssh on new port",
			"ssh", "-i", s.provisionSSHKey, "-o", "StrictHostKeyChecking=no", "-o", "BatchMode=yes", "-p", newPortStr, sshTarget,
			"echo ssh-port-ok",
		); err == nil {
			sshPortStr = newPortStr
			_ = s.repo.SetLBNodeSSHPortByName(context.Background(), lbNodeName, newSSHPort)
			s.appendProvisionLog(jobID, "SSH port updated; continuing on new port")
		} else {
			s.appendProvisionLog(jobID, "New SSH port not reachable with key; continuing on original port")
		}
	}

	mainHeartbeatTargets := s.computeLBMainHeartbeatTargets(context.Background())
	mainHeartbeatURL := ""
	if len(mainHeartbeatTargets) > 0 {
		mainHeartbeatURL = strings.TrimSpace(mainHeartbeatTargets[0])
	}
	mainHeartbeatURLs := strings.Join(mainHeartbeatTargets, ",")
	envContent := fmt.Sprintf(`DEPLOY_MODE=lb
APP_ENV=production
APP_PORT=8080
DATABASE_URL=
REDIS_ADDR=redis:6379
ENC_KEY=
JWT_SIGN_KEY=%s
DB_PASSWORD=
INTERNAL_API_TOKEN=%s
ADMIN_USERNAME=admin
ADMIN_PASSWORD=
LB_NODE_NAME=%s
LB_PUBLIC_IP=%s
LB_ID=%s
MAIN_HEARTBEAT_URL=%s
MAIN_HEARTBEAT_URLS=%s
MAIN_LB_REVOKE_URL=
LB_IDLE_TIMEOUT_SEC=90
PLAYBACK_SESSION_IDLE_SEC=43200
PLAYBACK_JWT_TTL_SEC=43200
VOD_PLAYBACK_JWT_TTL_SEC=14400
LB_SLOTS_TOTAL=%d
MAIN_SLOTS_TOTAL=0
LB_BANDWIDTH_MBPS=%d
MAIN_BANDWIDTH_MBPS=0
FFMPEG_BIN=/opt/kalyx/bin/ffmpeg
FFMPEG_OUTPUT_ROOT=/tmp/kalyx-streams
LB_FFMPEG_DEBUG_LOGS=false
STREAM_SOURCE_TEMPLATE=
STREAM_HTTP_PORT=80
STREAM_HTTPS_PORT=443
STREAM_HTTP_BIND=0.0.0.0
STREAM_HTTPS_BIND=0.0.0.0
PUBLIC_DOMAIN=%s
ENABLE_SSL=false
`, s.cfg.JWTSignKey, s.cfg.InternalAPIToken, lbNodeName, lbPublicIP, lbNodeName, mainHeartbeatURL, mainHeartbeatURLs, s.cfg.LBSlotsTotal, s.cfg.LBBandwidthMbps, lbPublicIP)

	tmpFile, err := os.CreateTemp("", "kalyx-lb-env-*.env")
	if err != nil {
		s.finalizeProvisionJob(jobID, fmt.Errorf("create temp env: %w", err))
		return
	}
	tmpPath := tmpFile.Name()
	_, _ = tmpFile.WriteString(envContent)
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)
	bundlePath := strings.TrimSuffix(tmpPath, ".env") + ".tar.gz"
	defer os.Remove(bundlePath)

	if err := remoteSSH("install docker if missing", "bash -lc 'if ! command -v docker >/dev/null 2>&1; then apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y docker.io git && systemctl enable --now docker || true; fi; if ! docker compose version >/dev/null 2>&1; then apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y docker-compose-plugin >/dev/null 2>&1 || DEBIAN_FRONTEND=noninteractive apt-get install -y docker-compose-v2 >/dev/null 2>&1 || true; fi; if ! docker buildx version >/dev/null 2>&1; then apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y docker-buildx >/dev/null 2>&1 || DEBIAN_FRONTEND=noninteractive apt-get install -y docker-buildx-plugin >/dev/null 2>&1 || true; fi; docker compose version >/dev/null 2>&1 || { echo DOCKER_COMPOSE_V2_REQUIRED; exit 1; }'"); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	tarArgs := append([]string{"tar"}, kalyxSourceBundleTarArgs(bundlePath)...)
	if err := run("create source bundle", tarArgs...); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := remoteSSH("prepare remote workspace", "bash -lc 'rm -rf /root/kalyx && mkdir -p /root/kalyx'"); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := remoteSCP("upload source bundle", bundlePath, "/root/kalyx-bundle.tar.gz"); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := remoteSSH("extract source bundle", "bash -lc 'tar -xzf /root/kalyx-bundle.tar.gz -C /root/kalyx && rm -f /root/kalyx-bundle.tar.gz'"); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := remoteSCP("upload lb env", tmpPath, "/root/kalyx/.env"); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := s.runDetachedLBReconcile(jobID, remoteSSHOut); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	s.appendProvisionLog(jobID, "LB provisioning completed successfully")
	s.finalizeProvisionJob(jobID, nil)
}

func (s *Server) runProvisionProxy(jobID string, host string, sshPort int, newSSHPort int, rootPassword, proxyName, proxyPublicIP, mainDNSUpstream string, upstreamHTTPSPort int, disableHTTP bool, httpsPort int, upstreamKind string, upstreamLBID int64) {
	defer func() {
		if r := recover(); r != nil {
			s.finalizeProvisionJob(jobID, fmt.Errorf("panic: %v", r))
		}
	}()

	run := func(label string, args ...string) error {
		s.appendProvisionLog(jobID, "$ "+label)
		cmd := exec.Command(args[0], args[1:]...)
		out, err := cmd.CombinedOutput()
		if len(out) > 0 {
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				if strings.TrimSpace(line) != "" {
					s.appendProvisionLog(jobID, line)
				}
			}
		}
		if err != nil {
			return fmt.Errorf("%s failed: %w", label, err)
		}
		return nil
	}

	if upstreamKind != "lb" {
		upstreamKind = "main"
	}
	metadata := map[string]any{
		"main_dns_upstream":     strings.TrimSpace(mainDNSUpstream),
		"upstream_kind":         upstreamKind,
		"upstream_https_port":   normalizePortOrDefault(upstreamHTTPSPort, 443),
		"disable_http_listener": disableHTTP,
		"https_port":            normalizePortOrDefault(httpsPort, 443),
		"provision_mode":        "proxy-to-main-stream",
	}
	if upstreamKind == "lb" && upstreamLBID > 0 {
		metadata["upstream_lb_id"] = upstreamLBID
		metadata["provision_mode"] = "proxy-to-lb-stream"
	}
	metadataJSON, _ := json.Marshal(metadata)
	proxyNode, err := s.repo.UpsertProxyNode(context.Background(), storage.UpsertProxyNodeInput{
		Name:     proxyName,
		Host:     host,
		PublicIP: proxyPublicIP,
		SSHPort:  sshPort,
		Status:   "PROVISIONING",
		Metadata: string(metadataJSON),
	})
	if err != nil {
		s.finalizeProvisionJob(jobID, fmt.Errorf("prepare proxy node: %w", err))
		return
	}

	sshTarget := "root@" + host
	sshPortStr := strconv.Itoa(sshPort)
	effectiveSSHPort := sshPort
	useKeyAuth := false

	if err := os.MkdirAll("/app/deploy/ssh", 0o700); err != nil {
		s.finalizeProvisionJob(jobID, fmt.Errorf("prepare ssh dir: %w", err))
		return
	}
	if _, err := os.Stat(s.provisionSSHKey); os.IsNotExist(err) {
		if err := run("generate provisioning ssh key", "ssh-keygen", "-t", "ed25519", "-N", "", "-f", s.provisionSSHKey); err != nil {
			s.finalizeProvisionJob(jobID, err)
			return
		}
	}
	pubPath := s.provisionSSHKey + ".pub"

	if err := run(
		"connect by password",
		"sshpass", "-p", rootPassword, "ssh", "-o", "StrictHostKeyChecking=no", "-p", sshPortStr, sshTarget,
		"mkdir -p /root/.ssh && chmod 700 /root/.ssh && touch /root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys",
	); err != nil {
		_ = s.repo.UpdateProxyNode(context.Background(), proxyNode.ID, storage.UpsertProxyNodeInput{
			Name:     proxyName,
			Host:     host,
			PublicIP: proxyPublicIP,
			SSHPort:  effectiveSSHPort,
			Status:   "ERROR",
			Metadata: `{"last_error":"password auth failed"}`,
		})
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := run(
		"upload public key",
		"sshpass", "-p", rootPassword, "scp", "-P", sshPortStr, "-o", "StrictHostKeyChecking=no", pubPath, sshTarget+":/tmp/kalyx_main.pub",
	); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := run(
		"activate key auth",
		"sshpass", "-p", rootPassword, "ssh", "-o", "StrictHostKeyChecking=no", "-p", sshPortStr, sshTarget,
		"printf '\\n' >> /root/.ssh/authorized_keys && cat /tmp/kalyx_main.pub >> /root/.ssh/authorized_keys && sed -i 's/\\r$//' /root/.ssh/authorized_keys && awk 'NF && !seen[$0]++' /root/.ssh/authorized_keys > /root/.ssh/authorized_keys.tmp && mv /root/.ssh/authorized_keys.tmp /root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys && rm -f /tmp/kalyx_main.pub",
	); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}
	if err := run(
		"validate key auth",
		"ssh", "-i", s.provisionSSHKey, "-o", "StrictHostKeyChecking=no", "-o", "BatchMode=yes", "-p", sshPortStr, sshTarget,
		"echo key-auth-ok",
	); err == nil {
		useKeyAuth = true
	} else {
		s.appendProvisionLog(jobID, "Key auth unavailable, continuing with password auth for this run")
	}

	remoteSSH := func(label string, remoteCmd string) error {
		if useKeyAuth {
			return run(label, "ssh", "-i", s.provisionSSHKey, "-o", "StrictHostKeyChecking=no", "-p", sshPortStr, sshTarget, remoteCmd)
		}
		return run(label, "sshpass", "-p", rootPassword, "ssh", "-o", "StrictHostKeyChecking=no", "-p", sshPortStr, sshTarget, remoteCmd)
	}

	if newSSHPort > 0 && newSSHPort != sshPort {
		newPortStr := strconv.Itoa(newSSHPort)
		cmd := fmt.Sprintf("bash -lc 'set -e; p=%s; if command -v ufw >/dev/null 2>&1; then ufw allow ${p}/tcp >/dev/null 2>&1 || true; fi; if ! grep -qE \"^[[:space:]]*Port[[:space:]]+22[[:space:]]*$\" /etc/ssh/sshd_config; then echo \"Port 22\" >> /etc/ssh/sshd_config; fi; if ! grep -qE \"^[[:space:]]*Port[[:space:]]+${p}[[:space:]]*$\" /etc/ssh/sshd_config; then echo \"Port ${p}\" >> /etc/ssh/sshd_config; fi; systemctl restart ssh 2>/dev/null || systemctl restart sshd 2>/dev/null || service ssh restart 2>/dev/null || true; sleep 2' ", newPortStr)
		if err := remoteSSH("configure ssh port", cmd); err != nil {
			s.appendProvisionLog(jobID, "SSH port change failed; continuing on original port")
		} else if err := run(
			"validate ssh on new port",
			"ssh", "-i", s.provisionSSHKey, "-o", "StrictHostKeyChecking=no", "-o", "BatchMode=yes", "-p", newPortStr, sshTarget,
			"echo ssh-port-ok",
		); err == nil {
			sshPortStr = newPortStr
			effectiveSSHPort = newSSHPort
			_ = s.repo.SetProxyNodeSSHPortByName(context.Background(), proxyName, newSSHPort)
			s.appendProvisionLog(jobID, "SSH port updated; continuing on new port")
		} else {
			s.appendProvisionLog(jobID, "New SSH port not reachable with key; continuing on original port")
		}
	}

	installNginxCmd := strings.TrimSpace(`
set -e
export DEBIAN_FRONTEND=noninteractive
apt_retry() {
  n=0
  until [ "$n" -ge 4 ]; do
    "$@" && return 0
    n=$((n+1))
    echo "apt command failed (attempt ${n}); retrying in 5s..."
    sleep 5
  done
  return 1
}
apt_retry apt-get -o Dpkg::Lock::Timeout=120 -y update
apt_retry apt-get -o Dpkg::Lock::Timeout=120 -y install nginx curl ca-certificates
systemctl enable nginx || true
systemctl restart nginx
nginx -t
`)
	if err := remoteSSH("install nginx", "bash -lc "+shellSingleQuote(installNginxCmd)); err != nil {
		s.finalizeProvisionJob(jobID, err)
		return
	}

	if _, err := s.applyProxyNginxConfig(context.Background(), proxyNode, mainDNSUpstream, normalizePortOrDefault(upstreamHTTPSPort, 443), "", disableHTTP, normalizePortOrDefault(httpsPort, 443), false); err != nil {
		_ = s.repo.UpdateProxyNode(context.Background(), proxyNode.ID, storage.UpsertProxyNodeInput{
			Name:     proxyName,
			Host:     host,
			PublicIP: proxyPublicIP,
			SSHPort:  effectiveSSHPort,
			Status:   "ERROR",
			Metadata: `{"last_error":"nginx configure failed"}`,
		})
		s.finalizeProvisionJob(jobID, err)
		return
	}

	finalMetadata := map[string]any{
		"main_dns_upstream":     strings.TrimSpace(mainDNSUpstream),
		"upstream_kind":         upstreamKind,
		"upstream_https_port":   normalizePortOrDefault(upstreamHTTPSPort, 443),
		"disable_http_listener": disableHTTP,
		"https_port":            normalizePortOrDefault(httpsPort, 443),
		"provision_mode":        "proxy-to-main-stream",
		"provisioned_at":        time.Now().UTC().Format(time.RFC3339),
	}
	if upstreamKind == "lb" && upstreamLBID > 0 {
		finalMetadata["upstream_lb_id"] = upstreamLBID
		finalMetadata["provision_mode"] = "proxy-to-lb-stream"
	}
	finalJSON, _ := json.Marshal(finalMetadata)
	_ = s.repo.UpdateProxyNode(context.Background(), proxyNode.ID, storage.UpsertProxyNodeInput{
		Name:     proxyName,
		Host:     host,
		PublicIP: proxyPublicIP,
		SSHPort:  effectiveSSHPort,
		Status:   "ONLINE",
		Metadata: string(finalJSON),
	})
	s.appendProvisionLog(jobID, "Proxy provisioning completed successfully")
	s.finalizeProvisionJob(jobID, nil)
}
