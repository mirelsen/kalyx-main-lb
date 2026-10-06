import { useEffect, useRef, useState } from "react";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { useI18n } from "../i18n";
import { apiDelete, apiGet, apiPost } from "../lib/api";
import { formatLogTime } from "../lib/datetime";
import type { CSSProperties } from "react";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

type Node = {
  id: string;
  name: string;
  role: string;
  dns: string;
  dns_ui?: string;
  dns_stream?: string;
  dns_active?: string;
  public_ip: string;
  status: string;
  cpu_cores: number;
  cpu_percent: string;
  ram_used_mb: number;
  ram_total_mb: number;
  disk_used_gb: number;
  disk_total_gb: number;
  slots_used: number;
  slots_free: number;
  slots_total: number;
  network_in_mbps?: string;
  network_out_mbps?: string;
  bandwidth_mbps?: number;
  open_connections?: number;
  users_total?: number;
  users_online?: number;
  users_offline?: number;
  ping_ms?: number;
  stream_http_port: string;
  stream_https_port: string;
  stream_http_enabled?: boolean;
  stream_https_enabled?: boolean;
  heartbeat_online?: boolean;
  offline_reason?: string;
  last_error?: string;
  last_heartbeat_at?: string;
  code_version?: string;
  update_needed?: boolean;
};

type UsageRingTone = "cpu" | "ram" | "disk" | "slots" | "connections";

function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 0;
  if (value < 0) return 0;
  if (value > 100) return 100;
  return value;
}

function parsePercent(raw?: string): number | null {
  if (!raw) return null;
  const cleaned = raw.replace("%", "").trim();
  const parsed = Number(cleaned);
  if (!Number.isFinite(parsed)) return null;
  return clampPercent(parsed);
}

function parseMbps(raw?: string): number | null {
  if (!raw) return null;
  const parsed = Number(raw);
  if (!Number.isFinite(parsed)) return null;
  return clampPercent(parsed);
}

function UsageRing({
  percent,
  totalLabel,
  detailLabel,
  tone
}: {
  percent: number | null;
  totalLabel: string;
  detailLabel?: string;
  tone: UsageRingTone;
}) {
  if (percent === null) return <span>-</span>;
  const safePercent = clampPercent(percent);
  const style = { "--ring-percent": `${safePercent}%` } as CSSProperties;
  return (
    <div className={`usage-indicator usage-indicator-${tone}`}>
      <div className="usage-ring" style={style}>
        <div className="usage-ring-inner">{Math.round(safePercent)}%</div>
      </div>
      <div className="usage-total">{totalLabel}</div>
      {detailLabel ? <div className="usage-detail">{detailLabel}</div> : null}
    </div>
  );
}

const NODES_ACTION_LOGS_KEY = "kalyx_nodes_action_logs_v1";
const NODES_BULK_UPDATE_KEY = "kalyx_nodes_bulk_update_v1";

type BulkUpdateState = {
  running: boolean;
  queue: Array<{ id: string; name: string }>;
  index: number;
  currentJobID?: string;
  mirrored?: number;
  results: Array<{ id: string; name: string; ok: boolean; error?: string }>;
};

