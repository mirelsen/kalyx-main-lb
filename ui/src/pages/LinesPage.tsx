import { FormEvent, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole, getSession } from "../lib/auth";
import { formatDateTimeUniversal } from "../lib/datetime";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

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
  last_user_agent?: string;
  last_served_by?: string;
  notes?: string;
  active_sessions?: number;
  playlist_lock_mode?: "off" | "soft" | "strict" | "isp";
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
  status: "active" | "disabled";
};

type PackageCredit = {
  package_code: string;
  package_name: string;
  default_credits: number;
  override_credits?: number;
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

type CreatePackageCode =
  | "demo_24h"
  | "full_24h"
  | "full_1m"
  | "full_2m"
  | "full_3m"
  | "full_6m"
  | "full_1y"
  | "full_1m_2conn"
  | "full_6m_2conn"
  | "full_6m_3conn"
  | "full_1y_2conn"
  | "add_1conn"
  | "add_2conn"
  | "full_1y_3conn";

const createPackageOptions: { code: CreatePackageCode; billingCode: string; label: string; months: number; maxConnections: number; test24h?: boolean }[] = [
  { code: "demo_24h", billingCode: "", label: "demo", months: 0, maxConnections: 1, test24h: true },
  { code: "full_24h", billingCode: "full_24h", label: "full", months: 0, maxConnections: 1, test24h: true },
  { code: "full_1m", billingCode: "full_1m", label: "full 1 luna", months: 1, maxConnections: 1 },
  { code: "full_2m", billingCode: "full_2m", label: "full 2 luni", months: 2, maxConnections: 1 },
  { code: "full_3m", billingCode: "full_3m", label: "full 3 luni", months: 3, maxConnections: 1 },
  { code: "full_6m", billingCode: "full_6m", label: "full 6 luni", months: 6, maxConnections: 1 },
  { code: "full_1y", billingCode: "full_1y", label: "full 1 an", months: 12, maxConnections: 1 },
  { code: "full_1m_2conn", billingCode: "full_1m_2conn", label: "1luna+2conex", months: 1, maxConnections: 2 },
  { code: "full_6m_2conn", billingCode: "full_6m_2conn", label: "6luni+2conex", months: 6, maxConnections: 2 },
  { code: "full_6m_3conn", billingCode: "full_6m_3conn", label: "6luni+3conex", months: 6, maxConnections: 3 },
  { code: "full_1y_2conn", billingCode: "full_1y_2conn", label: "1an+2conex", months: 12, maxConnections: 2 },
  { code: "add_1conn", billingCode: "add_1conn", label: "+ 1 conex", months: 0, maxConnections: 2 },
  { code: "add_2conn", billingCode: "add_2conn", label: "+2Conex", months: 0, maxConnections: 3 },
  { code: "full_1y_3conn", billingCode: "full_1y_3conn", label: "1 an -3conex/luni", months: 12, maxConnections: 3 }
];

function RotatingISPIP(props: { rows: Array<{ ip: string; isp: string }> }) {
  const { rows } = props;
  const [idx, setIdx] = useState(0);
  useEffect(() => {
    if (rows.length <= 1) {
      setIdx(0);
      return;
    }
    const timerID = window.setInterval(() => {
      setIdx((prev) => (prev + 1) % rows.length);
    }, 1000);
    return () => window.clearInterval(timerID);
  }, [rows.length]);
  const current = rows[idx % rows.length] ?? rows[0] ?? { ip: "-", isp: "-" };
  return (
    <div className="line-isp-ip-list" title={rows.map((r) => `${r.isp} | ${r.ip}`).join("\n")}>
      <div className="line-isp-ip-item">
        <span>{current.isp}</span>
        <small className="muted-row">{current.ip}</small>
      </div>
    </div>
  );
}

export default function LinesPage() {
  const navigate = useNavigate();
  const role = getRole();
  const session = getSession();
  const currentUserID = Number(session?.userId ?? 0);
  const [activeTab, setActiveTab] = useState<"lines" | "resellers" | "subresellers" | "credits">("lines");
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("");
  const [sessionState, setSessionState] = useState<"" | "ONLINE" | "OFFLINE">("");
  const [agentFilter, setAgentFilter] = useState("");
  const [servedByFilter, setServedByFilter] = useState("");
  const [ownerFilterUserID, setOwnerFilterUserID] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState<"50" | "100" | "250" | "all">("50");
  const [items, setItems] = useState<Line[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [showCreate, setShowCreate] = useState(false);
  const [newUsername, setNewUsername] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [newPackageCode, setNewPackageCode] = useState<CreatePackageCode>("demo_24h");
  const [newOwnerResellerID, setNewOwnerResellerID] = useState(0);
  const [availableBouquets, setAvailableBouquets] = useState<Bouquet[]>([]);
  const [newBouquetIDs, setNewBouquetIDs] = useState<number[]>([]);
  const [newPlaylistLockMode, setNewPlaylistLockMode] = useState<"off" | "soft" | "strict" | "isp">("off");
  const [streamDNSOptions, setStreamDNSOptions] = useState<StreamDNSOption[]>([]);
  const [newStreamDNSEntryID, setNewStreamDNSEntryID] = useState(0);
  const [openActionId, setOpenActionId] = useState<number | null>(null);
  const openActionButtonRef = useRef<HTMLButtonElement | null>(null);
  const openActionMenuRef = useRef<HTMLDivElement | null>(null);
  const [extendLine, setExtendLine] = useState<Line | null>(null);
  const [extendPackageCode, setExtendPackageCode] = useState<CreatePackageCode>("full_1m");
  const [packagePricesByOwner, setPackagePricesByOwner] = useState<Record<number, Record<string, number>>>({});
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
  const resetCreateLineForm = () => {
    setNewUsername("");
    setNewPassword("");
    setNewPackageCode("demo_24h");
    setNewOwnerResellerID(0);
    setNewBouquetIDs([]);
    setNewPlaylistLockMode("off");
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
      const resp = await apiGet<{ items: Line[]; stream_dns_options?: StreamDNSOption[] }>(`/api/lines?limit=${rowsPerPage}`);
      setItems(resp.items ?? []);
      if (Array.isArray(resp.stream_dns_options)) {
        setStreamDNSOptions(
          (resp.stream_dns_options ?? [])
            .filter((item) => Number(item.id || 0) > 0)
            .sort((a, b) => String(a.hostname || "").localeCompare(String(b.hostname || "")))
        );
      }
    } catch (err) {
      if (!silent) setError(err instanceof Error ? err.message : "Failed to load lines");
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

  useEffect(() => {
    void loadLines();
    if (role === "ADMIN") {
      void loadManagedUsers("RESELLER");
      void loadManagedUsers("SUBRESELLER");
    } else if (role === "RESELLER") {
      void loadManagedUsers("SUBRESELLER");
    }
    void loadBouquets();
  }, []);

  useEffect(() => {
    if (activeTab !== "lines") return;
    void loadLines();
  }, [rowsPerPage, activeTab]);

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
  }, [activeTab, openActionId, extendLine, passwordDialog, notesDialog, streamDNSDialog, isDialogOpen, showCreate, rowsPerPage]);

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
        const matchesSearch = !q || line.username.toLowerCase().includes(q);
        const ua = agentFilter.trim().toLowerCase();
        const matchesAgent = !ua || String(line.last_user_agent ?? "").toLowerCase().includes(ua);
        const served = servedByFilter.trim().toLowerCase();
        const matchesServedBy = !served || String(line.last_served_by ?? "").toLowerCase().includes(served);
        const matchesOwner = ownerFilterUserID <= 0 || Number(line.owner_reseller_id || 0) === ownerFilterUserID;
        return matchesStatus && matchesSearch && matchesSession && matchesAgent && matchesServedBy && matchesOwner;
      }),
    [items, search, status, sessionState, agentFilter, servedByFilter, ownerFilterUserID]
  );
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
        const prefix = isSubreseller ? "Subreseller" : isReseller ? "Reseller" : role === "ADMIN" && id === currentUserID ? "Admin" : "Owner";
        return { id, label: `${prefix}: ${base}` };
      })
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [items, resellers, subresellers, role, currentUserID]);
  const ownerOptions = useMemo(() => {
    if (role === "ADMIN") {
      return [
        { value: 0, label: "Admin (my account)" },
        ...resellers.map((item) => ({ value: item.id, label: `Reseller: ${item.username}` })),
        ...subresellers.map((item) => ({ value: item.id, label: `Subreseller: ${item.username}` }))
      ];
    }
    if (role === "RESELLER") {
      return [
        { value: 0, label: "My account" },
        ...subresellers.map((item) => ({ value: item.id, label: `Subreseller: ${item.username}` }))
      ];
    }
    return [];
  }, [role, resellers, subresellers]);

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
      await showInfoDialog(err instanceof Error ? err.message : "Failed to read password");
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
      await showInfoDialog("Password is required.");
      return;
    }
    const ok = await showConfirmDialog(`Save new password for user ${passwordDialog.username}?`);
    if (!ok) return;
    try {
      setBusy(true);
      await apiPatch(`/api/lines/${passwordDialog.lineId}/password`, { password: nextPassword });
      setPasswordDialog((old) => (old ? { ...old, password: nextPassword, editedPassword: nextPassword } : old));
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : "Failed to save password");
    } finally {
      setBusy(false);
    }
  };

  const onCreateLine = async (event: FormEvent) => {
    event.preventDefault();
    const username = newUsername.trim() || generateUsername();
    const password = newPassword.trim() || generatePassword();
    const selectedPackage = createPackageOptions.find((item) => item.code === newPackageCode) ?? createPackageOptions[0];
    const payload: Record<string, unknown> = {
      owner_reseller_id: newOwnerResellerID,
      username,
      password,
      max_connections: selectedPackage.maxConnections,
      bouquet_ids: newBouquetIDs,
      playlist_lock_mode: newPlaylistLockMode
    };
    if (newStreamDNSEntryID > 0) {
      payload.stream_dns_entry_id = newStreamDNSEntryID;
    }
    if (selectedPackage.code === "demo_24h") {
      payload.demo = true;
    } else {
      payload.package_code = selectedPackage.billingCode;
    }
    if (selectedPackage.test24h) {
      payload.test_24h = true;
    } else {
      const next = new Date();
      next.setUTCMonth(next.getUTCMonth() + selectedPackage.months);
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
      const message = err instanceof Error ? err.message : "Failed to create line";
      if (message.toLowerCase().includes("insufficient credits")) {
        setError("");
        await showInfoDialog("Insufficient credits!");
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
          setError("Select owner reseller for subreseller.");
          return;
        }
        payload.owner_user_id = newSubOwnerUserID;
      }
      await apiPost("/api/admin/users", payload);
      setNewManagedUsername("");
      setNewManagedPassword("");
      await loadManagedUsers(targetRole);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create managed user");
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
      setError(err instanceof Error ? err.message : "Failed to update user status");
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
      setError(err instanceof Error ? err.message : "Failed to topup credits");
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
      setError(err instanceof Error ? err.message : "Failed to transfer credits");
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
      setError(err instanceof Error ? err.message : "Failed to save line price");
    } finally {
      setBusy(false);
    }
  };

  const onExtendLine = async (lineId: number, packageCode: CreatePackageCode) => {
    const selectedPackage = createPackageOptions.find((item) => item.code === packageCode);
    if (!selectedPackage) return;
    const payload: Record<string, unknown> = {
      package_code: selectedPackage.billingCode || selectedPackage.code
    };
    try {
      setBusy(true);
      await apiPost(`/api/lines/${lineId}/extend`, payload);
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to extend line");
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
  const ensureOwnerPackagePrices = async (ownerUserID: number) => {
    if (ownerUserID <= 0) return;
    if (packagePricesByOwner[ownerUserID]) return;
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
    } catch {
      // Silent fallback: extend still works even if prices cannot be shown.
    }
  };
  const formatCredits = (value: number) => {
    if (!Number.isFinite(value)) return "";
    if (Math.abs(value - Math.round(value)) < 0.000001) return String(Math.round(value));
    return value.toFixed(2);
  };
  const extendOptionLabel = (pkg: { code: CreatePackageCode; billingCode: string; label: string }) => {
    const ownerUserID = Number(extendLine?.owner_reseller_id ?? 0);
    if (ownerUserID <= 0) return pkg.label;
    const code = pkg.billingCode || pkg.code;
    const credits = packagePricesByOwner[ownerUserID]?.[code];
    if (!Number.isFinite(credits) || (credits ?? 0) <= 0) return pkg.label;
    const amount = formatCredits(Number(credits));
    return `${pkg.label} (${amount} CREDIT${Number(credits) === 1 ? "" : "E"})`;
  };
  const createOptionLabel = (pkg: { code: CreatePackageCode; billingCode: string; label: string }) => {
    const ownerUserID = createOwnerUserID();
    if (ownerUserID <= 0) return pkg.label;
    const code = pkg.billingCode || pkg.code;
    const credits = packagePricesByOwner[ownerUserID]?.[code];
    if (!Number.isFinite(credits) || (credits ?? 0) <= 0) return pkg.label;
    const amount = formatCredits(Number(credits));
    return `${pkg.label} (${amount} CREDIT${Number(credits) === 1 ? "" : "E"})`;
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
    void ensureOwnerPackagePrices(ownerUserID);
  }, [showCreate, role, newOwnerResellerID, currentUserID]);
  const onDisable = async (lineId: number) => {
    if (!(await showConfirmDialog("Disable this user?"))) return;
    try {
      setBusy(true);
      await apiPatch(`/api/lines/${lineId}`, { status: "SUSPENDED" });
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to disable line");
    } finally {
      setBusy(false);
    }
  };
  const onEnable = async (lineId: number) => {
    if (!(await showConfirmDialog("Enable this user?"))) return;
    try {
      setBusy(true);
      await apiPatch(`/api/lines/${lineId}`, { status: "ACTIVE" });
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to enable line");
    } finally {
      setBusy(false);
    }
  };
  const onDeletePermanent = async (lineId: number) => {
    if (!(await showConfirmDialog("Delete this user permanently from database?"))) return;
    if (!(await showConfirmDialog("Confirm again: this action is irreversible. Continue?"))) return;
    try {
      setBusy(true);
      await apiDelete(`/api/lines/${lineId}`);
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete user");
    } finally {
      setBusy(false);
    }
  };
  const onAddConnection = async (line: Line) => {
    try {
      await apiPatch(`/api/lines/${line.id}`, { max_connections: Math.max(1, line.max_connections + 1) });
      await loadLines();
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : "Failed to add connection");
    }
  };
  const onKillConnection = async (lineId: number) => {
    if (!(await showConfirmDialog("Kill active sessions for this user?"))) return;
    try {
      setBusy(true);
      await apiPost(`/api/lines/${lineId}/kill`, {});
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to kill sessions");
    } finally {
      setBusy(false);
    }
  };
  const onCopyPlaylistURL = async (lineId: number) => {
    try {
      const resp = await apiGet<{ playlist_url: string }>(`/api/lines/${lineId}/playlist-key`);
      if (resp.playlist_url) {
        await navigator.clipboard.writeText(resp.playlist_url);
        await showInfoDialog("Playlist URL copied.");
      }
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : "Failed to copy playlist URL");
    }
  };
  const getLineXtreamCredentials = async (lineId: number) => {
    const line = items.find((x) => x.id === lineId);
    if (!line?.username?.trim()) throw new Error("Line username is missing");
    const resp = await apiGet<{ password: string }>(`/api/lines/${lineId}/password`);
    const password = String(resp.password ?? "").trim();
    if (!password) throw new Error("Line password is missing");
    return { username: line.username.trim(), password };
  };
  const getStreamBaseURLFromPlaylistKey = async (lineId: number) => {
    const resp = await apiGet<{ playlist_url: string }>(`/api/lines/${lineId}/playlist-key`);
    const playlistURL = String(resp.playlist_url ?? "").trim();
    if (!playlistURL) throw new Error("Playlist URL is missing");
    const parsed = new URL(playlistURL);
    return `${parsed.protocol}//${parsed.host}`;
  };
  const onCopyXtreamLikeURL = async (lineId: number) => {
    try {
      const { username, password } = await getLineXtreamCredentials(lineId);
      const base = await getStreamBaseURLFromPlaylistKey(lineId);
      const url = `${base}/get_xtream.php?username=${encodeURIComponent(username)}&password=${encodeURIComponent(password)}&type=m3u_plus&output=mpegts`;
      await navigator.clipboard.writeText(url);
      await showInfoDialog("Xtream-like URL copied.");
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : "Failed to copy Xtream-like URL");
    }
  };
  const onCopyEPGURL = async (lineId: number) => {
    try {
      const { username, password } = await getLineXtreamCredentials(lineId);
      const base = await getStreamBaseURLFromPlaylistKey(lineId);
      const url = `${base}/xmltv.php?username=${encodeURIComponent(username)}&password=${encodeURIComponent(password)}`;
      await navigator.clipboard.writeText(url);
      await showInfoDialog("EPG URL copied.");
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : "Failed to copy EPG URL");
    }
  };
  const onRegeneratePlaylistKey = async (lineId: number) => {
    const ok = await showConfirmDialog("Regenerate playlist key? The old key will stop working.");
    if (!ok) return;
    try {
      const resp = await apiPost<{ playlist_url: string }>(`/api/lines/${lineId}/playlist-key/regenerate`, {});
      if (resp.playlist_url) {
        await navigator.clipboard.writeText(resp.playlist_url);
      }
      await showInfoDialog("Playlist key regenerated. New URL copied.");
    } catch (err) {
      await showInfoDialog(err instanceof Error ? err.message : "Failed to regenerate playlist key");
    }
  };
  const onDownloadM3U = async (line: Line) => {
    try {
      const keyResp = await apiGet<{ playlist_url: string }>(`/api/lines/${line.id}/playlist-key`);
      if (!keyResp.playlist_url) {
        throw new Error("Playlist URL is missing");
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
      await showInfoDialog(err instanceof Error ? err.message : "Failed to download M3U");
    }
  };
  const onToggleISPLock = async (line: Line) => {
    const hasISP = String(line.first_isp ?? "").trim() !== "";
    const currentLocked = Boolean(line.isp_lock_enabled) || String(line.playlist_lock_mode ?? "").toLowerCase() === "isp";
    const next = !currentLocked;
    if (next && !hasISP) {
      await showInfoDialog("Nu poti activa ISP lock pana nu exista ISP detectat la prima conectare.");
      return;
    }
    const ok = await showConfirmDialog(next ? `Activezi ISP lock pentru ${line.username}?` : `Dezactivezi ISP lock pentru ${line.username}?`);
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
      setError(err instanceof Error ? err.message : "Failed to update ISP lock");
    } finally {
      setBusy(false);
    }
  };
  const onToggleUALock = async (line: Line) => {
    const currentLocked = Boolean(line.ua_lock_enabled);
    const next = !currentLocked;
    const ok = await showConfirmDialog(next ? `Activezi UA lock pentru ${line.username}?` : `Dezactivezi UA lock pentru ${line.username}?`);
    if (!ok) return;
    try {
      setBusy(true);
      await apiPatch(`/api/lines/${line.id}`, {
        ua_lock_enabled: next,
        ua_lock_rebind_pending: false
      });
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to update UA lock");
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
      setError(err instanceof Error ? err.message : "Failed to save notes");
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
      setError(err instanceof Error ? err.message : "Failed to save stream DNS");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader
        title="Users"
        rightSlot={
          activeTab === "lines" ? (
            <button className="btn btn-primary" type="button" onClick={onToggleCreate}>
              {showCreate ? "Close Create" : "+ New User"}
            </button>
          ) : null
        }
      />
      {error ? <p className="error-text">{error}</p> : null}
      <FilterBar>
        <button className="btn btn-primary" onClick={() => setActiveTab("lines")}>Lines</button>
      </FilterBar>

      {activeTab === "lines" ? (
        <>
          {showCreate ? (
            <section className="card">
              <h2>Create User</h2>
              <form className="inline-form" onSubmit={onCreateLine}>
                <label className="field"><span>Username</span><input value={newUsername} onChange={(e) => setNewUsername(e.target.value)} placeholder="auto-generate if blank" /></label>
                <label className="field"><span>Password</span><input value={newPassword} onChange={(e) => setNewPassword(e.target.value)} placeholder="auto-generate if blank" /></label>
                <label className="field">
                  <span>Package</span>
                  <select value={newPackageCode} onChange={(e) => setNewPackageCode(e.target.value as CreatePackageCode)}>
                    {createPackageOptions.map((pkg) => (
                      <option key={pkg.code} value={pkg.code}>
                        {createOptionLabel(pkg)}
                      </option>
                    ))}
                  </select>
                </label>
                {role !== "SUBRESELLER" ? (
                  <label className="field">
                    <span>Owner</span>
                    <select value={newOwnerResellerID} onChange={(e) => setNewOwnerResellerID(Number(e.target.value))}>
                      {ownerOptions.map((opt) => (
                        <option key={`owner-opt-${opt.value}-${opt.label}`} value={opt.value}>
                          {opt.label}
                        </option>
                      ))}
                    </select>
                  </label>
                ) : null}
                <label className="field" style={{ minWidth: 280 }}>
                  <span>Bouquets / Packages</span>
                  <select
                    multiple
                    value={newBouquetIDs.map(String)}
                    onChange={(e) => {
                      const ids = Array.from(e.target.selectedOptions)
                        .map((opt) => Number(opt.value))
                        .filter((v) => Number.isFinite(v) && v > 0);
                      setNewBouquetIDs(ids);
                    }}
                  >
                    {availableBouquets.map((bq) => (
                      <option key={`line-create-bq-${bq.id}`} value={bq.id}>
                        {`${bq.name} (#${bq.id})`}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>Playlist Lock Mode</span>
                  <select value={newPlaylistLockMode} onChange={(e) => setNewPlaylistLockMode(e.target.value as "off" | "soft" | "strict" | "isp")}>
                    <option value="off">off - no lock</option>
                    <option value="soft">soft - lock first country</option>
                    <option value="strict">strict - lock first IP</option>
                    <option value="isp">isp - lock first ISP</option>
                  </select>
                </label>
                <label className="field">
                  <span>Stream DNS (Proxy)</span>
                  <select value={newStreamDNSEntryID} onChange={(e) => setNewStreamDNSEntryID(Number(e.target.value) || 0)}>
                    <option value={0}>Default (MAIN / system)</option>
                    {streamDNSOptions.map((item) => (
                      <option key={`line-stream-dns-${item.id}`} value={item.id}>
                        {item.hostname}
                      </option>
                    ))}
                  </select>
                </label>
                <button className="btn btn-primary" type="submit" disabled={busy}>Create</button>
              </form>
            </section>
          ) : null}

          <FilterBar>
            <input placeholder="Search username..." value={search} onChange={(e) => setSearch(e.target.value)} />
            <select value={status} onChange={(e) => setStatus(e.target.value)}>
              <option value="">All Statuses</option><option value="ACTIVE">ACTIVE</option><option value="DEMO">DEMO</option><option value="SUSPENDED">SUSPENDED</option><option value="EXPIRED">EXPIRED</option><option value="BANNED">BANNED</option>
            </select>
            <select value={sessionState} onChange={(e) => setSessionState(e.target.value as "" | "ONLINE" | "OFFLINE")}>
              <option value="">All sessions</option>
              <option value="ONLINE">ONLINE</option>
              <option value="OFFLINE">OFFLINE</option>
            </select>
            <input placeholder="Filter user-agent..." value={agentFilter} onChange={(e) => setAgentFilter(e.target.value)} />
            <input placeholder="Filter served by..." value={servedByFilter} onChange={(e) => setServedByFilter(e.target.value)} />
            <select value={ownerFilterUserID} onChange={(e) => setOwnerFilterUserID(Number(e.target.value) || 0)}>
              <option value={0}>All owners</option>
              {ownerFilterOptions.map((opt) => (
                <option key={`owner-filter-${opt.id}`} value={opt.id}>
                  {opt.label}
                </option>
              ))}
            </select>
            <label className="field" style={{ marginLeft: "auto" }}>
              <span>Show</span>
              <select value={rowsPerPage} onChange={(e) => setRowsPerPage(e.target.value as "50" | "100" | "250" | "all")}>
                <option value="50">50</option>
                <option value="100">100</option>
                <option value="250">250</option>
                <option value="all">all</option>
              </select>
            </label>
          </FilterBar>
          <section className="card">
            <div className="table-wrap lines-table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>Username</th>
                    <th>Type</th>
                    <th>Expires</th>
                    <th>Active</th>
                    <th>Owner</th>
                    <th>Stream DNS</th>
                    <th>Watching</th>
                    <th>Country / City</th>
                    <th>ISP</th>
                    <th>User-Agent</th>
                    <th>Served By</th>
                    <th>Status</th>
                    <th>Notes</th>
                    <th>Manage</th>
                  </tr>
                </thead>
                <tbody>
                  {filtered.map((line) => (
                    <tr key={line.id}>
                      <td>{line.username}</td>
                      <td>
                        <span className={`status ${line.status === "SUSPENDED" || line.status === "EXPIRED" || line.status === "BANNED" ? "status-disabled" : line.status === "DEMO" ? "status-suspended" : "status-active"}`}>
                          {line.status === "SUSPENDED" ? "DISABLED" : line.status === "EXPIRED" ? "EXPIRED" : line.status === "BANNED" ? "BANNED" : line.status === "DEMO" ? "DEMO" : "PAID"}
                        </span>
                      </td>
                      <td>{formatDateTimeUniversal(line.expires_at)}</td>
                      <td>{line.max_connections}</td>
                      <td>{line.owner_username || `#${line.owner_reseller_id}`}</td>
                      <td>{line.stream_dns_host || "-"}</td>
                      <td>
                        {isLineOnline(line) ? (
                          <div className="dns-cell">
                            <span>{line.last_channel || "Live stream"}</span>
                          </div>
                        ) : (
                          <div className="dns-cell">
                            <span className="muted-row">{line.last_channel ? `Last: ${line.last_channel}` : "-"}</span>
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
                              title={isISPLocked ? "ISP locked" : "ISP not locked"}
                              aria-label={isISPLocked ? "ISP locked" : "ISP not locked"}
                            >
                              <svg viewBox="0 0 24 24" aria-hidden="true">
                                <path d="M12 2a5 5 0 0 0-5 5v3H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8a2 2 0 0 0-2-2h-1V7a5 5 0 0 0-5-5Zm-3 8V7a3 3 0 0 1 6 0v3H9Zm3 4a2 2 0 0 1 1 3.73V19h-2v-1.27A2 2 0 0 1 12 14Z" />
                              </svg>
                            </button>
                            <small className={`isp-lock-label ${isISPLocked ? "isp-lock-label-locked" : "isp-lock-label-open"}`}>
                              {isISPLocked ? "locked" : "not locked"}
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
                                    title={isUALocked ? "UA locked" : "UA not locked"}
                                    aria-label={isUALocked ? "UA locked" : "UA not locked"}
                                  >
                                    <svg viewBox="0 0 24 24" aria-hidden="true">
                                      <path d="M12 2a5 5 0 0 0-5 5v3H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8a2 2 0 0 0-2-2h-1V7a5 5 0 0 0-5-5Zm-3 8V7a3 3 0 0 1 6 0v3H9Zm3 4a2 2 0 0 1 1 3.73V19h-2v-1.27A2 2 0 0 1 12 14Z" />
                                    </svg>
                                  </button>
                                  <small className={`isp-lock-label ${isUALocked ? "isp-lock-label-locked" : "isp-lock-label-open"}`}>
                                    {isUALocked ? "locked" : "not locked"}
                                  </small>
                                </>
                              );
                            })()}
                          </div>
                        </div>
                      </td>
                      <td>{line.last_served_by || "-"}</td>
                      <td>
                        <span className={`status ${isLineOnline(line) ? "status-online" : "status-offline"}`}>
                          {isLineOnline(line)
                            ? `ONLINE${Number(line.active_sessions ?? 0) > 0 ? ` (${Number(line.active_sessions ?? 0)})` : ""}`
                            : "OFFLINE"}
                        </span>
                      </td>
                      <td>
                        <span
                          className={`line-note-icon ${line.notes?.trim() ? "line-note-icon-on" : "line-note-icon-off"}`}
                          title={line.notes?.trim() || "No notes"}
                          aria-label={line.notes?.trim() ? "notes set" : "no notes"}
                        >
                          ✉
                        </span>
                      </td>
                      <td className="action-menu-wrap">
                        <button
                          className="btn btn-secondary"
                          ref={(node) => {
                            if (openActionId === line.id) openActionButtonRef.current = node;
                          }}
                          onClick={() => setOpenActionId((old) => (old === line.id ? null : line.id))}
                        >
                          Action
                        </button>
                        {openActionId === line.id ? (
                          <div
                            className="action-menu"
                            ref={(node) => {
                              openActionMenuRef.current = node;
                            }}
                          >
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); navigate(`/lines/${line.id}/edit`); }}>Edit User</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); setExtendLine(line); setExtendPackageCode("full_1m"); void ensureOwnerPackagePrices(line.owner_reseller_id); }} disabled={busy}>Extend user</button>
                            {role === "ADMIN" ? (
                              <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onAddConnection(line); }}>Add connections</button>
                            ) : null}
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onKillConnection(line.id); }} disabled={busy}>Kill connection</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onCopyPlaylistURL(line.id); }} disabled={busy}>Copy Playlist URL</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onCopyXtreamLikeURL(line.id); }} disabled={busy}>Copy Xtream-like URL</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onCopyEPGURL(line.id); }} disabled={busy}>Copy EPG URL</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onDownloadM3U(line); }} disabled={busy}>Download M3U</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onRegeneratePlaylistKey(line.id); }} disabled={busy}>Regenerate Playlist Key</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); openNotesEditor(line); }} disabled={busy}>Notes</button>
                            <button className="action-menu-item" onClick={() => { setOpenActionId(null); openStreamDNSEditor(line); }} disabled={busy}>Set Stream DNS</button>
                            {line.status === "SUSPENDED" || line.status === "EXPIRED" || line.status === "BANNED" ? (
                              <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onEnable(line.id); }} disabled={busy}>Enable user</button>
                            ) : (
                              <button className="action-menu-item" onClick={() => { setOpenActionId(null); void onDisable(line.id); }} disabled={busy}>Disable user</button>
                            )}
                            <button className="action-menu-item danger" onClick={() => { setOpenActionId(null); void onDeletePermanent(line.id); }} disabled={busy}>Delete user</button>
                          </div>
                        ) : null}
                        <button className="btn btn-secondary" onClick={() => void onShowPassword(line.id)} style={{ marginLeft: 6 }}>Show Password</button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
        </>
      ) : null}

      {activeTab === "resellers" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>Resellers</h3>
          <div className="inline-form">
            <label className="field"><span>Username</span><input value={newManagedUsername} onChange={(e) => setNewManagedUsername(e.target.value)} /></label>
            <label className="field"><span>Password</span><input value={newManagedPassword} onChange={(e) => setNewManagedPassword(e.target.value)} /></label>
            <button className="btn btn-primary" onClick={() => void onCreateManagedUser("RESELLER")} disabled={busy}>Create Reseller</button>
            <button className="btn btn-secondary" onClick={() => void loadManagedUsers("RESELLER")} disabled={busy}>Refresh</button>
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead><tr><th>ID</th><th>Username</th><th>Status</th><th>Action</th></tr></thead>
              <tbody>
                {resellers.map((u) => (
                  <tr key={u.id}>
                    <td>{u.id}</td><td>{u.username}</td><td>{u.status}</td>
                    <td><button className="btn btn-secondary" onClick={() => void onChangeManagedStatus(u.id, u.status === "ACTIVE" ? "SUSPENDED" : "ACTIVE")}>{u.status === "ACTIVE" ? "Suspend" : "Activate"}</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      {activeTab === "subresellers" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>Subresellers</h3>
          <div className="inline-form">
            <label className="field"><span>Username</span><input value={newManagedUsername} onChange={(e) => setNewManagedUsername(e.target.value)} /></label>
            <label className="field"><span>Password</span><input value={newManagedPassword} onChange={(e) => setNewManagedPassword(e.target.value)} /></label>
            {role === "ADMIN" ? (
              <label className="field">
                <span>Owner Reseller</span>
                <select value={newSubOwnerUserID} onChange={(e) => setNewSubOwnerUserID(Number(e.target.value))}>
                  <option value={0}>Select reseller</option>
                  {resellers.map((r) => (
                    <option key={`res-owner-${r.id}`} value={r.id}>
                      {`${r.username} (#${r.id})`}
                    </option>
                  ))}
                </select>
              </label>
            ) : null}
            <button className="btn btn-primary" onClick={() => void onCreateManagedUser("SUBRESELLER")} disabled={busy}>Create Subreseller</button>
            <button className="btn btn-secondary" onClick={() => void loadManagedUsers("SUBRESELLER")} disabled={busy}>Refresh</button>
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead><tr><th>ID</th><th>Username</th><th>Owner</th><th>Status</th><th>Action</th></tr></thead>
              <tbody>
                {subresellers.map((u) => (
                  <tr key={u.id}>
                    <td>{u.id}</td><td>{u.username}</td><td>{u.owner_username_cache || u.owner_user_id || "-"}</td><td>{u.status}</td>
                    <td><button className="btn btn-secondary" onClick={() => void onChangeManagedStatus(u.id, u.status === "ACTIVE" ? "SUSPENDED" : "ACTIVE")}>{u.status === "ACTIVE" ? "Suspend" : "Activate"}</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      {activeTab === "credits" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>Credits</h3>
          <div className="inline-form">
            {role === "ADMIN" ? (
              <label className="field"><span>Inspect User ID</span><input type="number" min={0} value={creditUserID} onChange={(e) => setCreditUserID(Number(e.target.value))} /></label>
            ) : null}
            <button className="btn btn-secondary" onClick={() => void loadCredits()} disabled={busy}>Refresh Balance</button>
            <span className="page-note">{`Balance: ${creditBalance.toFixed(2)}`}</span>
          </div>
          <div className="inline-form" style={{ marginTop: 12 }}>
            {role === "ADMIN" ? (
              <>
                <label className="field"><span>Topup User ID</span><input type="number" min={1} value={topupUserID} onChange={(e) => setTopupUserID(Number(e.target.value))} /></label>
                <label className="field"><span>Amount</span><input type="number" min={0} step="0.01" value={topupAmount} onChange={(e) => setTopupAmount(Number(e.target.value))} /></label>
                <button className="btn btn-primary" onClick={() => void onTopup()} disabled={busy}>Admin Topup</button>
              </>
            ) : null}
            {(role === "ADMIN" || role === "RESELLER") ? (
              <>
                <label className="field"><span>Transfer to Subreseller ID</span><input type="number" min={1} value={transferToUserID} onChange={(e) => setTransferToUserID(Number(e.target.value))} /></label>
                <label className="field"><span>Amount</span><input type="number" min={0} step="0.01" value={transferAmount} onChange={(e) => setTransferAmount(Number(e.target.value))} /></label>
                <button className="btn btn-primary" onClick={() => void onTransferCredits()} disabled={busy}>Transfer</button>
              </>
            ) : null}
          </div>

          <div className="inline-form" style={{ marginTop: 12 }}>
            {role === "ADMIN" ? (
              <label className="field"><span>Pricing User ID</span><input type="number" min={0} value={pricingUserID} onChange={(e) => setPricingUserID(Number(e.target.value))} /></label>
            ) : null}
            <label className="field"><span>Line Price</span><input type="number" min={0.01} step="0.01" value={linePrice} onChange={(e) => setLinePrice(Number(e.target.value))} /></label>
            <button className="btn btn-secondary" onClick={() => void loadLinePrice()} disabled={busy}>Load Price</button>
            <button className="btn btn-primary" onClick={() => void onSaveLinePrice()} disabled={busy}>Save Price</button>
          </div>

          <div className="table-wrap" style={{ marginTop: 12 }}>
            <table className="table">
              <thead><tr><th>Time</th><th>Action</th><th>Amount</th><th>From</th><th>To</th></tr></thead>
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
                  <tr><td colSpan={5} className="muted-row">No credit logs.</td></tr>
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
              <h3>Extend subscription for user : {extendLine.username}</h3>
              <button className="btn btn-secondary" type="button" onClick={() => setExtendLine(null)} disabled={busy}>x</button>
            </div>
            <div className="modal-body">
              <label className="field">
                <span>Select Package :</span>
                <select value={extendPackageCode} onChange={(e) => setExtendPackageCode(e.target.value as CreatePackageCode)}>
                  {createPackageOptions
                    .filter((pkg) => pkg.code !== "demo_24h")
                    .map((pkg) => (
                      <option key={`extend-pkg-${pkg.code}`} value={pkg.code}>
                        {extendOptionLabel(pkg)}
                      </option>
                    ))}
                </select>
              </label>
            </div>
            <div className="actions"><button className="btn btn-primary" type="button" onClick={() => void onConfirmExtend()} disabled={busy}>Extend</button></div>
          </section>
        </div>
      ) : null}

      {passwordDialog ? (
        <div className="modal-overlay" onClick={closePasswordDialog}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header"><h3>Password for user : {passwordDialog.username}</h3></div>
            <div className="modal-body">
              <label className="field">
                <span>Password</span>
                <input
                  value={passwordDialog.editedPassword}
                  onChange={(e) => setPasswordDialog((old) => (old ? { ...old, editedPassword: e.target.value } : old))}
                />
              </label>
            </div>
            <div className="actions">
              <button className="btn btn-secondary" type="button" onClick={() => void copyPassword()}>Copy</button>
              <button className="btn btn-primary" type="button" onClick={() => void savePassword()} disabled={busy}>Save</button>
              <button className="btn btn-primary" type="button" onClick={closePasswordDialog}>OK</button>
            </div>
          </section>
        </div>
      ) : null}

      {notesDialog ? (
        <div className="modal-overlay" onClick={() => !busy && setNotesDialog(null)}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header"><h3>Notes for user : {notesDialog.username}</h3></div>
            <div className="modal-body">
              <label className="field">
                <span>Notes</span>
                <textarea
                  value={notesDialog.notes}
                  onChange={(e) => setNotesDialog((old) => (old ? { ...old, notes: e.target.value } : old))}
                  rows={5}
                  placeholder="Add internal notes for this user..."
                />
              </label>
            </div>
            <div className="actions">
              <button className="btn btn-secondary" type="button" onClick={() => setNotesDialog(null)} disabled={busy}>Cancel</button>
              <button className="btn btn-primary" type="button" onClick={() => void saveNotes()} disabled={busy}>Save</button>
            </div>
          </section>
        </div>
      ) : null}

      {streamDNSDialog ? (
        <div className="modal-overlay" onClick={() => !busy && setStreamDNSDialog(null)}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{`Stream DNS pentru ${streamDNSDialog.username}`}</h3>
              <button className="btn btn-secondary" type="button" onClick={() => setStreamDNSDialog(null)} disabled={busy}>x</button>
            </div>
            <div className="modal-body">
              <label className="field">
                <span>Stream DNS (Proxy)</span>
                <select
                  value={streamDNSDialog.streamDNSEntryID}
                  onChange={(e) =>
                    setStreamDNSDialog((old) =>
                      old ? { ...old, streamDNSEntryID: Number(e.target.value) || 0 } : old
                    )
                  }
                >
                  <option value={0}>Default (MAIN / system)</option>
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
                Cancel
              </button>
              <button className="btn btn-primary" type="button" onClick={() => void saveStreamDNS()} disabled={busy}>
                Save
              </button>
            </div>
          </section>
        </div>
      ) : null}
      {dialogElement}
    </>
  );
}
