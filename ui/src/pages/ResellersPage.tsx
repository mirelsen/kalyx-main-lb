import { useEffect, useMemo, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole, getSession } from "../lib/auth";
import { formatDateTimeUniversal } from "../lib/datetime";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

type ManagedUser = {
  id: number;
  username: string;
  role: "RESELLER" | "SUBRESELLER" | "CLIENT" | string;
  owner_user_id?: number;
  owner_username_cache?: string;
  status: string;
  credits?: number;
  credit_expiration_enabled?: boolean;
  credit_expire_at?: string;
};

type CreditLedgerItem = {
  id: number;
  action: string;
  amount: number;
  from_user_id?: number;
  to_user_id?: number;
  metadata?: Record<string, unknown>;
  created_at: string;
};

type ResellerSettings = {
  user_id: number;
  email: string;
  member_group: string;
  reseller_dns: string;
  verified: boolean;
  credit_expiration_enabled: boolean;
  credit_expire_at?: string;
  package_override_enabled: boolean;
  notes: string;
};

type PackageCredit = {
  package_code: string;
  package_name: string;
  default_credits: number;
  override_credits?: number;
};

type SettingsResponse = {
  user: ManagedUser;
  settings: ResellerSettings;
  packages: PackageCredit[];
  credits: number;
};

type ManagedPasswordDialog = {
  userID: number;
  username: string;
  password: string;
  newPassword: string;
};

type CreditTransferDialog = {
  toUserID: number;
  username: string;
  amountText: string;
};

