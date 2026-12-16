import { useEffect, useMemo, useState } from "react";
import type { KeyboardEvent, ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { useI18n } from "../i18n";
import { apiGet } from "../lib/api";
import { getRole } from "../lib/auth";
import { formatDateTimeUniversal } from "../lib/datetime";
import { isDisplayDemoLine } from "../lib/lineDisplay";

type Line = {
  id: number;
  owner_reseller_id: number;
  owner_username?: string;
  username: string;
  status: string;
  expires_at?: string;
  max_connections: number;
  created_at?: string;
  last_login_at?: string;
  active_sessions?: number;
  restream_profile?: boolean;
};
type IPPoolEntry = { state: string };
type DNSEntry = { state?: string };
type ManagedUser = { id: number; status?: string };
type Bouquet = {
  id: number;
  name: string;
  content_type: "live" | "vod" | "series" | "radio";
};
type ServerItem = {
  id: string;
  name: string;
  role: string;
  dns?: string;
  status: string;
  public_ip: string;
  cpu_cores?: number;
  cpu_percent?: string;
  ram_used_mb?: number;
  ram_total_mb?: number;
  disk_used_gb?: number;
  disk_total_gb?: number;
  slots_used?: number;
  slots_free?: number;
  slots_total?: number;
  network_in_mbps?: string;
  network_out_mbps?: string;
  bandwidth_mbps?: number;
  open_connections?: number;
  open_connections_max?: number;
  users_total?: number;
  users_online?: number;
  users_offline?: number;
  users_all_total?: number;
  streams_total?: number;
  streams_online?: number;
  streams_offline?: number;
  streams_on_demand?: number;
  ping_ms?: number;
  stream_http_port?: string;
  stream_https_port?: string;
  stream_http_enabled?: boolean;
  stream_https_enabled?: boolean;
  heartbeat_online?: boolean;
  offline_reason?: string;
  last_error?: string;
  last_heartbeat_at?: string;
};
type MetricCard = { label: string; value: string; hint?: string; to: string; icon?: ReactNode };
type DashRange = "1h" | "6h" | "24h";
type DashSample = {
  t: number;
  inMbps: number;
  outMbps: number;
  users: number;
  nodes: Record<string, number>;
};
type DashStats = {
  onlineServers: number;
  serverTotal: number;
  onlineLines: number;
  openConnections: number;
  onDemandStreams: number;
  onlineStreams: number;
  offlineStreams: number;
  moviesTotal: number;
  seriesTotal: number;
  episodesTotal: number;
  radioTotal: number;
  liveChannelsTotal: number;
  totalBandwidthIn: number;
  totalBandwidthOut: number;
  lines: number;
  demoLines: number;
  resellerCount: number;
  resellerActiveCount: number;
  subresellerCount: number;
  subresellerActiveCount: number;
  activePool: number;
  activeDNS: number;
};
type OverviewTab = "expiring" | "expired" | "trial" | "restreaming";
type SortDirection = "asc" | "desc";
type StreamItem = {
  id: number;
  name?: string;
  stream_type?: string;
  bouquet_id?: number;
  logo_url?: string;
  notes?: string;
  runtime_status?: string;
  on_demand?: boolean;
};
type DashboardMediaItem = {
  id: number;
  name: string;
  poster_url: string;
  description: string;
  genres: string;
  rating: string;
};

function splitBandwidthValue(raw: string): { numberPart: string; unitPart: string | null } {
  const value = String(raw || "").trim();
  if (!value.toLowerCase().endsWith("mbps")) {
    return { numberPart: value, unitPart: null };
  }
  const withoutUnit = value.slice(0, -4).trim();
  if (!withoutUnit) return { numberPart: value, unitPart: null };
  return { numberPart: withoutUnit, unitPart: "Mbps" };
}

function getStreamRuntimeState(row: Pick<StreamItem, "runtime_status" | "on_demand">): "online" | "on_demand" | "offline" {
  const runtime = String(row.runtime_status || "").toLowerCase();
  const running = runtime === "running" || runtime === "restarting" || runtime === "switching_source";
  if (running) return "online";
  if (runtime === "on_demand_forced") return "on_demand";
  if (Boolean(row.on_demand)) return "on_demand";
  return "offline";
}

function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 0;
  if (value < 0) return 0;
  if (value > 100) return 100;
  return value;
}

function parsePercent(raw?: string): number | null {
  if (!raw) return null;
  const cleaned = raw.replace("%", "").trim();
  const parsed = Number(cleaned);
  if (!Number.isFinite(parsed)) return null;
  return clampPercent(parsed);
}

function parseNumberOrZero(raw?: string | number): number {
  const parsed = Number(raw);
  if (!Number.isFinite(parsed) || parsed <= 0) return 0;
  return parsed;
}

function pickMetaString(...values: unknown[]): string {
  for (const value of values) {
    const candidate = String(value ?? "").trim();
    if (candidate) return candidate;
  }
  return "";
}

function parseStreamNotesMeta(raw?: string): { description: string; genres: string; rating: string } {
  const fallback = { description: "", genres: "", rating: "" };
  const trimmed = String(raw || "").trim();
  if (!trimmed) return fallback;
  try {
    const parsed = JSON.parse(trimmed) as Record<string, unknown>;
    let meta: Record<string, unknown> = parsed;
    const nested = parsed?.metadata;
    if (typeof nested === "string" && nested.trim()) {
      try {
        const nestedParsed = JSON.parse(nested) as Record<string, unknown>;
        meta = { ...meta, ...nestedParsed };
      } catch {
        // keep parent metadata
      }
    } else if (nested && typeof nested === "object") {
      meta = { ...meta, ...(nested as Record<string, unknown>) };
    }
    const description = pickMetaString(meta.plot, meta.overview, meta.description, meta.notes_text);
    const genres = pickMetaString(meta.genres, meta.genre);
    const rating = pickMetaString(meta.rating, meta.vote_average);
    return { description, genres, rating };
  } catch {
    return fallback;
  }
}

function extractSeriesEpisodesCount(raw?: string): number {
  const trimmed = String(raw || "").trim();
  if (!trimmed) return 0;
  try {
    const parsed = JSON.parse(trimmed) as Record<string, unknown>;
    let meta: Record<string, unknown> = parsed;
    const nested = parsed?.metadata;
    if (typeof nested === "string" && nested.trim()) {
      try {
        meta = { ...meta, ...(JSON.parse(nested) as Record<string, unknown>) };
      } catch {
        // ignore broken nested metadata
      }
    } else if (nested && typeof nested === "object") {
      meta = { ...meta, ...(nested as Record<string, unknown>) };
    }
    const seasons = Array.isArray(meta.seasons) ? meta.seasons : [];
    let episodes = 0;
    for (const season of seasons) {
      if (!season || typeof season !== "object") continue;
      const rows = Array.isArray((season as { episodes?: unknown }).episodes) ? (season as { episodes: unknown[] }).episodes : [];
      episodes += rows.length;
    }
    return episodes;
  } catch {
    return 0;
  }
}

function parseDateTimeMs(raw?: string): number | null {
  const trimmed = String(raw || "").trim();
  if (!trimmed) return null;
  const direct = Date.parse(trimmed);
  if (Number.isFinite(direct)) return direct;
  const spaced = trimmed.includes(" ") && !trimmed.includes("T")
    ? trimmed.replace(" ", "T")
    : trimmed;
  const parsedSpaced = Date.parse(spaced);
  if (Number.isFinite(parsedSpaced)) return parsedSpaced;
  const hasTZ = /([zZ]|[+-]\d{2}:?\d{2})$/.test(spaced);
  if (!hasTZ) {
    const withZ = `${spaced}Z`;
    const parsedWithZ = Date.parse(withZ);
    if (Number.isFinite(parsedWithZ)) return parsedWithZ;
  }
  return null;
}

