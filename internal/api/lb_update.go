package api

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/buildinfo"
	"kalyx/internal/storage"
)

const (
	lbUpdateMaxRounds          = 5
	lbUpdateRoundPause         = 25 * time.Second
	lbHeartbeatStaleForRecover = 90 * time.Second
	lbSSHProbeTimeout          = 20 * time.Second
	lbSSHRecoverTimeout        = 75 * time.Second
	lbUpdateStartTimeout       = 25 * time.Second
	lbUpdatePollTimeout        = 15 * time.Second
	lbUpdatePollEvery          = 8 * time.Second
	lbUpdateWaitMax            = 12 * time.Minute
)

func lbUpdateStartAccepted(out string) bool {
	return strings.Contains(out, "UPDATE_STARTED=1") || strings.Contains(out, "UPDATE_ALREADY_RUNNING=1")
}

func parseLBUpdateStatus(out string) string {
	text := strings.ReplaceAll(out, "\r\n", "\n")
	head := text
	if i := strings.Index(text, "\n---"); i >= 0 {
		head = text[:i]
	}
	for _, line := range strings.Split(head, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "STATUS=") {
			return strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(line, "STATUS=")))
		}
	}
	return ""
}

func isTransientSSHError(err error) bool {
	if err == nil {
		return false
	}
	raw := strings.ToLower(strings.TrimSpace(err.Error()))
	if raw == "" {
		return false
	}
	needles := []string{
		"connection reset",
		"connection closed",
		"connection refused",
		"connection timed out",
		"connect timeout",
		"timed out",
		"timeout",
		"i/o timeout",
		"broken pipe",
		"no route to host",
		"temporarily unavailable",
		"kex_exchange_identification",
		"ssh_exchange_identification",
		"banner exchange",
		"maxstartups",
		"context deadline exceeded",
		"signal: killed",
		"wait: no child processes",
		"exit status 255",
	}
	for _, n := range needles {
		if strings.Contains(raw, n) {
			return true
		}
	}
	return false
}

func parseLBHeartbeatAt(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05Z"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func lbHeartbeatStale(node storage.LBNode, maxAge time.Duration) bool {
	t, ok := parseLBHeartbeatAt(node.LastHeartbeatAt)
	if !ok {
		return true
	}
	return time.Since(t) > maxAge
}

func lbNodeAcceptsHostCompose(node storage.LBNode) bool {
	if node.ID <= 0 {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(node.Status), "ONLINE") {
		return false
	}
	return !lbHeartbeatStale(node, 3*time.Minute)
}

func (s *Server) lbSSHCmdArgs(port int, jumpHost string, jumpPort int) []string {
	if port <= 0 {
		port = 22
	}
	args := []string{
		"-i", s.provisionSSHKey,
		"-o", "StrictHostKeyChecking=no",
		"-o", "BatchMode=yes",
		"-o", "PreferredAuthentications=publickey",
		"-o", "PasswordAuthentication=no",
		"-o", "IdentitiesOnly=yes",
		"-o", "ConnectionAttempts=1",
		"-o", "ConnectTimeout=10",
		"-o", "ServerAliveInterval=5",
		"-o", "ServerAliveCountMax=12",
	}
	if jumpHost != "" {
		jp := jumpPort
		if jp <= 0 {
			jp = 22
		}
		proxy := fmt.Sprintf(
			"ssh -i %s -o StrictHostKeyChecking=no -o BatchMode=yes -o IdentitiesOnly=yes -o ConnectTimeout=10 -W %%h:%%p -p %d root@%s",
			s.provisionSSHKey, jp, jumpHost,
		)
		args = append(args, "-o", "ProxyCommand="+proxy)
	}
	args = append(args, "-p", strconv.Itoa(port))
	return args
}

