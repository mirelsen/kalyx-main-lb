import { useEffect, useMemo, useState } from "react";
import PageHeader from "../components/PageHeader";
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
      setError(err instanceof Error ? err.message : "Failed to load categories");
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
      setError(err instanceof Error ? err.message : "Failed to save category");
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
      setError(err instanceof Error ? err.message : "Failed to delete category");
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
      setError(err instanceof Error ? err.message : "Failed to save category order");
    } finally {
      setLoading(false);
    }
  };

  return (
    <>
      <PageHeader title="Categories" />
      {error ? <p className="error-text">{error}</p> : null}

      {canEdit ? (
        <section className="card">
          <h3 style={{ marginTop: 0 }}>{editingId ? "Edit category" : "Create category"}</h3>
          <div className="inline-form">
            <label className="field">
              <span>Name</span>
              <input value={draft.name} onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value }))} />
            </label>
            <label className="field">
              <span>URL Name</span>
              <input value={draft.url_name} onChange={(e) => setDraft((d) => ({ ...d, url_name: e.target.value }))} placeholder="romania-sports" />
            </label>
          </div>
          <div className="inline-form">
            <label className="field">
              <span>Type</span>
              <select value={draft.type} onChange={(e) => setDraft((d) => ({ ...d, type: e.target.value as CategoryType }))}>
                <option value="live">LIVE</option>
                <option value="vod">VOD</option>
                <option value="series">SERIES</option>
                <option value="radio">RADIO</option>
              </select>
            </label>
            <label className="field">
              <span>Parent category</span>
              <select
                value={draft.parent_id === "" ? "" : String(draft.parent_id)}
                onChange={(e) =>
                  setDraft((d) => ({
                    ...d,
                    parent_id: e.target.value ? Number(e.target.value) : ""
                  }))
                }
              >
                <option value="">(no parent)</option>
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
              <span>Sort order</span>
              <input
                type="number"
                value={draft.sort_order}
                onChange={(e) => setDraft((d) => ({ ...d, sort_order: Number(e.target.value) || 0 }))}
              />
            </label>
            <label className="field">
              <span>Status</span>
              <select value={draft.status} onChange={(e) => setDraft((d) => ({ ...d, status: e.target.value as CategoryStatus }))}>
                <option value="active">Active</option>
                <option value="disabled">Disabled</option>
              </select>
            </label>
          </div>
          <div className="actions">
            <button className="btn btn-primary" type="button" onClick={() => void saveDraft()} disabled={loading}>
              {editingId ? "Save changes" : "Create category"}
            </button>
            <button className="btn btn-secondary" type="button" onClick={resetDraft} disabled={loading}>
              Reset
            </button>
          </div>
        </section>
      ) : null}

      <section className="card">
        <div className="actions" style={{ marginBottom: 10 }}>
          {canEdit ? (
            <button className="btn btn-secondary" type="button" onClick={() => void saveOrder()} disabled={loading}>
              Save drag & drop order
            </button>
          ) : null}
          <button className="btn btn-secondary" type="button" onClick={() => void load()} disabled={loading}>
            Refresh
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Drag</th>
                <th>Name</th>
                <th>Type</th>
                <th>Parent</th>
                <th>Status</th>
                <th>Sort</th>
                <th>Actions</th>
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
                            Edit
                          </button>
                          <button className="btn btn-danger" type="button" onClick={() => void onDelete(item.id)} disabled={loading}>
                            Delete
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
                    No categories configured.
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
