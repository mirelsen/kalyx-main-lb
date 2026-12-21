import { useEffect, useMemo, useState } from "react";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPost } from "../lib/api";
import { formatDateTimeUniversal, formatLogTime } from "../lib/datetime";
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
  status?: "active" | "expired" | "lifted" | string;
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

type GeoCountry = {
  code: string;
  name: string;
};

type GeoContinent = {
  code: string;
  name: string;
  countries: GeoCountry[];
};

type GatewayTrafficItem = {
  id: string;
  source: "main" | "lb";
  source_name: string;
  timestamp: string;
  ip: string;
  user: string;
  method: string;
  path: string;
  status: number;
  bytes: number;
  referer: string;
  user_agent: string;
  country?: string;
  asn?: number;
  isp?: string;
  is_stream_path: boolean;
};

type GatewayPathRedirectSettings = {
  enabled: boolean;
  redirect_url: string;
  paths: string[];
};

const parseLines = (raw: string) =>
  raw
    .split("\n")
    .map((x) => x.trim())
    .filter(Boolean);

const joinLines = (items: string[]) => items.join("\n");
const parseAsnValues = (raw: string) =>
  parseLines(raw)
    .map((line) => line.replace(/^AS/i, "").trim())
    .filter((line) => /^\d+$/.test(line));
const parseCountryCodes = (raw: string) =>
  parseLines(raw)
    .map((line) => {
      const first = String(line || "").trim().split(/\s+/)[0] || "";
      const normalized = first.replace(/[^A-Za-z]/g, "").toUpperCase();
      return normalized.length === 2 ? normalized : "";
    })
    .filter(Boolean);

