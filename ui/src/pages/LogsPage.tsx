import { useEffect, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiGet, apiPost } from "../lib/api";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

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
};

type LogScope = "geoip" | "auth" | "credits" | "clients" | "endusers" | "system";

type LogSettingsResponse = {
  scope: LogScope;
  retention_days: number;
  never_delete?: boolean;
  last_cleanup_at?: string;
};

type SystemLogKind = "lb_ffmpeg" | "lb_agent" | "lb_nginx" | "main_api" | "main_nginx" | "main_db";

type ServerNodeItem = {
  id: string;
  name: string;
  role: string;
};

export default function LogsPage() {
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
  const { showConfirmDialog, dialogElement } = usePanelDialogs();

  const loadLogs = async (tab: LogScope, silent = false) => {
    if (!silent) setBusy(true);
    try {
      if (tab === "system") {
        const params = new URLSearchParams();
        params.set("kind", systemKind);
        params.set("tail", String(Math.min(5000, Math.max(50, Number(systemTail || 250)))));
        if (systemKind.startsWith("lb_")) {
          params.set("lb_id", systemLBID.trim());
        }
        if (systemKind === "lb_ffmpeg") {
          params.set("errors_only", systemErrorsOnly ? "1" : "0");
        }
        const resp = await apiGet<{ output: string }>(`/api/admin/logs/system?${params.toString()}`);
        setSystemOutput(String(resp.output ?? ""));
        setItems([]);
        setError("");
        return;
      }
      const path =
        tab === "geoip"
          ? "/api/admin/logs/geoip?limit=300"
          : tab === "auth"
            ? "/api/admin/logs/auth?limit=400"
            : tab === "credits"
              ? "/api/admin/logs/credits?limit=500"
              : tab === "clients"
                ? "/api/admin/logs/clients?limit=500"
                : "/api/admin/logs/endusers?limit=500";
      const resp = await apiGet<LogsResponse>(path);
      setItems(Array.isArray(resp.items) ? resp.items : []);
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load logs");
    } finally {
      if (!silent) setBusy(false);
    }
  };

  useEffect(() => {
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
          ? resp.items.filter((x) => String(x.id).startsWith("lb:")).map((x) => ({ id: String(x.id).replace("lb:", ""), name: String(x.name || x.id) }))
          : [];
        setLBNodes(items);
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
      void loadLogs(activeTab, true);
    }, 10000);
    const onFocus = () => void loadLogs(activeTab, true);
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onFocus);
    return () => {
      window.clearInterval(interval);
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onFocus);
    };
  }, [activeTab, systemKind, systemLBID, systemTail, systemErrorsOnly]);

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
      setError(err instanceof Error ? err.message : "Failed to save log retention");
    } finally {
      setBusy(false);
    }
  };

  const onDeleteLogs = async () => {
    const ok = await showConfirmDialog(`Stergi logurile pentru tabul ${activeTab.toUpperCase()}?`);
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/logs/cleanup", { scope: activeTab });
      await loadLogs(activeTab);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete logs");
    } finally {
      setBusy(false);
    }
  };

  const onLoadSystemLogs = async () => {
    if (systemKind.startsWith("lb_") && !systemLBID.trim()) {
      setError("Select an LB node for LB logs.");
      return;
    }
    try {
      setBusy(true);
      setError("");
      const params = new URLSearchParams();
      params.set("kind", systemKind);
      params.set("tail", String(Math.min(5000, Math.max(50, Number(systemTail || 250)))));
      if (systemKind.startsWith("lb_")) {
        params.set("lb_id", systemLBID.trim());
      }
      if (systemKind === "lb_ffmpeg") {
        params.set("errors_only", systemErrorsOnly ? "1" : "0");
      }
      const resp = await apiGet<{ output: string }>(`/api/admin/logs/system?${params.toString()}`);
      setSystemOutput(String(resp.output ?? ""));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load system logs");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title="Logs" />
      <FilterBar>
        <button className={`btn ${activeTab === "geoip" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("geoip")}>
          GeoIP
        </button>
        <button className={`btn ${activeTab === "auth" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("auth")}>
          Auth
        </button>
        <button className={`btn ${activeTab === "credits" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("credits")}>
          Credits
        </button>
        <button className={`btn ${activeTab === "clients" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("clients")}>
          Clients
        </button>
        <button className={`btn ${activeTab === "endusers" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("endusers")}>
          End-users
        </button>
        <button className={`btn ${activeTab === "system" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("system")}>
          System
        </button>
        <button className="btn btn-secondary" onClick={() => void loadLogs(activeTab)} disabled={busy}>
          Refresh
        </button>
        <button className="btn btn-danger" onClick={() => void onDeleteLogs()} disabled={busy}>
          Delete tab logs
        </button>
        <label className="field" style={{ minWidth: 210 }}>
          <span>Retention (days)</span>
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
          Never delete
        </label>
        <button className="btn btn-secondary" onClick={() => void onSaveRetention()} disabled={busy}>
          Save {activeTab.toUpperCase()}
        </button>
      </FilterBar>
      {activeTab === "geoip" ? (
        <section className="card">
          {error ? <p className="error-text">{error}</p> : null}
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Time</th>
                  <th>Action</th>
                  <th>Mode</th>
                  <th>Updated</th>
                  <th>Skipped</th>
                  <th>Errors</th>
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
                      No GeoIP update logs yet.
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
                  <th>Time</th>
                  <th>Action</th>
                  <th>User</th>
                  <th>Role</th>
                  <th>City</th>
                  <th>Country</th>
                  <th>ISP</th>
                  <th>ASN</th>
                  <th>IP</th>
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
                        <td>{row.target_id || "-"}</td>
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
                      No auth logs yet.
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
                  <th>Time</th>
                  <th>Action</th>
                  <th>Amount</th>
                  <th>From (sender)</th>
                  <th>To (receiver)</th>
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
                        <td>{String(meta.from_label ?? row.from_user_id ?? meta.from_user_id ?? "SYSTEM")}</td>
                        <td>{String(meta.to_label ?? row.to_user_id ?? meta.to_user_id ?? "CONSUMED")}</td>
                      </tr>
                    );
                  })
                ) : (
                  <tr>
                    <td colSpan={5} className="muted-row">
                      No credit logs yet.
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
                  <th>Time</th>
                  <th>Action</th>
                  <th>Line</th>
                  <th>Package</th>
                  <th>Credits</th>
                  <th>Added By</th>
                  <th>Deleted By</th>
                  <th>Assigned To</th>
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
                        <td>{String(meta.package_code ?? (meta.test_24h ? "demo" : "-"))}</td>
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
                      No client lifecycle logs yet.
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
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Time</th>
                  <th>Action</th>
                  <th>User</th>
                  <th>IP</th>
                  <th>City</th>
                  <th>Country</th>
                  <th>ISP</th>
                  <th>Last Stream</th>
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
                        <td>{String(meta.username ?? row.target_id ?? "-")}</td>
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
                      No end-user login logs yet.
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
        <h3 style={{ marginTop: 0 }}>System Logs (MAIN/LB)</h3>
        <div className="inline-form">
          <label className="field" style={{ minWidth: 220 }}>
            <span>Log type</span>
            <select value={systemKind} onChange={(e) => setSystemKind(e.target.value as SystemLogKind)}>
              <option value="lb_ffmpeg">LB FFmpeg</option>
              <option value="lb_agent">LB Agent</option>
              <option value="lb_nginx">LB Nginx</option>
              <option value="main_api">MAIN API</option>
              <option value="main_nginx">MAIN Nginx</option>
              <option value="main_db">MAIN Postgres</option>
            </select>
          </label>
          <label className="field" style={{ minWidth: 220 }}>
            <span>LB Node</span>
            <select value={systemLBID} onChange={(e) => setSystemLBID(e.target.value)} disabled={!systemKind.startsWith("lb_")}>
              <option value="">Select LB</option>
              {lbNodes.map((n) => (
                <option key={`log-lb-${n.id}`} value={n.id}>
                  {n.name}
                </option>
              ))}
            </select>
          </label>
          <label className="field" style={{ width: 140 }}>
            <span>Tail lines</span>
            <input type="number" min={50} max={5000} value={systemTail} onChange={(e) => setSystemTail(Number(e.target.value || 250))} />
          </label>
          <label className="inline-check">
            <input type="checkbox" checked={systemErrorsOnly} disabled={systemKind !== "lb_ffmpeg"} onChange={(e) => setSystemErrorsOnly(e.target.checked)} />
            FFmpeg errors only
          </label>
          <button className="btn btn-secondary" onClick={() => void onLoadSystemLogs()} disabled={busy}>
            Load logs
          </button>
        </div>
        <textarea
          value={systemOutput}
          onChange={(e) => setSystemOutput(e.target.value)}
          rows={16}
          style={{ width: "100%", marginTop: 8 }}
          placeholder="System logs output..."
        />
      </section>
      ) : null}
      {dialogElement}
    </>
  );
}
