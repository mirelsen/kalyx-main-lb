import { useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPost, apiPostForm, apiPut } from "../lib/api";
import { deliveryServerOptionId, isDeliveryServer } from "../lib/deliveryNodes";
import { getSession } from "../lib/auth";
import { formatLogTime } from "../lib/datetime";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { useI18n } from "../i18n";
import InfoChannelTool from "../components/tools/InfoChannelTool";
import ArrangeStreamsTool from "../components/tools/ArrangeStreamsTool";
import NewsTool from "../components/tools/NewsTool";
import ImportDBTool from "../components/tools/ImportDBTool";

type GeoIPResult = {
  id: string;
  format: "mmdb" | "csv" | string;
  tier: "geolite" | "geoip2" | string;
  filename?: string;
  url: string;
  available: boolean;
  http_status: number;
  error?: string;
};

type GeoIPCatalogResponse = {
  status: string;
  results: GeoIPResult[];
  has_any_available: boolean;
  notes?: string[];
  docs?: Record<string, string>;
};

type DownloadResult = {
  edition_id: string;
  filename?: string;
  path?: string;
  status: "ok" | "error" | string;
  error?: string;
};

type DownloadResponse = {
  status: string;
  results: DownloadResult[];
};

type AutoUpdateResponse = {
  enabled: boolean;
  run_hour?: number;
  interval_hours: number;
  edition_ids: string[];
  last_run_at?: string;
  has_credentials?: boolean;
};

type CredentialsResponse = {
  has_credentials: boolean;
  account_id?: string;
};

type InstalledMMDBFile = {
  name: string;
  path: string;
  size_bytes: number;
  modified_at: string;
};

type InstalledMMDBResponse = {
  files: InstalledMMDBFile[];
};

type TMDBCredentialsResponse = {
  has_api_key: boolean;
  api_key_hint?: string;
};

type TMDBTestResponse = {
  status: string;
  images?: {
    secure_base_url?: string;
    poster_sizes?: string[];
    backdrop_sizes?: string[];
  };
};

type FFmpegProfileOption = {
  id: string;
  label: string;
  arg: string;
  value: string;
  enabled: boolean;
  phase: "pre_input" | "post_input" | string;
};

type FFmpegProfile = {
  id: string;
  name: string;
  options: FFmpegProfileOption[];
  updated_at?: string;
};

type FFmpegProfilesState = {
  profiles: FFmpegProfile[];
  active_profile_id: string;
  restart_nonce: number;
  debug_logs: boolean;
};

type StreamToolsPreviewItem = {
  id: string;
  name: string;
  source_url: string;
  logo_url?: string;
  epg_id?: string;
  group_title?: string;
  selected?: boolean;
  matched_stream_id?: number;
  matched_stream_name?: string;
  match_score?: number;
  import_mode?: "matched" | "new";
  target_stream_id?: number;
};

type StreamTargetOption = {
  id: number;
  name: string;
  bouquet: string;
};

const foldStreamSearch = (value: string) =>
  value.normalize("NFD").replace(/[\u0300-\u036f]/g, "").toLowerCase();

function StreamTargetPicker({
  disabled,
  selectedId,
  options,
  showBouquet,
  placeholder,
  emptyLabel,
  onSelect
}: {
  disabled: boolean;
  selectedId: number;
  options: StreamTargetOption[];
  showBouquet: boolean;
  placeholder: string;
  emptyLabel: string;
  onSelect: (id: number) => void;
}) {
  const inputRef = useRef<HTMLInputElement>(null);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const [box, setBox] = useState({ top: 0, left: 0, width: 260, maxHeight: 240 });
  const selected = options.find((opt) => opt.id === selectedId);
  const selectedLabel = selected ? (showBouquet && selected.bouquet ? `${selected.name} [${selected.bouquet}]` : selected.name) : "";
  const filtered = useMemo(() => {
    const needle = foldStreamSearch(query.trim());
    const matches = needle
      ? options.filter((opt) => foldStreamSearch(`${opt.name} ${opt.bouquet || ""}`).includes(needle))
      : options;
    return matches.slice(0, 60);
  }, [options, query]);

  const place = () => {
    const el = inputRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const roomBelow = window.innerHeight - rect.bottom - 12;
    const roomAbove = rect.top - 12;
    const maxHeight = Math.max(140, Math.min(280, Math.max(roomBelow, roomAbove)));
    const openUp = roomBelow < 180 && roomAbove > roomBelow;
    setBox({
      top: openUp ? Math.max(8, rect.top - maxHeight - 4) : rect.bottom + 4,
      left: rect.left,
      width: Math.max(rect.width, 260),
      maxHeight
    });
  };

  useEffect(() => {
    if (!open) return;
    place();
    const onMove = () => place();
    window.addEventListener("scroll", onMove, true);
    window.addEventListener("resize", onMove);
    return () => {
      window.removeEventListener("scroll", onMove, true);
      window.removeEventListener("resize", onMove);
    };
  }, [open, filtered.length]);

  const choose = (id: number) => {
    onSelect(id);
    setQuery("");
    setOpen(false);
    inputRef.current?.blur();
  };

  const listStyle: CSSProperties = {
    top: box.top,
    left: box.left,
    width: box.width,
    maxHeight: box.maxHeight
  };

  return (
    <div className="stream-target-picker">
      <input
        ref={inputRef}
        value={open ? query : selectedLabel}
        placeholder={placeholder}
        disabled={disabled}
        onFocus={() => {
          if (disabled) return;
          setQuery("");
          setActive(0);
          setOpen(true);
        }}
        onChange={(e) => {
          setQuery(e.target.value);
          setActive(0);
          setOpen(true);
        }}
        onBlur={() => {
          window.setTimeout(() => setOpen(false), 120);
        }}
        onKeyDown={(e) => {
          if (disabled) return;
          if (e.key === "ArrowDown") {
            e.preventDefault();
            setOpen(true);
            setActive((idx) => Math.min(idx + 1, Math.max(filtered.length - 1, 0)));
          } else if (e.key === "ArrowUp") {
            e.preventDefault();
            setActive((idx) => Math.max(idx - 1, 0));
          } else if (e.key === "Enter") {
            const pick = filtered[active];
            if (pick) {
              e.preventDefault();
              choose(pick.id);
            }
          } else if (e.key === "Escape") {
            setOpen(false);
            setQuery("");
          }
        }}
      />
      {open && !disabled ? (
        <div className="stream-target-picker-list" style={listStyle}>
          {filtered.length > 0 ? filtered.map((opt, idx) => (
            <button
              key={opt.id}
              type="button"
              className={idx === active ? "active" : ""}
              onMouseDown={(e) => {
                e.preventDefault();
                choose(opt.id);
              }}
              onMouseEnter={() => setActive(idx)}
            >
              {showBouquet && opt.bouquet ? `${opt.name} [${opt.bouquet}]` : opt.name}
            </button>
          )) : <div className="stream-target-picker-empty">{emptyLabel}</div>}
        </div>
      ) : null}
    </div>
  );
}

type StreamToolsImportResponse = {
  created: number;
  updated: number;
  skipped: number;
  errors: Array<{ name?: string; error?: string }>;
  bouquet_id?: number;
  ordered_stream_ids?: number[];
};

type StreamToolsBootstrap = {
  bouquets: Array<{ id: number; name: string; content_type: string; status: string }>;
  ffmpeg_state: FFmpegProfilesState;
};

type WatchdogSettingsState = {
  check_every_sec: number;
  stale_after_sec: number;
  startup_grace_sec: number;
  hard_restarts_before_switch: number;
  soft_restarts_before_switch: number;
  source_cooldown_sec: number;
  backoff_step1_sec: number;
  backoff_step2_sec: number;
  backoff_step3_sec: number;
  backoff_max_sec: number;
  toxic_auto_on_demand_enabled: boolean;
  toxic_error_threshold: number;
  toxic_window_sec: number;
  toxic_cooldown_sec: number;
  toxic_error_needles: string;
  playability_probe_enabled: boolean;
  playability_every_sec: number;
  playability_timeout_ms: number;
  playability_max_av_skew_ms: number;
  source_probe_enabled: boolean;
  source_probe_every_min: number;
  source_probe_timeout_sec: number;
  apply_nonce?: number;
};

const STREAM_TOOLS_IMPORT_BATCH_SIZE = 50;

type StreamMonitorProfile = {
  id: string;
  name: string;
  description?: string;
  check_every_sec: number;
  stale_after_sec: number;
  startup_grace_sec: number;
  hard_restarts_before_switch: number;
  soft_restarts_before_switch: number;
  source_cooldown_sec: number;
  backoff_step1_sec: number;
  backoff_step2_sec: number;
  backoff_step3_sec: number;
  backoff_max_sec: number;
  toxic_auto_on_demand_enabled: boolean;
  toxic_error_threshold: number;
  toxic_window_sec: number;
  toxic_cooldown_sec: number;
  toxic_error_needles: string;
  playability_probe_enabled: boolean;
  playability_every_sec: number;
  playability_timeout_ms: number;
  playability_max_av_skew_ms: number;
  source_probe_enabled?: boolean;
  source_probe_every_min?: number;
  source_probe_timeout_sec?: number;
};

type BulkStreamItem = {
  id: number;
  name: string;
  stream_type: string;
  bouquet_id: number;
  bouquet_name: string;
  status: string;
  on_demand?: boolean;
  running?: boolean;
  runtime_status?: string;
  delivery_mode?: string;
  ffmpeg_profile_id?: string;
  source_count: number;
  source_hosts?: string;
  stream_nodes?: Array<{ node_id: number; node_name?: string; role: string; is_enabled: boolean }>;
};

type BulkSourceCloneMode =
  | "nochange"
  | "append_template"
  | "replace_template"
  | "append_primary_lb_template"
  | "replace_primary_lb_template"
  | "cascade";

const scheduledRestartWeekdays: Array<{ id: string; labelKey: string }> = [
  { id: "mon", labelKey: "weekdays.mon" },
  { id: "tue", labelKey: "weekdays.tue" },
  { id: "wed", labelKey: "weekdays.wed" },
  { id: "thu", labelKey: "weekdays.thu" },
  { id: "fri", labelKey: "weekdays.fri" },
  { id: "sat", labelKey: "weekdays.sat" },
  { id: "sun", labelKey: "weekdays.sun" }
];

type EPGSourceItem = {
  id: number;
  name: string;
  source_url: string;
  enabled: boolean;
  schedule_times: string;
  fetch_timeout_sec: number;
  status: string;
  last_run_at?: string;
  last_success_at?: string;
  last_error?: string;
  last_result_channels?: number;
  last_result_programmes?: number;
};

type EPGRunItem = {
  id: number;
  source_id: number;
  trigger_type: string;
  status: string;
  message: string;
  channels_count: number;
  programmes_count: number;
  started_at: string;
  finished_at?: string;
};

type EPGSettingsItem = {
  xmltv_shift_hours: number;
  updated_at?: string;
};

type EPGMatchCandidate = {
  tvg_id: string;
  display_name: string;
  score: number;
};

type EPGMatchPreviewItem = {
  stream_id: number;
  stream_name: string;
  current_epg_id: string;
  is_mapped?: boolean | number | string;
  suggested_epg_id: string;
  score: number;
  selected: boolean;
  alternatives: EPGMatchCandidate[];
  manual_epg_id?: string;
  manual_query?: string;
};

type EPGManualSearchState = {
  enabled: boolean;
  query: string;
  busy: boolean;
  items: EPGMatchCandidate[];
  error?: string;
};

type BackupFileItem = {
  name: string;
  size_bytes: number;
  modified_at: string;
  download_path: string;
};

type BackupBootstrapResponse = {
  items: BackupFileItem[];
  lb_nodes: Array<{ id: number; name: string; status: string }>;
  last_restore_at?: string;
  remote_config?: BackupRemoteConfig;
  backup_schedule?: {
    interval_hours: number;
    last_run_at?: string;
    include_lb_snapshots: boolean;
  };
};

type BackupRemoteConfig = {
  enabled: boolean;
  host: string;
  ssh_port: number;
  user: string;
  remote_path: string;
  keep_last_local: number;
  keep_last_remote: number;
  last_sync_at?: string;
  last_sync_error?: string;
  last_connect_at?: string;
  last_connect_status?: string;
};

type BackupCreateResponse = {
  status: string;
  file?: BackupFileItem;
  warnings?: string[];
};

type BackupRestoreJob = {
  id: string;
  status: string;
  command?: string;
  logs?: string[];
  error?: string;
  created_at?: string;
  updated_at?: string;
};

type BackupRestoreResponse = {
  status: string;
  job?: BackupRestoreJob;
};

type BackupScheduleResponse = {
  interval_hours: number;
  last_run_at?: string;
  include_lb_snapshots: boolean;
};

const manualMMDBEditionOptions: { id: string; filename: string }[] = [
  { id: "GeoLite2-Country", filename: "GeoLite2-Country.mmdb" },
  { id: "GeoLite2-City", filename: "GeoLite2-City.mmdb" },
  { id: "GeoLite2-ASN", filename: "GeoLite2-ASN.mmdb" },
  { id: "GeoIP2-Country", filename: "GeoIP2-Country.mmdb" },
  { id: "GeoIP2-City", filename: "GeoIP2-City.mmdb" },
  { id: "GeoIP2-Enterprise", filename: "GeoIP2-Enterprise.mmdb" },
  { id: "GeoIP2-ISP", filename: "GeoIP2-ISP.mmdb" },
  { id: "GeoIP2-Connection-Type", filename: "GeoIP2-Connection-Type.mmdb" },
  { id: "GeoIP2-Domain", filename: "GeoIP2-Domain.mmdb" }
];

