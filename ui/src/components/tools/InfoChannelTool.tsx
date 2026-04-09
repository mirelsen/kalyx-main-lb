import { useEffect, useMemo, useState } from "react";
import { apiGet, apiPost, apiPostForm } from "../../lib/api";
import { useI18n } from "../../i18n";

type InfoChannelOwner = {
  id: number;
  username: string;
  role: string;
  status: string;
};

type InfoChannelTemplate = {
  owner_user_id: number;
  enabled: boolean;
  channel_name: string;
  title: string;
  footer: string;
  account_type_label: string;
  whatsapp_label: string;
  logo_path: string;
  logo_position: string;
  logo_width: number;
  logo_x: number;
  logo_y: number;
  layout_template: string;
  text_font_size: number;
  text_x: number;
  text_y: number;
  text_line_spacing: number;
  title_text_color: string;
  status_text_color: string;
  expire_text_color: string;
  remaining_text_color: string;
  max_connections_text_color: string;
  whatsapp_text_color: string;
  footer_text_color: string;
  background_image_path: string;
  background_color: string;
  primary_text_color: string;
  highlight_text_color: string;
};

type BootstrapResponse = {
  owners: InfoChannelOwner[];
  templates: InfoChannelTemplate[];
  ffmpeg_ready: boolean;
  ffmpeg_message?: string;
};

type UploadLogoResponse = {
  logo_path?: string;
};

type UploadBackgroundResponse = {
  background_image_path?: string;
};

type LayoutTokenKey =
  | "title"
  | "status"
  | "expire_at"
  | "remaining"
  | "max_connections"
  | "whatsapp";

const emptyTemplate: InfoChannelTemplate = {
  owner_user_id: 0,
  enabled: true,
  channel_name: "Informatii abonament",
  title: "INFORMATII ABONAMENT",
  footer: "Pentru a nu pierde accesul la vizionare, contactati distribuitorul dvs.",
  account_type_label: "PREMIUM",
  whatsapp_label: "",
  logo_path: "/app/data/info-channel/logo.png",
  logo_position: "left",
  logo_width: 160,
  logo_x: 30,
  logo_y: 24,
  layout_template: "{title}\nStatus: {status}\nExpira la: {expire_at}\nTimp ramas: {remaining}\nConexiuni max: {max_connections}\nWhatsApp: {whatsapp}\n\n{footer}",
  text_font_size: 30,
  text_x: 70,
  text_y: 70,
  text_line_spacing: 10,
  title_text_color: "#ffffff",
  status_text_color: "#ffffff",
  expire_text_color: "#ffffff",
  remaining_text_color: "#ffffff",
  max_connections_text_color: "#ffffff",
  whatsapp_text_color: "#ffffff",
  footer_text_color: "#ffffff",
  background_image_path: "",
  background_color: "0x070b38",
  primary_text_color: "white",
  highlight_text_color: "0x00d34f"
};

const namedColorHex: Record<string, string> = {
  white: "#ffffff",
  black: "#000000",
  red: "#ff0000",
  green: "#00ff00",
  blue: "#0000ff",
  yellow: "#ffff00",
  cyan: "#00ffff",
  magenta: "#ff00ff"
};

