import { useEffect, useMemo, useState } from "react";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole } from "../lib/auth";

type ContentType = "live" | "vod" | "series" | "radio";
type EntityStatus = "active" | "disabled";

type Category = {
  id: number;
  name: string;
  type: ContentType;
};

type Bouquet = {
  id: number;
  name: string;
  slug: string;
  description: string;
  status: EntityStatus;
  owner_type: "system" | "reseller";
  owner_id?: number | null;
};

type BouquetItem = {
  content_type: ContentType;
  content_id: number;
};

type Line = {
  id: number;
  username: string;
  owner_reseller_id: number;
};

const emptyItem: BouquetItem = { content_type: "live", content_id: 0 };

export default function BouquetsPage() {
  const role = getRole();
  const isAdmin = role === "ADMIN";
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [bouquets, setBouquets] = useState<Bouquet[]>([]);
  const [categories, setCategories] = useState<Category[]>([]);
  const [lines, setLines] = useState<Line[]>([]);
  const [selectedBouquetID, setSelectedBouquetID] = useState<number | null>(null);
  const [selectedLineID, setSelectedLineID] = useState<number | null>(null);

  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [description, setDescription] = useState("");
  const [status, setStatus] = useState<EntityStatus>("active");
  const [ownerType, setOwnerType] = useState<"system" | "reseller">("system");
  const [ownerID, setOwnerID] = useState<number | "">("");

  const [selectedCategoryIDs, setSelectedCategoryIDs] = useState<number[]>([]);
  const [items, setItems] = useState<BouquetItem[]>([]);
  const [lineBouquetIDs, setLineBouquetIDs] = useState<number[]>([]);

  const selectedBouquet = useMemo(
    () => bouquets.find((x) => x.id === selectedBouquetID) ?? null,
    [bouquets, selectedBouquetID]
  );

  const load = async () => {
    try {
      setLoading(true);
      setError("");
      const [bouquetResp, categoryResp, lineResp] = await Promise.all([
        apiGet<{ items: Bouquet[] }>("/api/bouquets?include_disabled=1"),
        apiGet<{ items: Category[] }>("/api/categories?include_disabled=1"),
        apiGet<{ items: Line[] }>("/api/lines?limit=all")
      ]);
      setBouquets(Array.isArray(bouquetResp.items) ? bouquetResp.items : []);
      setCategories(Array.isArray(categoryResp.items) ? categoryResp.items : []);
      setLines(Array.isArray(lineResp.items) ? lineResp.items : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load bouquets data");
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
      const resp = await apiGet<{ bouquet: Bouquet; category_ids: number[]; items: BouquetItem[] }>(`/api/bouquets/${bouquetID}`);
      const bq = resp.bouquet;
      setSelectedBouquetID(bq.id);
      setName(bq.name);
      setSlug(bq.slug);
      setDescription(bq.description || "");
      setStatus(bq.status);
      setOwnerType(bq.owner_type);
      setOwnerID(bq.owner_id ?? "");
      setSelectedCategoryIDs(Array.isArray(resp.category_ids) ? resp.category_ids : []);
      setItems(Array.isArray(resp.items) ? resp.items : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load bouquet details");
    } finally {
      setLoading(false);
    }
  };

  const loadLineAssignment = async (lineID: number) => {
    try {
      setLoading(true);
      setError("");
      const resp = await apiGet<{ bouquet_ids: number[] }>(`/api/lines/${lineID}/bouquets`);
      setSelectedLineID(lineID);
      setLineBouquetIDs(Array.isArray(resp.bouquet_ids) ? resp.bouquet_ids : []);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load line bouquets");
    } finally {
      setLoading(false);
    }
  };

  const resetEditor = () => {
    setSelectedBouquetID(null);
    setName("");
    setSlug("");
    setDescription("");
    setStatus("active");
    setOwnerType(isAdmin ? "system" : "reseller");
    setOwnerID("");
    setSelectedCategoryIDs([]);
    setItems([]);
  };

  const saveBouquet = async () => {
    try {
      setLoading(true);
      setError("");
      const payload = {
        name,
        slug,
        description,
        status,
        owner_type: isAdmin ? ownerType : "reseller",
        owner_id: isAdmin ? (ownerID === "" ? null : ownerID) : null
      };
      let bouquetID = selectedBouquetID;
      if (bouquetID) {
        await apiPatch(`/api/bouquets/${bouquetID}`, payload);
      } else {
        const created = await apiPost<{ bouquet: Bouquet }>("/api/bouquets", payload);
        bouquetID = created.bouquet.id;
      }
      if (bouquetID) {
        await apiPost(`/api/bouquets/${bouquetID}/categories`, { category_ids: selectedCategoryIDs });
        await apiPost(`/api/bouquets/${bouquetID}/items`, { items });
      }
      await load();
      if (bouquetID) await loadBouquetDetails(bouquetID);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save bouquet");
    } finally {
      setLoading(false);
    }
  };

  const deleteBouquet = async (id: number) => {
    try {
      setLoading(true);
      setError("");
      await apiDelete(`/api/bouquets/${id}`);
      if (selectedBouquetID === id) resetEditor();
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to delete bouquet");
    } finally {
      setLoading(false);
    }
  };

  const toggleCategory = (id: number) =>
    setSelectedCategoryIDs((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));

  const updateItem = (idx: number, patch: Partial<BouquetItem>) =>
    setItems((prev) => prev.map((it, i) => (i === idx ? { ...it, ...patch } : it)));

  const addItem = () => setItems((prev) => [...prev, emptyItem]);
  const removeItem = (idx: number) => setItems((prev) => prev.filter((_, i) => i !== idx));

  const toggleLineBouquet = (id: number) =>
    setLineBouquetIDs((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));

  const saveLineBouquets = async () => {
    if (!selectedLineID) return;
    try {
      setLoading(true);
      setError("");
      await apiPost(`/api/lines/${selectedLineID}/bouquets`, { bouquet_ids: lineBouquetIDs });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to assign bouquets to line");
    } finally {
      setLoading(false);
    }
  };

  return (
    <>
      <PageHeader title="Bouquets / Packages" />
      {error ? <p className="error-text">{error}</p> : null}

      <section className="card">
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-secondary" type="button" onClick={() => void load()} disabled={loading}>
            Refresh
          </button>
          <button className="btn btn-secondary" type="button" onClick={resetEditor} disabled={loading}>
            New bouquet
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>ID</th>
                <th>Name</th>
                <th>Status</th>
                <th>Owner</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {bouquets.length ? (
                bouquets.map((item) => (
                  <tr key={item.id}>
                    <td>{item.id}</td>
                    <td>{item.name}</td>
                    <td>{item.status}</td>
                    <td>{item.owner_type === "system" ? "SYSTEM" : `RESELLER #${item.owner_id ?? "-"}`}</td>
                    <td>
                      <div className="actions">
                        <button className="btn btn-secondary" type="button" onClick={() => void loadBouquetDetails(item.id)} disabled={loading}>
                          Open
                        </button>
                        <button className="btn btn-danger" type="button" onClick={() => void deleteBouquet(item.id)} disabled={loading}>
                          Delete
                        </button>
                      </div>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={5} className="muted-row">
                    No bouquets available.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>

      <section className="card">
        <h3 style={{ marginTop: 0 }}>{selectedBouquet ? `Edit bouquet #${selectedBouquet.id}` : "Create bouquet"}</h3>
        <div className="inline-form">
          <label className="field">
            <span>Name</span>
            <input value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          <label className="field">
            <span>Slug</span>
            <input value={slug} onChange={(e) => setSlug(e.target.value)} />
          </label>
        </div>
        <div className="inline-form">
          <label className="field">
            <span>Description</span>
            <input value={description} onChange={(e) => setDescription(e.target.value)} />
          </label>
          <label className="field">
            <span>Status</span>
            <select value={status} onChange={(e) => setStatus(e.target.value as EntityStatus)}>
              <option value="active">Active</option>
              <option value="disabled">Disabled</option>
            </select>
          </label>
        </div>
        {isAdmin ? (
          <div className="inline-form">
            <label className="field">
              <span>Owner type</span>
              <select value={ownerType} onChange={(e) => setOwnerType(e.target.value as "system" | "reseller")}>
                <option value="system">SYSTEM</option>
                <option value="reseller">RESELLER</option>
              </select>
            </label>
            <label className="field">
              <span>Owner ID (for reseller owner type)</span>
              <input
                type="number"
                value={ownerID}
                onChange={(e) => setOwnerID(e.target.value ? Number(e.target.value) : "")}
                disabled={ownerType !== "reseller"}
              />
            </label>
          </div>
        ) : null}
        <div className="actions">
          <button className="btn btn-primary" type="button" onClick={() => void saveBouquet()} disabled={loading}>
            Save bouquet
          </button>
        </div>
      </section>

      <section className="card">
        <h3 style={{ marginTop: 0 }}>Bouquet Categories</h3>
        <div className="inline-form">
          {categories.length ? (
            categories.map((cat) => (
              <label key={cat.id} className="field" style={{ minWidth: 260 }}>
                <span>
                  <input
                    type="checkbox"
                    checked={selectedCategoryIDs.includes(cat.id)}
                    onChange={() => toggleCategory(cat.id)}
                  />{" "}
                  {`${cat.name} [${cat.type.toUpperCase()}]`}
                </span>
              </label>
            ))
          ) : (
            <p className="page-note">No categories yet.</p>
          )}
        </div>
      </section>

      <section className="card">
        <h3 style={{ marginTop: 0 }}>Individual Items in Bouquet</h3>
        <div className="actions" style={{ marginBottom: 10 }}>
          <button className="btn btn-secondary" type="button" onClick={addItem} disabled={loading}>
            Add item
          </button>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Content Type</th>
                <th>Content ID</th>
                <th>Action</th>
              </tr>
            </thead>
            <tbody>
              {items.length ? (
                items.map((item, idx) => (
                  <tr key={`item-${idx}`}>
                    <td>
                      <select value={item.content_type} onChange={(e) => updateItem(idx, { content_type: e.target.value as ContentType })}>
                        <option value="live">LIVE</option>
                        <option value="vod">VOD</option>
                        <option value="series">SERIES</option>
                        <option value="radio">RADIO</option>
                      </select>
                    </td>
                    <td>
                      <input
                        type="number"
                        min={1}
                        value={item.content_id || ""}
                        onChange={(e) => updateItem(idx, { content_id: Number(e.target.value) || 0 })}
                      />
                    </td>
                    <td>
                      <button className="btn btn-danger" type="button" onClick={() => removeItem(idx)} disabled={loading}>
                        Remove
                      </button>
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={3} className="muted-row">
                    No individual items in bouquet.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>

      <section className="card">
        <h3 style={{ marginTop: 0 }}>Assign Bouquets to Line</h3>
        <div className="inline-form">
          <label className="field">
            <span>Line</span>
            <select
              value={selectedLineID ?? ""}
              onChange={(e) => {
                const id = Number(e.target.value) || 0;
                if (id > 0) void loadLineAssignment(id);
              }}
            >
              <option value="">Select line</option>
              {lines.map((line) => (
                <option key={line.id} value={line.id}>
                  {`${line.username} (#${line.id})`}
                </option>
              ))}
            </select>
          </label>
        </div>
        {selectedLineID ? (
          <>
            <div className="inline-form">
              {bouquets.map((bq) => (
                <label key={`line-bq-${bq.id}`} className="field" style={{ minWidth: 260 }}>
                  <span>
                    <input
                      type="checkbox"
                      checked={lineBouquetIDs.includes(bq.id)}
                      onChange={() => toggleLineBouquet(bq.id)}
                    />{" "}
                    {`${bq.name} (#${bq.id})`}
                  </span>
                </label>
              ))}
            </div>
            <div className="actions">
              <button className="btn btn-primary" type="button" onClick={() => void saveLineBouquets()} disabled={loading}>
                Save line bouquets
              </button>
            </div>
          </>
        ) : (
          <p className="page-note">Select a line to manage assignments.</p>
        )}
      </section>
    </>
  );
}
