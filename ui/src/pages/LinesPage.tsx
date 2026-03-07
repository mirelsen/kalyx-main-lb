import { FormEvent, useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole } from "../lib/auth";
import { formatDateTimeUniversal } from "../lib/datetime";

type Line = {
  id: number;
  owner_reseller_id: number;
  username: string;
  status: string;
  expires_at?: string;
  max_connections: number;
};

type PasswordDialog = {
  username: string;
  password: string;
};

export default function LinesPage() {
  const navigate = useNavigate();
  const role = getRole();
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("");
  const [items, setItems] = useState<Line[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [showCreate, setShowCreate] = useState(false);
  const [newUsername, setNewUsername] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [newMaxConnections, setNewMaxConnections] = useState(1);
  const [newOwnerResellerID, setNewOwnerResellerID] = useState(0);
  const [newNeverExpires, setNewNeverExpires] = useState(false);
  const [newExpiresAt, setNewExpiresAt] = useState("");
  const [openActionId, setOpenActionId] = useState<number | null>(null);
  const [extendLine, setExtendLine] = useState<Line | null>(null);
  const [extendPeriod, setExtendPeriod] = useState("1m");
  const [passwordDialog, setPasswordDialog] = useState<PasswordDialog | null>(null);

  const randomFromCharset = (length: number, chars: string) => {
    let out = "";
    for (let i = 0; i < length; i += 1) {
      out += chars[Math.floor(Math.random() * chars.length)];
    }
    return out;
  };

  const generateUsername = () => {
    const first = randomFromCharset(1, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ");
    const rest = randomFromCharset(13, "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789");
    return `${first}${rest}`;
  };

  const generatePassword = () => {
    const chars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!@#$%";
    return randomFromCharset(16, chars);
  };

  const isRefreshPaused = () => openActionId !== null || extendLine !== null || passwordDialog !== null || showCreate;

  async function loadLines(options?: { silent?: boolean }) {
    const silent = options?.silent === true;
    try {
      if (!silent) setError("");
      const resp = await apiGet<{ items: Line[] }>("/api/lines");
      setItems(resp.items ?? []);
    } catch (err) {
      if (!silent) {
        setError(err instanceof Error ? err.message : "Failed to load lines");
      }
    }
  }

  useEffect(() => {
    void loadLines();
  }, []);

  useEffect(() => {
    const refreshFast = () => {
      if (isRefreshPaused()) return;
      void loadLines({ silent: true });
    };
    const onFocus = () => refreshFast();
    const onVisibility = () => {
      if (document.visibilityState === "visible") refreshFast();
    };

    const intervalId = window.setInterval(refreshFast, 6000);
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onVisibility);

    return () => {
      window.clearInterval(intervalId);
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [openActionId, extendLine, passwordDialog, showCreate]);

  const filtered = useMemo(() => {
    return items.filter((line) => {
      if (status && line.status !== status) return false;
      if (!search.trim()) return true;
      return line.username.toLowerCase().includes(search.trim().toLowerCase());
    });
  }, [items, search, status]);

  const onShowPassword = async (lineId: number) => {
    try {
      const resp = await apiGet<{ password: string }>(`/api/lines/${lineId}/password`);
      const line = items.find((x) => x.id === lineId);
      setPasswordDialog({
        username: line?.username ?? `#${lineId}`,
        password: resp.password
      });
    } catch (err) {
      alert(err instanceof Error ? err.message : "Failed to read password");
    }
  };

  const closePasswordDialog = () => setPasswordDialog(null);

  const copyPassword = async () => {
    if (!passwordDialog) return;
    try {
      await navigator.clipboard.writeText(passwordDialog.password);
    } catch {
      // Keep silent by request; fallback with no extra message.
    }
  };

  const onCreateLine = async (event: FormEvent) => {
    event.preventDefault();
    const username = newUsername.trim() || generateUsername();
    const password = newPassword.trim() || generatePassword();
    const payload: Record<string, unknown> = {
      owner_reseller_id: newOwnerResellerID,
      username,
      password,
      max_connections: newMaxConnections
    };
    if (!newNeverExpires && newExpiresAt) {
      payload.expires_at = `${newExpiresAt}T00:00:00Z`;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/lines", payload);
      setShowCreate(false);
      setNewUsername(username);
      setNewPassword(password);
      setNewMaxConnections(1);
      setNewOwnerResellerID(0);
      setNewNeverExpires(false);
      setNewExpiresAt("");
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create line");
    } finally {
      setBusy(false);
    }
  };

  const onExtendLine = async (lineId: number, period: string) => {
    const payload: { months: number; test_24h: boolean } = { months: 1, test_24h: false };
    if (period === "1d") {
      payload.months = 0;
      payload.test_24h = true;
    } else if (period === "3m") {
      payload.months = 3;
    } else if (period === "6m") {
      payload.months = 6;
    } else if (period === "12m") {
      payload.months = 12;
    }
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

  const openExtendModal = (line: Line) => {
    setExtendLine(line);
    setExtendPeriod("1m");
  };

  const closeExtendModal = () => {
    if (busy) return;
    setExtendLine(null);
  };

  const onConfirmExtend = async () => {
    if (!extendLine) return;
    const lineId = extendLine.id;
    const period = extendPeriod;
    setExtendLine(null);
    await onExtendLine(lineId, period);
  };

  const onDisable = async (lineId: number) => {
    if (!window.confirm("Disable this user?")) return;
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

  const onDeletePermanent = async (lineId: number) => {
    if (!window.confirm("Delete this user permanently from database?")) return;
    if (!window.confirm("Confirm again: this action is irreversible. Continue?")) return;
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

  const callFutureAction = async (label: string, path: string, payload?: unknown) => {
    try {
      await apiPost(path, payload ?? {});
      alert(`${label} queued.`);
      await loadLines();
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Request failed";
      if (msg.includes("404")) {
        alert(`${label}: endpoint not implemented yet (${path})`);
        return;
      }
      alert(`${label} failed: ${msg}`);
    }
  };

  const onAddConnection = async (line: Line) => {
    try {
      await apiPatch(`/api/lines/${line.id}`, { max_connections: Math.max(1, line.max_connections + 1) });
      await loadLines();
    } catch (err) {
      alert(err instanceof Error ? err.message : "Failed to add connection");
    }
  };

  return (
    <>
      <PageHeader
        title="Users"
        rightSlot={
          <button className="btn btn-primary" type="button" onClick={() => setShowCreate((old) => !old)}>
            {showCreate ? "Close Create" : "+ New User"}
          </button>
        }
      />
      {error ? <p className="error-text">{error}</p> : null}
      {showCreate ? (
        <section className="card">
          <h2>Create User</h2>
          <form className="inline-form" onSubmit={onCreateLine}>
            <label className="field">
              <span>Username</span>
              <input
                value={newUsername}
                onChange={(e) => setNewUsername(e.target.value)}
                placeholder="auto-generate if blank"
              />
            </label>
            <label className="field">
              <span>Password</span>
              <input
                value={newPassword}
                onChange={(e) => setNewPassword(e.target.value)}
                placeholder="auto-generate if blank"
              />
            </label>
            <label className="field">
              <span>Max Connections</span>
              <input
                type="number"
                min={1}
                value={newMaxConnections}
                onChange={(e) => setNewMaxConnections(Number(e.target.value))}
              />
            </label>
            {role === "ADMIN" ? (
              <label className="field">
                <span>Owner Reseller ID</span>
                <input
                  type="number"
                  min={0}
                  value={newOwnerResellerID}
                  onChange={(e) => setNewOwnerResellerID(Number(e.target.value))}
                />
              </label>
            ) : null}
            <label className="field">
              <span>Never expires</span>
              <span className="checkbox-row">
                <input
                  type="checkbox"
                  checked={newNeverExpires}
                  onChange={(e) => setNewNeverExpires(e.target.checked)}
                />
                Enabled
              </span>
            </label>
            {!newNeverExpires ? (
              <label className="field">
                <span>Expiration Date</span>
                <input type="date" value={newExpiresAt} onChange={(e) => setNewExpiresAt(e.target.value)} />
              </label>
            ) : null}
            <button className="btn btn-primary" type="submit" disabled={busy}>
              Create
            </button>
          </form>
        </section>
      ) : null}
      <FilterBar>
        <input
          placeholder="Search username..."
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <select value={status} onChange={(e) => setStatus(e.target.value)}>
          <option value="">All Statuses</option>
          <option value="ACTIVE">ACTIVE</option>
          <option value="SUSPENDED">SUSPENDED</option>
          <option value="EXPIRED">EXPIRED</option>
        </select>
      </FilterBar>
      <section className="card">
        <table className="table">
          <thead>
            <tr>
              <th>Username</th>
              <th>Status</th>
              <th>Expires At</th>
              <th>Max Connections</th>
              <th>Owner</th>
              <th>Action</th>
            </tr>
          </thead>
          <tbody>
            {filtered.map((line) => (
              <tr key={line.id}>
                <td>{line.username}</td>
                <td>
                  <StatusBadge value={line.status} />
                </td>
                <td>{formatDateTimeUniversal(line.expires_at)}</td>
                <td>{line.max_connections}</td>
                <td>{line.owner_reseller_id}</td>
                <td className="action-menu-wrap">
                  <button className="btn btn-secondary" onClick={() => setOpenActionId((old) => (old === line.id ? null : line.id))}>
                    Action
                  </button>
                  {openActionId === line.id ? (
                    <div className="action-menu">
                      <button
                        className="action-menu-item"
                        onClick={() => {
                          setOpenActionId(null);
                          navigate(`/lines/${line.id}/edit`);
                        }}
                      >
                        Edit User
                      </button>
                      <button
                        className="action-menu-item"
                        onClick={() => {
                          setOpenActionId(null);
                          openExtendModal(line);
                        }}
                        disabled={busy}
                      >
                        Extend user
                      </button>
                      <button
                        className="action-menu-item"
                        onClick={() => {
                          setOpenActionId(null);
                          void onAddConnection(line);
                        }}
                      >
                        Add connections
                      </button>
                      <button
                        className="action-menu-item"
                        onClick={() => {
                          setOpenActionId(null);
                          void callFutureAction("Download playlist", `/api/lines/${line.id}/playlist`);
                        }}
                      >
                        Download playlist
                      </button>
                      <button
                        className="action-menu-item"
                        onClick={() => {
                          setOpenActionId(null);
                          void callFutureAction("Kill connection", `/api/lines/${line.id}/connections/kill`);
                        }}
                      >
                        Kill connection
                      </button>
                      <button
                        className="action-menu-item"
                        onClick={() => {
                          setOpenActionId(null);
                          void callFutureAction("Ban user", `/api/lines/${line.id}/ban`);
                        }}
                      >
                        Ban user
                      </button>
                      <button
                        className="action-menu-item"
                        onClick={() => {
                          setOpenActionId(null);
                          void onDisable(line.id);
                        }}
                        disabled={busy}
                      >
                        Disable user
                      </button>
                      <button
                        className="action-menu-item"
                        onClick={() => {
                          setOpenActionId(null);
                          void callFutureAction("Unlock ISP", `/api/lines/${line.id}/isp/unlock`);
                        }}
                      >
                        Unlock ISP
                      </button>
                      <button
                        className="action-menu-item"
                        onClick={() => {
                          setOpenActionId(null);
                          void callFutureAction("Reset ISP", `/api/lines/${line.id}/isp/reset`);
                        }}
                      >
                        Reset ISP
                      </button>
                      <button
                        className="action-menu-item"
                        onClick={() => {
                          setOpenActionId(null);
                          void callFutureAction("User statistic", `/api/lines/${line.id}/stats`);
                        }}
                      >
                        User statistic
                      </button>
                      <button
                        className="action-menu-item danger"
                        onClick={() => {
                          setOpenActionId(null);
                          void onDeletePermanent(line.id);
                        }}
                        disabled={busy}
                      >
                        Delete user
                      </button>
                    </div>
                  ) : null}
                  <button className="btn btn-secondary" onClick={() => void onShowPassword(line.id)} style={{ marginLeft: 6 }}>
                    Show Password
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>
      {extendLine ? (
        <div className="modal-overlay" onClick={closeExtendModal}>
          <section className="modal-card" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>Extend subscription for user : {extendLine.username}</h3>
              <button className="btn btn-secondary" type="button" onClick={closeExtendModal} disabled={busy}>
                x
              </button>
            </div>
            <div className="modal-body">
              <label className="field">
                <span>Select Period :</span>
                <select value={extendPeriod} onChange={(e) => setExtendPeriod(e.target.value)}>
                  <option value="1d">1 Day</option>
                  <option value="1m">1 Month</option>
                  <option value="3m">3 Month</option>
                  <option value="6m">6 Month</option>
                  <option value="12m">12 Month</option>
                </select>
              </label>
            </div>
            <div className="actions">
              <button className="btn btn-primary" type="button" onClick={() => void onConfirmExtend()} disabled={busy}>
                Extend
              </button>
            </div>
          </section>
        </div>
      ) : null}
      {passwordDialog ? (
        <div className="modal-overlay" onClick={closePasswordDialog}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>Password for user : {passwordDialog.username}</h3>
            </div>
            <div className="modal-body">
              <div className="secret-box">{passwordDialog.password}</div>
            </div>
            <div className="actions">
              <button className="btn btn-secondary" type="button" onClick={() => void copyPassword()}>
                Copy
              </button>
              <button className="btn btn-primary" type="button" onClick={closePasswordDialog}>
                OK
              </button>
            </div>
          </section>
        </div>
      ) : null}
    </>
  );
}
