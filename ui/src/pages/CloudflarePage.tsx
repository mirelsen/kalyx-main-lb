import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { useI18n } from "../i18n";
import { apiDelete, apiGet, apiPatch, apiPost, apiPut } from "../lib/api";

type CFCheck = { name: string; ok: boolean; status: number; detail?: string };
type CFRemoteAccount = { id: string; name: string };
type CFPermissions = { verified?: boolean; checked_at?: string; accounts?: CFRemoteAccount[]; checks?: CFCheck[] };
type CFAccount = {
  id: number;
  name: string;
  token_hint: string;
  cf_account_id: string;
  cf_account_name: string;
  permissions?: CFPermissions;
  status: string;
  last_verified_at?: string;
  last_error: string;
  zone_count: number;
};
type CFZone = {
  id: number;
  account_id: number;
  cf_zone_id: string;
  name: string;
  status: string;
  paused: boolean;
  zone_type: string;
  plan_name: string;
  plan_legacy_id: string;
  nameservers?: string[] | null;
  last_synced_at?: string;
};
type CFSettings = {
  enabled: boolean;
  sync_interval_minutes: number;
  last_sync_at?: string;
  last_sync_status: string;
  last_sync_error: string;
};
type CFAudit = { id: number; action: string; target_type: string; target_id: string; ip: string; created_at: string };
type Tab = "overview" | "accounts" | "zones" | "audit";

function stamp(value: string | undefined, empty: string) {
  if (!value) return empty;
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) return value;
  return parsed.toLocaleString();
}

function detailText(detail: string, t: (key: string) => string) {
  if (detail === "saved locally; module is off") return t("cf.detail.savedOff");
  if (detail === "token saved; cloudflare sync is busy") return t("cf.detail.busy");
  return detail;
}

