import { useEffect, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiGet } from "../lib/api";

type LogItem = {
  id: number;
  action: string;
  created_at: string;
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

export default function LogsPage() {
  const [activeTab, setActiveTab] = useState<"geoip" | "auth" | "credits">("geoip");
  const [items, setItems] = useState<LogItem[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const loadLogs = async (tab: "geoip" | "auth" | "credits", silent = false) => {
    if (!silent) setBusy(true);
    try {
      const path = tab === "geoip" ? "/api/admin/logs/geoip?limit=300" : tab === "auth" ? "/api/admin/logs/auth?limit=400" : "/api/admin/logs/credits?limit=500";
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
  }, [activeTab]);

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
        <button className="btn btn-secondary" onClick={() => void loadLogs(activeTab)} disabled={busy}>
          Refresh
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
                        <td>{formatIP(row.ip)}</td>
                      </tr>
                    );
                  })
                ) : (
                  <tr>
                    <td colSpan={5} className="muted-row">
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
                  <th>From</th>
                  <th>To</th>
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
                        <td>{String(row.from_user_id ?? meta.from_user_id ?? "-")}</td>
                        <td>{String(row.to_user_id ?? meta.to_user_id ?? "-")}</td>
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
    </>
  );
}
