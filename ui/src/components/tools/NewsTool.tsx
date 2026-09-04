import { useEffect, useState } from "react";
import { apiGet, apiPost } from "../../lib/api";
import { useI18n } from "../../i18n";

type NewsItem = {
  id: string;
  message: string;
  enabled: boolean;
  created_at?: string;
  updated_at?: string;
};

export default function NewsTool() {
  const { t } = useI18n();
  const [items, setItems] = useState<NewsItem[]>([]);
  const [draft, setDraft] = useState("");
  const [scrollSec, setScrollSec] = useState(28);
  const [refreshSec, setRefreshSec] = useState(60);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [savedNote, setSavedNote] = useState("");

  const load = async () => {
    const resp = await apiGet<{ items: NewsItem[]; scroll_sec?: number; refresh_sec?: number }>("/api/admin/tools/news");
    const next = Array.isArray(resp.items) ? resp.items : [];
    setItems(
      next.map((item) => ({
        id: String(item.id || ""),
        message: String(item.message || ""),
        enabled: Boolean(item.enabled),
        created_at: item.created_at,
        updated_at: item.updated_at
      }))
    );
    const nextScroll = Number(resp.scroll_sec || 0);
    const nextRefresh = Number(resp.refresh_sec || 0);
    if (Number.isFinite(nextScroll) && nextScroll > 0) setScrollSec(nextScroll);
    if (Number.isFinite(nextRefresh) && nextRefresh > 0) setRefreshSec(nextRefresh);
  };

  useEffect(() => {
    void (async () => {
      try {
        setBusy(true);
        setError("");
        await load();
      } catch (err) {
        setError(err instanceof Error ? err.message : t("tools.news.errors.load"));
      } finally {
        setBusy(false);
      }
    })();
  }, [t]);

  const onAdd = () => {
    const message = draft.trim();
    if (!message) return;
    setItems((prev) => [
      {
        id: `tmp-${Date.now()}`,
        message,
        enabled: true
      },
      ...prev
    ]);
    setDraft("");
    setSavedNote("");
  };

  const onSave = async () => {
    try {
      setBusy(true);
      setError("");
      setSavedNote("");
      const resp = await apiPost<{ status: string; items: NewsItem[]; scroll_sec?: number; refresh_sec?: number }>("/api/admin/tools/news", {
        items: items.map((item) => ({
          id: item.id.startsWith("tmp-") ? "" : item.id,
          message: item.message,
          enabled: item.enabled
        })),
        scroll_sec: scrollSec,
        refresh_sec: refreshSec
      });
      setItems(Array.isArray(resp.items) ? resp.items : []);
      const nextScroll = Number(resp.scroll_sec || 0);
      const nextRefresh = Number(resp.refresh_sec || 0);
      if (Number.isFinite(nextScroll) && nextScroll > 0) setScrollSec(nextScroll);
      if (Number.isFinite(nextRefresh) && nextRefresh > 0) setRefreshSec(nextRefresh);
      setSavedNote(t("tools.news.saved"));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.news.errors.save"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="card">
      <h3 style={{ marginTop: 0 }}>{t("tools.news.title")}</h3>
      <p className="page-note">{t("tools.news.hint")}</p>
      {error ? <p className="error-text">{error}</p> : null}
      {savedNote ? <p className="page-note">{savedNote}</p> : null}
      <div className="inline-form">
        <label className="field" style={{ minWidth: 220 }}>
          <span>{t("tools.news.fields.scrollSec")}</span>
          <input
            type="number"
            min={8}
            max={120}
            value={scrollSec}
            disabled={busy}
            onChange={(e) => setScrollSec(Number(e.target.value || 0))}
          />
        </label>
        <label className="field" style={{ minWidth: 220 }}>
          <span>{t("tools.news.fields.refreshSec")}</span>
          <input
            type="number"
            min={15}
            max={600}
            value={refreshSec}
            disabled={busy}
            onChange={(e) => setRefreshSec(Number(e.target.value || 0))}
          />
        </label>
      </div>
      <p className="page-note">{t("tools.news.speedHint")}</p>
      <div className="inline-form">
        <label className="field" style={{ flex: 1, minWidth: 280 }}>
          <span>{t("tools.news.fields.newMessage")}</span>
          <input
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            placeholder={t("tools.news.placeholders.message")}
            disabled={busy}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                onAdd();
              }
            }}
          />
        </label>
        <button className="btn btn-secondary" type="button" onClick={onAdd} disabled={busy || !draft.trim()}>
          {t("tools.news.actions.add")}
        </button>
        <button className="btn btn-primary" type="button" onClick={() => void onSave()} disabled={busy}>
          {t("tools.news.actions.save")}
        </button>
        <button
          className="btn btn-secondary"
          type="button"
          onClick={() => void load()}
          disabled={busy}
        >
          {t("common.refresh")}
        </button>
      </div>
      <div className="table-wrap" style={{ marginTop: 12 }}>
        <table className="table">
          <thead>
            <tr>
              <th>{t("tools.news.columns.enabled")}</th>
              <th>{t("tools.news.columns.message")}</th>
              <th>{t("tools.news.columns.actions")}</th>
            </tr>
          </thead>
          <tbody>
            {items.length ? (
              items.map((item, idx) => (
                <tr key={item.id || `news-${idx}`}>
                  <td>
                    <input
                      type="checkbox"
                      checked={item.enabled}
                      disabled={busy}
                      onChange={(e) =>
                        setItems((prev) =>
                          prev.map((row, i) => (i === idx ? { ...row, enabled: e.target.checked } : row))
                        )
                      }
                    />
                  </td>
                  <td>
                    <input
                      value={item.message}
                      disabled={busy}
                      onChange={(e) =>
                        setItems((prev) =>
                          prev.map((row, i) => (i === idx ? { ...row, message: e.target.value } : row))
                        )
                      }
                      style={{ width: "100%" }}
                    />
                  </td>
                  <td>
                    <button
                      className="btn btn-danger"
                      type="button"
                      disabled={busy}
                      onClick={() => setItems((prev) => prev.filter((_, i) => i !== idx))}
                    >
                      {t("common.delete")}
                    </button>
                  </td>
                </tr>
              ))
            ) : (
              <tr>
                <td colSpan={3}>{t("tools.news.empty")}</td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
}
