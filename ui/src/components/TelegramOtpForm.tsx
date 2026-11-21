import { FormEvent, useEffect, useState } from "react";
import { useI18n } from "../i18n";

type TelegramOtpFormProps = {
  expiresIn: number;
  busy: boolean;
  onSubmit: (code: string) => Promise<void>;
  onResend: () => Promise<void>;
};

export default function TelegramOtpForm({ expiresIn, busy, onSubmit, onResend }: TelegramOtpFormProps) {
  const { t } = useI18n();
  const [code, setCode] = useState("");
  const [left, setLeft] = useState(expiresIn);

  useEffect(() => {
    setLeft(expiresIn);
  }, [expiresIn]);

  useEffect(() => {
    const timer = window.setInterval(() => setLeft((value) => (value > 0 ? value - 1 : 0)), 1000);
    return () => window.clearInterval(timer);
  }, []);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    await onSubmit(code.trim());
  };

  return (
    <form className="card login-card" onSubmit={submit}>
      <h1>{t("login.otpTitle")}</h1>
      <p>{t("login.otpHint")}</p>
      <p>{t("login.otpExpires")} {left}s</p>
      <label>
        {t("login.otpCode")}
        <input value={code} onChange={(event) => setCode(event.target.value)} inputMode="numeric" autoComplete="one-time-code" />
      </label>
      <button className="btn btn-primary" type="submit" disabled={busy || code.trim().length !== 6}>
        {t("login.otpSubmit")}
      </button>
      <button className="btn btn-secondary" type="button" disabled={busy || left > 0} onClick={() => void onResend()}>
        {t("login.otpResend")}
      </button>
    </form>
  );
}