function normalizeHexColor(input: string, fallback: string): string {
  const raw = String(input || "").trim().toLowerCase();
  if (!raw) return fallback;
  if (raw in namedColorHex) return namedColorHex[raw];
  const plain = raw.replace(/^0x/, "").replace(/^#/, "");
  if (/^[0-9a-f]{6}$/.test(plain)) return `#${plain}`;
  return fallback;
}

function buildPreviewLines(template: InfoChannelTemplate): Array<{ text: string; color: string }> {
  const tokenMap: Record<string, string> = {
    "{title}": template.title || "INFORMATII ABONAMENT",
    "{status}": "ACTIVE",
    "{expire_at}": "13.06.2027 00:00",
    "{remaining}": "429 zile 4 ore",
    "{max_connections}": "2",
    "{whatsapp}": template.whatsapp_label || "-",
    "{footer}": template.footer || ""
  };
  const colorByToken: Record<string, string> = {
    "{title}": template.title_text_color || template.primary_text_color,
    "{status}": template.status_text_color || template.primary_text_color,
    "{expire_at}": template.expire_text_color || template.primary_text_color,
    "{remaining}": template.remaining_text_color || template.primary_text_color,
    "{max_connections}": template.max_connections_text_color || template.primary_text_color,
    "{whatsapp}": template.whatsapp_text_color || template.primary_text_color,
    "{footer}": template.footer_text_color || template.primary_text_color
  };
  const rawTemplate = template.layout_template || buildLayoutTemplateFromRows(defaultLayoutRows, true);
  const rows = rawTemplate.split(/\r?\n/);
  return rows.map((row) => {
    let text = row;
    let color = template.primary_text_color;
    for (const [token, value] of Object.entries(tokenMap)) {
      if (row.includes(token)) {
        color = colorByToken[token] || color;
      }
      text = text.split(token).join(value);
    }
    return { text, color };
  });
}

const layoutLineByKey: Record<LayoutTokenKey, string> = {
  title: "{title}",
  status: "Status: {status}",
  expire_at: "Expira la: {expire_at}",
  remaining: "Timp ramas: {remaining}",
  max_connections: "Conexiuni max: {max_connections}",
  whatsapp: "WhatsApp: {whatsapp}"
};

const defaultLayoutRows: LayoutTokenKey[] = ["title", "status", "expire_at", "remaining", "max_connections", "whatsapp"];

function buildLayoutTemplateFromRows(rows: LayoutTokenKey[], includeFooter: boolean): string {
  const lines = rows.map((k) => layoutLineByKey[k]);
  if (includeFooter) {
    lines.push("", "{footer}");
  }
  return lines.join("\n");
}

function parseLayoutTemplateRows(templateRaw: string): { rows: LayoutTokenKey[]; includeFooter: boolean } {
  const raw = String(templateRaw || "").trim();
  if (!raw) {
    return { rows: defaultLayoutRows, includeFooter: true };
  }
  const rows: LayoutTokenKey[] = [];
  const pushUnique = (key: LayoutTokenKey) => {
    if (!rows.includes(key)) rows.push(key);
  };
  const includeFooter = raw.includes("{footer}");
  const lines = raw.split(/\r?\n/);
  for (const line of lines) {
    const l = line.toLowerCase();
    if (l.includes("{title}")) pushUnique("title");
    else if (l.includes("{status}")) pushUnique("status");
    else if (l.includes("{expire_at}")) pushUnique("expire_at");
    else if (l.includes("{remaining}")) pushUnique("remaining");
    else if (l.includes("{max_connections}")) pushUnique("max_connections");
    else if (l.includes("{whatsapp}")) pushUnique("whatsapp");
  }
  if (rows.length <= 0) {
    return { rows: defaultLayoutRows, includeFooter: true };
  }
  for (const key of defaultLayoutRows) {
    if (!rows.includes(key)) rows.push(key);
  }
  return { rows, includeFooter };
}

export default function InfoChannelTool() {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [owners, setOwners] = useState<InfoChannelOwner[]>([]);
  const [templates, setTemplates] = useState<InfoChannelTemplate[]>([]);
  const [selectedOwnerID, setSelectedOwnerID] = useState<number | "">("");
  const [template, setTemplate] = useState<InfoChannelTemplate>(emptyTemplate);
  const [ffmpegReady, setFfmpegReady] = useState(false);
  const [ffmpegMessage, setFfmpegMessage] = useState("");
  const [logoFile, setLogoFile] = useState<File | null>(null);
  const [backgroundFile, setBackgroundFile] = useState<File | null>(null);
  const [layoutRows, setLayoutRows] = useState<LayoutTokenKey[]>(defaultLayoutRows);
  const [layoutIncludeFooter, setLayoutIncludeFooter] = useState(true);

  const ownerByID = useMemo(() => {
    const map = new Map<number, InfoChannelOwner>();
    for (const owner of owners) map.set(owner.id, owner);
    return map;
  }, [owners]);

  const load = async () => {
    try {
      setBusy(true);
      setError("");
      const resp = await apiGet<BootstrapResponse>("/api/admin/tools/info-channel/bootstrap");
      const nextOwners = Array.isArray(resp.owners) ? resp.owners : [];
      const nextTemplates = Array.isArray(resp.templates) ? resp.templates : [];
      setOwners(nextOwners);
      setTemplates(nextTemplates);
      setFfmpegReady(Boolean(resp.ffmpeg_ready));
      setFfmpegMessage(String(resp.ffmpeg_message || ""));
      if (nextOwners.length > 0) {
        const current = typeof selectedOwnerID === "number" ? selectedOwnerID : nextOwners[0].id;
        const existing = nextOwners.some((owner) => owner.id === current) ? current : nextOwners[0].id;
        setSelectedOwnerID(existing);
      } else {
        setSelectedOwnerID("");
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.errors.load"));
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  useEffect(() => {
    if (typeof selectedOwnerID !== "number") {
      setTemplate(emptyTemplate);
      setLayoutRows(defaultLayoutRows);
      setLayoutIncludeFooter(true);
      return;
    }
    const existing = templates.find((row) => row.owner_user_id === selectedOwnerID);
    const nextTemplate = existing ? { ...emptyTemplate, ...existing } : { ...emptyTemplate, owner_user_id: selectedOwnerID };
    setTemplate(nextTemplate);
    const parsed = parseLayoutTemplateRows(nextTemplate.layout_template);
    setLayoutRows(parsed.rows);
    setLayoutIncludeFooter(parsed.includeFooter);
  }, [selectedOwnerID, templates]);

  useEffect(() => {
    setTemplate((prev) => ({
      ...prev,
      layout_template: buildLayoutTemplateFromRows(layoutRows, layoutIncludeFooter)
    }));
  }, [layoutRows, layoutIncludeFooter]);

  const onSave = async () => {
    if (typeof selectedOwnerID !== "number" || selectedOwnerID <= 0) {
      setError(t("tools.infoChannel.errors.ownerRequired"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/info-channel/template", {
        template: {
          ...template,
          owner_user_id: selectedOwnerID
        }
      });
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.infoChannel.errors.saveTemplate"));
    } finally {
      setBusy(false);
    }
  };

  const onDelete = async () => {
    if (typeof selectedOwnerID !== "number" || selectedOwnerID <= 0) return;
    try {
      setBusy(true);
      setError("");
      await apiPost("/api/admin/tools/info-channel/template", {
        template: { owner_user_id: selectedOwnerID },
        delete: true
      });
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.infoChannel.errors.deleteTemplate"));
    } finally {
      setBusy(false);
    }
  };

  const onUploadLogo = async () => {
    if (!logoFile) {
      setError(t("tools.infoChannel.errors.logoFileRequired"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const fd = new FormData();
      fd.append("logo", logoFile);
      if (typeof selectedOwnerID === "number" && selectedOwnerID > 0) {
        fd.append("owner_user_id", String(selectedOwnerID));
      }
      const resp = await apiPostForm<UploadLogoResponse>("/api/admin/tools/info-channel/upload-logo", fd);
      const nextPath = String(resp.logo_path || "").trim();
      if (nextPath) {
        setTemplate((prev) => ({ ...prev, logo_path: nextPath }));
      }
      setLogoFile(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.infoChannel.errors.uploadLogo"));
    } finally {
      setBusy(false);
    }
  };

  const onUploadBackground = async () => {
    if (!backgroundFile) {
      setError(t("tools.infoChannel.errors.backgroundFileRequired"));
      return;
    }
    try {
      setBusy(true);
      setError("");
      const fd = new FormData();
      fd.append("background", backgroundFile);
      if (typeof selectedOwnerID === "number" && selectedOwnerID > 0) {
        fd.append("owner_user_id", String(selectedOwnerID));
      }
      const resp = await apiPostForm<UploadBackgroundResponse>("/api/admin/tools/info-channel/upload-background", fd);
      const nextPath = String(resp.background_image_path || "").trim();
      if (nextPath) {
        setTemplate((prev) => ({ ...prev, background_image_path: nextPath }));
      }
      setBackgroundFile(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("tools.infoChannel.errors.uploadBackground"));
    } finally {
      setBusy(false);
    }
  };

  const moveLayoutRow = (index: number, direction: -1 | 1) => {
    setLayoutRows((prev) => {
      const nextIndex = index + direction;
      if (nextIndex < 0 || nextIndex >= prev.length) return prev;
      const next = [...prev];
      const temp = next[index];
      next[index] = next[nextIndex];
      next[nextIndex] = temp;
      return next;
    });
  };

  return (
    <section className="card">
      <h3 style={{ marginTop: 0 }}>{t("tools.infoChannel.title")}</h3>
      <p className="page-note">{t("tools.infoChannel.description")}</p>
      {error ? <p className="error-text">{error}</p> : null}
      <p className={`page-note ${ffmpegReady ? "" : "error-text"}`}>
        {ffmpegReady ? t("tools.infoChannel.ffmpegReady") : `${t("tools.infoChannel.ffmpegNotReady")}${ffmpegMessage ? `: ${ffmpegMessage}` : ""}`}
      </p>

      <div className="inline-form">
        <label className="field" style={{ minWidth: 320 }}>
          <span>{t("tools.infoChannel.fields.owner")}</span>
          <select value={selectedOwnerID === "" ? "" : String(selectedOwnerID)} onChange={(e) => setSelectedOwnerID(Number(e.target.value || 0) || "")}>
            <option value="">{t("tools.infoChannel.placeholders.selectOwner")}</option>
            {owners.map((owner) => (
              <option key={`owner-${owner.id}`} value={owner.id}>
                #{owner.id} {owner.username} ({owner.role})
              </option>
            ))}
          </select>
        </label>
        <label className="field">
          <span>{t("tools.infoChannel.fields.enabled")}</span>
          <span className="checkbox-row">
            <input type="checkbox" checked={Boolean(template.enabled)} onChange={(e) => setTemplate((prev) => ({ ...prev, enabled: e.target.checked }))} />
            {t("common.yes")}
          </span>
        </label>
      </div>

      <div className="inline-form">
        <label className="field">
          <span>{t("tools.infoChannel.fields.titleRowColor")}</span>
          <input type="color" value={normalizeHexColor(template.title_text_color, "#ffffff")} onChange={(e) => setTemplate((prev) => ({ ...prev, title_text_color: e.target.value }))} />
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input value={template.title_text_color} onChange={(e) => setTemplate((prev) => ({ ...prev, title_text_color: e.target.value }))} placeholder="#ffffff" />
            <span style={{ width: 18, height: 18, borderRadius: 4, border: "1px solid #35507a", background: normalizeHexColor(template.title_text_color, "#ffffff"), display: "inline-block" }} />
          </div>
        </label>
        <label className="field">
          <span>{t("tools.infoChannel.fields.statusRowColor")}</span>
          <input type="color" value={normalizeHexColor(template.status_text_color, "#ffffff")} onChange={(e) => setTemplate((prev) => ({ ...prev, status_text_color: e.target.value }))} />
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input value={template.status_text_color} onChange={(e) => setTemplate((prev) => ({ ...prev, status_text_color: e.target.value }))} placeholder="#ffffff" />
            <span style={{ width: 18, height: 18, borderRadius: 4, border: "1px solid #35507a", background: normalizeHexColor(template.status_text_color, "#ffffff"), display: "inline-block" }} />
          </div>
        </label>
        <label className="field">
          <span>{t("tools.infoChannel.fields.expireRowColor")}</span>
          <input type="color" value={normalizeHexColor(template.expire_text_color, "#ffffff")} onChange={(e) => setTemplate((prev) => ({ ...prev, expire_text_color: e.target.value }))} />
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input value={template.expire_text_color} onChange={(e) => setTemplate((prev) => ({ ...prev, expire_text_color: e.target.value }))} placeholder="#ffffff" />
            <span style={{ width: 18, height: 18, borderRadius: 4, border: "1px solid #35507a", background: normalizeHexColor(template.expire_text_color, "#ffffff"), display: "inline-block" }} />
          </div>
        </label>
        <label className="field">
          <span>{t("tools.infoChannel.fields.remainingRowColor")}</span>
          <input type="color" value={normalizeHexColor(template.remaining_text_color, "#ffffff")} onChange={(e) => setTemplate((prev) => ({ ...prev, remaining_text_color: e.target.value }))} />
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input value={template.remaining_text_color} onChange={(e) => setTemplate((prev) => ({ ...prev, remaining_text_color: e.target.value }))} placeholder="#ffffff" />
            <span style={{ width: 18, height: 18, borderRadius: 4, border: "1px solid #35507a", background: normalizeHexColor(template.remaining_text_color, "#ffffff"), display: "inline-block" }} />
          </div>
        </label>
      </div>

      <div className="inline-form">
        <label className="field">
          <span>{t("tools.infoChannel.fields.maxConnectionsRowColor")}</span>
          <input type="color" value={normalizeHexColor(template.max_connections_text_color, "#ffffff")} onChange={(e) => setTemplate((prev) => ({ ...prev, max_connections_text_color: e.target.value }))} />
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input value={template.max_connections_text_color} onChange={(e) => setTemplate((prev) => ({ ...prev, max_connections_text_color: e.target.value }))} placeholder="#ffffff" />
            <span style={{ width: 18, height: 18, borderRadius: 4, border: "1px solid #35507a", background: normalizeHexColor(template.max_connections_text_color, "#ffffff"), display: "inline-block" }} />
          </div>
        </label>
        <label className="field">
          <span>{t("tools.infoChannel.fields.whatsappRowColor")}</span>
          <input type="color" value={normalizeHexColor(template.whatsapp_text_color, "#ffffff")} onChange={(e) => setTemplate((prev) => ({ ...prev, whatsapp_text_color: e.target.value }))} />
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input value={template.whatsapp_text_color} onChange={(e) => setTemplate((prev) => ({ ...prev, whatsapp_text_color: e.target.value }))} placeholder="#ffffff" />
            <span style={{ width: 18, height: 18, borderRadius: 4, border: "1px solid #35507a", background: normalizeHexColor(template.whatsapp_text_color, "#ffffff"), display: "inline-block" }} />
          </div>
        </label>
        <label className="field">
          <span>{t("tools.infoChannel.fields.footerRowColor")}</span>
          <input type="color" value={normalizeHexColor(template.footer_text_color, "#ffffff")} onChange={(e) => setTemplate((prev) => ({ ...prev, footer_text_color: e.target.value }))} />
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input value={template.footer_text_color} onChange={(e) => setTemplate((prev) => ({ ...prev, footer_text_color: e.target.value }))} placeholder="#ffffff" />
            <span style={{ width: 18, height: 18, borderRadius: 4, border: "1px solid #35507a", background: normalizeHexColor(template.footer_text_color, "#ffffff"), display: "inline-block" }} />
          </div>
        </label>
      </div>

      <div className="inline-form">
        <label className="field" style={{ minWidth: 280 }}>
          <span>{t("tools.infoChannel.fields.channelName")}</span>
          <input value={template.channel_name} onChange={(e) => setTemplate((prev) => ({ ...prev, channel_name: e.target.value }))} />
        </label>
        <label className="field" style={{ minWidth: 280 }}>
          <span>{t("tools.infoChannel.fields.whatsapp")}</span>
          <input value={template.whatsapp_label} onChange={(e) => setTemplate((prev) => ({ ...prev, whatsapp_label: e.target.value }))} />
        </label>
        <label className="field" style={{ minWidth: 380 }}>
          <span>{t("tools.infoChannel.fields.logoPath")}</span>
          <input value={template.logo_path} onChange={(e) => setTemplate((prev) => ({ ...prev, logo_path: e.target.value }))} placeholder="/app/data/info-channel/logo.png" />
          <small className="page-note" style={{ margin: 0 }}>{t("tools.infoChannel.fields.logoPathHint")}</small>
        </label>
        <label className="field" style={{ minWidth: 420 }}>
          <span>{t("tools.infoChannel.fields.backgroundImagePath")}</span>
          <input value={template.background_image_path} onChange={(e) => setTemplate((prev) => ({ ...prev, background_image_path: e.target.value }))} placeholder="/app/data/info-channel/backgrounds/background-7-123.png" />
          <small className="page-note" style={{ margin: 0 }}>{t("tools.infoChannel.fields.backgroundImagePathHint")}</small>
        </label>
        <label className="field" style={{ minWidth: 220 }}>
          <span>{t("tools.infoChannel.fields.logoPosition")}</span>
          <select value={template.logo_position} onChange={(e) => setTemplate((prev) => ({ ...prev, logo_position: e.target.value }))}>
            <option value="left">{t("tools.infoChannel.fields.logoLeft")}</option>
            <option value="right">{t("tools.infoChannel.fields.logoRight")}</option>
          </select>
        </label>
      </div>

      <div className="inline-form">
        <label className="field" style={{ minWidth: 380 }}>
          <span>{t("tools.infoChannel.fields.logoUpload")}</span>
          <input type="file" accept="image/png,image/jpeg,image/webp,image/gif" onChange={(e) => setLogoFile(e.target.files?.[0] || null)} />
        </label>
        <button className="btn" type="button" onClick={() => void onUploadLogo()} disabled={busy || !logoFile}>
          {t("tools.infoChannel.actions.uploadLogo")}
        </button>
        <label className="field" style={{ minWidth: 380 }}>
          <span>{t("tools.infoChannel.fields.backgroundUpload")}</span>
          <input type="file" accept="image/png,image/jpeg,image/webp,image/gif" onChange={(e) => setBackgroundFile(e.target.files?.[0] || null)} />
        </label>
        <button className="btn" type="button" onClick={() => void onUploadBackground()} disabled={busy || !backgroundFile}>
          {t("tools.infoChannel.actions.uploadBackground")}
        </button>
      </div>

      <div className="inline-form">
        <label className="field" style={{ minWidth: 220 }}>
          <span>{t("tools.infoChannel.fields.logoWidth")}: {template.logo_width}px</span>
          <input type="range" min={40} max={480} step={2} value={template.logo_width} onChange={(e) => setTemplate((prev) => ({ ...prev, logo_width: Number(e.target.value) || 160 }))} />
        </label>
        <label className="field" style={{ minWidth: 220 }}>
          <span>{t("tools.infoChannel.fields.logoX")}: {template.logo_x}px</span>
          <input type="range" min={0} max={600} step={1} value={template.logo_x} onChange={(e) => setTemplate((prev) => ({ ...prev, logo_x: Number(e.target.value) || 0 }))} />
        </label>
        <label className="field" style={{ minWidth: 220 }}>
          <span>{t("tools.infoChannel.fields.logoY")}: {template.logo_y}px</span>
          <input type="range" min={0} max={360} step={1} value={template.logo_y} onChange={(e) => setTemplate((prev) => ({ ...prev, logo_y: Number(e.target.value) || 0 }))} />
        </label>
      </div>

      <div className="inline-form">
        <label className="field" style={{ minWidth: 360 }}>
          <span>{t("tools.infoChannel.fields.titleText")}</span>
          <input value={template.title} onChange={(e) => setTemplate((prev) => ({ ...prev, title: e.target.value }))} />
        </label>
        <label className="field" style={{ minWidth: 360 }}>
          <span>{t("tools.infoChannel.fields.footerText")}</span>
          <input value={template.footer} onChange={(e) => setTemplate((prev) => ({ ...prev, footer: e.target.value }))} />
        </label>
      </div>

      <div className="inline-form">
        <label className="field" style={{ minWidth: 760 }}>
          <span>{t("tools.infoChannel.fields.layoutTemplate")}</span>
          <div style={{ display: "grid", gap: 8 }}>
            {layoutRows.map((row, index) => {
              const rowLabel =
                row === "title" ? t("tools.infoChannel.layoutRows.title")
                : row === "status" ? t("tools.infoChannel.layoutRows.status")
                : row === "expire_at" ? t("tools.infoChannel.layoutRows.expireAt")
                : row === "remaining" ? t("tools.infoChannel.layoutRows.remaining")
                : row === "max_connections" ? t("tools.infoChannel.layoutRows.maxConnections")
                : t("tools.infoChannel.layoutRows.whatsapp");
              return (
                <div key={`layout-row-${row}-${index}`} style={{ display: "flex", alignItems: "center", gap: 8 }}>
                  <span style={{ minWidth: 220 }}>{index + 1}. {rowLabel}</span>
                  <button className="btn" type="button" onClick={() => moveLayoutRow(index, -1)} disabled={index <= 0 || busy}>
                    ↑
                  </button>
                  <button className="btn" type="button" onClick={() => moveLayoutRow(index, 1)} disabled={index >= layoutRows.length - 1 || busy}>
                    ↓
                  </button>
                </div>
              );
            })}
            <label className="checkbox-row">
              <input type="checkbox" checked={layoutIncludeFooter} onChange={(e) => setLayoutIncludeFooter(e.target.checked)} />
              {t("tools.infoChannel.fields.layoutFooter")}
            </label>
          </div>
          <small className="page-note" style={{ margin: 0 }}>
            {t("tools.infoChannel.fields.layoutTemplateHint")}
          </small>
        </label>
      </div>

      <div className="inline-form">
        <label className="field" style={{ minWidth: 220 }}>
          <span>{t("tools.infoChannel.fields.textFontSize")}: {template.text_font_size}px</span>
          <input type="range" min={14} max={72} step={1} value={template.text_font_size} onChange={(e) => setTemplate((prev) => ({ ...prev, text_font_size: Number(e.target.value) || 30 }))} />
        </label>
        <label className="field" style={{ minWidth: 220 }}>
          <span>{t("tools.infoChannel.fields.textX")}: {template.text_x}px</span>
          <input type="range" min={0} max={1100} step={1} value={template.text_x} onChange={(e) => setTemplate((prev) => ({ ...prev, text_x: Number(e.target.value) || 0 }))} />
        </label>
        <label className="field" style={{ minWidth: 220 }}>
          <span>{t("tools.infoChannel.fields.textY")}: {template.text_y}px</span>
          <input type="range" min={0} max={650} step={1} value={template.text_y} onChange={(e) => setTemplate((prev) => ({ ...prev, text_y: Number(e.target.value) || 0 }))} />
        </label>
        <label className="field" style={{ minWidth: 220 }}>
          <span>{t("tools.infoChannel.fields.textLineSpacing")}: {template.text_line_spacing}px</span>
          <input type="range" min={0} max={60} step={1} value={template.text_line_spacing} onChange={(e) => setTemplate((prev) => ({ ...prev, text_line_spacing: Number(e.target.value) || 0 }))} />
        </label>
      </div>

      <div className="inline-form">
        <label className="field">
          <span>{t("tools.infoChannel.fields.backgroundColor")}</span>
          <input
            type="color"
            value={normalizeHexColor(template.background_color, "#070b38")}
            onChange={(e) => setTemplate((prev) => ({ ...prev, background_color: e.target.value }))}
          />
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input value={template.background_color} onChange={(e) => setTemplate((prev) => ({ ...prev, background_color: e.target.value }))} placeholder="#070b38" />
            <span style={{ width: 18, height: 18, borderRadius: 4, border: "1px solid #35507a", background: normalizeHexColor(template.background_color, "#070b38"), display: "inline-block" }} />
          </div>
        </label>
        <label className="field">
          <span>{t("tools.infoChannel.fields.primaryTextColor")}</span>
          <input
            type="color"
            value={normalizeHexColor(template.primary_text_color, "#ffffff")}
            onChange={(e) => setTemplate((prev) => ({ ...prev, primary_text_color: e.target.value }))}
          />
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input value={template.primary_text_color} onChange={(e) => setTemplate((prev) => ({ ...prev, primary_text_color: e.target.value }))} placeholder="#ffffff" />
            <span style={{ width: 18, height: 18, borderRadius: 4, border: "1px solid #35507a", background: normalizeHexColor(template.primary_text_color, "#ffffff"), display: "inline-block" }} />
          </div>
        </label>
        <label className="field">
          <span>{t("tools.infoChannel.fields.highlightTextColor")}</span>
          <input
            type="color"
            value={normalizeHexColor(template.highlight_text_color, "#00d34f")}
            onChange={(e) => setTemplate((prev) => ({ ...prev, highlight_text_color: e.target.value }))}
          />
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input value={template.highlight_text_color} onChange={(e) => setTemplate((prev) => ({ ...prev, highlight_text_color: e.target.value }))} placeholder="#00d34f" />
            <span style={{ width: 18, height: 18, borderRadius: 4, border: "1px solid #35507a", background: normalizeHexColor(template.highlight_text_color, "#00d34f"), display: "inline-block" }} />
          </div>
        </label>
      </div>

      <div className="inline-form">
        <button className="btn btn-primary" type="button" onClick={() => void onSave()} disabled={busy}>
          {t("common.save")}
        </button>
        <button className="btn btn-danger" type="button" onClick={() => void onDelete()} disabled={busy || typeof selectedOwnerID !== "number"}>
          {t("common.delete")}
        </button>
      </div>

      <div className="card" style={{ marginTop: 12 }}>
        <h4 style={{ marginTop: 0 }}>{t("tools.infoChannel.preview.title")}</h4>
        <div style={{ width: "100%", maxWidth: 960, aspectRatio: "16 / 9", position: "relative", background: normalizeHexColor(template.background_color, "#070b38"), backgroundImage: template.background_image_path ? `url(${template.background_image_path})` : undefined, backgroundSize: "cover", backgroundPosition: "center", color: normalizeHexColor(template.primary_text_color, "#ffffff"), borderRadius: 10, overflow: "hidden", border: "1px solid #35507a" }}>
          <div
            style={{
              position: "absolute",
              top: template.logo_y,
              [template.logo_position === "right" ? "right" : "left"]: template.logo_x,
              width: template.logo_width,
              height: Math.max(36, Math.round(template.logo_width * 0.3)),
              border: "1px dashed rgba(255,255,255,0.7)",
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              fontSize: 11
            }}
          >
            {t("tools.infoChannel.preview.logo")}
          </div>
          <div style={{ position: "absolute", left: template.text_x, top: template.text_y, right: 16 }}>
            {buildPreviewLines(template).map((row, idx) => (
              <div
                key={`preview-row-${idx}`}
                style={{
                  color: normalizeHexColor(row.color, "#ffffff"),
                  fontSize: Math.max(12, Math.round(template.text_font_size * 0.55)),
                  lineHeight: Math.max(1.1, (template.text_font_size + template.text_line_spacing) / Math.max(1, template.text_font_size)),
                  minHeight: Math.max(12, Math.round((template.text_font_size + template.text_line_spacing) * 0.55))
                }}
              >
                {row.text || "\u00A0"}
              </div>
            ))}
          </div>
        </div>
      </div>

      <div className="table-wrap" style={{ marginTop: 12 }}>
        <table className="table">
          <thead>
            <tr>
              <th>{t("tools.infoChannel.columns.owner")}</th>
              <th>{t("tools.infoChannel.columns.channelName")}</th>
              <th>{t("tools.infoChannel.columns.enabled")}</th>
              <th>{t("tools.infoChannel.columns.whatsapp")}</th>
            </tr>
          </thead>
          <tbody>
            {templates.map((row) => (
              <tr key={`tpl-${row.owner_user_id}`}>
                <td>{ownerByID.get(row.owner_user_id)?.username || `#${row.owner_user_id}`}</td>
                <td>{row.channel_name || "-"}</td>
                <td>{row.enabled ? t("common.yes") : t("common.no")}</td>
                <td>{row.whatsapp_label || "-"}</td>
              </tr>
            ))}
            {templates.length <= 0 ? (
              <tr>
                <td colSpan={4} className="muted-row">{t("tools.infoChannel.empty.noTemplates")}</td>
              </tr>
            ) : null}
          </tbody>
        </table>
      </div>
    </section>
  );
}
