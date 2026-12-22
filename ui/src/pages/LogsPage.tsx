import { useEffect, useRef, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiGet, apiPost } from "../lib/api";
import { deliveryNodeNumericId, isDeliveryServer } from "../lib/deliveryNodes";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { useI18n } from "../i18n";

type LogItem = {
  id: number;
  action: string;
  created_at: string;
  actor_user_id?: number;
  metadata?: Record<string, unknown>;
  ip?: string;
  target_id?: string;
  amount?: number;
  from_user_id?: number;
  to_user_id?: number;
};

type LogsResponse = {
  items: LogItem[];
  has_more?: boolean;
  page_size?: number;
};

type LogScope = "geoip" | "auth" | "credits" | "clients" | "endusers" | "system";

type LogSettingsResponse = {
  scope: LogScope;
  retention_days: number;
  never_delete?: boolean;
  last_cleanup_at?: string;
};

type SystemLogKind = "lb_ffmpeg" | "lb_agent" | "lb_stream_monitor" | "lb_nginx" | "main_api" | "main_nginx" | "main_db" | "main_security";

type ServerNodeItem = {
  id: string;
  name: string;
  role: string;
  delivery_node_id?: number;
};

export default function LogsPage() {
  const { t } = useI18n();
  const [activeTab, setActiveTab] = useState<LogScope>("geoip");
  const [items, setItems] = useState<LogItem[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [retentionDays, setRetentionDays] = useState(30);
  const [neverDelete, setNeverDelete] = useState(false);
  const [lbNodes, setLBNodes] = useState<Array<{ id: string; name: string }>>([]);
  const [systemLBID, setSystemLBID] = useState("");
  const [systemKind, setSystemKind] = useState<SystemLogKind>("lb_ffmpeg");
  const [systemTail, setSystemTail] = useState(250);
  const [systemErrorsOnly, setSystemErrorsOnly] = useState(true);
  const [systemOutput, setSystemOutput] = useState("");
  const [enduserUsername, setEnduserUsername] = useState("");
  const [enduserQuery, setEnduserQuery] = useState("");
  const [enduserBeforeID, setEnduserBeforeID] = useState(0);
  const [enduserHasMore, setEnduserHasMore] = useState(false);
  const [enduserCursorStack, setEnduserCursorStack] = useState<number[]>([]);
  const systemFetchInFlightRef = useRef(false);
  const { showConfirmDialog, dialogElement } = usePanelDialogs();

  const fetchSystemLogs = async (silent = false) => {
    if (systemFetchInFlightRef.current) return;
    if (!silent) setBusy(true);
    try {
      systemFetchInFlightRef.current = true;
      const params = new URLSearchParams();
      params.set("kind", systemKind);
      params.set("tail", String(Math.min(5000, Math.max(50, Number(systemTail || 250)))));
      if (systemKind.startsWith("lb_") && systemLBID.trim()) {
        params.set("lb_id", systemLBID.trim());
      }
      if (systemKind === "lb_ffmpeg") {
        params.set("errors_only", systemErrorsOnly ? "1" : "0");
      }
      const resp = await apiGet<{ output: string }>(`/api/admin/logs/system?${params.toString()}`);
      setSystemOutput(String(resp.output ?? ""));
      setItems([]);
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("logs.errors.loadSystem"));
    } finally {
      systemFetchInFlightRef.current = false;
      if (!silent) setBusy(false);
    }
  };

  const loadEnduserLogs = async (opts?: { beforeID?: number; query?: string; silent?: boolean }) => {
    const silent = Boolean(opts?.silent);
    const beforeID = opts?.beforeID ?? enduserBeforeID;
    const query = (opts?.query ?? enduserQuery).trim();
    if (!silent) setBusy(true);
    try {
      const params = new URLSearchParams();
      params.set("limit", "100");
      if (beforeID > 0) params.set("before_id", String(beforeID));
      if (query) params.set("username", query);
      const resp = await apiGet<LogsResponse>(`/api/admin/logs/endusers?${params.toString()}`);
      setItems(Array.isArray(resp.items) ? resp.items : []);
      setEnduserHasMore(Boolean(resp.has_more));
      setEnduserBeforeID(beforeID);
      setEnduserQuery(query);
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("logs.errors.load"));
    } finally {
      if (!silent) setBusy(false);
    }
  };

  const loadLogs = async (tab: LogScope, silent = false) => {
    if (tab === "endusers") {
      await loadEnduserLogs({ silent });
      return;
    }
    if (!silent) setBusy(true);
    try {
      if (tab === "system") {
        await fetchSystemLogs(silent);
        return;
      }
      const path =
        tab === "geoip"
          ? "/api/admin/logs/geoip?limit=300"
          : tab === "auth"
            ? "/api/admin/logs/auth?limit=400"
            : tab === "credits"
              ? "/api/admin/logs/credits?limit=500"
              : "/api/admin/logs/clients?limit=500";
      const resp = await apiGet<LogsResponse>(path);
      setItems(Array.isArray(resp.items) ? resp.items : []);
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("logs.errors.load"));
    } finally {
      if (!silent) setBusy(false);
    }
  };

  const onSearchEndusers = () => {
    setEnduserCursorStack([]);
    void loadEnduserLogs({ beforeID: 0, query: enduserUsername });
  };

  const onEnduserPrev = () => {
    if (!enduserCursorStack.length) return;
    const stack = [...enduserCursorStack];
    const prevBefore = stack.pop() ?? 0;
    setEnduserCursorStack(stack);
    void loadEnduserLogs({ beforeID: prevBefore, query: enduserQuery });
  };

  const onEnduserNext = () => {
    if (!enduserHasMore || !items.length) return;
    const lastID = Number(items[items.length - 1]?.id || 0);
    if (lastID <= 0) return;
    setEnduserCursorStack((prev) => [...prev, enduserBeforeID]);
    void loadEnduserLogs({ beforeID: lastID, query: enduserQuery });
  };

  useEffect(() => {
    if (activeTab === "endusers") {
      setEnduserCursorStack([]);
      setEnduserBeforeID(0);
      void loadEnduserLogs({ beforeID: 0, query: enduserQuery, silent: false });
      return;
    }
    void loadLogs(activeTab);
  }, [activeTab]);

  useEffect(() => {
    if (activeTab !== "system") return;
    void loadLogs("system");
  }, [activeTab, systemKind, systemLBID, systemTail, systemErrorsOnly]);

  useEffect(() => {
    void (async () => {
      try {
        const resp = await apiGet<{ items: ServerNodeItem[] }>("/api/admin/servers");
        const items = Array.isArray(resp.items)
          ? resp.items
              .filter((x) => isDeliveryServer(x))
              .map((x) => ({
                id: String(deliveryNodeNumericId(x)),
                name: String(x.role || "").toUpperCase() === "MAIN" ? "Main Server" : String(x.name || x.id),
                main: String(x.role || "").toUpperCase() === "MAIN"
              }))
              .filter((x) => Number(x.id) > 0)
              .sort((a, b) => Number(b.main) - Number(a.main))
          : [];
        setLBNodes(items.map(({ id, name }) => ({ id, name })));
        if (!systemLBID && items.length > 0) {
          setSystemLBID(items[0].id);
        }
      } catch {
        // keep defaults
      }
    })();
  }, []);

  useEffect(() => {
    void (async () => {
      try {
        const resp = await apiGet<LogSettingsResponse>(`/api/admin/logs/settings?scope=${activeTab}`);
        const n = Number(resp.retention_days ?? 30);
        setRetentionDays(Number.isFinite(n) ? Math.min(3650, Math.max(1, Math.floor(n))) : 30);
        setNeverDelete(Boolean(resp.never_delete));
      } catch {
        // keep defaults
      }
    })();
  }, [activeTab]);

  useEffect(() => {
    const interval = window.setInterval(() => {
      if (document.visibilityState !== "visible") return;
      if (activeTab === "system") return;
      if (activeTab === "endusers") {
        if (enduserBeforeID > 0) return;
        void loadEnduserLogs({ beforeID: 0, query: enduserQuery, silent: true });
        return;
      }
      void loadLogs(activeTab, true);
    }, 10000);
    const onFocus = () => {
      if (activeTab === "system") return;
      if (activeTab === "endusers") {
        if (enduserBeforeID > 0) return;
        void loadEnduserLogs({ beforeID: 0, query: enduserQuery, silent: true });
        return;
      }
      void loadLogs(activeTab, true);
    };
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onFocus);
    return () => {
      window.clearInterval(interval);
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onFocus);
    };
  }, [activeTab, systemKind, systemLBID, systemTail, systemErrorsOnly, enduserBeforeID, enduserQuery]);

  const fmt = (raw: string) => {
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return raw || "-";
    return d.toLocaleString(undefined, {
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit"
    });
  };

  const asNum = (m: Record<string, unknown> | undefined, key: string) => {
    const v = Number(m?.[key] ?? 0);
    return Number.isFinite(v) ? v : 0;
  };

  const formatIP = (raw?: string) => {
    const v = String(raw ?? "").trim();
    if (!v) return "-";
    if (v.endsWith("/32")) return v.slice(0, -3);
    if (v.endsWith("/128")) return v.slice(0, -4);
    return v;
  };

  const onSaveRetention = async () => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<LogSettingsResponse>("/api/admin/logs/settings", {
        scope: activeTab,
        retention_days: Math.min(3650, Math.max(1, Math.floor(retentionDays || 30))),
        never_delete: neverDelete
      });
      const n = Number(resp.retention_days ?? retentionDays);
      setRetentionDays(Number.isFinite(n) ? Math.min(3650, Math.max(1, Math.floor(n))) : 30);
      setNeverDelete(Boolean(resp.never_delete));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("logs.errors.saveRetention"));
    } finally {
      setBusy(false);
    }
  };

  const onDeleteLogs = async () => {
    const ok = await showConfirmDialog(t("logs.confirm.deleteTabLogs", { tab: activeTab.toUpperCase() }));
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/logs/cleanup", { scope: activeTab });
      await loadLogs(activeTab);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("logs.errors.delete"));
    } finally {
      setBusy(false);
    }
  };

  const onLoadSystemLogs = async () => {
    try {
      await fetchSystemLogs(false);
    } catch {
      // fetchSystemLogs already handles errors.
    }
  };

  return (
    <>
      <PageHeader title={t("logs.title")} />
      <FilterBar>
        <button className={`btn ${activeTab === "geoip" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("geoip")}>
          {t("logs.tabs.geoip")}
        </button>
        <button className={`btn ${activeTab === "auth" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("auth")}>
          {t("logs.tabs.auth")}
        </button>
        <button className={`btn ${activeTab === "credits" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("credits")}>
          {t("logs.tabs.credits")}
        </button>
        <button className={`btn ${activeTab === "clients" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("clients")}>
          {t("logs.tabs.clients")}
        </button>
        <button className={`btn ${activeTab === "endusers" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("endusers")}>
          {t("logs.tabs.endusers")}
        </button>
        <button className={`btn ${activeTab === "system" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("system")}>
          {t("logs.tabs.system")}
        </button>
        <button className="btn btn-secondary" onClick={() => void loadLogs(activeTab)} disabled={busy}>
          {t("logs.actions.refresh")}
        </button>
        <button className="btn btn-danger" onClick={() => void onDeleteLogs()} disabled={busy}>
          {t("logs.actions.deleteTabLogs")}
        </button>
        <label className="field" style={{ minWidth: 210 }}>
          <span>{t("logs.retentionDays")}</span>
          <input
            type="number"
            min={1}
            max={3650}
            value={retentionDays}
            disabled={neverDelete}
            onChange={(e) => setRetentionDays(Math.min(3650, Math.max(1, Number(e.target.value || 30))))}
          />
        </label>
        <label className="inline-check">
          <input
            type="checkbox"
            checked={neverDelete}
            onChange={(e) => setNeverDelete(e.target.checked)}
          />
          {t("logs.neverDelete")}
        </label>
        <button className="btn btn-secondary" onClick={() => void onSaveRetention()} disabled={busy}>
          {t("logs.actions.saveTab", { tab: activeTab.toUpperCase() })}
        </button>
      </FilterBar>
      {activeTab === "geoip" ? (
        <section className="card">
          {error ? <p className="error-text">{error}</p> : null}
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("logs.columns.time")}</th>
                  <th>{t("logs.columns.action")}</th>
                  <th>{t("logs.columns.mode")}</th>
                  <th>{t("logs.columns.updated")}</th>
                  <th>{t("logs.columns.skipped")}</th>
                  <th>{t("logs.columns.errors")}</th>
                </tr>
              </thead>
              <tbody>
                {items.length ? (
                  items.map((row) => {
                    const meta = row.metadata ?? {};
                    return (
                      <tr key={`geoip-log-${row.id}`}>
                        <td>{fmt(row.created_at)}</td>
                        <td>{row.action}</td>
                        <td>{String(meta.mode ?? "-")}</td>
                        <td>{asNum(meta, "downloaded_count")}</td>
                        <td>{asNum(meta, "skipped_count")}</td>
                        <td>{asNum(meta, "error_count")}</td>
                      </tr>
                    );
                  })
                ) : (
                  <tr>
                    <td colSpan={6} className="muted-row">
                      {t("logs.empty.geoip")}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}
      {activeTab === "auth" ? (
        <section className="card">
          {error ? <p className="error-text">{error}</p> : null}
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("logs.columns.time")}</th>
                  <th>{t("logs.columns.action")}</th>
                  <th>{t("logs.columns.user")}</th>
                  <th>{t("logs.columns.role")}</th>
                  <th>{t("logs.columns.city")}</th>
                  <th>{t("logs.columns.country")}</th>
                  <th>{t("logs.columns.isp")}</th>
                  <th>{t("logs.columns.asn")}</th>
                  <th>{t("logs.columns.ip")}</th>
                </tr>
              </thead>
              <tbody>
                {items.length ? (
                  items.map((row) => {
                    const meta = row.metadata ?? {};
                    return (
                      <tr key={`auth-log-${row.id}`}>
                        <td>{fmt(row.created_at)}</td>
                        <td>{row.action}</td>
                        <td>{String(meta.username ?? row.target_id ?? "-")}</td>
                        <td>{String(meta.role ?? "-")}</td>
                        <td>{String(meta.city ?? "-")}</td>
                        <td>{String(meta.country ?? "-")}</td>
                        <td>{String(meta.isp ?? "-")}</td>
                        <td>{String(meta.asn ?? "-")}</td>
                        <td>{formatIP(row.ip)}</td>
                      </tr>
                    );
                  })
                ) : (
                  <tr>
                    <td colSpan={9} className="muted-row">
                      {t("logs.empty.auth")}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}
      {activeTab === "credits" ? (
        <section className="card">
          {error ? <p className="error-text">{error}</p> : null}
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("logs.columns.time")}</th>
                  <th>{t("logs.columns.action")}</th>
                  <th>{t("logs.columns.amount")}</th>
                  <th>{t("logs.columns.fromSender")}</th>
                  <th>{t("logs.columns.toReceiver")}</th>
                </tr>
              </thead>
              <tbody>
                {items.length ? (
                  items.map((row) => {
                    const meta = row.metadata ?? {};
                    return (
                      <tr key={`credit-log-${row.id}`}>
                        <td>{fmt(row.created_at)}</td>
                        <td>{row.action}</td>
                        <td>{Number(row.amount ?? meta.amount ?? 0).toFixed(2)}</td>
                        <td>{String(meta.from_label ?? row.from_user_id ?? meta.from_user_id ?? t("logs.values.system"))}</td>
                        <td>{String(meta.to_label ?? row.to_user_id ?? meta.to_user_id ?? t("logs.values.consumed"))}</td>
                      </tr>
                    );
                  })
                ) : (
                  <tr>
                    <td colSpan={5} className="muted-row">
                      {t("logs.empty.credits")}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}
      {activeTab === "clients" ? (
        <section className="card">
          {error ? <p className="error-text">{error}</p> : null}
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("logs.columns.time")}</th>
                  <th>{t("logs.columns.action")}</th>
                  <th>{t("logs.columns.line")}</th>
                  <th>{t("logs.columns.package")}</th>
                  <th>{t("logs.columns.credits")}</th>
                  <th>{t("logs.columns.addedBy")}</th>
                  <th>{t("logs.columns.deletedBy")}</th>
                  <th>{t("logs.columns.assignedTo")}</th>
                </tr>
              </thead>
              <tbody>
                {items.length ? (
                  items.map((row) => {
                    const meta = row.metadata ?? {};
                    return (
                      <tr key={`client-log-${row.id}`}>
                        <td>{fmt(row.created_at)}</td>
                        <td>{row.action}</td>
                        <td>{String(meta.line_username ?? meta.line_id ?? row.target_id ?? "-")}</td>
                        <td>{String(meta.package_code ?? (meta.test_24h ? t("logs.values.demo") : "-"))}</td>
                        <td>{Number(meta.credits_used ?? 0).toFixed(2)}</td>
                        <td>{String(meta.created_by_name ?? meta.extended_by_name ?? "-")}</td>
                        <td>{String(meta.deleted_by_name ?? "-")}</td>
                        <td>{String(meta.assigned_to ?? meta.owner_username ?? "-")}</td>
                      </tr>
                    );
                  })
                ) : (
                  <tr>
                    <td colSpan={8} className="muted-row">
                      {t("logs.empty.clients")}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}
      {activeTab === "endusers" ? (
        <section className="card">
          {error ? <p className="error-text">{error}</p> : null}
          <div className="inline-form" style={{ marginBottom: 10, alignItems: "flex-end" }}>
            <label className="field" style={{ minWidth: 240 }}>
              <span>{t("logs.searchUsername")}</span>
              <input
                value={enduserUsername}
                onChange={(e) => setEnduserUsername(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") onSearchEndusers();
                }}
                placeholder={t("logs.searchUsernamePlaceholder")}
              />
            </label>
            <button className="btn btn-primary" type="button" onClick={onSearchEndusers} disabled={busy}>
              {t("logs.actions.search")}
            </button>
            <span className="page-note">{t("logs.pagination.page", { page: enduserCursorStack.length + 1 })}</span>
            <button className="btn btn-secondary" type="button" onClick={onEnduserPrev} disabled={busy || enduserCursorStack.length === 0}>
              {t("common.previous")}
            </button>
            <button className="btn btn-secondary" type="button" onClick={onEnduserNext} disabled={busy || !enduserHasMore}>
              {t("common.next")}
            </button>
          </div>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("logs.columns.time")}</th>
                  <th>{t("logs.columns.action")}</th>
                  <th>{t("logs.columns.user")}</th>
                  <th>{t("logs.columns.ip")}</th>
                  <th>{t("logs.columns.city")}</th>
                  <th>{t("logs.columns.country")}</th>
                  <th>{t("logs.columns.isp")}</th>
                  <th>{t("logs.columns.lastStream")}</th>
                </tr>
              </thead>
              <tbody>
                {items.length ? (
                  items.map((row) => {
                    const meta = row.metadata ?? {};
                    return (
                      <tr key={`enduser-log-${row.id}`}>
                        <td>{fmt(row.created_at)}</td>
                        <td>{row.action}</td>
                        <td>{String(meta.username ?? "-")}</td>
                        <td>{formatIP(row.ip)}</td>
                        <td>{String(meta.city ?? "-")}</td>
                        <td>{String(meta.country ?? "-")}</td>
                        <td>{String(meta.isp ?? "-")}</td>
                        <td>{String(meta.last_stream ?? "-")}</td>
                      </tr>
                    );
                  })
                ) : (
                  <tr>
                    <td colSpan={8} className="muted-row">
                      {t("logs.empty.endusers")}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}
      {activeTab === "system" ? (
      <section className="card" style={{ marginTop: 12 }}>
        <h3 style={{ marginTop: 0 }}>{t("logs.system.title")}</h3>
        {error ? <p className="error-text">{error}</p> : null}
        <div className="inline-form">
          <label className="field" style={{ minWidth: 220 }}>
            <span>{t("logs.system.logType")}</span>
            <select value={systemKind} onChange={(e) => setSystemKind(e.target.value as SystemLogKind)}>
              <option value="lb_ffmpeg">{t("logs.system.kinds.lbFfmpeg")}</option>
              <option value="lb_agent">{t("logs.system.kinds.lbAgent")}</option>
              <option value="lb_stream_monitor">{t("logs.system.kinds.lbStreamMonitor")}</option>
              <option value="lb_nginx">{t("logs.system.kinds.lbNginx")}</option>
              <option value="main_api">{t("logs.system.kinds.mainApi")}</option>
              <option value="main_nginx">{t("logs.system.kinds.mainNginx")}</option>
              <option value="main_db">{t("logs.system.kinds.mainDb")}</option>
              <option value="main_security">{t("logs.system.kinds.mainSecurity")}</option>
            </select>
          </label>
          <label className="field" style={{ minWidth: 220 }}>
            <span>{t("logs.system.lbNode")}</span>
            <select value={systemLBID} onChange={(e) => setSystemLBID(e.target.value)} disabled={!systemKind.startsWith("lb_")}>
              <option value="">{t("logs.system.selectLb")}</option>
              {lbNodes.map((n) => (
                <option key={`log-lb-${n.id}`} value={n.id}>
                  {n.name}
                </option>
              ))}
            </select>
          </label>
          <label className="field" style={{ width: 140 }}>
            <span>{t("logs.system.tailLines")}</span>
            <input type="number" min={50} max={5000} value={systemTail} onChange={(e) => setSystemTail(Number(e.target.value || 250))} />
          </label>
          <label className="inline-check">
            <input type="checkbox" checked={systemErrorsOnly} disabled={systemKind !== "lb_ffmpeg"} onChange={(e) => setSystemErrorsOnly(e.target.checked)} />
            {t("logs.system.ffmpegErrorsOnly")}
          </label>
          <button className="btn btn-secondary" onClick={() => void onLoadSystemLogs()} disabled={busy}>
            {t("logs.system.loadLogs")}
          </button>
        </div>
        <textarea
          value={systemOutput}
          onChange={(e) => setSystemOutput(e.target.value)}
          rows={16}
          style={{ width: "100%", marginTop: 8 }}
          placeholder={t("logs.system.outputPlaceholder")}
        />
      </section>
      ) : null}
      {dialogElement}
    </>
  );
}
