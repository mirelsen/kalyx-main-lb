export type Role = "ADMIN" | "RESELLER" | "SUBRESELLER" | "CLIENT";

export type Session = {
  role: Role;
  ownerResellerId: number;
  userId: number;
  username?: string;
};

const LEGACY_SESSION_KEY = "kalyx_ui_session";
const ADMIN_LOGOUT_TIMEOUT_KEY = "kalyx_admin_logout_timeout_minutes";
const ADMIN_LOGOUT_NEVER_KEY = "kalyx_admin_logout_never";
const ADMIN_ICON_KEY = "kalyx_admin_icon_data_url";
export const ADMIN_LOGOUT_TIMEOUT_MAX_MINUTES = 10080;
const CSRF_COOKIE = "kalyx_csrf";

let profile: Session | null = null;
let csrfMemory = "";
let pendingToken = "";

localStorage.removeItem(LEGACY_SESSION_KEY);

export function getSession(): Session | null {
  return profile;
}

export function getToken(): string | null {
  return profile ? "session" : null;
}

export function getRole(): Role {
  return profile?.role ?? "CLIENT";
}

export function setSession(session: Session): void {
  profile = session;
}

export function clearSession(): void {
  profile = null;
  csrfMemory = "";
  localStorage.removeItem(LEGACY_SESSION_KEY);
}

export function setCSRFToken(token: string): void {
  csrfMemory = token.trim();
}

export function getCSRFToken(): string {
  const fromCookie = readCookie(CSRF_COOKIE);
  return fromCookie || csrfMemory;
}

export async function refreshProfile(): Promise<boolean> {
  const resp = await fetch("/api/auth/me", { credentials: "same-origin" });
  if (!resp.ok) {
    clearSession();
    return false;
  }
  const data = (await resp.json()) as {
    csrf_token?: string;
    user?: { id?: number; role?: Role; owner_reseller_id?: number; username?: string };
  };
  if (!data.user?.role) {
    clearSession();
    return false;
  }
  setSession({
    role: data.user.role,
    ownerResellerId: data.user.owner_reseller_id ?? 0,
    userId: data.user.id ?? 0,
    username: String(data.user.username ?? "").trim()
  });
  if (data.csrf_token) {
    setCSRFToken(data.csrf_token);
  }
  return true;
}

function readCookie(name: string): string {
  const prefix = `${name}=`;
  for (const part of document.cookie.split(";")) {
    const item = part.trim();
    if (item.startsWith(prefix)) {
      return decodeURIComponent(item.slice(prefix.length));
    }
  }
  return "";
}

export function getAdminLogoutTimeoutMinutes(): number {
  const raw = localStorage.getItem(ADMIN_LOGOUT_TIMEOUT_KEY);
  const parsed = Number(raw ?? "30");
  if (!Number.isFinite(parsed)) return 30;
  return Math.min(ADMIN_LOGOUT_TIMEOUT_MAX_MINUTES, Math.max(1, Math.floor(parsed)));
}

export function setAdminLogoutTimeoutMinutes(minutes: number): void {
  const normalized = Math.min(ADMIN_LOGOUT_TIMEOUT_MAX_MINUTES, Math.max(1, Math.floor(minutes)));
  localStorage.setItem(ADMIN_LOGOUT_TIMEOUT_KEY, String(normalized));
}

export function getAdminLogoutNever(): boolean {
  return localStorage.getItem(ADMIN_LOGOUT_NEVER_KEY) === "1";
}

export function setAdminLogoutNever(never: boolean): void {
  if (never) {
    localStorage.setItem(ADMIN_LOGOUT_NEVER_KEY, "1");
    return;
  }
  localStorage.removeItem(ADMIN_LOGOUT_NEVER_KEY);
}

export function getAdminIconDataURL(): string {
  return localStorage.getItem(ADMIN_ICON_KEY) ?? "";
}

export function setPendingToken(token: string): void {
  pendingToken = token;
}

export function getPendingToken(): string {
  return pendingToken;
}

export function clearPendingToken(): void {
  pendingToken = "";
}

export function setAdminIconDataURL(dataURL: string): void {
  if (!dataURL) {
    localStorage.removeItem(ADMIN_ICON_KEY);
    return;
  }
  localStorage.setItem(ADMIN_ICON_KEY, dataURL);
}
