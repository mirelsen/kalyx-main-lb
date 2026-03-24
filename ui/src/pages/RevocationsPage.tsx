import { FormEvent, useState } from "react";
import PageHeader from "../components/PageHeader";
import { apiPost } from "../lib/api";

type RevocationItem = {
  type: "jti" | "token";
  value: string;
  ttl: number;
};

type RevocationsPageProps = {
  embedded?: boolean;
};

export default function RevocationsPage({ embedded = false }: RevocationsPageProps = {}) {
  const [kind, setKind] = useState<"jti" | "token">("jti");
  const [value, setValue] = useState("");
  const [ttl, setTtl] = useState(3600);
  const [rows, setRows] = useState<RevocationItem[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const onSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (!value.trim()) return;
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/revocations", {
        jti: kind === "jti" ? value.trim() : "",
        token: kind === "token" ? value.trim() : "",
        ttl_seconds: ttl
      });
      setRows((old) => [{ type: kind, value: value.trim(), ttl }, ...old]);
      setValue("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to revoke");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      {!embedded ? <PageHeader title="Revocations" /> : null}
      <section className="card">
        <h2>New Revocation</h2>
        <form className="inline-form" onSubmit={onSubmit}>
          <select value={kind} onChange={(e) => setKind(e.target.value as "jti" | "token")}>
            <option value="jti">JTI</option>
            <option value="token">Token Hash</option>
          </select>
          <input
            placeholder="Value..."
            value={value}
            onChange={(e) => setValue(e.target.value)}
          />
          <input
            type="number"
            min={1}
            value={ttl}
            onChange={(e) => setTtl(Number(e.target.value))}
          />
          <button className="btn btn-primary" type="submit" disabled={busy}>
            Revoke
          </button>
        </form>
        {error ? <p className="error-text">{error}</p> : null}
      </section>
      <section className="card">
        <h2>Session Revocations</h2>
        <table className="table">
          <thead>
            <tr>
              <th>Type</th>
              <th>Value</th>
              <th>TTL</th>
            </tr>
          </thead>
          <tbody>
            {rows.length === 0 ? (
              <tr>
                <td colSpan={3}>No revocations yet.</td>
              </tr>
            ) : (
              rows.map((row, idx) => (
                <tr key={`${row.value}-${idx}`}>
                  <td>{row.type}</td>
                  <td>{row.value}</td>
                  <td>{row.ttl}s</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </section>
    </>
  );
}
