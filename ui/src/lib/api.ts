import { clearSession, getCSRFToken } from "./auth";

const API_BASE = (import.meta.env.VITE_API_BASE as string | undefined)?.trim() ?? "";

function buildUrl(path: string): string {
  if (!API_BASE) return path;
  return `${API_BASE}${path}`;
}

function buildHeaders(method: string, json = true): HeadersInit {
  const headers: Record<string, string> = {};
  if (json) headers["Content-Type"] = "application/json";
  if (method !== "GET" && method !== "HEAD") {
    const csrf = getCSRFToken();
    if (csrf) headers["X-CSRF-Token"] = csrf;
  }
  return headers;
}

function expireSession(resp: Response, path: string): void {
  if (resp.status !== 401 || path.startsWith("/api/auth/login") || path.startsWith("/api/auth/otp") || path.startsWith("/api/auth/recovery") || path.startsWith("/api/auth/telegram/rebind")) return;
  clearSession();
  window.dispatchEvent(new Event("kalyx-session-expired"));
}

async function buildHttpError(resp: Response, method: string, path: string): Promise<Error> {
  const statusLabel = `${resp.status} ${resp.statusText}`.trim();
  const contentType = (resp.headers.get("content-type") ?? "").toLowerCase();
  const raw = (await resp.text()).trim();

  if (contentType.includes("application/json") && raw) {
    try {
      const parsed = JSON.parse(raw) as { error?: string; message?: string };
      const msg = String(parsed.error ?? parsed.message ?? "").trim();
      if (msg) {
        return new Error(`${statusLabel}: ${msg}`);
      }
    } catch {
      // Fallback to text handling below.
    }
  }

  if (raw.includes("<html") || raw.includes("<!doctype html")) {
    return new Error(`${statusLabel}: upstream temporary unavailable (retry in a few seconds)`);
  }

  if (raw) {
    return new Error(`${statusLabel}: ${raw}`);
  }
  return new Error(`${method} ${path} failed (${statusLabel})`);
}

export async function apiGet<T>(path: string): Promise<T> {
  const resp = await fetch(buildUrl(path), {
    method: "GET",
    credentials: "same-origin",
    headers: buildHeaders("GET", false)
  });
  if (!resp.ok) {
    expireSession(resp, path);
    throw await buildHttpError(resp, "GET", path);
  }
  return (await resp.json()) as T;
}

export async function apiPost<T>(path: string, payload: unknown): Promise<T> {
  const resp = await fetch(buildUrl(path), {
    method: "POST",
    credentials: "same-origin",
    headers: buildHeaders("POST", true),
    body: JSON.stringify(payload)
  });
  if (!resp.ok) {
    expireSession(resp, path);
    throw await buildHttpError(resp, "POST", path);
  }
  const contentType = resp.headers.get("content-type") ?? "";
  if (!contentType.includes("application/json")) {
    return {} as T;
  }
  return (await resp.json()) as T;
}

export async function apiPostForm<T>(path: string, formData: FormData): Promise<T> {
  const resp = await fetch(buildUrl(path), {
    method: "POST",
    credentials: "same-origin",
    headers: buildHeaders("POST", false),
    body: formData
  });
  if (!resp.ok) {
    expireSession(resp, path);
    throw await buildHttpError(resp, "POST", path);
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
    credentials: "same-origin",
    headers: buildHeaders("PATCH", true),
    body: JSON.stringify(payload)
  });
  if (!resp.ok) {
    expireSession(resp, path);
    throw await buildHttpError(resp, "PATCH", path);
  }
  return (await resp.json()) as T;
}

export async function apiPut<T>(path: string, payload: unknown): Promise<T> {
  const resp = await fetch(buildUrl(path), {
    method: "PUT",
    credentials: "same-origin",
    headers: buildHeaders("PUT", true),
    body: JSON.stringify(payload)
  });
  if (!resp.ok) {
    expireSession(resp, path);
    throw await buildHttpError(resp, "PUT", path);
  }
  const contentType = resp.headers.get("content-type") ?? "";
  if (!contentType.includes("application/json")) {
    return {} as T;
  }
  return (await resp.json()) as T;
}

export async function apiDownload(path: string, filename: string): Promise<void> {
  const resp = await fetch(buildUrl(path), {
    method: "GET",
    credentials: "same-origin",
    headers: buildHeaders("GET", false)
  });
  if (!resp.ok) {
    expireSession(resp, path);
    throw await buildHttpError(resp, "GET", path);
  }
  const blob = await resp.blob();
  const objectURL = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = objectURL;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(objectURL);
}

export async function apiDelete<T>(path: string): Promise<T> {
  const resp = await fetch(buildUrl(path), {
    method: "DELETE",
    credentials: "same-origin",
    headers: buildHeaders("DELETE", false)
  });
  if (!resp.ok) {
    expireSession(resp, path);
    throw await buildHttpError(resp, "DELETE", path);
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
