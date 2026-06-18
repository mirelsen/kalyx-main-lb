package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	neturl "net/url"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/storage"
)

const (
	infoChannelSecretKey      = "tools_info_channel_templates_v1"
	infoChannelVirtualBaseID  = int64(990000000000)
	infoChannelFFmpegBinary   = "/app/bin/ffmpeg"
	infoChannelSystemFFmpeg   = "/usr/bin/ffmpeg"
	infoChannelFontFile       = "/usr/share/fonts/TTF/DejaVuSans.ttf"
	infoChannelLogoDir        = "/app/data/info-channel"
	infoChannelBackgroundDir  = "/app/data/info-channel/backgrounds"
	infoChannelProbeTempFile  = "/tmp/kalyx-info-channel-probe.ts"
	infoChannelTextTempPrefix = "kalyx-info-channel-"
	infoChannelBGTempPrefix   = "kalyx-info-channel-bg-"
)

func infoChannelSupportsDrawtext(ctx context.Context, ffmpegBin string) bool {
	cmd := exec.CommandContext(ctx, ffmpegBin, "-hide_banner", "-filters")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "drawtext")
}

func infoChannelResolveFFmpegBinary(ctx context.Context, requireDrawtext bool) (string, error) {
	candidates := []string{infoChannelFFmpegBinary, infoChannelSystemFFmpeg}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err != nil {
			continue
		}
		if !requireDrawtext || infoChannelSupportsDrawtext(ctx, candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no ffmpeg binary with required capabilities found")
}

type infoChannelTemplate struct {
	OwnerUserID       int64  `json:"owner_user_id"`
	Enabled           bool   `json:"enabled"`
	ChannelName       string `json:"channel_name"`
	Title             string `json:"title"`
	Footer            string `json:"footer"`
	AccountTypeLabel  string `json:"account_type_label"`
	WhatsAppLabel     string `json:"whatsapp_label"`
	LogoPath          string `json:"logo_path"`
	LogoPosition      string `json:"logo_position"`
	LogoWidth         int    `json:"logo_width"`
	LogoX             int    `json:"logo_x"`
	LogoY             int    `json:"logo_y"`
	LayoutTemplate    string `json:"layout_template"`
	TextFontSize      int    `json:"text_font_size"`
	TextX             int    `json:"text_x"`
	TextY             int    `json:"text_y"`
	TextLineSpacing   int    `json:"text_line_spacing"`
	TitleTextColor    string `json:"title_text_color"`
	StatusTextColor   string `json:"status_text_color"`
	ExpireTextColor   string `json:"expire_text_color"`
	RemainingTextColor string `json:"remaining_text_color"`
	MaxConnectionsTextColor string `json:"max_connections_text_color"`
	WhatsAppTextColor string `json:"whatsapp_text_color"`
	FooterTextColor   string `json:"footer_text_color"`
	BackgroundImagePath string `json:"background_image_path"`
	BackgroundColor   string `json:"background_color"`
	PrimaryTextColor  string `json:"primary_text_color"`
	HighlightTextColor string `json:"highlight_text_color"`
}

type infoChannelState struct {
	Templates []infoChannelTemplate `json:"templates"`
}

func normalizeInfoChannelTemplate(in infoChannelTemplate) infoChannelTemplate {
	out := in
	out.OwnerUserID = in.OwnerUserID
	out.ChannelName = strings.TrimSpace(in.ChannelName)
	if out.ChannelName == "" {
		out.ChannelName = "Informatii abonament"
	}
	out.Title = strings.TrimSpace(in.Title)
	if out.Title == "" {
		out.Title = "INFORMATII ABONAMENT"
	}
	out.Footer = strings.TrimSpace(in.Footer)
	if out.Footer == "" {
		out.Footer = "Pentru a nu pierde accesul la vizionare, contactati distribuitorul dvs."
	}
	out.AccountTypeLabel = strings.TrimSpace(in.AccountTypeLabel)
	if out.AccountTypeLabel == "" {
		out.AccountTypeLabel = "PREMIUM"
	}
	out.WhatsAppLabel = strings.TrimSpace(in.WhatsAppLabel)
	out.LogoPath = strings.TrimSpace(in.LogoPath)
	out.LogoPosition = strings.ToLower(strings.TrimSpace(in.LogoPosition))
	if out.LogoPosition != "right" {
		out.LogoPosition = "left"
	}
	if out.LogoWidth <= 0 {
		out.LogoWidth = 160
	}
	out.LogoWidth = min(480, max(40, out.LogoWidth))
	out.LogoX = min(600, max(0, out.LogoX))
	out.LogoY = min(360, max(0, out.LogoY))
	out.LayoutTemplate = strings.TrimSpace(in.LayoutTemplate)
	if out.TextFontSize <= 0 {
		out.TextFontSize = 30
	}
	out.TextFontSize = min(72, max(14, out.TextFontSize))
	if out.TextX <= 0 {
		out.TextX = 70
	}
	out.TextX = min(1100, max(0, out.TextX))
	if out.TextY <= 0 {
		out.TextY = 70
	}
	out.TextY = min(650, max(0, out.TextY))
	if out.TextLineSpacing <= 0 {
		out.TextLineSpacing = 10
	}
	out.TextLineSpacing = min(60, max(0, out.TextLineSpacing))
	out.TitleTextColor = strings.TrimSpace(out.TitleTextColor)
	if out.TitleTextColor == "" {
		out.TitleTextColor = out.PrimaryTextColor
	}
	out.StatusTextColor = strings.TrimSpace(out.StatusTextColor)
	if out.StatusTextColor == "" {
		out.StatusTextColor = out.PrimaryTextColor
	}
	out.ExpireTextColor = strings.TrimSpace(out.ExpireTextColor)
	if out.ExpireTextColor == "" {
		out.ExpireTextColor = out.PrimaryTextColor
	}
	out.RemainingTextColor = strings.TrimSpace(out.RemainingTextColor)
	if out.RemainingTextColor == "" {
		out.RemainingTextColor = out.PrimaryTextColor
	}
	out.MaxConnectionsTextColor = strings.TrimSpace(out.MaxConnectionsTextColor)
	if out.MaxConnectionsTextColor == "" {
		out.MaxConnectionsTextColor = out.PrimaryTextColor
	}
	out.WhatsAppTextColor = strings.TrimSpace(out.WhatsAppTextColor)
	if out.WhatsAppTextColor == "" {
		out.WhatsAppTextColor = out.PrimaryTextColor
	}
	out.FooterTextColor = strings.TrimSpace(out.FooterTextColor)
	if out.FooterTextColor == "" {
		out.FooterTextColor = out.PrimaryTextColor
	}
	out.BackgroundColor = strings.TrimSpace(in.BackgroundColor)
	if out.BackgroundColor == "" {
		out.BackgroundColor = "0x070b38"
	}
	out.PrimaryTextColor = strings.TrimSpace(in.PrimaryTextColor)
	if out.PrimaryTextColor == "" {
		out.PrimaryTextColor = "white"
	}
	out.HighlightTextColor = strings.TrimSpace(in.HighlightTextColor)
	if out.HighlightTextColor == "" {
		out.HighlightTextColor = "0x00d34f"
	}
	if strings.TrimSpace(out.TitleTextColor) == "" {
		out.TitleTextColor = out.PrimaryTextColor
	}
	if strings.TrimSpace(out.StatusTextColor) == "" {
		out.StatusTextColor = out.PrimaryTextColor
	}
	if strings.TrimSpace(out.ExpireTextColor) == "" {
		out.ExpireTextColor = out.PrimaryTextColor
	}
	if strings.TrimSpace(out.RemainingTextColor) == "" {
		out.RemainingTextColor = out.PrimaryTextColor
	}
	if strings.TrimSpace(out.MaxConnectionsTextColor) == "" {
		out.MaxConnectionsTextColor = out.PrimaryTextColor
	}
	if strings.TrimSpace(out.WhatsAppTextColor) == "" {
		out.WhatsAppTextColor = out.PrimaryTextColor
	}
	if strings.TrimSpace(out.FooterTextColor) == "" {
		out.FooterTextColor = out.PrimaryTextColor
	}
	out.BackgroundImagePath = strings.TrimSpace(in.BackgroundImagePath)
	return out
}

func infoChannelStreamIDForOwner(ownerUserID int64) int64 {
	if ownerUserID <= 0 {
		return 0
	}
	return infoChannelVirtualBaseID + ownerUserID
}

func infoChannelOwnerFromStreamID(streamID string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(streamID), 10, 64)
	if err != nil || id <= infoChannelVirtualBaseID {
		return 0, false
	}
	return id - infoChannelVirtualBaseID, true
}