export default function CloudflarePage() {
  const { t } = useI18n();
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const [tab, setTab] = useState<Tab>("overview");
  const [settings, setSettings] = useState<CFSettings | null>(null);
  const [enabled, setEnabled] = useState(false);
  const [intervalMinutes, setIntervalMinutes] = useState(15);
  const [accounts, setAccounts] = useState<CFAccount[]>([]);
  const [zones, setZones] = useState<CFZone[]>([]);
  const [audit, setAudit] = useState<CFAudit[]>([]);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [accountName, setAccountName] = useState("");
  const [accountToken, setAccountToken] = useState("");
  const [replaceTokens, setReplaceTokens] = useState<Record<number, string>>({});
  const [zoneAccountID, setZoneAccountID] = useState("");
  const [zoneName, setZoneName] = useState("");
  const [zoneType, setZoneType] = useState("full");
  const [zoneRemoteAccount, setZoneRemoteAccount] = useState("");

  async function load() {
    const [nextSettings, nextAccounts, nextZones, nextAudit] = await Promise.all([
      apiGet<CFSettings>("/api/admin/cloudflare/settings"),
      apiGet<{ items: CFAccount[] }>("/api/admin/cloudflare/accounts"),
      apiGet<{ items: CFZone[] }>("/api/admin/cloudflare/zones"),
      apiGet<{ items: CFAudit[] }>("/api/admin/cloudflare/audit")
    ]);
    setSettings(nextSettings);
    setEnabled(Boolean(nextSettings.enabled));
    setIntervalMinutes(nextSettings.sync_interval_minutes || 15);
    setAccounts(nextAccounts.items ?? []);
    setZones(nextZones.items ?? []);
    setAudit(nextAudit.items ?? []);
  }

  useEffect(() => {
    void load().catch((err) => setError(err instanceof Error ? err.message : t("cf.errors.load")));
  }, [t]);

  const pending = zones.filter((zone) => zone.status === "pending");
  const missing = zones.filter((zone) => zone.status === "missing_remote");
  const selectedAccount = accounts.find((account) => String(account.id) === zoneAccountID);
  const remoteAccounts = selectedAccount?.permissions?.accounts ?? [];
  const knownRemote = selectedAccount?.cf_account_id || (remoteAccounts.length === 1 ? remoteAccounts[0].id : "");
  const needsManualAccount = Boolean(selectedAccount) && !knownRemote;
  const moduleOn = settings?.enabled === true;

  async function onSaveSettings() {
    try {
      setBusy(true);
      setError("");
      const saved = await apiPut<CFSettings>("/api/admin/cloudflare/settings", {
        enabled,
        sync_interval_minutes: intervalMinutes
      });
      setSettings(saved);
      setNotice(t("cf.saved"));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("cf.errors.save"));
    } finally {
      setBusy(false);
    }
  }

  async function onSync() {
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/cloudflare/sync", {});
      await load();
      setNotice(t("cf.synced"));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("cf.errors.sync"));
    } finally {
      setBusy(false);
    }
  }

  async function onCreateAccount() {
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ detail?: string }>("/api/admin/cloudflare/accounts", {
        name: accountName.trim(),
        token: accountToken
      });
      setAccountName("");
      setAccountToken("");
      await load();
      setNotice(resp.detail ? detailText(resp.detail, t) : t("cf.account.added"));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("cf.errors.account"));
    } finally {
      setBusy(false);
    }
  }

  async function onReplaceToken(account: CFAccount) {
    const token = replaceTokens[account.id] ?? "";
    if (!token.trim()) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiPatch<{ detail?: string }>(`/api/admin/cloudflare/accounts/${account.id}`, { token });
      setReplaceTokens((current) => ({ ...current, [account.id]: "" }));
      await load();
      setNotice(resp.detail ? detailText(resp.detail, t) : t("cf.account.replaced"));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("cf.errors.token"));
    } finally {
      setBusy(false);
    }
  }

  async function onVerify(account: CFAccount) {
    try {
      setBusy(true);
      setError("");
      await apiPost(`/api/admin/cloudflare/accounts/${account.id}/verify`, {});
      await load();
      setNotice(t("cf.account.verified"));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("cf.errors.verify"));
    } finally {
      setBusy(false);
    }
  }

  async function onDelete(account: CFAccount) {
    const ok = await showConfirmDialog(t("cf.account.deleteConfirm", { name: account.name }));
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiDelete(`/api/admin/cloudflare/accounts/${account.id}`);
      await load();
      setNotice(t("cf.account.deleted"));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("cf.errors.delete"));
    } finally {
      setBusy(false);
    }
  }

  async function onCreateZone() {
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/cloudflare/zones", {
        account_id: Number(zoneAccountID),
        name: zoneName.trim(),
        type: zoneType,
        cf_account_id: zoneRemoteAccount
      });
      setZoneName("");
      await load();
      setNotice(t("cf.zone.added"));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("cf.errors.zone"));
    } finally {
      setBusy(false);
    }
  }

  function checkLabel(check: CFCheck) {
    if (check.ok) return t("cf.check.ok");
    if (check.status === 403) return t("cf.check.denied");
    if (!check.status) return t("cf.check.unverified");
    return t("cf.check.error");
  }

  function accountLabel(id: number) {
    return accounts.find((account) => account.id === id)?.name ?? String(id);
  }

  return (
    <>
      <PageHeader title={t("cf.title")} />
      <FilterBar>
        {(["overview", "accounts", "zones", "audit"] as Tab[]).map((item) => (
          <button key={item} className={`btn ${tab === item ? "btn-primary" : "btn-secondary"}`} onClick={() => setTab(item)}>
            {t(`cf.tabs.${item}`)}
          </button>
        ))}
      </FilterBar>
      {error ? <p className="error-text">{error}</p> : null}
      {notice ? <p className="page-note">{notice}</p> : null}

      {tab === "overview" ? (
        <section className="card">
          <p className="page-note">{t("cf.lead")}</p>
          <p className="page-note">{moduleOn ? t("cf.on") : t("cf.off")}</p>
          <div className="inline-actions">
            <label>
              <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} disabled={busy} /> {t("cf.enabled")}
            </label>
            <input
              type="number"
              min={1}
              max={1440}
              value={intervalMinutes}
              onChange={(e) => setIntervalMinutes(Number(e.target.value))}
              disabled={busy}
            />
            <span>{t("cf.interval")}</span>
            <button className="btn btn-primary" onClick={() => void onSaveSettings()} disabled={busy}>
              {t("common.save")}
            </button>
            <button className="btn btn-secondary" onClick={() => void onSync()} disabled={busy || !moduleOn}>
              {t("cf.syncNow")}
            </button>
          </div>
          <p className="page-note">{t("cf.intervalHint")}</p>
          <p>
            {t("cf.lastSync")}: {stamp(settings?.last_sync_at, t("cf.never"))}
            {settings?.last_sync_status ? ` (${settings.last_sync_status})` : ""}
          </p>
          {settings?.last_sync_error ? <p className="error-text">{settings.last_sync_error}</p> : null}
          <p>
            {t("cf.accountsCount", { count: accounts.length })} · {t("cf.zonesCount", { count: zones.length })} · {t("cf.pendingCount", { count: pending.length })} · {t("cf.missingCount", { count: missing.length })}
          </p>
          <p className="page-note">{t("cf.limits")}</p>
          {pending.map((zone) => (
            <p key={zone.id} className="page-note">
              {t("cf.zone.pending", { name: zone.name, servers: (zone.nameservers ?? []).join(", ") || "-" })}
            </p>
          ))}
          {missing.map((zone) => (
            <p key={zone.id} className="error-text">
              {t("cf.zone.missing", { name: zone.name })}
            </p>
          ))}
        </section>
      ) : null}

      {tab === "accounts" ? (
        <section className="card">
          <h3>{t("cf.account.addTitle")}</h3>
          <div className="inline-actions">
            <input placeholder={t("cf.account.name")} value={accountName} onChange={(e) => setAccountName(e.target.value)} disabled={busy} />
            <input
              type="password"
              autoComplete="new-password"
              placeholder={t("cf.account.token")}
              value={accountToken}
              onChange={(e) => setAccountToken(e.target.value)}
              disabled={busy}
            />
            <button className="btn btn-primary" onClick={() => void onCreateAccount()} disabled={busy || !accountName.trim() || !accountToken.trim()}>
              {t("cf.account.add")}
            </button>
          </div>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("cf.col.name")}</th>
                  <th>{t("cf.col.hint")}</th>
                  <th>{t("cf.col.status")}</th>
                  <th>{t("cf.col.remote")}</th>
                  <th>{t("cf.account.permissions")}</th>
                  <th>{t("cf.col.actions")}</th>
                </tr>
              </thead>
              <tbody>
                {accounts.length === 0 ? (
                  <tr>
                    <td colSpan={6} className="muted-row">{t("cf.account.empty")}</td>
                  </tr>
                ) : (
                  accounts.map((account) => (
                    <tr key={account.id}>
                      <td>
                        {account.name}
                        <div className="muted-row">{t("cf.account.zones", { count: account.zone_count })}</div>
                      </td>
                      <td>••••{account.token_hint}</td>
                      <td>
                        {account.status}
                        <div className="muted-row">{stamp(account.last_verified_at, t("cf.never"))}</div>
                        {account.last_error ? <div className="error-text">{account.last_error}</div> : null}
                      </td>
                      <td>{account.cf_account_name || account.cf_account_id || "-"}</td>
                      <td>
                        {(account.permissions?.checks ?? []).length === 0 ? (
                          <span className="muted-row">{t("cf.check.unverified")}</span>
                        ) : (
                          (account.permissions?.checks ?? []).map((check) => (
                            <div key={check.name}>
                              {check.name}: {checkLabel(check)}
                              {check.status ? ` (${check.status})` : ""}
                            </div>
                          ))
                        )}
                      </td>
                      <td>
                        <div className="inline-actions">
                          <input
                            type="password"
                            autoComplete="new-password"
                            placeholder={t("cf.account.replace")}
                            value={replaceTokens[account.id] ?? ""}
                            onChange={(e) => setReplaceTokens((current) => ({ ...current, [account.id]: e.target.value }))}
                            disabled={busy}
                          />
                          <button className="btn btn-secondary" onClick={() => void onReplaceToken(account)} disabled={busy || !(replaceTokens[account.id] ?? "").trim()}>
                            {t("cf.account.replace")}
                          </button>
                          <button className="btn btn-secondary" onClick={() => void onVerify(account)} disabled={busy || !moduleOn}>
                            {t("cf.account.verify")}
                          </button>
                          <button className="btn btn-danger" onClick={() => void onDelete(account)} disabled={busy}>
                            {t("cf.account.delete")}
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      {tab === "zones" ? (
        <section className="card">
          <h3>{t("cf.zone.addTitle")}</h3>
          <p className="page-note">{t("cf.limits")}</p>
          <div className="inline-actions">
            <select value={zoneAccountID} onChange={(e) => { setZoneAccountID(e.target.value); setZoneRemoteAccount(""); }} disabled={busy || !moduleOn}>
              <option value="">{t("cf.zone.account")}</option>
              {accounts.map((account) => (
                <option key={account.id} value={account.id}>{account.name}</option>
              ))}
            </select>
            {remoteAccounts.length > 1 && !selectedAccount?.cf_account_id ? (
              <select value={zoneRemoteAccount} onChange={(e) => setZoneRemoteAccount(e.target.value)} disabled={busy || !moduleOn}>
                <option value="">{t("cf.zone.remoteAccount")}</option>
                {remoteAccounts.map((account) => (
                  <option key={account.id} value={account.id}>{account.name || account.id}</option>
                ))}
              </select>
            ) : null}
            {needsManualAccount ? (
              <input
                placeholder={t("cf.zone.accountId")}
                value={zoneRemoteAccount}
                onChange={(e) => setZoneRemoteAccount(e.target.value)}
                disabled={busy || !moduleOn}
              />
            ) : null}
            <input placeholder={t("cf.zone.name")} value={zoneName} onChange={(e) => setZoneName(e.target.value)} disabled={busy || !moduleOn} />
            <select value={zoneType} onChange={(e) => setZoneType(e.target.value)} disabled={busy || !moduleOn}>
              <option value="full">{t("cf.type.full")}</option>
              <option value="partial">{t("cf.type.partial")}</option>
              <option value="secondary">{t("cf.type.secondary")}</option>
            </select>
            <button
              className="btn btn-primary"
              onClick={() => void onCreateZone()}
              disabled={busy || !moduleOn || !zoneAccountID || !zoneName.trim() || (needsManualAccount && !zoneRemoteAccount.trim())}
            >
              {t("cf.zone.add")}
            </button>
          </div>
          {needsManualAccount ? <p className="page-note">{t("cf.zone.accountIdHint")}</p> : null}
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("cf.col.domain")}</th>
                  <th>{t("cf.col.account")}</th>
                  <th>{t("cf.col.status")}</th>
                  <th>{t("cf.col.plan")}</th>
                  <th>{t("cf.col.nameservers")}</th>
                </tr>
              </thead>
              <tbody>
                {zones.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="muted-row">{t("cf.zone.empty")}</td>
                  </tr>
                ) : (
                  zones.map((zone) => (
                    <tr key={zone.id} className={zone.status === "missing_remote" ? "muted-row" : undefined}>
                      <td><Link to={`/infrastructure/cloudflare/zones/${zone.id}`}>{zone.name}</Link></td>
                      <td>{accountLabel(zone.account_id)}</td>
                      <td>{zone.status}{zone.zone_type ? ` / ${zone.zone_type}` : ""}</td>
                      <td>{[zone.plan_name, zone.plan_legacy_id].filter(Boolean).join(" · ") || "-"}</td>
                      <td>
                        {(zone.nameservers ?? []).join(", ") || "-"}
                        {zone.status === "pending" ? <div className="page-note">{t("cf.zone.pendingShort")}</div> : null}
                        {zone.status === "missing_remote" ? <div>{t("cf.zone.missingShort")}</div> : null}
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      {tab === "audit" ? (
        <section className="card">
          <p className="page-note">{t("cf.audit.note")}</p>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("cf.audit.when")}</th>
                  <th>{t("cf.audit.action")}</th>
                  <th>{t("cf.audit.target")}</th>
                  <th>IP</th>
                </tr>
              </thead>
              <tbody>
                {audit.length === 0 ? (
                  <tr>
                    <td colSpan={4} className="muted-row">{t("cf.audit.empty")}</td>
                  </tr>
                ) : (
                  audit.map((item) => (
                    <tr key={item.id}>
                      <td>{stamp(item.created_at, "-")}</td>
                      <td>{item.action}</td>
                      <td>{[item.target_type, item.target_id].filter(Boolean).join(" ")}</td>
                      <td>{item.ip || "-"}</td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}
      {dialogElement}
    </>
  );
}
