export type UIModePreference = "auto" | "mobile" | "desktop";
export type ResolvedUIMode = "mobile" | "desktop";

const UI_MODE_KEY = "kalyx_ui_mode";
const MOBILE_BREAKPOINT_PX = 900;

let sessionOverride: ResolvedUIMode | null = null;

export function getUIModePreference(): UIModePreference {
  const raw = String(localStorage.getItem(UI_MODE_KEY) || "auto").trim().toLowerCase();
  if (raw === "mobile" || raw === "desktop" || raw === "auto") return raw;
  return "auto";
}

export function setUIModePreference(mode: UIModePreference): void {
  localStorage.setItem(UI_MODE_KEY, mode);
  window.dispatchEvent(new CustomEvent("kalyx-ui-mode-changed", { detail: mode }));
}

export function setUIModeSessionOverride(mode: ResolvedUIMode | null): void {
  sessionOverride = mode === "mobile" || mode === "desktop" ? mode : null;
}

export function getUIModeSessionOverride(): ResolvedUIMode | null {
  return sessionOverride;
}

export function isNarrowViewport(width = window.innerWidth): boolean {
  return width < MOBILE_BREAKPOINT_PX;
}

export function isMobileClient(width = window.innerWidth): boolean {
  if (isNarrowViewport(width)) return true;
  const ua = typeof navigator !== "undefined" ? navigator.userAgent : "";
  return /Android.+Mobile|iPhone|iPod|webOS|BlackBerry|IEMobile|Opera Mini/i.test(ua);
}

export function resolveUIMode(preference: UIModePreference = getUIModePreference(), width = window.innerWidth): ResolvedUIMode {
  if (sessionOverride === "mobile" || sessionOverride === "desktop") return sessionOverride;
  if (isMobileClient(width)) return "mobile";
  if (preference === "mobile") return "mobile";
  if (preference === "desktop") return "desktop";
  return isNarrowViewport(width) ? "mobile" : "desktop";
}

export function getHomePathForUI(mode: ResolvedUIMode = resolveUIMode()): string {
  return mode === "mobile" ? "/lines" : "/dashboard";
}