func (s *Server) loadInfoChannelState(ctx context.Context) (infoChannelState, error) {
	var state infoChannelState
	raw, err := s.repo.GetRuntimeSecret(ctx, infoChannelSecretKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return infoChannelState{Templates: []infoChannelTemplate{}}, nil
	}
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return infoChannelState{Templates: []infoChannelTemplate{}}, nil
	}
	state.Templates = append([]infoChannelTemplate{}, state.Templates...)
	return state, nil
}

func (s *Server) saveInfoChannelState(ctx context.Context, state infoChannelState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, infoChannelSecretKey, string(raw))
}

func (s *Server) getInfoChannelTemplateForOwner(ctx context.Context, ownerUserID int64) (infoChannelTemplate, bool) {
	if ownerUserID <= 0 {
		return infoChannelTemplate{}, false
	}
	state, err := s.loadInfoChannelState(ctx)
	if err != nil {
		return infoChannelTemplate{}, false
	}
	for _, tpl := range state.Templates {
		if tpl.OwnerUserID == ownerUserID && tpl.Enabled {
			return normalizeInfoChannelTemplate(tpl), true
		}
	}
	return infoChannelTemplate{}, false
}

func (s *Server) appendInfoChannelStreamForLine(ctx context.Context, line storage.Line, streams []storage.PlayableStream) []storage.PlayableStream {
	tpl, ok := s.getInfoChannelTemplateForOwner(ctx, line.OwnerResellerID)
	if !ok {
		return streams
	}
	virtualID := infoChannelStreamIDForOwner(line.OwnerResellerID)
	if virtualID <= 0 {
		return streams
	}
	for _, item := range streams {
		if item.ID == virtualID {
			return streams
		}
	}
	var bouquetID int64
	for _, item := range streams {
		t := normalizeContentType(item.Type)
		if t == "live" || t == "radio" || t == "tv" {
			bouquetID = item.BouquetID
			break
		}
	}
	if bouquetID <= 0 && len(streams) > 0 {
		bouquetID = streams[0].BouquetID
	}
	if bouquetID <= 0 {
		return streams
	}
	infoStream := storage.PlayableStream{
		ID:        virtualID,
		BouquetID: bouquetID,
		Name:      tpl.ChannelName,
		LogoURL:   strings.TrimSpace(tpl.LogoPath),
		EPGID:     "",
		Type:      "live",
	}
	return append([]storage.PlayableStream{infoStream}, streams...)
}

