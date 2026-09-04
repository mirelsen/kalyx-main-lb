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

  useEffect(() => {
    if (role !== "ADMIN" && role !== "RESELLER" && role !== "SUBRESELLER") {
      setItems([]);
      return;
    }
    let cancelled = false;
    const load = async () => {
      try {
        const resp = await apiGet<{ items: PanelNewsItem[] }>("/api/panel/news");
        if (cancelled) return;
        setItems(Array.isArray(resp.items) ? resp.items : []);
      } catch {
        if (!cancelled) setItems([]);
      }
    };
    void load();
    const id = window.setInterval(() => void load(), 60000);
    return () => {
      cancelled = true;
      window.clearInterval(id);
    };
  }, [role]);

  const text = useMemo(() => {
    const messages = items
      .map((item) => String(item.message || "").trim())
      .filter(Boolean);
    if (!messages.length) return "";
    return messages.join("   •   ");
  }, [items]);

  if (!text) return null;

  return (
    <div className={`news-ticker ${compact ? "news-ticker-compact" : ""}`} title={text}>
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
