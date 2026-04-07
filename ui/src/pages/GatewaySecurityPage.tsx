import { useEffect, useMemo, useState } from "react";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPost } from "../lib/api";
import { formatDateTimeUniversal } from "../lib/datetime";
import { useI18n } from "../i18n";

type SecurityRule = {
  id?: number;
  rule_type: string;
  action: string;
  target: "main" | "lb" | "both";
  value: string;
  scope: string;
  threshold: number;
  window_seconds: number;
  ban_seconds: number;
  enabled: boolean;
  position?: number;
};

type SecurityBan = {
  id: number;
  ip: string;
  scope: string;
  reason: string;
  country?: string;
  asn?: number;
  isp?: string;
  user_agent?: string;
  expires_at: string;
  created_at: string;
};

type RateDraft = {
  target: "main" | "lb" | "both";
  scope: string;
  threshold: number;
  window_seconds: number;
  ban_seconds: number;
  enabled: boolean;
};

const parseLines = (raw: string) =>
  raw
    .split("\n")
    .map((x) => x.trim())
    .filter(Boolean);

const joinLines = (items: string[]) => items.join("\n");

type GatewaySecurityPageProps = {
  embedded?: boolean;
};

type GatewaySecurityTab = "countries" | "asnIsp" | "userAgents" | "rateLimits" | "activeBans";

