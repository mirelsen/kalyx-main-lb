import { useState } from "react";
import { apiGet, apiPost, apiPostForm } from "../../lib/api";
import { useI18n } from "../../i18n";

type PanelRow = {
  source_id: number;
  username: string;
  role: string;
  owner_username: string;
  credits: number;
  status: string;
};

type LineRow = {
  source_id: number;
  username: string;
  password: string;
  owner_username: string;
  expires_at?: string;
  max_connections: number;
  status: string;
  trial: boolean;
};

type Preview = {
  format: string;
  file: string;
  panel_total: number;
  resellers: number;
  subresellers: number;
  admins_skipped: number;
  lines_total: number;
  lines_expired: number;
  lines_disabled: number;
  panel_sample: PanelRow[];
  line_sample: LineRow[];
  warnings?: string[];
};

type Job = {
  id: string;
  status: string;
  logs?: string[];
  error?: string;
};

export default function ImportDBTool() {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [fileName, setFileName] = useState("");
  const [preview, setPreview] = useState<Preview | null>(null);
  const [importPanel, setImportPanel] = useState(true);
  const [importLines, setImportLines] = useState(true);
  const [skipExpired, setSkipExpired] = useState(false);
  const [skipDisabled, setSkipDisabled] = useState(false);
  const [panelPassword, setPanelPassword] = useState("");
  const [logs, setLogs] = useState<string[]>([]);

  const onUpload = async (file: File | null) => {
    if (!file) return;
    setError("");
    setPreview(null);
    setLogs([]);
    try {
      setBusy(true);
      const form = new FormData();
      form.append("dump", file);
      const resp = await apiPostForm<{ file: string }>("/api/admin/tools/import-db/upload", form);
      const stored = String(resp.file || "");
      setFileName(stored);
      const next = await apiPost<Preview>("/api/admin/tools/import-db/preview", { file: stored });
      setPreview(next);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.importDb.errors.upload"));
    } finally {
      setBusy(false);
    }
  };

  const pollJob = async (jobID: string) => {
    let mirrored = 0;
    while (true) {
      const job = await apiGet<Job>(`/api/admin/tools/import-db/jobs/${encodeURIComponent(jobID)}`);
      const lines = Array.isArray(job.logs) ? job.logs : [];
      if (lines.length > mirrored) {
        setLogs(lines);
        mirrored = lines.length;
      }
      if (job.status === "success" || job.status === "failed") {
        if (job.status === "failed") {
          setError(job.error || t("tools.importDb.errors.import"));
        }
        return;
      }
      await new Promise((resolve) => window.setTimeout(resolve, 1500));
    }
  };

  const onImport = async () => {
    if (!fileName) return;
    setError("");
    try {
      setBusy(true);
      const resp = await apiPost<{ job_id?: string }>("/api/admin/tools/import-db/apply", {
        file: fileName,
        import_panel: importPanel,
        import_lines: importLines,
        skip_expired: skipExpired,
        skip_disabled: skipDisabled,
        panel_password: panelPassword
      });
      if (!resp.job_id) {
        setError(t("tools.importDb.errors.import"));
        return;
      }
      await pollJob(resp.job_id);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.importDb.errors.import"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="card">
      <h3 style={{ marginTop: 0 }}>{t("tools.importDb.title")}</h3>
      <p className="page-note">{t("tools.importDb.description")}</p>
      {error ? <p className="error-text">{error}</p> : null}
      {busy ? <p className="page-note">{t("tools.importDb.actions.importing")}</p> : null}

      <div className="inline-form">
        <label className="field" style={{ minWidth: 360 }}>
          <span>{t("tools.importDb.fields.dump")}</span>
          <input
            type="file"
            accept=".sql,.gz,.sql.gz,application/sql,application/gzip"
            onChange={(e) => void onUpload(e.target.files?.[0] ?? null)}
            disabled={busy}
          />
        </label>
      </div>
      {fileName ? <p className="page-note">{t("tools.importDb.labels.storedFile", { value: fileName })}</p> : null}

      {preview ? (
        <>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <span className="role-badge">{preview.format}</span>
            <span className="page-note">
              {t("tools.importDb.labels.counts", {
                resellers: preview.resellers,
                subs: preview.subresellers,
                lines: preview.lines_total,
                admins: preview.admins_skipped,
                expired: preview.lines_expired,
                disabled: preview.lines_disabled
              })}
            </span>
          </div>
          {(preview.warnings || []).map((w) => (
            <p key={w} className="page-note">
              {w}
            </p>
          ))}

          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 280 }}>
              <span className="checkbox-row">
                <input type="checkbox" checked={importPanel} onChange={(e) => setImportPanel(e.target.checked)} disabled={busy} />
                {t("tools.importDb.fields.importPanel")}
              </span>
            </label>
            <label className="field" style={{ minWidth: 280 }}>
              <span className="checkbox-row">
                <input type="checkbox" checked={importLines} onChange={(e) => setImportLines(e.target.checked)} disabled={busy} />
                {t("tools.importDb.fields.importLines")}
              </span>
            </label>
            <label className="field" style={{ minWidth: 280 }}>
              <span className="checkbox-row">
                <input type="checkbox" checked={skipExpired} onChange={(e) => setSkipExpired(e.target.checked)} disabled={busy} />
                {t("tools.importDb.fields.skipExpired")}
              </span>
            </label>
            <label className="field" style={{ minWidth: 280 }}>
              <span className="checkbox-row">
                <input type="checkbox" checked={skipDisabled} onChange={(e) => setSkipDisabled(e.target.checked)} disabled={busy} />
                {t("tools.importDb.fields.skipDisabled")}
              </span>
            </label>
            <label className="field" style={{ minWidth: 280 }}>
              <span>{t("tools.importDb.fields.panelPassword")}</span>
              <input
                type="password"
                value={panelPassword}
                onChange={(e) => setPanelPassword(e.target.value)}
                placeholder={t("tools.importDb.placeholders.panelPassword")}
                autoComplete="new-password"
                disabled={busy}
              />
            </label>
          </div>
          <p className="page-note">{t("tools.importDb.passwordHint")}</p>
          <div className="inline-form" style={{ marginTop: 8 }}>
            <button className="btn btn-primary" type="button" onClick={() => void onImport()} disabled={busy || (!importPanel && !importLines)}>
              {busy ? t("tools.importDb.actions.importing") : t("tools.importDb.actions.import")}
            </button>
          </div>

          <h4 style={{ marginTop: 16 }}>{t("tools.importDb.sections.panel")}</h4>
          <div className="table-wrap" style={{ maxHeight: 280, overflow: "auto" }}>
            <table className="table">
              <thead>
                <tr>
                  <th>{t("tools.importDb.columns.username")}</th>
                  <th>{t("tools.importDb.columns.role")}</th>
                  <th>{t("tools.importDb.columns.owner")}</th>
                  <th>{t("tools.importDb.columns.credits")}</th>
                  <th>{t("tools.importDb.columns.status")}</th>
                </tr>
              </thead>
              <tbody>
                {(preview.panel_sample || []).map((row) => (
                  <tr key={`p-${row.source_id}-${row.username}`}>
                    <td>{row.username}</td>
                    <td>{row.role}</td>
                    <td>{row.owner_username || "-"}</td>
                    <td>{row.credits}</td>
                    <td>{row.status}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <h4 style={{ marginTop: 16 }}>{t("tools.importDb.sections.lines")}</h4>
          <div className="table-wrap" style={{ maxHeight: 280, overflow: "auto" }}>
            <table className="table">
              <thead>
                <tr>
                  <th>{t("tools.importDb.columns.username")}</th>
                  <th>{t("tools.importDb.columns.password")}</th>
                  <th>{t("tools.importDb.columns.owner")}</th>
                  <th>{t("tools.importDb.columns.expires")}</th>
                  <th>{t("tools.importDb.columns.maxConn")}</th>
                  <th>{t("tools.importDb.columns.status")}</th>
                </tr>
              </thead>
              <tbody>
                {(preview.line_sample || []).map((row) => (
                  <tr key={`l-${row.source_id}-${row.username}`}>
                    <td>{row.username}</td>
                    <td><code>{row.password}</code></td>
                    <td>{row.owner_username || "-"}</td>
                    <td>{row.expires_at || "-"}</td>
                    <td>{row.max_connections}</td>
                    <td>{row.status}{row.trial ? " / trial" : ""}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      ) : null}

      {logs.length ? (
        <>
          <h4 style={{ marginTop: 16 }}>{t("tools.importDb.sections.console")}</h4>
          <textarea className="log-view" value={logs.join("\n")} readOnly />
        </>
      ) : null}
    </section>
  );
}
