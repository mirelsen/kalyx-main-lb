import { FormEvent, useState } from "react";
import { useNavigate } from "react-router-dom";
import TelegramOtpForm from "../components/TelegramOtpForm";
import { clearPendingToken, setCSRFToken, setPendingToken, setSession, type Role } from "../lib/auth";
import { getHomePathForUI } from "../lib/uiMode";
import { useI18n } from "../i18n";

type LoginResponse = {
  status?: string;
  pending_token?: string;
  enroll_code?: string;
  expires_in?: number;
  csrf_token?: string;
  user?: { id: number; role: Role; owner_reseller_id: number; username?: string };
};

export default function LoginPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [telegramID, setTelegramID] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [challenge, setChallenge] = useState<LoginResponse | null>(null);
  const [recovery, setRecovery] = useState("");
  const [shellToken, setShellToken] = useState("");

  const acceptSession = (data: LoginResponse) => {
    if (!data.user?.role) throw new Error(t("login.errors.missingRole"));
    if (data.csrf_token) setCSRFToken(data.csrf_token);
    clearPendingToken();
    setSession({
      role: data.user.role,
      ownerResellerId: data.user.owner_reseller_id ?? 0,
      userId: data.user.id ?? 0,
      username: String(data.user.username ?? username).trim()
    });
    navigate(getHomePathForUI());
  };

  const postJSON = async (path: string, payload: unknown) => {
    const resp = await fetch(path, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload)
    });
    const data = (await resp.json().catch(() => ({}))) as LoginResponse & { error?: string };
    if (!resp.ok) throw new Error(data.error || t("login.errors.invalidCredentials"));
    return data;
  };

  const onSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (!username || !password) {
      setError(t("login.errors.required"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const data = await postJSON("/api/auth/login", { username, password, telegram_id: telegramID.trim() });
      if (data.status === "otp_required" || data.status === "enrollment_required") {
        setPendingToken(data.pending_token ?? "");
        setChallenge(data);
        return;
      }
      acceptSession(data);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("login.errors.generic"));
    } finally {
      setBusy(false);
    }
  };

  if (challenge?.pending_token && (challenge.status === "otp_required" || challenge.status === "enrollment_required" || challenge.status === "rebind_required")) {
    return (
      <div className="login-wrap">
        {challenge.enroll_code ? <p className="card">{t("login.enrollHint")} <strong>{challenge.enroll_code}</strong></p> : null}
        <TelegramOtpForm
          expiresIn={challenge.expires_in ?? 60}
          busy={busy}
          onSubmit={async (code) => {
            setBusy(true);
            try {
              acceptSession(await postJSON("/api/auth/otp", { pending_token: challenge.pending_token, code }));
            } catch (err) {
              setError(err instanceof Error ? err.message : t("login.errors.generic"));
            } finally {
              setBusy(false);
            }
          }}
          onResend={async () => {
            await postJSON("/api/auth/otp/resend", { pending_token: challenge.pending_token });
          }}
        />
        <form
          className="card login-card"
          onSubmit={async (event) => {
            event.preventDefault();
            try {
              acceptSession(await postJSON("/api/auth/recovery", { pending_token: challenge.pending_token, code: recovery }));
            } catch (err) {
              setError(err instanceof Error ? err.message : t("login.errors.generic"));
            }
          }}
        >
          <label>{t("login.recovery")}<input value={recovery} onChange={(event) => setRecovery(event.target.value)} autoComplete="off" /></label>
          <button className="btn btn-secondary" type="submit">{t("login.recoverySubmit")}</button>
        </form>
        <form
          className="card login-card"
          onSubmit={async (event) => {
            event.preventDefault();
            try {
              const data = await postJSON("/api/auth/telegram/rebind", { pending_token: challenge.pending_token, password, shell_token: shellToken });
              setChallenge({ ...challenge, status: "rebind_required", enroll_code: data.enroll_code });
            } catch (err) {
              setError(err instanceof Error ? err.message : t("login.errors.generic"));
            }
          }}
        >
          <label>{t("login.shellToken")}<input value={shellToken} onChange={(event) => setShellToken(event.target.value)} autoComplete="off" /></label>
          <button className="btn btn-secondary" type="submit">{t("login.shellSubmit")}</button>
        </form>
        {error ? <p className="error-text">{error}</p> : null}
      </div>
    );
  }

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
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" />
        </label>
        <label>
          {t("login.telegramID")}
          <input value={telegramID} onChange={(e) => setTelegramID(e.target.value)} inputMode="numeric" autoComplete="off" />
        </label>
        <p>{t("login.telegramIDHint")}</p>
        {error ? <p className="error-text">{error}</p> : null}
        <button className="btn btn-primary" type="submit" disabled={busy}>{t("login.submit")}</button>
      </form>
    </div>
  );
}
