import { FormEvent, useEffect, useMemo, useState } from "react";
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
  const [editLineId, setEditLineId] = useState<number | null>(null);
  const [editStatus, setEditStatus] = useState("ACTIVE");
  const [editMaxConnections, setEditMaxConnections] = useState(1);
  const [editExpiresAt, setEditExpiresAt] = useState("");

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

  const startEdit = (line: Line) => {
    setEditLineId(line.id);
    setEditStatus(line.status);
    setEditMaxConnections(line.max_connections);
    setEditExpiresAt(line.expires_at ? line.expires_at.slice(0, 10) : "");
  };

  const onSaveEdit = async () => {
    if (!editLineId) return;
    try {
      setBusy(true);
      setError("");
      const payload: Record<string, unknown> = {
        status: editStatus,
        max_connections: editMaxConnections
      };
      if (editExpiresAt) {
        payload.expires_at = `${editExpiresAt}T00:00:00Z`;
      }
      await apiPatch(`/api/lines/${editLineId}`, payload);
      setEditLineId(null);
      await loadLines();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to update line");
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

  return (
    <>
      <PageHeader
        title="Lines"
        rightSlot={
          <button className="btn btn-primary" type="button" onClick={() => setShowCreate((old) => !old)}>
            {showCreate ? "Close Create" : "+ New Line"}
          </button>
        }
      />
      {error ? <p className="error-text">{error}</p> : null}
      {showCreate ? (
        <section className="card">
          <h2>Create Line</h2>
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
              <th>Actions</th>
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
                <td className="actions">
                  <button className="btn btn-secondary" onClick={() => startEdit(line)}>
                    Edit
                  </button>
                  <button
                    className="btn btn-secondary"
                    onClick={() => void onExtendOneMonth(line.id)}
                    disabled={busy}
                  >
                    Extend +1m
                  </button>
                  <button className="btn btn-secondary" onClick={() => void onShowPassword(line.id)}>
                    Show Password
                  </button>
                  <button className="btn btn-secondary" onClick={() => void onDisable(line.id)} disabled={busy}>
                    Disable
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>
      {editLineId ? (
        <section className="card">
          <h2>Edit Line #{editLineId}</h2>
          <div className="inline-form">
            <select value={editStatus} onChange={(e) => setEditStatus(e.target.value)}>
              <option value="ACTIVE">ACTIVE</option>
              <option value="SUSPENDED">SUSPENDED</option>
              <option value="EXPIRED">EXPIRED</option>
            </select>
            <input
              type="number"
              min={1}
              value={editMaxConnections}
              onChange={(e) => setEditMaxConnections(Number(e.target.value))}
            />
            <input
              type="date"
              value={editExpiresAt}
              onChange={(e) => setEditExpiresAt(e.target.value)}
            />
            <button className="btn btn-primary" onClick={() => void onSaveEdit()} disabled={busy}>
              Save
            </button>
            <button className="btn btn-secondary" onClick={() => setEditLineId(null)}>
              Cancel
            </button>
          </div>
        </section>
      ) : null}
    </>
  );
}