const SAMPLE_KEY = "kalyx.dash.samples.v1";
const REFRESH_KEY = "kalyx.dash.refreshSec";
const SAMPLE_MAX_AGE = 24 * 60 * 60 * 1000;
const SAMPLE_GAP = 60 * 1000;
const SAMPLE_CAP = 1440;

function loadSamples(): DashSample[] {
  try {
    const raw = window.localStorage.getItem(SAMPLE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw) as DashSample[];
    if (!Array.isArray(parsed)) return [];
    const now = Date.now();
    return parsed
      .filter((item) => item && typeof item.t === "number" && now - item.t <= SAMPLE_MAX_AGE && item.nodes && typeof item.nodes === "object")
      .slice(-SAMPLE_CAP);
  } catch {
    return [];
  }
}

function loadRefreshSeconds(): number {
  try {
    const parsed = Number(window.localStorage.getItem(REFRESH_KEY));
    if (parsed >= 1 && parsed <= 5) return Math.round(parsed);
  } catch {
    // keep the default
  }
  return 2;
}

function saveSamples(items: DashSample[]) {
  try {
    window.localStorage.setItem(SAMPLE_KEY, JSON.stringify(items));
  } catch {
    // The chart still works for this visit if the browser refuses the write.
  }
}

function formatCount(value: number): string {
  return Math.round(value).toLocaleString();
}

function formatMbps(value: number): string {
  const rounded = Math.round(value * 10) / 10;
  return `${rounded.toLocaleString()} Mbps`;
}

function formatAxis(mbps: number): string {
  if (mbps >= 1000) {
    const gbps = mbps / 1000;
    const shown = gbps >= 10 ? Math.round(gbps) : Math.round(gbps * 10) / 10;
    return `${shown} Gbps`;
  }
  if (mbps >= 10) return `${Math.round(mbps)} Mbps`;
  return `${Math.round(mbps * 10) / 10} Mbps`;
}

