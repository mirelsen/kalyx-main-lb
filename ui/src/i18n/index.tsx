import { createContext, ReactNode, useContext, useMemo, useState } from "react";

export const SUPPORTED_LOCALES = ["ro", "en"] as const;
export type Locale = (typeof SUPPORTED_LOCALES)[number];

type Dictionary = Record<string, string>;

const STORAGE_KEY = "kalyx_ui_locale";
const FALLBACK_LOCALE: Locale = "en";

const dictionaries: Record<Locale, Dictionary> = {
  en: {
    "common.close": "Close",
    "common.logout": "Logout",
    "common.credits": "Credits: {value}",
    "common.language": "Language",
    "common.language.ro": "Romanian",
    "common.language.en": "English",
    "roles.admin": "Admin",
    "roles.reseller": "Reseller",
    "roles.subreseller": "Subreseller",
    "roles.client": "Client",

    "nav.dashboard": "Dashboard",
    "nav.streams": "Streams",
    "nav.users": "Users",
    "nav.resellers": "Resellers",
    "nav.subresellers": "Subresellers",
    "nav.vod": "VOD",
    "nav.series": "Series",
    "nav.radio": "Radio",
    "nav.bouquets": "Bouquets",
    "nav.tools": "Tools",
    "nav.logs": "Logs",
    "nav.security": "Security",
    "nav.servers": "Servers",
    "nav.proxy": "Proxy",
    "nav.dnsPool": "DNS Pool",
    "nav.ipPool": "IP Pool",

    "login.title": "Kalyx Login",
    "login.username": "Username",
    "login.password": "Password",
    "login.submit": "Sign in",
    "login.errors.required": "Username and password are required.",
    "login.errors.invalidCredentials": "Invalid credentials",
    "login.errors.missingRole": "Missing role from API",
    "login.errors.generic": "Login failed",

    "notFound.title": "Page not found",
    "notFound.message": "Requested route does not exist.",
    "notFound.backToDashboard": "Back to dashboard",

    "app.toggleMenu": "Toggle navigation menu",
    "app.closeMenu": "Close menu"
  },
  ro: {
    "common.close": "Închide",
    "common.logout": "Delogare",
    "common.credits": "Credite: {value}",
    "common.language": "Limbă",
    "common.language.ro": "Română",
    "common.language.en": "Engleză",
    "roles.admin": "Admin",
    "roles.reseller": "Reseller",
    "roles.subreseller": "Subreseller",
    "roles.client": "Client",

    "nav.dashboard": "Dashboard",
    "nav.streams": "Streamuri",
    "nav.users": "Utilizatori",
    "nav.resellers": "Reselleri",
    "nav.subresellers": "Subreselleri",
    "nav.vod": "VOD",
    "nav.series": "Seriale",
    "nav.radio": "Radio",
    "nav.bouquets": "Buchete",
    "nav.tools": "Unelte",
    "nav.logs": "Loguri",
    "nav.security": "Securitate",
    "nav.servers": "Servere",
    "nav.proxy": "Proxy",
    "nav.dnsPool": "DNS Pool",
    "nav.ipPool": "IP Pool",

    "login.title": "Autentificare Kalyx",
    "login.username": "Utilizator",
    "login.password": "Parolă",
    "login.submit": "Intră în cont",
    "login.errors.required": "Utilizatorul și parola sunt obligatorii.",
    "login.errors.invalidCredentials": "Date de autentificare invalide",
    "login.errors.missingRole": "Rol lipsă în răspunsul API",
    "login.errors.generic": "Autentificare eșuată",

    "notFound.title": "Pagina nu a fost găsită",
    "notFound.message": "Ruta cerută nu există.",
    "notFound.backToDashboard": "Înapoi la dashboard",

    "app.toggleMenu": "Comută meniul de navigare",
    "app.closeMenu": "Închide meniul"
  }
};

type TranslateParams = Record<string, string | number>;

type I18nContextValue = {
  locale: Locale;
  setLocale: (locale: Locale) => void;
  t: (key: string, params?: TranslateParams) => string;
};

const I18nContext = createContext<I18nContextValue | null>(null);

function normalizeLocale(raw: string | null | undefined): Locale | null {
  const value = String(raw ?? "").trim().toLowerCase();
  if (SUPPORTED_LOCALES.includes(value as Locale)) {
    return value as Locale;
  }
  return null;
}

function detectInitialLocale(): Locale {
  if (typeof window === "undefined") return "ro";
  const persisted = normalizeLocale(window.localStorage.getItem(STORAGE_KEY));
  if (persisted) return persisted;
  const browser = normalizeLocale(window.navigator.language?.slice(0, 2));
  return browser ?? "ro";
}

function interpolate(template: string, params?: TranslateParams): string {
  if (!params) return template;
  return template.replace(/\{([a-zA-Z0-9_]+)\}/g, (_, key: string) => {
    if (!(key in params)) return `{${key}}`;
    return String(params[key]);
  });
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(detectInitialLocale);

  const setLocale = (next: Locale) => {
    setLocaleState(next);
    if (typeof window !== "undefined") {
      window.localStorage.setItem(STORAGE_KEY, next);
    }
  };

  const value = useMemo<I18nContextValue>(() => {
    const t = (key: string, params?: TranslateParams) => {
      const primary = dictionaries[locale][key];
      const fallback = dictionaries[FALLBACK_LOCALE][key];
      const resolved = primary ?? fallback ?? key;
      return interpolate(resolved, params);
    };
    return { locale, setLocale, t };
  }, [locale]);

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18nContextValue {
  const ctx = useContext(I18nContext);
  if (!ctx) {
    throw new Error("useI18n must be used within I18nProvider");
  }
  return ctx;
}