func (s *Server) runLBSSHOpts(ctx context.Context, lbID int64, remoteCmd string, timeout time.Duration, jumpID int64) (string, error) {
	node, err := s.repo.GetLBNodeByID(ctx, lbID)
	if err != nil {
		return "", fmt.Errorf("failed to find lb node")
	}
	host, sshPort, err := s.lbSSHTarget(node)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(s.provisionSSHKey); err != nil {
		return "", fmt.Errorf("missing provisioning ssh key on main")
	}
	jumpHost := ""
	jumpPort := 0
	if jumpID > 0 && jumpID != lbID {
		jumpNode, jumpErr := s.repo.GetLBNodeByID(ctx, jumpID)
		if jumpErr != nil {
			return "", fmt.Errorf("failed to resolve jump lb: %w", jumpErr)
		}
		jumpHost, jumpPort, jumpErr = s.lbSSHTarget(jumpNode)
		if jumpErr != nil {
			return "", jumpErr
		}
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := append(s.lbSSHCmdArgs(sshPort, jumpHost, jumpPort), "root@"+host, remoteCmd)
	cmd := exec.CommandContext(cctx, "ssh", args...)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg == "" {
			msg = err.Error()
		}
		if jumpHost != "" {
			return msg, fmt.Errorf("via %s: %s", jumpHost, msg)
		}
		return msg, fmt.Errorf("%s", msg)
	}
	return msg, nil
}

func (s *Server) listLBJumpCandidates(ctx context.Context, excludeID int64) []storage.LBNode {
	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		return nil
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	var out []storage.LBNode
	for _, n := range nodes {
		if n.ID <= 0 || n.ID == excludeID {
			continue
		}
		if lbHeartbeatStale(n, 3*time.Minute) {
			continue
		}
		out = append(out, n)
	}
	return out
}