const normalizeRedirectPathValues = (raw: string) =>
  parseLines(raw)
    .map((line) => {
      let v = String(line || "").trim().replace(/\\/g, "/");
      if (!v) return "";
      if (v.includes("://")) {
        try {
          const url = new URL(v);
          v = url.pathname || "/";
        } catch {
          // keep raw path if URL parsing fails
        }
      }
      const qIdx = v.search(/[?#]/);
      if (qIdx >= 0) v = v.slice(0, qIdx);
      if (!v) v = "/";
      if (!v.startsWith("/")) v = `/${v}`;
      v = v.replace(/\/{2,}/g, "/");
      if (v.length > 1 && v.endsWith("/")) v = v.slice(0, -1);
      return v || "/";
    })
    .filter(Boolean);

type GatewaySecurityPageProps = {
  embedded?: boolean;
};

type DatacenterASNItem = {
  asn: number;
  org: string;
  blocked: boolean;
  protected?: boolean;
  hits?: number;
  ips?: number;
};

type DatacenterFirewallNode = {
  name: string;
  role: string;
  status: string;
  detail?: string;
};

type DatacenterASNState = {
  enabled: boolean;
  firewall_enabled?: boolean;
  firewall_stale?: boolean;
  firewall_applied_at?: string;
  firewall_prefix_count?: number;
  firewall_allow_count?: number;
  firewall_skipped_asns?: number[];
  firewall_nodes?: DatacenterFirewallNode[];
  timer_enabled?: boolean;
  timer_minutes?: number;
  timer_last_run_at?: string;
  timer_last_added?: number;
  timer_last_status?: string;
  last_scan_found?: number;
  last_scan_added?: number;
  last_scan_warnings?: string[];
  scanned_at?: string;
  source?: string;
  blocked_count: number;
  unblocked_count: number;
  items: DatacenterASNItem[];
};

type GatewaySecurityTab = "countries" | "asnIsp" | "datacenterAsn" | "userAgents" | "whitelist" | "rateLimits" | "activeBans" | "pathRedirect";

type GatewayWhitelistItem = {
  ip: string;
  asn?: number;
  isp?: string;
  country?: string;
  created_at?: string;
};

export default function GatewaySecurityPage({ embedded = false }: GatewaySecurityPageProps = {}) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [savedAt, setSavedAt] = useState("");
  const [activeTab, setActiveTab] = useState<GatewaySecurityTab>("countries");

  const [countryAllow, setCountryAllow] = useState("");
  const [countryDeny, setCountryDeny] = useState("");
  const [geoContinents, setGeoContinents] = useState<GeoContinent[]>([]);
  const [selectedContinents, setSelectedContinents] = useState<string[]>([]);
  const [selectedCountries, setSelectedCountries] = useState<string[]>([]);
  const [allowCountrySearch, setAllowCountrySearch] = useState("");
  const [denyCountrySearch, setDenyCountrySearch] = useState("");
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
  const [execLogs, setExecLogs] = useState<string[]>([]);
  const [trafficRows, setTrafficRows] = useState<GatewayTrafficItem[]>([]);
  const [trafficWarnings, setTrafficWarnings] = useState<string[]>([]);
  const [trafficLimit, setTrafficLimit] = useState(300);
  const [trafficScope, setTrafficScope] = useState<"main" | "lbs" | "both">("both");
  const [trafficOnlySuspicious, setTrafficOnlySuspicious] = useState(true);
  const [trafficHideKnownIPs, setTrafficHideKnownIPs] = useState(true);
  const [selectedTrafficRows, setSelectedTrafficRows] = useState<string[]>([]);
  const [pathRedirectEnabled, setPathRedirectEnabled] = useState(false);
  const [pathRedirectURL, setPathRedirectURL] = useState("");
  const [pathRedirectPaths, setPathRedirectPaths] = useState("");
  const [datacenterASN, setDatacenterASN] = useState<DatacenterASNState>({
    enabled: false,
    blocked_count: 0,
    unblocked_count: 0,
    items: []
  });
  const [whitelistItems, setWhitelistItems] = useState<GatewayWhitelistItem[]>([]);
  const [whitelistInput, setWhitelistInput] = useState("");
  const [datacenterASNSearch, setDatacenterASNSearch] = useState("");
  const [datacenterASNFilter, setDatacenterASNFilter] = useState<"blocked" | "unblocked" | "all">("blocked");

  const appendExecLog = (line: string) => {
    const stamp = formatLogTime();
    setExecLogs((prev) => [...prev, `[${stamp}] ${line}`]);
  };

  const load = async () => {
    try {
      setBusy(true);
      setError("");
      const [rulesResp, bansResp] = await Promise.all([
        apiGet<{ items: SecurityRule[] }>("/api/admin/security/gateway/rules"),
        apiGet<{ items: SecurityBan[] }>("/api/admin/security/gateway/bans?limit=100")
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
      const getValuesAnyTarget = (ruleType: string, action: string) =>
        rules.filter((r) => r.enabled && r.rule_type === ruleType && r.action === action).map((r) => r.value);

      const asnAllowT = pickTarget("asn", "allow");
      const asnDenyT = pickTarget("asn", "deny");
      const ispAllowT = pickTarget("isp", "allow");
      const ispDenyT = pickTarget("isp", "deny");
      const uaAllowT = pickTarget("user_agent", "allow");
      const uaDenyT = pickTarget("user_agent", "deny");

      setASNAllowTarget(asnAllowT);
      setASNDenyTarget(asnDenyT);
      setISPAllowTarget(ispAllowT);
      setISPDenyTarget(ispDenyT);
      setUAAllowTarget(uaAllowT);
      setUADenyTarget(uaDenyT);

      setCountryAllow(joinLines(getValuesAnyTarget("country", "allow")));
      setCountryDeny(joinLines(getValuesAnyTarget("country", "deny")));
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

  const loadCountryCatalog = async () => {
    try {
      const resp = await apiGet<{ items: GeoContinent[] }>("/api/admin/security/gateway/country-catalog");
      setGeoContinents(Array.isArray(resp.items) ? resp.items : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("gatewaySecurity.errors.load"));
    }
  };

  const loadPathRedirectSettings = async () => {
    try {
      const resp = await apiGet<GatewayPathRedirectSettings>("/api/admin/security/gateway/path-redirect");
      setPathRedirectEnabled(Boolean(resp.enabled));
      setPathRedirectURL(String(resp.redirect_url || ""));
      setPathRedirectPaths(joinLines(Array.isArray(resp.paths) ? normalizeRedirectPathValues(joinLines(resp.paths)) : []));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("gatewaySecurity.errors.load"));
    }
  };

  const loadTrafficInspector = async () => {
    try {
      setBusy(true);
      setError("");
      const query = new URLSearchParams({
        limit: String(Math.max(1, Math.floor(trafficLimit || 1))),
        scope: trafficScope,
        only_suspicious: trafficOnlySuspicious ? "1" : "0",
        hide_known_ips: trafficHideKnownIPs ? "1" : "0"
      });
      const resp = await apiGet<{ items?: GatewayTrafficItem[]; warnings?: string[] }>(`/api/admin/security/gateway/traffic?${query.toString()}`);
      setTrafficRows(Array.isArray(resp.items) ? resp.items : []);
      setTrafficWarnings(Array.isArray(resp.warnings) ? resp.warnings : []);
      setSelectedTrafficRows([]);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("gatewaySecurity.errors.load"));
    } finally {
      setBusy(false);
    }
  };

  const applyDatacenterASNState = (resp: Partial<DatacenterASNState>) => {
    setDatacenterASN({
      enabled: Boolean(resp.enabled),
      firewall_enabled: Boolean(resp.firewall_enabled),
      firewall_stale: Boolean(resp.firewall_stale),
      firewall_applied_at: resp.firewall_applied_at,
      firewall_prefix_count: Number(resp.firewall_prefix_count || 0),
      firewall_allow_count: Number(resp.firewall_allow_count || 0),
      firewall_skipped_asns: Array.isArray(resp.firewall_skipped_asns) ? resp.firewall_skipped_asns : [],
      firewall_nodes: Array.isArray(resp.firewall_nodes) ? resp.firewall_nodes : [],
      timer_enabled: Boolean(resp.timer_enabled),
      timer_minutes: Number(resp.timer_minutes || 30),
      timer_last_run_at: resp.timer_last_run_at,
      timer_last_added: Number(resp.timer_last_added || 0),
      timer_last_status: resp.timer_last_status,
      last_scan_found: Number(resp.last_scan_found || 0),
      last_scan_added: Number(resp.last_scan_added || 0),
      last_scan_warnings: Array.isArray(resp.last_scan_warnings) ? resp.last_scan_warnings : [],
      scanned_at: resp.scanned_at,
      source: resp.source,
      blocked_count: Number(resp.blocked_count || 0),
      unblocked_count: Number(resp.unblocked_count || 0),
      items: Array.isArray(resp.items) ? resp.items : []
    });
  };

  const loadWhitelist = async () => {
    const resp = await apiGet<{ items?: GatewayWhitelistItem[] }>("/api/admin/security/gateway/whitelist");
    setWhitelistItems(Array.isArray(resp.items) ? resp.items : []);
  };

  const loadDatacenterASN = async () => {
    const resp = await apiGet<DatacenterASNState>("/api/admin/security/gateway/datacenter-asn");
    applyDatacenterASNState(resp);
  };

  useEffect(() => {
    void Promise.all([load(), loadCountryCatalog(), loadPathRedirectSettings(), loadWhitelist().catch(() => undefined), loadDatacenterASN().catch(() => undefined)]);
  }, []);

  const rulesPayload = useMemo(() => {
    const items: SecurityRule[] = [];
    let pos = 0;
    const allowCountryCodes = Array.from(new Set(parseCountryCodes(countryAllow)));
    const manualDenyCountryCodes = Array.from(new Set(parseCountryCodes(countryDeny)));
    const allCountryCodes = Array.from(
      new Set(
        geoContinents.flatMap((cont) =>
          (cont.countries || []).map((country) => String(country.code || "").trim().toUpperCase()).filter(Boolean)
        )
      )
    ).sort();
    const denyCountryCodes =
      allowCountryCodes.length > 0 && allCountryCodes.length > 0
        ? allCountryCodes.filter((code) => !allowCountryCodes.includes(code))
        : manualDenyCountryCodes;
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
      "both",
      allowCountryCodes
    );
    pushMany(
      "country",
      "deny",
      "both",
      denyCountryCodes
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
    countryAllow,
    countryDeny,
    geoContinents,
    asnAllow, asnAllowTarget,
    asnDeny, asnDenyTarget,
    ispAllow, ispAllowTarget,
    ispDeny, ispDenyTarget,
    uaAllow, uaAllowTarget,
    uaDeny, uaDenyTarget,
    rateRules
  ]);

  const onSave = async (deployTarget?: "main" | "lbs") => {
    try {
      setBusy(true);
      setError("");
      const shouldDeployCountries = Boolean(deployTarget) && activeTab === "countries";
      const shouldDeployPathRedirect = Boolean(deployTarget) && activeTab === "pathRedirect";
      const shouldDeployUserAgents = Boolean(deployTarget) && activeTab === "userAgents";
      appendExecLog(`Start save gateway rules${shouldDeployCountries || shouldDeployPathRedirect || shouldDeployUserAgents ? ` + deploy ${deployTarget}` : ""}`);
      await apiPost("/api/admin/security/gateway/rules", { items: rulesPayload });
      appendExecLog(`Rules saved (${rulesPayload.length})`);
      if (activeTab === "pathRedirect" || shouldDeployPathRedirect) {
        const normalizedPaths = normalizeRedirectPathValues(pathRedirectPaths);
        await apiPost("/api/admin/security/gateway/path-redirect", {
          enabled: pathRedirectEnabled,
          redirect_url: pathRedirectURL.trim(),
          paths: normalizedPaths
        });
        appendExecLog(`Path redirect settings saved (${normalizedPaths.length})`);
      }
      if (shouldDeployCountries && deployTarget) {
        appendExecLog(`Deploy countries -> ${deployTarget.toUpperCase()}`);
        const deployResp = await apiPost<Record<string, unknown>>("/api/admin/security/gateway/deploy-countries", { target: deployTarget });
        appendExecLog(`Deploy result: ${JSON.stringify(deployResp, null, 2)}`);
      } else if (shouldDeployPathRedirect && deployTarget) {
        appendExecLog(`Deploy path redirect -> ${deployTarget.toUpperCase()}`);
        const deployResp = await apiPost<Record<string, unknown>>("/api/admin/security/gateway/deploy-path-redirect", { target: deployTarget });
        appendExecLog(`Deploy result: ${JSON.stringify(deployResp, null, 2)}`);
      } else if (shouldDeployUserAgents && deployTarget) {
        appendExecLog(`Deploy user agents -> ${deployTarget.toUpperCase()}`);
        const deployResp = await apiPost<Record<string, unknown>>("/api/admin/security/gateway/deploy-user-agents", { target: deployTarget });
        appendExecLog(`Deploy result: ${JSON.stringify(deployResp, null, 2)}`);
      } else if (deployTarget && activeTab !== "countries" && activeTab !== "pathRedirect" && activeTab !== "userAgents") {
        appendExecLog(`Info: deploy este disponibil doar pe tab-urile Countries / Path Redirect / User Agents; pe acest tab s-au salvat doar regulile.`);
      }
      setSavedAt(new Date().toISOString());
      await load();
      if (activeTab === "pathRedirect") {
        await loadPathRedirectSettings();
      }
      appendExecLog("Done");
    } catch (err) {
      const message = err instanceof Error ? err.message : t("gatewaySecurity.errors.save");
      setError(message);
      appendExecLog(`ERROR: ${message}`);
    } finally {
      setBusy(false);
    }
  };

  const onAddWhitelist = async () => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ items?: GatewayWhitelistItem[]; added?: string[]; invalid?: string[] }>(
        "/api/admin/security/gateway/whitelist",
        { ips: whitelistInput }
      );
      setWhitelistItems(Array.isArray(resp.items) ? resp.items : []);
      setWhitelistInput("");
      const added = Array.isArray(resp.added) ? resp.added : [];
      const invalid = Array.isArray(resp.invalid) ? resp.invalid : [];
      appendExecLog(`Whitelist added: ${added.join(", ") || "-"}`);
      if (invalid.length > 0) {
        appendExecLog(`Whitelist ignored: ${invalid.join(", ")}`);
        setError(t("gatewaySecurity.whitelist.invalid", { value: invalid.join(", ") }));
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("gatewaySecurity.errors.whitelistSave"));
    } finally {
      setBusy(false);
    }
  };

  const onRemoveWhitelist = async (ip: string) => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiDelete<{ items?: GatewayWhitelistItem[] }>(
        `/api/admin/security/gateway/whitelist?ip=${encodeURIComponent(ip)}`
      );
      setWhitelistItems(Array.isArray(resp.items) ? resp.items : []);
      appendExecLog(`Whitelist removed: ${ip}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("gatewaySecurity.errors.whitelistDelete"));
    } finally {
      setBusy(false);
    }
  };

  const onScanDatacenterASN = async () => {
    try {
      setBusy(true);
      setError("");
      appendExecLog("Start datacenter ASN scan + block");
      const resp = await apiPost<DatacenterASNState>("/api/admin/security/gateway/datacenter-asn/scan", {});
      applyDatacenterASNState(resp);
      appendExecLog(`Datacenter ASN found in logs: ${Number(resp.last_scan_found || 0)}, newly added: ${Number(resp.last_scan_added || 0)}, blocked now: ${Number(resp.blocked_count || 0)}, exceptions: ${Number(resp.unblocked_count || 0)}`);
      (resp.last_scan_warnings || []).slice(0, 8).forEach((line) => appendExecLog(`WARN: ${line}`));
    } catch (err) {
      const message = err instanceof Error ? err.message : t("gatewaySecurity.errors.datacenterScan");
      setError(message);
      appendExecLog(`ERROR: ${message}`);
    } finally {
      setBusy(false);
    }
  };

  const onToggleDatacenterASN = async (asn: number, blocked: boolean) => {
    try {
      setBusy(true);
      setError("");
      const path = blocked ? "/api/admin/security/gateway/datacenter-asn/reblock" : "/api/admin/security/gateway/datacenter-asn/unblock";
      const resp = await apiPost<DatacenterASNState>(path, { asn });
      applyDatacenterASNState(resp);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("gatewaySecurity.errors.datacenterToggle"));
    } finally {
      setBusy(false);
    }
  };

  const onDatacenterASNTimer = async (payload: { enabled?: boolean; interval_minutes?: number }) => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<DatacenterASNState>("/api/admin/security/gateway/datacenter-asn/timer", payload);
      applyDatacenterASNState(resp);
      appendExecLog(
        payload.enabled === false
          ? "Datacenter ASN timer off"
          : `Datacenter ASN timer ${payload.enabled ? "on" : "updated"} every ${Number(resp.timer_minutes || payload.interval_minutes || 30)} min`
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : t("gatewaySecurity.errors.datacenterTimer"));
    } finally {
      setBusy(false);
    }
  };

  const onUnblockAllDatacenterASN = async () => {
    try {
      setBusy(true);
      setError("");
      appendExecLog("Unblock all datacenter ASNs + flush host firewall");
      const resp = await apiPost<DatacenterASNState>("/api/admin/security/gateway/datacenter-asn/unblock-all", {});
      applyDatacenterASNState(resp);
      const nodes = Array.isArray(resp.firewall_nodes) ? resp.firewall_nodes : [];
      const failed = nodes.filter((node) => node.status !== "ok");
      appendExecLog(`Datacenter ASN disabled. Firewall flush nodes: ${nodes.length}, errors: ${failed.length}`);
      failed.forEach((node) => appendExecLog(`ERROR ${node.role} ${node.name}: ${node.detail || node.status}`));
    } catch (err) {
      const message = err instanceof Error ? err.message : t("gatewaySecurity.errors.datacenterUnblockAll");
      setError(message);
      appendExecLog(`ERROR: ${message}`);
    } finally {
      setBusy(false);
    }
  };

  const onDatacenterFirewall = async (payload: { enabled?: boolean; apply?: boolean; remove?: boolean }) => {
    try {
      setBusy(true);
      setError("");
      appendExecLog(payload.remove ? "Remove datacenter ASN firewall" : "Apply datacenter ASN firewall on MAIN only (flush leftover LB rules)");
      const resp = await apiPost<DatacenterASNState>("/api/admin/security/gateway/datacenter-asn/firewall", payload);
      applyDatacenterASNState(resp);
      const nodes = Array.isArray(resp.firewall_nodes) ? resp.firewall_nodes : [];
      const failed = nodes.filter((node) => node.status !== "ok");
      appendExecLog(`Firewall prefixes: ${Number(resp.firewall_prefix_count || 0)}, allow IPs: ${Number(resp.firewall_allow_count || 0)}, nodes: ${nodes.length}, errors: ${failed.length}`);
      failed.forEach((node) => appendExecLog(`ERROR ${node.role} ${node.name}: ${node.detail || node.status}`));
    } catch (err) {
      const message = err instanceof Error ? err.message : t("gatewaySecurity.errors.datacenterFirewall");
      setError(message);
      appendExecLog(`ERROR: ${message}`);
    } finally {
      setBusy(false);
    }
  };

  const filteredDatacenterASNItems = useMemo(() => {
    const q = datacenterASNSearch.trim().toLowerCase();
    return (datacenterASN.items || []).filter((item) => {
      if (datacenterASNFilter === "blocked" && !item.blocked) return false;
      if (datacenterASNFilter === "unblocked" && item.blocked) return false;
      if (!q) return true;
      return String(item.asn).includes(q) || String(item.org || "").toLowerCase().includes(q);
    });
  }, [datacenterASN.items, datacenterASNSearch, datacenterASNFilter]);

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

  const visibleCountries = useMemo(() => {
    const selected = new Set(selectedContinents.map((x) => x.trim().toUpperCase()).filter(Boolean));
    if (selected.size <= 0) return [] as GeoCountry[];
    const out: GeoCountry[] = [];
    const seen = new Set<string>();
    for (const cont of geoContinents) {
      const cc = String(cont.code || "").trim().toUpperCase();
      if (!selected.has(cc)) continue;
      for (const c of cont.countries || []) {
        const code = String(c.code || "").trim().toUpperCase();
        if (!code || seen.has(code)) continue;
        seen.add(code);
        out.push({ code, name: String(c.name || code) });
      }
    }
    out.sort((a, b) => (a.name === b.name ? a.code.localeCompare(b.code) : a.name.localeCompare(b.name)));
    return out;
  }, [geoContinents, selectedContinents]);

  const appendCountriesToList = (target: "allow" | "deny") => {
    const nextCodes = selectedCountries.map((x) => x.trim().toUpperCase()).filter(Boolean);
    if (nextCodes.length <= 0) return;
    const base = parseLines(target === "allow" ? countryAllow : countryDeny).map((x) => x.toUpperCase());
    const merged = Array.from(new Set([...base, ...nextCodes])).sort();
    if (target === "allow") {
      setCountryAllow(joinLines(merged));
    } else {
      setCountryDeny(joinLines(merged));
    }
  };

  const countryNameByCode = useMemo(() => {
    const out = new Map<string, string>();
    for (const cont of geoContinents) {
      for (const country of cont.countries || []) {
        const code = String(country.code || "").trim().toUpperCase();
        if (!code) continue;
        out.set(code, String(country.name || code));
      }
    }
    return out;
  }, [geoContinents]);

  const allCatalogCountryCodes = useMemo(
    () => Array.from(countryNameByCode.keys()).sort(),
    [countryNameByCode]
  );

  const parsedAllowCountryCodes = useMemo(
    () => Array.from(new Set(parseCountryCodes(countryAllow))),
    [countryAllow]
  );
  const parsedManualDenyCountryCodes = useMemo(
    () => Array.from(new Set(parseCountryCodes(countryDeny))),
    [countryDeny]
  );

  const autoDenyCountriesEnabled = parsedAllowCountryCodes.length > 0 && allCatalogCountryCodes.length > 0;
  const effectiveDenyCountryCodes = useMemo(() => {
    if (!autoDenyCountriesEnabled) return parsedManualDenyCountryCodes;
    const allowSet = new Set(parsedAllowCountryCodes);
    return allCatalogCountryCodes.filter((code) => !allowSet.has(code));
  }, [autoDenyCountriesEnabled, parsedManualDenyCountryCodes, parsedAllowCountryCodes, allCatalogCountryCodes]);

  const filteredAllowCountryRows = useMemo(() => {
    const q = allowCountrySearch.trim().toLowerCase();
    const rows = parsedAllowCountryCodes.map((code) => ({ code, name: countryNameByCode.get(code) || code }));
    if (!q) return rows;
    return rows.filter((row) => `${row.code} ${row.name}`.toLowerCase().includes(q));
  }, [parsedAllowCountryCodes, countryNameByCode, allowCountrySearch]);

  const filteredDenyCountryRows = useMemo(() => {
    const q = denyCountrySearch.trim().toLowerCase();
    const rows = effectiveDenyCountryCodes.map((code) => ({ code, name: countryNameByCode.get(code) || code }));
    if (!q) return rows;
    return rows.filter((row) => `${row.code} ${row.name}`.toLowerCase().includes(q));
  }, [effectiveDenyCountryCodes, countryNameByCode, denyCountrySearch]);

  const selectedTrafficItems = useMemo(() => {
    const selected = new Set(selectedTrafficRows);
    return trafficRows.filter((row) => selected.has(row.id));
  }, [trafficRows, selectedTrafficRows]);

  const selectedTrafficASNs = useMemo(
    () =>
      Array.from(
        new Set(
          selectedTrafficItems
            .map((row) => Number(row.asn || 0))
            .filter((asn) => Number.isFinite(asn) && asn > 0)
            .map((asn) => String(Math.floor(asn)))
        )
      ).sort((a, b) => Number(a) - Number(b)),
    [selectedTrafficItems]
  );

  const selectedTrafficISPs = useMemo(
    () =>
      Array.from(
        new Set(
          selectedTrafficItems
            .map((row) => String(row.isp || "").trim())
            .filter(Boolean)
        )
      ).sort((a, b) => a.localeCompare(b)),
    [selectedTrafficItems]
  );

  const selectedTrafficPaths = useMemo(
    () =>
      Array.from(
        new Set(
          selectedTrafficItems
            .map((row) => String(row.path || "").trim())
            .filter(Boolean)
            .map((path) => {
              const qIdx = path.search(/[?#]/);
              return qIdx >= 0 ? path.slice(0, qIdx) : path;
            })
            .map((path) => path || "/")
        )
      ),
    [selectedTrafficItems]
  );

  const selectedTrafficUAs = useMemo(
    () =>
      Array.from(
        new Set(
          selectedTrafficItems
            .map((row) => String(row.user_agent || "").trim())
            .filter(Boolean)
        )
      ).sort((a, b) => a.localeCompare(b)),
    [selectedTrafficItems]
  );

  const appendLinesUnique = (baseRaw: string, nextValues: string[]) => {
    const merged = Array.from(new Set([...parseLines(baseRaw), ...nextValues.map((x) => String(x || "").trim()).filter(Boolean)]));
    return joinLines(merged);
  };

  const appendRedirectPathsUnique = (baseRaw: string, nextValues: string[]) => {
    const merged = Array.from(new Set([...normalizeRedirectPathValues(baseRaw), ...normalizeRedirectPathValues(joinLines(nextValues))]));
    return joinLines(merged);
  };

  useEffect(() => {
    if (activeTab !== "asnIsp") return;
    void loadTrafficInspector();
  }, [activeTab]);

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
          <button className={`btn ${activeTab === "datacenterAsn" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("datacenterAsn")}>
            {t("gatewaySecurity.sections.datacenterAsn")}
          </button>
          <button className={`btn ${activeTab === "userAgents" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("userAgents")}>
            {t("gatewaySecurity.sections.userAgents")}
          </button>
          <button className={`btn ${activeTab === "whitelist" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("whitelist")}>
            {t("gatewaySecurity.sections.whitelist")}
          </button>
          <button className={`btn ${activeTab === "rateLimits" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("rateLimits")}>
            {t("gatewaySecurity.sections.rateLimits")}
          </button>
          <button className={`btn ${activeTab === "activeBans" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("activeBans")}>
            {t("gatewaySecurity.sections.activeBans")}
          </button>
          <button className={`btn ${activeTab === "pathRedirect" ? "btn-primary" : "btn-secondary"}`} type="button" onClick={() => setActiveTab("pathRedirect")}>
            {t("gatewaySecurity.sections.pathRedirect")}
          </button>
        </div>
      </section>

      {activeTab === "countries" ? (
      <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.countries")}</h3>
        <p className="page-note">{t("gatewaySecurity.countries.applyScopeBoth")}</p>
        <div className="inline-form">
          <label className="field" style={{ minWidth: 280 }}>
            <span>{t("gatewaySecurity.countries.continents")}</span>
            <div className="table-wrap" style={{ maxHeight: 180 }}>
              <table className="table">
                <tbody>
                  {geoContinents.map((cont) => {
                    const code = String(cont.code || "").toUpperCase();
                    const checked = selectedContinents.includes(code);
                    return (
                      <tr key={`cont-${code}`}>
                        <td style={{ width: 36 }}>
                          <input
                            type="checkbox"
                            checked={checked}
                            onChange={(e) => {
                              const next = e.target.checked
                                ? Array.from(new Set([...selectedContinents, code]))
                                : selectedContinents.filter((x) => x !== code);
                              setSelectedContinents(next);
                            }}
                          />
                        </td>
                        <td>{`${cont.name} (${code})`}</td>
                      </tr>
                    );
                  })}
                  {geoContinents.length <= 0 ? (
                    <tr><td className="muted-row">{t("gatewaySecurity.empty.noGeoCatalog")}</td></tr>
                  ) : null}
                </tbody>
              </table>
            </div>
          </label>
          <label className="field" style={{ minWidth: 320 }}>
            <span>{t("gatewaySecurity.countries.countries")}</span>
            <div className="actions" style={{ marginBottom: 8 }}>
              <button
                className="btn btn-secondary"
                type="button"
                onClick={() => setSelectedCountries(visibleCountries.map((c) => c.code))}
                disabled={visibleCountries.length <= 0}
              >
                {t("gatewaySecurity.countries.selectAllVisible")}
              </button>
              <button className="btn btn-secondary" type="button" onClick={() => setSelectedCountries([])}>
                {t("common.clear")}
              </button>
            </div>
            <div className="table-wrap" style={{ maxHeight: 220 }}>
              <table className="table">
                <tbody>
                  {visibleCountries.map((country) => {
                    const code = country.code.toUpperCase();
                    const checked = selectedCountries.includes(code);
                    return (
                      <tr key={`country-${code}`}>
                        <td style={{ width: 36 }}>
                          <input
                            type="checkbox"
                            checked={checked}
                            onChange={(e) => {
                              const next = e.target.checked
                                ? Array.from(new Set([...selectedCountries, code]))
                                : selectedCountries.filter((x) => x !== code);
                              setSelectedCountries(next);
                            }}
                          />
                        </td>
                        <td>{`${country.name} (${code})`}</td>
                      </tr>
                    );
                  })}
                  {visibleCountries.length <= 0 ? (
                    <tr><td className="muted-row">{t("gatewaySecurity.empty.noCountriesForContinents")}</td></tr>
                  ) : null}
                </tbody>
              </table>
            </div>
            <div className="actions" style={{ marginTop: 8 }}>
              <button className="btn btn-secondary" type="button" onClick={() => appendCountriesToList("allow")} disabled={selectedCountries.length <= 0}>
                {t("gatewaySecurity.countries.addToAllow")}
              </button>
              <button className="btn btn-secondary" type="button" onClick={() => appendCountriesToList("deny")} disabled={selectedCountries.length <= 0}>
                {t("gatewaySecurity.countries.addToDeny")}
              </button>
            </div>
          </label>
        </div>
        <div className="inline-form">
          <label className="field">
            <span>{t("gatewaySecurity.fields.allowCountries")}</span>
            <div className="actions" style={{ marginBottom: 8 }}>
              <button
                className="btn btn-secondary"
                type="button"
                onClick={() => setCountryAllow("")}
                disabled={parsedAllowCountryCodes.length <= 0}
              >
                {t("common.clear")}
              </button>
            </div>
            <input
              placeholder={t("gatewaySecurity.countries.searchAllowPlaceholder")}
              value={allowCountrySearch}
              onChange={(e) => setAllowCountrySearch(e.target.value)}
            />
            <div className="table-wrap" style={{ maxHeight: 220, marginTop: 8 }}>
              <table className="table">
                <thead>
                  <tr>
                    <th>Code</th>
                    <th>{t("gatewaySecurity.countries.countryName")}</th>
                  </tr>
                </thead>
                <tbody>
                  {filteredAllowCountryRows.map((row) => (
                    <tr key={`allow-row-${row.code}`}>
                      <td>{row.code}</td>
                      <td>{row.name}</td>
                    </tr>
                  ))}
                  {filteredAllowCountryRows.length <= 0 ? (
                    <tr><td colSpan={2} className="muted-row">{t("gatewaySecurity.empty.noCountriesInAllow")}</td></tr>
                  ) : null}
                </tbody>
              </table>
            </div>
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.fields.denyCountries")}</span>
            <div className="actions" style={{ marginBottom: 8 }}>
              <button
                className="btn btn-secondary"
                type="button"
                onClick={() => setCountryDeny("")}
                disabled={autoDenyCountriesEnabled || parsedManualDenyCountryCodes.length <= 0}
              >
                {t("common.clear")}
              </button>
            </div>
            {autoDenyCountriesEnabled ? <small className="page-note">{t("gatewaySecurity.countries.autoDenyHint")}</small> : null}
            <input
              placeholder={t("gatewaySecurity.countries.searchDenyPlaceholder")}
              value={denyCountrySearch}
              onChange={(e) => setDenyCountrySearch(e.target.value)}
              style={{ marginTop: 8 }}
            />
            <div className="table-wrap" style={{ maxHeight: 220, marginTop: 8 }}>
              <table className="table">
                <thead>
                  <tr>
                    <th>Code</th>
                    <th>{t("gatewaySecurity.countries.countryName")}</th>
                  </tr>
                </thead>
                <tbody>
                  {filteredDenyCountryRows.map((row) => (
                    <tr key={`deny-row-${row.code}`}>
                      <td>{row.code}</td>
                      <td>{row.name}</td>
                    </tr>
                  ))}
                  {filteredDenyCountryRows.length <= 0 ? (
                    <tr><td colSpan={2} className="muted-row">{t("gatewaySecurity.empty.noCountriesInDeny")}</td></tr>
                  ) : null}
                </tbody>
              </table>
            </div>
          </label>
        </div>
      </section>
      ) : null}

      {activeTab === "asnIsp" ? (
      <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.asnIsp")}</h3>
        <div className="inline-form">
          <label className="field">
            <span>{t("gatewaySecurity.inspector.limit")}</span>
            <input
              type="number"
              min={1}
              max={5000}
              value={trafficLimit}
              onChange={(e) => setTrafficLimit(Math.max(1, Math.min(5000, Number(e.target.value) || 1)))}
            />
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.inspector.scope")}</span>
            <select value={trafficScope} onChange={(e) => setTrafficScope(e.target.value as "main" | "lbs" | "both")}>
              <option value="both">{t("gatewaySecurity.inspector.scope.both")}</option>
              <option value="main">{t("gatewaySecurity.inspector.scope.main")}</option>
              <option value="lbs">{t("gatewaySecurity.inspector.scope.lbs")}</option>
            </select>
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.inspector.pathType")}</span>
            <select
              value={trafficOnlySuspicious ? "suspicious" : "all"}
              onChange={(e) => setTrafficOnlySuspicious(e.target.value === "suspicious")}
            >
              <option value="suspicious">{t("gatewaySecurity.inspector.pathType.suspicious")}</option>
              <option value="all">{t("gatewaySecurity.inspector.pathType.all")}</option>
            </select>
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.inspector.knownIpFilter")}</span>
            <label className="checkbox-row">
              <input
                type="checkbox"
                checked={trafficHideKnownIPs}
                onChange={(e) => setTrafficHideKnownIPs(e.target.checked)}
              />
              <span>{t("gatewaySecurity.inspector.hideKnownIps")}</span>
            </label>
          </label>
        </div>
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-secondary" type="button" onClick={loadTrafficInspector} disabled={busy}>
            {t("gatewaySecurity.actions.loadInspector")}
          </button>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => setSelectedTrafficRows(trafficRows.map((row) => row.id))}
            disabled={trafficRows.length <= 0}
          >
            {t("gatewaySecurity.actions.selectAll")}
          </button>
          <button className="btn btn-secondary" type="button" onClick={() => setSelectedTrafficRows([])} disabled={selectedTrafficRows.length <= 0}>
            {t("common.clear")}
          </button>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => setASNAllow(appendLinesUnique(asnAllow, selectedTrafficASNs))}
            disabled={selectedTrafficASNs.length <= 0}
          >
            {t("gatewaySecurity.actions.addSelectedAsnAllow")}
          </button>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => setASNDeny(appendLinesUnique(asnDeny, selectedTrafficASNs))}
            disabled={selectedTrafficASNs.length <= 0}
          >
            {t("gatewaySecurity.actions.addSelectedAsnDeny")}
          </button>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => setISPAllow(appendLinesUnique(ispAllow, selectedTrafficISPs))}
            disabled={selectedTrafficISPs.length <= 0}
          >
            {t("gatewaySecurity.actions.addSelectedIspAllow")}
          </button>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => setISPDeny(appendLinesUnique(ispDeny, selectedTrafficISPs))}
            disabled={selectedTrafficISPs.length <= 0}
          >
            {t("gatewaySecurity.actions.addSelectedIspDeny")}
          </button>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => setPathRedirectPaths(appendRedirectPathsUnique(pathRedirectPaths, selectedTrafficPaths))}
            disabled={selectedTrafficPaths.length <= 0}
          >
            {t("gatewaySecurity.actions.addSelectedPathsToRedirect")}
          </button>
          <button
            className="btn btn-secondary"
            type="button"
            onClick={() => setUADeny(appendLinesUnique(uaDeny, selectedTrafficUAs))}
            disabled={selectedTrafficUAs.length <= 0}
          >
            {t("gatewaySecurity.actions.addSelectedUaDeny")}
          </button>
        </div>
        {trafficWarnings.length > 0 ? (
          <div className="page-note" style={{ marginBottom: 8 }}>
            {trafficWarnings.join(" | ")}
          </div>
        ) : null}
        <div className="table-wrap gateway-security-inspector-wrap" style={{ maxHeight: 320, marginBottom: 12 }}>
          <table className="table">
            <thead>
              <tr>
                <th style={{ width: 36 }} />
                <th>{t("gatewaySecurity.columns.source")}</th>
                <th>{t("gatewaySecurity.columns.time")}</th>
                <th>{t("gatewaySecurity.columns.ip")}</th>
                <th>{t("gatewaySecurity.columns.asn")}</th>
                <th>{t("gatewaySecurity.columns.isp")}</th>
                <th>{t("gatewaySecurity.columns.country")}</th>
                <th>{t("gatewaySecurity.columns.pathType")}</th>
                <th>{t("gatewaySecurity.columns.status")}</th>
                <th>{t("gatewaySecurity.columns.userAgent")}</th>
                <th>{t("gatewaySecurity.columns.path")}</th>
              </tr>
            </thead>
            <tbody>
              {trafficRows.map((row) => {
                const checked = selectedTrafficRows.includes(row.id);
                return (
                  <tr key={row.id}>
                    <td>
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={(e) => {
                          const next = e.target.checked
                            ? Array.from(new Set([...selectedTrafficRows, row.id]))
                            : selectedTrafficRows.filter((id) => id !== row.id);
                          setSelectedTrafficRows(next);
                        }}
                      />
                    </td>
                    <td>{row.source_name || row.source}</td>
                    <td>{row.timestamp || "-"}</td>
                    <td>{row.ip || "-"}</td>
                    <td>{row.asn ? `AS${row.asn}` : "-"}</td>
                    <td>{row.isp || "-"}</td>
                    <td>{row.country || "-"}</td>
                    <td>{row.is_stream_path ? t("gatewaySecurity.values.pathType.stream") : t("gatewaySecurity.values.pathType.suspicious")}</td>
                    <td>{row.status || "-"}</td>
                    <td>{row.user_agent || "-"}</td>
                    <td>{row.path || "-"}</td>
                  </tr>
                );
              })}
              {trafficRows.length <= 0 ? (
                <tr><td colSpan={11} className="muted-row">{t("gatewaySecurity.empty.noTrafficRows")}</td></tr>
              ) : null}
            </tbody>
          </table>
        </div>
        <div className="inline-form">
          <label className="field">
            <span>{t("gatewaySecurity.fields.allowAsn")}</span>
            <select value={asnAllowTarget} onChange={(e) => setASNAllowTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea className="gateway-security-list-editor" rows={6} value={asnAllow} onChange={(e) => setASNAllow(joinLines(parseAsnValues(e.target.value)))} placeholder={t("gatewaySecurity.placeholders.asnAllow")} />
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.fields.denyAsn")}</span>
            <select value={asnDenyTarget} onChange={(e) => setASNDenyTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea className="gateway-security-list-editor" rows={6} value={asnDeny} onChange={(e) => setASNDeny(joinLines(parseAsnValues(e.target.value)))} placeholder={t("gatewaySecurity.placeholders.asnDeny")} />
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
            <textarea className="gateway-security-list-editor" rows={4} value={ispAllow} onChange={(e) => setISPAllow(e.target.value)} placeholder={t("gatewaySecurity.placeholders.ispAllow")} />
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.fields.denyIsp")}</span>
            <select value={ispDenyTarget} onChange={(e) => setISPDenyTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea className="gateway-security-list-editor" rows={4} value={ispDeny} onChange={(e) => setISPDeny(e.target.value)} placeholder={t("gatewaySecurity.placeholders.ispDeny")} />
          </label>
        </div>
      </section>
      ) : null}

      {activeTab === "datacenterAsn" ? (
      <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.datacenterAsn")}</h3>
        <p className="page-note">{t("gatewaySecurity.datacenter.hint")}</p>
        <p className="page-note">{t("gatewaySecurity.datacenter.firewallHint")}</p>
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-primary" type="button" onClick={() => void onScanDatacenterASN()} disabled={busy}>
            {t("gatewaySecurity.datacenter.blockAll")}
          </button>
          <button className="btn btn-secondary" type="button" onClick={() => void onUnblockAllDatacenterASN()} disabled={busy}>
            {t("gatewaySecurity.datacenter.unblockAll")}
          </button>
        </div>
        <p className="page-note">{t("gatewaySecurity.datacenter.unblockAllHint")}</p>
        <div className="inline-form" style={{ marginBottom: 10 }}>
          <label className="field">
            <span>{t("gatewaySecurity.datacenter.timer")}</span>
            <label className="checkbox-row">
              <input
                type="checkbox"
                checked={Boolean(datacenterASN.timer_enabled)}
                disabled={busy}
                onChange={(e) => {
                  void onDatacenterASNTimer({
                    enabled: e.target.checked,
                    interval_minutes: Number(datacenterASN.timer_minutes || 30)
                  });
                }}
              />
              <span>{t("gatewaySecurity.datacenter.timerEnable")}</span>
            </label>
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.datacenter.timerMinutes")}</span>
            <input
              type="number"
              min={5}
              max={180}
              value={Number(datacenterASN.timer_minutes || 30)}
              disabled={busy}
              onChange={(e) => {
                const minutes = Math.min(180, Math.max(5, Number(e.target.value || 30)));
                setDatacenterASN((prev) => ({ ...prev, timer_minutes: minutes }));
              }}
              onBlur={(e) => {
                const minutes = Math.min(180, Math.max(5, Number(e.target.value || 30)));
                void onDatacenterASNTimer({
                  enabled: Boolean(datacenterASN.timer_enabled),
                  interval_minutes: minutes
                });
              }}
            />
          </label>
        </div>
        <p className="page-note">
          {t("gatewaySecurity.datacenter.timerHint")}
          {datacenterASN.timer_last_run_at
            ? ` · ${t("gatewaySecurity.datacenter.timerLast", {
                added: String(datacenterASN.timer_last_added || 0),
                status: datacenterASN.timer_last_status || "-",
                at: formatDateTimeUniversal(datacenterASN.timer_last_run_at)
              })}`
            : ""}
        </p>
        <div className="inline-form" style={{ marginBottom: 10 }}>
          <label className="field">
            <span>{t("gatewaySecurity.datacenter.firewall")}</span>
            <label className="checkbox-row">
              <input
                type="checkbox"
                checked={Boolean(datacenterASN.firewall_enabled)}
                disabled={busy}
                onChange={(e) => {
                  const enabled = e.target.checked;
                  void onDatacenterFirewall(enabled ? { enabled: true, apply: true } : { enabled: false, remove: true });
                }}
              />
              <span>{t("gatewaySecurity.datacenter.firewallEnable")}</span>
            </label>
          </label>
        </div>
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-secondary" type="button" disabled={busy} onClick={() => void onDatacenterFirewall({ apply: true })}>
            {t("gatewaySecurity.datacenter.firewallApply")}
          </button>
          <button className="btn btn-secondary" type="button" disabled={busy || !datacenterASN.firewall_enabled} onClick={() => void onDatacenterFirewall({ remove: true })}>
            {t("gatewaySecurity.datacenter.firewallRemove")}
          </button>
        </div>
        <p className="page-note">
          {t("gatewaySecurity.datacenter.summary", {
            blocked: String(datacenterASN.blocked_count || 0),
            unblocked: String(datacenterASN.unblocked_count || 0)
          })}
          {datacenterASN.scanned_at ? ` · ${formatDateTimeUniversal(datacenterASN.scanned_at)}` : ""}
        </p>
        <p className="page-note">
          {t("gatewaySecurity.datacenter.firewallSummary", {
            prefixes: String(datacenterASN.firewall_prefix_count || 0),
            allows: String(datacenterASN.firewall_allow_count || 0),
            skipped: String((datacenterASN.firewall_skipped_asns || []).length)
          })}
          {datacenterASN.firewall_applied_at ? ` · ${formatDateTimeUniversal(datacenterASN.firewall_applied_at)}` : ""}
        </p>
        {datacenterASN.firewall_stale ? <p className="page-note">{t("gatewaySecurity.datacenter.firewallStale")}</p> : null}
        {(datacenterASN.firewall_skipped_asns || []).length > 0 ? (
          <p className="page-note">
            {t("gatewaySecurity.datacenter.firewallSkipped", {
              asns: (datacenterASN.firewall_skipped_asns || []).map((asn) => `AS${asn}`).join(", ")
            })}
          </p>
        ) : null}
        {(datacenterASN.firewall_nodes || []).length > 0 ? (
          <p className="page-note">
            {(datacenterASN.firewall_nodes || []).map((node) => `${node.role}:${node.name}=${node.status}`).join(" · ")}
          </p>
        ) : null}
        <div className="inline-form">
          <label className="field">
            <span>{t("gatewaySecurity.datacenter.search")}</span>
            <input
              value={datacenterASNSearch}
              onChange={(e) => setDatacenterASNSearch(e.target.value)}
              placeholder={t("gatewaySecurity.datacenter.searchPlaceholder")}
            />
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.datacenter.filter")}</span>
            <select value={datacenterASNFilter} onChange={(e) => setDatacenterASNFilter(e.target.value as "blocked" | "unblocked" | "all")}>
              <option value="blocked">{t("gatewaySecurity.datacenter.filter.blocked")}</option>
              <option value="unblocked">{t("gatewaySecurity.datacenter.filter.unblocked")}</option>
              <option value="all">{t("gatewaySecurity.datacenter.filter.all")}</option>
            </select>
          </label>
        </div>
        <div className="table-wrap" style={{ maxHeight: 480, marginTop: 10 }}>
          <table className="table">
            <thead>
              <tr>
                <th>{t("gatewaySecurity.columns.asn")}</th>
                <th>{t("gatewaySecurity.datacenter.org")}</th>
                <th>{t("gatewaySecurity.datacenter.hits")}</th>
                <th>{t("gatewaySecurity.columns.status")}</th>
                <th>{t("gatewaySecurity.datacenter.action")}</th>
              </tr>
            </thead>
            <tbody>
              {filteredDatacenterASNItems.map((item) => (
                <tr key={`dc-asn-${item.asn}`}>
                  <td>AS{item.asn}</td>
                  <td>{item.org || "-"}</td>
                  <td>{Number(item.hits || 0)} / {Number(item.ips || 0)}</td>
                  <td>
                    <span className={`status ${item.blocked ? "status-offline" : "status-online"}`}>
                      {item.blocked ? t("gatewaySecurity.datacenter.status.blocked") : t("gatewaySecurity.datacenter.status.unblocked")}
                    </span>
                    {item.protected ? ` · ${t("gatewaySecurity.datacenter.status.protected")}` : ""}
                  </td>
                  <td>
                    {item.blocked ? (
                      <button className="btn btn-secondary" type="button" disabled={busy} onClick={() => void onToggleDatacenterASN(item.asn, false)}>
                        {t("gatewaySecurity.datacenter.unblock")}
                      </button>
                    ) : (
                      <button className="btn btn-secondary" type="button" disabled={busy} onClick={() => void onToggleDatacenterASN(item.asn, true)}>
                        {t("gatewaySecurity.datacenter.reblock")}
                      </button>
                    )}
                  </td>
                </tr>
              ))}
              {filteredDatacenterASNItems.length <= 0 ? (
                <tr>
                  <td colSpan={5} className="muted-row">{t("gatewaySecurity.datacenter.empty")}</td>
                </tr>
              ) : null}
            </tbody>
          </table>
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
            <textarea className="gateway-security-list-editor" rows={6} value={uaAllow} onChange={(e) => setUAAllow(e.target.value)} placeholder={t("gatewaySecurity.placeholders.uaAllow")} />
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.fields.denyUa")}</span>
            <select value={uaDenyTarget} onChange={(e) => setUADenyTarget(e.target.value as "main" | "lb" | "both")}>
              <option value="both">{t("gatewaySecurity.target.both")}</option>
              <option value="main">{t("gatewaySecurity.target.main")}</option>
              <option value="lb">{t("gatewaySecurity.target.lb")}</option>
            </select>
            <textarea className="gateway-security-list-editor" rows={6} value={uaDeny} onChange={(e) => setUADeny(e.target.value)} placeholder={t("gatewaySecurity.placeholders.uaDeny")} />
          </label>
        </div>
      </section>
      ) : null}

      {activeTab === "whitelist" ? (
      <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.whitelist")}</h3>
        <p className="page-note">{t("gatewaySecurity.whitelist.hint")}</p>
        <div className="inline-form">
          <label className="field" style={{ minWidth: 420, flex: 1 }}>
            <span>{t("gatewaySecurity.whitelist.ips")}</span>
            <input
              value={whitelistInput}
              onChange={(e) => setWhitelistInput(e.target.value)}
              placeholder={t("gatewaySecurity.whitelist.placeholder")}
            />
          </label>
          <button className="btn btn-primary" type="button" onClick={() => void onAddWhitelist()} disabled={busy || !whitelistInput.trim()}>
            {t("gatewaySecurity.whitelist.add")}
          </button>
        </div>
        <div className="table-wrap" style={{ marginTop: 12 }}>
          <table className="table">
            <thead>
              <tr>
                <th>{t("gatewaySecurity.columns.ip")}</th>
                <th>{t("gatewaySecurity.columns.asn")}</th>
                <th>{t("gatewaySecurity.columns.isp")}</th>
                <th>{t("gatewaySecurity.columns.country")}</th>
                <th>{t("gatewaySecurity.columns.time")}</th>
                <th>{t("gatewaySecurity.columns.action")}</th>
              </tr>
            </thead>
            <tbody>
              {whitelistItems.length > 0 ? whitelistItems.map((item) => (
                <tr key={item.ip}>
                  <td>{item.ip}</td>
                  <td>{item.asn ? `AS${item.asn}` : "-"}</td>
                  <td>{item.isp || "-"}</td>
                  <td>{item.country || "-"}</td>
                  <td>{item.created_at ? formatDateTimeUniversal(item.created_at) : "-"}</td>
                  <td>
                    <button className="btn btn-secondary" type="button" disabled={busy} onClick={() => void onRemoveWhitelist(item.ip)}>
                      {t("gatewaySecurity.actions.remove")}
                    </button>
                  </td>
                </tr>
              )) : (
                <tr>
                  <td colSpan={6} className="muted-row">{t("gatewaySecurity.whitelist.empty")}</td>
                </tr>
              )}
            </tbody>
          </table>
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
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.recentBans")}</h3>
        <p className="page-note">{t("gatewaySecurity.bans.recentHint")}</p>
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
                <th>{t("gatewaySecurity.columns.status")}</th>
                <th>{t("gatewaySecurity.columns.time")}</th>
                <th>{t("gatewaySecurity.columns.expires")}</th>
                <th>{t("gatewaySecurity.columns.action")}</th>
              </tr>
            </thead>
            <tbody>
              {bans.length ? (
                bans.map((ban) => {
                  const status = String(ban.status || "").toLowerCase();
                  const isActive = status === "active";
                  const statusClass = isActive ? "status-active" : status === "lifted" ? "status-disabled" : "status-suspended";
                  const statusLabel = isActive
                    ? t("gatewaySecurity.bans.status.active")
                    : status === "lifted"
                      ? t("gatewaySecurity.bans.status.lifted")
                      : t("gatewaySecurity.bans.status.expired");
                  return (
                    <tr key={ban.id}>
                      <td>{ban.id}</td>
                      <td>{ban.ip}</td>
                      <td>{ban.scope || "-"}</td>
                      <td>{ban.reason || "-"}</td>
                      <td>{ban.country || "-"}</td>
                      <td>{ban.asn ?? "-"}</td>
                      <td><span className={statusClass}>{statusLabel}</span></td>
                      <td>{formatDateTimeUniversal(ban.created_at)}</td>
                      <td>{formatDateTimeUniversal(ban.expires_at)}</td>
                      <td>
                        {isActive ? (
                          <button className="btn btn-secondary" type="button" onClick={() => void onUnban(ban.id)} disabled={busy}>
                            {t("gatewaySecurity.actions.unban")}
                          </button>
                        ) : "-"}
                      </td>
                    </tr>
                  );
                })
              ) : (
                <tr>
                  <td colSpan={10} className="muted-row">
                    {t("gatewaySecurity.empty.noRecentBans")}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>
      ) : null}

      {activeTab === "pathRedirect" ? (
      <section className="card">
        <h3 style={{ marginTop: 0 }}>{t("gatewaySecurity.sections.pathRedirect")}</h3>
        <p className="page-note">{t("gatewaySecurity.pathRedirect.pathsHint")}</p>
        <div className="inline-form">
          <label className="field">
            <span>{t("gatewaySecurity.pathRedirect.enabled")}</span>
            <label className="checkbox-row">
              <input
                type="checkbox"
                checked={pathRedirectEnabled}
                onChange={(e) => setPathRedirectEnabled(e.target.checked)}
              />
              <span>{pathRedirectEnabled ? t("common.enabled") : t("common.disabled")}</span>
            </label>
          </label>
          <label className="field">
            <span>{t("gatewaySecurity.pathRedirect.redirectUrl")}</span>
            <input
              value={pathRedirectURL}
              onChange={(e) => setPathRedirectURL(e.target.value)}
              placeholder="https://www.google.com"
            />
          </label>
        </div>
        <label className="field">
          <span>{t("gatewaySecurity.pathRedirect.paths")}</span>
          <textarea
            className="gateway-security-list-editor"
            rows={10}
            value={pathRedirectPaths}
            onChange={(e) => setPathRedirectPaths(joinLines(normalizeRedirectPathValues(e.target.value)))}
            placeholder={"/\n/wp-admin\n/xmlrpc.php"}
          />
        </label>
      </section>
      ) : null}

      {activeTab !== "datacenterAsn" && activeTab !== "whitelist" ? (
      <section className="card">
        <div className="actions">
          {activeTab === "countries" || activeTab === "pathRedirect" || activeTab === "userAgents" ? (
            <>
              <button className="btn btn-primary" type="button" onClick={() => void onSave("main")} disabled={busy}>
                {t("gatewaySecurity.actions.saveToMain")}
              </button>
              <button className="btn btn-secondary" type="button" onClick={() => void onSave("lbs")} disabled={busy}>
                {t("gatewaySecurity.actions.saveToLbs")}
              </button>
            </>
          ) : null}
          <button className="btn btn-secondary" type="button" onClick={() => void onSave()} disabled={busy}>
            {t("gatewaySecurity.actions.saveRules")}
          </button>
          {savedAt ? <span className="page-note">{t("gatewaySecurity.savedAt", { value: formatDateTimeUniversal(savedAt) })}</span> : null}
        </div>
      </section>
      ) : null}
      <section className="card">
        <div className="page-header" style={{ marginBottom: 8 }}>
          <h2 style={{ margin: 0, fontSize: 18 }}>{t("gatewaySecurity.executionConsole")}</h2>
          <button className="btn btn-secondary" type="button" onClick={() => setExecLogs([])}>
            {t("common.clear")}
          </button>
        </div>
        <textarea className="log-view" readOnly value={execLogs.join("\n")} />
      </section>
    </>
  );
}
