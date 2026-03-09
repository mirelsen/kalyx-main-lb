import { FormEvent, useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import { apiGet, apiPatch, apiPost } from "../lib/api";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

type Line = {
  id: number;
  owner_reseller_id: number;
  username: string;
  status: string;
  expires_at?: string;
  max_connections: number;
  allowed_asn?: number[];
  first_asn?: number;
  last_login_at?: string;
};

type PasswordDialog = {
  lineId: number;
  username: string;
  password: string;
  editedPassword: string;
};

type Bouquet = {
  id: number;
  name: string;
  status: "active" | "disabled";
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
  const [allowedASNText, setAllowedASNText] = useState("");
  const [availableBouquets, setAvailableBouquets] = useState<Bouquet[]>([]);
  const [selectedBouquetIDs, setSelectedBouquetIDs] = useState<number[]>([]);
  const [passwordDialog, setPasswordDialog] = useState<PasswordDialog | null>(null);
  const { showConfirmDialog, dialogElement } = usePanelDialogs();

  useEffect(() => {
    let mounted = true;
    async function load() {
      if (!Number.isFinite(userId) || userId <= 0) {
        setError("Invalid user id");
        return;
      }
      try {
        setError("");
        const [resp, bouquetResp, lineBouquetResp] = await Promise.all([
          apiGet<{ items: Line[] }>("/api/lines"),
          apiGet<{ items: Bouquet[] }>("/api/bouquets"),
          apiGet<{ bouquet_ids: number[] }>(`/api/lines/${userId}/bouquets`)
        ]);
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
        setAllowedASNText(Array.isArray(found.allowed_asn) ? found.allowed_asn.join(",") : "");
        setAvailableBouquets((bouquetResp.items ?? []).filter((x) => x.status === "active"));
        setSelectedBouquetIDs(lineBouquetResp.bouquet_ids ?? []);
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
      const allowedASN = allowedASNText
        .split(",")
        .map((x) => Number(x.trim()))
        .filter((x) => Number.isFinite(x) && x > 0);
      payload.allowed_asn = allowedASN;
      if (expiresAt) {
        payload.expires_at = `${expiresAt}T00:00:00Z`;
      }
      await apiPatch(`/api/lines/${line.id}`, payload);
      await apiPost(`/api/lines/${line.id}/bouquets`, { bouquet_ids: selectedBouquetIDs });
      navigate("/lines");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save user");
    } finally {
      setBusy(false);
    }
  };

  const onShowPassword = async () => {
    if (!line) return;
    try {
      const resp = await apiGet<{ password: string }>(`/api/lines/${line.id}/password`);
      setPasswordDialog({
        lineId: line.id,
        username: line.username,
        password: resp.password,
        editedPassword: resp.password
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to read password");
    }
  };

  const closePasswordDialog = () => setPasswordDialog(null);

  const copyPassword = async () => {
    if (!passwordDialog) return;
    try {
      await navigator.clipboard.writeText(passwordDialog.editedPassword);
    } catch {
      // Silent fallback, no popup messages.
    }
  };

  const savePassword = async () => {
    if (!passwordDialog) return;
    const nextPassword = passwordDialog.editedPassword.trim();
    if (!nextPassword) {
      setError("Password is required.");
      return;
    }
    const ok = await showConfirmDialog(`Save new password for user ${passwordDialog.username}?`);
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiPatch(`/api/lines/${passwordDialog.lineId}/password`, { password: nextPassword });
      setPasswordDialog((old) => (old ? { ...old, password: nextPassword, editedPassword: nextPassword } : old));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save password");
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
            <label className="field">
              <span>Allowed ASN (comma separated)</span>
              <input
                value={allowedASNText}
                onChange={(e) => setAllowedASNText(e.target.value)}
                placeholder="ex: 1234,5678"
              />
            </label>
            <label className="field">
              <span>First ASN</span>
              <input value={line.first_asn ?? "-"} readOnly />
            </label>
            <label className="field">
              <span>Bouquets / Packages</span>
              <select
                multiple
                value={selectedBouquetIDs.map(String)}
                onChange={(e) => {
                  const ids = Array.from(e.target.selectedOptions)
                    .map((opt) => Number(opt.value))
                    .filter((v) => Number.isFinite(v) && v > 0);
                  setSelectedBouquetIDs(ids);
                }}
              >
                {availableBouquets.map((bq) => (
                  <option key={`line-edit-bq-${bq.id}`} value={bq.id}>
                    {`${bq.name} (#${bq.id})`}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>Last Login</span>
              <input value={line.last_login_at ?? "-"} readOnly />
            </label>

            <div className="actions" style={{ alignSelf: "end" }}>
              <button className="btn btn-secondary" type="button" onClick={() => void onShowPassword()} disabled={busy}>
                Show Password
              </button>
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
      {passwordDialog ? (
        <div className="modal-overlay" onClick={closePasswordDialog}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>Password for user : {passwordDialog.username}</h3>
            </div>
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
              <button className="btn btn-secondary" type="button" onClick={() => void copyPassword()}>
                Copy
              </button>
              <button className="btn btn-primary" type="button" onClick={() => void savePassword()} disabled={busy}>
                Save
              </button>
              <button className="btn btn-primary" type="button" onClick={closePasswordDialog}>
                OK
              </button>
            </div>
          </section>
        </div>
      ) : null}
      {dialogElement}
    </>
  );
}

