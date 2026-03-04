import { FormEvent, useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import { apiGet, apiPatch } from "../lib/api";

type Line = {
  id: number;
  owner_reseller_id: number;
  username: string;
  status: string;
  expires_at?: string;
  max_connections: number;
};

export default function UserEditPage() {
  const params = useParams();
  const navigate = useNavigate();
  const userId = Number(params.id);

  const [line, setLine] = useState<Line | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("ACTIVE");
  const [maxConnections, setMaxConnections] = useState(1);
  const [expiresAt, setExpiresAt] = useState("");

  useEffect(() => {
    let mounted = true;
    async function load() {
      if (!Number.isFinite(userId) || userId <= 0) {
        setError("Invalid user id");
        return;
      }
      try {
        setError("");
        const resp = await apiGet<{ items: Line[] }>("/api/lines");
        if (!mounted) return;
        const found = (resp.items ?? []).find((x) => x.id === userId) ?? null;
        if (!found) {
          setError("User not found");
          return;
        }
        setLine(found);
        setStatus(found.status);
        setMaxConnections(found.max_connections);
        setExpiresAt(found.expires_at ? found.expires_at.slice(0, 10) : "");
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : "Failed to load user");
      }
    }
    void load();
    return () => {
      mounted = false;
    };
  }, [userId]);

  const onSave = async (e: FormEvent) => {
    e.preventDefault();
    if (!line) return;
    try {
      setBusy(true);
      setError("");
      const payload: Record<string, unknown> = {
        status,
        max_connections: maxConnections
      };
      if (expiresAt) {
        payload.expires_at = `${expiresAt}T00:00:00Z`;
      }
      await apiPatch(`/api/lines/${line.id}`, payload);
      navigate("/lines");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save user");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title={line ? `Edit User: ${line.username}` : "Edit User"} />
      {error ? <p className="error-text">{error}</p> : null}
      <section className="card">
        {!line ? <p className="page-note">Loading...</p> : null}
        {line ? (
          <form className="inline-form" onSubmit={onSave}>
            <label className="field">
              <span>Username</span>
              <input value={line.username} readOnly />
            </label>
            <label className="field">
              <span>Status</span>
              <select value={status} onChange={(e) => setStatus(e.target.value)}>
                <option value="ACTIVE">ACTIVE</option>
                <option value="SUSPENDED">SUSPENDED</option>
                <option value="EXPIRED">EXPIRED</option>
              </select>
            </label>
            <label className="field">
              <span>Max Connections</span>
              <input
                type="number"
                min={1}
                value={maxConnections}
                onChange={(e) => setMaxConnections(Number(e.target.value) || 1)}
              />
            </label>
            <label className="field">
              <span>Expiration Date</span>
              <input type="date" value={expiresAt} onChange={(e) => setExpiresAt(e.target.value)} />
            </label>

            <div className="actions" style={{ alignSelf: "end" }}>
              <button className="btn btn-primary" type="submit" disabled={busy}>
                Save
              </button>
              <button className="btn btn-secondary" type="button" onClick={() => navigate("/lines")} disabled={busy}>
                Cancel
              </button>
            </div>
          </form>
        ) : null}
      </section>
    </>
  );
}

