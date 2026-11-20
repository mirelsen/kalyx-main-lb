import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { useI18n } from "../i18n";
import { apiGet } from "../lib/api";
import { getRole } from "../lib/auth";
import { formatDateTimeUniversal } from "../lib/datetime";
import { isDisplayDemoLine } from "../lib/lineDisplay";
import type { CSSProperties } from "react";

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
type MetricCard = { label: string; value: string; hint?: string; to: string };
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
  const running = runtime === "running";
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

function parseMbps(raw?: string): number | null {
  if (!raw) return null;
  const parsed = Number(raw);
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

function ServerMeter({
  label,
  percent,
  value,
  hint,
  tone
}: {
  label: string;
  percent: number | null;
  value: string;
  hint?: string;
  tone: "cpu" | "ram" | "disk" | "net" | "conn";
}) {
  const safe = percent == null || !Number.isFinite(percent) ? null : clampPercent(percent);
  const style = { width: `${safe ?? 0}%` } as CSSProperties;
  return (
    <div className={`blade-meter blade-meter-${tone}${safe == null ? " is-empty" : ""}`}>
      <div className="blade-meter-top">
        <span>{label}</span>
        <strong>{safe == null ? "—" : `${Math.round(safe)}%`}</strong>
      </div>
      <div className="blade-meter-track" aria-hidden="true">
        <div className="blade-meter-fill" style={style} />
      </div>
      <div className="blade-meter-sub">
        <span>{value}</span>
        {hint ? <span>{hint}</span> : <span />}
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
  const role = getRole();
  const canViewRestreamingTab = role === "ADMIN";

  useEffect(() => {
    let mounted = true;
    async function load() {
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
      }
    }
    void load();
    const timerID = window.setInterval(() => {
      void load();
    }, 5000);
    return () => {
      mounted = false;
      window.clearInterval(timerID);
    };
  }, [role, t]);

  useEffect(() => {
    if (!canViewRestreamingTab && overviewTab === "restreaming") {
      setOverviewTab("expiring");
    }
  }, [canViewRestreamingTab, overviewTab]);

  const metricCards = useMemo<MetricCard[]>(() => {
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
    if (role === "RESELLER" || role === "SUBRESELLER") {
      return [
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
      ];
    }
    return [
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
    ];
  }, [lines, streams, servers, pool, dnsEntries, bouquets, role, resellerCount, resellerActiveCount, subresellerCount, subresellerActiveCount, t]);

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

  const serverOverviewItems = useMemo(() => servers, [servers]);
  const overviewRows = useMemo(() => {
    const now = Date.now();
    const in7d = now + 7 * 24 * 60 * 60 * 1000;
    const normalizeStatus = (line: Line) => String(line.status || "").trim().toUpperCase();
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
  }, [lines, overviewTab, expirationSort]);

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
    return formatDateTimeUniversal(value);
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
    return <span className="time-left-chip">{t("dashboard.expiration.hoursLeft", { hours: diffHours })}</span>;
  };

  return (
    <>
      <PageHeader title={t("dashboard.title")} />
      {error ? <p className="error-text">{error}</p> : null}

      {role === "ADMIN" ? (
        <section className="servers-overview-grid">
          {serverOverviewItems.length ? (
            serverOverviewItems.map((node) => (
              <article
                className={`card lb-card server-blade${node.heartbeat_online === false ? " is-offline" : " is-online"}`}
                key={node.id}
                onClick={() => navigate("/infrastructure/servers")}
                role="button"
                tabIndex={0}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    navigate("/infrastructure/servers");
                  }
                }}
                title={t("dashboard.lb.openSettings")}
              >
                <div className="server-blade-head">
                  <div className="server-blade-id">
                    <strong>
                      {node.name} <span className="role-badge">{node.role}</span>
                    </strong>
                    <StatusBadge value={node.status} />
                  </div>
                  <div className="server-blade-ip">{node.public_ip || node.dns || "-"}</div>
                  <div className="server-blade-chips">
                    <span className="blade-chip">
                      <span>{t("dashboard.lb.connections")}</span>
                      <strong>
                        {node.open_connections ?? 0}
                        {node.open_connections_max && node.open_connections_max > 0 ? ` / ${node.open_connections_max}` : ""}
                      </strong>
                    </span>
                    <span className="blade-chip">
                      <span>{t("dashboard.lb.users")}</span>
                      <strong className="blade-chip-ok">{node.users_online ?? 0}</strong>
                      {node.id === "main" ? <span>{`/ ${node.users_total ?? 0}`}</span> : null}
                    </span>
                    {node.role === "LB" ? (
                      <span className="blade-chip">
                        <span>Streams</span>
                        <strong>{node.streams_online ?? 0}</strong>
                        <span>{`/ ${node.streams_offline ?? 0} / ${node.streams_total ?? 0}`}</span>
                      </span>
                    ) : null}
                    <span
                      className="blade-chip"
                      title={node.heartbeat_online !== false ? t("dashboard.lb.onlineHeartbeat") : node.offline_reason || node.last_error || t("dashboard.lb.offlineHeartbeat")}
                    >
                      <span className={`heartbeat-icon ${node.heartbeat_online !== false ? "online" : "offline"}`} />
                      <strong>{node.heartbeat_online !== false ? t("dashboard.lb.online") : t("dashboard.lb.offline")}</strong>
                      {node.id === "main" ? <span>local</span> : null}
                    </span>
                    <span className="blade-chip">
                      <span>Ping</span>
                      <strong>{node.ping_ms && node.ping_ms > 0 ? `${node.ping_ms} ms` : "—"}</strong>
                    </span>
                  </div>
                </div>
                <div className="server-blade-meters">
                  <ServerMeter
                    label="CPU"
                    percent={parsePercent(node.cpu_percent)}
                    value={node.cpu_cores && node.cpu_cores > 0 ? `${node.cpu_cores} cores` : "—"}
                    tone="cpu"
                  />
                  <ServerMeter
                    label="RAM"
                    percent={node.ram_total_mb && node.ram_total_mb > 0 ? ((node.ram_used_mb ?? 0) / node.ram_total_mb) * 100 : null}
                    value={node.ram_total_mb && node.ram_total_mb > 0 ? `${node.ram_used_mb ?? 0} MB` : "—"}
                    hint={node.ram_total_mb && node.ram_total_mb > 0 ? `${node.ram_total_mb} MB` : undefined}
                    tone="ram"
                  />
                  <ServerMeter
                    label="Disk"
                    percent={node.disk_total_gb && node.disk_total_gb > 0 ? ((node.disk_used_gb ?? 0) / node.disk_total_gb) * 100 : null}
                    value={node.disk_total_gb && node.disk_total_gb > 0 ? `${node.disk_used_gb ?? 0} GB` : "—"}
                    hint={node.disk_total_gb && node.disk_total_gb > 0 ? `${node.disk_total_gb} GB` : undefined}
                    tone="disk"
                  />
                  <ServerMeter
                    label="In"
                    percent={node.bandwidth_mbps && node.bandwidth_mbps > 0 ? ((parseMbps(node.network_in_mbps) ?? 0) / node.bandwidth_mbps) * 100 : parseMbps(node.network_in_mbps)}
                    value={`${node.network_in_mbps ?? "0"} Mbps`}
                    hint={node.bandwidth_mbps && node.bandwidth_mbps > 0 ? `cap ${node.bandwidth_mbps}` : undefined}
                    tone="net"
                  />
                  <ServerMeter
                    label="Out"
                    percent={node.bandwidth_mbps && node.bandwidth_mbps > 0 ? ((parseMbps(node.network_out_mbps) ?? 0) / node.bandwidth_mbps) * 100 : parseMbps(node.network_out_mbps)}
                    value={`${node.network_out_mbps ?? "0"} Mbps`}
                    hint={node.bandwidth_mbps && node.bandwidth_mbps > 0 ? "Mbps" : undefined}
                    tone="net"
                  />
                  <ServerMeter
                    label="Conn"
                    percent={node.slots_total && node.slots_total > 0 ? ((node.open_connections ?? 0) / node.slots_total) * 100 : null}
                    value={`${node.open_connections ?? 0}`}
                    hint={node.slots_total && node.slots_total > 0 ? `of ${node.slots_total}` : undefined}
                    tone="conn"
                  />
                </div>
              </article>
            ))
          ) : (
            <article className="card lb-card lb-card-empty" onClick={() => navigate("/infrastructure/servers")} role="button" tabIndex={0}>
              <div className="lb-card-header">
                <strong>{t("dashboard.lb.noNodes")}</strong>
                <StatusBadge value="disabled" />
              </div>
              <div className="lb-card-meta">{t("dashboard.lb.openServersConfig")}</div>
            </article>
          )}
        </section>
      ) : null}

      <div className="kpi-grid">
        {metricCards.map((card) => {
          const bandwidth = splitBandwidthValue(card.value);
          return (
          <article
            className="card kpi-card kpi-card-link"
            key={card.label}
            onClick={() => navigate(card.to)}
            role="button"
            tabIndex={0}
            onKeyDown={(e) => {
              if (e.key === "Enter" || e.key === " ") {
                navigate(card.to);
              }
            }}
            title={`${t("dashboard.lb.openSettings")}: ${card.label}`}
          >
            <div className="kpi-label">{card.label}</div>
            <div className="kpi-value">
              {bandwidth.numberPart}
              {bandwidth.unitPart ? <span style={{ display: "block" }}>{bandwidth.unitPart}</span> : null}
            </div>
            {card.hint ? <div className="kpi-hint">{card.hint}</div> : null}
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
    </>
  );
}
