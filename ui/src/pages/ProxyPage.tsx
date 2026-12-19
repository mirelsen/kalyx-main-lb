import { useEffect, useMemo, useRef, useState } from "react";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { useI18n } from "../i18n";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { formatLogTime } from "../lib/datetime";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

type ProxyNode = {
  id: number;
  name: string;
  host: string;
  public_ip?: string;
  ssh_port: number;
  status: string;
  last_heartbeat_at?: string;
  metadata?: string;
};

type ProvisionJob = {
  id: string;
  status: string;
  logs?: string[];
  error?: string;
};

type DNSEntry = {
  id: number;
  hostname: string;
  lb_node_id?: number;
  proxy_node_id?: number;
  owner_user_id?: number;
  state?: string;
};

type DNSEntryCertStatus = {
  dns_entry_id: number;
  installed: boolean;
};

type LBOption = {
  id: number;
  name: string;
};

function parseMetadata(raw?: string): Record<string, unknown> {
  if (!raw) return {};
  try {
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed === "object") return parsed as Record<string, unknown>;
    return {};
  } catch {
    return {};
  }
}

function metadataMainDNS(raw?: string): string {
  const parsed = parseMetadata(raw);
  const value = String(parsed.main_dns_upstream ?? "").trim();
  return value;
}

function metadataInt(raw: string | undefined, key: string, fallback: number): number {
  const parsed = parseMetadata(raw);
  const n = Number(parsed[key]);
  if (Number.isFinite(n) && n >= 1 && n <= 65535) return Math.floor(n);
  return fallback;
}

function metadataBool(raw: string | undefined, key: string): boolean {
  const parsed = parseMetadata(raw);
  const value = String(parsed[key] ?? "").trim().toLowerCase();
  return value === "1" || value === "true" || value === "yes" || value === "on";
}

