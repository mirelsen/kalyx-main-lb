import { useEffect, useMemo, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPost } from "../lib/api";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

type GeoIPResult = {
  id: string;
  format: "mmdb" | "csv" | string;
  tier: "geolite" | "geoip2" | string;
  filename?: string;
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

type DownloadResult = {
  edition_id: string;
  filename?: string;
  path?: string;
  status: "ok" | "error" | string;
  error?: string;
};

type DownloadResponse = {
  status: string;
  results: DownloadResult[];
};

type AutoUpdateResponse = {
  enabled: boolean;
  run_hour?: number;
  interval_hours: number;
  edition_ids: string[];
  last_run_at?: string;
  has_credentials?: boolean;
};

type CredentialsResponse = {
  has_credentials: boolean;
  account_id?: string;
};

type InstalledMMDBFile = {
  name: string;
  path: string;
  size_bytes: number;
  modified_at: string;
};

type InstalledMMDBResponse = {
  files: InstalledMMDBFile[];
};

const manualMMDBEditionOptions: { id: string; filename: string }[] = [
  { id: "GeoLite2-Country", filename: "GeoLite2-Country.mmdb" },
  { id: "GeoLite2-City", filename: "GeoLite2-City.mmdb" },
  { id: "GeoLite2-ASN", filename: "GeoLite2-ASN.mmdb" },
  { id: "GeoIP2-Country", filename: "GeoIP2-Country.mmdb" },
  { id: "GeoIP2-City", filename: "GeoIP2-City.mmdb" },
  { id: "GeoIP2-Enterprise", filename: "GeoIP2-Enterprise.mmdb" },
  { id: "GeoIP2-ISP", filename: "GeoIP2-ISP.mmdb" },
  { id: "GeoIP2-Connection-Type", filename: "GeoIP2-Connection-Type.mmdb" },
  { id: "GeoIP2-Domain", filename: "GeoIP2-Domain.mmdb" }
];

export default function ToolsPage() {
  const [activeTab, setActiveTab] = useState<"geoip">("geoip");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [payload, setPayload] = useState<GeoIPCatalogResponse | null>(null);
  const [selectedEditionIDs, setSelectedEditionIDs] = useState<string[]>([]);
  const [downloadResult, setDownloadResult] = useState<DownloadResponse | null>(null);
  const [runHour, setRunHour] = useState(3);
  const [autoEnabled, setAutoEnabled] = useState(false);
  const [autoLastRun, setAutoLastRun] = useState("");
  const [hasStoredCredentials, setHasStoredCredentials] = useState(false);
  const [storedAccountID, setStoredAccountID] = useState("");
  const [installedFiles, setInstalledFiles] = useState<InstalledMMDBFile[]>([]);
  const [forceDownload, setForceDownload] = useState(false);
  const { showConfirmDialog, dialogElement } = usePanelDialogs();

  const loadAutoConfig = async () => {
    const cfg = await apiGet<AutoUpdateResponse>("/api/admin/tools/geoip/auto-update");
    setAutoEnabled(Boolean(cfg.enabled));
    const hour = Number(cfg.run_hour ?? 3);
    setRunHour(Math.min(23, Math.max(0, Number.isFinite(hour) ? hour : 3)));
    setAutoLastRun(String(cfg.last_run_at ?? ""));
    if (Array.isArray(cfg.edition_ids) && cfg.edition_ids.length) {
      setSelectedEditionIDs(cfg.edition_ids);
    }
  };

  const loadCredentials = async () => {
    const creds = await apiGet<CredentialsResponse>("/api/admin/tools/geoip/credentials");
    setHasStoredCredentials(Boolean(creds.has_credentials));
    const accountID = String(creds.account_id ?? "").trim();
    setStoredAccountID(accountID);
    if (accountID !== "" && !username.trim()) {
      setUsername(accountID);
    }
  };

  const loadInstalledFiles = async () => {
    const resp = await apiGet<InstalledMMDBResponse>("/api/admin/tools/geoip/files");
    setInstalledFiles(Array.isArray(resp.files) ? resp.files : []);
  };

  useEffect(() => {
    void (async () => {
      try {
        await Promise.all([loadAutoConfig(), loadCredentials(), loadInstalledFiles()]);
      } catch {
        // Keep defaults.
      }
    })();
  }, []);

  const grouped = useMemo(() => {
    const rows = payload?.results ?? [];
    return {
      geolite: rows.filter((x) => String(x.tier).toLowerCase() === "geolite"),
      geoip2: rows.filter((x) => String(x.tier).toLowerCase() === "geoip2")
    };
  }, [payload]);

  const mmdbRows = useMemo(
    () => (payload?.results ?? []).filter((x) => String(x.format).toLowerCase() === "mmdb"),
    [payload]
  );
  const mmdbAvailableRows = useMemo(
    () => mmdbRows.filter((x) => x.available),
    [mmdbRows]
  );
  const selectableMMDBRows = useMemo<Array<{ id: string; filename: string; available: boolean; http_status: number; error?: string }>>(
    () =>
      mmdbRows.length
        ? mmdbRows.map((x) => ({
          id: x.id,
          filename: x.filename || `${x.id}.mmdb`,
          available: x.available,
          http_status: x.http_status,
          error: x.error
        }))
        : manualMMDBEditionOptions.map((x) => ({
          id: x.id,
          filename: x.filename,
          available: true,
          http_status: 200
        })),
    [mmdbRows]
  );

  const canReuseStoredCredentials = (currentUser: string, currentPass: string) =>
    hasStoredCredentials && currentPass === "" && (currentUser === "" || currentUser === storedAccountID);

  const onProbe = async () => {
    const currentUser = username.trim();
    const currentPass = password.trim();
    const hasNewCredentials = currentUser !== "" && currentPass !== "";
    if (!hasNewCredentials && !canReuseStoredCredentials(currentUser, currentPass)) {
      setError("Provide MaxMind credentials or use saved credentials (same Account ID).");
      return;
    }
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<GeoIPCatalogResponse>("/api/admin/tools/geoip/catalog", {
        username: currentUser,
        password: currentPass
      });
      setPayload(resp);
      const autoSelected = (resp.results ?? [])
        .filter((x) => String(x.format).toLowerCase() === "mmdb" && x.available)
        .map((x) => x.id);
      if (autoSelected.length) setSelectedEditionIDs(autoSelected);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to check MaxMind catalog");
    } finally {
      setBusy(false);
    }
  };

  const toggleEdition = (id: string) => {
    setSelectedEditionIDs((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const onDownloadNow = async () => {
    if ((!username.trim() || !password.trim()) && !hasStoredCredentials) return;
    if (selectedEditionIDs.length === 0) return;
    try {
      setBusy(true);
      setError("");
      const resp = await apiPost<DownloadResponse>("/api/admin/tools/geoip/download", {
        username: username.trim(),
        password: password.trim(),
        edition_ids: selectedEditionIDs,
        force: forceDownload
      });
      setDownloadResult(resp);
      await Promise.all([loadAutoConfig(), loadInstalledFiles()]);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to download selected MMDB files");
    } finally {
      setBusy(false);
    }
  };

  const onSaveAutoUpdate = async () => {
    if (selectedEditionIDs.length === 0) {
      setError("Select at least one MMDB edition.");
      return;
    }
    const currentUser = username.trim();
    const currentPass = password.trim();
    const canReuseStored = hasStoredCredentials && currentPass === "" && (currentUser === "" || currentUser === storedAccountID);
    const hasNewCredentials = !!username.trim() && !!password.trim();
    if (!canReuseStored && !hasNewCredentials) {
      setError("Provide MaxMind credentials or use the saved account (same Account ID) without password.");
      return;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/geoip/auto-update", {
        enabled: autoEnabled,
        run_hour: Math.min(23, Math.max(0, Number(runHour || 0))),
        edition_ids: selectedEditionIDs,
        username: username.trim(),
        password: password.trim()
      });
      await Promise.all([loadAutoConfig(), loadCredentials()]);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save auto update settings");
    } finally {
      setBusy(false);
    }
  };

  const onSaveCredentials = async () => {
    if (!username.trim() || !password.trim()) {
      setError("Fill both Account ID and License Key.");
      return;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/geoip/credentials", {
        username: username.trim(),
        password: password.trim()
      });
      setPassword("");
      await loadCredentials();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save credentials");
    } finally {
      setBusy(false);
    }
  };

  const onDeleteCredentials = async () => {
    const ok = await showConfirmDialog("Delete saved MaxMind credentials?");
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiDelete("/api/admin/tools/geoip/credentials");
      setPassword("");
      setStoredAccountID("");
      setAutoEnabled(false);
      await loadCredentials();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete credentials");
    } finally {
      setBusy(false);
    }
  };

  const formatDayHourMinute = (raw: string) => {
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return raw || "-";
    return d.toLocaleString(undefined, {
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit"
    });
  };

  const formatSizeMB = (bytes: number) => {
    const value = Number(bytes);
    if (!Number.isFinite(value) || value <= 0) return "-";
    return `${(value / (1024 * 1024)).toFixed(2)} MB`;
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
              <input value={username} onChange={(e) => setUsername(e.target.value)} placeholder="ex: 123456" autoComplete="off" />
            </label>
            <label className="field">
              <span>MaxMind Password (License Key)</span>
              <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder="License key (nu parola de panel)" autoComplete="new-password" />
            </label>
            <button
              className="btn btn-primary"
              onClick={() => void onProbe()}
              disabled={busy || (!canReuseStoredCredentials(username.trim(), password.trim()) && !(username.trim() && password.trim()))}
            >
              {busy ? "Checking..." : "Login & List Databases"}
            </button>
            <button className="btn btn-secondary" onClick={() => void onSaveCredentials()} disabled={busy || !username.trim() || !password.trim()}>
              Save Credentials
            </button>
            <button className="btn btn-danger" onClick={() => void onDeleteCredentials()} disabled={busy || !hasStoredCredentials}>
              Delete Credentials
            </button>
          </div>

          <div className="inline-actions" style={{ marginTop: 10 }}>
            <span className="page-note">{`Stored credentials: ${hasStoredCredentials ? "yes" : "no"}`}</span>
            {autoLastRun ? <span className="page-note">{`Last auto update: ${autoLastRun}`}</span> : null}
          </div>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead>
                <tr>
                  <th colSpan={3}>Existing MMDB files on server</th>
                </tr>
                <tr>
                  <th>File</th>
                  <th>Size</th>
                  <th>Downloaded at</th>
                </tr>
              </thead>
              <tbody>
                {installedFiles.length ? (
                  installedFiles.map((f) => (
                    <tr key={`installed-${f.name}`}>
                      <td>{f.name}</td>
                      <td>{formatSizeMB(f.size_bytes)}</td>
                      <td>{formatDayHourMinute(f.modified_at)}</td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={3} className="muted-row">
                      No MMDB files found on server.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>

          {payload ? (
            <>
              <div className="card" style={{ marginTop: 12 }}>
                <h4 style={{ marginTop: 0 }}>MMDB files selection</h4>
                {selectableMMDBRows.length ? (
                  <div className="inline-form">
                    {selectableMMDBRows.map((row) => (
                      <label key={`sel-${row.id}`} className="field" style={{ minWidth: 260 }}>
                        <span className="checkbox-row">
                          <input type="checkbox" checked={selectedEditionIDs.includes(row.id)} onChange={() => toggleEdition(row.id)} />
                          <span>{row.filename || `${row.id}.mmdb`}</span>
                          <small style={{ marginLeft: 8, opacity: 0.8 }}>{row.available ? "OK" : `HTTP ${row.http_status || "-"}`}</small>
                        </span>
                        {row.error ? <small className="page-note">{row.error}</small> : null}
                      </label>
                    ))}
                  </div>
                ) : null}
                {!mmdbAvailableRows.length ? (
                  <p className="page-note" style={{ marginTop: 8 }}>
                    Catalog probe did not return downloadable MMDB entries; you can still select editions manually and use override download.
                  </p>
                ) : null}
                <div className="inline-actions" style={{ marginTop: 10 }}>
                  <label className="field">
                    <span className="checkbox-row">
                      <input type="checkbox" checked={forceDownload} onChange={(e) => setForceDownload(e.target.checked)} />
                      Force override download (re-download even if unchanged)
                    </span>
                  </label>
                  <button className="btn btn-primary" onClick={() => void onDownloadNow()} disabled={busy || selectedEditionIDs.length === 0 || (!hasStoredCredentials && (!username.trim() || !password.trim()))}>
                    {busy ? "Downloading..." : "Download Now"}
                  </button>
                </div>
                {downloadResult?.results?.length ? (
                  <div className="table-wrap" style={{ marginTop: 10 }}>
                    <table className="table">
                      <thead>
                        <tr>
                          <th>Edition</th>
                          <th>File</th>
                          <th>Status</th>
                          <th>Path</th>
                        </tr>
                      </thead>
                      <tbody>
                        {downloadResult.results.map((row) => (
                          <tr key={`dl-${row.edition_id}`}>
                            <td>{row.edition_id}</td>
                            <td>{row.filename || "-"}</td>
                            <td>{row.status}</td>
                            <td>
                              <code>{row.path || row.error || "-"}</code>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                ) : null}
              </div>

              <div className="card" style={{ marginTop: 12 }}>
                <h4 style={{ marginTop: 0 }}>Auto update schedule (daily)</h4>
                <div className="inline-form">
                  <label className="field">
                    <span className="checkbox-row">
                      <input type="checkbox" checked={autoEnabled} onChange={(e) => setAutoEnabled(e.target.checked)} />
                      Enable regular updates
                    </span>
                  </label>
                  <label className="field">
                    <span>Run hour (0-23)</span>
                    <input
                      type="number"
                      min={0}
                      max={23}
                      value={runHour}
                      onChange={(e) => setRunHour(Math.min(23, Math.max(0, Number(e.target.value || 0))))}
                      style={{ width: 120 }}
                    />
                  </label>
                  <button className="btn btn-secondary" onClick={() => void onSaveAutoUpdate()} disabled={busy || selectedEditionIDs.length === 0}>
                    Save Auto Update
                  </button>
                </div>
              </div>

              <div className="table-wrap" style={{ marginTop: 12 }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th colSpan={6}>GeoLite (free)</th>
                    </tr>
                    <tr>
                      <th>Edition</th>
                      <th>File</th>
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
                          <td>{row.filename || "-"}</td>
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
                        <td colSpan={6} className="muted-row">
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
                      <th colSpan={6}>GeoIP2 (paid)</th>
                    </tr>
                    <tr>
                      <th>Edition</th>
                      <th>File</th>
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
                          <td>{row.filename || "-"}</td>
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
                        <td colSpan={6} className="muted-row">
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
      {dialogElement}
    </>
  );
}
