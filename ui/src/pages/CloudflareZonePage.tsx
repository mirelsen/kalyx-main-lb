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
type CFFirewallRule = {
  id: string;
  description: string;
  expression: string;
  action: string;
  enabled: boolean;
  editable: boolean;
  period: number;
  requests: number;
  mitigation: number;
};
type CFSecurity = {
  level: string;
  editable: boolean;
  rules: CFFirewallRule[];
  rules_error: string;
  rates: CFFirewallRule[];
  rates_error: string;
};
const securityLevels = ["off", "essentially_off", "low", "medium", "high", "under_attack"];
const securityActions = ["block", "managed_challenge", "js_challenge", "challenge"];
const securityMatches = ["path", "host", "verified_bot", "not_verified_bot", "custom"];
const ratePeriods = ["10", "15", "20", "30", "40", "45", "60", "90", "120", "180", "240", "300", "480", "600", "900", "1200", "1800", "2400", "3600", "65535", "86400"];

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
type CFNode = { id: number; name: string };
type CFStat = {
  captured_at?: string;
  requests: number;
  bytes: number;
  threats: number;
  cached_requests: number;
  uniques: number;
  firewall_events: number;
  window: string;
  error: string;
};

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
  const [security, setSecurity] = useState<CFSecurity | null>(null);
  const [securityChoice, setSecurityChoice] = useState("medium");
  const [securityError, setSecurityError] = useState("");
  const [wafDescription, setWafDescription] = useState("");
  const [wafMatch, setWafMatch] = useState("path");
  const [wafHost, setWafHost] = useState("");
  const [wafPath, setWafPath] = useState("");
  const [wafExpression, setWafExpression] = useState("");
  const [wafAction, setWafAction] = useState("block");
  const [wafEnabled, setWafEnabled] = useState(true);
  const [editingWAF, setEditingWAF] = useState<string | null>(null);
  const [rateDescription, setRateDescription] = useState("");
  const [rateMatch, setRateMatch] = useState("path");
  const [rateHost, setRateHost] = useState("");
  const [ratePath, setRatePath] = useState("");
  const [rateExpression, setRateExpression] = useState("");
  const [rateAction, setRateAction] = useState("block");
  const [rateEnabled, setRateEnabled] = useState(true);
  const [ratePeriod, setRatePeriod] = useState("10");
  const [rateRequests, setRateRequests] = useState("");
  const [rateMitigation, setRateMitigation] = useState("10");
  const [editingRate, setEditingRate] = useState<string | null>(null);
  const [nodes, setNodes] = useState<CFNode[]>([]);
  const [poolPick, setPoolPick] = useState<CFRecord | null>(null);
  const [poolChoice, setPoolChoice] = useState("main");
  const [stat, setStat] = useState<CFStat | null>(null);
  const [statError, setStatError] = useState("");

  async function load() {
    const [detail, settings] = await Promise.all([
      apiGet<{ zone: CFZone; records: CFRecord[]; warnings: CFWarning[]; nodes?: CFNode[] }>(`/api/admin/cloudflare/zones/${zoneId}`),
      apiGet<CFSettings>("/api/admin/cloudflare/settings"),
    ]);
    setZone(detail.zone);
    setRecords(detail.records ?? []);
    setWarnings(detail.warnings ?? []);
    setNodes(detail.nodes ?? []);
    setModuleOn(Boolean(settings.enabled));
    try {
      const next = await apiGet<CFStat>(`/api/admin/cloudflare/zones/${zoneId}/stats`);
      setStat(next);
      setStatError("");
    } catch (err: unknown) {
      setStatError(err instanceof Error ? err.message : t("cf.errors.load"));
    }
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
      try {
        const next = await apiGet<CFSecurity>(`/api/admin/cloudflare/zones/${zoneId}/security`);
        setSecurity({ ...next, rules: next.rules ?? [], rates: next.rates ?? [] });
        setSecurityChoice(next.level || "medium");
        setSecurityError("");
      } catch (err: unknown) {
        setSecurity(null);
        setSecurityError(err instanceof Error ? err.message : t("cf.errors.security"));
      }
    } else {
      setSSL(null);
      setSSLError("");
      setCacheRules([]);
      setCacheError("");
      setSecurity(null);
      setSecurityError("");
    }
  }

  useEffect(() => {
    void load().catch((err: unknown) => setError(err instanceof Error ? err.message : t("cf.errors.records")));
  }, [zoneId]);

  async function onRefreshStats() {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const next = await apiPost<CFStat>(`/api/admin/cloudflare/zones/${zoneId}/stats`, {});
      setStat(next);
      setStatError("");
    } catch (err: unknown) {
      setStatError(err instanceof Error ? err.message : t("cf.errors.load"));
    } finally {
      setBusy(false);
    }
  }

  function canPool(item: CFRecord) {
    return item.status === "present" && (item.type === "A" || item.type === "AAAA" || item.type === "CNAME");
  }

  function openPoolPicker(item: CFRecord) {
    setPoolChoice("main");
    setPoolPick(item);
  }

  function poolChoiceLabel(choice: string) {
    if (choice === "main") return t("cf.pool.main");
    return nodes.find((node) => String(node.id) === choice)?.name || choice;
  }

  async function submitPoolPick() {
    const item = poolPick;
    const choice = poolChoice;
    if (!item) return;
    setPoolPick(null);
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const body = choice === "main" ? { target: "main" } : { target: "lb", lb_node_id: Number(choice) };
      await apiPost(`/api/admin/cloudflare/zones/${zoneId}/records/${item.id}/pool`, body);
      await load();
      setNotice(t("cf.pool.added"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.load"));
    } finally {
      setBusy(false);
    }
  }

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

  function securityMatchReady(match: string, host: string, path: string, expression: string, editing: string | null) {
    if (editing != null || match === "custom") return expression.trim() !== "";
    if (match === "host") return host.trim() !== "";
    if (match === "path") return path.trim().startsWith("/") && path.trim().length > 1;
    return match === "verified_bot" || match === "not_verified_bot";
  }

  function clearWAFForm() {
    setEditingWAF(null);
    setWafDescription("");
    setWafMatch("path");
    setWafHost("");
    setWafPath("");
    setWafExpression("");
    setWafAction("block");
    setWafEnabled(true);
  }

  function clearRateForm() {
    setEditingRate(null);
    setRateDescription("");
    setRateMatch("path");
    setRateHost("");
    setRatePath("");
    setRateExpression("");
    setRateAction("block");
    setRateEnabled(true);
    setRatePeriod("10");
    setRateRequests("");
    setRateMitigation("10");
  }

  function beginWAFEdit(rule: CFFirewallRule) {
    if (!rule.editable) return;
    setEditingWAF(rule.id);
    setWafDescription(rule.description || "");
    setWafMatch("custom");
    setWafExpression(rule.expression || "");
    setWafAction(securityActions.includes(rule.action) ? rule.action : "block");
    setWafEnabled(rule.enabled);
  }

  function beginRateEdit(rule: CFFirewallRule) {
    if (!rule.editable) return;
    setEditingRate(rule.id);
    setRateDescription(rule.description || "");
    setRateMatch("custom");
    setRateExpression(rule.expression || "");
    setRateAction(securityActions.includes(rule.action) ? rule.action : "block");
    setRateEnabled(rule.enabled);
    setRatePeriod(rule.period > 0 ? String(rule.period) : "10");
    setRateRequests(rule.requests > 0 ? String(rule.requests) : "");
    setRateMitigation(rule.mitigation > 0 ? String(rule.mitigation) : "10");
  }

  function rulePayload(kind: "rules" | "rates") {
    const editing = kind === "rules" ? editingWAF : editingRate;
    const body: Record<string, unknown> = {
      description: (kind === "rules" ? wafDescription : rateDescription).trim(),
      enabled: kind === "rules" ? wafEnabled : rateEnabled,
      match: editing ? "custom" : (kind === "rules" ? wafMatch : rateMatch),
      host: (kind === "rules" ? wafHost : rateHost).trim(),
      path: (kind === "rules" ? wafPath : ratePath).trim(),
      expression: (kind === "rules" ? wafExpression : rateExpression).trim(),
      action: kind === "rules" ? wafAction : rateAction,
    };
    if (kind === "rates") {
      body.period = Number(ratePeriod);
      body.requests = Number(rateRequests);
      if (rateAction === "block") body.mitigation = Number(rateMitigation);
    }
    return body;
  }

  async function onSaveSecurity() {
    if (!security || securityChoice === security.level) return;
    const text = [
      t("cf.security.confirm", { zone: zone?.name || "", from: t(`cf.security.level.${security.level}`), to: t(`cf.security.level.${securityChoice}`) }),
      securityChoice === "under_attack" ? t("cf.security.underAttack") : "",
    ].filter(Boolean).join(" ");
    if (!(await showConfirmDialog(text, t("cf.security.title")))) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const next = await apiPatch<{ level: string; editable: boolean }>(`/api/admin/cloudflare/zones/${zoneId}/security`, { level: securityChoice });
      setSecurity((curr) => curr ? { ...curr, level: next.level, editable: next.editable } : curr);
      setSecurityChoice(next.level || securityChoice);
      setNotice(t("cf.security.saved"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.security"));
    } finally {
      setBusy(false);
    }
  }

  async function onSaveFirewall(kind: "rules" | "rates") {
    const action = kind === "rules" ? wafAction : rateAction;
    const expression = kind === "rules" ? wafExpression : rateExpression;
    const match = kind === "rules" ? wafMatch : rateMatch;
    const path = kind === "rules" ? wafPath : ratePath;
    const editing = kind === "rules" ? editingWAF : editingRate;
    const shown = editing || match === "custom" ? expression.trim() : match === "path" ? path.trim() : t(`cf.security.match.${match}`);
    const text = [
      kind === "rates"
        ? t("cf.security.confirmRate", { action: t(`cf.security.action.${action}`), requests: rateRequests, period: ratePeriod })
        : t("cf.security.confirmRule", { action: t(`cf.security.action.${action}`), match: shown }),
      expression.trim() === "true" ? t("cf.security.blockAll") : "",
      action === "block" ? "" : t("cf.security.challenge"),
      t("cf.security.proxyOnly"),
    ].filter(Boolean).join(" ");
    if (!(await showConfirmDialog(text, t("cf.security.title")))) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const pathName = kind === "rules" ? "rules" : "rates";
      if (editing) {
        await apiPatch(`/api/admin/cloudflare/zones/${zoneId}/security/${pathName}/${editing}`, rulePayload(kind));
      } else {
        await apiPost(`/api/admin/cloudflare/zones/${zoneId}/security/${pathName}`, rulePayload(kind));
      }
      if (kind === "rules") clearWAFForm();
      else clearRateForm();
      await load();
      setNotice(t("cf.security.savedRule"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.security"));
    } finally {
      setBusy(false);
    }
  }

  async function onDeleteFirewall(kind: "rules" | "rates", rule: CFFirewallRule) {
    const text = t("cf.security.confirmDelete", { name: rule.description || rule.expression });
    if (!(await showConfirmDialog(text, t("cf.security.title")))) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await apiDelete(`/api/admin/cloudflare/zones/${zoneId}/security/${kind}/${rule.id}`);
      if (kind === "rules" && editingWAF === rule.id) clearWAFForm();
      if (kind === "rates" && editingRate === rule.id) clearRateForm();
      await load();
      setNotice(t("cf.security.deleted"));
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t("cf.errors.security"));
    } finally {
      setBusy(false);
    }
  }

  function actionLabel(action: string) {
    return securityActions.includes(action) ? t(`cf.security.action.${action}`) : action;
  }

  const wafReady = securityMatchReady(wafMatch, wafHost, wafPath, wafExpression, editingWAF);
  const rateReady = securityMatchReady(rateMatch, rateHost, ratePath, rateExpression, editingRate) && /^\d+$/.test(rateRequests) && Number(rateRequests) > 0;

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
        <h2>{t("cf.stats.title")}</h2>
        <p className="page-note">{t("cf.stats.lead")}</p>
        {stat?.error ? <p className="error-text">{stat.error}</p> : null}
        {statError ? <p className="error-text">{statError}</p> : null}
        {stat?.captured_at ? (
          <>
            <p className="page-note">{new Date(stat.captured_at).toLocaleString()}{stat.window ? ` · ${stat.window}` : ""}</p>
            <p>
              {t("cf.stats.requests")}: {Number(stat.requests || 0).toLocaleString()} · {t("cf.stats.bytes")}: {Number(stat.bytes || 0).toLocaleString()} · {t("cf.stats.cached")}: {Number(stat.cached_requests || 0).toLocaleString()}
            </p>
            <p>
              {t("cf.stats.threats")}: {Number(stat.threats || 0).toLocaleString()} · {t("cf.stats.uniques")}: {Number(stat.uniques || 0).toLocaleString()} · {t("cf.stats.firewall")}: {Number(stat.firewall_events || 0).toLocaleString()}
            </p>
          </>
        ) : (
          <p className="page-note">{t("cf.stats.empty")}</p>
        )}
        <div className="inline-actions">
          <button className="btn btn-secondary" onClick={() => void onRefreshStats()} disabled={busy || !moduleOn}>{t("cf.stats.refresh")}</button>
        </div>
        {moduleOn ? null : <p className="page-note">{t("cf.off")}</p>}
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

      <section className="card">
        <h2>{t("cf.security.title")}</h2>
        <p className="page-note">{t("cf.security.lead")}</p>
        {securityError ? <p className="error-text">{securityError}</p> : null}
        {security && moduleOn ? (
          <>
            <div className="inline-actions">
              <select value={securityChoice} onChange={(e) => setSecurityChoice(e.target.value)} disabled={busy || !security.editable}>
                {securityLevels.map((item) => <option key={item} value={item}>{t(`cf.security.level.${item}`)}</option>)}
              </select>
              <button className="btn btn-primary" onClick={() => void onSaveSecurity()} disabled={busy || !security.editable || securityChoice === security.level}>{t("cf.security.save")}</button>
            </div>
            {security.editable ? null : <p className="error-text">{t("cf.security.locked")}</p>}
            {securityChoice === "under_attack" || security.level === "under_attack" ? <p className="error-text">{t("cf.security.underAttack")}</p> : null}

            <h2>{t("cf.security.rules")}</h2>
            <p className="page-note">{t("cf.security.rulesLead")}</p>
            {security.rules_error ? <p className="error-text">{security.rules_error}</p> : null}
            <div className="inline-actions">
              <input placeholder={t("cf.cache.description")} value={wafDescription} onChange={(e) => setWafDescription(e.target.value)} disabled={busy} />
              {editingWAF == null ? (
                <select value={wafMatch} onChange={(e) => setWafMatch(e.target.value)} disabled={busy}>
                  {securityMatches.map((item) => <option key={item} value={item}>{t(`cf.security.match.${item}`)}</option>)}
                </select>
              ) : null}
              {editingWAF == null && wafMatch === "host" ? <input placeholder={t("cf.security.host")} value={wafHost} onChange={(e) => setWafHost(e.target.value)} disabled={busy} /> : null}
              {editingWAF == null && wafMatch === "path" ? <input placeholder={t("cf.security.path")} value={wafPath} onChange={(e) => setWafPath(e.target.value)} disabled={busy} /> : null}
              {editingWAF != null || wafMatch === "custom" ? <input placeholder={t("cf.security.expression")} value={wafExpression} onChange={(e) => setWafExpression(e.target.value)} disabled={busy} /> : null}
              <select value={wafAction} onChange={(e) => setWafAction(e.target.value)} disabled={busy}>
                {securityActions.map((item) => <option key={item} value={item}>{t(`cf.security.action.${item}`)}</option>)}
              </select>
              <label>
                <input type="checkbox" checked={wafEnabled} onChange={(e) => setWafEnabled(e.target.checked)} disabled={busy} /> {t("cf.cache.enabled")}
              </label>
              <button className="btn btn-primary" onClick={() => void onSaveFirewall("rules")} disabled={busy || !wafReady}>{editingWAF == null ? t("cf.security.add") : t("cf.security.saveRule")}</button>
              {editingWAF != null ? <button className="btn btn-secondary" onClick={clearWAFForm} disabled={busy}>{t("cf.cache.cancel")}</button> : null}
            </div>
            {wafAction !== "block" ? <p className="error-text">{t("cf.security.challenge")}</p> : null}
            {wafExpression.trim() === "true" ? <p className="error-text">{t("cf.security.blockAll")}</p> : null}
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>{t("cf.cache.description")}</th>
                    <th>{t("cf.security.expression")}</th>
                    <th>{t("cf.col.actions")}</th>
                    <th>{t("cf.cache.enabled")}</th>
                    <th></th>
                  </tr>
                </thead>
                <tbody>
                  {security.rules.length === 0 ? (
                    <tr><td colSpan={5} className="muted-row">{t("cf.security.empty")}</td></tr>
                  ) : security.rules.map((rule) => (
                    <tr key={rule.id}>
                      <td>{rule.description || "-"}</td>
                      <td>{rule.expression}</td>
                      <td>{actionLabel(rule.action)}</td>
                      <td>{rule.enabled ? t("cf.cache.on") : t("cf.cache.offRule")}</td>
                      <td>
                        <div className="inline-actions">
                          {rule.editable ? <button className="btn btn-secondary" onClick={() => beginWAFEdit(rule)} disabled={busy}>{t("cf.cache.edit")}</button> : <span className="error-text">{t("cf.security.ruleLocked")}</span>}
                          <button className="btn btn-danger" onClick={() => void onDeleteFirewall("rules", rule)} disabled={busy}>{t("cf.cache.delete")}</button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            <h2>{t("cf.security.rates")}</h2>
            <p className="page-note">{t("cf.security.ratesLead")}</p>
            {security.rates_error ? <p className="error-text">{security.rates_error}</p> : null}
            <div className="inline-actions">
              <input placeholder={t("cf.cache.description")} value={rateDescription} onChange={(e) => setRateDescription(e.target.value)} disabled={busy} />
              {editingRate == null ? (
                <select value={rateMatch} onChange={(e) => setRateMatch(e.target.value)} disabled={busy}>
                  {securityMatches.map((item) => <option key={item} value={item}>{t(`cf.security.match.${item}`)}</option>)}
                </select>
              ) : null}
              {editingRate == null && rateMatch === "host" ? <input placeholder={t("cf.security.host")} value={rateHost} onChange={(e) => setRateHost(e.target.value)} disabled={busy} /> : null}
              {editingRate == null && rateMatch === "path" ? <input placeholder={t("cf.security.path")} value={ratePath} onChange={(e) => setRatePath(e.target.value)} disabled={busy} /> : null}
              {editingRate != null || rateMatch === "custom" ? <input placeholder={t("cf.security.expression")} value={rateExpression} onChange={(e) => setRateExpression(e.target.value)} disabled={busy} /> : null}
              <input placeholder={t("cf.security.requests")} value={rateRequests} onChange={(e) => setRateRequests(e.target.value)} disabled={busy} />
              <label>{t("cf.security.period")}
                <select value={ratePeriod} onChange={(e) => setRatePeriod(e.target.value)} disabled={busy}>
                  {ratePeriods.map((item) => <option key={item} value={item}>{item}</option>)}
                </select>
              </label>
              <select value={rateAction} onChange={(e) => setRateAction(e.target.value)} disabled={busy}>
                {securityActions.map((item) => <option key={item} value={item}>{t(`cf.security.action.${item}`)}</option>)}
              </select>
              {rateAction === "block" ? (
                <label>{t("cf.security.mitigation")}
                  <select value={rateMitigation} onChange={(e) => setRateMitigation(e.target.value)} disabled={busy}>
                    {ratePeriods.map((item) => <option key={item} value={item}>{item}</option>)}
                  </select>
                </label>
              ) : null}
              <label>
                <input type="checkbox" checked={rateEnabled} onChange={(e) => setRateEnabled(e.target.checked)} disabled={busy} /> {t("cf.cache.enabled")}
              </label>
              <button className="btn btn-primary" onClick={() => void onSaveFirewall("rates")} disabled={busy || !rateReady}>{editingRate == null ? t("cf.security.add") : t("cf.security.saveRule")}</button>
              {editingRate != null ? <button className="btn btn-secondary" onClick={clearRateForm} disabled={busy}>{t("cf.cache.cancel")}</button> : null}
            </div>
            {rateAction !== "block" ? <p className="error-text">{t("cf.security.challenge")}</p> : null}
            {rateExpression.trim() === "true" ? <p className="error-text">{t("cf.security.blockAll")}</p> : null}
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>{t("cf.cache.description")}</th>
                    <th>{t("cf.security.expression")}</th>
                    <th>{t("cf.security.requests")}</th>
                    <th>{t("cf.col.actions")}</th>
                    <th></th>
                  </tr>
                </thead>
                <tbody>
                  {security.rates.length === 0 ? (
                    <tr><td colSpan={5} className="muted-row">{t("cf.security.empty")}</td></tr>
                  ) : security.rates.map((rule) => (
                    <tr key={rule.id}>
                      <td>{rule.description || "-"}</td>
                      <td>{rule.expression}</td>
                      <td>{rule.requests > 0 ? `${rule.requests} / ${rule.period}s` : "-"}</td>
                      <td>{actionLabel(rule.action)}</td>
                      <td>
                        <div className="inline-actions">
                          {rule.editable ? <button className="btn btn-secondary" onClick={() => beginRateEdit(rule)} disabled={busy}>{t("cf.cache.edit")}</button> : <span className="error-text">{t("cf.security.ruleLocked")}</span>}
                          <button className="btn btn-danger" onClick={() => void onDeleteFirewall("rates", rule)} disabled={busy}>{t("cf.cache.delete")}</button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        ) : (
          <p className="page-note">{moduleOn ? "" : t("cf.off")}</p>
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
        <h2>{t("cf.pool.title")}</h2>
        <p className="page-note">{t("cf.pool.lead")}</p>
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
                          {canPool(item) ? <button className="btn btn-secondary" onClick={() => openPoolPicker(item)} disabled={busy}>{t("cf.pool.add")}</button> : null}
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
      {poolPick ? (
        <div className="modal-overlay" onClick={() => setPoolPick(null)}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{t("cf.pool.title")}</h3>
            </div>
            <div className="modal-body">
              <p className="page-note">{t("cf.pool.choose")}</p>
              <select size={Math.min(nodes.length + 1, 8)} value={poolChoice} onChange={(e) => setPoolChoice(e.target.value)} style={{ width: "100%" }}>
                <option value="main">{t("cf.pool.main")}</option>
                {nodes.map((node) => <option key={node.id} value={String(node.id)}>{node.name || `LB ${node.id}`}</option>)}
              </select>
              <p className="page-note">{t("cf.pool.confirm", { host: poolPick.name, target: poolChoiceLabel(poolChoice) })}</p>
            </div>
            <div className="actions">
              <button className="btn btn-secondary" type="button" onClick={() => setPoolPick(null)}>{t("common.cancel")}</button>
              <button className="btn btn-primary" type="button" onClick={() => void submitPoolPick()} disabled={busy}>{t("cf.pool.add")}</button>
            </div>
          </section>
        </div>
      ) : null}
      {dialogElement}
    </div>
  );
}
