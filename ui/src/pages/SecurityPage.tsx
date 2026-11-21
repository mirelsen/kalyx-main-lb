import { FormEvent, useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import GatewaySecurityPage from "./GatewaySecurityPage";
import MigrationsPage from "./MigrationsPage";
import RevocationsPage from "./RevocationsPage";
import { TelegramSecurityPanel } from "../components/AccountTelegramCard";
import { apiGet, apiPost } from "../lib/api";
import { useI18n } from "../i18n";

type FoundLine = {
  id: number;
  owner_reseller_id: number;
  owner_username?: string;
  username: string;
  status: string;
  expires_at?: string;
  max_connections: number;
  first_ip?: string;
  last_ip?: string;
  first_country?: string;
  first_city?: string;
  first_isp?: string;
  first_user_agent?: string;
  first_asn?: number;
  playlist_lock_mode?: string;
  isp_lock_enabled?: boolean;
  asn_lock_enabled?: boolean;
  ua_lock_enabled?: boolean;
  ua_lock_rebind_pending?: boolean;
  last_login_at?: string;
  last_channel?: string;
  last_user_agent?: string;
  last_served_by?: string;
  notes?: string;
};

type UserFindResponse = {
  matched_by: string;
  line: FoundLine;
  password: string;
  password_match?: {
    checked?: boolean;
    value?: boolean;
  };
  extracted?: {
    line_id?: number;
    username?: string;
    password?: string;
    playlist_key?: string;
    jwt_found?: boolean;
  };
};

type UserTimeoutSettings = {
  idle_timeout_sec: number;
  vod_presence_grace_sec: number;
  absolute_timeout_min: number;
  kickout_block_sec: number;
};

type SSLCertTimerSettings = {
  enabled: boolean;
  interval_days: number;
  include_lbs: boolean;
  auto_interval_from_expiry?: boolean;
  renew_before_days?: number;
  effective_interval_days?: number;
  nearest_expiry_at?: string;
  last_expiry_check_at?: string;
  cert_expiries?: Array<{
    scope: string;
    host: string;
    expires_at: string;
    days_left: number;
    error?: string;
  }>;
  last_run_at?: string;
  last_status?: string;
  last_duration_sec?: number;
  logs?: string[];
};

export default function SecurityPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [activeTab, setActiveTab] = useState<"gateway" | "migrations" | "revocations" | "user_find" | "user_timeout" | "ssl_cert_timer" | "telegram">("gateway");
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<UserFindResponse | null>(null);
  const [userTimeoutBusy, setUserTimeoutBusy] = useState(false);
  const [userTimeoutError, setUserTimeoutError] = useState("");
  const [userTimeoutSavedAt, setUserTimeoutSavedAt] = useState("");
  const [idleTimeoutSec, setIdleTimeoutSec] = useState(15);
  const [vodPresenceGraceSec, setVodPresenceGraceSec] = useState(180);
  const [absoluteTimeoutMin, setAbsoluteTimeoutMin] = useState(240);
  const [kickoutBlockSec, setKickoutBlockSec] = useState(2);
  const [sslTimerBusy, setSSlTimerBusy] = useState(false);
  const [sslTimerError, setSSlTimerError] = useState("");
  const [sslTimerSavedAt, setSSlTimerSavedAt] = useState("");
  const [sslTimerEnabled, setSSlTimerEnabled] = useState(false);
  const [sslTimerIntervalDays, setSSlTimerIntervalDays] = useState(80);
  const [sslTimerAutoFromExpiry, setSSlTimerAutoFromExpiry] = useState(true);
  const [sslTimerRenewBeforeDays, setSSlTimerRenewBeforeDays] = useState(20);
  const [sslTimerEffectiveIntervalDays, setSSlTimerEffectiveIntervalDays] = useState(80);
  const [sslTimerNearestExpiryAt, setSSlTimerNearestExpiryAt] = useState("");
  const [sslTimerLastExpiryCheckAt, setSSlTimerLastExpiryCheckAt] = useState("");
  const [sslTimerIncludeLBs, setSSlTimerIncludeLBs] = useState(true);
  const [sslTimerCertExpiries, setSSlTimerCertExpiries] = useState<Array<{ scope: string; host: string; expires_at: string; days_left: number; error?: string }>>([]);
  const [sslTimerLastRunAt, setSSlTimerLastRunAt] = useState("");
  const [sslTimerLastStatus, setSSlTimerLastStatus] = useState("");
  const [sslTimerLastDurationSec, setSSlTimerLastDurationSec] = useState(0);
  const [sslTimerLogs, setSSlTimerLogs] = useState<string[]>([]);

  const loadUserTimeoutSettings = async () => {
    try {
      setUserTimeoutBusy(true);
      setUserTimeoutError("");
      const resp = await apiGet<UserTimeoutSettings>("/api/admin/security/user-timeout");
      setIdleTimeoutSec(Number(resp.idle_timeout_sec || 15));
      setVodPresenceGraceSec(Number(resp.vod_presence_grace_sec || 180));
      setAbsoluteTimeoutMin(Number(resp.absolute_timeout_min || 240));
      setKickoutBlockSec(Number(resp.kickout_block_sec || 2));
    } catch (err) {
      setUserTimeoutError(err instanceof Error ? err.message : t("security.userTimeout.errors.load"));
    } finally {
      setUserTimeoutBusy(false);
    }
  };

  const onSaveUserTimeout = async () => {
    try {
      setUserTimeoutBusy(true);
      setUserTimeoutError("");
      await apiPost("/api/admin/security/user-timeout", {
        idle_timeout_sec: Math.max(5, Math.floor(Number(idleTimeoutSec) || 15)),
        vod_presence_grace_sec: Math.max(30, Math.floor(Number(vodPresenceGraceSec) || 180)),
        absolute_timeout_min: Math.max(1, Math.floor(Number(absoluteTimeoutMin) || 240)),
        kickout_block_sec: Math.max(0, Math.floor(Number(kickoutBlockSec) || 0))
      });
      setUserTimeoutSavedAt(new Date().toISOString());
      await loadUserTimeoutSettings();
    } catch (err) {
      setUserTimeoutError(err instanceof Error ? err.message : t("security.userTimeout.errors.save"));
    } finally {
      setUserTimeoutBusy(false);
    }
  };

  const applySSLCertTimerState = (resp: SSLCertTimerSettings) => {
    setSSlTimerEnabled(Boolean(resp.enabled));
    setSSlTimerIntervalDays(Math.max(1, Math.min(365, Number(resp.interval_days || 80))));
    setSSlTimerAutoFromExpiry(Boolean(resp.auto_interval_from_expiry ?? true));
    setSSlTimerRenewBeforeDays(Math.max(1, Math.min(60, Number(resp.renew_before_days || 20))));
    setSSlTimerEffectiveIntervalDays(Math.max(1, Math.min(365, Number(resp.effective_interval_days || resp.interval_days || 80))));
    setSSlTimerNearestExpiryAt(String(resp.nearest_expiry_at || ""));
    setSSlTimerLastExpiryCheckAt(String(resp.last_expiry_check_at || ""));
    setSSlTimerIncludeLBs(Boolean(resp.include_lbs));
    setSSlTimerCertExpiries(Array.isArray(resp.cert_expiries) ? resp.cert_expiries.map((item) => ({
      scope: String(item.scope || ""),
      host: String(item.host || ""),
      expires_at: String(item.expires_at || ""),
      days_left: Number(item.days_left || 0),
      error: String(item.error || "")
    })) : []);
    setSSlTimerLastRunAt(String(resp.last_run_at || ""));
    setSSlTimerLastStatus(String(resp.last_status || ""));
    setSSlTimerLastDurationSec(Math.max(0, Number(resp.last_duration_sec || 0)));
    setSSlTimerLogs(Array.isArray(resp.logs) ? resp.logs.map((line) => String(line || "")) : []);
  };

  const loadSSLCertTimerSettings = async () => {
    try {
      setSSlTimerBusy(true);
      setSSlTimerError("");
      const resp = await apiGet<SSLCertTimerSettings>("/api/admin/security/ssl-cert-timer");
      applySSLCertTimerState(resp);
    } catch (err) {
      setSSlTimerError(err instanceof Error ? err.message : t("security.sslCertTimer.errors.load"));
    } finally {
      setSSlTimerBusy(false);
    }
  };

  const onSaveSSLCertTimerSettings = async () => {
    try {
      setSSlTimerBusy(true);
      setSSlTimerError("");
      const resp = await apiPost<SSLCertTimerSettings>("/api/admin/security/ssl-cert-timer", {
        enabled: sslTimerEnabled,
        interval_days: Math.max(1, Math.min(365, Math.floor(Number(sslTimerIntervalDays) || 80))),
        include_lbs: sslTimerIncludeLBs,
        auto_interval_from_expiry: sslTimerAutoFromExpiry,
        renew_before_days: Math.max(1, Math.min(60, Math.floor(Number(sslTimerRenewBeforeDays) || 20)))
      });
      applySSLCertTimerState(resp);
      setSSlTimerSavedAt(new Date().toISOString());
    } catch (err) {
      setSSlTimerError(err instanceof Error ? err.message : t("security.sslCertTimer.errors.save"));
    } finally {
      setSSlTimerBusy(false);
    }
  };

  const onRunSSLCertTimerNow = async () => {
    try {
      setSSlTimerBusy(true);
      setSSlTimerError("");
      // Async start: API returns immediately so UI stays alive while MAIN recreates nginx.
      const resp = await apiPost<SSLCertTimerSettings & { started?: boolean; already_running?: boolean }>(
        "/api/admin/security/ssl-cert-timer/run",
        {}
      );
      applySSLCertTimerState(resp);
      if (resp.already_running) {
        setSSlTimerError(t("security.sslCertTimer.errors.alreadyRunning"));
      }
      // Poll logs until status leaves "running".
      for (let i = 0; i < 180; i += 1) {
        await new Promise((resolve) => window.setTimeout(resolve, 2000));
        const latest = await apiGet<SSLCertTimerSettings>("/api/admin/security/ssl-cert-timer");
        applySSLCertTimerState(latest);
        const status = String(latest.last_status || "").toLowerCase();
        if (status && status !== "running") {
          break;
        }
      }
    } catch (err) {
      setSSlTimerError(err instanceof Error ? err.message : t("security.sslCertTimer.errors.run"));
      try {
        await loadSSLCertTimerSettings();
      } catch {
        // ignore secondary load errors
      }
    } finally {
      setSSlTimerBusy(false);
    }
  };

  const onClearSSLCertTimerLogs = async () => {
    try {
      setSSlTimerBusy(true);
      setSSlTimerError("");
      const resp = await apiPost<SSLCertTimerSettings>("/api/admin/security/ssl-cert-timer/clear-logs", {});
      applySSLCertTimerState(resp);
    } catch (err) {
      setSSlTimerError(err instanceof Error ? err.message : t("security.sslCertTimer.errors.clearLogs"));
    } finally {
      setSSlTimerBusy(false);
    }
  };

  const onRefreshSSLCertExpiries = async () => {
    try {
      setSSlTimerBusy(true);
      setSSlTimerError("");
      const resp = await apiPost<SSLCertTimerSettings>("/api/admin/security/ssl-cert-timer/refresh", {});
      applySSLCertTimerState(resp);
    } catch (err) {
      setSSlTimerError(err instanceof Error ? err.message : t("security.sslCertTimer.errors.refresh"));
    } finally {
      setSSlTimerBusy(false);
    }
  };

  useEffect(() => {
    void loadUserTimeoutSettings();
    void loadSSLCertTimerSettings();
  }, []);

  const onUserFind = async (e: FormEvent) => {
    e.preventDefault();
    const input = String(query || "").trim();
    if (!input) {
      setError(t("security.errors.emptyQuery"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<UserFindResponse>("/api/admin/security/user-find", { query: input });
      setResult(resp);
    } catch (err) {
      setResult(null);
      setError(err instanceof Error ? err.message : t("security.errors.searchFailed"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title={t("security.title")} />
      <FilterBar>
        <button className={`btn ${activeTab === "gateway" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("gateway")}>
          {t("security.tabs.gateway")}
        </button>
        <button className={`btn ${activeTab === "migrations" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("migrations")}>
          {t("security.tabs.migrations")}
        </button>
        <button className={`btn ${activeTab === "revocations" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("revocations")}>
          {t("security.tabs.revocations")}
        </button>
        <button className={`btn ${activeTab === "user_find" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("user_find")}>
          {t("security.tabs.userFind")}
        </button>
        <button className={`btn ${activeTab === "user_timeout" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("user_timeout")}>
          {t("security.tabs.userTimeout")}
        </button>
        <button className={`btn ${activeTab === "ssl_cert_timer" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("ssl_cert_timer")}>
          {t("security.tabs.sslCertTimer")}
        </button>
        <button className={`btn ${activeTab === "telegram" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("telegram")}>
          {t("security.tabs.telegram")}
        </button>
      </FilterBar>

      {activeTab === "telegram" ? <TelegramSecurityPanel /> : null}

      {activeTab === "gateway" ? <GatewaySecurityPage embedded /> : null}

      {activeTab === "migrations" ? <MigrationsPage embedded /> : null}

      {activeTab === "revocations" ? <RevocationsPage embedded /> : null}

      {activeTab === "user_find" ? (
        <section className="card">
          <h2>{t("security.userFind.title")}</h2>
          <form className="inline-form" onSubmit={onUserFind}>
            <label className="field" style={{ minWidth: 520, flex: 1 }}>
              <span>{t("security.userFind.inputLabel")}</span>
              <textarea
                rows={4}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={t("security.userFind.placeholder")}
              />
            </label>
            <div className="actions" style={{ alignSelf: "end" }}>
              <button className="btn btn-primary" type="submit" disabled={busy}>
                {busy ? t("security.userFind.searching") : t("security.userFind.findUser")}
              </button>
            </div>
          </form>
          {error ? <p className="error-text">{error}</p> : null}
          {result ? (
            <>
              <div className="actions" style={{ marginTop: 8 }}>
                <button className="btn btn-primary" type="button" onClick={() => navigate(`/lines/${result.line.id}/edit`)}>
                  {t("security.userFind.openEditUser")}
                </button>
              </div>
              <div className="table-wrap" style={{ marginTop: 12 }}>
                <table className="table">
                  <tbody>
                    <tr><th>{t("security.userFind.fields.matchedBy")}</th><td>{result.matched_by || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.username")}</th><td>{result.line?.username || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.password")}</th><td>{result.password || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.owner")}</th><td>{result.line?.owner_username || `#${result.line?.owner_reseller_id || "-"}`}</td></tr>
                    <tr><th>{t("security.userFind.fields.status")}</th><td>{result.line?.status || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.expires")}</th><td>{result.line?.expires_at || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.maxConnections")}</th><td>{result.line?.max_connections ?? "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.playlistLock")}</th><td>{result.line?.playlist_lock_mode || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.ispLock")}</th><td>{result.line?.isp_lock_enabled ? t("security.userFind.values.locked") : t("security.userFind.values.notLocked")}</td></tr>
                    <tr><th>{t("security.userFind.fields.asnLock")}</th><td>{result.line?.asn_lock_enabled ? t("security.userFind.values.locked") : t("security.userFind.values.notLocked")}</td></tr>
                    <tr><th>{t("security.userFind.fields.uaLock")}</th><td>{result.line?.ua_lock_enabled ? (result.line?.ua_lock_rebind_pending ? t("security.userFind.values.temporaryUnlock") : t("security.userFind.values.locked")) : t("security.userFind.values.notLocked")}</td></tr>
                    <tr><th>{t("security.userFind.fields.firstIsp")}</th><td>{result.line?.first_isp || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.firstUa")}</th><td>{result.line?.first_user_agent || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.firstIp")}</th><td>{result.line?.first_ip || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.lastIp")}</th><td>{result.line?.last_ip || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.countryCity")}</th><td>{`${result.line?.first_country || "-"} / ${result.line?.first_city || "-"}`}</td></tr>
                    <tr><th>{t("security.userFind.fields.lastLogin")}</th><td>{result.line?.last_login_at || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.lastChannel")}</th><td>{result.line?.last_channel || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.lastUserAgent")}</th><td>{result.line?.last_user_agent || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.lastServedBy")}</th><td>{result.line?.last_served_by || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.notes")}</th><td>{result.line?.notes || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.extractedUsername")}</th><td>{result.extracted?.username || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.extractedPlaylistKey")}</th><td>{result.extracted?.playlist_key || "-"}</td></tr>
                    <tr><th>{t("security.userFind.fields.jwtDetected")}</th><td>{result.extracted?.jwt_found ? t("security.userFind.values.yes") : t("security.userFind.values.no")}</td></tr>
                    <tr><th>{t("security.userFind.fields.passwordMatch")}</th><td>{result.password_match?.checked ? (result.password_match?.value ? t("security.userFind.values.yes") : t("security.userFind.values.no")) : "-"}</td></tr>
                  </tbody>
                </table>
              </div>
            </>
          ) : null}
        </section>
      ) : null}

      {activeTab === "user_timeout" ? (
        <section className="card">
          <h2>{t("security.userTimeout.title")}</h2>
          <p className="page-note">{t("security.userTimeout.hint")}</p>
          <div className="inline-form">
            <label className="field">
              <span>{t("security.userTimeout.fields.idleTimeoutSec")}</span>
              <input
                type="number"
                min={5}
                max={86400}
                value={idleTimeoutSec}
                onChange={(e) => setIdleTimeoutSec(Math.max(5, Math.min(86400, Number(e.target.value) || 5)))}
              />
            </label>
            <label className="field">
              <span>{t("security.userTimeout.fields.absoluteTimeoutMin")}</span>
              <input
                type="number"
                min={1}
                max={10080}
                value={absoluteTimeoutMin}
                onChange={(e) => setAbsoluteTimeoutMin(Math.max(1, Math.min(10080, Number(e.target.value) || 1)))}
              />
            </label>
            <label className="field">
              <span>{t("security.userTimeout.fields.vodPresenceGraceSec")}</span>
              <input
                type="number"
                min={30}
                max={86400}
                value={vodPresenceGraceSec}
                onChange={(e) => setVodPresenceGraceSec(Math.max(30, Math.min(86400, Number(e.target.value) || 30)))}
              />
            </label>
            <label className="field">
              <span>{t("security.userTimeout.fields.kickoutBlockSec")}</span>
              <input
                type="number"
                min={0}
                max={86400}
                value={kickoutBlockSec}
                onChange={(e) => setKickoutBlockSec(Math.max(0, Math.min(86400, Number(e.target.value) || 0)))}
              />
            </label>
          </div>
          <div className="actions">
            <button className="btn btn-secondary" type="button" onClick={() => void loadUserTimeoutSettings()} disabled={userTimeoutBusy}>
              {t("common.refresh")}
            </button>
            <button className="btn btn-primary" type="button" onClick={() => void onSaveUserTimeout()} disabled={userTimeoutBusy}>
              {userTimeoutBusy ? t("common.saving") : t("common.save")}
            </button>
            {userTimeoutSavedAt ? <span className="page-note">{t("security.userTimeout.savedAt", { value: userTimeoutSavedAt })}</span> : null}
          </div>
          {userTimeoutError ? <p className="error-text">{userTimeoutError}</p> : null}
        </section>
      ) : null}

      {activeTab === "ssl_cert_timer" ? (
        <section className="card">
          <h2>{t("security.sslCertTimer.title")}</h2>
          <p className="page-note">{t("security.sslCertTimer.hint")}</p>
          <div className="inline-form">
            <label className="field">
              <span>{t("security.sslCertTimer.fields.enabled")}</span>
              <label className="checkbox-row">
                <input
                  type="checkbox"
                  checked={sslTimerEnabled}
                  onChange={(e) => setSSlTimerEnabled(e.target.checked)}
                />
                <span>{sslTimerEnabled ? t("common.enabled") : t("common.disabled")}</span>
              </label>
            </label>
            <label className="field">
              <span>{t("security.sslCertTimer.fields.intervalDays")}</span>
              <input
                type="number"
                min={1}
                max={365}
                value={sslTimerIntervalDays}
                onChange={(e) => setSSlTimerIntervalDays(Math.max(1, Math.min(365, Number(e.target.value) || 1)))}
              />
            </label>
            <label className="field">
              <span>{t("security.sslCertTimer.fields.autoFromExpiry")}</span>
              <label className="checkbox-row">
                <input
                  type="checkbox"
                  checked={sslTimerAutoFromExpiry}
                  onChange={(e) => setSSlTimerAutoFromExpiry(e.target.checked)}
                />
                <span>{sslTimerAutoFromExpiry ? t("common.yes") : t("common.no")}</span>
              </label>
            </label>
            <label className="field">
              <span>{t("security.sslCertTimer.fields.renewBeforeDays")}</span>
              <input
                type="number"
                min={1}
                max={60}
                value={sslTimerRenewBeforeDays}
                onChange={(e) => setSSlTimerRenewBeforeDays(Math.max(1, Math.min(60, Number(e.target.value) || 1)))}
              />
            </label>
            <label className="field">
              <span>{t("security.sslCertTimer.fields.includeLBs")}</span>
              <label className="checkbox-row">
                <input
                  type="checkbox"
                  checked={sslTimerIncludeLBs}
                  onChange={(e) => setSSlTimerIncludeLBs(e.target.checked)}
                />
                <span>{sslTimerIncludeLBs ? t("common.yes") : t("common.no")}</span>
              </label>
            </label>
          </div>
          <div className="inline-form">
            <label className="field">
              <span>{t("security.sslCertTimer.fields.lastRunAt")}</span>
              <input value={sslTimerLastRunAt || "-"} readOnly />
            </label>
            <label className="field">
              <span>{t("security.sslCertTimer.fields.nearestExpiryAt")}</span>
              <input value={sslTimerNearestExpiryAt || "-"} readOnly />
            </label>
            <label className="field">
              <span>{t("security.sslCertTimer.fields.effectiveIntervalDays")}</span>
              <input value={String(Math.max(1, Math.min(365, Number(sslTimerEffectiveIntervalDays) || 80)))} readOnly />
            </label>
            <label className="field">
              <span>{t("security.sslCertTimer.fields.lastExpiryCheckAt")}</span>
              <input value={sslTimerLastExpiryCheckAt || "-"} readOnly />
            </label>
            <label className="field">
              <span>{t("security.sslCertTimer.fields.lastStatus")}</span>
              <input value={sslTimerLastStatus || "-"} readOnly />
            </label>
            <label className="field">
              <span>{t("security.sslCertTimer.fields.lastDurationSec")}</span>
              <input value={String(Math.max(0, Math.floor(Number(sslTimerLastDurationSec) || 0)))} readOnly />
            </label>
          </div>
          <div className="actions">
            <button className="btn btn-secondary" type="button" onClick={() => void loadSSLCertTimerSettings()} disabled={sslTimerBusy}>
              {t("common.refresh")}
            </button>
            <button className="btn btn-secondary" type="button" onClick={() => void onRefreshSSLCertExpiries()} disabled={sslTimerBusy}>
              {t("security.sslCertTimer.refreshNow")}
            </button>
            <button className="btn btn-secondary" type="button" onClick={() => void onRunSSLCertTimerNow()} disabled={sslTimerBusy}>
              {sslTimerBusy ? t("security.sslCertTimer.running") : t("security.sslCertTimer.runNow")}
            </button>
            <button className="btn btn-primary" type="button" onClick={() => void onSaveSSLCertTimerSettings()} disabled={sslTimerBusy}>
              {sslTimerBusy ? t("common.saving") : t("common.save")}
            </button>
            {sslTimerSavedAt ? <span className="page-note">{t("security.sslCertTimer.savedAt", { value: sslTimerSavedAt })}</span> : null}
          </div>
          {sslTimerError ? <p className="error-text">{sslTimerError}</p> : null}
          <label className="field" style={{ marginTop: 10 }}>
            <span>{t("security.sslCertTimer.expiryTableTitle")}</span>
            <div className="table-wrap" style={{ maxHeight: 240 }}>
              <table className="table">
                <thead>
                  <tr>
                    <th>{t("security.sslCertTimer.columns.scope")}</th>
                    <th>{t("security.sslCertTimer.columns.host")}</th>
                    <th>{t("security.sslCertTimer.columns.expiresAt")}</th>
                    <th>{t("security.sslCertTimer.columns.daysLeft")}</th>
                    <th>{t("security.sslCertTimer.columns.error")}</th>
                  </tr>
                </thead>
                <tbody>
                  {sslTimerCertExpiries.map((item) => (
                    <tr key={`${item.scope}:${item.host}:${item.expires_at}:${item.error || ""}`}>
                      <td>{item.scope || "-"}</td>
                      <td>{item.host || "-"}</td>
                      <td>{item.expires_at || "-"}</td>
                      <td>{item.expires_at ? (Number.isFinite(item.days_left) ? item.days_left : "-") : "-"}</td>
                      <td>{item.error || "-"}</td>
                    </tr>
                  ))}
                  {sslTimerCertExpiries.length <= 0 ? (
                    <tr><td colSpan={5} className="muted-row">{t("security.sslCertTimer.emptyCerts")}</td></tr>
                  ) : null}
                </tbody>
              </table>
            </div>
          </label>
          <label className="field" style={{ marginTop: 10 }}>
            <span>{t("security.sslCertTimer.logs")}</span>
            <textarea className="log-view" readOnly value={sslTimerLogs.join("\n")} />
            <div className="actions" style={{ marginTop: 8 }}>
              <button className="btn btn-secondary" type="button" onClick={() => void onClearSSLCertTimerLogs()} disabled={sslTimerBusy || sslTimerLogs.length <= 0}>
                {t("security.sslCertTimer.clearLogs")}
              </button>
            </div>
          </label>
        </section>
      ) : null}
    </>
  );
}
