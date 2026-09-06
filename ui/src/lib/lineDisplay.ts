const DEMO_DISPLAY_MAX_MS = 24 * 60 * 60 * 1000;

function parseExpireMs(raw?: string | null): number | null {
  const trimmed = String(raw || "").trim();
  if (!trimmed) return null;
  const direct = Date.parse(trimmed);
  if (Number.isFinite(direct)) return direct;
  const spaced = trimmed.includes(" ") && !trimmed.includes("T") ? trimmed.replace(" ", "T") : trimmed;
  const parsedSpaced = Date.parse(spaced);
  return Number.isFinite(parsedSpaced) ? parsedSpaced : null;
}

export function isDisplayDemoLine(status?: string, expiresAt?: string | null, now = Date.now()): boolean {
  if (String(status || "").trim().toUpperCase() !== "DEMO") return false;
  if (!expiresAt) return false;
  const expires = parseExpireMs(expiresAt);
  if (expires == null) return true;
  return expires - now <= DEMO_DISPLAY_MAX_MS;
}
