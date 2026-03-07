export type Role = "ADMIN" | "RESELLER" | "SUBRESELLER" | "CLIENT";

export type Session = {
  authorization: string;
  role: Role;
  ownerResellerId: number;
  userId: number;
};

const SESSION_KEY = "kalyx_ui_session";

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
