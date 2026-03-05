import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet } from "../lib/api";
import { getRole } from "../lib/auth";

type Line = {
  id: number;
  owner_reseller_id: number;
  username: string;
  status: string;
  expires_at?: string;
  max_connections: number;
  created_at?: string;
};
type IPPoolEntry = { state: string };
type ServerItem = { id: string; name: string; role: string; status: string; public_ip: string; last_heartbeat_at?: string };
type MetricCard = { label: string; value: string; hint?: string; to: string };
type OverviewTab = "expiring" | "expired" | "trial" | "restreaming";
type SortDirection = "asc" | "desc";

export default function DashboardPage() {
  const navigate = useNavigate();
  const [lines, setLines] = useState<Line[]>([]);
  const [pool, setPool] = useState<IPPoolEntry[]>([]);
  const [servers, setServers] = useState<ServerItem[]>([]);
  const [error, setError] = useState("");
  const [overviewTab, setOverviewTab] = useState<OverviewTab>("expiring");
  const [expirationSort, setExpirationSort] = useState<SortDirection>("asc");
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
  const overviewRows = useMemo(() => {
    const now = Date.now();
    const in72h = now + 72 * 60 * 60 * 1000;
    let filtered: Line[];
    if (overviewTab === "expired") {
      filtered = lines.filter((line) => {
        if (line.status === "EXPIRED") return true;
        if (!line.expires_at) return false;
        return new Date(line.expires_at).getTime() < now;
      });
    } else if (overviewTab === "trial") {
      filtered = lines.filter((line) => {
        if (!line.created_at || !line.expires_at) return false;
        const created = new Date(line.created_at).getTime();
        const expires = new Date(line.expires_at).getTime();
        return expires > now && expires - created <= 24 * 60 * 60 * 1000;
      });
    } else if (overviewTab === "restreaming") {
      filtered = [];
    } else {
      filtered = lines.filter((line) => {
        if (!line.expires_at) return false;
        const expires = new Date(line.expires_at).getTime();
        return expires >= now && expires <= in72h && line.status === "ACTIVE";
      });
    }

    return [...filtered].sort((a, b) => {
      const left = a.expires_at ? new Date(a.expires_at).getTime() : Number.POSITIVE_INFINITY;
      const right = b.expires_at ? new Date(b.expires_at).getTime() : Number.POSITIVE_INFINITY;
      return expirationSort === "asc" ? left - right : right - left;
    });
  }, [lines, overviewTab, expirationSort]);

  const tabItems: Array<{ id: OverviewTab; label: string }> = [
    { id: "expiring", label: "Expiring Lines" },
    { id: "expired", label: "Expired Lines" },
    { id: "trial", label: "Trial Lines" },
    { id: "restreaming", label: "Restreaming Lines" }
  ];

  const renderNote = (line: Line) => {
    if (!line.expires_at) return "-";
    const now = Date.now();
    const expires = new Date(line.expires_at).getTime();
    const hoursLeft = Math.floor((expires - now) / (1000 * 60 * 60));
    if (overviewTab === "expired") return "expired";
    if (hoursLeft <= 0) return "expiring now";
    return `${hoursLeft}h left`;
  };

  const formatExpiration = (value?: string) => {
    if (!value) return "-";
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) return "-";
    const dd = String(d.getDate()).padStart(2, "0");
    const mm = String(d.getMonth() + 1).padStart(2, "0");
    const yyyy = d.getFullYear();
    const hh = String(d.getHours()).padStart(2, "0");
    const mi = String(d.getMinutes()).padStart(2, "0");
    const ss = String(d.getSeconds()).padStart(2, "0");
    return `${dd}-${mm}-${yyyy} ${hh}:${mi}:${ss}`;
  };

  const expirationChip = (line: Line) => {
    if (!line.expires_at) return null;
    const now = Date.now();
    const expires = new Date(line.expires_at).getTime();
    if (Number.isNaN(expires)) return null;
    const diffHours = Math.ceil((expires - now) / (1000 * 60 * 60));
    if (diffHours <= 0 || line.status === "EXPIRED") {
      return <span className="time-left-chip expired">Expired</span>;
    }
    return <span className="time-left-chip">{diffHours} Hours left</span>;
  };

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

      <section className="card users-overview">
        <aside className="users-overview-side">
          <h3>Users Overview</h3>
          {tabItems.map((tab) => (
            <button
              key={tab.id}
              className={overviewTab === tab.id ? "overview-tab active" : "overview-tab"}
              onClick={() => setOverviewTab(tab.id)}
              type="button"
            >
              {tab.label}
            </button>
          ))}
        </aside>
        <div className="users-overview-table">
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Status</th>
                  <th>Notes</th>
                  <th>Username</th>
                  <th>
                    Expiration{" "}
                    <button
                      type="button"
                      className="sort-arrow"
                      onClick={() => setExpirationSort("asc")}
                      aria-label="Sort expiration ascending"
                      title="Sort ascending"
                    >
                      ↑
                    </button>
                    <button
                      type="button"
                      className="sort-arrow"
                      onClick={() => setExpirationSort("desc")}
                      aria-label="Sort expiration descending"
                      title="Sort descending"
                    >
                      ↓
                    </button>
                  </th>
                  <th>Reseller</th>
                  <th>Action</th>
                </tr>
              </thead>
              <tbody>
                {overviewRows.map((line) => (
                  <tr key={line.id}>
                    <td>
                      <StatusBadge value={line.status} />
                    </td>
                    <td>{renderNote(line)}</td>
                    <td>{line.username}</td>
                    <td>
                      <div>{formatExpiration(line.expires_at)}</div>
                      {expirationChip(line)}
                    </td>
                    <td>{line.owner_reseller_id}</td>
                    <td className="actions">
                      <button className="btn btn-secondary" onClick={() => navigate(`/lines/${line.id}/edit`)} type="button">
                        Edit
                      </button>
                    </td>
                  </tr>
                ))}
                {overviewRows.length === 0 ? (
                  <tr>
                    <td colSpan={6}>No lines in this category.</td>
                  </tr>
                ) : null}
              </tbody>
            </table>
          </div>
        </div>
      </section>
    </>
  );
}
