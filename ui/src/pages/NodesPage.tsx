import { useEffect, useState } from "react";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet } from "../lib/api";

type Node = {
  id: number;
  name: string;
  public_ip: string;
  status: string;
  last_heartbeat_at?: string;
};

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
      <PageHeader title="Nodes" />
      {error ? <p className="error-text">{error}</p> : null}
      <section className="card">
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Node Name</th>
                <th>Public IP</th>
                <th>Status</th>
                <th>Last Heartbeat</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td>Main Server</td>
                <td>{window.location.hostname}</td>
                <td>
                  <StatusBadge value="active" />
                </td>
                <td>local</td>
              </tr>
              {items.map((node) => (
                <tr key={node.id}>
                  <td>{node.name}</td>
                  <td>{node.public_ip}</td>
                  <td>
                    <StatusBadge value={node.status} />
                  </td>
                  <td>{node.last_heartbeat_at ?? "-"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
