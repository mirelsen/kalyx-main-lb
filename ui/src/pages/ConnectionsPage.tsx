import { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet } from "../lib/api";
import { formatDateTimeUniversal } from "../lib/datetime";

type Line = {
  id: number;
  username: string;
  status: string;
  max_connections: number;
  owner_reseller_id: number;
  expires_at?: string;
};

export default function ConnectionsPage() {
  const [params] = useSearchParams();
  const [items, setItems] = useState<Line[]>([]);
  const [error, setError] = useState("");
  const view = params.get("view") ?? "open";
  const title = view === "users" ? "Online Users" : "Open Connections";

  useEffect(() => {
    let mounted = true;
    async function load() {
      try {
        const resp = await apiGet<{ items: Line[] }>("/api/lines");
        if (!mounted) return;
        setItems(resp.items ?? []);
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : "Failed to load connections");
      }
    }
    void load();
    return () => {
      mounted = false;
    };
  }, []);

  const activeItems = useMemo(() => items.filter((item) => item.status === "ACTIVE"), [items]);

  return (
    <>
      <PageHeader title={title} />
      {error ? <p className="error-text">{error}</p> : null}
      <section className="card">
        <p className="page-note">
          Live per-session connection feed will be wired to playback telemetry. Until then, active lines are shown as
          current connected users.
        </p>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Username</th>
                <th>Status</th>
                <th>Max Connections</th>
                <th>Owner</th>
                <th>Expires</th>
              </tr>
            </thead>
            <tbody>
              {activeItems.map((line) => (
                <tr key={line.id}>
                  <td>{line.username}</td>
                  <td>
                    <StatusBadge value={line.status} />
                  </td>
                  <td>{line.max_connections}</td>
                  <td>{line.owner_reseller_id}</td>
                  <td>{formatDateTimeUniversal(line.expires_at)}</td>
                </tr>
              ))}
              {activeItems.length === 0 ? (
                <tr>
                  <td colSpan={5}>No active connections right now.</td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
