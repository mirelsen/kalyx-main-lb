import { FormEvent, useEffect, useState } from "react";
import { apiGet, apiPost } from "../lib/api";
import { getRole } from "../lib/auth";
import { useI18n } from "../i18n";
import TelegramOtpForm from "./TelegramOtpForm";

type TelegramStatus = {
  global_enabled?: boolean;
  role_policy?: string;
  bound?: boolean;
};

type EnrollResponse = {
  pending_token?: string;
  enroll_code?: string;
};

export default function AccountTelegramCard() {
  const { t } = useI18n();
  const role = getRole();
  const [status, setStatus] = useState<TelegramStatus | null>(null);
  const [enroll, setEnroll] = useState<EnrollResponse | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    if (role !== "RESELLER" && role !== "SUBRESELLER") return;
    void apiGet<TelegramStatus>("/api/auth/telegram/status").then(setStatus).catch(() => setStatus(null));
  }, [role]);

  if (!status?.global_enabled || status.bound || status.role_policy === "OFF") return null;

  const start = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    try {
      setEnroll(await apiPost<EnrollResponse>("/api/auth/telegram/enroll/start", {}));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("login.errors.generic"));
    }
  };

  return (
    <section className="card">
      <h2>{t("security.tabs.telegram")}</h2>
      {enroll?.enroll_code ? <p>{t("login.enrollHint")} <strong>{enroll.enroll_code}</strong></p> : null}
      {enroll?.pending_token ? (
        <TelegramOtpForm
          expiresIn={60}
          busy={false}
          onSubmit={async (code) => {
            await apiPost("/api/auth/otp", { pending_token: enroll.pending_token, code });
            setStatus({ ...status, bound: true });
          }}
          onResend={async () => {
            await apiPost("/api/auth/otp/resend", { pending_token: enroll.pending_token });
          }}
        />
      ) : (
        <form onSubmit={start}>
          <button className="btn btn-secondary" type="submit">{t("security.telegram.startEnroll")}</button>
        </form>
      )}
      {error ? <p className="error-text">{error}</p> : null}
    </section>
  );
}

type TelegramAdminState = {
  global_enabled: boolean;
  reseller_policy: string;
  subreseller_policy: string;
  bot_configured: boolean;
  bot_username: string;
  admin_bound: boolean;
  admin_recovery_codes: number;
  accounts: Array<{ id: number; username: string; role: string; status: string; bound: boolean; telegram_id?: string; otp_enabled?: boolean }>;
  destinations?: Array<{ telegram_id: string; label: string }>;
};

function ResellerTelegramEditor({ account, onChanged }: { account: TelegramAdminState["accounts"][number]; onChanged: () => Promise<void> }) {
  const { t } = useI18n();
  const [telegramID, setTelegramID] = useState(account.telegram_id ?? "");
  const [error, setError] = useState("");
  return (
    <form onSubmit={async (event) => {
      event.preventDefault();
      setError("");
      try {
        await apiPost("/api/admin/security/telegram/accounts/id", { user_id: account.id, telegram_id: telegramID.trim() });
        await onChanged();
      } catch (err) {
        setError(err instanceof Error ? err.message : t("login.errors.generic"));
      }
    }}>
      <label>{t("security.telegram.destinationID")}<input value={telegramID} onChange={(event) => setTelegramID(event.target.value)} inputMode="numeric" autoComplete="off" /></label>
      <button className="btn btn-secondary" type="submit">{t("security.telegram.saveAccountID")}</button>
      <button className="btn btn-secondary" type="button" onClick={async () => {
        setError("");
        try {
          await apiPost("/api/admin/security/telegram/accounts/enabled", { user_id: account.id, enabled: !account.otp_enabled });
          await onChanged();
        } catch (err) {
          setError(err instanceof Error ? err.message : t("login.errors.generic"));
        }
      }}>{account.otp_enabled ? t("security.telegram.disableOTP") : t("security.telegram.enableOTP")}</button>
      {error ? <p className="error-text">{error}</p> : null}
    </form>
  );
}