func infoChannelLogoPublicFileName(logoPath string) string {
	logoPath = strings.TrimSpace(logoPath)
	if logoPath == "" {
		return ""
	}
	clean := filepath.Clean(logoPath)
	normalized := filepath.ToSlash(clean)
	baseDir := filepath.ToSlash(filepath.Clean(infoChannelLogoDir))
	if baseDir == "" || normalized == "" {
		return ""
	}
	if !strings.HasPrefix(normalized, baseDir+"/") {
		return ""
	}
	name := strings.TrimSpace(filepath.Base(clean))
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return name
}

func infoChannelLogoPublicURL(baseURL string, ownerUserID int64, logoPath string) string {
	if ownerUserID <= 0 {
		return ""
	}
	fileName := infoChannelLogoPublicFileName(logoPath)
	if fileName == "" {
		return ""
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return ""
	}
	return fmt.Sprintf("%s/info-channel-logo/%d/%s", baseURL, ownerUserID, neturl.PathEscape(fileName))
}

func (s *Server) handleInfoChannelLogo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(r.URL.Path), "/info-channel-logo/"))
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	ownerUserID, err := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	if err != nil || ownerUserID <= 0 {
		http.NotFound(w, r)
		return
	}
	requestedFile := strings.TrimSpace(parts[len(parts)-1])
	if requestedFile == "" || strings.Contains(requestedFile, "/") || requestedFile == "." || requestedFile == ".." {
		http.NotFound(w, r)
		return
	}
	tpl, ok := s.getInfoChannelTemplateForOwner(r.Context(), ownerUserID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	expectedName := infoChannelLogoPublicFileName(tpl.LogoPath)
	if expectedName == "" || expectedName != requestedFile {
		http.NotFound(w, r)
		return
	}
	logoPath := strings.TrimSpace(tpl.LogoPath)
	if logoPath == "" {
		http.NotFound(w, r)
		return
	}
	if _, statErr := os.Stat(logoPath); statErr != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	http.ServeFile(w, r, logoPath)
}

