import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { useI18n } from "../i18n";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole } from "../lib/auth";

type StreamType = "live" | "radio" | "direct_source" | "ts_source";
type EntityStatus = "active" | "disabled";
type DeliveryMode = "direct" | "hls" | "pts" | "ts";
type SourceType = "http" | "https" | "udp" | "rtmp" | "rtp" | "ts";
type NodeRole = "primary" | "backup" | "cascade";
type StreamTab = "overview" | "sources" | "delivery" | "nodes" | "runtime";
type StreamSortKey =
  | "id"
  | "name"
  | "stream_type"
  | "bouquet_name"
  | "status"
  | "source_count"
  | "runtime_status"
  | "runtime_uptime"
  | "runtime_viewer_count";
type SortDirection = "asc" | "desc";
type RuntimeFilterValue = "all" | "online" | "on_demand" | "offline";

type StreamListItem = {
  id: number;
  name: string;
  stream_type: StreamType;
  bouquet_id: number;
  bouquet_name: string;
  status: EntityStatus;
  source_count: number;
  source_hosts?: string;
  running: boolean;
  runtime_status?: string;
  on_demand?: boolean;
  runtime_viewer_count: number;
  runtime_last_seen_at?: string;
  runtime_last_start_at?: string;
  runtime_last_error?: string;
  stream_nodes?: Array<{ node_id: number; role: string; is_enabled: boolean }>;
};

type StreamSource = {
  source_url: string;
  priority: number;
  is_active: boolean;
  source_type: SourceType;
};

type StreamSettings = {
  delivery_mode: DeliveryMode;
  ffmpeg_profile_id?: string;
  on_demand: boolean;
  use_cache: boolean;
  restart_on_fail: boolean;
  scheduled_restart_enabled: boolean;
  scheduled_restart_time?: string;
  probe_timeout_sec: number;
  read_timeout_sec: number;
  user_agent?: string;
  http_referrer?: string;
  custom_headers_json?: Record<string, string>;
  archive_enabled?: boolean;
  archive_hours?: number;
  archive_node_id?: number | null;
};

type StreamNode = {
  node_id: number;
  role: NodeRole;
  is_enabled: boolean;
};

type Bouquet = {
  id: number;
  name: string;
  content_type: "live" | "vod" | "series" | "radio";
  status: EntityStatus;
};

type LBNode = {
  id: string;
  name: string;
  role: "MAIN" | "LB";
};

type StreamViewerItem = {
  line_id: number;
  username: string;
  ip: string;
  isp?: string;
  asn: number;
  active_sessions: number;
};

type FFmpegProfileRef = {
  id: string;
  name: string;
};

type StreamsPageProps = {
  pageTitle?: string;
  lockedStreamType?: StreamType | null;
};

const emptySource: StreamSource = {
  source_url: "",
  priority: 1,
  is_active: true,
  source_type: "http"
};

const defaultSettings: StreamSettings = {
  delivery_mode: "direct",
  ffmpeg_profile_id: "",
  on_demand: false,
  use_cache: false,
  restart_on_fail: true,
  scheduled_restart_enabled: false,
  scheduled_restart_time: "",
  probe_timeout_sec: 5,
  read_timeout_sec: 10,
  user_agent: "",
  http_referrer: "",
  custom_headers_json: {},
  archive_enabled: false,
  archive_hours: 24,
  archive_node_id: null
};

function getStreamRuntimeState(row: Pick<StreamListItem, "runtime_status" | "running" | "on_demand">): Exclude<RuntimeFilterValue, "all"> {
  const runtime = String(row.runtime_status || "").toLowerCase();
  const running = runtime === "running" || Boolean(row.running);
  if (running) return "online";
  if (runtime === "on_demand_forced") return "on_demand";
  if (Boolean(row.on_demand)) return "on_demand";
  return "offline";
}

