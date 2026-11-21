package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kalyx/internal/config"
	"kalyx/internal/security"
	"kalyx/internal/storage"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
	goredis "github.com/redis/go-redis/v9"
)

const sessionLimitPassword = "local-session-password"

func TestPanelSessionLimits(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	const port uint32 = 55443
	database := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().
		Username("kalyx").
		Password("kalyx").
		Database("kalyxtest").
		Port(port).
		RuntimePath(filepath.Join(dir, "runtime")).
		DataPath(filepath.Join(dir, "data")))
	if err := database.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Stop() })

	db, err := storage.OpenPostgres(ctx, fmt.Sprintf("postgres://kalyx:kalyx@127.0.0.1:%d/kalyxtest?sslmode=disable", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := storage.RunMigrations(ctx, db, filepath.Join("..", "..", "db", "migrations")); err != nil {
		t.Fatal(err)
	}
	repo := storage.NewRepository(db)
	adminID := insertPanelUser(t, db, "limit-admin", "ADMIN")
	clientID := insertPanelUser(t, db, "limit-client", "CLIENT")
	resellerID := insertPanelUser(t, db, "limit-reseller", "RESELLER")
	subID := insertPanelUser(t, db, "limit-sub", "SUBRESELLER")
	otherID := insertPanelUser(t, db, "limit-other", "RESELLER")
	if err := repo.SetManagedUserPassword(ctx, resellerID, sessionLimitPassword, "local-test-key"); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetManagedUserPassword(ctx, subID, sessionLimitPassword, "local-test-key"); err != nil {
		t.Fatal(err)
	}

	rdb := startIntegrationRedis(t)
	if err := rdb.Set(ctx, "lease:9:abc", "stream", time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	if err := rdb.Set(ctx, "sm:session:9:abc", "stream", time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		cfg:           config.Config{EncKey: "local-test-key", UIPort: "8443"},
		repo:          repo,
		panelSessions: newRedisPanelSessions(rdb),
		gatewayRedis:  rdb,
		geoIPCache:    map[string]geoIPLookupInfo{},
	}
	if strings.HasPrefix(panelCurrentKey(resellerID), panelSessionKeyPrefix) {
		t.Fatal("current pointer is inside the session prefix")
	}

	t.Run("admin keeps two sessions", func(t *testing.T) {
		first, firstCSRF, err := s.issuePanelSession(ctx, RequestUser{ID: adminID, Role: RoleAdmin}, 1)
		if err != nil {
			t.Fatal(err)
		}
		second, _, err := s.issuePanelSession(ctx, RequestUser{ID: adminID, Role: RoleAdmin}, 1)
		if err != nil {
			t.Fatal(err)
		}
		if panelStatus(s, first) != http.StatusOK || panelStatus(s, second) != http.StatusOK {
			t.Fatal("admin sessions were not both accepted")
		}
		if logoutPanel(s, first, firstCSRF) != http.StatusOK || panelStatus(s, first) != http.StatusUnauthorized || panelStatus(s, second) != http.StatusOK {
			t.Fatal("admin logout affected the other session")
		}
		if _, err := rdb.Get(ctx, panelCurrentKey(adminID)).Result(); !errors.Is(err, goredis.Nil) {
			t.Fatal("admin received a current pointer")
		}
		if len(userSessions(t, rdb, adminID)) != 1 {
			t.Fatalf("admin sessions=%d", len(userSessions(t, rdb, adminID)))
		}
	})

	t.Run("client sessions stay unlimited", func(t *testing.T) {
		first, csrf, err := s.issuePanelSession(ctx, RequestUser{ID: clientID, Role: RoleClient}, 1)
		if err != nil {
			t.Fatal(err)
		}
		second, _, err := s.issuePanelSession(ctx, RequestUser{ID: clientID, Role: RoleClient}, 1)
		if err != nil {
			t.Fatal(err)
		}
		if panelStatus(s, first) != http.StatusOK || panelStatus(s, second) != http.StatusOK {
			t.Fatal("client sessions were limited")
		}
		if _, err := rdb.Get(ctx, panelCurrentKey(clientID)).Result(); !errors.Is(err, goredis.Nil) {
			t.Fatal("client received a current pointer")
		}
		if logoutPanel(s, first, csrf) != http.StatusOK || panelStatus(s, second) != http.StatusOK {
			t.Fatal("client logout affected the other session")
		}
	})

	t.Run("reseller and subreseller keep the latest login", func(t *testing.T) {
		for _, username := range []string{"limit-reseller", "limit-sub"} {
			first, _, code, status := panelLogin(t, s, username, sessionLimitPassword)
			if code != http.StatusOK || status != "session" || first == "" {
				t.Fatalf("%s first login status=%d kind=%s", username, code, status)
			}
			second, _, code, status := panelLogin(t, s, username, sessionLimitPassword)
			if code != http.StatusOK || status != "session" || second == "" {
				t.Fatalf("%s second login status=%d kind=%s", username, code, status)
			}
			if panelStatus(s, first) != http.StatusUnauthorized || panelStatus(s, second) != http.StatusOK {
				t.Fatalf("%s did not keep only the latest session", username)
			}
			userID := resellerID
			if username == "limit-sub" {
				userID = subID
			}
			requireCurrent(t, rdb, userID, second)
		}
	})

	t.Run("simultaneous logins leave one session", func(t *testing.T) {
		for _, username := range []string{"limit-reseller", "limit-sub"} {
			var wg sync.WaitGroup
			cookies := make([]string, 2)
			codes := make([]int, 2)
			wg.Add(2)
			for i := 0; i < 2; i++ {
				go func(index int) {
					defer wg.Done()
					cookies[index], _, codes[index], _ = panelLogin(t, s, username, sessionLimitPassword)
				}(i)
			}
			wg.Wait()
			live := 0
			winner := ""
			for i, cookie := range cookies {
				if codes[i] != http.StatusOK || cookie == "" {
					t.Fatalf("%s concurrent login status=%d", username, codes[i])
				}
				if panelStatus(s, cookie) == http.StatusOK {
					live++
					winner = cookie
				}
			}
			if live != 1 || winner == "" {
				t.Fatalf("%s concurrent live sessions=%d", username, live)
			}
			userID := resellerID
			if username == "limit-sub" {
				userID = subID
			}
			requireCurrent(t, rdb, userID, winner)
		}
	})

	t.Run("failed login keeps the current session", func(t *testing.T) {
		current, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword)
		if code != http.StatusOK || status != "session" {
			t.Fatalf("login status=%d kind=%s", code, status)
		}
		before := len(userSessions(t, rdb, resellerID))
		_, _, code, _ = panelLogin(t, s, "limit-reseller", "wrong-password")
		if code != http.StatusUnauthorized || panelStatus(s, current) != http.StatusOK || len(userSessions(t, rdb, resellerID)) != before {
			t.Fatal("failed login changed the existing session")
		}
		requireCurrent(t, rdb, resellerID, current)
	})

	t.Run("old logout cannot remove the new session", func(t *testing.T) {
		principal, err := repo.GetPanelPrincipal(ctx, resellerID)
		if err != nil {
			t.Fatal(err)
		}
		user := RequestUser{ID: resellerID, Role: RoleReseller}
		for i := 0; i < 20; i++ {
			oldID, oldCSRF, err := s.issuePanelSession(ctx, user, principal.SessionVersion)
			if err != nil {
				t.Fatal(err)
			}
			var newID, newCSRF string
			var issueErr error
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				_ = logoutPanel(s, oldID, oldCSRF)
			}()
			go func() {
				defer wg.Done()
				newID, newCSRF, issueErr = s.issuePanelSession(ctx, user, principal.SessionVersion)
			}()
			wg.Wait()
			if issueErr != nil || newID == "" || panelStatus(s, newID) != http.StatusOK || panelStatus(s, oldID) == http.StatusOK {
				t.Fatalf("iteration %d lost the newest session", i)
			}
			requireCurrent(t, rdb, resellerID, newID)
			_ = newCSRF
		}
	})

	t.Run("logout and refresh of the same session", func(t *testing.T) {
		principal, err := repo.GetPanelPrincipal(ctx, resellerID)
		if err != nil {
			t.Fatal(err)
		}
		id, csrf, err := s.issuePanelSession(ctx, RequestUser{ID: resellerID, Role: RoleReseller}, principal.SessionVersion)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				_ = panelStatus(s, id)
			}
		}()
		go func() {
			defer wg.Done()
			_ = logoutPanel(s, id, csrf)
		}()
		wg.Wait()
		if panelStatus(s, id) != http.StatusUnauthorized || keyExists(t, rdb, panelSessionKeyPrefix+id) {
			t.Fatal("concurrent logout left the session usable")
		}
		pointer, err := rdb.Get(ctx, panelCurrentKey(resellerID)).Result()
		if err != nil || pointer != "" {
			t.Fatal("logout did not leave a tombstone")
		}
	})

	t.Run("pointer ttl matches the session ttl", func(t *testing.T) {
		cookie, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword)
		if code != http.StatusOK || status != "session" {
			t.Fatalf("login status=%d kind=%s", code, status)
		}
		sessionTTL, err := rdb.PTTL(ctx, panelSessionKeyPrefix+cookie).Result()
		if err != nil {
			t.Fatal(err)
		}
		pointerTTL, err := rdb.PTTL(ctx, panelCurrentKey(resellerID)).Result()
		if err != nil {
			t.Fatal(err)
		}
		delta := sessionTTL - pointerTTL
		if delta < 0 {
			delta = -delta
		}
		if delta > 2*time.Second || sessionTTL < 29*time.Minute || sessionTTL > panelSessionIdle+2*time.Second {
			t.Fatalf("session ttl=%s pointer ttl=%s", sessionTTL, pointerTTL)
		}
	})

	t.Run("absolute expiry removes the pointer", func(t *testing.T) {
		principal, err := repo.GetPanelPrincipal(ctx, resellerID)
		if err != nil {
			t.Fatal(err)
		}
		id, _, err := s.issuePanelSession(ctx, RequestUser{ID: resellerID, Role: RoleReseller}, principal.SessionVersion)
		if err != nil {
			t.Fatal(err)
		}
		sess, err := s.panelSessions.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		sess.CreatedAt = time.Now().UTC().Add(-panelSessionAbsolute + 3*time.Second)
		raw, err := json.Marshal(sess)
		if err != nil {
			t.Fatal(err)
		}
		if err := rdb.Set(ctx, panelSessionKeyPrefix+id, raw, time.Hour).Err(); err != nil {
			t.Fatal(err)
		}
		if panelStatus(s, id) != http.StatusOK {
			t.Fatal("session inside the absolute window was rejected")
		}
		sessionTTL, err := rdb.PTTL(ctx, panelSessionKeyPrefix+id).Result()
		if err != nil {
			t.Fatal(err)
		}
		pointerTTL, err := rdb.PTTL(ctx, panelCurrentKey(resellerID)).Result()
		if err != nil {
			t.Fatal(err)
		}
		if sessionTTL > 5*time.Second || pointerTTL > 5*time.Second || sessionTTL < 500*time.Millisecond {
			t.Fatalf("absolute session ttl=%s pointer ttl=%s", sessionTTL, pointerTTL)
		}
		time.Sleep(5 * time.Second)
		if panelStatus(s, id) != http.StatusUnauthorized || keyExists(t, rdb, panelSessionKeyPrefix+id) || keyExists(t, rdb, panelCurrentKey(resellerID)) {
			t.Fatal("expired reseller session or pointer remained")
		}
	})

	t.Run("api restart keeps the current session", func(t *testing.T) {
		cookie, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword)
		if code != http.StatusOK || status != "session" {
			t.Fatalf("login status=%d kind=%s", code, status)
		}
		restarted := &Server{
			cfg:           s.cfg,
			repo:          repo,
			panelSessions: newRedisPanelSessions(rdb),
			gatewayRedis:  rdb,
			geoIPCache:    map[string]geoIPLookupInfo{},
		}
		if panelStatus(restarted, cookie) != http.StatusOK {
			t.Fatal("session did not survive a new api process")
		}
		requireCurrent(t, rdb, resellerID, cookie)
	})

	t.Run("redis outage does not drop the session", func(t *testing.T) {
		cookie, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword)
		if code != http.StatusOK || status != "session" {
			t.Fatalf("login status=%d kind=%s", code, status)
		}
		before := len(userSessions(t, rdb, resellerID))
		dead := goredis.NewClient(&goredis.Options{
			Addr:         "127.0.0.1:1",
			DialTimeout:  200 * time.Millisecond,
			ReadTimeout:  200 * time.Millisecond,
			WriteTimeout: 200 * time.Millisecond,
			MaxRetries:   0,
		})
		t.Cleanup(func() { _ = dead.Close() })
		original := s.panelSessions
		s.panelSessions = newRedisPanelSessions(dead)
		principal, err := repo.GetPanelPrincipal(ctx, resellerID)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.issuePanelSession(ctx, RequestUser{ID: resellerID, Role: RoleReseller}, principal.SessionVersion); err == nil {
			t.Fatal("login succeeded while redis was down")
		}
		if panelStatus(s, cookie) != http.StatusServiceUnavailable {
			t.Fatal("existing session was rejected locally while redis was down")
		}
		s.panelSessions = original
		if panelStatus(s, cookie) != http.StatusOK || len(userSessions(t, rdb, resellerID)) != before {
			t.Fatal("redis outage removed the existing session")
		}
	})

	t.Run("password change and suspension invalidate the old session", func(t *testing.T) {
		resellerCookie, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword)
		if code != http.StatusOK || status != "session" {
			t.Fatalf("reseller login status=%d", code)
		}
		if err := repo.SetManagedUserPassword(ctx, resellerID, sessionLimitPassword+"-next", "local-test-key"); err != nil {
			t.Fatal(err)
		}
		if panelStatus(s, resellerCookie) != http.StatusUnauthorized {
			t.Fatal("old reseller session survived a password change")
		}
		resellerCookie, _, code, status = panelLogin(t, s, "limit-reseller", sessionLimitPassword+"-next")
		if code != http.StatusOK || status != "session" || panelStatus(s, resellerCookie) != http.StatusOK {
			t.Fatalf("login after password change status=%d kind=%s", code, status)
		}
		requireCurrent(t, rdb, resellerID, resellerCookie)

		subCookie, _, code, status := panelLogin(t, s, "limit-sub", sessionLimitPassword)
		if code != http.StatusOK || status != "session" {
			t.Fatalf("subreseller login status=%d", code)
		}
		suspended := "SUSPENDED"
		if err := repo.UpdateManagedUser(ctx, subID, storage.UpdateUserInput{Status: &suspended}); err != nil {
			t.Fatal(err)
		}
		if panelStatus(s, subCookie) != http.StatusUnauthorized {
			t.Fatal("suspended session remained usable")
		}
		active := "ACTIVE"
		if err := repo.UpdateManagedUser(ctx, subID, storage.UpdateUserInput{Status: &active}); err != nil {
			t.Fatal(err)
		}
		if panelStatus(s, subCookie) != http.StatusUnauthorized {
			t.Fatal("reactivation restored the old session")
		}
		subCookie, _, code, status = panelLogin(t, s, "limit-sub", sessionLimitPassword)
		if code != http.StatusOK || status != "session" {
			t.Fatalf("login after reactivation status=%d kind=%s", code, status)
		}
		requireCurrent(t, rdb, subID, subCookie)
	})

	t.Run("legacy sessions collapse to one", func(t *testing.T) {
		principal, err := repo.GetPanelPrincipal(ctx, resellerID)
		if err != nil {
			t.Fatal(err)
		}
		other, err := repo.GetPanelPrincipal(ctx, otherID)
		if err != nil {
			t.Fatal(err)
		}
		deletePattern(t, rdb, panelSessionKeyPrefix+"*")
		if err := rdb.Del(ctx, panelCurrentKey(resellerID)).Err(); err != nil {
			t.Fatal(err)
		}
		firstID, firstSecret := writeLegacySession(t, rdb, resellerID, principal.SessionVersion)
		secondID, secondSecret := writeLegacySession(t, rdb, resellerID, principal.SessionVersion)
		otherSession, _ := writeLegacySession(t, rdb, otherID, other.SessionVersion)
		if err := rdb.Set(ctx, panelSessionKeyPrefix+"bad", "not-json", time.Hour).Err(); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		codes := make([]int, 2)
		ids := []string{firstID, secondID}
		wg.Add(2)
		for i := range ids {
			go func(index int) {
				defer wg.Done()
				codes[index] = panelStatus(s, ids[index])
			}(i)
		}
		wg.Wait()
		live := 0
		winner := ""
		secrets := map[string][]byte{firstID: firstSecret, secondID: secondSecret}
		for i, id := range ids {
			if codes[i] == http.StatusOK {
				live++
				winner = id
			}
		}
		if live != 1 || winner == "" || len(userSessions(t, rdb, resellerID)) != 1 {
			t.Fatalf("legacy live=%d sessions=%d", live, len(userSessions(t, rdb, resellerID)))
		}
		requireCurrent(t, rdb, resellerID, winner)
		if !keyExists(t, rdb, panelSessionKeyPrefix+otherSession) || !keyExists(t, rdb, panelSessionKeyPrefix+"bad") {
			t.Fatal("migration removed another user or a malformed key")
		}
		if !keyExists(t, rdb, "lease:9:abc") || !keyExists(t, rdb, "sm:session:9:abc") {
			t.Fatal("migration touched streaming keys")
		}
		for _, key := range sessionIDs(t, rdb) {
			if strings.HasPrefix(key, panelCurrentPrefix) {
				t.Fatal("session scan included a pointer")
			}
		}

		thirdID, _ := writeLegacySession(t, rdb, resellerID, principal.SessionVersion)
		if panelStatus(s, thirdID) != http.StatusUnauthorized || panelStatus(s, winner) != http.StatusOK || keyExists(t, rdb, panelSessionKeyPrefix+thirdID) {
			t.Fatal("late legacy session replaced the adopted session")
		}
		if logoutPanel(s, winner, panelCSRFToken(winner, secrets[winner])) != http.StatusOK {
			t.Fatal("legacy logout failed")
		}
		fourthID, _ := writeLegacySession(t, rdb, resellerID, principal.SessionVersion)
		if panelStatus(s, fourthID) != http.StatusUnauthorized || keyExists(t, rdb, panelSessionKeyPrefix+fourthID) {
			t.Fatal("legacy session recreated the pointer after logout")
		}
		pointer, err := rdb.Get(ctx, panelCurrentKey(resellerID)).Result()
		if err != nil || pointer != "" {
			t.Fatal("tombstone was replaced")
		}
	})

	t.Run("missing pointer is not recreated", func(t *testing.T) {
		cookie, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword+"-next")
		if code != http.StatusOK || status != "session" {
			t.Fatalf("login status=%d kind=%s", code, status)
		}
		if err := rdb.Del(ctx, panelCurrentKey(resellerID)).Err(); err != nil {
			t.Fatal(err)
		}
		if panelStatus(s, cookie) != http.StatusUnauthorized {
			t.Fatal("bound session remained usable without its pointer")
		}
		if keyExists(t, rdb, panelCurrentKey(resellerID)) || keyExists(t, rdb, panelSessionKeyPrefix+cookie) {
			t.Fatal("old session recreated the pointer")
		}
	})

	t.Run("policy change invalidates the old session", func(t *testing.T) {
		cookie, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword+"-next")
		if code != http.StatusOK || status != "session" {
			t.Fatalf("login status=%d kind=%s", code, status)
		}
		if _, err := repo.SaveTelegramPolicy(ctx, true, storage.TelegramPolicyRequired, storage.TelegramPolicyRequired); err != nil {
			t.Fatal(err)
		}
		if panelStatus(s, cookie) != http.StatusUnauthorized || keyExists(t, rdb, panelSessionKeyPrefix+cookie) {
			t.Fatal("old session survived the policy change")
		}
		replacement, _, err := s.issuePanelSession(ctx, RequestUser{ID: resellerID, Role: RoleReseller}, mustVersion(t, repo, resellerID))
		if err != nil {
			t.Fatal(err)
		}
		if panelStatus(s, replacement) != http.StatusOK {
			t.Fatal("replacement session was rejected")
		}
		requireCurrent(t, rdb, resellerID, replacement)
		if err := rdb.Del(ctx, panelCurrentKey(resellerID), panelSessionKeyPrefix+replacement).Err(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("pending otp and simultaneous confirms", func(t *testing.T) {
		cipher, err := security.EncryptString("123456:local", s.cfg.EncKey)
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.SaveTelegramBot(ctx, storage.TelegramBotRecord{TokenCiphertext: cipher, BotUsername: "localbot"}); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.BindTelegram(ctx, resellerID, 9001); err != nil {
			t.Fatal(err)
		}
		capture := &otpCapture{}
		previous := sendTelegram
		sendTelegram = capture
		t.Cleanup(func() { sendTelegram = previous })

		pending, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword+"-next")
		if code != http.StatusOK || status != "otp_required" || pending == "" || len(userSessions(t, rdb, resellerID)) != 0 {
			t.Fatalf("first otp login status=%d kind=%s", code, status)
		}
		firstCode := capture.at(0)
		sessionCookie, confirmCode := confirmOTP(s, pending, firstCode)
		if confirmCode != http.StatusOK || panelStatus(s, sessionCookie) != http.StatusOK {
			t.Fatalf("otp confirm status=%d", confirmCode)
		}
		before := len(userSessions(t, rdb, resellerID))
		secondPending, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword+"-next")
		if code != http.StatusOK || status != "otp_required" || panelStatus(s, sessionCookie) != http.StatusOK || len(userSessions(t, rdb, resellerID)) != before {
			t.Fatal("pending login changed the existing session")
		}
		wrong := "000000"
		if firstCode == wrong {
			wrong = "111111"
		}
		if _, wrongCode := confirmOTP(s, secondPending, wrong); wrongCode != http.StatusUnauthorized || panelStatus(s, sessionCookie) != http.StatusOK {
			t.Fatal("wrong otp changed the existing session")
		}
		_, _, failedCode, _ := panelLogin(t, s, "limit-reseller", "wrong-password")
		if failedCode != http.StatusUnauthorized || panelStatus(s, sessionCookie) != http.StatusOK {
			t.Fatal("failed password during otp policy changed the session")
		}

		leftPending, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword+"-next")
		if code != http.StatusOK || status != "otp_required" {
			t.Fatalf("left pending status=%d kind=%s", code, status)
		}
		rightPending, _, code, status := panelLogin(t, s, "limit-reseller", sessionLimitPassword+"-next")
		if code != http.StatusOK || status != "otp_required" {
			t.Fatalf("right pending status=%d kind=%s", code, status)
		}
		if panelStatus(s, sessionCookie) != http.StatusOK || len(userSessions(t, rdb, resellerID)) != 1 {
			t.Fatal("two pending logins removed the existing session")
		}
		leftCode := capture.at(len(capture.snapshot()) - 2)
		rightCode := capture.at(len(capture.snapshot()) - 1)
		var wg sync.WaitGroup
		confirmed := make([]string, 2)
		statuses := make([]int, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			confirmed[0], statuses[0] = confirmOTP(s, leftPending, leftCode)
		}()
		go func() {
			defer wg.Done()
			confirmed[1], statuses[1] = confirmOTP(s, rightPending, rightCode)
		}()
		wg.Wait()
		live := 0
		winner := ""
		for i := range confirmed {
			if statuses[i] != http.StatusOK {
				t.Fatalf("concurrent otp status=%d", statuses[i])
			}
			if panelStatus(s, confirmed[i]) == http.StatusOK {
				live++
				winner = confirmed[i]
			}
		}
		if live != 1 || panelStatus(s, sessionCookie) != http.StatusUnauthorized || len(userSessions(t, rdb, resellerID)) != 1 {
			t.Fatalf("concurrent otp live=%d", live)
		}
		requireCurrent(t, rdb, resellerID, winner)
		if !keyExists(t, rdb, "lease:9:abc") || !keyExists(t, rdb, "sm:session:9:abc") {
			t.Fatal("otp flow touched streaming keys")
		}
	})
}