func (s *Server) resolveInfoChannelTemplateForLineStream(ctx context.Context, line storage.Line, streamID string) (infoChannelTemplate, bool) {
	ownerUserID, ok := infoChannelOwnerFromStreamID(streamID)
	if !ok || ownerUserID <= 0 || line.OwnerResellerID != ownerUserID {
		return infoChannelTemplate{}, false
	}
	return s.getInfoChannelTemplateForOwner(ctx, ownerUserID)
}

func infoChannelRemainingLabel(line storage.Line) string {
	if line.ExpiresAt == nil {
		return "Infinit"
	}
	remaining := time.Until(*line.ExpiresAt)
	if remaining <= 0 {
		return "Expirat"
	}
	days := int(remaining.Hours()) / 24
	hours := int(remaining.Hours()) % 24
	if days > 0 {
		return fmt.Sprintf("%d zile %d ore", days, hours)
	}
	minutes := int(remaining.Minutes())
	return fmt.Sprintf("%d minute", minutes)
}

func infoChannelExpireLabel(line storage.Line) string {
	if line.ExpiresAt == nil {
		return "NELIMITAT"
	}
	return line.ExpiresAt.UTC().Format("02.01.2006 15:04")
}

func infoChannelStatusLabel(line storage.Line) string {
	status := strings.ToUpper(strings.TrimSpace(line.Status))
	if status == "" {
		return "ACTIV"
	}
	return status
}

type infoChannelRenderedLine struct {
	Text  string
	Color string
}

func buildInfoChannelRenderedLines(line storage.Line, tpl infoChannelTemplate) []infoChannelRenderedLine {
	title := strings.TrimSpace(tpl.Title)
	if title == "" {
		title = "INFORMATII ABONAMENT"
	}
	footer := strings.TrimSpace(tpl.Footer)
	if footer == "" {
		footer = "Pentru a nu pierde accesul la vizionare, contactati distribuitorul dvs."
	}
	status := infoChannelStatusLabel(line)
	expireAt := infoChannelExpireLabel(line)
	remaining := infoChannelRemainingLabel(line)
	maxConnections := fmt.Sprintf("%d", max(1, line.MaxConnections))
	wa := strings.TrimSpace(tpl.WhatsAppLabel)
	if wa == "" {
		wa = "-"
	}
	tokenMap := map[string]string{
		"{title}":           title,
		"{status}":          status,
		"{expire_at}":       expireAt,
		"{remaining}":       remaining,
		"{max_connections}": maxConnections,
		"{whatsapp}":        wa,
		"{footer}":          footer,
	}
	colorByToken := map[string]string{
		"{title}":           tpl.TitleTextColor,
		"{status}":          tpl.StatusTextColor,
		"{expire_at}":       tpl.ExpireTextColor,
		"{remaining}":       tpl.RemainingTextColor,
		"{max_connections}": tpl.MaxConnectionsTextColor,
		"{whatsapp}":        tpl.WhatsAppTextColor,
		"{footer}":          tpl.FooterTextColor,
	}
	layout := strings.TrimSpace(tpl.LayoutTemplate)
	if layout == "" {
		layout = strings.Join([]string{
			"{title}",
			"Status: {status}",
			"Expira la: {expire_at}",
			"Timp ramas: {remaining}",
			"Conexiuni max: {max_connections}",
			"WhatsApp: {whatsapp}",
			"",
			"{footer}",
		}, "\n")
	}
	rawLines := strings.Split(layout, "\n")
	out := make([]infoChannelRenderedLine, 0, len(rawLines))
	for _, rawLine := range rawLines {
		color := tpl.PrimaryTextColor
		for token, tokenColor := range colorByToken {
			if strings.Contains(rawLine, token) {
				color = tokenColor
				break
			}
		}
		resolved := rawLine
		for token, value := range tokenMap {
			resolved = strings.ReplaceAll(resolved, token, value)
		}
		out = append(out, infoChannelRenderedLine{
			Text:  resolved,
			Color: color,
		})
	}
	return out
}

