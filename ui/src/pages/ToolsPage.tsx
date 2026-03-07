import { useMemo, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiPost } from "../lib/api";

type GeoIPResult = {
  id: string;
  format: "mmdb" | "csv" | string;
  tier: "geolite" | "geoip2" | string;
  url: string;
  available: boolean;
  http_status: number;
  error?: string;
};

type GeoIPCatalogResponse = {
  status: string;
  results: GeoIPResult[];
  has_any_available: boolean;
  notes?: string[];
  docs?: Record<string, string>;
};

export default function ToolsPage() {
  const [activeTab, setActiveTab] = useState<"geoip">("geoip");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [payload, setPayload] = useState<GeoIPCatalogResponse | null>(null);

  const grouped = useMemo(() => {
    const rows = payload?.results ?? [];
    return {
      geolite: rows.filter((x) => String(x.tier).toLowerCase() === "geolite"),
      geoip2: rows.filter((x) => String(x.tier).toLowerCase() === "geoip2")
    };
  }, [payload]);

  const onProbe = async () => {
    if (!username.trim() || !password.trim()) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<GeoIPCatalogResponse>("/api/admin/tools/geoip/catalog", {
        username: username.trim(),
        password: password.trim()
      });
      setPayload(resp);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to check MaxMind catalog");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title="Tools" />
      <FilterBar>
        <button className={`btn ${activeTab === "geoip" ? "btn-primary" : "btn-secondary"}`} onClick={() => setActiveTab("geoip")}>
          GeoIP
        </button>
      </FilterBar>

      {activeTab === "geoip" ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>MaxMind GeoIP Catalog</h3>
          <p className="page-note">
            MaxMind download API foloseste Account ID + License Key (Basic Auth). Free account vede in mod normal GeoLite, iar paid account vede si GeoIP2
            (in functie de subscription).
          </p>
          {error ? <p className="error-text">{error}</p> : null}

          <div className="inline-form">
            <label className="field">
              <span>MaxMind User (Account ID)</span>
              <input value={username} onChange={(e) => setUsername(e.target.value)} placeholder="ex: 123456" />
            </label>
            <label className="field">
              <span>MaxMind Password (License Key)</span>
              <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder="License key" />
            </label>
            <button className="btn btn-primary" onClick={() => void onProbe()} disabled={busy || !username.trim() || !password.trim()}>
              {busy ? "Checking..." : "Login & List Databases"}
            </button>
          </div>

          {payload?.notes?.length ? (
            <ul style={{ marginTop: 12 }}>
              {payload.notes.map((n) => (
                <li key={n}>{n}</li>
              ))}
            </ul>
          ) : null}

          {payload ? (
            <>
              <div className="table-wrap" style={{ marginTop: 12 }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th colSpan={5}>GeoLite (free)</th>
                    </tr>
                    <tr>
                      <th>Edition</th>
                      <th>Format</th>
                      <th>Available</th>
                      <th>HTTP</th>
                      <th>URL</th>
                    </tr>
                  </thead>
                  <tbody>
                    {grouped.geolite.length ? (
                      grouped.geolite.map((row) => (
                        <tr key={`g-${row.id}`}>
                          <td>{row.id}</td>
                          <td>{row.format}</td>
                          <td>{row.available ? "Yes" : "No"}</td>
                          <td>{row.http_status || "-"}</td>
                          <td>
                            <code>{row.url}</code>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={5} className="muted-row">
                          No GeoLite entries.
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>

              <div className="table-wrap" style={{ marginTop: 12 }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th colSpan={5}>GeoIP2 (paid)</th>
                    </tr>
                    <tr>
                      <th>Edition</th>
                      <th>Format</th>
                      <th>Available</th>
                      <th>HTTP</th>
                      <th>URL</th>
                    </tr>
                  </thead>
                  <tbody>
                    {grouped.geoip2.length ? (
                      grouped.geoip2.map((row) => (
                        <tr key={`p-${row.id}`}>
                          <td>{row.id}</td>
                          <td>{row.format}</td>
                          <td>{row.available ? "Yes" : "No"}</td>
                          <td>{row.http_status || "-"}</td>
                          <td>
                            <code>{row.url}</code>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={5} className="muted-row">
                          No GeoIP2 entries.
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>

              <p className="page-note" style={{ marginTop: 12 }}>
                Docs:{" "}
                <a href={payload.docs?.updating ?? "https://www.maxmind.com/en/license_key_login"} target="_blank" rel="noreferrer">
                  Updating guide
                </a>{" "}
                |{" "}
                <a
                  href={payload.docs?.["download-guide"] ?? "https://support.maxmind.com/hc/en-us/articles/4408216129947-Download-and-Update-Databases"}
                  target="_blank"
                  rel="noreferrer"
                >
                  Download guide
                </a>
              </p>
            </>
          ) : null}
        </section>
      ) : null}
    </>
  );
}
