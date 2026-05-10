import { FormEvent, useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import GatewaySecurityPage from "./GatewaySecurityPage";
import MigrationsPage from "./MigrationsPage";
import RevocationsPage from "./RevocationsPage";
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
  absolute_timeout_min: number;
  kickout_block_sec: number;
};

export default function SecurityPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [activeTab, setActiveTab] = useState<"gateway" | "migrations" | "revocations" | "user_find" | "user_timeout">("gateway");
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<UserFindResponse | null>(null);
  const [userTimeoutBusy, setUserTimeoutBusy] = useState(false);
  const [userTimeoutError, setUserTimeoutError] = useState("");
  const [userTimeoutSavedAt, setUserTimeoutSavedAt] = useState("");
  const [idleTimeoutSec, setIdleTimeoutSec] = useState(15);
  const [absoluteTimeoutMin, setAbsoluteTimeoutMin] = useState(240);
  const [kickoutBlockSec, setKickoutBlockSec] = useState(60);

  const loadUserTimeoutSettings = async () => {
    try {
      setUserTimeoutBusy(true);
      setUserTimeoutError("");
      const resp = await apiGet<UserTimeoutSettings>("/api/admin/security/user-timeout");
      setIdleTimeoutSec(Number(resp.idle_timeout_sec || 15));
      setAbsoluteTimeoutMin(Number(resp.absolute_timeout_min || 240));
      setKickoutBlockSec(Number(resp.kickout_block_sec || 60));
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

  useEffect(() => {
    void loadUserTimeoutSettings();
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
      </FilterBar>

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
    </>
  );
}