func (s *Server) probeInfoChannelFFmpeg(ctx context.Context) (bool, string) {
	ffmpegBin, resolveErr := infoChannelResolveFFmpegBinary(ctx, true)
	if resolveErr != nil {
		return false, "ffmpeg/drawtext missing (checked /app/bin/ffmpeg and /usr/bin/ffmpeg)"
	}
	_ = os.Remove(infoChannelProbeTempFile)
	bgFile, err := os.CreateTemp("/tmp", infoChannelBGTempPrefix+"*.ppm")
	if err != nil {
		return false, err.Error()
	}
	bgPath := bgFile.Name()
	_ = bgFile.Close()
	defer func() {
		_ = os.Remove(bgPath)
	}()
	if err := writeSolidPPM(bgPath, 320, 180, "0x070b38"); err != nil {
		return false, err.Error()
	}
	cmd := exec.CommandContext(
		ctx,
		ffmpegBin,
		"-hide_banner",
		"-loglevel", "error",
		"-f", "image2",
		"-loop", "1",
		"-framerate", "5",
		"-i", bgPath,
		"-t", "0.2",
		"-c:v", "mpeg2video",
		"-f", "mpegts",
		"-y", infoChannelProbeTempFile,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return false, msg
	}
	_ = os.Remove(infoChannelProbeTempFile)
	return true, ""
}

