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
    "app.closeMenu": "Close menu",

    "dashboard.title": "Dashboard",
    "dashboard.errors.loadFailed": "Failed to load dashboard",
    "dashboard.kpi.openConnections": "Open Connections",
    "dashboard.kpi.onlineUsers": "Online Users",
    "dashboard.kpi.onlineStreams": "Online Streams",
    "dashboard.kpi.offlineStreams": "Offline Streams",
    "dashboard.kpi.lines": "Lines",
    "dashboard.kpi.movies": "Movies",
    "dashboard.kpi.series": "Series",
    "dashboard.kpi.episodes": "Episodes",
    "dashboard.kpi.radioStations": "Radio Stations",
    "dashboard.kpi.subresellers": "Subresellers",
    "dashboard.kpi.myAccount": "My Account",
    "dashboard.kpi.bandwidthInput": "Bandwidth Input",
    "dashboard.kpi.bandwidthOutput": "Bandwidth Output",
    "dashboard.kpi.channels": "Channels",
    "dashboard.kpi.servers": "Servers",
    "dashboard.kpi.resellers": "Resellers",
    "dashboard.kpi.restreamUrls": "Restream URLs",
    "dashboard.kpi.ipPoolActive": "IP Pool Active",
    "dashboard.hint.active": "{count} active",
    "dashboard.hint.serverHealth": "{online} online / {offline} offline",
    "dashboard.lb.openSettings": "Open LB settings",
    "dashboard.lb.noNodes": "No LB nodes registered",
    "dashboard.lb.openServersConfig": "Click to open servers configuration",
    "dashboard.lb.connections": "Connections",
    "dashboard.lb.users": "Users",
    "dashboard.lb.online": "online",
    "dashboard.lb.offline": "offline",
    "dashboard.lb.onlineHeartbeat": "Online heartbeat OK",
    "dashboard.lb.offlineHeartbeat": "Offline / heartbeat missing",
    "dashboard.usersOverview": "Users Overview",
    "dashboard.tabs.expiring": "Expiring Lines",
    "dashboard.tabs.expired": "Expired Lines",
    "dashboard.tabs.trial": "Trial Lines",
    "dashboard.tabs.restreaming": "Restreaming Lines",
    "dashboard.table.status": "Status",
    "dashboard.table.type": "Type",
    "dashboard.table.notes": "Notes",
    "dashboard.table.username": "Username",
    "dashboard.table.expiration": "Expiration",
    "dashboard.table.owner": "Owner",
    "dashboard.table.action": "Action",
    "dashboard.table.edit": "Edit",
    "dashboard.table.noLinesInCategory": "No lines in this category.",
    "dashboard.sort.expirationAsc": "Sort expiration ascending",
    "dashboard.sort.expirationDesc": "Sort expiration descending",
    "dashboard.sort.asc": "Sort ascending",
    "dashboard.sort.desc": "Sort descending",
    "dashboard.note.expired": "expired",
    "dashboard.note.expiringNow": "expiring now",
    "dashboard.note.hoursLeft": "{hours}h left",
    "dashboard.lineType.demo": "DEMO",
    "dashboard.lineType.paid": "PAID",
    "dashboard.owner.system": "System",
    "dashboard.expiration.expired": "Expired",
    "dashboard.expiration.hoursLeft": "{hours} Hours left",
    "dashboard.latest.title": "Latest Movies & Series",
    "dashboard.latest.movies": "Last 5 Movies",
    "dashboard.latest.series": "Last 5 Series",
    "dashboard.latest.poster": "Poster",
    "dashboard.latest.itemTitle": "Title",
    "dashboard.latest.description": "Description",
    "dashboard.latest.noMovies": "No movies found.",
    "dashboard.latest.noSeries": "No series found.",
    "dashboard.latest.noTmdbDescription": "No TMDB description",
    "dashboard.latest.genreRating": "Genre: {genres} | Rating: {rating}"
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
    "app.closeMenu": "Închide meniul",

    "dashboard.title": "Dashboard",
    "dashboard.errors.loadFailed": "Eroare la încărcarea dashboard-ului",
    "dashboard.kpi.openConnections": "Conexiuni deschise",
    "dashboard.kpi.onlineUsers": "Utilizatori online",
    "dashboard.kpi.onlineStreams": "Streamuri online",
    "dashboard.kpi.offlineStreams": "Streamuri offline",
    "dashboard.kpi.lines": "Linii",
    "dashboard.kpi.movies": "Filme",
    "dashboard.kpi.series": "Seriale",
    "dashboard.kpi.episodes": "Episoade",
    "dashboard.kpi.radioStations": "Posturi radio",
    "dashboard.kpi.subresellers": "Subreselleri",
    "dashboard.kpi.myAccount": "Contul meu",
    "dashboard.kpi.bandwidthInput": "Bandwidth intrare",
    "dashboard.kpi.bandwidthOutput": "Bandwidth ieșire",
    "dashboard.kpi.channels": "Canale",
    "dashboard.kpi.servers": "Servere",
    "dashboard.kpi.resellers": "Reselleri",
    "dashboard.kpi.restreamUrls": "URL-uri restream",
    "dashboard.kpi.ipPoolActive": "IP Pool active",
    "dashboard.hint.active": "{count} active",
    "dashboard.hint.serverHealth": "{online} online / {offline} offline",
    "dashboard.lb.openSettings": "Deschide setările LB",
    "dashboard.lb.noNodes": "Nu există noduri LB înregistrate",
    "dashboard.lb.openServersConfig": "Click pentru a deschide configurarea serverelor",
    "dashboard.lb.connections": "Conexiuni",
    "dashboard.lb.users": "Utilizatori",
    "dashboard.lb.online": "online",
    "dashboard.lb.offline": "offline",
    "dashboard.lb.onlineHeartbeat": "Heartbeat online OK",
    "dashboard.lb.offlineHeartbeat": "Offline / heartbeat lipsă",
    "dashboard.usersOverview": "Prezentare utilizatori",
    "dashboard.tabs.expiring": "Linii care expiră",
    "dashboard.tabs.expired": "Linii expirate",
    "dashboard.tabs.trial": "Linii trial",
    "dashboard.tabs.restreaming": "Linii restreaming",
    "dashboard.table.status": "Status",
    "dashboard.table.type": "Tip",
    "dashboard.table.notes": "Note",
    "dashboard.table.username": "Utilizator",
    "dashboard.table.expiration": "Expirare",
    "dashboard.table.owner": "Owner",
    "dashboard.table.action": "Acțiune",
    "dashboard.table.edit": "Editează",
    "dashboard.table.noLinesInCategory": "Nu există linii în această categorie.",
    "dashboard.sort.expirationAsc": "Sortează expirarea crescător",
    "dashboard.sort.expirationDesc": "Sortează expirarea descrescător",
    "dashboard.sort.asc": "Sortează crescător",
    "dashboard.sort.desc": "Sortează descrescător",
    "dashboard.note.expired": "expirat",
    "dashboard.note.expiringNow": "expiră acum",
    "dashboard.note.hoursLeft": "{hours}h rămase",
    "dashboard.lineType.demo": "DEMO",
    "dashboard.lineType.paid": "PAID",
    "dashboard.owner.system": "Sistem",
    "dashboard.expiration.expired": "Expirat",
    "dashboard.expiration.hoursLeft": "{hours} ore rămase",
    "dashboard.latest.title": "Ultimele filme și seriale",
    "dashboard.latest.movies": "Ultimele 5 filme",
    "dashboard.latest.series": "Ultimele 5 seriale",
    "dashboard.latest.poster": "Poster",
    "dashboard.latest.itemTitle": "Titlu",
    "dashboard.latest.description": "Descriere",
    "dashboard.latest.noMovies": "Nu s-au găsit filme.",
    "dashboard.latest.noSeries": "Nu s-au găsit seriale.",
    "dashboard.latest.noTmdbDescription": "Fără descriere TMDB",
    "dashboard.latest.genreRating": "Gen: {genres} | Rating: {rating}"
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
