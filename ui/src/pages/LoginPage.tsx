import { FormEvent, useState } from "react";
import { useNavigate } from "react-router-dom";
import { setCSRFToken, setSession, type Role } from "../lib/auth";
import { getHomePathForUI } from "../lib/uiMode";
import { useI18n } from "../i18n";

export default function LoginPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const onSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (!username || !password) {
      setError(t("login.errors.required"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await fetch("/api/auth/login", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ username, password })
      });
      if (!resp.ok) {
        const text = await resp.text();
        throw new Error(text || t("login.errors.invalidCredentials"));
      }
      const data = (await resp.json()) as {
        csrf_token?: string;
        user: { id: number; role: Role; owner_reseller_id: number; username?: string };
      };
      if (!data?.user?.role) {
        throw new Error(t("login.errors.missingRole"));
      }
      if (data.csrf_token) {
        setCSRFToken(data.csrf_token);
      }
      setSession({
        role: data.user.role,
        ownerResellerId: data.user.owner_reseller_id ?? 0,
        userId: data.user.id ?? 0,
        username: String(data.user.username ?? username).trim()
      });
      navigate(getHomePathForUI());
    } catch (err) {
      setError(err instanceof Error ? err.message : t("login.errors.generic"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="login-wrap">
      <form className="card login-card" onSubmit={onSubmit}>
        <h1>{t("login.title")}</h1>
        <label>
          {t("login.username")}
          <input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" />
        </label>
        <label>
          {t("login.password")}
          <input
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete="current-password"
          />
        </label>
        {error ? <p className="error-text">{error}</p> : null}
        <button className="btn btn-primary" type="submit" disabled={busy}>
          {t("login.submit")}
        </button>
      </form>
    </div>
  );
}
