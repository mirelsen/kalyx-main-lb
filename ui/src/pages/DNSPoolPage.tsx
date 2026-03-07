import { useEffect, useMemo, useRef, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";

type DNSEntry = {
  id: number;
  hostname: string;
  lb_node_id?: number;
  lb_node_name?: string;
  state: string;
};

type Node = {
  id: number;
  name: string;
};

type RotateSetting = {
  node_scope: string;
  enabled: boolean;
  interval_minutes: number;
  last_rotated_at?: string;
};

export default function DNSPoolPage() {
  const [items, setItems] = useState<DNSEntry[]>([]);
  const [nodes, setNodes] = useState<Node[]>([]);
  const [settings, setSettings] = useState<RotateSetting[]>([]);
  const [rotateToken, setRotateToken] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [search, setSearch] = useState("");
  const [state, setState] = useState("");
  const [target, setTarget] = useState("main");
  const [hostname, setHostname] = useState("");
  const [timerDraft, setTimerDraft] = useState<Record<string, { enabled: boolean; hours: number; minutes: number }>>({});
  const [rotateTokenBusy, setRotateTokenBusy] = useState(false);
  const [copiedScope, setCopiedScope] = useState("");
  const [uiDNSSaved, setUIDNSSaved] = useState("");
  const [uiDNSDraft, setUIDNSDraft] = useState("");
  const [uiDNSDirty, setUIDNSDirty] = useState(false);
  const [uiDNSBusy, setUIDNSBusy] = useState(false);
  const uiDNSDirtyRef = useRef(false);

  async function loadAll(options?: { silent?: boolean }) {
    const silent = options?.silent === true;
    try {
      if (!silent) setError("");
      const [dnsResp, nodeResp, settingResp, tokenResp] = await Promise.all([
        apiGet<{ items: DNSEntry[] }>("/api/admin/dns-pool"),
        apiGet<{ items: Node[] }>("/api/admin/nodes"),
        apiGet<{ items: RotateSetting[] }>("/api/admin/dns-pool/rotate-settings"),
        apiGet<{ token?: string }>("/api/admin/ip-pool/rotate-token")
      ]);
      setItems(dnsResp.items ?? []);
      setNodes(nodeResp.items ?? []);
      setSettings(settingResp.items ?? []);
      setRotateToken(String(tokenResp.token ?? ""));
      const uiResp = await apiGet<{ ui_dns?: string }>("/api/admin/dns-pool/ui-dns");
      const currentUIDNS = String(uiResp.ui_dns ?? "");
      setUIDNSSaved(currentUIDNS);
      if (!uiDNSDirtyRef.current) {
        setUIDNSDraft(currentUIDNS);
      }
    } catch (err) {
      if (!silent) {
        setError(err instanceof Error ? err.message : "Failed to load DNS pool");
      }
    }
  }

  useEffect(() => {
    void loadAll();
  }, []);

  useEffect(() => {
    if (nodes.length > 0 && target === "main") {
      return;
    }
    if (nodes.length > 0 && !target) {
      setTarget("main");
    }
  }, [nodes, target]);

  useEffect(() => {
    const refreshFast = () => {
      void loadAll({ silent: true });
    };
    const onFocus = () => refreshFast();
    const onVisibility = () => {
      if (document.visibilityState === "visible") refreshFast();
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
    const next: Record<string, { enabled: boolean; hours: number; minutes: number }> = {};
    for (const item of settings) {
      const total = Math.max(0, Number(item.interval_minutes || 0));
      next[item.node_scope] = {
        enabled: Boolean(item.enabled),
        hours: Math.floor(total / 60),
        minutes: total % 60
      };
    }
    setTimerDraft(next);
  }, [settings]);

  const filtered = useMemo(() => {
    return items.filter((item) => {
      if (state && item.state !== state) return false;
      if (!search.trim()) return true;
      return item.hostname.toLowerCase().includes(search.trim().toLowerCase());
    });
  }, [items, search, state]);

  const mainPool = useMemo(
    () =>
      filtered
        .filter((entry) => !entry.lb_node_id)
        .slice()
        .sort((a, b) => a.hostname.localeCompare(b.hostname)),
    [filtered]
  );

  const lbGroups = useMemo(() => {
    const out = new Map<number, DNSEntry[]>();
    for (const entry of filtered) {
      const id = Number(entry.lb_node_id ?? 0);
      if (!Number.isFinite(id) || id <= 0) continue;
      if (!out.has(id)) out.set(id, []);
      out.get(id)!.push(entry);
    }
    return nodes
      .map((node) => ({ node, entries: (out.get(node.id) ?? []).slice().sort((a, b) => a.hostname.localeCompare(b.hostname)) }));
  }, [filtered, nodes]);

  const rotateBaseURL = `${window.location.origin}/api/internal/dns-pool/rotate`;

  const buildRotateCommand = (node: string) =>
    `wget -qO- --header="Content-Type: application/json" --post-data='{"node":"${node}"}' "${rotateBaseURL}?token=${rotateToken || "<ROTATE_TOKEN>"}"`;

  const resolveScope = (node?: number) => (node && node > 0 ? `lb:${node}` : "main");

  const settingFor = (scope: string) => timerDraft[scope] ?? { enabled: false, hours: 0, minutes: 0 };

  const onCreate = async (desiredState: "ACTIVE" | "DISABLED", customHostname?: string) => {
    const host = String(customHostname ?? hostname).trim();
    if (!host) return;
    let lbNodeID: number | undefined;
    if (target.startsWith("lb:")) {
      const parsed = Number(target.replace("lb:", "").trim());
      if (Number.isFinite(parsed) && parsed > 0) lbNodeID = parsed;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/dns-pool", {
        hostname: host,
        lb_node_id: lbNodeID,
        state: desiredState
      });
      setHostname("");
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create DNS entry");
    } finally {
      setBusy(false);
    }
  };

  const onSetState = async (item: DNSEntry, nextState: "ACTIVE" | "DISABLED") => {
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

  const onDeleteEntry = async (item: DNSEntry) => {
    const ok = window.confirm(`Sterg DNS-ul ${item.hostname} din pool?`);
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiDelete(`/api/admin/dns-pool/${item.id}`);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete DNS entry");
    } finally {
      setBusy(false);
    }
  };

  const onGenerateRotateToken = async () => {
    try {
      setRotateTokenBusy(true);
      const resp = await apiPost<{ token?: string }>("/api/admin/ip-pool/rotate-token", {});
      setRotateToken(String(resp.token ?? ""));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to generate rotate token");
    } finally {
      setRotateTokenBusy(false);
    }
  };

  const copyToClipboard = async (scope: string, text: string) => {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
      } else {
        const el = document.createElement("textarea");
        el.value = text;
        el.style.position = "fixed";
        el.style.opacity = "0";
        document.body.appendChild(el);
        el.focus();
        el.select();
        document.execCommand("copy");
        document.body.removeChild(el);
      }
      setCopiedScope(scope);
      window.setTimeout(() => setCopiedScope((prev) => (prev === scope ? "" : prev)), 1400);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to copy command");
    }
  };

  const onRotateNow = async (node: string) => {
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/dns-pool/rotate", { node });
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to rotate DNS");
    } finally {
      setBusy(false);
    }
  };

  const onSaveUIDNS = async () => {
    try {
      setUIDNSBusy(true);
      setError("");
      const resp = await apiPost<{ ui_dns?: string }>("/api/admin/dns-pool/ui-dns", {
        ui_dns: uiDNSDraft.trim()
      });
      const saved = String(resp.ui_dns ?? uiDNSDraft.trim());
      setUIDNSSaved(saved);
      setUIDNSDraft(saved);
      setUIDNSDirty(false);
      uiDNSDirtyRef.current = false;
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save MAIN UI DNS");
    } finally {
      setUIDNSBusy(false);
    }
  };

  const onAddTestDNS = async () => {
    const suffix = Math.random().toString(36).slice(2, 8);
    const scope = target === "main" ? "main" : target.replace(":", "-");
    const testHostname = `test-${scope}-${suffix}.kalyx.local`;
    await onCreate("DISABLED", testHostname);
  };

  const onSaveTimer = async (scope: string) => {
    const draft = settingFor(scope);
    const hours = Math.max(0, Math.floor(draft.hours || 0));
    const minutes = Math.max(0, Math.floor(draft.minutes || 0));
    const intervalMinutes = hours * 60 + minutes;
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/dns-pool/rotate-settings", {
        node_scope: scope,
        enabled: draft.enabled,
        interval_minutes: intervalMinutes
      });
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save timer");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title="DNS Pool" />
      {error ? <p className="error-text">{error}</p> : null}
      <FilterBar>
        <select value={target} onChange={(e) => setTarget(e.target.value)} disabled={busy}>
          <option value="main">Test target: MAIN</option>
          {nodes.map((node) => (
            <option key={node.id} value={`lb:${node.id}`}>
              {`Test target: ${node.name}`}
            </option>
          ))}
        </select>
        <input placeholder="DNS (ex: edge1.kalyx.click)" value={hostname} onChange={(e) => setHostname(e.target.value)} />
        <button className="btn btn-primary" onClick={() => void onCreate("DISABLED")} disabled={busy || !hostname.trim()}>
          Add DNS
        </button>
        <button className="btn btn-secondary" onClick={() => void onAddTestDNS()} disabled={busy}>
          Add Test DNS
        </button>
        <button className="btn btn-secondary" onClick={() => void loadAll()} disabled={busy}>
          Refresh
        </button>
      </FilterBar>
      <FilterBar>
        <input placeholder="Search hostname..." value={search} onChange={(e) => setSearch(e.target.value)} />
        <select value={state} onChange={(e) => setState(e.target.value)}>
          <option value="">All States</option>
          <option value="ACTIVE">ENABLED</option>
          <option value="DISABLED">DISABLED</option>
        </select>
      </FilterBar>
      <section className="card">
        <div className="row-between">
          <h3>DNS Pools Overview</h3>
          <div className="inline-actions">
            <span className="pool-chip pool-chip-main">MAIN: {mainPool.length}</span>
            <span className="pool-chip pool-chip-lb">LB: {filtered.length - mainPool.length}</span>
            <span className="pool-chip pool-chip-total">TOTAL: {filtered.length}</span>
          </div>
        </div>
        <div className="dns-pools-grid">
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th colSpan={4}>MAIN DNS Pool</th>
                </tr>
                <tr>
                  <th colSpan={4}>
                    <div className="pool-active-banner">
                      <span>{`Active DNS: ${mainPool.find((item) => item.state === "ACTIVE")?.hostname ?? "-"}`}</span>
                      <span>{`Node: MAIN`}</span>
                      <span>{`UI DNS (no rotate): ${uiDNSSaved || "-"}`}</span>
                    </div>
                    <div className="pool-ui-dns-wrap">
                      <span className="pool-cmd-label">MAIN UI DNS (separat, fara rotatie):</span>
                      <div className="inline-actions">
                        <input
                          placeholder="UI DNS MAIN (ex: panel.kalyx.click)"
                          value={uiDNSDraft}
                          onChange={(e) => {
                            setUIDNSDraft(e.target.value);
                            setUIDNSDirty(true);
                            uiDNSDirtyRef.current = true;
                          }}
                          disabled={uiDNSBusy}
                        />
                        <button className="btn btn-secondary" onClick={() => void onSaveUIDNS()} disabled={uiDNSBusy || !uiDNSDirty}>
                          {uiDNSBusy ? "Saving..." : "Save UI DNS"}
                        </button>
                      </div>
                    </div>
                    <div className="pool-cmd-wrap">
                      <span className="pool-cmd-label">
                        Rotate one-liner (MAIN):
                        <button className="btn btn-secondary btn-mini" onClick={() => void onGenerateRotateToken()} disabled={rotateTokenBusy}>
                          {rotateTokenBusy ? "..." : "Gen Token"}
                        </button>
                        <button
                          className="btn btn-secondary btn-mini"
                          onClick={() => void copyToClipboard("main", buildRotateCommand("main"))}
                          disabled={rotateTokenBusy}
                        >
                          {copiedScope === "main" ? "Copied" : "Copy"}
                        </button>
                      </span>
                      <code className="pool-oneliner">{buildRotateCommand("main")}</code>
                    </div>
                    <div className="inline-actions">
                      <button className="btn btn-primary" onClick={() => void onRotateNow("main")} disabled={busy}>
                        Rotate Now
                      </button>
                      <label>
                        <input
                          type="checkbox"
                          checked={settingFor("main").enabled}
                          onChange={(e) =>
                            setTimerDraft((prev) => ({
                              ...prev,
                              main: { ...settingFor("main"), enabled: e.target.checked }
                            }))
                          }
                        />
                        Timer ON
                      </label>
                      <span className="timer-field">
                        <input
                          className="timer-input"
                          type="number"
                          min={0}
                          value={settingFor("main").hours}
                          onChange={(e) =>
                            setTimerDraft((prev) => ({
                              ...prev,
                              main: { ...settingFor("main"), hours: Number(e.target.value || 0) }
                            }))
                          }
                        />
                        <span>h</span>
                      </span>
                      <span className="timer-field">
                        <input
                          className="timer-input"
                          type="number"
                          min={0}
                          max={59}
                          value={settingFor("main").minutes}
                          onChange={(e) =>
                            setTimerDraft((prev) => ({
                              ...prev,
                              main: { ...settingFor("main"), minutes: Number(e.target.value || 0) }
                            }))
                          }
                        />
                        <span>min</span>
                      </span>
                      <button className="btn btn-secondary" onClick={() => void onSaveTimer("main")} disabled={busy}>
                        Save Timer
                      </button>
                    </div>
                  </th>
                </tr>
                <tr>
                  <th>Hostname</th>
                  <th>State</th>
                  <th>Node</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {mainPool.length ? (
                  mainPool.map((item) => (
                    <tr key={item.id}>
                      <td>{item.hostname}</td>
                      <td>
                        <span className={`status status-${String(item.state).toLowerCase()}`}>
                          {String(item.state).toUpperCase() === "ACTIVE" ? "ENABLED" : "DISABLED"}
                        </span>
                      </td>
                      <td>MAIN</td>
                      <td className="actions">
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "ACTIVE")} disabled={busy || item.state === "ACTIVE"}>
                          Enable
                        </button>
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "DISABLED")} disabled={busy || item.state === "DISABLED"}>
                          Disable
                        </button>
                        <button className="btn btn-danger" onClick={() => void onDeleteEntry(item)} disabled={busy}>
                          Delete
                        </button>
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={4} className="muted-row">
                      No MAIN DNS entries.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>

          {lbGroups.map((group) => {
            const scope = resolveScope(group.node.id);
            const timer = settingFor(scope);
            const active = group.entries.find((item) => item.state === "ACTIVE");
            return (
              <div className="table-wrap" key={group.node.id}>
                <table className="table">
                  <thead>
                    <tr>
                      <th colSpan={4}>{`${group.node.name} DNS Pool`}</th>
                    </tr>
                    <tr>
                      <th colSpan={4}>
                        <div className="pool-active-banner">
                          <span>{`Active DNS: ${active?.hostname ?? "-"}`}</span>
                          <span>{`Node: ${group.node.name}`}</span>
                        </div>
                        <div className="pool-cmd-wrap">
                          <span className="pool-cmd-label">
                            {`Rotate one-liner (${group.node.name}):`}
                            <button className="btn btn-secondary btn-mini" onClick={() => void onGenerateRotateToken()} disabled={rotateTokenBusy}>
                              {rotateTokenBusy ? "..." : "Gen Token"}
                            </button>
                            <button
                              className="btn btn-secondary btn-mini"
                              onClick={() => void copyToClipboard(scope, buildRotateCommand(`lb:${group.node.id}`))}
                              disabled={rotateTokenBusy}
                            >
                              {copiedScope === scope ? "Copied" : "Copy"}
                            </button>
                          </span>
                          <code className="pool-oneliner">{buildRotateCommand(`lb:${group.node.id}`)}</code>
                        </div>
                        <div className="inline-actions">
                          <button className="btn btn-primary" onClick={() => void onRotateNow(`lb:${group.node.id}`)} disabled={busy}>
                            Rotate Now
                          </button>
                          <label>
                            <input
                              type="checkbox"
                              checked={timer.enabled}
                              onChange={(e) =>
                                setTimerDraft((prev) => ({
                                  ...prev,
                                  [scope]: { ...timer, enabled: e.target.checked }
                                }))
                              }
                            />
                            Timer ON
                          </label>
                          <span className="timer-field">
                            <input
                              className="timer-input"
                              type="number"
                              min={0}
                              value={timer.hours}
                              onChange={(e) =>
                                setTimerDraft((prev) => ({
                                  ...prev,
                                  [scope]: { ...timer, hours: Number(e.target.value || 0) }
                                }))
                              }
                            />
                            <span>h</span>
                          </span>
                          <span className="timer-field">
                            <input
                              className="timer-input"
                              type="number"
                              min={0}
                              max={59}
                              value={timer.minutes}
                              onChange={(e) =>
                                setTimerDraft((prev) => ({
                                  ...prev,
                                  [scope]: { ...timer, minutes: Number(e.target.value || 0) }
                                }))
                              }
                            />
                            <span>min</span>
                          </span>
                          <button className="btn btn-secondary" onClick={() => void onSaveTimer(scope)} disabled={busy}>
                            Save Timer
                          </button>
                        </div>
                      </th>
                    </tr>
                    <tr>
                      <th>Hostname</th>
                      <th>State</th>
                      <th>Node</th>
                      <th>Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {group.entries.length ? (
                      group.entries.map((item) => (
                        <tr key={item.id}>
                          <td>{item.hostname}</td>
                          <td>
                            <span className={`status status-${String(item.state).toLowerCase()}`}>
                              {String(item.state).toUpperCase() === "ACTIVE" ? "ENABLED" : "DISABLED"}
                            </span>
                          </td>
                          <td>{group.node.name}</td>
                          <td className="actions">
                            <button className="btn btn-secondary" onClick={() => void onSetState(item, "ACTIVE")} disabled={busy || item.state === "ACTIVE"}>
                              Enable
                            </button>
                            <button className="btn btn-secondary" onClick={() => void onSetState(item, "DISABLED")} disabled={busy || item.state === "DISABLED"}>
                              Disable
                            </button>
                            <button className="btn btn-danger" onClick={() => void onDeleteEntry(item)} disabled={busy}>
                              Delete
                            </button>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={4} className="muted-row">
                          {`No DNS entries for ${group.node.name}.`}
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
    </>
  );
}
