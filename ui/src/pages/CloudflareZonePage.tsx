import { useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import { useI18n } from "../i18n";
import { apiGet, apiPost } from "../lib/api";

type CFZone = {
  id: number;
  name: string;
  status: string;
  zone_type: string;
  plan_name: string;
  plan_legacy_id: string;
  nameservers?: string[] | null;
};

type CFLink = { kind: string; label: string };
type CFRecord = {
  id: number;
  type: string;
  name: string;
  content: string;
  ttl: number;
  proxied?: boolean;
  priority?: number;
  status: string;
  links?: CFLink[];
};
type CFWarning = {
  id: number;
  name: string;
  kind: string;
  links?: CFLink[] | null;
};
type CFSettings = { enabled: boolean };

const recordTypes = ["A", "AAAA", "CNAME", "MX", "TXT", "NS"];

export default function CloudflareZonePage() {
  const { zoneId = "" } = useParams();
  const navigate = useNavigate();
  const { t } = useI18n();
  const [zone, setZone] = useState<CFZone | null>(null);
  const [records, setRecords] = useState<CFRecord[]>([]);
  const [warnings, setWarnings] = useState<CFWarning[]>([]);
  const [moduleOn, setModuleOn] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [recordType, setRecordType] = useState("A");
  const [name, setName] = useState("");
  const [content, setContent] = useState("");
  const [ttl, setTtl] = useState("1");
  const [proxied, setProxied] = useState(false);
  const [priority, setPriority] = useState("10");

  async function load() {
    const [detail, settings] = await Promise.all([
      apiGet<{ zone: CFZone; records: CFRecord[]; warnings: CFWarning[] }>(`/api/admin/cloudflare/zones/${zoneId}`),
      apiGet<CFSettings>("/api/admin/cloudflare/settings"),
    ]);
    setZone(detail.zone);
    setRecords(detail.records ?? []);
    setWarnings(detail.warnings ?? []);
    setModuleOn(Boolean(settings.enabled));
  }

  useEffect(() => {
    void load().catch((err: unknown) => setError(err instanceof Error ? err.message : t("cf.errors.records")));
  }, [zoneId]);

  async function onSync() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await apiPost(`/api/admin/cloudflare/zones/${zoneId}/sync`, {});
      await load();
      setNotice(t("cf.record.synced"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.recordSync"));
    } finally {
      setBusy(false);
    }
  }

  async function onCreate() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const payload: Record<string, unknown> = {
        type: recordType,
        name,
        content,
        ttl: Number(ttl),
      };
      if (recordType === "A" || recordType === "AAAA" || recordType === "CNAME") {
        payload.proxied = proxied;
      }
      if (recordType === "MX") {
        payload.priority = Number(priority);
      }
      await apiPost(`/api/admin/cloudflare/zones/${zoneId}/records`, payload);
      setName("");
      setContent("");
      await load();
      setNotice(t("cf.record.added"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.record"));
    } finally {
      setBusy(false);
    }
  }

  async function onDismiss(id: number) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await apiPost(`/api/admin/cloudflare/warnings/${id}/dismiss`, {});
      await load();
      setNotice(t("cf.record.dismissed"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.dismiss"));
    } finally {
      setBusy(false);
    }
  }

  const proxyable = recordType === "A" || recordType === "AAAA" || recordType === "CNAME";
  const plan = [zone?.plan_name, zone?.plan_legacy_id].filter(Boolean).join(" · ") || "-";

  return (
    <div>
      <PageHeader
        title={zone?.name || t("cf.title")}
        rightSlot={
          <div className="inline-actions">
            <button className="btn btn-secondary" onClick={() => navigate("/infrastructure/cloudflare")}>{t("cf.record.back")}</button>
            <button className="btn btn-secondary" onClick={() => void onSync()} disabled={busy || !moduleOn}>{t("cf.record.sync")}</button>
          </div>
        }
      />
      {error ? <p className="error-text">{error}</p> : null}
      {notice ? <p className="page-note">{notice}</p> : null}
      <section className="card">
        <p className="page-note">{t("cf.record.lead")}</p>
        <p className="page-note">{moduleOn ? t("cf.on") : t("cf.off")}</p>
        <p>
          {zone?.status || "-"}{zone?.zone_type ? ` / ${zone.zone_type}` : ""} · {plan}
        </p>
        <p className="page-note">{(zone?.nameservers ?? []).join(", ") || "-"}</p>
        {zone?.status === "pending" ? <p className="page-note">{t("cf.zone.pendingShort")}</p> : null}
      </section>

      {warnings.length > 0 ? (
        <section className="card">
          <h2>{t("cf.record.warnings")}</h2>
          {warnings.map((item) => (
            <div key={item.id} className="inline-actions">
              <p className="error-text">
                {item.kind === "deleted"
                  ? t("cf.record.warningDeleted", { name: item.name })
                  : t("cf.record.warningChanged", { name: item.name })}
                {item.links && item.links.length > 0 ? ` (${item.links.map((link) => link.label).join(", ")})` : ""}
              </p>
              <button className="btn btn-secondary" onClick={() => void onDismiss(item.id)} disabled={busy}>{t("cf.record.dismiss")}</button>
            </div>
          ))}
        </section>
      ) : null}

      <section className="card">
        <h2>{t("cf.record.createTitle")}</h2>
        <div className="inline-actions">
          <select value={recordType} onChange={(e) => setRecordType(e.target.value)} disabled={busy || !moduleOn}>
            {recordTypes.map((item) => <option key={item} value={item}>{item}</option>)}
          </select>
          <input placeholder={t("cf.record.name")} value={name} onChange={(e) => setName(e.target.value)} disabled={busy || !moduleOn} />
          <input placeholder={t("cf.record.content")} value={content} onChange={(e) => setContent(e.target.value)} disabled={busy || !moduleOn} />
          <input placeholder={t("cf.record.ttl")} value={ttl} onChange={(e) => setTtl(e.target.value)} disabled={busy || !moduleOn} />
          {proxyable ? (
            <label>
              <input type="checkbox" checked={proxied} onChange={(e) => setProxied(e.target.checked)} disabled={busy || !moduleOn} /> {t("cf.record.proxied")}
            </label>
          ) : null}
          {recordType === "MX" ? (
            <input placeholder={t("cf.record.priority")} value={priority} onChange={(e) => setPriority(e.target.value)} disabled={busy || !moduleOn} />
          ) : null}
          <button className="btn btn-primary" onClick={() => void onCreate()} disabled={busy || !moduleOn || !name.trim() || !content.trim()}>
            {t("cf.record.add")}
          </button>
        </div>
        <p className="page-note">{t("cf.record.nameHint")} {t("cf.record.ttlHint")}</p>
      </section>

      <section className="card">
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{t("cf.col.type")}</th>
                <th>{t("cf.col.name")}</th>
                <th>{t("cf.col.value")}</th>
                <th>{t("cf.col.ttl")}</th>
                <th>{t("cf.col.proxy")}</th>
                <th>{t("cf.col.links")}</th>
              </tr>
            </thead>
            <tbody>
              {records.length === 0 ? (
                <tr>
                  <td colSpan={6} className="muted-row">{t("cf.record.empty")}</td>
                </tr>
              ) : (
                records.map((item) => (
                  <tr key={item.id} className={item.status === "missing_remote" ? "muted-row" : undefined}>
                    <td>{item.type}</td>
                    <td>
                      {item.name}
                      {item.status === "missing_remote" ? <div>{t("cf.record.missing")}</div> : null}
                    </td>
                    <td>{item.content}{item.priority != null ? ` (${item.priority})` : ""}</td>
                    <td>{item.ttl}</td>
                    <td>{item.proxied == null ? "-" : item.proxied ? t("cf.record.proxyOn") : t("cf.record.proxyOff")}</td>
                    <td>{(item.links ?? []).map((link) => link.label).join(", ") || "-"}</td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}
