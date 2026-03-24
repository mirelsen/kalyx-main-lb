import { FormEvent, useState } from "react";
import PageHeader from "../components/PageHeader";
import { apiGet, apiPost } from "../lib/api";

type RevocationItem = {
  type: "jti" | "token";
  value: string;
  fullValue: string;
  ttl: number;
  lineId?: number;
  lineUsername?: string;
  streamId?: number;
  streamName?: string;
};

type RevocationsPageProps = {
  embedded?: boolean;
};

const jwtPattern = /^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$/;
const jwtGlobalPattern = /[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/g;

const decodeBase64Url = (input: string) => {
  const normalized = input.replace(/-/g, "+").replace(/_/g, "/");
  const padded = normalized + "=".repeat((4 - (normalized.length % 4)) % 4);
  return atob(padded);
};

const isValidJWT = (token: string) => {
  if (!jwtPattern.test(token)) return false;
  const parts = token.split(".");
  if (parts.length !== 3) return false;
  try {
    const headerRaw = decodeBase64Url(parts[0]);
    const payloadRaw = decodeBase64Url(parts[1]);
    const header = JSON.parse(headerRaw) as { alg?: unknown; typ?: unknown };
    const payload = JSON.parse(payloadRaw) as Record<string, unknown>;
    if (!header || typeof header !== "object") return false;
    if (!payload || typeof payload !== "object") return false;
    const alg = String(header.alg ?? "").trim();
    return alg.length > 0;
  } catch {
    return false;
  }
};

const extractJWTFromText = (raw: string) => {
  const input = raw.trim();
  if (!input) return "";
  const matches = input.match(jwtGlobalPattern) ?? [];
  for (const candidate of matches) {
    if (isValidJWT(candidate)) return candidate;
  }
  return "";
};

const extractJTIFromJWT = (token: string) => {
  const parts = token.split(".");
  if (parts.length !== 3) return "";
  try {
    const payloadJson = decodeBase64Url(parts[1]);
    const payload = JSON.parse(payloadJson) as { jti?: unknown };
    const jti = String(payload?.jti ?? "").trim();
    return jti;
  } catch {
    return "";
  }
};

const parseTokenContext = (token: string): { lineId?: number; streamId?: number } => {
  const parts = token.split(".");
  if (parts.length !== 3) return {};
  try {
    const payloadJson = decodeBase64Url(parts[1]);
    const payload = JSON.parse(payloadJson) as { line_id?: unknown; stream_id?: unknown };
    const toPositiveInt = (v: unknown) => {
      const n = Number(v);
      return Number.isFinite(n) && n > 0 ? Math.floor(n) : undefined;
    };
    return {
      lineId: toPositiveInt(payload?.line_id),
      streamId: toPositiveInt(payload?.stream_id)
    };
  } catch {
    return {};
  }
};

const shortValue = (input: string, keep = 15) => {
  const raw = String(input || "");
  if (raw.length <= keep) return raw;
  return `${raw.slice(0, keep)}...`;
};

type LineLookupItem = {
  id: number;
  username: string;
};

type StreamLookupItem = {
  id: number;
  name: string;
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
    const raw = value.trim();
    if (!raw) return;
    const tokenFromInput = extractJWTFromText(raw);
    const token = kind === "token" ? (tokenFromInput || raw) : "";
    const jti = kind === "jti"
      ? (() => {
          if (tokenFromInput) {
            const jtiFromToken = extractJTIFromJWT(tokenFromInput);
            return jtiFromToken || raw;
          }
          return raw;
        })()
      : "";
    if (kind === "token" && !isValidJWT(token)) {
      setError("Pentru JWT token pune token-ul complet (format x.y.z) sau un URL care il contine.");
      return;
    }
    if (kind === "jti" && !jti) {
      setError("Nu am putut extrage JTI. Pune direct valoarea JTI sau un JWT valid.");
      return;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/revocations", {
        jti,
        token,
        ttl_seconds: ttl
      });
      const savedValue = kind === "jti" ? jti : token;
      const tokenForContext = tokenFromInput || (kind === "token" ? token : "");
      let lineId: number | undefined;
      let streamId: number | undefined;
      let lineUsername = "";
      let streamName = "";
      if (tokenForContext && isValidJWT(tokenForContext)) {
        const ctx = parseTokenContext(tokenForContext);
        lineId = ctx.lineId;
        streamId = ctx.streamId;
        try {
          const [linesResp, streamsResp] = await Promise.all([
            lineId ? apiGet<{ items: LineLookupItem[] }>("/api/lines") : Promise.resolve({ items: [] as LineLookupItem[] }),
            streamId
              ? apiGet<{ items: StreamLookupItem[] }>("/api/streams?include_disabled=1")
              : Promise.resolve({ items: [] as StreamLookupItem[] })
          ]);
          if (lineId) {
            lineUsername = linesResp.items?.find((x) => x.id === lineId)?.username ?? "";
          }
          if (streamId) {
            streamName = streamsResp.items?.find((x) => x.id === streamId)?.name ?? "";
          }
        } catch {
          // Revocarea a fost deja aplicata; lookup-ul este doar informativ.
        }
      }
      setRows((old) => [{
        type: kind,
        value: shortValue(savedValue),
        fullValue: savedValue,
        ttl,
        lineId,
        lineUsername,
        streamId,
        streamName
      }, ...old]);
      setValue("");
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
          Alege tipul corect: <b>JTI</b> (claim-ul <code>jti</code> din JWT) sau <b>JWT token (raw)</b> (token-ul complet, nu hash).
          Poti lipi direct tokenul sau un URL de stream care il contine; extragerea se face automat.
        </p>
        <form className="inline-form" onSubmit={onSubmit}>
          <select value={kind} onChange={(e) => setKind(e.target.value as "jti" | "token")}>
            <option value="jti">JTI</option>
            <option value="token">JWT Token (raw)</option>
          </select>
          <input
            placeholder={
              kind === "jti"
                ? "JTI sau JWT/URL din care se extrage JTI"
                : "JWT complet (x.y.z) sau URL care contine JWT"
            }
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
              <th>User</th>
              <th>Channel</th>
              <th>Value</th>
              <th>TTL</th>
            </tr>
          </thead>
          <tbody>
            {rows.length === 0 ? (
              <tr>
                <td colSpan={5}>No revocations yet.</td>
              </tr>
            ) : (
              rows.map((row, idx) => (
                <tr key={`${row.value}-${idx}`}>
                  <td>{row.type}</td>
                  <td>{row.lineUsername || (row.lineId ? `line #${row.lineId}` : "-")}</td>
                  <td>{row.streamName || (row.streamId ? `stream #${row.streamId}` : "-")}</td>
                  <td title={row.fullValue}>{row.value}</td>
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
