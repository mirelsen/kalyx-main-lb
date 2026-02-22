import { useEffect, useState } from "react";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet } from "../lib/api";

type Node = {
  id: number;
  name: string;
  public_ip: string;
  status: string;
  capacity_score?: number;
  metadata?: string;
  last_heartbeat_at?: string;
};

type NodeMetrics = {
  cpuPercent: string;
  ram: string;
  disk: string;
  slots: string;
};

function parseNodeMetrics(node: Node): NodeMetrics {
  let metadata: Record<string, unknown> = {};
  if (node.metadata) {
    try {
      metadata = JSON.parse(node.metadata) as Record<string, unknown>;
    } catch {
      metadata = {};
    }
  }
  const cpu = typeof metadata.cpu_percent === "number" ? `${metadata.cpu_percent}%` : "-";
  const ramUsed = typeof metadata.ram_used_mb === "number" ? metadata.ram_used_mb : null;
  const ramTotal = typeof metadata.ram_total_mb === "number" ? metadata.ram_total_mb : null;
  const diskUsed = typeof metadata.disk_used_gb === "number" ? metadata.disk_used_gb : null;
  const diskTotal = typeof metadata.disk_total_gb === "number" ? metadata.disk_total_gb : null;
  const slotsUsed = typeof metadata.slots_used === "number" ? metadata.slots_used : null;
  const slotsTotal =
    typeof metadata.slots_total === "number" ? metadata.slots_total : typeof node.capacity_score === "number" ? node.capacity_score : null;
  const slotsFree = typeof metadata.slots_free === "number" ? metadata.slots_free : slotsTotal !== null && slotsUsed !== null ? Math.max(slotsTotal - slotsUsed, 0) : null;

  return {
    cpuPercent: cpu,
    ram: ramUsed !== null && ramTotal !== null ? `${ramUsed}/${ramTotal} MB` : "-",
    disk: diskUsed !== null && diskTotal !== null ? `${diskUsed}/${diskTotal} GB` : "-",
    slots: slotsUsed !== null && slotsTotal !== null && slotsFree !== null ? `${slotsUsed} used / ${slotsFree} free / ${slotsTotal} total` : "-"
  };
}

export default function NodesPage() {
  const [items, setItems] = useState<Node[]>([]);
  const [error, setError] = useState("");

  useEffect(() => {
    let mounted = true;
    async function load() {
      try {
        const resp = await apiGet<{ items: Node[] }>("/api/admin/nodes");
        if (!mounted) return;
        setItems(resp.items ?? []);
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : "Failed to load nodes");
      }
    }
    void load();
    return () => {
      mounted = false;
    };
  }, []);

  return (
    <>
      <PageHeader title="Servers" />
      {error ? <p className="error-text">{error}</p> : null}
      <section className="card">
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Server</th>
                <th>DNS</th>
                <th>Public IP</th>
                <th>Status</th>
                <th>CPU</th>
                <th>RAM</th>
                <th>Disk</th>
                <th>Slots</th>
                <th>Last Heartbeat</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td>Main Server</td>
                <td>{window.location.hostname}</td>
                <td>{window.location.hostname}</td>
                <td>
                  <StatusBadge value="active" />
                </td>
                <td>-</td>
                <td>-</td>
                <td>-</td>
                <td>-</td>
                <td>local</td>
              </tr>
              {items.map((node) => {
                const m = parseNodeMetrics(node);
                return (
                  <tr key={node.id}>
                    <td>{node.name}</td>
                    <td>-</td>
                    <td>{node.public_ip}</td>
                    <td>
                      <StatusBadge value={node.status} />
                    </td>
                    <td>{m.cpuPercent}</td>
                    <td>{m.ram}</td>
                    <td>{m.disk}</td>
                    <td>{m.slots}</td>
                    <td>{node.last_heartbeat_at ?? "-"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