export default function ProxyPage() {
  const { t } = useI18n();
  const [items, setItems] = useState<ProxyNode[]>([]);
  const [dnsItems, setDNSItems] = useState<DNSEntry[]>([]);
  const [certStatusByID, setCertStatusByID] = useState<Record<number, DNSEntryCertStatus>>({});
  const [uiDNS, setUIDNS] = useState("");
  const [error, setError] = useState("");
  const [busyRebootID, setBusyRebootID] = useState(0);
  const [busyDeleteID, setBusyDeleteID] = useState(0);
  const [busyLogsID, setBusyLogsID] = useState(0);
  const [showProvision, setShowProvision] = useState(false);
  const [provisionHost, setProvisionHost] = useState("");
  const [provisionSSHPort, setProvisionSSHPort] = useState(22);
  const [provisionNewSSHPort, setProvisionNewSSHPort] = useState(0);
  const [provisionRootPassword, setProvisionRootPassword] = useState("");
  const [provisionProxyName, setProvisionProxyName] = useState("");
  const [provisionPublicIP, setProvisionPublicIP] = useState("");
  const [provisionMainDNS, setProvisionMainDNS] = useState("");
  const [provisionUpstreamHTTPSPort, setProvisionUpstreamHTTPSPort] = useState(443);
  const [provisionDisableHTTP, setProvisionDisableHTTP] = useState(false);
  const [provisionHTTPSPort, setProvisionHTTPSPort] = useState(443);
  const [provisionJobID, setProvisionJobID] = useState("");
  const [provisionStatus, setProvisionStatus] = useState("");
  const [provisionError, setProvisionError] = useState("");
  const [provisionMirroredCount, setProvisionMirroredCount] = useState(0);
  const [selectedProxyID, setSelectedProxyID] = useState(0);
  const [settingsName, setSettingsName] = useState("");
  const [settingsHost, setSettingsHost] = useState("");
  const [settingsPublicIP, setSettingsPublicIP] = useState("");
  const [settingsSSHPort, setSettingsSSHPort] = useState(22);
  const [settingsStatus, setSettingsStatus] = useState("OFFLINE");
  const [settingsMainDNS, setSettingsMainDNS] = useState("");
  const [settingsUpstreamHTTPSPort, setSettingsUpstreamHTTPSPort] = useState(443);
  const [settingsDisableHTTP, setSettingsDisableHTTP] = useState(false);
  const [settingsHTTPSPort, setSettingsHTTPSPort] = useState(443);
  const [settingsUpstreamKind, setSettingsUpstreamKind] = useState<"main" | "lb">("main");
  const [settingsUpstreamLBID, setSettingsUpstreamLBID] = useState(0);
  const [provisionUpstreamKind, setProvisionUpstreamKind] = useState<"main" | "lb">("main");
  const [provisionUpstreamLBID, setProvisionUpstreamLBID] = useState(0);
  const [lbOptions, setLBOptions] = useState<LBOption[]>([]);
  const [settingsBusy, setSettingsBusy] = useState(false);
  const [settingsApplyBusy, setSettingsApplyBusy] = useState(false);
  const [settingsCertBusy, setSettingsCertBusy] = useState(false);
  const [settingsCertDNSEntryID, setSettingsCertDNSEntryID] = useState(0);
  const [actionLogs, setActionLogs] = useState<string[]>([]);
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const hydratedProxyIDRef = useRef(0);

  const selectedProxy = useMemo(
    () => items.find((item) => item.id === selectedProxyID) ?? null,
    [items, selectedProxyID]
  );
  const selectedProxyDNSEntries = useMemo(
    () =>
      dnsItems
        .filter((item) => Number(item.proxy_node_id || 0) === selectedProxyID)
        .sort((a, b) => String(a.hostname || "").localeCompare(String(b.hostname || ""))),
    [dnsItems, selectedProxyID]
  );
  const mainUpstreamOptions = useMemo(
    () =>
      dnsItems
        .filter((item) => Number(item.lb_node_id || 0) <= 0)
        .filter((item) => Number(item.proxy_node_id || 0) <= 0)
        .filter((item) => Number(item.owner_user_id || 0) <= 0)
        .filter((item) => certStatusByID[item.id]?.installed === true)
        .filter((item) => String(item.hostname || "").trim().toLowerCase() !== uiDNS.trim().toLowerCase())
        .map((item) => String(item.hostname || "").trim())
        .filter((host, idx, arr) => !!host && arr.indexOf(host) === idx)
        .sort((a, b) => a.localeCompare(b)),
    [dnsItems, certStatusByID, uiDNS]
  );

  const appendActionLog = (line: string) => {
    const stamp = formatLogTime();
    setActionLogs((prev) => [...prev, `[${stamp}] ${line}`]);
  };

  async function loadProxies(options?: { silent?: boolean }) {
    try {
      if (!options?.silent) setError("");
      const [resp, dnsResp, uiDNSResp, lbResp] = await Promise.all([
        apiGet<{ items: ProxyNode[] }>("/api/admin/proxies"),
        apiGet<{ items: DNSEntry[] }>("/api/admin/dns-pool"),
        apiGet<{ ui_dns?: string }>("/api/admin/dns-pool/ui-dns"),
        apiGet<{ items: Array<{ id: string; name: string }> }>("/api/admin/settings/lb").catch(() => ({ items: [] }))
      ]);
      setItems(resp.items ?? []);
      setLBOptions(
        (lbResp.items ?? [])
          .map((item) => ({ id: Number(String(item.id || "").replace("lb:", "")), name: item.name }))
          .filter((item) => item.id > 0)
      );
      const allDNSItems = dnsResp.items ?? [];
      setDNSItems(allDNSItems);
      setUIDNS(String(uiDNSResp.ui_dns ?? "").trim());
      const ids = allDNSItems.map((item) => Number(item.id)).filter((id) => Number.isFinite(id) && id > 0);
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
          setCertStatusByID({});
        }
      } else {
        setCertStatusByID({});
      }
    } catch (err) {
      if (!options?.silent) {
        setError(err instanceof Error ? err.message : t("proxy.errors.loadNodes"));
      }
    }
  }

  useEffect(() => {
    void loadProxies();
    const interval = window.setInterval(() => void loadProxies({ silent: true }), 3000);
    return () => window.clearInterval(interval);
  }, []);

  useEffect(() => {
    if (!provisionJobID) return;
    let cancelled = false;

    async function pollJob() {
      try {
        const job = await apiGet<ProvisionJob>(`/api/admin/proxies/provision/${encodeURIComponent(provisionJobID)}`);
        if (cancelled) return;
        setProvisionStatus(job.status ?? "");
        setProvisionError(job.error ?? "");
        const logs = Array.isArray(job.logs) ? job.logs : [];
        if (logs.length > provisionMirroredCount) {
          logs.slice(provisionMirroredCount).forEach((line) => appendActionLog(`[PROXY INSTALL] ${line}`));
          setProvisionMirroredCount(logs.length);
        }
        if (job.status === "success") {
          setShowProvision(false);
          setProvisionRootPassword("");
          setProvisionJobID("");
          await loadProxies();
          return;
        }
        if (job.status === "failed") {
          return;
        }
      } catch (err) {
        if (cancelled) return;
        setProvisionError(err instanceof Error ? err.message : t("proxy.errors.readJobStatus"));
      }
      window.setTimeout(() => void pollJob(), 2000);
    }

    void pollJob();
    return () => {
      cancelled = true;
    };
  }, [provisionJobID, provisionMirroredCount]);

  useEffect(() => {
    if (selectedProxyID <= 0) {
      hydratedProxyIDRef.current = 0;
      return;
    }
    if (!selectedProxy || selectedProxy.id !== selectedProxyID) return;
    if (hydratedProxyIDRef.current === selectedProxyID) return;
    setSettingsName(selectedProxy.name || "");
    setSettingsHost(selectedProxy.host || "");
    setSettingsPublicIP(selectedProxy.public_ip || "");
    setSettingsSSHPort(Number(selectedProxy.ssh_port || 22));
    setSettingsStatus(String(selectedProxy.status || "OFFLINE").toUpperCase());
    setSettingsMainDNS(metadataMainDNS(selectedProxy.metadata));
    setSettingsUpstreamHTTPSPort(metadataInt(selectedProxy.metadata, "upstream_https_port", 443));
    setSettingsDisableHTTP(metadataBool(selectedProxy.metadata, "disable_http_listener"));
    setSettingsHTTPSPort(metadataInt(selectedProxy.metadata, "https_port", 443));
    const kind = String(parseMetadata(selectedProxy.metadata).upstream_kind || "main").toLowerCase() === "lb" ? "lb" : "main";
    setSettingsUpstreamKind(kind);
    setSettingsUpstreamLBID(Number(parseMetadata(selectedProxy.metadata).upstream_lb_id || 0));
    setSettingsCertDNSEntryID(0);
    hydratedProxyIDRef.current = selectedProxyID;
  }, [selectedProxyID, selectedProxy]);

  const onProvisionProxy = async () => {
    if (!provisionHost.trim() || !provisionRootPassword.trim()) {
      setProvisionError(t("proxy.errors.hostPasswordRequired"));
      return;
    }
    try {
      setProvisionError("");
      setProvisionMirroredCount(0);
      setProvisionStatus("starting");
      appendActionLog(`Start proxy install host=${provisionHost.trim()} ssh_port=${provisionSSHPort}`);
      const resp = await apiPost<{ job_id: string; status: string; main_dns_upstream?: string }>("/api/admin/proxies/provision", {
        host: provisionHost.trim(),
        ssh_port: provisionSSHPort,
        new_ssh_port: provisionNewSSHPort,
        root_password: provisionRootPassword,
        proxy_name: provisionProxyName.trim(),
        proxy_public_ip: provisionPublicIP.trim(),
        main_dns_upstream: provisionMainDNS.trim(),
        upstream_kind: provisionUpstreamKind,
        upstream_lb_id: provisionUpstreamKind === "lb" ? Number(provisionUpstreamLBID || 0) : 0,
        upstream_https_port: Number(provisionUpstreamHTTPSPort || 443),
        disable_http_listener: provisionDisableHTTP,
        https_port: Number(provisionHTTPSPort || 443)
      });
      setProvisionJobID(resp.job_id);
      setProvisionStatus(resp.status ?? "running");
      if (resp.main_dns_upstream) {
        appendActionLog(`Proxy upstream MAIN DNS: ${resp.main_dns_upstream}`);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("proxy.errors.startProvisioning");
      setProvisionError(msg);
      appendActionLog(`ERROR: ${msg}`);
    }
  };

  const onSaveSettings = async () => {
    if (!selectedProxy) return;
    try {
      setSettingsBusy(true);
      const payload = {
        name: settingsName.trim(),
        host: settingsHost.trim(),
        public_ip: settingsPublicIP.trim(),
        ssh_port: Number(settingsSSHPort || 22),
        status: settingsStatus.trim().toUpperCase(),
        set_main_dns_upstream: true,
        main_dns_upstream: settingsMainDNS.trim(),
        metadata: {
          upstream_https_port: Number(settingsUpstreamHTTPSPort || 443),
          disable_http_listener: settingsDisableHTTP,
          https_port: Number(settingsHTTPSPort || 443),
          upstream_kind: settingsUpstreamKind,
          upstream_lb_id: settingsUpstreamKind === "lb" ? Number(settingsUpstreamLBID || 0) : 0
        }
      };
      await apiPatch<ProxyNode>(`/api/admin/proxies/${selectedProxy.id}`, payload);
      appendActionLog(`Settings saved for proxy ${selectedProxy.name}`);
      await loadProxies();
    } catch (err) {
      appendActionLog(`ERROR: ${err instanceof Error ? err.message : "Failed to save proxy settings"}`);
    } finally {
      setSettingsBusy(false);
    }
  };

  const onApplySettings = async (useMainStreamDNS: boolean) => {
    if (!selectedProxy) return;
    try {
      setSettingsApplyBusy(true);
      appendActionLog(`Apply settings on proxy ${selectedProxy.name}`);
      const resp = await apiPost<{ main_dns_upstream?: string; output?: string }>("/api/admin/proxies/apply-settings", {
        proxy_id: selectedProxy.id,
        use_main_stream_dns: useMainStreamDNS,
        main_dns_upstream: useMainStreamDNS ? "" : settingsMainDNS.trim(),
        set_upstream_https_port: true,
        upstream_https_port: Number(settingsUpstreamHTTPSPort || 443),
        set_disable_http_listener: true,
        disable_http_listener: settingsDisableHTTP,
        set_https_port: true,
        https_port: Number(settingsHTTPSPort || 443),
        set_upstream_target: true,
        upstream_kind: settingsUpstreamKind,
        upstream_lb_id: settingsUpstreamKind === "lb" ? Number(settingsUpstreamLBID || 0) : 0
      });
      if (resp.main_dns_upstream) {
        setSettingsMainDNS(String(resp.main_dns_upstream));
        appendActionLog(`Applied MAIN upstream: ${resp.main_dns_upstream}`);
      }
      if (resp.output) appendActionLog(resp.output);
      await loadProxies();
    } catch (err) {
      appendActionLog(`ERROR: ${err instanceof Error ? err.message : "Failed to apply proxy settings"}`);
    } finally {
      setSettingsApplyBusy(false);
    }
  };

  const onInstallCert = async () => {
    if (!selectedProxy) return;
    if (settingsCertDNSEntryID <= 0) {
      appendActionLog("ERROR: selecteaza un DNS de proxy pentru cert.");
      return;
    }
    const selectedDNS = selectedProxyDNSEntries.find((item) => item.id === settingsCertDNSEntryID);
    const dnsHost = selectedDNS?.hostname || `#${settingsCertDNSEntryID}`;
    const ok = await showConfirmDialog(`Instalez cert Let's Encrypt pentru ${dnsHost} pe proxy ${selectedProxy.name}?`);
    if (!ok) return;
    try {
      setSettingsCertBusy(true);
      appendActionLog(`Install cert for proxy ${selectedProxy.name} dns=${dnsHost}`);
      const resp = await apiPost<{ cert_output?: string; apply_output?: string }>("/api/admin/proxies/install-cert", {
        proxy_id: selectedProxy.id,
        dns_entry_id: settingsCertDNSEntryID
      });
      if (resp.cert_output) appendActionLog(resp.cert_output);
      if (resp.apply_output) appendActionLog(resp.apply_output);
      await loadProxies();
    } catch (err) {
      appendActionLog(`ERROR: ${err instanceof Error ? err.message : "Failed to install proxy cert"}`);
    } finally {
      setSettingsCertBusy(false);
    }
  };

  const onRebootProxy = async (item: ProxyNode) => {
    const ok = await showConfirmDialog(`Reboot proxy "${item.name}" acum?`);
    if (!ok) return;
    try {
      setBusyRebootID(item.id);
      appendActionLog(`Start reboot for proxy ${item.name}`);
      const resp = await apiPost<{ message?: string; executed_command?: string; output?: string }>("/api/admin/proxies/reboot", {
        proxy_id: item.id
      });
      if (resp.message) appendActionLog(resp.message);
      if (resp.executed_command) appendActionLog(`$ ${resp.executed_command}`);
      if (resp.output) appendActionLog(resp.output);
    } catch (err) {
      appendActionLog(`ERROR: ${err instanceof Error ? err.message : "Failed to reboot proxy"}`);
    } finally {
      setBusyRebootID(0);
    }
  };

  const onDeleteProxy = async (item: ProxyNode) => {
    const ok1 = await showConfirmDialog(`Delete proxy "${item.name}"?\n\nAcțiunea face uninstall nginx config și șterge nodul din MAIN.`);
    if (!ok1) return;
    const ok2 = await showConfirmDialog(`Confirmare finală: ștergi proxy "${item.name}"?`);
    if (!ok2) return;
    try {
      setBusyDeleteID(item.id);
      appendActionLog(`Start delete for proxy ${item.name}`);
      await apiDelete(`/api/admin/proxies/${item.id}`);
      if (selectedProxyID === item.id) {
        setSelectedProxyID(0);
      }
      await loadProxies();
      appendActionLog(`Proxy ${item.name} deleted`);
    } catch (err) {
      appendActionLog(`ERROR: ${err instanceof Error ? err.message : "Failed to delete proxy"}`);
    } finally {
      setBusyDeleteID(0);
    }
  };

  const onFetchLogs = async (item: ProxyNode) => {
    try {
      setBusyLogsID(item.id);
      appendActionLog(`Read nginx logs from proxy ${item.name}`);
      const resp = await apiPost<{ output?: string }>("/api/admin/proxies/exec-logs", {
        proxy_id: item.id,
        lines: 150
      });
      if (resp.output) {
        appendActionLog(resp.output);
      }
    } catch (err) {
      appendActionLog(`ERROR: ${err instanceof Error ? err.message : "Failed to read proxy logs"}`);
    } finally {
      setBusyLogsID(0);
    }
  };

  return (
    <>
      <PageHeader
        title={t("proxy.title")}
        rightSlot={
          <div className="actions">
            <span className="role-badge">{t("proxy.autoRefresh3s")}</span>
            <button className="btn btn-primary" onClick={() => setShowProvision(true)}>
              {t("proxy.actions.addProxy")}
            </button>
          </div>
        }
      />
      {error ? <p className="error-text">{error}</p> : null}
      <section className="card">
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{t("proxy.columns.name")}</th>
                <th>{t("proxy.columns.host")}</th>
                <th>{t("proxy.columns.publicIp")}</th>
                <th>{t("proxy.columns.mainDnsUpstream")}</th>
                <th>{t("proxy.columns.sshPort")}</th>
                <th>{t("proxy.columns.status")}</th>
                <th>{t("proxy.columns.lastHeartbeat")}</th>
                <th>{t("proxy.columns.manage")}</th>
              </tr>
            </thead>
            <tbody>
              {items.map((item) => (
                <tr key={item.id}>
                  <td>{item.name}</td>
                  <td>{item.host || "-"}</td>
                  <td>{item.public_ip || "-"}</td>
                  <td>{metadataMainDNS(item.metadata) || "-"}</td>
                  <td>{item.ssh_port || 22}</td>
                  <td>
                    <StatusBadge value={item.status} />
                  </td>
                  <td>{item.last_heartbeat_at || "-"}</td>
                  <td className="actions">
                    <button className="btn btn-secondary" onClick={() => setSelectedProxyID(item.id)}>
                      {t("common.settings")}
                    </button>
                    <button className="btn btn-secondary" onClick={() => void onFetchLogs(item)} disabled={busyLogsID === item.id}>
                      {t("common.logs")}
                    </button>
                    <button className="btn btn-secondary" onClick={() => void onRebootProxy(item)} disabled={busyRebootID === item.id}>
                      {t("common.reboot")}
                    </button>
                    <button className="btn btn-danger" onClick={() => void onDeleteProxy(item)} disabled={busyDeleteID === item.id}>
                      {t("common.delete")}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      {showProvision ? (
        <section className="card">
          <h2>{t("proxy.provision.title")}</h2>
          <div className="inline-form">
            <label className="field">
              <span>{t("proxy.provision.fields.hostIp")}</span>
              <input placeholder="203.0.113.10" value={provisionHost} onChange={(e) => setProvisionHost(e.target.value)} />
            </label>
            <label className="field">
              <span>{t("proxy.provision.fields.sshPortCurrent")}</span>
              <input
                type="number"
                min={1}
                max={65535}
                value={provisionSSHPort}
                onChange={(e) => setProvisionSSHPort(Number(e.target.value) || 22)}
              />
            </label>
            <label className="field">
              <span>{t("proxy.provision.fields.newSshPortOptional")}</span>
              <input
                type="number"
                min={0}
                max={65535}
                value={provisionNewSSHPort || ""}
                onChange={(e) => setProvisionNewSSHPort(Number(e.target.value) || 0)}
                placeholder={t("proxy.provision.placeholders.newSshPort")}
              />
            </label>
            <label className="field">
              <span>{t("proxy.provision.fields.rootPasswordOneTime")}</span>
              <input
                type="password"
                placeholder="********"
                value={provisionRootPassword}
                onChange={(e) => setProvisionRootPassword(e.target.value)}
              />
            </label>
            <label className="field">
              <span>{t("proxy.provision.fields.proxyNameOptional")}</span>
              <input placeholder={t("proxy.provision.placeholders.proxyName")} value={provisionProxyName} onChange={(e) => setProvisionProxyName(e.target.value)} />
            </label>
            <label className="field">
              <span>{t("proxy.provision.fields.proxyPublicIpOptional")}</span>
              <input placeholder="203.0.113.10" value={provisionPublicIP} onChange={(e) => setProvisionPublicIP(e.target.value)} />
            </label>
            <label className="field">
              <span>{t("proxy.fields.upstreamTarget")}</span>
              <select value={provisionUpstreamKind} onChange={(e) => setProvisionUpstreamKind(e.target.value === "lb" ? "lb" : "main")}>
                <option value="main">{t("proxy.options.upstreamMain")}</option>
                <option value="lb">{t("proxy.options.upstreamLb")}</option>
              </select>
            </label>
            {provisionUpstreamKind === "lb" ? (
              <label className="field">
                <span>{t("proxy.fields.upstreamLb")}</span>
                <select value={provisionUpstreamLBID} onChange={(e) => setProvisionUpstreamLBID(Number(e.target.value) || 0)}>
                  <option value={0}>{t("proxy.placeholders.selectLb")}</option>
                  {lbOptions.map((lb) => (
                    <option key={`provision-lb-${lb.id}`} value={lb.id}>
                      {lb.name}
                    </option>
                  ))}
                </select>
              </label>
            ) : null}
            <label className="field">
              <span>{t("proxy.provision.fields.mainDnsUpstream")}</span>
              <select value={provisionMainDNS} onChange={(e) => setProvisionMainDNS(e.target.value)}>
                <option value="">{t("proxy.provision.placeholders.selectCertifiedMainDns")}</option>
                {mainUpstreamOptions.map((host) => (
                  <option key={`provision-main-dns-${host}`} value={host}>
                    {host}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>{t("proxy.provision.fields.upstreamHttpsPort")}</span>
              <input
                type="number"
                min={1}
                max={65535}
                value={provisionUpstreamHTTPSPort}
                onChange={(e) => setProvisionUpstreamHTTPSPort(Number(e.target.value) || 443)}
              />
            </label>
            <label className="field">
              <span>{t("proxy.provision.fields.proxyHttpsPort")}</span>
              <input
                type="number"
                min={1}
                max={65535}
                value={provisionHTTPSPort}
                onChange={(e) => setProvisionHTTPSPort(Number(e.target.value) || 443)}
              />
            </label>
            <label className="field">
              <span>{t("proxy.provision.fields.disableHttpAfterTls")}</span>
              <select value={provisionDisableHTTP ? "yes" : "no"} onChange={(e) => setProvisionDisableHTTP(e.target.value === "yes")}>
                <option value="no">{t("proxy.options.keep80")}</option>
                <option value="yes">{t("proxy.options.httpsOnly")}</option>
              </select>
            </label>
            <button className="btn btn-primary" onClick={() => void onProvisionProxy()}>
              {t("proxy.actions.startInstall")}
            </button>
            <button className="btn btn-secondary" onClick={() => setShowProvision(false)}>
              {t("common.close")}
            </button>
          </div>
          {provisionStatus ? <p className="page-note">{t("proxy.provision.status", { status: provisionStatus })}</p> : null}
          {provisionError ? <p className="error-text">{provisionError}</p> : null}
        </section>
      ) : null}

      {selectedProxy ? (
        <section className="card">
          <h2>{`Proxy Settings: ${selectedProxy.name}`}</h2>
          <div className="inline-form">
            <label className="field">
              <span>{t("proxy.fields.name")}</span>
              <input value={settingsName} onChange={(e) => setSettingsName(e.target.value)} />
            </label>
            <label className="field">
              <span>{t("proxy.fields.host")}</span>
              <input value={settingsHost} onChange={(e) => setSettingsHost(e.target.value)} />
            </label>
            <label className="field">
              <span>{t("proxy.fields.publicIp")}</span>
              <input value={settingsPublicIP} onChange={(e) => setSettingsPublicIP(e.target.value)} />
            </label>
            <label className="field">
              <span>{t("proxy.fields.sshPort")}</span>
              <input
                type="number"
                min={1}
                max={65535}
                value={settingsSSHPort}
                onChange={(e) => setSettingsSSHPort(Number(e.target.value) || 22)}
              />
            </label>
            <label className="field">
              <span>{t("proxy.fields.status")}</span>
              <select value={settingsStatus} onChange={(e) => setSettingsStatus(e.target.value)}>
                <option value="ONLINE">ONLINE</option>
                <option value="OFFLINE">OFFLINE</option>
                <option value="PROVISIONING">PROVISIONING</option>
                <option value="ERROR">ERROR</option>
              </select>
            </label>
            <label className="field">
              <span>{t("proxy.fields.upstreamTarget")}</span>
              <select value={settingsUpstreamKind} onChange={(e) => setSettingsUpstreamKind(e.target.value === "lb" ? "lb" : "main")}>
                <option value="main">{t("proxy.options.upstreamMain")}</option>
                <option value="lb">{t("proxy.options.upstreamLb")}</option>
              </select>
            </label>
            {settingsUpstreamKind === "lb" ? (
              <label className="field">
                <span>{t("proxy.fields.upstreamLb")}</span>
                <select value={settingsUpstreamLBID} onChange={(e) => setSettingsUpstreamLBID(Number(e.target.value) || 0)}>
                  <option value={0}>{t("proxy.placeholders.selectLb")}</option>
                  {lbOptions.map((lb) => (
                    <option key={`settings-lb-${lb.id}`} value={lb.id}>
                      {lb.name}
                    </option>
                  ))}
                </select>
              </label>
            ) : null}
            <label className="field">
              <span>{t("proxy.fields.mainDnsUpstream")}</span>
              <select value={settingsMainDNS} onChange={(e) => setSettingsMainDNS(e.target.value)}>
                <option value="">{t("proxy.provision.placeholders.selectCertifiedMainDns")}</option>
                {settingsMainDNS && !mainUpstreamOptions.includes(settingsMainDNS) ? (
                  <option value={settingsMainDNS}>{`${settingsMainDNS} (not eligible now)`}</option>
                ) : null}
                {mainUpstreamOptions.map((host) => (
                  <option key={`settings-main-dns-${host}`} value={host}>
                    {host}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>{t("proxy.fields.upstreamHttpsPort")}</span>
              <input
                type="number"
                min={1}
                max={65535}
                value={settingsUpstreamHTTPSPort}
                onChange={(e) => setSettingsUpstreamHTTPSPort(Number(e.target.value) || 443)}
              />
            </label>
            <label className="field">
              <span>{t("proxy.fields.proxyHttpsPort")}</span>
              <input
                type="number"
                min={1}
                max={65535}
                value={settingsHTTPSPort}
                onChange={(e) => setSettingsHTTPSPort(Number(e.target.value) || 443)}
              />
            </label>
            <label className="field">
              <span>{t("proxy.fields.disableHttpAfterTls")}</span>
              <select value={settingsDisableHTTP ? "yes" : "no"} onChange={(e) => setSettingsDisableHTTP(e.target.value === "yes")}>
                <option value="no">{t("proxy.options.keep80")}</option>
                <option value="yes">{t("proxy.options.httpsOnly")}</option>
              </select>
            </label>
            <label className="field">
              <span>{t("proxy.fields.proxyDnsForTlsCert")}</span>
              <select value={settingsCertDNSEntryID} onChange={(e) => setSettingsCertDNSEntryID(Number(e.target.value) || 0)}>
                <option value={0}>{t("proxy.placeholders.selectProxyDns")}</option>
                {selectedProxyDNSEntries.map((item) => (
                  <option key={`proxy-cert-dns-${item.id}`} value={item.id}>
                    {item.hostname}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-primary" onClick={() => void onSaveSettings()} disabled={settingsBusy}>
              {t("common.save")}
            </button>
            <button className="btn btn-primary" onClick={() => void onApplySettings(false)} disabled={settingsApplyBusy}>
              {t("proxy.actions.applySettings")}
            </button>
            <button className="btn btn-secondary" onClick={() => void onApplySettings(true)} disabled={settingsApplyBusy}>
              {t("proxy.actions.useMainStreamDns")}
            </button>
            <button className="btn btn-secondary" onClick={() => void onInstallCert()} disabled={settingsCertBusy || settingsCertDNSEntryID <= 0}>
              {settingsCertBusy ? t("proxy.actions.installingCert") : t("proxy.actions.installCert")}
            </button>
            <button className="btn btn-secondary" onClick={() => setSelectedProxyID(0)}>
              {t("common.close")}
            </button>
          </div>
        </section>
      ) : null}

      <section className="card">
        <div className="page-header" style={{ marginBottom: 8 }}>
          <h2 style={{ margin: 0, fontSize: 18 }}>{t("proxy.executionConsole")}</h2>
          <button className="btn btn-secondary" type="button" onClick={() => setActionLogs([])}>
            {t("common.clear")}
          </button>
        </div>
        <textarea className="log-view" value={actionLogs.join("\n")} readOnly />
      </section>
      {dialogElement}
    </>
  );
}
