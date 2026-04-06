import { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { useI18n } from "../i18n";
import { apiGet } from "../lib/api";
import { formatDateTimeUniversal } from "../lib/datetime";

type Line = {
  id: number;
  username: string;
  owner_username?: string;
  status: string;
  max_connections: number;
  owner_reseller_id: number;
  expires_at?: string;
  active_sessions?: number;
  active_slot_count?: number;
  connection_slots?: Array<{
    session_id: string;
    stream_id: string;
    client_ip: string;
    user_agent: string;
    served_by_lb: string;
    last_seen_unix_ms: number;
  }>;
};

export default function ConnectionsPage() {
  const { t } = useI18n();
  const [params] = useSearchParams();
  const [items, setItems] = useState<Line[]>([]);
  const [error, setError] = useState("");
  const view = params.get("view") ?? "open";
  const title = view === "users" ? t("connections.title.onlineUsers") : t("connections.title.openConnections");

  useEffect(() => {
    let mounted = true;
    async function load() {
      try {
        const resp = await apiGet<{ items: Line[] }>("/api/lines?include_connection_slots=1");
        if (!mounted) return;
        setItems(resp.items ?? []);
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : t("connections.errors.loadFailed"));
      }
    }
    void load();
    const timerID = window.setInterval(() => {
      void load();
    }, 3000);
    return () => {
      mounted = false;
      window.clearInterval(timerID);
    };
  }, []);

  const activeItems = useMemo(() => items.filter((item) => Number(item.active_sessions ?? 0) > 0), [items]);

  return (
    <>
      <PageHeader title={title} />
      {error ? <p className="error-text">{error}</p> : null}
      <section className="card">
        <p className="page-note">{t("connections.description")}</p>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{t("connections.columns.username")}</th>
                <th>{t("connections.columns.status")}</th>
                <th>{t("connections.columns.activeSlots")}</th>
                <th>{t("connections.columns.currentStreamsLastSeen")}</th>
                <th>{t("connections.columns.maxConnections")}</th>
                <th>{t("connections.columns.owner")}</th>
                <th>{t("connections.columns.expires")}</th>
              </tr>
            </thead>
            <tbody>
              {activeItems.map((line) => (
                <tr key={line.id}>
                  <td>{line.username}</td>
                  <td>
                    <StatusBadge value={Number(line.active_sessions ?? 0) > 0 ? "ONLINE" : "OFFLINE"} />
                  </td>
                  <td>{Math.max(0, Number(line.active_slot_count ?? line.active_sessions ?? 0))}</td>
                  <td>
                    {(line.connection_slots ?? []).length > 0
                      ? (line.connection_slots ?? [])
                          .map((slot) => {
                            const stream = String(slot.stream_id || "-").trim() || "-";
                            const lb = String(slot.served_by_lb || "-").trim() || "-";
                            const seen = Number(slot.last_seen_unix_ms || 0) > 0
                              ? formatDateTimeUniversal(new Date(Number(slot.last_seen_unix_ms)).toISOString())
                              : "-";
                            return t("connections.slotSummary", { stream, lb, seen });
                          })
                          .join(" | ")
                      : "-"}
                  </td>
                  <td>{line.max_connections}</td>
                  <td>{String(line.owner_username || "").trim() || line.owner_reseller_id}</td>
                  <td>{formatDateTimeUniversal(line.expires_at)}</td>
                </tr>
              ))}
              {activeItems.length === 0 ? (
                <tr>
                  <td colSpan={7}>{t("connections.empty.noActiveNow")}</td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
