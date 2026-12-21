import { useEffect, useMemo, useRef, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { deliveryNodeNumericId, deliveryServerOptionId, isDeliveryServer } from "../lib/deliveryNodes";
import { getRole } from "../lib/auth";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { useI18n } from "../i18n";

type VodWizardTab = "details" | "information" | "advanced" | "server";
type VodMovieStatus = "ACTIVE" | "DISABLED";
type VodPageMode = "list" | "editor" | "import_multiple";
type VodFileBrowserPurpose = "movie_file" | "import_root";

type Bouquet = {
  id: number;
  name: string;
  content_type: "live" | "vod" | "series" | "radio";
  status: "active" | "disabled";
};

type Category = {
  id: number;
  name: string;
  type: "live" | "vod" | "series" | "radio";
  status: "active" | "disabled";
};

type StreamListItem = {
  id: number;
  name: string;
  stream_type: string;
  bouquet_id: number;
  bouquet_name: string;
  status: "active" | "disabled";
  logo_url: string;
  epg_id: string;
  notes: string;
  source_count: number;
  runtime_viewer_count: number;
};

type StreamSource = {
  source_url: string;
  priority: number;
  is_active: boolean;
  source_type: "http" | "https" | "udp" | "rtmp" | "rtp" | "ts";
};

type StreamSettings = {
  delivery_mode: "direct" | "hls" | "pts" | "ts";
  ffmpeg_profile_id?: string;
  on_demand: boolean;
  use_cache: boolean;
  restart_on_fail: boolean;
  scheduled_restart_enabled: boolean;
  scheduled_restart_time?: string;
  probe_timeout_sec: number;
  read_timeout_sec: number;
  user_agent?: string;
  http_referrer?: string;
  custom_headers_json?: Record<string, string>;
};

type StreamNode = {
  node_id: number;
  role: "primary" | "backup";
  is_enabled: boolean;
};

type ServerNode = {
  id: string;
  name: string;
  role: "MAIN" | "LB";
  delivery_node_id?: number;
};

type FFmpegProfileRef = {
  id: string;
  name: string;
  options?: {
    id?: string;
    label?: string;
    arg?: string;
    value?: string;
    enabled?: boolean;
    phase?: string;
  }[];
};

type VodTMDBItem = {
  tmdb_id: number;
  title?: string;
  name?: string;
  overview?: string;
  vote_average?: number;
  release_date?: string;
  first_air_date?: string;
  poster_url?: string;
  backdrop_url?: string;
};

type VodFileBrowserEntry = {
  name: string;
  path: string;
  is_dir: boolean;
};

type VodFileBrowserResponse = {
  scope: string;
  path: string;
  parent: string;
  entries: VodFileBrowserEntry[];
};

type VodImportTMDBCandidate = {
  tmdb_id: number;
  title: string;
  release_date: string;
  year: number;
  score: number;
  poster_url?: string;
};

type VodImportPreviewItem = {
  id: string;
  folder_name: string;
  folder_path: string;
  file_name: string;
  file_path: string;
  inferred_title: string;
  inferred_year: number;
  selected: boolean;
  selected_tmdb_id: number;
  candidates: VodImportTMDBCandidate[];
  best_title?: string;
  best_release_date?: string;
};

type VodImportApplyResponse = {
  created: number;
  updated: number;
  skipped: number;
  errors: Array<{ file_path?: string; error?: string }>;
};

type VodImportManualSearchState = {
  enabled: boolean;
  query: string;
  busy: boolean;
  items: VodImportTMDBCandidate[];
  error?: string;
};

type VodTMDBDetailsResponse = {
  status: string;
  tmdb_id: number;
  media_type: string;
  title: string;
  overview: string;
  release_date: string;
  runtime: number;
  vote_average: number;
  poster_url: string;
  backdrop_url: string;
  genres: string;
  country: string;
  director: string;
  youtube_trailer: string;
  language?: string;
};

type VodMetadata = {
  schema?: string;
  category_type?: string;
  category_id?: number;
  add_to_bouquets?: string;
  notes_text?: string;
  tmdb_id?: string;
  tmdb_results?: string;
  backdrop_url?: string;
  plot?: string;
  cost?: string;
  director?: string;
  release_date?: string;
  youtube_trailer?: string;
  country?: string;
  genres?: string;
  runtime?: string;
  rating?: string;
  direct_source?: boolean;
  subtitle_location?: string;
  transcoding_profile?: string;
  target_container?: string;
  selected_servers?: string[];
  process_movie?: boolean;
  tmdb_language?: string;
  source_scope?: string;
};

type VodMovieRow = {
  id: number;
  stream_id: number;
  name: string;
  bouquet: string;
  clients: number;
  status: VodMovieStatus;
  source_url: string;
  poster_url: string;
  backdrop_url: string;
  description: string;
  actors: string;
  tmdb_id: string;
  release_date: string;
  runtime: string;
  rating: string;
  genres: string;
  director: string;
  notes_raw: string;
};
type VodSortKey = "id" | "name" | "bouquet" | "clients" | "status";
type VodSortDirection = "asc" | "desc";

type VodViewerItem = {
  line_id: number;
  username: string;
  ip: string;
  isp?: string;
  asn: number;
  active_sessions: number;
};

type VodEditorState = {
  tmdb_id: string;
  movie_name: string;
  tmdb_results: string;
  movie_path_url: string;
  category_type: string;
  add_to_bouquets: string;
  notes: string;
  poster_url: string;
  backdrop_url: string;
  plot: string;
  cost: string;
  director: string;
  release_date: string;
  youtube_trailer: string;
  country: string;
  genres: string;
  runtime: string;
  rating: string;
  direct_source: boolean;
  subtitle_location: string;
  transcoding_profile: string;
  target_container: string;
  selected_servers: string[];
  process_movie: boolean;
  bouquet_id: number | "";
  tmdb_language: string;
  source_scope: string;
};

const CONTENT_TYPE_OPTIONS = [
  { value: "live", label: "Live" },
  { value: "vod", label: "VOD" },
  { value: "series", label: "Series" },
  { value: "radio", label: "Radio" }
];

const emptyEditor: VodEditorState = {
  tmdb_id: "",
  movie_name: "",
  tmdb_results: "",
  movie_path_url: "",
  category_type: "vod",
  add_to_bouquets: "",
  notes: "",
  poster_url: "",
  backdrop_url: "",
  plot: "",
  cost: "",
  director: "",
  release_date: "",
  youtube_trailer: "",
  country: "",
  genres: "",
  runtime: "",
  rating: "",
  direct_source: true,
  subtitle_location: "",
  transcoding_profile: "Transcoding Disabled",
  target_container: "mp4",
  selected_servers: [],
  process_movie: true,
  bouquet_id: "",
  tmdb_language: "en-US",
  source_scope: "main"
};

function parseVodMetadata(raw: string): VodMetadata {
  const input = String(raw || "").trim();
  if (!input) return {};
  try {
    const parsed = JSON.parse(input) as VodMetadata;
    if (parsed && typeof parsed === "object") return parsed;
    return {};
  } catch {
    return { notes_text: input };
  }
}

function buildVodMetadata(editor: VodEditorState): string {
  const payload: VodMetadata = {
    schema: "kalyx_vod_v1",
    category_type: editor.category_type || "",
    category_id: Number.isFinite(Number(editor.category_type)) ? Number(editor.category_type) : undefined,
    add_to_bouquets: editor.add_to_bouquets || "",
    notes_text: editor.notes || "",
    tmdb_id: editor.tmdb_id || "",
    tmdb_results: editor.tmdb_results || "",
    backdrop_url: editor.backdrop_url || "",
    plot: editor.plot || "",
    cost: editor.cost || "",
    director: editor.director || "",
    release_date: editor.release_date || "",
    youtube_trailer: editor.youtube_trailer || "",
    country: editor.country || "",
    genres: editor.genres || "",
    runtime: editor.runtime || "",
    rating: editor.rating || "",
    direct_source: editor.direct_source,
    subtitle_location: editor.subtitle_location || "",
    transcoding_profile: editor.transcoding_profile || "",
    target_container: editor.target_container || "mp4",
    selected_servers: editor.selected_servers || [],
    process_movie: editor.process_movie,
    tmdb_language: editor.tmdb_language || "en-US",
    source_scope: editor.source_scope || "main"
  };
  return JSON.stringify(payload);
}

function inferSourceType(url: string): "http" | "https" | "udp" | "rtmp" | "rtp" | "ts" {
  const v = String(url || "").trim().toLowerCase();
  if (v.startsWith("https://")) return "https";
  if (v.startsWith("http://")) return "http";
  if (v.startsWith("udp://")) return "udp";
  if (v.startsWith("rtmp://")) return "rtmp";
  if (v.startsWith("rtp://")) return "rtp";
  return "ts";
}

function isLocalFilesystemPath(value: string): boolean {
  const v = String(value || "").trim();
  if (!v) return false;
  if (v.startsWith("/")) return true;
  if (/^[a-zA-Z]:[\\/]/.test(v)) return true;
  return false;
}

const VIDEO_FILE_EXTENSIONS = new Set([
  "mp4",
  "mkv",
  "ts",
  "m2ts",
  "mov",
  "avi",
  "mpg",
  "mpeg",
  "wmv",
  "flv",
  "webm"
]);

const VOD_IMPORT_SCAN_MAX_FILES = 5000;
const VOD_IMPORT_APPLY_BATCH_SIZE = 40;

function fileExtensionOf(name: string): string {
  const v = String(name || "").trim().toLowerCase();
  const idx = v.lastIndexOf(".");
  if (idx <= 0 || idx === v.length - 1) return "";
  return v.slice(idx + 1);
}

function isVideoFileName(name: string): boolean {
  return VIDEO_FILE_EXTENSIONS.has(fileExtensionOf(name));
}

function normalizeMovieText(value: string): string {
  return String(value || "")
    .toLowerCase()
    .replace(/\.[a-z0-9]{2,5}$/i, "")
    .replace(/[\[\]\(\)\{\}_\-\.]+/g, " ")
    .replace(/\b(1080p|720p|2160p|4k|x264|x265|h264|h265|hevc|bluray|brrip|webrip|web-dl|hdrip|dvdrip|aac|dts|yify|rarbg)\b/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

function inferMovieTitleYearFromFilePath(pathValue: string): { title: string; year: number | null } {
  const filename = String(pathValue || "").split("/").pop() || "";
  const raw = filename.trim();
  const yearMatch = raw.match(/\b(19\d{2}|20\d{2})\b/);
  const year = yearMatch ? Number(yearMatch[1]) : null;
  let title = raw
    .replace(/\.[a-z0-9]{2,5}$/i, "")
    .replace(/[\[\]\(\)\{\}_\-\.]+/g, " ")
    .replace(/\b(1080p|720p|2160p|4k|x264|x265|h264|h265|hevc|bluray|brrip|webrip|web-dl|hdrip|dvdrip|aac|dts|yify|rarbg)\b/gi, " ")
    .replace(/\s+/g, " ")
    .trim();
  if (yearMatch) {
    title = title.replace(new RegExp(`\\b${yearMatch[1]}\\b`, "g"), " ").replace(/\s+/g, " ").trim();
  }
  return { title, year };
}

function scoreTMDBCandidate(candidate: VodTMDBItem, expectedTitle: string, expectedYear: number | null): number {
  const candidateTitle = normalizeMovieText(String(candidate.title || candidate.name || ""));
  const q = normalizeMovieText(expectedTitle);
  let score = 0;
  if (!candidateTitle || !q) return score;

  if (candidateTitle === q) score += 1000;
  else if (candidateTitle.startsWith(q)) score += 700;
  else if (candidateTitle.includes(q)) score += 500;

  const qTokens = new Set(q.split(" ").filter(Boolean));
  const cTokens = new Set(candidateTitle.split(" ").filter(Boolean));
  let overlap = 0;
  for (const token of qTokens) {
    if (cTokens.has(token)) overlap += 1;
  }
  score += overlap * 80;

  if (expectedYear != null) {
    const d = String(candidate.release_date || candidate.first_air_date || "");
    const y = Number(d.slice(0, 4));
    if (Number.isFinite(y) && y > 1900) {
      if (y === expectedYear) score += 600;
      else if (Math.abs(y - expectedYear) === 1) score += 250;
      else if (Math.abs(y - expectedYear) === 2) score += 120;
    }
  }
  return score;
}

function tmdbResultYear(item: VodTMDBItem): string {
  const raw = String(item.release_date || item.first_air_date || "").trim();
  if (raw.length >= 4) return raw.slice(0, 4);
  return "";
}

function tmdbResultTitle(item: VodTMDBItem): string {
  return String(item.title || item.name || item.tmdb_id || "").trim();
}

function parseTMDBMovieIDFromText(raw: string): number {
  const value = String(raw || "").trim();
  if (!value) return 0;
  if (/^\d{2,12}$/.test(value)) return Number(value);
  const patterns = [/themoviedb\.org\/movie\/(\d+)/i, /\bmovie\/(\d+)\b/i];
  for (const re of patterns) {
    const match = value.match(re);
    if (match?.[1]) return Number(match[1]);
  }
  return 0;
}

function parseTMDBReferenceFromText(raw: string): { id: number; media_type: "movie" | "tv" } | null {
  const value = String(raw || "").trim();
  if (!value) return null;
  if (/^\d{2,12}$/.test(value)) return { id: Number(value), media_type: "movie" };
  const patterns: Array<{ re: RegExp; media_type: "movie" | "tv" }> = [
    { re: /themoviedb\.org\/movie\/(\d+)/i, media_type: "movie" },
    { re: /\bmovie\/(\d+)\b/i, media_type: "movie" },
    { re: /themoviedb\.org\/tv\/(\d+)/i, media_type: "tv" },
    { re: /\btv\/(\d+)\b/i, media_type: "tv" }
  ];
  for (const pattern of patterns) {
    const match = value.match(pattern.re);
    if (match?.[1]) return { id: Number(match[1]), media_type: pattern.media_type };
  }
  return null;
}

const TMDB_LANGUAGE_OPTIONS = [
  { value: "ro-RO", label: "Romana (ro-RO)" },
  { value: "en-US", label: "English (en-US)" },
  { value: "it-IT", label: "Italiano (it-IT)" },
  { value: "es-ES", label: "Espanol (es-ES)" },
  { value: "de-DE", label: "Deutsch (de-DE)" },
  { value: "fr-FR", label: "Francais (fr-FR)" },
  { value: "tr-TR", label: "Turkce (tr-TR)" }
];

const FILE_BROWSER_LOCATIONS = [
  { path: "/home", label: "/home" },
  { path: "/home2", label: "/home2" },
  { path: "/mnt", label: "/mnt" },
  { path: "/media", label: "/media" }
];
const TRANSCODING_DISABLED = "Transcoding Disabled";

function profileHasSubtitleOption(profile?: FFmpegProfileRef): boolean {
  const options = Array.isArray(profile?.options) ? profile.options : [];
  for (const opt of options) {
    if (opt?.enabled === false) continue;
    const hay = [opt?.id, opt?.label, opt?.arg, opt?.value]
      .map((v) => String(v || "").toLowerCase())
      .join(" ");
    if (!hay) continue;
    if (hay.includes("subtitles") || hay.includes("vf")) return true;
  }
  return false;
}

export default function VodPage() {
  const { t } = useI18n();
  const role = getRole();
  const isResellerViewOnly = role === "RESELLER" || role === "SUBRESELLER";
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const [mode, setMode] = useState<VodPageMode>("list");
  const [wizardTab, setWizardTab] = useState<VodWizardTab>("details");
  const [search, setSearch] = useState("");
  const [categoryFilter, setCategoryFilter] = useState("all");
  const [statusFilter, setStatusFilter] = useState<"all" | VodMovieStatus>("all");
  const [sortKey, setSortKey] = useState<VodSortKey>("id");
  const [sortDirection, setSortDirection] = useState<VodSortDirection>("desc");
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [movies, setMovies] = useState<VodMovieRow[]>([]);
  const [bulkDeleteStreamIDs, setBulkDeleteStreamIDs] = useState<number[]>([]);
  const [bouquets, setBouquets] = useState<Bouquet[]>([]);
  const [categories, setCategories] = useState<Category[]>([]);
  const [lbNodes, setLBNodes] = useState<ServerNode[]>([]);
  const [ffmpegProfiles, setFFmpegProfiles] = useState<FFmpegProfileRef[]>([]);
  const [selectedMovieID, setSelectedMovieID] = useState<number | null>(null);
  const [editor, setEditor] = useState<VodEditorState>({ ...emptyEditor });
  const [tmdbBusy, setTMDBBusy] = useState(false);
  const [tmdbItems, setTMDBItems] = useState<VodTMDBItem[]>([]);
  const [tmdbSelectedID, setTMDBSelectedID] = useState<number>(0);
  const [viewerDialog, setViewerDialog] = useState<{
    streamId: number;
    streamName: string;
    items: VodViewerItem[];
  } | null>(null);
  const [fileBrowserOpen, setFileBrowserOpen] = useState(false);
  const [fileBrowserPurpose, setFileBrowserPurpose] = useState<VodFileBrowserPurpose>("movie_file");
  const [fileBrowserBusy, setFileBrowserBusy] = useState(false);
  const [fileBrowserError, setFileBrowserError] = useState("");
  const [fileBrowserScope, setFileBrowserScope] = useState("main");
  const [fileBrowserPath, setFileBrowserPath] = useState("");
  const [fileBrowserParent, setFileBrowserParent] = useState("");
  const [fileBrowserEntries, setFileBrowserEntries] = useState<VodFileBrowserEntry[]>([]);
  const [fileBrowserSearch, setFileBrowserSearch] = useState("");
  const [importScope, setImportScope] = useState("main");
  const [importRootPath, setImportRootPath] = useState("/media");
  const [importLanguage, setImportLanguage] = useState("en-US");
  const [importBusy, setImportBusy] = useState(false);
  const [importRows, setImportRows] = useState<VodImportPreviewItem[]>([]);
  const [importSearch, setImportSearch] = useState("");
  const [importSummary, setImportSummary] = useState<{ created: number; updated: number; skipped: number; errors: Array<{ file_path?: string; error?: string }> } | null>(null);
  const [importManualSearchByRow, setImportManualSearchByRow] = useState<Record<string, VodImportManualSearchState>>({});
  const [importPosterPreview, setImportPosterPreview] = useState<{ posterURL: string; title: string; x: number; y: number } | null>(null);
  const importManualSearchTimersRef = useRef<Record<string, number>>({});
  const importManualSearchSeqRef = useRef<Record<string, number>>({});

  const selectedMovie = useMemo(
    () => movies.find((movie) => movie.id === selectedMovieID) ?? null,
    [movies, selectedMovieID]
  );

  const vodBouquets = useMemo(() => bouquets.filter((item) => item.content_type === "vod"), [bouquets]);
  const vodCategories = useMemo(() => categories.filter((item) => item.type === "vod"), [categories]);
  const fallbackCategoryNames = useMemo(() => {
    const fromMovies = movies.map((item) => String(item.bouquet || "").trim()).filter(Boolean);
    const fromBouquets = vodBouquets.map((item) => String(item.name || "").trim()).filter(Boolean);
    return Array.from(new Set([...fromMovies, ...fromBouquets]));
  }, [movies, vodBouquets]);
  const effectiveCategoryOptions = useMemo(
    () => (vodCategories.length ? vodCategories.map((item) => item.name) : fallbackCategoryNames),
    [vodCategories, fallbackCategoryNames]
  );
  const bouquetOptions = useMemo(() => vodBouquets.map((item) => item.name), [vodBouquets]);
  const fileBrowserScopeOptions = useMemo(
    () => [{ id: "main", name: "MAIN" }, ...lbNodes.filter((item) => String(item.role).toUpperCase() !== "MAIN").map((item) => ({ id: item.id, name: item.name }))],
    [lbNodes]
  );
  const visibleFileBrowserEntries = useMemo(() => {
    const q = String(fileBrowserSearch || "").trim().toLowerCase();
    const eligible = fileBrowserEntries.filter((entry) => entry.is_dir || isVideoFileName(entry.name));
    if (!q) return eligible;
    return eligible.filter((entry) => String(entry.name || "").toLowerCase().includes(q));
  }, [fileBrowserEntries, fileBrowserSearch]);
  const selectedTMDBItem = useMemo(
    () => tmdbItems.find((row) => Number(row.tmdb_id) === Number(tmdbSelectedID)) ?? null,
    [tmdbItems, tmdbSelectedID]
  );
  const ffmpegProfileByID = useMemo(
    () => new Map(ffmpegProfiles.map((profile) => [String(profile.id), profile])),
    [ffmpegProfiles]
  );
  const selectedTranscodingProfileSupportsSubtitles = useMemo(() => {
    const profileID = String(editor.transcoding_profile || "");
    if (!profileID || profileID === TRANSCODING_DISABLED) return false;
    return profileHasSubtitleOption(ffmpegProfileByID.get(profileID));
  }, [editor.transcoding_profile, ffmpegProfileByID]);
  const normalizeContentType = (value: string): string => {
    const v = String(value || "").trim().toLowerCase();
    if (v === "live" || v === "vod" || v === "series" || v === "radio") return v;
    return "vod";
  };
  const scopeLabelByID = useMemo(
    () => Object.fromEntries(fileBrowserScopeOptions.map((opt) => [opt.id, opt.name])),
    [fileBrowserScopeOptions]
  );
  const fileBrowserBreadcrumbs = useMemo(() => {
    const normalized = String(fileBrowserPath || "").trim();
    if (!normalized.startsWith("/")) return [];
    const parts = normalized.split("/").filter(Boolean);
    const out: Array<{ label: string; path: string }> = [{ label: "/", path: "/" }];
    let current = "";
    for (const part of parts) {
      current += `/${part}`;
      out.push({ label: part, path: current });
    }
    return out;
  }, [fileBrowserPath]);


  const filteredMovies = useMemo(() => {
    const q = search.trim().toLowerCase();
    const rows = movies.filter((movie) => {
      if (categoryFilter !== "all" && movie.bouquet !== categoryFilter) return false;
      if (statusFilter !== "all" && movie.status !== statusFilter) return false;
      if (!q) return true;
      return [movie.name, movie.bouquet, String(movie.id)].join(" ").toLowerCase().includes(q);
    });
    return rows.sort((a, b) => {
      const left: Record<VodSortKey, number | string> = {
        id: a.id,
        name: a.name,
        bouquet: a.bouquet,
        clients: a.clients,
        status: a.status
      };
      const right: Record<VodSortKey, number | string> = {
        id: b.id,
        name: b.name,
        bouquet: b.bouquet,
        clients: b.clients,
        status: b.status
      };
      const lv = left[sortKey];
      const rv = right[sortKey];
      let cmp = 0;
      if (typeof lv === "number" && typeof rv === "number") {
        cmp = lv - rv;
      } else {
        cmp = String(lv).localeCompare(String(rv), undefined, { sensitivity: "base", numeric: true });
      }
      return sortDirection === "asc" ? cmp : -cmp;
    });
  }, [movies, search, categoryFilter, statusFilter, sortKey, sortDirection]);

  const filteredImportRows = useMemo(() => {
    const q = importSearch.trim().toLowerCase();
    if (!q) return importRows;
    return importRows.filter((row) =>
      [row.folder_name, row.file_name, row.file_path, row.inferred_title, row.best_title]
        .join(" ")
        .toLowerCase()
        .includes(q)
    );
  }, [importRows, importSearch]);

  const bulkDeleteSelectedSet = useMemo(() => new Set(bulkDeleteStreamIDs), [bulkDeleteStreamIDs]);
  const filteredStreamIDs = useMemo(() => filteredMovies.map((movie) => Number(movie.stream_id || 0)).filter((id) => id > 0), [filteredMovies]);
  const selectedFilteredCount = useMemo(
    () => filteredStreamIDs.filter((id) => bulkDeleteSelectedSet.has(id)).length,
    [filteredStreamIDs, bulkDeleteSelectedSet]
  );

  useEffect(() => {
    return () => {
      const timers = importManualSearchTimersRef.current || {};
      for (const key of Object.keys(timers)) {
        window.clearTimeout(timers[key]);
      }
    };
  }, []);

  useEffect(() => {
    const valid = new Set(movies.map((item) => Number(item.stream_id || 0)).filter((id) => id > 0));
    setBulkDeleteStreamIDs((prev) => prev.filter((id) => valid.has(id)));
  }, [movies]);

  const toggleSort = (key: VodSortKey) => {
    if (sortKey === key) {
      setSortDirection((prev) => (prev === "asc" ? "desc" : "asc"));
      return;
    }
    setSortKey(key);
    setSortDirection("asc");
  };

  const sortArrow = (key: VodSortKey) => {
    if (sortKey !== key) return "↕";
    return sortDirection === "asc" ? "↑" : "↓";
  };

  const updateEditor = (patch: Partial<VodEditorState>) => setEditor((prev) => ({ ...prev, ...patch }));

  const loadFileBrowser = async (scope: string, browsePath?: string) => {
    try {
      setFileBrowserBusy(true);
      setFileBrowserError("");
      const resp = await apiPost<VodFileBrowserResponse>("/api/admin/vod/file-browser", {
        scope,
        path: String(browsePath || "").trim()
      });
      setFileBrowserScope(String(resp.scope || scope || "main"));
      setFileBrowserPath(String(resp.path || ""));
      setFileBrowserParent(String(resp.parent || ""));
      setFileBrowserEntries(Array.isArray(resp.entries) ? resp.entries : []);
    } catch (err) {
      setFileBrowserError(err instanceof Error ? err.message : "Failed to list files.");
    } finally {
      setFileBrowserBusy(false);
    }
  };

  const openFileBrowser = async (purpose: VodFileBrowserPurpose, preferredScope?: string, preferredPath?: string) => {
    const scope =
      String(
        preferredScope ||
          (purpose === "import_root" ? importScope : editor.source_scope || editor.selected_servers[0]) ||
          "main"
      );
    setFileBrowserOpen(true);
    setFileBrowserPurpose(purpose);
    setFileBrowserSearch("");
    await loadFileBrowser(scope, String(preferredPath || "").trim());
  };

  const chooseFileFromBrowser = (entry: VodFileBrowserEntry) => {
    const inferred = inferMovieTitleYearFromFilePath(entry.path);
    updateEditor({
      movie_path_url: entry.path,
      movie_name: inferred.title || editor.movie_name,
      tmdb_results: inferred.title || editor.tmdb_results,
      source_scope: String(fileBrowserScope || "main")
    });
    if (String(fileBrowserScope).startsWith("lb:")) {
      const scopeID = String(fileBrowserScope);
      if (!editor.selected_servers.includes(scopeID)) {
        updateEditor({ selected_servers: [...editor.selected_servers, scopeID] });
      }
    }
    setFileBrowserOpen(false);
    if (inferred.title) {
      void searchTMDB(inferred.title, inferred.year);
    }
  };

  const chooseImportRootFromBrowser = (entry: VodFileBrowserEntry) => {
    const folderPath = entry.is_dir ? entry.path : fileBrowserPath;
    if (!folderPath) return;
    setImportRootPath(folderPath);
    setImportScope(String(fileBrowserScope || "main"));
    setFileBrowserOpen(false);
  };

  const loadAll = async () => {
    try {
      setLoading(true);
      setError("");
      const [streamsResp, bouquetsResp] = await Promise.all([
        apiGet<{ items: StreamListItem[] }>("/api/streams?include_disabled=1"),
        apiGet<{ items: Bouquet[] }>("/api/bouquets?include_disabled=1")
      ]);
      let categoriesItems: Category[] = [];
      try {
        const categoriesResp = await apiGet<{ items: Category[] }>("/api/categories?include_disabled=1");
        categoriesItems = Array.isArray(categoriesResp.items) ? categoriesResp.items : [];
      } catch {
        categoriesItems = [];
      }

      const allBouquets = Array.isArray(bouquetsResp.items) ? bouquetsResp.items : [];
      const allCategories = categoriesItems;
      const vodBouquetByID = new Map<number, Bouquet>();
      for (const item of allBouquets) {
        if (item.content_type === "vod") vodBouquetByID.set(item.id, item);
      }

      const streamRows = Array.isArray(streamsResp.items) ? streamsResp.items : [];
      const nextMovies: VodMovieRow[] = streamRows
        .filter((row) => {
          if (!vodBouquetByID.has(row.bouquet_id)) return false;
          const kind = String(row.stream_type || "").toLowerCase();
          return kind === "direct_source" || kind === "ts_source" || kind === "live";
        })
        .map((row) => {
          const meta = parseVodMetadata(row.notes);
          return {
            id: row.id,
            stream_id: row.id,
            name: row.name,
            bouquet: String(vodBouquetByID.get(row.bouquet_id)?.name || row.bouquet_name || "VOD").trim(),
            clients: Number(row.runtime_viewer_count || 0),
            status: String(row.status).toLowerCase() === "active" ? "ACTIVE" : "DISABLED",
            source_url: "",
            poster_url: String(row.logo_url || ""),
            backdrop_url: String(meta.backdrop_url || ""),
            description: String(meta.plot || meta.notes_text || "No info"),
            actors: "No info",
            tmdb_id: String(meta.tmdb_id || row.epg_id || ""),
            release_date: String(meta.release_date || ""),
            runtime: String(meta.runtime || ""),
            rating: String(meta.rating || ""),
            genres: String(meta.genres || ""),
            director: String(meta.director || ""),
            notes_raw: String(row.notes || "")
          };
        });

      setBouquets(allBouquets);
      setCategories(allCategories);
      setMovies(nextMovies);
      if (!selectedMovieID && nextMovies[0]) {
        setSelectedMovieID(nextMovies[0].id);
      }

      try {
        const [serversResp, ffResp] = await Promise.all([
          apiGet<{ items: ServerNode[] }>("/api/admin/servers"),
          apiGet<{ profiles: FFmpegProfileRef[] }>("/api/admin/tools/ffmpeg/profiles")
        ]);
        setLBNodes(
          (Array.isArray(serversResp.items) ? serversResp.items : [])
            .filter((item) => isDeliveryServer(item))
            .map((item) => ({ ...item, id: deliveryServerOptionId(item) }))
        );
        setFFmpegProfiles(Array.isArray(ffResp.profiles) ? ffResp.profiles : []);
      } catch {
        setLBNodes([]);
        setFFmpegProfiles([]);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.loadData"));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadAll();
  }, []);

  useEffect(() => {
    if (isResellerViewOnly && mode !== "list") {
      setMode("list");
    }
  }, [isResellerViewOnly, mode]);

  const openMovie = async (movie: VodMovieRow) => {
    if (isResellerViewOnly) return;
    try {
      setLoading(true);
      setError("");
      const details = await apiGet<{
        stream: {
          id: number;
          name: string;
          stream_type: string;
          bouquet_id: number;
          status: "active" | "disabled";
          logo_url: string;
          epg_id: string;
          notes: string;
        };
        sources: StreamSource[];
        settings: StreamSettings;
        nodes: StreamNode[];
      }>(`/api/streams/${movie.stream_id}`);
      const meta = parseVodMetadata(details.stream.notes);
      const firstSource = (details.sources || []).find((item) => item.is_active) ?? details.sources?.[0];
      const selectedServers = (details.nodes || []).map((item) => `lb:${item.node_id}`);
      const categoryType = String(meta.category_type || "vod").trim();
      const matchedCategory = vodCategories.find((item) => item.name === categoryType);
      const matchedBouquet = vodBouquets.find((item) => item.id === details.stream.bouquet_id);
      const profileID = String(meta.transcoding_profile || details.settings?.ffmpeg_profile_id || TRANSCODING_DISABLED);
      const hasTranscodingProfile = Boolean(profileID && profileID !== TRANSCODING_DISABLED);
      setEditor({
        ...emptyEditor,
        tmdb_id: String(meta.tmdb_id || details.stream.epg_id || ""),
        movie_name: String(details.stream.name || ""),
        tmdb_results: String(meta.tmdb_results || details.stream.name || ""),
        movie_path_url: String(firstSource?.source_url || ""),
        category_type: normalizeContentType(categoryType || String(matchedCategory?.name || "vod")),
        add_to_bouquets: String(meta.add_to_bouquets || matchedBouquet?.name || ""),
        notes: String(meta.notes_text || ""),
        poster_url: String(details.stream.logo_url || ""),
        backdrop_url: String(meta.backdrop_url || ""),
        plot: String(meta.plot || ""),
        cost: String(meta.cost || ""),
        director: String(meta.director || ""),
        release_date: String(meta.release_date || ""),
        youtube_trailer: String(meta.youtube_trailer || ""),
        country: String(meta.country || ""),
        genres: String(meta.genres || ""),
        runtime: String(meta.runtime || ""),
        rating: String(meta.rating || ""),
        direct_source: !hasTranscodingProfile && Boolean(meta.direct_source ?? true),
        subtitle_location: String(meta.subtitle_location || ""),
        transcoding_profile: profileID,
        target_container: String(meta.target_container || "mp4"),
        selected_servers: selectedServers,
        process_movie: Boolean(meta.process_movie ?? true),
        bouquet_id: Number(details.stream.bouquet_id || 0) || "",
        tmdb_language: String(meta.tmdb_language || "en-US"),
        source_scope: String(meta.source_scope || selectedServers[0] || "main")
      });
      setTMDBItems([]);
      setTMDBSelectedID(0);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.openStream"));
      return;
    } finally {
      setLoading(false);
    }
    setSelectedMovieID(movie.id);
    setMode("editor");
    setWizardTab("details");
  };

  const startNewMovie = () => {
    if (isResellerViewOnly) return;
    setSelectedMovieID(null);
    setEditor({ ...emptyEditor });
    setTMDBItems([]);
    setTMDBSelectedID(0);
    setMode("editor");
    setWizardTab("details");
  };

  const startImportMultiple = () => {
    if (isResellerViewOnly) return;
    setMode("import_multiple");
    setError("");
    setImportSummary(null);
    setImportManualSearchByRow({});
    if (!importScope) setImportScope("main");
    if (!importRootPath) setImportRootPath("/media");
  };

  const scanImportMultiple = async () => {
    if (!String(importRootPath || "").trim()) {
      setError(t("vod.errors.rootFolderRequired"));
      return;
    }
    try {
      setImportBusy(true);
      setError("");
      setImportSummary(null);
      const resp = await apiPost<{ items: VodImportPreviewItem[] }>("/api/admin/vod/import-multiple/scan", {
        scope: String(importScope || "main"),
        root_path: String(importRootPath || "").trim(),
        language: String(importLanguage || "en-US"),
        max_files: VOD_IMPORT_SCAN_MAX_FILES
      });
      setImportRows(Array.isArray(resp.items) ? resp.items : []);
      setImportManualSearchByRow({});
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.scanFolders"));
    } finally {
      setImportBusy(false);
    }
  };

  const toggleImportSelectAll = (selected: boolean) => {
    setImportRows((old) => old.map((row) => ({ ...row, selected })));
  };

  const toggleImportRow = (id: string, selected: boolean) => {
    setImportRows((old) => old.map((row) => (row.id === id ? { ...row, selected } : row)));
  };

  const setImportRowTMDBID = (id: string, tmdbID: number) => {
    setImportRows((old) => old.map((row) => (row.id === id ? { ...row, selected_tmdb_id: tmdbID } : row)));
  };

  const importCandidateLabel = (cand: VodImportTMDBCandidate) => {
    return `${cand.title || cand.tmdb_id}${cand.year > 0 ? ` (${cand.year})` : ""}${Number.isFinite(Number(cand.score)) ? ` - ${cand.score}%` : ""}`;
  };

  const getSelectedImportCandidate = (row: VodImportPreviewItem): VodImportTMDBCandidate | null => {
    const selectedID = Number(row.selected_tmdb_id || 0);
    if (selectedID > 0) {
      const fromRow = (row.candidates || []).find((cand) => Number(cand.tmdb_id) === selectedID);
      if (fromRow) return fromRow;
      const fromManual = (importManualSearchByRow[row.id]?.items || []).find((cand) => Number(cand.tmdb_id) === selectedID);
      if (fromManual) return fromManual;
    }
    if ((row.candidates || []).length > 0) return row.candidates[0];
    if (row.best_title) {
      const fallbackYear = Number(String(row.best_release_date || "").slice(0, 4));
      return {
        tmdb_id: 0,
        title: row.best_title,
        release_date: row.best_release_date || "",
        year: Number.isFinite(fallbackYear) ? fallbackYear : 0,
        score: 0
      };
    }
    return null;
  };

  const openImportPosterPreview = (posterURL: string, title: string, x: number, y: number) => {
    if (!String(posterURL || "").trim()) return;
    setImportPosterPreview({ posterURL, title, x: x + 16, y: y + 16 });
  };

  const updateImportPosterPreviewPosition = (x: number, y: number) => {
    setImportPosterPreview((prev) => (prev ? { ...prev, x: x + 16, y: y + 16 } : prev));
  };

  const closeImportPosterPreview = () => setImportPosterPreview(null);

  const runImportManualTMDBSearch = async (row: VodImportPreviewItem, rawQuery: string) => {
    const query = String(rawQuery || "").trim();
    const explicitTMDBID = parseTMDBMovieIDFromText(query);
    if (explicitTMDBID > 0) {
      setImportManualSearchByRow((old) => ({
        ...old,
        [row.id]: {
          ...(old[row.id] || { enabled: true, query: "" }),
          enabled: true,
          query,
          busy: true,
          items: old[row.id]?.items || [],
          error: ""
        }
      }));
      try {
        const details = await apiPost<VodTMDBDetailsResponse>("/api/admin/tools/tmdb/details", {
          tmdb_id: Number(explicitTMDBID),
          media_type: "movie",
          language: String(importLanguage || "en-US")
        });
        const y = Number(String(details.release_date || "").slice(0, 4));
        const mapped: VodImportTMDBCandidate = {
          tmdb_id: Number(details.tmdb_id || explicitTMDBID),
          title: String(details.title || explicitTMDBID),
          release_date: String(details.release_date || ""),
          year: Number.isFinite(y) ? y : 0,
          score: 100,
          poster_url: String(details.poster_url || "")
        };
        setImportManualSearchByRow((old) => ({
          ...old,
          [row.id]: {
            ...(old[row.id] || { enabled: true, query }),
            enabled: true,
            query,
            busy: false,
            items: [mapped],
            error: ""
          }
        }));
      } catch (err) {
        setImportManualSearchByRow((old) => ({
          ...old,
          [row.id]: {
            ...(old[row.id] || { enabled: true, query }),
            enabled: true,
            query,
            busy: false,
            items: [],
            error: err instanceof Error ? err.message : "TMDB lookup failed."
          }
        }));
      }
      return;
    }
    if (query.length < 2) {
      setImportManualSearchByRow((old) => ({
        ...old,
        [row.id]: {
          ...(old[row.id] || { enabled: true, query: "" }),
          enabled: true,
          query,
          busy: false,
          items: [],
          error: ""
        }
      }));
      return;
    }
    const nextSeq = Number(importManualSearchSeqRef.current[row.id] || 0) + 1;
    importManualSearchSeqRef.current[row.id] = nextSeq;
    setImportManualSearchByRow((old) => ({
      ...old,
      [row.id]: {
        ...(old[row.id] || { enabled: true, query: "" }),
        enabled: true,
        query,
        busy: true,
        items: old[row.id]?.items || [],
        error: ""
      }
    }));
    try {
      const resp = await apiPost<{ items: VodTMDBItem[] }>("/api/admin/tools/tmdb/search", {
        query,
        media_type: "movie",
        language: String(importLanguage || "en-US"),
        year: Number.isFinite(Number(row.inferred_year)) && Number(row.inferred_year) > 1900 ? Number(row.inferred_year) : undefined,
        include_adult: false
      });
      if (Number(importManualSearchSeqRef.current[row.id] || 0) !== nextSeq) return;
      const mapped = (Array.isArray(resp.items) ? resp.items : [])
        .map((item) => {
          const year = Number(tmdbResultYear(item));
          const score = Math.max(
            0,
            Math.min(100, scoreTMDBCandidate(item, query, Number.isFinite(Number(row.inferred_year)) ? Number(row.inferred_year) : null))
          );
          return {
            tmdb_id: Number(item.tmdb_id || 0),
            title: String(item.title || item.name || item.tmdb_id || ""),
            release_date: String(item.release_date || item.first_air_date || ""),
            year: Number.isFinite(year) ? year : 0,
            score,
            poster_url: String(item.poster_url || "")
          } as VodImportTMDBCandidate;
        })
        .filter((item) => Number(item.tmdb_id) > 0)
        .sort((a, b) => Number(b.score || 0) - Number(a.score || 0))
        .slice(0, 12);
      setImportManualSearchByRow((old) => ({
        ...old,
        [row.id]: {
          ...(old[row.id] || { enabled: true, query }),
          enabled: true,
          query,
          busy: false,
          items: mapped,
          error: ""
        }
      }));
    } catch (err) {
      if (Number(importManualSearchSeqRef.current[row.id] || 0) !== nextSeq) return;
      setImportManualSearchByRow((old) => ({
        ...old,
        [row.id]: {
          ...(old[row.id] || { enabled: true, query }),
          enabled: true,
          query,
          busy: false,
          items: [],
          error: err instanceof Error ? err.message : "TMDB manual search failed."
        }
      }));
    }
  };

  const toggleImportManualSearch = (rowID: string, enabled: boolean) => {
    setImportManualSearchByRow((old) => ({
      ...old,
      [rowID]: {
        ...(old[rowID] || { query: "", items: [] }),
        enabled,
        busy: false,
        error: enabled ? old[rowID]?.error || "" : "",
        query: enabled ? old[rowID]?.query || "" : "",
        items: enabled ? old[rowID]?.items || [] : []
      }
    }));
  };

  const queueImportManualSearch = (row: VodImportPreviewItem, query: string) => {
    const oldTimer = importManualSearchTimersRef.current[row.id];
    if (oldTimer) window.clearTimeout(oldTimer);
    setImportManualSearchByRow((old) => ({
      ...old,
      [row.id]: {
        ...(old[row.id] || { enabled: true, items: [] }),
        enabled: true,
        busy: query.trim().length >= 2,
        query,
        items: query.trim().length < 2 ? [] : old[row.id]?.items || [],
        error: ""
      }
    }));
    importManualSearchTimersRef.current[row.id] = window.setTimeout(() => {
      void runImportManualTMDBSearch(row, query);
    }, 280);
  };

  const selectManualImportCandidate = (rowID: string, cand: VodImportTMDBCandidate) => {
    setImportRows((old) =>
      old.map((row) => {
        if (row.id !== rowID) return row;
        const exists = (row.candidates || []).some((item) => Number(item.tmdb_id) === Number(cand.tmdb_id));
        return {
          ...row,
          selected_tmdb_id: Number(cand.tmdb_id),
          candidates: exists ? row.candidates : [...(row.candidates || []), cand]
        };
      })
    );
    setImportManualSearchByRow((old) => ({
      ...old,
      [rowID]: {
        ...(old[rowID] || { query: "", items: [] }),
        enabled: false,
        busy: false,
        error: ""
      }
    }));
  };

  const onImportRowTMDBSelect = (row: VodImportPreviewItem, value: number) => {
    if (value === -1) {
      toggleImportManualSearch(row.id, true);
      return;
    }
    setImportRowTMDBID(row.id, value);
    toggleImportManualSearch(row.id, false);
  };

  const applyImportMultiple = async () => {
    const selectedItems = importRows.filter((row) => row.selected);
    const selectedCount = selectedItems.length;
    if (selectedCount <= 0) {
      setError(t("vod.errors.selectAtLeastOneMovie"));
      return;
    }
    if (!(await showConfirmDialog(t("vod.confirm.importSelectedMovies", { count: selectedCount })))) return;
    try {
      setImportBusy(true);
      setError("");
      const summary: VodImportApplyResponse = {
        created: 0,
        updated: 0,
        skipped: 0,
        errors: []
      };
      for (let start = 0; start < selectedItems.length; start += VOD_IMPORT_APPLY_BATCH_SIZE) {
        const chunk = selectedItems.slice(start, start + VOD_IMPORT_APPLY_BATCH_SIZE);
        const resp = await apiPost<VodImportApplyResponse>("/api/admin/vod/import-multiple/apply", {
          scope: String(importScope || "main"),
          language: String(importLanguage || "en-US"),
          items: chunk.map((row) => ({
            id: row.id,
            folder_name: row.folder_name,
            folder_path: row.folder_path,
            file_name: row.file_name,
            file_path: row.file_path,
            inferred_title: row.inferred_title,
            inferred_year: row.inferred_year,
            selected: true,
            selected_tmdb_id: Number(row.selected_tmdb_id) || 0,
            best_title: row.best_title || "",
            best_release_date: row.best_release_date || ""
          }))
        });
        summary.created += Number(resp.created || 0);
        summary.updated += Number(resp.updated || 0);
        summary.skipped += Number(resp.skipped || 0);
        if (Array.isArray(resp.errors) && resp.errors.length > 0) {
          summary.errors.push(...resp.errors);
        }
        // Progressive summary helps users see that long imports are still running.
        setImportSummary({
          created: summary.created,
          updated: summary.updated,
          skipped: summary.skipped,
          errors: [...summary.errors]
        });
      }
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.importSelectedMovies"));
    } finally {
      setImportBusy(false);
    }
  };

  const goNext = () => {
    if (wizardTab === "details") setWizardTab("information");
    else if (wizardTab === "information") setWizardTab("advanced");
    else if (wizardTab === "advanced") setWizardTab("server");
  };

  const goPrevious = () => {
    if (wizardTab === "server") setWizardTab("advanced");
    else if (wizardTab === "advanced") setWizardTab("information");
    else if (wizardTab === "information") setWizardTab("details");
  };

  const saveDraft = async () => {
    if (!editor.movie_name.trim()) {
      setError(t("vod.errors.movieNameRequired"));
      return;
    }
    if (!editor.movie_path_url.trim()) {
      setError(t("vod.errors.moviePathRequired"));
      return;
    }
    if (!editor.bouquet_id || Number(editor.bouquet_id) <= 0) {
      setError(t("vod.errors.selectVodBouquet"));
      return;
    }
    setError("");
    const parsedNodes = (editor.selected_servers || [])
      .map((id) => Number(String(id).replace("lb:", "").trim()))
      .filter((id) => Number.isFinite(id) && id > 0);
    let uniqueNodes = Array.from(new Set(parsedNodes));
    if (isLocalFilesystemPath(editor.movie_path_url)) {
      const sourceScope = String(editor.source_scope || "").trim();
      let sourceNodeID = 0;
      if (sourceScope.startsWith("lb:")) {
        sourceNodeID = Number(sourceScope.replace("lb:", "").trim());
      } else if (!sourceScope || sourceScope === "main") {
        const mainNode = lbNodes.find((item) => String(item.role).toUpperCase() === "MAIN" || Number(item.delivery_node_id || 0) > 0);
        sourceNodeID = mainNode ? deliveryNodeNumericId(mainNode) : 0;
      } else {
        setError(t("vod.errors.localFileRequiresLb"));
        return;
      }
      if (!Number.isFinite(sourceNodeID) || sourceNodeID <= 0) {
        setError(t("vod.errors.invalidPathServer"));
        return;
      }
      // For local filesystem sources, force a single execution node to avoid random fails.
      uniqueNodes = [sourceNodeID];
    }
    const transcodingProfile = String(editor.transcoding_profile || TRANSCODING_DISABLED);
    const directSource = transcodingProfile === TRANSCODING_DISABLED;
    const subtitleLocation = selectedTranscodingProfileSupportsSubtitles ? String(editor.subtitle_location || "").trim() : "";
    const existingStatus =
      selectedMovieID != null
        ? (movies.find((item) => item.id === selectedMovieID)?.status === "DISABLED" ? "disabled" : "active")
        : "active";
    const payload = {
      name: editor.movie_name.trim(),
      stream_type: directSource ? "direct_source" : "ts_source",
      bouquet_id: Number(editor.bouquet_id),
      status: existingStatus,
      logo_url: editor.poster_url.trim(),
      epg_id: editor.tmdb_id.trim(),
      notes: buildVodMetadata({
        ...editor,
        direct_source: directSource,
        subtitle_location: subtitleLocation,
        transcoding_profile: transcodingProfile
      }),
      sources: [
        {
          source_url: editor.movie_path_url.trim(),
          priority: 1,
          is_active: true,
          source_type: inferSourceType(editor.movie_path_url)
        }
      ],
      settings: {
        delivery_mode: directSource ? "direct" : "hls",
        ffmpeg_profile_id:
          transcodingProfile && transcodingProfile !== TRANSCODING_DISABLED
            ? transcodingProfile
            : "",
        on_demand: true,
        use_cache: false,
        restart_on_fail: true,
        scheduled_restart_enabled: false,
        scheduled_restart_time: "",
        probe_timeout_sec: 5,
        read_timeout_sec: 10,
        user_agent: "",
        http_referrer: "",
        custom_headers_json: {}
      },
      nodes: uniqueNodes.map((nodeID, idx) => ({
        node_id: nodeID,
        role: idx === 0 ? "primary" : "backup",
        is_enabled: true
      }))
    };
    try {
      setSaving(true);
      if (selectedMovieID == null) {
        await apiPost("/api/streams", payload);
      } else {
        await apiPatch(`/api/streams/${selectedMovieID}`, payload);
      }
      await loadAll();
      if (selectedMovieID != null) {
        const current = movies.find((item) => item.id === selectedMovieID);
        if (current) await openMovie(current);
      } else {
        setMode("list");
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.save"));
    } finally {
      setSaving(false);
    }
  };

  const handleDirectSourceToggle = (checked: boolean) => {
    if (checked) {
      updateEditor({
        direct_source: true,
        transcoding_profile: TRANSCODING_DISABLED,
        subtitle_location: ""
      });
      return;
    }
    updateEditor({ direct_source: false });
  };

  const handleTranscodingProfileChange = (profileID: string) => {
    const normalized = String(profileID || TRANSCODING_DISABLED);
    const hasProfile = normalized !== TRANSCODING_DISABLED;
    const supportsSubtitles = hasProfile ? profileHasSubtitleOption(ffmpegProfileByID.get(normalized)) : false;
    updateEditor({
      transcoding_profile: normalized,
      direct_source: !hasProfile,
      subtitle_location: supportsSubtitles ? editor.subtitle_location : ""
    });
  };

  const deleteMovie = async (movie: VodMovieRow) => {
    if (!(await showConfirmDialog(t("vod.confirm.deleteMovie", { name: movie.name })))) return;
    try {
      setSaving(true);
      setError("");
      await apiDelete(`/api/streams/${movie.stream_id}`);
      if (selectedMovieID === movie.id) {
        setSelectedMovieID(null);
        setEditor({ ...emptyEditor });
      }
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.delete"));
    } finally {
      setSaving(false);
    }
  };

  const toggleBulkMovieSelection = (streamID: number, selected: boolean) => {
    const id = Number(streamID || 0);
    if (id <= 0) return;
    setBulkDeleteStreamIDs((prev) => {
      const set = new Set(prev);
      if (selected) set.add(id);
      else set.delete(id);
      return Array.from(set);
    });
  };

  const toggleBulkSelectAllFiltered = (selected: boolean) => {
    setBulkDeleteStreamIDs((prev) => {
      const set = new Set(prev);
      for (const id of filteredStreamIDs) {
        if (selected) set.add(id);
        else set.delete(id);
      }
      return Array.from(set);
    });
  };

  const runBulkDeleteMovies = async (streamIDs: number[], deleteAllFiltered: boolean) => {
    const ids = Array.from(new Set((streamIDs || []).map((id) => Number(id || 0)).filter((id) => id > 0)));
    if (ids.length <= 0) {
      setError(t("vod.errors.selectAtLeastOneMovie"));
      return;
    }
    const confirmText = deleteAllFiltered
      ? t("vod.confirm.deleteAllFilteredMovies", { count: ids.length })
      : t("vod.confirm.deleteSelectedMovies", { count: ids.length });
    if (!(await showConfirmDialog(confirmText))) return;
    try {
      setSaving(true);
      setError("");
      const resp = await apiPost<{
        matched: number;
        deleted: number;
        errors: Array<{ stream_id: number; error: string }>;
      }>("/api/admin/streams/bulk", {
        action: "delete",
        stream_ids: ids
      });
      const deletedSet = new Set(ids);
      if (selectedMovieID != null) {
        const selected = movies.find((item) => item.id === selectedMovieID);
        if (selected && deletedSet.has(Number(selected.stream_id || 0))) {
          setSelectedMovieID(null);
          setEditor({ ...emptyEditor });
        }
      }
      setBulkDeleteStreamIDs((prev) => prev.filter((id) => !deletedSet.has(id)));
      await loadAll();
      const errCount = Array.isArray(resp.errors) ? resp.errors.length : 0;
      if (errCount > 0) {
        setError(t("vod.errors.bulkDeletePartial", { deleted: Number(resp.deleted || 0), errors: errCount }));
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.delete"));
    } finally {
      setSaving(false);
    }
  };

  const toggleMovieStatus = async (movie: VodMovieRow) => {
    const next = movie.status === "ACTIVE" ? "disabled" : "active";
    const label = next === "disabled" ? t("vod.actions.disable") : t("vod.actions.enable");
    if (!(await showConfirmDialog(t("vod.confirm.toggleMovieStatus", { action: label, name: movie.name })))) return;
    try {
      setSaving(true);
      setError("");
      await apiPatch(`/api/streams/${movie.stream_id}`, { status: next });
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.toggleStatus"));
    } finally {
      setSaving(false);
    }
  };

  const openViewersDialog = async (movie: VodMovieRow) => {
    try {
      setLoading(true);
      setError("");
      const resp = await apiGet<{ items: VodViewerItem[] }>(`/api/streams/${movie.stream_id}/viewers`);
      setViewerDialog({
        streamId: movie.stream_id,
        streamName: movie.name,
        items: Array.isArray(resp.items) ? resp.items : []
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.loadViewers"));
    } finally {
      setLoading(false);
    }
  };

  const killViewerConnections = async (lineID: number) => {
    const ok = await showConfirmDialog(t("vod.confirm.killConnection"), t("vod.titles.killConnection"));
    if (!ok) return;
    try {
      setLoading(true);
      setError("");
      await apiPost(`/api/lines/${lineID}/kill`, {});
      await loadAll();
      if (viewerDialog) {
        const resp = await apiGet<{ items: VodViewerItem[] }>(`/api/streams/${viewerDialog.streamId}/viewers`);
        setViewerDialog({
          ...viewerDialog,
          items: Array.isArray(resp.items) ? resp.items : []
        });
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.killConnection"));
    } finally {
      setLoading(false);
    }
  };

  const searchTMDB = async (overrideQuery?: string, expectedYear?: number | null) => {
    const query = String(overrideQuery || editor.tmdb_results || editor.movie_name || "").trim();
    const explicitFromOverride = parseTMDBReferenceFromText(String(overrideQuery || "").trim());
    const explicitFromResults = parseTMDBReferenceFromText(String(editor.tmdb_results || "").trim());
    const explicitFromTMDBID = parseTMDBReferenceFromText(String(editor.tmdb_id || "").trim());
    const explicitRef = explicitFromOverride || explicitFromResults || explicitFromTMDBID;
    const shouldUseDirectID = Boolean(explicitFromOverride || explicitFromResults || (!query && explicitFromTMDBID));
    if (!query && !explicitRef) {
      setError(t("vod.errors.writeMovieTitleFirst"));
      return;
    }
    try {
      setTMDBBusy(true);
      setError("");
      if (shouldUseDirectID && explicitRef && Number.isFinite(Number(explicitRef.id)) && Number(explicitRef.id) > 0) {
        const details = await apiPost<VodTMDBDetailsResponse>("/api/admin/tools/tmdb/details", {
          tmdb_id: Number(explicitRef.id),
          media_type: String(explicitRef.media_type || "movie"),
          language: editor.tmdb_language || "en-US"
        });
        const exact: VodTMDBItem = {
          tmdb_id: Number(details.tmdb_id || explicitRef.id),
          title: String(details.title || ""),
          overview: String(details.overview || ""),
          vote_average: Number(details.vote_average || 0),
          release_date: String(details.release_date || ""),
          poster_url: String(details.poster_url || ""),
          backdrop_url: String(details.backdrop_url || "")
        };
        setTMDBItems([exact]);
        setTMDBSelectedID(Number(exact.tmdb_id || 0));
        updateEditor({
          tmdb_id: String(details.tmdb_id || explicitRef.id),
          movie_name: String(details.title || editor.movie_name || ""),
          tmdb_results: String(details.title || editor.tmdb_results || ""),
          plot: String(details.overview || editor.plot || ""),
          poster_url: String(details.poster_url || editor.poster_url || ""),
          backdrop_url: String(details.backdrop_url || editor.backdrop_url || ""),
          release_date: String(details.release_date || editor.release_date || ""),
          rating: Number.isFinite(Number(details.vote_average)) ? String(details.vote_average) : editor.rating,
          runtime: Number.isFinite(Number(details.runtime)) && Number(details.runtime) > 0 ? String(details.runtime) : editor.runtime,
          genres: String(details.genres || editor.genres || ""),
          director: String(details.director || editor.director || ""),
          country: String(details.country || editor.country || ""),
          youtube_trailer: String(details.youtube_trailer || editor.youtube_trailer || "")
        });
        return;
      }
      const primaryResp = await apiPost<{ items: VodTMDBItem[] }>("/api/admin/tools/tmdb/search", {
        query,
        media_type: "movie",
        language: editor.tmdb_language || "en-US",
        year: Number.isFinite(Number(expectedYear)) && Number(expectedYear) > 1900 ? Number(expectedYear) : undefined,
        include_adult: false
      });
      let items = Array.isArray(primaryResp.items) ? primaryResp.items : [];
      if (!items.length && Number.isFinite(Number(expectedYear)) && Number(expectedYear) > 1900) {
        const fallbackResp = await apiPost<{ items: VodTMDBItem[] }>("/api/admin/tools/tmdb/search", {
          query,
          media_type: "movie",
          language: editor.tmdb_language || "en-US",
          include_adult: false
        });
        items = Array.isArray(fallbackResp.items) ? fallbackResp.items : [];
      }
      items = items.slice().sort((a, b) => {
        const sa = scoreTMDBCandidate(a, query, expectedYear ?? null);
        const sb = scoreTMDBCandidate(b, query, expectedYear ?? null);
        return sb - sa;
      });
      setTMDBItems(items);
      setTMDBSelectedID(items[0]?.tmdb_id ?? 0);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("vod.errors.tmdbSearchFailed"));
    } finally {
      setTMDBBusy(false);
    }
  };

  const applyTMDBSelection = async () => {
    const item = tmdbItems.find((row) => Number(row.tmdb_id) === Number(tmdbSelectedID));
    if (!item) return;
    try {
      setTMDBBusy(true);
      setError("");
      const details = await apiPost<VodTMDBDetailsResponse>("/api/admin/tools/tmdb/details", {
        tmdb_id: Number(item.tmdb_id),
        media_type: "movie",
        language: editor.tmdb_language || "en-US"
      });
      updateEditor({
        tmdb_id: String(details.tmdb_id || item.tmdb_id || ""),
        movie_name: String(details.title || item.title || item.name || editor.movie_name || ""),
        tmdb_results: String(details.title || item.title || item.name || editor.tmdb_results || ""),
        plot: String(details.overview || item.overview || editor.plot || ""),
        poster_url: String(details.poster_url || item.poster_url || editor.poster_url || ""),
        backdrop_url: String(details.backdrop_url || item.backdrop_url || editor.backdrop_url || ""),
        release_date: String(details.release_date || item.release_date || item.first_air_date || editor.release_date || ""),
        rating: Number.isFinite(Number(details.vote_average))
          ? String(details.vote_average)
          : Number.isFinite(Number(item.vote_average))
            ? String(item.vote_average)
            : editor.rating,
        runtime: Number.isFinite(Number(details.runtime)) && Number(details.runtime) > 0 ? String(details.runtime) : editor.runtime,
        genres: String(details.genres || editor.genres || ""),
        director: String(details.director || editor.director || ""),
        country: String(details.country || editor.country || ""),
        youtube_trailer: String(details.youtube_trailer || editor.youtube_trailer || "")
      });
    } catch {
      updateEditor({
        tmdb_id: String(item.tmdb_id || ""),
        movie_name: String(item.title || item.name || editor.movie_name || ""),
        tmdb_results: String(item.title || item.name || editor.tmdb_results || ""),
        plot: String(item.overview || editor.plot || ""),
        poster_url: String(item.poster_url || editor.poster_url || ""),
        backdrop_url: String(item.backdrop_url || editor.backdrop_url || ""),
        release_date: String(item.release_date || item.first_air_date || editor.release_date || ""),
        rating: Number.isFinite(Number(item.vote_average)) ? String(item.vote_average) : editor.rating
      });
    } finally {
      setTMDBBusy(false);
    }
  };

  return (
    <>
      <PageHeader title={t("vod.title")} />
      <FilterBar>
        <button className={`btn ${mode === "list" ? "btn-primary" : "btn-secondary"}`} onClick={() => setMode("list")}>
          {t("vod.actions.viewMovies")}
        </button>
        {!isResellerViewOnly ? (
          <>
            <button className={`btn ${mode === "editor" ? "btn-primary" : "btn-secondary"}`} onClick={startNewMovie}>
              {t("vod.actions.addMovie")}
            </button>
            <button className={`btn ${mode === "import_multiple" ? "btn-primary" : "btn-secondary"}`} onClick={startImportMultiple}>
              {t("vod.actions.importMultiple")}
            </button>
          </>
        ) : null}
        <button className="btn btn-secondary" onClick={() => void loadAll()} disabled={loading || saving}>
          {t("vod.actions.refresh")}
        </button>
      </FilterBar>
      {error ? <p className="error-text">{error}</p> : null}

      {mode === "editor" && selectedMovie ? (
        <section className="card vod-preview-card">
          <div className="vod-preview-left">
            <img src={selectedMovie.poster_url || "https://via.placeholder.com/120x170?text=Poster"} alt={selectedMovie.name} className="vod-poster" />
            <div className="vod-meta-list">
              <small>{`Rating: ${selectedMovie.rating || "No info"}`}</small>
              <small>{`Duration: ${selectedMovie.runtime || "No info"}`}</small>
              <small>{`Release: ${selectedMovie.release_date || "No info"}`}</small>
              <small>{`Genre: ${selectedMovie.genres || "No info"}`}</small>
              <small>{`Director: ${selectedMovie.director || "No info"}`}</small>
            </div>
          </div>
          <div className="vod-preview-right">
            <img src={selectedMovie.backdrop_url || "https://via.placeholder.com/1000x260?text=Backdrop"} alt={`${selectedMovie.name} backdrop`} className="vod-backdrop" />
            <small>{`Description: ${selectedMovie.description || "No info"}`}</small>
            <small>{`Actors: ${selectedMovie.actors || "No info"}`}</small>
          </div>
        </section>
      ) : null}

      {mode !== "import_multiple" ? (
      <section className="card">
        <div className="row-between">
          <h3 style={{ margin: 0 }}>{mode === "editor" && selectedMovie ? selectedMovie.name : t("vod.sections.movies")}</h3>
          <div className="inline-actions">
            <span className="page-note">{t("vod.stats.total", { value: movies.length })}</span>
            <span className="page-note">{t("vod.stats.filtered", { value: filteredMovies.length })}</span>
          </div>
        </div>

        {mode === "list" ? (
          <>
            <FilterBar>
              <input placeholder={t("vod.placeholders.search")} value={search} onChange={(e) => setSearch(e.target.value)} />
              <select value={categoryFilter} onChange={(e) => setCategoryFilter(e.target.value)}>
                <option value="all">{t("vod.filters.allBouquets")}</option>
                {effectiveCategoryOptions.map((categoryName) => (
                  <option key={`cat-filter-${categoryName}`} value={categoryName}>
                    {categoryName}
                  </option>
                ))}
              </select>
              <select value={statusFilter} onChange={(e) => setStatusFilter(e.target.value as "all" | VodMovieStatus)}>
                <option value="all">{t("vod.filters.allStatus")}</option>
                <option value="ACTIVE">{t("common.activeUpper")}</option>
                <option value="DISABLED">{t("common.disabledUpper")}</option>
              </select>
              {!isResellerViewOnly ? (
                <>
                  <button className="btn btn-secondary" onClick={() => toggleBulkSelectAllFiltered(true)} disabled={loading || saving || filteredStreamIDs.length <= 0}>
                    {t("common.selectAll")}
                  </button>
                  <button className="btn btn-secondary" onClick={() => toggleBulkSelectAllFiltered(false)} disabled={loading || saving || selectedFilteredCount <= 0}>
                    {t("common.unselectAll")}
                  </button>
                  <button
                    className="btn btn-danger"
                    onClick={() => void runBulkDeleteMovies(bulkDeleteStreamIDs, false)}
                    disabled={loading || saving || bulkDeleteStreamIDs.length <= 0}
                  >
                    {t("vod.actions.deleteSelected")}
                  </button>
                  <button
                    className="btn btn-danger"
                    onClick={() => void runBulkDeleteMovies(filteredStreamIDs, true)}
                    disabled={loading || saving || filteredStreamIDs.length <= 0}
                  >
                    {t("vod.actions.deleteAllFiltered")}
                  </button>
                  <span className="page-note">{t("vod.stats.selected", { value: bulkDeleteStreamIDs.length })}</span>
                </>
              ) : null}
            </FilterBar>
            <div className="table-wrap" style={{ marginTop: 10 }}>
              <table className="table">
                <thead>
                  <tr>
                    {!isResellerViewOnly ? (
                      <th>
                        <input
                          type="checkbox"
                          checked={filteredStreamIDs.length > 0 && selectedFilteredCount === filteredStreamIDs.length}
                          onChange={(e) => toggleBulkSelectAllFiltered(e.target.checked)}
                          disabled={loading || saving || filteredStreamIDs.length <= 0}
                        />
                      </th>
                    ) : null}
                    <th style={{ cursor: "pointer" }} onClick={() => toggleSort("id")}>{`ID ${sortArrow("id")}`}</th>
                    <th>{t("vod.columns.poster")}</th>
                    <th style={{ cursor: "pointer" }} onClick={() => toggleSort("name")}>{`Name ${sortArrow("name")}`}</th>
                    <th>{t("vod.columns.genre")}</th>
                    <th>{t("vod.columns.rating")}</th>
                    <th style={{ cursor: "pointer" }} onClick={() => toggleSort("bouquet")}>{`Bouquet ${sortArrow("bouquet")}`}</th>
                    {!isResellerViewOnly ? <th style={{ cursor: "pointer" }} onClick={() => toggleSort("clients")}>{`Clients ${sortArrow("clients")}`}</th> : null}
                    <th style={{ cursor: "pointer" }} onClick={() => toggleSort("status")}>{`Status ${sortArrow("status")}`}</th>
                    {!isResellerViewOnly ? <th>{t("vod.columns.actions")}</th> : null}
                  </tr>
                </thead>
                <tbody>
                  {filteredMovies.length ? (
                    filteredMovies.map((movie) => (
                      <tr key={`vod-row-${movie.id}`}>
                        {!isResellerViewOnly ? (
                          <td>
                            <input
                              type="checkbox"
                              checked={bulkDeleteSelectedSet.has(Number(movie.stream_id || 0))}
                              onChange={(e) => toggleBulkMovieSelection(Number(movie.stream_id || 0), e.target.checked)}
                              disabled={loading || saving}
                            />
                          </td>
                        ) : null}
                        <td>{movie.id}</td>
                        <td>
                          {movie.poster_url ? (
                            <img
                              src={movie.poster_url}
                              alt={movie.name}
                              style={{ width: 34, height: 50, objectFit: "cover", borderRadius: 6, display: "block" }}
                            />
                          ) : (
                            <span className="muted-row">-</span>
                          )}
                        </td>
                        <td>{movie.name}</td>
                        <td>{movie.genres || "-"}</td>
                        <td>{movie.rating || "-"}</td>
                        <td>{movie.bouquet}</td>
                        {!isResellerViewOnly ? (
                          <td>
                            {movie.clients > 0 ? (
                              <button className="btn btn-secondary" type="button" onClick={() => void openViewersDialog(movie)} disabled={loading || saving}>
                                {movie.clients}
                              </button>
                            ) : (
                              0
                            )}
                          </td>
                        ) : null}
                        <td>
                          <span className={`status ${movie.status === "ACTIVE" ? "status-active" : "status-disabled"}`}>{movie.status}</span>
                        </td>
                        {!isResellerViewOnly ? (
                          <td className="actions">
                            <button className="btn btn-secondary" onClick={() => void toggleMovieStatus(movie)} disabled={loading || saving}>
                              {movie.status === "ACTIVE" ? t("vod.actions.disable") : t("vod.actions.enable")}
                            </button>
                            <button className="btn btn-secondary" onClick={() => void openMovie(movie)} disabled={loading || saving}>
                              {t("common.edit")}
                            </button>
                            <button className="btn btn-danger" onClick={() => void deleteMovie(movie)} disabled={loading || saving}>
                              {t("common.delete")}
                            </button>
                          </td>
                        ) : null}
                      </tr>
                    ))
                  ) : (
                    <tr>
                      <td colSpan={isResellerViewOnly ? 7 : 10} className="muted-row">
                        {t("vod.empty.noEntriesMatch")}
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </>
        ) : (
          <>
            <div className="vod-wizard-tabs">
              <button className={`btn ${wizardTab === "details" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("details")}>
                {t("vod.tabs.details")}
              </button>
              <button className={`btn ${wizardTab === "information" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("information")}>
                {t("vod.tabs.information")}
              </button>
              <button className={`btn ${wizardTab === "advanced" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("advanced")}>
                {t("vod.tabs.advanced")}
              </button>
              <button className={`btn ${wizardTab === "server" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("server")}>
                {t("vod.tabs.server")}
              </button>
            </div>

            {wizardTab === "details" ? (
              <div className="vod-form-grid">
                <label className="field">
                  <span>{t("vod.fields.tmdbId")}</span>
                  <input value={editor.tmdb_id} onChange={(e) => updateEditor({ tmdb_id: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.movieName")}</span>
                  <input value={editor.movie_name} onChange={(e) => updateEditor({ movie_name: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.tmdbResults")}</span>
                  <input value={editor.tmdb_results} onChange={(e) => updateEditor({ tmdb_results: e.target.value })} />
                </label>
                <div className="actions" style={{ alignItems: "end" }}>
                  <button className="btn btn-secondary" onClick={() => void searchTMDB()} disabled={tmdbBusy || saving || loading}>
                    {tmdbBusy ? t("common.searching") : t("vod.actions.searchTmdb")}
                  </button>
                  <select value={tmdbSelectedID} onChange={(e) => setTMDBSelectedID(Number(e.target.value || 0))}>
                    <option value={0}>{t("vod.placeholders.selectTmdbResult")}</option>
                    {tmdbItems.map((item) => (
                      <option key={`tmdb-${item.tmdb_id}`} value={item.tmdb_id}>
                        {`${tmdbResultTitle(item)}${tmdbResultYear(item) ? ` (${tmdbResultYear(item)})` : ""}`}
                      </option>
                    ))}
                  </select>
                  <button className="btn btn-secondary" onClick={() => void applyTMDBSelection()} disabled={!tmdbSelectedID || tmdbBusy}>
                    {t("common.apply")}
                  </button>
                </div>
                <label className="field">
                  <span>{t("vod.fields.plotLanguage")}</span>
                  <select value={editor.tmdb_language} onChange={(e) => updateEditor({ tmdb_language: e.target.value })}>
                    {TMDB_LANGUAGE_OPTIONS.map((lang) => (
                      <option key={`tmdb-lang-${lang.value}`} value={lang.value}>
                        {lang.label}
                      </option>
                    ))}
                  </select>
                </label>
                {selectedTMDBItem ? (
                  <div className="vod-tmdb-selected-preview">
                    <img
                      src={selectedTMDBItem.poster_url || "https://via.placeholder.com/56x84?text=No+Poster"}
                      alt={tmdbResultTitle(selectedTMDBItem)}
                      className="vod-tmdb-selected-poster"
                    />
                    <div>
                      <small className="page-note">{t("vod.labels.tmdb")}</small>
                      <div className="vod-tmdb-selected-title">
                        {tmdbResultTitle(selectedTMDBItem)}
                        {tmdbResultYear(selectedTMDBItem) ? ` (${tmdbResultYear(selectedTMDBItem)})` : ""}
                      </div>
                    </div>
                  </div>
                ) : null}
                {tmdbItems.length ? (
                  <div className="vod-tmdb-results-grid">
                    {tmdbItems.slice(0, 8).map((item) => {
                      const active = Number(item.tmdb_id) === Number(tmdbSelectedID);
                      return (
                        <button
                          key={`tmdb-card-${item.tmdb_id}`}
                          type="button"
                          className={`vod-tmdb-result-card ${active ? "vod-tmdb-result-card-active" : ""}`}
                          onClick={() => setTMDBSelectedID(Number(item.tmdb_id))}
                        >
                          <img src={item.poster_url || "https://via.placeholder.com/80x120?text=No+Poster"} alt={tmdbResultTitle(item)} className="vod-tmdb-result-poster" />
                          <span className="vod-tmdb-result-name">
                            {tmdbResultTitle(item)}
                            {tmdbResultYear(item) ? ` (${tmdbResultYear(item)})` : ""}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                ) : null}
                <label className="field">
                  <span className="vod-field-label-actions">
                    {t("vod.fields.moviePathUrl")}
                    <button
                      className="btn btn-secondary btn-mini"
                      type="button"
                      onClick={() => void openFileBrowser("movie_file", editor.source_scope || editor.selected_servers[0] || "main")}
                      disabled={loading || saving}
                    >
                      {t("common.browse")}
                    </button>
                  </span>
                  <input value={editor.movie_path_url} onChange={(e) => updateEditor({ movie_path_url: e.target.value })} />
                  <small className="page-note">{t("vod.labels.pathServerValue", { value: scopeLabelByID[editor.source_scope] || editor.source_scope || "MAIN" })}</small>
                </label>
                <label className="field">
                  <span>{t("vod.fields.pathServer")}</span>
                  <select value={editor.source_scope} onChange={(e) => updateEditor({ source_scope: e.target.value })}>
                    {fileBrowserScopeOptions.map((opt) => (
                      <option key={`path-scope-${opt.id}`} value={opt.id}>
                        {opt.name}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>{t("vod.fields.bouquetVod")}</span>
                  <select value={editor.bouquet_id} onChange={(e) => updateEditor({ bouquet_id: Number(e.target.value) || "" })}>
                    <option value="">{t("vod.placeholders.selectBouquet")}</option>
                    {vodBouquets.map((bouquet) => (
                      <option key={`bq-id-${bouquet.id}`} value={bouquet.id}>
                        {bouquet.name}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>{t("vod.fields.categoryType")}</span>
                  <select value={editor.category_type} onChange={(e) => updateEditor({ category_type: e.target.value })}>
                    {CONTENT_TYPE_OPTIONS.map((item) => (
                      <option key={`cat-details-${item.value}`} value={item.value}>
                        {item.label}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>{t("vod.fields.addToBouquets")}</span>
                  <select value={editor.add_to_bouquets} onChange={(e) => updateEditor({ add_to_bouquets: e.target.value })}>
                    <option value="">{t("vod.placeholders.selectBouquet")}</option>
                    {bouquetOptions.map((bouquetName) => (
                      <option key={`bq-details-${bouquetName}`} value={bouquetName}>
                        {bouquetName}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field vod-form-span-2">
                  <span>{t("vod.fields.notes")}</span>
                  <textarea rows={3} value={editor.notes} onChange={(e) => updateEditor({ notes: e.target.value })} />
                </label>
              </div>
            ) : null}

            {wizardTab === "information" ? (
              <div className="vod-form-grid">
                <label className="field">
                  <span>{t("vod.fields.posterUrl")}</span>
                  <input value={editor.poster_url} onChange={(e) => updateEditor({ poster_url: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.backdropUrl")}</span>
                  <input value={editor.backdrop_url} onChange={(e) => updateEditor({ backdrop_url: e.target.value })} />
                </label>
                <label className="field vod-form-span-2">
                  <span>{t("vod.fields.plot")}</span>
                  <textarea rows={4} value={editor.plot} onChange={(e) => updateEditor({ plot: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.cost")}</span>
                  <input value={editor.cost} onChange={(e) => updateEditor({ cost: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.director")}</span>
                  <input value={editor.director} onChange={(e) => updateEditor({ director: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.releaseDate")}</span>
                  <input value={editor.release_date} onChange={(e) => updateEditor({ release_date: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.youtubeTrailer")}</span>
                  <input value={editor.youtube_trailer} onChange={(e) => updateEditor({ youtube_trailer: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.country")}</span>
                  <input value={editor.country} onChange={(e) => updateEditor({ country: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.genres")}</span>
                  <input value={editor.genres} onChange={(e) => updateEditor({ genres: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.runtime")}</span>
                  <input value={editor.runtime} onChange={(e) => updateEditor({ runtime: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.rating")}</span>
                  <input value={editor.rating} onChange={(e) => updateEditor({ rating: e.target.value })} />
                </label>
                <label className="field">
                  <span>{t("vod.fields.tmdbId")}</span>
                  <input value={editor.tmdb_id} onChange={(e) => updateEditor({ tmdb_id: e.target.value })} />
                </label>
              </div>
            ) : null}

            {wizardTab === "advanced" ? (
              <div className="vod-form-grid">
                <label className="field">
                  <span className="checkbox-row">
                    <input type="checkbox" checked={editor.direct_source} onChange={(e) => handleDirectSourceToggle(e.target.checked)} />
                    {t("vod.fields.directSource")}
                  </span>
                </label>
                <label className="field">
                  <span>{t("vod.fields.subtitleLocation")}</span>
                  <input
                    value={editor.subtitle_location}
                    onChange={(e) => updateEditor({ subtitle_location: e.target.value })}
                    disabled={!selectedTranscodingProfileSupportsSubtitles}
                    placeholder={selectedTranscodingProfileSupportsSubtitles ? "" : t("vod.placeholders.enableSubtitleProfile")}
                  />
                </label>
                <label className="field">
                  <span>{t("vod.fields.transcodingProfile")}</span>
                  <select value={editor.transcoding_profile} onChange={(e) => handleTranscodingProfileChange(e.target.value)}>
                    <option value={TRANSCODING_DISABLED}>{TRANSCODING_DISABLED}</option>
                    {ffmpegProfiles.map((profile) => (
                      <option key={`ff-${profile.id}`} value={profile.id}>
                        {profile.name}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>{t("vod.fields.targetContainer")}</span>
                  <select value={editor.target_container} onChange={(e) => updateEditor({ target_container: e.target.value })}>
                    <option value="mp4">mp4</option>
                    <option value="mkv">mkv</option>
                    <option value="ts">ts</option>
                    <option value="avi">avi</option>
                    <option value="mpg">mpg</option>
                    <option value="mpeg">mpeg</option>
                  </select>
                </label>
              </div>
            ) : null}

            {wizardTab === "server" ? (
              <div className="vod-form-grid">
                <label className="field vod-form-span-2">
                  <span>{t("vod.fields.serverTree")}</span>
                  <div className="vod-server-tree">
                    {lbNodes.length ? lbNodes.map((node) => {
                      const checked = editor.selected_servers.includes(node.id);
                      return (
                        <label key={`server-${node.id}`} className="vod-server-item">
                          <input
                            type="checkbox"
                            checked={checked}
                            onChange={(e) =>
                              updateEditor({
                                selected_servers: e.target.checked
                                  ? [...editor.selected_servers, node.id]
                                  : editor.selected_servers.filter((item) => item !== node.id)
                              })
                            }
                          />
                          <span>{node.name}</span>
                        </label>
                      );
                    }) : <small className="page-note">{t("vod.empty.noLbNodesDetected")}</small>}
                  </div>
                </label>
                <label className="field">
                  <span className="checkbox-row">
                    <input type="checkbox" checked={editor.process_movie} onChange={(e) => updateEditor({ process_movie: e.target.checked })} />
                    {t("vod.fields.processMovie")}
                  </span>
                </label>
              </div>
            ) : null}

            <div className="inline-actions" style={{ marginTop: 12 }}>
              <button className="btn btn-secondary" onClick={goPrevious} disabled={wizardTab === "details"}>
                {t("common.previous")}
              </button>
              <button className="btn btn-secondary" onClick={goNext} disabled={wizardTab === "server"}>
                {t("common.next")}
              </button>
              <button className="btn btn-primary" onClick={() => void saveDraft()} disabled={saving || loading}>
                {saving ? t("common.saving") : t("common.save")}
              </button>
            </div>
          </>
        )}
      </section>
      ) : null}
      {mode === "import_multiple" ? (
        <section className="card">
          <div className="row-between">
            <h3 style={{ margin: 0 }}>{t("vod.sections.importMultiple")}</h3>
            <span className="page-note">{t("vod.stats.rows", { value: importRows.length })}</span>
          </div>
          <FilterBar>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("vod.fields.server")}</span>
              <select value={importScope} onChange={(e) => setImportScope(e.target.value)} disabled={importBusy}>
                {fileBrowserScopeOptions.map((opt) => (
                  <option key={`imp-scope-${opt.id}`} value={opt.id}>
                    {opt.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field" style={{ minWidth: 340, flex: 1 }}>
              <span className="vod-field-label-actions">
                {t("vod.fields.rootFolder")}
                <button
                  className="btn btn-secondary btn-mini"
                  type="button"
                  onClick={() => void openFileBrowser("import_root", importScope, importRootPath)}
                  disabled={importBusy}
                >
                  {t("common.browse")}
                </button>
              </span>
              <input value={importRootPath} onChange={(e) => setImportRootPath(e.target.value)} placeholder={t("vod.placeholders.rootFolderPath")} />
            </label>
            <label className="field" style={{ minWidth: 220 }}>
              <span>{t("vod.fields.tmdbLanguage")}</span>
              <select value={importLanguage} onChange={(e) => setImportLanguage(e.target.value)}>
                {TMDB_LANGUAGE_OPTIONS.map((lang) => (
                  <option key={`imp-lang-${lang.value}`} value={lang.value}>
                    {lang.label}
                  </option>
                ))}
              </select>
            </label>
            <button className="btn btn-primary" onClick={() => void scanImportMultiple()} disabled={importBusy}>
              {importBusy ? t("common.scanning") : t("vod.actions.scanPreview")}
            </button>
          </FilterBar>
          <FilterBar>
            <input placeholder={t("vod.placeholders.searchPreview")} value={importSearch} onChange={(e) => setImportSearch(e.target.value)} />
            <button className="btn btn-secondary" onClick={() => toggleImportSelectAll(true)} disabled={importBusy || importRows.length <= 0}>
              {t("common.selectAll")}
            </button>
            <button className="btn btn-secondary" onClick={() => toggleImportSelectAll(false)} disabled={importBusy || importRows.length <= 0}>
              {t("common.unselectAll")}
            </button>
            <span className="page-note">{t("vod.stats.selected", { value: importRows.filter((row) => row.selected).length })}</span>
          </FilterBar>
          <div className="table-wrap" style={{ marginTop: 10 }}>
            <table className="table">
              <thead>
                <tr>
                  <th>{t("vod.columns.select")}</th>
                  <th>{t("vod.columns.bouquetFromFolder")}</th>
                  <th>{t("vod.columns.file")}</th>
                  <th>{t("vod.columns.inferredTitle")}</th>
                  <th>{t("vod.columns.tmdbMatch")}</th>
                  <th>{t("vod.columns.chooseMovieYear")}</th>
                </tr>
              </thead>
              <tbody>
                {filteredImportRows.length ? (
                  filteredImportRows.map((row) => (
                    <tr key={`vod-import-row-${row.id}`}>
                      <td>
                        <input type="checkbox" checked={Boolean(row.selected)} onChange={(e) => toggleImportRow(row.id, e.target.checked)} />
                      </td>
                      <td>
                        <div className="dns-cell">
                          <span>{row.folder_name || "-"}</span>
                          <small className="muted-row">{row.folder_path || "-"}</small>
                        </div>
                      </td>
                      <td>
                        <div className="dns-cell">
                          <span>{row.file_name || "-"}</span>
                          <small className="muted-row">{row.file_path || "-"}</small>
                        </div>
                      </td>
                      <td>{`${row.inferred_title || "-"}${row.inferred_year > 0 ? ` (${row.inferred_year})` : ""}`}</td>
                      <td>
                        {(() => {
                          const selectedCand = getSelectedImportCandidate(row);
                          if (!selectedCand) return <span>-</span>;
                          return (
                            <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                              <img
                                src={selectedCand.poster_url || "https://via.placeholder.com/42x63?text=No+Poster"}
                                alt={selectedCand.title || String(selectedCand.tmdb_id)}
                                style={{ width: 30, height: 45, objectFit: "cover", borderRadius: 4, flexShrink: 0 }}
                                onMouseEnter={(e) => openImportPosterPreview(String(selectedCand.poster_url || ""), String(selectedCand.title || ""), e.clientX, e.clientY)}
                                onMouseMove={(e) => updateImportPosterPreviewPosition(e.clientX, e.clientY)}
                                onMouseLeave={closeImportPosterPreview}
                              />
                              <span style={{ textAlign: "left" }}>{importCandidateLabel(selectedCand)}</span>
                            </div>
                          );
                        })()}
                      </td>
                      <td>
                        <select value={Number(row.selected_tmdb_id || 0)} onChange={(e) => onImportRowTMDBSelect(row, Number(e.target.value || 0))}>
                          <option value={0}>{t("vod.labels.noTmdb")}</option>
                          {(row.candidates || []).map((cand) => (
                            <option key={`vod-import-cand-${row.id}-${cand.tmdb_id}`} value={cand.tmdb_id}>
                              {importCandidateLabel(cand)}
                            </option>
                          ))}
                          <option value={-1}>{t("vod.labels.manualSearch")}</option>
                        </select>
                        {importManualSearchByRow[row.id]?.enabled ? (
                          <div style={{ display: "grid", gap: 6, marginTop: 8 }}>
                            <input
                              placeholder={t("vod.placeholders.manualTmdbSearchOrLink")}
                              value={importManualSearchByRow[row.id]?.query || ""}
                              onChange={(e) => queueImportManualSearch(row, e.target.value)}
                            />
                            {importManualSearchByRow[row.id]?.busy ? <small className="page-note">{t("common.searchingTmdb")}</small> : null}
                            {importManualSearchByRow[row.id]?.error ? <small className="error-text">{importManualSearchByRow[row.id]?.error}</small> : null}
                            {(importManualSearchByRow[row.id]?.items || []).length > 0 ? (
                              <div style={{ display: "grid", gap: 6, maxHeight: 220, overflowY: "auto" }}>
                                {(importManualSearchByRow[row.id]?.items || []).map((cand) => (
                                  <button
                                    key={`vod-import-manual-cand-${row.id}-${cand.tmdb_id}`}
                                    type="button"
                                    className="btn btn-secondary"
                                    style={{ display: "flex", alignItems: "center", gap: 8, justifyContent: "flex-start", padding: "4px 6px" }}
                                    onClick={() => selectManualImportCandidate(row.id, cand)}
                                  >
                                    <img
                                      src={cand.poster_url || "https://via.placeholder.com/42x63?text=No+Poster"}
                                      alt={cand.title || String(cand.tmdb_id)}
                                      style={{ width: 28, height: 42, objectFit: "cover", borderRadius: 4, flexShrink: 0 }}
                                      onMouseEnter={(e) => openImportPosterPreview(String(cand.poster_url || ""), String(cand.title || ""), e.clientX, e.clientY)}
                                      onMouseMove={(e) => updateImportPosterPreviewPosition(e.clientX, e.clientY)}
                                      onMouseLeave={closeImportPosterPreview}
                                    />
                                    <span style={{ textAlign: "left" }}>{importCandidateLabel(cand)}</span>
                                  </button>
                                ))}
                              </div>
                            ) : null}
                            {!importManualSearchByRow[row.id]?.busy &&
                            (importManualSearchByRow[row.id]?.query || "").trim().length >= 2 &&
                            (importManualSearchByRow[row.id]?.items || []).length <= 0 ? (
                              <small className="muted-row">{t("vod.empty.noTmdbResultsForQuery")}</small>
                            ) : null}
                          </div>
                        ) : null}
                      </td>
                    </tr>
                  ))
                ) : (
                  <tr>
                    <td colSpan={6} className="muted-row">
                      {t("vod.empty.noPreviewRows")}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          <div className="inline-actions" style={{ marginTop: 10 }}>
            <button className="btn btn-primary" onClick={() => void applyImportMultiple()} disabled={importBusy || importRows.filter((row) => row.selected).length <= 0}>
              {importBusy ? t("common.importing") : t("vod.actions.importSelected")}
            </button>
            {importSummary ? (
              <span className="page-note">{t("vod.summary.import", { created: importSummary.created, updated: importSummary.updated, skipped: importSummary.skipped, errors: importSummary.errors.length })}</span>
            ) : null}
          </div>
        </section>
      ) : null}
      {fileBrowserOpen ? (
        <div className="modal-overlay" onClick={() => setFileBrowserOpen(false)}>
          <section className="modal-card" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{fileBrowserPurpose === "import_root" ? t("vod.modal.selectImportRootFolder") : t("vod.modal.selectMovieFile")}</h3>
            </div>
            <div className="modal-body">
              <div className="inline-form" style={{ marginBottom: 8 }}>
                <label className="field" style={{ minWidth: 240 }}>
                  <span>{t("vod.fields.server")}</span>
                  <select
                    value={fileBrowserScope}
                    onChange={(e) => {
                      const nextScope = e.target.value;
                      setFileBrowserScope(nextScope);
                      void loadFileBrowser(nextScope, "");
                    }}
                    disabled={fileBrowserBusy}
                  >
                    {fileBrowserScopeOptions.map((opt) => (
                      <option key={`scope-opt-${opt.id}`} value={opt.id}>
                        {opt.name}
                      </option>
                    ))}
                  </select>
                </label>
                <button className="btn btn-secondary" type="button" onClick={() => void loadFileBrowser(fileBrowserScope, "/home")} disabled={fileBrowserBusy}>
                  {t("common.home")}
                </button>
                <button className="btn btn-secondary" type="button" onClick={() => void loadFileBrowser(fileBrowserScope, fileBrowserParent)} disabled={fileBrowserBusy || !fileBrowserParent || fileBrowserParent === fileBrowserPath}>
                  {t("common.up")}
                </button>
                {fileBrowserPurpose === "import_root" ? (
                  <button className="btn btn-primary" type="button" onClick={() => chooseImportRootFromBrowser({ name: fileBrowserPath, path: fileBrowserPath, is_dir: true })} disabled={fileBrowserBusy || !fileBrowserPath}>
                    {t("vod.actions.useCurrentFolder")}
                  </button>
                ) : null}
              </div>
              <div className="inline-actions" style={{ marginBottom: 8 }}>
                {FILE_BROWSER_LOCATIONS.map((loc) => (
                  <button key={`loc-${loc.path}`} className="btn btn-secondary btn-mini" type="button" onClick={() => void loadFileBrowser(fileBrowserScope, loc.path)} disabled={fileBrowserBusy}>
                    {loc.label}
                  </button>
                ))}
              </div>
              <div className="inline-actions" style={{ marginBottom: 8 }}>
                <small className="page-note">{t("vod.labels.currentPath")}</small>
                {fileBrowserBreadcrumbs.map((crumb) => (
                  <button
                    key={`crumb-${crumb.path}`}
                    className="btn btn-secondary btn-mini"
                    type="button"
                    onClick={() => void loadFileBrowser(fileBrowserScope, crumb.path)}
                    disabled={fileBrowserBusy}
                  >
                    {crumb.label}
                  </button>
                ))}
              </div>
              <div className="inline-form" style={{ marginBottom: 8 }}>
                <label className="field" style={{ minWidth: 260 }}>
                  <span>{t("streams.filters.search")}</span>
                  <input
                    value={fileBrowserSearch}
                    onChange={(e) => setFileBrowserSearch(e.target.value)}
                    placeholder={t("vod.placeholders.searchFiles")}
                  />
                </label>
              </div>
              {fileBrowserError ? <p className="error-text">{fileBrowserError}</p> : null}
              <div className="table-wrap" style={{ maxHeight: "52vh", overflowY: "auto" }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th>{t("vod.columns.type")}</th>
                      <th>{t("vod.columns.name")}</th>
                      <th>{t("vod.columns.path")}</th>
                      <th>{t("vod.columns.action")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {visibleFileBrowserEntries.length ? (
                      visibleFileBrowserEntries.map((entry) => (
                        <tr key={`fb-${entry.path}`}>
                          <td>{entry.is_dir ? t("vod.labels.dir") : t("vod.labels.file")}</td>
                          <td>
                            {entry.is_dir ? (
                              <button className="btn btn-secondary btn-mini" type="button" onClick={() => void loadFileBrowser(fileBrowserScope, entry.path)} disabled={fileBrowserBusy}>
                                {entry.name}
                              </button>
                            ) : (
                              entry.name
                            )}
                          </td>
                          <td>
                            <code>{entry.path}</code>
                          </td>
                          <td className="actions">
                            {entry.is_dir ? (
                              <div className="actions">
                                <button className="btn btn-secondary btn-mini" type="button" onClick={() => void loadFileBrowser(fileBrowserScope, entry.path)} disabled={fileBrowserBusy}>
                                  {t("common.open")}
                                </button>
                                {fileBrowserPurpose === "import_root" ? (
                                  <button className="btn btn-primary btn-mini" type="button" onClick={() => chooseImportRootFromBrowser(entry)} disabled={fileBrowserBusy}>
                                    {t("vod.actions.useFolder")}
                                  </button>
                                ) : null}
                              </div>
                            ) : (
                              fileBrowserPurpose === "movie_file" ? (
                                <button className="btn btn-primary btn-mini" type="button" onClick={() => chooseFileFromBrowser(entry)} disabled={fileBrowserBusy}>
                                  {t("vod.actions.useFile")}
                                </button>
                              ) : <span className="muted-row">-</span>
                            )}
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={4} className="muted-row">
                          {fileBrowserBusy ? t("common.loading") : t("vod.empty.noVideoFilesInPath")}
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
              <div className="inline-actions" style={{ marginTop: 8 }}>
                <small className="page-note">
                  {fileBrowserPurpose === "movie_file"
                    ? "Tip: daca selectezi un fisier de pe LB, serverul LB este adaugat automat in tabul Server. Extensii video: mp4, mkv, ts, avi, mpg, mpeg."
                    : "Tip: pentru import multiple, alege folderul radacina (ex: /media, /home/xxx) si apoi ruleaza Scan + Preview."}
                </small>
              </div>
              <div className="actions" style={{ marginTop: 10 }}>
                <button className="btn btn-secondary" type="button" onClick={() => setFileBrowserOpen(false)}>
                  {t("common.close")}
                </button>
              </div>
            </div>
          </section>
        </div>
      ) : null}
      {viewerDialog ? (
        <div className="modal-overlay" onClick={() => setViewerDialog(null)}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{`Viewers for: ${viewerDialog.streamName} (#${viewerDialog.streamId})`}</h3>
            </div>
            <div className="modal-body">
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>{t("vod.columns.user")}</th>
                      <th>{t("vod.columns.ip")}</th>
                      <th>{t("vod.columns.isp")}</th>
                      <th>{t("vod.columns.asn")}</th>
                      <th>{t("vod.columns.connections")}</th>
                      <th>{t("vod.columns.kill")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {viewerDialog.items.length ? (
                      viewerDialog.items.map((row) => (
                        <tr key={`vod-viewer-${row.line_id}-${row.ip || "noip"}`}>
                          <td>{row.username}</td>
                          <td>{row.ip || "-"}</td>
                          <td>{row.isp || "-"}</td>
                          <td>{row.asn || "-"}</td>
                          <td>{row.active_sessions}</td>
                          <td>
                            <button
                              className="btn btn-danger"
                              type="button"
                              onClick={() => void killViewerConnections(row.line_id)}
                              disabled={loading}
                              title="Kill connection"
                              aria-label="Kill connection"
                            >
                              🔨
                            </button>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={6} className="muted-row">
                          No active viewers found.
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
              <div className="actions" style={{ marginTop: 10 }}>
                <button className="btn btn-secondary" type="button" onClick={() => setViewerDialog(null)}>
                  Close
                </button>
              </div>
            </div>
          </section>
        </div>
      ) : null}
      {importPosterPreview ? (
        <div
          style={{
            position: "fixed",
            left:
              typeof window !== "undefined"
                ? Math.min(Math.max(10, importPosterPreview.x), Math.max(10, window.innerWidth - 230))
                : importPosterPreview.x,
            top:
              typeof window !== "undefined"
                ? Math.min(Math.max(10, importPosterPreview.y), Math.max(10, window.innerHeight - 340))
                : importPosterPreview.y,
            width: 210,
            pointerEvents: "none",
            zIndex: 2000,
            background: "rgba(13, 17, 23, 0.96)",
            border: "1px solid rgba(255,255,255,0.18)",
            borderRadius: 8,
            padding: 8,
            boxShadow: "0 8px 24px rgba(0,0,0,0.4)"
          }}
        >
          <img
            src={importPosterPreview.posterURL}
            alt={importPosterPreview.title || "TMDB poster"}
            style={{ width: "100%", height: "auto", borderRadius: 6, display: "block" }}
          />
          <small className="page-note" style={{ display: "block", marginTop: 6 }}>
            {importPosterPreview.title || "TMDB"}
          </small>
        </div>
      ) : null}
      {dialogElement}
    </>
  );
}