export default function GatewaySecurityPage({ embedded = false }: GatewaySecurityPageProps = {}) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [savedAt, setSavedAt] = useState("");
  const [activeTab, setActiveTab] = useState<GatewaySecurityTab>("countries");

  const [countryAllow, setCountryAllow] = useState("");
  const [countryAllowTarget, setCountryAllowTarget] = useState<"main" | "lb" | "both">("both");
  const [countryDeny, setCountryDeny] = useState("");
  const [countryDenyTarget, setCountryDenyTarget] = useState<"main" | "lb" | "both">("both");
  const [asnAllow, setASNAllow] = useState("");
  const [asnAllowTarget, setASNAllowTarget] = useState<"main" | "lb" | "both">("both");
  const [asnDeny, setASNDeny] = useState("");
  const [asnDenyTarget, setASNDenyTarget] = useState<"main" | "lb" | "both">("both");
  const [ispAllow, setISPAllow] = useState("");
  const [ispAllowTarget, setISPAllowTarget] = useState<"main" | "lb" | "both">("both");
  const [ispDeny, setISPDeny] = useState("");
  const [ispDenyTarget, setISPDenyTarget] = useState<"main" | "lb" | "both">("both");
  const [uaAllow, setUAAllow] = useState("");
  const [uaAllowTarget, setUAAllowTarget] = useState<"main" | "lb" | "both">("both");
  const [uaDeny, setUADeny] = useState("");
  const [uaDenyTarget, setUADenyTarget] = useState<"main" | "lb" | "both">("both");
  const [rateRules, setRateRules] = useState<RateDraft[]>([]);
  const [bans, setBans] = useState<SecurityBan[]>([]);

  const load = async () => {
    try {
      setBusy(true);
      setError("");
      const [rulesResp, bansResp] = await Promise.all([
        apiGet<{ items: SecurityRule[] }>("/api/admin/security/gateway/rules"),
        apiGet<{ items: SecurityBan[] }>("/api/admin/security/gateway/bans?limit=500")
      ]);
      const rules = Array.isArray(rulesResp.items) ? rulesResp.items : [];
      const banItems = Array.isArray(bansResp.items) ? bansResp.items : [];

      const pickTarget = (ruleType: string, action: string): "main" | "lb" | "both" => {
        const first = rules.find((r) => r.enabled && r.rule_type === ruleType && r.action === action);
        const t = String(first?.target ?? "both").toLowerCase();
        if (t === "main" || t === "lb" || t === "both") return t;
        return "both";
      };
      const getValues = (ruleType: string, action: string, target: "main" | "lb" | "both") =>
        rules.filter((r) => r.enabled && r.rule_type === ruleType && r.action === action && r.target === target).map((r) => r.value);

      const countryAllowT = pickTarget("country", "allow");
      const countryDenyT = pickTarget("country", "deny");
      const asnAllowT = pickTarget("asn", "allow");
      const asnDenyT = pickTarget("asn", "deny");
      const ispAllowT = pickTarget("isp", "allow");
      const ispDenyT = pickTarget("isp", "deny");
      const uaAllowT = pickTarget("user_agent", "allow");
      const uaDenyT = pickTarget("user_agent", "deny");

      setCountryAllowTarget(countryAllowT);
      setCountryDenyTarget(countryDenyT);
      setASNAllowTarget(asnAllowT);
      setASNDenyTarget(asnDenyT);
      setISPAllowTarget(ispAllowT);
      setISPDenyTarget(ispDenyT);
      setUAAllowTarget(uaAllowT);
      setUADenyTarget(uaDenyT);

      setCountryAllow(joinLines(getValues("country", "allow", countryAllowT)));
      setCountryDeny(joinLines(getValues("country", "deny", countryDenyT)));
      setASNAllow(joinLines(getValues("asn", "allow", asnAllowT)));
      setASNDeny(joinLines(getValues("asn", "deny", asnDenyT)));
      setISPAllow(joinLines(getValues("isp", "allow", ispAllowT)));
      setISPDeny(joinLines(getValues("isp", "deny", ispDenyT)));
      setUAAllow(joinLines(getValues("user_agent", "allow", uaAllowT)));
      setUADeny(joinLines(getValues("user_agent", "deny", uaDenyT)));
      setRateRules(
        rules
          .filter((r) => r.rule_type === "rate_limit")
          .map((r) => ({
            target: (r.target === "main" || r.target === "lb" || r.target === "both" ? r.target : "both"),
            scope: r.scope || "/",
            threshold: Number(r.threshold || 60),
            window_seconds: Number(r.window_seconds || 10),
            ban_seconds: Number(r.ban_seconds || 300),
            enabled: Boolean(r.enabled)
          }))
      );
      setBans(banItems);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("gatewaySecurity.errors.load"));
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const rulesPayload = useMemo(() => {
    const items: SecurityRule[] = [];
    let pos = 0;
    const pushMany = (ruleType: string, action: string, target: "main" | "lb" | "both", values: string[]) => {
      values.forEach((value) => {
        items.push({
          rule_type: ruleType,
          action,
          target,
          value,
          scope: "global",
          threshold: 0,
          window_seconds: 0,
          ban_seconds: 0,
          enabled: true,
          position: pos++
        });
      });
    };

    pushMany(
      "country",
      "allow",
      countryAllowTarget,
      parseLines(countryAllow).map((x) => x.toUpperCase())
    );
    pushMany(
      "country",
      "deny",
      countryDenyTarget,
      parseLines(countryDeny).map((x) => x.toUpperCase())
    );
    pushMany("asn", "allow", asnAllowTarget, parseLines(asnAllow));
    pushMany("asn", "deny", asnDenyTarget, parseLines(asnDeny));
    pushMany("isp", "allow", ispAllowTarget, parseLines(ispAllow));
    pushMany("isp", "deny", ispDenyTarget, parseLines(ispDeny));
    pushMany("user_agent", "allow", uaAllowTarget, parseLines(uaAllow));
    pushMany("user_agent", "deny", uaDenyTarget, parseLines(uaDeny));

    rateRules.forEach((r) => {
      items.push({
        rule_type: "rate_limit",
        action: "ban",
        target: r.target,
        value: "",
        scope: (r.scope || "/").trim() || "/",
        threshold: Math.max(1, Math.floor(r.threshold || 1)),
        window_seconds: Math.max(1, Math.floor(r.window_seconds || 1)),
        ban_seconds: Math.max(1, Math.floor(r.ban_seconds || 1)),
        enabled: Boolean(r.enabled),
        position: pos++
      });
    });

    return items;
  }, [
    countryAllow, countryAllowTarget,
    countryDeny, countryDenyTarget,
    asnAllow, asnAllowTarget,
    asnDeny, asnDenyTarget,
    ispAllow, ispAllowTarget,
    ispDeny, ispDenyTarget,
    uaAllow, uaAllowTarget,
    uaDeny, uaDenyTarget,
    rateRules
  ]);

  const onSave = async () => {
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/security/gateway/rules", { items: rulesPayload });
      setSavedAt(new Date().toISOString());
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("gatewaySecurity.errors.save"));
    } finally {
      setBusy(false);
    }
  };

  const onUnban = async (id: number) => {
    try {
      setBusy(true);
      setError("");
      await apiDelete(`/api/admin/security/gateway/bans/${id}`);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("gatewaySecurity.errors.unban"));
    } finally {
      setBusy(false);
    }
  };

  const addRateRule = () =>
    setRateRules((old) => [
      ...old,
      {
        target: "both",
        scope: "/api/",
        threshold: 60,
        window_seconds: 10,
        ban_seconds: 300,
        enabled: true
      }
    ]);

  const removeRateRule = (idx: number) => setRateRules((old) => old.filter((_, i) => i !== idx));

  return (
    <>
      {!embedded ? <PageHeader title={t("gatewaySecurity.title")} /> : null}
      {error ? <p className="error-text">{error}</p> : null}

      <section className="card">
        <div className="actions">
          <button className={`btn ${activeTab === "countries" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("countries")}>
            {t("gatewaySecurity.sections.countries")}
          </button>
          <button className={`btn ${activeTab === "asnIsp" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("asnIsp")}>
            {t("gatewaySecurity.sections.asnIsp")}
          </button>
          <button className={`btn ${activeTab === "userAgents" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("userAgents")}>
            {t("gatewaySecurity.sections.userAgents")}
          </button>
          <button className={`btn ${activeTab === "rateLimits" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("rateLimits")}>
            {t("gatewaySecurity.sections.rateLimits")}
          </button>
          <button className={`btn ${activeTab === "activeBans" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("activeBans")}>
            {t("gatewaySecurity.sections.activeBans")}
          </button>
        </div>
      </section>

      {activeTab === "countries" ? (
      <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.countries")}</h3>
        <div className="inline-form">
          <label className="field">
            <span>{t("gatewaySecurity.fields.allowCountries")}</span>
            <select value={countryAllowTarget} onChange={(e) => setCountryAllowTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea rows={6} value={countryAllow} onChange={(e) => setCountryAllow(e.target.value)} placeholder={t("gatewaySecurity.placeholders.countryAllow")} />
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.fields.denyCountries")}</span>
            <select value={countryDenyTarget} onChange={(e) => setCountryDenyTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea rows={6} value={countryDeny} onChange={(e) => setCountryDeny(e.target.value)} placeholder={t("gatewaySecurity.placeholders.countryDeny")} />
          </label>
        </div>
      </section>
      ) : null}

      {activeTab === "asnIsp" ? (
      <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.asnIsp")}</h3>
        <div className="inline-form">
          <label className="field">
            <span>{t("gatewaySecurity.fields.allowAsn")}</span>
            <select value={asnAllowTarget} onChange={(e) => setASNAllowTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea rows={6} value={asnAllow} onChange={(e) => setASNAllow(e.target.value)} placeholder={t("gatewaySecurity.placeholders.asnAllow")} />
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.fields.denyAsn")}</span>
            <select value={asnDenyTarget} onChange={(e) => setASNDenyTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea rows={6} value={asnDeny} onChange={(e) => setASNDeny(e.target.value)} placeholder={t("gatewaySecurity.placeholders.asnDeny")} />
          </label>
        </div>
        <div className="inline-form">
          <label className="field">
            <span>{t("gatewaySecurity.fields.allowIsp")}</span>
            <select value={ispAllowTarget} onChange={(e) => setISPAllowTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea rows={4} value={ispAllow} onChange={(e) => setISPAllow(e.target.value)} placeholder={t("gatewaySecurity.placeholders.ispAllow")} />
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.fields.denyIsp")}</span>
            <select value={ispDenyTarget} onChange={(e) => setISPDenyTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea rows={4} value={ispDeny} onChange={(e) => setISPDeny(e.target.value)} placeholder={t("gatewaySecurity.placeholders.ispDeny")} />
          </label>
        </div>
      </section>
      ) : null}

      {activeTab === "userAgents" ? (
      <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.userAgents")}</h3>
        <div className="inline-form">
          <label className="field">
            <span>{t("gatewaySecurity.fields.allowUa")}</span>
            <select value={uaAllowTarget} onChange={(e) => setUAAllowTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea rows={6} value={uaAllow} onChange={(e) => setUAAllow(e.target.value)} placeholder={t("gatewaySecurity.placeholders.uaAllow")} />
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.fields.denyUa")}</span>
            <select value={uaDenyTarget} onChange={(e) => setUADenyTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea rows={6} value={uaDeny} onChange={(e) => setUADeny(e.target.value)} placeholder={t("gatewaySecurity.placeholders.uaDeny")} />
          </label>
        </div>
      </section>
      ) : null}

      {activeTab === "rateLimits" ? (
      <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.rateLimits")}</h3>
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-secondary" type="button" onClick={addRateRule} disabled={busy}>
            {t("gatewaySecurity.actions.addRateRule")}
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{t("gatewaySecurity.columns.enabled")}</th>
                <th>{t("gatewaySecurity.columns.target")}</th>
                <th>{t("gatewaySecurity.columns.scope")}</th>
                <th>{t("gatewaySecurity.columns.requests")}</th>
                <th>{t("gatewaySecurity.columns.windowSec")}</th>
                <th>{t("gatewaySecurity.columns.banSec")}</th>
                <th>{t("gatewaySecurity.columns.action")}</th>
              </tr>
            </thead>
            <tbody>
              {rateRules.length ? (
                rateRules.map((row, idx) => (
                  <tr key={`rate-${idx}`}>
                    <td>
                      <input
                        type="checkbox"
                        checked={row.enabled}
                        onChange={(e) =>
                          setRateRules((old) => old.map((x, i) => (i === idx ? { ...x, enabled: e.target.checked } : x)))
                        }
                      />
                    </td>
                    <td>
                      <select
                        value={row.target}
                        onChange={(e) =>
                          setRateRules((old) =>
                            old.map((x, i) => (i === idx ? { ...x, target: e.target.value as "main" | "lb" | "both" } : x))
                          )
                        }
                      >
                        <option value="both">{t("gatewaySecurity.targetShort.both")}</option>
                        <option value="main">{t("gatewaySecurity.targetShort.main")}</option>
                        <option value="lb">{t("gatewaySecurity.targetShort.lb")}</option>
                      </select>
                    </td>
                    <td>
                      <input
                        value={row.scope}
                        onChange={(e) => setRateRules((old) => old.map((x, i) => (i === idx ? { ...x, scope: e.target.value } : x)))}
                        placeholder={t("gatewaySecurity.placeholders.scope")}
                      />
                    </td>
                    <td>
                      <input
                        type="number"
                        min={1}
                        value={row.threshold}
                        onChange={(e) =>
                          setRateRules((old) => old.map((x, i) => (i === idx ? { ...x, threshold: Number(e.target.value) || 1 } : x)))
                        }
                      />
                    </td>
                    <td>
                      <input
                        type="number"
                        min={1}
                        value={row.window_seconds}
                        onChange={(e) =>
                          setRateRules((old) => old.map((x, i) => (i === idx ? { ...x, window_seconds: Number(e.target.value) || 1 } : x)))
                        }
                      />
                    </td>
                    <td>
                      <input
                        type="number"
                        min={1}
                        value={row.ban_seconds}
                        onChange={(e) =>
                          setRateRules((old) => old.map((x, i) => (i === idx ? { ...x, ban_seconds: Number(e.target.value) || 1 } : x)))
                        }
                      />
                    </td>
                    <td>
                      <button className="btn btn-danger" type="button" onClick={() => removeRateRule(idx)} disabled={busy}>
                        {t("gatewaySecurity.actions.remove")}
                      </button>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={7} className="muted-row">
                    {t("gatewaySecurity.empty.noRateRules")}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>
      ) : null}

      {activeTab === "activeBans" ? (
      <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.activeBans")}</h3>
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-secondary" type="button" onClick={() => void load()} disabled={busy}>
            {t("gatewaySecurity.actions.refresh")}
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{t("gatewaySecurity.columns.id")}</th>
                <th>{t("gatewaySecurity.columns.ip")}</th>
                <th>{t("gatewaySecurity.columns.scopeName")}</th>
                <th>{t("gatewaySecurity.columns.reason")}</th>
                <th>{t("gatewaySecurity.columns.country")}</th>
                <th>{t("gatewaySecurity.columns.asn")}</th>
                <th>{t("gatewaySecurity.columns.expires")}</th>
                <th>{t("gatewaySecurity.columns.action")}</th>
              </tr>
            </thead>
            <tbody>
              {bans.length ? (
                bans.map((ban) => (
                  <tr key={ban.id}>
                    <td>{ban.id}</td>
                    <td>{ban.ip}</td>
                    <td>{ban.scope || "-"}</td>
                    <td>{ban.reason || "-"}</td>
                    <td>{ban.country || "-"}</td>
                    <td>{ban.asn ?? "-"}</td>
                    <td>{formatDateTimeUniversal(ban.expires_at)}</td>
                    <td>
                      <button className="btn btn-secondary" type="button" onClick={() => void onUnban(ban.id)} disabled={busy}>
                        {t("gatewaySecurity.actions.unban")}
                      </button>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={8} className="muted-row">
                    {t("gatewaySecurity.empty.noActiveBans")}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>
      ) : null}

      <section className="card">
        <div className="actions">
          <button className="btn btn-primary" type="button" onClick={() => void onSave()} disabled={busy}>
            {t("gatewaySecurity.actions.saveRules")}
          </button>
          {savedAt ? <span className="page-note">{t("gatewaySecurity.savedAt", { value: formatDateTimeUniversal(savedAt) })}</span> : null}
        </div>
      </section>
    </>
  );
}
