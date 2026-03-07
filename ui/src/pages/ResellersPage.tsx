import { useEffect, useState } from "react";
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
    </>
  );
}

