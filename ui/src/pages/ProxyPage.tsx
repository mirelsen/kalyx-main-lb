import { useEffect, useMemo, useRef, useState } from "react";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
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
  proxy_node_id?: number;
  state?: string;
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

export default function ProxyPage() {
  const [items, setItems] = useState<ProxyNode[]>([]);
  const [dnsItems, setDNSItems] = useState<DNSEntry[]>([]);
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

  const appendActionLog = (line: string) => {
    const stamp = formatLogTime();
    setActionLogs((prev) => [...prev, `[${stamp}] ${line}`]);
  };

  async function loadProxies(options?: { silent?: boolean }) {
    try {
      if (!options?.silent) setError("");
      const [resp, dnsResp] = await Promise.all([
        apiGet<{ items: ProxyNode[] }>("/api/admin/proxies"),
        apiGet<{ items: DNSEntry[] }>("/api/admin/dns-pool")
      ]);
      setItems(resp.items ?? []);
      setDNSItems(dnsResp.items ?? []);
    } catch (err) {
      if (!options?.silent) {
        setError(err instanceof Error ? err.message : "Failed to load proxy nodes");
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
        setProvisionError(err instanceof Error ? err.message : "Failed to read proxy job status");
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
    setSettingsCertDNSEntryID(0);
    hydratedProxyIDRef.current = selectedProxyID;
  }, [selectedProxyID, selectedProxy]);

  const onProvisionProxy = async () => {
    if (!provisionHost.trim() || !provisionRootPassword.trim()) {
      setProvisionError("Host and root password sunt obligatorii.");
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
        main_dns_upstream: provisionMainDNS.trim()
      });
      setProvisionJobID(resp.job_id);
      setProvisionStatus(resp.status ?? "running");
      if (resp.main_dns_upstream) {
        appendActionLog(`Proxy upstream MAIN DNS: ${resp.main_dns_upstream}`);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Failed to start proxy provisioning";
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
        main_dns_upstream: settingsMainDNS.trim()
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
        main_dns_upstream: useMainStreamDNS ? "" : settingsMainDNS.trim()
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
        title="Proxy"
        rightSlot={
          <div className="actions">
            <span className="role-badge">Auto refresh: 3s</span>
            <button className="btn btn-primary" onClick={() => setShowProvision(true)}>
              Add Proxy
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
                <th>Name</th>
                <th>Host</th>
                <th>Public IP</th>
                <th>Main DNS Upstream</th>
                <th>SSH Port</th>
                <th>Status</th>
                <th>Last Heartbeat</th>
                <th>Manage</th>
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
                      Settings
                    </button>
                    <button className="btn btn-secondary" onClick={() => void onFetchLogs(item)} disabled={busyLogsID === item.id}>
                      Logs
                    </button>
                    <button className="btn btn-secondary" onClick={() => void onRebootProxy(item)} disabled={busyRebootID === item.id}>
                      Reboot
                    </button>
                    <button className="btn btn-danger" onClick={() => void onDeleteProxy(item)} disabled={busyDeleteID === item.id}>
                      Delete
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
          <h2>Add Proxy</h2>
          <div className="inline-form">
            <label className="field">
              <span>Proxy Host / IP</span>
              <input placeholder="203.0.113.10" value={provisionHost} onChange={(e) => setProvisionHost(e.target.value)} />
            </label>
            <label className="field">
              <span>SSH Port (current)</span>
              <input
                type="number"
                min={1}
                max={65535}
                value={provisionSSHPort}
                onChange={(e) => setProvisionSSHPort(Number(e.target.value) || 22)}
              />
            </label>
            <label className="field">
              <span>New SSH Port (optional)</span>
              <input
                type="number"
                min={0}
                max={65535}
                value={provisionNewSSHPort || ""}
                onChange={(e) => setProvisionNewSSHPort(Number(e.target.value) || 0)}
                placeholder="ex: 2222"
              />
            </label>
            <label className="field">
              <span>Root Password (one-time)</span>
              <input
                type="password"
                placeholder="********"
                value={provisionRootPassword}
                onChange={(e) => setProvisionRootPassword(e.target.value)}
              />
            </label>
            <label className="field">
              <span>Proxy Name (optional)</span>
              <input placeholder="proxy-1" value={provisionProxyName} onChange={(e) => setProvisionProxyName(e.target.value)} />
            </label>
            <label className="field">
              <span>Proxy Public IP (optional)</span>
              <input placeholder="203.0.113.10" value={provisionPublicIP} onChange={(e) => setProvisionPublicIP(e.target.value)} />
            </label>
            <label className="field">
              <span>Main DNS Upstream</span>
              <input placeholder="main.example.com" value={provisionMainDNS} onChange={(e) => setProvisionMainDNS(e.target.value)} />
            </label>
            <button className="btn btn-primary" onClick={() => void onProvisionProxy()}>
              Start Install
            </button>
            <button className="btn btn-secondary" onClick={() => setShowProvision(false)}>
              Close
            </button>
          </div>
          {provisionStatus ? <p className="page-note">Status: {provisionStatus}</p> : null}
          {provisionError ? <p className="error-text">{provisionError}</p> : null}
        </section>
      ) : null}

      {selectedProxy ? (
        <section className="card">
          <h2>{`Proxy Settings: ${selectedProxy.name}`}</h2>
          <div className="inline-form">
            <label className="field">
              <span>Name</span>
              <input value={settingsName} onChange={(e) => setSettingsName(e.target.value)} />
            </label>
            <label className="field">
              <span>Host</span>
              <input value={settingsHost} onChange={(e) => setSettingsHost(e.target.value)} />
            </label>
            <label className="field">
              <span>Public IP</span>
              <input value={settingsPublicIP} onChange={(e) => setSettingsPublicIP(e.target.value)} />
            </label>
            <label className="field">
              <span>SSH Port</span>
              <input
                type="number"
                min={1}
                max={65535}
                value={settingsSSHPort}
                onChange={(e) => setSettingsSSHPort(Number(e.target.value) || 22)}
              />
            </label>
            <label className="field">
              <span>Status</span>
              <select value={settingsStatus} onChange={(e) => setSettingsStatus(e.target.value)}>
                <option value="ONLINE">ONLINE</option>
                <option value="OFFLINE">OFFLINE</option>
                <option value="PROVISIONING">PROVISIONING</option>
                <option value="ERROR">ERROR</option>
              </select>
            </label>
            <label className="field">
              <span>Main DNS Upstream</span>
              <input value={settingsMainDNS} onChange={(e) => setSettingsMainDNS(e.target.value)} placeholder="main.example.com" />
            </label>
            <label className="field">
              <span>Proxy DNS for TLS cert</span>
              <select value={settingsCertDNSEntryID} onChange={(e) => setSettingsCertDNSEntryID(Number(e.target.value) || 0)}>
                <option value={0}>Select proxy DNS</option>
                {selectedProxyDNSEntries.map((item) => (
                  <option key={`proxy-cert-dns-${item.id}`} value={item.id}>
                    {item.hostname}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-primary" onClick={() => void onSaveSettings()} disabled={settingsBusy}>
              Save
            </button>
            <button className="btn btn-primary" onClick={() => void onApplySettings(false)} disabled={settingsApplyBusy}>
              Apply Settings
            </button>
            <button className="btn btn-secondary" onClick={() => void onApplySettings(true)} disabled={settingsApplyBusy}>
              Use MAIN Stream DNS
            </button>
            <button className="btn btn-secondary" onClick={() => void onInstallCert()} disabled={settingsCertBusy || settingsCertDNSEntryID <= 0}>
              {settingsCertBusy ? "Installing cert..." : "Install Cert"}
            </button>
            <button className="btn btn-secondary" onClick={() => setSelectedProxyID(0)}>
              Close
            </button>
          </div>
        </section>
      ) : null}

      <section className="card">
        <div className="page-header" style={{ marginBottom: 8 }}>
          <h2 style={{ margin: 0, fontSize: 18 }}>Execution Console</h2>
          <button className="btn btn-secondary" type="button" onClick={() => setActionLogs([])}>
            Clear
          </button>
        </div>
        <textarea className="log-view" value={actionLogs.join("\n")} readOnly />
      </section>
      {dialogElement}
    </>
  );
}
