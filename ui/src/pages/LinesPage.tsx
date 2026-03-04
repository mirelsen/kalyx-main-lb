import { FormEvent, useEffect, useMemo, useState } from "react";
import { useNavigate } from "react-router-dom";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import StatusBadge from "../components/StatusBadge";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole } from "../lib/auth";

type Line = {
  id: number;
  owner_reseller_id: number;
  username: string;
  status: string;
  expires_at?: string;
  max_connections: number;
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
  const [openActionId, setOpenActionId] = useState<number | null>(null);

  async function loadLines() {
    try {
      setError("");
      const resp = await apiGet<{ items: Line[] }>("/api/lines");
      setItems(resp.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load lines");
    }
  }

  useEffect(() => {
    void loadLines();
  }, []);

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
      alert(`Password: ${resp.password}`);
    } catch (err) {
      alert(err instanceof Error ? err.message : "Failed to read password");
    }
  };

  const onCreateLine = async (event: FormEvent) => {
    event.preventDefault();
    if (!newUsername.trim() || !newPassword.trim()) {
      setError("Username and password are required.");
      return;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/lines", {
        owner_reseller_id: newOwnerResellerID,
        username: newUsername.trim(),
        password: newPassword,
        max_connections: newMaxConnections
      });
      setShowCreate(false);
      setNewUsername("");
      setNewPassword("");
      setNewMaxConnections(1);
      setNewOwnerResellerID(0);
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create line");
    } finally {
      setBusy(false);
    }
  };

  const onExtendOneMonth = async (lineId: number) => {
    try {
      setBusy(true);
      await apiPost(`/api/lines/${lineId}/extend`, { months: 1, test_24h: false });
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to extend line");
    } finally {
      setBusy(false);
    }
  };

  const onDisable = async (lineId: number) => {
    if (!window.confirm("Disable this line?")) return;
    try {
      setBusy(true);
      await apiDelete(`/api/lines/${lineId}`);
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to disable line");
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
            <input
              placeholder="Username"
              value={newUsername}
              onChange={(e) => setNewUsername(e.target.value)}
            />
            <input
              placeholder="Password"
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
            />
            <input
              type="number"
              min={1}
              value={newMaxConnections}
              onChange={(e) => setNewMaxConnections(Number(e.target.value))}
            />
            {role === "ADMIN" ? (
              <input
                type="number"
                min={0}
                placeholder="Owner reseller id"
                value={newOwnerResellerID}
                onChange={(e) => setNewOwnerResellerID(Number(e.target.value))}
              />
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
                <td>{line.expires_at ?? "-"}</td>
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
                          void onExtendOneMonth(line.id);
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
                          void onDisable(line.id);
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
    </>
  );
}
