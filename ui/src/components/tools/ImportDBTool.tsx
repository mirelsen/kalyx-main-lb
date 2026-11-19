import { useMemo, useState } from "react";
import { apiGet, apiPost, apiPostForm } from "../../lib/api";
import { useI18n } from "../../i18n";

type PanelRow = {
  source_id: number;
  username: string;
  role: string;
  owner_source_id?: number;
  owner_username: string;
  credits: number;
  status: string;
  line_count?: number;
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
  accounts?: PanelRow[];
  panel_sample?: PanelRow[];
  warnings?: string[];
};

type Job = {
  id: string;
  status: string;
  logs?: string[];
  error?: string;
};

function accountList(preview: Preview): PanelRow[] {
  if (Array.isArray(preview.accounts) && preview.accounts.length) return preview.accounts;
  return preview.panel_sample || [];
}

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
  const [orphanToAdmin, setOrphanToAdmin] = useState(true);
  const [panelPassword, setPanelPassword] = useState("");
  const [selected, setSelected] = useState<Record<number, boolean>>({});
  const [filter, setFilter] = useState("");
  const [logs, setLogs] = useState<string[]>([]);

  const accounts = preview ? accountList(preview) : [];
  const childrenOf = useMemo(() => {
    const map = new Map<number, PanelRow[]>();
    for (const row of accounts) {
      const owner = Number(row.owner_source_id || 0);
      if (!owner) continue;
      const list = map.get(owner) || [];
      list.push(row);
      map.set(owner, list);
    }
    return map;
  }, [accounts]);
  const bySourceId = useMemo(() => new Map(accounts.map((row) => [row.source_id, row])), [accounts]);
  const roots = useMemo(
    () =>
      accounts.filter((row) => {
        const owner = Number(row.owner_source_id || 0);
        return !owner || !bySourceId.has(owner);
      }),
    [accounts, bySourceId]
  );
  const roleLabel = (role: string) => {
    const key = `tools.importDb.roles.${String(role || "").toLowerCase()}`;
    const label = t(key);
    return label === key ? role : label;
  };

  const visibleIds = useMemo(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return null;
    const byId = new Map(accounts.map((row) => [row.source_id, row]));
    const vis = new Set<number>();
    for (const row of accounts) {
      if (!row.username.toLowerCase().includes(q) && !(row.owner_username || "").toLowerCase().includes(q)) continue;
      vis.add(row.source_id);
      let owner = Number(row.owner_source_id || 0);
      while (owner && !vis.has(owner)) {
        vis.add(owner);
        owner = Number(byId.get(owner)?.owner_source_id || 0);
      }
    }
    return vis;
  }, [accounts, filter]);

  const selectedCount = useMemo(() => Object.values(selected).filter(Boolean).length, [selected]);
  const selectedClients = useMemo(() => {
    let n = 0;
    for (const row of accounts) {
      if (selected[row.source_id]) n += Number(row.line_count || 0);
    }
    return n;
  }, [accounts, selected]);

  const descendants = (id: number): number[] => {
    const out: number[] = [];
    const walk = (parent: number) => {
      for (const child of childrenOf.get(parent) || []) {
        out.push(child.source_id);
        walk(child.source_id);
      }
    };
    walk(id);
    return out;
  };

  const setMany = (ids: number[], value: boolean) => {
    setSelected((old) => {
      const next = { ...old };
      for (const id of ids) next[id] = value;
      return next;
    });
  };

  const onUpload = async (file: File | null) => {
    if (!file) return;
    setError("");
    setPreview(null);
    setLogs([]);
    setSelected({});
    setFilter("");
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
    const panelIds = Object.entries(selected)
      .filter(([, on]) => on)
      .map(([id]) => Number(id))
      .filter((id) => id > 0);
    if (!panelIds.length) {
      setError(t("tools.importDb.errors.noneSelected"));
      return;
    }
    setError("");
    try {
      setBusy(true);
      const resp = await apiPost<{ job_id?: string }>("/api/admin/tools/import-db/apply", {
        file: fileName,
        import_panel: importPanel,
        import_lines: importLines,
        skip_expired: skipExpired,
        skip_disabled: skipDisabled,
        panel_password: panelPassword,
        panel_ids: panelIds,
        orphan_to_admin: orphanToAdmin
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

  const renderRow = (row: PanelRow, depth: number): JSX.Element[] => {
    if (visibleIds && !visibleIds.has(row.source_id)) {
      return [];
    }
    const kids = childrenOf.get(row.source_id) || [];
    const branchIds = [row.source_id, ...descendants(row.source_id)];
    const rows: JSX.Element[] = [
      <tr key={`p-${row.source_id}`}>
        <td>
          <span className="checkbox-row" style={{ padding: "4px 8px" }}>
            <input
              type="checkbox"
              checked={Boolean(selected[row.source_id])}
              onChange={(e) => setMany([row.source_id], e.target.checked)}
              disabled={busy}
            />
          </span>
        </td>
        <td style={{ paddingLeft: 8 + depth * 22 }}>
          {row.username}
          {kids.length ? (
            <button
              className="btn btn-secondary"
              type="button"
              style={{ marginLeft: 8, padding: "2px 8px", fontSize: 12 }}
              onClick={() => setMany(branchIds, true)}
              disabled={busy}
            >
              {t("tools.importDb.actions.branch")}
            </button>
          ) : null}
        </td>
        <td>{roleLabel(row.role)}</td>
        <td>{row.role === "ADMIN" ? "—" : row.owner_username || t("tools.importDb.labels.adminOwner")}</td>
        <td>{row.credits}</td>
        <td>{Number(row.line_count || 0)}</td>
        <td>{row.status}</td>
      </tr>
    ];
    for (const child of kids) {
      rows.push(...renderRow(child, depth + 1));
    }
    return rows;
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
            <label className="field" style={{ minWidth: 320 }}>
              <span className="checkbox-row">
                <input type="checkbox" checked={orphanToAdmin} onChange={(e) => setOrphanToAdmin(e.target.checked)} disabled={busy} />
                {t("tools.importDb.fields.orphanToAdmin")}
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
          <p className="page-note">{t("tools.importDb.selectHint")}</p>

          <div className="inline-form" style={{ marginTop: 8 }}>
            <label className="field" style={{ minWidth: 240 }}>
              <span>{t("tools.importDb.fields.filter")}</span>
              <input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={t("tools.importDb.placeholders.filter")} disabled={busy} />
            </label>
            <button
              className="btn btn-secondary"
              type="button"
              onClick={() => setMany(accounts.filter((r) => r.role === "RESELLER").map((r) => r.source_id), true)}
              disabled={busy}
            >
              {t("tools.importDb.actions.selectResellers")}
            </button>
            <button className="btn btn-secondary" type="button" onClick={() => setMany(accounts.map((r) => r.source_id), true)} disabled={busy}>
              {t("tools.importDb.actions.selectAll")}
            </button>
            <button className="btn btn-secondary" type="button" onClick={() => setSelected({})} disabled={busy}>
              {t("tools.importDb.actions.selectNone")}
            </button>
            <span className="page-note">{t("tools.importDb.labels.selected", { accounts: selectedCount, lines: selectedClients })}</span>
          </div>

          <h4 style={{ marginTop: 16 }}>{t("tools.importDb.sections.tree")}</h4>
          <div className="table-wrap" style={{ maxHeight: 420, overflow: "auto" }}>
            <table className="table">
              <thead>
                <tr>
                  <th></th>
                  <th>{t("tools.importDb.columns.username")}</th>
                  <th>{t("tools.importDb.columns.role")}</th>
                  <th>{t("tools.importDb.columns.owner")}</th>
                  <th>{t("tools.importDb.columns.credits")}</th>
                  <th>{t("tools.importDb.columns.clients")}</th>
                  <th>{t("tools.importDb.columns.status")}</th>
                </tr>
              </thead>
              <tbody>
                {roots.flatMap((row) => renderRow(row, 0))}
              </tbody>
            </table>
          </div>

          <div className="inline-form" style={{ marginTop: 8 }}>
            <button className="btn btn-primary" type="button" onClick={() => void onImport()} disabled={busy || selectedCount === 0 || (!importPanel && !importLines)}>
              {busy ? t("tools.importDb.actions.importing") : t("tools.importDb.actions.import")}
            </button>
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
