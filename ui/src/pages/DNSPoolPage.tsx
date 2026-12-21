import { useEffect, useMemo, useRef, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { useI18n } from "../i18n";

function normalizeDNSHostname(raw: string): string {
  let host = String(raw || "").trim().toLowerCase();
  host = host.replace(/^https?:\/\//, "");
  host = host.split("/")[0]?.split("?")[0]?.split("#")[0] ?? "";
  return host.replace(/\.+$/, "").trim();
}

function DNSNoteCell({ note, disabled, onCommit }: { note: string; disabled: boolean; onCommit: (value: string) => void }) {
  const [value, setValue] = useState(note);
  useEffect(() => {
    setValue(note);
  }, [note]);
  return (
    <input
      value={value}
      maxLength={80}
      disabled={disabled}
      placeholder=""
      onChange={(e) => setValue(e.target.value)}
      onBlur={() => {
        if (value.trim() !== note.trim()) onCommit(value);
      }}
      onKeyDown={(e) => {
        if (e.key === "Enter") (e.currentTarget as HTMLInputElement).blur();
      }}
    />
  );
}

type DNSEntry = {
  id: number;
  hostname: string;
  note?: string;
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

function isMainPoolDNS(entry: DNSEntry, nodes: Node[]): boolean {
  const lbID = Number(entry.lb_node_id ?? 0);
  if (!Number.isFinite(lbID) || lbID <= 0) return true;
  return !nodes.some((node) => Number(node.id) === lbID);
}

export default function DNSPoolPage() {
  const { t } = useI18n();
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
  const [note, setNote] = useState("");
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
      setNodes((nodeResp.items ?? []).filter((node) => String(node.name || "").toUpperCase() !== "MAIN"));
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
        setError(err instanceof Error ? err.message : t("dnsPool.errors.load"));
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
      const query = search.trim().toLowerCase();
      return item.hostname.toLowerCase().includes(query) || String(item.note || "").toLowerCase().includes(query);
    });
  }, [items, search, state]);

  const mainPool = useMemo(
    () =>
      filtered
        .filter((entry) => isMainPoolDNS(entry, nodes) && !entry.proxy_node_id && (!entry.owner_user_id || entry.owner_user_id <= 0))
        .slice()
        .sort((a, b) => a.hostname.localeCompare(b.hostname)),
    [filtered, nodes]
  );

  const ownershipAssignableDNS = useMemo(
    () =>
      items
        .filter((entry) => isMainPoolDNS(entry, nodes))
        .filter((entry) => !entry.owner_user_id || entry.owner_user_id <= 0)
        .sort((a, b) => a.hostname.localeCompare(b.hostname)),
    [items, nodes]
  );

  const ownershipRows = useMemo(
    () => items.filter((entry) => isMainPoolDNS(entry, nodes)).slice().sort((a, b) => a.hostname.localeCompare(b.hostname)),
    [items, nodes]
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
      if (isMainPoolDNS(entry, nodes)) continue;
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
    const host = normalizeDNSHostname(String(customHostname ?? hostname));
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
        state: desiredState,
        note: customHostname ? "" : note.trim()
      });
      setHostname("");
      if (!customHostname) setNote("");
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("dnsPool.errors.create"));
    } finally {
      setBusy(false);
    }
  };

  const onSaveNote = async (id: number, nextNote: string) => {
    const trimmed = nextNote.trim();
    try {
      setError("");
      await apiPatch(`/api/admin/dns-pool/${id}`, { note: trimmed });
      setItems((old) => old.map((item) => (item.id === id ? { ...item, note: trimmed } : item)));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("dnsPool.errors.update"));
    }
  };

  const onSetState = async (item: DNSEntry, nextState: "ACTIVE" | "DISABLED") => {
    try {
      setBusy(true);
      setError("");
      await apiPatch(`/api/admin/dns-pool/${item.id}`, { state: nextState });
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("dnsPool.errors.update"));
    } finally {
      setBusy(false);
    }
  };

  const onDeleteEntry = async (item: DNSEntry) => {
    const ok = await showConfirmDialog(t("dnsPool.confirm.deleteEntry", { hostname: item.hostname }));
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiDelete(`/api/admin/dns-pool/${item.id}`);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("dnsPool.errors.delete"));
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
      setError(err instanceof Error ? err.message : t("dnsPool.errors.generateToken"));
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
      setError(err instanceof Error ? err.message : t("dnsPool.errors.copyCommand"));
    }
  };

  const onRotateNow = async (node: string) => {
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/dns-pool/rotate", { node });
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("dnsPool.errors.rotate"));
    } finally {
      setBusy(false);
    }
  };

  const onInstallCert = async (item: DNSEntry) => {
    const targetLabel = item.proxy_node_id
      ? `Proxy ${item.proxy_node_name || item.proxy_node_id}`
      : item.lb_node_id
        ? `LB ${item.lb_node_name || item.lb_node_id}`
      : t("dnsPool.main");
    const ok = await showConfirmDialog(
      t("dnsPool.confirm.installCert", { hostname: item.hostname, target: targetLabel })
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
      setError(err instanceof Error ? err.message : t("dnsPool.errors.installCert"));
    } finally {
      setCertBusyID(0);
    }
  };

  const certLabel = (item: DNSEntry) => {
    const status = certStatusByID[item.id];
    if (!status) return t("dnsPool.cert.unknown");
    if (status.error) return t("dnsPool.cert.checkFailed");
    return status.installed ? t("dnsPool.cert.installed") : t("dnsPool.cert.missing");
  };

  const certClassName = (item: DNSEntry) => {
    const status = certStatusByID[item.id];
    if (!status || status.error) return "status status-disabled";
    return status.installed ? "status status-active" : "status status-disabled";
  };

  const onSaveUIDNS = async () => {
    const nextUIDNS = uiDNSDraft.trim();
    if (!nextUIDNS) {
      setError(t("dnsPool.errors.selectUiDns"));
      return;
    }
    if (!uiDNSOptions.includes(nextUIDNS)) {
      setError(t("dnsPool.errors.invalidUiDns"));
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
      setError(err instanceof Error ? err.message : t("dnsPool.errors.saveUiDns"));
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
    if (!item.owner_user_id || item.owner_user_id <= 0) return t("dnsPool.main");
    const role = String(item.owner_role || "").toUpperCase();
      const roleLabel = role === "SUBRESELLER" ? t("dnsPool.subreseller") : t("dnsPool.reseller");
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
      setError(err instanceof Error ? err.message : t("dnsPool.errors.assignOwnership"));
    } finally {
      setBusy(false);
    }
  };

  const onDeleteOwnership = async (item: DNSEntry) => {
    if (!item.owner_user_id || item.owner_user_id <= 0) return;
    const ok = await showConfirmDialog(t("dnsPool.confirm.deleteOwnership", { hostname: item.hostname }));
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
      setError(err instanceof Error ? err.message : t("dnsPool.errors.removeOwnership"));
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
      setError(err instanceof Error ? err.message : t("dnsPool.errors.saveTimer"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title={t("dnsPool.title")} />
      {error ? <p className="error-text">{error}</p> : null}
      <FilterBar>
        <button className={`btn ${activeViewTab === "pools" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveViewTab("pools")}>
          {t("dnsPool.tabs.pools")}
        </button>
        <button className={`btn ${activeViewTab === "ownership" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveViewTab("ownership")}>
          {t("dnsPool.tabs.ownership")}
        </button>
      </FilterBar>

      {activeViewTab === "pools" ? (
        <>
          <FilterBar>
            <select value={target} onChange={(e) => setTarget(e.target.value)} disabled={busy}>
              <option value="main">{t("dnsPool.testTargetMain")}</option>
              {nodes.map((node) => (
                <option key={node.id} value={`lb:${node.id}`}>
                  {t("dnsPool.testTarget", { name: node.name })}
                </option>
              ))}
              {proxies.map((proxy) => (
                <option key={`proxy-target-${proxy.id}`} value={`proxy:${proxy.id}`}>
                  {t("dnsPool.testTargetProxy", { name: proxy.name })}
                </option>
              ))}
            </select>
            <input placeholder={t("dnsPool.placeholderDns")} value={hostname} onChange={(e) => setHostname(e.target.value)} />
            <input placeholder={t("dnsPool.placeholderNote")} value={note} maxLength={80} onChange={(e) => setNote(e.target.value)} />
            <button className="btn btn-primary" onClick={() => void onCreate("DISABLED")} disabled={busy || !hostname.trim()}>
              {t("dnsPool.actions.addDns")}
            </button>
            <button className="btn btn-secondary" onClick={() => void onAddTestDNS()} disabled={busy}>
              {t("dnsPool.actions.addTestDns")}
            </button>
            <button className="btn btn-secondary" onClick={() => void loadAll()} disabled={busy}>
              {t("dnsPool.actions.refresh")}
            </button>
          </FilterBar>
          <FilterBar>
            <input placeholder={t("dnsPool.search")} value={search} onChange={(e) => setSearch(e.target.value)} />
            <select value={state} onChange={(e) => setState(e.target.value)}>
              <option value="">{t("dnsPool.allStates")}</option>
              <option value="ACTIVE">{t("dnsPool.enabled")}</option>
              <option value="DISABLED">{t("dnsPool.disabled")}</option>
            </select>
          </FilterBar>
          <section className="card">
        <div className="row-between">
          <h3>{t("dnsPool.overview")}</h3>
          <div className="inline-actions">
            <span className="pool-chip pool-chip-main">{t("dnsPool.main")}: {mainPool.length}</span>
            <span className="pool-chip pool-chip-lb">LB: {filtered.filter((entry) => Number(entry.lb_node_id || 0) > 0).length}</span>
            <span className="pool-chip pool-chip-lb">PROXY: {filtered.filter((entry) => Number(entry.proxy_node_id || 0) > 0).length}</span>
            <span className="pool-chip pool-chip-total">{t("dnsPool.total")}: {filtered.length}</span>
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
                  <th colSpan={6}>{t("dnsPool.mainDnsPool")}</th>
                </tr>
                <tr>
                  <th colSpan={6}>
                    <div className="pool-active-banner">
                      <span>{t("dnsPool.activeDns", { value: mainPool.find((item) => item.state === "ACTIVE")?.hostname ?? "-" })}</span>
                      <span>{t("dnsPool.nodeMain")}</span>
                      <span>{t("dnsPool.uiDnsNoRotate", { value: uiDNSSaved || "-" })}</span>
                    </div>
                    <div className="pool-ui-dns-wrap">
                      <span className="pool-cmd-label">{t("dnsPool.mainUiDnsLabel")}</span>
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
                          {uiDNSOptions.length <= 0 ? <option value="">{t("dnsPool.noCertifiedMainDns")}</option> : null}
                          {uiDNSOptions.length > 0 && !uiDNSOptions.includes(uiDNSDraft) && uiDNSDraft ? (
                            <option value={uiDNSDraft}>{`${uiDNSDraft} (${t("dnsPool.invalidSelection")})`}</option>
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
                          {uiDNSBusy ? t("dnsPool.saving") : t("dnsPool.saveUiDns")}
                        </button>
                      </div>
                    </div>
                    <div className="pool-cmd-wrap">
                      <span className="pool-cmd-label">
                        {t("dnsPool.rotateOneLinerMain")}
                        <button className="btn btn-secondary btn-mini" onClick={() => void onGenerateRotateToken()} disabled={rotateTokenBusy}>
                          {rotateTokenBusy ? "..." : t("dnsPool.genToken")}
                        </button>
                        <button
                          className="btn btn-secondary btn-mini"
                          onClick={() => void copyToClipboard("main", buildRotateCommand("main"))}
                          disabled={rotateTokenBusy}
                        >
                          {copiedScope === "main" ? t("dnsPool.copied") : t("dnsPool.copy")}
                        </button>
                      </span>
                      <code className="pool-oneliner">{buildRotateCommand("main")}</code>
                    </div>
                    <div className="inline-actions">
                      <button className="btn btn-primary" onClick={() => void onRotateNow("main")} disabled={busy}>
                        {t("dnsPool.actions.rotateNow")}
                      </button>
                      <label>
                        <input
                          type="checkbox"
                          checked={settingFor("main").enabled}
                          onChange={(e) => updateTimerDraft("main", { enabled: e.target.checked })}
                        />
                        {t("dnsPool.timerOn")}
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
                        {t("dnsPool.actions.saveTimer")}
                      </button>
                    </div>
                  </th>
                </tr>
                <tr>
                  <th>{t("dnsPool.columns.hostname")}</th>
                  <th>{t("dnsPool.columns.note")}</th>
                  <th>{t("dnsPool.columns.state")}</th>
                  <th>{t("dnsPool.columns.node")}</th>
                  <th>{t("dnsPool.columns.cert")}</th>
                  <th>{t("dnsPool.columns.actions")}</th>
                </tr>
              </thead>
              <tbody>
                {mainPool.length ? (
                  mainPool.map((item) => (
                    <tr key={item.id}>
                      <td>{item.hostname}</td>
                      <td>
                        <DNSNoteCell note={item.note || ""} disabled={busy} onCommit={(value) => void onSaveNote(item.id, value)} />
                      </td>
                      <td>
                        <span className={`status status-${String(item.state).toLowerCase()}`}>
                          {String(item.state).toUpperCase() === "ACTIVE" ? t("dnsPool.enabled") : t("dnsPool.disabled")}
                        </span>
                      </td>
                      <td>{nodeLabelWithOwner(item, t("dnsPool.main"))}</td>
                      <td>
                        <span className={certClassName(item)} title={certStatusByID[item.id]?.error || ""}>
                          {certLabel(item)}
                        </span>
                      </td>
                      <td className="actions">
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "ACTIVE")} disabled={busy || item.state === "ACTIVE"}>
                          {t("dnsPool.actions.enable")}
                        </button>
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "DISABLED")} disabled={busy || item.state === "DISABLED"}>
                          {t("dnsPool.actions.disable")}
                        </button>
                        <button
                          className="btn btn-secondary"
                          onClick={() => void onInstallCert(item)}
                          disabled={busy || certBusyID === item.id || certStatusByID[item.id]?.installed === true}
                        >
                          {certBusyID === item.id ? t("dnsPool.installingCert") : t("dnsPool.actions.installCert")}
                        </button>
                        <button className="btn btn-danger" onClick={() => void onDeleteEntry(item)} disabled={busy}>
                          {t("dnsPool.actions.delete")}
                        </button>
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={6} className="muted-row">
                      {t("dnsPool.noMainDns")}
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
                  <th colSpan={6}>{t("dnsPool.lbDnsPool", { name: activeLBGroup.node.name })}</th>
                </tr>
                <tr>
                  <th colSpan={6}>
                    <div className="pool-active-banner">
                      <span>{t("dnsPool.activeDns", { value: activeLBGroup.entries.find((item) => item.state === "ACTIVE")?.hostname ?? "-" })}</span>
                      <span>{t("dnsPool.nodeName", { name: activeLBGroup.node.name })}</span>
                    </div>
                    <div className="pool-cmd-wrap">
                      <span className="pool-cmd-label">
                        {t("dnsPool.rotateOneLinerNode", { name: activeLBGroup.node.name })}
                        <button className="btn btn-secondary btn-mini" onClick={() => void onGenerateRotateToken()} disabled={rotateTokenBusy}>
                          {rotateTokenBusy ? "..." : t("dnsPool.genToken")}
                        </button>
                        <button
                          className="btn btn-secondary btn-mini"
                          onClick={() => void copyToClipboard(resolveScope(activeLBGroup.node.id), buildRotateCommand(`lb:${activeLBGroup.node.id}`))}
                          disabled={rotateTokenBusy}
                        >
                          {copiedScope === resolveScope(activeLBGroup.node.id) ? t("dnsPool.copied") : t("dnsPool.copy")}
                        </button>
                      </span>
                      <code className="pool-oneliner">{buildRotateCommand(`lb:${activeLBGroup.node.id}`)}</code>
                    </div>
                    <div className="inline-actions">
                      <button className="btn btn-primary" onClick={() => void onRotateNow(`lb:${activeLBGroup.node.id}`)} disabled={busy}>
                        {t("dnsPool.actions.rotateNow")}
                      </button>
                      <label>
                        <input
                          type="checkbox"
                          checked={settingFor(resolveScope(activeLBGroup.node.id)).enabled}
                          onChange={(e) => updateTimerDraft(resolveScope(activeLBGroup.node.id), { enabled: e.target.checked })}
                        />
                        {t("dnsPool.timerOn")}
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
                        {t("dnsPool.actions.saveTimer")}
                      </button>
                    </div>
                  </th>
                </tr>
                <tr>
                  <th>{t("dnsPool.columns.hostname")}</th>
                  <th>{t("dnsPool.columns.note")}</th>
                  <th>{t("dnsPool.columns.state")}</th>
                  <th>{t("dnsPool.columns.node")}</th>
                  <th>{t("dnsPool.columns.cert")}</th>
                  <th>{t("dnsPool.columns.actions")}</th>
                </tr>
              </thead>
              <tbody>
                {activeLBGroup.entries.length ? (
                  activeLBGroup.entries.map((item) => (
                    <tr key={item.id}>
                      <td>{item.hostname}</td>
                      <td>
                        <DNSNoteCell note={item.note || ""} disabled={busy} onCommit={(value) => void onSaveNote(item.id, value)} />
                      </td>
                      <td>
                        <span className={`status status-${String(item.state).toLowerCase()}`}>
                          {String(item.state).toUpperCase() === "ACTIVE" ? t("dnsPool.enabled") : t("dnsPool.disabled")}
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
                          {t("dnsPool.actions.enable")}
                        </button>
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "DISABLED")} disabled={busy || item.state === "DISABLED"}>
                          {t("dnsPool.actions.disable")}
                        </button>
                        <button
                          className="btn btn-secondary"
                          onClick={() => void onInstallCert(item)}
                          disabled={busy || certBusyID === item.id || certStatusByID[item.id]?.installed === true}
                        >
                          {certBusyID === item.id ? t("dnsPool.installingCert") : t("dnsPool.actions.installCert")}
                        </button>
                        <button className="btn btn-danger" onClick={() => void onDeleteEntry(item)} disabled={busy}>
                          {t("dnsPool.actions.delete")}
                        </button>
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={6} className="muted-row">
                      {t("dnsPool.noDnsForNode", { name: activeLBGroup.node.name })}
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
                  <th colSpan={6}>{t("dnsPool.proxyDnsPool", { name: activeProxyGroup.proxy.name })}</th>
                </tr>
                <tr>
                  <th colSpan={6}>
                    <div className="pool-active-banner">
                      <span>{t("dnsPool.activeDns", { value: activeProxyGroup.entries.find((item) => item.state === "ACTIVE")?.hostname ?? "-" })}</span>
                      <span>{t("dnsPool.nodeProxy", { name: activeProxyGroup.proxy.name })}</span>
                    </div>
                    <div className="inline-actions">
                      <button className="btn btn-primary" onClick={() => void onRotateNow(`proxy:${activeProxyGroup.proxy.id}`)} disabled={busy}>
                        {t("dnsPool.actions.rotateNow")}
                      </button>
                      <label>
                        <input
                          type="checkbox"
                          checked={settingFor(`proxy:${activeProxyGroup.proxy.id}`).enabled}
                          onChange={(e) => updateTimerDraft(`proxy:${activeProxyGroup.proxy.id}`, { enabled: e.target.checked })}
                        />
                        {t("dnsPool.timerOn")}
                      </label>
                      <span className="timer-field">
                        <input
                          className="timer-input"
                          type="number"
                          min={0}
                          value={settingFor(`proxy:${activeProxyGroup.proxy.id}`).hours}
                          onChange={(e) => updateTimerDraft(`proxy:${activeProxyGroup.proxy.id}`, { hours: Number(e.target.value || 0) })}
                        />
                        <span>h</span>
                      </span>
                      <span className="timer-field">
                        <input
                          className="timer-input"
                          type="number"
                          min={0}
                          max={59}
                          value={settingFor(`proxy:${activeProxyGroup.proxy.id}`).minutes}
                          onChange={(e) => updateTimerDraft(`proxy:${activeProxyGroup.proxy.id}`, { minutes: Number(e.target.value || 0) })}
                        />
                        <span>min</span>
                      </span>
                      <button className="btn btn-secondary" onClick={() => void onSaveTimer(`proxy:${activeProxyGroup.proxy.id}`)} disabled={busy}>
                        {t("dnsPool.actions.saveTimer")}
                      </button>
                    </div>
                  </th>
                </tr>
                <tr>
                  <th>{t("dnsPool.columns.hostname")}</th>
                  <th>{t("dnsPool.columns.note")}</th>
                  <th>{t("dnsPool.columns.state")}</th>
                  <th>{t("dnsPool.columns.node")}</th>
                  <th>{t("dnsPool.columns.cert")}</th>
                  <th>{t("dnsPool.columns.actions")}</th>
                </tr>
              </thead>
              <tbody>
                {activeProxyGroup.entries.length ? (
                  activeProxyGroup.entries.map((item) => (
                    <tr key={item.id}>
                      <td>{item.hostname}</td>
                      <td>
                        <DNSNoteCell note={item.note || ""} disabled={busy} onCommit={(value) => void onSaveNote(item.id, value)} />
                      </td>
                      <td>
                        <span className={`status status-${String(item.state).toLowerCase()}`}>
                          {String(item.state).toUpperCase() === "ACTIVE" ? t("dnsPool.enabled") : t("dnsPool.disabled")}
                        </span>
                      </td>
                      <td>{t("dnsPool.proxyNodeName", { name: activeProxyGroup.proxy.name })}</td>
                      <td>
                        <span className={certClassName(item)} title={certStatusByID[item.id]?.error || ""}>
                          {certLabel(item)}
                        </span>
                      </td>
                      <td className="actions">
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "ACTIVE")} disabled={busy || item.state === "ACTIVE"}>
                          {t("dnsPool.actions.enable")}
                        </button>
                        <button className="btn btn-secondary" onClick={() => void onSetState(item, "DISABLED")} disabled={busy || item.state === "DISABLED"}>
                          {t("dnsPool.actions.disable")}
                        </button>
                        <button
                          className="btn btn-secondary"
                          onClick={() => void onInstallCert(item)}
                          disabled={busy || certBusyID === item.id || certStatusByID[item.id]?.installed === true}
                        >
                          {certBusyID === item.id ? t("dnsPool.installingCert") : t("dnsPool.actions.installCert")}
                        </button>
                        <button className="btn btn-danger" onClick={() => void onDeleteEntry(item)} disabled={busy}>
                          {t("dnsPool.actions.delete")}
                        </button>
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={6} className="muted-row">
                      {t("dnsPool.noDnsForProxy", { name: activeProxyGroup.proxy.name })}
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
                  <td className="muted-row">{t("dnsPool.selectValidPoolTab")}</td>
                </tr>
              </tbody>
            </table>
          </div>
        )}
          </section>
        </>
      ) : (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("dnsPool.ownership.title")}</h3>
          <p className="page-note">{t("dnsPool.ownership.subtitle")}</p>
          <div className="inline-form">
            <label className="field">
              <span>{t("dnsPool.ownership.dnsEntry")}</span>
              <select value={ownershipDNSID} onChange={(e) => setOwnershipDNSID(Number(e.target.value))} disabled={busy}>
                <option value={0}>{t("dnsPool.ownership.selectDns")}</option>
                {ownershipAssignableDNS.map((entry) => (
                  <option key={`ownership-dns-${entry.id}`} value={entry.id}>
                    {entry.proxy_node_id ? `[PROXY ${entry.proxy_node_name || entry.proxy_node_id}] ${entry.hostname}` : `[MAIN] ${entry.hostname}`}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>{t("dnsPool.ownership.owner")}</span>
              <select value={ownershipTarget} onChange={(e) => setOwnershipTarget(e.target.value)} disabled={busy}>
                <option value="main">{t("dnsPool.main")}</option>
                {ownershipTargets.map((user) => (
                  <option key={`ownership-target-${user.id}`} value={`user:${user.id}`}>
                    {`${user.username} (${user.role})`}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-primary" onClick={() => void onAssignOwnershipDNS()} disabled={busy || ownershipDNSID <= 0}>
              {t("dnsPool.ownership.assign")}
            </button>
            <button className="btn btn-secondary" onClick={() => void loadAll()} disabled={busy}>
              {t("dnsPool.actions.refresh")}
            </button>
          </div>
          <div className="table-wrap" style={{ marginTop: 12 }}>
            <table className="table">
              <thead>
                <tr>
                  <th>{t("dnsPool.columns.hostname")}</th>
                  <th>{t("dnsPool.columns.note")}</th>
                  <th>{t("dnsPool.columns.state")}</th>
                  <th>{t("dnsPool.columns.node")}</th>
                  <th>{t("dnsPool.ownership.owner")}</th>
                  <th>{t("dnsPool.columns.actions")}</th>
                </tr>
              </thead>
              <tbody>
                {ownershipRows.length > 0 ? (
                  ownershipRows.map((item) => (
                    <tr key={`ownership-row-${item.id}`}>
                      <td>{item.hostname}</td>
                      <td>
                        <DNSNoteCell note={item.note || ""} disabled={busy} onCommit={(value) => void onSaveNote(item.id, value)} />
                      </td>
                      <td>{String(item.state).toUpperCase() === "ACTIVE" ? t("dnsPool.enabled") : t("dnsPool.disabled")}</td>
                      <td>{item.proxy_node_id ? t("dnsPool.proxyNodeName", { name: item.proxy_node_name || item.proxy_node_id }) : t("dnsPool.main")}</td>
                      <td>{ownerLabel(item)}</td>
                      <td className="actions">
                        {item.owner_user_id && item.owner_user_id > 0 ? (
                          <button className="btn btn-danger" onClick={() => void onDeleteOwnership(item)} disabled={busy}>
                            {t("dnsPool.actions.delete")}
                          </button>
                        ) : (
                          <span className="muted-row">-</span>
                        )}
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={6} className="muted-row">{t("dnsPool.ownership.none")}</td>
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
