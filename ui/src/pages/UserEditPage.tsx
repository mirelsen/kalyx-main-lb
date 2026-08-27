import { FormEvent, useEffect, useMemo, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import PageHeader from "../components/PageHeader";
import { useI18n } from "../i18n";
import { apiDelete, apiGet, apiPatch, apiPost } from "../lib/api";
import { getRole } from "../lib/auth";
import { usePanelDialogs } from "../hooks/usePanelDialogs";

type Line = {
  id: number;
  owner_reseller_id: number;
  owner_username?: string;
  username: string;
  status: string;
  expires_at?: string;
  max_connections: number;
  first_asn?: number;
  first_isp?: string;
  first_user_agent?: string;
  last_user_agent?: string;
  asn_lock_enabled?: boolean;
  isp_lock_enabled?: boolean;
  ua_lock_enabled?: boolean;
  ua_lock_rebind_pending?: boolean;
  notes?: string;
  last_login_at?: string;
  playlist_lock_mode?: "off" | "soft" | "strict" | "isp";
  restream_profile?: boolean;
};

type PasswordDialog = {
  lineId: number;
  username: string;
  password: string;
  editedPassword: string;
};

type Bouquet = {
  id: number;
  name: string;
  content_type: "live" | "vod" | "series" | "radio" | string;
  status: "active" | "disabled";
};

type ManagedUser = {
  id: number;
  username: string;
  status: string;
};

const SUPER_MOVIES_OPTION_ID = -101;
const SUPER_SERIES_OPTION_ID = -102;

export default function UserEditPage() {
  const { t } = useI18n();
  const params = useParams();
  const navigate = useNavigate();
  const userId = Number(params.id);
  const role = getRole();
  const canEditMaxConnections = role === "ADMIN";
  const canEditExpirationDate = role === "ADMIN";
  const canEditRestreamProfile = role === "ADMIN";
  const canEditOwner = role === "ADMIN";

  const [line, setLine] = useState<Line | null>(null);
  const [username, setUsername] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("ACTIVE");
  const [maxConnections, setMaxConnections] = useState(1);
  const [expiresAt, setExpiresAt] = useState("");
  const [unlimitedNoExpiry, setUnlimitedNoExpiry] = useState(false);
  const [asnLockEnabled, setASNLockEnabled] = useState(false);
  const [ispLockEnabled, setISPLockEnabled] = useState(false);
  const [uaLockMode, setUALockMode] = useState<"locked" | "temp_unlock" | "unlocked">("unlocked");
  const [notes, setNotes] = useState("");
  const [availableBouquets, setAvailableBouquets] = useState<Bouquet[]>([]);
  const [selectedBouquetIDs, setSelectedBouquetIDs] = useState<number[]>([]);
  const [resellerOwners, setResellerOwners] = useState<ManagedUser[]>([]);
  const [subresellerOwners, setSubresellerOwners] = useState<ManagedUser[]>([]);
  const [selectedOwnerUserID, setSelectedOwnerUserID] = useState<number>(0);
  const [playlistLockMode, setPlaylistLockMode] = useState<"off" | "soft" | "strict" | "isp">("off");
  const [restreamProfile, setRestreamProfile] = useState(false);
  const [passwordDialog, setPasswordDialog] = useState<PasswordDialog | null>(null);
  const { showConfirmDialog, dialogElement } = usePanelDialogs();
  const manualBouquetOptions = availableBouquets.filter((bq) => !["vod", "series"].includes(String(bq.content_type || "").toLowerCase()));
  const bouquetSelectionOptions = [
    { id: SUPER_MOVIES_OPTION_ID, label: "Movies" },
    { id: SUPER_SERIES_OPTION_ID, label: "Series" },
    ...manualBouquetOptions.map((bq) => ({ id: bq.id, label: bq.name }))
  ];
  const ownerOptions = useMemo(() => {
    if (!canEditOwner) return [];
    const options: { value: number; label: string }[] = [
      { value: 0, label: t("lines.ownerOption.adminMyAccount") },
      ...resellerOwners.map((item) => ({ value: item.id, label: `${t("lines.ownerFilter.reseller")}: ${item.username}` })),
      ...subresellerOwners.map((item) => ({ value: item.id, label: `${t("lines.ownerFilter.subreseller")}: ${item.username}` }))
    ];
    if (line && !options.some((opt) => opt.value === Number(line.owner_reseller_id || 0))) {
      const fallbackLabel = line.owner_username?.trim()
        ? `${t("lines.ownerFilter.owner")}: ${line.owner_username.trim()}`
        : `${t("lines.ownerFilter.owner")}: #${line.owner_reseller_id}`;
      options.push({ value: Number(line.owner_reseller_id || 0), label: fallbackLabel });
    }
    return options;
  }, [canEditOwner, line, resellerOwners, subresellerOwners, t]);

  useEffect(() => {
    let mounted = true;
    async function load() {
      if (!Number.isFinite(userId) || userId <= 0) {
        setError(t("userEdit.errors.invalidId"));
        return;
      }
      try {
        setError("");
        const lineReq = apiGet<{ items: Line[] }>("/api/lines?limit=all");
        const bouquetReq = apiGet<{ items: Bouquet[] }>("/api/bouquets");
        const lineBouquetReq = apiGet<{ bouquet_ids: number[]; super_bouquets?: { movies?: boolean; shows?: boolean } }>(`/api/lines/${userId}/bouquets`);
        const resellerReq = canEditOwner
          ? apiGet<{ items: ManagedUser[] }>("/api/admin/users?role=RESELLER")
          : Promise.resolve({ items: [] as ManagedUser[] });
        const subresellerReq = canEditOwner
          ? apiGet<{ items: ManagedUser[] }>("/api/admin/users?role=SUBRESELLER")
          : Promise.resolve({ items: [] as ManagedUser[] });
        const [resp, bouquetResp, lineBouquetResp, resellerResp, subresellerResp] = await Promise.all([
          lineReq,
          bouquetReq,
          lineBouquetReq,
          resellerReq,
          subresellerReq
        ]);
        if (!mounted) return;
        const found = (resp.items ?? []).find((x) => x.id === userId) ?? null;
        if (!found) {
          setError(t("userEdit.errors.notFound"));
          return;
        }
        setLine(found);
        setSelectedOwnerUserID(Number(found.owner_reseller_id || 0));
        setUsername(found.username);
        setStatus(found.status);
        setMaxConnections(found.max_connections);
        setExpiresAt(found.expires_at ? found.expires_at.slice(0, 10) : "");
        setUnlimitedNoExpiry(!found.expires_at);
        setASNLockEnabled(Boolean(found.asn_lock_enabled));
        const rawMode = String(found.playlist_lock_mode ?? "off").toLowerCase() as "off" | "soft" | "strict" | "isp";
        const mode: "off" | "soft" | "strict" | "isp" = Boolean(found.isp_lock_enabled) ? "isp" : rawMode;
        setISPLockEnabled(mode === "isp" || Boolean(found.isp_lock_enabled));
        if (!Boolean(found.ua_lock_enabled)) {
          setUALockMode("unlocked");
        } else if (Boolean(found.ua_lock_rebind_pending)) {
          setUALockMode("temp_unlock");
        } else {
          setUALockMode("locked");
        }
        setNotes(String(found.notes ?? ""));
        setPlaylistLockMode(mode);
        setRestreamProfile(Boolean(found.restream_profile));
        const activeBouquets = (bouquetResp.items ?? []).filter((x) => x.status === "active");
        setAvailableBouquets(activeBouquets);
        const manualAllowed = new Set(
          activeBouquets
            .filter((x) => !["vod", "series"].includes(String(x.content_type || "").toLowerCase()))
            .map((x) => x.id)
        );
        const selected = (lineBouquetResp.bouquet_ids ?? []).filter((id) => manualAllowed.has(id));
        if (lineBouquetResp.super_bouquets?.movies !== false) selected.push(SUPER_MOVIES_OPTION_ID);
        if (lineBouquetResp.super_bouquets?.shows !== false) selected.push(SUPER_SERIES_OPTION_ID);
        setSelectedBouquetIDs(selected);
        if (canEditOwner) {
          setResellerOwners((resellerResp?.items ?? []).filter((item) => String(item.status || "").toUpperCase() === "ACTIVE"));
          setSubresellerOwners((subresellerResp?.items ?? []).filter((item) => String(item.status || "").toUpperCase() === "ACTIVE"));
        }
      } catch (err) {
        if (!mounted) return;
        setError(err instanceof Error ? err.message : t("userEdit.errors.load"));
      }
    }
    void load();
    return () => {
      mounted = false;
    };
  }, [canEditOwner, t, userId]);

  const onSave = async (e: FormEvent) => {
    e.preventDefault();
    if (!line) return;
    try {
      setBusy(true);
      setError("");
      const effectivePlaylistLockMode: "off" | "soft" | "strict" | "isp" =
        restreamProfile ? "off" : (ispLockEnabled ? "isp" : playlistLockMode === "isp" ? "off" : playlistLockMode);
      const payload: Record<string, unknown> = {
        username,
        status,
        playlist_lock_mode: effectivePlaylistLockMode,
        asn_lock_enabled: restreamProfile ? false : asnLockEnabled,
        isp_lock_enabled: restreamProfile ? false : (ispLockEnabled || effectivePlaylistLockMode === "isp"),
        ua_lock_enabled: restreamProfile ? false : (uaLockMode !== "unlocked"),
        ua_lock_rebind_pending: restreamProfile ? false : (uaLockMode === "temp_unlock"),
        notes
      };
      if (canEditRestreamProfile) {
        payload.restream_profile = restreamProfile;
      }
      if (canEditOwner) {
        payload.owner_reseller_id = selectedOwnerUserID;
      }
      if (canEditMaxConnections) {
        payload.max_connections = maxConnections;
      }
      if (canEditExpirationDate) {
        payload.set_expires_at = true;
        if (unlimitedNoExpiry) {
          payload.expires_at = null;
        } else if (expiresAt) {
          payload.expires_at = `${expiresAt}T00:00:00Z`;
        }
      }
      await apiPatch(`/api/lines/${line.id}`, payload);
      const superMovies = selectedBouquetIDs.includes(SUPER_MOVIES_OPTION_ID);
      const superShows = selectedBouquetIDs.includes(SUPER_SERIES_OPTION_ID);
      const manualBouquetIDs = selectedBouquetIDs.filter((id) => id > 0);
      await apiPost(`/api/lines/${line.id}/bouquets`, {
        bouquet_ids: manualBouquetIDs,
        super_movies: superMovies,
        super_shows: superShows
      });
      navigate("/lines");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("userEdit.errors.save"));
    } finally {
      setBusy(false);
    }
  };

  const onShowPassword = async () => {
    if (!line) return;
    try {
      const resp = await apiGet<{ password: string }>(`/api/lines/${line.id}/password`);
      setPasswordDialog({
        lineId: line.id,
        username: line.username,
        password: resp.password,
        editedPassword: resp.password
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : t("userEdit.errors.readPassword"));
    }
  };

  const closePasswordDialog = () => setPasswordDialog(null);

  const copyPassword = async () => {
    if (!passwordDialog) return;
    try {
      await navigator.clipboard.writeText(passwordDialog.editedPassword);
    } catch {
      // Silent fallback, no popup messages.
    }
  };

  const savePassword = async () => {
    if (!passwordDialog) return;
    const nextPassword = passwordDialog.editedPassword.trim();
    if (!nextPassword) {
      setError(t("userEdit.errors.passwordRequired"));
      return;
    }
    const ok = await showConfirmDialog(t("userEdit.confirm.savePassword", { username: passwordDialog.username }));
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiPatch(`/api/lines/${passwordDialog.lineId}/password`, { password: nextPassword });
      setPasswordDialog((old) => (old ? { ...old, password: nextPassword, editedPassword: nextPassword } : old));
    } catch (err) {
      setError(err instanceof Error ? err.message : t("userEdit.errors.savePassword"));
    } finally {
      setBusy(false);
    }
  };

  const onCopyPlaylistURL = async () => {
    if (!line) return;
    try {
      const resp = await apiGet<{ playlist_url: string }>(`/api/lines/${line.id}/playlist-key`);
      await navigator.clipboard.writeText(resp.playlist_url ?? "");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("userEdit.errors.copyPlaylistUrl"));
    }
  };

  const onRegeneratePlaylistKey = async () => {
    if (!line) return;
    const ok = await showConfirmDialog(t("userEdit.confirm.regeneratePlaylistKey", { username: line.username }));
    if (!ok) return;
    try {
      const resp = await apiPost<{ playlist_url: string }>(`/api/lines/${line.id}/playlist-key/regenerate`, {});
      await navigator.clipboard.writeText(resp.playlist_url ?? "");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("userEdit.errors.regeneratePlaylistKey"));
    }
  };

  const onDownloadM3U = async () => {
    if (!line) return;
    try {
      const keyResp = await apiGet<{ playlist_url: string }>(`/api/lines/${line.id}/playlist-key`);
      if (!keyResp.playlist_url) throw new Error(t("userEdit.errors.playlistUrlMissing"));
      const a = document.createElement("a");
      a.href = keyResp.playlist_url;
      a.download = `${line.username}.m3u`;
      a.target = "_blank";
      a.rel = "noopener";
      document.body.appendChild(a);
      a.click();
      a.remove();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("userEdit.errors.downloadM3u"));
    }
  };

  const onDeleteUser = async () => {
    if (!line) return;
    const ok = await showConfirmDialog(t("userEdit.confirm.deleteUserPermanently", { username: line.username }));
    if (!ok) return;
    try {
      setBusy(true);
      setError("");
      await apiDelete(`/api/lines/${line.id}`);
      navigate("/lines");
    } catch (err) {
      setError(err instanceof Error ? err.message : t("userEdit.errors.deleteUser"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title={line ? t("userEdit.titleWithUser", { username: line.username }) : t("userEdit.title")} />
      {error ? <p className="error-text">{error}</p> : null}
      <section className="card">
        {!line ? <p className="page-note">{t("common.loading")}</p> : null}
        {line ? (
          <form className="useredit-form" onSubmit={onSave}>
            <section className="useredit-section">
              <h3>{t("userEdit.sections.account")}</h3>
              <div className="useredit-grid">
                <label className="field">
                  <span>{t("userEdit.fields.username")}</span>
                  <input value={username} onChange={(e) => setUsername(e.target.value)} />
                </label>
                <label className="field">
                  <span>{t("userEdit.fields.status")}</span>
                  <select value={status} onChange={(e) => setStatus(e.target.value)}>
                    <option value="ACTIVE">{t("userEdit.status.active")}</option>
                    <option value="SUSPENDED">{t("userEdit.status.suspended")}</option>
                    <option value="EXPIRED">{t("userEdit.status.expired")}</option>
                    <option value="BANNED">{t("userEdit.status.banned")}</option>
                  </select>
                </label>
                {canEditOwner ? (
                  <label className="field">
                    <span>{t("userEdit.fields.owner")}</span>
                    <select value={selectedOwnerUserID} onChange={(e) => setSelectedOwnerUserID(Number(e.target.value) || 0)}>
                      {ownerOptions.map((opt) => (
                        <option key={`line-owner-${opt.value}`} value={opt.value}>
                          {opt.label}
                        </option>
                      ))}
                    </select>
                  </label>
                ) : null}
                {canEditMaxConnections ? (
                  <label className="field">
                    <span>{t("userEdit.fields.maxConnections")}</span>
                    <input
                      type="number"
                      min={1}
                      value={maxConnections}
                      onChange={(e) => setMaxConnections(Number(e.target.value) || 1)}
                    />
                  </label>
                ) : null}
                {canEditExpirationDate ? (
                  <label className="field">
                    <span>{t("userEdit.fields.expirationDate")}</span>
                    <input type="date" value={expiresAt} disabled={unlimitedNoExpiry} onChange={(e) => setExpiresAt(e.target.value)} />
                  </label>
                ) : null}
                {canEditExpirationDate ? (
                  <label className="field useredit-check-field">
                    <span>{t("userEdit.fields.unlimitedNoExpiry")}</span>
                    <span className="inline-check">
                      <input
                        type="checkbox"
                        checked={unlimitedNoExpiry}
                        onChange={(e) => setUnlimitedNoExpiry(e.target.checked)}
                      />
                      {t("userEdit.fields.unlimitedNoExpiryHint")}
                    </span>
                  </label>
                ) : null}
              </div>
            </section>

            <section className="useredit-section">
              <h3>{t("userEdit.sections.security")}</h3>
              <div className="useredit-grid">
                <label className="field lock-compact-field">
                  <span className="lock-header-inline">
                    <span>{t("userEdit.fields.firstAsn")}</span>
                    <span className="lock-inline-check-mini">
                      <input
                        type="checkbox"
                        checked={asnLockEnabled}
                        disabled={restreamProfile}
                        onChange={(e) => setASNLockEnabled(e.target.checked)}
                      />{" "}
                      {t("userEdit.actions.lock")}
                    </span>
                  </span>
                  <input value={line.first_asn ?? "-"} readOnly />
                </label>
                <label className="field lock-compact-field useredit-field-span2">
                  <span className="lock-header-inline">
                    <span>{t("userEdit.fields.firstIsp")}</span>
                    <span className="lock-inline-check-mini">
                      <input
                        type="checkbox"
                        checked={ispLockEnabled}
                        disabled={restreamProfile}
                        onChange={(e) => {
                          const next = e.target.checked;
                          setISPLockEnabled(next);
                          if (!next && playlistLockMode === "isp") setPlaylistLockMode("off");
                          if (next && playlistLockMode === "off") setPlaylistLockMode("isp");
                        }}
                      />{" "}
                      {t("userEdit.actions.lock")}
                    </span>
                  </span>
                  <input value={line.first_isp ?? "-"} readOnly />
                </label>
                {canEditRestreamProfile ? (
                  <label className="field useredit-check-field useredit-field-wide">
                    <span>{t("userEdit.fields.restreamProfile")}</span>
                    <span className="inline-check">
                      <input
                        type="checkbox"
                        checked={restreamProfile}
                        onChange={(e) => {
                          const next = e.target.checked;
                          setRestreamProfile(next);
                          if (next) {
                            setASNLockEnabled(false);
                            setISPLockEnabled(false);
                            setUALockMode("unlocked");
                            setPlaylistLockMode("off");
                          }
                        }}
                      />
                      {t("userEdit.fields.restreamProfileHint")}
                    </span>
                  </label>
                ) : null}
                <label className="field">
                  <span>{t("userEdit.fields.lastLogin")}</span>
                  <input value={line.last_login_at ?? "-"} readOnly />
                </label>
                <label className="field">
                  <span>{t("userEdit.fields.userAgentLock")}</span>
                  <select value={uaLockMode} disabled={restreamProfile} onChange={(e) => setUALockMode(e.target.value as "locked" | "temp_unlock" | "unlocked")}>
                    <option value="locked">{t("userEdit.uaLockMode.locked")}</option>
                    <option value="temp_unlock">{t("userEdit.uaLockMode.tempUnlock")}</option>
                    <option value="unlocked">{t("userEdit.uaLockMode.unlocked")}</option>
                  </select>
                </label>
                <label className="field">
                  <span>{t("userEdit.fields.playlistLockMode")}</span>
                  <select
                    value={playlistLockMode}
                    disabled={restreamProfile}
                    onChange={(e) => {
                      const nextMode = e.target.value as "off" | "soft" | "strict" | "isp";
                      setPlaylistLockMode(nextMode);
                      if (nextMode === "isp" && !ispLockEnabled) setISPLockEnabled(true);
                      if (nextMode !== "isp" && ispLockEnabled) setISPLockEnabled(false);
                    }}
                  >
                    <option value="off">{t("userEdit.playlistLock.off")}</option>
                    <option value="soft">{t("userEdit.playlistLock.soft")}</option>
                    <option value="strict">{t("userEdit.playlistLock.strict")}</option>
                    <option value="isp">{t("userEdit.playlistLock.isp")}</option>
                  </select>
                </label>
                <label className="field useredit-field-wide">
                  <span>{t("userEdit.fields.userAgent")}</span>
                  <textarea
                    className="useredit-ua-text"
                    value={String(line.last_user_agent || line.first_user_agent || "").trim() || "-"}
                    readOnly
                    rows={3}
                  />
                </label>
                <label className="field useredit-field-wide">
                  <span>{t("userEdit.fields.notes")}</span>
                  <input value={notes} onChange={(e) => setNotes(e.target.value)} />
                </label>
              </div>
            </section>

            <section className="useredit-section">
              <h3>{t("userEdit.fields.bouquetsPackages")}</h3>
              <label className="field useredit-bouquets-field">
                <div className="actions" style={{ marginBottom: 8 }}>
                  <button
                    className="btn btn-secondary"
                    type="button"
                    disabled={busy || bouquetSelectionOptions.length <= 0}
                    onClick={() => setSelectedBouquetIDs(bouquetSelectionOptions.map((opt) => opt.id))}
                  >
                    {t("common.selectAll")}
                  </button>
                  <button
                    className="btn btn-secondary"
                    type="button"
                    disabled={busy || selectedBouquetIDs.length <= 0}
                    onClick={() => setSelectedBouquetIDs([])}
                  >
                    {t("common.unselectAll")}
                  </button>
                </div>
                <div className="useredit-bouquets-checklist">
                  {bouquetSelectionOptions.map((opt) => (
                    <label key={`line-edit-bq-${opt.id}`} className="useredit-bouquet-option">
                      <input
                        type="checkbox"
                        checked={selectedBouquetIDs.includes(opt.id)}
                        onChange={(e) =>
                          setSelectedBouquetIDs((prev) => {
                            if (e.target.checked) {
                              return prev.includes(opt.id) ? prev : [...prev, opt.id];
                            }
                            return prev.filter((id) => id !== opt.id);
                          })
                        }
                      />
                      <span>{opt.label}</span>
                    </label>
                  ))}
                </div>
              </label>
            </section>

            <div className="actions useredit-actions">
              <button className="btn btn-secondary" type="button" onClick={() => void onShowPassword()} disabled={busy}>
                {t("userEdit.actions.showPassword")}
              </button>
              <button className="btn btn-secondary" type="button" onClick={() => void onCopyPlaylistURL()} disabled={busy}>
                {t("userEdit.actions.copyPlaylistUrl")}
              </button>
              <button className="btn btn-secondary" type="button" onClick={() => void onDownloadM3U()} disabled={busy}>
                {t("userEdit.actions.downloadM3u")}
              </button>
              <button className="btn btn-secondary" type="button" onClick={() => void onRegeneratePlaylistKey()} disabled={busy}>
                {t("userEdit.actions.regeneratePlaylistKey")}
              </button>
              <button className="btn btn-primary" type="submit" disabled={busy}>
                {t("common.save")}
              </button>
              <button className="btn btn-secondary" type="button" onClick={() => navigate("/lines")} disabled={busy}>
                {t("common.cancel")}
              </button>
              <button className="btn btn-danger" type="button" onClick={() => void onDeleteUser()} disabled={busy}>
                {t("userEdit.actions.deleteUser")}
              </button>
            </div>
          </form>
        ) : null}
      </section>
      {passwordDialog ? (
        <div className="modal-overlay" onClick={closePasswordDialog}>
          <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3>{t("userEdit.passwordDialog.title", { username: passwordDialog.username })}</h3>
            </div>
            <div className="modal-body">
              <label className="field">
                <span>{t("userEdit.passwordDialog.password")}</span>
                <input
                  value={passwordDialog.editedPassword}
                  onChange={(e) => setPasswordDialog((old) => (old ? { ...old, editedPassword: e.target.value } : old))}
                />
              </label>
            </div>
            <div className="actions">
              <button className="btn btn-secondary" type="button" onClick={() => void copyPassword()}>
                {t("userEdit.passwordDialog.copy")}
              </button>
              <button className="btn btn-primary" type="button" onClick={() => void savePassword()} disabled={busy}>
                {t("common.save")}
              </button>
              <button className="btn btn-primary" type="button" onClick={closePasswordDialog}>
                {t("common.ok")}
              </button>
            </div>
          </section>
        </div>
      ) : null}
      {dialogElement}
    </>
  );
}

