import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet } from "../lib/api";
import { getRole } from "../lib/auth";

type Line = { status: string };
type IPPoolEntry = { state: string };
type ServerItem = { id: string; name: string; role: string; status: string; public_ip: string; last_heartbeat_at?: string };
type MetricCard = { label: string; value: string; hint?: string; to: string };

export default function DashboardPage() {
  const navigate = useNavigate();
  const [lines, setLines] = useState<Line[]>([]);
  const [pool, setPool] = useState<IPPoolEntry[]>([]);
  const [servers, setServers] = useState<ServerItem[]>([]);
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
          const [poolResp, serversResp] = await Promise.all([
            apiGet<{ items: IPPoolEntry[] }>("/api/admin/ip-pool"),
            apiGet<{ items: ServerItem[] }>("/api/admin/servers")
          ]);
          if (!mounted) return;
          setPool(poolResp.items ?? []);
          setServers(serversResp.items ?? []);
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

  const metricCards = useMemo<MetricCard[]>(() => {
    const activeLines = lines.filter((line) => line.status === "ACTIVE").length;
    const onlineServers = servers.filter((server) => server.status === "ONLINE" || server.status === "ACTIVE").length;
    const offlineServers = Math.max(servers.length - onlineServers, 0);
    const activePool = pool.filter((entry) => entry.state === "ACTIVE").length;
    return [
      { label: "Open Connections", value: String(activeLines), to: "/connections?view=open" },
      { label: "Online Users", value: String(activeLines), to: "/connections?view=users" },
      { label: "Online Streams", value: "0", to: "/streams?state=online" },
      { label: "Offline Streams", value: "0", to: "/streams?state=offline" },
      { label: "Bandwidth Input", value: "0 Mbps", to: "/streams" },
      { label: "Bandwidth Output", value: "0 Mbps", to: "/streams" },
      { label: "Lines", value: String(lines.length), hint: `${activeLines} active`, to: "/lines" },
      { label: "Channels", value: "0", to: "/catalog/channels" },
      { label: "Movies", value: "0", to: "/catalog/movies" },
      { label: "Series", value: "0", to: "/catalog/series" },
      { label: "Episodes", value: "0", to: "/catalog/episodes" },
      { label: "Radio Stations", value: "0", to: "/catalog/radio" },
      { label: "Servers", value: String(servers.length), hint: `${onlineServers} online / ${offlineServers} offline`, to: "/infrastructure/servers" },
      { label: "Resellers", value: "0", to: "/catalog/resellers" },
      { label: "Restream URLs", value: "0", to: "/catalog/restreams" },
      { label: "IP Pool Active", value: String(activePool), to: "/infrastructure/ip-pool" }
    ];
  }, [lines, servers, pool]);

  const lbServers = useMemo(() => servers.filter((server) => server.role === "LB"), [servers]);

  return (
    <>
      <PageHeader title="Dashboard" />
      {error ? <p className="error-text">{error}</p> : null}

      {role === "ADMIN" ? (
        <section className="lb-grid">
          {lbServers.length ? (
            lbServers.map((node) => (
              <article
                className="card lb-card"
                key={node.id}
                onClick={() => navigate("/infrastructure/servers")}
                role="button"
                tabIndex={0}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    navigate("/infrastructure/servers");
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
            <article className="card lb-card lb-card-empty" onClick={() => navigate("/infrastructure/servers")} role="button" tabIndex={0}>
              <div className="lb-card-header">
                <strong>No LB nodes registered</strong>
                <StatusBadge value="disabled" />
              </div>
              <div className="lb-card-meta">Click to open servers configuration</div>
            </article>
          )}
        </section>
      ) : null}

      <div className="kpi-grid">
        {metricCards.map((card) => (
          <article
            className="card kpi-card kpi-card-link"
            key={card.label}
            onClick={() => navigate(card.to)}
            role="button"
            tabIndex={0}
            onKeyDown={(e) => {
              if (e.key === "Enter" || e.key === " ") {
                navigate(card.to);
              }
            }}
            title={`Open ${card.label}`}
          >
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
              <td>{lbServers.length}</td>
              <td>
                <StatusBadge value={lbServers.length ? "online" : "disabled"} />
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
              <td>IP Pool Active</td>
              <td>{pool.filter((entry) => entry.state === "ACTIVE").length}</td>
              <td>
                <StatusBadge value={pool.length ? "active" : "cooldown"} />
              </td>
            </tr>
          </tbody>
        </table>
      </section>
    </>
  );
}