func (s *Server) runLBSSHResilient(ctx context.Context, lbID int64, remoteCmd string, timeout time.Duration, logFn func(string)) (string, error) {
	var lastOut string
	var lastErr error
	for attempt := 1; attempt <= 4; attempt++ {
		out, err := s.runLBSSHOpts(ctx, lbID, remoteCmd, timeout, 0)
		lastOut = out
		if err == nil {
			return out, nil
		}
		lastErr = err
		if !isTransientSSHError(err) {
			break
		}
		if logFn != nil {
			logFn(fmt.Sprintf("SSH attempt %d failed (will retry): %s", attempt, err.Error()))
		}
		select {
		case <-ctx.Done():
			return lastOut, ctx.Err()
		case <-time.After(time.Duration(attempt) * 2 * time.Second):
		}
	}
	jumps := s.listLBJumpCandidates(ctx, lbID)
	for i, jump := range jumps {
		if i >= 2 {
			break
		}
		if logFn != nil {
			logFn(fmt.Sprintf("Retrying SSH via jump host %s (lb:%d)", strings.TrimSpace(jump.Name), jump.ID))
		}
		out, err := s.runLBSSHOpts(ctx, lbID, remoteCmd, timeout, jump.ID)
		lastOut = out
		if err == nil {
			if logFn != nil {
				logFn("SSH via jump host succeeded")
			}
			return out, nil
		}
		lastErr = err
		if logFn != nil {
			logFn("Jump SSH failed: " + err.Error())
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("ssh failed")
	}
	return lastOut, lastErr
}

const lbRecoverStackShell = "bash -lc 'cd /root/kalyx 2>/dev/null || cd \"$HOME/kalyx\" 2>/dev/null || true; " +
	"docker start kalyx-lb-redis kalyx-lb-placeholder kalyx-lb-nginx kalyx-lb-agent kalyx-stream-monitor >/dev/null 2>&1 || true; " +
	"if [ -f docker-compose.lb.yml ]; then docker compose -f docker-compose.lb.yml up -d --no-build --no-recreate redis kalyx-lb-agent kalyx-stream-monitor ffmpeg-placeholder nginx >/dev/null 2>&1 || true; fi; " +
	"echo RECOVER_DONE'"

func (s *Server) recoverDeadLBAgent(ctx context.Context, lbID int64, logFn func(string)) error {
	if logFn != nil {
		logFn("Trying to bring LB agent back online via SSH (docker start, no rebuild)")
	}
	out, err := s.runLBSSHResilient(ctx, lbID, lbRecoverStackShell, lbSSHRecoverTimeout, logFn)
	if err != nil {
		if logFn != nil {
			logFn("Recover agent failed: " + err.Error())
		}
		return err
	}
	if logFn != nil && strings.TrimSpace(out) != "" {
		logFn(strings.TrimSpace(out))
	}
	return nil
}

func (s *Server) probeLBSSH(ctx context.Context, lbID int64, logFn func(string)) error {
	_, err := s.runLBSSHResilient(ctx, lbID, "bash -lc 'echo SSH_PROBE_OK'", lbSSHProbeTimeout, logFn)
	if err != nil {
		return fmt.Errorf("ssh probe failed: %w", err)
	}
	return nil
}

func (s *Server) syncLBSourceBundleVia(ctx context.Context, lbID int64, jumpID int64, bundlePath string, wantFFMPEG int64) error {
	node, err := s.repo.GetLBNodeByID(ctx, lbID)
	if err != nil {
		return fmt.Errorf("failed to find lb node")
	}
	host, sshPort, err := s.lbSSHTarget(node)
	if err != nil {
		return err
	}
	jumpHost := ""
	jumpPort := 0
	if jumpID > 0 && jumpID != lbID {
		jumpNode, jumpErr := s.repo.GetLBNodeByID(ctx, jumpID)
		if jumpErr != nil {
			return fmt.Errorf("failed to resolve jump lb: %w", jumpErr)
		}
		jumpHost, jumpPort, jumpErr = s.lbSSHTarget(jumpNode)
		if jumpErr != nil {
			return jumpErr
		}
	}
	sshTarget := "root@" + host
	baseArgs := s.lbSSHCmdArgs(sshPort, jumpHost, jumpPort)

	scpArgs := append([]string{"-O"}, baseArgs...)
	// scp uses -P; strip the ssh -p we appended at the end of baseArgs.
	if len(scpArgs) >= 2 && scpArgs[len(scpArgs)-2] == "-p" {
		port := scpArgs[len(scpArgs)-1]
		scpArgs = scpArgs[:len(scpArgs)-2]
		scpArgs = append(scpArgs, "-P", port)
	}
	scpArgs = append(scpArgs, bundlePath, sshTarget+":/root/kalyx-bundle.tar.gz")
	scpCmd := exec.CommandContext(ctx, "scp", scpArgs...)
	if out, err := scpCmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		} else if !strings.Contains(strings.ToLower(msg), strings.ToLower(err.Error())) {
			msg = msg + " | " + err.Error()
		}
		if jumpHost != "" {
			return fmt.Errorf("upload source bundle failed host=%s via %s: %s", host, jumpHost, msg)
		}
		return fmt.Errorf("upload source bundle failed host=%s port=%d: %s", host, sshPort, msg)
	}

	extractArgs := append(append([]string{}, baseArgs...), sshTarget,
		"bash -lc 'mkdir -p /root/kalyx && tar -xzf /root/kalyx-bundle.tar.gz -C /root/kalyx && rm -f /root/kalyx-bundle.tar.gz && touch /root/kalyx/.kalyx_src_ok'")
	extractCmd := exec.CommandContext(ctx, "ssh", extractArgs...)
	if out, err := extractCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("extract source bundle failed: %s", strings.TrimSpace(string(out)))
	}
	if wantFFMPEG > 0 {
		verifyArgs := append(append([]string{}, baseArgs...), sshTarget,
			fmt.Sprintf("bash -lc 'got=$(stat -c %%s /root/kalyx/bin/ffmpeg 2>/dev/null || echo 0); echo FFMPEG_SIZE=$got; test \"$got\" = \"%d\"'", wantFFMPEG))
		verifyCmd := exec.CommandContext(ctx, "ssh", verifyArgs...)
		out, err := verifyCmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("ffmpeg binary missing after bundle extract (want %d bytes): %s", wantFFMPEG, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func (s *Server) syncLBSourceBundleResilient(ctx context.Context, lbID int64, logFn func(string)) error {
	if _, err := os.Stat(s.provisionSSHKey); err != nil {
		return fmt.Errorf("missing provisioning ssh key on main")
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	tmpBundle, err := os.CreateTemp("", "kalyx-lb-sync-*.tar.gz")
	if err != nil {
		return fmt.Errorf("create temp bundle: %w", err)
	}
	bundlePath := tmpBundle.Name()
	_ = tmpBundle.Close()
	defer os.Remove(bundlePath)

	if ver := buildinfo.CodeVersion(); ver != "" {
		buildinfo.PersistVersionFile("/app/VERSION", ver)
	}
	tarCmd := exec.CommandContext(cctx, "tar", kalyxSourceBundleTarArgs(bundlePath)...)
	if out, err := tarCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("create source bundle failed: %s", strings.TrimSpace(string(out)))
	}
	wantFFMPEG := int64(0)
	if info, statErr := os.Stat("/app/bin/ffmpeg"); statErr == nil {
		wantFFMPEG = info.Size()
	}

	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		err := s.syncLBSourceBundleVia(cctx, lbID, 0, bundlePath, wantFFMPEG)
		if err == nil {
			return nil
		}
		lastErr = err
		if !isTransientSSHError(err) && !strings.Contains(strings.ToLower(err.Error()), "upload source bundle failed") {
			break
		}
		if logFn != nil {
			logFn(fmt.Sprintf("Bundle upload attempt %d failed (will retry): %s", attempt, err.Error()))
		}
		select {
		case <-cctx.Done():
			return lastErr
		case <-time.After(time.Duration(attempt) * 3 * time.Second):
		}
	}
	jumps := s.listLBJumpCandidates(cctx, lbID)
	for i, jump := range jumps {
		if i >= 2 {
			break
		}
		if logFn != nil {
			logFn(fmt.Sprintf("Retrying bundle upload via jump host %s", strings.TrimSpace(jump.Name)))
		}
		if err := s.syncLBSourceBundleVia(cctx, lbID, jump.ID, bundlePath, wantFFMPEG); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("upload source bundle failed")
	}
	return lastErr
}

func (s *Server) currentFFmpegBulkJob() (ProvisionJob, bool) {
	s.ffmpegUpdateMu.Lock()
	defer s.ffmpegUpdateMu.Unlock()
	id := strings.TrimSpace(s.ffmpegBulkJobID)
	if id == "" {
		return ProvisionJob{}, false
	}
	j, ok := s.ffmpegUpdateJobs[id]
	if !ok {
		return ProvisionJob{}, false
	}
	clone := *j
	clone.Logs = append([]string{}, j.Logs...)
	return clone, true
}

func (s *Server) setFFmpegBulkJobID(id string) {
	s.ffmpegUpdateMu.Lock()
	s.ffmpegBulkJobID = strings.TrimSpace(id)
	s.ffmpegUpdateMu.Unlock()
}

func (s *Server) updateOneLB(ctx context.Context, jobID string, lbID int64) (retErr error) {
	logFn := func(line string) {
		s.appendFFmpegUpdateLog(jobID, line)
	}
	node, err := s.repo.GetLBNodeByID(ctx, lbID)
	if err != nil {
		return fmt.Errorf("failed to resolve lb node: %w", err)
	}
	label := strings.TrimSpace(node.Name)
	if label == "" {
		label = fmt.Sprintf("lb:%d", lbID)
	}
	defer func() {
		if retErr != nil && !strings.Contains(retErr.Error(), "rc=255") {
			_ = s.recoverDeadLBAgent(context.Background(), lbID, logFn)
		}
	}()

	if lbHeartbeatStale(node, lbHeartbeatStaleForRecover) {
		logFn(fmt.Sprintf("%s looks offline (stale heartbeat). Trying to start agent before update.", label))
		_ = s.recoverDeadLBAgent(ctx, lbID, logFn)
	}

	logFn("Probing SSH before source sync")
	if err := s.probeLBSSH(ctx, lbID, logFn); err != nil {
		return err
	}

	logFn("Keeping LB agent online during source sync and image build")

	bundleSyncUsed := false
	bundleSyncErr := s.syncLBSourceBundleResilient(ctx, lbID, logFn)
	if bundleSyncErr == nil {
		bundleSyncUsed = true
		logFn("LB source bundle sync completed")
	} else {
		logFn("WARNING: LB source bundle sync failed: " + bundleSyncErr.Error())
		logFn("Continuing only if the LB already has a git checkout of the repo")
	}

	mainHeartbeatTargets := s.computeLBMainHeartbeatTargets(ctx)
	mainHeartbeatURL := ""
	if len(mainHeartbeatTargets) > 0 {
		mainHeartbeatURL = strings.TrimSpace(mainHeartbeatTargets[0])
	}
	mainHeartbeatURLs := strings.Join(mainHeartbeatTargets, ",")
	repoURL := sanitizeForShellSingleQuoted(s.detectMainRepoOriginURL())
	mainHeartbeatURL = strings.ReplaceAll(strings.TrimSpace(mainHeartbeatURL), "'", "")
	mainHeartbeatURLs = strings.ReplaceAll(strings.TrimSpace(mainHeartbeatURLs), "'", "")
	internalAPIToken := strings.ReplaceAll(strings.TrimSpace(s.cfg.InternalAPIToken), "'", "")
	jwtSignKey := strings.ReplaceAll(strings.TrimSpace(s.cfg.JWTSignKey), "'", "")
	lbNodeName := strings.ReplaceAll(strings.TrimSpace(node.Name), "'", "")
	lbPublicIP := strings.ReplaceAll(strings.TrimSpace(node.PublicIP), "'", "")
	lbIDValue := strconv.FormatInt(lbID, 10)
	tlsDomain, useLetsEncrypt, err := s.selectLBTLSDomain(ctx, lbID)
	if err != nil {
		return fmt.Errorf("failed to resolve lb tls domain: %w", err)
	}
	lbDNSAliases := strings.ReplaceAll(strings.TrimSpace(s.buildLBDNSAliasesCSV(ctx, lbID, tlsDomain)), "'", "")
	tlsMode := "selfsigned"
	if useLetsEncrypt {
		tlsMode = "letsencrypt"
	}
	tlsEmail := "admin@" + tlsDomain
	tlsDomain = strings.ReplaceAll(strings.TrimSpace(tlsDomain), "'", "")
	tlsMode = strings.ReplaceAll(strings.TrimSpace(tlsMode), "'", "")
	tlsEmail = strings.ReplaceAll(strings.TrimSpace(tlsEmail), "'", "")
	remoteCmd := "bash -lc 'set -e; " +
		"repo_url='" + repoURL + "'; " +
		"repo_dir=\"$HOME/kalyx\"; " +
		"if [ ! -d \"$repo_dir\" ]; then repo_dir=/root/kalyx; fi; " +
		"mkdir -p \"$(dirname \"$repo_dir\")\"; " +
		"mkdir -p \"$repo_dir\"; " +
		"if [ -d \"$repo_dir/.git\" ]; then " +
		"echo INFO_GIT_REPO=1; " +
		"else " +
		"echo INFO_NO_GIT_REPO=1; " +
		"src_ok=0; if [ -f \"$repo_dir/.kalyx_src_ok\" ]; then src_ok=1; fi; " +
		"if [ \"$src_ok\" != 1 ] && [ -f /root/kalyx-bundle.tar.gz ]; then " +
		"if tar -tzf /root/kalyx-bundle.tar.gz >/dev/null 2>&1; then tar -xzf /root/kalyx-bundle.tar.gz -C \"$repo_dir\" && src_ok=1 && touch \"$repo_dir/.kalyx_src_ok\"; else echo ERROR_BUNDLE_TRUNCATED=1; fi; " +
		"rm -f /root/kalyx-bundle.tar.gz; fi; " +
		"if [ \"$src_ok\" != 1 ]; then export SKIP_LB_IMAGE_BUILD=1; echo SKIP_REBUILD_OLD_TREE=1; fi; " +
		"if [ ! -f \"$repo_dir/scripts/reconcile.sh\" ]; then " +
		"echo ERROR_SOURCE_BUNDLE_REQUIRED=1; " +
		"if ! command -v git >/dev/null 2>&1; then apt-get update >/dev/null 2>&1 || true; DEBIAN_FRONTEND=noninteractive apt-get install -y git >/dev/null 2>&1 || true; fi; " +
		"tmp_repo=\"${repo_dir}.clone.$$\"; rm -rf \"$tmp_repo\"; " +
		"if git clone --depth 1 --branch main \"$repo_url\" \"$tmp_repo\" >/dev/null 2>&1; then rm -rf \"$repo_dir\"; mv \"$tmp_repo\" \"$repo_dir\"; else rm -rf \"$tmp_repo\"; echo ERROR_GIT_CLONE_FAILED=1; exit 1; fi; " +
		"fi; " +
		"fi; " +
		"cd \"$repo_dir\"; " +
		"if [ ! -f scripts/reconcile.sh ]; then echo ERROR_MISSING_RECONCILE_SCRIPT=1; exit 1; fi; " +
		"if [ ! -f scripts/lb-update-background.sh ]; then echo ERROR_MISSING_BACKGROUND_UPDATE=1; exit 1; fi; " +
		"tls_domain='" + tlsDomain + "'; tls_mode='" + tlsMode + "'; tls_email='" + tlsEmail + "'; " +
		"upsert(){ k=\"$1\"; v=\"$2\"; f=.env; if [ -f \"$f\" ] && grep -qE \"^${k}=\" \"$f\"; then sed -i \"s|^${k}=.*|${k}=${v}|\" \"$f\"; else echo \"${k}=${v}\" >> \"$f\"; fi; }; " +
		"upsert APP_ENV production; " +
		"upsert MAIN_HEARTBEAT_URL \"" + mainHeartbeatURL + "\"; " +
		"upsert MAIN_HEARTBEAT_URLS \"" + mainHeartbeatURLs + "\"; " +
		"upsert INTERNAL_API_TOKEN \"" + internalAPIToken + "\"; " +
		"upsert JWT_SIGN_KEY \"" + jwtSignKey + "\"; " +
		"upsert KALYX_VERSION \"" + strings.ReplaceAll(buildinfo.CodeVersion(), "'", "") + "\"; " +
		"upsert LB_ID \"" + lbIDValue + "\"; " +
		"upsert LB_NODE_NAME \"" + lbNodeName + "\"; " +
		"upsert LB_PUBLIC_IP \"" + lbPublicIP + "\"; " +
		"upsert LB_DNS_ALIASES \"" + lbDNSAliases + "\"; " +
		"upsert ENABLE_SSL true; upsert PUBLIC_DOMAIN \"$tls_domain\"; " +
		"chmod +x scripts/*.sh; bash scripts/lb-update-background.sh'"
	logFn("Starting LB reconcile in background (keeps running if SSH drops)")
	startOut, startErr := s.runLBSSHResilient(ctx, lbID, remoteCmd, lbUpdateStartTimeout, logFn)
	startCombined := strings.TrimSpace(startOut)
	if startCombined == "" && startErr != nil {
		startCombined = strings.TrimSpace(startErr.Error())
	}
	if strings.TrimSpace(startCombined) != "" {
		for _, line := range strings.Split(startCombined, "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				logFn(line)
			}
		}
	}
	if !lbUpdateStartAccepted(startCombined) {
		if startErr == nil {
			startErr = fmt.Errorf("lb update did not start in background")
		}
		_ = s.repo.MergeLBNodeMetadataByID(ctx, lbID, map[string]any{
			"last_error": strings.TrimSpace(startErr.Error()),
		})
		logFn("ERROR: " + startErr.Error())
		return fmt.Errorf("lb update via ssh failed: %w", startErr)
	}
	logFn("Background reconcile is running on the LB. Polling status; jump hosts will not start a second build.")
	pollOut, err := s.waitLBBackgroundUpdate(ctx, lbID, logFn)
	out := strings.TrimSpace(startCombined + "\n" + pollOut)
	if err != nil {
		_ = s.repo.MergeLBNodeMetadataByID(ctx, lbID, map[string]any{
			"last_error": strings.TrimSpace(err.Error()),
		})
		logFn("ERROR: " + err.Error())
		return fmt.Errorf("lb update via ssh failed: %w", err)
	}
	noGitRepo := strings.Contains(out, "INFO_NO_GIT_REPO=1")
	headFromBundle := strings.Contains(out, "LB_HEAD=source_bundle")
	if !bundleSyncUsed && (noGitRepo || headFromBundle) {
		msg := "source bundle failed and LB has no git repo; docker rebuild used old files (cached). Update did not apply new code."
		if bundleSyncErr != nil {
			msg += " bundle error: " + bundleSyncErr.Error()
		}
		_ = s.repo.MergeLBNodeMetadataByID(ctx, lbID, map[string]any{
			"last_error": msg,
		})
		logFn("ERROR: " + msg)
		return fmt.Errorf("%s", msg)
	}
	versionPatch := map[string]any{"last_error": ""}
	if ver := strings.TrimSpace(buildinfo.CodeVersion()); ver != "" {
		versionPatch["code_version"] = ver
	}
	_ = s.repo.MergeLBNodeMetadataByID(ctx, lbID, versionPatch)
	if bundleSyncUsed {
		logFn("Source bundle sync: used")
	} else {
		logFn("Source bundle sync: skipped; git checkout used")
	}
	logFn("LB updated and reconciled successfully")
	return nil
}

