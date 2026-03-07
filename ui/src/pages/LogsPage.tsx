import { useEffect, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiGet } from "../lib/api";

type GeoIPLogItem = {
  id: number;
  action: string;
  created_at: string;
  metadata?: Record<string, unknown>;
};

type GeoIPLogsResponse = {
  items: GeoIPLogItem[];
};

export default function LogsPage() {
  const [activeTab, setActiveTab] = useState<"geoip">("geoip");
  const [items, setItems] = useState<GeoIPLogItem[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const loadGeoIPLogs = async (silent = false) => {
    if (!silent) setBusy(true);
    try {
      const resp = await apiGet<GeoIPLogsResponse>("/api/admin/logs/geoip?limit=300");
      setItems(Array.isArray(resp.items) ? resp.items : []);
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load GeoIP logs");
    } finally {
      if (!silent) setBusy(false);
    }
  };

  useEffect(() => {
    void loadGeoIPLogs();
    const interval = window.setInterval(() => {
      if (document.visibilityState !== "visible") return;
      void loadGeoIPLogs(true);
    }, 10000);
    const onFocus = () => void loadGeoIPLogs(true);
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onFocus);
    return () => {
      window.clearInterval(interval);
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onFocus);
    };
  }, []);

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

  return (
    <>
      <PageHeader title="Logs" />
      <FilterBar>
        <button className={`btn ${activeTab === "geoip" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("geoip")}>
          GeoIP
        </button>
        <button className="btn btn-secondary" onClick={() => void loadGeoIPLogs()} disabled={busy}>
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
    </>
  );
}
