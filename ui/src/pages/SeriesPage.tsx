import { useEffect, useMemo, useRef, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { deliveryNodeNumericId, deliveryServerOptionId, isDeliveryServer } from "../lib/deliveryNodes";
import { getRole } from "../lib/auth";
import { usePanelDialogs } from "../hooks/usePanelDialogs";
import { useI18n } from "../i18n";

type SeriesWizardTab = "details" | "information" | "advanced" | "server" | "seasons";
type SeriesStatus = "ACTIVE" | "DISABLED";
type SeriesFileBrowserPurpose = "series_file" | "import_root" | "episodes_folder";
type SeriesPageMode = "list" | "editor" | "import_multiple";

type Bouquet = {
  id: number;
  name: string;
  content_type: "live" | "vod" | "series" | "radio";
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

type TMDBItem = {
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

type FileBrowserEntry = {
  name: string;
  path: string;
  is_dir: boolean;
};

type FileBrowserResponse = {
  scope: string;
  path: string;
  parent: string;
  entries: FileBrowserEntry[];
};

type SeasonEpisode = {
  id: string;
  episode_number: number;
  title: string;
  source_url: string;
  runtime: string;
  release_date: string;
  plot: string;
  tmdb_id: string;
  poster_url: string;
};

type SeriesSeason = {
  id: string;
  season_number: number;
  name: string;
  release_date: string;
  plot: string;
  episodes: SeasonEpisode[];
};

type SeriesMetadata = {
  schema?: string;
  tmdb_id?: string;
  tmdb_results?: string;
  backdrop_url?: string;
  plot?: string;
  director?: string;
  cast?: string;
  release_date?: string;
  youtube_trailer?: string;
  country?: string;
  genres?: string;
  rating?: string;
  direct_source?: boolean;
  subtitle_location?: string;
  transcoding_profile?: string;
  target_container?: string;
  selected_servers?: string[];
  process_movie?: boolean;
  tmdb_language?: string;
  source_scope?: string;
  notes_text?: string;
  seasons?: SeriesSeason[];
};

type SeriesRow = {
  id: number;
  stream_id: number;
  name: string;
  bouquet: string;
  clients: number;
  status: SeriesStatus;
  poster_url: string;
  backdrop_url: string;
  description: string;
  tmdb_id: string;
  release_date: string;
  rating: string;
  genres: string;
  director: string;
  notes_raw: string;
  seasons_count: number;
  episodes_count: number;
};

type SeriesEditorState = {
  tmdb_id: string;
  series_name: string;
  tmdb_results: string;
  series_path_url: string;
  notes: string;
  poster_url: string;
  backdrop_url: string;
  plot: string;
  director: string;
  cast: string;
  release_date: string;
  youtube_trailer: string;
  country: string;
  genres: string;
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
  seasons: SeriesSeason[];
};

type ViewerItem = {
  line_id: number;
  username: string;
  ip: string;
  isp?: string;
  asn: number;
  active_sessions: number;
};

type SeriesImportTMDBCandidate = {
  tmdb_id: number;
  title: string;
  release_date: string;
  year: number;
  score: number;
  poster_url?: string;
};

type SeriesImportPreviewItem = {
  id: string;
  series_name: string;
  series_path: string;
  season_count: number;
  episode_count: number;
  new_episode_count: number;
  importable: boolean;
  import_reason?: string;
  episodes?: SeriesImportEpisodeItem[];
  season_number: number;
  episode_number: number;
  episode_title: string;
  file_name: string;
  file_path: string;
  inferred_title: string;
  inferred_year: number;
  selected: boolean;
  selected_tmdb_id: number;
  candidates: SeriesImportTMDBCandidate[];
  best_title?: string;
  best_release_date?: string;
};

type SeriesImportEpisodeItem = {
  id: string;
  file_path: string;
  file_name: string;
  season_number: number;
  episode_number: number;
  episode_title: string;
  already_imported: boolean;
};

type SeriesImportManualSearchState = {
  enabled: boolean;
  query: string;
  busy: boolean;
  items: SeriesImportTMDBCandidate[];
  error?: string;
};

type SeriesFolderEpisodeItem = {
  id: string;
  file_path: string;
  file_name: string;
  season_number: number;
  episode_number: number;
  episode_title: string;
  selected: boolean;
};

const TRANSCODING_DISABLED = "Transcoding Disabled";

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

const emptyEditor: SeriesEditorState = {
  tmdb_id: "",
  series_name: "",
  tmdb_results: "",
  series_path_url: "",
  notes: "",
  poster_url: "",
  backdrop_url: "",
  plot: "",
  director: "",
  cast: "",
  release_date: "",
  youtube_trailer: "",
  country: "",
  genres: "",
  rating: "",
  direct_source: true,
  subtitle_location: "",
  transcoding_profile: TRANSCODING_DISABLED,
  target_container: "mp4",
  selected_servers: [],
  process_movie: true,
  bouquet_id: "",
  tmdb_language: "en-US",
  source_scope: "main",
  seasons: []
};

function parseSeriesMetadata(raw: string): SeriesMetadata {
  const input = String(raw || "").trim();
  if (!input) return {};
  try {
    const parsed = JSON.parse(input) as SeriesMetadata;
    if (parsed && typeof parsed === "object") return parsed;
    return {};
  } catch {
    return { notes_text: input };
  }
}

function buildSeriesMetadata(editor: SeriesEditorState): string {
  const payload: SeriesMetadata = {
    schema: "kalyx_series_v1",
    tmdb_id: editor.tmdb_id || "",
    tmdb_results: editor.tmdb_results || "",
    backdrop_url: editor.backdrop_url || "",
    plot: editor.plot || "",
    director: editor.director || "",
    cast: editor.cast || "",
    release_date: editor.release_date || "",
    youtube_trailer: editor.youtube_trailer || "",
    country: editor.country || "",
    genres: editor.genres || "",
    rating: editor.rating || "",
    direct_source: editor.direct_source,
    subtitle_location: editor.subtitle_location || "",
    transcoding_profile: editor.transcoding_profile || "",
    target_container: editor.target_container || "mp4",
    selected_servers: editor.selected_servers || [],
    process_movie: editor.process_movie,
    tmdb_language: editor.tmdb_language || "en-US",
    source_scope: editor.source_scope || "main",
    notes_text: editor.notes || "",
    seasons: editor.seasons || []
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

const VIDEO_FILE_EXTENSIONS = new Set(["mp4", "mkv", "ts", "m2ts", "mov", "avi", "mpg", "mpeg", "wmv", "flv", "webm"]);

function fileExtensionOf(name: string): string {
  const v = String(name || "").trim().toLowerCase();
  const idx = v.lastIndexOf(".");
  if (idx <= 0 || idx === v.length - 1) return "";
  return v.slice(idx + 1);
}

function isVideoFileName(name: string): boolean {
  return VIDEO_FILE_EXTENSIONS.has(fileExtensionOf(name));
}

function normalizeTitleText(value: string): string {
  return String(value || "")
    .toLowerCase()
    .replace(/\.[a-z0-9]{2,5}$/i, "")
    .replace(/[\[\]\(\)\{\}_\-\.]+/g, " ")
    .replace(/\b(1080p|720p|2160p|4k|x264|x265|h264|h265|hevc|bluray|brrip|webrip|web-dl|hdrip|dvdrip|aac|dts|yify|rarbg)\b/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

function inferSeriesTitleYearFromPath(pathValue: string, isDir: boolean): { title: string; year: number | null } {
  const leaf = isDir ? String(pathValue || "").split("/").filter(Boolean).pop() || "" : String(pathValue || "").split("/").pop() || "";
  const raw = leaf.trim();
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

function scoreTMDBCandidate(candidate: TMDBItem, expectedTitle: string, expectedYear: number | null): number {
  const candidateTitle = normalizeTitleText(String(candidate.title || candidate.name || ""));
  const q = normalizeTitleText(expectedTitle);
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
    const d = String(candidate.first_air_date || candidate.release_date || "");
    const y = Number(d.slice(0, 4));
    if (Number.isFinite(y) && y > 1900) {
      if (y === expectedYear) score += 600;
      else if (Math.abs(y - expectedYear) === 1) score += 250;
      else if (Math.abs(y - expectedYear) === 2) score += 120;
    }
  }
  return score;
}

function tmdbResultYear(item: TMDBItem): string {
  const raw = String(item.release_date || item.first_air_date || "").trim();
  if (raw.length >= 4) return raw.slice(0, 4);
  return "";
}

function tmdbResultTitle(item: TMDBItem): string {
  return String(item.title || item.name || item.tmdb_id || "").trim();
}

function newSeason(index: number): SeriesSeason {
  return {
    id: `season-${Date.now()}-${Math.random().toString(16).slice(2)}`,
    season_number: index,
    name: `Season ${index}`,
    release_date: "",
    plot: "",
    episodes: []
  };
}

function newEpisode(index: number): SeasonEpisode {
  return {
    id: `episode-${Date.now()}-${Math.random().toString(16).slice(2)}`,
    episode_number: index,
    title: `Episode ${index}`,
    source_url: "",
    runtime: "",
    release_date: "",
    plot: "",
    tmdb_id: "",
    poster_url: ""
  };
}

export default function SeriesPage() {
  const { t } = useI18n();
  const role = getRole();
  const isResellerViewOnly = role === "RESELLER" || role === "SUBRESELLER";
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const [mode, setMode] = useState<SeriesPageMode>("list");
  const [wizardTab, setWizardTab] = useState<SeriesWizardTab>("details");
  const [search, setSearch] = useState("");
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [rows, setRows] = useState<SeriesRow[]>([]);
  const [bouquets, setBouquets] = useState<Bouquet[]>([]);
  const [lbNodes, setLBNodes] = useState<ServerNode[]>([]);
  const [ffmpegProfiles, setFFmpegProfiles] = useState<FFmpegProfileRef[]>([]);
  const [selectedID, setSelectedID] = useState<number | null>(null);
  const [editor, setEditor] = useState<SeriesEditorState>({ ...emptyEditor });
  const [newSeriesBouquetName, setNewSeriesBouquetName] = useState("");
  const [tmdbBusy, setTMDBBusy] = useState(false);
  const [tmdbItems, setTMDBItems] = useState<TMDBItem[]>([]);
  const [tmdbSelectedID, setTMDBSelectedID] = useState<number>(0);
  const [viewerDialog, setViewerDialog] = useState<{ streamId: number; streamName: string; items: ViewerItem[] } | null>(null);
  const [fileBrowserOpen, setFileBrowserOpen] = useState(false);
  const [fileBrowserPurpose, setFileBrowserPurpose] = useState<SeriesFileBrowserPurpose>("series_file");
  const [fileBrowserBusy, setFileBrowserBusy] = useState(false);
  const [fileBrowserError, setFileBrowserError] = useState("");
  const [fileBrowserScope, setFileBrowserScope] = useState("main");
  const [fileBrowserPath, setFileBrowserPath] = useState("");
  const [fileBrowserParent, setFileBrowserParent] = useState("");
  const [fileBrowserEntries, setFileBrowserEntries] = useState<FileBrowserEntry[]>([]);
  const [fileBrowserSearch, setFileBrowserSearch] = useState("");
  const [episodePickTarget, setEpisodePickTarget] = useState<{ seasonID: string; episodeID: string } | null>(null);
  const [importScope, setImportScope] = useState("main");
  const [importRootPath, setImportRootPath] = useState("/home");
  const [importLanguage, setImportLanguage] = useState("en-US");
  const [importBusy, setImportBusy] = useState(false);
  const [importRows, setImportRows] = useState<SeriesImportPreviewItem[]>([]);
  const [importSearch, setImportSearch] = useState("");
  const [importSelectLimit, setImportSelectLimit] = useState<number>(10);
  const [hideFullyImported, setHideFullyImported] = useState<boolean>(false);
  const [importSummary, setImportSummary] = useState<{ created: number; updated: number; skipped: number; errors: Array<{ series_name?: string; error?: string }> } | null>(null);
  const [folderEpisodesBusy, setFolderEpisodesBusy] = useState(false);
  const [folderEpisodesScope, setFolderEpisodesScope] = useState("main");
  const [folderEpisodesPath, setFolderEpisodesPath] = useState("");
  const [folderEpisodesRows, setFolderEpisodesRows] = useState<SeriesFolderEpisodeItem[]>([]);
  const [importManualSearchByRow, setImportManualSearchByRow] = useState<Record<string, SeriesImportManualSearchState>>({});
  const [importPosterPreview, setImportPosterPreview] = useState<{ posterURL: string; title: string; x: number; y: number } | null>(null);
  const importManualSearchTimersRef = useRef<Record<string, number>>({});
  const importManualSearchSeqRef = useRef<Record<string, number>>({});

  const selectedRow = useMemo(() => rows.find((item) => item.id === selectedID) ?? null, [rows, selectedID]);
  const seriesBouquets = useMemo(() => bouquets.filter((item) => item.content_type === "series"), [bouquets]);
  const fileBrowserScopeOptions = useMemo(() => [{ id: "main", name: "MAIN" }, ...lbNodes.filter((item) => String(item.role).toUpperCase() !== "MAIN").map((item) => ({ id: item.id, name: item.name }))], [lbNodes]);
  const scopeLabelByID = useMemo(() => Object.fromEntries(fileBrowserScopeOptions.map((opt) => [opt.id, opt.name])), [fileBrowserScopeOptions]);
  const visibleFileBrowserEntries = useMemo(() => {
    const q = String(fileBrowserSearch || "").trim().toLowerCase();
    const eligible = fileBrowserEntries.filter((entry) => entry.is_dir || isVideoFileName(entry.name));
    if (!q) return eligible;
    return eligible.filter((entry) => String(entry.name || "").toLowerCase().includes(q) || String(entry.path || "").toLowerCase().includes(q));
  }, [fileBrowserEntries, fileBrowserSearch]);
  const selectedTMDBItem = useMemo(() => tmdbItems.find((item) => Number(item.tmdb_id) === Number(tmdbSelectedID)) ?? null, [tmdbItems, tmdbSelectedID]);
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

  const filteredRows = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return rows;
    return rows.filter((row) => [String(row.id), row.name, row.bouquet, row.tmdb_id].join(" ").toLowerCase().includes(q));
  }, [rows, search]);
  const filteredImportRows = useMemo(() => {
    const q = importSearch.trim().toLowerCase();
    const base = hideFullyImported ? importRows.filter((row) => row.importable || Number(row.new_episode_count || 0) > 0) : importRows;
    if (!q) return base;
    return base.filter((row) =>
      [row.series_name, row.series_path, row.inferred_title, row.best_title, String(row.season_count || 0), String(row.episode_count || 0)]
        .join(" ")
        .toLowerCase()
        .includes(q)
    );
  }, [importRows, importSearch, hideFullyImported]);

  useEffect(() => {
    return () => {
      const timers = importManualSearchTimersRef.current || {};
      for (const key of Object.keys(timers)) {
        window.clearTimeout(timers[key]);
      }
    };
  }, []);

  const totalEpisodes = useMemo(() => editor.seasons.reduce((sum, season) => sum + (season.episodes?.length || 0), 0), [editor.seasons]);

  const updateEditor = (patch: Partial<SeriesEditorState>) => setEditor((prev) => ({ ...prev, ...patch }));

  const normalizeBrowsePath = (raw?: string): string => {
    const roots = ["/home", "/home2", "/media", "/mnt"];
    const input = String(raw || "").trim();
    if (!input) return roots[0];
    const path = input.startsWith("/") ? input : `/${input}`;
    if (roots.some((root) => path === root || path.startsWith(`${root}/`))) return path;
    return roots[0];
  };

  const loadFileBrowser = async (scope: string, browsePath?: string) => {
    try {
      setFileBrowserBusy(true);
      setFileBrowserError("");
      const resp = await apiPost<FileBrowserResponse>("/api/admin/vod/file-browser", {
        scope,
        path: normalizeBrowsePath(String(browsePath || "").trim())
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

  const openFileBrowser = async (purpose: SeriesFileBrowserPurpose, preferredScope?: string, preferredPath?: string) => {
    const scope = String(preferredScope || (purpose === "import_root" ? importScope : editor.source_scope || editor.selected_servers[0]) || "main");
    setFileBrowserPurpose(purpose);
    setFileBrowserOpen(true);
    setFileBrowserSearch("");
    await loadFileBrowser(scope, normalizeBrowsePath(String(preferredPath || "").trim()));
  };

  const scanEpisodesFromFolder = async (scope: string, rootPath: string) => {
    try {
      setFolderEpisodesBusy(true);
      setError("");
      const resp = await apiPost<{ scope: string; root_path: string; items: SeriesFolderEpisodeItem[] }>("/api/admin/series/episodes/scan-folder", {
        scope: String(scope || "main"),
        root_path: String(rootPath || "").trim(),
        series_name: String(editor.series_name || "").trim()
      });
      const rows = Array.isArray(resp.items) ? resp.items : [];
      setFolderEpisodesRows(rows.map((row, index) => ({ ...row, id: String(row.id || index + 1), selected: row.selected !== false })));
      setFolderEpisodesScope(String(resp.scope || scope || "main"));
      setFolderEpisodesPath(String(resp.root_path || rootPath || ""));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("seriesPage.errors.scanEpisodesFolder"));
    } finally {
      setFolderEpisodesBusy(false);
    }
  };

  const chooseFileFromBrowser = async (entry: FileBrowserEntry) => {
    if (!entry) return;
    if (fileBrowserPurpose === "import_root") {
      chooseImportRootFromBrowser(entry);
      return;
    }
    if (fileBrowserPurpose === "episodes_folder") {
      if (!entry.is_dir) return;
      setFileBrowserOpen(false);
      await scanEpisodesFromFolder(String(fileBrowserScope || "main"), entry.path);
      return;
    }
    if (entry.is_dir) {
      const inferred = inferSeriesTitleYearFromPath(entry.path, true);
      updateEditor({ series_path_url: entry.path, source_scope: String(fileBrowserScope || "main") });
      if (String(fileBrowserScope).startsWith("lb:")) {
        const scopeID = String(fileBrowserScope);
        if (!editor.selected_servers.includes(scopeID)) {
          updateEditor({ selected_servers: [...editor.selected_servers, scopeID] });
        }
      }
      setFileBrowserOpen(false);
      if (inferred.title) {
        updateEditor({
          series_name: inferred.title || editor.series_name,
          tmdb_results: inferred.title || editor.tmdb_results
        });
        void searchTMDB(inferred.title, inferred.year);
      }
      return;
    }
    if (episodePickTarget) {
      setEditor((prev) => ({
        ...prev,
        seasons: prev.seasons.map((season) => {
          if (season.id !== episodePickTarget.seasonID) return season;
          return {
            ...season,
            episodes: season.episodes.map((ep) => (ep.id === episodePickTarget.episodeID ? { ...ep, source_url: entry.path } : ep))
          };
        }),
        source_scope: String(fileBrowserScope || "main")
      }));
      setEpisodePickTarget(null);
    } else {
      const inferred = inferSeriesTitleYearFromPath(entry.path, false);
      updateEditor({ series_path_url: entry.path, source_scope: String(fileBrowserScope || "main") });
      if (inferred.title) {
        updateEditor({
          series_name: inferred.title || editor.series_name,
          tmdb_results: inferred.title || editor.tmdb_results
        });
        void searchTMDB(inferred.title, inferred.year);
      }
    }
    if (String(fileBrowserScope).startsWith("lb:")) {
      const scopeID = String(fileBrowserScope);
      if (!editor.selected_servers.includes(scopeID)) {
        updateEditor({ selected_servers: [...editor.selected_servers, scopeID] });
      }
    }
    setFileBrowserOpen(false);
  };

  const chooseImportRootFromBrowser = (entry: FileBrowserEntry) => {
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
      const allBouquets = Array.isArray(bouquetsResp.items) ? bouquetsResp.items : [];
      const seriesBouquetByID = new Map<number, Bouquet>();
      for (const item of allBouquets) {
        if (item.content_type === "series") seriesBouquetByID.set(item.id, item);
      }
      const streamRows = Array.isArray(streamsResp.items) ? streamsResp.items : [];
      const nextRows: SeriesRow[] = streamRows
        .filter((row) => seriesBouquetByID.has(row.bouquet_id))
        .map((row) => {
          const meta = parseSeriesMetadata(row.notes);
          const seasons = Array.isArray(meta.seasons) ? meta.seasons : [];
          const episodesCount = seasons.reduce((sum, s) => sum + (Array.isArray(s.episodes) ? s.episodes.length : 0), 0);
          return {
            id: row.id,
            stream_id: row.id,
            name: row.name,
            bouquet: String(seriesBouquetByID.get(row.bouquet_id)?.name || row.bouquet_name || "SERIES").trim(),
            clients: Number(row.runtime_viewer_count || 0),
            status: String(row.status).toLowerCase() === "active" ? "ACTIVE" : "DISABLED",
            poster_url: String(row.logo_url || ""),
            backdrop_url: String(meta.backdrop_url || ""),
            description: String(meta.plot || meta.notes_text || ""),
            tmdb_id: String(meta.tmdb_id || row.epg_id || ""),
            release_date: String(meta.release_date || ""),
            rating: String(meta.rating || ""),
            genres: String(meta.genres || ""),
            director: String(meta.director || ""),
            notes_raw: String(row.notes || ""),
            seasons_count: seasons.length,
            episodes_count: episodesCount
          };
        });

      setBouquets(allBouquets);
      setRows(nextRows);
      if (!selectedID && nextRows[0]) setSelectedID(nextRows[0].id);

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
      setError(err instanceof Error ? err.message : t("seriesPage.errors.loadData"));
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

  const openSeries = async (row: SeriesRow) => {
    if (isResellerViewOnly) return;
    try {
      setLoading(true);
      setError("");
      const details = await apiGet<{
        stream: { id: number; name: string; stream_type: string; bouquet_id: number; status: "active" | "disabled"; logo_url: string; epg_id: string; notes: string };
        sources: StreamSource[];
        settings: StreamSettings;
        nodes: StreamNode[];
      }>(`/api/streams/${row.stream_id}`);
      const meta = parseSeriesMetadata(details.stream.notes);
      const firstSource = (details.sources || []).find((item) => item.is_active) ?? details.sources?.[0];
      const selectedServers = (details.nodes || []).map((item) => `lb:${item.node_id}`);
      const profileID = String(meta.transcoding_profile || details.settings?.ffmpeg_profile_id || TRANSCODING_DISABLED);
      setEditor({
        ...emptyEditor,
        tmdb_id: String(meta.tmdb_id || details.stream.epg_id || ""),
        series_name: String(details.stream.name || ""),
        tmdb_results: String(meta.tmdb_results || details.stream.name || ""),
        series_path_url: String(firstSource?.source_url || ""),
        notes: String(meta.notes_text || ""),
        poster_url: String(details.stream.logo_url || ""),
        backdrop_url: String(meta.backdrop_url || ""),
        plot: String(meta.plot || ""),
        director: String(meta.director || ""),
        cast: String(meta.cast || ""),
        release_date: String(meta.release_date || ""),
        youtube_trailer: String(meta.youtube_trailer || ""),
        country: String(meta.country || ""),
        genres: String(meta.genres || ""),
        rating: String(meta.rating || ""),
        direct_source: profileID === TRANSCODING_DISABLED ? Boolean(meta.direct_source ?? true) : false,
        subtitle_location: String(meta.subtitle_location || ""),
        transcoding_profile: profileID,
        target_container: String(meta.target_container || "mp4"),
        selected_servers: selectedServers,
        process_movie: Boolean(meta.process_movie ?? true),
        bouquet_id: Number(details.stream.bouquet_id || 0) || "",
        tmdb_language: String(meta.tmdb_language || "en-US"),
        source_scope: String(meta.source_scope || selectedServers[0] || "main"),
        seasons: Array.isArray(meta.seasons) ? meta.seasons : []
      });
      setNewSeriesBouquetName("");
      setFolderEpisodesRows([]);
      setFolderEpisodesPath("");
      setTMDBItems([]);
      setTMDBSelectedID(0);
      setSelectedID(row.id);
      setMode("editor");
      setWizardTab("details");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("seriesPage.errors.openSeries"));
    } finally {
      setLoading(false);
    }
  };

  const startNewSeries = () => {
    if (isResellerViewOnly) return;
    setSelectedID(null);
    setEditor({ ...emptyEditor });
    setNewSeriesBouquetName("");
    setFolderEpisodesRows([]);
    setFolderEpisodesPath("");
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
    if (!importScope) setImportScope("main");
    if (!importRootPath) setImportRootPath("/home");
  };

  const searchTMDB = async (overrideQuery?: string, expectedYear?: number | null) => {
    const tmdbIDFromInput = Number(String(editor.tmdb_id || "").trim());
    const query = String(overrideQuery || editor.tmdb_results || editor.series_name || "").trim();
    if (!query && !(Number.isFinite(tmdbIDFromInput) && tmdbIDFromInput > 0)) {
      setError(t("seriesPage.errors.writeSeriesTitleFirst"));
      return;
    }
    try {
      setTMDBBusy(true);
      setError("");
      if (!overrideQuery && Number.isFinite(tmdbIDFromInput) && tmdbIDFromInput > 0) {
        const details = await apiPost<{
          tmdb_id: number;
          title?: string;
          overview?: string;
          release_date?: string;
          vote_average?: number;
          poster_url?: string;
          backdrop_url?: string;
        }>("/api/admin/tools/tmdb/details", {
          tmdb_id: Number(tmdbIDFromInput),
          media_type: "tv",
          language: editor.tmdb_language || "en-US"
        });
        const exact: TMDBItem = {
          tmdb_id: Number(details.tmdb_id || tmdbIDFromInput),
          title: String(details.title || ""),
          overview: String(details.overview || ""),
          vote_average: Number(details.vote_average || 0),
          first_air_date: String(details.release_date || ""),
          poster_url: String(details.poster_url || ""),
          backdrop_url: String(details.backdrop_url || "")
        };
        setTMDBItems([exact]);
        setTMDBSelectedID(Number(exact.tmdb_id || 0));
        return;
      }
      const resp = await apiPost<{ items: TMDBItem[] }>("/api/admin/tools/tmdb/search", {
        query,
        media_type: "tv",
        language: editor.tmdb_language || "en-US",
        first_air_date_year: Number.isFinite(Number(expectedYear)) && Number(expectedYear) > 1900 ? Number(expectedYear) : undefined,
        include_adult: false
      });
      let items = Array.isArray(resp.items) ? resp.items : [];
      if (!items.length && Number.isFinite(Number(expectedYear)) && Number(expectedYear) > 1900) {
        const fallback = await apiPost<{ items: TMDBItem[] }>("/api/admin/tools/tmdb/search", {
          query,
          media_type: "tv",
          language: editor.tmdb_language || "en-US",
          include_adult: false
        });
        items = Array.isArray(fallback.items) ? fallback.items : [];
      }
      items = items
        .slice()
        .sort((a, b) => scoreTMDBCandidate(b, query, expectedYear ?? null) - scoreTMDBCandidate(a, query, expectedYear ?? null));
      setTMDBItems(items);
      setTMDBSelectedID(items[0]?.tmdb_id ?? 0);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("seriesPage.errors.tmdbSearchFailed"));
    } finally {
      setTMDBBusy(false);
    }
  };

  const applyTMDBSelection = async () => {
    const item = tmdbItems.find((it) => Number(it.tmdb_id) === Number(tmdbSelectedID));
    if (!item) return;
    try {
      setTMDBBusy(true);
      setError("");
      const details = await apiPost<{
        tmdb_id: number;
        title?: string;
        overview?: string;
        release_date?: string;
        vote_average?: number;
        poster_url?: string;
        backdrop_url?: string;
        genres?: string;
        country?: string;
        director?: string;
        youtube_trailer?: string;
      }>("/api/admin/tools/tmdb/details", {
        tmdb_id: Number(item.tmdb_id),
        media_type: "tv",
        language: editor.tmdb_language || "en-US"
      });
      updateEditor({
        tmdb_id: String(details.tmdb_id || item.tmdb_id || ""),
        series_name: String(details.title || item.title || item.name || editor.series_name || ""),
        tmdb_results: String(details.title || item.title || item.name || editor.tmdb_results || ""),
        plot: String(details.overview || item.overview || editor.plot || ""),
        poster_url: String(details.poster_url || item.poster_url || editor.poster_url || ""),
        backdrop_url: String(details.backdrop_url || item.backdrop_url || editor.backdrop_url || ""),
        release_date: String(details.release_date || item.first_air_date || item.release_date || editor.release_date || ""),
        rating: Number.isFinite(Number(details.vote_average))
          ? String(details.vote_average)
          : Number.isFinite(Number(item.vote_average))
            ? String(item.vote_average)
            : editor.rating,
        genres: String(details.genres || editor.genres || ""),
        director: String(details.director || editor.director || ""),
        country: String(details.country || editor.country || ""),
        youtube_trailer: String(details.youtube_trailer || editor.youtube_trailer || "")
      });
    } catch {
      updateEditor({
        tmdb_id: String(item.tmdb_id || ""),
        series_name: String(item.title || item.name || editor.series_name || ""),
        tmdb_results: String(item.title || item.name || editor.tmdb_results || ""),
        plot: String(item.overview || editor.plot || ""),
        poster_url: String(item.poster_url || editor.poster_url || ""),
        backdrop_url: String(item.backdrop_url || editor.backdrop_url || ""),
        release_date: String(item.first_air_date || item.release_date || editor.release_date || ""),
        rating: Number.isFinite(Number(item.vote_average)) ? String(item.vote_average) : editor.rating
      });
    } finally {
      setTMDBBusy(false);
    }
  };

  const scanImportMultiple = async () => {
    if (!String(importRootPath || "").trim()) {
      setError(t("seriesPage.errors.rootFolderRequired"));
      return;
    }
    try {
      setImportBusy(true);
      setError("");
      setImportSummary(null);
      const resp = await apiPost<{ items: SeriesImportPreviewItem[] }>("/api/admin/series/import-multiple/scan", {
        scope: String(importScope || "main"),
        root_path: String(importRootPath || "").trim(),
        language: String(importLanguage || "en-US"),
        max_files: 20000
      });
      setImportRows(Array.isArray(resp.items) ? resp.items : []);
      setImportManualSearchByRow({});
    } catch (err) {
      setError(err instanceof Error ? err.message : t("seriesPage.errors.scanFolders"));
    } finally {
      setImportBusy(false);
    }
  };

  const toggleImportSelectAll = (selected: boolean) => {
    setImportRows((old) => old.map((row) => (row.importable ? { ...row, selected } : { ...row, selected: false })));
  };

  const toggleImportSelectAllFiltered = (selected: boolean) => {
    const ids = new Set(filteredImportRows.map((row) => row.id));
    setImportRows((old) =>
      old.map((row) => (ids.has(row.id) ? (row.importable ? { ...row, selected } : { ...row, selected: false }) : row))
    );
  };

  const toggleImportRow = (id: string, selected: boolean) => {
    setImportRows((old) => old.map((row) => (row.id === id ? (row.importable ? { ...row, selected } : { ...row, selected: false }) : row)));
  };

  const applyImportSelectLimit = () => {
    const limit = Number(importSelectLimit || 0);
    const allowed = Number.isFinite(limit) && limit > 0 ? limit : 0;
    let used = 0;
    setImportRows((old) =>
      old.map((row) => {
        if (!row.importable) return { ...row, selected: false };
        if (allowed > 0 && used < allowed) {
          used += 1;
          return { ...row, selected: true };
        }
        return { ...row, selected: false };
      })
    );
  };

  const setImportRowTMDBID = (id: string, tmdbID: number) => {
    setImportRows((old) => old.map((row) => (row.id === id ? { ...row, selected_tmdb_id: tmdbID } : row)));
  };

  const importCandidateLabel = (cand: SeriesImportTMDBCandidate) => {
    return `${cand.title || cand.tmdb_id}${cand.year > 0 ? ` (${cand.year})` : ""}${Number.isFinite(Number(cand.score)) ? ` - ${cand.score}%` : ""}`;
  };

  const getSelectedImportCandidate = (row: SeriesImportPreviewItem): SeriesImportTMDBCandidate | null => {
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

  const parseTMDBTVIDFromText = (value: string): number => {
    const input = String(value || "").trim();
    if (!input) return 0;
    if (/^\d{2,12}$/.test(input)) return Number(input);
    const patterns = [/themoviedb\.org\/tv\/(\d+)/i, /\btv\/(\d+)\b/i];
    for (const re of patterns) {
      const match = input.match(re);
      if (match?.[1]) return Number(match[1]);
    }
    return 0;
  };

  const openImportPosterPreview = (posterURL: string, title: string, x: number, y: number) => {
    if (!String(posterURL || "").trim()) return;
    setImportPosterPreview({ posterURL, title, x: x + 16, y: y + 16 });
  };

  const updateImportPosterPreviewPosition = (x: number, y: number) => {
    setImportPosterPreview((prev) => (prev ? { ...prev, x: x + 16, y: y + 16 } : prev));
  };

  const closeImportPosterPreview = () => setImportPosterPreview(null);

  const runImportManualTMDBSearch = async (row: SeriesImportPreviewItem, rawQuery: string) => {
    const query = String(rawQuery || "").trim();
    const explicitTMDBID = parseTMDBTVIDFromText(query);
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
        const details = await apiPost<{
          tmdb_id: number;
          title?: string;
          release_date?: string;
          poster_url?: string;
        }>("/api/admin/tools/tmdb/details", {
          tmdb_id: Number(explicitTMDBID),
          media_type: "tv",
          language: String(importLanguage || "en-US")
        });
        const y = Number(String(details.release_date || "").slice(0, 4));
        const mapped: SeriesImportTMDBCandidate = {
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
      const resp = await apiPost<{ items: TMDBItem[] }>("/api/admin/tools/tmdb/search", {
        query,
        media_type: "tv",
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
          } as SeriesImportTMDBCandidate;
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

  const queueImportManualSearch = (row: SeriesImportPreviewItem, query: string) => {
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

  const selectManualImportCandidate = (rowID: string, cand: SeriesImportTMDBCandidate) => {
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

  const onImportRowTMDBSelect = (row: SeriesImportPreviewItem, value: number) => {
    if (value === -1) {
      toggleImportManualSearch(row.id, true);
      return;
    }
    setImportRowTMDBID(row.id, value);
    toggleImportManualSearch(row.id, false);
  };

  const applyImportMultiple = async () => {
    const selectedCount = importRows.filter((row) => row.selected && row.importable).length;
    if (selectedCount <= 0) {
      setError(t("seriesPage.errors.selectAtLeastOneSeries"));
      return;
    }
    if (!(await showConfirmDialog(t("seriesPage.confirm.importSelectedSeries", { count: selectedCount })))) return;
    try {
      setImportBusy(true);
      setError("");
      const resp = await apiPost<{ created: number; updated: number; skipped: number; errors: Array<{ series_name?: string; error?: string }> }>("/api/admin/series/import-multiple/apply", {
        scope: String(importScope || "main"),
        language: String(importLanguage || "en-US"),
        items: importRows
      });
      setImportSummary(resp);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("seriesPage.errors.importSelectedEpisodes"));
    } finally {
      setImportBusy(false);
    }
  };

  const toggleFolderEpisodeRow = (rowID: string, selected: boolean) => {
    setFolderEpisodesRows((prev) => prev.map((row) => (row.id === rowID ? { ...row, selected } : row)));
  };

  const toggleFolderEpisodesAll = (selected: boolean) => {
    setFolderEpisodesRows((prev) => prev.map((row) => ({ ...row, selected })));
  };

  const applyFolderEpisodesToEditor = () => {
    const selectedRows = folderEpisodesRows.filter((row) => row.selected);
    if (!selectedRows.length) {
      setError(t("seriesPage.errors.selectAtLeastOneEpisode"));
      return;
    }
    setError("");
    setEditor((prev) => {
      const seasons = [...(prev.seasons || [])].map((season) => ({ ...season, episodes: [...(season.episodes || [])] }));
      const seasonMap = new Map<number, SeriesSeason>();
      for (const season of seasons) {
        const no = Number(season.season_number || 0);
        if (no > 0) seasonMap.set(no, season);
      }
      for (const row of selectedRows) {
        const seasonNo = Number(row.season_number || 0) > 0 ? Number(row.season_number) : 1;
        const episodeNo = Number(row.episode_number || 0);
        const sourceURL = String(row.file_path || "").trim();
        if (!sourceURL) continue;
        let season = seasonMap.get(seasonNo);
        if (!season) {
          season = newSeason(seasonNo);
          season.season_number = seasonNo;
          season.name = `Season ${seasonNo}`;
          season.episodes = [];
          seasons.push(season);
          seasonMap.set(seasonNo, season);
        }
        if ((season.episodes || []).some((ep) => String(ep.source_url || "").trim() === sourceURL)) {
          continue;
        }
        const resolvedEpisodeNo =
          episodeNo > 0 ? episodeNo : Math.max(0, ...(season.episodes || []).map((ep) => Number(ep.episode_number || 0))) + 1;
        season.episodes = [
          ...(season.episodes || []),
          {
            id: `episode-folder-${Date.now()}-${Math.random().toString(16).slice(2)}`,
            episode_number: resolvedEpisodeNo,
            title: String(row.episode_title || "").trim() || `Episode ${resolvedEpisodeNo}`,
            source_url: sourceURL,
            runtime: "",
            release_date: "",
            plot: "",
            tmdb_id: "",
            poster_url: ""
          }
        ];
      }
      for (const season of seasons) {
        season.episodes = [...(season.episodes || [])].sort((a, b) => Number(a.episode_number || 0) - Number(b.episode_number || 0));
      }
      seasons.sort((a, b) => Number(a.season_number || 0) - Number(b.season_number || 0));
      const nextScope = String(folderEpisodesScope || prev.source_scope || "main");
      const nextServers =
        nextScope.startsWith("lb:") && !prev.selected_servers.includes(nextScope) ? [...prev.selected_servers, nextScope] : prev.selected_servers;
      return { ...prev, seasons, source_scope: nextScope, selected_servers: nextServers };
    });
  };

  const goNext = () => {
    if (wizardTab === "details") setWizardTab("information");
    else if (wizardTab === "information") setWizardTab("advanced");
    else if (wizardTab === "advanced") setWizardTab("server");
    else if (wizardTab === "server") setWizardTab("seasons");
  };

  const goPrevious = () => {
    if (wizardTab === "seasons") setWizardTab("server");
    else if (wizardTab === "server") setWizardTab("advanced");
    else if (wizardTab === "advanced") setWizardTab("information");
    else if (wizardTab === "information") setWizardTab("details");
  };

  const saveSeries = async () => {
    if (!editor.series_name.trim()) {
      setError(t("seriesPage.errors.seriesNameRequired"));
      return;
    }
    let bouquetID = Number(editor.bouquet_id || 0);
    if (!Number.isFinite(bouquetID) || bouquetID <= 0) {
      const requestedName = String(newSeriesBouquetName || editor.series_name || "").trim();
      if (!requestedName) {
        setError(t("seriesPage.errors.selectSeriesBouquet"));
        return;
      }
      const normalizedRequested = requestedName.toLowerCase();
      const existingBouquet = seriesBouquets.find((item) => String(item.name || "").trim().toLowerCase() === normalizedRequested);
      if (existingBouquet && Number(existingBouquet.id) > 0) {
        bouquetID = Number(existingBouquet.id);
      } else {
        try {
          const created = await apiPost<{ bouquet?: Bouquet }>("/api/bouquets", {
            name: requestedName,
            url_name: "",
            content_type: "series",
            description: "",
            status: "active"
          });
          bouquetID = Number(created?.bouquet?.id || 0);
        } catch (err) {
          setError(err instanceof Error ? err.message : t("seriesPage.errors.selectSeriesBouquet"));
          return;
        }
      }
      if (!Number.isFinite(bouquetID) || bouquetID <= 0) {
        setError(t("seriesPage.errors.selectSeriesBouquet"));
        return;
      }
      setEditor((prev) => ({ ...prev, bouquet_id: bouquetID }));
      setBouquets((prev) => {
        if (prev.some((item) => Number(item.id) === bouquetID)) return prev;
        return [...prev, { id: bouquetID, name: requestedName, content_type: "series", status: "active" }];
      });
    }
    if (!editor.series_path_url.trim() && editor.seasons.length <= 0) {
      setError(t("seriesPage.errors.provideSeriesPathOrEpisode"));
      return;
    }
    const parsedNodes = (editor.selected_servers || [])
      .map((id) => Number(String(id).replace("lb:", "").trim()))
      .filter((id) => Number.isFinite(id) && id > 0);
    let uniqueNodes = Array.from(new Set(parsedNodes));
    if (isLocalFilesystemPath(editor.series_path_url)) {
      const sourceScope = String(editor.source_scope || "").trim();
      let sourceNodeID = 0;
      if (sourceScope.startsWith("lb:")) {
        sourceNodeID = Number(sourceScope.replace("lb:", "").trim());
      } else if (!sourceScope || sourceScope === "main") {
        const mainNode = lbNodes.find((item) => String(item.role).toUpperCase() === "MAIN" || Number(item.delivery_node_id || 0) > 0);
        sourceNodeID = mainNode ? deliveryNodeNumericId(mainNode) : 0;
      } else {
        setError(t("seriesPage.errors.localFileRequiresLb"));
        return;
      }
      if (!Number.isFinite(sourceNodeID) || sourceNodeID <= 0) {
        setError(t("seriesPage.errors.invalidPathServer"));
        return;
      }
      uniqueNodes = [sourceNodeID];
    }
    const transcodingProfile = String(editor.transcoding_profile || TRANSCODING_DISABLED);
    const directSource = transcodingProfile === TRANSCODING_DISABLED;
    const payload = {
      name: editor.series_name.trim(),
      stream_type: directSource ? "direct_source" : "ts_source",
      bouquet_id: bouquetID,
      status: selectedRow?.status === "DISABLED" ? "disabled" : "active",
      logo_url: editor.poster_url.trim(),
      epg_id: editor.tmdb_id.trim(),
      notes: buildSeriesMetadata({
        ...editor,
        direct_source: directSource
      }),
      sources: editor.series_path_url.trim()
        ? [
            {
              source_url: editor.series_path_url.trim(),
              priority: 1,
              is_active: true,
              source_type: inferSourceType(editor.series_path_url.trim())
            }
          ]
        : [],
      settings: {
        delivery_mode: "direct",
        ffmpeg_profile_id: directSource ? "" : transcodingProfile,
        on_demand: true,
        use_cache: true,
        restart_on_fail: true,
        scheduled_restart_enabled: false,
        probe_timeout_sec: 5,
        read_timeout_sec: 15,
        user_agent: "",
        http_referrer: "",
        custom_headers_json: {}
      },
      nodes: uniqueNodes.map((nodeID) => ({ node_id: nodeID, role: "primary", is_enabled: true }))
    };
    try {
      setSaving(true);
      setError("");
      if (selectedID) await apiPatch(`/api/streams/${selectedID}`, payload);
      else await apiPost("/api/streams", payload);
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("seriesPage.errors.save"));
    } finally {
      setSaving(false);
    }
  };

  const deleteSeries = async (row: SeriesRow) => {
    if (!(await showConfirmDialog(t("seriesPage.confirm.deleteSeries", { name: row.name })))) return;
    try {
      setSaving(true);
      setError("");
      await apiDelete(`/api/streams/${row.stream_id}`);
      if (selectedID === row.id) startNewSeries();
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("seriesPage.errors.delete"));
    } finally {
      setSaving(false);
    }
  };

  const toggleSeriesStatus = async (row: SeriesRow) => {
    const next = row.status === "ACTIVE" ? "disabled" : "active";
    if (!(await showConfirmDialog(t("seriesPage.confirm.toggleStatus", { action: next === "active" ? t("seriesPage.actions.enable") : t("seriesPage.actions.disable"), name: row.name })))) return;
    try {
      setSaving(true);
      setError("");
      await apiPatch(`/api/streams/${row.stream_id}`, { status: next });
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("seriesPage.errors.updateStatus"));
    } finally {
      setSaving(false);
    }
  };

  const openViewersDialog = async (row: SeriesRow) => {
    try {
      setLoading(true);
      setError("");
      const resp = await apiGet<{ items: ViewerItem[] }>(`/api/streams/${row.stream_id}/viewers`);
      setViewerDialog({ streamId: row.stream_id, streamName: row.name, items: Array.isArray(resp.items) ? resp.items : [] });
    } catch (err) {
      setError(err instanceof Error ? err.message : t("seriesPage.errors.loadViewers"));
    } finally {
      setLoading(false);
    }
  };

  const killViewerConnections = async (lineID: number) => {
    if (!(await showConfirmDialog(t("seriesPage.confirm.killConnection"), t("seriesPage.titles.killConnection")))) return;
    try {
      setLoading(true);
      setError("");
      await apiPost(`/api/lines/${lineID}/kill`, {});
      if (viewerDialog) {
        const resp = await apiGet<{ items: ViewerItem[] }>(`/api/streams/${viewerDialog.streamId}/viewers`);
        setViewerDialog({ ...viewerDialog, items: Array.isArray(resp.items) ? resp.items : [] });
      }
      await loadAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("seriesPage.errors.killConnection"));
    } finally {
      setLoading(false);
    }
  };

  const addSeason = () => {
    const nextNo = Math.max(0, ...editor.seasons.map((s) => Number(s.season_number || 0))) + 1;
    updateEditor({ seasons: [...editor.seasons, newSeason(nextNo)] });
  };

  const removeSeason = (seasonID: string) => {
    updateEditor({ seasons: editor.seasons.filter((s) => s.id !== seasonID) });
  };

  const patchSeason = (seasonID: string, patch: Partial<SeriesSeason>) => {
    updateEditor({
      seasons: editor.seasons.map((s) => (s.id === seasonID ? { ...s, ...patch } : s))
    });
  };

  const addEpisode = (seasonID: string) => {
    updateEditor({
      seasons: editor.seasons.map((s) => {
        if (s.id !== seasonID) return s;
        const nextNo = Math.max(0, ...(s.episodes || []).map((e) => Number(e.episode_number || 0))) + 1;
        return { ...s, episodes: [...(s.episodes || []), newEpisode(nextNo)] };
      })
    });
  };

  const removeEpisode = (seasonID: string, episodeID: string) => {
    updateEditor({
      seasons: editor.seasons.map((s) => (s.id !== seasonID ? s : { ...s, episodes: (s.episodes || []).filter((e) => e.id !== episodeID) }))
    });
  };

  const patchEpisode = (seasonID: string, episodeID: string, patch: Partial<SeasonEpisode>) => {
    updateEditor({
      seasons: editor.seasons.map((s) => {
        if (s.id !== seasonID) return s;
        return { ...s, episodes: (s.episodes || []).map((e) => (e.id === episodeID ? { ...e, ...patch } : e)) };
      })
    });
  };

  return (
    <>
      <PageHeader title={t("seriesPage.title")} />
      <FilterBar>
        <button className={`btn ${mode === "list" ? "btn-primary" : "btn-secondary"}`} onClick={() => setMode("list")} disabled={loading || saving || importBusy}>
          {t("seriesPage.actions.viewSeries")}
        </button>
        {!isResellerViewOnly ? (
          <>
            <button className={`btn ${mode === "editor" ? "btn-primary" : "btn-secondary"}`} onClick={startNewSeries} disabled={loading || saving || importBusy}>
              {t("seriesPage.actions.addSeries")}
            </button>
            <button className={`btn ${mode === "import_multiple" ? "btn-primary" : "btn-secondary"}`} onClick={startImportMultiple} disabled={loading || saving || importBusy}>
              {t("seriesPage.actions.importMultiple")}
            </button>
          </>
        ) : null}
        <button className="btn btn-secondary" onClick={() => void loadAll()} disabled={loading || saving}>
          {t("seriesPage.actions.refresh")}
        </button>
      </FilterBar>
      {error ? <p className="error-text">{error}</p> : null}

      {mode === "editor" && selectedRow ? (
        <section className="card vod-preview-card">
          <div className="vod-preview-left">
            <img src={selectedRow.poster_url || "https://via.placeholder.com/120x170?text=Poster"} alt={selectedRow.name} className="vod-poster" />
            <div className="vod-meta-list">
              <small>{`Rating: ${selectedRow.rating || "No info"}`}</small>
              <small>{`Release: ${selectedRow.release_date || "No info"}`}</small>
              <small>{`Genre: ${selectedRow.genres || "No info"}`}</small>
              <small>{`Director: ${selectedRow.director || "No info"}`}</small>
              <small>{`Seasons: ${selectedRow.seasons_count}`}</small>
              <small>{`Episodes: ${selectedRow.episodes_count}`}</small>
            </div>
          </div>
          <div className="vod-preview-right">
            <img src={selectedRow.backdrop_url || "https://via.placeholder.com/1000x260?text=Backdrop"} alt={`${selectedRow.name} backdrop`} className="vod-backdrop" />
            <small>{`Description: ${selectedRow.description || "No info"}`}</small>
          </div>
        </section>
      ) : null}

      {mode === "list" ? (
      <section className="card">
        <div className="row-between">
          <h3 style={{ margin: 0 }}>{t("seriesPage.sections.series")}</h3>
          <div className="inline-actions">
            <span className="page-note">{t("seriesPage.stats.total", { value: rows.length })}</span>
            <span className="page-note">{t("seriesPage.stats.filtered", { value: filteredRows.length })}</span>
          </div>
        </div>
        <FilterBar>
          <input placeholder={t("seriesPage.placeholders.search")} value={search} onChange={(e) => setSearch(e.target.value)} />
        </FilterBar>
        <div className="table-wrap" style={{ marginTop: 10 }}>
          <table className="table">
            <thead>
              <tr>
                <th>{t("seriesPage.columns.id")}</th>
                <th>{t("seriesPage.columns.poster")}</th>
                <th>{t("seriesPage.columns.name")}</th>
                <th>{t("seriesPage.columns.genre")}</th>
                <th>{t("seriesPage.columns.rating")}</th>
                <th>{t("seriesPage.columns.bouquet")}</th>
                {!isResellerViewOnly ? <th>{t("seriesPage.columns.clients")}</th> : null}
                <th>{t("seriesPage.columns.seasons")}</th>
                <th>{t("seriesPage.columns.episodes")}</th>
                <th>{t("seriesPage.columns.status")}</th>
                {!isResellerViewOnly ? <th>{t("seriesPage.columns.actions")}</th> : null}
              </tr>
            </thead>
            <tbody>
              {filteredRows.length ? (
                filteredRows.map((row) => (
                  <tr key={`series-row-${row.id}`}>
                    <td>{row.id}</td>
                    <td>
                      {row.poster_url ? (
                        <img
                          src={row.poster_url}
                          alt={row.name}
                          style={{ width: 34, height: 50, objectFit: "cover", borderRadius: 6, display: "block" }}
                        />
                      ) : (
                        <span className="muted-row">-</span>
                      )}
                    </td>
                    <td>{row.name}</td>
                    <td>{row.genres || "-"}</td>
                    <td>{row.rating || "-"}</td>
                    <td>{row.bouquet}</td>
                    {!isResellerViewOnly ? (
                      <td>
                        {row.clients > 0 ? (
                          <button className="btn btn-secondary" type="button" onClick={() => void openViewersDialog(row)} disabled={loading || saving}>
                            {row.clients}
                          </button>
                        ) : (
                          0
                        )}
                      </td>
                    ) : null}
                    <td>{row.seasons_count}</td>
                    <td>{row.episodes_count}</td>
                    <td>
                      <span className={`status ${row.status === "ACTIVE" ? "status-active" : "status-disabled"}`}>{row.status}</span>
                    </td>
                    {!isResellerViewOnly ? (
                      <td className="actions">
                        <button className="btn btn-secondary" onClick={() => void toggleSeriesStatus(row)} disabled={loading || saving}>
                          {row.status === "ACTIVE" ? t("seriesPage.actions.disable") : t("seriesPage.actions.enable")}
                        </button>
                        <button className="btn btn-secondary" onClick={() => void openSeries(row)} disabled={loading || saving}>
                          {t("common.edit")}
                        </button>
                        <button className="btn btn-danger" onClick={() => void deleteSeries(row)} disabled={loading || saving}>
                          {t("common.delete")}
                        </button>
                      </td>
                    ) : null}
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={isResellerViewOnly ? 9 : 11} className="muted-row">
                    {t("seriesPage.empty.noEntriesFound")}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>
      ) : null}

      {mode === "editor" ? (
      <section className="card">
        <div className="vod-wizard-tabs">
          <button className={`btn ${wizardTab === "details" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("details")}>
            {t("seriesPage.tabs.details")}
          </button>
          <button className={`btn ${wizardTab === "information" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("information")}>
            {t("seriesPage.tabs.information")}
          </button>
          <button className={`btn ${wizardTab === "advanced" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("advanced")}>
            {t("seriesPage.tabs.advanced")}
          </button>
          <button className={`btn ${wizardTab === "server" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("server")}>
            {t("seriesPage.tabs.server")}
          </button>
          <button className={`btn ${wizardTab === "seasons" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("seasons")}>
            {t("seriesPage.tabs.seasonsEpisodes")}
          </button>
        </div>

        {wizardTab === "details" ? (
          <div className="vod-form-grid">
            <label className="field">
              <span>{t("seriesPage.fields.tmdbId")}</span>
              <input value={editor.tmdb_id} onChange={(e) => updateEditor({ tmdb_id: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.seriesName")}</span>
              <input value={editor.series_name} onChange={(e) => updateEditor({ series_name: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.tmdbResults")}</span>
              <input value={editor.tmdb_results} onChange={(e) => updateEditor({ tmdb_results: e.target.value })} />
            </label>
            <div className="actions" style={{ alignItems: "end" }}>
              <button className="btn btn-secondary" onClick={() => void searchTMDB()} disabled={tmdbBusy || saving || loading}>
                {tmdbBusy ? t("common.searching") : t("seriesPage.actions.searchTmdb")}
              </button>
              <select value={tmdbSelectedID} onChange={(e) => setTMDBSelectedID(Number(e.target.value || 0))}>
                <option value={0}>{t("seriesPage.placeholders.selectTmdbResult")}</option>
                {tmdbItems.map((item) => (
                  <option key={`series-tmdb-${item.tmdb_id}`} value={item.tmdb_id}>
                    {`${tmdbResultTitle(item)}${tmdbResultYear(item) ? ` (${tmdbResultYear(item)})` : ""}`}
                  </option>
                ))}
              </select>
              <button className="btn btn-secondary" onClick={() => void applyTMDBSelection()} disabled={!tmdbSelectedID || tmdbBusy}>
                {t("common.apply")}
              </button>
            </div>
            <label className="field">
              <span>{t("seriesPage.fields.plotLanguage")}</span>
              <select value={editor.tmdb_language} onChange={(e) => updateEditor({ tmdb_language: e.target.value })}>
                {TMDB_LANGUAGE_OPTIONS.map((lang) => (
                  <option key={`series-tmdb-lang-${lang.value}`} value={lang.value}>
                    {lang.label}
                  </option>
                ))}
              </select>
            </label>
            {selectedTMDBItem ? (
              <div className="vod-tmdb-selected-preview">
                <img src={selectedTMDBItem.poster_url || "https://via.placeholder.com/56x84?text=No+Poster"} alt={tmdbResultTitle(selectedTMDBItem)} className="vod-tmdb-selected-poster" />
                <div>
                  <small className="page-note">{t("seriesPage.labels.tmdb")}</small>
                  <div className="vod-tmdb-selected-title">
                    {tmdbResultTitle(selectedTMDBItem)}
                    {tmdbResultYear(selectedTMDBItem) ? ` (${tmdbResultYear(selectedTMDBItem)})` : ""}
                  </div>
                </div>
              </div>
            ) : null}
            <label className="field">
              <span className="vod-field-label-actions">
                {t("seriesPage.fields.seriesPathUrl")}
                <button className="btn btn-secondary btn-mini" type="button" onClick={() => void openFileBrowser("series_file", editor.source_scope || editor.selected_servers[0] || "main")} disabled={loading || saving}>
                  {t("common.browse")}
                </button>
              </span>
              <input value={editor.series_path_url} onChange={(e) => updateEditor({ series_path_url: e.target.value })} />
              <small className="page-note">{t("seriesPage.labels.pathServerValue", { value: scopeLabelByID[editor.source_scope] || editor.source_scope || "MAIN" })}</small>
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.pathServer")}</span>
              <select value={editor.source_scope} onChange={(e) => updateEditor({ source_scope: e.target.value })}>
                {fileBrowserScopeOptions.map((opt) => (
                  <option key={`series-path-scope-${opt.id}`} value={opt.id}>
                    {opt.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.bouquetSeries")}</span>
              <select value={editor.bouquet_id} onChange={(e) => updateEditor({ bouquet_id: Number(e.target.value) || "" })}>
                <option value="">{t("seriesPage.placeholders.selectBouquet")}</option>
                {seriesBouquets.map((bouquet) => (
                  <option key={`series-bouquet-${bouquet.id}`} value={bouquet.id}>
                    {bouquet.name}
                  </option>
                ))}
              </select>
            </label>
            {!editor.bouquet_id ? (
              <label className="field">
                <span>{t("bouquets.fields.name")}</span>
                <input
                  value={newSeriesBouquetName !== "" ? newSeriesBouquetName : editor.series_name}
                  onChange={(e) => setNewSeriesBouquetName(e.target.value)}
                  placeholder={t("seriesPage.fields.seriesName")}
                />
                <small className="page-note">{t("bouquets.actions.newBouquet")}</small>
              </label>
            ) : null}
          </div>
        ) : null}

        {wizardTab === "information" ? (
          <div className="vod-form-grid">
            <label className="field vod-form-span-2">
              <span>{t("seriesPage.fields.plot")}</span>
              <textarea rows={4} value={editor.plot} onChange={(e) => updateEditor({ plot: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.posterUrl")}</span>
              <input value={editor.poster_url} onChange={(e) => updateEditor({ poster_url: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.backdropUrl")}</span>
              <input value={editor.backdrop_url} onChange={(e) => updateEditor({ backdrop_url: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.director")}</span>
              <input value={editor.director} onChange={(e) => updateEditor({ director: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.cast")}</span>
              <input value={editor.cast} onChange={(e) => updateEditor({ cast: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.releaseDate")}</span>
              <input value={editor.release_date} onChange={(e) => updateEditor({ release_date: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.country")}</span>
              <input value={editor.country} onChange={(e) => updateEditor({ country: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.genres")}</span>
              <input value={editor.genres} onChange={(e) => updateEditor({ genres: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.rating")}</span>
              <input value={editor.rating} onChange={(e) => updateEditor({ rating: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.youtubeTrailer")}</span>
              <input value={editor.youtube_trailer} onChange={(e) => updateEditor({ youtube_trailer: e.target.value })} />
            </label>
            <label className="field vod-form-span-2">
              <span>{t("seriesPage.fields.notes")}</span>
              <textarea rows={3} value={editor.notes} onChange={(e) => updateEditor({ notes: e.target.value })} />
            </label>
          </div>
        ) : null}

        {wizardTab === "advanced" ? (
          <div className="vod-form-grid">
            <label className="field">
              <span>{t("seriesPage.fields.transcodingProfile")}</span>
              <select value={editor.transcoding_profile} onChange={(e) => updateEditor({ transcoding_profile: e.target.value })}>
                <option value={TRANSCODING_DISABLED}>{TRANSCODING_DISABLED}</option>
                {ffmpegProfiles.map((profile) => (
                  <option key={`series-profile-${profile.id}`} value={profile.id}>
                    {profile.name}
                  </option>
                ))}
              </select>
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.targetContainer")}</span>
              <input value={editor.target_container} onChange={(e) => updateEditor({ target_container: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.subtitleLocation")}</span>
              <input value={editor.subtitle_location} onChange={(e) => updateEditor({ subtitle_location: e.target.value })} />
            </label>
            <label className="field">
              <span>{t("seriesPage.fields.directSource")}</span>
              <select value={editor.direct_source ? "1" : "0"} onChange={(e) => updateEditor({ direct_source: e.target.value === "1" })}>
                <option value="1">{t("common.enabled")}</option>
                <option value="0">{t("common.disabled")}</option>
              </select>
            </label>
          </div>
        ) : null}

        {wizardTab === "server" ? (
          <div className="vod-form-grid">
            <label className="field vod-form-span-2">
              <span>{t("seriesPage.fields.executionServersLb")}</span>
              <div className="vod-server-tree">
                {lbNodes.length ? (
                  lbNodes.map((node) => (
                    <label key={`series-server-${node.id}`} className="vod-server-item">
                      <input
                        type="checkbox"
                        checked={editor.selected_servers.includes(node.id)}
                        onChange={(e) => {
                          if (e.target.checked) updateEditor({ selected_servers: Array.from(new Set([...editor.selected_servers, node.id])) });
                          else updateEditor({ selected_servers: editor.selected_servers.filter((id) => id !== node.id) });
                        }}
                      />
                      <span>{node.name}</span>
                    </label>
                  ))
                ) : (
                  <small className="muted-row">{t("seriesPage.empty.noLbServersAvailable")}</small>
                )}
              </div>
            </label>
          </div>
        ) : null}

        {wizardTab === "seasons" ? (
          <div className="vod-form-grid">
            <div className="field vod-form-span-2">
              <span className="vod-field-label-actions">
                {t("seriesPage.sections.seasonsEpisodes")}
                <button className="btn btn-secondary btn-mini" type="button" onClick={addSeason}>
                  {t("seriesPage.actions.addSeason")}
                </button>
                <button
                  className="btn btn-secondary btn-mini"
                  type="button"
                  onClick={() => void openFileBrowser("episodes_folder", editor.source_scope || editor.selected_servers[0] || "main", editor.series_path_url)}
                  disabled={folderEpisodesBusy}
                >
                  {folderEpisodesBusy ? t("common.scanning") : t("seriesPage.actions.scanEpisodesFolder")}
                </button>
              </span>
              <small className="page-note">{t("seriesPage.stats.seasonsEpisodes", { seasons: editor.seasons.length, episodes: totalEpisodes })}</small>
              {folderEpisodesRows.length ? (
                <div className="card" style={{ marginTop: 8, marginBottom: 8 }}>
                  <div className="row-between">
                    <small className="page-note">{t("seriesPage.stats.detectedEpisodes", { value: folderEpisodesRows.length, path: folderEpisodesPath || "-" })}</small>
                    <div className="inline-actions">
                      <button className="btn btn-secondary btn-mini" type="button" onClick={() => toggleFolderEpisodesAll(true)}>
                        {t("common.selectAll")}
                      </button>
                      <button className="btn btn-secondary btn-mini" type="button" onClick={() => toggleFolderEpisodesAll(false)}>
                        {t("common.unselectAll")}
                      </button>
                      <button className="btn btn-primary btn-mini" type="button" onClick={applyFolderEpisodesToEditor}>
                        {t("seriesPage.actions.addSelectedEpisodes")}
                      </button>
                    </div>
                  </div>
                  <div className="table-wrap" style={{ marginTop: 8 }}>
                    <table className="table">
                      <thead>
                        <tr>
                          <th>{t("seriesPage.columns.select")}</th>
                          <th>{t("seriesPage.columns.season")}</th>
                          <th>{t("seriesPage.columns.episode")}</th>
                          <th>{t("seriesPage.columns.title")}</th>
                          <th>{t("seriesPage.columns.file")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {folderEpisodesRows.map((row) => (
                          <tr key={`series-folder-row-${row.id}`}>
                            <td>
                              <input type="checkbox" checked={Boolean(row.selected)} onChange={(e) => toggleFolderEpisodeRow(row.id, e.target.checked)} />
                            </td>
                            <td>{row.season_number}</td>
                            <td>{row.episode_number}</td>
                            <td>{row.episode_title || "-"}</td>
                            <td>
                              <code>{row.file_path}</code>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              ) : null}
              <div style={{ display: "grid", gap: 10, marginTop: 8 }}>
                {editor.seasons.length ? (
                  editor.seasons
                    .slice()
                    .sort((a, b) => Number(a.season_number || 0) - Number(b.season_number || 0))
                    .map((season) => (
                      <div key={`season-card-${season.id}`} className="card" style={{ margin: 0 }}>
                        <FilterBar>
                          <label className="field" style={{ minWidth: 140 }}>
                            <span>{t("seriesPage.fields.seasonNumber")}</span>
                            <input type="number" value={season.season_number} onChange={(e) => patchSeason(season.id, { season_number: Number(e.target.value || 0) })} />
                          </label>
                          <label className="field" style={{ minWidth: 260 }}>
                            <span>{t("seriesPage.columns.name")}</span>
                            <input value={season.name} onChange={(e) => patchSeason(season.id, { name: e.target.value })} />
                          </label>
                          <label className="field" style={{ minWidth: 220 }}>
                            <span>{t("seriesPage.fields.releaseDate")}</span>
                            <input value={season.release_date} onChange={(e) => patchSeason(season.id, { release_date: e.target.value })} />
                          </label>
                          <button className="btn btn-secondary" type="button" onClick={() => addEpisode(season.id)}>
                            {t("seriesPage.actions.addEpisode")}
                          </button>
                          <button className="btn btn-danger" type="button" onClick={() => removeSeason(season.id)}>
                            {t("seriesPage.actions.removeSeason")}
                          </button>
                        </FilterBar>
                        <label className="field">
                          <span>{t("seriesPage.fields.seasonPlot")}</span>
                          <textarea rows={2} value={season.plot} onChange={(e) => patchSeason(season.id, { plot: e.target.value })} />
                        </label>
                        <div className="table-wrap" style={{ marginTop: 8 }}>
                          <table className="table">
                            <thead>
                              <tr>
                                <th>{t("seriesPage.columns.episodeNumber")}</th>
                                <th>{t("seriesPage.columns.title")}</th>
                                <th>{t("seriesPage.columns.sourceUrlPath")}</th>
                                <th>{t("seriesPage.columns.runtime")}</th>
                                <th>{t("seriesPage.columns.release")}</th>
                                <th>{t("seriesPage.columns.actions")}</th>
                              </tr>
                            </thead>
                            <tbody>
                              {(season.episodes || []).length ? (
                                season.episodes
                                  .slice()
                                  .sort((a, b) => Number(a.episode_number || 0) - Number(b.episode_number || 0))
                                  .map((ep) => (
                                    <tr key={`ep-row-${season.id}-${ep.id}`}>
                                      <td style={{ minWidth: 70 }}>
                                        <input type="number" value={ep.episode_number} onChange={(e) => patchEpisode(season.id, ep.id, { episode_number: Number(e.target.value || 0) })} />
                                      </td>
                                      <td style={{ minWidth: 220 }}>
                                        <input value={ep.title} onChange={(e) => patchEpisode(season.id, ep.id, { title: e.target.value })} />
                                      </td>
                                      <td style={{ minWidth: 300 }}>
                                        <div className="row-between" style={{ gap: 8 }}>
                                          <input value={ep.source_url} onChange={(e) => patchEpisode(season.id, ep.id, { source_url: e.target.value })} />
                                          <button
                                            className="btn btn-secondary"
                                            type="button"
                                            onClick={() => {
                                              setEpisodePickTarget({ seasonID: season.id, episodeID: ep.id });
                                              void openFileBrowser("series_file", editor.source_scope || editor.selected_servers[0] || "main");
                                            }}
                                          >
                                            {t("common.browse")}
                                          </button>
                                        </div>
                                      </td>
                                      <td style={{ minWidth: 120 }}>
                                        <input value={ep.runtime} onChange={(e) => patchEpisode(season.id, ep.id, { runtime: e.target.value })} />
                                      </td>
                                      <td style={{ minWidth: 140 }}>
                                        <input value={ep.release_date} onChange={(e) => patchEpisode(season.id, ep.id, { release_date: e.target.value })} />
                                      </td>
                                      <td className="actions" style={{ minWidth: 120 }}>
                                        <button className="btn btn-danger" type="button" onClick={() => removeEpisode(season.id, ep.id)}>
                                          {t("common.remove")}
                                        </button>
                                      </td>
                                    </tr>
                                  ))
                              ) : (
                                <tr>
                                  <td colSpan={6} className="muted-row">
                                    {t("seriesPage.empty.noEpisodesInSeason")}
                                  </td>
                                </tr>
                              )}
                            </tbody>
                          </table>
                        </div>
                      </div>
                    ))
                ) : (
                  <small className="muted-row">{t("seriesPage.empty.noSeasonsYet")}</small>
                )}
              </div>
            </div>
          </div>
        ) : null}

        <div className="inline-actions" style={{ marginTop: 10 }}>
          <button className="btn btn-secondary" onClick={goPrevious} disabled={wizardTab === "details"}>
            {t("common.previous")}
          </button>
          <button className="btn btn-secondary" onClick={goNext} disabled={wizardTab === "seasons"}>
            {t("common.next")}
          </button>
          <button className="btn btn-primary" onClick={() => void saveSeries()} disabled={saving || loading}>
            {saving ? t("common.saving") : t("common.save")}
          </button>
        </div>
      </section>
      ) : null}

      {mode === "import_multiple" ? (
      <section className="card">
        <div className="row-between">
          <h3 style={{ margin: 0 }}>{t("seriesPage.sections.importMultiple")}</h3>
          <span className="page-note">{t("seriesPage.stats.rows", { value: importRows.length })}</span>
        </div>
        <FilterBar>
          <label className="field">
            <span>{t("seriesPage.fields.server")}</span>
            <select value={importScope} onChange={(e) => setImportScope(e.target.value)}>
              {fileBrowserScopeOptions.map((opt) => (
                <option key={`series-import-scope-${opt.id}`} value={opt.id}>
                  {opt.name}
                </option>
              ))}
            </select>
          </label>
          <label className="field">
            <span className="vod-field-label-actions">
              {t("seriesPage.fields.rootFolder")}
              <button className="btn btn-secondary btn-mini" type="button" onClick={() => void openFileBrowser("import_root", importScope, importRootPath)} disabled={importBusy}>
                {t("common.browse")}
              </button>
            </span>
            <input value={importRootPath} onChange={(e) => setImportRootPath(e.target.value)} placeholder={t("seriesPage.placeholders.rootFolderPath")} />
          </label>
          <label className="field">
            <span>{t("seriesPage.fields.tmdbLanguage")}</span>
            <select value={importLanguage} onChange={(e) => setImportLanguage(e.target.value)}>
              {TMDB_LANGUAGE_OPTIONS.map((lang) => (
                <option key={`series-import-lang-${lang.value}`} value={lang.value}>
                  {lang.label}
                </option>
              ))}
            </select>
          </label>
          <button className="btn btn-primary" onClick={() => void scanImportMultiple()} disabled={importBusy}>
            {importBusy ? t("common.scanning") : t("seriesPage.actions.scanPreview")}
          </button>
        </FilterBar>
        <FilterBar>
          <input placeholder={t("seriesPage.placeholders.searchPreview")} value={importSearch} onChange={(e) => setImportSearch(e.target.value)} />
          <button className="btn btn-secondary" onClick={() => setHideFullyImported((old) => !old)} disabled={importBusy || importRows.length <= 0}>
            {hideFullyImported ? t("seriesPage.actions.showFullyImported") : t("seriesPage.actions.hideFullyImported")}
          </button>
          <button className="btn btn-secondary" onClick={() => toggleImportSelectAll(true)} disabled={importBusy || importRows.length <= 0}>
            {t("common.selectAll")}
          </button>
          <button className="btn btn-secondary" onClick={() => toggleImportSelectAll(false)} disabled={importBusy || importRows.length <= 0}>
            {t("common.unselectAll")}
          </button>
          <label className="field" style={{ minWidth: 180 }}>
            <span>{t("seriesPage.fields.importSeriesLimit")}</span>
            <input type="number" min={1} value={importSelectLimit} onChange={(e) => setImportSelectLimit(Number(e.target.value || 0))} />
          </label>
          <button className="btn btn-secondary" onClick={applyImportSelectLimit} disabled={importBusy || importRows.length <= 0}>
            {t("seriesPage.actions.selectFirstNSeries")}
          </button>
          <span className="page-note">{t("seriesPage.stats.selected", { value: importRows.filter((row) => row.selected && row.importable).length })}</span>
        </FilterBar>
        <div className="table-wrap" style={{ marginTop: 10 }}>
          <table className="table">
            <thead>
              <tr>
                <th>
                  <input
                    type="checkbox"
                    checked={filteredImportRows.filter((row) => row.importable).length > 0 && filteredImportRows.filter((row) => row.importable).every((row) => Boolean(row.selected))}
                    onChange={(e) => toggleImportSelectAllFiltered(e.target.checked)}
                    disabled={importBusy || filteredImportRows.filter((row) => row.importable).length <= 0}
                    title={t("seriesPage.columns.select")}
                  />
                </th>
                <th>{t("seriesPage.columns.series")}</th>
                <th>{t("seriesPage.columns.seasons")}</th>
                <th>{t("seriesPage.columns.episodes")}</th>
                <th>{t("seriesPage.columns.newEpisodes")}</th>
                <th>{t("seriesPage.columns.tmdbMatch")}</th>
                <th>{t("seriesPage.columns.chooseSeriesYear")}</th>
              </tr>
            </thead>
            <tbody>
              {filteredImportRows.length ? (
                filteredImportRows.map((row) => (
                  <tr key={`series-import-row-${row.id}`}>
                    <td>
                      <input type="checkbox" checked={Boolean(row.selected && row.importable)} onChange={(e) => toggleImportRow(row.id, e.target.checked)} disabled={!row.importable} />
                    </td>
                    <td>
                      <div className="dns-cell">
                        <span>{row.series_name || "-"}</span>
                        <small className="muted-row">{row.series_path || "-"}</small>
                        {!row.importable ? <small className="muted-row">{t("seriesPage.labels.alreadyImportedSeries")}</small> : null}
                      </div>
                    </td>
                    <td>{Number(row.season_count || 0)}</td>
                    <td>{Number(row.episode_count || 0)}</td>
                    <td>{Number(row.new_episode_count || 0)}</td>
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
                      <select value={Number(row.selected_tmdb_id || 0)} onChange={(e) => onImportRowTMDBSelect(row, Number(e.target.value || 0))} disabled={!row.importable}>
                        <option value={0}>{t("seriesPage.labels.noTmdb")}</option>
                        {(row.candidates || []).map((cand) => (
                          <option key={`series-import-cand-${row.id}-${cand.tmdb_id}`} value={cand.tmdb_id}>
                            {importCandidateLabel(cand)}
                          </option>
                        ))}
                        <option value={-1}>{t("seriesPage.labels.manualSearch")}</option>
                      </select>
                      {importManualSearchByRow[row.id]?.enabled && row.importable ? (
                        <div style={{ display: "grid", gap: 6, marginTop: 8 }}>
                          <input
                            placeholder={t("seriesPage.placeholders.manualTmdbSearchOrLink")}
                            value={importManualSearchByRow[row.id]?.query || ""}
                            onChange={(e) => queueImportManualSearch(row, e.target.value)}
                          />
                          {importManualSearchByRow[row.id]?.busy ? <small className="page-note">{t("common.searchingTmdb")}</small> : null}
                          {importManualSearchByRow[row.id]?.error ? <small className="error-text">{importManualSearchByRow[row.id]?.error}</small> : null}
                          {(importManualSearchByRow[row.id]?.items || []).length > 0 ? (
                            <div style={{ display: "grid", gap: 6, maxHeight: 220, overflowY: "auto" }}>
                              {(importManualSearchByRow[row.id]?.items || []).map((cand) => (
                                <button
                                  key={`series-import-manual-cand-${row.id}-${cand.tmdb_id}`}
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
                            <small className="muted-row">{t("seriesPage.empty.noTmdbResultsForQuery")}</small>
                          ) : null}
                        </div>
                      ) : null}
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={7} className="muted-row">
                    {t("seriesPage.empty.noPreviewRows")}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
        <div className="inline-actions" style={{ marginTop: 10 }}>
          <button className="btn btn-primary" onClick={() => void applyImportMultiple()} disabled={importBusy || importRows.filter((row) => row.selected && row.importable).length <= 0}>
            {importBusy ? t("common.importing") : t("seriesPage.actions.importSelected")}
          </button>
          {importSummary ? (
            <span className="page-note">{t("seriesPage.summary.import", { created: importSummary.created, updated: importSummary.updated, skipped: importSummary.skipped, errors: importSummary.errors.length })}</span>
          ) : null}
        </div>
      </section>
      ) : null}

      {fileBrowserOpen ? (
        <div className="modal-overlay" onClick={() => setFileBrowserOpen(false)}>
          <section className="modal-card" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>
                {fileBrowserPurpose === "import_root"
                  ? t("seriesPage.modal.selectImportRootFolder")
                  : fileBrowserPurpose === "episodes_folder"
                    ? t("seriesPage.modal.selectEpisodesFolder")
                    : t("seriesPage.modal.selectSeriesFile")}
              </h3>
            </div>
            <div className="modal-body">
              <div className="inline-form" style={{ marginBottom: 8 }}>
                <label className="field" style={{ minWidth: 240 }}>
                  <span>{t("seriesPage.fields.server")}</span>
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
                      <option key={`series-scope-opt-${opt.id}`} value={opt.id}>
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
                  <button
                    className="btn btn-primary"
                    type="button"
                    onClick={() => chooseImportRootFromBrowser({ name: fileBrowserPath, path: fileBrowserPath, is_dir: true })}
                    disabled={fileBrowserBusy || !fileBrowserPath}
                  >
                    {t("seriesPage.actions.useCurrentFolder")}
                  </button>
                ) : null}
              </div>
              <div className="inline-actions" style={{ marginBottom: 8 }}>
                {FILE_BROWSER_LOCATIONS.map((loc) => (
                  <button key={`series-loc-${loc.path}`} className="btn btn-secondary btn-mini" type="button" onClick={() => void loadFileBrowser(fileBrowserScope, loc.path)} disabled={fileBrowserBusy}>
                    {loc.label}
                  </button>
                ))}
              </div>
              <div className="inline-actions" style={{ marginBottom: 8 }}>
                <small className="page-note">{t("seriesPage.labels.currentPath")}</small>
                {fileBrowserBreadcrumbs.map((crumb) => (
                  <button
                    key={`series-crumb-${crumb.path}`}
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
                    placeholder={t("seriesPage.placeholders.searchFiles")}
                  />
                </label>
              </div>
              {fileBrowserError ? <p className="error-text">{fileBrowserError}</p> : null}
              <div className="table-wrap" style={{ maxHeight: "52vh", overflowY: "auto" }}>
                <table className="table">
                  <thead>
                    <tr>
                      <th>{t("seriesPage.columns.type")}</th>
                      <th>{t("seriesPage.columns.name")}</th>
                      <th>{t("seriesPage.columns.path")}</th>
                      <th>{t("seriesPage.columns.action")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {visibleFileBrowserEntries.length ? (
                      visibleFileBrowserEntries.map((entry) => (
                        <tr key={`series-fb-${entry.path}`}>
                          <td>{entry.is_dir ? t("seriesPage.labels.dir") : t("seriesPage.labels.file")}</td>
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
                                    {t("seriesPage.actions.useFolder")}
                                  </button>
                                ) : null}
                                {fileBrowserPurpose === "series_file" ? (
                                  <button className="btn btn-primary btn-mini" type="button" onClick={() => void chooseFileFromBrowser(entry)} disabled={fileBrowserBusy}>
                                    {t("seriesPage.actions.useFolder")}
                                  </button>
                                ) : null}
                                {fileBrowserPurpose === "episodes_folder" ? (
                                  <button className="btn btn-primary btn-mini" type="button" onClick={() => void chooseFileFromBrowser(entry)} disabled={fileBrowserBusy}>
                                    {t("seriesPage.actions.useFolder")}
                                  </button>
                                ) : null}
                              </div>
                            ) : (
                              fileBrowserPurpose === "series_file" ? (
                                <button className="btn btn-primary btn-mini" type="button" onClick={() => void chooseFileFromBrowser(entry)} disabled={fileBrowserBusy}>
                                  {t("seriesPage.actions.useFile")}
                                </button>
                              ) : <span className="muted-row">-</span>
                            )}
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={4} className="muted-row">
                          {fileBrowserBusy ? t("common.loading") : t("seriesPage.empty.noVideoFilesInPath")}
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
              <div className="inline-actions" style={{ marginTop: 8 }}>
                <small className="page-note">
                  {fileBrowserPurpose === "series_file"
                    ? "Tip: daca selectezi un fisier de pe LB, serverul LB este adaugat automat in tabul Server. Extensii video: mp4, mkv, ts, avi, mpg, mpeg."
                    : fileBrowserPurpose === "episodes_folder"
                      ? "Tip: alege folderul serialului; sistemul detecteaza automat episoadele din nume de tip S01E02 sau 1x02."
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
          <section className="modal-card" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{t("seriesPage.titles.activeViewersFor", { name: viewerDialog.streamName })}</h3>
            </div>
            <div className="modal-body">
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>{t("seriesPage.columns.user")}</th>
                      <th>{t("seriesPage.columns.lineId")}</th>
                      <th>{t("seriesPage.columns.ip")}</th>
                      <th>{t("seriesPage.columns.isp")}</th>
                      <th>{t("seriesPage.columns.asn")}</th>
                      <th>{t("seriesPage.columns.sessions")}</th>
                      <th>{t("seriesPage.columns.action")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {viewerDialog.items.length ? (
                      viewerDialog.items.map((row) => (
                        <tr key={`series-viewer-${row.line_id}-${row.ip || "noip"}`}>
                          <td>{row.username || "-"}</td>
                          <td>{row.line_id}</td>
                          <td>{row.ip || "-"}</td>
                          <td>{row.isp || "-"}</td>
                          <td>{row.asn || 0}</td>
                          <td>{row.active_sessions || 0}</td>
                          <td className="actions">
                            <button className="btn btn-danger" type="button" onClick={() => void killViewerConnections(row.line_id)} disabled={loading}>
                              {t("seriesPage.actions.kill")}
                            </button>
                          </td>
                        </tr>
                      ))
                    ) : (
                      <tr>
                        <td colSpan={7} className="muted-row">
                          {t("seriesPage.empty.noActiveViewers")}
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
            </div>
            <div className="modal-footer">
              <button className="btn btn-secondary" type="button" onClick={() => setViewerDialog(null)}>
                {t("common.close")}
              </button>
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
            zIndex: 2000,
            pointerEvents: "none"
          }}
        >
          <div
            style={{
              background: "rgba(8, 14, 24, 0.98)",
              border: "1px solid rgba(255,255,255,0.15)",
              borderRadius: 8,
              padding: 8,
              boxShadow: "0 8px 24px rgba(0,0,0,0.45)"
            }}
          >
            <img
              src={importPosterPreview.posterURL}
              alt={importPosterPreview.title || t("seriesPage.labels.tmdbPoster")}
              style={{ width: 210, height: 315, objectFit: "cover", borderRadius: 6, display: "block" }}
            />
            <small className="page-note" style={{ display: "block", marginTop: 6, maxWidth: 210, whiteSpace: "normal" }}>
              {importPosterPreview.title || t("seriesPage.labels.tmdb")}
            </small>
          </div>
        </div>
      ) : null}

      {dialogElement}
    </>
  );
}

