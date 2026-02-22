import { useEffect, useMemo, useState } from "react";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet } from "../lib/api";
import { getRole } from "../lib/auth";

type Line = { status: string };
type IPPoolEntry = { state: string };
type MigrationItem = { version: string; applied_at: string };

export default function DashboardPage() {
  const [lines, setLines] = useState<Line[]>([]);
  const [pool, setPool] = useState<IPPoolEntry[]>([]);
  const [migrations, setMigrations] = useState<MigrationItem[]>([]);
  const [error, setError] = useState("");
  const role = getRole();

  useEffect(() => {
    let mounted = true;
    async function load() {
      try {
        const linesResp = await apiGet<{ items: Line[] }>("/api/lines");
        if (!mounted) return;
        setLines(linesResp.items ?? []);

        if (role === "ADMIN") {
          const [poolResp, migResp] = await Promise.all([
            apiGet<{ items: IPPoolEntry[] }>("/api/admin/ip-pool"),
            apiGet<{ items: MigrationItem[] }>("/api/admin/migrations")
          ]);
          if (!mounted) return;
          setPool(poolResp.items ?? []);
          setMigrations(migResp.items ?? []);
        }
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : "Failed to load dashboard");
      }
    }
    void load();
    return () => {
      mounted = false;
    };
  }, [role]);

  const cards = useMemo(() => {
    const activeLines = lines.filter((line) => line.status === "ACTIVE").length;
    const activePool = pool.filter((entry) => entry.state === "ACTIVE").length;
    return [
      { label: "Active Lines", value: String(activeLines) },
      { label: "IP Pool Active", value: String(activePool) },
      { label: "Total IP Pool", value: String(pool.length) },
      { label: "Migrations", value: String(migrations.length) }
    ];
  }, [lines, pool, migrations.length]);

  return (
    <>
      <PageHeader title="Dashboard" />
      {error ? <p className="error-text">{error}</p> : null}
      <div className="kpi-grid">
        {cards.map((card) => (
          <article className="card kpi-card" key={card.label}>
            <div className="kpi-label">{card.label}</div>
            <div className="kpi-value">{card.value}</div>
          </article>
        ))}
      </div>
      <section className="card">
        <h2>Recent Events</h2>
        <table className="table">
          <thead>
            <tr>
              <th>Time</th>
              <th>Event</th>
              <th>Status</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>{migrations[0]?.applied_at ?? "-"}</td>
              <td>{migrations[0]?.version ?? "No migration history"}</td>
              <td>
                <StatusBadge value="active" />
              </td>
            </tr>
            <tr>
              <td>{migrations[1]?.applied_at ?? "-"}</td>
              <td>{migrations[1]?.version ?? "No migration history"}</td>
              <td>
                <StatusBadge value="active" />
              </td>
            </tr>
            <tr>
              <td>-</td>
              <td>Connect `/metrics` and audit feed in next iteration</td>
              <td>
                <StatusBadge value="cooldown" />
              </td>
            </tr>
          </tbody>
        </table>
      </section>
    </>
  );
}
