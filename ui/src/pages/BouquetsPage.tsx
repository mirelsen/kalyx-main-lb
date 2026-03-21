import { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";

type ContentType = "live" | "vod" | "series" | "radio";
type EntityStatus = "active" | "disabled";

type Bouquet = {
  id: number;
  name: string;
  url_name: string;
  content_type: ContentType;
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

const emptyItem: BouquetItem = { content_type: "live", content_id: 0 };

export default function BouquetsPage() {
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const [searchParams] = useSearchParams();
  const requestedContentType = useMemo<ContentType>(() => {
    const raw = String(searchParams.get("content_type") || "").toLowerCase();
    if (raw === "radio" || raw === "vod" || raw === "series" || raw === "live") {
      return raw;
    }
    return "live";
  }, [searchParams]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [bouquets, setBouquets] = useState<Bouquet[]>([]);
  const [streamCountByBouquet, setStreamCountByBouquet] = useState<Record<number, number>>({});
  const [selectedBouquetID, setSelectedBouquetID] = useState<number | null>(null);

  const [name, setName] = useState("");
  const [urlName, setURLName] = useState("");
  const [contentType, setContentType] = useState<ContentType>(requestedContentType);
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
      const counts: Record<number, number> = {};
      for (const row of Array.isArray(streamResp.items) ? streamResp.items : []) {
        const bid = Number(row.bouquet_id || 0);
        if (!Number.isFinite(bid) || bid <= 0) continue;
        counts[bid] = (counts[bid] || 0) + 1;
      }
      setStreamCountByBouquet(counts);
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
      setError(err instanceof Error ? err.message : "Failed to load bouquet details");
    } finally {
      setLoading(false);
    }
  };

  const resetEditor = () => {
    setSelectedBouquetID(null);
    setName("");
    setURLName("");
    setContentType(requestedContentType);
    setDescription("");
    setStatus("active");
    setItems([]);
  };

  useEffect(() => {
    if (!selectedBouquetID) {
      setContentType(requestedContentType);
    }
  }, [requestedContentType, selectedBouquetID]);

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
      setError(err instanceof Error ? err.message : "Failed to save bouquet");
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
      const warningText = `Buchetul ${label} contine ${linkedCount} ${resourceLabel}. Daca il stergi, acele elemente raman fara buchet.\n\nContinui stergerea?`;
      if (!(await showConfirmDialog(warningText, "Atentie: buchet ne-gol"))) return;
    } else {
      if (!(await showConfirmDialog(`Delete bouquet ${label}?`))) return;
    }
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

  const toggleBouquetStatus = async (item: Bouquet) => {
    const nextStatus: EntityStatus = item.status === "active" ? "disabled" : "active";
    const actionLabel = nextStatus === "disabled" ? "dezactivezi" : "activezi";
    if (!(await showConfirmDialog(`Confirmi ca ${actionLabel} buchetul "${item.name}"?`))) return;
    try {
      setLoading(true);
      setError("");
      await apiPatch(`/api/bouquets/${item.id}`, { status: nextStatus });
      await load();
      if (selectedBouquetID === item.id) {
        await loadBouquetDetails(item.id);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to update bouquet status");
    } finally {
      setLoading(false);
    }
  };

  const updateItem = (idx: number, patch: Partial<BouquetItem>) =>
    setItems((prev) => prev.map((it, i) => (i === idx ? { ...it, ...patch } : it)));

  const addItem = () => setItems((prev) => [...prev, emptyItem]);
  const removeItem = (idx: number) => setItems((prev) => prev.filter((_, i) => i !== idx));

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
                <th>Type</th>
                <th>Status</th>
                <th>Actions</th>
              </tr>
            </thead>
            <tbody>
              {bouquets.length ? (
                bouquets.map((item) => (
                  <tr key={item.id}>
                    <td>{item.id}</td>
                    <td>{item.name}</td>
                    <td>{item.content_type.toUpperCase()}</td>
                    <td>{item.status}</td>
                    <td>
                      <div className="actions">
                        <button className="btn btn-secondary" type="button" onClick={() => void loadBouquetDetails(item.id)} disabled={loading}>
                          Open
                        </button>
                        <button className="btn btn-secondary" type="button" onClick={() => void toggleBouquetStatus(item)} disabled={loading}>
                          {item.status === "active" ? "Disable" : "Enable"}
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
                  <td colSpan={4} className="muted-row">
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
            <span>URL Name</span>
            <input value={urlName} onChange={(e) => setURLName(e.target.value)} placeholder="romania-sports" />
          </label>
          <label className="field">
            <span>Category (fixed type)</span>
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
        <div className="actions">
          <button className="btn btn-primary" type="button" onClick={() => void saveBouquet()} disabled={loading}>
            Save bouquet
          </button>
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

      {dialogElement}
    </>
  );
}