func (s *Server) serveInfoChannelPlayback(w http.ResponseWriter, r *http.Request, line storage.Line, tpl infoChannelTemplate) error {
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "video/mp2t")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		return nil
	}
	bgFile, err := os.CreateTemp("/tmp", infoChannelBGTempPrefix+"*.ppm")
	if err != nil {
		return err
	}
	bgPath := bgFile.Name()
	_ = bgFile.Close()
	renderedLines := buildInfoChannelRenderedLines(line, tpl)
	if len(renderedLines) <= 0 {
		renderedLines = []infoChannelRenderedLine{{Text: strings.TrimSpace(tpl.Title), Color: tpl.PrimaryTextColor}}
	}
	linePaths := make([]string, len(renderedLines))
	for i := range renderedLines {
		lineFile, createErr := os.CreateTemp("/tmp", infoChannelTextTempPrefix+"*.txt")
		if createErr != nil {
			return createErr
		}
		linePaths[i] = lineFile.Name()
		_ = lineFile.Close()
	}
	defer func() {
		_ = os.Remove(bgPath)
		for _, p := range linePaths {
			_ = os.Remove(p)
		}
	}()
	bgInputPath := bgPath
	if candidate := strings.TrimSpace(tpl.BackgroundImagePath); candidate != "" {
		if _, statErr := os.Stat(candidate); statErr == nil {
			bgInputPath = candidate
		}
	}
	if bgInputPath == bgPath {
		if err := writeSolidPPM(bgPath, 1280, 720, tpl.BackgroundColor); err != nil {
			return err
		}
	}
	writeLines := func(lines []infoChannelRenderedLine) {
		for i, item := range lines {
			if i >= len(linePaths) {
				break
			}
			_ = os.WriteFile(linePaths[i], []byte(item.Text), 0o644)
		}
	}
	writeLines(renderedLines)
	ctx := r.Context()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				latest, err := s.repo.GetLineByID(ctx, line.ID)
				if err != nil {
					continue
				}
				writeLines(buildInfoChannelRenderedLines(latest, tpl))
			}
		}
	}()
	hasFontFile := false
	if _, statErr := os.Stat(infoChannelFontFile); statErr == nil {
		hasFontFile = true
	}
	ffmpegBin, resolveErr := infoChannelResolveFFmpegBinary(ctx, true)
	if resolveErr != nil {
		return resolveErr
	}
	ffArgs := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-f", "image2",
		"-loop", "1",
		"-framerate", "10",
		"-i", bgInputPath,
	}
	filterParts := []string{"[0:v]scale=1280:720[v0]"}
	currentLabel := "v0"
	for i, row := range renderedLines {
		if strings.TrimSpace(row.Text) == "" {
			continue
		}
		nextLabel := fmt.Sprintf("v%d", i+1)
		lineY := tpl.TextY + (i * (tpl.TextFontSize + tpl.TextLineSpacing))
		drawExpr := fmt.Sprintf(
			"drawtext=textfile='%s':reload=1:fontcolor=%s:fontsize=%d:x=%d:y=%d",
			strings.ReplaceAll(linePaths[i], "'", "'\\''"),
			row.Color,
			tpl.TextFontSize,
			tpl.TextX,
			lineY,
		)
		if hasFontFile {
			drawExpr = fmt.Sprintf(
				"drawtext=fontfile='%s':textfile='%s':reload=1:fontcolor=%s:fontsize=%d:x=%d:y=%d",
				strings.ReplaceAll(infoChannelFontFile, "'", "'\\''"),
				strings.ReplaceAll(linePaths[i], "'", "'\\''"),
				row.Color,
				tpl.TextFontSize,
				tpl.TextX,
				lineY,
			)
		}
		filterParts = append(filterParts, fmt.Sprintf("[%s]%s[%s]", currentLabel, drawExpr, nextLabel))
		currentLabel = nextLabel
	}
	outputLabel := currentLabel
	if logoPath := strings.TrimSpace(tpl.LogoPath); logoPath != "" {
		if _, statErr := os.Stat(logoPath); statErr == nil {
			outputLabel = "vout"
			overlayExpr := fmt.Sprintf("%d:%d", tpl.LogoX, tpl.LogoY)
			if strings.EqualFold(strings.TrimSpace(tpl.LogoPosition), "right") {
				overlayExpr = fmt.Sprintf("main_w-overlay_w-%d:%d", tpl.LogoX, tpl.LogoY)
			}
			ffArgs = append(ffArgs, "-loop", "1", "-i", logoPath)
			filterParts = append(
				filterParts,
				fmt.Sprintf("[1:v]scale=%d:-1[logo]", tpl.LogoWidth),
				fmt.Sprintf("[%s][logo]overlay=%s[%s]", currentLabel, overlayExpr, outputLabel),
			)
		}
	}
	ffArgs = append(ffArgs, "-filter_complex", strings.Join(filterParts, ";"), "-map", "["+outputLabel+"]")
	ffArgs = append(
		ffArgs,
		"-c:v", "mpeg2video",
		"-pix_fmt", "yuv420p",
		"-b:v", "1300k",
		"-maxrate", "1300k",
		"-bufsize", "2600k",
		"-r", "10",
		"-g", "20",
		"-muxdelay", "0",
		"-muxpreload", "0",
		"-f", "mpegts",
		"pipe:1",
	)
	cmd := exec.CommandContext(ctx, ffmpegBin, ffArgs...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		<-done
	}()

	type firstPacketResult struct {
		data []byte
		err  error
	}
	firstPacketCh := make(chan firstPacketResult, 1)
	go func() {
		buf := make([]byte, 1316)
		n, readErr := stdout.Read(buf)
		if n > 0 {
			firstPacketCh <- firstPacketResult{data: buf[:n], err: nil}
			return
		}
		firstPacketCh <- firstPacketResult{data: nil, err: readErr}
	}()
	var firstPacket []byte
	select {
	case got := <-firstPacketCh:
		if len(got.data) == 0 {
			_ = cmd.Process.Kill()
			waitErr := cmd.Wait()
			msg := strings.TrimSpace(stderr.String())
			if msg == "" && got.err != nil && !errors.Is(got.err, io.EOF) {
				msg = got.err.Error()
			}
			if msg == "" && waitErr != nil {
				msg = waitErr.Error()
			}
			if msg == "" {
				msg = "no TS packet produced"
			}
			return fmt.Errorf("info channel ffmpeg startup failed: %s", msg)
		}
		firstPacket = got.data
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		waitErr := cmd.Wait()
		msg := strings.TrimSpace(stderr.String())
		if msg == "" && waitErr != nil {
			msg = waitErr.Error()
		}
		if msg == "" {
			msg = "timeout waiting for first TS packet"
		}
		return fmt.Errorf("info channel ffmpeg startup timeout: %s", msg)
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return ctx.Err()
	}

	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(firstPacket); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	_, copyErr := io.Copy(w, stdout)
	waitErr := cmd.Wait()
	if copyErr != nil && !strings.Contains(strings.ToLower(copyErr.Error()), "broken pipe") {
		return copyErr
	}
	if waitErr != nil && ctx.Err() == nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return fmt.Errorf("info channel ffmpeg exited: %s", msg)
	}
	return nil
}

