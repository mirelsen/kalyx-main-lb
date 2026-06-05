import { useEffect, useMemo, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { useI18n } from "../i18n";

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
  const { t } = useI18n();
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
  const [manualTarget, setManualTarget] = useState("main");
  const [manualIP, setManualIP] = useState("");
  const { showConfirmDialog, dialogElement } = usePanelDialogs();

  async function loadEntries(options?: { silent?: boolean }) {
    const silent = options?.silent === true;
    try {
      if (!silent) setError("");
      const resp = await apiGet<{ items: Entry[] }>("/api/admin/ip-pool");
      setItems(resp.items ?? []);
    } catch (err) {
      if (!silent) {
        setError(err instanceof Error ? err.message : t("ipPool.errors.load"));
      }
    }
  }

  async function loadSystemIPs() {
    try {
      setDiscoverBusy(true);
      const resp = await apiGet<{ items: SystemIPDiscoveryItem[] }>("/api/admin/ip-pool/system-discovery");
      setSystemItems(resp.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("ipPool.errors.loadSystemIps"));
    } finally {
      setDiscoverBusy(false);
    }
  }

  async function loadRotateToken() {
    try {
      const resp = await apiGet<{ token?: string }>("/api/admin/ip-pool/rotate-token");
      setRotateToken(String(resp.token ?? ""));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("ipPool.errors.loadRotateToken"));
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
    setManualIP("");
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
      setError(err instanceof Error ? err.message : t("ipPool.errors.changeState"));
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
      setError(err instanceof Error ? err.message : t("ipPool.errors.generateRotateToken"));
    } finally {
      setRotateTokenBusy(false);
    }
  };

  const onDeleteEntry = async (entry: Entry) => {
    const ok = await showConfirmDialog(t("ipPool.confirm.deleteIp", { ip: entry.ip }));
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiDelete(`/api/admin/ip-pool/${entry.id}`);
      await loadEntries();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("ipPool.errors.deleteEntry"));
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
      setError(err instanceof Error ? err.message : t("ipPool.errors.importSystemIps"));
    } finally {
      setImportBusy(false);
    }
  };

  const onAddManualIP = async () => {
    const ip = manualIP.trim();
    if (!ip) return;

    let lbNodeID: number | undefined;
    if (manualTarget.startsWith("lb:")) {
      const parsed = Number(manualTarget.replace("lb:", "").trim());
      if (Number.isFinite(parsed) && parsed > 0) {
        lbNodeID = parsed;
      }
    }

    try {
      setBusy(true);
      setError("");
      const scope = lbNodeID ? `lb-${lbNodeID}` : "main";
      const label = `manual-${scope}-${ip.replace(/[^0-9a-zA-Z]+/g, "-")}`;
      await apiPost("/api/admin/ip-pool", {
        label,
        ip,
        lb_node_id: lbNodeID,
        state: "ACTIVE",
        weight: 1
      });
      setManualIP("");
      await loadEntries();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("ipPool.errors.addManualIp"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title={t("ipPool.title")} />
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
        <input placeholder={t("ipPool.search")} value={search} onChange={(e) => setSearch(e.target.value)} />
        <select value={state} onChange={(e) => setState(e.target.value)}>
          <option value="">{t("ipPool.allStates")}</option>
          <option value="ACTIVE">{t("ipPool.enabled")}</option>
          <option value="DISABLED">{t("ipPool.disabled")}</option>
        </select>
      </FilterBar>
      <section className="card">
        <div className="row-between">
          <h3>{t("ipPool.discoveryTitle")}</h3>
          <div className="inline-actions">
            <select value={manualTarget} onChange={(e) => setManualTarget(e.target.value)} disabled={busy || discoverBusy || importBusy}>
              <option value="main">{t("ipPool.manualTargetMain")}</option>
              {lbTargets.map((lb) => (
                <option key={lb.server_id} value={lb.server_id}>
                  {t("ipPool.manualTarget", { name: lb.name })}
                </option>
              ))}
            </select>
            <input
              placeholder={activeFamily === "ipv6" ? "IPv6 manual (ex: 2001:db8::10)" : "IPv4 manual (ex: 203.0.113.10)"}
              value={manualIP}
              onChange={(e) => setManualIP(e.target.value)}
              disabled={busy || discoverBusy || importBusy}
            />
            <button className="btn btn-secondary" onClick={() => void onAddManualIP()} disabled={busy || discoverBusy || importBusy || !manualIP.trim()}>
              {t("ipPool.actions.addManualIp")}
            </button>
            <button className="btn btn-secondary" onClick={() => void loadSystemIPs()} disabled={discoverBusy || importBusy}>
              {t("ipPool.actions.refresh")}
            </button>
            <button className="btn btn-primary" onClick={() => void onImportFromSystem("all")} disabled={discoverBusy || importBusy}>
              {t("ipPool.actions.importAll")}
            </button>
          </div>
        </div>
        <table className="table">
          <thead>
            <tr>
              <th>{t("ipPool.columns.server")}</th>
              <th>{t("ipPool.columns.role")}</th>
              <th>{t("ipPool.columns.discoveredIps")}</th>
              <th>{t("ipPool.columns.status")}</th>
              <th>{t("ipPool.columns.action")}</th>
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
                      t("ipPool.none")
                    )}
                  </td>
                  <td>{item.error ? item.error : t("ipPool.ok")}</td>
                  <td className="actions">
                    <button
                      className="btn btn-secondary"
                      onClick={() => void onImportFromSystem(item.server_id)}
                      disabled={discoverBusy || importBusy || ips.length === 0}
                    >
                      {t("ipPool.actions.import")}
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
          <h3>{t("ipPool.overviewTitle")}</h3>
          <div className="inline-actions">
            <span className="pool-chip pool-chip-main">{t("ipPool.main")}: {mainPool.length}</span>
            <span className="pool-chip pool-chip-lb">LB: {lbPool.length}</span>
            <span className="pool-chip pool-chip-total">{t("ipPool.total")}: {familyFiltered.length}</span>
          </div>
        </div>

        <div className="ip-pools-grid">
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th colSpan={5}>{t("ipPool.mainPool")}</th>
                </tr>
                <tr>
                  <th colSpan={5}>
                    <div className="pool-active-banner">
                      <span>{t("ipPool.activeStreamIp", { value: mainActiveEntry?.ip ?? "-" })}</span>
                      <span>{t("ipPool.uiIp", { value: mainUIIP })}</span>
                      <span>{t("ipPool.uiDns", { value: mainDiscovery?.ui_domain ?? "-" })}</span>
                    </div>
                    <div className="pool-cmd-wrap">
                      <span className="pool-cmd-label">
                        {t("ipPool.nextIpOneLinerMain")}
                        <button className="btn btn-secondary btn-mini" onClick={() => void onGenerateRotateToken()} disabled={rotateTokenBusy}>
                          {rotateTokenBusy ? "..." : t("ipPool.genToken")}
                        </button>
                      </span>
                      <code className="pool-oneliner">{buildRotateCommand("main")}</code>
                    </div>
                  </th>
                </tr>
                <tr>
                  <th>{t("ipPool.columns.label")}</th>
                  <th>IP</th>
                  <th>{t("ipPool.columns.state")}</th>
                  <th>{t("ipPool.columns.node")}</th>
                  <th>{t("ipPool.columns.actions")}</th>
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
                          {String(entry.state).toUpperCase() === "ACTIVE" ? t("ipPool.enabled") : t("ipPool.disabled")}
                        </span>
                      </td>
                      <td>{t("ipPool.main")}</td>
                      <td className="actions">
                      <button className="btn btn-secondary" onClick={() => void onSetState(entry, "ACTIVE")} disabled={busy || String(entry.state).toUpperCase() === "ACTIVE"}>
                        {t("ipPool.actions.enable")}
                      </button>
                      <button className="btn btn-secondary" onClick={() => void onSetState(entry, "DISABLED")} disabled={busy || String(entry.state).toUpperCase() === "DISABLED"}>
                        {t("ipPool.actions.disable")}
                        </button>
                        <button className="btn btn-danger" onClick={() => void onDeleteEntry(entry)} disabled={busy}>
                          {t("ipPool.actions.delete")}
                        </button>
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={5} className="muted-row">
                      {t("ipPool.noMainEntries")}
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
                      <th colSpan={5}>{t("ipPool.nodePool", { name: group.name })}</th>
                    </tr>
                    <tr>
                      <th colSpan={5}>
                        <div className="pool-active-banner">
                          <span>{t("ipPool.activeStreamIp", { value: active?.ip ?? "-" })}</span>
                          <span>{t("ipPool.nodeName", { name: group.name })}</span>
                        </div>
                        <div className="pool-cmd-wrap">
                          <span className="pool-cmd-label">
                            {t("ipPool.nextIpOneLinerNode", { name: group.name })}
                            <button className="btn btn-secondary btn-mini" onClick={() => void onGenerateRotateToken()} disabled={rotateTokenBusy}>
                              {rotateTokenBusy ? "..." : t("ipPool.genToken")}
                            </button>
                          </span>
                          <code className="pool-oneliner">{buildRotateCommand(group.name)}</code>
                        </div>
                      </th>
                    </tr>
                    <tr>
                      <th>{t("ipPool.columns.label")}</th>
                      <th>IP</th>
                      <th>{t("ipPool.columns.state")}</th>
                      <th>{t("ipPool.columns.node")}</th>
                      <th>{t("ipPool.columns.actions")}</th>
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
                              {String(entry.state).toUpperCase() === "ACTIVE" ? t("ipPool.enabled") : t("ipPool.disabled")}
                            </span>
                          </td>
                          <td>{group.name}</td>
                          <td className="actions">
                            <button className="btn btn-secondary" onClick={() => void onSetState(entry, "ACTIVE")} disabled={busy || String(entry.state).toUpperCase() === "ACTIVE"}>
                              {t("ipPool.actions.enable")}
                            </button>
                            <button className="btn btn-secondary" onClick={() => void onSetState(entry, "DISABLED")} disabled={busy || String(entry.state).toUpperCase() === "DISABLED"}>
                              {t("ipPool.actions.disable")}
                            </button>
                            <button className="btn btn-danger" onClick={() => void onDeleteEntry(entry)} disabled={busy}>
                              {t("ipPool.actions.delete")}
                            </button>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={5} className="muted-row">
                          {t("ipPool.noNodeEntries", { name: group.name })}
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
