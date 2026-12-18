import { useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { useI18n } from "../i18n";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";

type CFSSL = { mode: string; automatic: string; editable: boolean };
const sslModes = ["off", "flexible", "full", "strict"];
type CFCacheRule = {
  id: string;
  description: string;
  expression: string;
  enabled: boolean;
  cache: boolean | null;
  edge_ttl: number;
  browser_mode: string;
  browser_ttl: number;
  editable: boolean;
};
const cacheMatches = ["all", "host", "path", "extension", "custom"];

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

type BulkPreviewRow = {
  id: number;
  name: string;
  type: string;
  before: string;
  after: string;
  links: string;
  skip: boolean;
};

export default function CloudflareZonePage() {
  const { zoneId = "" } = useParams();
  const navigate = useNavigate();
  const { t } = useI18n();
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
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
  const [editingID, setEditingID] = useState<number | null>(null);
  const [selected, setSelected] = useState<number[]>([]);
  const [bulkAction, setBulkAction] = useState("proxy_on");
  const [bulkTTL, setBulkTTL] = useState("1");
  const [preview, setPreview] = useState<BulkPreviewRow[] | null>(null);
  const [ssl, setSSL] = useState<CFSSL | null>(null);
  const [sslChoice, setSSLChoice] = useState("full");
  const [sslError, setSSLError] = useState("");
  const [cacheRules, setCacheRules] = useState<CFCacheRule[]>([]);
  const [cacheError, setCacheError] = useState("");
  const [cacheDescription, setCacheDescription] = useState("");
  const [cacheMatch, setCacheMatch] = useState("all");
  const [cacheHost, setCacheHost] = useState("");
  const [cachePath, setCachePath] = useState("/");
  const [cacheExtensions, setCacheExtensions] = useState("");
  const [cacheExpression, setCacheExpression] = useState("");
  const [cacheEligible, setCacheEligible] = useState(true);
  const [cacheEdge, setCacheEdge] = useState("");
  const [cacheBrowserMode, setCacheBrowserMode] = useState("respect_origin");
  const [cacheBrowserTTL, setCacheBrowserTTL] = useState("");
  const [cacheEnabled, setCacheEnabled] = useState(true);
  const [editingCacheID, setEditingCacheID] = useState<string | null>(null);
  const [purgeURLs, setPurgeURLs] = useState("");

  async function load() {
    const [detail, settings] = await Promise.all([
      apiGet<{ zone: CFZone; records: CFRecord[]; warnings: CFWarning[] }>(`/api/admin/cloudflare/zones/${zoneId}`),
      apiGet<CFSettings>("/api/admin/cloudflare/settings"),
    ]);
    setZone(detail.zone);
    setRecords(detail.records ?? []);
    setWarnings(detail.warnings ?? []);
    setModuleOn(Boolean(settings.enabled));
    if (settings.enabled) {
      try {
        const next = await apiGet<CFSSL>(`/api/admin/cloudflare/zones/${zoneId}/ssl`);
        setSSL(next);
        setSSLChoice(next.mode || "full");
        setSSLError("");
      } catch (err: unknown) {
        setSSL(null);
        setSSLError(err instanceof Error ? err.message : t("cf.errors.ssl"));
      }
      try {
        const cache = await apiGet<{ rules: CFCacheRule[] }>(`/api/admin/cloudflare/zones/${zoneId}/cache`);
        setCacheRules(cache.rules ?? []);
        setCacheError("");
      } catch (err: unknown) {
        setCacheRules([]);
        setCacheError(err instanceof Error ? err.message : t("cf.errors.cache"));
      }
    } else {
      setSSL(null);
      setSSLError("");
      setCacheRules([]);
      setCacheError("");
    }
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

  function recordPayload() {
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
    return payload;
  }

  function clearForm() {
    setEditingID(null);
    setName("");
    setContent("");
    setTtl("1");
    setProxied(false);
    setPriority("10");
    setRecordType("A");
  }

  function beginEdit(item: CFRecord) {
    setEditingID(item.id);
    setRecordType(item.type);
    setName(item.name);
    setContent(item.content);
    setTtl(String(item.ttl || 1));
    setProxied(Boolean(item.proxied));
    setPriority(String(item.priority ?? 10));
    setError("");
    setNotice("");
  }

  async function onCreate() {
    const proxyText = proxied ? t("cf.record.proxyOn") : t("cf.record.proxyOff");
    if (editingID != null) {
      const current = records.find((item) => item.id === editingID);
      const preview = [
        t("cf.record.confirmEdit", { type: recordType, name, content, ttl, proxy: proxyText }),
        current?.links && current.links.length > 0 ? t("cf.record.linkedWarn", { labels: current.links.map((link) => link.label).join(", ") }) : "",
      ].filter(Boolean).join(" ");
      if (!(await showConfirmDialog(preview, t("cf.record.edit")))) return;
    }
    setBusy(true);
    setError("");
    setNotice("");
    try {
      if (editingID != null) {
        await apiPatch(`/api/admin/cloudflare/zones/${zoneId}/records/${editingID}`, recordPayload());
        clearForm();
        await load();
        setNotice(t("cf.record.saved"));
      } else {
        await apiPost(`/api/admin/cloudflare/zones/${zoneId}/records`, recordPayload());
        clearForm();
        await load();
        setNotice(t("cf.record.added"));
      }
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.record"));
    } finally {
      setBusy(false);
    }
  }

  async function onDelete(item: CFRecord) {
    const preview = [
      t("cf.record.confirmDelete", { type: item.type, name: item.name, content: item.content }),
      item.links && item.links.length > 0
        ? t("cf.record.linkedWarn", { labels: item.links.map((link) => link.label).join(", ") })
        : t("cf.record.deleteNote"),
    ].join(" ");
    if (!(await showConfirmDialog(preview, t("cf.record.delete")))) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await apiDelete(`/api/admin/cloudflare/zones/${zoneId}/records/${item.id}`);
      if (editingID === item.id) clearForm();
      setSelected((curr) => curr.filter((id) => id !== item.id));
      setPreview(null);
      await load();
      setNotice(t("cf.record.deleted"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.record"));
    } finally {
      setBusy(false);
    }
  }

  function recordLine(item: CFRecord, ttl: number, proxy: boolean | null) {
    const proxyText = proxy == null ? "-" : proxy ? t("cf.record.proxyOn") : t("cf.record.proxyOff");
    return `${item.content}, TTL ${ttl}, proxy ${proxyText}`;
  }

  function buildPreview() {
    const rows: BulkPreviewRow[] = [];
    for (const id of selected) {
      const item = records.find((row) => row.id === id);
      if (!item || item.status !== "present") continue;
      const links = (item.links ?? []).map((link) => link.label).join(", ");
      const before = recordLine(item, item.ttl, item.proxied ?? null);
      const canProxy = item.type === "A" || item.type === "AAAA" || item.type === "CNAME";
      if (bulkAction === "delete") {
        rows.push({ id, name: item.name, type: item.type, before, after: t("cf.bulk.delete"), links, skip: false });
      } else if (bulkAction === "ttl") {
        rows.push({ id, name: item.name, type: item.type, before, after: recordLine(item, Number(bulkTTL) || 0, item.proxied ?? null), links, skip: false });
      } else {
        const next = bulkAction === "proxy_on";
        rows.push({
          id,
          name: item.name,
          type: item.type,
          before,
          after: canProxy ? recordLine(item, item.ttl, next) : t("cf.bulk.skipped"),
          links,
          skip: !canProxy,
        });
      }
    }
    setPreview(rows);
  }

  async function onBulk() {
    if (!preview || preview.length === 0) return;
    if (!(await showConfirmDialog(t("cf.bulk.confirm"), t("cf.bulk.title")))) return;
    const action = bulkAction === "delete" ? "delete" : bulkAction === "ttl" ? "ttl" : "proxy";
    const payload: Record<string, unknown> = { ids: preview.map((row) => row.id), action };
    if (action === "proxy") payload.proxied = bulkAction === "proxy_on";
    if (action === "ttl") payload.ttl = Number(bulkTTL);
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const resp = await apiPost<{ results: { ok: boolean; skipped: boolean; error?: string }[] }>(`/api/admin/cloudflare/zones/${zoneId}/records/bulk`, payload);
      const results = resp.results ?? [];
      const ok = results.filter((row) => row.ok).length;
      const skipped = results.filter((row) => row.skipped).length;
      const failed = results.length - ok - skipped;
      const failedText = results.filter((row) => row.error && !row.skipped).map((row) => row.error).join(" ");
      setSelected([]);
      setPreview(null);
      await load();
      setNotice(t("cf.bulk.done", { ok, failed, skipped }));
      if (failedText) setError(failedText);
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.record"));
    } finally {
      setBusy(false);
    }
  }

  function toggleSelected(id: number) {
    setPreview(null);
    setSelected((curr) => curr.includes(id) ? curr.filter((item) => item !== id) : [...curr, id]);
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

  async function onSaveSSL() {
    if (!ssl || sslChoice === ssl.mode) return;
    const text = [
      t("cf.ssl.confirm", { zone: zone?.name || "", from: t(`cf.ssl.mode.${ssl.mode}`), to: t(`cf.ssl.mode.${sslChoice}`) }),
      ssl.automatic === "auto" ? t("cf.ssl.confirmAutoOff") : "",
      sslChoice === "flexible" ? t("cf.ssl.flexible") : "",
    ].filter(Boolean).join(" ");
    if (!(await showConfirmDialog(text, t("cf.ssl.title")))) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const next = await apiPatch<CFSSL>(`/api/admin/cloudflare/zones/${zoneId}/ssl`, { mode: sslChoice });
      setSSL(next);
      setSSLChoice(next.mode || sslChoice);
      setNotice(t("cf.ssl.saved"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.ssl"));
    } finally {
      setBusy(false);
    }
  }

  async function onSSLAutomatic() {
    if (!ssl) return;
    const nextAuto = ssl.automatic === "auto" ? "custom" : "auto";
    const text = nextAuto === "custom" ? t("cf.ssl.confirmAutoOff") : t("cf.ssl.confirmAutoOn");
    if (!(await showConfirmDialog(text, t("cf.ssl.title")))) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const next = await apiPatch<CFSSL>(`/api/admin/cloudflare/zones/${zoneId}/ssl`, { automatic: nextAuto });
      setSSL(next);
      setSSLChoice(next.mode || sslChoice);
      setNotice(t("cf.ssl.saved"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.ssl"));
    } finally {
      setBusy(false);
    }
  }

  function clearCacheForm() {
    setEditingCacheID(null);
    setCacheDescription("");
    setCacheMatch("all");
    setCacheHost("");
    setCachePath("/");
    setCacheExtensions("");
    setCacheExpression("");
    setCacheEligible(true);
    setCacheEdge("");
    setCacheBrowserMode("respect_origin");
    setCacheBrowserTTL("");
    setCacheEnabled(true);
  }

  function beginCacheEdit(rule: CFCacheRule) {
    if (!rule.editable) return;
    setEditingCacheID(rule.id);
    setCacheDescription(rule.description || "");
    setCacheMatch("custom");
    setCacheExpression(rule.expression || "");
    setCacheEligible(rule.cache !== false);
    setCacheEdge(rule.edge_ttl > 0 ? String(rule.edge_ttl) : "");
    setCacheBrowserMode(rule.browser_mode || "respect_origin");
    setCacheBrowserTTL(rule.browser_mode === "override" ? String(rule.browser_ttl) : "");
    setCacheEnabled(rule.enabled);
  }

  function cachePayload() {
    const body: Record<string, unknown> = {
      description: cacheDescription.trim(),
      enabled: cacheEnabled,
      match: editingCacheID ? "custom" : cacheMatch,
      host: cacheHost.trim(),
      path: cachePath.trim(),
      extensions: cacheExtensions.trim(),
      expression: cacheExpression.trim(),
      cache: cacheEligible,
      browser_mode: cacheBrowserMode,
    };
    if (/^\d+$/.test(cacheEdge) && Number(cacheEdge) > 0) body.edge_ttl = Number(cacheEdge);
    if (cacheBrowserMode === "override" && /^\d+$/.test(cacheBrowserTTL)) body.browser_ttl = Number(cacheBrowserTTL);
    return body;
  }

  const cacheMatchReady = editingCacheID != null || cacheMatch === "custom"
    ? cacheExpression.trim() !== ""
    : cacheMatch === "host"
      ? cacheHost.trim() !== ""
      : cacheMatch === "path"
        ? cachePath.trim().startsWith("/")
        : cacheMatch === "extension"
          ? cacheExtensions.trim() !== ""
          : true;
  const cacheReady = cacheMatchReady
    && (cacheEdge.trim() === "" || /^\d+$/.test(cacheEdge))
    && (!cacheEligible || cacheBrowserMode !== "override" || /^\d+$/.test(cacheBrowserTTL));

  async function onSaveCache() {
    if (!cacheReady) return;
    const summary = cacheEligible ? t("cf.cache.eligible") : t("cf.cache.bypass");
    const text = [t("cf.cache.confirm", { zone: zone?.name || "", summary }), t("cf.cache.proxyOnly")].join(" ");
    if (!(await showConfirmDialog(text, t("cf.cache.title")))) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      if (editingCacheID) {
        await apiPatch(`/api/admin/cloudflare/zones/${zoneId}/cache/rules/${editingCacheID}`, cachePayload());
      } else {
        await apiPost(`/api/admin/cloudflare/zones/${zoneId}/cache/rules`, cachePayload());
      }
      clearCacheForm();
      await load();
      setNotice(t("cf.cache.saved"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.cache"));
    } finally {
      setBusy(false);
    }
  }

  async function onDeleteCache(rule: CFCacheRule) {
    const text = t("cf.cache.confirmDelete", { name: rule.description || rule.expression });
    if (!(await showConfirmDialog(text, t("cf.cache.title")))) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await apiDelete(`/api/admin/cloudflare/zones/${zoneId}/cache/rules/${rule.id}`);
      if (editingCacheID === rule.id) clearCacheForm();
      await load();
      setNotice(t("cf.cache.deleted"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.cache"));
    } finally {
      setBusy(false);
    }
  }

  async function onPurgeFiles() {
    const files = purgeURLs.split(/\r?\n/).map((item) => item.trim()).filter(Boolean);
    if (files.length === 0) return;
    const text = t("cf.cache.confirmFiles", { count: String(files.length) });
    if (!(await showConfirmDialog(text, t("cf.cache.title")))) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await apiPost(`/api/admin/cloudflare/zones/${zoneId}/cache/purge`, { files });
      setPurgeURLs("");
      setNotice(t("cf.cache.purged"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.cache"));
    } finally {
      setBusy(false);
    }
  }

  async function onPurgeEverything() {
    const text = t("cf.cache.confirmEverything", { zone: zone?.name || "" });
    if (!(await showConfirmDialog(text, t("cf.cache.title")))) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await apiPost(`/api/admin/cloudflare/zones/${zoneId}/cache/purge`, { everything: true });
      setNotice(t("cf.cache.purged"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.cache"));
    } finally {
      setBusy(false);
    }
  }

  function cacheBrowserLabel(rule: CFCacheRule) {
    if (rule.browser_mode === "override") return String(rule.browser_ttl);
    if (rule.browser_mode === "bypass" || rule.browser_mode === "respect_origin") return t(`cf.cache.browser.${rule.browser_mode}`);
    return rule.browser_mode || "-";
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

      <section className="card">
        <h2>{t("cf.ssl.title")}</h2>
        <p className="page-note">{t("cf.ssl.lead")}</p>
        {ssl ? (
          <>
            <p>{t("cf.ssl.now", { mode: t(`cf.ssl.mode.${ssl.mode}`) })}</p>
            <p className="page-note">{ssl.automatic === "auto" ? t("cf.ssl.autoOn") : t("cf.ssl.autoOff")}</p>
            {ssl.editable ? null : <p className="error-text">{t("cf.ssl.locked")}</p>}
            <div className="inline-actions">
              <select value={sslChoice} onChange={(e) => setSSLChoice(e.target.value)} disabled={busy || !moduleOn || !ssl.editable}>
                {sslModes.map((item) => <option key={item} value={item}>{t(`cf.ssl.mode.${item}`)}</option>)}
              </select>
              <button className="btn btn-primary" onClick={() => void onSaveSSL()} disabled={busy || !moduleOn || !ssl.editable || sslChoice === ssl.mode}>{t("cf.ssl.save")}</button>
              {ssl.automatic === "auto" || ssl.automatic === "custom" ? (
                <button className="btn btn-secondary" onClick={() => void onSSLAutomatic()} disabled={busy || !moduleOn || !ssl.editable}>
                  {ssl.automatic === "auto" ? t("cf.ssl.stopAuto") : t("cf.ssl.startAuto")}
                </button>
              ) : null}
            </div>
            {sslChoice === "flexible" ? <p className="error-text">{t("cf.ssl.flexible")}</p> : null}
          </>
        ) : (
          <p className="page-note">{sslError || (moduleOn ? "" : t("cf.off"))}</p>
        )}
      </section>

      <section className="card">
        <h2>{t("cf.cache.title")}</h2>
        <p className="page-note">{t("cf.cache.lead")}</p>
        {cacheError ? <p className="error-text">{cacheError}</p> : null}
        {moduleOn ? (
          <>
            <div className="inline-actions">
              <input placeholder={t("cf.cache.description")} value={cacheDescription} onChange={(e) => setCacheDescription(e.target.value)} disabled={busy} />
              {editingCacheID == null ? (
                <select value={cacheMatch} onChange={(e) => setCacheMatch(e.target.value)} disabled={busy}>
                  {cacheMatches.map((item) => <option key={item} value={item}>{t(`cf.cache.match.${item}`)}</option>)}
                </select>
              ) : null}
              {editingCacheID == null && cacheMatch === "host" ? (
                <input placeholder={t("cf.cache.host")} value={cacheHost} onChange={(e) => setCacheHost(e.target.value)} disabled={busy} />
              ) : null}
              {editingCacheID == null && cacheMatch === "path" ? (
                <input placeholder={t("cf.cache.path")} value={cachePath} onChange={(e) => setCachePath(e.target.value)} disabled={busy} />
              ) : null}
              {editingCacheID == null && cacheMatch === "extension" ? (
                <input placeholder={t("cf.cache.extensionsHint")} value={cacheExtensions} onChange={(e) => setCacheExtensions(e.target.value)} disabled={busy} />
              ) : null}
              {editingCacheID != null || cacheMatch === "custom" ? (
                <input placeholder={t("cf.cache.expression")} value={cacheExpression} onChange={(e) => setCacheExpression(e.target.value)} disabled={busy} />
              ) : null}
              <label>
                <input type="checkbox" checked={cacheEligible} onChange={(e) => setCacheEligible(e.target.checked)} disabled={busy} /> {t("cf.cache.eligible")}
              </label>
              <label>
                <input type="checkbox" checked={cacheEnabled} onChange={(e) => setCacheEnabled(e.target.checked)} disabled={busy} /> {t("cf.cache.enabled")}
              </label>
              {cacheEligible ? (
                <input placeholder={t("cf.cache.edge")} value={cacheEdge} onChange={(e) => setCacheEdge(e.target.value)} disabled={busy} />
              ) : null}
              {cacheEligible ? (
                <select value={cacheBrowserMode} onChange={(e) => setCacheBrowserMode(e.target.value)} disabled={busy}>
                  <option value="respect_origin">{t("cf.cache.browser.respect_origin")}</option>
                  <option value="bypass">{t("cf.cache.browser.bypass")}</option>
                  <option value="override">{t("cf.cache.browser.override")}</option>
                </select>
              ) : null}
              {cacheEligible && cacheBrowserMode === "override" ? (
                <input placeholder={t("cf.cache.browserTTL")} value={cacheBrowserTTL} onChange={(e) => setCacheBrowserTTL(e.target.value)} disabled={busy} />
              ) : null}
              <button className="btn btn-primary" onClick={() => void onSaveCache()} disabled={busy || !cacheReady}>{editingCacheID == null ? t("cf.cache.add") : t("cf.cache.save")}</button>
              {editingCacheID != null ? (
                <button className="btn btn-secondary" onClick={clearCacheForm} disabled={busy}>{t("cf.cache.cancel")}</button>
              ) : null}
            </div>
            <p className="page-note">{t("cf.cache.edgeHint")}</p>
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>{t("cf.cache.description")}</th>
                    <th>{t("cf.cache.expression")}</th>
                    <th>{t("cf.cache.eligible")}</th>
                    <th>{t("cf.cache.edge")}</th>
                    <th>{t("cf.cache.browser")}</th>
                    <th>{t("cf.cache.enabled")}</th>
                    <th>{t("cf.col.actions")}</th>
                  </tr>
                </thead>
                <tbody>
                  {cacheRules.length === 0 ? (
                    <tr>
                      <td colSpan={7} className="muted-row">{t("cf.cache.empty")}</td>
                    </tr>
                  ) : cacheRules.map((rule) => (
                    <tr key={rule.id}>
                      <td>{rule.description || "-"}</td>
                      <td>{rule.expression}</td>
                      <td>{rule.cache == null ? "-" : rule.cache ? t("cf.cache.eligible") : t("cf.cache.bypass")}</td>
                      <td>{rule.edge_ttl > 0 ? rule.edge_ttl : t("cf.cache.respect")}</td>
                      <td>{cacheBrowserLabel(rule)}</td>
                      <td>{rule.enabled ? t("cf.cache.on") : t("cf.cache.offRule")}</td>
                      <td>
                        <div className="inline-actions">
                          {rule.editable ? (
                            <button className="btn btn-secondary" onClick={() => beginCacheEdit(rule)} disabled={busy}>{t("cf.cache.edit")}</button>
                          ) : <span className="error-text">{t("cf.cache.locked")}</span>}
                          <button className="btn btn-danger" onClick={() => void onDeleteCache(rule)} disabled={busy}>{t("cf.cache.delete")}</button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="inline-actions">
              <textarea placeholder={t("cf.cache.purgeHint")} value={purgeURLs} onChange={(e) => setPurgeURLs(e.target.value)} disabled={busy} rows={3} />
              <button className="btn btn-secondary" onClick={() => void onPurgeFiles()} disabled={busy || purgeURLs.trim() === ""}>{t("cf.cache.purgeFiles")}</button>
              <button className="btn btn-danger" onClick={() => void onPurgeEverything()} disabled={busy}>{t("cf.cache.purgeEverything")}</button>
            </div>
          </>
        ) : (
          <p className="page-note">{t("cf.off")}</p>
        )}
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
        <h2>{editingID == null ? t("cf.record.createTitle") : t("cf.record.edit")}</h2>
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
            {editingID == null ? t("cf.record.add") : t("cf.record.save")}
          </button>
          {editingID != null ? (
            <button className="btn btn-secondary" onClick={clearForm} disabled={busy}>{t("cf.record.cancel")}</button>
          ) : null}
        </div>
        <p className="page-note">{t("cf.record.nameHint")} {t("cf.record.ttlHint")}</p>
      </section>

      <section className="card">
        <h2>{t("cf.bulk.title")}</h2>
        <div className="inline-actions">
          <select value={bulkAction} onChange={(e) => { setBulkAction(e.target.value); setPreview(null); }} disabled={busy || !moduleOn}>
            <option value="proxy_on">{t("cf.bulk.proxyOn")}</option>
            <option value="proxy_off">{t("cf.bulk.proxyOff")}</option>
            <option value="ttl">{t("cf.bulk.ttl")}</option>
            <option value="delete">{t("cf.bulk.delete")}</option>
          </select>
          {bulkAction === "ttl" ? (
            <input value={bulkTTL} onChange={(e) => { setBulkTTL(e.target.value); setPreview(null); }} disabled={busy || !moduleOn} />
          ) : null}
          <button className="btn btn-secondary" onClick={buildPreview} disabled={busy || !moduleOn || selected.length === 0}>{t("cf.bulk.preview")}</button>
          <button className="btn btn-primary" onClick={() => void onBulk()} disabled={busy || !moduleOn || !preview || preview.length === 0}>{t("cf.bulk.apply")}</button>
        </div>
        <p className="page-note">{t("cf.bulk.note")}</p>
        {preview && preview.length > 0 ? (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>{t("cf.col.type")}</th>
                  <th>{t("cf.col.name")}</th>
                  <th>{t("cf.bulk.before")}</th>
                  <th>{t("cf.bulk.after")}</th>
                  <th>{t("cf.col.links")}</th>
                </tr>
              </thead>
              <tbody>
                {preview.map((row) => (
                  <tr key={row.id}>
                    <td>{row.type}</td>
                    <td>{row.name}</td>
                    <td>{row.before}</td>
                    <td>{row.after}</td>
                    <td>{row.links || "-"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : null}
      </section>

      <section className="card">
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th></th>
                <th>{t("cf.col.type")}</th>
                <th>{t("cf.col.name")}</th>
                <th>{t("cf.col.value")}</th>
                <th>{t("cf.col.ttl")}</th>
                <th>{t("cf.col.proxy")}</th>
                <th>{t("cf.col.links")}</th>
                <th>{t("cf.col.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {records.length === 0 ? (
                <tr>
                  <td colSpan={8} className="muted-row">{t("cf.record.empty")}</td>
                </tr>
              ) : (
                records.map((item) => (
                  <tr key={item.id} className={item.status === "missing_remote" ? "muted-row" : undefined}>
                    <td>
                      {item.status === "present" ? (
                        <input type="checkbox" checked={selected.includes(item.id)} onChange={() => toggleSelected(item.id)} disabled={busy || !moduleOn} />
                      ) : null}
                    </td>
                    <td>{item.type}</td>
                    <td>
                      {item.name}
                      {item.status === "missing_remote" ? <div>{t("cf.record.missing")}</div> : null}
                    </td>
                    <td>{item.content}{item.priority != null ? ` (${item.priority})` : ""}</td>
                    <td>{item.ttl}</td>
                    <td>{item.proxied == null ? "-" : item.proxied ? t("cf.record.proxyOn") : t("cf.record.proxyOff")}</td>
                    <td>{(item.links ?? []).map((link) => link.label).join(", ") || "-"}</td>
                    <td>
                      {item.status === "present" ? (
                        <div className="inline-actions">
                          <button className="btn btn-secondary" onClick={() => beginEdit(item)} disabled={busy || !moduleOn}>{t("cf.record.edit")}</button>
                          <button className="btn btn-danger" onClick={() => void onDelete(item)} disabled={busy || !moduleOn}>{t("cf.record.delete")}</button>
                        </div>
                      ) : "-"}
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </section>
      {dialogElement}
    </div>
  );
}