func (s *Server) waitLBBackgroundUpdate(ctx context.Context, lbID int64, logFn func(string)) (string, error) {
	deadline := time.Now().Add(lbUpdateWaitMax)
	lastTail := ""
	misses := 0
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("timed out waiting for background LB reconcile")
		}
		out, err := s.runLBSSHResilient(ctx, lbID, pollDetachedLBReconcileCommand(), lbUpdatePollTimeout, nil)
		if err != nil {
			misses++
			if logFn != nil && (misses == 1 || misses%6 == 0) {
				logFn("SSH poll missed (build still runs on the LB)")
			}
			if misses >= 40 {
				return out, fmt.Errorf("lost SSH while waiting for background LB reconcile")
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(lbUpdatePollEvery):
			}
			continue
		}
		misses = 0
		status, rc, tail := parseDetachedReconcilePoll(out)
		if logFn != nil && tail != "" && tail != lastTail {
			lastTail = tail
			logFn("Background update status=" + status)
			for _, line := range strings.Split(tail, "\n") {
				if keepProvisionReconcileLogLine(line) {
					logFn(line)
				}
			}
		}
		if status == "done" {
			if rc == 0 {
				if logFn != nil {
					logFn("Background reconcile finished: UPDATE_OK")
				}
				return out, nil
			}
			if logFn != nil {
				logFn(fmt.Sprintf("Background reconcile finished with rc=%d", rc))
				for _, line := range strings.Split(tail, "\n") {
					line = strings.TrimSpace(line)
					if line != "" {
						logFn(line)
					}
				}
			}
			return out, fmt.Errorf("background LB reconcile failed rc=%d", rc)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(lbUpdatePollEvery):
		}
	}
}

