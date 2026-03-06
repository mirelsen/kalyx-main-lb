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

type SystemIPDiscoveryItem = {
  server_id: string;
  name: string;
  role: "MAIN" | "LB";
  ips?: string[] | null;
  ip_sources?: Record<string, string> | null;
  error?: string;
};

export default function IPPoolPage() {
  const [items, setItems] = useState<Entry[]>([]);
  const [systemItems, setSystemItems] = useState<SystemIPDiscoveryItem[]>([]);
  const [search, setSearch] = useState("");
  const [state, setState] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [discoverBusy, setDiscoverBusy] = useState(false);
  const [importBusy, setImportBusy] = useState(false);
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

  async function loadSystemIPs() {
    try {
      setDiscoverBusy(true);
      const resp = await apiGet<{ items: SystemIPDiscoveryItem[] }>("/api/admin/ip-pool/system-discovery");
      setSystemItems(resp.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load system IPs");
    } finally {
      setDiscoverBusy(false);
    }
  }

  useEffect(() => {
    void loadEntries();
    void loadSystemIPs();
  }, []);

  const filtered = useMemo(() => {
    return items.filter((entry) => {
      if (state && entry.state !== state) return false;
      if (!search.trim()) return true;
      const q = search.trim().toLowerCase();
      return entry.label.toLowerCase().includes(q) || entry.ip.toLowerCase().includes(q);
    });
  }, [items, search, state]);

  const mainPool = useMemo(
    () =>
      filtered
        .filter((entry) => !entry.lb_node_id)
        .slice()
        .sort((a, b) => a.ip.localeCompare(b.ip) || a.port - b.port || a.label.localeCompare(b.label)),
    [filtered]
  );
  const lbPool = useMemo(
    () =>
      filtered
        .filter((entry) => !!entry.lb_node_id)
        .slice()
        .sort((a, b) => a.ip.localeCompare(b.ip) || a.port - b.port || a.label.localeCompare(b.label)),
    [filtered]
  );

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

  const onImportFromSystem = async (serverID: string) => {
    try {
      setImportBusy(true);
      setError("");
      await apiPost("/api/admin/ip-pool/import-system", {
        server_id: serverID,
        port: newPort > 0 ? newPort : 80,
        weight: newWeight > 0 ? newWeight : 1,
        state: "ACTIVE"
      });
      await Promise.all([loadEntries(), loadSystemIPs()]);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to import system IPs");
    } finally {
      setImportBusy(false);
    }
  };

  const onAddTestEntries = async () => {
    const demoIPs = ["198.51.100.11", "198.51.100.12", "198.51.100.13", "198.51.100.14"];
    const stamp = Date.now().toString().slice(-5);
    try {
      setBusy(true);
      setError("");
      const results = await Promise.allSettled(
        demoIPs.map((ip, index) =>
          apiPost("/api/admin/ip-pool", {
            label: `main-demo-${stamp}-${index + 1}`,
            ip,
            port: 80,
            weight: index + 1,
            state: "ACTIVE"
          })
        )
      );
      const created = results.filter((r) => r.status === "fulfilled").length;
      if (created === 0) {
        setError("Nu s-a putut adauga niciun IP demo (posibil duplicate).");
      }
      await loadEntries();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to add demo IP entries");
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
            <button className="btn btn-secondary" type="button" onClick={() => void onAddTestEntries()} disabled={busy || importBusy || discoverBusy}>
              + Add Demo IPs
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
        <div className="row-between">
          <h3>System IP Discovery (netplan)</h3>
          <div className="inline-actions">
            <button className="btn btn-secondary" onClick={() => void loadSystemIPs()} disabled={discoverBusy || importBusy}>
              Refresh
            </button>
            <button className="btn btn-primary" onClick={() => void onImportFromSystem("all")} disabled={discoverBusy || importBusy}>
              Import All
            </button>
          </div>
        </div>
        <table className="table">
          <thead>
            <tr>
              <th>Server</th>
              <th>Role</th>
              <th>Discovered IPs</th>
              <th>Status</th>
              <th>Action</th>
            </tr>
          </thead>
          <tbody>
            {systemItems.map((item) => {
              const ips = Array.isArray(item.ips) ? item.ips : [];
              const ipSources = item.ip_sources ?? {};
              return (
                <tr key={item.server_id}>
                  <td>{item.name}</td>
                  <td>{item.role}</td>
                  <td>
                    {ips.length ? (
                      <div className="ip-source-list">
                        {ips.map((ip) => {
                          const source = String(ipSources[ip] ?? "").toLowerCase();
                          return (
                            <span key={`${item.server_id}-${ip}`} className="ip-source-item">
                              <span>{ip}</span>
                              {source ? <span className={`ip-source-badge ip-source-${source}`}>{source}</span> : null}
                            </span>
                          );
                        })}
                      </div>
                    ) : (
                      "-"
                    )}
                  </td>
                  <td>{item.error ? item.error : "ok"}</td>
                  <td className="actions">
                    <button
                      className="btn btn-secondary"
                      onClick={() => void onImportFromSystem(item.server_id)}
                      disabled={discoverBusy || importBusy || ips.length === 0}
                    >
                      Import
                    </button>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </section>
      <section className="card">
        <div className="row-between">
          <h3>IP Pools Overview</h3>
          <div className="inline-actions">
            <span className="pool-chip pool-chip-main">MAIN: {mainPool.length}</span>
            <span className="pool-chip pool-chip-lb">LB: {lbPool.length}</span>
            <span className="pool-chip pool-chip-total">TOTAL: {filtered.length}</span>
          </div>
        </div>

        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th colSpan={7}>MAIN Pool</th>
              </tr>
              <tr>
                <th>Label</th>
                <th>IP</th>
                <th>Port</th>
                <th>State</th>
                <th>Weight</th>
                <th>Node</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {mainPool.length ? (
                mainPool.map((entry) => (
                  <tr key={entry.id}>
                    <td>{entry.label}</td>
                    <td>{entry.ip}</td>
                    <td>{entry.port}</td>
                    <td>
                      <StatusBadge value={entry.state} />
                    </td>
                    <td>{entry.weight}</td>
                    <td>MAIN</td>
                    <td className="actions">
                      <button className="btn btn-secondary" disabled>
                        Edit
                      </button>
                      <button className="btn btn-secondary" onClick={() => void onCycleState(entry)} disabled={busy}>
                        Change State
                      </button>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={7} className="muted-row">
                    No MAIN pool entries found.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>

        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th colSpan={7}>LB Pool</th>
              </tr>
              <tr>
                <th>Label</th>
                <th>IP</th>
                <th>Port</th>
                <th>State</th>
                <th>Weight</th>
                <th>Node</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {lbPool.length ? (
                lbPool.map((entry) => (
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
                ))
              ) : (
                <tr>
                  <td colSpan={7} className="muted-row">
                    No LB pool entries found.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
