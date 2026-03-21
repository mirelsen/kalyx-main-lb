import { useEffect, useMemo, useState } from "react";
import FilterBar from "../components/FilterBar";
import PageHeader from "../components/PageHeader";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

type VodWizardTab = "details" | "information" | "advanced" | "server";
type VodMovieStatus = "ACTIVE" | "DISABLED";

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
};

type FFmpegProfileRef = {
  id: string;
  name: string;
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
  create_symlink?: boolean;
  custom_channel_sid?: string;
  subtitle_location?: string;
  transcoding_profile?: string;
  target_container?: string;
  remove_existing_subtitles?: boolean;
  selected_servers?: string[];
  process_movie?: boolean;
};

type VodMovieRow = {
  id: number;
  stream_id: number;
  name: string;
  category: string;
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
  create_symlink: boolean;
  custom_channel_sid: string;
  subtitle_location: string;
  transcoding_profile: string;
  target_container: string;
  remove_existing_subtitles: boolean;
  selected_servers: string[];
  process_movie: boolean;
  bouquet_id: number | "";
};

const emptyEditor: VodEditorState = {
  tmdb_id: "",
  movie_name: "",
  tmdb_results: "",
  movie_path_url: "",
  category_type: "",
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
  direct_source: false,
  create_symlink: false,
  custom_channel_sid: "",
  subtitle_location: "",
  transcoding_profile: "Transcoding Disabled",
  target_container: "mp4",
  remove_existing_subtitles: false,
  selected_servers: [],
  process_movie: true,
  bouquet_id: ""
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
    create_symlink: editor.create_symlink,
    custom_channel_sid: editor.custom_channel_sid || "",
    subtitle_location: editor.subtitle_location || "",
    transcoding_profile: editor.transcoding_profile || "",
    target_container: editor.target_container || "mp4",
    remove_existing_subtitles: editor.remove_existing_subtitles,
    selected_servers: editor.selected_servers || [],
    process_movie: editor.process_movie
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

export default function VodPage() {
  const { showConfirmDialog } = usePanelDialogs();
  const [mode, setMode] = useState<"list" | "editor">("list");
  const [wizardTab, setWizardTab] = useState<VodWizardTab>("details");
  const [search, setSearch] = useState("");
  const [categoryFilter, setCategoryFilter] = useState("all");
  const [statusFilter, setStatusFilter] = useState<"all" | VodMovieStatus>("all");
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [movies, setMovies] = useState<VodMovieRow[]>([]);
  const [bouquets, setBouquets] = useState<Bouquet[]>([]);
  const [categories, setCategories] = useState<Category[]>([]);
  const [lbNodes, setLBNodes] = useState<ServerNode[]>([]);
  const [ffmpegProfiles, setFFmpegProfiles] = useState<FFmpegProfileRef[]>([]);
  const [selectedMovieID, setSelectedMovieID] = useState<number | null>(null);
  const [editor, setEditor] = useState<VodEditorState>({ ...emptyEditor });
  const [tmdbBusy, setTMDBBusy] = useState(false);
  const [tmdbItems, setTMDBItems] = useState<VodTMDBItem[]>([]);
  const [tmdbSelectedID, setTMDBSelectedID] = useState<number>(0);

  const selectedMovie = useMemo(
    () => movies.find((movie) => movie.id === selectedMovieID) ?? null,
    [movies, selectedMovieID]
  );

  const vodBouquets = useMemo(() => bouquets.filter((item) => item.content_type === "vod"), [bouquets]);
  const vodCategories = useMemo(() => categories.filter((item) => item.type === "vod"), [categories]);
  const fallbackCategoryNames = useMemo(() => {
    const fromMovies = movies.map((item) => String(item.category || "").trim()).filter(Boolean);
    const fromBouquets = vodBouquets.map((item) => String(item.name || "").trim()).filter(Boolean);
    return Array.from(new Set([...fromMovies, ...fromBouquets]));
  }, [movies, vodBouquets]);
  const effectiveCategoryOptions = useMemo(
    () => (vodCategories.length ? vodCategories.map((item) => item.name) : fallbackCategoryNames),
    [vodCategories, fallbackCategoryNames]
  );
  const bouquetOptions = useMemo(() => vodBouquets.map((item) => item.name), [vodBouquets]);

  const filteredMovies = useMemo(() => {
    const q = search.trim().toLowerCase();
    return movies.filter((movie) => {
      if (categoryFilter !== "all" && movie.category !== categoryFilter) return false;
      if (statusFilter !== "all" && movie.status !== statusFilter) return false;
      if (!q) return true;
      return [movie.name, movie.category, String(movie.id)].join(" ").toLowerCase().includes(q);
    });
  }, [movies, search, categoryFilter, statusFilter]);

  const updateEditor = (patch: Partial<VodEditorState>) => setEditor((prev) => ({ ...prev, ...patch }));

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
          const categoryName = String(meta.category_type || vodBouquetByID.get(row.bouquet_id)?.name || row.bouquet_name || "VOD").trim();
          return {
            id: row.id,
            stream_id: row.id,
            name: row.name,
            category: categoryName || "VOD",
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
        setLBNodes((Array.isArray(serversResp.items) ? serversResp.items : []).filter((item) => String(item.id).startsWith("lb:")));
        setFFmpegProfiles(Array.isArray(ffResp.profiles) ? ffResp.profiles : []);
      } catch {
        setLBNodes([]);
        setFFmpegProfiles([]);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load VOD data");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadAll();
  }, []);

  const openMovie = async (movie: VodMovieRow) => {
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
      const categoryType = String(meta.category_type || movie.category || "").trim();
      const matchedCategory = vodCategories.find((item) => item.name === categoryType);
      const matchedBouquet = vodBouquets.find((item) => item.id === details.stream.bouquet_id);
      setEditor({
        ...emptyEditor,
        tmdb_id: String(meta.tmdb_id || details.stream.epg_id || ""),
        movie_name: String(details.stream.name || ""),
        tmdb_results: String(meta.tmdb_results || details.stream.name || ""),
        movie_path_url: String(firstSource?.source_url || ""),
        category_type: categoryType || String(matchedCategory?.name || ""),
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
        direct_source: Boolean(meta.direct_source ?? true),
        create_symlink: Boolean(meta.create_symlink),
        custom_channel_sid: String(meta.custom_channel_sid || ""),
        subtitle_location: String(meta.subtitle_location || ""),
        transcoding_profile: String(meta.transcoding_profile || details.settings?.ffmpeg_profile_id || "Transcoding Disabled"),
        target_container: String(meta.target_container || "mp4"),
        remove_existing_subtitles: Boolean(meta.remove_existing_subtitles),
        selected_servers: selectedServers,
        process_movie: Boolean(meta.process_movie ?? true),
        bouquet_id: Number(details.stream.bouquet_id || 0) || ""
      });
      setTMDBItems([]);
      setTMDBSelectedID(0);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to open VOD stream");
      return;
    } finally {
      setLoading(false);
    }
    setSelectedMovieID(movie.id);
    setMode("editor");
    setWizardTab("details");
  };

  const startNewMovie = () => {
    setSelectedMovieID(null);
    setEditor({ ...emptyEditor });
    setTMDBItems([]);
    setTMDBSelectedID(0);
    setMode("editor");
    setWizardTab("details");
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
      setError("Movie name is required.");
      return;
    }
    if (!editor.movie_path_url.trim()) {
      setError("Movie Path / URL is required.");
      return;
    }
    if (!editor.bouquet_id || Number(editor.bouquet_id) <= 0) {
      setError("Select VOD bouquet.");
      return;
    }
    setError("");
    const parsedNodes = (editor.selected_servers || [])
      .map((id) => Number(String(id).replace("lb:", "").trim()))
      .filter((id) => Number.isFinite(id) && id > 0);
    const uniqueNodes = Array.from(new Set(parsedNodes));
    const payload = {
      name: editor.movie_name.trim(),
      stream_type: "direct_source",
      bouquet_id: Number(editor.bouquet_id),
      status: "active",
      logo_url: editor.poster_url.trim(),
      epg_id: editor.tmdb_id.trim(),
      notes: buildVodMetadata(editor),
      sources: [
        {
          source_url: editor.movie_path_url.trim(),
          priority: 1,
          is_active: true,
          source_type: inferSourceType(editor.movie_path_url)
        }
      ],
      settings: {
        delivery_mode: "direct",
        ffmpeg_profile_id:
          editor.transcoding_profile && editor.transcoding_profile !== "Transcoding Disabled"
            ? editor.transcoding_profile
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
      setError(err instanceof Error ? err.message : "Failed to save VOD.");
    } finally {
      setSaving(false);
    }
  };

  const deleteMovie = async (movie: VodMovieRow) => {
    if (!(await showConfirmDialog(`Sterg filmul "${movie.name}"?`))) return;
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
      setError(err instanceof Error ? err.message : "Failed to delete VOD.");
    } finally {
      setSaving(false);
    }
  };

  const searchTMDB = async () => {
    const query = editor.tmdb_results.trim() || editor.movie_name.trim();
    if (!query) {
      setError("Write movie title in TMDB results or Movie Name first.");
      return;
    }
    try {
      setTMDBBusy(true);
      setError("");
      const resp = await apiPost<{ items: VodTMDBItem[] }>("/api/admin/tools/tmdb/search", {
        query,
        media_type: "movie",
        include_adult: false
      });
      const items = Array.isArray(resp.items) ? resp.items : [];
      setTMDBItems(items);
      setTMDBSelectedID(items[0]?.tmdb_id ?? 0);
    } catch (err) {
      setError(err instanceof Error ? err.message : "TMDB search failed.");
    } finally {
      setTMDBBusy(false);
    }
  };

  const applyTMDBSelection = () => {
    const item = tmdbItems.find((row) => Number(row.tmdb_id) === Number(tmdbSelectedID));
    if (!item) return;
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
  };

  return (
    <>
      <PageHeader title="VOD" />
      <FilterBar>
        <button className={`btn ${mode === "list" ? "btn-primary" : "btn-secondary"}`} onClick={() => setMode("list")}>
          View Movies
        </button>
        <button className={`btn ${mode === "editor" ? "btn-primary" : "btn-secondary"}`} onClick={startNewMovie}>
          Add Movie
        </button>
        <button className="btn btn-secondary">Import Multiple</button>
        <button className="btn btn-secondary" onClick={() => void loadAll()} disabled={loading || saving}>
          Refresh
        </button>
      </FilterBar>
      {error ? <p className="error-text">{error}</p> : null}

      {selectedMovie ? (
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

      <section className="card">
        <div className="row-between">
          <h3 style={{ margin: 0 }}>{selectedMovie ? selectedMovie.name : "Movies"}</h3>
          <div className="inline-actions">
            <span className="page-note">{`Total: ${movies.length}`}</span>
            <span className="page-note">{`Filtered: ${filteredMovies.length}`}</span>
          </div>
        </div>

        {mode === "list" ? (
          <>
            <FilterBar>
              <input placeholder="Search by id, title, category..." value={search} onChange={(e) => setSearch(e.target.value)} />
              <select value={categoryFilter} onChange={(e) => setCategoryFilter(e.target.value)}>
                <option value="all">All categories</option>
                {effectiveCategoryOptions.map((categoryName) => (
                  <option key={`cat-filter-${categoryName}`} value={categoryName}>
                    {categoryName}
                  </option>
                ))}
              </select>
              <select value={statusFilter} onChange={(e) => setStatusFilter(e.target.value as "all" | VodMovieStatus)}>
                <option value="all">All status</option>
                <option value="ACTIVE">ACTIVE</option>
                <option value="DISABLED">DISABLED</option>
              </select>
            </FilterBar>
            <div className="table-wrap" style={{ marginTop: 10 }}>
              <table className="table">
                <thead>
                  <tr>
                    <th>ID</th>
                    <th>Name</th>
                    <th>Category</th>
                    <th>Clients</th>
                    <th>Status</th>
                    <th>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {filteredMovies.length ? (
                    filteredMovies.map((movie) => (
                      <tr key={`vod-row-${movie.id}`}>
                        <td>{movie.id}</td>
                        <td>{movie.name}</td>
                        <td>{movie.category}</td>
                        <td>{movie.clients}</td>
                        <td>
                          <span className={`status ${movie.status === "ACTIVE" ? "status-active" : "status-disabled"}`}>{movie.status}</span>
                        </td>
                        <td className="actions">
                          <button className="btn btn-secondary" onClick={() => void openMovie(movie)} disabled={loading || saving}>
                            Edit
                          </button>
                          <button className="btn btn-danger" onClick={() => void deleteMovie(movie)} disabled={loading || saving}>
                            Delete
                          </button>
                        </td>
                      </tr>
                    ))
                  ) : (
                    <tr>
                      <td colSpan={6} className="muted-row">
                        No VOD entries match current filters.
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
                Details
              </button>
              <button className={`btn ${wizardTab === "information" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("information")}>
                Information
              </button>
              <button className={`btn ${wizardTab === "advanced" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("advanced")}>
                Advanced
              </button>
              <button className={`btn ${wizardTab === "server" ? "btn-primary" : "btn-secondary"}`} onClick={() => setWizardTab("server")}>
                Server
              </button>
            </div>

            {wizardTab === "details" ? (
              <div className="vod-form-grid">
                <label className="field">
                  <span>Tmdb id</span>
                  <input value={editor.tmdb_id} onChange={(e) => updateEditor({ tmdb_id: e.target.value })} />
                </label>
                <label className="field">
                  <span>Movie Name</span>
                  <input value={editor.movie_name} onChange={(e) => updateEditor({ movie_name: e.target.value })} />
                </label>
                <label className="field">
                  <span>TMDB results</span>
                  <input value={editor.tmdb_results} onChange={(e) => updateEditor({ tmdb_results: e.target.value })} />
                </label>
                <div className="actions" style={{ alignItems: "end" }}>
                  <button className="btn btn-secondary" onClick={() => void searchTMDB()} disabled={tmdbBusy || saving || loading}>
                    {tmdbBusy ? "Searching..." : "Search TMDB"}
                  </button>
                  <select value={tmdbSelectedID} onChange={(e) => setTMDBSelectedID(Number(e.target.value || 0))}>
                    <option value={0}>Select TMDB result</option>
                    {tmdbItems.map((item) => (
                      <option key={`tmdb-${item.tmdb_id}`} value={item.tmdb_id}>
                        {`${item.title || item.name || item.tmdb_id}`}
                      </option>
                    ))}
                  </select>
                  <button className="btn btn-secondary" onClick={applyTMDBSelection} disabled={!tmdbSelectedID}>
                    Apply
                  </button>
                </div>
                <label className="field">
                  <span>Movie Path / URL</span>
                  <input value={editor.movie_path_url} onChange={(e) => updateEditor({ movie_path_url: e.target.value })} />
                </label>
                <label className="field">
                  <span>Bouquet (VOD)</span>
                  <select value={editor.bouquet_id} onChange={(e) => updateEditor({ bouquet_id: Number(e.target.value) || "" })}>
                    <option value="">Select bouquet</option>
                    {vodBouquets.map((bouquet) => (
                      <option key={`bq-id-${bouquet.id}`} value={bouquet.id}>
                        {bouquet.name}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>Category Type</span>
                  <select value={editor.category_type} onChange={(e) => updateEditor({ category_type: e.target.value })}>
                    <option value="">Select category</option>
                    {effectiveCategoryOptions.map((categoryName) => (
                      <option key={`cat-details-${categoryName}`} value={categoryName}>
                        {categoryName}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>Add To Bouquets</span>
                  <select value={editor.add_to_bouquets} onChange={(e) => updateEditor({ add_to_bouquets: e.target.value })}>
                    <option value="">Select bouquet</option>
                    {bouquetOptions.map((bouquetName) => (
                      <option key={`bq-details-${bouquetName}`} value={bouquetName}>
                        {bouquetName}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field vod-form-span-2">
                  <span>Notes</span>
                  <textarea rows={3} value={editor.notes} onChange={(e) => updateEditor({ notes: e.target.value })} />
                </label>
              </div>
            ) : null}

            {wizardTab === "information" ? (
              <div className="vod-form-grid">
                <label className="field">
                  <span>Poster URL</span>
                  <input value={editor.poster_url} onChange={(e) => updateEditor({ poster_url: e.target.value })} />
                </label>
                <label className="field">
                  <span>Backdrop URL</span>
                  <input value={editor.backdrop_url} onChange={(e) => updateEditor({ backdrop_url: e.target.value })} />
                </label>
                <label className="field vod-form-span-2">
                  <span>Plot</span>
                  <textarea rows={4} value={editor.plot} onChange={(e) => updateEditor({ plot: e.target.value })} />
                </label>
                <label className="field">
                  <span>Cost</span>
                  <input value={editor.cost} onChange={(e) => updateEditor({ cost: e.target.value })} />
                </label>
                <label className="field">
                  <span>Director</span>
                  <input value={editor.director} onChange={(e) => updateEditor({ director: e.target.value })} />
                </label>
                <label className="field">
                  <span>Release Date</span>
                  <input value={editor.release_date} onChange={(e) => updateEditor({ release_date: e.target.value })} />
                </label>
                <label className="field">
                  <span>Youtube Trailer</span>
                  <input value={editor.youtube_trailer} onChange={(e) => updateEditor({ youtube_trailer: e.target.value })} />
                </label>
                <label className="field">
                  <span>Country</span>
                  <input value={editor.country} onChange={(e) => updateEditor({ country: e.target.value })} />
                </label>
                <label className="field">
                  <span>Genres</span>
                  <input value={editor.genres} onChange={(e) => updateEditor({ genres: e.target.value })} />
                </label>
                <label className="field">
                  <span>Runtime</span>
                  <input value={editor.runtime} onChange={(e) => updateEditor({ runtime: e.target.value })} />
                </label>
                <label className="field">
                  <span>Rating</span>
                  <input value={editor.rating} onChange={(e) => updateEditor({ rating: e.target.value })} />
                </label>
                <label className="field">
                  <span>Tmdb id</span>
                  <input value={editor.tmdb_id} onChange={(e) => updateEditor({ tmdb_id: e.target.value })} />
                </label>
              </div>
            ) : null}

            {wizardTab === "advanced" ? (
              <div className="vod-form-grid">
                <label className="field">
                  <span className="checkbox-row">
                    <input type="checkbox" checked={editor.direct_source} onChange={(e) => updateEditor({ direct_source: e.target.checked })} />
                    Direct Source
                  </span>
                </label>
                <label className="field">
                  <span className="checkbox-row">
                    <input type="checkbox" checked={editor.create_symlink} onChange={(e) => updateEditor({ create_symlink: e.target.checked })} />
                    Create Symlink
                  </span>
                </label>
                <label className="field vod-form-span-2">
                  <span>Custom Channel SID</span>
                  <input value={editor.custom_channel_sid} onChange={(e) => updateEditor({ custom_channel_sid: e.target.value })} />
                </label>
                <label className="field">
                  <span>Subtitle Location</span>
                  <input value={editor.subtitle_location} onChange={(e) => updateEditor({ subtitle_location: e.target.value })} />
                </label>
                <label className="field">
                  <span>Transcoding Profile</span>
                  <select value={editor.transcoding_profile} onChange={(e) => updateEditor({ transcoding_profile: e.target.value })}>
                    <option value="Transcoding Disabled">Transcoding Disabled</option>
                    {ffmpegProfiles.map((profile) => (
                      <option key={`ff-${profile.id}`} value={profile.id}>
                        {profile.name}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="field">
                  <span>Target Container</span>
                  <select value={editor.target_container} onChange={(e) => updateEditor({ target_container: e.target.value })}>
                    <option value="mp4">mp4</option>
                    <option value="mkv">mkv</option>
                    <option value="ts">ts</option>
                  </select>
                </label>
                <label className="field">
                  <span className="checkbox-row">
                    <input
                      type="checkbox"
                      checked={editor.remove_existing_subtitles}
                      onChange={(e) => updateEditor({ remove_existing_subtitles: e.target.checked })}
                    />
                    Remove Existing Subtitles
                  </span>
                </label>
              </div>
            ) : null}

            {wizardTab === "server" ? (
              <div className="vod-form-grid">
                <label className="field vod-form-span-2">
                  <span>Server Tree</span>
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
                    }) : <small className="page-note">No LB nodes detected.</small>}
                  </div>
                </label>
                <label className="field">
                  <span className="checkbox-row">
                    <input type="checkbox" checked={editor.process_movie} onChange={(e) => updateEditor({ process_movie: e.target.checked })} />
                    Process Movie
                  </span>
                </label>
              </div>
            ) : null}

            <div className="inline-actions" style={{ marginTop: 12 }}>
              <button className="btn btn-secondary" onClick={goPrevious} disabled={wizardTab === "details"}>
                Previous
              </button>
              <button className="btn btn-secondary" onClick={goNext} disabled={wizardTab === "server"}>
                Next
              </button>
              <button className="btn btn-primary" onClick={() => void saveDraft()} disabled={saving || loading}>
                {saving ? "Saving..." : "Save"}
              </button>
            </div>
          </>
        )}
      </section>
    </>
  );
}
