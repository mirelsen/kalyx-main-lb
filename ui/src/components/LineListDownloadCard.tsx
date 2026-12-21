import { useEffect, useMemo, useState } from "react";
import { useI18n } from "../i18n";
import { apiDownload, apiGet } from "../lib/api";

type PlaylistDNSChoice = {
  hostname: string;
  note?: string;
  owner?: string;
  state?: string;
  active?: boolean;
};

function dnsChoiceLabel(item: PlaylistDNSChoice): string {
  const host = String(item.hostname || "").trim();
  const note = String(item.note || "").trim();
  const owner = String(item.owner || "").trim();
  let label = host;
  if (note) label += ` (${note})`;
  if (owner) label += ` (${owner})`;
  return label;
}

type PlaylistKeyResponse = {
  playlist_url?: string;
  playlist_url_https?: string;
  playlist_url_http?: string;
  base_url_https?: string;
  base_url_http?: string;
  dns_choices?: PlaylistDNSChoice[];
};

type ListOptionID =
  | "copy_playlist_https"
  | "copy_playlist_http"
  | "copy_xtream_https"
  | "copy_xtream_http"
  | "copy_xtream_hls_https"
  | "copy_xtream_hls_http"
  | "copy_epg_https"
  | "copy_epg_http"
  | "download_m3u_https"
  | "download_m3u_http"
  | "download_m3u_hls_https"
  | "download_m3u_hls_http";

type Props = {
  lineId: number;
  username: string;
  busy?: boolean;
  onClose: () => void;
  onInfo: (message: string) => void | Promise<void>;
};

