import { ChangeEvent, useEffect, useState } from "react";
import PageHeader from "../components/PageHeader";
import { apiGet, apiPatch } from "../lib/api";
import { ADMIN_LOGOUT_TIMEOUT_MAX_MINUTES, getAdminLogoutNever, getAdminLogoutTimeoutMinutes, setAdminIconDataURL, setAdminLogoutNever, setAdminLogoutTimeoutMinutes } from "../lib/auth";
import { useI18n } from "../i18n";

type AdminProfileResponse = {
  email: string;
  logout_timeout_minutes: number;
  logout_never?: boolean;
  icon_data_url?: string;
};

export default function AdminSettingsPage() {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [ok, setOk] = useState("");
  const [email, setEmail] = useState("");
  const [timeoutMinutes, setTimeoutMinutes] = useState(getAdminLogoutTimeoutMinutes());
  const [logoutNever, setLogoutNever] = useState(getAdminLogoutNever());
  const [iconDataURL, setIconDataURLValue] = useState("");
  const [newPassword, setNewPassword] = useState("");

  useEffect(() => {
    void (async () => {
      try {
        const resp = await apiGet<AdminProfileResponse>("/api/admin/profile");
        setEmail(String(resp.email ?? ""));
        const timeout = Number(resp.logout_timeout_minutes ?? 30);
        const normalizedTimeout = Number.isFinite(timeout) ? Math.min(ADMIN_LOGOUT_TIMEOUT_MAX_MINUTES, Math.max(1, timeout)) : 30;
        setTimeoutMinutes(normalizedTimeout);
        setAdminLogoutTimeoutMinutes(normalizedTimeout);
        const never = Boolean(resp.logout_never);
        setLogoutNever(never);
        setAdminLogoutNever(never);
        const icon = String(resp.icon_data_url ?? "");
        setIconDataURLValue(icon);
        setAdminIconDataURL(icon);
      } catch {
        // keep defaults
      }
    })();
  }, []);

  const onPickIcon = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    if (!file) return;
    if (!file.type.startsWith("image/")) {
      setError(t("adminSettings.errors.iconMustBeImage"));
      return;
    }
    const asDataURL = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result ?? ""));
      reader.onerror = () => reject(new Error(t("adminSettings.errors.readImage")));
      reader.readAsDataURL(file);
    });
    setIconDataURLValue(asDataURL);
  };

  const onSave = async () => {
    try {
      setBusy(true);
      setError("");
      setOk("");
      const resp = await apiPatch<AdminProfileResponse>("/api/admin/profile", {
        email: email.trim(),
        logout_timeout_minutes: Math.min(ADMIN_LOGOUT_TIMEOUT_MAX_MINUTES, Math.max(1, Math.floor(timeoutMinutes || 30))),
        logout_never: logoutNever,
        icon_data_url: iconDataURL || "",
        password: newPassword.trim() || undefined
      });
      setEmail(String(resp.email ?? ""));
      const timeout = Number(resp.logout_timeout_minutes ?? 30);
      const normalizedTimeout = Number.isFinite(timeout) ? Math.min(ADMIN_LOGOUT_TIMEOUT_MAX_MINUTES, Math.max(1, timeout)) : 30;
      setTimeoutMinutes(normalizedTimeout);
      setAdminLogoutTimeoutMinutes(normalizedTimeout);
      const never = Boolean(resp.logout_never);
      setLogoutNever(never);
      setAdminLogoutNever(never);
      window.dispatchEvent(new Event("kalyx-admin-session-settings"));
      const icon = String(resp.icon_data_url ?? "");
      setIconDataURLValue(icon);
      setAdminIconDataURL(icon);
      setNewPassword("");
      setOk(t("adminSettings.saved"));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("adminSettings.errors.save"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title={t("adminSettings.title")} />
      {error ? <p className="error-text">{error}</p> : null}
      {ok ? <p className="page-note">{ok}</p> : null}
      <section className="card">
        <div className="inline-form">
          <label className="field">
            <span>{t("adminSettings.email")}</span>
            <input value={email} onChange={(e) => setEmail(e.target.value)} placeholder={t("adminSettings.emailPlaceholder")} />
          </label>
          <label className="field">
            <span>{t("adminSettings.logoutTimeout")}</span>
            <input
              type="number"
              min={1}
              max={ADMIN_LOGOUT_TIMEOUT_MAX_MINUTES}
              value={timeoutMinutes}
              disabled={logoutNever}
              onChange={(e) => setTimeoutMinutes(Math.min(ADMIN_LOGOUT_TIMEOUT_MAX_MINUTES, Math.max(1, Number(e.target.value || 30))))}
            />
          </label>
          <label className="field">
            <span>{t("adminSettings.logoutNever")}</span>
            <div className="checkbox-row">
              <input
                type="checkbox"
                checked={logoutNever}
                onChange={(e) => setLogoutNever(e.target.checked)}
              />
              <span>{t("adminSettings.logoutNeverHint")}</span>
            </div>
          </label>
          <label className="field">
            <span>{t("adminSettings.newPassword")}</span>
            <input type="text" value={newPassword} onChange={(e) => setNewPassword(e.target.value)} placeholder={t("adminSettings.passwordPlaceholder")} />
          </label>
        </div>

        <div className="inline-form" style={{ marginTop: 10 }}>
          <label className="field">
            <span>{t("adminSettings.icon")}</span>
            <input type="file" accept="image/png,image/jpeg,image/webp" onChange={onPickIcon} />
          </label>
          {iconDataURL ? <img src={iconDataURL} alt={t("adminSettings.iconPreviewAlt")} style={{ width: 48, height: 48, borderRadius: 8, objectFit: "cover" }} /> : null}
          <button className="btn btn-secondary" onClick={() => setIconDataURLValue("")} disabled={busy}>{t("adminSettings.clearIcon")}</button>
          <button className="btn btn-primary" onClick={() => void onSave()} disabled={busy}>{t("adminSettings.saveSettings")}</button>
        </div>
      </section>
    </>
  );
}