function loadStoredActionLogs(): string[] {
  try {
    const raw = sessionStorage.getItem(NODES_ACTION_LOGS_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.map((x) => String(x)) : [];
  } catch {
    return [];
  }
}

function loadStoredBulkUpdate(): BulkUpdateState | null {
  try {
    const raw = sessionStorage.getItem(NODES_BULK_UPDATE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as BulkUpdateState;
    if (!parsed || typeof parsed !== "object") return null;
    return parsed;
  } catch {
    return null;
  }
}

let nodesBulkQueueInFlight = false;

export default function NodesPage() {
  const { t } = useI18n();
  const [items, setItems] = useState<Node[]>([]);
  const [error, setError] = useState("");
  const [busyServerID, setBusyServerID] = useState("");
  const [busyRebootServerID, setBusyRebootServerID] = useState("");
  const [busyRestartContainersServerID, setBusyRestartContainersServerID] = useState("");
  const [busyDeleteServerID, setBusyDeleteServerID] = useState("");
  const [busyBulkUpdate, setBusyBulkUpdate] = useState(false);
  const [showAddLB, setShowAddLB] = useState(false);
  const [lbHost, setLBHost] = useState("");
  const [lbSSHPort, setLBSSHPort] = useState(22);
  const [lbNewSSHPort, setLBNewSSHPort] = useState(0);
  const [lbRootPassword, setLBRootPassword] = useState("");
  const [lbNodeName, setLBNodeName] = useState("");
  const [lbPublicIP, setLBPublicIP] = useState("");
  const [provisionJobID, setProvisionJobID] = useState("");
  const [provisionStatus, setProvisionStatus] = useState("");
  const [provisionError, setProvisionError] = useState("");
  const [provisionMirroredCount, setProvisionMirroredCount] = useState(0);
  const [actionLogs, setActionLogs] = useState<string[]>(() => loadStoredActionLogs());
  const bulkCancelRef = useRef(false);
  const { showConfirmDialog, dialogElement } = usePanelDialogs();

  const appendActionLog = (line: string) => {
    const stamp = formatLogTime();
    const stamped = `[${stamp}] ${line}`;
    setActionLogs((prev) => {
      const next = [...prev, stamped];
      const trimmed = next.length > 2500 ? next.slice(next.length - 2500) : next;
      try {
        sessionStorage.setItem(NODES_ACTION_LOGS_KEY, JSON.stringify(trimmed));
      } catch {
        // ignore quota / private mode
      }
      return trimmed;
    });
  };

  const persistBulkState = (state: BulkUpdateState | null) => {
    if (!state) {
      sessionStorage.removeItem(NODES_BULK_UPDATE_KEY);
      return;
    }
    sessionStorage.setItem(NODES_BULK_UPDATE_KEY, JSON.stringify(state));
  };

  useEffect(() => {
    sessionStorage.setItem(NODES_ACTION_LOGS_KEY, JSON.stringify(actionLogs));
  }, [actionLogs]);


  useEffect(() => {
    let mounted = true;
    async function load() {
      try {
        const resp = await apiGet<{ items: Node[] }>("/api/admin/servers");
        if (!mounted) return;
        setItems(resp.items ?? []);
        setError("");
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : t("nodes.errors.load"));
      }
    }
    void load();
    const interval = window.setInterval(() => {
      void load();
    }, 3000);
    return () => {
      mounted = false;
      window.clearInterval(interval);
    };
  }, []);

  useEffect(() => {
    if (!provisionJobID) return;
    let cancelled = false;

    async function pollJob() {
      try {
        const job = await apiGet<{
          id: string;
          status: string;
          logs: string[];
          error?: string;
        }>(`/api/admin/servers/provision-lb/${provisionJobID}`);
        if (cancelled) return;
        setProvisionStatus(job.status ?? "");
        setProvisionError(job.error ?? "");
        const logs = job.logs ?? [];
        if (logs.length > provisionMirroredCount) {
          const next = logs.slice(provisionMirroredCount);
          next.forEach((line) => appendActionLog(`[LB INSTALL] ${line}`));
          setProvisionMirroredCount(logs.length);
        }
        if (job.status === "success") {
          setShowAddLB(false);
          setLBRootPassword("");
          setProvisionJobID("");
          await apiGet<{ items: Node[] }>("/api/admin/servers").then((resp) => setItems(resp.items ?? []));
          return;
        }
        if (job.status === "failed") {
          return;
        }
      } catch (err) {
        if (cancelled) return;
        setProvisionError(err instanceof Error ? err.message : t("nodes.errors.readJobStatus"));
      }
      window.setTimeout(() => void pollJob(), 2000);
    }

    void pollJob();
    return () => {
      cancelled = true;
    };
  }, [provisionJobID, provisionMirroredCount]);

  const pollUpdateJob = async (
    jobID: string,
    mirroredStart = 0,
    onProgress?: (mirrored: number) => void
  ): Promise<{ ok: boolean; error?: string }> => {
    let mirrored = mirroredStart;
    while (!bulkCancelRef.current) {
      const job = await apiGet<{
        id: string;
        status: string;
        logs: string[];
        error?: string;
      }>(`/api/admin/servers/ffmpeg/update/${encodeURIComponent(jobID)}`);
      const lines = Array.isArray(job.logs) ? job.logs : [];
      if (lines.length > mirrored) {
        lines.slice(mirrored).forEach((line) => appendActionLog(line));
        mirrored = lines.length;
        onProgress?.(mirrored);
      }
      if (job.status === "success") {
        appendActionLog(`LB update finished successfully (${jobID})`);
        return { ok: true };
      }
      if (job.status === "failed") {
        const err = job.error || "Update failed";
        appendActionLog(`ERROR: ${err}`);
        return { ok: false, error: err };
      }
      await new Promise((resolve) => window.setTimeout(resolve, 2000));
    }
    return { ok: false, error: "cancelled" };
  };

  const runServerUpdate = async (
    serverID: string,
    onJobStart?: (jobID: string) => void,
    onProgress?: (mirrored: number) => void
  ): Promise<{ ok: boolean; error?: string }> => {
    appendActionLog(`Start update for ${serverID}`);
    try {
      const resp = await apiPost<{
        job_id?: string;
        status?: string;
        message?: string;
        mode?: string;
        command?: string;
        executed_command?: string;
        output?: string;
      }>("/api/admin/servers/ffmpeg/update", {
        server_id: serverID
      });
      if (resp.job_id) {
        appendActionLog(`Update job started: ${resp.job_id}`);
        onJobStart?.(resp.job_id);
        return await pollUpdateJob(resp.job_id, 0, onProgress);
      }
      if (resp.message) {
        appendActionLog(resp.message);
      }
      const executed = resp.executed_command || resp.command;
      if (executed) {
        appendActionLog(`$ ${executed}`);
      }
      if (resp.output) {
        appendActionLog(resp.output);
      }
      return { ok: true };
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Failed to prepare ffmpeg update";
      appendActionLog(`ERROR: ${msg}`);
      return { ok: false, error: msg };
    }
  };

  const onUpdateFFmpeg = async (serverID: string) => {
    if (busyBulkUpdate) return;
    try {
      setBusyServerID(serverID);
      const result = await runServerUpdate(serverID);
      if (!result.ok && result.error && result.error !== "cancelled") {
        setError(result.error);
      }
    } finally {
      setBusyServerID("");
    }
  };

  const finishBulkSummary = (results: Array<{ id: string; name: string; ok: boolean; error?: string }>) => {
    const okCount = results.filter((r) => r.ok).length;
    const failCount = results.length - okCount;
    appendActionLog("========== BULK UPDATE SUMMARY ==========");
    results.forEach((r) => {
      appendActionLog(`${r.ok ? "OK" : "FAIL"}  ${r.name} (${r.id})${r.error ? ` — ${r.error}` : ""}`);
    });
    appendActionLog(`TOTAL: ${results.length} | OK: ${okCount} | FAIL: ${failCount}`);
    appendActionLog(failCount === 0 ? "All LBs updated successfully." : "Some LBs failed. Check logs above.");
    persistBulkState(null);
    setBusyBulkUpdate(false);
    setBusyServerID("");
  };

  const runBulkQueue = async (state: BulkUpdateState) => {
    if (nodesBulkQueueInFlight) return;
    nodesBulkQueueInFlight = true;
    setBusyBulkUpdate(true);
    bulkCancelRef.current = false;
    let results = [...(state.results || [])];
    let index = Math.max(0, Number(state.index || 0));
    const queue = Array.isArray(state.queue) ? state.queue : [];

    try {
      if (state.currentJobID && index < queue.length) {
        const current = queue[index];
        appendActionLog(`Resuming job ${state.currentJobID} for ${current.name} (${current.id})`);
        setBusyServerID(current.id);
        const resumed = await pollUpdateJob(state.currentJobID, Number(state.mirrored || 0), (mirrored) => {
          persistBulkState({
            running: true,
            queue,
            index,
            currentJobID: state.currentJobID,
            mirrored,
            results
          });
        });
        results = [...results, { id: current.id, name: current.name, ok: resumed.ok, error: resumed.error }];
        index += 1;
        persistBulkState({ running: true, queue, index, results });
        setBusyServerID("");
      }

      for (; index < queue.length; index += 1) {
        if (bulkCancelRef.current) break;
        const current = queue[index];
        appendActionLog(`=== [${index + 1}/${queue.length}] Updating ${current.name} (${current.id}) ===`);
        persistBulkState({ running: true, queue, index, results });
        setBusyServerID(current.id);
        let outcome: { ok: boolean; error?: string };
        try {
          outcome = await runServerUpdate(
            current.id,
            (jobID) => {
              persistBulkState({
                running: true,
                queue,
                index,
                currentJobID: jobID,
                mirrored: 0,
                results
              });
            },
            (mirrored) => {
              const stored = loadStoredBulkUpdate();
              persistBulkState({
                running: true,
                queue,
                index,
                currentJobID: stored?.currentJobID,
                mirrored,
                results
              });
            }
          );
        } catch (err) {
          outcome = { ok: false, error: err instanceof Error ? err.message : "Update failed" };
          appendActionLog(`ERROR: ${outcome.error}`);
        }
        results = [...results, { id: current.id, name: current.name, ok: outcome.ok, error: outcome.error }];
        persistBulkState({ running: true, queue, index: index + 1, results });
        setBusyServerID("");
      }
      finishBulkSummary(results);
    } finally {
      nodesBulkQueueInFlight = false;
    }
  };

  const onUpdateAllLBs = async () => {
    if (busyBulkUpdate || busyServerID) return;
    const lbs = items
      .filter((node) => String(node.role || "").toUpperCase() === "LB" || String(node.id || "").startsWith("lb:"))
      .map((node) => ({ id: node.id, name: node.name || node.id }));
    if (lbs.length === 0) {
      appendActionLog("No LB servers found to update.");
      return;
    }
    const ok = await showConfirmDialog(t("nodes.confirm.updateAllLbs", { count: lbs.length }));
    if (!ok) return;
    appendActionLog(`Starting sequential update for ${lbs.length} LB(s)...`);
    const state: BulkUpdateState = { running: true, queue: lbs, index: 0, results: [] };
    persistBulkState(state);
    await runBulkQueue(state);
  };

  useEffect(() => {
    const stored = loadStoredBulkUpdate();
    if (!stored?.running || !Array.isArray(stored.queue) || stored.queue.length === 0) return;
    appendActionLog("Resuming unfinished bulk LB update...");
    void runBulkQueue(stored);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const onProvisionLB = async () => {
    if (!lbHost.trim() || !lbRootPassword.trim()) {
      setProvisionError(t("nodes.errors.hostPasswordRequired"));
      return;
    }
    try {
      setProvisionError("");
      setProvisionMirroredCount(0);
      setProvisionStatus("starting");
      appendActionLog(`Start LB install for host=${lbHost.trim()} ssh_port=${lbSSHPort}`);
      const resp = await apiPost<{ job_id: string; status: string }>("/api/admin/servers/provision-lb", {
        host: lbHost.trim(),
        ssh_port: lbSSHPort,
        new_ssh_port: lbNewSSHPort,
        root_password: lbRootPassword,
        lb_node_name: lbNodeName.trim(),
        lb_public_ip: lbPublicIP.trim()
      });
      setProvisionJobID(resp.job_id);
      setProvisionStatus(resp.status ?? "running");
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("nodes.errors.startProvisioning");
      setProvisionError(msg);
      appendActionLog(`ERROR: ${msg}`);
    }
  };

  const onDeleteLB = async (serverID: string, serverName: string) => {
    if (!serverID.startsWith("lb:")) return;
    const ok1 = await showConfirmDialog(
      `Delete LB "${serverName}"?\n\nThis will UNINSTALL it via SSH (docker compose down + remove ~/kalyx) and also remove it from MAIN database.`
    );
    if (!ok1) return;
    const ok2 = await showConfirmDialog(`Last confirmation:\n\nAre you sure you want to DELETE "${serverName}"?`);
    if (!ok2) return;
    try {
      setBusyDeleteServerID(serverID);
      appendActionLog(`Start delete LB ${serverName} (${serverID})`);
      await apiDelete(`/api/admin/servers/${encodeURIComponent(serverID)}`);
      const resp = await apiGet<{ items: Node[] }>("/api/admin/servers");
      setItems(resp.items ?? []);
      appendActionLog(`LB ${serverName} deleted successfully.`);
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("nodes.errors.deleteLb");
      appendActionLog(`ERROR: ${msg}`);
    } finally {
      setBusyDeleteServerID("");
    }
  };

  const onRebootServer = async (serverID: string, serverName: string) => {
    const ok = await showConfirmDialog(`Reboot "${serverName}" now?\n\nThis will interrupt streams on this server for a short period.`);
    if (!ok) return;
    try {
      setBusyRebootServerID(serverID);
      appendActionLog(`Start reboot for ${serverName} (${serverID})`);
      const resp = await apiPost<{ status?: string; mode?: string; message?: string; command?: string; executed_command?: string; output?: string }>(
        "/api/admin/servers/reboot",
        { server_id: serverID }
      );
      if (resp.message) {
        appendActionLog(resp.message);
      }
      const executed = resp.executed_command || resp.command;
      if (executed) {
        appendActionLog(`$ ${executed}`);
      }
      if (resp.output) {
        appendActionLog(resp.output);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("nodes.errors.rebootServer");
      appendActionLog(`ERROR: ${msg}`);
    } finally {
      setBusyRebootServerID("");
    }
  };

  const onRestartContainers = async (serverID: string, serverName: string) => {
    const ok = await showConfirmDialog(
      `Restart Kalyx containers on "${serverName}" now?\n\nThis will restart only Kalyx containers on this node, without OS reboot and without update.`
    );
    if (!ok) return;
    try {
      setBusyRestartContainersServerID(serverID);
      appendActionLog(`Start container restart for ${serverName} (${serverID})`);
      const resp = await apiPost<{ status?: string; mode?: string; message?: string; command?: string; executed_command?: string; output?: string }>(
        "/api/admin/servers/restart-containers",
        { server_id: serverID }
      );
      if (resp.message) {
        appendActionLog(resp.message);
      }
      const executed = resp.executed_command || resp.command;
      if (executed) {
        appendActionLog(`$ ${executed}`);
      }
      if (resp.output) {
        appendActionLog(resp.output);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("nodes.errors.restartContainers");
      appendActionLog(`ERROR: ${msg}`);
    } finally {
      setBusyRestartContainersServerID("");
    }
  };

  return (
    <>
      <PageHeader
        title={t("nodes.title")}
        rightSlot={
          <div className="actions">
            <span className="role-badge">{t("nodes.autoRefresh3s")}</span>
            <button
              className="btn btn-primary"
              type="button"
              onClick={() => void onUpdateAllLBs()}
              disabled={busyBulkUpdate || Boolean(busyServerID)}
            >
              {busyBulkUpdate ? t("nodes.actions.updatingAllLbs") : t("nodes.actions.updateAllLbs")}
            </button>
            <button className="btn btn-primary" onClick={() => setShowAddLB(true)}>
              {t("nodes.actions.addLb")}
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
                <th>{t("nodes.columns.server")}</th>
                <th>{t("nodes.columns.id")}</th>
                <th>{t("nodes.columns.dns")}</th>
                <th>{t("nodes.columns.publicIp")}</th>
                <th>{t("nodes.columns.status")}</th>
                <th>{t("nodes.columns.version")}</th>
                <th>{t("nodes.columns.cores")}</th>
                <th>{t("nodes.columns.cpu")}</th>
                <th>{t("nodes.columns.ram")}</th>
                <th>{t("nodes.columns.disk")}</th>
                <th>{t("nodes.columns.netIn")}</th>
                <th>{t("nodes.columns.netOut")}</th>
                <th>{t("nodes.columns.slots")}</th>
                <th>{t("nodes.columns.connections")}</th>
                <th>{t("nodes.columns.users")}</th>
                <th>{t("nodes.columns.ping")}</th>
                <th>{t("nodes.columns.streamPorts")}</th>
                <th>{t("nodes.columns.lastHeartbeat")}</th>
                <th>{t("nodes.columns.manage")}</th>
              </tr>
            </thead>
            <tbody>
              {items.map((node) => (
                <tr key={node.id}>
                  <td>{node.name}</td>
                  <td>
                    <code className="mono-id">{node.id}</code>
                  </td>
                  <td>
                    {String(node.role).toUpperCase() === "MAIN" ? (
                      <div className="dns-cell">
                        <span>{`UI: ${node.dns_ui || "-"}`}</span>
                        <span>{`Stream: ${node.dns_stream || node.dns || "-"}`}</span>
                      </div>
                    ) : (
                      node.dns_active || node.dns || "-"
                    )}
                  </td>
                  <td>{node.public_ip || "-"}</td>
                  <td>
                    <StatusBadge value={node.status} />
                  </td>
                  <td>
                    <div className="code-version-cell">
                      <code className="mono-id">{node.code_version || "-"}</code>
                      {node.update_needed ? (
                        <span className="code-version-stale">{t("nodes.version.updateNeeded")}</span>
                      ) : null}
                    </div>
                  </td>
                  <td>{node.cpu_cores > 0 ? node.cpu_cores : "-"}</td>
                  <td>
                    <UsageRing
                      percent={parsePercent(node.cpu_percent)}
                      totalLabel={node.cpu_cores > 0 ? `${node.cpu_cores} cores` : "-"}
                      tone="cpu"
                    />
                  </td>
                  <td>
                    <UsageRing
                      percent={node.ram_total_mb > 0 ? (node.ram_used_mb / node.ram_total_mb) * 100 : null}
                      totalLabel={node.ram_total_mb > 0 ? `${node.ram_total_mb} MB` : "-"}
                      detailLabel={node.ram_total_mb > 0 ? `${node.ram_used_mb} used` : undefined}
                      tone="ram"
                    />
                  </td>
                  <td>
                    <UsageRing
                      percent={node.disk_total_gb > 0 ? (node.disk_used_gb / node.disk_total_gb) * 100 : null}
                      totalLabel={node.disk_total_gb > 0 ? `${node.disk_total_gb} GB` : "-"}
                      detailLabel={node.disk_total_gb > 0 ? `${node.disk_used_gb} used` : undefined}
                      tone="disk"
                    />
                  </td>
                  <td>
                    <UsageRing
                      percent={node.bandwidth_mbps && node.bandwidth_mbps > 0 ? ((parseMbps(node.network_in_mbps) ?? 0) / node.bandwidth_mbps) * 100 : parseMbps(node.network_in_mbps)}
                      totalLabel={`${node.network_in_mbps ?? "0"} Mbps`}
                      detailLabel={node.bandwidth_mbps && node.bandwidth_mbps > 0 ? `cap ${node.bandwidth_mbps}` : undefined}
                      tone="cpu"
                    />
                  </td>
                  <td>
                    <UsageRing
                      percent={node.bandwidth_mbps && node.bandwidth_mbps > 0 ? ((parseMbps(node.network_out_mbps) ?? 0) / node.bandwidth_mbps) * 100 : parseMbps(node.network_out_mbps)}
                      totalLabel={`${node.network_out_mbps ?? "0"} Mbps`}
                      detailLabel={node.bandwidth_mbps && node.bandwidth_mbps > 0 ? `cap ${node.bandwidth_mbps}` : undefined}
                      tone="disk"
                    />
                  </td>
                  <td>
                    <UsageRing
                      percent={node.slots_total > 0 ? (node.slots_used / node.slots_total) * 100 : null}
                      totalLabel={node.slots_total > 0 ? `${node.slots_total} total` : "-"}
                      detailLabel={node.slots_total > 0 ? `${node.slots_used} used` : undefined}
                      tone="slots"
                    />
                  </td>
                  <td>
                    <UsageRing
                      percent={node.slots_total > 0 ? ((node.open_connections ?? node.slots_used ?? 0) / node.slots_total) * 100 : null}
                      totalLabel={`${node.open_connections ?? node.slots_used ?? 0} conn`}
                      detailLabel={node.slots_total > 0 ? `of ${node.slots_total}` : undefined}
                      tone="connections"
                    />
                  </td>
                  <td>
                    {node.users_total && node.users_total > 0
                      ? `${node.users_online ?? 0} on / ${node.users_offline ?? 0} off / ${node.users_total}`
                      : "-"}
                  </td>
                  <td>{node.ping_ms && node.ping_ms > 0 ? `${node.ping_ms} ms` : "-"}</td>
                  <td>
                    <div className="stream-ports-stack">
                      <span>HTTP: {node.stream_http_enabled === false ? "off" : node.stream_http_port || "-"}</span>
                      <span>HTTPS: {node.stream_https_enabled === false ? "off" : node.stream_https_port || "-"}</span>
                    </div>
                  </td>
                  <td>
                    <span
                      className={`heartbeat-icon ${node.heartbeat_online !== false ? "online" : "offline"}`}
                      title={node.heartbeat_online !== false ? "Online heartbeat OK" : node.offline_reason || node.last_error || "Offline / heartbeat missing"}
                      aria-label={node.heartbeat_online !== false ? "online heartbeat" : "offline heartbeat"}
                    />
                  </td>
                  <td className="actions">
                    <button
                      className="btn btn-secondary"
                      onClick={() => (window.location.href = `/infrastructure/servers/${encodeURIComponent(node.id)}/settings`)}
                    >
                      {t("common.settings")}
                    </button>
                    <button
                      className="btn btn-primary"
                      onClick={() => void onUpdateFFmpeg(node.id)}
                      disabled={busyBulkUpdate || busyServerID === node.id}
                    >
                      {t("common.update")}
                    </button>
                    <button
                      className="btn btn-secondary"
                      onClick={() => void onRestartContainers(node.id, node.name)}
                      disabled={busyRestartContainersServerID === node.id}
                    >
                      {t("common.restartContainers")}
                    </button>
                    <button
                      className="btn btn-secondary"
                      onClick={() => void onRebootServer(node.id, node.name)}
                      disabled={busyRebootServerID === node.id}
                    >
                      {t("common.reboot")}
                    </button>
                    {node.role === "LB" ? (
                      <button
                        className="btn btn-danger"
                        onClick={() => void onDeleteLB(node.id, node.name)}
                        disabled={busyDeleteServerID === node.id}
                      >
                        {t("common.delete")}
                      </button>
                    ) : null}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      {showAddLB ? (
        <section className="card">
          <h2>{t("nodes.provision.title")}</h2>
          <div className="inline-form">
            <label className="field">
              <span>{t("nodes.provision.fields.lbHostIp")}</span>
              <input placeholder="213.136.82.117" value={lbHost} onChange={(e) => setLBHost(e.target.value)} />
            </label>
            <label className="field">
              <span>{t("nodes.provision.fields.sshPortCurrent")}</span>
              <input
                type="number"
                min={1}
                max={65535}
                value={lbSSHPort}
                onChange={(e) => setLBSSHPort(Number(e.target.value) || 22)}
              />
            </label>
            <label className="field">
              <span>{t("nodes.provision.fields.newSshPortOptional")}</span>
              <input
                type="number"
                min={0}
                max={65535}
                value={lbNewSSHPort || ""}
                onChange={(e) => setLBNewSSHPort(Number(e.target.value) || 0)}
                placeholder={t("nodes.provision.placeholders.newSshPort")}
              />
            </label>
            <label className="field">
              <span>{t("nodes.provision.fields.rootPasswordOneTime")}</span>
              <input
                type="password"
                placeholder="********"
                value={lbRootPassword}
                onChange={(e) => setLBRootPassword(e.target.value)}
              />
            </label>
            <label className="field">
              <span>{t("nodes.provision.fields.lbNodeNameOptional")}</span>
              <input placeholder={t("nodes.provision.placeholders.lbNodeName")} value={lbNodeName} onChange={(e) => setLBNodeName(e.target.value)} />
            </label>
            <label className="field">
              <span>{t("nodes.provision.fields.lbPublicIpOptional")}</span>
              <input placeholder="213.136.82.117" value={lbPublicIP} onChange={(e) => setLBPublicIP(e.target.value)} />
            </label>
            <button className="btn btn-primary" onClick={() => void onProvisionLB()}>
              {t("nodes.actions.startInstall")}
            </button>
            <button className="btn btn-secondary" onClick={() => setShowAddLB(false)}>
              {t("common.close")}
            </button>
          </div>
          {provisionStatus ? <p className="page-note">{t("nodes.provision.status", { status: provisionStatus })}</p> : null}
          {provisionError ? <p className="error-text">{provisionError}</p> : null}
        </section>
      ) : null}
      <section className="card">
        <div className="page-header" style={{ marginBottom: 8 }}>
          <h2 style={{ margin: 0, fontSize: 18 }}>{t("nodes.executionConsole")}</h2>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => {
              setActionLogs([]);
              sessionStorage.removeItem(NODES_ACTION_LOGS_KEY);
            }}
          >
            {t("common.clear")}
          </button>
        </div>
        <textarea className="log-view" value={actionLogs.join("\n")} readOnly />
      </section>
      {dialogElement}
    </>
  );
}
