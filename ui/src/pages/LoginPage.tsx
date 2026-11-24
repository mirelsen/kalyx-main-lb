import { FormEvent, useState } from "react";
import { useNavigate } from "react-router-dom";
import TelegramOtpForm from "../components/TelegramOtpForm";
import { clearPendingToken, setCSRFToken, setPendingToken, setSession, type Role } from "../lib/auth";
import {
  forgetRememberedTelegramID,
  loadRememberedTelegramID,
  persistRememberedTelegramID,
  telegramIdAsString,
} from "../lib/rememberedTelegramId";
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

function panelLoginErrorMessage(error: string | undefined, invalidCredentials: string, telegramUnavailable: string): string {
  const code = String(error ?? "").replace(/\s+/g, " ").trim().toLowerCase();
  if (code.includes("telegram unavailable")) {
    return telegramUnavailable;
  }
  if (!code || code === "unauthorized" || code === "forbidden") {
    return invalidCredentials;
  }
  return String(error ?? "").trim() || invalidCredentials;
}

export default function LoginPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [telegramID, setTelegramID] = useState("");
  const [rememberTelegram, setRememberTelegram] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [challenge, setChallenge] = useState<LoginResponse | null>(null);

  const applyUsername = (next: string) => {
    setUsername(next);
    const stored = loadRememberedTelegramID(next);
    setRememberTelegram(Boolean(stored));
    setTelegramID(stored);
  };

  const onRememberChange = (checked: boolean) => {
    setRememberTelegram(checked);
    if (!checked) {
      forgetRememberedTelegramID(username);
    }
  };

  const rememberOrForgetTelegramID = (sessionUsername: string) => {
    const id = telegramIdAsString(telegramID);
    if (rememberTelegram && id) {
      persistRememberedTelegramID(sessionUsername, id);
      persistRememberedTelegramID(username, id);
      return;
    }
    forgetRememberedTelegramID(sessionUsername);
    forgetRememberedTelegramID(username);
  };

  const acceptSession = (data: LoginResponse) => {
    if (!data.user?.role) throw new Error(t("login.errors.missingRole"));
    if (data.csrf_token) setCSRFToken(data.csrf_token);
    clearPendingToken();
    const sessionUsername = String(data.user.username ?? username).trim();
    rememberOrForgetTelegramID(sessionUsername);
    setSession({
      role: data.user.role,
      ownerResellerId: data.user.owner_reseller_id ?? 0,
      userId: data.user.id ?? 0,
      username: sessionUsername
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
    const raw = await resp.text();
    let data: LoginResponse & { error?: string } = {};
    if (raw) {
      try {
        data = JSON.parse(raw) as LoginResponse & { error?: string };
      } catch {
        data = { error: raw };
      }
    }
    if (!resp.ok) throw new Error(panelLoginErrorMessage(data.error, t("login.errors.invalidCredentials"), t("login.errors.telegramUnavailable")));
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
          <input value={username} onChange={(e) => applyUsername(e.target.value)} autoComplete="username" />
        </label>
        <label>
          {t("login.password")}
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" />
        </label>
        <label>
          {t("login.telegramID")}
          <input value={telegramID} onChange={(e) => setTelegramID(e.target.value)} inputMode="numeric" autoComplete="off" />
        </label>
        <label className="login-remember">
          <input
            type="checkbox"
            checked={rememberTelegram}
            onChange={(e) => onRememberChange(e.target.checked)}
          />
          <span>{t("login.rememberTelegramID")}</span>
        </label>
        {error ? <p className="error-text">{error}</p> : null}
        <button className="btn btn-primary" type="submit" disabled={busy}>{t("login.submit")}</button>
      </form>
    </div>
  );
}
