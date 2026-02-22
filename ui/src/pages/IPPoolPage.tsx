import { FormEvent, useEffect, useMemo, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiGet, apiPatch, apiPost } from "../lib/api";

type Entry = {
  id: number;
  label: string;
  ip: string;
  port: number;
  state: string;
  weight: number;
  lb_node_id?: number;
};

export default function IPPoolPage() {
  const [items, setItems] = useState<Entry[]>([]);
  const [search, setSearch] = useState("");
  const [state, setState] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [newLabel, setNewLabel] = useState("");
  const [newIP, setNewIP] = useState("");
  const [newPort, setNewPort] = useState(80);
  const [newWeight, setNewWeight] = useState(1);

  async function loadEntries() {
    try {
      setError("");
      const resp = await apiGet<{ items: Entry[] }>("/api/admin/ip-pool");
      setItems(resp.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load IP pool");
    }
  }

  useEffect(() => {
    void loadEntries();
  }, []);

  const filtered = useMemo(() => {
    return items.filter((entry) => {
      if (state && entry.state !== state) return false;
      if (!search.trim()) return true;
      const q = search.trim().toLowerCase();
      return entry.label.toLowerCase().includes(q) || entry.ip.toLowerCase().includes(q);
    });
  }, [items, search, state]);

  const onCreate = async (event: FormEvent) => {
    event.preventDefault();
    if (!newLabel.trim() || !newIP.trim()) return;
    try {
      setBusy(true);
      await apiPost("/api/admin/ip-pool", {
        label: newLabel.trim(),
        ip: newIP.trim(),
        port: newPort,
        weight: newWeight,
        state: "ACTIVE"
      });
      setNewLabel("");
      setNewIP("");
      setNewPort(80);
      setNewWeight(1);
      await loadEntries();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create entry");
    } finally {
      setBusy(false);
    }
  };

  const onCycleState = async (entry: Entry) => {
    const states = ["ACTIVE", "DRAIN", "COOLDOWN", "DISABLED"];
    const currentIdx = states.indexOf(entry.state);
    const nextState = states[(currentIdx + 1 + states.length) % states.length];
    try {
      setBusy(true);
      await apiPatch(`/api/admin/ip-pool/${entry.id}`, { state: nextState });
      await loadEntries();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to change state");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader
        title="IP Pool"
        rightSlot={
          <form className="inline-form" onSubmit={onCreate}>
            <input placeholder="Label" value={newLabel} onChange={(e) => setNewLabel(e.target.value)} />
            <input placeholder="IP" value={newIP} onChange={(e) => setNewIP(e.target.value)} />
            <input type="number" value={newPort} onChange={(e) => setNewPort(Number(e.target.value))} />
            <input type="number" value={newWeight} onChange={(e) => setNewWeight(Number(e.target.value))} />
            <button className="btn btn-primary" type="submit" disabled={busy}>
              + Add Entry
            </button>
          </form>
        }
      />
      {error ? <p className="error-text">{error}</p> : null}
      <FilterBar>
        <input placeholder="Search label/IP..." value={search} onChange={(e) => setSearch(e.target.value)} />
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
              <th>Label</th>
              <th>IP</th>
              <th>Port</th>
              <th>State</th>
              <th>Weight</th>
              <th>LB Node</th>
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            {filtered.map((entry) => (
              <tr key={entry.id}>
                <td>{entry.label}</td>
                <td>{entry.ip}</td>
                <td>{entry.port}</td>
                <td>
                  <StatusBadge value={entry.state} />
                </td>
                <td>{entry.weight}</td>
                <td>{entry.lb_node_id ?? "-"}</td>
                <td className="actions">
                  <button className="btn btn-secondary" disabled>
                    Edit
                  </button>
                  <button className="btn btn-secondary" onClick={() => void onCycleState(entry)} disabled={busy}>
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
