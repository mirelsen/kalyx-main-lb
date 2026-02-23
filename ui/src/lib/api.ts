import { getSession } from "./auth";

const API_BASE = (import.meta.env.VITE_API_BASE as string | undefined)?.trim() ?? "";

function buildUrl(path: string): string {
  if (!API_BASE) return path;
  return `${API_BASE}${path}`;
}

function buildHeaders(json = true): HeadersInit {
  const session = getSession();
  const headers: Record<string, string> = {};
  if (json) headers["Content-Type"] = "application/json";
  if (session) {
    headers.Authorization = session.authorization;
    headers["X-Role"] = session.role;
    headers["X-Owner-Reseller-ID"] = String(session.ownerResellerId ?? 0);
    headers["X-User-ID"] = String(session.userId ?? 0);
  }
  return headers;
}

export async function apiGet<T>(path: string): Promise<T> {
  const resp = await fetch(buildUrl(path), {
    method: "GET",
    headers: buildHeaders(false)
  });
  if (!resp.ok) {
    const text = await resp.text();
    throw new Error(text || `GET ${path} failed`);
  }
  return (await resp.json()) as T;
}

export async function apiPost<T>(path: string, payload: unknown): Promise<T> {
  const resp = await fetch(buildUrl(path), {
    method: "POST",
    headers: buildHeaders(true),
    body: JSON.stringify(payload)
  });
  if (!resp.ok) {
    const text = await resp.text();
    throw new Error(text || `POST ${path} failed`);
  }
  const contentType = resp.headers.get("content-type") ?? "";
  if (!contentType.includes("application/json")) {
    return {} as T;
  }
  return (await resp.json()) as T;
}

export async function apiPatch<T>(path: string, payload: unknown): Promise<T> {
  const resp = await fetch(buildUrl(path), {
    method: "PATCH",
    headers: buildHeaders(true),
    body: JSON.stringify(payload)
  });
  if (!resp.ok) {
    const text = await resp.text();
    throw new Error(text || `PATCH ${path} failed`);
  }
  return (await resp.json()) as T;
}

export async function apiDelete<T>(path: string): Promise<T> {
  const resp = await fetch(buildUrl(path), {
    method: "DELETE",
    headers: buildHeaders(false)
  });
  if (!resp.ok) {
    const text = await resp.text();
    throw new Error(text || `DELETE ${path} failed`);
  }
  if (resp.status === 204) {
    return {} as T;
  }
  const contentType = resp.headers.get("content-type") ?? "";
  if (!contentType.includes("application/json")) {
    return {} as T;
  }
  return (await resp.json()) as T;
}
