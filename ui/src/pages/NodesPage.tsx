import { useEffect, useState } from "react";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet, apiPost } from "../lib/api";

type Node = {
  id: string;
  name: string;
  role: string;
  dns: string;
  public_ip: string;
  status: string;
  cpu_cores: number;
  cpu_percent: string;
  ram_used_mb: number;
  ram_total_mb: number;
  disk_used_gb: number;
  disk_total_gb: number;
  slots_used: number;
  slots_free: number;
  slots_total: number;
  last_heartbeat_at?: string;
};

export default function NodesPage() {
  const [items, setItems] = useState<Node[]>([]);
  const [error, setError] = useState("");
  const [busyServerID, setBusyServerID] = useState("");

  useEffect(() => {
    let mounted = true;
    async function load() {
      try {
        const resp = await apiGet<{ items: Node[] }>("/api/admin/servers");
        if (!mounted) return;
        setItems(resp.items ?? []);
        setError("");
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : "Failed to load nodes");
      }
    }
    void load();
    const interval = window.setInterval(() => {
      void load();
    }, 3000);
    return () => {
      mounted = false;
      window.clearInterval(interval);
    };
  }, []);

  const onUpdateFFmpeg = async (serverID: string) => {
    try {
      setBusyServerID(serverID);
      const resp = await apiPost<{ message: string; command: string }>("/api/admin/servers/ffmpeg/update", { server_id: serverID });
      alert(`${resp.message}\n\n${resp.command}`);
    } catch (err) {
      alert(err instanceof Error ? err.message : "Failed to prepare ffmpeg update");
    } finally {
      setBusyServerID("");
    }
  };

  return (
    <>
      <PageHeader title="Servers" rightSlot={<span className="role-badge">Auto refresh: 3s</span>} />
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
                <th>Cores</th>
                <th>CPU</th>
                <th>RAM</th>
                <th>Disk</th>
                <th>Slots</th>
                <th>Last Heartbeat</th>
                <th>Manage</th>
              </tr>
            </thead>
            <tbody>
              {items.map((node) => (
                <tr key={node.id}>
                  <td>{node.name}</td>
                  <td>{node.dns || "-"}</td>
                  <td>{node.public_ip || "-"}</td>
                  <td>
                    <StatusBadge value={node.status} />
                  </td>
                  <td>{node.cpu_cores > 0 ? node.cpu_cores : "-"}</td>
                  <td>{node.cpu_percent || "-"}</td>
                  <td>{node.ram_total_mb > 0 ? `${node.ram_used_mb}/${node.ram_total_mb} MB` : "-"}</td>
                  <td>{node.disk_total_gb > 0 ? `${node.disk_used_gb}/${node.disk_total_gb} GB` : "-"}</td>
                  <td>{node.slots_total > 0 ? `${node.slots_used} used / ${node.slots_free} free / ${node.slots_total}` : "-"}</td>
                  <td>{node.last_heartbeat_at ?? "-"}</td>
                  <td className="actions">
                    <button className="btn btn-secondary" onClick={() => (window.location.href = "/infrastructure/ip-pool")}>
                      Settings
                    </button>
                    <button
                      className="btn btn-primary"
                      onClick={() => void onUpdateFFmpeg(node.id)}
                      disabled={busyServerID === node.id}
                    >
                      Update
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
