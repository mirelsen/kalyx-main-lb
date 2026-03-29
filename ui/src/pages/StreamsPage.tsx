import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole } from "../lib/auth";

type StreamType = "live" | "radio" | "direct_source" | "ts_source";
type EntityStatus = "active" | "disabled";
type DeliveryMode = "direct" | "hls" | "pts" | "ts";
type SourceType = "http" | "https" | "udp" | "rtmp" | "rtp" | "ts";
type NodeRole = "primary" | "backup";
type StreamTab = "overview" | "sources" | "delivery" | "nodes" | "runtime";
type StreamSortKey = "id" | "name" | "stream_type" | "bouquet_name" | "status" | "source_count" | "runtime_status" | "runtime_viewer_count";
type SortDirection = "asc" | "desc";

type StreamListItem = {
  id: number;
  name: string;
  stream_type: StreamType;
  bouquet_id: number;
  bouquet_name: string;
  status: EntityStatus;
  source_count: number;
  running: boolean;
  runtime_status?: string;
  on_demand?: boolean;
  runtime_viewer_count: number;
  runtime_last_seen_at?: string;
  runtime_last_error?: string;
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
  custom_headers_json: {}
};

export default function StreamsPage({ pageTitle = "Streams", lockedStreamType = null }: StreamsPageProps) {
  const role = getRole();
  const isResellerViewOnly = role === "RESELLER" || role === "SUBRESELLER";
  const navigate = useNavigate();
  const { showConfirmDialog, showInfoDialog, dialogElement } = usePanelDialogs();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [streams, setStreams] = useState<StreamListItem[]>([]);
  const [bouquets, setBouquets] = useState<Bouquet[]>([]);
  const [nodes, setNodes] = useState<LBNode[]>([]);
  const [selectedStreamID, setSelectedStreamID] = useState<number | null>(null);
  const [activeTab, setActiveTab] = useState<StreamTab>("overview");
  const [searchTerm, setSearchTerm] = useState("");
  const [listBouquetFilter, setListBouquetFilter] = useState<number | "all">("all");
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
    const online = visibleStreams.filter((s) => String(s.runtime_status || "").toLowerCase() === "running").length;
    const offline = visibleStreams.length - online;
    return { total: visibleStreams.length, online, offline };
  }, [visibleStreams]);
  const renderRuntimeBadge = (row: StreamListItem) => {
    const running = String(row.runtime_status || "").toLowerCase() === "running";
    if (Boolean(row.on_demand)) {
      return <span style={{ color: "#f59e0b", fontWeight: 700 }}>{running ? "ONLINE" : "ON DEMAND"}</span>;
    }
    return <span style={{ color: running ? "#22c55e" : "#ef4444", fontWeight: 700 }}>{running ? "ONLINE" : "OFFLINE"}</span>;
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
    return bouquets.filter((b) => b.content_type === "live" || b.content_type === "radio");
  }, [bouquets, lockedStreamType]);

  const filteredStreams = useMemo(() => {
    let rows = visibleStreams;
    if (listBouquetFilter !== "all") {
      rows = rows.filter((row) => row.bouquet_id === listBouquetFilter);
    }
    const q = searchTerm.trim().toLowerCase();
    if (q) {
      rows = rows.filter((row) => {
        const hay = [
          String(row.id),
          row.name,
          row.stream_type,
          row.bouquet_name,
          row.status
        ]
          .join(" ")
          .toLowerCase();
        return hay.includes(q);
      });
    }
    const sorted = [...rows].sort((a, b) => {
      const runtimeA = String(a.runtime_status || (a.running ? "running" : "offline")).toLowerCase();
      const runtimeB = String(b.runtime_status || (b.running ? "running" : "offline")).toLowerCase();
      const values: Record<StreamSortKey, number | string> = {
        id: a.id,
        name: a.name,
        stream_type: a.stream_type,
        bouquet_name: a.bouquet_name,
        status: a.status,
        source_count: a.source_count,
        runtime_status: runtimeA,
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
  }, [visibleStreams, searchTerm, listBouquetFilter, sortKey, sortDirection]);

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

  const noDataMessage = useMemo(() => {
    if (!hasAnyVisibleStreams) return "No streams configured yet.";
    return "No streams match current filters.";
  }, [hasAnyVisibleStreams]);

  const load = async () => {
    try {
      setLoading(true);
      setError("");
      const [streamResp, bouquetResp] = await Promise.all([
        apiGet<{ items: StreamListItem[] }>("/api/streams?include_disabled=1"),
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
      setError(err instanceof Error ? err.message : "Failed to load streams");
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
        const streamResp = await apiGet<{ items: StreamListItem[] }>("/api/streams?include_disabled=1");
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
      setError(err instanceof Error ? err.message : "Failed to open stream");
    } finally {
      setLoading(false);
    }
  };

  const saveStream = async (opts?: { closeAfterSave?: boolean }): Promise<number | null> => {
    try {
      setLoading(true);
      setError("");
      if (!bouquetID) {
        await showInfoDialog("Select a bouquet before saving.", "Validation");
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
      setError(err instanceof Error ? err.message : "Failed to save stream");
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
        await showInfoDialog("Stream restarted and is ONLINE.", "Restart Stream");
      } else {
        await showInfoDialog(`Stream is OFFLINE: ${resp.reason || "check sources/nodes/settings"}.`, "Restart Stream");
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to restart stream");
    } finally {
      setLoading(false);
    }
  };

  const deleteStream = async (id: number) => {
    const ok = await showConfirmDialog("Delete this stream?", "Delete Stream");
    if (!ok) return;
    try {
      setLoading(true);
      setError("");
      await apiDelete(`/api/streams/${id}`);
      if (selectedStreamID === id) resetEditor();
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete stream");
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
      setError(err instanceof Error ? err.message : "Failed to load stream viewers");
    } finally {
      setLoading(false);
    }
  };

  const killViewerConnections = async (lineID: number) => {
    const ok = await showConfirmDialog("Kill this user connection?", "Kill Connection");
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
      setError(err instanceof Error ? err.message : "Failed to kill connection");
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
        Overview
      </button>
      <button className={`btn ${activeTab === "sources" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("sources")}>
        Sources
      </button>
      <button className={`btn ${activeTab === "delivery" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("delivery")}>
        Delivery
      </button>
      <button
        className={`btn ${activeTab === "nodes" ? "btn-primary" : "btn-secondary"}`}
        onClick={() => setActiveTab("nodes")}
        disabled={isDirectBypassMode}
        title={isDirectBypassMode ? "Nodes disabled for direct mode streams" : undefined}
      >
        Nodes
      </button>
      <button className={`btn ${activeTab === "runtime" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("runtime")}>
        Runtime
      </button>
    </div>
  );

  return (
    <>
      <PageHeader title={pageTitle} />
      {error ? <p className="error-text">{error}</p> : null}
      <section className="card">
        <div className="kpi-grid compact">
          <article className="card kpi-card">
            <div className="kpi-label">Total Streams</div>
            <div className="kpi-value">{streamKpis.total}</div>
          </article>
          <article className="card kpi-card">
            <div className="kpi-label">Running</div>
            <div className="kpi-value">{streamKpis.online}</div>
          </article>
          <article className="card kpi-card">
            <div className="kpi-label">Stopped</div>
            <div className="kpi-value">{streamKpis.offline}</div>
          </article>
        </div>
      </section>
      <FilterBar>
        <button className="btn btn-secondary" type="button" onClick={() => void load()} disabled={loading}>
          Refresh
        </button>
        {!isResellerViewOnly ? (
          <>
            <button className="btn btn-secondary" type="button" onClick={resetEditor} disabled={loading}>
              {lockedStreamType === "radio" ? "New radio channel" : "New stream"}
            </button>
            <button
              className="btn btn-secondary"
              type="button"
              onClick={() => navigate(`/bouquets${lockedStreamType === "radio" ? "?content_type=radio" : ""}`)}
              disabled={loading}
            >
              New bouquet
            </button>
            {selectedStreamID ? null : (
              <>
                {editorActions}
                <button className="btn btn-primary" type="button" onClick={() => void saveStream()} disabled={loading}>
                  Save stream
                </button>
                <button className="btn btn-secondary" type="button" onClick={() => void restartStream()} disabled={loading}>
                  Restart stream
                </button>
              </>
            )}
          </>
        ) : null}
        <label className="field" style={{ minWidth: 190, maxWidth: 260, marginLeft: "auto" }}>
          <span>Search</span>
          <input
            value={searchTerm}
            onChange={(e) => setSearchTerm(e.target.value)}
            placeholder="id, name, type..."
          />
        </label>
      </FilterBar>

      {!isResellerViewOnly && !selectedStreamID && activeTab === "overview" ? (
        <section className="card">
        <h3 style={{ marginTop: 0 }}>{selectedStreamID ? `Edit stream #${selectedStreamID}` : "Create stream"}</h3>
        <div className="inline-form">
          <label className="field">
            <span>Name</span>
            <input value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          {lockedStreamType ? (
            <label className="field">
              <span>Type</span>
              <input value={lockedStreamType.toUpperCase()} disabled />
            </label>
          ) : (
            <label className="field">
              <span>Type</span>
              <select value={streamType} onChange={(e) => setStreamType(e.target.value as StreamType)}>
                <option value="live">LIVE</option>
                <option value="radio">RADIO</option>
                <option value="direct_source">DIRECT_SOURCE</option>
                <option value="ts_source">TS_SOURCE</option>
              </select>
            </label>
          )}
          <label className="field">
            <span>Bouquet</span>
            <select value={bouquetID} onChange={(e) => setBouquetID(e.target.value ? Number(e.target.value) : "")}>
              <option value="">Select bouquet</option>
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
            <span>Status</span>
            <select value={status} onChange={(e) => setStatus(e.target.value as EntityStatus)}>
              <option value="active">active</option>
              <option value="disabled">disabled</option>
            </select>
          </label>
          <label className="field">
            <span>Playback mode</span>
            <select
              value={settings.on_demand ? "on_demand" : "online"}
              onChange={(e) => setSettings((p) => ({ ...p, on_demand: e.target.value === "on_demand" }))}
            >
              <option value="online">online</option>
              <option value="on_demand">on_demand</option>
            </select>
          </label>
          <label className="field">
            <span>Logo URL</span>
            <input value={logoURL} onChange={(e) => setLogoURL(e.target.value)} placeholder="https://..." />
          </label>
          <label className="field">
            <span>EPG ID</span>
            <input value={epgID} onChange={(e) => setEPGID(e.target.value)} />
          </label>
        </div>
        <label className="field">
          <span>Notes</span>
          <textarea value={notes} onChange={(e) => setNotes(e.target.value)} rows={2} />
        </label>
        </section>
      ) : null}

      {!isResellerViewOnly && !selectedStreamID && activeTab === "sources" ? (
        <section className="card">
        <h3 style={{ marginTop: 0 }}>Sources</h3>
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-secondary" type="button" onClick={addSource} disabled={loading}>
            Add source
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>URL</th>
                <th>Priority</th>
                <th>Type</th>
                <th>Active</th>
                <th>Action</th>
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
                      Remove
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        </section>
      ) : null}

      {!isResellerViewOnly && !selectedStreamID && activeTab === "delivery" ? (
        <section className="card">
        <h3 style={{ marginTop: 0 }}>Delivery Settings</h3>
        <div className="inline-form">
          <label className="field">
            <span>Delivery Mode</span>
            <select value={settings.delivery_mode} onChange={(e) => setSettings((p) => ({ ...p, delivery_mode: e.target.value as DeliveryMode }))}>
              <option value="direct">direct</option>
              <option value="hls">hls</option>
              <option value="pts">pts</option>
              <option value="ts">ts</option>
            </select>
          </label>
          <label className="field">
            <span>FFmpeg Profile (live)</span>
            <select
              value={settings.ffmpeg_profile_id ?? ""}
              onChange={(e) => setSettings((p) => ({ ...p, ffmpeg_profile_id: e.target.value }))}
            >
              <option value="">Use global active profile</option>
              {ffmpegProfiles.map((p) => (
                <option key={`stream-ff-${p.id}`} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            <span>Probe timeout (sec)</span>
            <input
              type="number"
              min={1}
              value={settings.probe_timeout_sec}
              onChange={(e) => setSettings((p) => ({ ...p, probe_timeout_sec: Number(e.target.value) || 1 }))}
            />
          </label>
          <label className="field">
            <span>Read timeout (sec)</span>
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
              <input type="checkbox" checked={settings.on_demand} onChange={(e) => setSettings((p) => ({ ...p, on_demand: e.target.checked }))} /> on_demand
            </span>
          </label>
          <label className="field">
            <span>
              <input type="checkbox" checked={settings.use_cache} onChange={(e) => setSettings((p) => ({ ...p, use_cache: e.target.checked }))} /> use_cache
            </span>
          </label>
          <label className="field">
            <span>
              <input
                type="checkbox"
                checked={settings.restart_on_fail}
                onChange={(e) => setSettings((p) => ({ ...p, restart_on_fail: e.target.checked }))}
              />{" "}
              restart_on_fail
            </span>
          </label>
          <label className="field">
            <span>
              <input
                type="checkbox"
                checked={settings.scheduled_restart_enabled}
                onChange={(e) => setSettings((p) => ({ ...p, scheduled_restart_enabled: e.target.checked }))}
              />{" "}
              scheduled_restart_enabled
            </span>
          </label>
          <label className="field">
            <span>scheduled_restart_time</span>
            <input
              value={settings.scheduled_restart_time ?? ""}
              onChange={(e) => setSettings((p) => ({ ...p, scheduled_restart_time: e.target.value }))}
              placeholder="03:30"
            />
          </label>
        </div>
        <div className="inline-form">
          <label className="field">
            <span>User-Agent</span>
            <input value={settings.user_agent ?? ""} onChange={(e) => setSettings((p) => ({ ...p, user_agent: e.target.value }))} />
          </label>
          <label className="field">
            <span>HTTP Referrer</span>
            <input value={settings.http_referrer ?? ""} onChange={(e) => setSettings((p) => ({ ...p, http_referrer: e.target.value }))} />
          </label>
          <label className="field">
            <span>Custom Header (key:value)</span>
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

      {!isResellerViewOnly && !selectedStreamID && activeTab === "nodes" ? (
        <section className="card">
        <h3 style={{ marginTop: 0 }}>Primary / Backup Nodes</h3>
        {isDirectBypassMode ? (
          <p className="page-note" style={{ marginTop: 0 }}>
            Nodes are disabled for direct mode streams.
          </p>
        ) : null}
        {!isDirectBypassMode ? (
          <>
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-secondary" type="button" onClick={addNode} disabled={loading}>
            Add node
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Node</th>
                <th>Role</th>
                <th>Enabled</th>
                <th>Action</th>
              </tr>
            </thead>
            <tbody>
              {streamNodes.length ? (
                streamNodes.map((node, idx) => (
                  <tr key={`node-${idx}`}>
                    <td>
                      <select value={node.node_id || ""} onChange={(e) => updateNode(idx, { node_id: Number(e.target.value) || 0 })}>
                        <option value="">Select node</option>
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
                      </select>
                    </td>
                    <td>
                      <input type="checkbox" checked={node.is_enabled} onChange={(e) => updateNode(idx, { is_enabled: e.target.checked })} />
                    </td>
                    <td>
                      <button className="btn btn-danger" type="button" onClick={() => removeNode(idx)} disabled={loading}>
                        Remove
                      </button>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={4} className="muted-row">
                    No nodes assigned.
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

      {!isResellerViewOnly && !selectedStreamID && activeTab === "runtime" ? (
        <section className="card">
        <h3 style={{ marginTop: 0 }}>Runtime Status</h3>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Node</th>
                <th>Status</th>
                <th>Current Source</th>
                <th>Viewers</th>
                <th>Last Output</th>
                <th>Restart Count</th>
                <th>Source Fail Count</th>
                <th>Last Switch</th>
                <th>Last Error</th>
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
                    No runtime status yet.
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
          <label className="field" style={{ minWidth: 240, maxWidth: 320 }}>
            <span>List bouquet filter</span>
            <select value={listBouquetFilter} onChange={(e) => setListBouquetFilter(e.target.value === "all" ? "all" : Number(e.target.value))}>
              <option value="all">All streams</option>
              {listFilterBouquets.map((bq) => (
                <option key={`list-bq-${bq.id}`} value={bq.id}>
                  {`${bq.name} [${bq.content_type.toUpperCase()}]`}
                </option>
              ))}
            </select>
          </label>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th style={{ cursor: "pointer" }} onClick={() => toggleSort("id")}>{`ID ${sortArrow("id")}`}</th>
                <th style={{ cursor: "pointer" }} onClick={() => toggleSort("name")}>{`Name ${sortArrow("name")}`}</th>
                <th style={{ cursor: "pointer" }} onClick={() => toggleSort("stream_type")}>{`Type ${sortArrow("stream_type")}`}</th>
                <th style={{ cursor: "pointer" }} onClick={() => toggleSort("bouquet_name")}>{`Bouquet ${sortArrow("bouquet_name")}`}</th>
                {!isResellerViewOnly ? <th style={{ cursor: "pointer" }} onClick={() => toggleSort("status")}>{`Status ${sortArrow("status")}`}</th> : null}
                {!isResellerViewOnly ? <th style={{ cursor: "pointer" }} onClick={() => toggleSort("source_count")}>{`Sources ${sortArrow("source_count")}`}</th> : null}
                {!isResellerViewOnly ? <th style={{ cursor: "pointer" }} onClick={() => toggleSort("runtime_status")}>{`Runtime ${sortArrow("runtime_status")}`}</th> : null}
                {!isResellerViewOnly ? <th style={{ cursor: "pointer" }} onClick={() => toggleSort("runtime_viewer_count")}>{`Viewers ${sortArrow("runtime_viewer_count")}`}</th> : null}
                {!isResellerViewOnly ? <th>Actions</th> : null}
              </tr>
            </thead>
            <tbody>
              {filteredStreams.length ? (
                filteredStreams.map((row) => (
                  <Fragment key={row.id}>
                  <tr key={row.id}>
                    <td>{row.id}</td>
                    <td>{row.name}</td>
                    <td>{row.stream_type.toUpperCase()}</td>
                    <td>{row.bouquet_name}</td>
                    {!isResellerViewOnly ? <td>{row.status}</td> : null}
                    {!isResellerViewOnly ? <td>{row.source_count}</td> : null}
                    {!isResellerViewOnly ? <td>{renderRuntimeBadge(row)}</td> : null}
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
                            Open
                          </button>
                          <button className="btn btn-danger" type="button" onClick={() => void deleteStream(row.id)} disabled={loading}>
                            Delete
                          </button>
                        </div>
                      </td>
                    ) : null}
                  </tr>
                  {!isResellerViewOnly && selectedStreamID === row.id ? (
                    <tr key={`inline-editor-${row.id}`}>
                      <td colSpan={9}>
                        <section className="card" style={{ margin: 0 }}>
                          <div className="actions" style={{ marginBottom: 10, flexWrap: "wrap" }}>
                            {editorActions}
                            <button className="btn btn-primary" type="button" onClick={() => void saveStream({ closeAfterSave: true })} disabled={loading}>
                              Save
                            </button>
                            <button className="btn btn-secondary" type="button" onClick={() => void restartStream()} disabled={loading}>
                              Restart
                            </button>
                            <button className="btn btn-secondary" type="button" onClick={resetEditor} disabled={loading}>
                              Cancel
                            </button>
                          </div>

                          {!isResellerViewOnly && activeTab === "overview" ? (
                            <section className="card">
                            <h3 style={{ marginTop: 0 }}>{selectedStreamID ? `Edit stream #${selectedStreamID}` : "Create stream"}</h3>
                            <div className="inline-form">
                              <label className="field">
                                <span>Name</span>
                                <input value={name} onChange={(e) => setName(e.target.value)} />
                              </label>
                              {lockedStreamType ? (
                                <label className="field">
                                  <span>Type</span>
                                  <input value={lockedStreamType.toUpperCase()} disabled />
                                </label>
                              ) : (
                                <label className="field">
                                  <span>Type</span>
                                  <select value={streamType} onChange={(e) => setStreamType(e.target.value as StreamType)}>
                                    <option value="live">LIVE</option>
                                    <option value="radio">RADIO</option>
                                    <option value="direct_source">DIRECT_SOURCE</option>
                                    <option value="ts_source">TS_SOURCE</option>
                                  </select>
                                </label>
                              )}
                              <label className="field">
                                <span>Bouquet</span>
                                <select value={bouquetID} onChange={(e) => setBouquetID(e.target.value ? Number(e.target.value) : "")}>
                                  <option value="">Select bouquet</option>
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
                                <span>Status</span>
                                <select value={status} onChange={(e) => setStatus(e.target.value as EntityStatus)}>
                                  <option value="active">active</option>
                                  <option value="disabled">disabled</option>
                                </select>
                              </label>
                              <label className="field">
                                <span>Playback mode</span>
                                <select
                                  value={settings.on_demand ? "on_demand" : "online"}
                                  onChange={(e) => setSettings((p) => ({ ...p, on_demand: e.target.value === "on_demand" }))}
                                >
                                  <option value="online">online</option>
                                  <option value="on_demand">on_demand</option>
                                </select>
                              </label>
                              <label className="field">
                                <span>Logo URL</span>
                                <input value={logoURL} onChange={(e) => setLogoURL(e.target.value)} placeholder="https://..." />
                              </label>
                              <label className="field">
                                <span>EPG ID</span>
                                <input value={epgID} onChange={(e) => setEPGID(e.target.value)} />
                              </label>
                            </div>
                            <label className="field">
                              <span>Notes</span>
                              <textarea value={notes} onChange={(e) => setNotes(e.target.value)} rows={2} />
                            </label>
                            </section>
                          ) : null}

                          {!isResellerViewOnly && activeTab === "sources" ? (
                            <section className="card">
                            <h3 style={{ marginTop: 0 }}>Sources</h3>
                            <div className="actions" style={{ marginBottom: 10 }}>
                              <button className="btn btn-secondary" type="button" onClick={addSource} disabled={loading}>
                                Add source
                              </button>
                            </div>
                            <div className="table-wrap">
                              <table className="table">
                                <thead>
                                  <tr>
                                    <th>URL</th>
                                    <th>Priority</th>
                                    <th>Type</th>
                                    <th>Active</th>
                                    <th>Action</th>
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
                                          Remove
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
                            <h3 style={{ marginTop: 0 }}>Delivery Settings</h3>
                            <div className="inline-form">
                              <label className="field">
                                <span>Delivery Mode</span>
                                <select value={settings.delivery_mode} onChange={(e) => setSettings((p) => ({ ...p, delivery_mode: e.target.value as DeliveryMode }))}>
                                  <option value="direct">direct</option>
                                  <option value="hls">hls</option>
                                  <option value="pts">pts</option>
                                  <option value="ts">ts</option>
                                </select>
                              </label>
                              <label className="field">
                                <span>FFmpeg Profile (live)</span>
                                <select
                                  value={settings.ffmpeg_profile_id ?? ""}
                                  onChange={(e) => setSettings((p) => ({ ...p, ffmpeg_profile_id: e.target.value }))}
                                >
                                  <option value="">Use global active profile</option>
                                  {ffmpegProfiles.map((p) => (
                                    <option key={`stream-inline-ff-${p.id}`} value={p.id}>
                                      {p.name}
                                    </option>
                                  ))}
                                </select>
                              </label>
                              <label className="field">
                                <span>Probe timeout (sec)</span>
                                <input
                                  type="number"
                                  min={1}
                                  value={settings.probe_timeout_sec}
                                  onChange={(e) => setSettings((p) => ({ ...p, probe_timeout_sec: Number(e.target.value) || 1 }))}
                                />
                              </label>
                              <label className="field">
                                <span>Read timeout (sec)</span>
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
                                  <input type="checkbox" checked={settings.on_demand} onChange={(e) => setSettings((p) => ({ ...p, on_demand: e.target.checked }))} /> on_demand
                                </span>
                              </label>
                              <label className="field">
                                <span>
                                  <input type="checkbox" checked={settings.use_cache} onChange={(e) => setSettings((p) => ({ ...p, use_cache: e.target.checked }))} /> use_cache
                                </span>
                              </label>
                              <label className="field">
                                <span>
                                  <input
                                    type="checkbox"
                                    checked={settings.restart_on_fail}
                                    onChange={(e) => setSettings((p) => ({ ...p, restart_on_fail: e.target.checked }))}
                                  />{" "}
                                  restart_on_fail
                                </span>
                              </label>
                              <label className="field">
                                <span>
                                  <input
                                    type="checkbox"
                                    checked={settings.scheduled_restart_enabled}
                                    onChange={(e) => setSettings((p) => ({ ...p, scheduled_restart_enabled: e.target.checked }))}
                                  />{" "}
                                  scheduled_restart_enabled
                                </span>
                              </label>
                              <label className="field">
                                <span>scheduled_restart_time</span>
                                <input
                                  value={settings.scheduled_restart_time ?? ""}
                                  onChange={(e) => setSettings((p) => ({ ...p, scheduled_restart_time: e.target.value }))}
                                  placeholder="03:30"
                                />
                              </label>
                            </div>
                            <div className="inline-form">
                              <label className="field">
                                <span>User-Agent</span>
                                <input value={settings.user_agent ?? ""} onChange={(e) => setSettings((p) => ({ ...p, user_agent: e.target.value }))} />
                              </label>
                              <label className="field">
                                <span>HTTP Referrer</span>
                                <input value={settings.http_referrer ?? ""} onChange={(e) => setSettings((p) => ({ ...p, http_referrer: e.target.value }))} />
                              </label>
                              <label className="field">
                                <span>Custom Header (key:value)</span>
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
                            <h3 style={{ marginTop: 0 }}>Primary / Backup Nodes</h3>
                            {isDirectBypassMode ? (
                              <p className="page-note" style={{ marginTop: 0 }}>
                                Nodes are disabled for direct mode streams.
                              </p>
                            ) : null}
                            {!isDirectBypassMode ? (
                              <>
                            <div className="actions" style={{ marginBottom: 10 }}>
                              <button className="btn btn-secondary" type="button" onClick={addNode} disabled={loading}>
                                Add node
                              </button>
                            </div>
                            <div className="table-wrap">
                              <table className="table">
                                <thead>
                                  <tr>
                                    <th>Node</th>
                                    <th>Role</th>
                                    <th>Enabled</th>
                                    <th>Action</th>
                                  </tr>
                                </thead>
                                <tbody>
                                  {streamNodes.length ? (
                                    streamNodes.map((node, idx) => (
                                      <tr key={`node-inline-${idx}`}>
                                        <td>
                                          <select value={node.node_id || ""} onChange={(e) => updateNode(idx, { node_id: Number(e.target.value) || 0 })}>
                                            <option value="">Select node</option>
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
                                          </select>
                                        </td>
                                        <td>
                                          <input type="checkbox" checked={node.is_enabled} onChange={(e) => updateNode(idx, { is_enabled: e.target.checked })} />
                                        </td>
                                        <td>
                                          <button className="btn btn-danger" type="button" onClick={() => removeNode(idx)} disabled={loading}>
                                            Remove
                                          </button>
                                        </td>
                                      </tr>
                                    ))
                                  ) : (
                                    <tr>
                                      <td colSpan={4} className="muted-row">
                                        No nodes assigned.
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
                            <h3 style={{ marginTop: 0 }}>Runtime Status</h3>
                            <div className="table-wrap">
                              <table className="table">
                                <thead>
                                  <tr>
                                    <th>Node</th>
                                    <th>Status</th>
                                    <th>Current Source</th>
                                    <th>Viewers</th>
                                    <th>Last Output</th>
                                    <th>Restart Count</th>
                                    <th>Source Fail Count</th>
                                    <th>Last Switch</th>
                                    <th>Last Error</th>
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
                                        No runtime status yet.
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
                  <td colSpan={isResellerViewOnly ? 4 : 9}>{noDataMessage}</td>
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
              <h3>{`Viewers for: ${viewerDialog.streamName} (#${viewerDialog.streamId})`}</h3>
            </div>
            <div className="modal-body">
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>User</th>
                      <th>IP</th>
                      <th>ISP</th>
                      <th>ASN</th>
                      <th>Connections</th>
                      <th>Kill</th>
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
                              title="Kill connection"
                              aria-label="Kill connection"
                            >
                              🔨
                            </button>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={6} className="muted-row">
                          No active viewers found.
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
              <div className="actions" style={{ marginTop: 10 }}>
                <button className="btn btn-secondary" type="button" onClick={() => setViewerDialog(null)}>
                  Close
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
