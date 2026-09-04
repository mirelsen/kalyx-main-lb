import { useEffect, useState } from "react";
import {
  getUIModePreference,
  resolveUIMode,
  setUIModePreference,
  setUIModeSessionOverride,
  type ResolvedUIMode,
  type UIModePreference
} from "../lib/uiMode";

export function useUIMode() {
  const [preference, setPreferenceState] = useState<UIModePreference>(() => getUIModePreference());
  const [mode, setMode] = useState<ResolvedUIMode>(() => resolveUIMode());

  useEffect(() => {
    const refresh = () => {
      const nextPref = getUIModePreference();
      setPreferenceState(nextPref);
      setMode(resolveUIMode(nextPref));
    };
    refresh();
    const onStorage = (event: StorageEvent) => {
      if (event.key === "kalyx_ui_mode") refresh();
    };
    const onCustom = () => refresh();
    const onResize = () => refresh();
    window.addEventListener("storage", onStorage);
    window.addEventListener("kalyx-ui-mode-changed", onCustom as EventListener);
    window.addEventListener("resize", onResize);
    return () => {
      window.removeEventListener("storage", onStorage);
      window.removeEventListener("kalyx-ui-mode-changed", onCustom as EventListener);
      window.removeEventListener("resize", onResize);
    };
  }, []);

  const setPreference = (next: UIModePreference) => {
    if (next === "mobile" || next === "desktop") {
      setUIModeSessionOverride(next);
    } else {
      setUIModeSessionOverride(null);
    }
    setUIModePreference(next);
    setPreferenceState(next);
    setMode(resolveUIMode(next));
  };

  return {
    preference,
    mode,
    isMobileUI: mode === "mobile",
    setPreference,
    forceMobile: () => setPreference("mobile"),
    forceDesktop: () => setPreference("desktop"),
    useAuto: () => setPreference("auto")
  };
}
