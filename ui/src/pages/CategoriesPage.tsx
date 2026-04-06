import { useEffect, useMemo, useState } from "react";
import PageHeader from "../components/PageHeader";
import { useI18n } from "../i18n";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole } from "../lib/auth";

type CategoryType = "live" | "vod" | "series" | "radio";
type CategoryStatus = "active" | "disabled";

type Category = {
  id: number;
  name: string;
  url_name: string;
  type: CategoryType;
  parent_id?: number | null;
  sort_order: number;
  status: CategoryStatus;
  created_at: string;
  updated_at: string;
};

type CategoryDraft = {
  name: string;
  url_name: string;
  type: CategoryType;
  parent_id: number | "";
  sort_order: number;
  status: CategoryStatus;
};

const emptyDraft: CategoryDraft = {
  name: "",
  url_name: "",
  type: "live",
  parent_id: "",
  sort_order: 0,
  status: "active"
};

export default function CategoriesPage() {
  const { t } = useI18n();
  const role = getRole();
  const canEdit = role === "ADMIN";
  const [items, setItems] = useState<Category[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [editingId, setEditingId] = useState<number | null>(null);
  const [draft, setDraft] = useState<CategoryDraft>(emptyDraft);
  const [draggingID, setDraggingID] = useState<number | null>(null);

  const load = async () => {
    try {
      setLoading(true);
      setError("");
      const resp = await apiGet<{ items: Category[] }>("/api/categories?include_disabled=1");
      setItems(Array.isArray(resp.items) ? resp.items : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("categories.errors.load"));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const parentCandidates = useMemo(
    () => items.filter((x) => (editingId ? x.id !== editingId : true)),
    [items, editingId]
  );

  const resetDraft = () => {
    setDraft(emptyDraft);
    setEditingId(null);
  };

  const saveDraft = async () => {
    if (!canEdit) return;
    try {
      setLoading(true);
      setError("");
      const payload = {
        ...draft,
        parent_id: draft.parent_id === "" ? null : draft.parent_id
      };
      if (editingId) {
        await apiPatch(`/api/categories/${editingId}`, payload);
      } else {
        await apiPost("/api/categories", payload);
      }
      resetDraft();
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("categories.errors.save"));
    } finally {
      setLoading(false);
    }
  };

  const onEdit = (item: Category) => {
    setEditingId(item.id);
    setDraft({
      name: item.name,
      url_name: item.url_name,
      type: item.type,
      parent_id: item.parent_id ?? "",
      sort_order: item.sort_order,
      status: item.status
    });
  };

  const onDelete = async (id: number) => {
    if (!canEdit) return;
    try {
      setLoading(true);
      setError("");
      await apiDelete(`/api/categories/${id}`);
      if (editingId === id) resetDraft();
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("categories.errors.delete"));
    } finally {
      setLoading(false);
    }
  };

  const moveItem = (targetID: number) => {
    if (!canEdit || draggingID === null || draggingID === targetID) return;
    setItems((prev) => {
      const copy = [...prev];
      const from = copy.findIndex((x) => x.id === draggingID);
      const to = copy.findIndex((x) => x.id === targetID);
      if (from < 0 || to < 0) return prev;
      const [moved] = copy.splice(from, 1);
      copy.splice(to, 0, moved);
      return copy;
    });
  };

  const saveOrder = async () => {
    if (!canEdit) return;
    try {
      setLoading(true);
      setError("");
      await apiPost("/api/categories/reorder", { ids: items.map((x) => x.id) });
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("categories.errors.saveOrder"));
    } finally {
      setLoading(false);
    }
  };

  return (
    <>
      <PageHeader title={t("categories.title")} />
      {error ? <p className="error-text">{error}</p> : null}

      {canEdit ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{editingId ? t("categories.editor.edit") : t("categories.editor.create")}</h3>
          <div className="inline-form">
            <label className="field">
              <span>{t("categories.fields.name")}</span>
              <input value={draft.name} onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value }))} />
            </label>
            <label className="field">
              <span>{t("categories.fields.urlName")}</span>
              <input value={draft.url_name} onChange={(e) => setDraft((d) => ({ ...d, url_name: e.target.value }))} placeholder={t("categories.placeholders.urlName")} />
            </label>
          </div>
          <div className="inline-form">
            <label className="field">
              <span>{t("categories.fields.type")}</span>
              <select value={draft.type} onChange={(e) => setDraft((d) => ({ ...d, type: e.target.value as CategoryType }))}>
                <option value="live">LIVE</option>
                <option value="vod">VOD</option>
                <option value="series">SERIES</option>
                <option value="radio">RADIO</option>
              </select>
            </label>
            <label className="field">
              <span>{t("categories.fields.parentCategory")}</span>
              <select
                value={draft.parent_id === "" ? "" : String(draft.parent_id)}
                onChange={(e) =>
                  setDraft((d) => ({
                    ...d,
                    parent_id: e.target.value ? Number(e.target.value) : ""
                  }))
                }
              >
                <option value="">{t("categories.options.noParent")}</option>
                {parentCandidates.map((item) => (
                  <option key={item.id} value={item.id}>
                    {`${item.name} [${item.type}]`}
                  </option>
                ))}
              </select>
            </label>
          </div>
          <div className="inline-form">
            <label className="field">
              <span>{t("categories.fields.sortOrder")}</span>
              <input
                type="number"
                value={draft.sort_order}
                onChange={(e) => setDraft((d) => ({ ...d, sort_order: Number(e.target.value) || 0 }))}
              />
            </label>
            <label className="field">
              <span>{t("categories.fields.status")}</span>
              <select value={draft.status} onChange={(e) => setDraft((d) => ({ ...d, status: e.target.value as CategoryStatus }))}>
                <option value="active">{t("common.active")}</option>
                <option value="disabled">{t("common.disabled")}</option>
              </select>
            </label>
          </div>
          <div className="actions">
            <button className="btn btn-primary" type="button" onClick={() => void saveDraft()} disabled={loading}>
              {editingId ? t("categories.actions.saveChanges") : t("categories.actions.create")}
            </button>
            <button className="btn btn-secondary" type="button" onClick={resetDraft} disabled={loading}>
              {t("common.reset")}
            </button>
          </div>
        </section>
      ) : null}

      <section className="card">
        <div className="actions" style={{ marginBottom: 10 }}>
          {canEdit ? (
            <button className="btn btn-secondary" type="button" onClick={() => void saveOrder()} disabled={loading}>
              {t("categories.actions.saveDragDropOrder")}
            </button>
          ) : null}
          <button className="btn btn-secondary" type="button" onClick={() => void load()} disabled={loading}>
            {t("common.refresh")}
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{t("categories.columns.drag")}</th>
                <th>{t("categories.columns.name")}</th>
                <th>{t("categories.columns.type")}</th>
                <th>{t("categories.columns.parent")}</th>
                <th>{t("categories.columns.status")}</th>
                <th>{t("categories.columns.sort")}</th>
                <th>{t("categories.columns.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {items.length ? (
                items.map((item) => (
                  <tr
                    key={item.id}
                    draggable={canEdit}
                    onDragStart={() => setDraggingID(item.id)}
                    onDragOver={(e) => {
                      if (canEdit) e.preventDefault();
                    }}
                    onDrop={() => moveItem(item.id)}
                  >
                    <td>{canEdit ? "↕" : "-"}</td>
                    <td>{item.name}</td>
                    <td>{item.type.toUpperCase()}</td>
                    <td>{item.parent_id ?? "-"}</td>
                    <td>{item.status}</td>
                    <td>{item.sort_order}</td>
                    <td>
                      {canEdit ? (
                        <div className="actions">
                          <button className="btn btn-secondary" type="button" onClick={() => onEdit(item)} disabled={loading}>
                            {t("common.edit")}
                          </button>
                          <button className="btn btn-danger" type="button" onClick={() => void onDelete(item.id)} disabled={loading}>
                            {t("common.delete")}
                          </button>
                        </div>
                      ) : (
                        "-"
                      )}
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={7} className="muted-row">
                    {t("categories.empty.noItems")}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}
