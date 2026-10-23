import { Fragment, FormEvent, useEffect, useMemo, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole, getSession } from "../lib/auth";
import { formatDateTimeUniversal } from "../lib/datetime";
import { isDisplayDemoLine } from "../lib/lineDisplay";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { useUIMode } from "../hooks/useUIMode";
import { useI18n } from "../i18n";

type Line = {
  id: number;
  owner_reseller_id: number;
  owner_username?: string;
  username: string;
  status: string;
  expires_at?: string;
  max_connections: number;
  first_ip?: string;
  last_ip?: string;
  first_country?: string;
  first_city?: string;
  first_isp?: string;
  first_user_agent?: string;
  active_ips?: string[];
  active_isps?: string[];
  isp_lock_enabled?: boolean;
  ua_lock_enabled?: boolean;
  ua_lock_rebind_pending?: boolean;
  first_asn?: number;
  asn_lock_enabled?: boolean;
  allowed_asn?: number[];
  last_login_at?: string;
  last_channel?: string;
  active_channels?: string[];
  last_user_agent?: string;
  last_served_by?: string;
  connection_slots?: Array<{
    session_id?: string;
    stream_id?: string;
    client_ip?: string;
    user_agent?: string;
    served_by_lb?: string;
  }>;
  notes?: string;
  active_sessions?: number;
  playlist_lock_mode?: "off" | "soft" | "strict" | "isp";
  restream_profile?: boolean;
  stream_dns_entry_id?: number;
  stream_dns_host?: string;
};

type ManagedUser = {
  id: number;
  username: string;
  role: "RESELLER" | "SUBRESELLER" | "CLIENT" | string;
  owner_user_id?: number;
  owner_username_cache?: string;
  status: string;
};

type Bouquet = {
  id: number;
  name: string;
  content_type: "live" | "vod" | "series" | "radio" | string;
  status: "active" | "disabled";
};

type PackageCredit = {
  package_code: string;
  package_name: string;
  default_credits: number;
  override_credits?: number;
  duration_hours?: number;
  max_connections?: number;
  connection_increment?: number;
  allow_create?: boolean;
  allow_extend?: boolean;
};
type PackageCatalogItem = {
  package_code: string;
  package_name: string;
  duration_hours?: number;
  max_connections?: number;
  connection_increment?: number;
  default_credits: number;
  allow_create?: boolean;
  allow_extend?: boolean;
  active?: boolean;
  sort_order?: number;
};

type CreditLedgerItem = {
  id: number;
  action: string;
  amount: number;
  from_user_id?: number;
  to_user_id?: number;
  created_at: string;
};

type StreamDNSOption = {
  id: number;
  hostname: string;
  proxy_node_id?: number;
  state: string;
};

type PasswordDialog = {
  lineId: number;
  username: string;
  password: string;
  editedPassword: string;
};

type NotesDialog = {
  lineId: number;
  username: string;
  notes: string;
};

type StreamDNSDialog = {
  lineId: number;
  username: string;
  streamDNSEntryID: number;
};

const SUPER_MOVIES_OPTION_ID = -101;
const SUPER_SERIES_OPTION_ID = -102;

type OwnerPackageOption = {
  code: string;
  label: string;
  durationHours: number;
  maxConnections: number;
  connectionIncrement: number;
  allowCreate: boolean;
  allowExtend: boolean;
};

type CreatePackageCode = string;

