import { FormEvent, useState } from "react";
import PageHeader from "../components/PageHeader";
import { apiGet, apiPost } from "../lib/api";

type RevocationItem = {
  type: "user_stream";
  username: string;
  lineId: number;
  streamId: number;
  streamName: string;
  ttl: number;
};

type RevocationsPageProps = {
  embedded?: boolean;
};

type StreamLookupItem = {
  id: number;
  name: string;
};

export default function RevocationsPage({ embedded = false }: RevocationsPageProps = {}) {
  const [username, setUsername] = useState("");
  const [streamId, setStreamId] = useState<number>(0);
  const [ttl, setTtl] = useState(3600);
  const [rows, setRows] = useState<RevocationItem[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const onSubmit = async (event: FormEvent) => {
    event.preventDefault();
    const user = String(username || "").trim();
    const stream = Number(streamId || 0);
    if (!user) {
      setError("Username este obligatoriu.");
      return;
    }
    if (!Number.isFinite(stream) || stream <= 0) {
      setError("Stream ID trebuie sa fie un numar > 0.");
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<{ status: string; username?: string; line_id?: number; stream_id?: number }>("/api/admin/revocations", {
        username: user,
        stream_id: stream,
        ttl_seconds: ttl
      });
      let streamName = "";
      try {
        const streamsResp = await apiGet<{ items: StreamLookupItem[] }>("/api/streams?include_disabled=1");
        streamName = streamsResp.items?.find((x) => x.id === stream)?.name ?? "";
      } catch {
        // Optional display-only lookup.
      }
      setRows((old) => [{
        type: "user_stream",
        username: String(resp.username || user),
        lineId: Number(resp.line_id || 0),
        streamId: Number(resp.stream_id || stream),
        streamName,
        ttl,
      }, ...old]);
      setUsername("");
      setStreamId(0);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Failed to revoke";
      if (message.toLowerCase().includes("lb revoke endpoint unavailable")) {
        const details = message.includes(":") ? message.slice(message.indexOf(":") + 1).trim() : "";
        setError(
          "Bridge-ul MAIN -> LB pentru revocation nu raspunde (502). Inputul poate fi corect; verifica daca LB este ONLINE si endpoint-ul intern de revoke este accesibil." +
            (details ? ` Detalii: ${details}` : "")
        );
      } else {
        setError(message);
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      {!embedded ? <PageHeader title="Revocations" /> : null}
      <section className="card">
        <h2>New Revocation</h2>
        <p className="page-note" style={{ marginBottom: 10 }}>
          Revocare pe user + canal: introdu username-ul si stream ID. Sistemul blocheaza playback-ul acelui user pe acel canal pentru TTL-ul setat.
        </p>
        <form className="inline-form" onSubmit={onSubmit}>
          <input
            placeholder="Username (ex: test001)"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
          <input
            type="number"
            min={1}
            placeholder="Stream ID"
            value={streamId > 0 ? streamId : ""}
            onChange={(e) => setStreamId(Number(e.target.value))}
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
              <th>User</th>
              <th>Line ID</th>
              <th>Stream ID</th>
              <th>Channel</th>
              <th>TTL</th>
            </tr>
          </thead>
          <tbody>
            {rows.length === 0 ? (
              <tr>
                <td colSpan={6}>No revocations yet.</td>
              </tr>
            ) : (
              rows.map((row, idx) => (
                <tr key={`${row.username}-${row.streamId}-${idx}`}>
                  <td>{row.type}</td>
                  <td>{row.username || "-"}</td>
                  <td>{row.lineId > 0 ? row.lineId : "-"}</td>
                  <td>{row.streamId > 0 ? row.streamId : "-"}</td>
                  <td>{row.streamName || "-"}</td>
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
