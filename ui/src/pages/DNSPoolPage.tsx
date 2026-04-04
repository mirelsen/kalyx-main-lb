import { useEffect, useMemo, useRef, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

type DNSEntry = {
  id: number;
  hostname: string;
  lb_node_id?: number;
  lb_node_name?: string;
  proxy_node_id?: number;
  proxy_node_name?: string;
  owner_user_id?: number;
  owner_username_cache?: string;
  owner_role?: string;
  state: string;
};

type DNSEntryCertStatus = {
  dns_entry_id: number;
  hostname: string;
  scope: string;
  installed: boolean;
  error?: string;
};

type Node = {
  id: number;
  name: string;
};

type ProxyNode = {
  id: number;
  name: string;
};

type RotateSetting = {
  node_scope: string;
  enabled: boolean;
  interval_minutes: number;
  last_rotated_at?: string;
};

type MainSettingsLite = {
  public_domain?: string;
  ui_port?: string;
};

type ManagedUserLite = {
  id: number;
  username: string;
  role: string;
  status: string;
};

export default function DNSPoolPage() {
  const [items, setItems] = useState<DNSEntry[]>([]);
  const [nodes, setNodes] = useState<Node[]>([]);
  const [proxies, setProxies] = useState<ProxyNode[]>([]);
  const [settings, setSettings] = useState<RotateSetting[]>([]);
  const [rotateToken, setRotateToken] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [search, setSearch] = useState("");
  const [state, setState] = useState("");
  const [target, setTarget] = useState("main");
  const [hostname, setHostname] = useState("");
  const [timerDraft, setTimerDraft] = useState<Record<string, { enabled: boolean; hours: number; minutes: number }>>({});
  const [timerDirtyByScope, setTimerDirtyByScope] = useState<Record<string, boolean>>({});
  const [rotateTokenBusy, setRotateTokenBusy] = useState(false);
  const [copiedScope, setCopiedScope] = useState("");
  const [uiDNSSaved, setUIDNSSaved] = useState("");
  const [uiDNSDraft, setUIDNSDraft] = useState("");
  const [uiDNSDirty, setUIDNSDirty] = useState(false);
  const [uiDNSBusy, setUIDNSBusy] = useState(false);
  const [certBusyID, setCertBusyID] = useState<number>(0);
  const [certStatusByID, setCertStatusByID] = useState<Record<number, DNSEntryCertStatus>>({});
  const [uiPort, setUIPort] = useState("8443");
  const [streamDNS, setStreamDNS] = useState("");
  const [activePoolTab, setActivePoolTab] = useState("main");
  const [activeViewTab, setActiveViewTab] = useState<"pools" | "ownership">("pools");
  const [ownershipTargets, setOwnershipTargets] = useState<ManagedUserLite[]>([]);
  const [ownershipTarget, setOwnershipTarget] = useState("main");
  const [ownershipDNSID, setOwnershipDNSID] = useState(0);
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const uiDNSDirtyRef = useRef(false);

  async function loadAll(options?: { silent?: boolean }) {
    const silent = options?.silent === true;
    try {
      if (!silent) setError("");
      const [dnsResp, nodeResp, proxyResp, settingResp, tokenResp, mainSettings] = await Promise.all([
        apiGet<{ items: DNSEntry[] }>("/api/admin/dns-pool"),
        apiGet<{ items: Node[] }>("/api/admin/nodes"),
        apiGet<{ items: ProxyNode[] }>("/api/admin/proxies"),
        apiGet<{ items: RotateSetting[] }>("/api/admin/dns-pool/rotate-settings"),
        apiGet<{ token?: string }>("/api/admin/ip-pool/rotate-token"),
        apiGet<MainSettingsLite>("/api/admin/settings/main")
      ]);
      setItems(dnsResp.items ?? []);
      setNodes(nodeResp.items ?? []);
      setProxies((proxyResp.items ?? []).map((item) => ({ id: Number(item.id), name: String(item.name || `proxy-${item.id}`) })));
      setSettings(settingResp.items ?? []);
      setRotateToken(String(tokenResp.token ?? ""));
      setUIPort(String(mainSettings.ui_port ?? "8443").trim() || "8443");
      setStreamDNS(String(mainSettings.public_domain ?? "").trim());
      const uiResp = await apiGet<{ ui_dns?: string }>("/api/admin/dns-pool/ui-dns");
      const currentUIDNS = String(uiResp.ui_dns ?? "");
      setUIDNSSaved(currentUIDNS);
      if (!uiDNSDirtyRef.current) {
        setUIDNSDraft(currentUIDNS);
      }
      if (!silent) {
        const ids = (dnsResp.items ?? []).map((x) => Number(x.id)).filter((id) => Number.isFinite(id) && id > 0);
        if (ids.length > 0) {
          try {
            const certResp = await apiPost<{ items?: DNSEntryCertStatus[] }>("/api/admin/dns-pool/cert-status", {
              dns_entry_ids: ids
            });
            const map: Record<number, DNSEntryCertStatus> = {};
            for (const row of certResp.items ?? []) {
              const id = Number(row.dns_entry_id);
              if (!Number.isFinite(id) || id <= 0) continue;
              map[id] = row;
            }
            setCertStatusByID(map);
          } catch {
            // ignore cert status transient errors, DNS pool itself is still usable
          }
        } else {
          setCertStatusByID({});
        }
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
    const loadOwnershipTargets = async () => {
      try {
        const [resellersResp, subresellersResp] = await Promise.all([
          apiGet<{ items: ManagedUserLite[] }>("/api/admin/users?role=RESELLER"),
          apiGet<{ items: ManagedUserLite[] }>("/api/admin/users?role=SUBRESELLER")
        ]);
        const merged = [...(resellersResp.items ?? []), ...(subresellersResp.items ?? [])]
          .filter((item) => String(item.status || "").toUpperCase() === "ACTIVE")
          .sort((a, b) => `${a.role}-${a.username}`.localeCompare(`${b.role}-${b.username}`));
        setOwnershipTargets(merged);
      } catch {
        // Keep DNS Pool usable even if ownership targets cannot be fetched.
      }
    };
    void loadOwnershipTargets();
  }, []);

  useEffect(() => {
    if ((nodes.length > 0 || proxies.length > 0) && target === "main") {
      return;
    }
    if ((nodes.length > 0 || proxies.length > 0) && !target) {
      setTarget("main");
    }
  }, [nodes, proxies, target]);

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
    setTimerDraft((prev) => {
      const next = { ...prev };
      for (const item of settings) {
        const scope = item.node_scope;
        if (timerDirtyByScope[scope]) continue;
        const total = Math.max(0, Number(item.interval_minutes || 0));
        next[scope] = {
          enabled: Boolean(item.enabled),
          hours: Math.floor(total / 60),
          minutes: total % 60
        };
      }
      return next;
    });
  }, [settings, timerDirtyByScope]);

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
        .filter((entry) => !entry.lb_node_id && !entry.proxy_node_id && (!entry.owner_user_id || entry.owner_user_id <= 0))
        .slice()
        .sort((a, b) => a.hostname.localeCompare(b.hostname)),
    [filtered]
  );

  const ownershipAssignableDNS = useMemo(
    () =>
      items
        .filter((entry) => !entry.lb_node_id)
        .filter((entry) => !entry.owner_user_id || entry.owner_user_id <= 0)
        .sort((a, b) => a.hostname.localeCompare(b.hostname)),
    [items]
  );

  const ownershipRows = useMemo(
    () => items.filter((entry) => !entry.lb_node_id).slice().sort((a, b) => a.hostname.localeCompare(b.hostname)),
    [items]
  );

  const uiDNSOptions = useMemo(
    () =>
      mainPool
        .filter((entry) => certStatusByID[entry.id]?.installed === true)
        .map((entry) => entry.hostname)
        .filter((host, idx, arr) => arr.indexOf(host) === idx)
        .sort((a, b) => a.localeCompare(b)),
    [mainPool, certStatusByID]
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

  const proxyGroups = useMemo(() => {
    const out = new Map<number, DNSEntry[]>();
    for (const entry of filtered) {
      const id = Number(entry.proxy_node_id ?? 0);
      if (!Number.isFinite(id) || id <= 0) continue;
      if (!out.has(id)) out.set(id, []);
      out.get(id)!.push(entry);
    }
    return proxies.map((proxy) => ({
      proxy,
      entries: (out.get(proxy.id) ?? []).slice().sort((a, b) => a.hostname.localeCompare(b.hostname))
    }));
  }, [filtered, proxies]);

  const poolTabs = useMemo(
    () => [
      { id: "main", label: `MAIN (${mainPool.length})` },
      ...lbGroups.map((group) => ({ id: `lb:${group.node.id}`, label: `${group.node.name} (${group.entries.length})` })),
      ...proxyGroups.map((group) => ({ id: `proxy:${group.proxy.id}`, label: `Proxy ${group.proxy.name} (${group.entries.length})` }))
    ],
    [mainPool.length, lbGroups, proxyGroups]
  );

  useEffect(() => {
    if (poolTabs.some((tab) => tab.id === activePoolTab)) return;
    setActivePoolTab(poolTabs[0]?.id ?? "main");
  }, [poolTabs, activePoolTab]);

  const activeLBGroup = useMemo(
    () => lbGroups.find((group) => `lb:${group.node.id}` === activePoolTab) ?? null,
    [lbGroups, activePoolTab]
  );
  const activeProxyGroup = useMemo(
    () => proxyGroups.find((group) => `proxy:${group.proxy.id}` === activePoolTab) ?? null,
    [proxyGroups, activePoolTab]
  );

  const rotateBaseURL = useMemo(() => {
    const host = (uiDNSSaved || streamDNS || window.location.hostname).trim();
    const port = (uiPort || "8443").trim();
    if (!host) return "https://<UI_DNS>:8443/api/internal/dns-pool/rotate";
    return `https://${host}:${port}/api/internal/dns-pool/rotate`;
  }, [uiDNSSaved, streamDNS, uiPort]);

  const buildRotateCommand = (node: string) =>
    `wget -qO- --header="Content-Type: application/json" --post-data='{"node":"${node}"}' "${rotateBaseURL}?token=${rotateToken || "<ROTATE_TOKEN>"}"`;

  const resolveScope = (node?: number) => (node && node > 0 ? `lb:${node}` : "main");

  const settingFor = (scope: string) => timerDraft[scope] ?? { enabled: false, hours: 0, minutes: 0 };

  const updateTimerDraft = (scope: string, patch: Partial<{ enabled: boolean; hours: number; minutes: number }>) => {
    setTimerDirtyByScope((prev) => ({ ...prev, [scope]: true }));
    setTimerDraft((prev) => ({
      ...prev,
      [scope]: {
        ...(prev[scope] ?? { enabled: false, hours: 0, minutes: 0 }),
        ...patch
      }
    }));
  };

  const onCreate = async (desiredState: "ACTIVE" | "DISABLED", customHostname?: string, ownerUserID?: number) => {
    const host = String(customHostname ?? hostname).trim();
    if (!host) return;
    let lbNodeID: number | undefined;
    let proxyNodeID: number | undefined;
    if (target.startsWith("lb:")) {
      const parsed = Number(target.replace("lb:", "").trim());
      if (Number.isFinite(parsed) && parsed > 0) lbNodeID = parsed;
    } else if (target.startsWith("proxy:")) {
      const parsed = Number(target.replace("proxy:", "").trim());
      if (Number.isFinite(parsed) && parsed > 0) proxyNodeID = parsed;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/dns-pool", {
        hostname: host,
        lb_node_id: lbNodeID,
        proxy_node_id: proxyNodeID,
        owner_user_id: ownerUserID && ownerUserID > 0 ? ownerUserID : null,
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
    const ok = await showConfirmDialog(`Sterg DNS-ul ${item.hostname} din pool?`);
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

  const onInstallCert = async (item: DNSEntry) => {
    const targetLabel = item.proxy_node_id
      ? `Proxy ${item.proxy_node_name || item.proxy_node_id}`
      : item.lb_node_id
        ? `LB ${item.lb_node_name || item.lb_node_id}`
        : "MAIN";
    const ok = await showConfirmDialog(
      `Instalez certificat Let's Encrypt pentru ${item.hostname} pe ${targetLabel}? Operatiunea poate restarta nginx pentru scurt timp.`
    );
    if (!ok) return;
    try {
      setCertBusyID(item.id);
      setError("");
      if (item.proxy_node_id && item.proxy_node_id > 0) {
        await apiPost("/api/admin/proxies/install-cert", {
          proxy_id: item.proxy_node_id,
          dns_entry_id: item.id
        });
      } else {
        await apiPost("/api/admin/dns-pool/install-cert", { dns_entry_id: item.id });
      }
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to install certificate");
    } finally {
      setCertBusyID(0);
    }
  };

  const certLabel = (item: DNSEntry) => {
    const status = certStatusByID[item.id];
    if (!status) return "Unknown";
    if (status.error) return "Check failed";
    return status.installed ? "Installed" : "Missing";
  };

  const certClassName = (item: DNSEntry) => {
    const status = certStatusByID[item.id];
    if (!status || status.error) return "status status-disabled";
    return status.installed ? "status status-active" : "status status-disabled";
  };

  const onSaveUIDNS = async () => {
    const nextUIDNS = uiDNSDraft.trim();
    if (!nextUIDNS) {
      setError("Select MAIN UI DNS from certified DNS pool entries.");
      return;
    }
    if (!uiDNSOptions.includes(nextUIDNS)) {
      setError("Selected UI DNS must exist in MAIN DNS pool and have installed certificate.");
      return;
    }
    try {
      setUIDNSBusy(true);
      setError("");
      const resp = await apiPost<{ ui_dns?: string }>("/api/admin/dns-pool/ui-dns", {
        ui_dns: nextUIDNS
      });
      const saved = String(resp.ui_dns ?? nextUIDNS);
      setUIDNSSaved(saved);
      setUIDNSDraft(saved);
      setUIDNSDirty(false);
      uiDNSDirtyRef.current = false;
      const targetHost = saved.trim();
      const currentHost = String(window.location.hostname || "").trim();
      if (targetHost && currentHost && targetHost.toLowerCase() !== currentHost.toLowerCase()) {
        const targetPort = String(window.location.port || uiPort || "8443").trim() || "8443";
        const targetURL = `${window.location.protocol}//${targetHost}:${targetPort}${window.location.pathname}${window.location.search}${window.location.hash}`;
        // Give nginx enough time to reload/recreate after UI DNS apply.
        window.setTimeout(() => {
          window.location.assign(targetURL);
        }, 8000);
      }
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

  const ownerLabel = (item: DNSEntry) => {
    if (!item.owner_user_id || item.owner_user_id <= 0) return "MAIN";
    const role = String(item.owner_role || "").toUpperCase();
    const roleLabel = role === "SUBRESELLER" ? "SUBRESELLER" : "RESELLER";
    return `${roleLabel}:${item.owner_username_cache || `#${item.owner_user_id}`}`;
  };

  const nodeLabelWithOwner = (item: DNSEntry, nodeName: string) => `${nodeName} · ${ownerLabel(item)}`;

  const onAssignOwnershipDNS = async () => {
    if (!Number.isFinite(ownershipDNSID) || ownershipDNSID <= 0) return;
    let ownerUserID = 0;
    if (ownershipTarget.startsWith("user:")) {
      const parsed = Number(ownershipTarget.replace("user:", "").trim());
      if (Number.isFinite(parsed) && parsed > 0) ownerUserID = parsed;
    }
    try {
      setBusy(true);
      setError("");
      await apiPatch(`/api/admin/dns-pool/${ownershipDNSID}`, {
        owner_user_id: ownerUserID > 0 ? ownerUserID : null,
        set_owner_user_id: true
      });
      setOwnershipDNSID(0);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to assign DNS ownership");
    } finally {
      setBusy(false);
    }
  };

  const onDeleteOwnership = async (item: DNSEntry) => {
    if (!item.owner_user_id || item.owner_user_id <= 0) return;
    const ok = await showConfirmDialog(`Sterg ownership pentru ${item.hostname}? DNS-ul va reveni la MAIN.`);
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiPatch(`/api/admin/dns-pool/${item.id}`, {
        owner_user_id: null,
        set_owner_user_id: true
      });
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to remove DNS ownership");
    } finally {
      setBusy(false);
    }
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
      setTimerDirtyByScope((prev) => ({ ...prev, [scope]: false }));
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
        <button className={`btn ${activeViewTab === "pools" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveViewTab("pools")}>
          DNS Pools
        </button>
        <button className={`btn ${activeViewTab === "ownership" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveViewTab("ownership")}>
          DNS Ownership
        </button>
      </FilterBar>

      {activeViewTab === "pools" ? (
        <>
          <FilterBar>
            <select value={target} onChange={(e) => setTarget(e.target.value)} disabled={busy}>
              <option value="main">Test target: MAIN</option>
              {nodes.map((node) => (
                <option key={node.id} value={`lb:${node.id}`}>
                  {`Test target: ${node.name}`}
                </option>
              ))}
              {proxies.map((proxy) => (
                <option key={`proxy-target-${proxy.id}`} value={`proxy:${proxy.id}`}>
                  {`Test target: Proxy ${proxy.name}`}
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
            <span className="pool-chip pool-chip-lb">LB: {filtered.filter((entry) => Number(entry.lb_node_id || 0) > 0).length}</span>
            <span className="pool-chip pool-chip-lb">PROXY: {filtered.filter((entry) => Number(entry.proxy_node_id || 0) > 0).length}</span>
            <span className="pool-chip pool-chip-total">TOTAL: {filtered.length}</span>
          </div>
        </div>
        <div className="inline-actions" style={{ marginBottom: 10, flexWrap: "wrap", gap: 8 }}>
          {poolTabs.map((tab) => (
            <button
              key={`dns-pool-tab-${tab.id}`}
              className={`btn ${activePoolTab === tab.id ? "btn-primary" : "btn-secondary"}`}
              onClick={() => setActivePoolTab(tab.id)}
            >
              {tab.label}
            </button>
          ))}
        </div>

        {activePoolTab === "main" ? (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th colSpan={5}>MAIN DNS Pool</th>
                </tr>
                <tr>
                  <th colSpan={5}>
                    <div className="pool-active-banner">
                      <span>{`Active DNS: ${mainPool.find((item) => item.state === "ACTIVE")?.hostname ?? "-"}`}</span>
                      <span>{`Node: MAIN`}</span>
                      <span>{`UI DNS (no rotate): ${uiDNSSaved || "-"}`}</span>
                    </div>
                    <div className="pool-ui-dns-wrap">
                      <span className="pool-cmd-label">MAIN UI DNS (separat, fara rotatie):</span>
                      <div className="inline-actions">
                        <select
                          value={uiDNSDraft}
                          onChange={(e) => {
                            setUIDNSDraft(e.target.value);
                            setUIDNSDirty(true);
                            uiDNSDirtyRef.current = true;
                          }}
                          disabled={uiDNSBusy}
                        >
                          {uiDNSOptions.length <= 0 ? <option value="">No certified MAIN DNS available</option> : null}
                          {uiDNSOptions.length > 0 && !uiDNSOptions.includes(uiDNSDraft) && uiDNSDraft ? (
                            <option value={uiDNSDraft}>{`${uiDNSDraft} (invalid selection)`}</option>
                          ) : null}
                          {uiDNSOptions.map((host) => (
                            <option key={`ui-dns-option-${host}`} value={host}>
                              {host}
                            </option>
                          ))}
                        </select>
                        <button
                          className="btn btn-secondary"
                          onClick={() => void onSaveUIDNS()}
                          disabled={uiDNSBusy || !uiDNSDirty || !uiDNSDraft.trim() || !uiDNSOptions.includes(uiDNSDraft.trim())}
                        >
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
                          onChange={(e) => updateTimerDraft("main", { enabled: e.target.checked })}
                        />
                        Timer ON
                      </label>
                      <span className="timer-field">
                        <input
                          className="timer-input"
                          type="number"
                          min={0}
                          value={settingFor("main").hours}
                          onChange={(e) => updateTimerDraft("main", { hours: Number(e.target.value || 0) })}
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
                          onChange={(e) => updateTimerDraft("main", { minutes: Number(e.target.value || 0) })}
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
                  <th>Cert</th>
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
                      <td>{nodeLabelWithOwner(item, "MAIN")}</td>
                      <td>
                        <span className={certClassName(item)} title={certStatusByID[item.id]?.error || ""}>
                          {certLabel(item)}
                        </span>
                      </td>
                      <td className="actions">
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "ACTIVE")} disabled={busy || item.state === "ACTIVE"}>
                          Enable
                        </button>
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "DISABLED")} disabled={busy || item.state === "DISABLED"}>
                          Disable
                        </button>
                        <button
                          className="btn btn-secondary"
                          onClick={() => void onInstallCert(item)}
                          disabled={busy || certBusyID === item.id || certStatusByID[item.id]?.installed === true}
                        >
                          {certBusyID === item.id ? "Installing cert..." : "Install cert"}
                        </button>
                        <button className="btn btn-danger" onClick={() => void onDeleteEntry(item)} disabled={busy}>
                          Delete
                        </button>
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={5} className="muted-row">
                      No MAIN DNS entries.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        ) : activeLBGroup ? (
          <div className="table-wrap" key={activeLBGroup.node.id}>
            <table className="table">
              <thead>
                <tr>
                  <th colSpan={5}>{`${activeLBGroup.node.name} DNS Pool`}</th>
                </tr>
                <tr>
                  <th colSpan={5}>
                    <div className="pool-active-banner">
                      <span>{`Active DNS: ${activeLBGroup.entries.find((item) => item.state === "ACTIVE")?.hostname ?? "-"}`}</span>
                      <span>{`Node: ${activeLBGroup.node.name}`}</span>
                    </div>
                    <div className="pool-cmd-wrap">
                      <span className="pool-cmd-label">
                        {`Rotate one-liner (${activeLBGroup.node.name}):`}
                        <button className="btn btn-secondary btn-mini" onClick={() => void onGenerateRotateToken()} disabled={rotateTokenBusy}>
                          {rotateTokenBusy ? "..." : "Gen Token"}
                        </button>
                        <button
                          className="btn btn-secondary btn-mini"
                          onClick={() => void copyToClipboard(resolveScope(activeLBGroup.node.id), buildRotateCommand(`lb:${activeLBGroup.node.id}`))}
                          disabled={rotateTokenBusy}
                        >
                          {copiedScope === resolveScope(activeLBGroup.node.id) ? "Copied" : "Copy"}
                        </button>
                      </span>
                      <code className="pool-oneliner">{buildRotateCommand(`lb:${activeLBGroup.node.id}`)}</code>
                    </div>
                    <div className="inline-actions">
                      <button className="btn btn-primary" onClick={() => void onRotateNow(`lb:${activeLBGroup.node.id}`)} disabled={busy}>
                        Rotate Now
                      </button>
                      <label>
                        <input
                          type="checkbox"
                          checked={settingFor(resolveScope(activeLBGroup.node.id)).enabled}
                          onChange={(e) => updateTimerDraft(resolveScope(activeLBGroup.node.id), { enabled: e.target.checked })}
                        />
                        Timer ON
                      </label>
                      <span className="timer-field">
                        <input
                          className="timer-input"
                          type="number"
                          min={0}
                          value={settingFor(resolveScope(activeLBGroup.node.id)).hours}
                          onChange={(e) => updateTimerDraft(resolveScope(activeLBGroup.node.id), { hours: Number(e.target.value || 0) })}
                        />
                        <span>h</span>
                      </span>
                      <span className="timer-field">
                        <input
                          className="timer-input"
                          type="number"
                          min={0}
                          max={59}
                          value={settingFor(resolveScope(activeLBGroup.node.id)).minutes}
                          onChange={(e) => updateTimerDraft(resolveScope(activeLBGroup.node.id), { minutes: Number(e.target.value || 0) })}
                        />
                        <span>min</span>
                      </span>
                      <button className="btn btn-secondary" onClick={() => void onSaveTimer(resolveScope(activeLBGroup.node.id))} disabled={busy}>
                        Save Timer
                      </button>
                    </div>
                  </th>
                </tr>
                <tr>
                  <th>Hostname</th>
                  <th>State</th>
                  <th>Node</th>
                  <th>Cert</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {activeLBGroup.entries.length ? (
                  activeLBGroup.entries.map((item) => (
                    <tr key={item.id}>
                      <td>{item.hostname}</td>
                      <td>
                        <span className={`status status-${String(item.state).toLowerCase()}`}>
                          {String(item.state).toUpperCase() === "ACTIVE" ? "ENABLED" : "DISABLED"}
                        </span>
                      </td>
                      <td>{nodeLabelWithOwner(item, activeLBGroup.node.name)}</td>
                      <td>
                        <span className={certClassName(item)} title={certStatusByID[item.id]?.error || ""}>
                          {certLabel(item)}
                        </span>
                      </td>
                      <td className="actions">
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "ACTIVE")} disabled={busy || item.state === "ACTIVE"}>
                          Enable
                        </button>
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "DISABLED")} disabled={busy || item.state === "DISABLED"}>
                          Disable
                        </button>
                        <button
                          className="btn btn-secondary"
                          onClick={() => void onInstallCert(item)}
                          disabled={busy || certBusyID === item.id || certStatusByID[item.id]?.installed === true}
                        >
                          {certBusyID === item.id ? "Installing cert..." : "Install cert"}
                        </button>
                        <button className="btn btn-danger" onClick={() => void onDeleteEntry(item)} disabled={busy}>
                          Delete
                        </button>
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={5} className="muted-row">
                      {`No DNS entries for ${activeLBGroup.node.name}.`}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        ) : activeProxyGroup ? (
          <div className="table-wrap" key={`proxy-group-${activeProxyGroup.proxy.id}`}>
            <table className="table">
              <thead>
                <tr>
                  <th colSpan={5}>{`Proxy ${activeProxyGroup.proxy.name} DNS Pool`}</th>
                </tr>
                <tr>
                  <th colSpan={5}>
                    <div className="pool-active-banner">
                      <span>{`Active DNS: ${activeProxyGroup.entries.find((item) => item.state === "ACTIVE")?.hostname ?? "-"}`}</span>
                      <span>{`Node: Proxy ${activeProxyGroup.proxy.name}`}</span>
                    </div>
                  </th>
                </tr>
                <tr>
                  <th>Hostname</th>
                  <th>State</th>
                  <th>Node</th>
                  <th>Cert</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {activeProxyGroup.entries.length ? (
                  activeProxyGroup.entries.map((item) => (
                    <tr key={item.id}>
                      <td>{item.hostname}</td>
                      <td>
                        <span className={`status status-${String(item.state).toLowerCase()}`}>
                          {String(item.state).toUpperCase() === "ACTIVE" ? "ENABLED" : "DISABLED"}
                        </span>
                      </td>
                      <td>{`PROXY ${activeProxyGroup.proxy.name}`}</td>
                      <td>
                        <span className={certClassName(item)} title={certStatusByID[item.id]?.error || ""}>
                          {certLabel(item)}
                        </span>
                      </td>
                      <td className="actions">
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "ACTIVE")} disabled={busy || item.state === "ACTIVE"}>
                          Enable
                        </button>
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "DISABLED")} disabled={busy || item.state === "DISABLED"}>
                          Disable
                        </button>
                        <button
                          className="btn btn-secondary"
                          onClick={() => void onInstallCert(item)}
                          disabled={busy || certBusyID === item.id || certStatusByID[item.id]?.installed === true}
                        >
                          {certBusyID === item.id ? "Installing cert..." : "Install cert"}
                        </button>
                        <button className="btn btn-danger" onClick={() => void onDeleteEntry(item)} disabled={busy}>
                          Delete
                        </button>
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={5} className="muted-row">
                      {`No DNS entries for Proxy ${activeProxyGroup.proxy.name}.`}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <tbody>
                <tr>
                  <td className="muted-row">Select a valid pool tab.</td>
                </tr>
              </tbody>
            </table>
          </div>
        )}
          </section>
        </>
      ) : (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>DNS Ownership</h3>
          <p className="page-note">Assign available MAIN/PROXY DNS entries to reseller or subreseller.</p>
          <div className="inline-form">
            <label className="field">
              <span>DNS Entry (MAIN/PROXY)</span>
              <select value={ownershipDNSID} onChange={(e) => setOwnershipDNSID(Number(e.target.value))} disabled={busy}>
                <option value={0}>Select MAIN/PROXY DNS</option>
                {ownershipAssignableDNS.map((entry) => (
                  <option key={`ownership-dns-${entry.id}`} value={entry.id}>
                    {entry.proxy_node_id ? `[PROXY ${entry.proxy_node_name || entry.proxy_node_id}] ${entry.hostname}` : `[MAIN] ${entry.hostname}`}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>Owner</span>
              <select value={ownershipTarget} onChange={(e) => setOwnershipTarget(e.target.value)} disabled={busy}>
                <option value="main">MAIN</option>
                {ownershipTargets.map((user) => (
                  <option key={`ownership-target-${user.id}`} value={`user:${user.id}`}>
                    {`${user.username} (${user.role})`}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-primary" onClick={() => void onAssignOwnershipDNS()} disabled={busy || ownershipDNSID <= 0}>
              Assign DNS Owner
            </button>
            <button className="btn btn-secondary" onClick={() => void loadAll()} disabled={busy}>
              Refresh
            </button>
          </div>
          <div className="table-wrap" style={{ marginTop: 12 }}>
            <table className="table">
              <thead>
                <tr>
                  <th>Hostname</th>
                  <th>State</th>
                  <th>Node</th>
                  <th>Owner</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {ownershipRows.length > 0 ? (
                  ownershipRows.map((item) => (
                    <tr key={`ownership-row-${item.id}`}>
                      <td>{item.hostname}</td>
                      <td>{String(item.state).toUpperCase() === "ACTIVE" ? "ENABLED" : "DISABLED"}</td>
                      <td>{item.proxy_node_id ? `PROXY ${item.proxy_node_name || item.proxy_node_id}` : "MAIN"}</td>
                      <td>{ownerLabel(item)}</td>
                      <td className="actions">
                        {item.owner_user_id && item.owner_user_id > 0 ? (
                          <button className="btn btn-danger" onClick={() => void onDeleteOwnership(item)} disabled={busy}>
                            Delete
                          </button>
                        ) : (
                          <span className="muted-row">-</span>
                        )}
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={5} className="muted-row">No DNS ownership entries.</td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
      )}
      {dialogElement}
    </>
  );
}