func (s *Server) runBulkLBUpdateJob(jobID string) {
	defer func() {
		if r := recover(); r != nil {
			s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("panic: %v", r))
		}
	}()
	ctx := context.Background()
	s.appendFFmpegUpdateLog(jobID, "Bulk LB update started on MAIN (continues if the UI is closed)")
	nodes, err := s.repo.ListLBNodes(ctx)
	if err != nil {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("failed to list lb nodes: %w", err))
		return
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	type pendingLB struct {
		ID   int64
		Name string
	}
	var pending []pendingLB
	for _, n := range nodes {
		if n.ID <= 0 {
			continue
		}
		name := strings.TrimSpace(n.Name)
		if name == "" {
			name = fmt.Sprintf("lb:%d", n.ID)
		}
		pending = append(pending, pendingLB{ID: n.ID, Name: name})
	}
	if len(pending) == 0 {
		s.appendFFmpegUpdateLog(jobID, "No LB servers found")
		s.finalizeFFmpegUpdateJob(jobID, nil)
		return
	}
	s.appendFFmpegUpdateLog(jobID, fmt.Sprintf("Queue: %d LB(s). Failed nodes are skipped and retried at the end.", len(pending)))

	type result struct {
		ID    int64
		Name  string
		OK    bool
		Error string
	}
	var done []result

	for round := 1; round <= lbUpdateMaxRounds && len(pending) > 0; round++ {
		s.appendFFmpegUpdateLog(jobID, fmt.Sprintf("===== Round %d/%d: %d remaining =====", round, lbUpdateMaxRounds, len(pending)))
		var failed []pendingLB
		for i, item := range pending {
			s.appendFFmpegUpdateLog(jobID, fmt.Sprintf("=== [%d/%d] Updating %s (lb:%d) ===", i+1, len(pending), item.Name, item.ID))
			err := s.updateOneLB(ctx, jobID, item.ID)
			if err != nil {
				s.appendFFmpegUpdateLog(jobID, fmt.Sprintf("FAIL %s — skip and retry later: %s", item.Name, err.Error()))
				failed = append(failed, item)
				continue
			}
			s.appendFFmpegUpdateLog(jobID, "OK  "+item.Name)
			done = append(done, result{ID: item.ID, Name: item.Name, OK: true})
		}
		if len(failed) == 0 {
			pending = nil
			break
		}
		pending = failed
		if round < lbUpdateMaxRounds {
			s.appendFFmpegUpdateLog(jobID, fmt.Sprintf("%d LB(s) still failing. Waiting %s then retrying them.", len(pending), lbUpdateRoundPause))
			time.Sleep(lbUpdateRoundPause)
		}
	}

	failCount := 0
	s.appendFFmpegUpdateLog(jobID, "========== BULK UPDATE SUMMARY ==========")
	for _, r := range done {
		s.appendFFmpegUpdateLog(jobID, fmt.Sprintf("OK  %s (lb:%d)", r.Name, r.ID))
	}
	for _, item := range pending {
		failCount++
		s.appendFFmpegUpdateLog(jobID, fmt.Sprintf("FAIL  %s (lb:%d)", item.Name, item.ID))
	}
	s.appendFFmpegUpdateLog(jobID, fmt.Sprintf("TOTAL: %d | OK: %d | FAIL: %d", len(done)+len(pending), len(done), failCount))
	if failCount > 0 {
		s.finalizeFFmpegUpdateJob(jobID, fmt.Errorf("%d LB(s) still failed after %d rounds", failCount, lbUpdateMaxRounds))
		return
	}
	s.appendFFmpegUpdateLog(jobID, "All LBs updated successfully.")
	s.finalizeFFmpegUpdateJob(jobID, nil)
}