function replaceURLHost(base: string, host: string): string {
  const nextHost = host.trim().replace(/^https?:\/\//i, "").split("/")[0]?.trim() ?? "";
  if (!nextHost) return base;
  try {
    const url = new URL(base);
    url.hostname = nextHost;
    return url.toString().replace(/\/$/, "");
  } catch {
    return base;
  }
}

function xtreamURL(base: string, username: string, password: string, hls: boolean): string {
  const root = base.replace(/\/+$/, "");
  if (hls) {
    return `${root}/get.php?username=${encodeURIComponent(username)}&password=${encodeURIComponent(password)}&type=m3u_plus&output=m3u8&compat=xtream_hls`;
  }
  return `${root}/get.php?username=${encodeURIComponent(username)}&password=${encodeURIComponent(password)}&type=m3u_plus&output=mpegts`;
}

function epgURL(base: string, username: string, password: string): string {
  const root = base.replace(/\/+$/, "");
  return `${root}/xmltv.php?username=${encodeURIComponent(username)}&password=${encodeURIComponent(password)}`;
}

function triggerPublicDownload(url: string, filename: string) {
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.target = "_blank";
  a.rel = "noopener";
  document.body.appendChild(a);
  a.click();
  a.remove();
}

export default function LineListDownloadCard(props: Props) {
  const { t } = useI18n();
  const [selected, setSelected] = useState<ListOptionID>("copy_playlist_https");
  const [working, setWorking] = useState(false);
  const [dnsChoices, setDnsChoices] = useState<PlaylistDNSChoice[]>([]);
  const [dnsHost, setDnsHost] = useState("");
  const [bases, setBases] = useState<{ httpsBase: string; httpBase: string; httpsPlaylist: string; httpPlaylist: string } | null>(null);

  const options = useMemo(
    () =>
      [
        { id: "copy_playlist_https", label: t("lines.listCard.options.copyPlaylistHttps") },
        { id: "copy_playlist_http", label: t("lines.listCard.options.copyPlaylistHttp") },
        { id: "copy_xtream_https", label: t("lines.listCard.options.copyXtreamHttps") },
        { id: "copy_xtream_http", label: t("lines.listCard.options.copyXtreamHttp") },
        { id: "copy_xtream_hls_https", label: t("lines.listCard.options.copyXtreamHlsHttps") },
        { id: "copy_xtream_hls_http", label: t("lines.listCard.options.copyXtreamHlsHttp") },
        { id: "copy_epg_https", label: t("lines.listCard.options.copyEpgHttps") },
        { id: "copy_epg_http", label: t("lines.listCard.options.copyEpgHttp") },
        { id: "download_m3u_https", label: t("lines.listCard.options.downloadM3uHttps") },
        { id: "download_m3u_http", label: t("lines.listCard.options.downloadM3uHttp") },
        { id: "download_m3u_hls_https", label: t("lines.listCard.options.downloadM3uHlsHttps") },
        { id: "download_m3u_hls_http", label: t("lines.listCard.options.downloadM3uHlsHttp") }
      ] as Array<{ id: ListOptionID; label: string }>,
    [t]
  );

  const isDownload = selected.startsWith("download_");
  const disabled = Boolean(props.busy) || working;

  useEffect(() => {
    let cancelled = false;
    const load = async () => {
      const resp = await apiGet<PlaylistKeyResponse>(`/api/lines/${props.lineId}/playlist-key`);
      const httpsBase = String(resp.base_url_https || "").trim();
      const httpBase = String(resp.base_url_http || "").trim();
      const httpsPlaylist = String(resp.playlist_url_https || resp.playlist_url || "").trim();
      const httpPlaylist = String(resp.playlist_url_http || "").trim();
      if (!httpsBase || !httpBase || !httpsPlaylist || !httpPlaylist) {
        throw new Error(t("lines.errors.playlistMissing"));
      }
      const choices = (resp.dns_choices ?? []).filter((item) => String(item.hostname || "").trim() !== "");
      const active = choices.find((item) => item.active) ?? choices[0];
      if (cancelled) return;
      setBases({ httpsBase, httpBase, httpsPlaylist, httpPlaylist });
      setDnsChoices(choices);
      setDnsHost(active ? active.hostname : "");
    };
    void load().catch(async (err) => {
      if (!cancelled) {
        await props.onInfo(err instanceof Error ? err.message : t("lines.errors.playlistMissing"));
      }
    });
    return () => {
      cancelled = true;
    };
  }, [props.lineId]);

  const selectedBases = () => {
    if (!bases) throw new Error(t("lines.errors.playlistMissing"));
    return {
      httpsBase: replaceURLHost(bases.httpsBase, dnsHost),
      httpBase: replaceURLHost(bases.httpBase, dnsHost),
      httpsPlaylist: replaceURLHost(bases.httpsPlaylist, dnsHost),
      httpPlaylist: replaceURLHost(bases.httpPlaylist, dnsHost)
    };
  };

  const loadCredentials = async () => {
    const username = String(props.username || "").trim();
    if (!username) throw new Error(t("lines.errors.lineUsernameMissing"));
    const resp = await apiGet<{ password: string }>(`/api/lines/${props.lineId}/password`);
    const password = String(resp.password ?? "").trim();
    if (!password) throw new Error(t("lines.errors.linePasswordMissing"));
    return { username, password };
  };

  const copyText = async (value: string, infoKey: string) => {
    await navigator.clipboard.writeText(value);
    await props.onInfo(t(infoKey));
  };

  const onConfirm = async () => {
    try {
      setWorking(true);
      const bases = selectedBases();
      const dnsQuery = dnsHost ? `&dns_host=${encodeURIComponent(dnsHost)}` : "";
      switch (selected) {
        case "copy_playlist_https":
          await copyText(bases.httpsPlaylist, "lines.info.playlistCopied");
          break;
        case "copy_playlist_http":
          await copyText(bases.httpPlaylist, "lines.info.playlistCopied");
          break;
        case "copy_xtream_https":
        case "copy_xtream_http":
        case "copy_xtream_hls_https":
        case "copy_xtream_hls_http": {
          const creds = await loadCredentials();
          const http = selected.endsWith("_http");
          const hls = selected.includes("hls");
          await copyText(xtreamURL(http ? bases.httpBase : bases.httpsBase, creds.username, creds.password, hls), "lines.info.xtreamCopied");
          break;
        }
        case "copy_epg_https":
        case "copy_epg_http": {
          const creds = await loadCredentials();
          const http = selected === "copy_epg_http";
          await copyText(epgURL(http ? bases.httpBase : bases.httpsBase, creds.username, creds.password), "lines.info.epgCopied");
          break;
        }
        case "download_m3u_https":
          triggerPublicDownload(bases.httpsPlaylist, `${props.username}.m3u`);
          break;
        case "download_m3u_http":
          await apiDownload(`/api/lines/${props.lineId}/playlist/m3u?scheme=http${dnsQuery}`, `${props.username}_http.m3u`);
          break;
        case "download_m3u_hls_https": {
          const creds = await loadCredentials();
          triggerPublicDownload(xtreamURL(bases.httpsBase, creds.username, creds.password, true), `${props.username}_hls.m3u`);
          break;
        }
        case "download_m3u_hls_http":
          await apiDownload(
            `/api/lines/${props.lineId}/playlist/m3u?scheme=http&compat=xtream_hls&output=m3u8${dnsQuery}`,
            `${props.username}_hls_http.m3u`
          );
          break;
        default:
          break;
      }
      props.onClose();
    } catch (err) {
      await props.onInfo(err instanceof Error ? err.message : t("lines.errors.downloadM3u"));
    } finally {
      setWorking(false);
    }
  };

  return (
    <div className="modal-overlay" onClick={() => !disabled && props.onClose()}>
      <section className="modal-card modal-card-small" onClick={(e) => e.stopPropagation()}>
        <div className="modal-header">
          <h3>{t("lines.listCard.title", { username: props.username })}</h3>
          <button className="btn btn-secondary" type="button" onClick={props.onClose} disabled={disabled}>
            x
          </button>
        </div>
        <div className="modal-body">
          {dnsChoices.length > 0 ? (
            <label className="field">
              <span>{t("lines.listCard.dns")}</span>
              <select value={dnsHost} onChange={(e) => setDnsHost(e.target.value)} disabled={disabled}>
              {dnsChoices.map((item) => (
                <option key={item.hostname} value={item.hostname}>
                  {dnsChoiceLabel(item)}
                </option>
              ))}
              </select>
            </label>
          ) : null}
          <label className="field">
            <span>{t("lines.listCard.choose")}</span>
            <select value={selected} onChange={(e) => setSelected(e.target.value as ListOptionID)} disabled={disabled}>
              {options.map((option) => (
                <option key={option.id} value={option.id}>
                  {option.label}
                </option>
              ))}
            </select>
          </label>
        </div>
        <div className="actions">
          <button className="btn btn-secondary" type="button" onClick={props.onClose} disabled={disabled}>
            {t("common.close")}
          </button>
          <button className="btn btn-primary" type="button" onClick={() => void onConfirm()} disabled={disabled}>
            {isDownload ? t("lines.listCard.download") : t("lines.listCard.copy")}
          </button>
        </div>
      </section>
    </div>
  );
}
