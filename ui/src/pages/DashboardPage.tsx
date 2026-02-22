import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet } from "../lib/api";
import { getRole } from "../lib/auth";

type Line = { status: string };
type IPPoolEntry = { state: string };
type MigrationItem = { version: string; applied_at: string };
type Node = { id: number; name: string; status: string; public_ip: string; last_heartbeat_at?: string };

export default function DashboardPage() {
  const navigate = useNavigate();
  const [lines, setLines] = useState<Line[]>([]);
  const [pool, setPool] = useState<IPPoolEntry[]>([]);
  const [migrations, setMigrations] = useState<MigrationItem[]>([]);
  const [nodes, setNodes] = useState<Node[]>([]);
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
          const [poolResp, migResp, nodesResp] = await Promise.all([
            apiGet<{ items: IPPoolEntry[] }>("/api/admin/ip-pool"),
            apiGet<{ items: MigrationItem[] }>("/api/admin/migrations"),
            apiGet<{ items: Node[] }>("/api/admin/nodes")
          ]);
          if (!mounted) return;
          setPool(poolResp.items ?? []);
          setMigrations(migResp.items ?? []);
          setNodes(nodesResp.items ?? []);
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

  const metricCards = useMemo(() => {
    const activeLines = lines.filter((line) => line.status === "ACTIVE").length;
    const onlineNodes = nodes.filter((node) => node.status === "ACTIVE").length;
    const offlineNodes = Math.max(nodes.length - onlineNodes, 0);
    const activePool = pool.filter((entry) => entry.state === "ACTIVE").length;
    return [
      { label: "Open Connections", value: String(activeLines) },
      { label: "Online Users", value: String(activeLines) },
      { label: "Online Streams", value: "0" },
      { label: "Offline Streams", value: "0" },
      { label: "Bandwidth Input", value: "0 Mbps" },
      { label: "Bandwidth Output", value: "0 Mbps" },
      { label: "Lines", value: String(lines.length), hint: `${activeLines} active` },
      { label: "Devices", value: "0", hint: "0 active / 0 trials" },
      { label: "Channels", value: "0" },
      { label: "Movies", value: "0" },
      { label: "Series", value: "0" },
      { label: "Episodes", value: "0" },
      { label: "Radio Stations", value: "0" },
      { label: "Servers", value: String(nodes.length), hint: `${onlineNodes} online / ${offlineNodes} offline` },
      { label: "Resellers", value: "0" },
      { label: "Restream URLs", value: "0" },
      { label: "IP Pool Active", value: String(activePool) },
      { label: "Migrations", value: String(migrations.length) }
    ];
  }, [lines, nodes, pool, migrations.length]);

  return (
    <>
      <PageHeader title="Dashboard" />
      {error ? <p className="error-text">{error}</p> : null}

      {role === "ADMIN" ? (
        <section className="lb-grid">
          {nodes.length ? (
            nodes.map((node) => (
              <article
                className="card lb-card"
                key={node.id}
                onClick={() => navigate("/infrastructure/nodes")}
                role="button"
                tabIndex={0}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    navigate("/infrastructure/nodes");
                  }
                }}
                title="Open LB settings"
              >
                <div className="lb-card-header">
                  <strong>{node.name}</strong>
                  <StatusBadge value={node.status} />
                </div>
                <div className="lb-card-meta">{node.public_ip}</div>
                <div className="lb-card-meta">Last heartbeat: {node.last_heartbeat_at ?? "-"}</div>
              </article>
            ))
          ) : (
            <article className="card lb-card lb-card-empty" onClick={() => navigate("/infrastructure/nodes")} role="button" tabIndex={0}>
              <div className="lb-card-header">
                <strong>No LB nodes registered</strong>
                <StatusBadge value="disabled" />
              </div>
              <div className="lb-card-meta">Click to open nodes configuration</div>
            </article>
          )}
        </section>
      ) : null}

      <div className="kpi-grid">
        {metricCards.map((card) => (
          <article className="card kpi-card" key={card.label}>
            <div className="kpi-label">{card.label}</div>
            <div className="kpi-value">{card.value}</div>
            {card.hint ? <div className="kpi-hint">{card.hint}</div> : null}
          </article>
        ))}
      </div>

      <section className="card">
        <h2>System Overview</h2>
        <table className="table">
          <thead>
            <tr>
              <th>Category</th>
              <th>Value</th>
              <th>State</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>LB Nodes</td>
              <td>{nodes.length}</td>
              <td>
                <StatusBadge value={nodes.length ? "active" : "disabled"} />
              </td>
            </tr>
            <tr>
              <td>Active Lines</td>
              <td>{lines.filter((line) => line.status === "ACTIVE").length}</td>
              <td>
                <StatusBadge value="active" />
              </td>
            </tr>
            <tr>
              <td>Last Migration</td>
              <td>{migrations[0]?.version ?? "No migration history"}</td>
              <td>
                <StatusBadge value={migrations[0] ? "active" : "cooldown"} />
              </td>
            </tr>
          </tbody>
        </table>
      </section>
    </>
  );
}
