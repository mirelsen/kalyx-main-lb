import { useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet } from "../lib/api";
import { getRole } from "../lib/auth";
import { formatDateTimeUniversal } from "../lib/datetime";
import type { CSSProperties } from "react";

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
type ServerItem = {
  id: string;
  name: string;
  role: string;
  dns?: string;
  status: string;
  public_ip: string;
  cpu_cores?: number;
  cpu_percent?: string;
  ram_used_mb?: number;
  ram_total_mb?: number;
  disk_used_gb?: number;
  disk_total_gb?: number;
  slots_used?: number;
  slots_free?: number;
  slots_total?: number;
  ssh_port?: number;
  stream_http_port?: string;
  stream_https_port?: string;
  stream_http_enabled?: boolean;
  stream_https_enabled?: boolean;
  last_heartbeat_at?: string;
};
type MetricCard = { label: string; value: string; hint?: string; to: string };
type OverviewTab = "expiring" | "expired" | "trial" | "restreaming";
type SortDirection = "asc" | "desc";

function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 0;
  if (value < 0) return 0;
  if (value > 100) return 100;
  return value;
}

function parsePercent(raw?: string): number | null {
  if (!raw) return null;
  const cleaned = raw.replace("%", "").trim();
  const parsed = Number(cleaned);
  if (!Number.isFinite(parsed)) return null;
  return clampPercent(parsed);
}

function UsageRing({
  percent,
  totalLabel,
  detailLabel,
  tone
}: {
  percent: number | null;
  totalLabel: string;
  detailLabel?: string;
  tone: "cpu" | "ram" | "disk";
}) {
  if (percent === null) return <span>-</span>;
  const safePercent = clampPercent(percent);
  const style = { "--ring-percent": `${safePercent}%` } as CSSProperties;
  return (
    <div className={`usage-indicator usage-indicator-${tone}`}>
      <div className="usage-ring" style={style}>
        <div className="usage-ring-inner">{Math.round(safePercent)}%</div>
      </div>
      <div className="usage-total">{totalLabel}</div>
      {detailLabel ? <div className="usage-detail">{detailLabel}</div> : null}
    </div>
  );
}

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

  const serverOverviewItems = useMemo(() => servers, [servers]);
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
    return formatDateTimeUniversal(value);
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
        <section className="servers-overview-grid">
          {serverOverviewItems.length ? (
            serverOverviewItems.map((node) => (
              <article
                className="card lb-card server-overview-card"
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
                  <strong>
                    {node.name} <span className="role-badge">{node.role}</span>
                  </strong>
                  <StatusBadge value={node.status} />
                </div>
                <div className="lb-card-meta">{node.public_ip || node.dns || "-"}</div>
                <div className="server-overview-metrics">
                  <UsageRing
                    percent={parsePercent(node.cpu_percent)}
                    totalLabel={node.cpu_cores && node.cpu_cores > 0 ? `${node.cpu_cores} cores` : "-"}
                    tone="cpu"
                  />
                  <UsageRing
                    percent={node.ram_total_mb && node.ram_total_mb > 0 ? ((node.ram_used_mb ?? 0) / node.ram_total_mb) * 100 : null}
                    totalLabel={node.ram_total_mb && node.ram_total_mb > 0 ? `${node.ram_total_mb} MB` : "-"}
                    detailLabel={node.ram_total_mb && node.ram_total_mb > 0 ? `${node.ram_used_mb ?? 0} used` : undefined}
                    tone="ram"
                  />
                  <UsageRing
                    percent={node.disk_total_gb && node.disk_total_gb > 0 ? ((node.disk_used_gb ?? 0) / node.disk_total_gb) * 100 : null}
                    totalLabel={node.disk_total_gb && node.disk_total_gb > 0 ? `${node.disk_total_gb} GB` : "-"}
                    detailLabel={node.disk_total_gb && node.disk_total_gb > 0 ? `${node.disk_used_gb ?? 0} used` : undefined}
                    tone="disk"
                  />
                </div>
                <div className="lb-card-meta">
                  Stream ports: {node.stream_http_enabled === false ? "off" : node.stream_http_port || "-"} /{" "}
                  {node.stream_https_enabled === false ? "off" : node.stream_https_port || "-"}
                </div>
                <div className="lb-card-meta">
                  Slots: {node.slots_total && node.slots_total > 0 ? `${node.slots_used ?? 0} used / ${node.slots_free ?? 0} free / ${node.slots_total}` : "-"}
                </div>
                <div className="lb-card-meta">SSH: {node.ssh_port || "-"}</div>
                <div className="lb-card-meta">Last heartbeat: {formatDateTimeUniversal(node.last_heartbeat_at)}</div>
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