export default function StreamsPage({ pageTitle, lockedStreamType = null }: StreamsPageProps) {
  const { t } = useI18n();
  const resolvedTitle = pageTitle ?? t("streams.title");
  const role = getRole();
  const isResellerViewOnly = role === "RESELLER" || role === "SUBRESELLER";
  const navigate = useNavigate();
  const location = useLocation();
  const { showConfirmDialog, showInfoDialog, dialogElement } = usePanelDialogs();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [streams, setStreams] = useState<StreamListItem[]>([]);
  const [bouquets, setBouquets] = useState<Bouquet[]>([]);
  const [nodes, setNodes] = useState<LBNode[]>([]);
  const [selectedStreamID, setSelectedStreamID] = useState<number | null>(null);
  const [showCreateEditor, setShowCreateEditor] = useState(false);
  const [activeTab, setActiveTab] = useState<StreamTab>("overview");
  const [searchTerm, setSearchTerm] = useState("");
  const [listBouquetFilter, setListBouquetFilter] = useState<number | "all">("all");
  const [listLBFilter, setListLBFilter] = useState<number | "all">("all");
  const [runtimeFilter, setRuntimeFilter] = useState<RuntimeFilterValue>("all");
  const [sortKey, setSortKey] = useState<StreamSortKey>("id");
  const [sortDirection, setSortDirection] = useState<SortDirection>("asc");

  const [name, setName] = useState("");
  const [streamType, setStreamType] = useState<StreamType>(lockedStreamType ?? "live");
  const [bouquetID, setBouquetID] = useState<number | "">("");
  const [status, setStatus] = useState<EntityStatus>("active");
  const [logoURL, setLogoURL] = useState("");
  const [epgID, setEPGID] = useState("");
  const [notes, setNotes] = useState("");
  const [sources, setSources] = useState<StreamSource[]>([{ ...emptySource }]);
  const [settings, setSettings] = useState<StreamSettings>({ ...defaultSettings });
  const [streamNodes, setStreamNodes] = useState<StreamNode[]>([]);
  const [runtimeRows, setRuntimeRows] = useState<
    Array<{
      node_name: string;
      current_source_id?: number;
      current_source?: string;
      is_running: boolean;
      runtime_status?: string;
      viewer_count: number;
      last_seen_at?: string;
      last_ok_at?: string;
      last_output_at?: string;
      restart_count?: number;
      source_fail_count?: number;
      last_switch_at?: string;
      last_error?: string;
    }>
  >([]);
  const [viewerDialog, setViewerDialog] = useState<{
    streamId: number;
    streamName: string;
    items: StreamViewerItem[];
  } | null>(null);
  const [ffmpegProfiles, setFFmpegProfiles] = useState<FFmpegProfileRef[]>([]);
  const autoRefreshBusyRef = useRef(false);

  const visibleStreams = useMemo(() => {
    if (!lockedStreamType) return streams;
    return streams.filter((row) => row.stream_type === lockedStreamType);
  }, [streams, lockedStreamType]);
  const streamKpis = useMemo(() => {
    let online = 0;
    let onDemand = 0;
    let offline = 0;
    for (const stream of visibleStreams) {
      const state = getStreamRuntimeState(stream);
      if (state === "online") {
        online += 1;
        continue;
      }
      if (state === "on_demand") {
        onDemand += 1;
        continue;
      }
      if (state === "offline") {
        offline += 1;
        continue;
      }
    }
    return { total: visibleStreams.length, online, onDemand, offline };
  }, [visibleStreams]);
  const renderRuntimeBadge = (row: StreamListItem) => {
    const state = getStreamRuntimeState(row);
    if (state === "online") {
      return <span style={{ color: "#22c55e", fontWeight: 700 }}>{t("streams.online")}</span>;
    }
    if (state === "on_demand") {
      return <span style={{ color: "#f59e0b", fontWeight: 700 }}>{t("streams.onDemand")}</span>;
    }
    return <span style={{ color: "#ef4444", fontWeight: 700 }}>{t("streams.offline")}</span>;
  };
  const getRuntimeUptimeSeconds = (row: StreamListItem) => {
    const state = getStreamRuntimeState(row);
    if (state !== "online") return 0;
    const raw = String(row.runtime_last_start_at || "").trim();
    if (!raw) return 0;
    const startedAt = new Date(raw);
    if (Number.isNaN(startedAt.getTime())) return 0;
    const diffSec = Math.floor((Date.now() - startedAt.getTime()) / 1000);
    if (!Number.isFinite(diffSec) || diffSec < 0) return 0;
    return diffSec;
  };
  const formatRuntimeUptime = (row: StreamListItem) => {
    const diffSec = getRuntimeUptimeSeconds(row);
    if (diffSec <= 0) return "-";
    const days = Math.floor(diffSec / 86400);
    const hours = Math.floor((diffSec % 86400) / 3600);
    const minutes = Math.floor((diffSec % 3600) / 60);
    const seconds = diffSec % 60;
    if (days > 0) return `${days}d ${hours}h ${minutes}m`;
    if (hours > 0) return `${hours}h ${minutes}m`;
    if (minutes > 0) return `${minutes}m ${seconds}s`;
    return `${seconds}s`;
  };
  const isDirectBypassMode = streamType === "direct_source" || settings.delivery_mode === "direct";

  const filteredBouquets = useMemo(() => {
    if (lockedStreamType === "radio") {
      return bouquets.filter((b) => b.content_type === "radio");
    }
    if (streamType === "radio") {
      return bouquets.filter((b) => b.content_type === "radio");
    }
    return bouquets.filter((b) => b.content_type === "live");
  }, [bouquets, streamType, lockedStreamType]);

  const listFilterBouquets = useMemo(() => {
    if (lockedStreamType === "radio") {
      return bouquets.filter((b) => b.content_type === "radio");
    }
    return bouquets;
  }, [bouquets, lockedStreamType]);

  const filteredStreams = useMemo(() => {
    let rows = visibleStreams;
    if (listBouquetFilter !== "all") {
      rows = rows.filter((row) => row.bouquet_id === listBouquetFilter);
    }
    if (listLBFilter !== "all") {
      rows = rows.filter((row) =>
        (row.stream_nodes ?? []).some((node) => Number(node.node_id || 0) === listLBFilter && Boolean(node.is_enabled))
      );
    }
    if (runtimeFilter !== "all") {
      rows = rows.filter((row) => getStreamRuntimeState(row) === runtimeFilter);
    }
    const q = searchTerm.trim().toLowerCase();
    if (q) {
      rows = rows.filter((row) => {
        const hay = [
          String(row.id),
          row.name,
          row.stream_type,
          row.bouquet_name,
          row.status,
          row.source_hosts || ""
        ]
          .join(" ")
          .toLowerCase();
        return hay.includes(q);
      });
    }
    const sorted = [...rows].sort((a, b) => {
      const runtimeA = String(a.runtime_status || (a.running ? "running" : "offline")).toLowerCase();
      const runtimeB = String(b.runtime_status || (b.running ? "running" : "offline")).toLowerCase();
      const uptimeA = getRuntimeUptimeSeconds(a);
      const uptimeB = getRuntimeUptimeSeconds(b);
      const values: Record<StreamSortKey, number | string> = {
        id: a.id,
        name: a.name,
        stream_type: a.stream_type,
        bouquet_name: a.bouquet_name,
        status: a.status,
        source_count: a.source_count,
        runtime_status: runtimeA,
        runtime_uptime: uptimeA,
        runtime_viewer_count: a.runtime_viewer_count
      };
      const compareValues: Record<StreamSortKey, number | string> = {
        id: b.id,
        name: b.name,
        stream_type: b.stream_type,
        bouquet_name: b.bouquet_name,
        status: b.status,
        source_count: b.source_count,
        runtime_status: runtimeB,
        runtime_uptime: uptimeB,
        runtime_viewer_count: b.runtime_viewer_count
      };
      const left = values[sortKey];
      const right = compareValues[sortKey];
      let result = 0;
      if (typeof left === "number" && typeof right === "number") {
        result = left - right;
      } else {
        result = String(left).localeCompare(String(right), undefined, { sensitivity: "base", numeric: true });
      }
      return sortDirection === "asc" ? result : -result;
    });
    return sorted;
  }, [visibleStreams, searchTerm, listBouquetFilter, listLBFilter, runtimeFilter, sortKey, sortDirection]);

  const toggleSort = (key: StreamSortKey) => {
    if (sortKey === key) {
      setSortDirection((prev) => (prev === "asc" ? "desc" : "asc"));
      return;
    }
    setSortKey(key);
    setSortDirection("asc");
  };

  const sortArrow = (key: StreamSortKey) => {
    if (sortKey !== key) return "↕";
    return sortDirection === "asc" ? "↑" : "↓";
  };

  const hasAnyVisibleStreams = useMemo(() => visibleStreams.length > 0, [visibleStreams]);
  const streamListIndexByID = useMemo(() => {
    const out = new Map<number, number>();
    filteredStreams.forEach((row, idx) => out.set(row.id, idx + 1));
    return out;
  }, [filteredStreams]);

  const noDataMessage = useMemo(() => {
    if (!hasAnyVisibleStreams) return t("streams.empty.noneConfigured");
    return t("streams.empty.noFilterMatch");
  }, [hasAnyVisibleStreams, t]);

  const load = async () => {
    try {
      setLoading(true);
      setError("");
      const [streamResp, bouquetResp] = await Promise.all([
        apiGet<{ items: StreamListItem[] }>("/api/streams?include_disabled=1&include_nodes=1"),
        apiGet<{ items: Bouquet[] }>("/api/bouquets?include_disabled=1")
      ]);
      setStreams(Array.isArray(streamResp.items) ? streamResp.items : []);
      setBouquets(Array.isArray(bouquetResp.items) ? bouquetResp.items : []);
      if (!isResellerViewOnly) {
        const [serverResp, ffmpegResp] = await Promise.all([
          apiGet<{ items: LBNode[] }>("/api/admin/servers"),
          apiGet<{ profiles: FFmpegProfileRef[]; active_profile_id?: string }>("/api/admin/tools/ffmpeg/profiles")
        ]);
        setNodes(
          (Array.isArray(serverResp.items) ? serverResp.items : []).filter((item) => String(item.id).startsWith("lb:"))
        );
        setFFmpegProfiles(
          Array.isArray(ffmpegResp.profiles)
            ? ffmpegResp.profiles.map((p) => ({ id: String(p.id), name: String(p.name || p.id) }))
            : []
        );
      } else {
        setNodes([]);
        setFFmpegProfiles([]);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("streams.errors.load"));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  useEffect(() => {
    if (lockedStreamType) {
      setStreamType(lockedStreamType);
    }
  }, [lockedStreamType]);

  useEffect(() => {
    if (isResellerViewOnly) {
      setRuntimeFilter("all");
      return;
    }
    const params = new URLSearchParams(location.search);
    const stateParam = String(params.get("state") || "").trim().toLowerCase();
    if (stateParam === "online" || stateParam === "on_demand" || stateParam === "offline") {
      setRuntimeFilter(stateParam);
      return;
    }
    setRuntimeFilter("all");
  }, [location.search, isResellerViewOnly]);

  useEffect(() => {
    if (isDirectBypassMode && activeTab === "nodes") {
      setActiveTab("overview");
    }
  }, [isDirectBypassMode, activeTab]);

  useEffect(() => {
    let cancelled = false;
    const refreshRuntimeOnly = async () => {
      if (autoRefreshBusyRef.current || cancelled) return;
      autoRefreshBusyRef.current = true;
      try {
        const streamResp = await apiGet<{ items: StreamListItem[] }>("/api/streams?include_disabled=1&include_nodes=1");
        if (!cancelled) {
          setStreams(Array.isArray(streamResp.items) ? streamResp.items : []);
        }
        if (!selectedStreamID || cancelled) return;
        const detail = await apiGet<{
          runtime: Array<{
            node_name: string;
            current_source_id?: number;
            current_source?: string;
            is_running: boolean;
            runtime_status?: string;
            viewer_count: number;
            last_seen_at?: string;
            last_ok_at?: string;
            last_output_at?: string;
            restart_count?: number;
            source_fail_count?: number;
            last_switch_at?: string;
            last_error?: string;
          }>;
        }>(`/api/streams/${selectedStreamID}`);
        if (!cancelled) {
          setRuntimeRows(Array.isArray(detail.runtime) ? detail.runtime : []);
        }
      } catch {
        // Silent background refresh: keep UI responsive without noisy errors.
      } finally {
        autoRefreshBusyRef.current = false;
      }
    };
    const timerID = window.setInterval(() => {
      void refreshRuntimeOnly();
    }, 5000);
    return () => {
      cancelled = true;
      window.clearInterval(timerID);
    };
  }, [selectedStreamID]);

  const resetEditor = () => {
    setShowCreateEditor(false);
    setActiveTab("overview");
    setSelectedStreamID(null);
    setName("");
    setStreamType(lockedStreamType ?? "live");
    setBouquetID("");
    setStatus("active");
    setLogoURL("");
    setEPGID("");
    setNotes("");
    setSources([{ ...emptySource }]);
    setSettings({ ...defaultSettings });
    setStreamNodes([]);
    setRuntimeRows([]);
  };

  const openCreateEditor = () => {
    resetEditor();
    setShowCreateEditor(true);
  };

  const openStream = async (id: number) => {
    try {
      setLoading(true);
      setError("");
      const resp = await apiGet<{
        stream: {
          id: number;
          name: string;
          stream_type: StreamType;
          bouquet_id: number;
          status: EntityStatus;
          logo_url: string;
          epg_id: string;
          notes: string;
        };
        sources: StreamSource[];
        settings: StreamSettings;
        nodes: StreamNode[];
        runtime: Array<{
          node_name: string;
          current_source_id?: number;
          current_source?: string;
          is_running: boolean;
          runtime_status?: string;
          viewer_count: number;
          last_seen_at?: string;
          last_ok_at?: string;
          last_output_at?: string;
          restart_count?: number;
          source_fail_count?: number;
          last_switch_at?: string;
          last_error?: string;
        }>;
      }>(`/api/streams/${id}`);
      setActiveTab("overview");
      setSelectedStreamID(resp.stream.id);
      setName(resp.stream.name);
      setStreamType(lockedStreamType ?? resp.stream.stream_type);
      setBouquetID(resp.stream.bouquet_id);
      setStatus(resp.stream.status);
      setLogoURL(resp.stream.logo_url || "");
      setEPGID(resp.stream.epg_id || "");
      setNotes(resp.stream.notes || "");
      setSources(Array.isArray(resp.sources) && resp.sources.length ? resp.sources : [{ ...emptySource }]);
      setSettings(resp.settings ? { ...defaultSettings, ...resp.settings } : { ...defaultSettings });
      setStreamNodes(Array.isArray(resp.nodes) ? resp.nodes : []);
      setRuntimeRows(Array.isArray(resp.runtime) ? resp.runtime : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("streams.errors.open"));
    } finally {
      setLoading(false);
    }
  };

  const saveStream = async (opts?: { closeAfterSave?: boolean }): Promise<number | null> => {
    try {
      setLoading(true);
      setError("");
      if (!bouquetID) {
        await showInfoDialog(t("streams.errors.selectBouquet"), t("streams.validationTitle"));
        return null;
      }
      const payload = {
        name,
        stream_type: streamType,
        bouquet_id: bouquetID,
        status,
        logo_url: logoURL,
        epg_id: epgID,
        notes,
        sources,
        settings,
        nodes: isDirectBypassMode ? [] : streamNodes
      };
      let streamID = selectedStreamID;
      if (selectedStreamID) {
        await apiPatch(`/api/streams/${selectedStreamID}`, payload);
      } else {
        const created = await apiPost<{ stream: { id: number } }>("/api/streams", payload);
        streamID = created?.stream?.id ?? null;
      }
      await load();
      if (opts?.closeAfterSave) {
        resetEditor();
      } else if (streamID) {
        await openStream(streamID);
      } else {
        resetEditor();
      }
      return streamID ?? null;
    } catch (err) {
      setError(err instanceof Error ? err.message : t("streams.errors.save"));
      return null;
    } finally {
      setLoading(false);
    }
  };

  const restartStream = async () => {
    let streamID = selectedStreamID;
    if (!streamID) {
      streamID = await saveStream();
      if (!streamID) return;
    } else {
      streamID = await saveStream();
      if (!streamID) return;
    }
    try {
      setLoading(true);
      setError("");
      const resp = await apiPost<{ running: boolean; reason?: string }>(`/api/streams/${streamID}/restart`, {});
      await load();
      await openStream(streamID);
      if (resp.running) {
        await showInfoDialog(t("streams.info.restartedOnline"), t("streams.restartTitle"));
      } else {
        await showInfoDialog(t("streams.info.restartedOffline", { reason: resp.reason || t("streams.info.checkSources") }), t("streams.restartTitle"));
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("streams.errors.restart"));
    } finally {
      setLoading(false);
    }
  };

  const deleteStream = async (id: number) => {
    const ok = await showConfirmDialog(t("streams.confirm.delete"), t("streams.deleteTitle"));
    if (!ok) return;
    try {
      setLoading(true);
      setError("");
      await apiDelete(`/api/streams/${id}`);
      if (selectedStreamID === id) resetEditor();
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("streams.errors.delete"));
    } finally {
      setLoading(false);
    }
  };

  const openViewersDialog = async (row: StreamListItem) => {
    try {
      setLoading(true);
      setError("");
      const resp = await apiGet<{ items: StreamViewerItem[] }>(`/api/streams/${row.id}/viewers`);
      setViewerDialog({
        streamId: row.id,
        streamName: row.name,
        items: Array.isArray(resp.items) ? resp.items : []
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : t("streams.errors.loadViewers"));
    } finally {
      setLoading(false);
    }
  };

  const killViewerConnections = async (lineID: number) => {
    const ok = await showConfirmDialog(t("streams.confirm.killConnection"), t("streams.killTitle"));
    if (!ok) return;
    try {
      setLoading(true);
      setError("");
      await apiPost(`/api/lines/${lineID}/kill`, {});
      await load();
      if (viewerDialog) {
        const resp = await apiGet<{ items: StreamViewerItem[] }>(`/api/streams/${viewerDialog.streamId}/viewers`);
        setViewerDialog({
          ...viewerDialog,
          items: Array.isArray(resp.items) ? resp.items : []
        });
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("streams.errors.killConnection"));
    } finally {
      setLoading(false);
    }
  };

  const updateSource = (idx: number, patch: Partial<StreamSource>) =>
    setSources((prev) => prev.map((item, i) => (i === idx ? { ...item, ...patch } : item)));
  const addSource = () =>
    setSources((prev) => [...prev, { ...emptySource, priority: prev.length ? Math.max(...prev.map((s) => s.priority)) + 1 : 1 }]);
  const removeSource = (idx: number) => setSources((prev) => prev.filter((_, i) => i !== idx));

  const updateNode = (idx: number, patch: Partial<StreamNode>) =>
    setStreamNodes((prev) => prev.map((item, i) => (i === idx ? { ...item, ...patch } : item)));
  const addNode = () =>
    setStreamNodes((prev) => [...prev, { node_id: 0, role: prev.some((n) => n.role === "primary") ? "backup" : "primary", is_enabled: true }]);
  const removeNode = (idx: number) => setStreamNodes((prev) => prev.filter((_, i) => i !== idx));

  const setHeaderPair = (key: string, value: string) => {
    setSettings((prev) => {
      const current = { ...(prev.custom_headers_json ?? {}) };
      const cleanKey = key.trim();
      if (!cleanKey) return prev;
      if (!value.trim()) {
        delete current[cleanKey];
      } else {
        current[cleanKey] = value.trim();
      }
      return { ...prev, custom_headers_json: current };
    });
  };

  const editorActions = (
    <div className="actions" style={{ marginBottom: 10, flexWrap: "wrap" }}>
      <button className={`btn ${activeTab === "overview" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("overview")}>
        {t("streams.tabs.overview")}
      </button>
      <button className={`btn ${activeTab === "sources" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("sources")}>
        {t("streams.tabs.sources")}
      </button>
      <button className={`btn ${activeTab === "delivery" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("delivery")}>
        {t("streams.tabs.delivery")}
      </button>
      <button
        className={`btn ${activeTab === "nodes" ? "btn-primary" : "btn-secondary"}`}
        onClick={() => setActiveTab("nodes")}
        disabled={isDirectBypassMode}
        title={isDirectBypassMode ? t("streams.nodes.disabledHint") : undefined}
      >
        {t("streams.tabs.nodes")}
      </button>
      <button className={`btn ${activeTab === "runtime" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("runtime")}>
        {t("streams.tabs.runtime")}
      </button>
    </div>
  );

  return (
    <>
      <PageHeader title={resolvedTitle} />
      {error ? <p className="error-text">{error}</p> : null}
      <section className="card">
        <div className="kpi-grid compact">
          <article className="card kpi-card">
            <div className="kpi-label">{t("streams.kpi.total")}</div>
            <div className="kpi-value">{streamKpis.total}</div>
          </article>
          {!isResellerViewOnly ? (
            <>
              <article className="card kpi-card">
                <div className="kpi-label">{t("streams.kpi.online")}</div>
                <div className="kpi-value">{streamKpis.online}</div>
              </article>
              <article className="card kpi-card">
                <div className="kpi-label">{t("streams.kpi.onDemand")}</div>
                <div className="kpi-value">{streamKpis.onDemand}</div>
              </article>
              <article className="card kpi-card">
                <div className="kpi-label">{t("streams.kpi.offline")}</div>
                <div className="kpi-value">{streamKpis.offline}</div>
              </article>
            </>
          ) : null}
        </div>
      </section>
      <FilterBar>
        <button className="btn btn-secondary" type="button" onClick={() => void load()} disabled={loading}>
          {t("streams.actions.refresh")}
        </button>
        {!isResellerViewOnly ? (
          <>
            <button className="btn btn-secondary" type="button" onClick={openCreateEditor} disabled={loading}>
              {lockedStreamType === "radio" ? t("streams.actions.newRadio") : t("streams.actions.newStream")}
            </button>
            <button
              className="btn btn-secondary"
              type="button"
              onClick={() => navigate(`/bouquets${lockedStreamType === "radio" ? "?content_type=radio" : ""}`)}
              disabled={loading}
            >
              {t("streams.actions.newBouquet")}
            </button>
            {selectedStreamID || !showCreateEditor ? null : (
              <>
                {editorActions}
                <button className="btn btn-primary" type="button" onClick={() => void saveStream()} disabled={loading}>
                  {t("streams.actions.saveStream")}
                </button>
                <button className="btn btn-secondary" type="button" onClick={() => void restartStream()} disabled={loading}>
                  {t("streams.actions.restartStream")}
                </button>
              </>
            )}
            {selectedStreamID || showCreateEditor ? (
              <button className="btn btn-secondary" type="button" onClick={resetEditor} disabled={loading}>
                {t("streams.actions.cancel")}
              </button>
            ) : null}
          </>
        ) : null}
      </FilterBar>

      {!isResellerViewOnly && !selectedStreamID && showCreateEditor && activeTab === "overview" ? (
        <section className="card">
        <h3 style={{ marginTop: 0 }}>{selectedStreamID ? t("streams.editor.edit", { id: selectedStreamID }) : t("streams.editor.create")}</h3>
        <div className="inline-form">
          <label className="field">
            <span>{t("streams.editor.name")}</span>
            <input value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          {lockedStreamType ? (
            <label className="field">
              <span>{t("streams.editor.type")}</span>
              <input value={lockedStreamType.toUpperCase()} disabled />
            </label>
          ) : (
            <label className="field">
              <span>{t("streams.editor.type")}</span>
              <select value={streamType} onChange={(e) => setStreamType(e.target.value as StreamType)}>
                <option value="live">LIVE</option>
                <option value="radio">RADIO</option>
                <option value="direct_source">DIRECT_SOURCE</option>
                <option value="ts_source">TS_SOURCE</option>
              </select>
            </label>
          )}
          <label className="field">
            <span>{t("streams.editor.bouquet")}</span>
            <select value={bouquetID} onChange={(e) => setBouquetID(e.target.value ? Number(e.target.value) : "")}>
              <option value="">{t("streams.editor.selectBouquet")}</option>
              {filteredBouquets.map((bq) => (
                <option key={bq.id} value={bq.id}>
                  {`${bq.name} [${bq.content_type.toUpperCase()}]`}
                </option>
              ))}
            </select>
          </label>
        </div>
        <div className="inline-form">
          <label className="field">
            <span>{t("streams.editor.status")}</span>
            <select value={status} onChange={(e) => setStatus(e.target.value as EntityStatus)}>
              <option value="active">{t("streams.status.active")}</option>
              <option value="disabled">{t("streams.status.disabled")}</option>
            </select>
          </label>
          <label className="field">
            <span>{t("streams.editor.playbackMode")}</span>
            <select
              value={settings.on_demand ? "on_demand" : "online"}
              onChange={(e) => setSettings((p) => ({ ...p, on_demand: e.target.value === "on_demand" }))}
            >
              <option value="online">{t("streams.playback.online")}</option>
              <option value="on_demand">{t("streams.playback.onDemand")}</option>
            </select>
          </label>
          <label className="field">
            <span>{t("streams.editor.logoUrl")}</span>
            <input value={logoURL} onChange={(e) => setLogoURL(e.target.value)} placeholder="https://..." />
          </label>
          <label className="field">
            <span>{t("streams.editor.epgId")}</span>
            <input value={epgID} onChange={(e) => setEPGID(e.target.value)} />
          </label>
        </div>
        <label className="field">
          <span>{t("streams.editor.notes")}</span>
          <textarea value={notes} onChange={(e) => setNotes(e.target.value)} rows={2} />
        </label>
        </section>
      ) : null}

      {!isResellerViewOnly && !selectedStreamID && showCreateEditor && activeTab === "sources" ? (
        <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("streams.sources.title")}</h3>
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-secondary" type="button" onClick={addSource} disabled={loading}>
            {t("streams.sources.add")}
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>URL</th>
                <th>{t("streams.sources.priority")}</th>
                <th>{t("streams.editor.type")}</th>
                <th>{t("streams.sources.active")}</th>
                <th>{t("streams.table.action")}</th>
              </tr>
            </thead>
            <tbody>
              {sources.map((src, idx) => (
                <tr key={`src-${idx}`}>
                  <td>
                    <input value={src.source_url} onChange={(e) => updateSource(idx, { source_url: e.target.value })} />
                  </td>
                  <td>
                    <input
                      type="number"
                      min={1}
                      value={src.priority}
                      onChange={(e) => updateSource(idx, { priority: Number(e.target.value) || 1 })}
                    />
                  </td>
                  <td>
                    <select value={src.source_type} onChange={(e) => updateSource(idx, { source_type: e.target.value as SourceType })}>
                      <option value="http">http</option>
                      <option value="https">https</option>
                      <option value="udp">udp</option>
                      <option value="rtmp">rtmp</option>
                      <option value="rtp">rtp</option>
                      <option value="ts">ts</option>
                    </select>
                  </td>
                  <td>
                    <input type="checkbox" checked={src.is_active} onChange={(e) => updateSource(idx, { is_active: e.target.checked })} />
                  </td>
                  <td>
                    <button className="btn btn-danger" type="button" onClick={() => removeSource(idx)} disabled={loading}>
                      {t("streams.actions.remove")}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        </section>
      ) : null}

      {!isResellerViewOnly && !selectedStreamID && showCreateEditor && activeTab === "delivery" ? (
        <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("streams.delivery.title")}</h3>
        <div className="inline-form">
          <label className="field">
            <span>{t("streams.delivery.mode")}</span>
            <select value={settings.delivery_mode} onChange={(e) => setSettings((p) => ({ ...p, delivery_mode: e.target.value as DeliveryMode }))}>
              <option value="direct">direct</option>
              <option value="hls">hls</option>
              <option value="pts">pts</option>
              <option value="ts">ts</option>
            </select>
          </label>
          <label className="field">
            <span>{t("streams.delivery.ffmpegProfile")}</span>
            <select
              value={settings.ffmpeg_profile_id ?? ""}
              onChange={(e) => setSettings((p) => ({ ...p, ffmpeg_profile_id: e.target.value }))}
            >
              <option value="">{t("streams.delivery.globalProfile")}</option>
              {ffmpegProfiles.map((p) => (
                <option key={`stream-ff-${p.id}`} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            <span>{t("streams.delivery.probeTimeout")}</span>
            <input
              type="number"
              min={1}
              value={settings.probe_timeout_sec}
              onChange={(e) => setSettings((p) => ({ ...p, probe_timeout_sec: Number(e.target.value) || 1 }))}
            />
          </label>
          <label className="field">
            <span>{t("streams.delivery.readTimeout")}</span>
            <input
              type="number"
              min={1}
              value={settings.read_timeout_sec}
              onChange={(e) => setSettings((p) => ({ ...p, read_timeout_sec: Number(e.target.value) || 1 }))}
            />
          </label>
        </div>
        <div className="inline-form">
          <label className="field">
            <span>
              <input type="checkbox" checked={settings.on_demand} onChange={(e) => setSettings((p) => ({ ...p, on_demand: e.target.checked }))} /> {t("streams.delivery.onDemandFlag")}
            </span>
          </label>
          <label className="field">
            <span>
              <input type="checkbox" checked={Boolean(settings.archive_enabled)} onChange={(e) => setSettings((p) => ({ ...p, archive_enabled: e.target.checked }))} /> {t("streams.delivery.tvArchive")}
            </span>
          </label>
          <label className="field">
            <span>{t("streams.delivery.tvArchiveHours")}</span>
            <select value={Number(settings.archive_hours || 24)} onChange={(e) => setSettings((p) => ({ ...p, archive_hours: Number(e.target.value) || 24 }))}>
              <option value={24}>24</option>
              <option value={72}>72</option>
              <option value={168}>168</option>
            </select>
          </label>
          <label className="field">
            <span>{t("streams.delivery.tvArchiveLB")}</span>
            <select
              value={settings.archive_node_id ?? ""}
              onChange={(e) => setSettings((p) => ({ ...p, archive_node_id: e.target.value ? Number(e.target.value) : null }))}
            >
              <option value="">{t("streams.delivery.tvArchiveLBNone")}</option>
              {nodes.map((n) => (
                <option key={`archive-${n.id}`} value={Number(String(n.id).replace("lb:", ""))}>
                  {n.name}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            <span>
              <input type="checkbox" checked={settings.use_cache} onChange={(e) => setSettings((p) => ({ ...p, use_cache: e.target.checked }))} /> {t("streams.delivery.useCache")}
            </span>
          </label>
          <label className="field">
            <span>
              <input
                type="checkbox"
                checked={settings.restart_on_fail}
                onChange={(e) => setSettings((p) => ({ ...p, restart_on_fail: e.target.checked }))}
              />{" "}
              {t("streams.delivery.restartOnFail")}
            </span>
          </label>
          <label className="field">
            <span>
              <input
                type="checkbox"
                checked={settings.scheduled_restart_enabled}
                onChange={(e) => setSettings((p) => ({ ...p, scheduled_restart_enabled: e.target.checked }))}
              />{" "}
              {t("streams.delivery.scheduledRestartEnabled")}
            </span>
          </label>
          <label className="field">
            <span>{t("streams.delivery.scheduledRestartTime")}</span>
            <input
              value={settings.scheduled_restart_time ?? ""}
              onChange={(e) => setSettings((p) => ({ ...p, scheduled_restart_time: e.target.value }))}
              placeholder="03:30"
            />
          </label>
        </div>
        <div className="inline-form">
          <label className="field">
            <span>{t("streams.delivery.userAgent")}</span>
            <input value={settings.user_agent ?? ""} onChange={(e) => setSettings((p) => ({ ...p, user_agent: e.target.value }))} />
          </label>
          <label className="field">
            <span>{t("streams.delivery.httpReferrer")}</span>
            <input value={settings.http_referrer ?? ""} onChange={(e) => setSettings((p) => ({ ...p, http_referrer: e.target.value }))} />
          </label>
          <label className="field">
            <span>{t("streams.delivery.customHeader")}</span>
            <input
              placeholder="X-Token: abc"
              onBlur={(e) => {
                const raw = e.target.value;
                const [k, ...rest] = raw.split(":");
                setHeaderPair(k ?? "", rest.join(":"));
                e.target.value = "";
              }}
            />
          </label>
        </div>
        </section>
      ) : null}

      {!isResellerViewOnly && !selectedStreamID && showCreateEditor && activeTab === "nodes" ? (
        <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("streams.nodes.title")}</h3>
        {isDirectBypassMode ? (
          <p className="page-note" style={{ marginTop: 0 }}>
            {t("streams.nodes.disabledHint")}
          </p>
        ) : null}
        {!isDirectBypassMode ? (
          <>
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-secondary" type="button" onClick={addNode} disabled={loading}>
            {t("streams.nodes.add")}
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{t("streams.nodes.node")}</th>
                <th>{t("streams.nodes.role")}</th>
                <th>{t("streams.nodes.enabled")}</th>
                <th>{t("streams.table.action")}</th>
              </tr>
            </thead>
            <tbody>
              {streamNodes.length ? (
                streamNodes.map((node, idx) => (
                  <tr key={`node-${idx}`}>
                    <td>
                      <select value={node.node_id || ""} onChange={(e) => updateNode(idx, { node_id: Number(e.target.value) || 0 })}>
                        <option value="">{t("streams.nodes.selectNode")}</option>
                        {nodes.map((n) => (
                          <option key={n.id} value={Number(String(n.id).replace("lb:", ""))}>
                            {n.name}
                          </option>
                        ))}
                      </select>
                    </td>
                    <td>
                      <select value={node.role} onChange={(e) => updateNode(idx, { role: e.target.value as NodeRole })}>
                        <option value="primary">primary</option>
                        <option value="backup">backup</option>
                        <option value="cascade">cascade</option>
                      </select>
                    </td>
                    <td>
                      <input type="checkbox" checked={node.is_enabled} onChange={(e) => updateNode(idx, { is_enabled: e.target.checked })} />
                    </td>
                    <td>
                      <button className="btn btn-danger" type="button" onClick={() => removeNode(idx)} disabled={loading}>
                        {t("streams.actions.remove")}
                      </button>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={4} className="muted-row">
                    {t("streams.nodes.none")}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
          </>
        ) : null}
        </section>
      ) : null}

      {!isResellerViewOnly && !selectedStreamID && showCreateEditor && activeTab === "runtime" ? (
        <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("streams.runtime.title")}</h3>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{t("streams.runtime.node")}</th>
                <th>{t("streams.runtime.status")}</th>
                <th>{t("streams.runtime.currentSource")}</th>
                <th>{t("streams.runtime.viewers")}</th>
                <th>{t("streams.runtime.lastOutput")}</th>
                <th>{t("streams.runtime.restartCount")}</th>
                <th>{t("streams.runtime.sourceFailCount")}</th>
                <th>{t("streams.runtime.lastSwitch")}</th>
                <th>{t("streams.runtime.lastError")}</th>
              </tr>
            </thead>
            <tbody>
              {runtimeRows.length ? (
                runtimeRows.map((row, idx) => (
                  <tr key={`rt-${idx}`}>
                    <td>{row.node_name}</td>
                    <td>{String(row.runtime_status || (row.is_running ? "running" : "offline")).toUpperCase()}</td>
                    <td title={row.current_source || (row.current_source_id ? `Source #${row.current_source_id}` : "-")}>
                      <small style={{ display: "inline-block", maxWidth: 340, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>
                        {row.current_source || (row.current_source_id ? `#${row.current_source_id}` : "-")}
                      </small>
                    </td>
                    <td>{row.viewer_count}</td>
                    <td>{row.last_output_at ? new Date(row.last_output_at).toLocaleString() : "-"}</td>
                    <td>{row.restart_count ?? 0}</td>
                    <td>{row.source_fail_count ?? 0}</td>
                    <td>{row.last_switch_at ? new Date(row.last_switch_at).toLocaleString() : "-"}</td>
                    <td>{row.last_error || "-"}</td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={9} className="muted-row">
                    {t("streams.runtime.none")}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
        </section>
      ) : null}
      <section className="card">
        <div className="inline-form" style={{ marginBottom: 10 }}>
          <label className="field" style={{ minWidth: 190, maxWidth: 260 }}>
            <span>{t("streams.filters.search")}</span>
            <input
              value={searchTerm}
              onChange={(e) => setSearchTerm(e.target.value)}
              placeholder={t("streams.filters.searchPlaceholder")}
            />
          </label>
          {!isResellerViewOnly ? (
            <label className="field" style={{ minWidth: 180, maxWidth: 240 }}>
              <span>{t("streams.filters.runtimeFilter")}</span>
              <select value={runtimeFilter} onChange={(e) => setRuntimeFilter(e.target.value as RuntimeFilterValue)}>
                <option value="all">{t("streams.filters.allRuntime")}</option>
                <option value="online">{t("streams.filters.runtimeOnline")}</option>
                <option value="on_demand">{t("streams.filters.runtimeOnDemand")}</option>
                <option value="offline">{t("streams.filters.runtimeOffline")}</option>
              </select>
            </label>
          ) : null}
          {!isResellerViewOnly ? (
            <label className="field" style={{ minWidth: 190, maxWidth: 260 }}>
              <span>{t("streams.filters.lbFilter")}</span>
              <select value={listLBFilter} onChange={(e) => setListLBFilter(e.target.value === "all" ? "all" : Number(e.target.value))}>
                <option value="all">{t("streams.filters.allLbs")}</option>
                {nodes.map((n) => (
                  <option key={`list-lb-${n.id}`} value={Number(String(n.id).replace("lb:", ""))}>
                    {n.name}
                  </option>
                ))}
              </select>
            </label>
          ) : null}
          <label className="field" style={{ minWidth: 240, maxWidth: 320 }}>
            <span>{t("streams.filters.bouquetFilter")}</span>
            <select value={listBouquetFilter} onChange={(e) => setListBouquetFilter(e.target.value === "all" ? "all" : Number(e.target.value))}>
              <option value="all">{t("streams.filters.allStreams")}</option>
              {listFilterBouquets.map((bq) => (
                <option key={`list-bq-${bq.id}`} value={bq.id}>
                  {`${bq.name} [${bq.content_type.toUpperCase()}]`}
                </option>
              ))}
            </select>
          </label>
        </div>
        <div className="table-wrap">
          <p className="page-note" style={{ margin: "0 0 8px 0" }}>
            {`Afișate: ${filteredStreams.length} / Total: ${visibleStreams.length}`}
          </p>
          <table className="table">
            <thead>
              <tr>
                <th>#</th>
                <th style={{ cursor: "pointer" }} onClick={() => toggleSort("id")}>{`${t("streams.table.id")} ${sortArrow("id")}`}</th>
                <th style={{ cursor: "pointer" }} onClick={() => toggleSort("name")}>{`${t("streams.table.name")} ${sortArrow("name")}`}</th>
                <th style={{ cursor: "pointer" }} onClick={() => toggleSort("stream_type")}>{`${t("streams.table.type")} ${sortArrow("stream_type")}`}</th>
                <th style={{ cursor: "pointer" }} onClick={() => toggleSort("bouquet_name")}>{`${t("streams.table.bouquet")} ${sortArrow("bouquet_name")}`}</th>
                {!isResellerViewOnly ? <th style={{ cursor: "pointer" }} onClick={() => toggleSort("status")}>{`${t("streams.table.status")} ${sortArrow("status")}`}</th> : null}
                {!isResellerViewOnly ? <th style={{ cursor: "pointer" }} onClick={() => toggleSort("source_count")}>{`${t("streams.table.sources")} ${sortArrow("source_count")}`}</th> : null}
                {!isResellerViewOnly ? <th style={{ cursor: "pointer" }} onClick={() => toggleSort("runtime_status")}>{`${t("streams.table.runtime")} ${sortArrow("runtime_status")}`}</th> : null}
                {!isResellerViewOnly ? <th style={{ cursor: "pointer" }} onClick={() => toggleSort("runtime_uptime")}>{`${t("streams.table.onlineFor")} ${sortArrow("runtime_uptime")}`}</th> : null}
                {!isResellerViewOnly ? <th style={{ cursor: "pointer" }} onClick={() => toggleSort("runtime_viewer_count")}>{`${t("streams.table.viewers")} ${sortArrow("runtime_viewer_count")}`}</th> : null}
                {!isResellerViewOnly ? <th>{t("streams.table.actions")}</th> : null}
              </tr>
            </thead>
            <tbody>
              {filteredStreams.length ? (
                filteredStreams.map((row) => (
                  <Fragment key={row.id}>
                  <tr key={row.id}>
                    <td>{streamListIndexByID.get(row.id) ?? "-"}</td>
                    <td>{row.id}</td>
                    <td>{row.name}</td>
                    <td>{row.stream_type.toUpperCase()}</td>
                    <td>{row.bouquet_name}</td>
                    {!isResellerViewOnly ? <td>{row.status}</td> : null}
                    {!isResellerViewOnly ? <td>{row.source_count}</td> : null}
                    {!isResellerViewOnly ? <td>{renderRuntimeBadge(row)}</td> : null}
                    {!isResellerViewOnly ? <td>{formatRuntimeUptime(row)}</td> : null}
                    {!isResellerViewOnly ? (
                      <td>
                        {row.runtime_viewer_count > 0 ? (
                          <button className="btn btn-secondary" type="button" onClick={() => void openViewersDialog(row)} disabled={loading}>
                            {row.runtime_viewer_count}
                          </button>
                        ) : (
                          0
                        )}
                      </td>
                    ) : null}
                    {!isResellerViewOnly ? (
                      <td>
                        <div className="actions">
                          <button
                            className="btn btn-secondary"
                            type="button"
                            onClick={() => {
                              if (selectedStreamID === row.id) {
                                resetEditor();
                                return;
                              }
                              void openStream(row.id);
                            }}
                            disabled={loading}
                          >
                            {t("streams.actions.open")}
                          </button>
                          <button className="btn btn-danger" type="button" onClick={() => void deleteStream(row.id)} disabled={loading}>
                            {t("streams.actions.delete")}
                          </button>
                        </div>
                      </td>
                    ) : null}
                  </tr>
                  {!isResellerViewOnly && selectedStreamID === row.id ? (
                    <tr key={`inline-editor-${row.id}`}>
                      <td colSpan={11}>
                        <section className="card" style={{ margin: 0 }}>
                          <div className="actions" style={{ marginBottom: 10, flexWrap: "wrap" }}>
                            {editorActions}
                            <button className="btn btn-primary" type="button" onClick={() => void saveStream({ closeAfterSave: true })} disabled={loading}>
                              {t("streams.actions.save")}
                            </button>
                            <button className="btn btn-secondary" type="button" onClick={() => void restartStream()} disabled={loading}>
                              {t("streams.actions.restart")}
                            </button>
                            <button className="btn btn-secondary" type="button" onClick={resetEditor} disabled={loading}>
                              {t("streams.actions.cancel")}
                            </button>
                          </div>

                          {!isResellerViewOnly && activeTab === "overview" ? (
                            <section className="card">
                            <h3 style={{ marginTop: 0 }}>{selectedStreamID ? t("streams.editor.edit", { id: selectedStreamID }) : t("streams.editor.create")}</h3>
                            <div className="inline-form">
                              <label className="field">
                                <span>{t("streams.editor.name")}</span>
                                <input value={name} onChange={(e) => setName(e.target.value)} />
                              </label>
                              {lockedStreamType ? (
                                <label className="field">
                                  <span>{t("streams.editor.type")}</span>
                                  <input value={lockedStreamType.toUpperCase()} disabled />
                                </label>
                              ) : (
                                <label className="field">
                                  <span>{t("streams.editor.type")}</span>
                                  <select value={streamType} onChange={(e) => setStreamType(e.target.value as StreamType)}>
                                    <option value="live">LIVE</option>
                                    <option value="radio">RADIO</option>
                                    <option value="direct_source">DIRECT_SOURCE</option>
                                    <option value="ts_source">TS_SOURCE</option>
                                  </select>
                                </label>
                              )}
                              <label className="field">
                                <span>{t("streams.editor.bouquet")}</span>
                                <select value={bouquetID} onChange={(e) => setBouquetID(e.target.value ? Number(e.target.value) : "")}>
                                  <option value="">{t("streams.editor.selectBouquet")}</option>
                                  {filteredBouquets.map((bq) => (
                                    <option key={bq.id} value={bq.id}>
                                      {`${bq.name} [${bq.content_type.toUpperCase()}]`}
                                    </option>
                                  ))}
                                </select>
                              </label>
                            </div>
                            <div className="inline-form">
                              <label className="field">
                                <span>{t("streams.editor.status")}</span>
                                <select value={status} onChange={(e) => setStatus(e.target.value as EntityStatus)}>
                                  <option value="active">{t("streams.status.active")}</option>
                                  <option value="disabled">{t("streams.status.disabled")}</option>
                                </select>
                              </label>
                              <label className="field">
                                <span>{t("streams.editor.playbackMode")}</span>
                                <select
                                  value={settings.on_demand ? "on_demand" : "online"}
                                  onChange={(e) => setSettings((p) => ({ ...p, on_demand: e.target.value === "on_demand" }))}
                                >
                                  <option value="online">{t("streams.playback.online")}</option>
                                  <option value="on_demand">{t("streams.playback.onDemand")}</option>
                                </select>
                              </label>
                              <label className="field">
                                <span>{t("streams.editor.logoUrl")}</span>
                                <input value={logoURL} onChange={(e) => setLogoURL(e.target.value)} placeholder="https://..." />
                              </label>
                              <label className="field">
                                <span>{t("streams.editor.epgId")}</span>
                                <input value={epgID} onChange={(e) => setEPGID(e.target.value)} />
                              </label>
                            </div>
                            <label className="field">
                              <span>{t("streams.editor.notes")}</span>
                              <textarea value={notes} onChange={(e) => setNotes(e.target.value)} rows={2} />
                            </label>
                            </section>
                          ) : null}

                          {!isResellerViewOnly && activeTab === "sources" ? (
                            <section className="card">
                            <h3 style={{ marginTop: 0 }}>{t("streams.sources.title")}</h3>
                            <div className="actions" style={{ marginBottom: 10 }}>
                              <button className="btn btn-secondary" type="button" onClick={addSource} disabled={loading}>
                                {t("streams.sources.add")}
                              </button>
                            </div>
                            <div className="table-wrap">
                              <table className="table">
                                <thead>
                                  <tr>
                                    <th>URL</th>
                                    <th>{t("streams.sources.priority")}</th>
                                    <th>{t("streams.editor.type")}</th>
                                    <th>{t("streams.sources.active")}</th>
                                    <th>{t("streams.table.action")}</th>
                                  </tr>
                                </thead>
                                <tbody>
                                  {sources.map((src, idx) => (
                                    <tr key={`src-inline-${idx}`}>
                                      <td>
                                        <input value={src.source_url} onChange={(e) => updateSource(idx, { source_url: e.target.value })} />
                                      </td>
                                      <td>
                                        <input
                                          type="number"
                                          min={1}
                                          value={src.priority}
                                          onChange={(e) => updateSource(idx, { priority: Number(e.target.value) || 1 })}
                                        />
                                      </td>
                                      <td>
                                        <select value={src.source_type} onChange={(e) => updateSource(idx, { source_type: e.target.value as SourceType })}>
                                          <option value="http">http</option>
                                          <option value="https">https</option>
                                          <option value="udp">udp</option>
                                          <option value="rtmp">rtmp</option>
                                          <option value="rtp">rtp</option>
                                          <option value="ts">ts</option>
                                        </select>
                                      </td>
                                      <td>
                                        <input type="checkbox" checked={src.is_active} onChange={(e) => updateSource(idx, { is_active: e.target.checked })} />
                                      </td>
                                      <td>
                                        <button className="btn btn-danger" type="button" onClick={() => removeSource(idx)} disabled={loading}>
                                          {t("streams.actions.remove")}
                                        </button>
                                      </td>
                                    </tr>
                                  ))}
                                </tbody>
                              </table>
                            </div>
                            </section>
                          ) : null}

                          {!isResellerViewOnly && activeTab === "delivery" ? (
                            <section className="card">
                            <h3 style={{ marginTop: 0 }}>{t("streams.delivery.title")}</h3>
                            <div className="inline-form">
                              <label className="field">
                                <span>{t("streams.delivery.mode")}</span>
                                <select value={settings.delivery_mode} onChange={(e) => setSettings((p) => ({ ...p, delivery_mode: e.target.value as DeliveryMode }))}>
                                  <option value="direct">direct</option>
                                  <option value="hls">hls</option>
                                  <option value="pts">pts</option>
                                  <option value="ts">ts</option>
                                </select>
                              </label>
                              <label className="field">
                                <span>{t("streams.delivery.ffmpegProfile")}</span>
                                <select
                                  value={settings.ffmpeg_profile_id ?? ""}
                                  onChange={(e) => setSettings((p) => ({ ...p, ffmpeg_profile_id: e.target.value }))}
                                >
                                  <option value="">{t("streams.delivery.globalProfile")}</option>
                                  {ffmpegProfiles.map((p) => (
                                    <option key={`stream-inline-ff-${p.id}`} value={p.id}>
                                      {p.name}
                                    </option>
                                  ))}
                                </select>
                              </label>
                              <label className="field">
                                <span>{t("streams.delivery.probeTimeout")}</span>
                                <input
                                  type="number"
                                  min={1}
                                  value={settings.probe_timeout_sec}
                                  onChange={(e) => setSettings((p) => ({ ...p, probe_timeout_sec: Number(e.target.value) || 1 }))}
                                />
                              </label>
                              <label className="field">
                                <span>{t("streams.delivery.readTimeout")}</span>
                                <input
                                  type="number"
                                  min={1}
                                  value={settings.read_timeout_sec}
                                  onChange={(e) => setSettings((p) => ({ ...p, read_timeout_sec: Number(e.target.value) || 1 }))}
                                />
                              </label>
                            </div>
                            <div className="inline-form">
                              <label className="field">
                                <span>
                                  <input type="checkbox" checked={settings.on_demand} onChange={(e) => setSettings((p) => ({ ...p, on_demand: e.target.checked }))} /> {t("streams.delivery.onDemandFlag")}
                                </span>
                              </label>
                              <label className="field">
                                <span>
                                  <input type="checkbox" checked={Boolean(settings.archive_enabled)} onChange={(e) => setSettings((p) => ({ ...p, archive_enabled: e.target.checked }))} /> {t("streams.delivery.tvArchive")}
                                </span>
                              </label>
                              <label className="field">
                                <span>{t("streams.delivery.tvArchiveHours")}</span>
                                <select value={Number(settings.archive_hours || 24)} onChange={(e) => setSettings((p) => ({ ...p, archive_hours: Number(e.target.value) || 24 }))}>
                                  <option value={24}>24</option>
                                  <option value={72}>72</option>
                                  <option value={168}>168</option>
                                </select>
                              </label>
                              <label className="field">
                                <span>{t("streams.delivery.tvArchiveLB")}</span>
                                <select
                                  value={settings.archive_node_id ?? ""}
                                  onChange={(e) => setSettings((p) => ({ ...p, archive_node_id: e.target.value ? Number(e.target.value) : null }))}
                                >
                                  <option value="">{t("streams.delivery.tvArchiveLBNone")}</option>
                                  {nodes.map((n) => (
                                    <option key={`archive-edit-${n.id}`} value={Number(String(n.id).replace("lb:", ""))}>
                                      {n.name}
                                    </option>
                                  ))}
                                </select>
                              </label>
                              <label className="field">
                                <span>
                                  <input type="checkbox" checked={settings.use_cache} onChange={(e) => setSettings((p) => ({ ...p, use_cache: e.target.checked }))} /> {t("streams.delivery.useCache")}
                                </span>
                              </label>
                              <label className="field">
                                <span>
                                  <input
                                    type="checkbox"
                                    checked={settings.restart_on_fail}
                                    onChange={(e) => setSettings((p) => ({ ...p, restart_on_fail: e.target.checked }))}
                                  />{" "}
                                  {t("streams.delivery.restartOnFail")}
                                </span>
                              </label>
                              <label className="field">
                                <span>
                                  <input
                                    type="checkbox"
                                    checked={settings.scheduled_restart_enabled}
                                    onChange={(e) => setSettings((p) => ({ ...p, scheduled_restart_enabled: e.target.checked }))}
                                  />{" "}
                                  {t("streams.delivery.scheduledRestartEnabled")}
                                </span>
                              </label>
                              <label className="field">
                                <span>{t("streams.delivery.scheduledRestartTime")}</span>
                                <input
                                  value={settings.scheduled_restart_time ?? ""}
                                  onChange={(e) => setSettings((p) => ({ ...p, scheduled_restart_time: e.target.value }))}
                                  placeholder="03:30"
                                />
                              </label>
                            </div>
                            <div className="inline-form">
                              <label className="field">
                                <span>{t("streams.delivery.userAgent")}</span>
                                <input value={settings.user_agent ?? ""} onChange={(e) => setSettings((p) => ({ ...p, user_agent: e.target.value }))} />
                              </label>
                              <label className="field">
                                <span>{t("streams.delivery.httpReferrer")}</span>
                                <input value={settings.http_referrer ?? ""} onChange={(e) => setSettings((p) => ({ ...p, http_referrer: e.target.value }))} />
                              </label>
                              <label className="field">
                                <span>{t("streams.delivery.customHeader")}</span>
                                <input
                                  placeholder="X-Token: abc"
                                  onBlur={(e) => {
                                    const raw = e.target.value;
                                    const [k, ...rest] = raw.split(":");
                                    setHeaderPair(k ?? "", rest.join(":"));
                                    e.target.value = "";
                                  }}
                                />
                              </label>
                            </div>
                            </section>
                          ) : null}

                          {!isResellerViewOnly && activeTab === "nodes" ? (
                            <section className="card">
                            <h3 style={{ marginTop: 0 }}>{t("streams.nodes.title")}</h3>
                            {isDirectBypassMode ? (
                              <p className="page-note" style={{ marginTop: 0 }}>
                                {t("streams.nodes.disabledHint")}
                              </p>
                            ) : null}
                            {!isDirectBypassMode ? (
                              <>
                            <div className="actions" style={{ marginBottom: 10 }}>
                              <button className="btn btn-secondary" type="button" onClick={addNode} disabled={loading}>
                                {t("streams.nodes.add")}
                              </button>
                            </div>
                            <div className="table-wrap">
                              <table className="table">
                                <thead>
                                  <tr>
                                    <th>{t("streams.nodes.node")}</th>
                                    <th>{t("streams.nodes.role")}</th>
                                    <th>{t("streams.nodes.enabled")}</th>
                                    <th>{t("streams.table.action")}</th>
                                  </tr>
                                </thead>
                                <tbody>
                                  {streamNodes.length ? (
                                    streamNodes.map((node, idx) => (
                                      <tr key={`node-inline-${idx}`}>
                                        <td>
                                          <select value={node.node_id || ""} onChange={(e) => updateNode(idx, { node_id: Number(e.target.value) || 0 })}>
                                            <option value="">{t("streams.nodes.selectNode")}</option>
                                            {nodes.map((n) => (
                                              <option key={n.id} value={Number(String(n.id).replace("lb:", ""))}>
                                                {n.name}
                                              </option>
                                            ))}
                                          </select>
                                        </td>
                                        <td>
                                          <select value={node.role} onChange={(e) => updateNode(idx, { role: e.target.value as NodeRole })}>
                                            <option value="primary">primary</option>
                                            <option value="backup">backup</option>
                                            <option value="cascade">cascade</option>
                                          </select>
                                        </td>
                                        <td>
                                          <input type="checkbox" checked={node.is_enabled} onChange={(e) => updateNode(idx, { is_enabled: e.target.checked })} />
                                        </td>
                                        <td>
                                          <button className="btn btn-danger" type="button" onClick={() => removeNode(idx)} disabled={loading}>
                                            {t("streams.actions.remove")}
                                          </button>
                                        </td>
                                      </tr>
                                    ))
                                  ) : (
                                    <tr>
                                      <td colSpan={4} className="muted-row">
                                        {t("streams.nodes.none")}
                                      </td>
                                    </tr>
                                  )}
                                </tbody>
                              </table>
                            </div>
                              </>
                            ) : null}
                            </section>
                          ) : null}

                          {!isResellerViewOnly && activeTab === "runtime" ? (
                            <section className="card">
                            <h3 style={{ marginTop: 0 }}>{t("streams.runtime.title")}</h3>
                            <div className="table-wrap">
                              <table className="table">
                                <thead>
                                  <tr>
                                    <th>{t("streams.runtime.node")}</th>
                                    <th>{t("streams.runtime.status")}</th>
                                    <th>{t("streams.runtime.currentSource")}</th>
                                    <th>{t("streams.runtime.viewers")}</th>
                                    <th>{t("streams.runtime.lastOutput")}</th>
                                    <th>{t("streams.runtime.restartCount")}</th>
                                    <th>{t("streams.runtime.sourceFailCount")}</th>
                                    <th>{t("streams.runtime.lastSwitch")}</th>
                                    <th>{t("streams.runtime.lastError")}</th>
                                  </tr>
                                </thead>
                                <tbody>
                                  {runtimeRows.length ? (
                                    runtimeRows.map((rt, idx) => (
                                      <tr key={`rt-inline-${idx}`}>
                                        <td>{rt.node_name}</td>
                                        <td>{String(rt.runtime_status || (rt.is_running ? "running" : "offline")).toUpperCase()}</td>
                                        <td title={rt.current_source || (rt.current_source_id ? `Source #${rt.current_source_id}` : "-")}>
                                          <small style={{ display: "inline-block", maxWidth: 340, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>
                                            {rt.current_source || (rt.current_source_id ? `#${rt.current_source_id}` : "-")}
                                          </small>
                                        </td>
                                        <td>{rt.viewer_count}</td>
                                        <td>{rt.last_output_at ? new Date(rt.last_output_at).toLocaleString() : "-"}</td>
                                        <td>{rt.restart_count ?? 0}</td>
                                        <td>{rt.source_fail_count ?? 0}</td>
                                        <td>{rt.last_switch_at ? new Date(rt.last_switch_at).toLocaleString() : "-"}</td>
                                        <td>{rt.last_error || "-"}</td>
                                      </tr>
                                    ))
                                  ) : (
                                    <tr>
                                      <td colSpan={9} className="muted-row">
                                        {t("streams.runtime.none")}
                                      </td>
                                    </tr>
                                  )}
                                </tbody>
                              </table>
                            </div>
                            </section>
                          ) : null}
                        </section>
                      </td>
                    </tr>
                  ) : null}
                  </Fragment>
                ))
              ) : (
                <tr>
                  <td colSpan={isResellerViewOnly ? 5 : 11}>{noDataMessage}</td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>
      {viewerDialog ? (
        <div className="modal-overlay" onClick={() => setViewerDialog(null)}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{t("streams.viewers.title", { name: viewerDialog.streamName, id: viewerDialog.streamId })}</h3>
            </div>
            <div className="modal-body">
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>{t("streams.viewers.user")}</th>
                      <th>IP</th>
                      <th>ISP</th>
                      <th>ASN</th>
                      <th>{t("streams.viewers.connections")}</th>
                      <th>{t("streams.viewers.kill")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {viewerDialog.items.length ? (
                      viewerDialog.items.map((row) => (
                        <tr key={`stream-viewer-${row.line_id}-${row.ip || "noip"}`}>
                          <td>{row.username}</td>
                          <td>{row.ip || "-"}</td>
                          <td>{row.isp || "-"}</td>
                          <td>{row.asn || "-"}</td>
                          <td>{row.active_sessions}</td>
                          <td>
                            <button
                              className="btn btn-danger"
                              type="button"
                              onClick={() => void killViewerConnections(row.line_id)}
                              disabled={loading}
                              title={t("streams.viewers.killConnection")}
                              aria-label={t("streams.viewers.killConnection")}
                            >
                              🔨
                            </button>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={6} className="muted-row">
                          {t("streams.viewers.none")}
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
              <div className="actions" style={{ marginTop: 10 }}>
                <button className="btn btn-secondary" type="button" onClick={() => setViewerDialog(null)}>
                  {t("common.close")}
                </button>
              </div>
            </div>
          </section>
        </div>
      ) : null}
      {dialogElement}
    </>
  );
}
