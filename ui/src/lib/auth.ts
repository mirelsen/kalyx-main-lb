export type Role = "ADMIN" | "RESELLER" | "SUBRESELLER" | "CLIENT";

export type Session = {
  authorization: string;
  role: Role;
  ownerResellerId: number;
  userId: number;
  username?: string;
};

const SESSION_KEY = "kalyx_ui_session";
const ADMIN_LOGOUT_TIMEOUT_KEY = "kalyx_admin_logout_timeout_minutes";
const ADMIN_ICON_KEY = "kalyx_admin_icon_data_url";

export function getSession(): Session | null {
  const raw = localStorage.getItem(SESSION_KEY);
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as Session;
    if (!parsed.authorization || !parsed.role) return null;
    return parsed;
  } catch {
    return null;
  }
}

export function getToken(): string | null {
  return getSession()?.authorization ?? null;
}

export function getRole(): Role {
  return getSession()?.role ?? "ADMIN";
}

export function setSession(session: Session): void {
  localStorage.setItem(SESSION_KEY, JSON.stringify(session));
}

export function clearSession(): void {
  localStorage.removeItem(SESSION_KEY);
}

export function getAdminLogoutTimeoutMinutes(): number {
  const raw = localStorage.getItem(ADMIN_LOGOUT_TIMEOUT_KEY);
  const parsed = Number(raw ?? "30");
  if (!Number.isFinite(parsed)) return 30;
  return Math.min(1440, Math.max(1, Math.floor(parsed)));
}

export function setAdminLogoutTimeoutMinutes(minutes: number): void {
  const normalized = Math.min(1440, Math.max(1, Math.floor(minutes)));
  localStorage.setItem(ADMIN_LOGOUT_TIMEOUT_KEY, String(normalized));
}

export function getAdminIconDataURL(): string {
  return localStorage.getItem(ADMIN_ICON_KEY) ?? "";
}

export function setAdminIconDataURL(dataURL: string): void {
  if (!dataURL) {
    localStorage.removeItem(ADMIN_ICON_KEY);
    return;
  }
  localStorage.setItem(ADMIN_ICON_KEY, dataURL);
}
