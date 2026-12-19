import { useEffect, useMemo, useState } from "react";
import { useParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import { useI18n } from "../i18n";
import { apiGet, apiPost } from "../lib/api";
import { formatDateTimeUniversal, formatLogTime } from "../lib/datetime";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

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
  cleanup_interval_hours?: number;
  cleanup_last_run_at?: string;
};

type LBItem = {
  id: string; // lb:<id>
  name: string;
  public_ip: string;
  ssh_port: number;
  ssh_use_ddns?: boolean;
  ssh_ddns_host?: string;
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
  lb_country_routes?: string;
  streams_on_demand?: boolean;
  mirror_live?: boolean;
  mirror_bouquet_ids?: number[];
  last_heartbeat_at?: string;
  status: string;
  cleanup_interval_hours?: number;
  cleanup_last_run_at?: string;
};

type GeoCountry = {
  code: string;
  name: string;
};

type GeoContinent = {
  code: string;
  name: string;
  countries: GeoCountry[];
};

const parseCountryCodes = (raw: string) =>
  String(raw || "")
    .split(/[\n\r,; \t]+/)
    .map((value) => value.trim().toUpperCase().replace(/[^A-Z]/g, ""))
    .filter((value) => value.length === 2);

export default function ServerSettingsPage() {
  const { t } = useI18n();
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const params = useParams();
  const serverID = decodeURIComponent(params.id ?? "main");
  const isMain = serverID === "main";

  const [error, setError] = useState("");
  const [busyApply, setBusyApply] = useState(false);
  const [busyRename, setBusyRename] = useState(false);
  const [busyCleanup, setBusyCleanup] = useState(false);
  const [busyCleanupSave, setBusyCleanupSave] = useState(false);
  const [busyOrphanDryRun, setBusyOrphanDryRun] = useState(false);
  const [busyOrphanApply, setBusyOrphanApply] = useState(false);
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
  const [cleanupIntervalHours, setCleanupIntervalHours] = useState(0);
  const [cleanupLastRunAt, setCleanupLastRunAt] = useState("");
  const [lbCountryRoutes, setLBCountryRoutes] = useState("");
  const [streamsOnDemand, setStreamsOnDemand] = useState(false);
  const [mirrorLive, setMirrorLive] = useState(false);
  const [mirrorBouquetIDs, setMirrorBouquetIDs] = useState<number[]>([]);
  const [liveBouquets, setLiveBouquets] = useState<Array<{ id: number; name: string }>>([]);
  const [sshUseDDNS, setSSHUseDDNS] = useState(false);
  const [sshDDNSHost, setSSHDDNSHost] = useState("");
  const [geoContinents, setGeoContinents] = useState<GeoContinent[]>([]);
  const [routeCountrySearch, setRouteCountrySearch] = useState("");

  const [lbInfo, setLBInfo] = useState<LBItem | null>(null);

  const appendExecLog = (line: string) => {
    const stamp = formatLogTime();
    setExecLogs((prev) => [...prev, `[${stamp}] ${line}`]);
  };

  const appendResponseLogs = (logs?: string[]) => {
    if (!Array.isArray(logs)) return;
    for (const line of logs) {
      if (typeof line !== "string") continue;
      const text = line.trim();
      if (!text) continue;
      appendExecLog(text);
    }
  };

  useEffect(() => {
    let mounted = true;
    async function load() {
      try {
        setError("");
        setExecLogs([]);
        const countryCatalogPromise = apiGet<{ items: GeoContinent[] }>("/api/admin/security/gateway/country-catalog")
          .then((resp) => (Array.isArray(resp.items) ? resp.items : []))
          .catch(() => []);
        if (isMain) {
          const resp = await apiGet<MainSettings>("/api/admin/settings/main");
          const geoItems = await countryCatalogPromise;
          if (!mounted) return;
          setGeoContinents(geoItems);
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
          setCleanupIntervalHours(Math.max(0, Number(resp.cleanup_interval_hours || 0)));
          setCleanupLastRunAt(resp.cleanup_last_run_at ?? "");
          setLBCountryRoutes("");
          setStreamsOnDemand(false);
          setMirrorLive(false);
          setMirrorBouquetIDs([]);
          setSSHUseDDNS(false);
          setSSHDDNSHost("");
          setLBInfo(null);
          setLBNodeName("");
          return;
        }

        const lbs = await apiGet<{ items: LBItem[] }>("/api/admin/settings/lb");
        const geoItems = await countryCatalogPromise;
        const bouquetResp = await apiGet<{ items: Array<{ id: number; name: string; content_type: string }> }>("/api/bouquets").catch(() => ({ items: [] }));
        if (!mounted) return;
        setGeoContinents(geoItems);
        setLiveBouquets(
          (bouquetResp.items ?? [])
            .filter((item) => String(item.content_type || "").toLowerCase() === "live" || String(item.content_type || "").toLowerCase() === "radio")
            .map((item) => ({ id: Number(item.id), name: String(item.name || item.id) }))
        );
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
        setLBCountryRoutes(found?.lb_country_routes ?? "");
        setStreamsOnDemand(Boolean(found?.streams_on_demand));
        setMirrorLive(Boolean(found?.mirror_live));
        setMirrorBouquetIDs(Array.isArray(found?.mirror_bouquet_ids) ? found!.mirror_bouquet_ids!.map((id) => Number(id)).filter((id) => id > 0) : []);
        setSSHUseDDNS(Boolean(found?.ssh_use_ddns));
        setSSHDDNSHost(String(found?.ssh_ddns_host ?? "").trim());
        setCleanupIntervalHours(Math.max(0, Number(found?.cleanup_interval_hours || 0)));
        setCleanupLastRunAt(found?.cleanup_last_run_at ?? "");
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : t("serverSettings.errors.load"));
      }
    }
    void load();
    return () => {
      mounted = false;
    };
  }, [isMain, serverID, t]);

  const title = useMemo(() => {
    if (isMain) return t("serverSettings.mainTitle");
    return lbInfo
      ? t("serverSettings.lbTitle", { name: lbInfo.name })
      : t("serverSettings.lbTitle", { name: serverID });
  }, [isMain, lbInfo, serverID, t]);

  const countryNameByCode = useMemo(() => {
    const out = new Map<string, string>();
    for (const cont of geoContinents) {
      for (const country of cont.countries || []) {
        const code = String(country.code || "").trim().toUpperCase();
        if (!code) continue;
        out.set(code, String(country.name || code));
      }
    }
    return out;
  }, [geoContinents]);

  const selectedRouteCountries = useMemo(
    () => Array.from(new Set(parseCountryCodes(lbCountryRoutes))).sort(),
    [lbCountryRoutes]
  );

  const filteredCatalogCountries = useMemo(() => {
    const all: GeoCountry[] = [];
    const seen = new Set<string>();
    for (const cont of geoContinents) {
      for (const country of cont.countries || []) {
        const code = String(country.code || "").trim().toUpperCase();
        if (!code || seen.has(code)) continue;
        seen.add(code);
        all.push({ code, name: String(country.name || code) });
      }
    }
    all.sort((a, b) => (a.name === b.name ? a.code.localeCompare(b.code) : a.name.localeCompare(b.name)));
    const q = routeCountrySearch.trim().toLowerCase();
    if (!q) return all;
    return all.filter((country) => country.code.toLowerCase().includes(q) || country.name.toLowerCase().includes(q));
  }, [geoContinents, routeCountrySearch]);

  const setRouteCountries = (codes: string[]) => {
    const normalized = Array.from(new Set(codes.map((code) => code.trim().toUpperCase()).filter((code) => code.length === 2))).sort();
    setLBCountryRoutes(normalized.join("\n"));
  };

  const toggleRouteCountry = (code: string, enabled: boolean) => {
    const current = new Set(selectedRouteCountries);
    if (enabled) current.add(code);
    else current.delete(code);
    setRouteCountries(Array.from(current));
  };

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
        lb_country_routes: isMain ? "" : lbCountryRoutes,
        streams_on_demand: isMain ? undefined : streamsOnDemand,
        mirror_live: isMain ? undefined : mirrorLive,
        mirror_bouquet_ids: isMain ? undefined : mirrorBouquetIDs,
        slots_total: slotsTotal,
        bandwidth_mbps: bandwidthMbps,
        ui_port: isMain ? uiPort : "",
        ui_whitelist: isMain ? uiWhitelist : "",
        cleanup_interval_hours: Math.max(0, Number(cleanupIntervalHours) || 0)
      });
      appendExecLog(t("serverSettings.logs.generatedCommand"));
      if (resp.command) {
        appendExecLog(`$ ${resp.command}`);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("serverSettings.errors.generateCommand"));
      appendExecLog(`ERROR: ${err instanceof Error ? err.message : t("serverSettings.errors.generateCommand")}`);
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
          ssh_use_ddns: isMain ? undefined : sshUseDDNS,
          ssh_ddns_host: isMain ? "" : sshDDNSHost.trim(),
          public_domain: publicDomain,
          enable_ssl: enableSSL,
          stream_http_port: streamHTTPPort,
          stream_https_port: streamHTTPSPort,
          stream_http_enabled: streamHTTPEnabled,
          stream_https_enabled: streamHTTPSEnabled,
          ffmpeg_debug_logs: isMain ? undefined : ffmpegDebugLogs,
          lb_country_routes: isMain ? "" : lbCountryRoutes,
          streams_on_demand: isMain ? undefined : streamsOnDemand,
          mirror_live: isMain ? undefined : mirrorLive,
          mirror_bouquet_ids: isMain ? undefined : mirrorBouquetIDs,
          slots_total: slotsTotal,
          bandwidth_mbps: bandwidthMbps,
          ui_port: isMain ? uiPort : "",
          ui_whitelist: isMain ? uiWhitelist : "",
          cleanup_interval_hours: Math.max(0, Number(cleanupIntervalHours) || 0)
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
      setError(err instanceof Error ? err.message : t("serverSettings.errors.apply"));
      appendExecLog(`ERROR: ${err instanceof Error ? err.message : t("serverSettings.errors.apply")}`);
    } finally {
      setBusyApply(false);
    }
  };

  const onSaveLBName = async () => {
    if (isMain) return;
    const next = lbNodeName.trim();
    if (!next) {
      setError(t("serverSettings.errors.lbNameRequired"));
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
      appendExecLog(t("serverSettings.logs.lbNameSaved"));
    } catch (err) {
      const message = err instanceof Error ? err.message : t("serverSettings.errors.saveLbName");
      setError(message);
      appendExecLog(`ERROR: ${message}`);
    } finally {
      setBusyRename(false);
    }
  };

  const onRunCleanup = async () => {
    try {
      setBusyCleanup(true);
      setError("");
      appendExecLog(`Start storage cleanup for ${serverID}`);
      const resp = await apiPost<{ status: string; server_id: string; freed_kb?: number; freed_mb?: number; docker_logs?: number; last_cleanup_at?: string; warning?: string }>(
        "/api/admin/settings/cleanup",
        { server_id: serverID }
      );
      const freedMB = Math.max(0, Number(resp.freed_mb || 0));
      const logs = Math.max(0, Number(resp.docker_logs || 0));
      appendExecLog(`Cleanup done for ${resp.server_id}: freed ${freedMB} MB, docker logs touched: ${logs}`);
      if (resp.warning) {
        appendExecLog(`WARN: ${resp.warning}`);
      }
      if (resp.last_cleanup_at) {
        setCleanupLastRunAt(resp.last_cleanup_at);
      } else {
        setCleanupLastRunAt(new Date().toISOString());
      }
    } catch (err) {
      const message = err instanceof Error ? err.message : t("serverSettings.errors.cleanup");
      setError(message);
      appendExecLog(`ERROR: ${message}`);
    } finally {
      setBusyCleanup(false);
    }
  };

  const onSaveCleanupSettings = async () => {
    const nextInterval = Math.max(0, Math.min(720, Number(cleanupIntervalHours) || 0));
    try {
      setBusyCleanupSave(true);
      setError("");
      appendExecLog(`Save cleanup interval for ${serverID}: ${nextInterval}h`);
      const resp = await apiPost<{ status: string; server_id: string; cleanup_interval_hours?: number }>(
        "/api/admin/settings/cleanup",
        {
          server_id: serverID,
          cleanup_interval_hours: nextInterval
        }
      );
      setCleanupIntervalHours(Math.max(0, Number(resp.cleanup_interval_hours ?? nextInterval)));
      appendExecLog(t("serverSettings.logs.cleanupSettingsSaved", { value: String(Math.max(0, Number(resp.cleanup_interval_hours ?? nextInterval))) }));
    } catch (err) {
      const message = err instanceof Error ? err.message : t("serverSettings.errors.saveCleanupSettings");
      setError(message);
      appendExecLog(`ERROR: ${message}`);
    } finally {
      setBusyCleanupSave(false);
    }
  };

  const onRunOrphanCleanupDryRun = async () => {
    try {
      setBusyOrphanDryRun(true);
      setError("");
      appendExecLog("Start orphan CLIENT cleanup dry-run on MAIN");
      const resp = await apiPost<{ status: string; action: string; logs?: string[] }>("/api/admin/settings/cleanup", {
        server_id: "main",
        orphan_clients_action: "dry_run"
      });
      appendExecLog(`Orphan cleanup ${resp.action} finished.`);
      appendResponseLogs(resp.logs);
    } catch (err) {
      const message = err instanceof Error ? err.message : t("serverSettings.errors.orphanCleanupDryRun");
      setError(message);
      appendExecLog(`ERROR: ${message}`);
    } finally {
      setBusyOrphanDryRun(false);
    }
  };

  const onRunOrphanCleanupApply = async () => {
    const confirmed = await showConfirmDialog(
      t("serverSettings.confirm.orphanCleanupApply"),
      t("serverSettings.orphanCleanupApply")
    );
    if (!confirmed) {
      appendExecLog("Orphan cleanup apply canceled by user.");
      return;
    }
    try {
      setBusyOrphanApply(true);
      setError("");
      appendExecLog("Start orphan CLIENT cleanup apply on MAIN");
      const resp = await apiPost<{ status: string; action: string; logs?: string[] }>("/api/admin/settings/cleanup", {
        server_id: "main",
        orphan_clients_action: "apply"
      });
      appendExecLog(`Orphan cleanup ${resp.action} finished.`);
      appendResponseLogs(resp.logs);
    } catch (err) {
      const message = err instanceof Error ? err.message : t("serverSettings.errors.orphanCleanupApply");
      setError(message);
      appendExecLog(`ERROR: ${message}`);
    } finally {
      setBusyOrphanApply(false);
    }
  };

  return (
    <>
      <PageHeader title={title} />
      {error ? <p className="error-text">{error}</p> : null}

      <section className="card">
        {!isMain && lbInfo ? (
          <p className="page-note">
            {t("serverSettings.status")}: {lbInfo.status} | {t("serverSettings.publicIp")}: {lbInfo.public_ip || "-"} | {t("serverSettings.sshPort")}: {lbInfo.ssh_port || 22} | {t("serverSettings.lastHeartbeat")}:{" "}
            {formatDateTimeUniversal(lbInfo.last_heartbeat_at)}
            {" | "}
            {t("serverSettings.sshTarget")}: {lbInfo.ssh_use_ddns && String(lbInfo.ssh_ddns_host || "").trim() ? String(lbInfo.ssh_ddns_host).trim() : lbInfo.public_ip || "-"}
            {!lbInfo.heartbeat_online ? ` | ${t("serverSettings.offlineReason")}: ${lbInfo.offline_reason || lbInfo.last_error || t("serverSettings.heartbeatTimeout")}` : ""}
          </p>
        ) : null}

        <div className="server-settings-sections">
          <div className="server-settings-section">
            <h3>{t("serverSettings.sections.identity")}</h3>
            <div className="inline-form">
              {!isMain ? (
                <label className="field">
                  <span>{t("serverSettings.lbName")}</span>
                  <span className="actions">
                    <input value={lbNodeName} onChange={(e) => setLBNodeName(e.target.value)} placeholder={t("serverSettings.lbNamePlaceholder")} />
                    <button className="btn btn-secondary" type="button" onClick={() => void onSaveLBName()} disabled={busyRename}>
                      {t("serverSettings.saveName")}
                    </button>
                  </span>
                </label>
              ) : null}
              {!isMain ? (
                <>
                  <label className="field">
                    <span>{t("serverSettings.sshUseDdns")}</span>
                    <span className="checkbox-row">
                      <input type="checkbox" checked={sshUseDDNS} onChange={(e) => setSSHUseDDNS(e.target.checked)} />
                      {t("serverSettings.enabled")}
                    </span>
                    <small className="muted-row">{t("serverSettings.sshUseDdnsHint")}</small>
                  </label>
                  <label className="field">
                    <span>{t("serverSettings.sshDdnsHost")}</span>
                    <input
                      value={sshDDNSHost}
                      onChange={(e) => setSSHDDNSHost(e.target.value)}
                      placeholder={t("serverSettings.sshDdnsHostPlaceholder")}
                      disabled={!sshUseDDNS}
                    />
                  </label>
                </>
              ) : null}
              <label className="field">
                <span>{t("serverSettings.dns")}</span>
                <input value={publicDomain} onChange={(e) => setPublicDomain(e.target.value)} placeholder={t("serverSettings.dnsPlaceholder")} />
              </label>
              <label className="field">
                <span>{t("serverSettings.ssl")}</span>
                <span className="checkbox-row">
                  <input type="checkbox" checked={enableSSL} onChange={(e) => setEnableSSL(e.target.checked)} />
                  {t("serverSettings.enabled")}
                </span>
              </label>
            </div>
          </div>

          <div className="server-settings-section">
            <h3>{t("serverSettings.sections.streaming")}</h3>
            <div className="inline-form">
              <label className="field">
                <span>{t("serverSettings.streamingHttpPort")}</span>
                <input value={streamHTTPPort} onChange={(e) => setStreamHTTPPort(e.target.value)} placeholder="80" style={{ width: 140 }} />
              </label>
              <label className="field">
                <span>{t("serverSettings.httpStreamEnabled")}</span>
                <span className="checkbox-row">
                  <input type="checkbox" checked={streamHTTPEnabled} onChange={(e) => setStreamHTTPEnabled(e.target.checked)} />
                  {t("serverSettings.enabled")}
                </span>
              </label>
              <label className="field">
                <span>{t("serverSettings.streamingHttpsPort")}</span>
                <input value={streamHTTPSPort} onChange={(e) => setStreamHTTPSPort(e.target.value)} placeholder="443" style={{ width: 140 }} />
              </label>
              <label className="field">
                <span>{t("serverSettings.httpsStreamEnabled")}</span>
                <span className="checkbox-row">
                  <input type="checkbox" checked={streamHTTPSEnabled} onChange={(e) => setStreamHTTPSEnabled(e.target.checked)} />
                  {t("serverSettings.enabled")}
                </span>
              </label>
              {!isMain ? (
                <label className="field">
                  <span>{t("serverSettings.verboseFfmpegLogs")}</span>
                  <span className="checkbox-row">
                    <input type="checkbox" checked={ffmpegDebugLogs} onChange={(e) => setFFmpegDebugLogs(e.target.checked)} />
                    {t("serverSettings.enableDebugLogs")}
                  </span>
                </label>
              ) : null}
            </div>
          </div>

          <div className="server-settings-section">
            <h3>{t("serverSettings.sections.network")}</h3>
            <div className="inline-form">
              <label className="field">
                <span>{t("serverSettings.bandwidthMbps")}</span>
                <input
                  type="number"
                  min={1}
                  value={bandwidthMbps}
                  onChange={(e) => setBandwidthMbps(Math.max(1, Number(e.target.value) || 1))}
                  style={{ width: 140 }}
                />
              </label>
              {isMain ? (
                <>
                  <label className="field">
                    <span>{t("serverSettings.uiAdminPort")}</span>
                    <input value={uiPort} onChange={(e) => setUIPort(e.target.value)} placeholder="8443" style={{ width: 120 }} />
                  </label>
                  <label className="field" style={{ minWidth: 320 }}>
                    <span>{t("serverSettings.uiWhitelist")}</span>
                    <input
                      value={uiWhitelist}
                      onChange={(e) => setUIWhitelist(e.target.value)}
                      placeholder={t("serverSettings.uiWhitelistPlaceholder")}
                    />
                  </label>
                </>
              ) : null}
            </div>
          </div>

          {!isMain ? (
            <div className="server-settings-section">
              <h3>{t("serverSettings.sections.routing")}</h3>
              <label className="field server-settings-country-field">
                <span>{t("serverSettings.lbCountryRoutes")}</span>
                <input
                  value={routeCountrySearch}
                  onChange={(e) => setRouteCountrySearch(e.target.value)}
                  placeholder={t("serverSettings.lbCountryRoutesSearchPlaceholder")}
                />
                <div className="server-settings-country-picker">
                  {filteredCatalogCountries.map((country) => {
                    const checked = selectedRouteCountries.includes(country.code);
                    return (
                      <label key={country.code} className="server-settings-country-option">
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={(e) => toggleRouteCountry(country.code, e.target.checked)}
                        />
                        <span>{country.name} ({country.code})</span>
                      </label>
                    );
                  })}
                  {filteredCatalogCountries.length <= 0 ? <p className="page-note">{t("serverSettings.noCountriesFound")}</p> : null}
                </div>
                <div className="inline-form">
                  <button
                    className="btn btn-secondary"
                    type="button"
                    onClick={() => setRouteCountries([...selectedRouteCountries, ...filteredCatalogCountries.map((country) => country.code)])}
                    disabled={filteredCatalogCountries.length <= 0}
                  >
                    {t("serverSettings.selectAllVisibleCountries")}
                  </button>
                  <button
                    className="btn btn-secondary"
                    type="button"
                    onClick={() => setRouteCountries(selectedRouteCountries.filter((code) => !filteredCatalogCountries.some((country) => country.code === code)))}
                    disabled={filteredCatalogCountries.length <= 0 || selectedRouteCountries.length <= 0}
                  >
                    {t("serverSettings.clearVisibleCountries")}
                  </button>
                  <button className="btn btn-secondary" type="button" onClick={() => setRouteCountries([])} disabled={selectedRouteCountries.length <= 0}>
                    {t("serverSettings.clearAllCountries")}
                  </button>
                </div>
                {selectedRouteCountries.length > 0 ? (
                  <div className="server-settings-selected-countries">
                    {selectedRouteCountries.map((code) => (
                      <button key={code} className="server-settings-country-chip" type="button" onClick={() => toggleRouteCountry(code, false)}>
                        {(countryNameByCode.get(code) || code)} ({code}) ×
                      </button>
                    ))}
                  </div>
                ) : null}
                <small className="muted-row">{t("serverSettings.lbCountryRoutesHint")}</small>
              </label>
              <label className="field" style={{ marginTop: 12 }}>
                <span>
                  <input type="checkbox" checked={streamsOnDemand} onChange={(e) => setStreamsOnDemand(e.target.checked)} />{" "}
                  {t("serverSettings.streamsOnDemand")}
                </span>
                <small className="muted-row">{t("serverSettings.streamsOnDemandHint")}</small>
              </label>
              <label className="field" style={{ marginTop: 12 }}>
                <span>
                  <input type="checkbox" checked={mirrorLive} onChange={(e) => setMirrorLive(e.target.checked)} />{" "}
                  {t("serverSettings.mirrorLive")}
                </span>
                <small className="muted-row">{t("serverSettings.mirrorLiveHint")}</small>
              </label>
              {mirrorLive ? (
                <div className="server-settings-country-picker" style={{ marginTop: 8 }}>
                  {liveBouquets.map((bouquet) => {
                    const checked = mirrorBouquetIDs.includes(bouquet.id);
                    return (
                      <label key={`mirror-bouquet-${bouquet.id}`} className="server-settings-country-option">
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={(e) => {
                            setMirrorBouquetIDs((prev) =>
                              e.target.checked ? Array.from(new Set([...prev, bouquet.id])) : prev.filter((id) => id !== bouquet.id)
                            );
                          }}
                        />
                        <span>{bouquet.name}</span>
                      </label>
                    );
                  })}
                  <small className="muted-row">{t("serverSettings.mirrorLiveBouquetsHint")}</small>
                </div>
              ) : null}
            </div>
          ) : null}

          <div className="server-settings-section">
            <h3>{t("serverSettings.sections.maintenance")}</h3>
            <div className="inline-form">
              <label className="field">
                <span>{t("serverSettings.cleanupIntervalHours")}</span>
                <input
                  type="number"
                  min={0}
                  max={720}
                  value={cleanupIntervalHours}
                  onChange={(e) => setCleanupIntervalHours(Math.max(0, Math.min(720, Number(e.target.value) || 0)))}
                  style={{ width: 160 }}
                />
              </label>
              <label className="field" style={{ minWidth: 260 }}>
                <span>{t("serverSettings.lastCleanupRun")}</span>
                <input value={cleanupLastRunAt ? formatDateTimeUniversal(cleanupLastRunAt) : t("serverSettings.cleanupDisabled")} readOnly />
              </label>
              <button className="btn btn-primary" type="button" onClick={() => void onSaveCleanupSettings()} disabled={busyCleanupSave || busyCleanup || busyApply}>
                {busyCleanupSave ? t("common.saving") : t("common.save")}
              </button>
              <button className="btn btn-secondary" type="button" onClick={() => void onRunCleanup()} disabled={busyCleanupSave || busyCleanup || busyApply}>
                {busyCleanup ? t("serverSettings.cleanupRunning") : t("serverSettings.cleanupNow")}
              </button>
              {isMain ? (
                <>
                  <button
                    className="btn btn-secondary"
                    type="button"
                    onClick={() => void onRunOrphanCleanupDryRun()}
                    disabled={busyCleanupSave || busyCleanup || busyApply || busyOrphanDryRun || busyOrphanApply}
                  >
                    {busyOrphanDryRun ? t("serverSettings.orphanCleanupDryRunRunning") : t("serverSettings.orphanCleanupDryRun")}
                  </button>
                  <button
                    className="btn btn-secondary"
                    type="button"
                    onClick={() => void onRunOrphanCleanupApply()}
                    disabled={busyCleanupSave || busyCleanup || busyApply || busyOrphanDryRun || busyOrphanApply}
                  >
                    {busyOrphanApply ? t("serverSettings.orphanCleanupApplyRunning") : t("serverSettings.orphanCleanupApply")}
                  </button>
                </>
              ) : null}
            </div>
            <p className="page-note">{t("serverSettings.cleanupIntervalHint")}</p>
            {isMain ? <p className="page-note">{t("serverSettings.orphanCleanupHint")}</p> : null}
          </div>

          <div className="server-settings-section">
            <h3>{t("serverSettings.apply")}</h3>
            <div className="inline-form">
              <button className="btn btn-primary" type="button" onClick={() => void onApply()} disabled={busyApply}>
                {isMain ? t("serverSettings.applyMainContainer") : t("serverSettings.applyViaSsh")}
              </button>
              {isMain ? (
                <button className="btn btn-secondary" type="button" onClick={() => void onGenerateCommand()} disabled={busyApply}>
                  {t("serverSettings.generateManualCommand")}
                </button>
              ) : null}
            </div>
          </div>
        </div>

      </section>
      <section className="card">
        <div className="page-header" style={{ marginBottom: 8 }}>
          <h2 style={{ margin: 0, fontSize: 18 }}>{t("serverSettings.executionConsole")}</h2>
          <button className="btn btn-secondary" type="button" onClick={() => setExecLogs([])}>
            {t("serverSettings.clear")}
          </button>
        </div>
        <textarea className="log-view" readOnly value={execLogs.join("\n")} />
      </section>
      {dialogElement}
    </>
  );
}