function normalizeEPGSearchText(raw: string): string {
  return String(raw || "")
    .toLowerCase()
    .replace(/[\[\]\(\)\{\}_\-\.]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

function scoreEPGManualCandidate(cand: EPGMatchCandidate, query: string): number {
  const q = normalizeEPGSearchText(query);
  const idText = normalizeEPGSearchText(cand.tvg_id || "");
  const nameText = normalizeEPGSearchText(cand.display_name || "");
  const label = `${idText} ${nameText}`.trim();
  if (!q || !label) return 0;
  let score = 0;
  if (label === q || idText === q || nameText === q) score += 1000;
  else if (label.startsWith(q) || idText.startsWith(q) || nameText.startsWith(q)) score += 700;
  else if (label.includes(q)) score += 450;
  const qTokens = new Set(q.split(" ").filter(Boolean));
  const lTokens = new Set(label.split(" ").filter(Boolean));
  let overlap = 0;
  for (const token of qTokens) {
    if (lTokens.has(token)) overlap += 1;
  }
  score += overlap * 80;
  return score;
}

export default function ToolsPage() {
  const { t } = useI18n();
  const defaultPrimaryLBSourceTemplate = "https://{lb_host}/cluster-live/{stream_id}/index.m3u8?internal_token={internal_token}";
  const [activeTab, setActiveTab] = useState<"geoip" | "tmdb" | "ffmpeg" | "stream_tools" | "arrange_streams" | "bulk_streams" | "epg" | "info_channel" | "stream_monitor" | "news" | "backup" | "import_db">("geoip");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [payload, setPayload] = useState<GeoIPCatalogResponse | null>(null);
  const [selectedEditionIDs, setSelectedEditionIDs] = useState<string[]>([]);
  const [downloadResult, setDownloadResult] = useState<DownloadResponse | null>(null);
  const [runHour, setRunHour] = useState(3);
  const [autoEnabled, setAutoEnabled] = useState(false);
  const [autoLastRun, setAutoLastRun] = useState("");
  const [hasStoredCredentials, setHasStoredCredentials] = useState(false);
  const [storedAccountID, setStoredAccountID] = useState("");
  const [installedFiles, setInstalledFiles] = useState<InstalledMMDBFile[]>([]);
  const [forceDownload, setForceDownload] = useState(false);
  const [tmdbApiKey, setTmdbApiKey] = useState("");
  const [tmdbHasKey, setTmdbHasKey] = useState(false);
  const [tmdbKeyHint, setTmdbKeyHint] = useState("");
  const [tmdbTestResult, setTmdbTestResult] = useState<TMDBTestResponse | null>(null);
  const [tmdbTesting, setTmdbTesting] = useState(false);
  const [ffmpegState, setFFmpegState] = useState<FFmpegProfilesState | null>(null);
  const [selectedFFmpegProfileID, setSelectedFFmpegProfileID] = useState("");
  const [ffmpegLBID, setFFmpegLBID] = useState("");
  const [ffmpegLogs, setFFmpegLogs] = useState("");
  const [lbNodes, setLBNodes] = useState<Array<{ id: string; name: string }>>([]);
  const [dragOptionID, setDragOptionID] = useState<string>("");
  const [streamToolsM3UURL, setStreamToolsM3UURL] = useState("");
  const [streamToolsM3UText, setStreamToolsM3UText] = useState("");
  const [streamToolsItems, setStreamToolsItems] = useState<StreamToolsPreviewItem[]>([]);
  const [streamToolsSearch, setStreamToolsSearch] = useState("");
  const [streamToolsBouquets, setStreamToolsBouquets] = useState<Array<{ id: number; name: string; content_type: string; status: string }>>([]);
  const [streamToolsBouquetID, setStreamToolsBouquetID] = useState<number | "">("");
  const [streamToolsNewBouquet, setStreamToolsNewBouquet] = useState("");
  const [streamToolsStatus, setStreamToolsStatus] = useState("active");
  const [streamToolsType, setStreamToolsType] = useState<"live" | "radio" | "direct_source" | "ts_source">("live");
  const [streamToolsMode, setStreamToolsMode] = useState<"online" | "on_demand" | "direct_source">("on_demand");
  const [streamToolsTargetLBID, setStreamToolsTargetLBID] = useState<number | "">("");
  const [streamToolsFFmpegMode, setStreamToolsFFmpegMode] = useState<"nochange" | "global" | "specific">("global");
  const [streamToolsFFmpegProfileID, setStreamToolsFFmpegProfileID] = useState("");
  const [streamToolsActivateGlobal, setStreamToolsActivateGlobal] = useState(false);
  const [streamToolsDeliveryMode, setStreamToolsDeliveryMode] = useState<"nochange" | "direct" | "hls" | "pts" | "ts">("nochange");
  const [streamToolsOnDemandMode, setStreamToolsOnDemandMode] = useState<"nochange" | "enable" | "disable">("nochange");
  const [streamToolsUseCacheMode, setStreamToolsUseCacheMode] = useState<"nochange" | "enable" | "disable">("nochange");
  const [streamToolsRestartOnFailMode, setStreamToolsRestartOnFailMode] = useState<"nochange" | "enable" | "disable">("nochange");
  const [streamToolsImportSummary, setStreamToolsImportSummary] = useState<{ created: number; updated: number; skipped: number; errors: Array<{ name?: string; error?: string }> } | null>(null);
  const [bulkStreams, setBulkStreams] = useState<BulkStreamItem[]>([]);
  const [bulkBouquetFilter, setBulkBouquetFilter] = useState<number | "all">("all");
  const [bulkSearch, setBulkSearch] = useState("");
  const [bulkSelectedIDs, setBulkSelectedIDs] = useState<number[]>([]);
  const [bulkDragStreamID, setBulkDragStreamID] = useState<number | null>(null);
  const [bulkFilterLBID, setBulkFilterLBID] = useState<number | "all">("all");
  const [bulkRuntimeFilter, setBulkRuntimeFilter] = useState<"all" | "online" | "offline" | "on_demand">("all");
  const [bulkFFmpegMode, setBulkFFmpegMode] = useState<"nochange" | "global" | "specific">("global");
  const [bulkFFmpegProfileID, setBulkFFmpegProfileID] = useState("");
  const [bulkDeliveryMode, setBulkDeliveryMode] = useState<"nochange" | "direct" | "hls" | "pts" | "ts">("nochange");
  const [bulkOnDemandMode, setBulkOnDemandMode] = useState<"nochange" | "enable" | "disable">("nochange");
  const [bulkOnDemandIdleTimeoutMode, setBulkOnDemandIdleTimeoutMode] = useState<"nochange" | "default" | "specific">("nochange");
  const [bulkOnDemandIdleTimeoutSec, setBulkOnDemandIdleTimeoutSec] = useState(90);
  const [bulkProbeTimeoutMode, setBulkProbeTimeoutMode] = useState<"nochange" | "default" | "specific">("nochange");
  const [bulkProbeTimeoutSec, setBulkProbeTimeoutSec] = useState(5);
  const [bulkReadTimeoutMode, setBulkReadTimeoutMode] = useState<"nochange" | "default" | "specific">("nochange");
  const [bulkReadTimeoutSec, setBulkReadTimeoutSec] = useState(10);
  const [bulkOnDemandIdleTimeoutTouched, setBulkOnDemandIdleTimeoutTouched] = useState(false);
  const [bulkProbeTimeoutTouched, setBulkProbeTimeoutTouched] = useState(false);
  const [bulkReadTimeoutTouched, setBulkReadTimeoutTouched] = useState(false);
  const [bulkUseCacheMode, setBulkUseCacheMode] = useState<"nochange" | "enable" | "disable">("nochange");
  const [bulkRestartOnFailMode, setBulkRestartOnFailMode] = useState<"nochange" | "enable" | "disable">("nochange");
  const [bulkScheduledRestartMode, setBulkScheduledRestartMode] = useState<"nochange" | "enable" | "disable">("nochange");
  const [bulkScheduledRestartTime, setBulkScheduledRestartTime] = useState("");
  const [bulkScheduledRestartDays, setBulkScheduledRestartDays] = useState<string[]>([]);
  const [bulkReplaceFind, setBulkReplaceFind] = useState("");
  const [bulkReplaceWith, setBulkReplaceWith] = useState("");
  const [bulkTargetLBID, setBulkTargetLBID] = useState<number | "">("");
  const [bulkTargetLBRole, setBulkTargetLBRole] = useState<"primary" | "backup">("backup");
  const [bulkSourceCloneMode, setBulkSourceCloneMode] = useState<BulkSourceCloneMode>("nochange");
  const [bulkSourceTemplateURL, setBulkSourceTemplateURL] = useState("");
  const [bulkSourceTemplateType, setBulkSourceTemplateType] = useState<"http" | "https" | "udp" | "rtmp" | "rtp" | "ts">("http");
  const [bulkMoveSourceLBID, setBulkMoveSourceLBID] = useState<number | "">("");
  const [bulkMoveDestinationLBID, setBulkMoveDestinationLBID] = useState<number | "">("");
  const [bulkMoveDestinationRole, setBulkMoveDestinationRole] = useState<"primary" | "backup">("backup");
  const [bulkResult, setBulkResult] = useState<{
    matched: number;
    deleted: number;
    deleted_orphaned?: number;
    updated_settings: number;
    updated_sources: number;
    updated_nodes: number;
    errors: Array<{ stream_id: number; error: string }>;
  } | null>(null);
  const [epgSources, setEPGSources] = useState<EPGSourceItem[]>([]);
  const [epgRuns, setEPGRuns] = useState<EPGRunItem[]>([]);
  const [epgSourceName, setEPGSourceName] = useState("");
  const [epgSourceURL, setEPGSourceURL] = useState("");
  const [epgSourceEnabled, setEPGSourceEnabled] = useState(true);
  const [epgScheduleTimes, setEPGScheduleTimes] = useState("03:00");
  const [epgFetchTimeoutSec, setEPGFetchTimeoutSec] = useState(30);
  const [epgEditingID, setEPGEditingID] = useState<number | null>(null);
  const [epgMatchSourceID, setEPGMatchSourceID] = useState<number | "">("");
  const [epgMatchBouquetID, setEPGMatchBouquetID] = useState<number | "">("");
  const [epgMatchRows, setEPGMatchRows] = useState<EPGMatchPreviewItem[]>([]);
  const [epgMatchSearch, setEPGMatchSearch] = useState("");
  const [epgStreamSearch, setEPGStreamSearch] = useState("");
  const [epgAllChannels, setEPGAllChannels] = useState<EPGMatchCandidate[]>([]);
  const [epgManualSearchByStream, setEPGManualSearchByStream] = useState<Record<string, EPGManualSearchState>>({});
  const [epgLoadUnmappedOnly, setEPGLoadUnmappedOnly] = useState(true);
  const [epgHideMapped, setEPGHideMapped] = useState(true);
  const [epgShiftHours, setEPGShiftHours] = useState(0);
  const [watchdogSettings, setWatchdogSettings] = useState<WatchdogSettingsState>({
    check_every_sec: 10,
    stale_after_sec: 20,
    startup_grace_sec: 45,
    hard_restarts_before_switch: 1,
    soft_restarts_before_switch: 3,
    source_cooldown_sec: 60,
    backoff_step1_sec: 20,
    backoff_step2_sec: 60,
    backoff_step3_sec: 120,
    backoff_max_sec: 300,
    toxic_auto_on_demand_enabled: true,
    toxic_error_threshold: 6,
    toxic_window_sec: 180,
    toxic_cooldown_sec: 300,
    toxic_error_needles: "http 404,404 not found,http 403,403 forbidden,could not write header,dimensions not set,invalid argument,missing stream_source_template",
    playability_probe_enabled: true,
    playability_every_sec: 90,
    playability_timeout_ms: 2000,
    playability_max_av_skew_ms: 800,
    source_probe_enabled: true,
    source_probe_every_min: 10,
    source_probe_timeout_sec: 15
  });
  const [streamMonitorProfiles, setStreamMonitorProfiles] = useState<StreamMonitorProfile[]>([]);
  const [streamMonitorProfileID, setStreamMonitorProfileID] = useState("");
  const [streamMonitorProfileName, setStreamMonitorProfileName] = useState("");
  const [streamMonitorProfileDescription, setStreamMonitorProfileDescription] = useState("");
  const [streamMonitorTargetLBID, setStreamMonitorTargetLBID] = useState("");
  const [watchdogApplyLogs, setWatchdogApplyLogs] = useState<string[]>([]);
  const [backupItems, setBackupItems] = useState<BackupFileItem[]>([]);
  const [backupLBNodes, setBackupLBNodes] = useState<Array<{ id: number; name: string; status: string }>>([]);
  const [backupIncludeDB, setBackupIncludeDB] = useState(true);
  const [backupIncludeEnv, setBackupIncludeEnv] = useState(true);
  const [backupIncludeData, setBackupIncludeData] = useState(true);
  const [backupIncludeMainCerts, setBackupIncludeMainCerts] = useState(false);
  const [backupIncludeLB, setBackupIncludeLB] = useState(true);
  const [backupWarnings, setBackupWarnings] = useState<string[]>([]);
  const [backupUploadName, setBackupUploadName] = useState("");
  const [backupRestoreFile, setBackupRestoreFile] = useState("");
  const [backupRestoreJobID, setBackupRestoreJobID] = useState("");
  const [backupRestoreStatus, setBackupRestoreStatus] = useState<"idle" | "running" | "completed" | "failed">("idle");
  const [backupRestoreWaitModalOpen, setBackupRestoreWaitModalOpen] = useState(false);
  const [backupRestoreLogs, setBackupRestoreLogs] = useState<string[]>([]);
  const [backupLastRestoreAt, setBackupLastRestoreAt] = useState("");
  const [backupAutoIntervalHours, setBackupAutoIntervalHours] = useState(0);
  const [backupAutoLastRunAt, setBackupAutoLastRunAt] = useState("");
  const [backupAutoIncludeLB, setBackupAutoIncludeLB] = useState(true);
  const [backupAutoValue, setBackupAutoValue] = useState(24);
  const [backupAutoUnit, setBackupAutoUnit] = useState<"hours" | "days">("hours");
  const [backupRemoteEnabled, setBackupRemoteEnabled] = useState(false);
  const [backupRemoteHost, setBackupRemoteHost] = useState("");
  const [backupRemoteSSHPort, setBackupRemoteSSHPort] = useState(22);
  const [backupRemoteUser, setBackupRemoteUser] = useState("root");
  const [backupRemotePassword, setBackupRemotePassword] = useState("");
  const [backupRemotePath, setBackupRemotePath] = useState("/root/kalyx/data/backups");
  const [backupKeepLastLocal, setBackupKeepLastLocal] = useState(30);
  const [backupKeepLastRemote, setBackupKeepLastRemote] = useState(30);
  const [backupRemoteLastSyncAt, setBackupRemoteLastSyncAt] = useState("");
  const [backupRemoteLastSyncError, setBackupRemoteLastSyncError] = useState("");
  const [backupRemotePathModalOpen, setBackupRemotePathModalOpen] = useState(false);
  const [backupRemotePathBrowseCurrent, setBackupRemotePathBrowseCurrent] = useState("/");
  const [backupRemotePathBrowseParent, setBackupRemotePathBrowseParent] = useState("/");
  const [backupRemotePathBrowseItems, setBackupRemotePathBrowseItems] = useState<Array<{ name: string; path: string; is_dir: boolean }>>([]);
  const [backupRemoteNewFolderName, setBackupRemoteNewFolderName] = useState("");
  const epgManualSearchTimersRef = useRef<Record<string, number>>({});
  const { showConfirmDialog, dialogElement } = usePanelDialogs();

  const appendWatchdogApplyLog = (line: string) => {
    const stamp = formatLogTime();
    setWatchdogApplyLogs((prev) => [...prev, `[${stamp}] ${line}`]);
  };

  useEffect(() => {
    if (
      bulkSourceCloneMode !== "append_primary_lb_template" &&
      bulkSourceCloneMode !== "replace_primary_lb_template" &&
      bulkSourceCloneMode !== "cascade"
    ) {
      return;
    }
    const current = String(bulkSourceTemplateURL || "").trim();
    const lower = current.toLowerCase();
    const looksLegacyUserPass = lower.includes("/live/user/pass/");
    const missingRequiredPrimaryPlaceholders =
      !current.includes("{stream_id}") || !current.includes("{lb_host}") || !current.includes("{internal_token}");
    if (!current || looksLegacyUserPass || missingRequiredPrimaryPlaceholders) {
      setBulkSourceTemplateURL(defaultPrimaryLBSourceTemplate);
    }
    if (bulkSourceCloneMode === "cascade") {
      setBulkTargetLBRole("backup");
      setBulkSourceTemplateType("https");
      if (!bulkTargetLBID && bulkFilterLBID !== "all") {
        setBulkTargetLBID(bulkFilterLBID);
      }
    }
  }, [bulkSourceCloneMode, bulkSourceTemplateURL, bulkTargetLBID, bulkFilterLBID]);

  const loadAutoConfig = async () => {
    const cfg = await apiGet<AutoUpdateResponse>("/api/admin/tools/geoip/auto-update");
    setAutoEnabled(Boolean(cfg.enabled));
    const hour = Number(cfg.run_hour ?? 3);
    setRunHour(Math.min(23, Math.max(0, Number.isFinite(hour) ? hour : 3)));
    setAutoLastRun(String(cfg.last_run_at ?? ""));
    if (Array.isArray(cfg.edition_ids) && cfg.edition_ids.length) {
      setSelectedEditionIDs(cfg.edition_ids);
    }
  };

  const loadCredentials = async () => {
    const creds = await apiGet<CredentialsResponse>("/api/admin/tools/geoip/credentials");
    setHasStoredCredentials(Boolean(creds.has_credentials));
    const accountID = String(creds.account_id ?? "").trim();
    setStoredAccountID(accountID);
    if (accountID !== "" && !username.trim()) {
      setUsername(accountID);
    }
  };

  const loadInstalledFiles = async () => {
    const resp = await apiGet<InstalledMMDBResponse>("/api/admin/tools/geoip/files");
    setInstalledFiles(Array.isArray(resp.files) ? resp.files : []);
  };

  const loadTMDBCredentials = async () => {
    const resp = await apiGet<TMDBCredentialsResponse>("/api/admin/tools/tmdb/credentials");
    setTmdbHasKey(Boolean(resp.has_api_key));
    setTmdbKeyHint(String(resp.api_key_hint ?? ""));
  };

  const loadFFmpegProfiles = async () => {
    const resp = await apiGet<FFmpegProfilesState>("/api/admin/tools/ffmpeg/profiles");
    setFFmpegState(resp);
    const active = String(resp.active_profile_id ?? "").trim();
    setSelectedFFmpegProfileID(active);
    if (!streamToolsFFmpegProfileID && active) {
      setStreamToolsFFmpegProfileID(active);
    }
    if (!bulkFFmpegProfileID && active) {
      setBulkFFmpegProfileID(active);
    }
  };

  const loadBulkStreams = async () => {
    const resp = await apiGet<{ items: BulkStreamItem[] }>("/api/streams?include_disabled=1&include_nodes=1");
    const rows = Array.isArray(resp.items) ? resp.items : [];
    setBulkStreams(rows);
    setBulkSelectedIDs((prev) => prev.filter((id) => rows.some((row) => row.id === id)));
  };

  const loadEPGBootstrap = async () => {
    const resp = await apiGet<{ sources: EPGSourceItem[]; runs: EPGRunItem[]; bouquets: Array<{ id: number; name: string; content_type: string; status: string }>; settings?: EPGSettingsItem }>("/api/admin/tools/epg/bootstrap");
    const sources = Array.isArray(resp.sources) ? resp.sources : [];
    const runs = Array.isArray(resp.runs) ? resp.runs : [];
    setEPGSources(sources);
    setEPGRuns(runs);
    setEPGShiftHours(Math.min(24, Math.max(-24, Number(resp.settings?.xmltv_shift_hours ?? 0))));
    if (Array.isArray(resp.bouquets) && resp.bouquets.length > 0) {
      setStreamToolsBouquets(resp.bouquets);
    }
    if (epgMatchSourceID === "" && sources.length > 0) {
      setEPGMatchSourceID(Number(sources[0].id));
    }
  };

  const loadWatchdogSettings = async () => {
    const resp = await apiGet<WatchdogSettingsState>("/api/admin/tools/stream-monitor/settings");
    setWatchdogSettings((prev) => ({
      ...prev,
      check_every_sec: Number(resp.check_every_sec ?? prev.check_every_sec),
      stale_after_sec: Number(resp.stale_after_sec ?? prev.stale_after_sec),
      startup_grace_sec: Number(resp.startup_grace_sec ?? prev.startup_grace_sec),
      hard_restarts_before_switch: Number(resp.hard_restarts_before_switch ?? prev.hard_restarts_before_switch),
      soft_restarts_before_switch: Number(resp.soft_restarts_before_switch ?? prev.soft_restarts_before_switch),
      source_cooldown_sec: Number(resp.source_cooldown_sec ?? prev.source_cooldown_sec),
      backoff_step1_sec: Number(resp.backoff_step1_sec ?? prev.backoff_step1_sec),
      backoff_step2_sec: Number(resp.backoff_step2_sec ?? prev.backoff_step2_sec),
      backoff_step3_sec: Number(resp.backoff_step3_sec ?? prev.backoff_step3_sec),
      backoff_max_sec: Number(resp.backoff_max_sec ?? prev.backoff_max_sec),
      toxic_auto_on_demand_enabled: Boolean(resp.toxic_auto_on_demand_enabled ?? prev.toxic_auto_on_demand_enabled),
      toxic_error_threshold: Number(resp.toxic_error_threshold ?? prev.toxic_error_threshold),
      toxic_window_sec: Number(resp.toxic_window_sec ?? prev.toxic_window_sec),
      toxic_cooldown_sec: Number(resp.toxic_cooldown_sec ?? prev.toxic_cooldown_sec),
      toxic_error_needles: String(resp.toxic_error_needles ?? prev.toxic_error_needles ?? ""),
      playability_probe_enabled: Boolean(resp.playability_probe_enabled ?? prev.playability_probe_enabled),
      playability_every_sec: Number(resp.playability_every_sec ?? prev.playability_every_sec),
      playability_timeout_ms: Number(resp.playability_timeout_ms ?? prev.playability_timeout_ms),
      playability_max_av_skew_ms: Number(resp.playability_max_av_skew_ms ?? prev.playability_max_av_skew_ms),
      source_probe_enabled: Boolean(resp.source_probe_enabled ?? prev.source_probe_enabled),
      source_probe_every_min: Number(resp.source_probe_every_min ?? prev.source_probe_every_min),
      source_probe_timeout_sec: Number(resp.source_probe_timeout_sec ?? prev.source_probe_timeout_sec),
      apply_nonce: Number(resp.apply_nonce ?? 0)
    }));
  };

  const applyStreamMonitorProfileToEditor = (profile: StreamMonitorProfile) => {
    setWatchdogSettings((prev) => ({
      ...prev,
      check_every_sec: Number(profile.check_every_sec ?? prev.check_every_sec),
      stale_after_sec: Number(profile.stale_after_sec ?? prev.stale_after_sec),
      startup_grace_sec: Number(profile.startup_grace_sec ?? prev.startup_grace_sec),
      hard_restarts_before_switch: Number(profile.hard_restarts_before_switch ?? prev.hard_restarts_before_switch),
      soft_restarts_before_switch: Number(profile.soft_restarts_before_switch ?? prev.soft_restarts_before_switch),
      source_cooldown_sec: Number(profile.source_cooldown_sec ?? prev.source_cooldown_sec),
      backoff_step1_sec: Number(profile.backoff_step1_sec ?? prev.backoff_step1_sec),
      backoff_step2_sec: Number(profile.backoff_step2_sec ?? prev.backoff_step2_sec),
      backoff_step3_sec: Number(profile.backoff_step3_sec ?? prev.backoff_step3_sec),
      backoff_max_sec: Number(profile.backoff_max_sec ?? prev.backoff_max_sec),
      toxic_auto_on_demand_enabled: Boolean(profile.toxic_auto_on_demand_enabled ?? prev.toxic_auto_on_demand_enabled),
      toxic_error_threshold: Number(profile.toxic_error_threshold ?? prev.toxic_error_threshold),
      toxic_window_sec: Number(profile.toxic_window_sec ?? prev.toxic_window_sec),
      toxic_cooldown_sec: Number(profile.toxic_cooldown_sec ?? prev.toxic_cooldown_sec),
      toxic_error_needles: String(profile.toxic_error_needles ?? prev.toxic_error_needles ?? ""),
      playability_probe_enabled: Boolean(profile.playability_probe_enabled ?? prev.playability_probe_enabled),
      playability_every_sec: Number(profile.playability_every_sec ?? prev.playability_every_sec),
      playability_timeout_ms: Number(profile.playability_timeout_ms ?? prev.playability_timeout_ms),
      playability_max_av_skew_ms: Number(profile.playability_max_av_skew_ms ?? prev.playability_max_av_skew_ms),
      source_probe_enabled: Boolean(profile.source_probe_enabled ?? prev.source_probe_enabled),
      source_probe_every_min: Number(profile.source_probe_every_min ?? prev.source_probe_every_min),
      source_probe_timeout_sec: Number(profile.source_probe_timeout_sec ?? prev.source_probe_timeout_sec)
    }));
  };

  const loadStreamMonitorProfiles = async () => {
    const resp = await apiGet<{ items: StreamMonitorProfile[] }>("/api/admin/tools/stream-monitor/profiles");
    const items = Array.isArray(resp.items) ? resp.items : [];
    setStreamMonitorProfiles(items);
    if (!streamMonitorProfileID && items.length > 0) {
      const first = String(items[0].id || "").trim();
      setStreamMonitorProfileID(first);
      const selected = items.find((x) => String(x.id || "").trim() === first);
      if (selected) {
        setStreamMonitorProfileName(String(selected.name || ""));
        setStreamMonitorProfileDescription(String(selected.description || ""));
      }
    } else if (streamMonitorProfileID) {
      const selected = items.find((x) => String(x.id || "").trim() === streamMonitorProfileID);
      if (selected) {
        setStreamMonitorProfileName(String(selected.name || ""));
        setStreamMonitorProfileDescription(String(selected.description || ""));
      }
    }
  };

  const loadStreamToolsBootstrap = async () => {
    const resp = await apiGet<StreamToolsBootstrap>("/api/admin/tools/stream-tools/bootstrap");
    setStreamToolsBouquets(Array.isArray(resp.bouquets) ? resp.bouquets : []);
    const ff = resp.ffmpeg_state;
    if (ff && Array.isArray(ff.profiles)) {
      setFFmpegState(ff);
      const active = String(ff.active_profile_id ?? "").trim();
      if (active) {
        setSelectedFFmpegProfileID(active);
        setStreamToolsFFmpegProfileID(active);
      }
    }
  };

  const loadLBNodes = async () => {
    const resp = await apiGet<{ items: Array<{ id: string; name: string; role: string; delivery_node_id?: number }> }>("/api/admin/servers");
    const items = Array.isArray(resp.items)
      ? resp.items.filter((x) => isDeliveryServer(x)).map((x) => ({ id: deliveryServerOptionId(x), name: String(x.name || x.id) }))
      : [];
    setLBNodes(items);
    if (!ffmpegLBID && items.length > 0) {
      const firstID = String(items[0].id).replace("lb:", "");
      setFFmpegLBID(firstID);
    }
    if (!streamToolsTargetLBID && items.length > 0) {
      const firstID = String(items[0].id).replace("lb:", "");
      setStreamToolsTargetLBID(Number(firstID) || "");
    }
    if (!streamMonitorTargetLBID && items.length > 0) {
      setStreamMonitorTargetLBID(String(items[0].id));
    }
  };

  const loadBackupBootstrap = async () => {
    const resp = await apiGet<BackupBootstrapResponse>("/api/admin/tools/backup/bootstrap");
    const rows = Array.isArray(resp.items) ? resp.items : [];
    setBackupItems(rows);
    setBackupLBNodes(Array.isArray(resp.lb_nodes) ? resp.lb_nodes : []);
    const schedule = resp.backup_schedule;
    const intervalHours = Math.max(0, Number(schedule?.interval_hours ?? 0));
    setBackupAutoIntervalHours(intervalHours);
    setBackupAutoLastRunAt(String(schedule?.last_run_at ?? ""));
    setBackupAutoIncludeLB(Boolean(schedule?.include_lb_snapshots ?? true));
    setBackupLastRestoreAt(String(resp.last_restore_at ?? ""));
    const remote = resp.remote_config;
    setBackupRemoteEnabled(Boolean(remote?.enabled));
    setBackupRemoteHost(String(remote?.host ?? ""));
    setBackupRemoteSSHPort(Math.max(1, Number(remote?.ssh_port ?? 22) || 22));
    setBackupRemoteUser(String(remote?.user ?? "root") || "root");
    setBackupRemotePath(String(remote?.remote_path ?? "/root/kalyx/data/backups") || "/root/kalyx/data/backups");
    setBackupKeepLastLocal(Math.max(0, Number(remote?.keep_last_local ?? 30) || 0));
    setBackupKeepLastRemote(Math.max(0, Number(remote?.keep_last_remote ?? 30) || 0));
    setBackupRemoteLastSyncAt(String(remote?.last_sync_at ?? ""));
    setBackupRemoteLastSyncError(String(remote?.last_sync_error ?? ""));
    if (intervalHours > 0) {
      if (intervalHours % 24 === 0) {
        setBackupAutoUnit("days");
        setBackupAutoValue(Math.max(1, intervalHours / 24));
      } else {
        setBackupAutoUnit("hours");
        setBackupAutoValue(Math.max(1, intervalHours));
      }
    }
    setBackupRestoreFile((prev) => {
      if (prev && rows.some((x) => x.name === prev)) return prev;
      return rows.length ? rows[0].name : "";
    });
  };

  useEffect(() => {
    void (async () => {
      try {
        await Promise.all([
          loadAutoConfig(),
          loadCredentials(),
          loadInstalledFiles(),
          loadTMDBCredentials(),
          loadFFmpegProfiles(),
          loadLBNodes(),
          loadStreamToolsBootstrap(),
          loadBulkStreams(),
          loadEPGBootstrap(),
          loadWatchdogSettings(),
          loadStreamMonitorProfiles(),
          loadBackupBootstrap()
        ]);
      } catch {
        // Keep defaults.
      }
    })();
  }, []);

  useEffect(() => {
    const selected = streamMonitorProfiles.find((x) => String(x.id || "").trim() === String(streamMonitorProfileID || "").trim());
    if (!selected) return;
    setStreamMonitorProfileName(String(selected.name || ""));
    setStreamMonitorProfileDescription(String(selected.description || ""));
  }, [streamMonitorProfileID, streamMonitorProfiles]);

  const grouped = useMemo(() => {
    const rows = payload?.results ?? [];
    return {
      geolite: rows.filter((x) => String(x.tier).toLowerCase() === "geolite"),
      geoip2: rows.filter((x) => String(x.tier).toLowerCase() === "geoip2")
    };
  }, [payload]);

  const mmdbRows = useMemo(
    () => (payload?.results ?? []).filter((x) => String(x.format).toLowerCase() === "mmdb"),
    [payload]
  );
  const mmdbAvailableRows = useMemo(
    () => mmdbRows.filter((x) => x.available),
    [mmdbRows]
  );
  const selectableMMDBRows = useMemo<Array<{ id: string; filename: string; available: boolean; http_status: number; error?: string }>>(
    () =>
      mmdbRows.length
        ? mmdbRows.map((x) => ({
          id: x.id,
          filename: x.filename || `${x.id}.mmdb`,
          available: x.available,
          http_status: x.http_status,
          error: x.error
        }))
        : manualMMDBEditionOptions.map((x) => ({
          id: x.id,
          filename: x.filename,
          available: true,
          http_status: 200
        })),
    [mmdbRows]
  );
  const filteredStreamToolsItems = useMemo(() => {
    const q = streamToolsSearch.trim().toLowerCase();
    if (!q) return streamToolsItems;
    return streamToolsItems.filter((row) =>
      [row.name, row.source_url, row.group_title, row.epg_id].join(" ").toLowerCase().includes(q)
    );
  }, [streamToolsItems, streamToolsSearch]);
  const getBulkRuntimeState = (row: Pick<BulkStreamItem, "runtime_status" | "running" | "on_demand">): "online" | "on_demand" | "offline" => {
    const runtime = String(row.runtime_status || "").toLowerCase();
    if (runtime === "running" || runtime === "restarting" || runtime === "switching_source") return "online";
    if (runtime === "on_demand_forced") return "on_demand";
    return row.on_demand ? "on_demand" : "offline";
  };
  const bulkRuntimeLabel = (state: "online" | "on_demand" | "offline") => {
    if (state === "online") return t("dashboard.lb.online");
    if (state === "on_demand") return t("tools.streamTools.values.onDemand");
    return t("dashboard.lb.offline");
  };
  const filteredBulkStreams = useMemo(() => {
    const q = bulkSearch.trim().toLowerCase();
    return bulkStreams.filter((row) => {
      if (bulkBouquetFilter !== "all" && row.bouquet_id !== bulkBouquetFilter) return false;
      if (bulkFilterLBID !== "all") {
        const hasLB = (row.stream_nodes ?? []).some((node) => Number(node.node_id || 0) === bulkFilterLBID && node.is_enabled);
        if (!hasLB) return false;
      }
      const runtimeState = getBulkRuntimeState(row);
      if (bulkRuntimeFilter !== "all" && runtimeState !== bulkRuntimeFilter) return false;
      if (!q) return true;
      const lbHay = (row.stream_nodes ?? [])
        .filter((node) => node.is_enabled)
        .map((node) => `${node.node_name || ""} ${node.role || ""} lb:${node.node_id}`)
        .join(" ");
      const hay = [String(row.id), row.name, row.bouquet_name, row.stream_type, row.status, runtimeState, row.source_hosts || "", lbHay].join(" ").toLowerCase();
      if (hay.includes(q)) return true;
      const noScheme = q.replace(/^https?:\/\//, "");
      return noScheme !== q && hay.includes(noScheme);
    });
  }, [bulkStreams, bulkBouquetFilter, bulkFilterLBID, bulkRuntimeFilter, bulkSearch]);
  const canReorderBulkStreams = useMemo(
    () => bulkBouquetFilter === "all" && bulkFilterLBID === "all" && bulkRuntimeFilter === "all" && bulkSearch.trim() === "",
    [bulkBouquetFilter, bulkFilterLBID, bulkRuntimeFilter, bulkSearch]
  );
  const ffmpegProfileNameByID = useMemo(() => {
    const map = new Map<string, string>();
    for (const p of ffmpegState?.profiles ?? []) {
      map.set(String(p.id), String(p.name || p.id));
    }
    return map;
  }, [ffmpegState]);
  const lbNameByID = useMemo(() => {
    const map = new Map<number, string>();
    for (const n of lbNodes) {
      const id = Number(String(n.id).replace(/^lb:/, ""));
      if (id > 0) map.set(id, String(n.name || "").trim());
    }
    return map;
  }, [lbNodes]);
  const formatBulkStreamLBs = (row: BulkStreamItem) => {
    const labels: string[] = [];
    for (const node of row.stream_nodes ?? []) {
      if (!node.is_enabled) continue;
      const nodeID = Number(node.node_id || 0);
      if (nodeID <= 0) continue;
      const name = String(node.node_name || "").trim() || lbNameByID.get(nodeID) || `lb:${nodeID}`;
      const role = String(node.role || "").trim();
      labels.push(role ? `${name} (${role})` : name);
    }
    return labels;
  };
  const filteredEPGMatchRows = useMemo(() => {
    const streamQ = epgStreamSearch.trim().toLowerCase();
    const q = epgMatchSearch.trim().toLowerCase();
    const isMapped = (row: EPGMatchPreviewItem) => {
      const raw = row.is_mapped;
      const hasCurrentEPG = String(row.current_epg_id || "").trim() !== "";
      if (typeof raw === "boolean") return raw || hasCurrentEPG;
      if (typeof raw === "number") return raw !== 0 || hasCurrentEPG;
      if (typeof raw === "string") {
        const v = raw.trim().toLowerCase();
        if (v === "" || v === "0" || v === "false" || v === "no") return hasCurrentEPG;
        return true;
      }
      return Boolean(raw) || hasCurrentEPG;
    };
    let rows = epgHideMapped ? epgMatchRows.filter((row) => !isMapped(row)) : epgMatchRows;
    if (streamQ) {
      rows = rows.filter((row) => String(row.stream_name || "").toLowerCase().includes(streamQ));
    }
    if (!q) return rows;
    return rows.filter((row) => [row.stream_name, row.current_epg_id, row.suggested_epg_id, row.manual_epg_id].join(" ").toLowerCase().includes(q));
  }, [epgMatchRows, epgMatchSearch, epgHideMapped, epgStreamSearch]);
  const getManualEPGOptions = (row: EPGMatchPreviewItem): EPGMatchCandidate[] => {
    const out: EPGMatchCandidate[] = [];
    const seen = new Set<string>();
    for (const alt of row.alternatives ?? []) {
      const id = String(alt.tvg_id ?? "").trim();
      if (!id || seen.has(id)) continue;
      seen.add(id);
      out.push(alt);
    }
    const q = String(epgManualSearchByStream[String(row.stream_id)]?.query || row.manual_query || "").trim().toLowerCase();
    if (!q) return out;
    for (const ch of epgAllChannels) {
      const id = String(ch.tvg_id ?? "").trim();
      if (!id || seen.has(id)) continue;
      const label = [id, String(ch.display_name ?? "")].join(" ").toLowerCase();
      if (!label.includes(q)) continue;
      seen.add(id);
      out.push(ch);
      if (out.length >= 80) break;
    }
    return out;
  };
  const epgChannelByID = useMemo(() => {
    const map = new Map<string, EPGMatchCandidate>();
    for (const ch of epgAllChannels) {
      const id = String(ch.tvg_id || "").trim();
      if (!id || map.has(id)) continue;
      map.set(id, ch);
    }
    return map;
  }, [epgAllChannels]);

  useEffect(() => {
    return () => {
      const timers = epgManualSearchTimersRef.current || {};
      for (const key of Object.keys(timers)) {
        window.clearTimeout(timers[key]);
      }
    };
  }, []);

  const canReuseStoredCredentials = (currentUser: string, currentPass: string) =>
    hasStoredCredentials && currentPass === "" && (currentUser === "" || currentUser === storedAccountID);

  const onProbe = async () => {
    const currentUser = username.trim();
    const currentPass = password.trim();
    const hasNewCredentials = currentUser !== "" && currentPass !== "";
    if (!hasNewCredentials && !canReuseStoredCredentials(currentUser, currentPass)) {
      setError(t("tools.errors.maxmindCredentialsRequired"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<GeoIPCatalogResponse>("/api/admin/tools/geoip/catalog", {
        username: currentUser,
        password: currentPass
      });
      setPayload(resp);
      const autoSelected = (resp.results ?? [])
        .filter((x) => String(x.format).toLowerCase() === "mmdb" && x.available)
        .map((x) => x.id);
      if (autoSelected.length) setSelectedEditionIDs(autoSelected);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.checkMaxmindCatalog"));
    } finally {
      setBusy(false);
    }
  };

  const toggleEdition = (id: string) => {
    setSelectedEditionIDs((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const onDownloadNow = async () => {
    if ((!username.trim() || !password.trim()) && !hasStoredCredentials) return;
    if (selectedEditionIDs.length === 0) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<DownloadResponse>("/api/admin/tools/geoip/download", {
        username: username.trim(),
        password: password.trim(),
        edition_ids: selectedEditionIDs,
        force: forceDownload
      });
      setDownloadResult(resp);
      await Promise.all([loadAutoConfig(), loadInstalledFiles()]);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.downloadMmdb"));
    } finally {
      setBusy(false);
    }
  };

  const onSaveAutoUpdate = async () => {
    if (selectedEditionIDs.length === 0) {
      setError(t("tools.errors.selectMmdbEdition"));
      return;
    }
    const currentUser = username.trim();
    const currentPass = password.trim();
    const canReuseStored = hasStoredCredentials && currentPass === "" && (currentUser === "" || currentUser === storedAccountID);
    const hasNewCredentials = !!username.trim() && !!password.trim();
    if (!canReuseStored && !hasNewCredentials) {
      setError(t("tools.errors.provideOrReuseMaxmindCredentials"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/geoip/auto-update", {
        enabled: autoEnabled,
        run_hour: Math.min(23, Math.max(0, Number(runHour || 0))),
        edition_ids: selectedEditionIDs,
        username: username.trim(),
        password: password.trim()
      });
      await Promise.all([loadAutoConfig(), loadCredentials()]);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveAutoUpdate"));
    } finally {
      setBusy(false);
    }
  };

  const onSaveCredentials = async () => {
    if (!username.trim() || !password.trim()) {
      setError(t("tools.errors.fillAccountAndLicense"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/geoip/credentials", {
        username: username.trim(),
        password: password.trim()
      });
      setPassword("");
      await loadCredentials();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveCredentials"));
    } finally {
      setBusy(false);
    }
  };

  const onDeleteCredentials = async () => {
    const ok = await showConfirmDialog(t("tools.confirm.deleteMaxmindCredentials"));
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiDelete("/api/admin/tools/geoip/credentials");
      setPassword("");
      setStoredAccountID("");
      setAutoEnabled(false);
      await loadCredentials();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.deleteCredentials"));
    } finally {
      setBusy(false);
    }
  };

  const onSaveTMDBKey = async () => {
    const key = tmdbApiKey.trim();
    if (!key) {
      setError(t("tools.errors.tmdbApiKeyRequired"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      setTmdbTestResult(null);
      await apiPost("/api/admin/tools/tmdb/credentials", { api_key: key });
      setTmdbApiKey("");
      await loadTMDBCredentials();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveTmdbApiKey"));
    } finally {
      setBusy(false);
    }
  };

  const onTestTMDBKey = async () => {
    try {
      setBusy(true);
      setTmdbTesting(true);
      setError("");
      setTmdbTestResult(null);
      const resp = await apiPost<TMDBTestResponse>("/api/admin/tools/tmdb/test", {
        api_key: tmdbApiKey.trim()
      });
      setTmdbTestResult(resp);
      await loadTMDBCredentials();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.tmdbTestFailed"));
    } finally {
      setTmdbTesting(false);
      setBusy(false);
    }
  };

  const onDeleteTMDBKey = async () => {
    const ok = await showConfirmDialog(t("tools.confirm.deleteTmdbApiKey"));
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      setTmdbTestResult(null);
      await apiDelete("/api/admin/tools/tmdb/credentials");
      setTmdbApiKey("");
      await loadTMDBCredentials();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.deleteTmdbApiKey"));
    } finally {
      setBusy(false);
    }
  };

  const formatDayHourMinute = (raw: string) => {
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return raw || "-";
    return d.toLocaleString(undefined, {
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit"
    });
  };

  const formatSizeMB = (bytes: number) => {
    const value = Number(bytes);
    if (!Number.isFinite(value) || value <= 0) return "-";
    return `${(value / (1024 * 1024)).toFixed(2)} MB`;
  };

  const backupRestoreInProgress = backupRestoreStatus === "running";
  const backupRestoreLogText = backupRestoreLogs.length ? backupRestoreLogs.join("\n") : t("tools.backup.labels.noRestoreLogs");
  const backupRestoreStatusLabel =
    backupRestoreStatus === "running"
      ? t("tools.backup.labels.restoreStatusRunning")
      : backupRestoreStatus === "completed"
      ? t("tools.backup.labels.restoreStatusCompleted")
      : backupRestoreStatus === "failed"
      ? t("tools.backup.labels.restoreStatusFailed")
      : t("tools.backup.labels.restoreStatusIdle");

  const activeFFmpegProfile = useMemo(() => {
    if (!ffmpegState?.profiles?.length) return null;
    const id = selectedFFmpegProfileID || ffmpegState.active_profile_id;
    return ffmpegState.profiles.find((p) => p.id === id) ?? ffmpegState.profiles[0];
  }, [ffmpegState, selectedFFmpegProfileID]);

  const setFFmpegOptionPatch = (optionID: string, patch: Partial<FFmpegProfileOption>) => {
    setFFmpegState((prev) => {
      if (!prev) return prev;
      const targetID = selectedFFmpegProfileID || prev.active_profile_id;
      return {
        ...prev,
        profiles: prev.profiles.map((profile) =>
          profile.id !== targetID
            ? profile
            : {
                ...profile,
                options: profile.options.map((opt) => (opt.id === optionID ? { ...opt, ...patch } : opt))
              }
        )
      };
    });
  };

  const onSaveFFmpegProfiles = async () => {
    if (!ffmpegState) return;
    try {
      setBusy(true);
      setError("");
      const payload: FFmpegProfilesState = {
        ...ffmpegState,
        active_profile_id: selectedFFmpegProfileID || ffmpegState.active_profile_id
      };
      await apiPost("/api/admin/tools/ffmpeg/profiles", payload);
      await loadFFmpegProfiles();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveFfmpegProfiles"));
    } finally {
      setBusy(false);
    }
  };

  const onActivateFFmpegProfile = async () => {
    const profileID = String(selectedFFmpegProfileID || "").trim();
    if (!profileID) return;
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/ffmpeg/profiles/activate", { profile_id: profileID });
      await loadFFmpegProfiles();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.activateFfmpegProfile"));
    } finally {
      setBusy(false);
    }
  };

  const onDeleteFFmpegProfile = async () => {
    if (!ffmpegState || !ffmpegState.profiles.length) return;
    if (ffmpegState.profiles.length <= 1) {
      setError(t("tools.errors.keepAtLeastOneFfmpegProfile"));
      return;
    }
    const targetID = String(selectedFFmpegProfileID || ffmpegState.active_profile_id || "").trim();
    if (!targetID) return;
    const target = ffmpegState.profiles.find((p) => p.id === targetID);
    const ok = await showConfirmDialog(`Delete FFmpeg profile "${target?.name || targetID}"?`);
    if (!ok) return;
    const nextProfiles = ffmpegState.profiles.filter((p) => p.id !== targetID);
    if (!nextProfiles.length) {
      setError(t("tools.errors.keepAtLeastOneFfmpegProfile"));
      return;
    }
    const fallbackID = nextProfiles[0].id;
    const nextState: FFmpegProfilesState = {
      ...ffmpegState,
      profiles: nextProfiles,
      active_profile_id: ffmpegState.active_profile_id === targetID ? fallbackID : ffmpegState.active_profile_id
    };
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/ffmpeg/profiles", nextState);
      await loadFFmpegProfiles();
      setSelectedFFmpegProfileID(
        nextState.active_profile_id === targetID ? fallbackID : nextState.active_profile_id || fallbackID
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.deleteFfmpegProfile"));
    } finally {
      setBusy(false);
    }
  };

  const onDuplicateFFmpegProfile = () => {
    const cloneID = `profile-${Date.now()}`;
    setFFmpegState((prev) => {
      if (!prev || prev.profiles.length === 0) return prev;
      const targetID = selectedFFmpegProfileID || prev.active_profile_id;
      const src = prev.profiles.find((p) => p.id === targetID) ?? prev.profiles[0];
      const clone: FFmpegProfile = {
        ...src,
        id: cloneID,
        name: `${src.name} copy`,
        options: src.options.map((x) => ({ ...x }))
      };
      return {
        ...prev,
        profiles: [...prev.profiles, clone]
      };
    });
    setSelectedFFmpegProfileID(cloneID);
  };

  const onAddFFmpegProfile = () => {
    const newID = `profile-${Date.now()}`;
    setFFmpegState((prev) => {
      if (!prev || prev.profiles.length === 0) return prev;
      const targetID = selectedFFmpegProfileID || prev.active_profile_id;
      const src = prev.profiles.find((p) => p.id === targetID) ?? prev.profiles[0];
      const next: FFmpegProfile = {
        ...src,
        id: newID,
        name: "New profile",
        options: src.options.map((x) => ({ ...x }))
      };
      return {
        ...prev,
        profiles: [...prev.profiles, next]
      };
    });
    setSelectedFFmpegProfileID(newID);
  };

  const onAddFFmpegOption = () => {
    setFFmpegState((prev) => {
      if (!prev) return prev;
      const targetID = selectedFFmpegProfileID || prev.active_profile_id;
      const nextID = `custom-${Date.now()}`;
      const nextOption: FFmpegProfileOption = {
        id: nextID,
        label: "custom",
        arg: "",
        value: "",
        enabled: true,
        phase: "pre_input"
      };
      return {
        ...prev,
        profiles: prev.profiles.map((p) =>
          p.id === targetID ? { ...p, options: [...p.options, nextOption] } : p
        )
      };
    });
  };

  const onRemoveFFmpegOption = (optionID: string) => {
    setFFmpegState((prev) => {
      if (!prev) return prev;
      const targetID = selectedFFmpegProfileID || prev.active_profile_id;
      return {
        ...prev,
        profiles: prev.profiles.map((p) =>
          p.id === targetID
            ? { ...p, options: p.options.filter((opt) => opt.id !== optionID) }
            : p
        )
      };
    });
  };

  const onMoveFFmpegOption = (optionID: string, direction: "up" | "down") => {
    setFFmpegState((prev) => {
      if (!prev) return prev;
      const targetID = selectedFFmpegProfileID || prev.active_profile_id;
      return {
        ...prev,
        profiles: prev.profiles.map((p) => {
          if (p.id !== targetID) return p;
          const idx = p.options.findIndex((opt) => opt.id === optionID);
          if (idx < 0) return p;
          const nextIdx = direction === "up" ? idx - 1 : idx + 1;
          if (nextIdx < 0 || nextIdx >= p.options.length) return p;
          const next = [...p.options];
          const tmp = next[idx];
          next[idx] = next[nextIdx];
          next[nextIdx] = tmp;
          return { ...p, options: next };
        })
      };
    });
  };

  const onReorderFFmpegOption = (sourceID: string, targetID: string) => {
    if (!sourceID || !targetID || sourceID === targetID) return;
    setFFmpegState((prev) => {
      if (!prev) return prev;
      const targetProfileID = selectedFFmpegProfileID || prev.active_profile_id;
      return {
        ...prev,
        profiles: prev.profiles.map((p) => {
          if (p.id !== targetProfileID) return p;
          const from = p.options.findIndex((opt) => opt.id === sourceID);
          const to = p.options.findIndex((opt) => opt.id === targetID);
          if (from < 0 || to < 0 || from === to) return p;
          const next = [...p.options];
          const [moved] = next.splice(from, 1);
          next.splice(to, 0, moved);
          return { ...p, options: next };
        })
      };
    });
  };

  const onRestartAllStreamsByProfile = async () => {
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/ffmpeg/restart-all", {});
      await loadFFmpegProfiles();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.restartAllStreams"));
    } finally {
      setBusy(false);
    }
  };

  const onLoadLBFFmpegLogs = async () => {
    const lb = String(ffmpegLBID || "").trim();
    if (!lb) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiGet<{ output: string }>(`/api/admin/tools/ffmpeg/lb-logs?lb_id=${encodeURIComponent(lb)}&tail=250`);
      setFFmpegLogs(String(resp.output ?? ""));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.loadLbFfmpegLogs"));
    } finally {
      setBusy(false);
    }
  };

  const onCreateBackup = async () => {
    if (!backupIncludeDB && !backupIncludeEnv && !backupIncludeData && !backupIncludeMainCerts && !backupIncludeLB) {
      setError(t("tools.errors.selectBackupContent"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      setBackupWarnings([]);
      const resp = await apiPost<BackupCreateResponse>("/api/admin/tools/backup/create", {
        include_postgres_dump: backupIncludeDB,
        include_env_file: backupIncludeEnv,
        include_data_dir: backupIncludeData,
        include_main_certificates: backupIncludeMainCerts,
        include_lb_snapshots: backupIncludeLB
      });
      await loadBackupBootstrap();
      const warns = Array.isArray(resp.warnings) ? resp.warnings.filter(Boolean).map(String) : [];
      setBackupWarnings(warns);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.createBackup"));
    } finally {
      setBusy(false);
    }
  };

  const onSaveBackupRemoteConfig = async () => {
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/backup/remote/config", {
        enabled: backupRemoteEnabled,
        host: backupRemoteHost.trim(),
        ssh_port: Math.max(1, Number(backupRemoteSSHPort || 22)),
        user: backupRemoteUser.trim() || "root",
        remote_path: backupRemotePath.trim(),
        keep_last_local: Math.max(0, Number(backupKeepLastLocal || 0)),
        keep_last_remote: Math.max(0, Number(backupKeepLastRemote || 0))
      });
      await loadBackupBootstrap();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveBackupRemoteConfig"));
    } finally {
      setBusy(false);
    }
  };

  const onConnectBackupRemote = async () => {
    if (!backupRemoteHost.trim() || !backupRemotePassword.trim()) {
      setError(t("tools.errors.remoteHostAndPasswordRequired"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ status: string; home_path?: string; logs?: string[]; config?: BackupRemoteConfig }>("/api/admin/tools/backup/remote/connect", {
        host: backupRemoteHost.trim(),
        ssh_port: Math.max(1, Number(backupRemoteSSHPort || 22)),
        user: backupRemoteUser.trim() || "root",
        password: backupRemotePassword,
        remote_path: backupRemotePath.trim()
      });
      const connectLogs = Array.isArray(resp.logs) ? resp.logs.map((line) => `[remote-connect] ${String(line)}`) : [];
      if (connectLogs.length > 0) {
        setBackupRestoreLogs((prev) => [...prev, ...connectLogs]);
      }
      const preferredPath = String(resp.home_path || resp.config?.remote_path || backupRemotePath || "/").trim() || "/";
      setBackupRemotePath(preferredPath);
      setBackupRemotePassword("");
      await loadBackupBootstrap();
      setBackupRemotePathModalOpen(true);
      await onBrowseBackupRemotePath(preferredPath);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.connectBackupRemote"));
    } finally {
      setBusy(false);
    }
  };

  const onBrowseBackupRemotePath = async (path: string) => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ path: string; parent: string; items: Array<{ name: string; path: string; is_dir: boolean }> }>(
        "/api/admin/tools/backup/remote/browse",
        { path }
      );
      setBackupRemotePathBrowseCurrent(String(resp.path || "/"));
      setBackupRemotePathBrowseParent(String(resp.parent || "/"));
      setBackupRemotePathBrowseItems(Array.isArray(resp.items) ? resp.items : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.browseBackupRemotePath"));
    } finally {
      setBusy(false);
    }
  };

  const onSelectBackupRemotePath = async (path: string) => {
    setBackupRemotePath(path);
    setBackupRemotePathModalOpen(false);
    await onSaveBackupRemoteConfig();
  };

  const onSyncBackupRemoteNow = async () => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ status?: string; logs?: string[]; error?: string }>("/api/admin/tools/backup/remote/sync", {});
      const syncLogs = Array.isArray(resp.logs) ? resp.logs.map((line) => `[remote-sync] ${String(line)}`) : [];
      if (syncLogs.length > 0) {
        setBackupRestoreLogs((prev) => [...prev, ...syncLogs]);
      }
      if (resp.status === "error") {
        setError(String(resp.error || t("tools.errors.syncBackupRemote")));
      }
      await loadBackupBootstrap();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.syncBackupRemote"));
    } finally {
      setBusy(false);
    }
  };

  const onCreateBackupRemoteFolder = async () => {
    const folderName = backupRemoteNewFolderName.trim();
    if (!folderName) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ status: string; path?: string }>("/api/admin/tools/backup/remote/mkdir", {
        path: backupRemotePathBrowseCurrent || "/",
        name: folderName
      });
      const createdPath = String(resp.path || "");
      if (createdPath) {
        setBackupRestoreLogs((prev) => [...prev, `[remote-connect] created folder: ${createdPath}`]);
      }
      setBackupRemoteNewFolderName("");
      await onBrowseBackupRemotePath(backupRemotePathBrowseCurrent || "/");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.createBackupRemoteFolder"));
    } finally {
      setBusy(false);
    }
  };

  const onDownloadBackupFromRemote = async (entry: { name: string; path: string; is_dir: boolean }) => {
    if (entry.is_dir) return;
    const lower = String(entry.name || "").toLowerCase();
    if (!lower.endsWith(".tar.gz")) {
      setError(t("tools.errors.remoteDownloadOnlyTarGz"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ status?: string; log?: string; file?: BackupFileItem }>(
        "/api/admin/tools/backup/remote/download",
        { path: entry.path }
      );
      if (resp.file?.name) {
        setBackupRestoreLogs((prev) => [...prev, `[remote-download] ${String(resp.log || `downloaded ${resp.file?.name}`)}`]);
        setBackupRestoreFile(resp.file.name);
      }
      await loadBackupBootstrap();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.downloadBackupRemote"));
    } finally {
      setBusy(false);
    }
  };

  const onDownloadBackup = async (item: BackupFileItem) => {
    const path = String(item.download_path || "").trim();
    if (!path) return;
    if (!getSession()) {
      setError(t("tools.errors.downloadBackup"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await fetch(path, {
        method: "GET",
        credentials: "same-origin"
      });
      if (!resp.ok) {
        const msg = (await resp.text()).trim();
        throw new Error(msg || `HTTP ${resp.status}`);
      }
      const blob = await resp.blob();
      const href = window.URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = href;
      link.download = item.name || "kalyx-backup.tar.gz";
      document.body.appendChild(link);
      link.click();
      link.remove();
      window.URL.revokeObjectURL(href);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.downloadBackup"));
    } finally {
      setBusy(false);
    }
  };

  const onUploadBackup = async (file: File | null) => {
    if (!file) return;
    try {
      setBusy(true);
      setError("");
      const fd = new FormData();
      fd.append("backup", file);
      await apiPostForm<{ status: string; file?: BackupFileItem }>("/api/admin/tools/backup/upload", fd);
      setBackupUploadName(file.name);
      await loadBackupBootstrap();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.uploadBackup"));
    } finally {
      setBusy(false);
    }
  };

  const onDeleteBackup = async (item: BackupFileItem) => {
    const name = String(item.name || "").trim();
    if (!name) return;
    const ok = await showConfirmDialog(t("tools.confirm.deleteBackup", { value: name }));
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiPost<{ status: string }>("/api/admin/tools/backup/delete", { file: name });
      if (backupRestoreFile === name) {
        setBackupRestoreFile("");
      }
      await loadBackupBootstrap();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.deleteBackup"));
    } finally {
      setBusy(false);
    }
  };

  const onSaveBackupSchedule = async (intervalHours: number) => {
    const normalized = Math.max(0, Math.floor(intervalHours));
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ status: string; schedule?: BackupScheduleResponse }>("/api/admin/tools/backup/schedule", {
        interval_hours: normalized,
        include_lb_snapshots: backupAutoIncludeLB
      });
      const sch = resp.schedule;
      const nextHours = Math.max(0, Number(sch?.interval_hours ?? normalized));
      setBackupAutoIntervalHours(nextHours);
      setBackupAutoLastRunAt(String(sch?.last_run_at ?? backupAutoLastRunAt));
      setBackupAutoIncludeLB(Boolean(sch?.include_lb_snapshots ?? backupAutoIncludeLB));
      await loadBackupBootstrap();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveBackupSchedule"));
    } finally {
      setBusy(false);
    }
  };

  const onSaveBackupScheduleFromInput = async () => {
    const value = Math.max(0, Math.floor(Number(backupAutoValue || 0)));
    const intervalHours = backupAutoUnit === "days" ? value * 24 : value;
    await onSaveBackupSchedule(intervalHours);
  };

  const loadBackupRestoreJob = async (jobID: string) => {
    const id = String(jobID || "").trim();
    if (!id) return;
    const resp = await apiGet<{ job?: BackupRestoreJob }>(`/api/admin/tools/backup/restore/status?job_id=${encodeURIComponent(id)}`);
    const job = resp.job;
    if (!job) return;
    const status = String(job.status || "").toLowerCase();
    const logs = Array.isArray(job.logs) ? job.logs.map(String) : [];
    const restoredLine = [...logs].reverse().find((line) => line.toLowerCase().includes("restored at:"));
    const hasRestoredMarker = Boolean(restoredLine);
    if (job.error && !hasRestoredMarker) logs.push(`error: ${String(job.error)}`);
    if (hasRestoredMarker) setBackupRestoreStatus("completed");
    else if (status === "running") setBackupRestoreStatus("running");
    else if (status === "completed") setBackupRestoreStatus("completed");
    else if (status === "failed") setBackupRestoreStatus("failed");
    setBackupRestoreLogs(logs);
    if (status === "completed" || hasRestoredMarker) {
      if (restoredLine) {
        const idx = restoredLine.toLowerCase().indexOf("restored at:");
        const value = restoredLine.slice(idx + "restored at:".length).trim();
        if (value) setBackupLastRestoreAt(value);
      }
      void loadBackupBootstrap();
    }
  };

  useEffect(() => {
    if (!backupRestoreJobID || backupRestoreStatus === "idle" || backupRestoreStatus === "completed") return;
    const timer = window.setInterval(() => {
      void loadBackupRestoreJob(backupRestoreJobID);
    }, 2000);
    return () => window.clearInterval(timer);
  }, [backupRestoreJobID, backupRestoreStatus]);

  useEffect(() => {
    if (!backupRestoreWaitModalOpen) return;
    if (backupRestoreStatus === "completed") {
      setBackupRestoreWaitModalOpen(false);
    }
  }, [backupRestoreStatus, backupRestoreWaitModalOpen]);

  const onRestoreBackup = async () => {
    const selected = String(backupRestoreFile || "").trim();
    if (!selected) {
      setError(t("tools.errors.selectBackupToRestore"));
      return;
    }
    const proposedJobID = `backup-restore-${Date.now()}`;
    const confirmText = t("tools.confirm.restoreBackup", { value: selected });
    const ok = await showConfirmDialog(confirmText);
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      setBackupRestoreStatus("running");
      setBackupRestoreLogs([]);
      setBackupRestoreJobID(proposedJobID);
      setBackupRestoreWaitModalOpen(true);
      const resp = await apiPost<BackupRestoreResponse>("/api/admin/tools/backup/restore", {
        file: selected,
        job_id: proposedJobID
      });
      const job = resp.job;
      const id = String(job?.id || "").trim();
      if (!id) {
        throw new Error(t("tools.errors.restoreBackup"));
      }
      setBackupRestoreJobID(id);
      await loadBackupRestoreJob(id);
    } catch (err) {
      setBackupRestoreStatus("failed");
      setBackupRestoreWaitModalOpen(true);
      setError(err instanceof Error ? err.message : t("tools.errors.restoreBackup"));
    } finally {
      setBusy(false);
    }
  };

  const onStreamToolsPickFile = async (file: File | null) => {
    if (!file) return;
    try {
      const text = await file.text();
      setStreamToolsM3UText(text);
      setStreamToolsM3UURL("");
    } catch {
      setError(t("tools.errors.readM3uFile"));
    }
  };

  const onStreamToolsPreview = async () => {
    if (!streamToolsBouquetID) {
      setError(t("tools.errors.selectBouquetFirst"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      setStreamToolsImportSummary(null);
      const payload = {
        m3u_url: streamToolsM3UURL.trim(),
        m3u_text: streamToolsM3UText.trim(),
        bouquet_id: Number(streamToolsBouquetID || 0)
      };
      const resp = await apiPost<{ items: StreamToolsPreviewItem[]; count: number }>("/api/admin/tools/stream-tools/m3u/preview", payload);
      const rows = Array.isArray(resp.items) ? resp.items : [];
      setStreamToolsItems(rows.map((row) => ({ ...row, selected: true })));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.parseM3u"));
    } finally {
      setBusy(false);
    }
  };

  const onStreamToolsToggleAll = (selected: boolean) => {
    setStreamToolsItems((old) => old.map((row) => ({ ...row, selected })));
  };

  const onStreamToolsSelectMatchedOnly = () => {
    setStreamToolsItems((old) =>
      old.map((row) => ({
        ...row,
        selected: (row.import_mode || (row.matched_stream_id ? "matched" : "new")) === "matched"
      }))
    );
  };

  const onStreamToolsToggleOne = (id: string, selected: boolean) => {
    setStreamToolsItems((old) => old.map((row) => (row.id === id ? { ...row, selected } : row)));
  };

  const streamToolsTargetOptions = useMemo(() => {
    const bouquetFilter = Number(streamToolsBouquetID || 0);
    const rows = bulkStreams.filter((row) => {
      if (bouquetFilter > 0 && row.bouquet_id !== bouquetFilter) return false;
      return true;
    });
    return rows.map((row) => ({ id: row.id, name: row.name, bouquet: row.bouquet_name }));
  }, [bulkStreams, streamToolsBouquetID]);
  const showBouquetInTargetLabel = Number(streamToolsBouquetID || 0) <= 0;

  const onStreamToolsImport = async () => {
    if (!streamToolsItems.length) {
      setError(t("tools.errors.previewListEmpty"));
      return;
    }
    if (!streamToolsBouquetID && !streamToolsNewBouquet.trim()) {
      setError(t("tools.errors.selectOrCreateBouquet"));
      return;
    }
    if (streamToolsMode !== "direct_source" && !streamToolsTargetLBID) {
      setError(t("tools.errors.selectTargetLb"));
      return;
    }
    if (streamToolsFFmpegMode === "specific" && !streamToolsFFmpegProfileID) {
      setError(t("tools.errors.selectFFmpegProfile"));
      return;
    }
    const selectedItems = streamToolsItems.filter((row) => row.selected);
    if (!selectedItems.length) {
      setError(t("tools.errors.selectAtLeastOneStream"));
      return;
    }
    if (!(await showConfirmDialog(t("tools.confirm.importSelectedStreams")))) return;
    try {
      setBusy(true);
      setError("");
      setStreamToolsImportSummary(null);
      const summary: StreamToolsImportResponse = {
        created: 0,
        updated: 0,
        skipped: 0,
        errors: []
      };
      const createBouquetName = streamToolsNewBouquet.trim();
      const orderedStreamIDs: number[] = [];
      const seenStreamIDs = new Set<number>();
      let bouquetForOrder = Number(streamToolsBouquetID || 0);
      for (let start = 0; start < selectedItems.length; start += STREAM_TOOLS_IMPORT_BATCH_SIZE) {
        const chunk = selectedItems.slice(start, start + STREAM_TOOLS_IMPORT_BATCH_SIZE);
        const resp = await apiPost<StreamToolsImportResponse>("/api/admin/tools/stream-tools/m3u/import", {
          items: chunk,
          bouquet_id: streamToolsBouquetID || 0,
          create_bouquet_name: createBouquetName,
          status: streamToolsStatus,
          stream_type: streamToolsType,
          mode: streamToolsMode,
          target_lb_id: Number(streamToolsTargetLBID || 0),
          ffmpeg_profile_mode: streamToolsFFmpegMode,
          ffmpeg_profile_id: streamToolsFFmpegProfileID,
          activate_profile_globally: streamToolsActivateGlobal,
          delivery_mode: streamToolsDeliveryMode,
          on_demand_mode: streamToolsOnDemandMode,
          use_cache_mode: streamToolsUseCacheMode,
          restart_on_fail_mode: streamToolsRestartOnFailMode
        });
        summary.created += Number(resp.created || 0);
        summary.updated += Number(resp.updated || 0);
        summary.skipped += Number(resp.skipped || 0);
        if (Number(resp.bouquet_id || 0) > 0) {
          bouquetForOrder = Number(resp.bouquet_id);
        }
        for (const rawID of resp.ordered_stream_ids ?? []) {
          const streamID = Number(rawID || 0);
          if (streamID <= 0 || seenStreamIDs.has(streamID)) continue;
          seenStreamIDs.add(streamID);
          orderedStreamIDs.push(streamID);
        }
        if (Array.isArray(resp.errors) && resp.errors.length > 0) {
          summary.errors.push(...resp.errors);
        }
        setStreamToolsImportSummary({
          created: summary.created,
          updated: summary.updated,
          skipped: summary.skipped,
          errors: [...summary.errors]
        });
      }
      if (bouquetForOrder > 0 && orderedStreamIDs.length > 0) {
        await apiPost("/api/admin/streams/reorder", {
          stream_ids: orderedStreamIDs,
          bouquet_id: bouquetForOrder
        });
      }
      await Promise.all([loadStreamToolsBootstrap(), loadBulkStreams()]);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.importStreams"));
    } finally {
      setBusy(false);
    }
  };

  const resetEPGForm = () => {
    setEPGEditingID(null);
    setEPGSourceName("");
    setEPGSourceURL("");
    setEPGSourceEnabled(true);
    setEPGScheduleTimes("03:00");
    setEPGFetchTimeoutSec(30);
  };

  const onEPGSaveSource = async () => {
    if (!epgSourceName.trim() || !epgSourceURL.trim()) {
      setError(t("tools.errors.epgSourceNameUrlRequired"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const payload = {
        name: epgSourceName.trim(),
        source_url: epgSourceURL.trim(),
        enabled: epgSourceEnabled,
        schedule_times: epgScheduleTimes.trim(),
        fetch_timeout_sec: Math.min(300, Math.max(5, Number(epgFetchTimeoutSec || 30)))
      };
      if (epgEditingID) {
        await apiPut(`/api/admin/tools/epg/sources/${epgEditingID}`, payload);
      } else {
        await apiPost("/api/admin/tools/epg/sources", payload);
      }
      await loadEPGBootstrap();
      resetEPGForm();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveEpgSource"));
    } finally {
      setBusy(false);
    }
  };

  const onEPGSaveSchedule = async () => {
    if (!epgEditingID) {
      setError(t("tools.errors.selectExistingEpgSource"));
      return;
    }
    if (!epgSourceName.trim() || !epgSourceURL.trim()) {
      setError(t("tools.errors.epgSourceNameUrlRequired"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      await apiPut(`/api/admin/tools/epg/sources/${epgEditingID}`, {
        name: epgSourceName.trim(),
        source_url: epgSourceURL.trim(),
        enabled: epgSourceEnabled,
        schedule_times: epgScheduleTimes.trim(),
        fetch_timeout_sec: Math.min(300, Math.max(5, Number(epgFetchTimeoutSec || 30)))
      });
      await loadEPGBootstrap();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveEpgSchedule"));
    } finally {
      setBusy(false);
    }
  };

  const onEPGEditSource = (src: EPGSourceItem) => {
    setEPGEditingID(Number(src.id));
    setEPGSourceName(String(src.name ?? ""));
    setEPGSourceURL(String(src.source_url ?? ""));
    setEPGSourceEnabled(Boolean(src.enabled));
    setEPGScheduleTimes(String(src.schedule_times ?? ""));
    setEPGFetchTimeoutSec(Number(src.fetch_timeout_sec ?? 30));
  };

  const onEPGDeleteSource = async (src: EPGSourceItem) => {
    if (!(await showConfirmDialog(`Delete EPG source "${src.name}"?`))) return;
    try {
      setBusy(true);
      setError("");
      await apiDelete(`/api/admin/tools/epg/sources/${src.id}`);
      await loadEPGBootstrap();
      if (epgEditingID === src.id) resetEPGForm();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.deleteEpgSource"));
    } finally {
      setBusy(false);
    }
  };

  const onEPGRunNow = async (sourceID: number) => {
    try {
      setBusy(true);
      setError("");
      await apiPost(`/api/admin/tools/epg/sources/${sourceID}/run`, {});
      await loadEPGBootstrap();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.triggerEpgRun"));
    } finally {
      setBusy(false);
    }
  };

  const onEPGSaveSettings = async () => {
    try {
      setBusy(true);
      setError("");
      await apiPut("/api/admin/tools/epg/settings", {
        xmltv_shift_hours: Math.min(24, Math.max(-24, Number(epgShiftHours || 0)))
      });
      await loadEPGBootstrap();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveEpgSettings"));
    } finally {
      setBusy(false);
    }
  };

  const setWatchdogNumber = (
    key:
      | "check_every_sec"
      | "stale_after_sec"
      | "startup_grace_sec"
      | "hard_restarts_before_switch"
      | "soft_restarts_before_switch"
      | "source_cooldown_sec"
      | "backoff_step1_sec"
      | "backoff_step2_sec"
      | "backoff_step3_sec"
      | "backoff_max_sec"
      | "toxic_error_threshold"
      | "toxic_window_sec"
      | "toxic_cooldown_sec"
      | "playability_every_sec"
      | "playability_timeout_ms"
      | "playability_max_av_skew_ms"
      | "source_probe_every_min"
      | "source_probe_timeout_sec",
    value: number
  ) => {
    setWatchdogSettings((prev) => ({ ...prev, [key]: Math.max(0, Number(value || 0)) }));
  };

  const onWatchdogSaveSettings = async () => {
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/stream-monitor/settings", watchdogSettings);
      await loadWatchdogSettings();
      appendWatchdogApplyLog(t("tools.watchdog.logs.savedOnMain"));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveWatchdogSettings"));
    } finally {
      setBusy(false);
    }
  };

  const monitorWatchdogApplyOnLBs = async (targetNonce: number, applyRequestedAtMs: number, targetLBID?: string) => {
    const normalizedTargetLBID = String(targetLBID || "").trim();
    if (!Number.isFinite(targetNonce) || targetNonce <= 0) {
      appendWatchdogApplyLog(t("tools.watchdog.logs.invalidNonce"));
      return;
    }
    appendWatchdogApplyLog(t("tools.watchdog.logs.waitingHeartbeats", { value: targetNonce }));
    const sleep = (ms: number) => new Promise((resolve) => window.setTimeout(resolve, ms));
    const maxPolls = 45;
    for (let i = 1; i <= maxPolls; i += 1) {
      try {
        const resp = await apiGet<{
          items: Array<{
            id: string;
            name: string;
            role: string;
            status?: string;
            heartbeat_online?: boolean;
            last_heartbeat_at?: string;
            stream_monitor_apply_nonce?: number;
            watchdog_apply_nonce?: number;
            delivery_node_id?: number;
          }>;
        }>("/api/admin/servers");
        const matchesMonitorTarget = (row: { id?: string; role?: string; delivery_node_id?: number }) => {
          const role = String(row.role || "").toUpperCase();
          const deliveryNodeID = Number(row.delivery_node_id || 0);
          if (role !== "LB" && !(role === "MAIN" && deliveryNodeID > 0)) return false;
          if (!normalizedTargetLBID) return true;
          if (String(row.id || "").trim() === normalizedTargetLBID) return true;
          return deliveryNodeID > 0 && normalizedTargetLBID === `lb:${deliveryNodeID}`;
        };
        const lbs = Array.isArray(resp.items) ? resp.items.filter((row) => matchesMonitorTarget(row)) : [];
        if (lbs.length <= 0) {
          appendWatchdogApplyLog(normalizedTargetLBID ? `LB target not found: ${normalizedTargetLBID}` : t("tools.watchdog.logs.noLbNodes"));
          return;
        }
        const appliedLegacy: string[] = [];
        const pending = lbs.filter((row) => {
          const nonce = Number(row.stream_monitor_apply_nonce ?? row.watchdog_apply_nonce ?? 0);
          if (nonce >= targetNonce) return false;
          const hbRaw = String(row.last_heartbeat_at || "").trim();
          const hbMs = hbRaw ? Date.parse(hbRaw) : Number.NaN;
          const hasFreshHeartbeatAfterApply = Number.isFinite(hbMs) && hbMs >= applyRequestedAtMs - 1000;
          if (nonce <= 0 && hasFreshHeartbeatAfterApply) {
            appliedLegacy.push(String(row.name || row.id));
            return false;
          }
          return true;
        });
        const applied = lbs.length - pending.length;
        if (appliedLegacy.length > 0 && (i === 1 || i % 3 === 0)) {
          appendWatchdogApplyLog(
            `Legacy apply check used for: ${appliedLegacy.join(", ")} (LB heartbeat newer than Apply; nonce not reported by old agent).`
          );
        }
        if (pending.length <= 0) {
          appendWatchdogApplyLog(t("tools.watchdog.logs.appliedAll", { applied, total: lbs.length }));
          return;
        }
        if (i === 1 || i % 3 === 0) {
          const preview = pending.slice(0, 5).map((row) => {
            const nonce = Number(row.stream_monitor_apply_nonce ?? row.watchdog_apply_nonce ?? 0);
            const hb = row.heartbeat_online === false ? ", offline" : "";
            return `${row.name} [nonce=${nonce}${hb}]`;
          });
          const extra = pending.length > preview.length ? ` (+${pending.length - preview.length} more)` : "";
          appendWatchdogApplyLog(t("tools.watchdog.logs.progress", { applied, total: lbs.length, pending: `${preview.join(", ")}${extra}` }));
        }
      } catch (err) {
        appendWatchdogApplyLog(t("tools.watchdog.logs.pollError", { value: err instanceof Error ? err.message : t("tools.watchdog.logs.failedReadLbStatus") }));
      }
      await sleep(2000);
    }
    appendWatchdogApplyLog(t("tools.watchdog.logs.propagationTimeout"));
  };

  const onWatchdogApplyAllLB = async () => {
    if (!(await showConfirmDialog(t("tools.confirm.applyWatchdogAllLb")))) return;
    try {
      setBusy(true);
      setError("");
      const applyRequestedAtMs = Date.now();
      const resp = await apiPost<{ status?: string; apply_nonce?: number }>("/api/admin/tools/stream-monitor/apply-all", {});
      const targetNonce = Number(resp.apply_nonce ?? 0);
      appendWatchdogApplyLog(t("tools.watchdog.logs.applyRequested", { value: targetNonce || 0 }));
      await loadWatchdogSettings();
      if (targetNonce > 0) {
        await monitorWatchdogApplyOnLBs(targetNonce, applyRequestedAtMs);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.applyWatchdogAllLb"));
    } finally {
      setBusy(false);
    }
  };

  const onStreamMonitorLoadProfile = () => {
    const selected = streamMonitorProfiles.find((x) => String(x.id || "").trim() === String(streamMonitorProfileID || "").trim());
    if (!selected) {
      setError(t("tools.errors.selectStreamMonitorProfile"));
      return;
    }
    applyStreamMonitorProfileToEditor(selected);
  };

  const onStreamMonitorSaveProfile = async () => {
    const name = String(streamMonitorProfileName || "").trim();
    if (!name) {
      setError(t("tools.errors.streamMonitorProfileNameRequired"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ profile?: StreamMonitorProfile }>(
        "/api/admin/tools/stream-monitor/profiles",
        {
          id: String(streamMonitorProfileID || "").trim(),
          name,
          description: String(streamMonitorProfileDescription || "").trim(),
          settings: watchdogSettings
        }
      );
      const savedID = String(resp.profile?.id || "").trim();
      await loadStreamMonitorProfiles();
      if (savedID) {
        setStreamMonitorProfileID(savedID);
      }
      appendWatchdogApplyLog(`Stream monitor profile saved: ${name}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.saveStreamMonitorProfile"));
    } finally {
      setBusy(false);
    }
  };

  const onStreamMonitorApplyProfileToLB = async () => {
    const selectedProfile = String(streamMonitorProfileID || "").trim();
    if (!selectedProfile) {
      setError(t("tools.errors.selectStreamMonitorProfile"));
      return;
    }
    const selectedLB = String(streamMonitorTargetLBID || "").trim();
    const numericLBID = Number(selectedLB.replace("lb:", ""));
    if (!Number.isFinite(numericLBID) || numericLBID <= 0) {
      setError(t("tools.errors.selectLbForStreamMonitorProfile"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const applyRequestedAtMs = Date.now();
      const resp = await apiPost<{ status?: string; apply_nonce?: number }>(
        "/api/admin/tools/stream-monitor/profiles/apply-lb",
        {
          lb_id: numericLBID,
          profile_id: selectedProfile
        }
      );
      const targetNonce = Number(resp.apply_nonce ?? 0);
      appendWatchdogApplyLog(`Applied profile ${selectedProfile} to LB ${selectedLB}. nonce=${targetNonce || 0}`);
      if (targetNonce > 0) {
        await monitorWatchdogApplyOnLBs(targetNonce, applyRequestedAtMs, selectedLB);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.applyStreamMonitorProfileToLb"));
    } finally {
      setBusy(false);
    }
  };

  const onEPGPreviewMatches = async () => {
    if (epgMatchSourceID === "" || !epgMatchBouquetID) {
      setError(t("tools.errors.selectSourceAndBouquet"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ items: EPGMatchPreviewItem[]; all_channels: EPGMatchCandidate[] }>("/api/admin/tools/epg/match/preview", {
        source_id: Number(epgMatchSourceID),
        bouquet_id: epgMatchBouquetID,
        include_unmapped_only: epgLoadUnmappedOnly
      });
      const rows = Array.isArray(resp.items) ? resp.items : [];
      setEPGAllChannels(Array.isArray(resp.all_channels) ? resp.all_channels : []);
      setEPGMatchRows(
        rows.map((x) => ({
          ...x,
          manual_epg_id: x.suggested_epg_id || x.current_epg_id || "",
          manual_query: "",
          // Keep saved mappings visibly selected after refresh so the UI
          // does not look like apply was ignored.
          selected: Boolean(String(x.current_epg_id || "").trim()) || Boolean(x.selected)
        }))
      );
      setEPGManualSearchByStream({});
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.generateEpgMatches"));
    } finally {
      setBusy(false);
    }
  };

  const onEPGApplyMatches = async () => {
    const selected = epgMatchRows.filter((x) => x.selected && (x.manual_epg_id || "").trim());
    if (selected.length <= 0) {
      setError(t("tools.errors.noSelectedRows"));
      return;
    }
    if (!(await showConfirmDialog(t("tools.epg.confirm.applyIdsForStreams", { count: selected.length })))) return;
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/epg/match/apply", {
        source_id: Number(epgMatchSourceID),
        items: selected.map((x) => ({
          stream_id: x.stream_id,
          epg_id: (x.manual_epg_id || "").trim(),
          selected: true
        }))
      });
      await loadEPGBootstrap();
      await onEPGPreviewMatches();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.applyEpgMatches"));
    } finally {
      setBusy(false);
    }
  };

  const runEPGManualSearch = (row: EPGMatchPreviewItem, rawQuery: string) => {
    const rowID = String(row.stream_id);
    const query = String(rawQuery || "").trim();
    if (query.length < 2) {
      setEPGManualSearchByStream((old) => ({
        ...old,
        [rowID]: {
          ...(old[rowID] || { enabled: true, query: "" }),
          enabled: true,
          query,
          busy: false,
          items: [],
          error: ""
        }
      }));
      return;
    }
    const ranked = epgAllChannels
      .map((cand) => ({ cand, score: scoreEPGManualCandidate(cand, query) }))
      .filter((item) => item.score > 0)
      .sort((a, b) => b.score - a.score)
      .slice(0, 60)
      .map((item) => item.cand);
    setEPGManualSearchByStream((old) => ({
      ...old,
      [rowID]: {
        ...(old[rowID] || { enabled: true, query }),
        enabled: true,
        query,
        busy: false,
        items: ranked,
        error: ""
      }
    }));
  };

  const queueEPGManualSearch = (row: EPGMatchPreviewItem, query: string) => {
    const rowID = String(row.stream_id);
    const oldTimer = epgManualSearchTimersRef.current[rowID];
    if (oldTimer) window.clearTimeout(oldTimer);
    setEPGManualSearchByStream((old) => ({
      ...old,
      [rowID]: {
        ...(old[rowID] || { enabled: true, items: [] }),
        enabled: true,
        busy: query.trim().length >= 2,
        query,
        items: query.trim().length < 2 ? [] : old[rowID]?.items || [],
        error: ""
      }
    }));
    epgManualSearchTimersRef.current[rowID] = window.setTimeout(() => {
      runEPGManualSearch(row, query);
    }, 220);
  };

  const toggleEPGManualSearch = (streamID: number, enabled: boolean) => {
    const rowID = String(streamID);
    setEPGManualSearchByStream((old) => ({
      ...old,
      [rowID]: {
        ...(old[rowID] || { query: "", items: [] }),
        enabled,
        busy: false,
        error: enabled ? old[rowID]?.error || "" : "",
        query: enabled ? old[rowID]?.query || "" : "",
        items: enabled ? old[rowID]?.items || [] : []
      }
    }));
  };

  const selectEPGManualCandidate = (streamID: number, cand: EPGMatchCandidate) => {
    const rowID = String(streamID);
    const tvgID = String(cand.tvg_id || "").trim();
    if (!tvgID) return;
    setEPGMatchRows((old) =>
      old.map((x) => {
        if (x.stream_id !== streamID) return x;
        const exists = (x.alternatives || []).some((alt) => String(alt.tvg_id || "").trim() === tvgID);
        return {
          ...x,
          manual_epg_id: tvgID,
          alternatives: exists ? x.alternatives : [...(x.alternatives || []), cand]
        };
      })
    );
    setEPGManualSearchByStream((old) => ({
      ...old,
      [rowID]: {
        ...(old[rowID] || { query: "", items: [] }),
        enabled: false,
        busy: false,
        error: ""
      }
    }));
  };

  const onEPGRowEPGIDSelect = (row: EPGMatchPreviewItem, value: string) => {
    if (value === "__manual__") {
      toggleEPGManualSearch(row.stream_id, true);
      return;
    }
    setEPGMatchRows((old) => old.map((x) => (x.stream_id === row.stream_id ? { ...x, manual_epg_id: value } : x)));
    toggleEPGManualSearch(row.stream_id, false);
  };

  const onBulkToggleOne = (id: number, selected: boolean) => {
    setBulkSelectedIDs((prev) => {
      if (selected) return prev.includes(id) ? prev : [...prev, id];
      return prev.filter((x) => x !== id);
    });
  };

  const onBulkSelectVisible = (selected: boolean) => {
    const visibleIDs = filteredBulkStreams.map((x) => x.id);
    setBulkSelectedIDs((prev) => {
      if (selected) {
        const next = new Set<number>([...prev, ...visibleIDs]);
        return Array.from(next);
      }
      const removeSet = new Set<number>(visibleIDs);
      return prev.filter((id) => !removeSet.has(id));
    });
  };

  const persistBulkOrder = async (orderedRows: BulkStreamItem[]) => {
    await apiPost("/api/admin/streams/reorder", {
      stream_ids: orderedRows.map((row) => row.id)
    });
  };

  const onBulkDropOnRow = async (targetStreamID: number) => {
    if (!canReorderBulkStreams || bulkDragStreamID == null || bulkDragStreamID === targetStreamID) {
      setBulkDragStreamID(null);
      return;
    }
    const current = [...bulkStreams];
    const fromIndex = current.findIndex((row) => row.id === bulkDragStreamID);
    const toIndex = current.findIndex((row) => row.id === targetStreamID);
    if (fromIndex < 0 || toIndex < 0) {
      setBulkDragStreamID(null);
      return;
    }
    const next = [...current];
    const [moved] = next.splice(fromIndex, 1);
    next.splice(toIndex, 0, moved);
    setBulkStreams(next);
    setBulkDragStreamID(null);
    try {
      await persistBulkOrder(next);
    } catch (err) {
      setBulkStreams(current);
      setError(err instanceof Error ? err.message : t("tools.errors.applyBulkUpdate"));
    }
  };

  const onBulkApply = async () => {
    if (bulkSelectedIDs.length <= 0) {
      setError(t("tools.errors.selectAtLeastOneStream"));
      return;
    }
    if (bulkFFmpegMode === "specific" && !bulkFFmpegProfileID.trim()) {
      setError(t("tools.errors.selectFfmpegProfileForSpecificMode"));
      return;
    }
    if (bulkSourceCloneMode === "cascade" && !bulkTargetLBID) {
      setError(t("tools.errors.selectTargetLbForCascade"));
      return;
    }
    const effectiveOnDemandIdleTimeoutMode: "nochange" | "default" | "specific" =
      bulkOnDemandIdleTimeoutMode === "nochange" && bulkOnDemandIdleTimeoutTouched ? "specific" : bulkOnDemandIdleTimeoutMode;
    const effectiveProbeTimeoutMode: "nochange" | "default" | "specific" =
      bulkProbeTimeoutMode === "nochange" && bulkProbeTimeoutTouched ? "specific" : bulkProbeTimeoutMode;
    const effectiveReadTimeoutMode: "nochange" | "default" | "specific" =
      bulkReadTimeoutMode === "nochange" && bulkReadTimeoutTouched ? "specific" : bulkReadTimeoutMode;
    if (effectiveOnDemandIdleTimeoutMode === "specific" && (!Number.isFinite(bulkOnDemandIdleTimeoutSec) || bulkOnDemandIdleTimeoutSec <= 0)) {
      setError(t("tools.errors.invalidOnDemandIdleTimeout"));
      return;
    }
    if (effectiveProbeTimeoutMode === "specific" && (!Number.isFinite(bulkProbeTimeoutSec) || bulkProbeTimeoutSec <= 0)) {
      setError(t("tools.errors.invalidProbeTimeout"));
      return;
    }
    if (effectiveReadTimeoutMode === "specific" && (!Number.isFinite(bulkReadTimeoutSec) || bulkReadTimeoutSec <= 0)) {
      setError(t("tools.errors.invalidReadTimeout"));
      return;
    }
    if (bulkScheduledRestartMode === "enable" && !String(bulkScheduledRestartTime || "").trim()) {
      setError(t("tools.errors.invalidScheduledRestartTime"));
      return;
    }
    const effectiveSourceCloneMode: Exclude<BulkSourceCloneMode, "cascade"> =
      bulkSourceCloneMode === "cascade" ? "replace_primary_lb_template" : bulkSourceCloneMode;
    const effectiveTargetLBRole: "primary" | "backup" = bulkSourceCloneMode === "cascade" ? "backup" : bulkTargetLBRole;
    const effectiveSourceTemplateType: "http" | "https" | "udp" | "rtmp" | "rtp" | "ts" =
      bulkSourceCloneMode === "cascade" ? "https" : bulkSourceTemplateType;
    const effectiveSourceTemplateURL =
      effectiveSourceCloneMode === "append_primary_lb_template" || effectiveSourceCloneMode === "replace_primary_lb_template"
        ? String(bulkSourceTemplateURL || "").trim() || defaultPrimaryLBSourceTemplate
        : String(bulkSourceTemplateURL || "").trim();
    if (effectiveSourceCloneMode !== "nochange" && !effectiveSourceTemplateURL.includes("{stream_id}")) {
      setError(t("tools.errors.sourceTemplateMustIncludeStreamId"));
      return;
    }
    if (
      bulkFFmpegMode === "nochange" &&
      bulkDeliveryMode === "nochange" &&
      bulkOnDemandMode === "nochange" &&
      effectiveOnDemandIdleTimeoutMode === "nochange" &&
      effectiveProbeTimeoutMode === "nochange" &&
      effectiveReadTimeoutMode === "nochange" &&
      bulkUseCacheMode === "nochange" &&
      bulkRestartOnFailMode === "nochange" &&
      bulkScheduledRestartMode === "nochange" &&
      !bulkReplaceFind &&
      effectiveSourceCloneMode === "nochange" &&
      !bulkTargetLBID
    ) {
      setError(t("tools.errors.configureBulkMode"));
      return;
    }
    if (!(await showConfirmDialog(t("tools.bulk.confirm.applyUpdate", { count: bulkSelectedIDs.length })))) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{
        matched: number;
        deleted: number;
        updated_settings: number;
        updated_sources: number;
        updated_nodes: number;
        errors: Array<{ stream_id: number; error: string }>;
      }>("/api/admin/streams/bulk", {
        action: "update",
        stream_ids: bulkSelectedIDs,
        ffmpeg_profile_mode: bulkFFmpegMode,
        ffmpeg_profile_id: bulkFFmpegMode === "specific" ? bulkFFmpegProfileID : "",
        delivery_mode: bulkDeliveryMode,
        on_demand_mode: bulkOnDemandMode,
        on_demand_idle_timeout_mode: effectiveOnDemandIdleTimeoutMode,
        on_demand_idle_timeout_sec: effectiveOnDemandIdleTimeoutMode === "specific" ? bulkOnDemandIdleTimeoutSec : 0,
        probe_timeout_mode: effectiveProbeTimeoutMode,
        probe_timeout_sec: effectiveProbeTimeoutMode === "specific" ? bulkProbeTimeoutSec : 0,
        read_timeout_mode: effectiveReadTimeoutMode,
        read_timeout_sec: effectiveReadTimeoutMode === "specific" ? bulkReadTimeoutSec : 0,
        use_cache_mode: bulkUseCacheMode,
        restart_on_fail_mode: bulkRestartOnFailMode,
        scheduled_restart_mode: bulkScheduledRestartMode,
        scheduled_restart_time: String(bulkScheduledRestartTime || "").trim(),
        scheduled_restart_days: bulkScheduledRestartMode === "enable" ? bulkScheduledRestartDays : [],
        source_replace_find: bulkReplaceFind,
        source_replace_with: bulkReplaceWith,
        target_lb_id: bulkTargetLBID || 0,
        target_lb_role: effectiveTargetLBRole,
        source_clone_mode: effectiveSourceCloneMode,
        source_template_url: effectiveSourceTemplateURL,
        source_template_type: effectiveSourceTemplateType
      });
      setBulkResult(resp);
      await loadBulkStreams();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.applyBulkUpdate"));
    } finally {
      setBusy(false);
    }
  };

  const onBulkDeleteSourcesByDNS = async () => {
    if (bulkSelectedIDs.length <= 0) {
      setError(t("tools.errors.selectAtLeastOneStream"));
      return;
    }
    const dns = String(bulkReplaceFind || "").trim();
    if (!dns) {
      setError(t("tools.errors.bulkSourceDnsRequired"));
      return;
    }
    if (!(await showConfirmDialog(t("tools.bulk.confirm.deleteSourcesByDns", { count: bulkSelectedIDs.length, dns })))) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{
        matched: number;
        deleted: number;
        updated_settings: number;
        updated_sources: number;
        updated_nodes: number;
        errors: Array<{ stream_id: number; error: string }>;
      }>("/api/admin/streams/bulk", {
        action: "update",
        stream_ids: bulkSelectedIDs,
        source_delete_dns: dns
      });
      setBulkResult(resp);
      await loadBulkStreams();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.applyBulkUpdate"));
    } finally {
      setBusy(false);
    }
  };

  const onBulkStripIndexM3U8 = async () => {
    if (bulkSelectedIDs.length <= 0) {
      setError(t("tools.errors.selectAtLeastOneStream"));
      return;
    }
    if (!(await showConfirmDialog(t("tools.bulk.confirm.stripIndexM3u8", { count: bulkSelectedIDs.length })))) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{
        matched: number;
        deleted: number;
        updated_settings: number;
        updated_sources: number;
        updated_nodes: number;
        errors: Array<{ stream_id: number; error: string }>;
      }>("/api/admin/streams/bulk", {
        action: "update",
        stream_ids: bulkSelectedIDs,
        source_strip_index_m3u8: true
      });
      setBulkResult(resp);
      await loadBulkStreams();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.applyBulkUpdate"));
    } finally {
      setBusy(false);
    }
  };

  const toggleBulkScheduledRestartDay = (dayID: string) => {
    setBulkScheduledRestartDays((prev) => {
      if (prev.includes(dayID)) {
        return prev.filter((item) => item !== dayID);
      }
      return [...prev, dayID];
    });
  };

  const onBulkDelete = async () => {
    if (bulkSelectedIDs.length <= 0) {
      setError(t("tools.errors.selectAtLeastOneStream"));
      return;
    }
    if (!(await showConfirmDialog(t("tools.bulk.confirm.deleteSelected", { count: bulkSelectedIDs.length })))) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{
        matched: number;
        deleted: number;
        updated_settings: number;
        updated_sources: number;
        updated_nodes: number;
        errors: Array<{ stream_id: number; error: string }>;
      }>("/api/admin/streams/bulk", {
        action: "delete",
        stream_ids: bulkSelectedIDs
      });
      setBulkResult(resp);
      setBulkSelectedIDs([]);
      await loadBulkStreams();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.deleteSelectedStreams"));
    } finally {
      setBusy(false);
    }
  };

  const estimateBulkOrphanDeletes = (streamIDs: number[], sourceLBID: number, destinationLBID: number) => {
    if (sourceLBID <= 0) return 0;
    let count = 0;
    for (const streamID of streamIDs) {
      const row = bulkStreams.find((item) => item.id === streamID);
      if (!row) continue;
      const enabledLBs = new Set<number>();
      for (const node of row.stream_nodes ?? []) {
        const nodeID = Number(node.node_id || 0);
        if (nodeID > 0 && node.is_enabled) enabledLBs.add(nodeID);
      }
      if (!enabledLBs.has(sourceLBID)) continue;
      enabledLBs.delete(sourceLBID);
      if (destinationLBID > 0) enabledLBs.add(destinationLBID);
      if (enabledLBs.size <= 0) count += 1;
    }
    return count;
  };

  const onBulkReassignLB = async () => {
    if (bulkSelectedIDs.length <= 0) {
      setError(t("tools.errors.selectAtLeastOneStream"));
      return;
    }
    const sourceLBID = Number(bulkMoveSourceLBID || 0);
    if (sourceLBID <= 0) {
      setError(t("tools.errors.selectSourceLb"));
      return;
    }
    const destinationLBID = Number(bulkMoveDestinationLBID || 0);
    if (destinationLBID > 0 && destinationLBID === sourceLBID) {
      setError(t("tools.errors.sourceAndDestinationLbDifferent"));
      return;
    }
    const orphanDeletes = estimateBulkOrphanDeletes(bulkSelectedIDs, sourceLBID, destinationLBID);
    const actionLabel = destinationLBID > 0 ? t("tools.bulk.labels.move") : t("tools.bulk.labels.remove");
    const warning =
      orphanDeletes > 0
        ? `\n\n${t("tools.bulk.warnings.orphanDelete", { count: orphanDeletes })}`
        : "";
    if (!(await showConfirmDialog(t("tools.bulk.confirm.confirmActionWithCount", { action: actionLabel, count: bulkSelectedIDs.length }) + warning))) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{
        matched: number;
        deleted: number;
        deleted_orphaned?: number;
        updated_settings: number;
        updated_sources: number;
        updated_nodes: number;
        errors: Array<{ stream_id: number; error: string }>;
      }>("/api/admin/streams/bulk", {
        action: "lb_reassign",
        stream_ids: bulkSelectedIDs,
        source_lb_id: sourceLBID,
        destination_lb_id: destinationLBID,
        destination_lb_role: bulkMoveDestinationRole
      });
      setBulkResult(resp);
      await loadBulkStreams();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.reassignDeliveryLbBulk"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title={t("tools.title")} />
      <FilterBar>
        <button className={`btn ${activeTab === "geoip" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("geoip")}>
          {t("tools.tabs.geoip")}
        </button>
        <button className={`btn ${activeTab === "tmdb" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("tmdb")}>
          {t("tools.tabs.tmdb")}
        </button>
        <button className={`btn ${activeTab === "ffmpeg" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("ffmpeg")}>
          {t("tools.tabs.ffmpeg")}
        </button>
        <button className={`btn ${activeTab === "stream_tools" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("stream_tools")}>
          {t("tools.tabs.streamTools")}
        </button>
        <button className={`btn ${activeTab === "arrange_streams" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("arrange_streams")}>
          {t("tools.tabs.arrangeStreams")}
        </button>
        <button className={`btn ${activeTab === "bulk_streams" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("bulk_streams")}>
          {t("tools.tabs.bulkStreams")}
        </button>
        <button className={`btn ${activeTab === "epg" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("epg")}>
          {t("tools.tabs.epg")}
        </button>
        <button className={`btn ${activeTab === "info_channel" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("info_channel")}>
          {t("tools.tabs.infoChannel")}
        </button>
        <button className={`btn ${activeTab === "stream_monitor" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("stream_monitor")}>
          {t("tools.tabs.watchdog")}
        </button>
        <button className={`btn ${activeTab === "news" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("news")}>
          {t("tools.tabs.news")}
        </button>
        <button className={`btn ${activeTab === "backup" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("backup")}>
          {t("tools.tabs.backup")}
        </button>
        <button className={`btn ${activeTab === "import_db" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("import_db")}>
          {t("tools.tabs.importDb")}
        </button>
      </FilterBar>

      {activeTab === "geoip" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("tools.geoip.title")}</h3>
          <p className="page-note">
            {t("tools.geoip.description")}
          </p>
          {error ? <p className="error-text">{error}</p> : null}

          <div className="inline-form">
            <label className="field">
              <span>{t("tools.geoip.fields.accountId")}</span>
              <input value={username} onChange={(e) => setUsername(e.target.value)} placeholder={t("tools.geoip.placeholders.accountId")} autoComplete="off" />
            </label>
            <label className="field">
              <span>{t("tools.geoip.fields.licenseKey")}</span>
              <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder={t("tools.geoip.placeholders.licenseKey")} autoComplete="new-password" />
            </label>
            <button
              className="btn btn-primary"
              onClick={() => void onProbe()}
              disabled={busy || (!canReuseStoredCredentials(username.trim(), password.trim()) && !(username.trim() && password.trim()))}
            >
              {busy ? t("tools.geoip.actions.checking") : t("tools.geoip.actions.loginListDatabases")}
            </button>
            <button className="btn btn-secondary" onClick={() => void onSaveCredentials()} disabled={busy || !username.trim() || !password.trim()}>
              {t("tools.geoip.actions.saveCredentials")}
            </button>
            <button className="btn btn-danger" onClick={() => void onDeleteCredentials()} disabled={busy || !hasStoredCredentials}>
              {t("tools.geoip.actions.deleteCredentials")}
            </button>
          </div>

          <div className="inline-actions" style={{ marginTop: 10 }}>
            <span className="page-note">{t("tools.geoip.status.storedCredentials", { value: hasStoredCredentials ? t("common.yes") : t("common.no") })}</span>
            {autoLastRun ? <span className="page-note">{t("tools.geoip.status.lastAutoUpdate", { value: autoLastRun })}</span> : null}
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead>
                <tr>
                  <th colSpan={3}>{t("tools.geoip.tables.existingMmdb.title")}</th>
                </tr>
                <tr>
                  <th>{t("tools.geoip.tables.existingMmdb.file")}</th>
                  <th>{t("tools.geoip.tables.existingMmdb.size")}</th>
                  <th>{t("tools.geoip.tables.existingMmdb.downloadedAt")}</th>
                </tr>
              </thead>
              <tbody>
                {installedFiles.length ? (
                  installedFiles.map((f) => (
                    <tr key={`installed-${f.name}`}>
                      <td>{f.name}</td>
                      <td>{formatSizeMB(f.size_bytes)}</td>
                      <td>{formatDayHourMinute(f.modified_at)}</td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={3} className="muted-row">
                      {t("tools.geoip.empty.noMmdbFiles")}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>

          {payload ? (
            <>
              <div className="card" style={{ marginTop: 12 }}>
                <h4 style={{ marginTop: 0 }}>{t("tools.geoip.sections.mmdbSelection")}</h4>
                {selectableMMDBRows.length ? (
                  <div className="inline-form">
                    {selectableMMDBRows.map((row) => (
                      <label key={`sel-${row.id}`} className="field" style={{ minWidth: 260 }}>
                        <span className="checkbox-row">
                          <input type="checkbox" checked={selectedEditionIDs.includes(row.id)} onChange={() => toggleEdition(row.id)} />
                          <span>{row.filename || `${row.id}.mmdb`}</span>
                          <small style={{ marginLeft: 8, opacity: 0.8 }}>{row.available ? t("tools.geoip.labels.ok") : `HTTP ${row.http_status || "-"}`}</small>
                        </span>
                        {row.error ? <small className="page-note">{row.error}</small> : null}
                      </label>
                    ))}
                  </div>
                ) : null}
                {!mmdbAvailableRows.length ? (
                  <p className="page-note" style={{ marginTop: 8 }}>
                    {t("tools.geoip.empty.noDownloadableEntries")}
                  </p>
                ) : null}
                <div className="inline-actions" style={{ marginTop: 10 }}>
                  <label className="field">
                    <span className="checkbox-row">
                      <input type="checkbox" checked={forceDownload} onChange={(e) => setForceDownload(e.target.checked)} />
                      {t("tools.geoip.labels.forceOverrideDownload")}
                    </span>
                  </label>
                  <button className="btn btn-primary" onClick={() => void onDownloadNow()} disabled={busy || selectedEditionIDs.length === 0 || (!hasStoredCredentials && (!username.trim() || !password.trim()))}>
                    {busy ? t("tools.geoip.actions.downloading") : t("tools.geoip.actions.downloadNow")}
                  </button>
                </div>
                {downloadResult?.results?.length ? (
                  <div className="table-wrap" style={{ marginTop: 10 }}>
                    <table className="table">
                      <thead>
                        <tr>
                          <th>{t("tools.geoip.tables.downloadResult.edition")}</th>
                          <th>{t("tools.geoip.tables.downloadResult.file")}</th>
                          <th>{t("tools.geoip.tables.downloadResult.status")}</th>
                          <th>{t("tools.geoip.tables.downloadResult.path")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {downloadResult.results.map((row) => (
                          <tr key={`dl-${row.edition_id}`}>
                            <td>{row.edition_id}</td>
                            <td>{row.filename || "-"}</td>
                            <td>{row.status}</td>
                            <td>
                              <code>{row.path || row.error || "-"}</code>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ) : null}
              </div>

              <div className="card" style={{ marginTop: 12 }}>
                <h4 style={{ marginTop: 0 }}>{t("tools.geoip.sections.autoUpdateSchedule")}</h4>
                <div className="inline-form">
                  <label className="field">
                    <span className="checkbox-row">
                      <input type="checkbox" checked={autoEnabled} onChange={(e) => setAutoEnabled(e.target.checked)} />
                      {t("tools.geoip.labels.enableRegularUpdates")}
                    </span>
                  </label>
                  <label className="field">
                    <span>{t("tools.geoip.fields.runHour")}</span>
                    <input
                      type="number"
                      min={0}
                      max={23}
                      value={runHour}
                      onChange={(e) => setRunHour(Math.min(23, Math.max(0, Number(e.target.value || 0))))}
                      style={{ width: 120 }}
                    />
                  </label>
                  <button className="btn btn-secondary" onClick={() => void onSaveAutoUpdate()} disabled={busy || selectedEditionIDs.length === 0}>
                    {t("tools.geoip.actions.saveAutoUpdate")}
                  </button>
                </div>
              </div>

              <div className="table-wrap" style={{ marginTop: 12 }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th colSpan={6}>{t("tools.geoip.tables.geolite.title")}</th>
                    </tr>
                    <tr>
                      <th>{t("tools.geoip.tables.common.edition")}</th>
                      <th>{t("tools.geoip.tables.common.file")}</th>
                      <th>{t("tools.geoip.tables.common.format")}</th>
                      <th>{t("tools.geoip.tables.common.available")}</th>
                      <th>{t("tools.geoip.tables.common.http")}</th>
                      <th>{t("tools.geoip.tables.common.url")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {grouped.geolite.length ? (
                      grouped.geolite.map((row) => (
                        <tr key={`g-${row.id}`}>
                          <td>{row.id}</td>
                          <td>{row.filename || "-"}</td>
                          <td>{row.format}</td>
                          <td>{row.available ? t("common.yes") : t("common.no")}</td>
                          <td>{row.http_status || "-"}</td>
                          <td>
                            <code>{row.url}</code>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={6} className="muted-row">
                          {t("tools.geoip.empty.noGeoliteEntries")}
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>

              <div className="table-wrap" style={{ marginTop: 12 }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th colSpan={6}>{t("tools.geoip.tables.geoip2.title")}</th>
                    </tr>
                    <tr>
                      <th>{t("tools.geoip.tables.common.edition")}</th>
                      <th>{t("tools.geoip.tables.common.file")}</th>
                      <th>{t("tools.geoip.tables.common.format")}</th>
                      <th>{t("tools.geoip.tables.common.available")}</th>
                      <th>{t("tools.geoip.tables.common.http")}</th>
                      <th>{t("tools.geoip.tables.common.url")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {grouped.geoip2.length ? (
                      grouped.geoip2.map((row) => (
                        <tr key={`p-${row.id}`}>
                          <td>{row.id}</td>
                          <td>{row.filename || "-"}</td>
                          <td>{row.format}</td>
                          <td>{row.available ? t("common.yes") : t("common.no")}</td>
                          <td>{row.http_status || "-"}</td>
                          <td>
                            <code>{row.url}</code>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={6} className="muted-row">
                          {t("tools.geoip.empty.noGeoip2Entries")}
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>

              <p className="page-note" style={{ marginTop: 12 }}>
                {t("tools.geoip.docs.label")}{" "}
                <a href={payload.docs?.updating ?? "https://www.maxmind.com/en/license_key_login"} target="_blank" rel="noreferrer">
                  {t("tools.geoip.docs.updatingGuide")}
                </a>{" "}
                |{" "}
                <a
                  href={payload.docs?.["download-guide"] ?? "https://support.maxmind.com/hc/en-us/articles/4408216129947-Download-and-Update-Databases"}
                  target="_blank"
                  rel="noreferrer"
                >
                  {t("tools.geoip.docs.downloadGuide")}
                </a>
              </p>
            </>
          ) : null}
        </section>
      ) : null}
      {activeTab === "stream_tools" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("tools.streamTools.title")}</h3>
          {error ? <p className="error-text">{error}</p> : null}
          <div className="inline-form">
            <label className="field" style={{ minWidth: 240 }}>
              <span>{t("tools.streamTools.fields.bouquetTarget")}</span>
              <select value={streamToolsBouquetID} onChange={(e) => setStreamToolsBouquetID(Number(e.target.value) || "")}>
                <option value="">{t("tools.streamTools.placeholders.selectBouquet")}</option>
                {streamToolsBouquets.map((bq) => (
                  <option key={`st-bq-top-${bq.id}`} value={bq.id}>
                    {bq.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 360 }}>
              <span>{t("tools.streamTools.fields.m3uUrl")}</span>
              <input value={streamToolsM3UURL} onChange={(e) => { setStreamToolsM3UURL(e.target.value); if (e.target.value.trim()) setStreamToolsM3UText(""); }} placeholder={t("tools.streamTools.placeholders.m3uUrl")} />
            </label>
            <label className="field" style={{ minWidth: 300 }}>
              <span>{t("tools.streamTools.fields.uploadM3u")}</span>
              <input type="file" accept=".m3u,.m3u8,text/plain" onChange={(e) => void onStreamToolsPickFile(e.target.files?.[0] ?? null)} />
            </label>
            <button className="btn btn-primary" onClick={() => void onStreamToolsPreview()} disabled={busy || !streamToolsBouquetID || (!streamToolsM3UURL.trim() && !streamToolsM3UText.trim())}>
              Preview
            </button>
            <small className="page-note">{t("tools.streamTools.notes.previewSmartMatch")}</small>
          </div>

          <div className="inline-form" style={{ marginTop: 10 }}>
            <input placeholder={t("tools.streamTools.placeholders.searchPreview")} value={streamToolsSearch} onChange={(e) => setStreamToolsSearch(e.target.value)} />
            <button className="btn btn-secondary" onClick={() => onStreamToolsToggleAll(true)} disabled={busy || streamToolsItems.length <= 0}>{t("common.selectAll")}</button>
            <button className="btn btn-secondary" onClick={onStreamToolsSelectMatchedOnly} disabled={busy || streamToolsItems.length <= 0}>{t("tools.streamTools.actions.selectMatchedOnly")}</button>
            <button className="btn btn-secondary" onClick={() => onStreamToolsToggleAll(false)} disabled={busy || streamToolsItems.length <= 0}>{t("common.unselectAll")}</button>
          </div>

          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead>
                <tr><th>{t("tools.streamTools.columns.select")}</th><th>{t("tools.streamTools.columns.name")}</th><th>{t("tools.streamTools.columns.sourceUrl")}</th><th>{t("tools.streamTools.columns.group")}</th><th>{t("tools.streamTools.columns.epg")}</th><th>{t("tools.streamTools.columns.smartMatch")}</th><th>{t("tools.streamTools.columns.mode")}</th><th>{t("tools.streamTools.columns.targetStream")}</th></tr>
              </thead>
              <tbody>
                {filteredStreamToolsItems.map((row) => (
                  <tr key={`preview-${row.id}`}>
                    <td>
                      <input type="checkbox" checked={Boolean(row.selected)} onChange={(e) => onStreamToolsToggleOne(row.id, e.target.checked)} />
                    </td>
                    <td>{row.name || "-"}</td>
                    <td><code>{row.source_url}</code></td>
                    <td>{row.group_title || "-"}</td>
                    <td>{row.epg_id || "-"}</td>
                    <td>{row.matched_stream_name ? `${row.matched_stream_name} (${row.match_score || 0}%)` : "-"}</td>
                    <td>
                      <select
                        value={row.import_mode || (row.matched_stream_id ? "matched" : "new")}
                        onChange={(e) =>
                          setStreamToolsItems((old) =>
                            old.map((x) =>
                              x.id === row.id ? { ...x, import_mode: e.target.value as "matched" | "new" } : x
                            )
                          )
                        }
                      >
                        <option value="new">{t("tools.streamTools.mode.createNew")}</option>
                        <option value="matched">{t("tools.streamTools.mode.useExisting")}</option>
                      </select>
                    </td>
                    <td>
                      <StreamTargetPicker
                        disabled={(row.import_mode || (row.matched_stream_id ? "matched" : "new")) !== "matched"}
                        selectedId={Number(row.target_stream_id || row.matched_stream_id || 0)}
                        options={streamToolsTargetOptions}
                        showBouquet={showBouquetInTargetLabel}
                        placeholder={t("tools.streamTools.placeholders.selectStream")}
                        emptyLabel={t("tools.streamTools.empty.noStreamMatch")}
                        onSelect={(id) =>
                          setStreamToolsItems((old) =>
                            old.map((x) => (x.id === row.id ? { ...x, target_stream_id: id, import_mode: "matched" } : x))
                          )
                        }
                      />
                    </td>
                  </tr>
                ))}
                {filteredStreamToolsItems.length <= 0 ? (
                  <tr><td colSpan={8} className="muted-row">{t("tools.streamTools.empty.noPreviewRows")}</td></tr>
                ) : null}
              </tbody>
            </table>
          </div>

          <h4 style={{ marginTop: 14 }}>{t("tools.streamTools.sections.importOptions")}</h4>
          <div className="inline-form">
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.streamTools.fields.orNewBouquet")}</span>
              <input value={streamToolsNewBouquet} onChange={(e) => setStreamToolsNewBouquet(e.target.value)} placeholder={t("tools.streamTools.placeholders.createBouquetName")} />
            </label>
            <label className="field">
              <span>{t("tools.streamTools.fields.streamType")}</span>
              <select value={streamToolsType} onChange={(e) => setStreamToolsType(e.target.value as "live" | "radio" | "direct_source" | "ts_source")}>
                <option value="live">{t("tools.streamTools.values.live")}</option>
                <option value="radio">{t("tools.streamTools.values.radio")}</option>
                <option value="direct_source">{t("tools.streamTools.values.directSource")}</option>
                <option value="ts_source">{t("tools.streamTools.values.tsSource")}</option>
              </select>
            </label>
            <label className="field">
              <span>{t("tools.streamTools.fields.mode")}</span>
              <select value={streamToolsMode} onChange={(e) => setStreamToolsMode(e.target.value as "online" | "on_demand" | "direct_source")}>
                <option value="online">{t("tools.streamTools.values.online")}</option>
                <option value="on_demand">{t("tools.streamTools.values.onDemand")}</option>
                <option value="direct_source">{t("tools.streamTools.values.directSource")}</option>
              </select>
            </label>
            <label className="field">
              <span>{t("tools.streamTools.fields.status")}</span>
              <select value={streamToolsStatus} onChange={(e) => setStreamToolsStatus(e.target.value)}>
                <option value="active">{t("common.active")}</option>
                <option value="disabled">{t("common.disabled")}</option>
              </select>
            </label>
          </div>
          <div className="inline-form" style={{ marginTop: 8, alignItems: "flex-start" }}>
            <label className="field" style={{ minWidth: 240 }}>
              <span>{t("tools.streamTools.fields.targetLbImport")}</span>
              <select value={streamToolsTargetLBID} onChange={(e) => setStreamToolsTargetLBID(Number(e.target.value) || "")} disabled={streamToolsMode === "direct_source"}>
                <option value="">{t("tools.streamTools.placeholders.selectLb")}</option>
                {lbNodes.map((n) => (
                  <option key={`st-import-lb-${n.id}`} value={String(n.id).replace("lb:", "")}>
                    {n.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 260 }}>
              <span>{t("tools.bulk.fields.ffmpegProfileMode")}</span>
              <select value={streamToolsFFmpegMode} onChange={(e) => setStreamToolsFFmpegMode(e.target.value as "nochange" | "global" | "specific")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="global">{t("tools.bulk.options.useGlobalProfile")}</option>
                <option value="specific">{t("tools.bulk.options.setSpecificProfile")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 260 }}>
              <span>{t("tools.bulk.fields.specificProfile")}</span>
              <select value={streamToolsFFmpegProfileID} onChange={(e) => setStreamToolsFFmpegProfileID(e.target.value)} disabled={streamToolsFFmpegMode !== "specific"}>
                <option value="">{t("tools.bulk.placeholders.selectProfile")}</option>
                {(ffmpegState?.profiles ?? []).map((p) => (
                  <option key={`st-ff-${p.id}`} value={p.id}>{p.name}</option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.bulk.fields.deliveryMode")}</span>
              <select value={streamToolsDeliveryMode} onChange={(e) => setStreamToolsDeliveryMode(e.target.value as "nochange" | "direct" | "hls" | "pts" | "ts")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="direct">direct</option>
                <option value="hls">hls</option>
                <option value="pts">pts</option>
                <option value="ts">ts</option>
              </select>
            </label>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.bulk.fields.onDemand")}</span>
              <select value={streamToolsOnDemandMode} onChange={(e) => setStreamToolsOnDemandMode(e.target.value as "nochange" | "enable" | "disable")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="enable">{t("common.enable")}</option>
                <option value="disable">{t("common.disable")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.bulk.fields.useCache")}</span>
              <select value={streamToolsUseCacheMode} onChange={(e) => setStreamToolsUseCacheMode(e.target.value as "nochange" | "enable" | "disable")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="enable">{t("common.enable")}</option>
                <option value="disable">{t("common.disable")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.bulk.fields.restartOnFail")}</span>
              <select value={streamToolsRestartOnFailMode} onChange={(e) => setStreamToolsRestartOnFailMode(e.target.value as "nochange" | "enable" | "disable")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="enable">{t("common.enable")}</option>
                <option value="disable">{t("common.disable")}</option>
              </select>
            </label>
            <label className="field">
              <span className="checkbox-row">
                <input type="checkbox" checked={streamToolsActivateGlobal} onChange={(e) => setStreamToolsActivateGlobal(e.target.checked)} />
                {t("tools.streamTools.labels.activateProfileGlobally")}
              </span>
            </label>
            <button className="btn btn-primary" onClick={() => void onStreamToolsImport()} disabled={busy || streamToolsItems.filter((x) => x.selected).length <= 0}>
              {t("tools.streamTools.actions.importSelected")}
            </button>
          </div>
          {streamToolsImportSummary ? (
            <div className="card" style={{ marginTop: 10 }}>
              <p className="page-note" style={{ margin: 0 }}>
                {t("tools.streamTools.summary", { created: streamToolsImportSummary.created, updated: streamToolsImportSummary.updated, skipped: streamToolsImportSummary.skipped, errors: streamToolsImportSummary.errors.length })}
              </p>
            </div>
          ) : null}
        </section>
      ) : null}
      {activeTab === "arrange_streams" ? <ArrangeStreamsTool bouquets={streamToolsBouquets} /> : null}
      {activeTab === "bulk_streams" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("tools.bulk.title")}</h3>
          {error ? <p className="error-text">{error}</p> : null}
          <div className="inline-form">
            <label className="field" style={{ minWidth: 260 }}>
              <span>{t("tools.bulk.fields.bouquet")}</span>
              <select
                value={bulkBouquetFilter}
                onChange={(e) => setBulkBouquetFilter(e.target.value === "all" ? "all" : Number(e.target.value) || "all")}
              >
                <option value="all">{t("tools.bulk.filters.allBouquets")}</option>
                {streamToolsBouquets.map((bq) => (
                  <option key={`bulk-bq-${bq.id}`} value={bq.id}>
                    {bq.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 280 }}>
              <span>{t("tools.bulk.fields.search")}</span>
              <input value={bulkSearch} onChange={(e) => setBulkSearch(e.target.value)} placeholder={t("tools.bulk.placeholders.search")} />
            </label>
            <label className="field" style={{ minWidth: 240 }}>
              <span>{t("tools.bulk.fields.filterByLbDelivery")}</span>
              <select value={bulkFilterLBID} onChange={(e) => setBulkFilterLBID(e.target.value === "all" ? "all" : Number(e.target.value) || "all")}>
                <option value="all">{t("tools.bulk.filters.allLbs")}</option>
                {lbNodes.map((n) => (
                  <option key={`bulk-filter-lb-${n.id}`} value={String(n.id).replace("lb:", "")}>
                    {n.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.bulk.fields.runtimeState")}</span>
              <select value={bulkRuntimeFilter} onChange={(e) => setBulkRuntimeFilter(e.target.value as "all" | "online" | "offline" | "on_demand")}>
                <option value="all">{t("tools.bulk.filters.allRuntimeStates")}</option>
                <option value="online">{t("dashboard.lb.online")}</option>
                <option value="offline">{t("dashboard.lb.offline")}</option>
                <option value="on_demand">{t("tools.streamTools.values.onDemand")}</option>
              </select>
            </label>
            <button className="btn btn-secondary" onClick={() => onBulkSelectVisible(true)} disabled={busy || filteredBulkStreams.length <= 0}>
              {t("tools.bulk.actions.selectVisible")}
            </button>
            <button className="btn btn-secondary" onClick={() => onBulkSelectVisible(false)} disabled={busy || filteredBulkStreams.length <= 0}>
              {t("tools.bulk.actions.unselectVisible")}
            </button>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 260 }}>
              <span>{t("tools.bulk.fields.ffmpegProfileMode")}</span>
              <select value={bulkFFmpegMode} onChange={(e) => setBulkFFmpegMode(e.target.value as "nochange" | "global" | "specific")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="global">{t("tools.bulk.options.useGlobalProfile")}</option>
                <option value="specific">{t("tools.bulk.options.setSpecificProfile")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 260 }}>
              <span>{t("tools.bulk.fields.specificProfile")}</span>
              <select value={bulkFFmpegProfileID} onChange={(e) => setBulkFFmpegProfileID(e.target.value)} disabled={bulkFFmpegMode !== "specific"}>
                <option value="">{t("tools.bulk.placeholders.selectProfile")}</option>
                {(ffmpegState?.profiles ?? []).map((p) => (
                  <option key={`bulk-ff-${p.id}`} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.bulk.fields.deliveryMode")}</span>
              <select value={bulkDeliveryMode} onChange={(e) => setBulkDeliveryMode(e.target.value as "nochange" | "direct" | "hls" | "pts" | "ts")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="direct">direct</option>
                <option value="hls">hls</option>
                <option value="pts">pts</option>
                <option value="ts">ts</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.bulk.fields.onDemand")}</span>
              <select value={bulkOnDemandMode} onChange={(e) => setBulkOnDemandMode(e.target.value as "nochange" | "enable" | "disable")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="enable">{t("common.enable")}</option>
                <option value="disable">{t("common.disable")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.bulk.fields.onDemandIdleTimeout")}</span>
              <select
                value={bulkOnDemandIdleTimeoutMode}
                onChange={(e) => {
                  setBulkOnDemandIdleTimeoutMode(e.target.value as "nochange" | "default" | "specific");
                  setBulkOnDemandIdleTimeoutTouched(false);
                }}
              >
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="default">{t("tools.bulk.options.useLbDefaultTimeout")}</option>
                <option value="specific">{t("tools.bulk.options.setSpecificTimeout")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 180 }}>
              <span>{t("tools.bulk.fields.onDemandIdleTimeoutSec")}</span>
              <input
                type="number"
                min={1}
                step={1}
                value={bulkOnDemandIdleTimeoutSec}
                onChange={(e) => {
                  setBulkOnDemandIdleTimeoutSec(Number(e.target.value) || 0);
                  setBulkOnDemandIdleTimeoutTouched(true);
                  if (bulkOnDemandIdleTimeoutMode !== "specific") {
                    setBulkOnDemandIdleTimeoutMode("specific");
                  }
                }}
                placeholder={t("tools.bulk.placeholders.onDemandIdleTimeoutSec")}
              />
            </label>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.bulk.fields.probeTimeout")}</span>
              <select
                value={bulkProbeTimeoutMode}
                onChange={(e) => {
                  setBulkProbeTimeoutMode(e.target.value as "nochange" | "default" | "specific");
                  setBulkProbeTimeoutTouched(false);
                }}
              >
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="default">{t("tools.bulk.options.useDefaultProbeTimeout")}</option>
                <option value="specific">{t("tools.bulk.options.setSpecificTimeout")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 180 }}>
              <span>{t("tools.bulk.fields.probeTimeoutSec")}</span>
              <input
                type="number"
                min={1}
                step={1}
                value={bulkProbeTimeoutSec}
                onChange={(e) => {
                  setBulkProbeTimeoutSec(Number(e.target.value) || 0);
                  setBulkProbeTimeoutTouched(true);
                  if (bulkProbeTimeoutMode !== "specific") {
                    setBulkProbeTimeoutMode("specific");
                  }
                }}
                placeholder={t("tools.bulk.placeholders.probeTimeoutSec")}
              />
            </label>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.bulk.fields.readTimeout")}</span>
              <select
                value={bulkReadTimeoutMode}
                onChange={(e) => {
                  setBulkReadTimeoutMode(e.target.value as "nochange" | "default" | "specific");
                  setBulkReadTimeoutTouched(false);
                }}
              >
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="default">{t("tools.bulk.options.useDefaultReadTimeout")}</option>
                <option value="specific">{t("tools.bulk.options.setSpecificTimeout")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 180 }}>
              <span>{t("tools.bulk.fields.readTimeoutSec")}</span>
              <input
                type="number"
                min={1}
                step={1}
                value={bulkReadTimeoutSec}
                onChange={(e) => {
                  setBulkReadTimeoutSec(Number(e.target.value) || 0);
                  setBulkReadTimeoutTouched(true);
                  if (bulkReadTimeoutMode !== "specific") {
                    setBulkReadTimeoutMode("specific");
                  }
                }}
                placeholder={t("tools.bulk.placeholders.readTimeoutSec")}
              />
            </label>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.bulk.fields.useCache")}</span>
              <select value={bulkUseCacheMode} onChange={(e) => setBulkUseCacheMode(e.target.value as "nochange" | "enable" | "disable")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="enable">{t("common.enable")}</option>
                <option value="disable">{t("common.disable")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.bulk.fields.restartOnFail")}</span>
              <select value={bulkRestartOnFailMode} onChange={(e) => setBulkRestartOnFailMode(e.target.value as "nochange" | "enable" | "disable")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="enable">{t("common.enable")}</option>
                <option value="disable">{t("common.disable")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 210 }}>
              <span>{t("tools.bulk.fields.scheduledRestart")}</span>
              <select value={bulkScheduledRestartMode} onChange={(e) => setBulkScheduledRestartMode(e.target.value as "nochange" | "enable" | "disable")}>
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="enable">{t("common.enable")}</option>
                <option value="disable">{t("common.disable")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 170 }}>
              <span>{t("streams.delivery.scheduledRestartTime")}</span>
              <input
                type="time"
                value={bulkScheduledRestartTime}
                onChange={(e) => setBulkScheduledRestartTime(e.target.value)}
                disabled={bulkScheduledRestartMode !== "enable"}
              />
            </label>
            <label className="field" style={{ minWidth: 220, maxWidth: 280 }}>
              <span>{t("tools.bulk.fields.scheduledRestartDays")}</span>
              <div className="bulk-weekdays-checklist">
                {scheduledRestartWeekdays.map((day) => (
                  <label
                    key={`bulk-scheduled-day-${day.id}`}
                    className="bulk-weekdays-option"
                    style={{ opacity: bulkScheduledRestartMode === "enable" ? 1 : 0.6 }}
                  >
                    <input
                      type="checkbox"
                      checked={bulkScheduledRestartDays.includes(day.id)}
                      onChange={() => toggleBulkScheduledRestartDay(day.id)}
                      disabled={bulkScheduledRestartMode !== "enable"}
                    />
                    <span>{t(day.labelKey)}</span>
                  </label>
                ))}
              </div>
              <small className="muted-row">{t("tools.bulk.hints.scheduledRestartDays")}</small>
            </label>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 320 }}>
              <span>{t("tools.bulk.fields.findInSourceUrl")}</span>
              <input value={bulkReplaceFind} onChange={(e) => setBulkReplaceFind(e.target.value)} placeholder={t("tools.bulk.placeholders.find")} />
            </label>
            <label className="field" style={{ minWidth: 320 }}>
              <span>{t("tools.bulk.fields.replaceWith")}</span>
              <input value={bulkReplaceWith} onChange={(e) => setBulkReplaceWith(e.target.value)} placeholder={t("tools.bulk.placeholders.replace")} />
            </label>
            <button className="btn btn-secondary" onClick={() => void onBulkStripIndexM3U8()} disabled={busy || bulkSelectedIDs.length <= 0}>
              {t("tools.bulk.actions.stripIndexM3u8", { count: bulkSelectedIDs.length })}
            </button>
            <button className="btn btn-danger" onClick={() => void onBulkDeleteSourcesByDNS()} disabled={busy || bulkSelectedIDs.length <= 0 || !String(bulkReplaceFind || "").trim()}>
              {t("tools.bulk.actions.deleteSourcesByDns", { count: bulkSelectedIDs.length })}
            </button>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 240 }}>
              <span>{t("tools.bulk.fields.targetLbNode")}</span>
              <select value={bulkTargetLBID} onChange={(e) => setBulkTargetLBID(e.target.value ? Number(e.target.value) : "")}>
                <option value="">{t("tools.bulk.options.noChange")}</option>
                {lbNodes.map((n) => (
                  <option key={`bulk-target-lb-${n.id}`} value={String(n.id).replace("lb:", "")}>
                    {n.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 180 }}>
              <span>{t("tools.bulk.fields.targetLbRole")}</span>
              <select
                value={bulkTargetLBRole}
                onChange={(e) => setBulkTargetLBRole(e.target.value as "primary" | "backup")}
                disabled={bulkSourceCloneMode === "cascade"}
              >
                <option value="backup">backup</option>
                <option value="primary">primary</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.bulk.fields.sourceCloneMode")}</span>
              <select
                value={bulkSourceCloneMode}
                onChange={(e) =>
                  setBulkSourceCloneMode(e.target.value as BulkSourceCloneMode)
                }
              >
                <option value="nochange">{t("tools.bulk.options.noChange")}</option>
                <option value="append_template">{t("tools.bulk.options.appendTemplate")}</option>
                <option value="replace_template">{t("tools.bulk.options.replaceTemplate")}</option>
                <option value="append_primary_lb_template">{t("tools.bulk.options.appendPrimaryLbTemplate")}</option>
                <option value="replace_primary_lb_template">{t("tools.bulk.options.replacePrimaryLbTemplate")}</option>
                <option value="cascade">{t("tools.bulk.options.cascadeMode")}</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 180 }}>
              <span>{t("tools.bulk.fields.templateSourceType")}</span>
              <select
                value={bulkSourceTemplateType}
                onChange={(e) => setBulkSourceTemplateType(e.target.value as "http" | "https" | "udp" | "rtmp" | "rtp" | "ts")}
                disabled={bulkSourceCloneMode === "nochange" || bulkSourceCloneMode === "cascade"}
              >
                <option value="http">http</option>
                <option value="https">https</option>
                <option value="udp">udp</option>
                <option value="rtmp">rtmp</option>
                <option value="rtp">rtp</option>
                <option value="ts">ts</option>
              </select>
            </label>
            <label className="field" style={{ minWidth: 420 }}>
              <span>{t("tools.bulk.fields.sourceTemplateUrl")}</span>
              <input
                value={bulkSourceTemplateURL}
                onChange={(e) => setBulkSourceTemplateURL(e.target.value)}
                placeholder={t("tools.bulk.placeholders.sourceTemplateUrl")}
                disabled={bulkSourceCloneMode === "nochange" || bulkSourceCloneMode === "cascade"}
              />
            </label>
            <small className="page-note">
              {t("tools.bulk.notes.templateHelp", { template: defaultPrimaryLBSourceTemplate })}
            </small>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.bulk.fields.sourceLbRemoveFrom")}</span>
              <select value={bulkMoveSourceLBID} onChange={(e) => setBulkMoveSourceLBID(e.target.value ? Number(e.target.value) : "")}>
                <option value="">{t("tools.bulk.placeholders.selectSourceLb")}</option>
                {lbNodes.map((n) => (
                  <option key={`bulk-move-src-lb-${n.id}`} value={String(n.id).replace("lb:", "")}>
                    {n.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.bulk.fields.destinationLbOptional")}</span>
              <select value={bulkMoveDestinationLBID} onChange={(e) => setBulkMoveDestinationLBID(e.target.value ? Number(e.target.value) : "")}>
                <option value="">{t("tools.bulk.options.removeOnlyNoDestination")}</option>
                {lbNodes.map((n) => (
                  <option key={`bulk-move-dst-lb-${n.id}`} value={String(n.id).replace("lb:", "")}>
                    {n.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 180 }}>
              <span>{t("tools.bulk.fields.destinationRole")}</span>
              <select value={bulkMoveDestinationRole} onChange={(e) => setBulkMoveDestinationRole(e.target.value as "primary" | "backup")}>
                <option value="backup">backup</option>
                <option value="primary">primary</option>
              </select>
            </label>
            <button className="btn btn-secondary" onClick={() => void onBulkReassignLB()} disabled={busy || bulkSelectedIDs.length <= 0}>
              {t("tools.bulk.actions.removeMoveByLb", { count: bulkSelectedIDs.length })}
            </button>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <button className="btn btn-primary" onClick={() => void onBulkApply()} disabled={busy || bulkSelectedIDs.length <= 0}>
              {t("tools.bulk.actions.applyToSelected", { count: bulkSelectedIDs.length })}
            </button>
            <button className="btn btn-danger" onClick={() => void onBulkDelete()} disabled={busy || bulkSelectedIDs.length <= 0}>
              {t("tools.bulk.actions.deleteSelected")}
            </button>
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <p className="page-note" style={{ margin: "0 0 8px 0" }}>
              {canReorderBulkStreams
                ? "Trage de simbolul ↕ pentru a rearanja ordinea canalelor."
                : "Rearanjarea drag-and-drop este disponibilă doar fără filtre/căutare."}
            </p>
            <table className="table">
              <thead>
                <tr>
                  <th>{t("tools.bulk.columns.select")}</th>
                  <th>{t("tools.bulk.columns.id")}</th>
                  <th>{t("tools.bulk.columns.name")}</th>
                  <th>{t("tools.bulk.columns.bouquet")}</th>
                  <th>{t("tools.bulk.columns.type")}</th>
                  <th>{t("tools.bulk.columns.delivery")}</th>
                  <th>{t("tools.bulk.columns.lbs")}</th>
                  <th>{t("tools.bulk.columns.ffmpegProfile")}</th>
                  <th>{t("tools.bulk.columns.status")}</th>
                  <th>{t("tools.bulk.columns.sources")}</th>
                  <th>↕</th>
                </tr>
              </thead>
              <tbody>
                {filteredBulkStreams.map((row) => {
                  const lbLabels = formatBulkStreamLBs(row);
                  const lbText = lbLabels.join(", ");
                  return (
                  <tr
                    key={`bulk-stream-${row.id}`}
                    onDragOver={(e) => {
                      if (!canReorderBulkStreams) return;
                      e.preventDefault();
                    }}
                    onDrop={(e) => {
                      e.preventDefault();
                      void onBulkDropOnRow(row.id);
                    }}
                  >
                    <td>
                      <input
                        type="checkbox"
                        checked={bulkSelectedIDs.includes(row.id)}
                        onChange={(e) => onBulkToggleOne(row.id, e.target.checked)}
                      />
                    </td>
                    <td>{row.id}</td>
                    <td>{row.name}</td>
                    <td>{row.bouquet_name}</td>
                    <td>{row.stream_type}</td>
                    <td>{row.delivery_mode || "direct"}</td>
                    <td title={lbText || undefined} style={{ maxWidth: 260, whiteSpace: "normal" }}>
                      {lbText || "—"}
                    </td>
                    <td>
                      {row.ffmpeg_profile_id
                        ? ffmpegProfileNameByID.get(row.ffmpeg_profile_id) || row.ffmpeg_profile_id
                        : `${t("tools.bulk.labels.global")} (${ffmpegProfileNameByID.get(String(ffmpegState?.active_profile_id ?? "")) || String(ffmpegState?.active_profile_id ?? "-")})`}
                    </td>
                    <td>{bulkRuntimeLabel(getBulkRuntimeState(row))}</td>
                    <td>{row.source_count}</td>
                    <td style={{ textAlign: "center" }}>
                      <span
                        role="button"
                        aria-label="Reorder stream"
                        title={canReorderBulkStreams ? "Drag pentru rearanjare" : "Dezactivează filtrele pentru rearanjare"}
                        draggable={canReorderBulkStreams && !busy}
                        onDragStart={() => setBulkDragStreamID(row.id)}
                        onDragEnd={() => setBulkDragStreamID(null)}
                        style={{
                          cursor: canReorderBulkStreams ? "grab" : "not-allowed",
                          opacity: canReorderBulkStreams ? 1 : 0.4,
                          userSelect: "none"
                        }}
                      >
                        ↕
                      </span>
                    </td>
                  </tr>
                  );
                })}
                {filteredBulkStreams.length <= 0 ? (
                  <tr>
                    <td colSpan={11} className="muted-row">
                      {t("tools.bulk.empty.noStreamsForFilters")}
                    </td>
                  </tr>
                ) : null}
              </tbody>
            </table>
          </div>
          {bulkResult ? (
            <div className="card" style={{ marginTop: 10 }}>
              <p className="page-note" style={{ margin: 0 }}>
                {t("tools.bulk.summary", { matched: bulkResult.matched, deleted: bulkResult.deleted, orphanDeleted: bulkResult.deleted_orphaned || 0, ffmpegUpdated: bulkResult.updated_settings, sourcesUpdated: bulkResult.updated_sources, nodesUpdated: bulkResult.updated_nodes, errors: bulkResult.errors.length })}
              </p>
              {bulkResult.errors.length ? (
                <ul className="page-note" style={{ margin: "8px 0 0 18px" }}>
                  {bulkResult.errors.map((item) => (
                    <li key={`bulk-err-${item.stream_id}-${item.error}`}>
                      #{item.stream_id}: {item.error}
                    </li>
                  ))}
                </ul>
              ) : null}
            </div>
          ) : null}
        </section>
      ) : null}
      {activeTab === "epg" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("tools.epg.title")}</h3>
          {error ? <p className="error-text">{error}</p> : null}
          <div className="inline-form" style={{ marginBottom: 10 }}>
            <label className="field" style={{ minWidth: 260 }}>
              <span>{t("tools.epg.fields.globalShiftHours")}</span>
              <input
                type="number"
                min={-24}
                max={24}
                step={1}
                value={epgShiftHours}
                onChange={(e) => setEPGShiftHours(Math.min(24, Math.max(-24, Number(e.target.value || 0))))}
              />
            </label>
            <button className="btn btn-secondary" onClick={() => void onEPGSaveSettings()} disabled={busy}>
              {t("tools.epg.actions.saveShift")}
            </button>
            <small className="page-note">{t("tools.epg.notes.globalShift")}</small>
          </div>

          <h4 style={{ marginTop: 8 }}>{epgEditingID ? t("tools.epg.actions.editSource") : t("tools.epg.actions.addSource")}</h4>
          <div className="inline-form">
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.epg.fields.name")}</span>
              <input value={epgSourceName} onChange={(e) => setEPGSourceName(e.target.value)} placeholder={t("tools.epg.placeholders.name")} />
            </label>
            <label className="field" style={{ minWidth: 420 }}>
              <span>{t("tools.epg.fields.xmltvUrl")}</span>
              <input value={epgSourceURL} onChange={(e) => setEPGSourceURL(e.target.value)} placeholder={t("tools.epg.placeholders.url")} />
            </label>
            <label className="field" style={{ minWidth: 150 }}>
              <span>{t("tools.epg.fields.timeoutSec")}</span>
              <input type="number" min={5} max={300} value={epgFetchTimeoutSec} onChange={(e) => setEPGFetchTimeoutSec(Number(e.target.value || 30))} />
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.epg.fields.scheduleTimesUtc")}</span>
              <input value={epgScheduleTimes} onChange={(e) => setEPGScheduleTimes(e.target.value)} placeholder={t("tools.epg.placeholders.schedule")} />
            </label>
            <label className="field">
              <span className="checkbox-row">
                <input type="checkbox" checked={epgSourceEnabled} onChange={(e) => setEPGSourceEnabled(e.target.checked)} />
                {t("common.enabled")}
              </span>
            </label>
            <button className="btn btn-primary" onClick={() => void onEPGSaveSource()} disabled={busy}>
              {epgEditingID ? t("tools.epg.actions.updateSource") : t("tools.epg.actions.addSource")}
            </button>
            <button className="btn btn-secondary" onClick={() => void onEPGSaveSchedule()} disabled={busy || !epgEditingID}>
              {t("tools.epg.actions.saveSchedule")}
            </button>
            <button className="btn btn-secondary" onClick={resetEPGForm} disabled={busy}>
              {t("common.clear")}
            </button>
          </div>

          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead>
                <tr>
                  <th>{t("tools.epg.columns.id")}</th>
                  <th>{t("tools.epg.columns.name")}</th>
                  <th>{t("tools.epg.columns.url")}</th>
                  <th>{t("tools.epg.columns.schedule")}</th>
                  <th>{t("tools.epg.columns.status")}</th>
                  <th>{t("tools.epg.columns.lastRun")}</th>
                  <th>{t("tools.epg.columns.result")}</th>
                  <th>{t("tools.epg.columns.actions")}</th>
                </tr>
              </thead>
              <tbody>
                {epgSources.map((src) => (
                  <tr key={`epg-src-${src.id}`}>
                    <td>{src.id}</td>
                    <td>{src.name}</td>
                    <td><code>{src.source_url}</code></td>
                    <td>{src.schedule_times || "-"}</td>
                    <td>{src.enabled ? `${src.status || t("tools.epg.labels.idle")} (${t("common.enabled").toLowerCase()})` : t("common.disabled").toLowerCase()}</td>
                    <td>{src.last_run_at ? formatDayHourMinute(src.last_run_at) : "-"}</td>
                    <td>{`${src.last_result_channels ?? 0} ch / ${src.last_result_programmes ?? 0} prog`}</td>
                    <td>
                      <div className="actions">
                        <button className="btn btn-secondary" onClick={() => onEPGEditSource(src)} disabled={busy}>{t("common.edit")}</button>
                        <button className="btn btn-secondary" onClick={() => void onEPGRunNow(src.id)} disabled={busy}>{t("tools.epg.actions.runNow")}</button>
                        <button className="btn btn-danger" onClick={() => void onEPGDeleteSource(src)} disabled={busy}>{t("common.delete")}</button>
                      </div>
                    </td>
                  </tr>
                ))}
                {epgSources.length <= 0 ? (
                  <tr><td colSpan={8} className="muted-row">{t("tools.epg.empty.noSourcesConfigured")}</td></tr>
                ) : null}
              </tbody>
            </table>
          </div>

          <h4 style={{ marginTop: 16 }}>{t("tools.epg.sections.smartMatching")}</h4>
          <div className="inline-form">
            <label className="field" style={{ minWidth: 250 }}>
              <span>{t("tools.epg.fields.epgSource")}</span>
              <select value={epgMatchSourceID} onChange={(e) => setEPGMatchSourceID(e.target.value === "" ? "" : Number(e.target.value))}>
                <option value="">{t("tools.epg.placeholders.selectSource")}</option>
                <option value={0}>{t("tools.epg.options.allImportedSources")}</option>
                {epgSources.map((src) => (
                  <option key={`match-src-${src.id}`} value={src.id}>{src.name}</option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 260 }}>
              <span>{t("tools.epg.fields.bouquet")}</span>
              <select value={epgMatchBouquetID} onChange={(e) => setEPGMatchBouquetID(Number(e.target.value) || "")}>
                <option value="">{t("tools.epg.placeholders.selectBouquet")}</option>
                {streamToolsBouquets.map((bq) => (
                  <option key={`match-bq-${bq.id}`} value={bq.id}>{bq.name}</option>
                ))}
              </select>
            </label>
            <button className="btn btn-secondary" onClick={() => void onEPGPreviewMatches()} disabled={busy || epgMatchSourceID === "" || !epgMatchBouquetID}>
              {t("tools.epg.actions.buildMatches")}
            </button>
            <label className="field">
              <span className="checkbox-row">
                <input type="checkbox" checked={epgLoadUnmappedOnly} onChange={(e) => setEPGLoadUnmappedOnly(e.target.checked)} />
                {t("tools.epg.labels.loadOnlyUnmapped")}
              </span>
            </label>
            <label className="field">
              <span className="checkbox-row">
                <input type="checkbox" checked={epgHideMapped} onChange={(e) => setEPGHideMapped(e.target.checked)} />
                {t("tools.epg.labels.hideAlreadyMapped")}
              </span>
            </label>
            <input
              placeholder={t("tools.epg.placeholders.searchStreamsByName")}
              value={epgStreamSearch}
              onChange={(e) => setEPGStreamSearch(e.target.value)}
            />
            <input placeholder={t("tools.epg.placeholders.searchMatchRows")} value={epgMatchSearch} onChange={(e) => setEPGMatchSearch(e.target.value)} />
            <button className="btn btn-primary" onClick={() => void onEPGApplyMatches()} disabled={busy || epgMatchRows.filter((x) => x.selected).length <= 0}>
              {t("tools.epg.actions.saveSelected")}
            </button>
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead>
                <tr>
                  <th>{t("tools.epg.columns.select")}</th>
                  <th>{t("tools.epg.columns.stream")}</th>
                  <th>{t("tools.epg.columns.currentTvgId")}</th>
                  <th>{t("tools.epg.columns.suggested")}</th>
                  <th>{t("tools.epg.columns.score")}</th>
                  <th>{t("tools.epg.columns.chooseTvgId")}</th>
                </tr>
              </thead>
              <tbody>
                {filteredEPGMatchRows.map((row) => (
                  <tr key={`match-row-${row.stream_id}`}>
                    <td>
                      <input
                        type="checkbox"
                        checked={Boolean(row.selected)}
                        onChange={(e) =>
                          setEPGMatchRows((old) => old.map((x) => (x.stream_id === row.stream_id ? { ...x, selected: e.target.checked } : x)))
                        }
                      />
                    </td>
                    <td>{row.stream_name}</td>
                    <td>{row.current_epg_id || "-"}</td>
                    <td>{row.suggested_epg_id || "-"}</td>
                    <td>{row.score}</td>
                    <td>
                      {(() => {
                        const rowID = String(row.stream_id);
                        const manualState = epgManualSearchByStream[rowID];
                        const selectedID = String(row.manual_epg_id || "").trim();
                        const selectedFromPool = selectedID ? epgChannelByID.get(selectedID) : undefined;
                        const baseOptions = getManualEPGOptions(row);
                        const hasSelected = selectedID ? baseOptions.some((c) => String(c.tvg_id || "").trim() === selectedID) : true;
                        const mergedOptions = !selectedID || hasSelected
                          ? baseOptions
                          : [
                              ...(selectedFromPool
                                ? [selectedFromPool]
                                : [{ tvg_id: selectedID, display_name: selectedID, score: 0 } as EPGMatchCandidate]),
                              ...baseOptions
                            ];
                        return (
                          <>
                      <select
                        value={row.manual_epg_id || ""}
                        onChange={(e) => onEPGRowEPGIDSelect(row, e.target.value)}
                      >
                        <option value="">{t("tools.epg.placeholders.selectTvgId")}</option>
                        {mergedOptions.map((c) => (
                          <option key={`alt-${row.stream_id}-${c.tvg_id}`} value={c.tvg_id}>
                            {`${c.tvg_id} (${c.display_name}) - ${c.score}%`}
                          </option>
                        ))}
                        <option value="__manual__">{t("tools.epg.labels.manualSearch")}</option>
                      </select>
                            {manualState?.enabled ? (
                              <div style={{ display: "grid", gap: 6, marginTop: 8 }}>
                                <input
                                  placeholder={t("tools.epg.placeholders.manualSearch")}
                                  value={manualState?.query || ""}
                                  onChange={(e) => {
                                    const q = e.target.value;
                                    setEPGMatchRows((old) => old.map((x) => (x.stream_id === row.stream_id ? { ...x, manual_query: q } : x)));
                                    queueEPGManualSearch(row, q);
                                  }}
                                />
                                {manualState?.busy ? <small className="page-note">{t("tools.epg.labels.searchingChannels")}</small> : null}
                                {manualState?.error ? <small className="error-text">{manualState.error}</small> : null}
                                {(manualState?.items || []).length > 0 ? (
                                  <div style={{ display: "grid", gap: 6, maxHeight: 220, overflowY: "auto" }}>
                                    {(manualState?.items || []).map((cand) => (
                                      <button
                                        key={`epg-manual-cand-${row.stream_id}-${cand.tvg_id}`}
                                        type="button"
                                        className="btn btn-secondary"
                                        style={{ textAlign: "left", padding: "4px 6px" }}
                                        onClick={() => selectEPGManualCandidate(row.stream_id, cand)}
                                      >
                                        {`${cand.tvg_id} (${cand.display_name})`}
                                      </button>
                                    ))}
                                  </div>
                                ) : null}
                                {!manualState?.busy && (manualState?.query || "").trim().length >= 2 && (manualState?.items || []).length <= 0 ? (
                                  <small className="muted-row">{t("tools.epg.empty.noChannelResults")}</small>
                                ) : null}
                              </div>
                            ) : null}
                          </>
                        );
                      })()}
                    </td>
                  </tr>
                ))}
                {filteredEPGMatchRows.length <= 0 ? (
                  <tr><td colSpan={6} className="muted-row">{t("tools.epg.empty.noMatchRows")}</td></tr>
                ) : null}
              </tbody>
            </table>
          </div>

          <h4 style={{ marginTop: 16 }}>{t("tools.epg.sections.importRuns")}</h4>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("tools.epg.columns.id")}</th>
                  <th>{t("tools.epg.columns.source")}</th>
                  <th>{t("tools.epg.columns.trigger")}</th>
                  <th>{t("tools.epg.columns.status")}</th>
                  <th>{t("tools.epg.columns.started")}</th>
                  <th>{t("tools.epg.columns.finished")}</th>
                  <th>{t("tools.epg.columns.result")}</th>
                  <th>{t("tools.epg.columns.message")}</th>
                </tr>
              </thead>
              <tbody>
                {epgRuns.map((run) => (
                  <tr key={`epg-run-${run.id}`}>
                    <td>{run.id}</td>
                    <td>{run.source_id}</td>
                    <td>{run.trigger_type}</td>
                    <td>{run.status}</td>
                    <td>{formatDayHourMinute(run.started_at)}</td>
                    <td>{run.finished_at ? formatDayHourMinute(run.finished_at) : "-"}</td>
                    <td>{`${run.channels_count} ch / ${run.programmes_count} prog`}</td>
                    <td>{run.message || "-"}</td>
                  </tr>
                ))}
                {epgRuns.length <= 0 ? (
                  <tr><td colSpan={8} className="muted-row">{t("tools.epg.empty.noImportRuns")}</td></tr>
                ) : null}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}
      {activeTab === "info_channel" ? <InfoChannelTool /> : null}
      {activeTab === "news" ? <NewsTool /> : null}
      {activeTab === "stream_monitor" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("tools.watchdog.title")}</h3>
          {error ? <p className="error-text">{error}</p> : null}
          <p className="page-note">
            {t("tools.watchdog.description")}
          </p>
          <div className="inline-form">
            <label className="field" style={{ minWidth: 180 }}>
              <span>{t("tools.watchdog.fields.checkEverySec")}</span>
              <input type="number" min={1} max={120} value={watchdogSettings.check_every_sec} onChange={(e) => setWatchdogNumber("check_every_sec", Number(e.target.value || 0))} />
            </label>
            <label className="field" style={{ minWidth: 180 }}>
              <span>{t("tools.watchdog.fields.staleAfterSec")}</span>
              <input type="number" min={5} max={600} value={watchdogSettings.stale_after_sec} onChange={(e) => setWatchdogNumber("stale_after_sec", Number(e.target.value || 0))} />
            </label>
            <label className="field" style={{ minWidth: 180 }}>
              <span>{t("tools.watchdog.fields.startupGraceSec")}</span>
              <input type="number" min={5} max={300} value={watchdogSettings.startup_grace_sec} onChange={(e) => setWatchdogNumber("startup_grace_sec", Number(e.target.value || 0))} />
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.watchdog.fields.hardRestartsBeforeSwitch")}</span>
              <input
                type="number"
                min={0}
                max={10}
                value={watchdogSettings.hard_restarts_before_switch}
                onChange={(e) => setWatchdogNumber("hard_restarts_before_switch", Number(e.target.value || 0))}
              />
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.watchdog.fields.softRestartsBeforeSwitch")}</span>
              <input
                type="number"
                min={0}
                max={20}
                value={watchdogSettings.soft_restarts_before_switch}
                onChange={(e) => setWatchdogNumber("soft_restarts_before_switch", Number(e.target.value || 0))}
              />
            </label>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 200 }}>
              <span>{t("tools.watchdog.fields.sourceCooldownSec")}</span>
              <input type="number" min={0} max={3600} value={watchdogSettings.source_cooldown_sec} onChange={(e) => setWatchdogNumber("source_cooldown_sec", Number(e.target.value || 0))} />
            </label>
            <label className="field" style={{ minWidth: 160 }}>
              <span>{t("tools.watchdog.fields.backoff1Sec")}</span>
              <input type="number" min={1} max={600} value={watchdogSettings.backoff_step1_sec} onChange={(e) => setWatchdogNumber("backoff_step1_sec", Number(e.target.value || 0))} />
            </label>
            <label className="field" style={{ minWidth: 160 }}>
              <span>{t("tools.watchdog.fields.backoff2Sec")}</span>
              <input type="number" min={1} max={1200} value={watchdogSettings.backoff_step2_sec} onChange={(e) => setWatchdogNumber("backoff_step2_sec", Number(e.target.value || 0))} />
            </label>
            <label className="field" style={{ minWidth: 160 }}>
              <span>{t("tools.watchdog.fields.backoff3Sec")}</span>
              <input type="number" min={1} max={1800} value={watchdogSettings.backoff_step3_sec} onChange={(e) => setWatchdogNumber("backoff_step3_sec", Number(e.target.value || 0))} />
            </label>
            <label className="field" style={{ minWidth: 160 }}>
              <span>{t("tools.watchdog.fields.backoffMaxSec")}</span>
              <input type="number" min={5} max={3600} value={watchdogSettings.backoff_max_sec} onChange={(e) => setWatchdogNumber("backoff_max_sec", Number(e.target.value || 0))} />
            </label>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 240 }}>
              <span>{t("tools.watchdog.fields.toxicAutoOnDemandEnabled")}</span>
              <input
                type="checkbox"
                checked={watchdogSettings.toxic_auto_on_demand_enabled}
                onChange={(e) => setWatchdogSettings((prev) => ({ ...prev, toxic_auto_on_demand_enabled: e.target.checked }))}
              />
            </label>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.watchdog.fields.toxicErrorThreshold")}</span>
              <input type="number" min={2} max={100} value={watchdogSettings.toxic_error_threshold} onChange={(e) => setWatchdogNumber("toxic_error_threshold", Number(e.target.value || 0))} />
            </label>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.watchdog.fields.toxicWindowSec")}</span>
              <input type="number" min={30} max={3600} value={watchdogSettings.toxic_window_sec} onChange={(e) => setWatchdogNumber("toxic_window_sec", Number(e.target.value || 0))} />
            </label>
            <label className="field" style={{ minWidth: 190 }}>
              <span>{t("tools.watchdog.fields.toxicCooldownSec")}</span>
              <input type="number" min={30} max={21600} value={watchdogSettings.toxic_cooldown_sec} onChange={(e) => setWatchdogNumber("toxic_cooldown_sec", Number(e.target.value || 0))} />
            </label>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 240 }}>
              <span>{t("tools.watchdog.fields.playabilityProbeEnabled")}</span>
              <input
                type="checkbox"
                checked={watchdogSettings.playability_probe_enabled}
                onChange={(e) => setWatchdogSettings((prev) => ({ ...prev, playability_probe_enabled: e.target.checked }))}
              />
            </label>
            <label className="field" style={{ minWidth: 200 }}>
              <span>{t("tools.watchdog.fields.playabilityEverySec")}</span>
              <input
                type="number"
                min={60}
                max={300}
                value={watchdogSettings.playability_every_sec}
                onChange={(e) => setWatchdogNumber("playability_every_sec", Number(e.target.value || 0))}
                disabled={!watchdogSettings.playability_probe_enabled}
              />
            </label>
            <label className="field" style={{ minWidth: 200 }}>
              <span>{t("tools.watchdog.fields.playabilityTimeoutMs")}</span>
              <input
                type="number"
                min={500}
                max={8000}
                value={watchdogSettings.playability_timeout_ms}
                onChange={(e) => setWatchdogNumber("playability_timeout_ms", Number(e.target.value || 0))}
                disabled={!watchdogSettings.playability_probe_enabled}
              />
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.watchdog.fields.playabilityMaxAvSkewMs")}</span>
              <input
                type="number"
                min={200}
                max={5000}
                value={watchdogSettings.playability_max_av_skew_ms}
                onChange={(e) => setWatchdogNumber("playability_max_av_skew_ms", Number(e.target.value || 0))}
                disabled={!watchdogSettings.playability_probe_enabled}
              />
            </label>
          </div>
          <p className="page-note">{t("tools.watchdog.playabilityHint")}</p>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 240 }}>
              <span>{t("tools.watchdog.fields.sourceProbeEnabled")}</span>
              <input
                type="checkbox"
                checked={watchdogSettings.source_probe_enabled}
                onChange={(e) => setWatchdogSettings((prev) => ({ ...prev, source_probe_enabled: e.target.checked }))}
              />
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.watchdog.fields.sourceProbeEveryMin")}</span>
              <input
                type="number"
                min={1}
                max={180}
                value={watchdogSettings.source_probe_every_min}
                onChange={(e) => setWatchdogNumber("source_probe_every_min", Number(e.target.value || 0))}
                disabled={!watchdogSettings.source_probe_enabled}
              />
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.watchdog.fields.sourceProbeTimeoutSec")}</span>
              <input
                type="number"
                min={5}
                max={60}
                value={watchdogSettings.source_probe_timeout_sec}
                onChange={(e) => setWatchdogNumber("source_probe_timeout_sec", Number(e.target.value || 0))}
                disabled={!watchdogSettings.source_probe_enabled}
              />
            </label>
          </div>
          <p className="page-note">{t("tools.watchdog.sourceProbeHint")}</p>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 760 }}>
              <span>{t("tools.watchdog.fields.toxicErrorNeedles")}</span>
              <input
                value={watchdogSettings.toxic_error_needles}
                onChange={(e) => setWatchdogSettings((prev) => ({ ...prev, toxic_error_needles: e.target.value }))}
                placeholder="http 404,404 not found,http 403,invalid argument"
              />
            </label>
          </div>
          <div className="inline-form" style={{ marginTop: 10 }}>
            <label className="field" style={{ minWidth: 260 }}>
              <span>{t("tools.watchdog.fields.profile")}</span>
              <select value={streamMonitorProfileID} onChange={(e) => setStreamMonitorProfileID(e.target.value)} disabled={busy}>
                <option value="">-</option>
                {streamMonitorProfiles.map((p) => (
                  <option key={`sm-profile-${p.id}`} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 240 }}>
              <span>{t("tools.watchdog.fields.profileName")}</span>
              <input value={streamMonitorProfileName} onChange={(e) => setStreamMonitorProfileName(e.target.value)} disabled={busy} />
            </label>
            <label className="field" style={{ minWidth: 320 }}>
              <span>{t("tools.watchdog.fields.profileDescription")}</span>
              <input value={streamMonitorProfileDescription} onChange={(e) => setStreamMonitorProfileDescription(e.target.value)} disabled={busy} />
            </label>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <button className="btn btn-secondary" onClick={() => onStreamMonitorLoadProfile()} disabled={busy}>
              {t("tools.watchdog.actions.loadProfileInEditor")}
            </button>
            <button className="btn btn-secondary" onClick={() => void onStreamMonitorSaveProfile()} disabled={busy}>
              {t("tools.watchdog.actions.saveProfileFromEditor")}
            </button>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.watchdog.fields.targetLb")}</span>
              <select value={streamMonitorTargetLBID} onChange={(e) => setStreamMonitorTargetLBID(e.target.value)} disabled={busy}>
                <option value="">{t("tools.watchdog.fields.selectLb")}</option>
                {lbNodes.map((node) => (
                  <option key={`sm-target-lb-${node.id}`} value={node.id}>
                    {node.name}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-secondary" onClick={() => void onStreamMonitorApplyProfileToLB()} disabled={busy}>
              {t("tools.watchdog.actions.applyProfileToLb")}
            </button>
          </div>
          <div className="inline-form" style={{ marginTop: 10 }}>
            <button className="btn btn-primary" onClick={() => void onWatchdogSaveSettings()} disabled={busy}>
              {t("tools.watchdog.actions.saveSettings")}
            </button>
            <button className="btn btn-secondary" onClick={() => void onWatchdogApplyAllLB()} disabled={busy}>
              {t("tools.watchdog.actions.applyAllLb")}
            </button>
            <button className="btn btn-secondary" onClick={() => void loadWatchdogSettings()} disabled={busy}>
              Refresh
            </button>
            <small className="page-note">{t("tools.watchdog.labels.lastApplyNonce", { value: watchdogSettings.apply_nonce || 0 })}</small>
          </div>
          <div className="page-header" style={{ marginTop: 12, marginBottom: 8 }}>
            <h4 style={{ margin: 0 }}>{t("tools.watchdog.sections.applyConsole")}</h4>
            <button className="btn btn-secondary" type="button" onClick={() => setWatchdogApplyLogs([])} disabled={busy}>
              {t("common.clear")}
            </button>
          </div>
          <textarea className="log-view" value={watchdogApplyLogs.join("\n")} readOnly />
        </section>
      ) : null}
      {activeTab === "backup" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("tools.backup.title")}</h3>
          <p className="page-note">{t("tools.backup.description")}</p>
          {error ? <p className="error-text">{error}</p> : null}

          <div className="inline-form">
            <label className="field" style={{ minWidth: 320 }}>
              <span className="checkbox-row">
                <input type="checkbox" checked={backupIncludeDB} onChange={(e) => setBackupIncludeDB(e.target.checked)} />
                {t("tools.backup.fields.includeDatabase")}
              </span>
            </label>
            <label className="field" style={{ minWidth: 320 }}>
              <span className="checkbox-row">
                <input type="checkbox" checked={backupIncludeEnv} onChange={(e) => setBackupIncludeEnv(e.target.checked)} />
                {t("tools.backup.fields.includeEnvFile")}
              </span>
            </label>
            <label className="field" style={{ minWidth: 320 }}>
              <span className="checkbox-row">
                <input type="checkbox" checked={backupIncludeData} onChange={(e) => setBackupIncludeData(e.target.checked)} />
                {t("tools.backup.fields.includeDataDir")}
              </span>
            </label>
            <label className="field" style={{ minWidth: 320 }}>
              <span className="checkbox-row">
                <input type="checkbox" checked={backupIncludeMainCerts} onChange={(e) => setBackupIncludeMainCerts(e.target.checked)} />
                {t("tools.backup.fields.includeMainCertificates")}
              </span>
            </label>
            <label className="field" style={{ minWidth: 320 }}>
              <span className="checkbox-row">
                <input type="checkbox" checked={backupIncludeLB} onChange={(e) => setBackupIncludeLB(e.target.checked)} />
                {t("tools.backup.fields.includeLbSnapshots")}
              </span>
            </label>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <button className="btn btn-primary" onClick={() => void onCreateBackup()} disabled={busy}>
              {busy ? t("tools.backup.actions.creating") : t("tools.backup.actions.createNow")}
            </button>
            <button className="btn btn-secondary" onClick={() => void loadBackupBootstrap()} disabled={busy}>
              {t("common.refresh")}
            </button>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 360 }}>
              <span>{t("tools.backup.fields.uploadBackup")}</span>
              <input
                type="file"
                accept=".tar.gz,application/gzip"
                onChange={(e) => void onUploadBackup(e.target.files?.[0] ?? null)}
                disabled={busy}
              />
            </label>
            {backupUploadName ? <small className="page-note">{t("tools.backup.labels.lastUploaded", { value: backupUploadName })}</small> : null}
          </div>
          <div className="card" style={{ marginTop: 12 }}>
            <h4 style={{ marginTop: 0 }}>{t("tools.backup.sections.remoteServer")}</h4>
            <div className="inline-form">
              <label className="field" style={{ minWidth: 220 }}>
                <span>{t("tools.backup.fields.remoteEnabled")}</span>
                <span className="checkbox-row">
                  <input type="checkbox" checked={backupRemoteEnabled} onChange={(e) => setBackupRemoteEnabled(e.target.checked)} disabled={busy} />
                  {backupRemoteEnabled ? t("common.enabled") : t("common.disabled")}
                </span>
              </label>
              <label className="field" style={{ minWidth: 220 }}>
                <span>{t("tools.backup.fields.remoteHost")}</span>
                <input value={backupRemoteHost} onChange={(e) => setBackupRemoteHost(e.target.value)} placeholder="1.2.3.4" disabled={busy} />
              </label>
              <label className="field" style={{ minWidth: 140 }}>
                <span>{t("tools.backup.fields.remoteSshPort")}</span>
                <input type="number" min={1} max={65535} value={backupRemoteSSHPort} onChange={(e) => setBackupRemoteSSHPort(Math.max(1, Number(e.target.value || 22)))} disabled={busy} />
              </label>
              <label className="field" style={{ minWidth: 180 }}>
                <span>{t("tools.backup.fields.remoteUser")}</span>
                <input value={backupRemoteUser} onChange={(e) => setBackupRemoteUser(e.target.value)} placeholder="root" disabled={busy} />
              </label>
              <label className="field" style={{ minWidth: 240 }}>
                <span>{t("tools.backup.fields.remotePassword")}</span>
                <input type="password" value={backupRemotePassword} onChange={(e) => setBackupRemotePassword(e.target.value)} placeholder={t("tools.backup.placeholders.remotePassword")} disabled={busy} />
              </label>
            </div>
            <div className="inline-form" style={{ marginTop: 8 }}>
              <label className="field" style={{ minWidth: 420 }}>
                <span>{t("tools.backup.fields.remotePath")}</span>
                <input value={backupRemotePath} onChange={(e) => setBackupRemotePath(e.target.value)} placeholder="/root/kalyx/data/backups" disabled={busy} />
              </label>
              <button className="btn btn-secondary" type="button" onClick={() => { setBackupRemotePathModalOpen(true); void onBrowseBackupRemotePath(backupRemotePath || "/"); }} disabled={busy || !backupRemoteHost.trim()}>
                {t("common.browse")}
              </button>
              <label className="field" style={{ minWidth: 160 }}>
                <span>{t("tools.backup.fields.keepLastLocal")}</span>
                <input type="number" min={0} max={200} value={backupKeepLastLocal} onChange={(e) => setBackupKeepLastLocal(Math.max(0, Number(e.target.value || 0)))} disabled={busy} />
              </label>
              <label className="field" style={{ minWidth: 160 }}>
                <span>{t("tools.backup.fields.keepLastRemote")}</span>
                <input type="number" min={0} max={200} value={backupKeepLastRemote} onChange={(e) => setBackupKeepLastRemote(Math.max(0, Number(e.target.value || 0)))} disabled={busy} />
              </label>
              <button className="btn btn-secondary" type="button" onClick={() => void onConnectBackupRemote()} disabled={busy || !backupRemoteHost.trim() || !backupRemotePassword.trim()}>
                {t("tools.backup.actions.connectRemote")}
              </button>
              <button className="btn btn-secondary" type="button" onClick={() => void onSyncBackupRemoteNow()} disabled={busy || !backupRemoteHost.trim()}>
                {t("tools.backup.actions.syncRemoteNow")}
              </button>
              <button className="btn btn-primary" type="button" onClick={() => void onSaveBackupRemoteConfig()} disabled={busy}>
                {t("common.save")}
              </button>
            </div>
            <div className="inline-actions" style={{ marginTop: 8 }}>
              {backupRemoteLastSyncAt ? <span className="page-note">{t("tools.backup.labels.remoteLastSyncAt", { value: formatDayHourMinute(backupRemoteLastSyncAt) })}</span> : null}
              {backupRemoteLastSyncError ? <span className="error-text">{t("tools.backup.labels.remoteLastSyncError", { value: backupRemoteLastSyncError })}</span> : null}
            </div>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 360 }}>
              <span>{t("tools.backup.fields.restoreFromBackup")}</span>
              <select value={backupRestoreFile} onChange={(e) => setBackupRestoreFile(e.target.value)} disabled={busy || backupRestoreInProgress || !backupItems.length}>
                <option value="">{t("tools.backup.placeholders.selectBackup")}</option>
                {backupItems.map((item) => (
                  <option key={`restore-opt-${item.name}`} value={item.name}>
                    {item.name}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-danger" onClick={() => void onRestoreBackup()} disabled={busy || backupRestoreInProgress || !backupRestoreFile}>
              {backupRestoreInProgress ? t("tools.backup.actions.restoring") : t("tools.backup.actions.restoreNow")}
            </button>
          </div>
          <div className="card" style={{ marginTop: 12 }}>
            <h4 style={{ marginTop: 0 }}>{t("tools.backup.sections.autoSchedule")}</h4>
            <div className="inline-form">
              <button className="btn btn-secondary" onClick={() => void onSaveBackupSchedule(4)} disabled={busy}>
                {t("tools.backup.actions.every4h")}
              </button>
              <button className="btn btn-secondary" onClick={() => void onSaveBackupSchedule(12)} disabled={busy}>
                {t("tools.backup.actions.every12h")}
              </button>
              <button className="btn btn-secondary" onClick={() => void onSaveBackupSchedule(24)} disabled={busy}>
                {t("tools.backup.actions.every24h")}
              </button>
              <button className="btn btn-secondary" onClick={() => void onSaveBackupSchedule(0)} disabled={busy}>
                {t("tools.backup.actions.disableAuto")}
              </button>
            </div>
            <div className="inline-form" style={{ marginTop: 8 }}>
              <label className="field" style={{ minWidth: 140 }}>
                <span>{t("tools.backup.fields.customInterval")}</span>
                <input
                  type="number"
                  min={0}
                  max={720}
                  value={backupAutoValue}
                  onChange={(e) => setBackupAutoValue(Math.max(0, Number(e.target.value || 0)))}
                  disabled={busy}
                />
              </label>
              <label className="field" style={{ minWidth: 160 }}>
                <span>{t("tools.backup.fields.customUnit")}</span>
                <select value={backupAutoUnit} onChange={(e) => setBackupAutoUnit(e.target.value as "hours" | "days")} disabled={busy}>
                  <option value="hours">{t("tools.backup.units.hours")}</option>
                  <option value="days">{t("tools.backup.units.days")}</option>
                </select>
              </label>
              <label className="field" style={{ minWidth: 280 }}>
                <span className="checkbox-row">
                  <input
                    type="checkbox"
                    checked={backupAutoIncludeLB}
                    onChange={(e) => setBackupAutoIncludeLB(e.target.checked)}
                    disabled={busy}
                  />
                  {t("tools.backup.fields.autoIncludeLbSnapshots")}
                </span>
              </label>
              <button className="btn btn-primary" onClick={() => void onSaveBackupScheduleFromInput()} disabled={busy}>
                {t("tools.backup.actions.saveSchedule")}
              </button>
            </div>
            <div className="inline-actions" style={{ marginTop: 8 }}>
              <span className="page-note">
                {t("tools.backup.labels.currentScheduleHours", { value: backupAutoIntervalHours })}
              </span>
              {backupAutoLastRunAt ? (
                <span className="page-note">{t("tools.backup.labels.lastAutoRunAt", { value: formatDayHourMinute(backupAutoLastRunAt) })}</span>
              ) : null}
            </div>
          </div>

          <div className="inline-actions" style={{ marginTop: 10 }}>
            <span className="page-note">
              {t("tools.backup.labels.lbDetected", { count: backupLBNodes.length })}
            </span>
            {backupLastRestoreAt ? (
              <span className="page-note">{t("tools.backup.labels.lastRestoreAt", { value: formatDayHourMinute(backupLastRestoreAt) })}</span>
            ) : null}
          </div>

          <div className="card" style={{ marginTop: 12 }}>
            <div className="page-header" style={{ marginTop: 0, marginBottom: 8 }}>
              <h4 style={{ margin: 0 }}>{t("tools.backup.sections.restoreLog")}</h4>
              <button
                className="btn btn-secondary"
                type="button"
                onClick={() => {
                  setBackupRestoreLogs([]);
                  if (backupRestoreStatus !== "running") {
                    setBackupRestoreStatus("idle");
                  }
                }}
                disabled={busy}
              >
                {t("common.clear")}
              </button>
            </div>
            <div className="inline-actions" style={{ marginBottom: 8 }}>
              <span className="page-note">{t("tools.backup.labels.restoreStatus", { value: backupRestoreStatusLabel })}</span>
              {backupRestoreJobID ? <span className="page-note">{t("tools.backup.labels.restoreJobId", { value: backupRestoreJobID })}</span> : null}
            </div>
            <textarea className="log-view" value={backupRestoreLogText} readOnly />
          </div>

          {backupWarnings.length ? (
            <div className="card" style={{ marginTop: 12 }}>
              <h4 style={{ marginTop: 0 }}>{t("tools.backup.sections.warnings")}</h4>
              <ul style={{ marginTop: 8, marginBottom: 0 }}>
                {backupWarnings.map((warn, idx) => (
                  <li key={`backup-warn-${idx}`}>{warn}</li>
                ))}
              </ul>
            </div>
          ) : null}

          <div className="table-wrap" style={{ marginTop: 12 }}>
            <table className="table">
              <thead>
                <tr>
                  <th>{t("tools.backup.table.file")}</th>
                  <th>{t("tools.backup.table.size")}</th>
                  <th>{t("tools.backup.table.createdAt")}</th>
                  <th>{t("tools.backup.table.actions")}</th>
                </tr>
              </thead>
              <tbody>
                {backupItems.length ? (
                  backupItems.map((item) => (
                    <tr key={`backup-item-${item.name}`}>
                      <td>{item.name}</td>
                      <td>{formatSizeMB(Number(item.size_bytes || 0))}</td>
                      <td>{formatDayHourMinute(item.modified_at)}</td>
                      <td>
                        <button className="btn btn-secondary" onClick={() => void onDownloadBackup(item)} disabled={busy}>
                          {t("tools.backup.actions.download")}
                        </button>
                        <button className="btn btn-danger" onClick={() => void onDeleteBackup(item)} disabled={busy}>
                          {t("common.delete")}
                        </button>
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={4} className="muted-row">
                      {t("tools.backup.empty.noBackups")}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}
      {activeTab === "ffmpeg" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("tools.ffmpeg.title")}</h3>
          {error ? <p className="error-text">{error}</p> : null}
          <div className="inline-form">
            <label className="field" style={{ minWidth: 260 }}>
              <span>{t("tools.ffmpeg.fields.profile")}</span>
              <select value={selectedFFmpegProfileID} onChange={(e) => setSelectedFFmpegProfileID(e.target.value)}>
                {(ffmpegState?.profiles ?? []).map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-secondary" onClick={() => void onActivateFFmpegProfile()} disabled={busy || !selectedFFmpegProfileID}>
              {t("tools.ffmpeg.actions.setGlobal")}
            </button>
            <button className="btn btn-secondary" onClick={onAddFFmpegProfile} disabled={busy || !ffmpegState}>
              {t("tools.ffmpeg.actions.addProfile")}
            </button>
            <button className="btn btn-secondary" onClick={onDuplicateFFmpegProfile} disabled={busy || !ffmpegState}>
              {t("tools.ffmpeg.actions.duplicateProfile")}
            </button>
            <button
              className="btn btn-danger"
              onClick={() => void onDeleteFFmpegProfile()}
              disabled={busy || !ffmpegState || ffmpegState.profiles.length <= 1 || !selectedFFmpegProfileID}
            >
              {t("tools.ffmpeg.actions.deleteProfile")}
            </button>
            <button className="btn btn-primary" onClick={() => void onSaveFFmpegProfiles()} disabled={busy || !ffmpegState}>
              {t("tools.ffmpeg.actions.saveApplyRestartAll")}
            </button>
            <button className="btn btn-secondary" onClick={() => void onRestartAllStreamsByProfile()} disabled={busy}>
              {t("tools.ffmpeg.actions.restartAllStreams")}
            </button>
            <label className="field" style={{ minWidth: 220 }}>
              <span className="checkbox-row">
                <input
                  type="checkbox"
                  checked={Boolean(ffmpegState?.debug_logs)}
                  onChange={(e) =>
                    setFFmpegState((prev) => (prev ? { ...prev, debug_logs: e.target.checked } : prev))
                  }
                />
                {t("tools.ffmpeg.labels.enableDebugLogs")}
              </span>
            </label>
          </div>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 320 }}>
              <span>{t("tools.ffmpeg.fields.profileName")}</span>
              <input
                value={activeFFmpegProfile?.name ?? ""}
                onChange={(e) =>
                  setFFmpegState((prev) => {
                    if (!prev) return prev;
                    const targetID = selectedFFmpegProfileID || prev.active_profile_id;
                    return {
                      ...prev,
                      profiles: prev.profiles.map((p) =>
                        p.id === targetID ? { ...p, name: e.target.value } : p
                      )
                    };
                  })
                }
              />
            </label>
            <button className="btn btn-secondary" onClick={onAddFFmpegOption} disabled={busy || !activeFFmpegProfile}>
              {t("tools.ffmpeg.actions.addParam")}
            </button>
          </div>

          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead>
                <tr>
                  <th>{t("tools.ffmpeg.columns.drag")}</th>
                  <th>{t("tools.ffmpeg.columns.active")}</th>
                  <th>{t("tools.ffmpeg.columns.param")}</th>
                  <th>{t("tools.ffmpeg.columns.arg")}</th>
                  <th>{t("tools.ffmpeg.columns.value")}</th>
                  <th>{t("tools.ffmpeg.columns.phase")}</th>
                  <th>{t("tools.ffmpeg.columns.action")}</th>
                </tr>
              </thead>
              <tbody>
                {(activeFFmpegProfile?.options ?? []).map((opt) => (
                  <tr
                    key={opt.id}
                    onDragOver={(e) => e.preventDefault()}
                    onDrop={(e) => {
                      e.preventDefault();
                      onReorderFFmpegOption(dragOptionID, opt.id);
                      setDragOptionID("");
                    }}
                  >
                    <td>
                      <button
                        className="btn btn-secondary"
                        type="button"
                        draggable
                        onDragStart={() => setDragOptionID(opt.id)}
                        onDragEnd={() => setDragOptionID("")}
                        title={t("tools.ffmpeg.labels.dragToReorder")}
                      >
                        ::
                      </button>
                    </td>
                    <td>
                      <input
                        type="checkbox"
                        checked={Boolean(opt.enabled)}
                        onChange={(e) => setFFmpegOptionPatch(opt.id, { enabled: e.target.checked })}
                      />
                    </td>
                    <td>
                      <input
                        value={String(opt.label ?? "")}
                        onChange={(e) => setFFmpegOptionPatch(opt.id, { label: e.target.value })}
                      />
                    </td>
                    <td>
                      <input
                        value={String(opt.arg ?? "")}
                        onChange={(e) => setFFmpegOptionPatch(opt.id, { arg: e.target.value })}
                        placeholder={t("tools.ffmpeg.placeholders.arg")}
                      />
                    </td>
                    <td>
                      <input
                        value={String(opt.value ?? "")}
                        onChange={(e) => setFFmpegOptionPatch(opt.id, { value: e.target.value })}
                        placeholder={t("tools.ffmpeg.placeholders.value")}
                      />
                    </td>
                    <td>
                      <select
                        value={opt.phase}
                        onChange={(e) => setFFmpegOptionPatch(opt.id, { phase: e.target.value as "pre_input" | "post_input" })}
                      >
                        <option value="pre_input">pre_input</option>
                        <option value="post_input">post_input</option>
                      </select>
                    </td>
                    <td>
                      <div className="actions">
                        <button className="btn btn-secondary" onClick={() => onMoveFFmpegOption(opt.id, "up")} disabled={busy}>
                          {t("common.up")}
                        </button>
                        <button className="btn btn-secondary" onClick={() => onMoveFFmpegOption(opt.id, "down")} disabled={busy}>
                          {t("common.down")}
                        </button>
                        <button className="btn btn-danger" onClick={() => onRemoveFFmpegOption(opt.id)} disabled={busy}>
                          {t("common.remove")}
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
                {!activeFFmpegProfile?.options?.length ? (
                  <tr>
                    <td colSpan={7} className="muted-row">{t("tools.ffmpeg.empty.noOptions")}</td>
                  </tr>
                ) : null}
              </tbody>
            </table>
          </div>

          <h4 style={{ marginTop: 16 }}>{t("tools.ffmpeg.sections.lbLogs")}</h4>
          <div className="inline-form">
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("tools.ffmpeg.fields.lbNode")}</span>
              <select value={ffmpegLBID} onChange={(e) => setFFmpegLBID(e.target.value)}>
                <option value="">{t("tools.ffmpeg.placeholders.selectLb")}</option>
                {lbNodes.map((n) => (
                  <option key={n.id} value={String(n.id).replace("lb:", "")}>
                    {n.name}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-secondary" onClick={() => void onLoadLBFFmpegLogs()} disabled={busy || !ffmpegLBID}>
              {t("tools.ffmpeg.actions.loadLogs")}
            </button>
          </div>
          <textarea
            value={ffmpegLogs}
            onChange={(e) => setFFmpegLogs(e.target.value)}
            rows={14}
            style={{ width: "100%", marginTop: 8 }}
            placeholder={t("tools.ffmpeg.placeholders.logs")}
          />
        </section>
      ) : null}
      {activeTab === "tmdb" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("tools.tmdb.title")}</h3>
          <p className="page-note">
            {t("tools.tmdb.description")}
          </p>
          {error ? <p className="error-text">{error}</p> : null}

          <div className="inline-form">
            <label className="field">
              <span>{t("tools.tmdb.fields.apiKey")}</span>
              <input
                type="password"
                value={tmdbApiKey}
                onChange={(e) => setTmdbApiKey(e.target.value)}
                placeholder={t("tools.tmdb.placeholders.apiKey")}
                autoComplete="off"
              />
            </label>
            <button className="btn btn-secondary" onClick={() => void onTestTMDBKey()} disabled={busy || (!tmdbApiKey.trim() && !tmdbHasKey)}>
              {tmdbTesting ? t("tools.tmdb.actions.testing") : t("tools.tmdb.actions.test")}
            </button>
            <button className="btn btn-primary" onClick={() => void onSaveTMDBKey()} disabled={busy || !tmdbApiKey.trim()}>
              {t("tools.tmdb.actions.saveKey")}
            </button>
            <button className="btn btn-danger" onClick={() => void onDeleteTMDBKey()} disabled={busy || !tmdbHasKey}>
              {t("tools.tmdb.actions.deleteKey")}
            </button>
          </div>

          <div className="inline-actions" style={{ marginTop: 10 }}>
            <span className="page-note">{t("tools.tmdb.labels.storedKey", { value: tmdbHasKey ? t("common.yes") : t("common.no") })}</span>
            {tmdbKeyHint ? <span className="page-note">{t("tools.tmdb.labels.keyPreview", { value: tmdbKeyHint })}</span> : null}
          </div>

          {tmdbTestResult?.status === "ok" ? (
            <div className="card" style={{ marginTop: 12 }}>
              <h4 style={{ marginTop: 0 }}>{t("tools.tmdb.sections.testResult")}</h4>
              <p className="page-note">{t("tools.tmdb.labels.connectionSuccessful")}</p>
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>{t("tools.tmdb.columns.field")}</th>
                      <th>{t("tools.tmdb.columns.value")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr>
                      <td>secure_base_url</td>
                      <td>{String(tmdbTestResult.images?.secure_base_url ?? "-")}</td>
                    </tr>
                    <tr>
                      <td>poster_sizes</td>
                      <td>{Array.isArray(tmdbTestResult.images?.poster_sizes) ? tmdbTestResult.images.poster_sizes.join(", ") : "-"}</td>
                    </tr>
                    <tr>
                      <td>backdrop_sizes</td>
                      <td>{Array.isArray(tmdbTestResult.images?.backdrop_sizes) ? tmdbTestResult.images.backdrop_sizes.join(", ") : "-"}</td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>
          ) : null}
        </section>
      ) : null}
      {backupRestoreWaitModalOpen ? (
        <div
          className="modal-overlay"
          onClick={() => {
            if (backupRestoreStatus !== "running") setBackupRestoreWaitModalOpen(false);
          }}
        >
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{t("tools.backup.modal.title")}</h3>
            </div>
            <div className="modal-body">
              <p className="page-note" style={{ marginTop: 0 }}>{t("tools.backup.modal.waiting")}</p>
            </div>
            <div className="actions">
              {backupRestoreStatus === "running" ? (
                <button className="btn btn-secondary" type="button" disabled>
                  {t("tools.backup.modal.waitButton")}
                </button>
              ) : (
                <button className="btn btn-primary" type="button" onClick={() => setBackupRestoreWaitModalOpen(false)}>
                  {t("common.close")}
                </button>
              )}
            </div>
          </section>
        </div>
      ) : null}
      {backupRemotePathModalOpen ? (
        <div className="modal-overlay" onClick={() => setBackupRemotePathModalOpen(false)}>
          <section className="modal-card" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{t("tools.backup.modal.remotePathTitle")}</h3>
            </div>
            <div className="modal-body">
              <div className="inline-actions">
                <button className="btn btn-secondary btn-mini" type="button" onClick={() => void onBrowseBackupRemotePath("/")} disabled={busy}>
                  /
                </button>
                <button className="btn btn-secondary btn-mini" type="button" onClick={() => void onBrowseBackupRemotePath(backupRemotePathBrowseParent || "/")} disabled={busy}>
                  ..
                </button>
                <code>{backupRemotePathBrowseCurrent}</code>
              </div>
              <div className="inline-form" style={{ marginTop: 8 }}>
                <label className="field" style={{ minWidth: 280 }}>
                  <span>{t("tools.backup.fields.remoteNewFolder")}</span>
                  <input
                    value={backupRemoteNewFolderName}
                    onChange={(e) => setBackupRemoteNewFolderName(e.target.value)}
                    placeholder={t("tools.backup.placeholders.remoteNewFolder")}
                    disabled={busy}
                  />
                </label>
                <button
                  className="btn btn-secondary"
                  type="button"
                  onClick={() => void onCreateBackupRemoteFolder()}
                  disabled={busy || !backupRemoteNewFolderName.trim()}
                >
                  {t("tools.backup.actions.createRemoteFolder")}
                </button>
              </div>
              <div className="table-wrap" style={{ marginTop: 8, maxHeight: 320, overflow: "auto" }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th>{t("tools.backup.columns.remoteName")}</th>
                      <th>{t("tools.backup.columns.remotePath")}</th>
                      <th>{t("tools.backup.columns.remoteAction")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {backupRemotePathBrowseItems.map((entry) => (
                      <tr key={`backup-remote-path-${entry.path}`}>
                        <td>{entry.is_dir ? `[DIR] ${entry.name}` : entry.name}</td>
                        <td><code>{entry.path}</code></td>
                        <td>
                          {entry.is_dir ? (
                            <button className="btn btn-secondary btn-mini" type="button" onClick={() => void onBrowseBackupRemotePath(entry.path)} disabled={busy}>
                              {t("common.open")}
                            </button>
                          ) : (
                            <div className="inline-actions">
                              <span className="page-note">{t("tools.backup.labels.remoteFile")}</span>
                              <button
                                className="btn btn-secondary btn-mini"
                                type="button"
                                onClick={() => void onDownloadBackupFromRemote(entry)}
                                disabled={busy || !String(entry.name || "").toLowerCase().endsWith(".tar.gz")}
                              >
                                {t("tools.backup.actions.downloadFromRemote")}
                              </button>
                            </div>
                          )}
                        </td>
                      </tr>
                    ))}
                    {backupRemotePathBrowseItems.length <= 0 ? (
                      <tr>
                        <td colSpan={3}>{t("tools.backup.empty.noRemoteFolders")}</td>
                      </tr>
                    ) : null}
                  </tbody>
                </table>
              </div>
            </div>
            <div className="actions">
              <button className="btn btn-secondary" type="button" onClick={() => setBackupRemotePathModalOpen(false)} disabled={busy}>
                {t("common.cancel")}
              </button>
              <button className="btn btn-primary" type="button" onClick={() => void onSelectBackupRemotePath(backupRemotePathBrowseCurrent || "/")} disabled={busy}>
                {t("common.save")}
              </button>
            </div>
          </section>
        </div>
      ) : null}
      {activeTab === "import_db" ? <ImportDBTool /> : null}
      {dialogElement}
    </>
  );
}
