import { useEffect, useMemo, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole } from "../lib/auth";
import { formatDateTimeUniversal } from "../lib/datetime";

type ManagedUser = {
  id: number;
  username: string;
  role: "RESELLER" | "SUBRESELLER" | "CLIENT" | string;
  owner_user_id?: number;
  owner_username_cache?: string;
  status: string;
};

type CreditLedgerItem = {
  id: number;
  action: string;
  amount: number;
  from_user_id?: number;
  to_user_id?: number;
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

type ManagedPasswordDialog = {
  userID: number;
  username: string;
  password: string;
  newPassword: string;
};

export default function ResellersPage() {
  const role = getRole();
  const [activeTab, setActiveTab] = useState<"resellers" | "subresellers" | "credits">(role === "ADMIN" ? "resellers" : "subresellers");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [resellers, setResellers] = useState<ManagedUser[]>([]);
  const [subresellers, setSubresellers] = useState<ManagedUser[]>([]);
  const [newManagedUsername, setNewManagedUsername] = useState("");
  const [newManagedPassword, setNewManagedPassword] = useState("");
  const [newResellerRole, setNewResellerRole] = useState<"RESELLER" | "ADMIN">("RESELLER");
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
  const [passwordDialog, setPasswordDialog] = useState<ManagedPasswordDialog | null>(null);

  const loadManagedUsers = async (targetRole: "RESELLER" | "SUBRESELLER") => {
    if (targetRole === "RESELLER") {
      const [resellerResp, adminResp] = role === "ADMIN"
        ? await Promise.all([
          apiGet<{ items: ManagedUser[] }>("/api/admin/users?role=RESELLER"),
          apiGet<{ items: ManagedUser[] }>("/api/admin/users?role=ADMIN")
        ])
        : await Promise.all([
          apiGet<{ items: ManagedUser[] }>("/api/admin/users?role=RESELLER"),
          Promise.resolve({ items: [] as ManagedUser[] })
        ]);
      const next = [...(adminResp.items ?? []), ...(resellerResp.items ?? [])];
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
      out.push(...subresellers);
    }
    return out.sort((a, b) => a.username.localeCompare(b.username));
  }, [role, resellers, subresellers]);

  useEffect(() => {
    if (role !== "ADMIN") return;
    if (creditUserID > 0) return;
    if (settingsTargets.length <= 0) return;
    setCreditUserID(settingsTargets[0].id);
  }, [role, creditUserID, settingsTargets]);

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

  const onCreateManagedUser = async (targetRole: "ADMIN" | "RESELLER" | "SUBRESELLER") => {
    if (!newManagedUsername.trim() || !newManagedPassword.trim()) return;
    try {
      setBusy(true);
      setError("");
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
      if (targetRole === "ADMIN") {
        await loadManagedUsers("RESELLER");
      } else {
        await loadManagedUsers(targetRole);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create managed user");
    } finally {
      setBusy(false);
    }
  };

  const onDeleteManagedUser = async (item: ManagedUser) => {
    if (!window.confirm(`Delete user ${item.username}?`)) return;
    if (!window.confirm("Confirm delete: this action is irreversible.")) return;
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
    if (role !== "ADMIN" || creditUserID <= 0 || !Number.isFinite(parsedAmount) || parsedAmount <= 0) return;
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
      await navigator.clipboard.writeText(passwordDialog.password);
    } catch {
      // noop
    }
  };

  const openSettingsEditor = async (item: ManagedUser) => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiGet<{
        user: ManagedUser;
        settings: ResellerSettings;
        packages: PackageCredit[];
        credits: number;
      }>(`/api/admin/users/${item.id}/settings`);
      setEditingUser(resp.user ?? item);
      setSettings(resp.settings);
      setSettingsCredits(Number(resp.credits ?? 0));
      const items = resp.packages ?? [];
      setPackageCredits(items);
      const nextDraft: Record<string, string> = {};
      items.forEach((pkg) => {
        nextDraft[pkg.package_code] = pkg.override_credits != null ? String(pkg.override_credits) : "";
      });
      setOverrideDraft(nextDraft);
      setSettingsSnapshot(buildSettingsSnapshot(resp.settings, nextDraft));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load reseller settings");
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
    const saveNow = window.confirm("Ai modificari nesalvate. Vrei sa salvezi acum?");
    if (saveNow) {
      const saved = await onSaveSettings(true);
      return saved;
    }
    const discard = window.confirm("Renunti la modificarile nesalvate?");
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

  const onSwitchTab = async (tab: "resellers" | "subresellers" | "credits") => {
    if (editingUser) {
      const ok = await requestCloseSettings();
      if (!ok) return;
    }
    setActiveTab(tab);
  };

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
      <PageHeader title="Resellers" />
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
      </FilterBar>

      {activeTab === "resellers" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>Resellers</h3>
          <div className="inline-form">
            <label className="field"><span>Username</span><input value={newManagedUsername} onChange={(e) => setNewManagedUsername(e.target.value)} /></label>
            <label className="field"><span>Password</span><input value={newManagedPassword} onChange={(e) => setNewManagedPassword(e.target.value)} /></label>
            {role === "ADMIN" ? (
              <label className="field">
                <span>Role</span>
                <select value={newResellerRole} onChange={(e) => setNewResellerRole(e.target.value as "RESELLER" | "ADMIN")}>
                  <option value="RESELLER">RESELLER</option>
                  <option value="ADMIN">ADMIN</option>
                </select>
              </label>
            ) : null}
            <button className="btn btn-primary" onClick={() => void onCreateManagedUser(newResellerRole)} disabled={busy}>{newResellerRole === "ADMIN" ? "Create Admin" : "Create Reseller"}</button>
            <button className="btn btn-secondary" onClick={() => void loadManagedUsers("RESELLER")} disabled={busy}>Refresh</button>
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead><tr><th>ID</th><th>Username</th><th>Status</th><th>Owner</th><th>Action</th></tr></thead>
              <tbody>
                {resellers.map((u) => (
                  <tr key={u.id}>
                    <td>{u.id}</td>
                    <td>{u.username}</td>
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
            <label className="field"><span>Password</span><input value={newManagedPassword} onChange={(e) => setNewManagedPassword(e.target.value)} /></label>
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
              <thead><tr><th>ID</th><th>Username</th><th>Owner</th><th>Status</th><th>Action</th></tr></thead>
              <tbody>
                {subresellers.map((u) => (
                  <tr key={u.id}>
                    <td>{u.id}</td>
                    <td>{u.username}</td>
                    <td>{u.owner_username_cache || u.owner_user_id || "-"}</td>
                    <td>{u.status}</td>
                    <td style={{ display: "flex", gap: 8 }}>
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
                <span>Add Credits</span>
                <input
                  type="text"
                  inputMode="decimal"
                  value={addCreditsAmountText}
                  onChange={(e) => setAddCreditsAmountText(e.target.value)}
                  placeholder="0.50"
                />
              </label>
              <button
                className="btn btn-primary"
                onClick={() => void onAddCredits()}
                disabled={busy || creditUserID <= 0 || !Number.isFinite(Number.parseFloat(addCreditsAmountText.replace(",", "."))) || Number.parseFloat(addCreditsAmountText.replace(",", ".")) <= 0}
              >
                Add Credits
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

      {editingUser && settings ? (
        <section className="card" style={{ marginTop: 12 }}>
          <h3 style={{ marginTop: 0 }}>{`Edit ${editingUser.role}: ${editingUser.username}`}</h3>
          <div className="inline-form">
            <label className="field"><span>Username</span><input value={editingUser.username} readOnly /></label>
            <label className="field"><span>Email Address</span><input value={settings.email} onChange={(e) => setSettings((old) => old ? { ...old, email: e.target.value } : old)} /></label>
            <label className="field"><span>Owner</span><input value={editingUser.owner_username_cache || String(editingUser.owner_user_id || "-")} readOnly /></label>
            <label className="field"><span>Member Group</span><input value={settings.member_group} onChange={(e) => setSettings((old) => old ? { ...old, member_group: e.target.value } : old)} /></label>
            <label className="field"><span>Reseller DNS</span><input value={settings.reseller_dns} onChange={(e) => setSettings((old) => old ? { ...old, reseller_dns: e.target.value } : old)} /></label>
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
              <div className="secret-box">{passwordDialog.password}</div>
              <label className="field" style={{ marginTop: 10 }}>
                <span>New Password</span>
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
    </>
  );
}

