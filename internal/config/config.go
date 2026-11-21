package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Env                      string
	Port                     string
	SessionManagerPort       string
	SessionManagerURL        string
	SessionManagerToken      string
	SessionManagerEnabled    bool
	SessionManagerEnforce    bool
	SessionManagerPresence   bool
	SessionManagerShadow     bool
	SessionManagerTimeoutMS  int
	DatabaseURL              string
	RedisAddr                string
	JWTSignKey               string
	EncKey                   string
	AdminUser                string
	AdminPass                string
	InternalAPIToken         string
	RotateAPIToken           string
	LBNodeName               string
	LBPublicIP               string
	LBID                     string
	MainHeartbeatURL         string
	MainHeartbeatURLs        string
	MainLBRevokeURL          string
	FFMPEGBin                string
	FFMPEGOutputRoot         string
	FFMPEGArchiveRoot        string
	LBFFmpegDebugLogs        bool
	StreamSourceTpl          string
	LBIdleTimeoutSec         int
	PlaybackSessionIdleSec   int
	PlaybackJWTTTLSec        int
	VODPlaybackJWTTTLSec     int
	LBSlotsTotal             int
	MainSlotsTotal           int
	LBBandwidthMbps          int
	MainBandwidthMbps        int
	LBHeartbeatIntervalSec   int
	LBDesiredSyncIntervalSec int
	LBSlotSyncIntervalSec    int
	LBHeartbeatTimeoutSec    int
	PublicDomain             string
	StreamHTTPPort           string
	StreamHTTPSPort          string
	StreamHTTPBind           string
	StreamHTTPSBind          string
	UIPort                   string
	UIWhitelist              string
	EnableSSL                bool
	PanelAllowBasicAuth      bool
	PanelBasicAuthExplicit   bool
	StreamMonitorEnabled     bool
	StreamMonitorShadowMode  bool
	StreamMonitorPort        string
	StreamMonitorWorkers     int
	StreamMonitorTickSec     int
	StreamMonitorLBAgentURL  string
	StreamMonitorTimeoutMS   int
}

