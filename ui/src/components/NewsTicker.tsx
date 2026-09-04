import { useEffect, useMemo, useState } from "react";
import { apiGet } from "../lib/api";
import { getRole } from "../lib/auth";

type PanelNewsItem = {
  id: string;
  message: string;
  enabled?: boolean;
};

type Props = {
  compact?: boolean;
};

export default function NewsTicker({ compact = false }: Props) {
  const role = getRole();
  const [items, setItems] = useState<PanelNewsItem[]>([]);
  const [scrollSec, setScrollSec] = useState(28);
  const [refreshSec, setRefreshSec] = useState(60);

  useEffect(() => {
    if (role !== "ADMIN" && role !== "RESELLER" && role !== "SUBRESELLER") {
      setItems([]);
      return;
    }
    let cancelled = false;
    const load = async () => {
      try {
        const resp = await apiGet<{ items: PanelNewsItem[]; scroll_sec?: number; refresh_sec?: number }>("/api/panel/news");
        if (cancelled) return;
        setItems(Array.isArray(resp.items) ? resp.items : []);
        const nextScroll = Number(resp.scroll_sec || 0);
        const nextRefresh = Number(resp.refresh_sec || 0);
        if (Number.isFinite(nextScroll) && nextScroll > 0) setScrollSec(nextScroll);
        if (Number.isFinite(nextRefresh) && nextRefresh > 0) setRefreshSec(nextRefresh);
      } catch {
        if (!cancelled) setItems([]);
      }
    };
    void load();
    const intervalMs = Math.max(15, refreshSec) * 1000;
    const id = window.setInterval(() => void load(), intervalMs);
    return () => {
      cancelled = true;
      window.clearInterval(id);
    };
  }, [role, refreshSec]);

  const text = useMemo(() => {
    const messages = items
      .map((item) => String(item.message || "").trim())
      .filter(Boolean);
    if (!messages.length) return "";
    return messages.join("   •   ");
  }, [items]);

  if (!text) return null;

  const duration = Math.max(8, Math.min(120, scrollSec));

  return (
    <div
      className={`news-ticker ${compact ? "news-ticker-compact" : ""}`}
      title={text}
      style={{ ["--news-ticker-duration" as string]: `${duration}s` }}
    >
      <div className="news-ticker-viewport">
        <div className="news-ticker-track">
          <span className="news-ticker-text">{text}</span>
          <span className="news-ticker-text" aria-hidden="true">
            {text}
          </span>
        </div>
      </div>
    </div>
  );
}
