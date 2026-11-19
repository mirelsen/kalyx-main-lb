export function isAdultBouquet(item: { name?: string; url_name?: string; label?: string }): boolean {
  const raw = `${item.name || ""} ${item.url_name || ""} ${item.label || ""}`.toLowerCase();
  const compact = raw.replace(/[\s_-]+/g, "");
  if (!compact) return false;
  return compact.includes("xxx") || compact.includes("adult") || compact.includes("+18") || compact.includes("18+");
}
