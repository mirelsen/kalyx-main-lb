import { FormEvent, useState } from "react";
import { useNavigate } from "react-router-dom";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiPost } from "../lib/api";

type FoundLine = {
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
  first_asn?: number;
  playlist_lock_mode?: string;
  isp_lock_enabled?: boolean;
  asn_lock_enabled?: boolean;
  last_login_at?: string;
  last_channel?: string;
  last_user_agent?: string;
  last_served_by?: string;
  notes?: string;
};

type UserFindResponse = {
  matched_by: string;
  line: FoundLine;
  password: string;
  password_match?: {
    checked?: boolean;
    value?: boolean;
  };
  extracted?: {
    line_id?: number;
    username?: string;
    password?: string;
    playlist_key?: string;
    jwt_found?: boolean;
  };
};

export default function SecurityPage() {
  const navigate = useNavigate();
  const [activeTab, setActiveTab] = useState<"gateway" | "migrations" | "revocations" | "user_find">("gateway");
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<UserFindResponse | null>(null);

  const onUserFind = async (e: FormEvent) => {
    e.preventDefault();
    const input = String(query || "").trim();
    if (!input) {
      setError("Pune o linie/URL/canal pentru căutare.");
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<UserFindResponse>("/api/admin/security/user-find", { query: input });
      setResult(resp);
    } catch (err) {
      setResult(null);
      setError(err instanceof Error ? err.message : "Căutarea a eșuat.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title="Security" />
      <FilterBar>
        <button className={`btn ${activeTab === "gateway" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("gateway")}>
          Gateway Security
        </button>
        <button className={`btn ${activeTab === "migrations" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("migrations")}>
          Migrations
        </button>
        <button className={`btn ${activeTab === "revocations" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("revocations")}>
          Revocations
        </button>
        <button className={`btn ${activeTab === "user_find" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("user_find")}>
          User find
        </button>
      </FilterBar>

      {activeTab === "gateway" ? (
        <section className="card">
          <h2>Gateway Security Layer</h2>
          <p className="page-note">Configurare reguli gateway, rate-limits si ban management.</p>
          <div className="actions">
            <button className="btn btn-primary" type="button" onClick={() => navigate("/security/gateway")}>
              Open Gateway Security Layer
            </button>
          </div>
        </section>
      ) : null}

      {activeTab === "migrations" ? (
        <section className="card">
          <h2>Migrations</h2>
          <p className="page-note">Verificare istoric migrari baza de date si status deploy schema.</p>
          <div className="actions">
            <button className="btn btn-primary" type="button" onClick={() => navigate("/infrastructure/migrations")}>
              Open Migrations
            </button>
          </div>
        </section>
      ) : null}

      {activeTab === "revocations" ? (
        <section className="card">
          <h2>Revocations</h2>
          <p className="page-note">Revoci tokenuri/sesiuni active atunci cand vrei blocare imediata.</p>
          <div className="actions">
            <button className="btn btn-primary" type="button" onClick={() => navigate("/admin/revocations")}>
              Open Revocations
            </button>
          </div>
        </section>
      ) : null}

      {activeTab === "user_find" ? (
        <section className="card">
          <h2>User find</h2>
          <form className="inline-form" onSubmit={onUserFind}>
            <label className="field" style={{ minWidth: 520, flex: 1 }}>
              <span>Liniă completă / URL playlist / URL canal / URL Xtream</span>
              <textarea
                rows={4}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="Ex: https://domain/p/KEY , get.php?username=...&password=..., /movie/user/pass/id.mp4 sau link de canal /live/JWT/..."
              />
            </label>
            <div className="actions" style={{ alignSelf: "end" }}>
              <button className="btn btn-primary" type="submit" disabled={busy}>
                {busy ? "Searching..." : "Find user"}
              </button>
            </div>
          </form>
          {error ? <p className="error-text">{error}</p> : null}
          {result ? (
            <>
              <div className="actions" style={{ marginTop: 8 }}>
                <button className="btn btn-primary" type="button" onClick={() => navigate(`/lines/${result.line.id}/edit`)}>
                  Open Edit User
                </button>
              </div>
              <div className="table-wrap" style={{ marginTop: 12 }}>
                <table className="table">
                  <tbody>
                    <tr><th>Matched by</th><td>{result.matched_by || "-"}</td></tr>
                    <tr><th>Username</th><td>{result.line?.username || "-"}</td></tr>
                    <tr><th>Password</th><td>{result.password || "-"}</td></tr>
                    <tr><th>Owner</th><td>{result.line?.owner_username || `#${result.line?.owner_reseller_id || "-"}`}</td></tr>
                    <tr><th>Status</th><td>{result.line?.status || "-"}</td></tr>
                    <tr><th>Expires</th><td>{result.line?.expires_at || "-"}</td></tr>
                    <tr><th>Max connections</th><td>{result.line?.max_connections ?? "-"}</td></tr>
                    <tr><th>Playlist lock</th><td>{result.line?.playlist_lock_mode || "-"}</td></tr>
                    <tr><th>ISP lock</th><td>{result.line?.isp_lock_enabled ? "locked" : "not locked"}</td></tr>
                    <tr><th>ASN lock</th><td>{result.line?.asn_lock_enabled ? "locked" : "not locked"}</td></tr>
                    <tr><th>First ISP</th><td>{result.line?.first_isp || "-"}</td></tr>
                    <tr><th>First IP</th><td>{result.line?.first_ip || "-"}</td></tr>
                    <tr><th>Last IP</th><td>{result.line?.last_ip || "-"}</td></tr>
                    <tr><th>Country / City</th><td>{`${result.line?.first_country || "-"} / ${result.line?.first_city || "-"}`}</td></tr>
                    <tr><th>Last login</th><td>{result.line?.last_login_at || "-"}</td></tr>
                    <tr><th>Last channel</th><td>{result.line?.last_channel || "-"}</td></tr>
                    <tr><th>Last user-agent</th><td>{result.line?.last_user_agent || "-"}</td></tr>
                    <tr><th>Last served by</th><td>{result.line?.last_served_by || "-"}</td></tr>
                    <tr><th>Notes</th><td>{result.line?.notes || "-"}</td></tr>
                    <tr><th>Extracted username</th><td>{result.extracted?.username || "-"}</td></tr>
                    <tr><th>Extracted playlist key</th><td>{result.extracted?.playlist_key || "-"}</td></tr>
                    <tr><th>JWT detected</th><td>{result.extracted?.jwt_found ? "yes" : "no"}</td></tr>
                    <tr><th>Password match</th><td>{result.password_match?.checked ? (result.password_match?.value ? "yes" : "no") : "-"}</td></tr>
                  </tbody>
                </table>
              </div>
            </>
          ) : null}
        </section>
      ) : null}
    </>
  );
}
