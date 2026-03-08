import { ChangeEvent, useEffect, useState } from "react";
import PageHeader from "../components/PageHeader";
import { apiGet, apiPatch } from "../lib/api";
import { getAdminLogoutTimeoutMinutes, setAdminIconDataURL, setAdminLogoutTimeoutMinutes } from "../lib/auth";

type AdminProfileResponse = {
  email: string;
  logout_timeout_minutes: number;
  icon_data_url?: string;
};

export default function AdminSettingsPage() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [ok, setOk] = useState("");
  const [email, setEmail] = useState("");
  const [timeoutMinutes, setTimeoutMinutes] = useState(getAdminLogoutTimeoutMinutes());
  const [iconDataURL, setIconDataURLValue] = useState("");
  const [newPassword, setNewPassword] = useState("");

  useEffect(() => {
    void (async () => {
      try {
        const resp = await apiGet<AdminProfileResponse>("/api/admin/profile");
        setEmail(String(resp.email ?? ""));
        const timeout = Number(resp.logout_timeout_minutes ?? 30);
        setTimeoutMinutes(Number.isFinite(timeout) ? Math.min(1440, Math.max(1, timeout)) : 30);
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
      setError("Fisierul icon trebuie sa fie imagine.");
      return;
    }
    const asDataURL = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result ?? ""));
      reader.onerror = () => reject(new Error("failed to read image"));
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
        logout_timeout_minutes: Math.min(1440, Math.max(1, Math.floor(timeoutMinutes || 30))),
        icon_data_url: iconDataURL || "",
        password: newPassword.trim() || undefined
      });
      setEmail(String(resp.email ?? ""));
      const timeout = Number(resp.logout_timeout_minutes ?? 30);
      const normalizedTimeout = Number.isFinite(timeout) ? Math.min(1440, Math.max(1, timeout)) : 30;
      setTimeoutMinutes(normalizedTimeout);
      setAdminLogoutTimeoutMinutes(normalizedTimeout);
      const icon = String(resp.icon_data_url ?? "");
      setIconDataURLValue(icon);
      setAdminIconDataURL(icon);
      setNewPassword("");
      setOk("Setarile au fost salvate.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Nu am putut salva setarile admin.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title="Admin Settings" />
      {error ? <p className="error-text">{error}</p> : null}
      {ok ? <p className="page-note">{ok}</p> : null}
      <section className="card">
        <div className="inline-form">
          <label className="field">
            <span>Email</span>
            <input value={email} onChange={(e) => setEmail(e.target.value)} placeholder="admin@example.com" />
          </label>
          <label className="field">
            <span>Auto logout timeout (minute)</span>
            <input
              type="number"
              min={1}
              max={1440}
              value={timeoutMinutes}
              onChange={(e) => setTimeoutMinutes(Math.min(1440, Math.max(1, Number(e.target.value || 30))))}
            />
          </label>
          <label className="field">
            <span>New Password</span>
            <input type="text" value={newPassword} onChange={(e) => setNewPassword(e.target.value)} placeholder="leave empty to keep current" />
          </label>
        </div>

        <div className="inline-form" style={{ marginTop: 10 }}>
          <label className="field">
            <span>Admin Icon (png/jpg/webp)</span>
            <input type="file" accept="image/png,image/jpeg,image/webp" onChange={onPickIcon} />
          </label>
          {iconDataURL ? <img src={iconDataURL} alt="admin icon preview" style={{ width: 48, height: 48, borderRadius: 8, objectFit: "cover" }} /> : null}
          <button className="btn btn-secondary" onClick={() => setIconDataURLValue("")} disabled={busy}>Clear Icon</button>
          <button className="btn btn-primary" onClick={() => void onSave()} disabled={busy}>Save Settings</button>
        </div>
      </section>
    </>
  );
}
