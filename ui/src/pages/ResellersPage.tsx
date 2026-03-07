import { useEffect, useMemo, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiGet, apiPatch, apiPost } from "../lib/api";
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

export default function ResellersPage() {
  const role = getRole();
  const [activeTab, setActiveTab] = useState<"resellers" | "subresellers" | "credits">(role === "ADMIN" ? "resellers" : "subresellers");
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
  const [topupAmount, setTopupAmount] = useState(0);
  const [topupUserID, setTopupUserID] = useState(0);
  const [transferToUserID, setTransferToUserID] = useState(0);
  const [transferAmount, setTransferAmount] = useState(0);
  const [pricingUserID, setPricingUserID] = useState(0);
  const [linePrice, setLinePrice] = useState(1);
  const [editingUser, setEditingUser] = useState<ManagedUser | null>(null);
  const [settings, setSettings] = useState<ResellerSettings | null>(null);
  const [settingsCredits, setSettingsCredits] = useState(0);
  const [settingsLinePrice, setSettingsLinePrice] = useState(1);
  const [packageCredits, setPackageCredits] = useState<PackageCredit[]>([]);
  const [overrideDraft, setOverrideDraft] = useState<Record<string, string>>({});

  const loadManagedUsers = async (targetRole: "RESELLER" | "SUBRESELLER") => {
    const resp = await apiGet<{ items: ManagedUser[] }>(`/api/admin/users?role=${targetRole}`);
    if (targetRole === "RESELLER") {
      const next = resp.items ?? [];
      setResellers(next);
      if (next.length > 0 && newSubOwnerUserID <= 0) setNewSubOwnerUserID(next[0].id);
    } else {
      setSubresellers(resp.items ?? []);
    }
  };

  const loadCredits = async () => {
    const path = role === "ADMIN" && creditUserID > 0 ? `/api/admin/credits?user_id=${creditUserID}` : "/api/admin/credits";
    const resp = await apiGet<{ balance: number; ledger: CreditLedgerItem[] }>(path);
    setCreditBalance(Number(resp.balance ?? 0));
    setCreditLedger(resp.ledger ?? []);
  };

  const loadLinePrice = async () => {
    const path = role === "ADMIN" && pricingUserID > 0 ? `/api/admin/line-pricing?user_id=${pricingUserID}` : "/api/admin/line-pricing";
    const resp = await apiGet<{ price: number }>(path);
    setLinePrice(Number(resp.price ?? 1));
  };

  useEffect(() => {
    if (role === "ADMIN") {
      void loadManagedUsers("RESELLER");
      void loadManagedUsers("SUBRESELLER");
    } else if (role === "RESELLER") {
      void loadManagedUsers("SUBRESELLER");
    }
    void loadCredits();
    void loadLinePrice();
  }, []);

  const orderedPackages = useMemo(() => packageCredits, [packageCredits]);
  const settingsTargets = useMemo(() => {
    const out: ManagedUser[] = [];
    if (role === "ADMIN") {
      out.push(...resellers, ...subresellers);
    } else if (role === "RESELLER") {
      out.push(...subresellers);
    }
    return out.sort((a, b) => a.username.localeCompare(b.username));
  }, [role, resellers, subresellers]);

  const onCreateManagedUser = async (targetRole: "RESELLER" | "SUBRESELLER") => {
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

  const onTopup = async () => {
    if (role !== "ADMIN" || topupUserID <= 0 || topupAmount <= 0) return;
    try {
      setBusy(true);
      setError("");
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
      setError("");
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
      setError("");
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

  const openSettingsEditor = async (item: ManagedUser) => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiGet<{
        user: ManagedUser;
        settings: ResellerSettings;
        packages: PackageCredit[];
        credits: number;
        line_price: number;
      }>(`/api/admin/users/${item.id}/settings`);
      setEditingUser(resp.user ?? item);
      setSettings(resp.settings);
      setSettingsCredits(Number(resp.credits ?? 0));
      setSettingsLinePrice(Number(resp.line_price ?? 1));
      const items = resp.packages ?? [];
      setPackageCredits(items);
      const nextDraft: Record<string, string> = {};
      items.forEach((pkg) => {
        nextDraft[pkg.package_code] = pkg.override_credits != null ? String(pkg.override_credits) : "";
      });
      setOverrideDraft(nextDraft);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load reseller settings");
    } finally {
      setBusy(false);
    }
  };

  const onSaveSettings = async () => {
    if (!editingUser || !settings) return;
    try {
      setBusy(true);
      setError("");
      const package_overrides = orderedPackages.map((pkg) => {
        const raw = (overrideDraft[pkg.package_code] ?? "").trim();
        return {
          package_code: pkg.package_code,
          override_credits: raw === "" ? null : Number(raw)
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
        line_price: settingsLinePrice,
        package_overrides
      });
      await openSettingsEditor(editingUser);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save settings");
    } finally {
      setBusy(false);
    }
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
    await openSettingsEditor(target);
  };

  return (
    <>
      <PageHeader title="Resellers" />
      {error ? <p className="error-text">{error}</p> : null}
      <FilterBar>
        {role === "ADMIN" ? (
          <button className={`btn ${activeTab === "resellers" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("resellers")}>
            Resellers
          </button>
        ) : null}
        {(role === "ADMIN" || role === "RESELLER") ? (
          <button className={`btn ${activeTab === "subresellers" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("subresellers")}>
            Subresellers
          </button>
        ) : null}
        <button className={`btn ${activeTab === "credits" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("credits")}>
          Credits
        </button>
      </FilterBar>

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
              <thead><tr><th>ID</th><th>Username</th><th>Status</th><th>Owner</th><th>Action</th></tr></thead>
              <tbody>
                {resellers.map((u) => (
                  <tr key={u.id}>
                    <td>{u.id}</td>
                    <td>{u.username}</td>
                    <td>{u.status}</td>
                    <td>{u.owner_username_cache || u.owner_user_id || "-"}</td>
                    <td style={{ display: "flex", gap: 8 }}>
                      <button className="btn btn-secondary" onClick={() => void onChangeManagedStatus(u.id, u.status === "ACTIVE" ? "SUSPENDED" : "ACTIVE")}>{u.status === "ACTIVE" ? "Suspend" : "Activate"}</button>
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
                  {resellers.map((r) => <option key={`owner-${r.id}`} value={r.id}>{`${r.username} (#${r.id})`}</option>)}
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
            {role === "ADMIN" ? (
              <label className="field"><span>Inspect User ID</span><input type="number" min={0} value={creditUserID} onChange={(e) => setCreditUserID(Number(e.target.value))} /></label>
            ) : null}
            <button className="btn btn-secondary" onClick={() => void loadCredits()} disabled={busy}>Refresh Balance</button>
            <span className="page-note">{`Balance: ${creditBalance.toFixed(2)}`}</span>
          </div>
          <div className="inline-form" style={{ marginTop: 12 }}>
            {role === "ADMIN" ? (
              <label className="field">
                <span>Open Reseller/Subreseller Settings</span>
                <select value={creditUserID} onChange={(e) => setCreditUserID(Number(e.target.value))}>
                  <option value={0}>Select account</option>
                  {settingsTargets.map((item) => (
                    <option key={`settings-target-${item.id}`} value={item.id}>
                      {`${item.username} (#${item.id}) - ${item.role}`}
                    </option>
                  ))}
                </select>
              </label>
            ) : null}
            <button className="btn btn-primary" onClick={() => void onOpenSettingsFromCredits()} disabled={busy || creditUserID <= 0}>Open Settings</button>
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
            <label className="field"><span>Credit Value / Line</span><input type="number" min={0.01} step="0.01" value={settingsLinePrice} onChange={(e) => setSettingsLinePrice(Number(e.target.value))} /></label>
            <label className="field"><span>Verified</span><span className="checkbox-row"><input type="checkbox" checked={settings.verified} onChange={(e) => setSettings((old) => old ? { ...old, verified: e.target.checked } : old)} />Enabled</span></label>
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
            <label className="field"><span>Package Override</span><span className="checkbox-row"><input type="checkbox" checked={settings.package_override_enabled} onChange={(e) => setSettings((old) => old ? { ...old, package_override_enabled: e.target.checked } : old)} />Enabled</span></label>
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
                    <td>{pkg.default_credits.toFixed(2)}</td>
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
            <button className="btn btn-secondary" onClick={() => setEditingUser(null)} disabled={busy}>Close</button>
          </div>
        </section>
      ) : null}
    </>
  );
}

