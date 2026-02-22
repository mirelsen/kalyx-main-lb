import { FormEvent, useEffect, useMemo, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet, apiPatch, apiPost } from "../lib/api";

type DNSEntry = {
  id: number;
  hostname: string;
  lb_node_id: number;
  weight: number;
  state: string;
  fail_count: number;
  cooldown_until?: string;
};

type Node = {
  id: number;
  name: string;
};

export default function DNSPoolPage() {
  const [items, setItems] = useState<DNSEntry[]>([]);
  const [nodes, setNodes] = useState<Node[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [search, setSearch] = useState("");
  const [state, setState] = useState("");
  const [hostname, setHostname] = useState("");
  const [lbNodeID, setLbNodeID] = useState(0);
  const [weight, setWeight] = useState(1);

  async function loadAll() {
    try {
      setError("");
      const [dnsResp, nodeResp] = await Promise.all([
        apiGet<{ items: DNSEntry[] }>("/api/admin/dns-pool"),
        apiGet<{ items: Node[] }>("/api/admin/nodes")
      ]);
      setItems(dnsResp.items ?? []);
      setNodes(nodeResp.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load DNS pool");
    }
  }

  useEffect(() => {
    void loadAll();
  }, []);

  useEffect(() => {
    if (nodes.length > 0 && lbNodeID === 0) {
      setLbNodeID(nodes[0].id);
    }
  }, [nodes, lbNodeID]);

  const filtered = useMemo(() => {
    return items.filter((item) => {
      if (state && item.state !== state) return false;
      if (!search.trim()) return true;
      return item.hostname.toLowerCase().includes(search.trim().toLowerCase());
    });
  }, [items, search, state]);

  const onCreate = async (event: FormEvent) => {
    event.preventDefault();
    if (!hostname.trim() || lbNodeID <= 0) return;
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/dns-pool", {
        hostname: hostname.trim(),
        lb_node_id: lbNodeID,
        weight,
        state: "ACTIVE"
      });
      setHostname("");
      setWeight(1);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create DNS entry");
    } finally {
      setBusy(false);
    }
  };

  const onCycleState = async (item: DNSEntry) => {
    const states = ["ACTIVE", "DRAIN", "COOLDOWN", "DISABLED"];
    const current = states.indexOf(item.state);
    const nextState = states[(current + 1 + states.length) % states.length];
    try {
      setBusy(true);
      setError("");
      await apiPatch(`/api/admin/dns-pool/${item.id}`, { state: nextState });
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to update DNS entry");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader
        title="DNS Pool"
        rightSlot={
          <form className="inline-form" onSubmit={onCreate}>
            <input placeholder="Hostname" value={hostname} onChange={(e) => setHostname(e.target.value)} />
            <select value={lbNodeID} onChange={(e) => setLbNodeID(Number(e.target.value))}>
              {nodes.map((node) => (
                <option key={node.id} value={node.id}>
                  {node.name} ({node.id})
                </option>
              ))}
            </select>
            <input type="number" min={1} value={weight} onChange={(e) => setWeight(Number(e.target.value))} />
            <button className="btn btn-primary" type="submit" disabled={busy}>
              + Add DNS
            </button>
          </form>
        }
      />
      {error ? <p className="error-text">{error}</p> : null}
      <FilterBar>
        <input placeholder="Search hostname..." value={search} onChange={(e) => setSearch(e.target.value)} />
        <select value={state} onChange={(e) => setState(e.target.value)}>
          <option value="">All States</option>
          <option value="ACTIVE">ACTIVE</option>
          <option value="DRAIN">DRAIN</option>
          <option value="COOLDOWN">COOLDOWN</option>
          <option value="DISABLED">DISABLED</option>
        </select>
      </FilterBar>
      <section className="card">
        <table className="table">
          <thead>
            <tr>
              <th>Hostname</th>
              <th>LB Node ID</th>
              <th>Weight</th>
              <th>State</th>
              <th>Fail Count</th>
              <th>Cooldown Until</th>
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            {filtered.map((item) => (
              <tr key={item.id}>
                <td>{item.hostname}</td>
                <td>{item.lb_node_id}</td>
                <td>{item.weight}</td>
                <td>
                  <StatusBadge value={item.state} />
                </td>
                <td>{item.fail_count}</td>
                <td>{item.cooldown_until ?? "-"}</td>
                <td className="actions">
                  <button className="btn btn-secondary" onClick={() => void onCycleState(item)} disabled={busy}>
                    Change State
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>
    </>
  );
}
