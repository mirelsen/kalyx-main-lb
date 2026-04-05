import { useEffect, useMemo, useState } from "react";
import { useParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import { apiGet, apiPost } from "../lib/api";
import { formatDateTimeUniversal, formatLogTime } from "../lib/datetime";

type MainSettings = {
  public_domain: string;
  enable_ssl: boolean;
  stream_http_port: string;
  stream_https_port: string;
  stream_http_enabled: boolean;
  stream_https_enabled: boolean;
  slots_total: number;
  bandwidth_mbps: number;
  ui_port: string;
  ui_whitelist: string;
};

type LBItem = {
  id: string; // lb:<id>
  name: string;
  public_ip: string;
  ssh_port: number;
  stream_http_port: string;
  stream_https_port: string;
  stream_http_enabled: boolean;
  stream_https_enabled: boolean;
  ffmpeg_debug_logs?: boolean;
  slots_total: number;
  bandwidth_mbps: number;
  heartbeat_online: boolean;
  offline_reason?: string;
  last_error?: string;
  public_domain: string;
  enable_ssl: boolean;
  last_heartbeat_at?: string;
  status: string;
};

export default function ServerSettingsPage() {
  const params = useParams();
  const serverID = decodeURIComponent(params.id ?? "main");
  const isMain = serverID === "main";

  const [error, setError] = useState("");
  const [busyApply, setBusyApply] = useState(false);
  const [busyRename, setBusyRename] = useState(false);
  const [execLogs, setExecLogs] = useState<string[]>([]);

  const [publicDomain, setPublicDomain] = useState("");
  const [lbNodeName, setLBNodeName] = useState("");
  const [enableSSL, setEnableSSL] = useState(true);
  const [streamHTTPPort, setStreamHTTPPort] = useState("80");
  const [streamHTTPSPort, setStreamHTTPSPort] = useState("443");
  const [streamHTTPEnabled, setStreamHTTPEnabled] = useState(true);
  const [streamHTTPSEnabled, setStreamHTTPSEnabled] = useState(true);
  const [ffmpegDebugLogs, setFFmpegDebugLogs] = useState(false);
  const [slotsTotal, setSlotsTotal] = useState(500);
  const [bandwidthMbps, setBandwidthMbps] = useState(1000);
  const [uiPort, setUIPort] = useState("8443");
  const [uiWhitelist, setUIWhitelist] = useState("");

  const [lbInfo, setLBInfo] = useState<LBItem | null>(null);

  const appendExecLog = (line: string) => {
    const stamp = formatLogTime();
    setExecLogs((prev) => [...prev, `[${stamp}] ${line}`]);
  };

  useEffect(() => {
    let mounted = true;
    async function load() {
      try {
        setError("");
        setExecLogs([]);
        if (isMain) {
          const resp = await apiGet<MainSettings>("/api/admin/settings/main");
          if (!mounted) return;
          setPublicDomain(resp.public_domain ?? "");
          setEnableSSL(Boolean(resp.enable_ssl));
          setStreamHTTPPort(resp.stream_http_port ?? "80");
          setStreamHTTPSPort(resp.stream_https_port ?? "443");
          setStreamHTTPEnabled(resp.stream_http_enabled !== false);
          setStreamHTTPSEnabled(resp.stream_https_enabled !== false);
          setFFmpegDebugLogs(false);
          setSlotsTotal(resp.slots_total && resp.slots_total > 0 ? resp.slots_total : 5000);
          setBandwidthMbps(resp.bandwidth_mbps && resp.bandwidth_mbps > 0 ? resp.bandwidth_mbps : 1000);
          setUIPort(resp.ui_port ?? "8443");
          setUIWhitelist(resp.ui_whitelist ?? "");
          setLBInfo(null);
          setLBNodeName("");
          return;
        }

        const lbs = await apiGet<{ items: LBItem[] }>("/api/admin/settings/lb");
        if (!mounted) return;
        const found = (lbs.items ?? []).find((x) => x.id === serverID) ?? null;
        setLBInfo(found);
        setLBNodeName(found?.name ?? "");

        setPublicDomain(found?.public_domain ?? "");
        setEnableSSL(Boolean(found?.enable_ssl));
        setStreamHTTPPort(found?.stream_http_port ?? "80");
        setStreamHTTPSPort(found?.stream_https_port ?? "443");
        setStreamHTTPEnabled(found?.stream_http_enabled !== false);
        setStreamHTTPSEnabled(found?.stream_https_enabled !== false);
        setFFmpegDebugLogs(Boolean(found?.ffmpeg_debug_logs));
        setSlotsTotal(found?.slots_total && found.slots_total > 0 ? found.slots_total : 500);
        setBandwidthMbps(found?.bandwidth_mbps && found.bandwidth_mbps > 0 ? found.bandwidth_mbps : 1000);
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : "Failed to load settings");
      }
    }
    void load();
    return () => {
      mounted = false;
    };
  }, [isMain, serverID]);

  const title = useMemo(() => {
    if (isMain) return "Main Settings";
    return lbInfo ? `LB Settings: ${lbInfo.name}` : `LB Settings: ${serverID}`;
  }, [isMain, lbInfo, serverID]);

  const onGenerateCommand = async () => {
    try {
      setError("");
      const resp = await apiPost<{ command: string }>("/api/admin/settings/command", {
        server_id: serverID,
        lb_node_name: isMain ? "" : lbNodeName.trim(),
        public_domain: publicDomain,
        enable_ssl: enableSSL,
        stream_http_port: streamHTTPPort,
        stream_https_port: streamHTTPSPort,
        stream_http_enabled: streamHTTPEnabled,
        stream_https_enabled: streamHTTPSEnabled,
        ffmpeg_debug_logs: isMain ? undefined : ffmpegDebugLogs,
        slots_total: slotsTotal,
        bandwidth_mbps: bandwidthMbps,
        ui_port: isMain ? uiPort : "",
        ui_whitelist: isMain ? uiWhitelist : ""
      });
      appendExecLog("Generated manual apply command:");
      if (resp.command) {
        appendExecLog(`$ ${resp.command}`);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to generate command");
      appendExecLog(`ERROR: ${err instanceof Error ? err.message : "Failed to generate command"}`);
    }
  };

  const onApply = async () => {
    try {
      setBusyApply(true);
      setError("");
      appendExecLog(`Start apply for ${serverID}`);
      const resp = await apiPost<{ mode?: string; message?: string; command?: string; executed_command?: string; output?: string }>(
        "/api/admin/settings/apply",
        {
          server_id: serverID,
          lb_node_name: isMain ? "" : lbNodeName.trim(),
          public_domain: publicDomain,
          enable_ssl: enableSSL,
          stream_http_port: streamHTTPPort,
          stream_https_port: streamHTTPSPort,
          stream_http_enabled: streamHTTPEnabled,
          stream_https_enabled: streamHTTPSEnabled,
          ffmpeg_debug_logs: isMain ? undefined : ffmpegDebugLogs,
          slots_total: slotsTotal,
          bandwidth_mbps: bandwidthMbps,
          ui_port: isMain ? uiPort : "",
          ui_whitelist: isMain ? uiWhitelist : ""
        }
      );
      if (resp.message) {
        appendExecLog(resp.message);
      }
      const executed = resp.executed_command || resp.command;
      if (executed) {
        appendExecLog(`$ ${executed}`);
      }
      if (resp.output) {
        appendExecLog(resp.output);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to apply settings");
      appendExecLog(`ERROR: ${err instanceof Error ? err.message : "Failed to apply settings"}`);
    } finally {
      setBusyApply(false);
    }
  };

  const onSaveLBName = async () => {
    if (isMain) return;
    const next = lbNodeName.trim();
    if (!next) {
      setError("LB name is required");
      return;
    }
    try {
      setBusyRename(true);
      setError("");
      appendExecLog(`Save LB name for ${serverID}: ${next}`);
      await apiPost<{ status: string; lb_node_name: string }>("/api/admin/settings/lb-name", {
        server_id: serverID,
        lb_node_name: next
      });
      setLBInfo((prev) => (prev ? { ...prev, name: next } : prev));
      appendExecLog("LB name saved.");
    } catch (err) {
      const message = err instanceof Error ? err.message : "Failed to save LB name";
      setError(message);
      appendExecLog(`ERROR: ${message}`);
    } finally {
      setBusyRename(false);
    }
  };

  return (
    <>
      <PageHeader title={title} />
      {error ? <p className="error-text">{error}</p> : null}

      <section className="card">
        {!isMain && lbInfo ? (
          <p className="page-note">
            Status: {lbInfo.status} | Public IP: {lbInfo.public_ip || "-"} | SSH Port: {lbInfo.ssh_port || 22} | Last heartbeat:{" "}
            {formatDateTimeUniversal(lbInfo.last_heartbeat_at)}
            {!lbInfo.heartbeat_online ? ` | Offline reason: ${lbInfo.offline_reason || lbInfo.last_error || "heartbeat timeout"}` : ""}
          </p>
        ) : null}

        <div className="inline-form">
          {!isMain ? (
            <label className="field">
              <span>LB Name</span>
              <span className="actions">
                <input value={lbNodeName} onChange={(e) => setLBNodeName(e.target.value)} placeholder="lb-1" />
                <button className="btn btn-secondary" type="button" onClick={() => void onSaveLBName()} disabled={busyRename}>
                  Save Name
                </button>
              </span>
            </label>
          ) : null}

          <label className="field">
            <span>DNS</span>
            <input value={publicDomain} onChange={(e) => setPublicDomain(e.target.value)} placeholder="kalyx.click" />
          </label>

          <label className="field">
            <span>Streaming HTTP Port</span>
            <input value={streamHTTPPort} onChange={(e) => setStreamHTTPPort(e.target.value)} placeholder="80" style={{ width: 140 }} />
          </label>
          <label className="field">
            <span>HTTP Stream Enabled</span>
            <span className="checkbox-row">
              <input type="checkbox" checked={streamHTTPEnabled} onChange={(e) => setStreamHTTPEnabled(e.target.checked)} />
              Enabled
            </span>
          </label>

          <label className="field">
            <span>Streaming HTTPS Port</span>
            <input value={streamHTTPSPort} onChange={(e) => setStreamHTTPSPort(e.target.value)} placeholder="443" style={{ width: 140 }} />
          </label>
          <label className="field">
            <span>HTTPS Stream Enabled</span>
            <span className="checkbox-row">
              <input type="checkbox" checked={streamHTTPSEnabled} onChange={(e) => setStreamHTTPSEnabled(e.target.checked)} />
              Enabled
            </span>
          </label>

          {!isMain ? (
            <label className="field">
              <span>Verbose FFmpeg Logs (LB)</span>
              <span className="checkbox-row">
                <input type="checkbox" checked={ffmpegDebugLogs} onChange={(e) => setFFmpegDebugLogs(e.target.checked)} />
                Enable debug log lines (higher I/O)
              </span>
            </label>
          ) : null}

          {isMain ? (
            <>
              <label className="field">
                <span>Total Slots</span>
                <input
                  type="number"
                  min={1}
                  value={slotsTotal}
                  onChange={(e) => setSlotsTotal(Math.max(1, Number(e.target.value) || 1))}
                  style={{ width: 140 }}
                />
              </label>

              <label className="field">
                <span>Bandwidth Mbps</span>
                <input
                  type="number"
                  min={1}
                  value={bandwidthMbps}
                  onChange={(e) => setBandwidthMbps(Math.max(1, Number(e.target.value) || 1))}
                  style={{ width: 140 }}
                />
              </label>

              <label className="field">
                <span>UI/Admin Port</span>
                <input value={uiPort} onChange={(e) => setUIPort(e.target.value)} placeholder="8443" style={{ width: 120 }} />
              </label>

              <label className="field" style={{ minWidth: 320 }}>
                <span>UI Whitelist</span>
                <input
                  value={uiWhitelist}
                  onChange={(e) => setUIWhitelist(e.target.value)}
                  placeholder="1.2.3.4,10.0.0.0/8 (empty = allow all)"
                />
              </label>
            </>
          ) : (
            <>
              <label className="field">
                <span>Total Slots</span>
                <input
                  type="number"
                  min={1}
                  value={slotsTotal}
                  onChange={(e) => setSlotsTotal(Math.max(1, Number(e.target.value) || 1))}
                  style={{ width: 140 }}
                />
              </label>
              <label className="field">
                <span>Bandwidth Mbps</span>
                <input
                  type="number"
                  min={1}
                  value={bandwidthMbps}
                  onChange={(e) => setBandwidthMbps(Math.max(1, Number(e.target.value) || 1))}
                  style={{ width: 140 }}
                />
              </label>
            </>
          )}

          <label className="field">
            <span>SSL</span>
            <span className="checkbox-row">
              <input type="checkbox" checked={enableSSL} onChange={(e) => setEnableSSL(e.target.checked)} />
              Enabled
            </span>
          </label>

          <label className="field">
            <span>Apply</span>
            <span className="actions">
              <button className="btn btn-primary" type="button" onClick={() => void onApply()} disabled={busyApply}>
                {isMain ? "Apply in MAIN Container" : "Apply via SSH"}
              </button>
              {isMain ? (
                <button className="btn btn-secondary" type="button" onClick={() => void onGenerateCommand()} disabled={busyApply}>
                  Generate Manual Command
                </button>
              ) : null}
            </span>
          </label>
        </div>

      </section>
      <section className="card">
        <div className="page-header" style={{ marginBottom: 8 }}>
          <h2 style={{ margin: 0, fontSize: 18 }}>Execution Console</h2>
          <button className="btn btn-secondary" type="button" onClick={() => setExecLogs([])}>
            Clear
          </button>
        </div>
        <textarea className="log-view" readOnly value={execLogs.join("\n")} />
      </section>
    </>
  );
}