export default function ResellersPage() {
  const role = getRole();
  const session = getSession();
  const currentUserID = Number(session?.userId ?? 0);
  const [activeTab, setActiveTab] = useState<"resellers" | "subresellers" | "credits" | "packages">(role === "ADMIN" ? "resellers" : "subresellers");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [resellers, setResellers] = useState<ManagedUser[]>([]);
  const [subresellers, setSubresellers] = useState<ManagedUser[]>([]);
  const [newManagedUsername, setNewManagedUsername] = useState("");
  const [newManagedPassword, setNewManagedPassword] = useState("");
  const [newSubOwnerUserID, setNewSubOwnerUserID] = useState(0);
  const [creditBalance, setCreditBalance] = useState(0);
  const [creditLedger, setCreditLedger] = useState<CreditLedgerItem[]>([]);
  const [creditUserID, setCreditUserID] = useState(0);
  const [addCreditsAmountText, setAddCreditsAmountText] = useState("0.50");
  const [editingUser, setEditingUser] = useState<ManagedUser | null>(null);
  const [settings, setSettings] = useState<ResellerSettings | null>(null);
  const [settingsCredits, setSettingsCredits] = useState(0);
  const [packageCredits, setPackageCredits] = useState<PackageCredit[]>([]);
  const [overrideDraft, setOverrideDraft] = useState<Record<string, string>>({});
  const [settingsSnapshot, setSettingsSnapshot] = useState("");
  const [packageTargetUserID, setPackageTargetUserID] = useState(0);
  const [packageTarget, setPackageTarget] = useState<ManagedUser | null>(null);
  const [packageCreditsList, setPackageCreditsList] = useState<PackageCredit[]>([]);
  const [packageDraft, setPackageDraft] = useState<Record<string, string>>({});
  const [passwordDialog, setPasswordDialog] = useState<ManagedPasswordDialog | null>(null);
  const [creditTransferDialog, setCreditTransferDialog] = useState<CreditTransferDialog | null>(null);
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const defaultMemberGroupForRole = (rawRole?: string) => {
    const roleName = String(rawRole ?? "").trim().toUpperCase();
    if (roleName === "RESELLER") return "Reseller";
    if (roleName === "SUBRESELLER") return "Subreseller";
    return "";
  };

  const randomInt = (maxExclusive: number) => {
    if (maxExclusive <= 1) return 0;
    if (typeof crypto !== "undefined" && typeof crypto.getRandomValues === "function") {
      const arr = new Uint32Array(1);
      crypto.getRandomValues(arr);
      return arr[0] % maxExclusive;
    }
    return Math.floor(Math.random() * maxExclusive);
  };

  const generateSecurePassword = (length = 16) => {
    const safeLength = Math.max(12, Math.min(64, Math.floor(length)));
    const upper = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";
    const lower = "abcdefghijklmnopqrstuvwxyz";
    const digits = "0123456789";
    const symbols = "!@#$%^&*()-_=+[]{}:,.?";
    const pools = [upper, lower, digits, symbols];
    const allChars = pools.join("");
    const chars: string[] = [];

    // Guarantee minimum complexity: at least one from each class.
    pools.forEach((pool) => {
      chars.push(pool[randomInt(pool.length)]);
    });
    while (chars.length < safeLength) {
      chars.push(allChars[randomInt(allChars.length)]);
    }
    for (let i = chars.length - 1; i > 0; i -= 1) {
      const j = randomInt(i + 1);
      [chars[i], chars[j]] = [chars[j], chars[i]];
    }
    return chars.join("");
  };

  const creditExpiryLabel = (user: ManagedUser) => {
    if (!user.credit_expiration_enabled) return "Nu";
    if (!user.credit_expire_at) return "Da";
    return `Da (${formatDateTimeUniversal(user.credit_expire_at)})`;
  };

  const loadManagedUsers = async (targetRole: "RESELLER" | "SUBRESELLER") => {
    if (targetRole === "RESELLER") {
      const resellerResp = await apiGet<{ items: ManagedUser[] }>("/api/admin/users?role=RESELLER");
      const next = [...(resellerResp.items ?? [])];
      setResellers(next);
      const firstRealReseller = (resellerResp.items ?? [])[0];
      if (firstRealReseller && newSubOwnerUserID <= 0) setNewSubOwnerUserID(firstRealReseller.id);
    } else {
      const resp = await apiGet<{ items: ManagedUser[] }>(`/api/admin/users?role=${targetRole}`);
      setSubresellers(resp.items ?? []);
    }
  };

  const loadCredits = async () => {
    if (role === "ADMIN" && creditUserID <= 0) {
      setCreditBalance(0);
      setCreditLedger([]);
      return;
    }
    const path = role === "ADMIN" && creditUserID > 0 ? `/api/admin/credits?user_id=${creditUserID}` : "/api/admin/credits";
    const resp = await apiGet<{ balance: number; ledger: CreditLedgerItem[] }>(path);
    setCreditBalance(Number(resp.balance ?? 0));
    setCreditLedger(resp.ledger ?? []);
  };

  useEffect(() => {
    if (role === "ADMIN") {
      void loadManagedUsers("RESELLER");
      void loadManagedUsers("SUBRESELLER");
    } else if (role === "RESELLER") {
      void loadManagedUsers("SUBRESELLER");
    }
    void loadCredits();
  }, []);

  useEffect(() => {
    if (role === "ADMIN" && creditUserID <= 0) return;
    void loadCredits();
  }, [creditUserID, role]);

  const orderedPackages = useMemo(() => packageCredits, [packageCredits]);
  const settingsTargets = useMemo(() => {
    const out: ManagedUser[] = [];
    if (role === "ADMIN") {
      out.push(...resellers.filter((item) => item.role === "RESELLER"), ...subresellers);
    } else if (role === "RESELLER") {
      if (currentUserID > 0) {
        out.push({
          id: currentUserID,
          username: "My account",
          role: "RESELLER",
          status: "ACTIVE"
        });
      }
      out.push(...subresellers);
    } else if (role === "SUBRESELLER" && currentUserID > 0) {
      out.push({
        id: currentUserID,
        username: "My account",
        role: "SUBRESELLER",
        status: "ACTIVE"
      });
    }
    return out
      .filter((item, idx, arr) => arr.findIndex((x) => x.id === item.id) === idx)
      .sort((a, b) => a.username.localeCompare(b.username));
  }, [role, resellers, subresellers, currentUserID]);

  const userNameByID = useMemo(() => {
    const map = new Map<number, string>();
    const add = (id: number, username: string) => {
      if (!Number.isFinite(id) || id <= 0) return;
      const clean = String(username || "").trim();
      if (!clean) return;
      if (!map.has(id)) map.set(id, clean);
    };
    for (const user of resellers) add(user.id, user.username);
    for (const user of subresellers) add(user.id, user.username);
    for (const user of settingsTargets) add(user.id, user.username);
    if (editingUser) add(editingUser.id, editingUser.username);
    return map;
  }, [resellers, subresellers, settingsTargets, editingUser]);

  const resolveLedgerPartyName = (id?: number) => {
    if (!Number.isFinite(Number(id)) || Number(id) <= 0) return "System";
    const normalizedID = Number(id);
    if (userNameByID.has(normalizedID)) return String(userNameByID.get(normalizedID));
    if (currentUserID > 0 && normalizedID === currentUserID) return "My account";
    return "Unknown user";
  };

  const ledgerFromLabel = (row: CreditLedgerItem) => {
    return resolveLedgerPartyName(row.from_user_id);
  };

  const ledgerToLabel = (row: CreditLedgerItem) => {
    const action = String(row.action || "").trim().toUpperCase();
    if (action === "LINE_CREATE_DEBIT") {
      const lineUsername = String(row.metadata?.line_username ?? "").trim();
      if (lineUsername) return `Line: ${lineUsername}`;
      return "Line";
    }
    return resolveLedgerPartyName(row.to_user_id);
  };

  useEffect(() => {
    if (role !== "ADMIN") return;
    if (creditUserID > 0) return;
    if (settingsTargets.length <= 0) return;
    setCreditUserID(settingsTargets[0].id);
  }, [role, creditUserID, settingsTargets]);

  useEffect(() => {
    if (settingsTargets.length <= 0) return;
    if (packageTargetUserID > 0) return;
    setPackageTargetUserID(settingsTargets[0].id);
  }, [settingsTargets, packageTargetUserID]);

  const buildSettingsSnapshot = (nextSettings: ResellerSettings | null, nextOverrides: Record<string, string>) => JSON.stringify({
    settings: nextSettings ? {
      email: nextSettings.email,
      member_group: nextSettings.member_group,
      reseller_dns: nextSettings.reseller_dns,
      verified: nextSettings.verified,
      credit_expiration_enabled: nextSettings.credit_expiration_enabled,
      credit_expire_at: nextSettings.credit_expire_at || "",
      package_override_enabled: nextSettings.package_override_enabled,
      notes: nextSettings.notes
    } : null,
    overrides: Object.keys(nextOverrides).sort().map((key) => [key, (nextOverrides[key] ?? "").trim()])
  });

  const isSettingsDirty = useMemo(() => {
    if (!editingUser || !settings) return false;
    if (!settingsSnapshot) return false;
    return buildSettingsSnapshot(settings, overrideDraft) !== settingsSnapshot;
  }, [editingUser, settings, overrideDraft, settingsSnapshot]);

  const onCreateManagedUser = async (targetRole: "RESELLER" | "SUBRESELLER") => {
    if (!newManagedUsername.trim()) return;
    try {
      setBusy(true);
      setError("");
      // Never show password modal during create flow.
      setPasswordDialog(null);
      const isAutoPassword = !newManagedPassword.trim();
      const resolvedPassword = isAutoPassword ? generateSecurePassword(16) : newManagedPassword.trim();
      const payload: Record<string, unknown> = {
        username: newManagedUsername.trim(),
        password: resolvedPassword,
        role: targetRole
      };
      if (targetRole === "SUBRESELLER" && role === "ADMIN") {
        if (newSubOwnerUserID <= 0) {
          setError("Select owner reseller for subreseller.");
          return;
        }
        payload.owner_user_id = newSubOwnerUserID;
      }
      await apiPost<ManagedUser>("/api/admin/users", payload);
      setNewManagedUsername("");
      setNewManagedPassword("");
      await loadManagedUsers(targetRole);
      setPasswordDialog(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create managed user");
    } finally {
      setBusy(false);
    }
  };

  const onDeleteManagedUser = async (item: ManagedUser) => {
    if (!(await showConfirmDialog(`Delete user ${item.username}?`))) return;
    if (!(await showConfirmDialog("Confirm delete: this action is irreversible."))) return;
    try {
      setBusy(true);
      setError("");
      await apiDelete(`/api/admin/users/${item.id}`);
      if (item.role === "SUBRESELLER") await loadManagedUsers("SUBRESELLER");
      else await loadManagedUsers("RESELLER");
      await loadCredits();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete user");
    } finally {
      setBusy(false);
    }
  };

  const onAddCredits = async () => {
    const parsedAmount = Number.parseFloat(addCreditsAmountText.replace(",", "."));
    if (role !== "ADMIN" || creditUserID <= 0 || !Number.isFinite(parsedAmount) || parsedAmount === 0) return;
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/credits", { user_id: creditUserID, amount: parsedAmount });
      setAddCreditsAmountText("0.00");
      await loadCredits();
      if (editingUser && editingUser.id === creditUserID) {
        setSettingsCredits((old) => old + parsedAmount);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to add credits");
    } finally {
      setBusy(false);
    }
  };

  const onOpenCreditTransfer = (item: ManagedUser) => {
    setCreditTransferDialog({
      toUserID: item.id,
      username: item.username,
      amountText: "0.50"
    });
  };

  const onSaveCreditTransfer = async () => {
    if (!creditTransferDialog) return;
    const parsedAmount = Number.parseFloat(creditTransferDialog.amountText.replace(",", "."));
    if (!Number.isFinite(parsedAmount) || parsedAmount === 0) {
      setError("Invalid credits amount.");
      return;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/credits/transfer", {
        to_user_id: creditTransferDialog.toUserID,
        amount: parsedAmount
      });
      setCreditTransferDialog(null);
      await Promise.all([loadManagedUsers("SUBRESELLER"), loadCredits()]);
      if (editingUser && editingUser.id === creditTransferDialog.toUserID) {
        setSettingsCredits((old) => old + parsedAmount);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to transfer credits");
    } finally {
      setBusy(false);
    }
  };

  const onChangeManagedStatus = async (id: number, nextStatus: "ACTIVE" | "SUSPENDED") => {
    try {
      setBusy(true);
      setError("");
      await apiPatch(`/api/admin/users/${id}`, { status: nextStatus });
      if (activeTab === "resellers") await loadManagedUsers("RESELLER");
      if (activeTab === "subresellers") await loadManagedUsers("SUBRESELLER");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to update user status");
    } finally {
      setBusy(false);
    }
  };

  const onShowManagedPassword = async (item: ManagedUser) => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiGet<{ password: string }>(`/api/admin/users/${item.id}/password`);
      const current = String(resp.password ?? "");
      setPasswordDialog({
        userID: item.id,
        username: item.username,
        password: current,
        newPassword: current
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load password");
    } finally {
      setBusy(false);
    }
  };

  const onSaveManagedPassword = async () => {
    if (!passwordDialog) return;
    const nextPassword = passwordDialog.newPassword.trim();
    if (!nextPassword) {
      setError("Password cannot be empty.");
      return;
    }
    try {
      setBusy(true);
      setError("");
      await apiPatch(`/api/admin/users/${passwordDialog.userID}/password`, { password: nextPassword });
      setPasswordDialog((old) => (old ? { ...old, password: nextPassword, newPassword: nextPassword } : old));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save password");
    } finally {
      setBusy(false);
    }
  };

  const onCopyManagedPassword = async () => {
    if (!passwordDialog) return;
    try {
      await navigator.clipboard.writeText(passwordDialog.newPassword || passwordDialog.password);
    } catch {
      // noop
    }
  };

  const openSettingsEditor = async (item: ManagedUser) => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiGet<SettingsResponse>(`/api/admin/users/${item.id}/settings`);
      const resolvedUser = resp.user ?? item;
      setEditingUser(resolvedUser);
      const nextSettings: ResellerSettings = {
        ...resp.settings,
        member_group: String(resp.settings?.member_group ?? "").trim() || defaultMemberGroupForRole(resolvedUser.role)
      };
      setSettings(nextSettings);
      setSettingsCredits(Number(resp.credits ?? 0));
      const items = resp.packages ?? [];
      setPackageCredits(items);
      const nextDraft: Record<string, string> = {};
      items.forEach((pkg) => {
        nextDraft[pkg.package_code] = pkg.override_credits != null ? String(pkg.override_credits) : "";
      });
      setOverrideDraft(nextDraft);
      setSettingsSnapshot(buildSettingsSnapshot(nextSettings, nextDraft));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load reseller settings");
    } finally {
      setBusy(false);
    }
  };

  const loadPackageSettings = async (userID: number) => {
    if (userID <= 0) return;
    const target = settingsTargets.find((item) => item.id === userID);
    if (!target) {
      setError("Select a valid reseller/subreseller account.");
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await apiGet<SettingsResponse>(`/api/admin/users/${target.id}/settings`);
      const resolvedTarget = resp.user ?? target;
      const items = resp.packages ?? [];
      const nextDraft: Record<string, string> = {};
      items.forEach((pkg) => {
        nextDraft[pkg.package_code] = pkg.override_credits != null ? String(pkg.override_credits) : "";
      });
      setPackageTarget(resolvedTarget);
      setPackageCreditsList(items);
      setPackageDraft(nextDraft);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load package settings");
    } finally {
      setBusy(false);
    }
  };

  const onSavePackageSettings = async () => {
    if (!packageTarget) return;
    try {
      setBusy(true);
      setError("");
      const package_overrides = packageCreditsList.map((pkg) => {
        const raw = (packageDraft[pkg.package_code] ?? "").trim();
        return {
          package_code: pkg.package_code,
          override_credits: raw === "" ? null : Number(raw.replace(",", "."))
        };
      });
      await apiPatch(`/api/admin/users/${packageTarget.id}/settings`, { package_overrides });
      await loadPackageSettings(packageTarget.id);
      await Promise.all([loadManagedUsers("RESELLER"), loadManagedUsers("SUBRESELLER")]);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save package settings");
    } finally {
      setBusy(false);
    }
  };

  const closeSettingsEditor = () => {
    setEditingUser(null);
    setSettings(null);
    setPackageCredits([]);
    setOverrideDraft({});
    setSettingsSnapshot("");
  };

  const requestCloseSettings = async () => {
    if (!editingUser) return true;
    if (!isSettingsDirty) {
      closeSettingsEditor();
      return true;
    }
    const saveNow = await showConfirmDialog("Ai modificari nesalvate. Vrei sa salvezi acum?");
    if (saveNow) {
      const saved = await onSaveSettings(true);
      return saved;
    }
    const discard = await showConfirmDialog("Renunti la modificarile nesalvate?");
    if (!discard) return false;
    closeSettingsEditor();
    return true;
  };

  const onSaveSettings = async (quietClose = false) => {
    if (!editingUser || !settings) return;
    try {
      setBusy(true);
      setError("");
      const package_overrides = orderedPackages.map((pkg) => {
        const raw = (overrideDraft[pkg.package_code] ?? "").trim();
        return {
          package_code: pkg.package_code,
          override_credits: raw === "" ? null : Number(raw.replace(",", "."))
        };
      });
      await apiPatch(`/api/admin/users/${editingUser.id}/settings`, {
        email: settings.email,
        member_group: settings.member_group,
        reseller_dns: settings.reseller_dns,
        verified: settings.verified,
        credit_expiration_enabled: settings.credit_expiration_enabled,
        credit_expire_at: settings.credit_expiration_enabled && settings.credit_expire_at ? new Date(settings.credit_expire_at).toISOString() : null,
        package_override_enabled: settings.package_override_enabled,
        notes: settings.notes,
        package_overrides
      });
      closeSettingsEditor();
      await Promise.all([loadCredits(), loadManagedUsers("RESELLER"), loadManagedUsers("SUBRESELLER")]);
      return true;
    } catch (err) {
      if (!quietClose) setError(err instanceof Error ? err.message : "Failed to save settings");
      return false;
    } finally {
      setBusy(false);
    }
  };

  const onSwitchTab = async (tab: "resellers" | "subresellers" | "credits" | "packages") => {
    if (editingUser) {
      const ok = await requestCloseSettings();
      if (!ok) return;
    }
    setActiveTab(tab);
  };

  const showResellerDNSReadonly = role === "RESELLER" && !!editingUser && editingUser.id === currentUserID;
  const showResellerDNSEditable = role === "ADMIN";

  const onOpenSettingsFromCredits = async () => {
    if (creditUserID <= 0) {
      setError("Select a valid user ID first.");
      return;
    }
    const target = settingsTargets.find((item) => item.id === creditUserID);
    if (!target) {
      setError("Selected user is not available in reseller/subreseller list.");
      return;
    }
    if (editingUser && editingUser.id === target.id) {
      await requestCloseSettings();
      return;
    }
    if (editingUser) {
      const ok = await requestCloseSettings();
      if (!ok) return;
    }
    await openSettingsEditor(target);
  };

  return (
    <>
      <PageHeader title={role === "RESELLER" ? "Subresellers" : "Resellers"} />
      {error ? <p className="error-text">{error}</p> : null}
      <FilterBar>
        {role === "ADMIN" ? (
          <button className={`btn ${activeTab === "resellers" ? "btn-primary" : "btn-secondary"}`} onClick={() => void onSwitchTab("resellers")}>
            Resellers
          </button>
        ) : null}
        {(role === "ADMIN" || role === "RESELLER") ? (
          <button className={`btn ${activeTab === "subresellers" ? "btn-primary" : "btn-secondary"}`} onClick={() => void onSwitchTab("subresellers")}>
            Subresellers
          </button>
        ) : null}
        <button className={`btn ${activeTab === "credits" ? "btn-primary" : "btn-secondary"}`} onClick={() => void onSwitchTab("credits")}>
          Credits
        </button>
        <button className={`btn ${activeTab === "packages" ? "btn-primary" : "btn-secondary"}`} onClick={() => void onSwitchTab("packages")}>
          Packages
        </button>
      </FilterBar>

      {activeTab === "resellers" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>Resellers</h3>
          <div className="inline-form">
            <label className="field"><span>Username</span><input value={newManagedUsername} onChange={(e) => setNewManagedUsername(e.target.value)} /></label>
            <label className="field"><span>Password</span><input value={newManagedPassword} placeholder="Leave blank = auto secure password" onChange={(e) => setNewManagedPassword(e.target.value)} /></label>
            <button className="btn btn-primary" onClick={() => void onCreateManagedUser("RESELLER")} disabled={busy}>Create Reseller</button>
            <button className="btn btn-secondary" onClick={() => void loadManagedUsers("RESELLER")} disabled={busy}>Refresh</button>
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead><tr><th>ID</th><th>Username</th><th>Credits</th><th>Credit Expire</th><th>Status</th><th>Owner</th><th>Action</th></tr></thead>
              <tbody>
                {resellers.map((u) => (
                  <tr key={u.id}>
                    <td>{u.id}</td>
                    <td>{u.username}</td>
                    <td>{Number(u.credits ?? 0).toFixed(2)}</td>
                    <td>{creditExpiryLabel(u)}</td>
                    <td>{u.status}</td>
                    <td>{u.owner_username_cache || u.owner_user_id || "-"}</td>
                    <td style={{ display: "flex", gap: 8 }}>
                      {!(u.role === "ADMIN" && (!u.owner_user_id || u.owner_user_id <= 0)) ? (
                        <>
                          <button className="btn btn-secondary" onClick={() => void onChangeManagedStatus(u.id, u.status === "ACTIVE" ? "SUSPENDED" : "ACTIVE")}>{u.status === "ACTIVE" ? "Suspend" : "Activate"}</button>
                          <button className="btn btn-secondary" onClick={() => void onDeleteManagedUser(u)}>Delete</button>
                        </>
                      ) : null}
                      <button className="btn btn-secondary" onClick={() => void onShowManagedPassword(u)}>Show Password</button>
                      <button className="btn btn-primary" onClick={() => void openSettingsEditor(u)}>Edit</button>
                    </td>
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
            <label className="field"><span>Password</span><input value={newManagedPassword} placeholder="Leave blank = auto secure password" onChange={(e) => setNewManagedPassword(e.target.value)} /></label>
            {role === "ADMIN" ? (
              <label className="field">
                <span>Owner Reseller</span>
                <select value={newSubOwnerUserID} onChange={(e) => setNewSubOwnerUserID(Number(e.target.value))}>
                  <option value={0}>Select reseller</option>
                  {resellers.filter((item) => item.role === "RESELLER").map((r) => <option key={`owner-${r.id}`} value={r.id}>{`${r.username} (#${r.id})`}</option>)}
                </select>
              </label>
            ) : null}
            <button className="btn btn-primary" onClick={() => void onCreateManagedUser("SUBRESELLER")} disabled={busy}>Create Subreseller</button>
            <button className="btn btn-secondary" onClick={() => void loadManagedUsers("SUBRESELLER")} disabled={busy}>Refresh</button>
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead><tr><th>ID</th><th>Username</th><th>Credits</th><th>Credit Expire</th><th>Owner</th><th>Status</th><th>Action</th></tr></thead>
              <tbody>
                {subresellers.map((u) => (
                  <tr key={u.id}>
                    <td>{u.id}</td>
                    <td>{u.username}</td>
                    <td>{Number(u.credits ?? 0).toFixed(2)}</td>
                    <td>{creditExpiryLabel(u)}</td>
                    <td>{u.owner_username_cache || u.owner_user_id || "-"}</td>
                    <td>{u.status}</td>
                    <td style={{ display: "flex", gap: 8 }}>
                      {role === "RESELLER" ? (
                        <button className="btn btn-primary" onClick={() => onOpenCreditTransfer(u)} disabled={busy}>Add Credits</button>
                      ) : null}
                      <button className="btn btn-secondary" onClick={() => void onChangeManagedStatus(u.id, u.status === "ACTIVE" ? "SUSPENDED" : "ACTIVE")}>{u.status === "ACTIVE" ? "Suspend" : "Activate"}</button>
                      <button className="btn btn-secondary" onClick={() => void onDeleteManagedUser(u)}>Delete</button>
                      <button className="btn btn-secondary" onClick={() => void onShowManagedPassword(u)}>Show Password</button>
                      <button className="btn btn-primary" onClick={() => void openSettingsEditor(u)}>Edit</button>
                    </td>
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
            <label className="field">
              <span>Account</span>
              <select value={creditUserID} onChange={(e) => setCreditUserID(Number(e.target.value))}>
                <option value={0}>Select account</option>
                {settingsTargets.map((item) => (
                  <option key={`credit-account-${item.id}`} value={item.id}>
                    {`${item.username} (${item.role})`}
                  </option>
                ))}
              </select>
            </label>
            <span className="page-note">{`Balance: ${creditBalance.toFixed(2)}`}</span>
          </div>
          {role === "ADMIN" ? (
            <div className="inline-form" style={{ marginTop: 12 }}>
              <label className="field">
                <span>Add / Remove Credits</span>
                <input
                  type="text"
                  inputMode="decimal"
                  value={addCreditsAmountText}
                  onChange={(e) => setAddCreditsAmountText(e.target.value)}
                  placeholder="0.50 or -0.50"
                />
              </label>
              <button
                className="btn btn-primary"
                onClick={() => void onAddCredits()}
                disabled={busy || creditUserID <= 0 || !Number.isFinite(Number.parseFloat(addCreditsAmountText.replace(",", "."))) || Number.parseFloat(addCreditsAmountText.replace(",", ".")) === 0}
              >
                Save Credits
              </button>
            </div>
          ) : null}
          <div className="inline-form" style={{ marginTop: 12 }}>
            <span className="page-note">{`Owner: ${settingsTargets.find((it) => it.id === creditUserID)?.owner_username_cache || "-"}`}</span>
            <button className="btn btn-primary" onClick={() => void onOpenSettingsFromCredits()} disabled={busy || creditUserID <= 0}>
              {editingUser && editingUser.id === creditUserID ? "Close Settings" : "Open Settings"}
            </button>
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
                    <td>{ledgerFromLabel(row)}</td>
                    <td>{ledgerToLabel(row)}</td>
                  </tr>
                )) : (
                  <tr><td colSpan={5} className="muted-row">No credit logs.</td></tr>
                )}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      {activeTab === "packages" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>Packages</h3>
          <div className="inline-form">
            <label className="field">
              <span>Account</span>
              <select value={packageTargetUserID} onChange={(e) => setPackageTargetUserID(Number(e.target.value))}>
                <option value={0}>Select account</option>
                {settingsTargets.map((item) => (
                  <option key={`package-account-${item.id}`} value={item.id}>
                    {`${item.username} (${item.role})`}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-secondary" onClick={() => void loadPackageSettings(packageTargetUserID)} disabled={busy || packageTargetUserID <= 0}>
              Load Packages
            </button>
            <button className="btn btn-primary" onClick={() => void onSavePackageSettings()} disabled={busy || !packageTarget || packageCreditsList.length <= 0}>
              Save Package Credits
            </button>
          </div>
          {packageTarget ? (
            <p className="page-note" style={{ marginTop: 10 }}>{`Editing package costs for: ${packageTarget.username} (${packageTarget.role})`}</p>
          ) : null}
          <div className="table-wrap" style={{ marginTop: 12 }}>
            <table className="table">
              <thead><tr><th>#</th><th>Package</th><th>Code</th><th>Default Credits</th><th>Override Credits</th><th>Effective</th></tr></thead>
              <tbody>
                {packageCreditsList.map((pkg, idx) => {
                  const raw = (packageDraft[pkg.package_code] ?? "").trim();
                  const parsed = Number.parseFloat(raw.replace(",", "."));
                  const effective = raw === "" || !Number.isFinite(parsed) || parsed <= 0 ? pkg.default_credits : parsed;
                  return (
                    <tr key={`pkg-row-${pkg.package_code}`}>
                      <td>{idx + 1}</td>
                      <td>{pkg.package_name}</td>
                      <td>{pkg.package_code}</td>
                      <td>{Number(pkg.default_credits ?? 0).toFixed(2)}</td>
                      <td>
                        <input
                          value={packageDraft[pkg.package_code] ?? ""}
                          onChange={(e) => setPackageDraft((old) => ({ ...old, [pkg.package_code]: e.target.value }))}
                          placeholder="blank = default"
                        />
                      </td>
                      <td>{Number(effective).toFixed(2)}</td>
                    </tr>
                  );
                })}
                {packageCreditsList.length <= 0 ? (
                  <tr><td colSpan={6} className="muted-row">Load an account to edit package credits.</td></tr>
                ) : null}
              </tbody>
            </table>
          </div>
        </section>
      ) : null}

      {editingUser && settings ? (
        <section className="card" style={{ marginTop: 12 }}>
          <h3 style={{ marginTop: 0 }}>{`Edit ${editingUser.role}: ${editingUser.username}`}</h3>
          <div className="inline-form">
            <label className="field"><span>Username</span><input value={editingUser.username} readOnly /></label>
            <label className="field"><span>Email Address</span><input value={settings.email} onChange={(e) => setSettings((old) => old ? { ...old, email: e.target.value } : old)} /></label>
            <label className="field"><span>Owner</span><input value={editingUser.owner_username_cache || String(editingUser.owner_user_id || "-")} readOnly /></label>
            <label className="field"><span>Member Group</span><input value={defaultMemberGroupForRole(editingUser.role)} readOnly /></label>
            {showResellerDNSEditable ? (
              <label className="field"><span>Reseller DNS</span><input value={settings.reseller_dns} onChange={(e) => setSettings((old) => old ? { ...old, reseller_dns: e.target.value } : old)} /></label>
            ) : null}
            {showResellerDNSReadonly ? (
              <label className="field"><span>Assigned DNS</span><input value={settings.reseller_dns || "-"} readOnly /></label>
            ) : null}
            <label className="field"><span>Credits</span><input value={settingsCredits.toFixed(2)} readOnly /></label>
            <label className="field"><span>Enable Credit Expiration</span><span className="checkbox-row"><input type="checkbox" checked={settings.credit_expiration_enabled} onChange={(e) => setSettings((old) => old ? { ...old, credit_expiration_enabled: e.target.checked } : old)} />Enabled</span></label>
            {settings.credit_expiration_enabled ? (
              <label className="field">
                <span>Set Expiry Date for Credits</span>
                <input
                  type="datetime-local"
                  value={settings.credit_expire_at ? new Date(settings.credit_expire_at).toISOString().slice(0, 16) : ""}
                  onChange={(e) => setSettings((old) => old ? { ...old, credit_expire_at: e.target.value ? new Date(e.target.value).toISOString() : "" } : old)}
                />
              </label>
            ) : null}
          </div>

          <div className="field" style={{ marginTop: 8 }}>
            <span>Notes</span>
            <textarea value={settings.notes} onChange={(e) => setSettings((old) => old ? { ...old, notes: e.target.value } : old)} />
          </div>

          <div className="table-wrap" style={{ marginTop: 12 }}>
            <table className="table">
              <thead><tr><th>#</th><th>Package</th><th>Credits</th><th>Override</th></tr></thead>
              <tbody>
                {orderedPackages.map((pkg, idx) => (
                  <tr key={pkg.package_code}>
                    <td>{idx + 1}</td>
                    <td>{pkg.package_name}</td>
                    <td>{
                      (() => {
                        const raw = (overrideDraft[pkg.package_code] ?? "").trim();
                        if (raw === "") return pkg.default_credits.toFixed(2);
                        const parsed = Number.parseFloat(raw.replace(",", "."));
                        return Number.isFinite(parsed) && parsed > 0 ? parsed.toFixed(2) : pkg.default_credits.toFixed(2);
                      })()
                    }</td>
                    <td>
                      <input
                        value={overrideDraft[pkg.package_code] ?? ""}
                        onChange={(e) => setOverrideDraft((old) => ({ ...old, [pkg.package_code]: e.target.value }))}
                        placeholder="leave blank for default"
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <div style={{ display: "flex", gap: 8, marginTop: 12 }}>
            <button className="btn btn-primary" onClick={() => void onSaveSettings()} disabled={busy}>Save Settings</button>
            <button className="btn btn-secondary" onClick={() => void requestCloseSettings()} disabled={busy}>Close</button>
          </div>
        </section>
      ) : null}

      {passwordDialog ? (
        <div className="modal-overlay" onClick={() => setPasswordDialog(null)}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{`Password for user : ${passwordDialog.username}`}</h3>
            </div>
            <div className="modal-body">
              <label className="field">
                <span>Password</span>
                <input
                  type="text"
                  value={passwordDialog.newPassword}
                  onChange={(e) => setPasswordDialog((old) => (old ? { ...old, newPassword: e.target.value } : old))}
                />
              </label>
            </div>
            <div className="actions">
              <button className="btn btn-secondary" type="button" onClick={() => void onCopyManagedPassword()}>Copy</button>
              <button className="btn btn-primary" type="button" onClick={() => void onSaveManagedPassword()} disabled={busy}>Save Password</button>
              <button className="btn btn-secondary" type="button" onClick={() => setPasswordDialog(null)}>Close</button>
            </div>
          </section>
        </div>
      ) : null}
      {creditTransferDialog ? (
        <div className="modal-overlay" onClick={() => setCreditTransferDialog(null)}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{`Transfer credits: ${creditTransferDialog.username}`}</h3>
            </div>
            <div className="modal-body">
              <label className="field">
                <span>Amount</span>
                <input
                  type="text"
                  inputMode="decimal"
                  value={creditTransferDialog.amountText}
                  onChange={(e) => setCreditTransferDialog((old) => (old ? { ...old, amountText: e.target.value } : old))}
                  placeholder="0.50 or -0.50"
                />
              </label>
              <small className="page-note">Positive = reseller to subreseller. Negative = return to reseller.</small>
            </div>
            <div className="actions">
              <button className="btn btn-primary" type="button" onClick={() => void onSaveCreditTransfer()} disabled={busy}>Save</button>
              <button className="btn btn-secondary" type="button" onClick={() => setCreditTransferDialog(null)}>Close</button>
            </div>
          </section>
        </div>
      ) : null}
      {dialogElement}
    </>
  );
}