export function TelegramSecurityPanel() {
  const { t } = useI18n();
  const [state, setState] = useState<TelegramAdminState | null>(null);
  const [token, setToken] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [bootstrap, setBootstrap] = useState("");
  const [enroll, setEnroll] = useState<EnrollResponse | null>(null);
  const [codes, setCodes] = useState<string[]>([]);
  const [destinationID, setDestinationID] = useState("");
  const [destinationLabel, setDestinationLabel] = useState("");
  const [error, setError] = useState("");

  const load = async () => {
    setState(await apiGet<TelegramAdminState>("/api/admin/security/telegram"));
  };

  useEffect(() => {
    void load().catch((err: unknown) => setError(err instanceof Error ? err.message : t("login.errors.generic")));
  }, [t]);

  if (!state) return error ? <p className="error-text">{error}</p> : null;

  return (
    <section className="card">
      <p>{state.bot_configured ? state.bot_username || "configured" : "—"}</p>
      <form
        onSubmit={async (event) => {
          event.preventDefault();
          setError("");
          try {
            await apiPost("/api/admin/security/telegram/bot", { token, username });
            setToken("");
            await load();
          } catch (err) {
            setError(err instanceof Error ? err.message : t("login.errors.generic"));
          }
        }}
      >
        <label>{t("security.telegram.bot")}<input value={token} onChange={(event) => setToken(event.target.value)} type="password" autoComplete="off" /></label>
        <label>{t("security.telegram.username")}<input value={username} onChange={(event) => setUsername(event.target.value)} autoComplete="off" /></label>
        <button className="btn btn-primary" type="submit">{t("security.telegram.saveBot")}</button>
      </form>
      <form
        onSubmit={async (event) => {
          event.preventDefault();
          const data = new FormData(event.currentTarget);
          try {
            await apiPost("/api/admin/security/telegram/policy", {
              global_enabled: data.get("global") === "on",
              reseller_policy: String(data.get("reseller") ?? "OFF"),
              subreseller_policy: String(data.get("subreseller") ?? "OFF")
            });
            await load();
          } catch (err) {
            setError(err instanceof Error ? err.message : t("login.errors.generic"));
          }
        }}
      >
        <label><input name="global" type="checkbox" defaultChecked={state.global_enabled} /> {t("security.telegram.global")}</label>
        <label>{t("security.telegram.reseller")}
          <select name="reseller" defaultValue={state.reseller_policy}><option>OFF</option><option>OPTIONAL</option><option>REQUIRED</option></select>
        </label>
        <label>{t("security.telegram.subreseller")}
          <select name="subreseller" defaultValue={state.subreseller_policy}><option>OFF</option><option>OPTIONAL</option><option>REQUIRED</option></select>
        </label>
        <button className="btn btn-primary" type="submit">{t("security.telegram.savePolicy")}</button>
      </form>
      {!state.global_enabled && !state.admin_bound ? (
        <form
          onSubmit={async (event) => {
            event.preventDefault();
            try {
              setEnroll(await apiPost<EnrollResponse>("/api/admin/security/telegram/enroll/start", { password, bootstrap_code: bootstrap }));
            } catch (err) {
              setError(err instanceof Error ? err.message : t("login.errors.generic"));
            }
          }}
        >
          <label>{t("security.telegram.password")}<input type="password" value={password} onChange={(event) => setPassword(event.target.value)} /></label>
          <label>{t("security.telegram.bootstrap")}<input value={bootstrap} onChange={(event) => setBootstrap(event.target.value)} autoComplete="off" /></label>
          <button className="btn btn-secondary" type="submit">{t("security.telegram.startEnroll")}</button>
        </form>
      ) : null}
      {enroll?.enroll_code ? <p>{t("login.enrollHint")} <strong>{enroll.enroll_code}</strong></p> : null}
      {enroll?.pending_token ? (
        <TelegramOtpForm
          expiresIn={60}
          busy={false}
          onSubmit={async (code) => {
            await apiPost("/api/auth/otp", { pending_token: enroll.pending_token, code });
            setEnroll(null);
            await load();
          }}
          onResend={async () => {
            await apiPost("/api/auth/otp/resend", { pending_token: enroll.pending_token });
          }}
        />
      ) : null}
      {state.admin_bound ? (
        <button
          className="btn btn-secondary"
          type="button"
          onClick={async () => {
            const resp = await apiPost<{ codes: string[] }>("/api/admin/security/telegram/recovery-codes", {});
            setCodes(resp.codes ?? []);
            await load();
          }}
        >
          {t("security.telegram.recovery")}
        </button>
      ) : null}
      {codes.length > 0 ? <ul>{codes.map((code) => <li key={code}>{code}</li>)}</ul> : null}
      <h3>{t("security.telegram.destinations")}</h3>
      <ul>
        {(state.destinations ?? []).map((destination) => (
          <li key={destination.telegram_id}>
            {destination.telegram_id} {destination.label}
            <button className="btn btn-secondary" type="button" onClick={async () => {
              setError("");
              try {
                await apiPost("/api/admin/security/telegram/destinations/remove", { telegram_id: destination.telegram_id });
                await load();
              } catch (err) {
                setError(err instanceof Error ? err.message : t("login.errors.generic"));
              }
            }}>{t("security.telegram.removeDestination")}</button>
          </li>
        ))}
      </ul>
      <form onSubmit={async (event) => {
        event.preventDefault();
        setError("");
        try {
          await apiPost("/api/admin/security/telegram/destinations", { telegram_id: destinationID.trim(), label: destinationLabel.trim() });
          setDestinationID("");
          setDestinationLabel("");
          await load();
        } catch (err) {
          setError(err instanceof Error ? err.message : t("login.errors.generic"));
        }
      }}>
        <label>{t("security.telegram.destinationID")}<input value={destinationID} onChange={(event) => setDestinationID(event.target.value)} inputMode="numeric" autoComplete="off" /></label>
        <label>{t("security.telegram.destinationLabel")}<input value={destinationLabel} onChange={(event) => setDestinationLabel(event.target.value)} autoComplete="off" /></label>
        <button className="btn btn-secondary" type="submit">{t("security.telegram.addDestination")}</button>
      </form>
      <h3>{t("security.telegram.accounts")}</h3>
      <p>{t("security.telegram.accountHint")}</p>
      <table>
        <tbody>
          {state.accounts.map((account) => (
            <tr key={account.id}>
              <td>{account.username}</td>
              <td>{account.role}</td>
              <td>{account.bound ? "Telegram" : "—"}</td>
              <td>
                {account.role === "RESELLER" || account.role === "SUBRESELLER" ? (
                  <ResellerTelegramEditor account={account} onChanged={load} />
                ) : null}
                {account.role !== "ADMIN" && account.bound ? (
                  <button className="btn btn-secondary" type="button" onClick={async () => {
                    await apiPost("/api/admin/security/telegram/reset", { user_id: account.id });
                    await load();
                  }}>{t("security.telegram.reset")}</button>
                ) : null}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {error ? <p className="error-text">{error}</p> : null}
    </section>
  );
}