function RotatingISPIP(props: { rows: Array<{ ip: string; isp: string }> }) {
  const { rows } = props;
  const [idx, setIdx] = useState(0);
  const distinct = Array.from(new Map(rows.map((row) => [`${String(row.ip || "").trim()}|${String(row.isp || "").trim()}`, row])).values()).filter((row) => String(row.ip || "").trim() !== "" || String(row.isp || "").trim() !== "");
  const maxISPChars = rows.reduce((max, row) => Math.max(max, String(row.isp || "").trim().length), 0);
  const maxIPChars = rows.reduce((max, row) => Math.max(max, String(row.ip || "").trim().length), 0);
  const ispWidthCh = Math.min(34, Math.max(12, maxISPChars));
  const ipWidthCh = Math.min(24, Math.max(9, maxIPChars));
  useEffect(() => {
    if (distinct.length <= 1) {
      setIdx(0);
      return;
    }
    const timerID = window.setInterval(() => {
      setIdx((prev) => (prev + 1) % distinct.length);
    }, 8000);
    return () => window.clearInterval(timerID);
  }, [distinct.length]);
  const current = (distinct.length ? distinct[idx % distinct.length] : null) ?? rows[0] ?? { ip: "-", isp: "-" };
  return (
    <div className="line-isp-ip-list" title={rows.map((r) => `${r.isp} | ${r.ip}`).join("\n")}>
      <div className="line-isp-ip-item">
        <span style={{ width: `${ispWidthCh}ch` }}>{current.isp}</span>
        <small
          className="muted-row"
          style={{ display: "inline-block", width: `${ipWidthCh}ch`, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}
        >
          {current.ip}
        </small>
      </div>
    </div>
  );
}

function RotatingText(props: { values: string[] }) {
  const { values } = props;
  const [idx, setIdx] = useState(0);
  const distinct = Array.from(new Set(values.map((value) => String(value || "").trim()).filter((value) => value !== "")));
  const maxChars = values.reduce((max, value) => Math.max(max, String(value || "").trim().length), 0);
  const widthCh = Math.min(42, Math.max(14, maxChars));
  useEffect(() => {
    if (distinct.length <= 1) {
      setIdx(0);
      return;
    }
    const timerID = window.setInterval(() => {
      setIdx((prev) => (prev + 1) % distinct.length);
    }, 8000);
    return () => window.clearInterval(timerID);
  }, [distinct.length]);
  const current = distinct[idx % Math.max(distinct.length, 1)] ?? values[0] ?? "-";
  return (
    <span
      title={values.join("\n")}
      style={{ display: "inline-block", width: `${widthCh}ch`, whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}
    >
      {current}
    </span>
  );
}

function lineConnectionDetails(line: Line): Array<{ key: string; channel: string; ip: string; userAgent: string }> {
  const slots = Array.isArray(line.connection_slots) ? line.connection_slots : [];
  if (slots.length > 0) {
    return slots.map((slot, idx) => ({
      key: String(slot.session_id || `${line.id}-${idx}`),
      channel: String(slot.stream_id || "").trim() || String(line.last_channel || "").trim() || "-",
      ip: String(slot.client_ip || "").trim() || String(line.last_ip || "").trim() || "-",
      userAgent: String(slot.user_agent || "").trim() || String(line.last_user_agent || "").trim() || "-"
    }));
  }
  const channels = Array.isArray(line.active_channels)
    ? line.active_channels.map((value) => String(value || "").trim()).filter((value) => value !== "")
    : [];
  const ips = Array.isArray(line.active_ips)
    ? line.active_ips.map((value) => String(value || "").trim()).filter((value) => value !== "")
    : [];
  const count = Math.max(channels.length, ips.length, Number(line.active_sessions || 0), 0);
  const rows: Array<{ key: string; channel: string; ip: string; userAgent: string }> = [];
  for (let idx = 0; idx < count; idx += 1) {
    rows.push({
      key: `${line.id}-${idx}`,
      channel: channels[idx] || channels[0] || String(line.last_channel || "").trim() || "-",
      ip: ips[idx] || ips[0] || String(line.last_ip || "").trim() || "-",
      userAgent: String(line.last_user_agent || "").trim() || "-"
    });
  }
  return rows;
}

export default function LinesPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const location = useLocation();
  const role = getRole();
  const canSelectStreamDNS = role === "ADMIN";
  const canViewUserAgentFilter = role === "ADMIN";
  const canViewServedBy = role === "ADMIN";
  const canViewOwnerFilter = role !== "SUBRESELLER";
  const canViewOwnerColumn = role !== "SUBRESELLER";
  const session = getSession();
  const currentUserID = Number(session?.userId ?? 0);
  const { isMobileUI } = useUIMode();
  const [activeTab, setActiveTab] = useState<"lines" | "resellers" | "subresellers" | "credits">("lines");
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("");
  const [sessionState, setSessionState] = useState<"" | "ONLINE" | "OFFLINE">("");
  const [agentFilter, setAgentFilter] = useState("");
  const [servedByFilter, setServedByFilter] = useState("");
  const [ownerFilterUserID, setOwnerFilterUserID] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState<"50" | "100" | "250" | "all">("50");
  const [linesPage, setLinesPage] = useState(0);
  const [items, setItems] = useState<Line[]>([]);
  const [expandedLineIds, setExpandedLineIds] = useState<number[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [showCreate, setShowCreate] = useState(false);
  const [newUsername, setNewUsername] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [newPackageCode, setNewPackageCode] = useState<CreatePackageCode>("demo_24h");
  const [newOwnerResellerID, setNewOwnerResellerID] = useState(0);
  const [availableBouquets, setAvailableBouquets] = useState<Bouquet[]>([]);
  const [newBouquetIDs, setNewBouquetIDs] = useState<number[]>([SUPER_MOVIES_OPTION_ID, SUPER_SERIES_OPTION_ID]);
  const [newPlaylistLockMode, setNewPlaylistLockMode] = useState<"off" | "soft" | "strict" | "isp">("off");
  const [newRestreamProfile, setNewRestreamProfile] = useState(false);
  const [newRestreamMaxConnections, setNewRestreamMaxConnections] = useState(1);
  const [newUnlimitedNoExpiry, setNewUnlimitedNoExpiry] = useState(false);
  const [streamDNSOptions, setStreamDNSOptions] = useState<StreamDNSOption[]>([]);
  const [newStreamDNSEntryID, setNewStreamDNSEntryID] = useState(0);
  const [openActionId, setOpenActionId] = useState<number | null>(null);
  const openActionButtonRef = useRef<HTMLButtonElement | null>(null);
  const openActionMenuRef = useRef<HTMLDivElement | null>(null);
  const [extendLine, setExtendLine] = useState<Line | null>(null);
  const [extendPackageCode, setExtendPackageCode] = useState<CreatePackageCode>("full_1m");
  const [packagePricesByOwner, setPackagePricesByOwner] = useState<Record<number, Record<string, number>>>({});
  const [packageRowsByOwner, setPackageRowsByOwner] = useState<Record<number, PackageCredit[]>>({});
  const [adminPackageCatalog, setAdminPackageCatalog] = useState<PackageCredit[]>([]);
  const [passwordDialog, setPasswordDialog] = useState<PasswordDialog | null>(null);
  const [notesDialog, setNotesDialog] = useState<NotesDialog | null>(null);
  const [streamDNSDialog, setStreamDNSDialog] = useState<StreamDNSDialog | null>(null);
  const { showConfirmDialog, showInfoDialog, dialogElement, isDialogOpen } = usePanelDialogs();
  const [resellers, setResellers] = useState<ManagedUser[]>([]);
  const [subresellers, setSubresellers] = useState<ManagedUser[]>([]);
  const [newManagedUsername, setNewManagedUsername] = useState("");
  const [newManagedPassword, setNewManagedPassword] = useState("");
  const [newSubOwnerUserID, setNewSubOwnerUserID] = useState(0);
  const [creditBalance, setCreditBalance] = useState(0);
  const [creditLedger, setCreditLedger] = useState<CreditLedgerItem[]>([]);
  const [creditUserID, setCreditUserID] = useState(0);
  const [topupAmount, setTopupAmount] = useState(0);
  const [topupUserID, setTopupUserID] = useState(0);
  const [transferToUserID, setTransferToUserID] = useState(0);
  const [transferAmount, setTransferAmount] = useState(0);
  const [pricingUserID, setPricingUserID] = useState(0);
  const [linePrice, setLinePrice] = useState(1);

  const randomFromCharset = (length: number, chars: string) => {
    let out = "";
    for (let i = 0; i < length; i += 1) out += chars[Math.floor(Math.random() * chars.length)];
    return out;
  };
  const generateUsername = () => `${randomFromCharset(1, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")}${randomFromCharset(13, "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789")}`;
  const generatePassword = () => randomFromCharset(16, "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!@#$%");
  const normalizeCountryCode = (raw?: string) => {
    const code = String(raw ?? "").trim().toUpperCase();
    return /^[A-Z]{2}$/.test(code) ? code : "";
  };
  const isLineOnline = (line: Line) => {
    return Number(line.active_sessions ?? 0) > 0;
  };
  const lineSessionCount = (line: Line) => Math.max(0, Number(line.active_sessions ?? 0) || 0);
  const isMultiConnectionLine = (line: Line) => isLineOnline(line) && lineSessionCount(line) > 1;
  const toggleLineSessions = (lineId: number) => {
    setExpandedLineIds((prev) => (prev.includes(lineId) ? prev.filter((id) => id !== lineId) : [...prev, lineId]));
  };
  const tableColCount = 13 + (canViewOwnerColumn ? 1 : 0) + (canViewServedBy ? 1 : 0);
  const isDemoBadge = (line: Line) => isDisplayDemoLine(line.status, line.expires_at);
  const lineTypeClass = (line: Line) => {
    if (line.status === "SUSPENDED" || line.status === "EXPIRED" || line.status === "BANNED") return "status-disabled";
    if (isDemoBadge(line)) return "status-suspended";
    return "status-active";
  };
  const lineTypeLabel = (line: Line) => {
    if (line.status === "SUSPENDED") return t("lines.status.disabled");
    if (line.status === "EXPIRED") return t("lines.status.expired");
    if (line.status === "BANNED") return t("lines.status.banned");
    if (isDemoBadge(line)) return t("lines.status.demo");
    if (line.restream_profile) return t("lines.status.restream");
    return t("lines.status.paid");
  };
  const resetCreateLineForm = () => {
    setNewUsername("");
    setNewPassword("");
    setNewPackageCode("demo_24h");
    setNewOwnerResellerID(0);
    setNewBouquetIDs([SUPER_MOVIES_OPTION_ID, SUPER_SERIES_OPTION_ID]);
    setNewPlaylistLockMode("off");
    setNewRestreamProfile(false);
    setNewRestreamMaxConnections(1);
    setNewUnlimitedNoExpiry(false);
    setNewStreamDNSEntryID(0);
  };
  const onToggleCreate = () => {
    setShowCreate((old) => {
      const next = !old;
      if (next) resetCreateLineForm();
      return next;
    });
  };
  const isRefreshPaused = () =>
    openActionId !== null || extendLine !== null || passwordDialog !== null || notesDialog !== null || streamDNSDialog !== null || isDialogOpen || showCreate;

  async function loadLines(options?: { silent?: boolean }) {
    const silent = options?.silent === true;
    try {
      if (!silent) setError("");
      // Always load the full list; "Afișează N" paginates rows client-side (by count, not by ID window).
      const resp = await apiGet<{ items: Line[]; stream_dns_options?: StreamDNSOption[] }>("/api/lines?limit=all&include_connection_slots=1");
      setItems(resp.items ?? []);
      if (Array.isArray(resp.stream_dns_options)) {
        setStreamDNSOptions(
          (resp.stream_dns_options ?? [])
            .filter((item) => Number(item.id || 0) > 0)
            .sort((a, b) => String(a.hostname || "").localeCompare(String(b.hostname || "")))
        );
      }
    } catch (err) {
      if (!silent) setError(err instanceof Error ? err.message : t("lines.errors.loadLines"));
    }
  }

  const loadManagedUsers = async (targetRole: "RESELLER" | "SUBRESELLER") => {
    const resp = await apiGet<{ items: ManagedUser[] }>(`/api/admin/users?role=${targetRole}`);
    if (targetRole === "RESELLER") {
      const next = resp.items ?? [];
      setResellers(next);
      if (next.length > 0 && newSubOwnerUserID <= 0) {
        setNewSubOwnerUserID(next[0].id);
      }
    } else setSubresellers(resp.items ?? []);
  };

  const loadCredits = async () => {
    const path = role === "ADMIN" && creditUserID > 0 ? `/api/admin/credits?user_id=${creditUserID}` : "/api/admin/credits";
    const resp = await apiGet<{ balance: number; ledger: CreditLedgerItem[] }>(path);
    setCreditBalance(Number(resp.balance ?? 0));
    setCreditLedger(resp.ledger ?? []);
  };

  const loadBouquets = async () => {
    const resp = await apiGet<{ items: Bouquet[] }>("/api/bouquets");
    const items = (resp.items ?? []).filter((x) => x.status === "active");
    setAvailableBouquets(items);
  };

  const loadLinePrice = async () => {
    const path = role === "ADMIN" && pricingUserID > 0 ? `/api/admin/line-pricing?user_id=${pricingUserID}` : "/api/admin/line-pricing";
    const resp = await apiGet<{ price: number }>(path);
    setLinePrice(Number(resp.price ?? 1));
  };
  const mapActiveCatalogRows = (items: PackageCatalogItem[]): PackageCredit[] => {
    return (items ?? [])
      .filter((item) => item.active !== false)
      .map((item) => ({
        package_code: String(item.package_code || "").trim(),
        package_name: String(item.package_name || "").trim(),
        default_credits: Number(item.default_credits ?? 0),
        duration_hours: Math.max(0, Number(item.duration_hours ?? 0) || 0),
        max_connections: Math.max(1, Number(item.max_connections ?? 1) || 1),
        connection_increment: Math.max(0, Number(item.connection_increment ?? 0) || 0),
        allow_create: item.allow_create !== false,
        allow_extend: item.allow_extend !== false,
        sort_order: Math.max(1, Number(item.sort_order ?? 1000) || 1000)
      }))
      .filter((item) => item.package_code !== "");
  };
  const loadAdminPackageCatalog = async () => {
    if (role !== "ADMIN") return;
    try {
      const resp = await apiGet<{ items: PackageCatalogItem[] }>("/api/admin/packages/catalog");
      const rows = mapActiveCatalogRows(resp.items ?? []);
      setAdminPackageCatalog(rows);
      setPackageRowsByOwner((old) => ({ ...old, 0: rows }));
    } catch {
      // keep current cache
    }
  };

  useEffect(() => {
    void loadLines();
    if (role === "ADMIN") {
      void loadManagedUsers("RESELLER");
      void loadManagedUsers("SUBRESELLER");
      void loadAdminPackageCatalog();
    } else if (role === "RESELLER") {
      void loadManagedUsers("SUBRESELLER");
    }
    void loadBouquets();
  }, []);

  useEffect(() => {
    if (activeTab !== "lines") return;
    void loadLines();
  }, [activeTab]);

  useEffect(() => {
    setLinesPage(0);
  }, [rowsPerPage, search, status, sessionState, agentFilter, servedByFilter, ownerFilterUserID]);

  useEffect(() => {
    const params = new URLSearchParams(location.search);
    const sessionParam = String(params.get("session") || "").trim().toUpperCase();
    if (sessionParam === "ONLINE" || sessionParam === "OFFLINE") {
      setSessionState(sessionParam);
      return;
    }
    setSessionState("");
  }, [location.search]);

  useEffect(() => {
    if (activeTab !== "lines") return;
    const refreshFast = () => {
      if (isRefreshPaused()) return;
      void loadLines({ silent: true });
    };
    const onFocus = () => refreshFast();
    const onVisibility = () => {
      if (document.visibilityState === "visible") refreshFast();
    };
    const intervalId = window.setInterval(refreshFast, 2000);
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      window.clearInterval(intervalId);
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [activeTab, openActionId, extendLine, passwordDialog, notesDialog, streamDNSDialog, isDialogOpen, showCreate]);

  useEffect(() => {
    if (openActionId === null) {
      openActionButtonRef.current = null;
      openActionMenuRef.current = null;
      return;
    }
    const onPointerDown = (event: MouseEvent | TouchEvent) => {
      const target = event.target as Node | null;
      if (!target) return;
      const inMenu = openActionMenuRef.current?.contains(target) ?? false;
      const inButton = openActionButtonRef.current?.contains(target) ?? false;
      if (!inMenu && !inButton) setOpenActionId(null);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") setOpenActionId(null);
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("touchstart", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("touchstart", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [openActionId]);

  const filtered = useMemo(
    () =>
      items.filter((line) => {
        const matchesStatus = !status || line.status === status;
        const isOnline = isLineOnline(line);
        const matchesSession = !sessionState || (sessionState === "ONLINE" ? isOnline : !isOnline);
        const q = search.trim().toLowerCase();
        const lineNotes = String(line.notes ?? "").toLowerCase();
        const matchesSearch = !q || line.username.toLowerCase().includes(q) || lineNotes.includes(q);
        const ua = agentFilter.trim().toLowerCase();
        const lineUA = String(line.last_user_agent ?? "").trim().toLowerCase();
        const matchesAgent = !canViewUserAgentFilter || !ua || lineUA === ua;
        const served = servedByFilter.trim().toLowerCase();
        const lineServedBy = String(line.last_served_by ?? "").trim().toLowerCase();
        const matchesServedBy = !canViewServedBy || !served || lineServedBy === served;
        const matchesOwner = ownerFilterUserID <= 0 || Number(line.owner_reseller_id || 0) === ownerFilterUserID;
        return matchesStatus && matchesSearch && matchesSession && matchesAgent && matchesServedBy && matchesOwner;
      }),
    [items, search, status, sessionState, agentFilter, servedByFilter, ownerFilterUserID, canViewUserAgentFilter, canViewServedBy]
  );
  const pageSize = rowsPerPage === "all" ? 0 : Number(rowsPerPage) || 50;
  const totalFiltered = filtered.length;
  const totalPages = pageSize > 0 ? Math.max(1, Math.ceil(totalFiltered / pageSize)) : 1;
  const safePage = Math.min(linesPage, totalPages - 1);
  const pagedLines = useMemo(() => {
    if (pageSize <= 0) return filtered;
    const start = Math.max(0, safePage) * pageSize;
    return filtered.slice(start, start + pageSize);
  }, [filtered, pageSize, safePage]);
  const userAgentFilterOptions = useMemo(() => {
    const set = new Set<string>();
    for (const line of items) {
      const ua = String(line.last_user_agent ?? "").trim();
      if (!ua) continue;
      set.add(ua);
    }
    return [...set].sort((a, b) => a.localeCompare(b));
  }, [items]);
  const servedByFilterOptions = useMemo(() => {
    const set = new Set<string>();
    for (const line of items) {
      const servedBy = String(line.last_served_by ?? "").trim();
      if (!servedBy) continue;
      set.add(servedBy);
    }
    return [...set].sort((a, b) => a.localeCompare(b));
  }, [items]);
  const ownerFilterOptions = useMemo(() => {
    const byID = new Map<number, string>();
    for (const line of items) {
      const id = Number(line.owner_reseller_id || 0);
      if (id <= 0) continue;
      if (byID.has(id)) continue;
      const labelBase = String(line.owner_username || `#${id}`);
      byID.set(id, labelBase);
    }
    for (const item of resellers) {
      const id = Number(item.id || 0);
      if (id <= 0) continue;
      byID.set(id, byID.get(id) || item.username || `#${id}`);
    }
    for (const item of subresellers) {
      const id = Number(item.id || 0);
      if (id <= 0) continue;
      byID.set(id, byID.get(id) || item.username || `#${id}`);
    }
    return [...byID.entries()]
      .map(([id, base]) => {
        const isReseller = resellers.some((x) => x.id === id);
        const isSubreseller = subresellers.some((x) => x.id === id);
        const prefix = isSubreseller
          ? t("lines.ownerFilter.subreseller")
          : isReseller
            ? t("lines.ownerFilter.reseller")
            : role === "ADMIN" && id === currentUserID
              ? t("lines.ownerFilter.admin")
              : t("lines.ownerFilter.owner");
        return { id, label: `${prefix}: ${base}` };
      })
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [items, resellers, subresellers, role, currentUserID, t]);
  const ownerOptions = useMemo(() => {
    if (role === "ADMIN") {
      return [
        { value: 0, label: t("lines.ownerOption.adminMyAccount") },
        ...resellers.map((item) => ({ value: item.id, label: `${t("lines.ownerFilter.reseller")}: ${item.username}` })),
        ...subresellers.map((item) => ({ value: item.id, label: `${t("lines.ownerFilter.subreseller")}: ${item.username}` }))
      ];
    }
    if (role === "RESELLER") {
      return [
        { value: 0, label: t("lines.ownerOption.myAccount") },
        ...subresellers.map((item) => ({ value: item.id, label: `${t("lines.ownerFilter.subreseller")}: ${item.username}` }))
      ];
    }
    return [];
  }, [role, resellers, subresellers, t]);
  const createManualBouquetOptions = useMemo(
    () => availableBouquets.filter((bq) => !["vod", "series"].includes(String(bq.content_type || "").toLowerCase())),
    [availableBouquets]
  );
  const createAllBouquetIDs = useMemo(
    () => [SUPER_MOVIES_OPTION_ID, SUPER_SERIES_OPTION_ID, ...createManualBouquetOptions.map((bq) => bq.id)],
    [createManualBouquetOptions]
  );
  const toggleCreateBouquet = (id: number, checked: boolean) => {
    setNewBouquetIDs((prev) => {
      const set = new Set(prev);
      if (checked) {
        set.add(id);
      } else {
        set.delete(id);
      }
      return [...set];
    });
  };

  const onShowPassword = async (lineId: number) => {
    try {
      const resp = await apiGet<{ password: string }>(`/api/lines/${lineId}/password`);
      const line = items.find((x) => x.id === lineId);
      setPasswordDialog({
        lineId,
        username: line?.username ?? `#${lineId}`,
        password: resp.password,
        editedPassword: resp.password
      });
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : t("lines.errors.readPassword"));
    }
  };
  const closePasswordDialog = () => setPasswordDialog(null);
  const copyPassword = async () => {
    if (!passwordDialog) return;
    try {
      await navigator.clipboard.writeText(passwordDialog.editedPassword);
    } catch {
      // noop
    }
  };
  const savePassword = async () => {
    if (!passwordDialog) return;
    const nextPassword = passwordDialog.editedPassword.trim();
    if (!nextPassword) {
      await showInfoDialog(t("lines.errors.passwordRequired"));
      return;
    }
    const ok = await showConfirmDialog(t("lines.confirm.savePassword", { username: passwordDialog.username }));
    if (!ok) return;
    try {
      setBusy(true);
      await apiPatch(`/api/lines/${passwordDialog.lineId}/password`, { password: nextPassword });
      setPasswordDialog((old) => (old ? { ...old, password: nextPassword, editedPassword: nextPassword } : old));
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : t("lines.errors.savePassword"));
    } finally {
      setBusy(false);
    }
  };

  const onCreateLine = async (event: FormEvent) => {
    event.preventDefault();
    const username = newUsername.trim() || generateUsername();
    const password = newPassword.trim() || generatePassword();
    const ownerUserID = createOwnerUserID();
    const createOptions = getOwnerPackageOptions(ownerUserID, true);
    const selectedPackage = createOptions.find((item) => item.code === newPackageCode) ?? createOptions[0];
    if (!selectedPackage) {
      setError(t("lines.errors.createLine"));
      return;
    }
    const superMovies = newBouquetIDs.includes(SUPER_MOVIES_OPTION_ID);
    const superShows = newBouquetIDs.includes(SUPER_SERIES_OPTION_ID);
    const manualBouquetIDs = newBouquetIDs.filter((id) => id > 0);
    const payload: Record<string, unknown> = {
      owner_reseller_id: newOwnerResellerID,
      username,
      password,
      max_connections: newRestreamProfile ? Math.max(1, Number(newRestreamMaxConnections || 1)) : selectedPackage.maxConnections,
      bouquet_ids: manualBouquetIDs,
      super_movies: superMovies,
      super_shows: superShows,
      playlist_lock_mode: newRestreamProfile ? "off" : newPlaylistLockMode,
      restream_profile: newRestreamProfile
    };
    if (canSelectStreamDNS && newStreamDNSEntryID > 0) {
      payload.stream_dns_entry_id = newStreamDNSEntryID;
    }
    payload.package_code = selectedPackage.code;
    if (role === "ADMIN") {
      payload.unlimited_no_expiry = newUnlimitedNoExpiry;
    }
    if (!newUnlimitedNoExpiry && selectedPackage.durationHours > 0) {
      const next = new Date(Date.now() + selectedPackage.durationHours * 60 * 60 * 1000);
      payload.expires_at = next.toISOString();
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/lines", payload);
      resetCreateLineForm();
      setShowCreate(false);
      await Promise.all([loadLines(), loadCredits()]);
    } catch (err) {
      const message = err instanceof Error ? err.message : t("lines.errors.createLine");
      if (message.toLowerCase().includes("insufficient credits")) {
        setError("");
        await showInfoDialog(t("lines.errors.insufficientCredits"));
        return;
      }
      setError(message);
    } finally {
      setBusy(false);
    }
  };

  const onCreateManagedUser = async (targetRole: "RESELLER" | "SUBRESELLER") => {
    if (!newManagedUsername.trim() || !newManagedPassword.trim()) return;
    try {
      setBusy(true);
      const payload: Record<string, unknown> = {
        username: newManagedUsername.trim(),
        password: newManagedPassword.trim(),
        role: targetRole
      };
      if (targetRole === "SUBRESELLER" && role === "ADMIN") {
        if (newSubOwnerUserID <= 0) {
          setError(t("lines.errors.selectOwnerReseller"));
          return;
        }
        payload.owner_user_id = newSubOwnerUserID;
      }
      await apiPost("/api/admin/users", payload);
      setNewManagedUsername("");
      setNewManagedPassword("");
      await loadManagedUsers(targetRole);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.createManagedUser"));
    } finally {
      setBusy(false);
    }
  };

  const onChangeManagedStatus = async (id: number, nextStatus: "ACTIVE" | "SUSPENDED") => {
    try {
      setBusy(true);
      await apiPatch(`/api/admin/users/${id}`, { status: nextStatus });
      if (activeTab === "resellers") await loadManagedUsers("RESELLER");
      if (activeTab === "subresellers") await loadManagedUsers("SUBRESELLER");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.updateManagedStatus"));
    } finally {
      setBusy(false);
    }
  };

  const onTopup = async () => {
    if (role !== "ADMIN" || topupUserID <= 0 || topupAmount <= 0) return;
    try {
      setBusy(true);
      await apiPost("/api/admin/credits", { user_id: topupUserID, amount: topupAmount });
      await loadCredits();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.topupCredits"));
    } finally {
      setBusy(false);
    }
  };

  const onTransferCredits = async () => {
    if (transferToUserID <= 0 || transferAmount <= 0) return;
    try {
      setBusy(true);
      await apiPost("/api/admin/credits/transfer", { to_user_id: transferToUserID, amount: transferAmount });
      await loadCredits();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.transferCredits"));
    } finally {
      setBusy(false);
    }
  };

  const onSaveLinePrice = async () => {
    try {
      setBusy(true);
      const payload: Record<string, unknown> = { price: linePrice };
      if (role === "ADMIN" && pricingUserID > 0) payload.user_id = pricingUserID;
      await apiPost("/api/admin/line-pricing", payload);
      await loadLinePrice();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.saveLinePrice"));
    } finally {
      setBusy(false);
    }
  };

  const onExtendLine = async (lineId: number, packageCode: CreatePackageCode) => {
    const ownerID = Number(items.find((line) => line.id === lineId)?.owner_reseller_id ?? 0);
    const selectedPackage = getOwnerPackageOptions(ownerID, false).find((item) => item.code === packageCode);
    if (!selectedPackage) return;
    const payload: Record<string, unknown> = {
      package_code: selectedPackage.code
    };
    try {
      setBusy(true);
      await apiPost(`/api/lines/${lineId}/extend`, payload);
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.extendLine"));
    } finally {
      setBusy(false);
    }
  };
  const createOwnerUserID = () => {
    if (role === "ADMIN") {
      return newOwnerResellerID > 0 ? newOwnerResellerID : 0;
    }
    return newOwnerResellerID > 0 ? newOwnerResellerID : currentUserID;
  };
  const ensureOwnerPackagePrices = async (ownerUserID: number, force = false) => {
    if (ownerUserID <= 0) {
      if (role !== "ADMIN") return;
      if (!force && packageRowsByOwner[0]) return;
      if (adminPackageCatalog.length > 0) {
        setPackageRowsByOwner((old) => ({ ...old, 0: adminPackageCatalog }));
        return;
      }
      try {
        const resp = await apiGet<{ items: PackageCatalogItem[] }>("/api/admin/packages/catalog");
        const rows = mapActiveCatalogRows(resp.items ?? []);
        setPackageRowsByOwner((old) => ({ ...old, 0: rows }));
        setAdminPackageCatalog(rows);
        return;
      } catch {
        return;
      }
    }
    if (!force && packagePricesByOwner[ownerUserID]) return;
    try {
      const resp = await apiGet<{ packages: PackageCredit[] }>(`/api/admin/users/${ownerUserID}/settings`);
      const rows = resp.packages ?? [];
      const priceMap: Record<string, number> = {};
      rows.forEach((pkg) => {
        const value = Number(pkg.override_credits ?? pkg.default_credits);
        if (!Number.isFinite(value) || value <= 0) return;
        priceMap[String(pkg.package_code)] = value;
      });
      setPackagePricesByOwner((old) => ({ ...old, [ownerUserID]: priceMap }));
      setPackageRowsByOwner((old) => ({ ...old, [ownerUserID]: rows }));
      if (role === "ADMIN" && rows.length === 0) {
        const fallbackRows = packageRowsByOwner[0] ?? adminPackageCatalog;
        if (fallbackRows.length > 0) {
          setPackageRowsByOwner((old) => ({ ...old, [ownerUserID]: fallbackRows }));
          return;
        }
        try {
          const catalogResp = await apiGet<{ items: PackageCatalogItem[] }>("/api/admin/packages/catalog");
          const catalogRows = mapActiveCatalogRows(catalogResp.items ?? []);
          setAdminPackageCatalog(catalogRows);
          setPackageRowsByOwner((old) => ({ ...old, 0: catalogRows, [ownerUserID]: catalogRows }));
        } catch {
          // keep silent behavior
        }
      }
    } catch {
      if (role === "ADMIN") {
        const fallbackRows = packageRowsByOwner[0] ?? adminPackageCatalog;
        if (fallbackRows.length > 0) {
          setPackageRowsByOwner((old) => ({ ...old, [ownerUserID]: fallbackRows }));
        }
      }
      // Silent fallback: extend still works even if prices cannot be shown.
    }
  };
  const formatCredits = (value: number) => {
    if (!Number.isFinite(value)) return "";
    if (Math.abs(value - Math.round(value)) < 0.000001) return String(Math.round(value));
    return value.toFixed(2);
  };
  function getOwnerPackageOptions(ownerUserID: number, forCreate: boolean): OwnerPackageOption[] {
    const rows = ownerUserID <= 0 && role === "ADMIN"
      ? (packageRowsByOwner[0] ?? adminPackageCatalog)
      : (packageRowsByOwner[ownerUserID] ?? []);
    const options = rows
      .map((row) => ({
        code: String(row.package_code || "").trim(),
        label: String(row.package_name || "").trim() || String(row.package_code || "").trim(),
        durationHours: Math.max(0, Number(row.duration_hours ?? 0) || 0),
        maxConnections: Math.max(1, Number(row.max_connections ?? 1) || 1),
        connectionIncrement: Math.max(0, Number(row.connection_increment ?? 0) || 0),
        allowCreate: row.allow_create !== false,
        allowExtend: row.allow_extend !== false
      }))
      .filter((item) => item.code !== "");
    if (role === "ADMIN") return options;
    const filtered = options.filter((item) => (forCreate ? item.allowCreate : item.allowExtend));
    return filtered;
  }
  const packageVolumeHint = (pkg: { durationHours: number; connectionIncrement: number }) => {
    const hours = Number(pkg.durationHours || 0);
    const connInc = Number(pkg.connectionIncrement || 0);
    const durationPart =
      hours <= 0
        ? ""
        : hours === 24
          ? "+24h"
          : hours % 24 === 0
            ? `+${hours / 24} zile`
            : `+${hours} ore`;
    const connPart = connInc > 0 ? `+${connInc} conexiune${connInc === 1 ? "" : "i"}` : "";
    if (durationPart && connPart) return `${durationPart} / ${connPart}`;
    return durationPart || connPart || "";
  };
  const extendOptionLabel = (pkg: OwnerPackageOption) => {
    const ownerUserID = Number(extendLine?.owner_reseller_id ?? 0);
    const volume = packageVolumeHint(pkg);
    const baseLabel = volume ? `${pkg.label} (${volume})` : pkg.label;
    if (ownerUserID <= 0) return baseLabel;
    const code = pkg.code;
    const credits = packagePricesByOwner[ownerUserID]?.[code];
    if (!Number.isFinite(credits) || (credits ?? 0) <= 0) return baseLabel;
    const amount = formatCredits(Number(credits));
    return `${baseLabel} | ${amount} CREDIT${Number(credits) === 1 ? "" : "E"}`;
  };
  const createOptionLabel = (pkg: OwnerPackageOption) => {
    const ownerUserID = createOwnerUserID();
    const volume = packageVolumeHint(pkg);
    const baseLabel = volume ? `${pkg.label} (${volume})` : pkg.label;
    if (ownerUserID <= 0) return baseLabel;
    const code = pkg.code;
    const credits = packagePricesByOwner[ownerUserID]?.[code];
    if (!Number.isFinite(credits) || (credits ?? 0) <= 0) return baseLabel;
    const amount = formatCredits(Number(credits));
    return `${baseLabel} | ${amount} CREDIT${Number(credits) === 1 ? "" : "E"}`;
  };
  const onConfirmExtend = async () => {
    if (!extendLine) return;
    const lineId = extendLine.id;
    const packageCode = extendPackageCode;
    setExtendLine(null);
    await onExtendLine(lineId, packageCode);
  };
  useEffect(() => {
    if (!showCreate) return;
    const ownerUserID = createOwnerUserID();
    if (ownerUserID <= 0) return;
    void ensureOwnerPackagePrices(ownerUserID, true);
  }, [showCreate, role, newOwnerResellerID, currentUserID]);
  const createPackageOptionsForOwner = getOwnerPackageOptions(createOwnerUserID(), true);
  const createSelectedPackage = createPackageOptionsForOwner.find((item) => item.code === newPackageCode) ?? createPackageOptionsForOwner[0] ?? null;
  const extendPackageOptionsForOwner = getOwnerPackageOptions(Number(extendLine?.owner_reseller_id ?? 0), false);
  useEffect(() => {
    if (!showCreate) return;
    if (createPackageOptionsForOwner.length <= 0) return;
    const selectedExists = createPackageOptionsForOwner.some((item) => item.code === newPackageCode);
    if (!selectedExists) {
      setNewPackageCode(createPackageOptionsForOwner[0].code);
    }
  }, [showCreate, createPackageOptionsForOwner, newPackageCode]);
  useEffect(() => {
    if (!extendLine) return;
    if (extendPackageOptionsForOwner.length <= 0) return;
    const selectedExists = extendPackageOptionsForOwner.some((item) => item.code === extendPackageCode);
    if (!selectedExists) {
      setExtendPackageCode(extendPackageOptionsForOwner[0].code);
    }
  }, [extendLine, extendPackageOptionsForOwner, extendPackageCode]);
  const onDisable = async (lineId: number) => {
    if (!(await showConfirmDialog(t("lines.confirm.disableUser")))) return;
    try {
      setBusy(true);
      await apiPatch(`/api/lines/${lineId}`, { status: "SUSPENDED" });
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.disableLine"));
    } finally {
      setBusy(false);
    }
  };
  const onEnable = async (lineId: number) => {
    if (!(await showConfirmDialog(t("lines.confirm.enableUser")))) return;
    try {
      setBusy(true);
      await apiPatch(`/api/lines/${lineId}`, { status: "ACTIVE" });
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.enableLine"));
    } finally {
      setBusy(false);
    }
  };
  const onDeletePermanent = async (lineId: number) => {
    if (!(await showConfirmDialog(t("lines.confirm.deleteUser")))) return;
    if (!(await showConfirmDialog(t("lines.confirm.deleteUserSecond")))) return;
    try {
      setBusy(true);
      await apiDelete(`/api/lines/${lineId}`);
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.deleteUser"));
    } finally {
      setBusy(false);
    }
  };
  const onAddConnection = async (line: Line) => {
    try {
      await apiPatch(`/api/lines/${line.id}`, { max_connections: Math.max(1, line.max_connections + 1) });
      await loadLines();
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : t("lines.errors.addConnection"));
    }
  };
  const onKillConnection = async (lineId: number) => {
    if (!(await showConfirmDialog(t("lines.confirm.killSessions")))) return;
    try {
      setBusy(true);
      await apiPost(`/api/lines/${lineId}/kill`, {});
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.killSessions"));
    } finally {
      setBusy(false);
    }
  };
  const onCopyPlaylistURL = async (lineId: number) => {
    try {
      const resp = await apiGet<{ playlist_url: string }>(`/api/lines/${lineId}/playlist-key`);
      if (resp.playlist_url) {
        await navigator.clipboard.writeText(resp.playlist_url);
        await showInfoDialog(t("lines.info.playlistCopied"));
      }
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : t("lines.errors.copyPlaylist"));
    }
  };
  const getLineXtreamCredentials = async (lineId: number) => {
    const line = items.find((x) => x.id === lineId);
    if (!line?.username?.trim()) throw new Error(t("lines.errors.lineUsernameMissing"));
    const resp = await apiGet<{ password: string }>(`/api/lines/${lineId}/password`);
    const password = String(resp.password ?? "").trim();
    if (!password) throw new Error(t("lines.errors.linePasswordMissing"));
    return { username: line.username.trim(), password };
  };
  const getStreamBaseURLFromPlaylistKey = async (lineId: number) => {
    const resp = await apiGet<{ playlist_url: string }>(`/api/lines/${lineId}/playlist-key`);
    const playlistURL = String(resp.playlist_url ?? "").trim();
    if (!playlistURL) throw new Error(t("lines.errors.playlistMissing"));
    const parsed = new URL(playlistURL);
    return `${parsed.protocol}//${parsed.host}`;
  };
  const onCopyXtreamLikeURL = async (lineId: number) => {
    try {
      const { username, password } = await getLineXtreamCredentials(lineId);
      const base = await getStreamBaseURLFromPlaylistKey(lineId);
      const url = `${base}/get_xtream.php?username=${encodeURIComponent(username)}&password=${encodeURIComponent(password)}&type=m3u_plus&output=mpegts`;
      await navigator.clipboard.writeText(url);
      await showInfoDialog(t("lines.info.xtreamCopied"));
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : t("lines.errors.copyXtream"));
    }
  };
  const onCopyXtreamLikeHLSURL = async (lineId: number) => {
    try {
      const { username, password } = await getLineXtreamCredentials(lineId);
      const base = await getStreamBaseURLFromPlaylistKey(lineId);
      const url = `${base}/get_xtream.php?username=${encodeURIComponent(username)}&password=${encodeURIComponent(password)}&type=m3u_plus&output=m3u8&compat=xtream_hls`;
      await navigator.clipboard.writeText(url);
      await showInfoDialog(t("lines.info.xtreamCopied"));
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : t("lines.errors.copyXtream"));
    }
  };
  const onCopyEPGURL = async (lineId: number) => {
    try {
      const { username, password } = await getLineXtreamCredentials(lineId);
      const base = await getStreamBaseURLFromPlaylistKey(lineId);
      const url = `${base}/xmltv.php?username=${encodeURIComponent(username)}&password=${encodeURIComponent(password)}`;
      await navigator.clipboard.writeText(url);
      await showInfoDialog(t("lines.info.epgCopied"));
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : t("lines.errors.copyEpg"));
    }
  };
  const onRegeneratePlaylistKey = async (lineId: number) => {
    const ok = await showConfirmDialog(t("lines.confirm.regeneratePlaylist"));
    if (!ok) return;
    try {
      const resp = await apiPost<{ playlist_url: string }>(`/api/lines/${lineId}/playlist-key/regenerate`, {});
      if (resp.playlist_url) {
        await navigator.clipboard.writeText(resp.playlist_url);
      }
      await showInfoDialog(t("lines.info.playlistRegenerated"));
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : t("lines.errors.regeneratePlaylist"));
    }
  };
  const onDownloadM3U = async (line: Line) => {
    try {
      const keyResp = await apiGet<{ playlist_url: string }>(`/api/lines/${line.id}/playlist-key`);
      if (!keyResp.playlist_url) {
        throw new Error(t("lines.errors.playlistMissing"));
      }
      const a = document.createElement("a");
      a.href = keyResp.playlist_url;
      a.download = `${line.username}.m3u`;
      a.target = "_blank";
      a.rel = "noopener";
      document.body.appendChild(a);
      a.click();
      a.remove();
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : t("lines.errors.downloadM3u"));
    }
  };
  const onDownloadM3UHLS = async (line: Line) => {
    try {
      const { password } = await getLineXtreamCredentials(line.id);
      const base = await getStreamBaseURLFromPlaylistKey(line.id);
      const url = `${base}/get_xtream.php?username=${encodeURIComponent(line.username)}&password=${encodeURIComponent(password)}&type=m3u_plus&output=m3u8&compat=xtream_hls`;
      const a = document.createElement("a");
      a.href = url;
      a.download = `${line.username}_hls.m3u`;
      a.target = "_blank";
      a.rel = "noopener";
      document.body.appendChild(a);
      a.click();
      a.remove();
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : t("lines.errors.downloadM3u"));
    }
  };
  const onToggleISPLock = async (line: Line) => {
    const hasISP = String(line.first_isp ?? "").trim() !== "";
    const currentLocked = Boolean(line.isp_lock_enabled) || String(line.playlist_lock_mode ?? "").toLowerCase() === "isp";
    const next = !currentLocked;
    if (next && !hasISP) {
      await showInfoDialog(t("lines.errors.ispMissingForLock"));
      return;
    }
    const ok = await showConfirmDialog(next ? t("lines.confirm.enableIspLock", { username: line.username }) : t("lines.confirm.disableIspLock", { username: line.username }));
    if (!ok) return;
    try {
      setBusy(true);
      const payload: Record<string, unknown> = {
        isp_lock_enabled: next
      };
      if (next) {
        payload.playlist_lock_mode = "isp";
      } else if (String(line.playlist_lock_mode ?? "").toLowerCase() === "isp") {
        payload.playlist_lock_mode = "off";
      }
      await apiPatch(`/api/lines/${line.id}`, payload);
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.updateIspLock"));
    } finally {
      setBusy(false);
    }
  };
  const onToggleUALock = async (line: Line) => {
    const currentLocked = Boolean(line.ua_lock_enabled);
    const next = !currentLocked;
    const ok = await showConfirmDialog(next ? t("lines.confirm.enableUaLock", { username: line.username }) : t("lines.confirm.disableUaLock", { username: line.username }));
    if (!ok) return;
    try {
      setBusy(true);
      await apiPatch(`/api/lines/${line.id}`, {
        ua_lock_enabled: next,
        ua_lock_rebind_pending: false
      });
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.updateUaLock"));
    } finally {
      setBusy(false);
    }
  };
  const openNotesEditor = (line: Line) => {
    setNotesDialog({
      lineId: line.id,
      username: line.username,
      notes: String(line.notes ?? "")
    });
  };
  const saveNotes = async () => {
    if (!notesDialog) return;
    try {
      setBusy(true);
      await apiPatch(`/api/lines/${notesDialog.lineId}`, { notes: notesDialog.notes });
      setNotesDialog(null);
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.saveNotes"));
    } finally {
      setBusy(false);
    }
  };
  const openStreamDNSEditor = (line: Line) => {
    setStreamDNSDialog({
      lineId: line.id,
      username: line.username,
      streamDNSEntryID: Number(line.stream_dns_entry_id ?? 0)
    });
  };
  const saveStreamDNS = async () => {
    if (!streamDNSDialog) return;
    try {
      setBusy(true);
      await apiPatch(`/api/lines/${streamDNSDialog.lineId}`, {
        set_stream_dns_entry_id: true,
        stream_dns_entry_id: streamDNSDialog.streamDNSEntryID > 0 ? streamDNSDialog.streamDNSEntryID : null
      });
      setStreamDNSDialog(null);
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("lines.errors.saveStreamDns"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader
        title={t("lines.title")}
        rightSlot={
          activeTab === "lines" ? (
            <button className="btn btn-primary" type="button" onClick={onToggleCreate}>
              {showCreate ? t("lines.actions.closeCreate") : t("lines.actions.newUser")}
            </button>
          ) : null
        }
      />
      {error ? <p className="error-text">{error}</p> : null}
      <FilterBar>
        <button className="btn btn-primary" onClick={() => setActiveTab("lines")}>{t("lines.tabs.lines")}</button>
      </FilterBar>

      {activeTab === "lines" ? (
        <>
          {showCreate ? (
            <section className="card">
              <h2>{t("lines.create.title")}</h2>
              <form className="inline-form" style={{ alignItems: "flex-start" }} onSubmit={onCreateLine}>
                <label className="field"><span>{t("lines.create.username")}</span><input value={newUsername} onChange={(e) => setNewUsername(e.target.value)} placeholder={t("lines.create.autoGenerate")} /></label>
                <label className="field"><span>{t("lines.create.password")}</span><input value={newPassword} onChange={(e) => setNewPassword(e.target.value)} placeholder={t("lines.create.autoGenerate")} /></label>
                <label className="field">
                  <span>{t("lines.create.package")}</span>
                  <select value={newPackageCode} onChange={(e) => setNewPackageCode(e.target.value as CreatePackageCode)}>
                    {createPackageOptionsForOwner.map((pkg) => (
                      <option key={pkg.code} value={pkg.code}>
                        {createOptionLabel(pkg)}
                      </option>
                    ))}
                  </select>
                </label>
                {role !== "SUBRESELLER" ? (
                  <label className="field">
                    <span>{t("lines.create.owner")}</span>
                    <select value={newOwnerResellerID} onChange={(e) => setNewOwnerResellerID(Number(e.target.value))}>
                      {ownerOptions.map((opt) => (
                        <option key={`owner-opt-${opt.value}-${opt.label}`} value={opt.value}>
                          {opt.label}
                        </option>
                      ))}
                    </select>
                  </label>
                ) : null}
                <label className="field useredit-bouquets-field" style={{ minWidth: 280 }}>
                  <span>{t("lines.create.bouquetsPackages")}</span>
                  <div className="inline-form" style={{ marginTop: 6, gap: 8 }}>
                    <button
                      type="button"
                      className="btn btn-secondary"
                      onClick={() => setNewBouquetIDs([...createAllBouquetIDs])}
                      disabled={busy}
                    >
                      {t("common.selectAll")}
                    </button>
                    <button
                      type="button"
                      className="btn btn-secondary"
                      onClick={() => setNewBouquetIDs([])}
                      disabled={busy}
                    >
                      {t("common.unselectAll")}
                    </button>
                  </div>
                  <div className="useredit-bouquets-checklist" style={{ marginTop: 8 }}>
                    <label className="useredit-bouquet-option">
                      <input
                        type="checkbox"
                        checked={newBouquetIDs.includes(SUPER_MOVIES_OPTION_ID)}
                        onChange={(e) => toggleCreateBouquet(SUPER_MOVIES_OPTION_ID, e.target.checked)}
                      />
                      <span>Movies</span>
                    </label>
                    <label className="useredit-bouquet-option">
                      <input
                        type="checkbox"
                        checked={newBouquetIDs.includes(SUPER_SERIES_OPTION_ID)}
                        onChange={(e) => toggleCreateBouquet(SUPER_SERIES_OPTION_ID, e.target.checked)}
                      />
                      <span>Series</span>
                    </label>
                    {createManualBouquetOptions.map((bq) => (
                      <label key={`line-create-bq-check-${bq.id}`} className="useredit-bouquet-option">
                        <input
                          type="checkbox"
                          checked={newBouquetIDs.includes(bq.id)}
                          onChange={(e) => toggleCreateBouquet(bq.id, e.target.checked)}
                        />
                        <span>{bq.name}</span>
                      </label>
                    ))}
                  </div>
                </label>
                {role === "ADMIN" ? (
                  <label className="field">
                    <span>{t("lines.create.restreamProfile")}</span>
                    <span className="inline-check">
                      <input
                        type="checkbox"
                        checked={newRestreamProfile}
                        onChange={(e) => {
                          const next = e.target.checked;
                          setNewRestreamProfile(next);
                          if (next) setNewPlaylistLockMode("off");
                        }}
                      />
                      {t("lines.create.restreamProfileHint")}
                    </span>
                  </label>
                ) : null}
                <label className="field">
                  <span>{t("lines.create.maxConnections")}</span>
                  <input
                    type="number"
                    min={1}
                    value={newRestreamProfile ? newRestreamMaxConnections : Math.max(1, Number(createSelectedPackage?.maxConnections ?? 1))}
                    disabled={!newRestreamProfile}
                    onChange={(e) => setNewRestreamMaxConnections(Math.max(1, Number(e.target.value || 1)))}
                  />
                </label>
                <label className="field">
                  <span>{t("lines.create.playlistLockMode")}</span>
                  <select
                    value={newPlaylistLockMode}
                    disabled={newRestreamProfile}
                    onChange={(e) => setNewPlaylistLockMode(e.target.value as "off" | "soft" | "strict" | "isp")}
                  >
                    <option value="off">{t("lines.lockMode.off")}</option>
                    <option value="soft">{t("lines.lockMode.soft")}</option>
                    <option value="strict">{t("lines.lockMode.strict")}</option>
                    <option value="isp">{t("lines.lockMode.isp")}</option>
                  </select>
                </label>
                {role === "ADMIN" ? (
                  <label className="field">
                    <span>{t("lines.create.unlimitedNoExpiry")}</span>
                    <span className="inline-check">
                      <input
                        type="checkbox"
                        checked={newUnlimitedNoExpiry}
                        onChange={(e) => setNewUnlimitedNoExpiry(e.target.checked)}
                      />
                      {t("lines.create.unlimitedNoExpiryHint")}
                    </span>
                  </label>
                ) : null}
                {canSelectStreamDNS ? (
                  <label className="field">
                    <span>{t("lines.create.streamDns")}</span>
                    <select value={newStreamDNSEntryID} onChange={(e) => setNewStreamDNSEntryID(Number(e.target.value) || 0)}>
                      <option value={0}>{t("lines.defaultMainSystem")}</option>
                      {streamDNSOptions.map((item) => (
                        <option key={`line-stream-dns-${item.id}`} value={item.id}>
                          {item.hostname}
                        </option>
                      ))}
                    </select>
                  </label>
                ) : null}
                <button className="btn btn-primary" type="submit" disabled={busy}>{t("lines.actions.create")}</button>
              </form>
            </section>
          ) : null}

          <FilterBar className={isMobileUI ? "mobile-lines-filters" : undefined}>
            <input placeholder={t("lines.filters.searchUsername")} value={search} onChange={(e) => setSearch(e.target.value)} />
            <select value={status} onChange={(e) => setStatus(e.target.value)}>
              <option value="">{t("lines.filters.allStatuses")}</option><option value="ACTIVE">ACTIVE</option><option value="DEMO">DEMO</option><option value="SUSPENDED">SUSPENDED</option><option value="EXPIRED">EXPIRED</option><option value="BANNED">BANNED</option>
            </select>
            <select value={sessionState} onChange={(e) => setSessionState(e.target.value as "" | "ONLINE" | "OFFLINE")}>
              <option value="">{t("lines.filters.allSessions")}</option>
              <option value="ONLINE">ONLINE</option>
              <option value="OFFLINE">OFFLINE</option>
            </select>
            {!isMobileUI && canViewUserAgentFilter ? (
              <select value={agentFilter} onChange={(e) => setAgentFilter(e.target.value)}>
                <option value="">{t("lines.filters.allUserAgents")}</option>
                {userAgentFilterOptions.map((ua) => (
                  <option key={`ua-filter-${ua}`} value={ua}>
                    {ua}
                  </option>
                ))}
              </select>
            ) : null}
            {!isMobileUI && canViewServedBy ? (
              <select value={servedByFilter} onChange={(e) => setServedByFilter(e.target.value)}>
                <option value="">{t("lines.filters.allServedBy")}</option>
                {servedByFilterOptions.map((servedBy) => (
                  <option key={`served-by-filter-${servedBy}`} value={servedBy}>
                    {servedBy}
                  </option>
                ))}
              </select>
            ) : null}
            {!isMobileUI && canViewOwnerFilter ? (
              <select value={ownerFilterUserID} onChange={(e) => setOwnerFilterUserID(Number(e.target.value) || 0)}>
                <option value={0}>{t("lines.filters.allOwners")}</option>
                {ownerFilterOptions.map((opt) => (
                  <option key={`owner-filter-${opt.id}`} value={opt.id}>
                    {opt.label}
                  </option>
                ))}
              </select>
            ) : null}
            <label className="field" style={{ marginLeft: isMobileUI ? 0 : "auto" }}>
              <span>{t("lines.filters.show")}</span>
              <select value={rowsPerPage} onChange={(e) => setRowsPerPage(e.target.value as "50" | "100" | "250" | "all")}>
                <option value="50">50</option>
                <option value="100">100</option>
                <option value="250">250</option>
                <option value="all">{t("lines.filters.all")}</option>
              </select>
            </label>
          </FilterBar>
          {isMobileUI ? (
            <section className="mobile-lines-list">
              {pagedLines.length ? (
                pagedLines.map((line) => {
                  const online = isLineOnline(line);
                  return (
                    <article key={`m-line-${line.id}`} className="mobile-line-card">
                      <div className="mobile-line-card-top">
                        <div>
                          <strong className="mobile-line-username">{line.username}</strong>
                          <div className="mobile-line-meta">#{line.id}{canViewOwnerColumn ? ` · ${line.owner_username || `#${line.owner_reseller_id}`}` : ""}</div>
                        </div>
                        <span className={`status ${lineTypeClass(line)}`}>{lineTypeLabel(line)}</span>
                      </div>
                      <div className="mobile-line-grid">
                        <div>
                          <span className="muted-row">{t("lines.table.expires")}</span>
                          <div>{line.expires_at ? formatDateTimeUniversal(line.expires_at) : t("lines.table.unlimited")}</div>
                        </div>
                        <div>
                          <span className="muted-row">{t("lines.table.active")}</span>
                          <div>{line.max_connections}</div>
                        </div>
                        <div>
                          <span className="muted-row">{t("lines.table.status")}</span>
                          <div className={online ? "status status-active" : "status status-disabled"}>{online ? "ONLINE" : "OFFLINE"}</div>
                        </div>
                      </div>
                      <div className="mobile-line-actions">
                        <button className="btn btn-primary" type="button" onClick={() => navigate(`/lines/${line.id}/edit`)}>
                          {t("lines.menu.editUser")}
                        </button>
                        <button className="btn btn-secondary" type="button" onClick={() => void onShowPassword(line.id)} disabled={busy}>
                          {t("lines.actions.showPassword")}
                        </button>
                      </div>
                    </article>
                  );
                })
              ) : (
                <p className="page-note">{pagedLines.length === 0 ? "—" : null}</p>
              )}
            </section>
          ) : null}
          <section className={`card ${isMobileUI ? "desktop-only" : ""}`}>
            <div className="table-wrap lines-table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>{t("lines.table.id")}</th>
                    <th>{t("lines.table.username")}</th>
                    <th>{t("lines.table.type")}</th>
                    <th>{t("lines.table.expires")}</th>
                    <th>{t("lines.table.active")}</th>
                    {canViewOwnerColumn ? <th>{t("lines.table.owner")}</th> : null}
                    <th>{t("lines.table.streamDns")}</th>
                    <th>{t("lines.table.watching")}</th>
                    <th>{t("lines.table.countryCity")}</th>
                    <th>{t("lines.table.isp")}</th>
                    <th>{t("lines.table.userAgent")}</th>
                    {canViewServedBy ? <th>{t("lines.table.servedBy")}</th> : null}
                    <th>{t("lines.table.status")}</th>
                    <th>{t("lines.table.notes")}</th>
                    <th>{t("lines.table.manage")}</th>
                  </tr>
                </thead>
                <tbody>
                  {pagedLines.map((line) => (
                    <Fragment key={line.id}>
                    <tr>
                      <td>{line.id}</td>
                      <td>{line.username}</td>
                      <td>
                        <span className={`status ${lineTypeClass(line)}`}>{lineTypeLabel(line)}</span>
                      </td>
                      <td>{line.expires_at ? formatDateTimeUniversal(line.expires_at) : t("lines.table.unlimited")}</td>
                      <td>{line.max_connections}</td>
                      {canViewOwnerColumn ? <td>{line.owner_username || `#${line.owner_reseller_id}`}</td> : null}
                      <td>{line.stream_dns_host || "-"}</td>
                      <td>
                        {isLineOnline(line) ? (
                          <div className="dns-cell">
                            {(() => {
                              const channels = Array.isArray(line.active_channels)
                                ? line.active_channels.map((v) => String(v || "").trim()).filter((v) => v !== "")
                                : [];
                              if (channels.length > 1) {
                                return <RotatingText values={channels} />;
                              }
                              return <span>{channels[0] || line.last_channel || t("lines.liveStream")}</span>;
                            })()}
                          </div>
                        ) : (
                          <div className="dns-cell">
                            <span className="muted-row">{line.last_channel ? t("lines.lastChannel", { value: line.last_channel }) : "-"}</span>
                            <small className="muted-row">{line.last_login_at ? formatDateTimeUniversal(line.last_login_at) : "-"}</small>
                          </div>
                        )}
                      </td>
                      <td>
                        <div className="geo-cell">
                          <span className="country-badge">
                            {normalizeCountryCode(line.first_country) ? (
                              <span
                                className={`fi fi-${normalizeCountryCode(line.first_country).toLowerCase()} country-flag-icon`}
                                aria-label={normalizeCountryCode(line.first_country)}
                              />
                            ) : null}
                            <span>{normalizeCountryCode(line.first_country) || "--"}</span>
                          </span>
                          <small className="muted-row">{line.first_city || "-"}</small>
                        </div>
                      </td>
                      <td>
                        <div className="geo-cell">
                          {(() => {
                            const ips = Array.isArray(line.active_ips) ? line.active_ips.filter((v) => String(v || "").trim() !== "") : [];
                            const isps = Array.isArray(line.active_isps) ? line.active_isps : [];
                            const rows = ips.length
                              ? ips.map((ip, idx) => ({ ip, isp: String(isps[idx] || line.first_isp || "-") }))
                              : [{ ip: String(line.last_ip || line.first_ip || "-"), isp: String(line.first_isp || "-") }];
                            return <RotatingISPIP rows={rows} />;
                          })()}
                          <div className="isp-lock-row">
                            {(() => {
                              const isISPLocked = Boolean(line.isp_lock_enabled) || String(line.playlist_lock_mode ?? "").toLowerCase() === "isp";
                              return (
                                <>
                            <button
                              className={`isp-lock-toggle ${isISPLocked ? "isp-lock-locked" : "isp-lock-open"}`}
                              onClick={() => void onToggleISPLock(line)}
                              disabled={busy}
                              title={isISPLocked ? t("lines.lockedIsp") : t("lines.notLockedIsp")}
                              aria-label={isISPLocked ? t("lines.lockedIsp") : t("lines.notLockedIsp")}
                            >
                              <svg viewBox="0 0 24 24" aria-hidden="true">
                                <path d="M12 2a5 5 0 0 0-5 5v3H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8a2 2 0 0 0-2-2h-1V7a5 5 0 0 0-5-5Zm-3 8V7a3 3 0 0 1 6 0v3H9Zm3 4a2 2 0 0 1 1 3.73V19h-2v-1.27A2 2 0 0 1 12 14Z" />
                              </svg>
                            </button>
                            <small className={`isp-lock-label ${isISPLocked ? "isp-lock-label-locked" : "isp-lock-label-open"}`}>
                              {isISPLocked ? t("lines.locked") : t("lines.notLocked")}
                            </small>
                                </>
                              );
                            })()}
                          </div>
                        </div>
                      </td>
                      <td className="line-user-agent-cell">
                        <div className="geo-cell">
                          <span className="line-user-agent-text" title={line.last_user_agent || "-"}>
                            {line.last_user_agent || "-"}
                          </span>
                          <div className="isp-lock-row">
                            {(() => {
                              const isUALocked = Boolean(line.ua_lock_enabled);
                              return (
                                <>
                                  <button
                                    className={`isp-lock-toggle ${isUALocked ? "isp-lock-locked" : "isp-lock-open"}`}
                                    onClick={() => void onToggleUALock(line)}
                                    disabled={busy}
                                    title={isUALocked ? t("lines.lockedUa") : t("lines.notLockedUa")}
                                    aria-label={isUALocked ? t("lines.lockedUa") : t("lines.notLockedUa")}
                                  >
                                    <svg viewBox="0 0 24 24" aria-hidden="true">
                                      <path d="M12 2a5 5 0 0 0-5 5v3H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8a2 2 0 0 0-2-2h-1V7a5 5 0 0 0-5-5Zm-3 8V7a3 3 0 0 1 6 0v3H9Zm3 4a2 2 0 0 1 1 3.73V19h-2v-1.27A2 2 0 0 1 12 14Z" />
                                    </svg>
                                  </button>
                                  <small className={`isp-lock-label ${isUALocked ? "isp-lock-label-locked" : "isp-lock-label-open"}`}>
                                    {isUALocked ? t("lines.locked") : t("lines.notLocked")}
                                  </small>
                                </>
                              );
                            })()}
                          </div>
                        </div>
                      </td>
                      {canViewServedBy ? <td>{line.last_served_by || "-"}</td> : null}
                      <td>
                        {isMultiConnectionLine(line) ? (
                          <button
                            type="button"
                            className={`status status-online line-online-toggle${expandedLineIds.includes(line.id) ? " is-open" : ""}`}
                            onClick={() => toggleLineSessions(line.id)}
                            aria-expanded={expandedLineIds.includes(line.id)}
                          >
                            {`${t("lines.online")} (${lineSessionCount(line)})`}
                          </button>
                        ) : (
                          <span className={`status ${isLineOnline(line) ? "status-online" : "status-offline"}`}>
                            {isLineOnline(line)
                              ? `${t("lines.online")}${lineSessionCount(line) > 0 ? ` (${lineSessionCount(line)})` : ""}`
                              : t("lines.offline")}
                          </span>
                        )}
                      </td>
                      <td>
                        <span
                          className={`line-note-icon ${line.notes?.trim() ? "line-note-icon-on" : "line-note-icon-off"}`}
                          title={line.notes?.trim() || t("lines.noNotes")}
                          aria-label={line.notes?.trim() ? t("lines.notesSet") : t("lines.noNotes")}
                        >
                          ✉
                        </span>
                      </td>
                      <td className="action-menu-wrap">
                        <button
                          className="btn btn-secondary"
                          type="button"
                          ref={(node) => {
                            if (openActionId === line.id) openActionButtonRef.current = node;
                          }}
                          onClick={() => setOpenActionId((old) => (old === line.id ? null : line.id))}
                        >
                          {t("lines.table.action")}
                        </button>
                        {openActionId === line.id ? (
                          <div
                            className="action-menu"
                            ref={(node) => {
                              openActionMenuRef.current = node;
                            }}
                          >
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); navigate(`/lines/${line.id}/edit`); }}>{t("lines.menu.editUser")}</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); setExtendLine(line); setExtendPackageCode(""); void ensureOwnerPackagePrices(line.owner_reseller_id, true); }} disabled={busy}>{t("lines.menu.extendUser")}</button>
                            {role === "ADMIN" ? (
                              <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onAddConnection(line); }}>{t("lines.menu.addConnections")}</button>
                            ) : null}
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onKillConnection(line.id); }} disabled={busy}>{t("lines.menu.killConnection")}</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onCopyPlaylistURL(line.id); }} disabled={busy}>{t("lines.menu.copyPlaylist")}</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onCopyXtreamLikeURL(line.id); }} disabled={busy}>{t("lines.menu.copyXtream")}</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onCopyXtreamLikeHLSURL(line.id); }} disabled={busy}>{t("lines.menu.copyXtreamHls")}</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onCopyEPGURL(line.id); }} disabled={busy}>{t("lines.menu.copyEpg")}</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onDownloadM3U(line); }} disabled={busy}>{t("lines.menu.downloadM3u")}</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onDownloadM3UHLS(line); }} disabled={busy}>{t("lines.menu.downloadM3uHls")}</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onRegeneratePlaylistKey(line.id); }} disabled={busy}>{t("lines.menu.regeneratePlaylist")}</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); openNotesEditor(line); }} disabled={busy}>{t("lines.menu.notes")}</button>
                            {canSelectStreamDNS ? (
                              <button className="action-menu-item" onClick={() => { setOpenActionId(null); openStreamDNSEditor(line); }} disabled={busy}>{t("lines.menu.setStreamDns")}</button>
                            ) : null}
                            {line.status === "SUSPENDED" || line.status === "EXPIRED" || line.status === "BANNED" ? (
                              <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onEnable(line.id); }} disabled={busy}>{t("lines.menu.enableUser")}</button>
                            ) : (
                              <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onDisable(line.id); }} disabled={busy}>{t("lines.menu.disableUser")}</button>
                            )}
                            <button className="action-menu-item danger" onClick={() => { setOpenActionId(null); void onDeletePermanent(line.id); }} disabled={busy}>{t("lines.menu.deleteUser")}</button>
                          </div>
                        ) : null}
                        <button className="btn btn-secondary" type="button" onClick={() => void onShowPassword(line.id)} style={{ marginLeft: 6 }}>{t("lines.actions.showPassword")}</button>
                      </td>
                    </tr>
                    {isMultiConnectionLine(line) && expandedLineIds.includes(line.id) ? (
                      <tr className="line-sessions-row">
                        <td colSpan={tableColCount}>
                          <div className="line-sessions-expand">
                            {lineConnectionDetails(line).map((session) => (
                              <div key={session.key} className="line-sessions-item">
                                <span><strong>{t("lines.table.watching")}:</strong> {session.channel}</span>
                                <span><strong>{t("lines.sessions.ip")}:</strong> {session.ip}</span>
                                <span><strong>{t("lines.table.userAgent")}:</strong> {session.userAgent}</span>
                              </div>
                            ))}
                          </div>
                        </td>
                      </tr>
                    ) : null}
                    </Fragment>
                  ))}
                </tbody>
              </table>
            </div>
            {pageSize > 0 && totalFiltered > pageSize ? (
              <div className="inline-form" style={{ marginTop: 10, alignItems: "center", justifyContent: "flex-end", gap: 10 }}>
                <span>
                  {Math.min(totalFiltered, safePage * pageSize + 1)}-{Math.min(totalFiltered, (safePage + 1) * pageSize)} / {totalFiltered}
                </span>
                <button
                  className="btn btn-secondary"
                  type="button"
                  disabled={safePage <= 0}
                  onClick={() => setLinesPage((p) => Math.max(0, Math.min(p, totalPages - 1) - 1))}
                >
                  {t("common.previous")}
                </button>
                <span>
                  {safePage + 1} / {totalPages}
                </span>
                <button
                  className="btn btn-secondary"
                  type="button"
                  disabled={safePage >= totalPages - 1}
                  onClick={() => setLinesPage((p) => Math.min(totalPages - 1, Math.max(0, p) + 1))}
                >
                  {t("common.next")}
                </button>
              </div>
            ) : null}
          </section>
        </>
      ) : null}

      {activeTab === "resellers" ? (
        <section className="card">
              <h3 style={{ marginTop: 0 }}>{t("lines.resellers.title")}</h3>
          <div className="inline-form">
            <label className="field"><span>{t("lines.create.username")}</span><input value={newManagedUsername} onChange={(e) => setNewManagedUsername(e.target.value)} /></label>
            <label className="field"><span>{t("lines.create.password")}</span><input value={newManagedPassword} onChange={(e) => setNewManagedPassword(e.target.value)} /></label>
            <button className="btn btn-primary" onClick={() => void onCreateManagedUser("RESELLER")} disabled={busy}>{t("lines.resellers.create")}</button>
            <button className="btn btn-secondary" onClick={() => void loadManagedUsers("RESELLER")} disabled={busy}>{t("lines.actions.refresh")}</button>
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead><tr><th>ID</th><th>{t("lines.table.username")}</th><th>{t("lines.table.status")}</th><th>{t("lines.table.action")}</th></tr></thead>
              <tbody>
                {resellers.map((u) => (
                  <tr key={u.id}>
                    <td>{u.id}</td><td>{u.username}</td><td>{u.status}</td>
                    <td><button className="btn btn-secondary" onClick={() => void onChangeManagedStatus(u.id, u.status === "ACTIVE" ? "SUSPENDED" : "ACTIVE")}>{u.status === "ACTIVE" ? t("lines.actions.suspend") : t("lines.actions.activate")}</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      {activeTab === "subresellers" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("lines.subresellers.title")}</h3>
          <div className="inline-form">
            <label className="field"><span>{t("lines.create.username")}</span><input value={newManagedUsername} onChange={(e) => setNewManagedUsername(e.target.value)} /></label>
            <label className="field"><span>{t("lines.create.password")}</span><input value={newManagedPassword} onChange={(e) => setNewManagedPassword(e.target.value)} /></label>
            {role === "ADMIN" ? (
              <label className="field">
                <span>{t("lines.subresellers.ownerReseller")}</span>
                <select value={newSubOwnerUserID} onChange={(e) => setNewSubOwnerUserID(Number(e.target.value))}>
                  <option value={0}>{t("lines.subresellers.selectReseller")}</option>
                  {resellers.map((r) => (
                    <option key={`res-owner-${r.id}`} value={r.id}>
                      {`${r.username} (#${r.id})`}
                    </option>
                  ))}
                </select>
              </label>
            ) : null}
            <button className="btn btn-primary" onClick={() => void onCreateManagedUser("SUBRESELLER")} disabled={busy}>{t("lines.subresellers.create")}</button>
            <button className="btn btn-secondary" onClick={() => void loadManagedUsers("SUBRESELLER")} disabled={busy}>{t("lines.actions.refresh")}</button>
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead><tr><th>ID</th><th>{t("lines.table.username")}</th><th>{t("lines.table.owner")}</th><th>{t("lines.table.status")}</th><th>{t("lines.table.action")}</th></tr></thead>
              <tbody>
                {subresellers.map((u) => (
                  <tr key={u.id}>
                    <td>{u.id}</td><td>{u.username}</td><td>{u.owner_username_cache || u.owner_user_id || "-"}</td><td>{u.status}</td>
                    <td><button className="btn btn-secondary" onClick={() => void onChangeManagedStatus(u.id, u.status === "ACTIVE" ? "SUSPENDED" : "ACTIVE")}>{u.status === "ACTIVE" ? t("lines.actions.suspend") : t("lines.actions.activate")}</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      {activeTab === "credits" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{t("lines.credits.title")}</h3>
          <div className="inline-form">
            {role === "ADMIN" ? (
              <label className="field"><span>{t("lines.credits.inspectUserId")}</span><input type="number" min={0} value={creditUserID} onChange={(e) => setCreditUserID(Number(e.target.value))} /></label>
            ) : null}
            <button className="btn btn-secondary" onClick={() => void loadCredits()} disabled={busy}>{t("lines.credits.refreshBalance")}</button>
            <span className="page-note">{t("lines.credits.balance", { value: creditBalance.toFixed(2) })}</span>
          </div>
          <div className="inline-form" style={{ marginTop: 12 }}>
            {role === "ADMIN" ? (
              <>
                <label className="field"><span>{t("lines.credits.topupUserId")}</span><input type="number" min={1} value={topupUserID} onChange={(e) => setTopupUserID(Number(e.target.value))} /></label>
                <label className="field"><span>{t("lines.credits.amount")}</span><input type="number" min={0} step="0.01" value={topupAmount} onChange={(e) => setTopupAmount(Number(e.target.value))} /></label>
                <button className="btn btn-primary" onClick={() => void onTopup()} disabled={busy}>{t("lines.credits.adminTopup")}</button>
              </>
            ) : null}
            {(role === "ADMIN" || role === "RESELLER") ? (
              <>
                <label className="field"><span>{t("lines.credits.transferToSubresellerId")}</span><input type="number" min={1} value={transferToUserID} onChange={(e) => setTransferToUserID(Number(e.target.value))} /></label>
                <label className="field"><span>{t("lines.credits.amount")}</span><input type="number" min={0} step="0.01" value={transferAmount} onChange={(e) => setTransferAmount(Number(e.target.value))} /></label>
                <button className="btn btn-primary" onClick={() => void onTransferCredits()} disabled={busy}>{t("lines.credits.transfer")}</button>
              </>
            ) : null}
          </div>

          <div className="inline-form" style={{ marginTop: 12 }}>
            {role === "ADMIN" ? (
              <label className="field"><span>{t("lines.credits.pricingUserId")}</span><input type="number" min={0} value={pricingUserID} onChange={(e) => setPricingUserID(Number(e.target.value))} /></label>
            ) : null}
            <label className="field"><span>{t("lines.credits.linePrice")}</span><input type="number" min={0.01} step="0.01" value={linePrice} onChange={(e) => setLinePrice(Number(e.target.value))} /></label>
            <button className="btn btn-secondary" onClick={() => void loadLinePrice()} disabled={busy}>{t("lines.credits.loadPrice")}</button>
            <button className="btn btn-primary" onClick={() => void onSaveLinePrice()} disabled={busy}>{t("lines.credits.savePrice")}</button>
          </div>

          <div className="table-wrap" style={{ marginTop: 12 }}>
            <table className="table">
              <thead><tr><th>{t("lines.credits.time")}</th><th>{t("lines.table.action")}</th><th>{t("lines.credits.amount")}</th><th>{t("lines.credits.from")}</th><th>{t("lines.credits.to")}</th></tr></thead>
              <tbody>
                {creditLedger.length ? creditLedger.map((row) => (
                  <tr key={row.id}>
                    <td>{formatDateTimeUniversal(row.created_at)}</td>
                    <td>{row.action}</td>
                    <td>{Number(row.amount || 0).toFixed(2)}</td>
                    <td>{row.from_user_id ?? "-"}</td>
                    <td>{row.to_user_id ?? "-"}</td>
                  </tr>
                )) : (
                  <tr><td colSpan={5} className="muted-row">{t("lines.credits.noLogs")}</td></tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      {extendLine ? (
        <div className="modal-overlay" onClick={() => !busy && setExtendLine(null)}>
          <section className="modal-card" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{t("lines.extend.title", { username: extendLine.username })}</h3>
              <button className="btn btn-secondary" type="button" onClick={() => setExtendLine(null)} disabled={busy}>x</button>
            </div>
            <div className="modal-body">
              <label className="field">
                <span>{t("lines.extend.selectPackage")}</span>
                <select value={extendPackageCode} onChange={(e) => setExtendPackageCode(e.target.value as CreatePackageCode)}>
                  {extendPackageOptionsForOwner.map((pkg) => (
                    <option key={`extend-pkg-${pkg.code}`} value={pkg.code}>
                      {extendOptionLabel(pkg)}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            <div className="actions"><button className="btn btn-primary" type="button" onClick={() => void onConfirmExtend()} disabled={busy}>{t("lines.extend.action")}</button></div>
          </section>
        </div>
      ) : null}

      {passwordDialog ? (
        <div className="modal-overlay" onClick={closePasswordDialog}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header"><h3>{t("lines.password.title", { username: passwordDialog.username })}</h3></div>
            <div className="modal-body">
              <label className="field">
                <span>{t("lines.create.password")}</span>
                <input
                  value={passwordDialog.editedPassword}
                  onChange={(e) => setPasswordDialog((old) => (old ? { ...old, editedPassword: e.target.value } : old))}
                />
              </label>
            </div>
            <div className="actions">
              <button className="btn btn-secondary" type="button" onClick={() => void copyPassword()}>{t("lines.actions.copy")}</button>
              <button className="btn btn-primary" type="button" onClick={() => void savePassword()} disabled={busy}>{t("lines.actions.save")}</button>
              <button className="btn btn-primary" type="button" onClick={closePasswordDialog}>{t("common.close")}</button>
            </div>
          </section>
        </div>
      ) : null}

      {notesDialog ? (
        <div className="modal-overlay" onClick={() => !busy && setNotesDialog(null)}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header"><h3>{t("lines.notes.title", { username: notesDialog.username })}</h3></div>
            <div className="modal-body">
              <label className="field">
                <span>{t("lines.table.notes")}</span>
                <textarea
                  value={notesDialog.notes}
                  onChange={(e) => setNotesDialog((old) => (old ? { ...old, notes: e.target.value } : old))}
                  rows={5}
                  placeholder={t("lines.notes.placeholder")}
                />
              </label>
            </div>
            <div className="actions">
              <button className="btn btn-secondary" type="button" onClick={() => setNotesDialog(null)} disabled={busy}>{t("common.close")}</button>
              <button className="btn btn-primary" type="button" onClick={() => void saveNotes()} disabled={busy}>{t("lines.actions.save")}</button>
            </div>
          </section>
        </div>
      ) : null}

      {streamDNSDialog ? (
        <div className="modal-overlay" onClick={() => !busy && setStreamDNSDialog(null)}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{t("lines.streamDns.title", { username: streamDNSDialog.username })}</h3>
              <button className="btn btn-secondary" type="button" onClick={() => setStreamDNSDialog(null)} disabled={busy}>x</button>
            </div>
            <div className="modal-body">
              <label className="field">
                <span>{t("lines.create.streamDns")}</span>
                <select
                  value={streamDNSDialog.streamDNSEntryID}
                  onChange={(e) =>
                    setStreamDNSDialog((old) =>
                      old ? { ...old, streamDNSEntryID: Number(e.target.value) || 0 } : old
                    )
                  }
                >
                  <option value={0}>{t("lines.defaultMainSystem")}</option>
                  {streamDNSOptions.map((item) => (
                    <option key={`line-edit-stream-dns-${item.id}`} value={item.id}>
                      {item.hostname}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            <div className="actions">
              <button className="btn btn-secondary" type="button" onClick={() => setStreamDNSDialog(null)} disabled={busy}>
                {t("common.close")}
              </button>
              <button className="btn btn-primary" type="button" onClick={() => void saveStreamDNS()} disabled={busy}>
                {t("lines.actions.save")}
              </button>
            </div>
          </section>
        </div>
      ) : null}
      {dialogElement}
    </>
  );
}
