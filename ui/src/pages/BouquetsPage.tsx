import { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import { useI18n } from "../i18n";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";

type ContentType = "live" | "vod" | "series" | "radio";
type EntityStatus = "active" | "disabled";

type Bouquet = {
  id: number;
  name: string;
  url_name: string;
  content_type: ContentType;
  list_order?: number;
  description: string;
  status: EntityStatus;
};

type BouquetItem = {
  content_type: ContentType;
  content_id: number;
};

type StreamRef = {
  bouquet_id: number;
};

export default function BouquetsPage() {
  const { t } = useI18n();
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const [searchParams] = useSearchParams();
  const requestedFilterType = useMemo<"all" | ContentType>(() => {
    const raw = String(searchParams.get("content_type") || "").toLowerCase();
    if (raw === "radio" || raw === "vod" || raw === "series" || raw === "live") {
      return raw;
    }
    return "all";
  }, [searchParams]);
  const requestedEditorType = useMemo<ContentType>(() => {
    return requestedFilterType === "all" ? "live" : requestedFilterType;
  }, [requestedFilterType]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [bouquets, setBouquets] = useState<Bouquet[]>([]);
  const [typeFilter, setTypeFilter] = useState<"all" | ContentType>(requestedFilterType);
  const [reorderDirty, setReorderDirty] = useState(false);
  const [moveTargetByBouquet, setMoveTargetByBouquet] = useState<Record<number, string>>({});
  const [streamCountByBouquet, setStreamCountByBouquet] = useState<Record<number, number>>({});
  const [selectedBouquetID, setSelectedBouquetID] = useState<number | null>(null);

  const [name, setName] = useState("");
  const [urlName, setURLName] = useState("");
  const [contentType, setContentType] = useState<ContentType>(requestedEditorType);
  const [description, setDescription] = useState("");
  const [status, setStatus] = useState<EntityStatus>("active");
  const [items, setItems] = useState<BouquetItem[]>([]);

  const selectedBouquet = useMemo(
    () => bouquets.find((x) => x.id === selectedBouquetID) ?? null,
    [bouquets, selectedBouquetID]
  );

  const load = async () => {
    try {
      setLoading(true);
      setError("");
      const [bouquetResp, streamResp] = await Promise.all([
        apiGet<{ items: Bouquet[] }>("/api/bouquets?include_disabled=1"),
        apiGet<{ items: StreamRef[] }>("/api/streams?include_disabled=1")
      ]);
      setBouquets(Array.isArray(bouquetResp.items) ? bouquetResp.items : []);
      setMoveTargetByBouquet({});
      setReorderDirty(false);
      const counts: Record<number, number> = {};
      for (const row of Array.isArray(streamResp.items) ? streamResp.items : []) {
        const bid = Number(row.bouquet_id || 0);
        if (!Number.isFinite(bid) || bid <= 0) continue;
        counts[bid] = (counts[bid] || 0) + 1;
      }
      setStreamCountByBouquet(counts);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("bouquets.errors.load"));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const loadBouquetDetails = async (bouquetID: number) => {
    try {
      setLoading(true);
      setError("");
      const resp = await apiGet<{ bouquet: Bouquet; items: BouquetItem[] }>(`/api/bouquets/${bouquetID}`);
      const bq = resp.bouquet;
      setSelectedBouquetID(bq.id);
      setName(bq.name);
      setURLName(bq.url_name);
      setContentType(bq.content_type);
      setDescription(bq.description || "");
      setStatus(bq.status);
      setItems(Array.isArray(resp.items) ? resp.items : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("bouquets.errors.loadDetails"));
    } finally {
      setLoading(false);
    }
  };

  const resetEditor = () => {
    setSelectedBouquetID(null);
    setName("");
    setURLName("");
    setContentType(requestedEditorType);
    setDescription("");
    setStatus("active");
    setItems([]);
  };

  useEffect(() => {
    if (!selectedBouquetID) {
      setContentType(requestedEditorType);
    }
  }, [requestedEditorType, selectedBouquetID]);

  useEffect(() => {
    setTypeFilter(requestedFilterType);
  }, [requestedFilterType]);

  const visibleBouquets = useMemo(() => {
    if (typeFilter === "all") return bouquets;
    return bouquets.filter((item) => item.content_type === typeFilter);
  }, [bouquets, typeFilter]);

  const moveBouquet = (bouquetID: number, direction: -1 | 1) => {
    setBouquets((prev) => {
      const fromIdx = prev.findIndex((x) => x.id === bouquetID);
      if (fromIdx < 0) return prev;
      let toIdx = fromIdx + direction;
      while (toIdx >= 0 && toIdx < prev.length && typeFilter !== "all" && prev[toIdx].content_type !== typeFilter) {
        toIdx += direction;
      }
      if (toIdx < 0 || toIdx >= prev.length || toIdx === fromIdx) return prev;
      const next = [...prev];
      const tmp = next[fromIdx];
      next[fromIdx] = next[toIdx];
      next[toIdx] = tmp;
      return next;
    });
    setReorderDirty(true);
  };

  const saveBouquetOrder = async () => {
    try {
      setLoading(true);
      setError("");
      await apiPost("/api/admin/bouquets/reorder", { bouquet_ids: bouquets.map((b) => b.id) });
      setReorderDirty(false);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("bouquets.errors.saveOrder"));
    } finally {
      setLoading(false);
    }
  };

  const moveBouquetToTargetID = (sourceID: number, rawTarget: string) => {
    const targetID = Number(rawTarget);
    if (!Number.isFinite(targetID) || targetID <= 0) {
      setError(t("bouquets.errors.invalidTargetId"));
      return;
    }
    setError("");
    setBouquets((prev) => {
      const fromIdx = prev.findIndex((x) => x.id === sourceID);
      if (fromIdx < 0) {
        return prev;
      }
      if (targetID === sourceID) return prev;
      const toIdx = prev.findIndex((x) => x.id === targetID);
      const next = [...prev];
      if (toIdx >= 0) {
        // Existing target id -> swap positions.
        const tmp = next[fromIdx];
        next[fromIdx] = next[toIdx];
        next[toIdx] = tmp;
      } else {
        // Missing target id -> insert at position where that id would be.
        const [moved] = next.splice(fromIdx, 1);
        let insertIdx = next.findIndex((x) => x.id >= targetID);
        if (insertIdx < 0) insertIdx = next.length;
        next.splice(insertIdx, 0, moved);
      }
      setReorderDirty(true);
      return next;
    });
    setMoveTargetByBouquet((old) => ({ ...old, [sourceID]: "" }));
  };

  const saveBouquet = async () => {
    try {
      setLoading(true);
      setError("");
      const payload = {
        name,
        url_name: urlName,
        content_type: contentType,
        description,
        status
      };
      let bouquetID = selectedBouquetID;
      if (bouquetID) {
        await apiPatch(`/api/bouquets/${bouquetID}`, payload);
      } else {
        const created = await apiPost<{ bouquet: Bouquet }>("/api/bouquets", payload);
        bouquetID = created.bouquet.id;
      }
      if (bouquetID) {
        await apiPost(`/api/bouquets/${bouquetID}/items`, { items });
      }
      await load();
      if (bouquetID) await loadBouquetDetails(bouquetID);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("bouquets.errors.save"));
    } finally {
      setLoading(false);
    }
  };

  const deleteBouquet = async (id: number) => {
    const target = bouquets.find((item) => item.id === id);
    const label = target?.name ? `"${target.name}"` : `#${id}`;
    const linkedCount = Number(streamCountByBouquet[id] || 0);
    if (linkedCount > 0) {
      const bucketType = String(target?.content_type || "live").toLowerCase();
      const resourceLabel =
        bucketType === "vod" ? "filme" : bucketType === "series" ? "seriale" : bucketType === "radio" ? "posturi radio" : "streamuri";
      const warningText = t("bouquets.confirm.nonEmptyWarning", { label, count: linkedCount, resource: resourceLabel });
      if (!(await showConfirmDialog(warningText, t("bouquets.confirm.nonEmptyTitle")))) return;
    } else {
      if (!(await showConfirmDialog(t("bouquets.confirm.delete", { label })))) return;
    }
    try {
      setLoading(true);
      setError("");
      await apiDelete(`/api/bouquets/${id}`);
      if (selectedBouquetID === id) resetEditor();
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("bouquets.errors.delete"));
    } finally {
      setLoading(false);
    }
  };

  const toggleBouquetStatus = async (item: Bouquet) => {
    const nextStatus: EntityStatus = item.status === "active" ? "disabled" : "active";
    const actionLabel = nextStatus === "disabled" ? t("common.disable") : t("common.enable");
    if (!(await showConfirmDialog(t("bouquets.confirm.toggleStatus", { action: actionLabel, name: item.name })))) return;
    try {
      setLoading(true);
      setError("");
      await apiPatch(`/api/bouquets/${item.id}`, { status: nextStatus });
      await load();
      if (selectedBouquetID === item.id) {
        await loadBouquetDetails(item.id);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("bouquets.errors.updateStatus"));
    } finally {
      setLoading(false);
    }
  };

  return (
    <>
      <PageHeader title={t("bouquets.title")} />
      {error ? <p className="error-text">{error}</p> : null}

      <section className="card">
        <div className="actions" style={{ marginBottom: 10 }}>
          <label className="field" style={{ marginBottom: 0 }}>
            <span>{t("bouquets.filters.type")}</span>
            <select value={typeFilter} onChange={(e) => setTypeFilter(e.target.value as "all" | ContentType)} disabled={loading}>
              <option value="all">{t("bouquets.filters.allTypes")}</option>
              <option value="live">LIVE</option>
              <option value="vod">VOD</option>
              <option value="series">SERIES</option>
              <option value="radio">RADIO</option>
            </select>
          </label>
          <button className="btn btn-secondary" type="button" onClick={() => void load()} disabled={loading}>
            {t("common.refresh")}
          </button>
          <button className="btn btn-secondary" type="button" onClick={resetEditor} disabled={loading}>
            {t("bouquets.actions.newBouquet")}
          </button>
          <button className="btn btn-primary" type="button" onClick={() => void saveBouquetOrder()} disabled={loading || !reorderDirty}>
            {t("bouquets.actions.saveOrder")}
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{t("bouquets.columns.id")}</th>
                <th>{t("bouquets.columns.name")}</th>
                <th>{t("bouquets.columns.type")}</th>
                <th>{t("bouquets.columns.status")}</th>
                <th>{t("bouquets.columns.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {visibleBouquets.length ? (
                visibleBouquets.map((item, idx) => (
                  <tr key={item.id}>
                    <td>{item.id}</td>
                    <td>{item.name}</td>
                    <td>{item.content_type.toUpperCase()}</td>
                    <td>{item.status}</td>
                    <td>
                      <div className="actions">
                        <button className="btn btn-secondary" type="button" onClick={() => moveBouquet(item.id, -1)} disabled={loading || idx === 0}>
                          {t("bouquets.actions.moveUp")}
                        </button>
                        <button className="btn btn-secondary" type="button" onClick={() => moveBouquet(item.id, 1)} disabled={loading || idx === visibleBouquets.length - 1}>
                          {t("bouquets.actions.moveDown")}
                        </button>
                        <input
                          style={{ width: 90 }}
                          type="number"
                          min={1}
                          value={moveTargetByBouquet[item.id] ?? ""}
                          onChange={(e) => setMoveTargetByBouquet((old) => ({ ...old, [item.id]: e.target.value }))}
                          placeholder={t("bouquets.placeholders.targetId")}
                          disabled={loading}
                        />
                        <button
                          className="btn btn-secondary"
                          type="button"
                          onClick={() => moveBouquetToTargetID(item.id, moveTargetByBouquet[item.id] ?? "")}
                          disabled={loading || !(moveTargetByBouquet[item.id] ?? "").trim()}
                        >
                          {t("bouquets.actions.swapWithId")}
                        </button>
                        <button className="btn btn-secondary" type="button" onClick={() => void loadBouquetDetails(item.id)} disabled={loading}>
                          {t("common.open")}
                        </button>
                        <button className="btn btn-secondary" type="button" onClick={() => void toggleBouquetStatus(item)} disabled={loading}>
                          {item.status === "active" ? t("common.disable") : t("common.enable")}
                        </button>
                        <button className="btn btn-danger" type="button" onClick={() => void deleteBouquet(item.id)} disabled={loading}>
                          {t("common.delete")}
                        </button>
                      </div>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={4} className="muted-row">
                    {t("bouquets.empty.noItems")}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>

      <section className="card">
        <h3 style={{ marginTop: 0 }}>{selectedBouquet ? t("bouquets.editor.edit", { id: selectedBouquet.id }) : t("bouquets.editor.create")}</h3>
        <div className="inline-form">
          <label className="field">
            <span>{t("bouquets.fields.name")}</span>
            <input value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          <label className="field">
            <span>{t("bouquets.fields.urlName")}</span>
            <input value={urlName} onChange={(e) => setURLName(e.target.value)} placeholder={t("bouquets.placeholders.urlName")} />
          </label>
          <label className="field">
            <span>{t("bouquets.fields.categoryFixedType")}</span>
            <select value={contentType} onChange={(e) => setContentType(e.target.value as ContentType)}>
              <option value="live">LIVE</option>
              <option value="vod">VOD</option>
              <option value="series">SERIES</option>
              <option value="radio">RADIO</option>
            </select>
          </label>
        </div>
        <div className="inline-form">
          <label className="field">
            <span>{t("bouquets.fields.description")}</span>
            <input value={description} onChange={(e) => setDescription(e.target.value)} />
          </label>
          <label className="field">
            <span>{t("bouquets.fields.status")}</span>
            <select value={status} onChange={(e) => setStatus(e.target.value as EntityStatus)}>
              <option value="active">{t("common.active")}</option>
              <option value="disabled">{t("common.disabled")}</option>
            </select>
          </label>
        </div>
        <div className="actions">
          <button className="btn btn-primary" type="button" onClick={() => void saveBouquet()} disabled={loading}>
            {t("bouquets.actions.save")}
          </button>
        </div>
      </section>

      {dialogElement}
    </>
  );
}
