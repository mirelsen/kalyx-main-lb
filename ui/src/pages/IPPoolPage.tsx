import { useEffect, useMemo, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

type Entry = {
  id: number;
  label: string;
  ip: string;
  family?: string;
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
  ui_domain?: string;
  ui_port?: string;
  error?: string;
};

export default function IPPoolPage() {
  const [items, setItems] = useState<Entry[]>([]);
  const [systemItems, setSystemItems] = useState<SystemIPDiscoveryItem[]>([]);
  const [activeFamily, setActiveFamily] = useState<"ipv4" | "ipv6">("ipv4");
  const [search, setSearch] = useState("");
  const [state, setState] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [discoverBusy, setDiscoverBusy] = useState(false);
  const [importBusy, setImportBusy] = useState(false);
  const [rotateToken, setRotateToken] = useState("");
  const [rotateTokenBusy, setRotateTokenBusy] = useState(false);
  const [testTarget, setTestTarget] = useState("main");
  const [testIP, setTestIP] = useState("");
  const { showConfirmDialog, dialogElement } = usePanelDialogs();

  async function loadEntries(options?: { silent?: boolean }) {
    const silent = options?.silent === true;
    try {
      if (!silent) setError("");
      const resp = await apiGet<{ items: Entry[] }>("/api/admin/ip-pool");
      setItems(resp.items ?? []);
    } catch (err) {
      if (!silent) {
        setError(err instanceof Error ? err.message : "Failed to load IP pool");
      }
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

  async function loadRotateToken() {
    try {
      const resp = await apiGet<{ token?: string }>("/api/admin/ip-pool/rotate-token");
      setRotateToken(String(resp.token ?? ""));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load rotate token");
    }
  }

  useEffect(() => {
    void loadEntries();
    void loadSystemIPs();
    void loadRotateToken();
  }, []);

  useEffect(() => {
    const refreshFast = () => {
      void loadEntries({ silent: true });
    };
    const onFocus = () => refreshFast();
    const onVisibility = () => {
      if (document.visibilityState === "visible") {
        refreshFast();
      }
    };

    const intervalId = window.setInterval(refreshFast, 3000);
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onVisibility);

    return () => {
      window.clearInterval(intervalId);
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, []);

  useEffect(() => {
    setTestIP("");
  }, [activeFamily]);

  const filtered = useMemo(() => {
    return items.filter((entry) => {
      if (state && entry.state !== state) return false;
      if (!search.trim()) return true;
      const q = search.trim().toLowerCase();
      return entry.label.toLowerCase().includes(q) || entry.ip.toLowerCase().includes(q);
    });
  }, [items, search, state]);

  const familyFiltered = useMemo(() => {
    return filtered.filter((entry) => {
      const family = String(entry.family ?? (entry.ip.includes(":") ? "ipv6" : "ipv4")).toLowerCase();
      return family === activeFamily;
    });
  }, [filtered, activeFamily]);

  const mainPool = useMemo(
    () =>
      familyFiltered
        .filter((entry) => !entry.lb_node_id)
        .slice()
        .sort((a, b) => a.ip.localeCompare(b.ip) || a.label.localeCompare(b.label)),
    [familyFiltered]
  );
  const lbPool = useMemo(
    () =>
      familyFiltered
        .filter((entry) => !!entry.lb_node_id)
        .slice()
        .sort((a, b) => a.ip.localeCompare(b.ip) || a.label.localeCompare(b.label)),
    [familyFiltered]
  );

  const lbTargets = useMemo(() => {
    return systemItems.filter((item) => item.role === "LB" && item.server_id.startsWith("lb:"));
  }, [systemItems]);

  const lbNameByID = useMemo(() => {
    const out = new Map<number, string>();
    for (const item of lbTargets) {
      const id = Number(item.server_id.replace("lb:", "").trim());
      if (Number.isFinite(id) && id > 0) out.set(id, item.name);
    }
    return out;
  }, [lbTargets]);

  const lbGroups = useMemo(() => {
    const out = new Map<number, Entry[]>();
    for (const entry of lbPool) {
      const id = Number(entry.lb_node_id ?? 0);
      if (!Number.isFinite(id) || id <= 0) continue;
      if (!out.has(id)) out.set(id, []);
      out.get(id)!.push(entry);
    }
    const ordered = Array.from(out.entries()).sort((a, b) => a[0] - b[0]);
    return ordered.map(([lbID, entries]) => ({
      lbID,
      name: lbNameByID.get(lbID) ?? `LB ${lbID}`,
      entries
    }));
  }, [lbPool, lbNameByID]);

  const mainActiveEntry = useMemo(() => mainPool.find((entry) => String(entry.state).toUpperCase() === "ACTIVE"), [mainPool]);
  const mainDiscovery = useMemo(() => systemItems.find((item) => item.server_id === "main"), [systemItems]);
  const mainUIIP = useMemo(() => {
    const list = Array.isArray(mainDiscovery?.ips) ? mainDiscovery?.ips : [];
    const familyList = list.filter((ip) => (activeFamily === "ipv6" ? ip.includes(":") : !ip.includes(":")));
    return familyList[0] ?? "-";
  }, [mainDiscovery, activeFamily]);

  const rotateBaseURL = useMemo(() => {
    const host = String(mainDiscovery?.ui_domain ?? "").trim();
    const port = String(mainDiscovery?.ui_port ?? "").trim() || "8443";
    if (!host) return "https://<MAIN_DOMAIN>:8443/api/internal/ip-pool/rotate";
    return `https://${host}:${port}/api/internal/ip-pool/rotate`;
  }, [mainDiscovery]);

  const onSetState = async (entry: Entry, nextState: "ACTIVE" | "DISABLED") => {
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

  const buildRotateCommand = (node: string) =>
    `wget -qO- --header="Content-Type: application/json" --post-data='{"node":"${node}","family":"${activeFamily}"}' "${rotateBaseURL}?token=${rotateToken || "<ROTATE_TOKEN>"}"`;

  const onGenerateRotateToken = async () => {
    try {
      setRotateTokenBusy(true);
      setError("");
      const resp = await apiPost<{ token?: string }>("/api/admin/ip-pool/rotate-token", {});
      setRotateToken(String(resp.token ?? ""));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to generate rotate token");
    } finally {
      setRotateTokenBusy(false);
    }
  };

  const onDeleteEntry = async (entry: Entry) => {
    const ok = await showConfirmDialog(`Sterg IP-ul ${entry.ip} din pool?`);
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiDelete(`/api/admin/ip-pool/${entry.id}`);
      await loadEntries();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete IP entry");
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
        family: activeFamily,
        state: "ACTIVE"
      });
      await Promise.all([loadEntries(), loadSystemIPs()]);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to import system IPs");
    } finally {
      setImportBusy(false);
    }
  };

  const onAddTestIP = async () => {
    const ip = testIP.trim();
    if (!ip) return;

    let lbNodeID: number | undefined;
    if (testTarget.startsWith("lb:")) {
      const parsed = Number(testTarget.replace("lb:", "").trim());
      if (Number.isFinite(parsed) && parsed > 0) {
        lbNodeID = parsed;
      }
    }

    try {
      setBusy(true);
      setError("");
      const scope = lbNodeID ? `lb-${lbNodeID}` : "main";
      const label = `test-${scope}-${ip.replace(/[^0-9a-zA-Z]+/g, "-")}`;
      await apiPost("/api/admin/ip-pool", {
        label,
        ip,
        lb_node_id: lbNodeID,
        state: "DISABLED",
        weight: 1
      });
      setTestIP("");
      await loadEntries();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to add test IP");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title="IP Pool" />
      <FilterBar>
        <button className={`btn ${activeFamily === "ipv4" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveFamily("ipv4")}>
          IPv4
        </button>
        <button className={`btn ${activeFamily === "ipv6" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveFamily("ipv6")}>
          IPv6
        </button>
      </FilterBar>
      {error ? <p className="error-text">{error}</p> : null}
      <FilterBar>
        <input placeholder="Search label/IP..." value={search} onChange={(e) => setSearch(e.target.value)} />
        <select value={state} onChange={(e) => setState(e.target.value)}>
          <option value="">All States</option>
          <option value="ACTIVE">ENABLED</option>
          <option value="DISABLED">DISABLED</option>
        </select>
      </FilterBar>
      <section className="card">
        <div className="row-between">
          <h3>System IP Discovery (netplan)</h3>
          <div className="inline-actions">
            <select value={testTarget} onChange={(e) => setTestTarget(e.target.value)} disabled={busy || discoverBusy || importBusy}>
              <option value="main">Test target: MAIN</option>
              {lbTargets.map((lb) => (
                <option key={lb.server_id} value={lb.server_id}>
                  {`Test target: ${lb.name}`}
                </option>
              ))}
            </select>
            <input
              placeholder={activeFamily === "ipv6" ? "Test IPv6 (ex: 2001:db8::10)" : "Test IPv4 (ex: 203.0.113.10)"}
              value={testIP}
              onChange={(e) => setTestIP(e.target.value)}
              disabled={busy || discoverBusy || importBusy}
            />
            <button className="btn btn-secondary" onClick={() => void onAddTestIP()} disabled={busy || discoverBusy || importBusy || !testIP.trim()}>
              Add Test IP
            </button>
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
              const ips = (Array.isArray(item.ips) ? item.ips : []).filter((ip) => (activeFamily === "ipv6" ? ip.includes(":") : !ip.includes(":")));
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
            <span className="pool-chip pool-chip-total">TOTAL: {familyFiltered.length}</span>
          </div>
        </div>

        <div className="ip-pools-grid">
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th colSpan={5}>MAIN Pool</th>
                </tr>
                <tr>
                  <th colSpan={5}>
                    <div className="pool-active-banner">
                      <span>{`Active stream IP: ${mainActiveEntry?.ip ?? "-"}`}</span>
                      <span>{`UI IP: ${mainUIIP}`}</span>
                      <span>{`UI DNS: ${mainDiscovery?.ui_domain ?? "-"}`}</span>
                    </div>
                    <div className="pool-cmd-wrap">
                      <span className="pool-cmd-label">
                        Next IP one-liner (MAIN):
                        <button className="btn btn-secondary btn-mini" onClick={() => void onGenerateRotateToken()} disabled={rotateTokenBusy}>
                          {rotateTokenBusy ? "..." : "Gen Token"}
                        </button>
                      </span>
                      <code className="pool-oneliner">{buildRotateCommand("main")}</code>
                    </div>
                  </th>
                </tr>
                <tr>
                  <th>Label</th>
                  <th>IP</th>
                  <th>State</th>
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
                      <td>
                        <span className={`status status-${String(entry.state).toLowerCase()}`}>
                          {String(entry.state).toUpperCase() === "ACTIVE" ? "ENABLED" : "DISABLED"}
                        </span>
                      </td>
                      <td>MAIN</td>
                      <td className="actions">
                      <button className="btn btn-secondary" onClick={() => void onSetState(entry, "ACTIVE")} disabled={busy || String(entry.state).toUpperCase() === "ACTIVE"}>
                        Enable
                      </button>
                      <button className="btn btn-secondary" onClick={() => void onSetState(entry, "DISABLED")} disabled={busy || String(entry.state).toUpperCase() === "DISABLED"}>
                        Disable
                        </button>
                        <button className="btn btn-danger" onClick={() => void onDeleteEntry(entry)} disabled={busy}>
                          Delete
                        </button>
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={5} className="muted-row">
                      No MAIN pool entries found.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>

          {lbGroups.map((group) => {
            const active = group.entries.find((entry) => String(entry.state).toUpperCase() === "ACTIVE");
            return (
              <div className="table-wrap" key={`lb-table-${group.lbID}`}>
                <table className="table">
                  <thead>
                    <tr>
                      <th colSpan={5}>{`${group.name} Pool`}</th>
                    </tr>
                    <tr>
                      <th colSpan={5}>
                        <div className="pool-active-banner">
                          <span>{`Active stream IP: ${active?.ip ?? "-"}`}</span>
                          <span>{`Node: ${group.name}`}</span>
                        </div>
                        <div className="pool-cmd-wrap">
                          <span className="pool-cmd-label">
                            {`Next IP one-liner (${group.name}):`}
                            <button className="btn btn-secondary btn-mini" onClick={() => void onGenerateRotateToken()} disabled={rotateTokenBusy}>
                              {rotateTokenBusy ? "..." : "Gen Token"}
                            </button>
                          </span>
                          <code className="pool-oneliner">{buildRotateCommand(group.name)}</code>
                        </div>
                      </th>
                    </tr>
                    <tr>
                      <th>Label</th>
                      <th>IP</th>
                      <th>State</th>
                      <th>Node</th>
                      <th>Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {group.entries.length ? (
                      group.entries.map((entry) => (
                        <tr key={entry.id}>
                          <td>{entry.label}</td>
                          <td>{entry.ip}</td>
                          <td>
                            <span className={`status status-${String(entry.state).toLowerCase()}`}>
                              {String(entry.state).toUpperCase() === "ACTIVE" ? "ENABLED" : "DISABLED"}
                            </span>
                          </td>
                          <td>{group.name}</td>
                          <td className="actions">
                            <button className="btn btn-secondary" onClick={() => void onSetState(entry, "ACTIVE")} disabled={busy || String(entry.state).toUpperCase() === "ACTIVE"}>
                              Enable
                            </button>
                            <button className="btn btn-secondary" onClick={() => void onSetState(entry, "DISABLED")} disabled={busy || String(entry.state).toUpperCase() === "DISABLED"}>
                              Disable
                            </button>
                            <button className="btn btn-danger" onClick={() => void onDeleteEntry(entry)} disabled={busy}>
                              Delete
                            </button>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={5} className="muted-row">
                          {`No ${group.name} pool entries found.`}
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
            );
          })}
        </div>
      </section>
      {dialogElement}
    </>
  );
}