func parseHexRGB(raw string) (byte, byte, byte, bool) {
	s := strings.TrimSpace(strings.ToLower(raw))
	s = strings.TrimPrefix(s, "0x")
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return byte((v >> 16) & 0xff), byte((v >> 8) & 0xff), byte(v & 0xff), true
}

func writeSolidPPM(path string, width, height int, hexColor string) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("invalid ppm size")
	}
	r, g, b, ok := parseHexRGB(hexColor)
	if !ok {
		r, g, b = 0x07, 0x0b, 0x38
	}
	var out bytes.Buffer
	out.WriteString(fmt.Sprintf("P6\n%d %d\n255\n", width, height))
	pixel := []byte{r, g, b}
	total := width * height
	for i := 0; i < total; i++ {
		out.Write(pixel)
	}
	return os.WriteFile(path, out.Bytes(), 0o644)
}

func (s *Server) handleAdminToolsInfoChannelBootstrap(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	state, _ := s.loadInfoChannelState(r.Context())
	adminRole := "ADMIN"
	resellerRole := "RESELLER"
	subRole := "SUBRESELLER"
	admins, _ := s.repo.ListUsers(r.Context(), &adminRole, nil, 3000)
	resellers, _ := s.repo.ListUsers(r.Context(), &resellerRole, nil, 3000)
	subresellers, _ := s.repo.ListUsers(r.Context(), &subRole, nil, 3000)
	owners := make([]map[string]any, 0, len(admins)+len(resellers)+len(subresellers))
	for _, item := range append(append(admins, resellers...), subresellers...) {
		owners = append(owners, map[string]any{
			"id":       item.ID,
			"username": item.Username,
			"role":     strings.ToUpper(strings.TrimSpace(item.Role)),
			"status":   item.Status,
		})
	}
	ffmpegReady, ffmpegMessage := s.probeInfoChannelFFmpeg(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"owners":         owners,
		"templates":      state.Templates,
		"ffmpeg_ready":   ffmpegReady,
		"ffmpeg_message": ffmpegMessage,
	})
}