function formatClock(ts: number): string {
  return new Date(ts).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

function niceAxisMax(value: number): number {
  if (value <= 1) return 1;
  const padded = value * 1.15;
  const pow = Math.pow(10, Math.floor(Math.log10(padded)));
  const n = padded / pow;
  const step = n <= 1 ? 1 : n <= 2 ? 2 : n <= 5 ? 5 : 10;
  return step * pow;
}

function scaledPath(values: number[], width: number, height: number, max: number): string {
  const span = Math.max(max, 0.001);
  const step = values.length > 1 ? width / (values.length - 1) : width;
  return values.map((value, index) => {
    const x = values.length > 1 ? index * step : 0;
    const y = 2 + (1 - Math.min(Math.max(value, 0), span) / span) * (height - 4);
    return `${index === 0 ? "M" : "L"}${x.toFixed(1)},${y.toFixed(1)}`;
  }).join(" ");
}

function pressable(onOpen: () => void) {
  return {
    onClick: onOpen,
    onKeyDown: (event: KeyboardEvent<HTMLElement>) => {
      if (event.key === "Enter" || event.key === " ") {
        event.preventDefault();
        onOpen();
      }
    },
    role: "button" as const,
    tabIndex: 0
  };
}

function DashIcon({ name }: { name: "servers" | "users" | "play" | "live" | "film" | "series" | "episodes" | "radio" | "down" | "up" | "link" | "pool" }) {
  const common = {
    width: 18,
    height: 18,
    viewBox: "0 0 24 24",
    fill: "none",
    stroke: "currentColor",
    strokeWidth: 1.8,
    strokeLinecap: "round" as const,
    strokeLinejoin: "round" as const,
    "aria-hidden": true
  };
  if (name === "servers") {
    return <svg {...common}><rect x="3" y="4" width="18" height="6" rx="1.5" /><rect x="3" y="14" width="18" height="6" rx="1.5" /><path d="M7 7h.01M7 17h.01" /></svg>;
  }
  if (name === "users") {
    return <svg {...common}><path d="M16 21v-2a4 4 0 0 0-4-4H7a4 4 0 0 0-4 4v2" /><circle cx="9.5" cy="7" r="3" /><path d="M22 21v-2a4 4 0 0 0-3-3.87M16 4.13a4 4 0 0 1 0 7.75" /></svg>;
  }
  if (name === "play") {
    return <svg {...common}><circle cx="12" cy="12" r="9" /><path d="M10 9l6 3-6 3z" /></svg>;
  }
  if (name === "live") {
    return <svg {...common}><path d="M5 9a7 7 0 0 1 0 6M19 9a7 7 0 0 0 0 6M8.5 10.5a3.5 3.5 0 0 1 0 3M15.5 10.5a3.5 3.5 0 0 0 0 3" /><circle cx="12" cy="12" r="1" fill="currentColor" /></svg>;
  }
  if (name === "film") {
    return <svg {...common}><rect x="3" y="5" width="18" height="14" rx="2" /><path d="M7 5v14M17 5v14M3 9h4M3 15h4M17 9h4M17 15h4" /></svg>;
  }
  if (name === "series") {
    return <svg {...common}><rect x="3" y="4" width="13" height="16" rx="2" /><path d="M16 8h5v12H16M7 9h6M7 13h6" /></svg>;
  }
  if (name === "episodes") {
    return <svg {...common}><path d="M4 6h16M4 12h16M4 18h10" /></svg>;
  }
  if (name === "radio") {
    return <svg {...common}><circle cx="12" cy="12" r="2" /><path d="M8 16a5 5 0 0 1 0-8M16 8a5 5 0 0 1 0 8M5 19a9 9 0 0 1 0-14M19 5a9 9 0 0 1 0 14" /></svg>;
  }
  if (name === "down") {
    return <svg {...common}><path d="M12 4v12M7 11l5 5 5-5M5 20h14" /></svg>;
  }
  if (name === "up") {
    return <svg {...common}><path d="M12 20V8M7 13l5-5 5 5M5 4h14" /></svg>;
  }
  if (name === "pool") {
    return <svg {...common}><circle cx="12" cy="12" r="9" /><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18" /></svg>;
  }
  return <svg {...common}><path d="M10 13a5 5 0 0 0 7.5.5l2-2a5 5 0 0 0-7-7l-1.2 1.2" /><path d="M14 11a5 5 0 0 0-7.5-.5l-2 2a5 5 0 0 0 7 7l1.2-1.2" /></svg>;
}

function Sparkline({ values, color, gradientId }: { values: number[]; color: string; gradientId: string }) {
  const width = 128;
  const height = 46;
  const series = values.length >= 2 ? values : [values[0] ?? 0, values[0] ?? 0];
  const max = Math.max(...series, 0.001);
  const line = scaledPath(series, width, height, max);
  const area = `${line} L${width},${height} L0,${height} Z`;
  return (
    <svg className="dash-spark" viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" aria-hidden="true">
      <defs>
        <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={color} stopOpacity="0.45" />
          <stop offset="100%" stopColor={color} stopOpacity="0" />
        </linearGradient>
      </defs>
      <path d={area} fill={`url(#${gradientId})`} />
      <path d={line} fill="none" stroke={color} strokeWidth="1.6" vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

function BandwidthChart({ points }: { points: DashSample[] }) {
  const width = 360;
  const height = 148;
  const seriesIn = points.map((point) => point.inMbps);
  const seriesOut = points.map((point) => point.outMbps);
  const incoming = seriesIn.length >= 2 ? seriesIn : [seriesIn[0] ?? 0, seriesIn[0] ?? 0];
  const outgoing = seriesOut.length >= 2 ? seriesOut : [seriesOut[0] ?? 0, seriesOut[0] ?? 0];
  const max = niceAxisMax(Math.max(...incoming, ...outgoing, 1));
  const lineIn = scaledPath(incoming, width, height, max);
  const lineOut = scaledPath(outgoing, width, height, max);
  const first = points[0]?.t ?? Date.now();
  const middle = points[Math.floor((points.length - 1) / 2)]?.t ?? first;
  const last = points[points.length - 1]?.t ?? first;
  return (
    <div className="dash-chart">
      <div className="dash-yaxis">
        {[1, 0.75, 0.5, 0.25, 0].map((factor) => <span key={factor}>{formatAxis(max * factor)}</span>)}
      </div>
      <div className="dash-plot">
        <svg viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" aria-hidden="true">
          <defs>
            <linearGradient id="dash-fill-in" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="#3b82f6" stopOpacity="0.35" />
              <stop offset="100%" stopColor="#3b82f6" stopOpacity="0" />
            </linearGradient>
            <linearGradient id="dash-fill-out" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="#22d3ee" stopOpacity="0.28" />
              <stop offset="100%" stopColor="#22d3ee" stopOpacity="0" />
            </linearGradient>
          </defs>
          {[0, 0.25, 0.5, 0.75, 1].map((factor) => (
            <line key={factor} x1="0" x2={width} y1={height * factor} y2={height * factor} stroke="#24324d" strokeWidth="1" vectorEffect="non-scaling-stroke" />
          ))}
          <path d={`${lineIn} L${width},${height} L0,${height} Z`} fill="url(#dash-fill-in)" />
          <path d={`${lineOut} L${width},${height} L0,${height} Z`} fill="url(#dash-fill-out)" />
          <path d={lineIn} fill="none" stroke="#3b82f6" strokeWidth="1.7" vectorEffect="non-scaling-stroke" />
          <path d={lineOut} fill="none" stroke="#22d3ee" strokeWidth="1.7" vectorEffect="non-scaling-stroke" />
        </svg>
        <div className="dash-xaxis">
          <span>{formatClock(first)}</span>
          <span>{formatClock(middle)}</span>
          <span>{formatClock(last)}</span>
        </div>
      </div>
    </div>
  );
}

function ContentDonut({ slices }: { slices: Array<{ value: number; color: string }> }) {
  const total = slices.reduce((sum, slice) => sum + Math.max(0, slice.value), 0);
  const radius = 36;
  const circumference = 2 * Math.PI * radius;
  let offset = 0;
  return (
    <svg className="dash-donut" viewBox="0 0 100 100" aria-hidden="true">
      <circle cx="50" cy="50" r={radius} fill="none" stroke="#1c2740" strokeWidth="12" />
      {total > 0 ? slices.map((slice, index) => {
        const length = (Math.max(0, slice.value) / total) * circumference;
        const node = (
          <circle
            key={`${slice.color}-${index}`}
            cx="50"
            cy="50"
            r={radius}
            fill="none"
            stroke={slice.color}
            strokeWidth="12"
            strokeDasharray={`${length} ${circumference - length}`}
            strokeDashoffset={-offset}
            transform="rotate(-90 50 50)"
          />
        );
        offset += length;
        return node;
      }) : null}
    </svg>
  );
}

function UsageMeter({ label, percent, tone }: { label: string; percent: number | null; tone: "cpu" | "ram" | "disk" }) {
  const value = percent == null ? 0 : clampPercent(percent);
  return (
    <div className="dash-meter">
      <div className="dash-meter-top">
        <span>{label}</span>
        <strong>{percent == null ? "-" : `${Math.round(value)}%`}</strong>
      </div>
      <div className="dash-meter-track">
        <span className={`dash-meter-fill tone-${tone}`} style={{ width: `${value}%` }} />
      </div>
    </div>
  );
}

export default function DashboardPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [lines, setLines] = useState<Line[]>([]);
  const [bouquets, setBouquets] = useState<Bouquet[]>([]);
  const [pool, setPool] = useState<IPPoolEntry[]>([]);
  const [dnsEntries, setDNSEntries] = useState<DNSEntry[]>([]);
  const [servers, setServers] = useState<ServerItem[]>([]);
  const [streams, setStreams] = useState<StreamItem[]>([]);
  const [resellerCount, setResellerCount] = useState(0);
  const [resellerActiveCount, setResellerActiveCount] = useState(0);
  const [subresellerCount, setSubresellerCount] = useState(0);
  const [subresellerActiveCount, setSubresellerActiveCount] = useState(0);
  const [error, setError] = useState("");
  const [overviewTab, setOverviewTab] = useState<OverviewTab>("expiring");
  const [expirationSort, setExpirationSort] = useState<SortDirection>("asc");
  const [samples, setSamples] = useState<DashSample[]>(() => loadSamples());
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [refreshSeconds, setRefreshSeconds] = useState(loadRefreshSeconds);
  const [range, setRange] = useState<DashRange>("24h");
  const role = getRole();
  const canViewRestreamingTab = role === "ADMIN";

  useEffect(() => {
    let mounted = true;
    let busy = false;
    async function load() {
      if (busy) return;
      busy = true;
      try {
        const [linesResp, streamsResp, bouquetsResp] = await Promise.all([
          apiGet<{ items: Line[] }>("/api/lines?limit=all"),
          apiGet<{ items: StreamItem[] }>("/api/streams?include_disabled=1"),
          apiGet<{ items: Bouquet[] }>("/api/bouquets?include_disabled=1")
        ]);
        if (!mounted) return;
        setLines(linesResp.items ?? []);
        setStreams(streamsResp.items ?? []);
        setBouquets(bouquetsResp.items ?? []);

        if (role === "ADMIN") {
          const [poolResp, serversResp, dnsResp, resellerResp, subResp] = await Promise.all([
            apiGet<{ items: IPPoolEntry[] }>("/api/admin/ip-pool"),
            apiGet<{ items: ServerItem[] }>("/api/admin/servers"),
            apiGet<{ items: DNSEntry[] }>("/api/admin/dns-pool"),
            apiGet<{ items: ManagedUser[] }>("/api/admin/users?role=RESELLER"),
            apiGet<{ items: ManagedUser[] }>("/api/admin/users?role=SUBRESELLER")
          ]);
          if (!mounted) return;
          setPool(poolResp.items ?? []);
          setServers(serversResp.items ?? []);
          setDNSEntries(dnsResp.items ?? []);
          const resellerItems = Array.isArray(resellerResp.items) ? resellerResp.items : [];
          const subresellerItems = Array.isArray(subResp.items) ? subResp.items : [];
          setResellerCount(resellerItems.length);
          setResellerActiveCount(resellerItems.filter((item) => String(item.status || "").toUpperCase() === "ACTIVE").length);
          setSubresellerCount(subresellerItems.length);
          setSubresellerActiveCount(subresellerItems.filter((item) => String(item.status || "").toUpperCase() === "ACTIVE").length);
        } else if (role === "RESELLER" || role === "SUBRESELLER") {
          try {
            if (role === "RESELLER") {
              const subResp = await apiGet<{ items: ManagedUser[] }>("/api/admin/users?role=SUBRESELLER");
              if (!mounted) return;
              const items = Array.isArray(subResp.items) ? subResp.items : [];
              setSubresellerCount(items.length);
              setSubresellerActiveCount(items.filter((item) => String(item.status || "").toUpperCase() === "ACTIVE").length);
            } else {
              setSubresellerCount(0);
              setSubresellerActiveCount(0);
            }
            setResellerCount(0);
            setResellerActiveCount(0);
            setDNSEntries([]);
          } catch {
            if (!mounted) return;
            setSubresellerCount(0);
            setSubresellerActiveCount(0);
          }
        }
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : t("dashboard.errors.loadFailed"));
      } finally {
        busy = false;
      }
    }
    void load();
    if (!autoRefresh) {
      return () => {
        mounted = false;
      };
    }
    const timerID = window.setInterval(() => {
      void load();
    }, refreshSeconds * 1000);
    return () => {
      mounted = false;
      window.clearInterval(timerID);
    };
  }, [role, t, autoRefresh, refreshSeconds]);

  useEffect(() => {
    if (role !== "ADMIN" || servers.length === 0) return;
    setSamples((prev) => {
      const now = Date.now();
      const fresh = prev.filter((item) => now - item.t <= SAMPLE_MAX_AGE);
      const last = fresh[fresh.length - 1];
      if (last && now - last.t < SAMPLE_GAP) {
        return fresh.length === prev.length ? prev : fresh;
      }
      const nodes: Record<string, number> = {};
      let inMbps = 0;
      let outMbps = 0;
      for (const server of servers) {
        const outgoing = parseNumberOrZero(server.network_out_mbps);
        inMbps += parseNumberOrZero(server.network_in_mbps);
        outMbps += outgoing;
        nodes[server.id] = outgoing;
      }
      const main = servers.find((server) => server.id === "main");
      const next = [...fresh, {
        t: now,
        inMbps,
        outMbps,
        users: Math.max(0, Number(main?.users_online ?? 0)),
        nodes
      }].slice(-SAMPLE_CAP);
      saveSamples(next);
      return next;
    });
  }, [role, servers]);

  useEffect(() => {
    if (!canViewRestreamingTab && overviewTab === "restreaming") {
      setOverviewTab("expiring");
    }
  }, [canViewRestreamingTab, overviewTab]);

  const dashboardModel = useMemo(() => {
    const demoLines = lines.filter((line) => isDisplayDemoLine(line.status, line.expires_at)).length;
    const lineOnlineFallback = lines.filter((line) => Number(line.active_sessions ?? 0) > 0).length;
    const lineConnectionsFallback = lines.reduce((sum, line) => sum + Math.max(0, Number(line.active_sessions ?? 0)), 0);
    const mainServer = servers.find((server) => server.id === "main");
    const onlineLines = Math.max(0, Number(mainServer?.users_online ?? lineOnlineFallback));
    const openConnections = Math.max(0, Number(mainServer?.open_connections ?? lineConnectionsFallback));
    const totalBandwidthIn = servers.reduce((sum, server) => sum + parseNumberOrZero(server.network_in_mbps), 0);
    const totalBandwidthOut = servers.reduce((sum, server) => sum + parseNumberOrZero(server.network_out_mbps), 0);
    const bouquetTypeByID = new Map<number, string>();
    for (const bouquet of bouquets) {
      const id = Number(bouquet.id || 0);
      if (id <= 0) continue;
      bouquetTypeByID.set(id, String(bouquet.content_type || "").toLowerCase());
    }
    let onlineStreams = 0;
    let onDemandStreams = 0;
    let offlineStreams = 0;
    let moviesTotal = 0;
    let seriesTotal = 0;
    let radioTotal = 0;
    let liveChannelsTotal = 0;
    let episodesTotal = 0;
    for (const item of streams) {
      const contentType = bouquetTypeByID.get(Number(item.bouquet_id || 0));
      if (contentType === "live") liveChannelsTotal += 1;
      if (contentType === "vod") moviesTotal += 1;
      if (contentType === "series") {
        seriesTotal += 1;
        episodesTotal += extractSeriesEpisodesCount(item.notes);
      }
      if (contentType === "radio") radioTotal += 1;
      const state = getStreamRuntimeState(item);
      if (state === "online") {
        onlineStreams += 1;
        continue;
      }
      if (state === "on_demand") {
        onDemandStreams += 1;
        continue;
      }
      if (state === "offline") {
        offlineStreams += 1;
        continue;
      }
    }
    const onlineServers = servers.filter((server) => server.status === "ONLINE" || server.status === "ACTIVE").length;
    const offlineServers = Math.max(servers.length - onlineServers, 0);
    const activePool = pool.filter((entry) => entry.state === "ACTIVE").length;
    const activeDNS = dnsEntries.filter((entry) => String(entry.state || "").toUpperCase() === "ACTIVE").length;
    const stats: DashStats = {
      onlineServers,
      serverTotal: servers.length,
      onlineLines,
      openConnections,
      onDemandStreams,
      onlineStreams,
      offlineStreams,
      moviesTotal,
      seriesTotal,
      episodesTotal,
      radioTotal,
      liveChannelsTotal,
      totalBandwidthIn,
      totalBandwidthOut,
      lines: lines.length,
      demoLines,
      resellerCount,
      resellerActiveCount,
      subresellerCount,
      subresellerActiveCount,
      activePool,
      activeDNS
    };
    if (role === "RESELLER" || role === "SUBRESELLER") {
      return {
        stats,
        cards: [
        { label: t("dashboard.kpi.openConnections"), value: String(openConnections), to: "/lines?session=ONLINE" },
        { label: t("dashboard.kpi.onlineUsers"), value: String(onlineLines), to: "/lines?session=ONLINE" },
        { label: t("dashboard.kpi.lines"), value: String(lines.length), hint: t("dashboard.hint.demo", { count: demoLines }), to: "/lines" },
        { label: t("dashboard.kpi.channels"), value: String(liveChannelsTotal), to: "/streams" },
        { label: t("dashboard.kpi.movies"), value: String(moviesTotal), to: "/vod" },
        { label: t("dashboard.kpi.series"), value: String(seriesTotal), to: "/series" },
        { label: t("dashboard.kpi.episodes"), value: String(episodesTotal), to: "/series" },
        { label: t("dashboard.kpi.radioStations"), value: String(radioTotal), to: "/catalog/radio" },
        {
          label: role === "RESELLER" ? t("dashboard.kpi.subresellers") : t("dashboard.kpi.myAccount"),
          value: role === "RESELLER" ? String(subresellerCount) : "-",
          hint: role === "RESELLER" ? t("dashboard.hint.active", { count: subresellerActiveCount }) : undefined,
          to: role === "RESELLER" ? "/resellers" : "/lines"
        }
      ] as MetricCard[]
      };
    }
    return {
      stats,
      cards: [
      { label: t("dashboard.kpi.openConnections"), value: String(openConnections), to: "/lines?session=ONLINE" },
      { label: t("dashboard.kpi.onlineUsers"), value: String(onlineLines), to: "/lines?session=ONLINE" },
      { label: t("dashboard.kpi.onlineStreams"), value: String(onlineStreams), hint: `${t("streams.kpi.onDemand")}: ${onDemandStreams}`, to: "/streams?state=online" },
      { label: t("streams.kpi.onDemand"), value: String(onDemandStreams), to: "/streams?state=on_demand" },
      { label: t("dashboard.kpi.offlineStreams"), value: String(offlineStreams), to: "/streams?state=offline" },
      { label: t("dashboard.kpi.bandwidthInput"), value: `${Math.round(totalBandwidthIn * 100) / 100} Mbps`, to: "/infrastructure/servers" },
      { label: t("dashboard.kpi.bandwidthOutput"), value: `${Math.round(totalBandwidthOut * 100) / 100} Mbps`, to: "/infrastructure/servers" },
      { label: t("dashboard.kpi.lines"), value: String(lines.length), hint: t("dashboard.hint.demo", { count: demoLines }), to: "/lines" },
      { label: t("dashboard.kpi.channels"), value: String(liveChannelsTotal), to: "/streams" },
      { label: t("dashboard.kpi.movies"), value: String(moviesTotal), to: "/vod" },
      { label: t("dashboard.kpi.series"), value: String(seriesTotal), to: "/series" },
      { label: t("dashboard.kpi.episodes"), value: String(episodesTotal), to: "/series" },
      { label: t("dashboard.kpi.radioStations"), value: String(radioTotal), to: "/catalog/radio" },
      { label: t("dashboard.kpi.servers"), value: String(servers.length), hint: t("dashboard.hint.serverHealth", { online: onlineServers, offline: offlineServers }), to: "/infrastructure/servers" },
      {
        label: t("dashboard.kpi.resellers"),
        value: String(resellerCount),
        hint: t("dashboard.hint.resellerSub", { active: resellerActiveCount, sub: subresellerCount, subActive: subresellerActiveCount }),
        to: "/resellers"
      },
      { label: t("dashboard.kpi.restreamUrls"), value: "0", to: "/catalog/restreams" },
      { label: t("dashboard.kpi.ipPoolActive"), value: String(activePool), hint: t("dashboard.hint.dnsActive", { count: activeDNS }), to: "/infrastructure/ip-pool" }
    ] as MetricCard[]
    };
  }, [lines, streams, servers, pool, dnsEntries, bouquets, role, resellerCount, resellerActiveCount, subresellerCount, subresellerActiveCount, t]);
  const metricCards = dashboardModel.cards;
  const dashStats = dashboardModel.stats;

  const chartPoints = useMemo(() => {
    const now = Date.now();
    const windowMs = range === "1h" ? 60 * 60 * 1000 : range === "6h" ? 6 * 60 * 60 * 1000 : 24 * 60 * 60 * 1000;
    const history = samples.filter((sample) => now - sample.t <= windowMs);
    if (role !== "ADMIN" || servers.length === 0) return history;
    const nodes: Record<string, number> = {};
    let inMbps = 0;
    let outMbps = 0;
    for (const server of servers) {
      const outgoing = parseNumberOrZero(server.network_out_mbps);
      inMbps += parseNumberOrZero(server.network_in_mbps);
      outMbps += outgoing;
      nodes[server.id] = outgoing;
    }
    const main = servers.find((server) => server.id === "main");
    const live: DashSample = {
      t: now,
      inMbps,
      outMbps,
      users: Math.max(0, Number(main?.users_online ?? 0)),
      nodes
    };
    const last = history[history.length - 1];
    if (last && now - last.t < 5000) return [...history.slice(0, -1), live];
    return [...history, live];
  }, [samples, range, servers, role]);

  const userDelta = useMemo(() => {
    if (samples.length < 2) return null;
    const newest = samples[samples.length - 1];
    const target = newest.t - 60 * 60 * 1000;
    let baseline = samples[0];
    for (const sample of samples) {
      if (sample.t <= target) baseline = sample;
    }
    if (newest.t - baseline.t < 2 * 60 * 1000 || baseline.users <= 0) return null;
    return ((newest.users - baseline.users) / baseline.users) * 100;
  }, [samples]);

  const latestMovies = useMemo<DashboardMediaItem[]>(() => {
    const vodBouquetIDs = new Set(
      bouquets
        .filter((item) => String(item.content_type || "").toLowerCase() === "vod")
        .map((item) => Number(item.id))
        .filter((id) => Number.isFinite(id) && id > 0)
    );
    if (vodBouquetIDs.size <= 0) return [];
    return [...streams]
      .filter((item) => vodBouquetIDs.has(Number(item.bouquet_id)))
      .sort((a, b) => Number(b.id || 0) - Number(a.id || 0))
      .slice(0, 5)
      .map((item) => {
        const meta = parseStreamNotesMeta(item.notes);
        return {
          id: Number(item.id || 0),
          name: String(item.name || `Movie #${item.id}`),
          poster_url: String(item.logo_url || "").trim(),
          description: meta.description || t("dashboard.latest.noTmdbDescription"),
          genres: meta.genres || "-",
          rating: meta.rating || "-"
        };
      });
  }, [bouquets, streams]);

  const latestSeries = useMemo<DashboardMediaItem[]>(() => {
    const seriesBouquetIDs = new Set(
      bouquets
        .filter((item) => String(item.content_type || "").toLowerCase() === "series")
        .map((item) => Number(item.id))
        .filter((id) => Number.isFinite(id) && id > 0)
    );
    if (seriesBouquetIDs.size <= 0) return [];
    return [...streams]
      .filter((item) => seriesBouquetIDs.has(Number(item.bouquet_id)))
      .sort((a, b) => Number(b.id || 0) - Number(a.id || 0))
      .slice(0, 5)
      .map((item) => {
        const meta = parseStreamNotesMeta(item.notes);
        return {
          id: Number(item.id || 0),
          name: String(item.name || `Series #${item.id}`),
          poster_url: String(item.logo_url || "").trim(),
          description: meta.description || t("dashboard.latest.noTmdbDescription"),
          genres: meta.genres || "-",
          rating: meta.rating || "-"
        };
      });
  }, [bouquets, streams, t]);

  const panelReseller = role === "RESELLER" || role === "SUBRESELLER";

  const overviewRows = useMemo(() => {
    const now = Date.now();
    const in7d = now + 7 * 24 * 60 * 60 * 1000;
    const normalizeStatus = (line: Line) => String(line.status || "").trim().toUpperCase();
    const expiresMs = (line: Line) => parseDateTimeMs(line.expires_at) ?? Number.POSITIVE_INFINITY;
    let filtered: Line[];
    if (overviewTab === "expired") {
      filtered = lines.filter((line) => {
        if (normalizeStatus(line) === "EXPIRED") return true;
        if (!line.expires_at) return false;
        const expires = parseDateTimeMs(line.expires_at);
        return expires != null && expires < now;
      });
    } else if (overviewTab === "trial") {
      filtered = lines.filter((line) => isDisplayDemoLine(line.status, line.expires_at));
    } else if (overviewTab === "restreaming") {
      filtered = lines.filter((line) => Boolean(line.restream_profile));
    } else if (panelReseller) {
      filtered = lines
        .filter((line) => {
          if (!line.expires_at) return false;
          const expires = parseDateTimeMs(line.expires_at);
          return expires != null && expires >= now;
        })
        .sort((a, b) => expiresMs(a) - expiresMs(b))
        .slice(0, 20);
    } else {
      filtered = lines.filter((line) => {
        if (!line.expires_at) return false;
        const expires = parseDateTimeMs(line.expires_at);
        if (expires == null) return false;
        return expires >= now && expires <= in7d;
      });
    }

    return [...filtered].sort((a, b) => {
      const left = parseDateTimeMs(a.expires_at) ?? Number.POSITIVE_INFINITY;
      const right = parseDateTimeMs(b.expires_at) ?? Number.POSITIVE_INFINITY;
      return expirationSort === "asc" ? left - right : right - left;
    });
  }, [lines, overviewTab, expirationSort, panelReseller]);

  const tabItems: Array<{ id: OverviewTab; label: string }> = canViewRestreamingTab
    ? [
      { id: "expiring", label: t("dashboard.tabs.expiring") },
      { id: "expired", label: t("dashboard.tabs.expired") },
      { id: "trial", label: t("dashboard.tabs.trial") },
      { id: "restreaming", label: t("dashboard.tabs.restreaming") }
    ]
    : [
      { id: "expiring", label: t("dashboard.tabs.expiring") },
      { id: "expired", label: t("dashboard.tabs.expired") },
      { id: "trial", label: t("dashboard.tabs.trial") }
    ];

  const renderNote = (line: Line) => {
    if (!line.expires_at) return "-";
    const now = Date.now();
    const expires = parseDateTimeMs(line.expires_at);
    if (expires == null) return "-";
    const hoursLeft = Math.floor((expires - now) / (1000 * 60 * 60));
    if (overviewTab === "expired") return t("dashboard.note.expired");
    if (hoursLeft <= 0) return t("dashboard.note.expiringNow");
    if (panelReseller) {
      const days = Math.max(1, Math.ceil((expires - now) / (1000 * 60 * 60 * 24)));
      return t(days === 1 ? "dashboard.note.dayLeft" : "dashboard.note.daysLeft", { days });
    }
    return t("dashboard.note.hoursLeft", { hours: hoursLeft });
  };

  const linePlaybackStatus = (line: Line) => {
    return Number(line.active_sessions ?? 0) > 0 ? "ONLINE" : "OFFLINE";
  };

  const isDemoBadge = (line: Line) => isDisplayDemoLine(line.status, line.expires_at);
  const lineTypeLabel = (line: Line) => {
    if (line.restream_profile) return t("dashboard.lineType.restream");
    return isDemoBadge(line) ? t("dashboard.lineType.demo") : t("dashboard.lineType.paid");
  };

  const lineOwnerLabel = (line: Line) => {
    const ownerName = String(line.owner_username || "").trim();
    if (ownerName) return ownerName;
    if (Number(line.owner_reseller_id) > 0) return `#${line.owner_reseller_id}`;
    return t("dashboard.owner.system");
  };

  const formatExpiration = (value?: string) => {
    if (!panelReseller) return formatDateTimeUniversal(value);
    const expires = parseDateTimeMs(value);
    if (expires == null) return "-";
    const date = new Date(expires);
    const dd = String(date.getDate()).padStart(2, "0");
    const mm = String(date.getMonth() + 1).padStart(2, "0");
    return `${dd}-${mm}-${date.getFullYear()}`;
  };

  const expirationChip = (line: Line) => {
    if (!line.expires_at) return null;
    const now = Date.now();
    const expires = parseDateTimeMs(line.expires_at);
    if (expires == null) return null;
    const diffHours = Math.ceil((expires - now) / (1000 * 60 * 60));
    if (diffHours <= 0 || line.status === "EXPIRED") {
      return <span className="time-left-chip expired">{t("dashboard.expiration.expired")}</span>;
    }
    if (panelReseller) {
      const days = Math.max(1, Math.ceil((expires - now) / (1000 * 60 * 60 * 24)));
      return <span className="time-left-chip days">{t(days === 1 ? "dashboard.expiration.dayLeft" : "dashboard.expiration.daysLeft", { days })}</span>;
    }
    return <span className="time-left-chip">{t("dashboard.expiration.hoursLeft", { hours: diffHours })}</span>;
  };

  const isAdmin = role === "ADMIN";
  const rangeLabel = range === "1h" ? t("dashboard.live.range1h") : range === "6h" ? t("dashboard.live.range6h") : t("dashboard.live.range24h");
  const contentTotal = dashStats.liveChannelsTotal + dashStats.moviesTotal + dashStats.seriesTotal + dashStats.episodesTotal;
  const contentSlices = [
    { label: t("dashboard.kpi.channels"), value: dashStats.liveChannelsTotal, color: "#3b82f6", to: "/streams" },
    { label: t("dashboard.kpi.movies"), value: dashStats.moviesTotal, color: "#8b5cf6", to: "/vod" },
    { label: t("dashboard.kpi.series"), value: dashStats.seriesTotal, color: "#ec4899", to: "/series" },
    { label: t("dashboard.kpi.episodes"), value: dashStats.episodesTotal, color: "#22d3ee", to: "/series" }
  ];
  const userHint = userDelta == null ? undefined : `${userDelta > 0 ? "+" : ""}${userDelta.toFixed(1)}%`;
  const heroCards: Array<{ key: string; accent: string; icon: "servers" | "users" | "play" | "live" | "film" | "series" | "episodes" | "radio" | "down" | "up"; value: string; label: string; hint?: string; hintDown?: boolean; to: string }> = [
    { key: "servers", accent: "green", icon: "servers", value: `${dashStats.onlineServers} / ${dashStats.serverTotal}`, label: t("dashboard.live.serversOnline"), to: "/infrastructure/servers" },
    { key: "users", accent: "blue", icon: "users", value: formatCount(dashStats.onlineLines), label: t("dashboard.kpi.onlineUsers"), hint: userHint, hintDown: (userDelta ?? 0) < 0, to: "/lines?session=ONLINE" },
    { key: "demand", accent: "purple", icon: "play", value: formatCount(dashStats.onDemandStreams), label: t("streams.kpi.onDemand"), to: "/streams?state=on_demand" },
    { key: "live", accent: "cyan", icon: "live", value: formatCount(dashStats.onlineStreams), label: t("dashboard.kpi.onlineStreams"), to: "/streams?state=online" },
    { key: "movies", accent: "violet", icon: "film", value: formatCount(dashStats.moviesTotal), label: t("dashboard.kpi.movies"), to: "/vod" },
    { key: "series", accent: "pink", icon: "series", value: formatCount(dashStats.seriesTotal), label: t("dashboard.kpi.series"), to: "/series" },
    { key: "episodes", accent: "cyan", icon: "episodes", value: formatCount(dashStats.episodesTotal), label: t("dashboard.kpi.episodes"), to: "/series" },
    { key: "radio", accent: "amber", icon: "radio", value: formatCount(dashStats.radioTotal), label: t("dashboard.kpi.radioStations"), to: "/catalog/radio" },
    { key: "in", accent: "green", icon: "down", value: formatMbps(dashStats.totalBandwidthIn), label: t("dashboard.kpi.bandwidthInput"), to: "/infrastructure/servers" },
    { key: "out", accent: "red", icon: "up", value: formatMbps(dashStats.totalBandwidthOut), label: t("dashboard.kpi.bandwidthOutput"), to: "/infrastructure/servers" }
  ];
  const visibleCards: MetricCard[] = isAdmin
    ? [
      { label: t("dashboard.kpi.openConnections"), value: formatCount(dashStats.openConnections), to: "/lines?session=ONLINE", icon: <DashIcon name="link" /> },
      { label: t("dashboard.kpi.onlineUsers"), value: formatCount(dashStats.onlineLines), to: "/lines?session=ONLINE", icon: <DashIcon name="users" /> },
      { label: t("dashboard.kpi.onlineStreams"), value: formatCount(dashStats.onlineStreams), to: "/streams?state=online", icon: <DashIcon name="live" /> },
      { label: t("streams.kpi.onDemand"), value: formatCount(dashStats.onDemandStreams), to: "/streams?state=on_demand", icon: <DashIcon name="play" /> },
      { label: t("dashboard.kpi.offlineStreams"), value: formatCount(dashStats.offlineStreams), to: "/streams?state=offline", icon: <DashIcon name="live" /> },
      { label: t("dashboard.kpi.lines"), value: formatCount(dashStats.lines), hint: t("dashboard.hint.demo", { count: dashStats.demoLines }), to: "/lines", icon: <DashIcon name="users" /> },
      { label: t("dashboard.kpi.channels"), value: formatCount(dashStats.liveChannelsTotal), to: "/streams", icon: <DashIcon name="live" /> },
      { label: t("dashboard.kpi.radioStations"), value: formatCount(dashStats.radioTotal), to: "/catalog/radio", icon: <DashIcon name="radio" /> },
      { label: t("dashboard.kpi.resellers"), value: formatCount(dashStats.resellerCount), hint: t("dashboard.hint.resellerSub", { active: dashStats.resellerActiveCount, sub: dashStats.subresellerCount, subActive: dashStats.subresellerActiveCount }), to: "/resellers", icon: <DashIcon name="users" /> },
      { label: t("dashboard.kpi.restreamUrls"), value: "0", to: "/catalog/restreams", icon: <DashIcon name="link" /> },
      { label: t("dashboard.kpi.ipPoolActive"), value: formatCount(dashStats.activePool), hint: t("dashboard.hint.dnsActive", { count: dashStats.activeDNS }), to: "/infrastructure/ip-pool", icon: <DashIcon name="pool" /> }
    ]
    : metricCards;

  return (
    <div className={isAdmin ? "dash-board" : undefined}>
      <PageHeader
        title={t("dashboard.title")}
        rightSlot={isAdmin ? (
          <div className="dash-toolbar">
            <select className="dash-range" value={range} onChange={(event) => setRange(event.target.value as DashRange)} aria-label={rangeLabel}>
              <option value="1h">{t("dashboard.live.range1h")}</option>
              <option value="6h">{t("dashboard.live.range6h")}</option>
              <option value="24h">{t("dashboard.live.range24h")}</option>
            </select>
            <div className={autoRefresh ? "dash-auto on" : "dash-auto"}>
              <label>
                <input type="checkbox" checked={autoRefresh} onChange={(event) => setAutoRefresh(event.target.checked)} />
                <span className="dash-auto-dot" />
                {t("dashboard.live.autoUpdate")}
              </label>
              <select
                className="dash-refresh"
                value={refreshSeconds}
                disabled={!autoRefresh}
                aria-label={t("dashboard.live.autoUpdate")}
                onChange={(event) => {
                  const next = Math.max(1, Math.min(5, Number(event.target.value) || 2));
                  setRefreshSeconds(next);
                  try {
                    window.localStorage.setItem(REFRESH_KEY, String(next));
                  } catch {
                    // the choice still applies for this visit
                  }
                }}
              >
                {[1, 2, 3, 4, 5].map((seconds) => (
                  <option key={seconds} value={seconds}>{seconds}s</option>
                ))}
              </select>
            </div>
          </div>
        ) : null}
      />
      {isAdmin ? <p className="dash-sub">{t("dashboard.live.subtitle")}</p> : null}
      {error ? <p className="error-text">{error}</p> : null}

      {isAdmin ? (
        <>
          <section className="dash-hero">
            {heroCards.map((card) => (
              <article key={card.key} className={`dash-hero-card accent-${card.accent}`} {...pressable(() => navigate(card.to))} title={card.label}>
                <span className="dash-hero-icon"><DashIcon name={card.icon} /></span>
                <div className="dash-hero-copy">
                  <div className="dash-hero-value">{card.value}</div>
                  <div className="dash-hero-label">{card.label}</div>
                  {card.hint ? <div className={card.hintDown ? "dash-hero-hint down" : "dash-hero-hint"}>{card.hint}</div> : null}
                </div>
              </article>
            ))}
          </section>
          <section className="dash-stage">
            <div className="dash-servers">
              {servers.length ? servers.map((node) => {
                const ramPercent = node.ram_total_mb && node.ram_total_mb > 0 ? ((node.ram_used_mb ?? 0) / node.ram_total_mb) * 100 : null;
                const diskPercent = node.disk_total_gb && node.disk_total_gb > 0 ? ((node.disk_used_gb ?? 0) / node.disk_total_gb) * 100 : null;
                const spark = chartPoints.map((point) => point.nodes[node.id] ?? 0);
                const gradientId = `dash-spark-${node.id.replace(/[^a-zA-Z0-9_-]/g, "")}`;
                return (
                  <article key={node.id} className="card dash-server" {...pressable(() => navigate("/infrastructure/servers"))} title={t("dashboard.lb.openSettings")}>
                    <div className="dash-server-head">
                      <div className="dash-server-title">
                        <span className="dash-node-mark" />
                        <div>
                          <strong>{node.name} <span className="role-badge">{node.role}</span></strong>
                          <div className="lb-card-meta">{node.public_ip || node.dns || "-"}</div>
                        </div>
                      </div>
                      <StatusBadge value={node.status} />
                    </div>
                    <div className="dash-server-body">
                      <div>
                        <UsageMeter label="CPU" percent={parsePercent(node.cpu_percent)} tone="cpu" />
                        <UsageMeter label="RAM" percent={ramPercent} tone="ram" />
                        <UsageMeter label="DISK" percent={diskPercent} tone="disk" />
                      </div>
                      <div className="dash-server-side">
                        <Sparkline values={spark} color="#3b82f6" gradientId={gradientId} />
                        <div className="dash-side-stat">{node.cpu_cores && node.cpu_cores > 0 ? `${node.cpu_cores} cores` : "-"}</div>
                        <div className="dash-side-stat in">{formatMbps(parseNumberOrZero(node.network_in_mbps))}</div>
                        <div className="dash-side-stat out">{formatMbps(parseNumberOrZero(node.network_out_mbps))}</div>
                      </div>
                    </div>
                    <div className="dash-server-foot">
                      <span>Conn: <strong>{node.open_connections ?? 0}{node.open_connections_max && node.open_connections_max > 0 ? ` / ${node.open_connections_max}` : ""}</strong></span>
                      <span>Users: <strong>{node.users_online ?? 0}</strong>{node.id === "main" ? ` / ${node.users_total ?? 0}` : ""}</span>
                      <span>Ping: <strong>{node.ping_ms && node.ping_ms > 0 ? `${node.ping_ms} ms` : "-"}</strong></span>
                      <span
                        className={`heartbeat-icon ${node.heartbeat_online !== false ? "online" : "offline"}`}
                        title={node.heartbeat_online !== false ? t("dashboard.lb.onlineHeartbeat") : node.offline_reason || node.last_error || t("dashboard.lb.offlineHeartbeat")}
                      />
                    </div>
                    {node.role === "LB" ? (
                      <div className="lb-card-meta">{t("dashboard.lb.streams", {
                        online: node.streams_online ?? 0,
                        offline: node.streams_offline ?? 0,
                        ondemand: node.streams_on_demand ?? 0,
                        total: node.streams_total ?? 0
                      })}</div>
                    ) : null}
                  </article>
                );
              }) : (
                <article className="card dash-server" {...pressable(() => navigate("/infrastructure/servers"))}>
                  <strong>{t("dashboard.lb.noNodes")}</strong>
                  <div className="lb-card-meta">{t("dashboard.lb.openServersConfig")}</div>
                </article>
              )}
            </div>
            <aside className="dash-side">
              <article className="card dash-panel">
                <div className="dash-panel-head">
                  <div>
                    <h3>{t("dashboard.live.bandwidth")}</h3>
                    <div className="lb-card-meta">{rangeLabel}</div>
                  </div>
                  <div className="dash-legend-inline">
                    <span><i className="dash-swatch" style={{ background: "#3b82f6" }} /> {t("dashboard.live.in")} {formatMbps(dashStats.totalBandwidthIn)}</span>
                    <span><i className="dash-swatch" style={{ background: "#22d3ee" }} /> {t("dashboard.live.out")} {formatMbps(dashStats.totalBandwidthOut)}</span>
                  </div>
                </div>
                <BandwidthChart points={chartPoints.length ? chartPoints : [{ t: Date.now(), inMbps: dashStats.totalBandwidthIn, outMbps: dashStats.totalBandwidthOut, users: dashStats.onlineLines, nodes: {} }]} />
              </article>
              <article className="card dash-panel">
                <div className="dash-panel-head">
                  <h3>{t("dashboard.live.distribution")}</h3>
                </div>
                <div className="dash-donut-wrap">
                  <div className="dash-donut-center">
                    <ContentDonut slices={contentSlices} />
                    <div className="dash-donut-label">
                      <strong>{formatCount(contentTotal)}</strong>
                      <span>{t("dashboard.live.total")}</span>
                    </div>
                  </div>
                  <div>
                    {contentSlices.map((slice) => (
                      <button key={slice.label} type="button" className="dash-legend-row" onClick={() => navigate(slice.to)}>
                        <i className="dash-swatch" style={{ background: slice.color }} />
                        <span>{slice.label}</span>
                        <strong>{contentTotal > 0 ? `${((slice.value / contentTotal) * 100).toFixed(1)}%` : "0%"}</strong>
                        <em>{formatCount(slice.value)}</em>
                      </button>
                    ))}
                  </div>
                </div>
              </article>
            </aside>
          </section>
        </>
      ) : null}

      <div className={isAdmin ? "kpi-grid dash-mini" : "kpi-grid"}>
        {visibleCards.map((card) => {
          const bandwidth = splitBandwidthValue(card.value);
          return (
          <article
            className="card kpi-card kpi-card-link"
            key={card.label}
            {...pressable(() => navigate(card.to))}
            title={`${t("dashboard.lb.openSettings")}: ${card.label}`}
          >
            {card.icon ? <span className="dash-mini-icon">{card.icon}</span> : null}
            <div>
              <div className="kpi-label">{card.label}</div>
              <div className="kpi-value">
                {bandwidth.numberPart}
                {bandwidth.unitPart ? <span style={{ display: "block" }}>{bandwidth.unitPart}</span> : null}
              </div>
              {card.hint ? <div className="kpi-hint">{card.hint}</div> : null}
            </div>
          </article>
          );
        })}
      </div>

      <section className="card users-overview">
        <aside className="users-overview-side">
          <h3>{t("dashboard.usersOverview")}</h3>
          {tabItems.map((tab) => (
            <button
              key={tab.id}
              className={overviewTab === tab.id ? "overview-tab active" : "overview-tab"}
              onClick={() => setOverviewTab(tab.id)}
              type="button"
            >
              {tab.label}
            </button>
          ))}
        </aside>
        <div className="users-overview-table">
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("dashboard.table.status")}</th>
                  <th>{t("dashboard.table.type")}</th>
                  <th>{t("dashboard.table.notes")}</th>
                  <th>{t("dashboard.table.username")}</th>
                  <th>
                    {t("dashboard.table.expiration")}{" "}
                    <button
                      type="button"
                      className="sort-arrow"
                      onClick={() => setExpirationSort("asc")}
                      aria-label={t("dashboard.sort.expirationAsc")}
                      title={t("dashboard.sort.asc")}
                    >
                      ↑
                    </button>
                    <button
                      type="button"
                      className="sort-arrow"
                      onClick={() => setExpirationSort("desc")}
                      aria-label={t("dashboard.sort.expirationDesc")}
                      title={t("dashboard.sort.desc")}
                    >
                      ↓
                    </button>
                  </th>
                  <th>{t("dashboard.table.owner")}</th>
                  <th>{t("dashboard.table.action")}</th>
                </tr>
              </thead>
              <tbody>
                {overviewRows.map((line) => (
                  <tr key={line.id}>
                    <td>
                      <StatusBadge value={linePlaybackStatus(line)} />
                    </td>
                    <td>
                      <span className={`status ${isDemoBadge(line) ? "status-suspended" : "status-active"}`}>
                        {lineTypeLabel(line)}
                      </span>
                    </td>
                    <td>{renderNote(line)}</td>
                    <td>{line.username}</td>
                    <td>
                      <div>{formatExpiration(line.expires_at)}</div>
                      {expirationChip(line)}
                    </td>
                    <td>{lineOwnerLabel(line)}</td>
                    <td className="actions">
                      <button className="btn btn-secondary" onClick={() => navigate(`/lines/${line.id}/edit`)} type="button">
                        {t("dashboard.table.edit")}
                      </button>
                    </td>
                  </tr>
                ))}
                {overviewRows.length === 0 ? (
                  <tr>
                    <td colSpan={7}>{t("dashboard.table.noLinesInCategory")}</td>
                  </tr>
                ) : null}
              </tbody>
            </table>
          </div>
        </div>
      </section>
      {(role === "RESELLER" || role === "SUBRESELLER") ? (
        <section className="card" style={{ marginTop: 12 }}>
          <h3 style={{ marginTop: 0 }}>{t("dashboard.latest.title")}</h3>
          <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 12 }}>
            <article>
              <h4 style={{ marginTop: 0 }}>{t("dashboard.latest.movies")}</h4>
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>{t("dashboard.latest.poster")}</th>
                      <th>{t("dashboard.latest.itemTitle")}</th>
                      <th>{t("dashboard.latest.description")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {latestMovies.length ? latestMovies.map((item) => (
                      <tr key={`dash-movie-${item.id}`}>
                        <td>
                          {item.poster_url ? (
                            <img
                              src={item.poster_url}
                              alt={item.name}
                              style={{ width: 36, height: 54, objectFit: "cover", borderRadius: 6, display: "block" }}
                            />
                          ) : (
                            <span className="muted-row">-</span>
                          )}
                        </td>
                        <td>
                          <strong>{item.name}</strong>
                          <div className="muted-row">{t("dashboard.latest.genreRating", { genres: item.genres, rating: item.rating })}</div>
                        </td>
                        <td>{item.description}</td>
                      </tr>
                    )) : (
                      <tr><td colSpan={3} className="muted-row">{t("dashboard.latest.noMovies")}</td></tr>
                    )}
                  </tbody>
                </table>
              </div>
            </article>
            <article>
              <h4 style={{ marginTop: 0 }}>{t("dashboard.latest.series")}</h4>
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>{t("dashboard.latest.poster")}</th>
                      <th>{t("dashboard.latest.itemTitle")}</th>
                      <th>{t("dashboard.latest.description")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {latestSeries.length ? latestSeries.map((item) => (
                      <tr key={`dash-series-${item.id}`}>
                        <td>
                          {item.poster_url ? (
                            <img
                              src={item.poster_url}
                              alt={item.name}
                              style={{ width: 36, height: 54, objectFit: "cover", borderRadius: 6, display: "block" }}
                            />
                          ) : (
                            <span className="muted-row">-</span>
                          )}
                        </td>
                        <td>
                          <strong>{item.name}</strong>
                          <div className="muted-row">{t("dashboard.latest.genreRating", { genres: item.genres, rating: item.rating })}</div>
                        </td>
                        <td>{item.description}</td>
                      </tr>
                    )) : (
                      <tr><td colSpan={3} className="muted-row">{t("dashboard.latest.noSeries")}</td></tr>
                    )}
                  </tbody>
                </table>
              </div>
            </article>
          </div>
        </section>
      ) : null}
    </div>
  );
}