func Load() Config {
	rawDatabaseURL := getEnv("DATABASE_URL", "")
	resolvedDatabaseURL := os.ExpandEnv(rawDatabaseURL)
	panelBasicAllowed := false
	panelBasicExplicit := false
	if value, ok := lookupBoolEnv("PANEL_ALLOW_BASIC_AUTH"); ok {
		panelBasicAllowed = value
		panelBasicExplicit = true
	}

	return Config{
		Env:                      getEnv("APP_ENV", "development"),
		Port:                     getEnv("APP_PORT", "8080"),
		SessionManagerPort:       getEnv("SESSION_MANAGER_PORT", "8091"),
		SessionManagerURL:        getEnv("SESSION_MANAGER_URL", ""),
		SessionManagerToken:      getEnv("SESSION_MANAGER_TOKEN", getEnv("INTERNAL_API_TOKEN", "")),
		SessionManagerEnabled:    getEnvBool("SESSION_MANAGER_ENABLED", true),
		SessionManagerEnforce:    getEnvBool("SESSION_MANAGER_ENFORCE", true),
		SessionManagerPresence:   getEnvBool("SESSION_MANAGER_PRESENCE", true),
		SessionManagerShadow:     getEnvBool("SESSION_MANAGER_SHADOW_READ", false),
		SessionManagerTimeoutMS:  getEnvInt("SESSION_MANAGER_TIMEOUT_MS", 1200),
		DatabaseURL:              resolvedDatabaseURL,
		RedisAddr:                getEnv("REDIS_ADDR", "redis:6379"),
		JWTSignKey:               getEnv("JWT_SIGN_KEY", ""),
		EncKey:                   getEnv("ENC_KEY", ""),
		AdminUser:                getEnv("ADMIN_USERNAME", ""),
		AdminPass:                getEnv("ADMIN_PASSWORD", ""),
		InternalAPIToken:         getEnv("INTERNAL_API_TOKEN", ""),
		RotateAPIToken:           getEnv("ROTATE_API_TOKEN", ""),
		LBNodeName:               getEnv("LB_NODE_NAME", "lb-1"),
		LBPublicIP:               getEnv("LB_PUBLIC_IP", "127.0.0.1"),
		LBID:                     getEnv("LB_ID", ""),
		MainHeartbeatURL:         getEnv("MAIN_HEARTBEAT_URL", ""),
		MainHeartbeatURLs:        getEnv("MAIN_HEARTBEAT_URLS", ""),
		MainLBRevokeURL:          getEnv("MAIN_LB_REVOKE_URL", "http://kalyx-lb-agent:8080/internal/revoke"),
		FFMPEGBin:                getEnv("FFMPEG_BIN", "ffmpeg"),
		FFMPEGOutputRoot:         getEnv("FFMPEG_OUTPUT_ROOT", "/tmp/kalyx-streams"),
		FFMPEGArchiveRoot:        getEnv("FFMPEG_ARCHIVE_ROOT", "/var/lib/kalyx/archive"),
		LBFFmpegDebugLogs:        getEnvBool("LB_FFMPEG_DEBUG_LOGS", false),
		StreamSourceTpl:          getEnv("STREAM_SOURCE_TEMPLATE", ""),
		LBIdleTimeoutSec:         getEnvInt("LB_IDLE_TIMEOUT_SEC", 90),
		PlaybackSessionIdleSec:   getEnvInt("PLAYBACK_SESSION_IDLE_SEC", 43200),
		PlaybackJWTTTLSec:        getEnvInt("PLAYBACK_JWT_TTL_SEC", 43200),
		VODPlaybackJWTTTLSec:     getEnvInt("VOD_PLAYBACK_JWT_TTL_SEC", 14400),
		LBSlotsTotal:             getEnvInt("LB_SLOTS_TOTAL", 500),
		MainSlotsTotal:           getEnvInt("MAIN_SLOTS_TOTAL", 5000),
		LBBandwidthMbps:          getEnvInt("LB_BANDWIDTH_MBPS", 1000),
		MainBandwidthMbps:        getEnvInt("MAIN_BANDWIDTH_MBPS", 1000),
		LBHeartbeatIntervalSec:   getEnvInt("LB_HEARTBEAT_INTERVAL_SEC", 5),
		LBDesiredSyncIntervalSec: getEnvInt("LB_DESIRED_SYNC_INTERVAL_SEC", 60),
		LBSlotSyncIntervalSec:    getEnvInt("LB_SLOT_SYNC_INTERVAL_SEC", 30),
		LBHeartbeatTimeoutSec:    getEnvInt("LB_HEARTBEAT_TIMEOUT_SEC", 5),
		PublicDomain:             getEnv("PUBLIC_DOMAIN", ""),
		StreamHTTPPort:           getEnv("STREAM_HTTP_PORT", "80"),
		StreamHTTPSPort:          getEnv("STREAM_HTTPS_PORT", "443"),
		StreamHTTPBind:           getEnv("STREAM_HTTP_BIND", "0.0.0.0"),
		StreamHTTPSBind:          getEnv("STREAM_HTTPS_BIND", "0.0.0.0"),
		UIPort:                   getEnv("UI_PORT", "8443"),
		UIWhitelist:              getEnv("UI_WHITELIST", ""),
		EnableSSL:                getEnvBool("ENABLE_SSL", false),
		PanelAllowBasicAuth:      panelBasicAllowed,
		PanelBasicAuthExplicit:   panelBasicExplicit,
		StreamMonitorEnabled:     getEnvBool("STREAM_MONITOR_ENABLED", true),
		StreamMonitorShadowMode:  getEnvBool("STREAM_MONITOR_SHADOW_MODE", false),
		StreamMonitorPort:        getEnv("STREAM_MONITOR_PORT", "8093"),
		StreamMonitorWorkers:     getEnvInt("STREAM_MONITOR_WORKERS", 16),
		StreamMonitorTickSec:     getEnvInt("STREAM_MONITOR_TICK_SEC", 5),
		StreamMonitorLBAgentURL:  getEnv("STREAM_MONITOR_LB_AGENT_URL", "http://kalyx-lb-agent:8080"),
		StreamMonitorTimeoutMS:   getEnvInt("STREAM_MONITOR_TIMEOUT_MS", 4000),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return parsed
}

func getEnvBool(key string, fallback bool) bool {
	v, ok := lookupBoolEnv(key)
	if !ok {
		return fallback
	}
	return v
}

func lookupBoolEnv(key string) (bool, bool) {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return false, false
	}
	return v == "1" || v == "true" || v == "yes" || v == "y", true
}