func (s *Server) handleAdminToolsInfoChannelTemplate(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Template infoChannelTemplate `json:"template"`
		Delete   bool                `json:"delete"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	template := normalizeInfoChannelTemplate(req.Template)
	if template.OwnerUserID <= 0 {
		http.Error(w, "owner_user_id is required", http.StatusBadRequest)
		return
	}
	state, err := s.loadInfoChannelState(r.Context())
	if err != nil {
		http.Error(w, "failed to load info channel state", http.StatusInternalServerError)
		return
	}
	next := make([]infoChannelTemplate, 0, len(state.Templates))
	updated := false
	for _, item := range state.Templates {
		if item.OwnerUserID != template.OwnerUserID {
			next = append(next, item)
			continue
		}
		if !req.Delete {
			next = append(next, template)
		}
		updated = true
	}
	if !updated && !req.Delete {
		next = append(next, template)
	}
	state.Templates = next
	if err := s.saveInfoChannelState(r.Context(), state); err != nil {
		http.Error(w, "failed to save info channel state", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"template":  template,
		"deleted":   req.Delete,
		"templates": state.Templates,
	})
}

func (s *Server) handleAdminToolsInfoChannelUploadLogo(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		http.Error(w, "invalid multipart payload", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("logo")
	if err != nil {
		http.Error(w, "logo file is required", http.StatusBadRequest)
		return
	}
	defer file.Close()

	const maxLogoBytes = 5 << 20
	data, readErr := io.ReadAll(io.LimitReader(file, maxLogoBytes+1))
	if readErr != nil {
		http.Error(w, "failed to read uploaded logo", http.StatusBadRequest)
		return
	}
	if len(data) == 0 {
		http.Error(w, "logo file is empty", http.StatusBadRequest)
		return
	}
	if len(data) > maxLogoBytes {
		http.Error(w, "logo file is too large (max 5MB)", http.StatusBadRequest)
		return
	}

	contentType := strings.ToLower(strings.TrimSpace(http.DetectContentType(data)))
	extByMime := map[string]string{
		"image/png":  ".png",
		"image/jpeg": ".jpg",
		"image/webp": ".webp",
		"image/gif":  ".gif",
	}
	ext := extByMime[contentType]
	if ext == "" {
		http.Error(w, "unsupported logo format (use png/jpg/webp/gif)", http.StatusBadRequest)
		return
	}
	if origExt := strings.ToLower(strings.TrimSpace(filepath.Ext(header.Filename))); origExt != "" {
		if extFromName := strings.ToLower(strings.TrimSpace(mime.TypeByExtension(origExt))); extFromName == contentType {
			ext = origExt
		}
	}

	if err := os.MkdirAll(infoChannelLogoDir, 0o755); err != nil {
		http.Error(w, "failed to prepare logo directory", http.StatusInternalServerError)
		return
	}
	ownerID, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue("owner_user_id")), 10, 64)
	fileName := fmt.Sprintf("logo-%d-%d%s", max(1, int(ownerID)), time.Now().Unix(), ext)
	containerPath := filepath.ToSlash(filepath.Join(infoChannelLogoDir, fileName))
	if err := os.WriteFile(containerPath, data, 0o644); err != nil {
		http.Error(w, "failed to save logo file", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"logo_path":      containerPath,
		"size_bytes":     len(data),
		"detected_mime":  contentType,
		"original_name":  header.Filename,
		"recommended_ui": containerPath,
	})
}

func (s *Server) handleAdminToolsInfoChannelUploadBackground(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		http.Error(w, "invalid multipart payload", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("background")
	if err != nil {
		http.Error(w, "background file is required", http.StatusBadRequest)
		return
	}
	defer file.Close()

	const maxBytes = 10 << 20
	data, readErr := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if readErr != nil {
		http.Error(w, "failed to read uploaded background", http.StatusBadRequest)
		return
	}
	if len(data) == 0 {
		http.Error(w, "background file is empty", http.StatusBadRequest)
		return
	}
	if len(data) > maxBytes {
		http.Error(w, "background file is too large (max 10MB)", http.StatusBadRequest)
		return
	}

	contentType := strings.ToLower(strings.TrimSpace(http.DetectContentType(data)))
	extByMime := map[string]string{
		"image/png":  ".png",
		"image/jpeg": ".jpg",
		"image/webp": ".webp",
		"image/gif":  ".gif",
	}
	ext := extByMime[contentType]
	if ext == "" {
		http.Error(w, "unsupported background format (use png/jpg/webp/gif)", http.StatusBadRequest)
		return
	}
	if origExt := strings.ToLower(strings.TrimSpace(filepath.Ext(header.Filename))); origExt != "" {
		if extFromName := strings.ToLower(strings.TrimSpace(mime.TypeByExtension(origExt))); extFromName == contentType {
			ext = origExt
		}
	}

	if err := os.MkdirAll(infoChannelBackgroundDir, 0o755); err != nil {
		http.Error(w, "failed to prepare background directory", http.StatusInternalServerError)
		return
	}
	ownerID, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue("owner_user_id")), 10, 64)
	fileName := fmt.Sprintf("background-%d-%d%s", max(1, int(ownerID)), time.Now().Unix(), ext)
	containerPath := filepath.ToSlash(filepath.Join(infoChannelBackgroundDir, fileName))
	if err := os.WriteFile(containerPath, data, 0o644); err != nil {
		http.Error(w, "failed to save background file", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":                "ok",
		"background_image_path": containerPath,
		"size_bytes":            len(data),
		"detected_mime":         contentType,
		"original_name":         header.Filename,
		"recommended_ui":        containerPath,
	})
}
