import { useEffect, useMemo, useState } from "react";
import { apiGet, apiPost } from "../../lib/api";
import { useI18n } from "../../i18n";

type BouquetRef = {
  id: number;
  name: string;
  content_type: string;
  status: string;
};

type ArrangeStreamRow = {
  id: number;
  name: string;
  stream_type: string;
  bouquet_id: number;
  list_order: number;
  status: string;
};

type Props = {
  bouquets: BouquetRef[];
};

export default function ArrangeStreamsTool({ bouquets }: Props) {
  const { t } = useI18n();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [bouquetID, setBouquetID] = useState<number | "">("");
  const [search, setSearch] = useState("");
  const [rows, setRows] = useState<ArrangeStreamRow[]>([]);
  const [reorderDirty, setReorderDirty] = useState(false);
  const [moveTargetByStream, setMoveTargetByStream] = useState<Record<number, string>>({});

  const applySequentialOrder = (list: ArrangeStreamRow[]) =>
    list.map((row, idx) => ({ ...row, list_order: idx + 1 }));

  const loadBouquetStreams = async (targetBouquetID: number) => {
    try {
      setLoading(true);
      setError("");
      const resp = await apiGet<{ items: ArrangeStreamRow[] }>("/api/streams?include_disabled=1");
      const items = (Array.isArray(resp.items) ? resp.items : [])
        .filter((row) => Number(row.bouquet_id) === targetBouquetID)
        .sort((a, b) => {
          const ao = Number(a.list_order || 0);
          const bo = Number(b.list_order || 0);
          if (ao !== bo) return ao - bo;
          return Number(a.id) - Number(b.id);
        });
      setRows(applySequentialOrder(items));
      setReorderDirty(false);
      setMoveTargetByStream({});
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.arrange.errors.load"));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (!bouquetID) {
      setRows([]);
      setReorderDirty(false);
      return;
    }
    void loadBouquetStreams(bouquetID);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [bouquetID]);

  const visibleRows = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return rows;
    return rows.filter((row) => {
      const name = String(row.name || "").toLowerCase();
      const id = String(row.id || "");
      return name.includes(q) || id.includes(q);
    });
  }, [rows, search]);

  const moveStream = (streamID: number, direction: -1 | 1) => {
    setRows((prev) => {
      const fromIdx = prev.findIndex((x) => x.id === streamID);
      if (fromIdx < 0) return prev;
      const toIdx = fromIdx + direction;
      if (toIdx < 0 || toIdx >= prev.length) return prev;
      const next = [...prev];
      const tmp = next[fromIdx];
      next[fromIdx] = next[toIdx];
      next[toIdx] = tmp;
      return applySequentialOrder(next);
    });
    setReorderDirty(true);
  };

  const moveStreamToPosition = (sourceID: number, rawTarget: string) => {
    const targetPos = Number(rawTarget);
    if (!Number.isFinite(targetPos) || targetPos <= 0) {
      setError(t("tools.arrange.errors.invalidPosition"));
      return;
    }
    setError("");
    setRows((prev) => {
      const fromIdx = prev.findIndex((x) => x.id === sourceID);
      if (fromIdx < 0) return prev;
      const next = [...prev];
      const [moved] = next.splice(fromIdx, 1);
      const insertIdx = Math.min(next.length, Math.max(1, Math.floor(targetPos)) - 1);
      next.splice(insertIdx, 0, moved);
      setReorderDirty(true);
      return applySequentialOrder(next);
    });
    setMoveTargetByStream((old) => ({ ...old, [sourceID]: "" }));
  };

  const saveOrder = async () => {
    if (!bouquetID || rows.length === 0) return;
    try {
      setLoading(true);
      setError("");
      await apiPost("/api/admin/streams/reorder", {
        stream_ids: rows.map((row) => row.id)
      });
      setReorderDirty(false);
      await loadBouquetStreams(bouquetID);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.arrange.errors.saveOrder"));
    } finally {
      setLoading(false);
    }
  };

  const liveBouquets = useMemo(
    () =>
      bouquets.filter((bq) => {
        const type = String(bq.content_type || "").toLowerCase();
        return type === "live" || type === "radio" || type === "";
      }),
    [bouquets]
  );

  return (
    <section className="card">
      <h3 style={{ marginTop: 0 }}>{t("tools.arrange.title")}</h3>
      <p className="page-note">{t("tools.arrange.hint")}</p>
      {error ? <p className="error-text">{error}</p> : null}
      <div className="inline-form">
        <label className="field" style={{ minWidth: 280 }}>
          <span>{t("tools.arrange.fields.bouquet")}</span>
          <select
            value={bouquetID === "" ? "" : String(bouquetID)}
            onChange={(e) => setBouquetID(e.target.value ? Number(e.target.value) : "")}
            disabled={loading}
          >
            <option value="">{t("tools.arrange.placeholders.selectBouquet")}</option>
            {liveBouquets.map((bq) => (
              <option key={`arrange-bq-${bq.id}`} value={bq.id}>
                {bq.name}
              </option>
            ))}
          </select>
        </label>
        <label className="field" style={{ minWidth: 280 }}>
          <span>{t("tools.arrange.fields.search")}</span>
          <input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder={t("tools.arrange.placeholders.search")}
            disabled={loading || !bouquetID}
          />
        </label>
        <button
          className="btn btn-secondary"
          type="button"
          onClick={() => bouquetID && void loadBouquetStreams(bouquetID)}
          disabled={loading || !bouquetID}
        >
          {t("common.refresh")}
        </button>
        <button className="btn btn-primary" type="button" onClick={() => void saveOrder()} disabled={loading || !reorderDirty}>
          {t("tools.arrange.actions.saveOrder")}
        </button>
      </div>

      {!bouquetID ? (
        <p className="page-note">{t("tools.arrange.empty.selectBouquet")}</p>
      ) : (
        <div className="table-wrap" style={{ marginTop: 12 }}>
          <table className="table">
            <thead>
              <tr>
                <th>{t("tools.arrange.columns.position")}</th>
                <th>{t("tools.arrange.columns.streamId")}</th>
                <th>{t("tools.arrange.columns.name")}</th>
                <th>{t("tools.arrange.columns.type")}</th>
                <th>{t("tools.arrange.columns.status")}</th>
                <th>{t("tools.arrange.columns.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {visibleRows.length ? (
                visibleRows.map((item) => {
                  const fullIdx = rows.findIndex((x) => x.id === item.id);
                  return (
                    <tr key={item.id}>
                      <td>{item.list_order || fullIdx + 1}</td>
                      <td>{item.id}</td>
                      <td>{item.name}</td>
                      <td>{String(item.stream_type || "").toUpperCase()}</td>
                      <td>{item.status}</td>
                      <td>
                        <div className="actions">
                          <button
                            className="btn btn-secondary"
                            type="button"
                            onClick={() => moveStream(item.id, -1)}
                            disabled={loading || fullIdx <= 0}
                          >
                            {t("tools.arrange.actions.moveUp")}
                          </button>
                          <button
                            className="btn btn-secondary"
                            type="button"
                            onClick={() => moveStream(item.id, 1)}
                            disabled={loading || fullIdx < 0 || fullIdx >= rows.length - 1}
                          >
                            {t("tools.arrange.actions.moveDown")}
                          </button>
                          <input
                            style={{ width: 90 }}
                            type="number"
                            min={1}
                            value={moveTargetByStream[item.id] ?? ""}
                            onChange={(e) =>
                              setMoveTargetByStream((old) => ({ ...old, [item.id]: e.target.value }))
                            }
                            placeholder={t("tools.arrange.placeholders.targetPosition")}
                            disabled={loading}
                          />
                          <button
                            className="btn btn-secondary"
                            type="button"
                            onClick={() => moveStreamToPosition(item.id, moveTargetByStream[item.id] ?? "")}
                            disabled={loading || !(moveTargetByStream[item.id] ?? "").trim()}
                          >
                            {t("tools.arrange.actions.insertAtPosition")}
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })
              ) : (
                <tr>
                  <td colSpan={6}>{t("tools.arrange.empty.noStreams")}</td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      )}
      {bouquetID && reorderDirty ? <p className="page-note">{t("tools.arrange.unsaved")}</p> : null}
    </section>
  );
}
