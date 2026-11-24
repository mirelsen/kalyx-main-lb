export const REMEMBERED_TELEGRAM_IDS_KEY = "kalyx_remembered_telegram_ids";

export function normalizeLoginUsername(raw: unknown): string {
  return String(raw ?? "").trim().toLowerCase();
}

export function telegramIdAsString(raw: unknown): string {
  return String(raw ?? "").trim();
}

export function parseRememberedTelegramMap(raw: string | null | undefined): Record<string, string> {
  if (!raw) {
    return {};
  }
  try {
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return {};
    }
    const out: Record<string, string> = {};
    for (const [key, value] of Object.entries(parsed as Record<string, unknown>)) {
      const username = normalizeLoginUsername(key);
      const telegramID = telegramIdAsString(value);
      if (username && telegramID) {
        out[username] = telegramID;
      }
    }
    return out;
  } catch {
    return {};
  }
}

export function rememberedTelegramIDForUsername(map: Record<string, string>, username: unknown): string {
  const key = normalizeLoginUsername(username);
  if (!key) {
    return "";
  }
  return telegramIdAsString(map[key] ?? "");
}

export function withRememberedTelegramID(
  map: Record<string, string>,
  username: unknown,
  telegramID: unknown,
): Record<string, string> {
  const key = normalizeLoginUsername(username);
  const id = telegramIdAsString(telegramID);
  if (!key || !id) {
    return withoutRememberedTelegramID(map, username);
  }
  return { ...map, [key]: id };
}

export function withoutRememberedTelegramID(map: Record<string, string>, username: unknown): Record<string, string> {
  const key = normalizeLoginUsername(username);
  if (!key || !(key in map)) {
    return { ...map };
  }
  const next = { ...map };
  delete next[key];
  return next;
}

function storageOrNull(): Storage | null {
  try {
    if (typeof window === "undefined" || !window.localStorage) {
      return null;
    }
    return window.localStorage;
  } catch {
    return null;
  }
}

export function loadRememberedTelegramMap(): Record<string, string> {
  const storage = storageOrNull();
  if (!storage) {
    return {};
  }
  return parseRememberedTelegramMap(storage.getItem(REMEMBERED_TELEGRAM_IDS_KEY));
}

export function loadRememberedTelegramID(username: unknown): string {
  return rememberedTelegramIDForUsername(loadRememberedTelegramMap(), username);
}

function writeRememberedTelegramMap(map: Record<string, string>): void {
  const storage = storageOrNull();
  if (!storage) {
    return;
  }
  const keys = Object.keys(map);
  if (keys.length === 0) {
    storage.removeItem(REMEMBERED_TELEGRAM_IDS_KEY);
    return;
  }
  storage.setItem(REMEMBERED_TELEGRAM_IDS_KEY, JSON.stringify(map));
}

export function persistRememberedTelegramID(username: unknown, telegramID: unknown): void {
  writeRememberedTelegramMap(withRememberedTelegramID(loadRememberedTelegramMap(), username, telegramID));
}

export function forgetRememberedTelegramID(username: unknown): void {
  writeRememberedTelegramMap(withoutRememberedTelegramID(loadRememberedTelegramMap(), username));
}