func insertPanelUser(t *testing.T, db *sql.DB, username, role string) int64 {
	t.Helper()
	var id int64
	if err := db.QueryRowContext(context.Background(), `INSERT INTO users (username, password_hash, role, status) VALUES ($1, 'hash', $2, 'ACTIVE') RETURNING id`, username, role).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func panelStatus(s *Server, sessionID string) int {
	return callWithSession(s.authMiddleware(okHandler()), &http.Cookie{Name: panelSessionCookie, Value: sessionID})
}

func panelLogin(t *testing.T, s *Server, username, password string) (string, string, int, string) {
	t.Helper()
	rr := postPanelJSON(s.handlePanelLogin, "/api/auth/login", fmt.Sprintf(`{"username":%q,"password":%q}`, username, password))
	var payload struct {
		Status  string `json:"status"`
		CSRF    string `json:"csrf_token"`
		Pending string `json:"pending_token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &payload)
	if payload.Status == "otp_required" {
		return payload.Pending, "", rr.Code, payload.Status
	}
	cookie := ""
	if found := findCookie(rr.Result(), panelSessionCookie); found != nil {
		cookie = found.Value
	}
	return cookie, payload.CSRF, rr.Code, payload.Status
}

func confirmOTP(s *Server, pending, code string) (string, int) {
	rr := postPanelJSON(s.handlePanelOTP, "/api/auth/otp", fmt.Sprintf(`{"pending_token":%q,"code":%q}`, pending, code))
	cookie := ""
	if found := findCookie(rr.Result(), panelSessionCookie); found != nil {
		cookie = found.Value
	}
	return cookie, rr.Code
}

func logoutPanel(s *Server, sessionID, csrf string) int {
	req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	req.Host = "example.com"
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set(panelCSRFHeader, csrf)
	req.AddCookie(&http.Cookie{Name: panelSessionCookie, Value: sessionID})
	rr := httptest.NewRecorder()
	s.handlePanelLogout(rr, req)
	return rr.Code
}

func userSessions(t *testing.T, rdb *goredis.Client, userID int64) []string {
	t.Helper()
	var out []string
	for _, key := range sessionIDs(t, rdb) {
		raw, err := rdb.Get(context.Background(), key).Bytes()
		if err != nil {
			continue
		}
		var sess panelSession
		if json.Unmarshal(raw, &sess) != nil || sess.UserID != userID {
			continue
		}
		out = append(out, strings.TrimPrefix(key, panelSessionKeyPrefix))
	}
	return out
}

func requireCurrent(t *testing.T, rdb *goredis.Client, userID int64, sessionID string) {
	t.Helper()
	got, err := rdb.Get(context.Background(), panelCurrentKey(userID)).Result()
	if err != nil || got != sessionID || len(userSessions(t, rdb, userID)) != 1 {
		t.Fatalf("current session mismatch err=%v", err)
	}
}

func writeLegacySession(t *testing.T, rdb *goredis.Client, userID, version int64) (string, []byte) {
	t.Helper()
	idRaw := make([]byte, 32)
	secret := make([]byte, 32)
	if _, err := rand.Read(idRaw); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	id := hex.EncodeToString(idRaw)
	payload := struct {
		UserID         int64     `json:"user_id"`
		SessionVersion int64     `json:"session_version"`
		CSRFSecret     []byte    `json:"csrf_secret"`
		CreatedAt      time.Time `json:"created_at"`
		LastSeen       time.Time `json:"last_seen"`
	}{UserID: userID, SessionVersion: version, CSRFSecret: secret, CreatedAt: time.Now().UTC(), LastSeen: time.Now().UTC()}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := rdb.Set(context.Background(), panelSessionKeyPrefix+id, raw, panelSessionIdle).Err(); err != nil {
		t.Fatal(err)
	}
	return id, secret
}

func mustVersion(t *testing.T, repo *storage.Repository, userID int64) int64 {
	t.Helper()
	principal, err := repo.GetPanelPrincipal(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return principal.SessionVersion
}

type otpCapture struct {
	mu    sync.Mutex
	codes []string
}

func (c *otpCapture) SendMessage(_ context.Context, _ string, _ int64, text string) error {
	c.mu.Lock()
	c.codes = append(c.codes, strings.TrimPrefix(text, "Kalyx code: "))
	c.mu.Unlock()
	return nil
}

func (c *otpCapture) SetWebhook(context.Context, string, string, string) error { return nil }

func (c *otpCapture) at(index int) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if index < 0 || index >= len(c.codes) {
		return ""
	}
	return c.codes[index]
}

func (c *otpCapture) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, len(c.codes))
	copy(out, c.codes)
	return out
}
