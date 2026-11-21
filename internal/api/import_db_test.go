package api

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

const xtreamPreviewDump = `
CREATE TABLE ` + "`member_groups`" + ` (
  ` + "`group_id`" + ` int(11) NOT NULL,
  ` + "`group_name`" + ` mediumtext NOT NULL,
  ` + "`group_color`" + ` varchar(7) NOT NULL,
  ` + "`is_banned`" + ` tinyint(4) NOT NULL,
  ` + "`is_admin`" + ` tinyint(4) NOT NULL,
  ` + "`is_reseller`" + ` tinyint(4) NOT NULL
) ENGINE=InnoDB;
INSERT INTO ` + "`member_groups`" + ` VALUES (1,'Channel Admin','#FF0000',0,1,0),(4,'Resellers','#FF9933',0,0,1),(5,'master reseller','',0,0,1);

CREATE TABLE ` + "`reg_users`" + ` (
  ` + "`id`" + ` int(11) NOT NULL,
  ` + "`username`" + ` varchar(50) NOT NULL,
  ` + "`password`" + ` varchar(255) NOT NULL,
  ` + "`email`" + ` varchar(255) NOT NULL,
  ` + "`ip`" + ` varchar(255) DEFAULT NULL,
  ` + "`date_registered`" + ` int(11) NOT NULL,
  ` + "`verify_key`" + ` mediumtext DEFAULT NULL,
  ` + "`last_login`" + ` int(11) DEFAULT NULL,
  ` + "`member_group_id`" + ` int(11) NOT NULL,
  ` + "`verified`" + ` int(11) NOT NULL,
  ` + "`credits`" + ` float NOT NULL,
  ` + "`notes`" + ` mediumtext DEFAULT NULL,
  ` + "`status`" + ` tinyint(2) NOT NULL,
  ` + "`default_lang`" + ` mediumtext NOT NULL,
  ` + "`reseller_dns`" + ` text NOT NULL,
  ` + "`owner_id`" + ` int(11) NOT NULL
) ENGINE=InnoDB;
INSERT INTO ` + "`reg_users`" + ` VALUES (1,'admin','$6$rounds=20000$xtreamcodes$hash','a@b.c','1.1.1.1',0,NULL,1,1,1,0,'',1,'','',0),(10,'boss','$6$rounds=20000$xtreamcodes$hash','a@b.c','1.1.1.1',0,NULL,1,5,1,100,'',1,'','',1),(11,'sub1','$6$rounds=20000$xtreamcodes$hash','a@b.c','1.1.1.1',0,NULL,1,4,1,12.5,'',1,'','dns',10),(12,'sub2','$6$rounds=20000$xtreamcodes$hash','a@b.c','1.1.1.1',0,NULL,1,4,1,1,'',1,'','',11);

CREATE TABLE ` + "`users`" + ` (
  ` + "`id`" + ` int(11) NOT NULL,
  ` + "`member_id`" + ` int(11) DEFAULT NULL,
  ` + "`username`" + ` varchar(255) NOT NULL,
  ` + "`password`" + ` varchar(255) NOT NULL,
  ` + "`exp_date`" + ` int(11) DEFAULT NULL,
  ` + "`admin_enabled`" + ` int(11) NOT NULL,
  ` + "`enabled`" + ` int(11) NOT NULL,
  ` + "`admin_notes`" + ` mediumtext NOT NULL,
  ` + "`reseller_notes`" + ` mediumtext NOT NULL,
  ` + "`bouquet`" + ` mediumtext NOT NULL,
  ` + "`max_connections`" + ` int(11) NOT NULL,
  ` + "`is_restreamer`" + ` tinyint(4) NOT NULL,
  ` + "`allowed_ips`" + ` mediumtext NOT NULL,
  ` + "`allowed_ua`" + ` mediumtext NOT NULL,
  ` + "`is_trial`" + ` tinyint(4) NOT NULL
) ENGINE=InnoDB;
INSERT INTO ` + "`users`" + ` VALUES (1,10,'line1','secret',1893456000,1,1,'','','[\"1\"]',2,0,'','',0),(2,11,'expired','pw',1000,1,1,'','','[]',1,0,'','',0),(3,10,'off','pw',1893456000,0,1,'','','[]',1,0,'','',0),(4,10,'trial','pw',1893456000,1,1,'','','[]',1,0,'','',1),(5,1,'adminline','pw',1893456000,1,1,'','','[]',1,0,'','',0),(6,12,'sub2line','pw',1893456000,1,1,'','','[]',1,0,'','',0);
`

func TestPreviewXtreamDumpRolesAndLines(t *testing.T) {
	preview, err := previewXtreamDump(strings.NewReader(xtreamPreviewDump), "sample.sql")
	if err != nil {
		t.Fatal(err)
	}
	if preview.Format != "xtream-ui" {
		t.Fatalf("format=%q", preview.Format)
	}
	if preview.AdminsSkipped != 1 {
		t.Fatalf("admins=%d", preview.AdminsSkipped)
	}
	if preview.Resellers != 2 || preview.Subresellers != 1 {
		t.Fatalf("resellers=%d subs=%d", preview.Resellers, preview.Subresellers)
	}
	if preview.LinesTotal != 6 || preview.LinesExpired != 1 || preview.LinesDisabled != 1 {
		t.Fatalf("lines total=%d expired=%d disabled=%d", preview.LinesTotal, preview.LinesExpired, preview.LinesDisabled)
	}
	if len(preview.Accounts) != 4 {
		t.Fatalf("accounts=%d", len(preview.Accounts))
	}
	byUser := map[string]importDBPanelPreview{}
	for _, row := range preview.Accounts {
		byUser[row.Username] = row
	}
	if byUser["admin"].Role != "ADMIN" || byUser["admin"].LineCount != 1 {
		t.Fatalf("admin=%+v", byUser["admin"])
	}
	if byUser["boss"].Role != "RESELLER" || byUser["boss"].Credits != 100 || byUser["boss"].LineCount != 3 {
		t.Fatalf("boss=%+v", byUser["boss"])
	}
	if byUser["sub1"].Role != "RESELLER" || byUser["sub1"].OwnerUsername != "boss" || byUser["sub1"].OwnerSourceID != 10 || byUser["sub1"].LineCount != 1 {
		t.Fatalf("sub1=%+v", byUser["sub1"])
	}
	if byUser["sub2"].Role != "SUBRESELLER" || byUser["sub2"].OwnerUsername != "sub1" || byUser["sub2"].OwnerSourceID != 11 || byUser["sub2"].LineCount != 1 {
		t.Fatalf("sub2=%+v", byUser["sub2"])
	}
	lineByUser := map[string]importDBLinePreview{}
	for _, row := range preview.LineSample {
		lineByUser[row.Username] = row
	}
	if lineByUser["line1"].OwnerUsername != "boss" || lineByUser["line1"].Password != "secret" || lineByUser["line1"].MaxConn != 2 {
		t.Fatalf("line1=%+v", lineByUser["line1"])
	}
	if lineByUser["expired"].Status != "EXPIRED" {
		t.Fatalf("expired=%+v", lineByUser["expired"])
	}
	if lineByUser["off"].Status != "SUSPENDED" {
		t.Fatalf("off=%+v", lineByUser["off"])
	}
	if lineByUser["trial"].Status != "DEMO" || !lineByUser["trial"].Trial {
		t.Fatalf("trial=%+v", lineByUser["trial"])
	}
	if lineByUser["adminline"].OwnerUsername != "admin" {
		t.Fatalf("adminline=%+v", lineByUser["adminline"])
	}
}

func TestParseXtreamBouquetIDsAndAdult(t *testing.T) {
	got := parseXtreamBouquetIDs(`["1","75"]`)
	if len(got) != 2 || got[0] != 1 || got[1] != 75 {
		t.Fatalf("quoted json=%v", got)
	}
	got = parseXtreamBouquetIDs("[1,75]")
	if len(got) != 2 || got[0] != 1 || got[1] != 75 {
		t.Fatalf("plain json=%v", got)
	}
	adult := xtreamAdultBouquetIDs(&mysqlDumpTable{
		Columns: []string{"id", "bouquet_name"},
		Rows: [][]string{
			{"1", "ROMANIA"},
			{"75", "⭐XXX +18⭐"},
		},
	})
	if !adult[75] || adult[1] {
		t.Fatalf("adult map=%v", adult)
	}
	if !xtreamLineHasAdult(`["1","75"]`, adult) {
		t.Fatal("line with xxx bouquet should be adult")
	}
	if xtreamLineHasAdult(`[1]`, adult) {
		t.Fatal("line without xxx bouquet should not be adult")
	}
}

func TestXtreamPanelHashUsable(t *testing.T) {
	if !xtreamPanelHashUsable("$6$rounds=20000$xtreamcodes$hash") {
		t.Fatal("sha512 crypt should be usable")
	}
	if !xtreamPanelHashUsable("$2y$10$abcdefghijklmnopqrstuu123456789012345678901") {
		t.Fatal("bcrypt $2y$ should be usable")
	}
	if xtreamPanelHashUsable("plaintext") {
		t.Fatal("plaintext should not be usable")
	}
}

func TestXtreamPanelRole(t *testing.T) {
	adminIDs := map[int64]bool{1: true}
	kinds := xtreamGroupKinds{
		Admin:    map[int64]bool{1: true},
		Reseller: map[int64]bool{4: true, 5: true},
		Master:   map[int64]bool{5: true},
		Sub:      map[int64]bool{},
	}
	if xtreamPanelRole(0, 5, adminIDs, kinds, 0) != "RESELLER" {
		t.Fatal("no owner should be reseller under admin")
	}
	if xtreamPanelRole(1, 5, adminIDs, kinds, 1) != "RESELLER" {
		t.Fatal("master reseller owned by xtream admin should be reseller")
	}
	if xtreamPanelRole(10, 4, adminIDs, kinds, 5) != "RESELLER" {
		t.Fatal("reseller owned by master reseller should stay reseller")
	}
	if xtreamPanelRole(11, 4, adminIDs, kinds, 4) != "SUBRESELLER" {
		t.Fatal("account owned by a reseller should be subreseller")
	}
}

func TestXtreamMasterResellerGroupName(t *testing.T) {
	if !xtreamIsMasterResellerGroup("master reseller") || !xtreamIsMasterResellerGroup("MasterReseller") {
		t.Fatal("master reseller name should map to master")
	}
	if xtreamIsMasterResellerGroup("Resellers") {
		t.Fatal("plain resellers group is not master")
	}
	if !xtreamIsSubresellerGroup("sub-resellers") {
		t.Fatal("sub-resellers name should map to sub")
	}
	kinds := xtreamGroupFlags(&mysqlDumpTable{
		Columns: []string{"group_id", "group_name", "is_admin", "is_reseller"},
		Rows: [][]string{
			{"1", "Channel Admin", "1", "0"},
			{"4", "Resellers", "0", "1"},
			{"5", "master reseller", "0", "1"},
		},
	})
	if !kinds.Admin[1] || kinds.Reseller[1] {
		t.Fatalf("admin group=%v reseller=%v", kinds.Admin, kinds.Reseller)
	}
	if !kinds.Master[5] || !kinds.Reseller[5] || kinds.Admin[5] {
		t.Fatalf("master group flags=%+v", kinds)
	}
	if !kinds.Reseller[4] || kinds.Master[4] {
		t.Fatalf("reseller group flags=%+v", kinds)
	}
}

func TestXtreamLineStatus(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	if got := xtreamLineStatus(false, true, false, &future, now); got != "SUSPENDED" {
		t.Fatalf("disabled=%s", got)
	}
	if got := xtreamLineStatus(true, true, false, &past, now); got != "EXPIRED" {
		t.Fatalf("expired=%s", got)
	}
	if got := xtreamLineStatus(true, true, true, &future, now); got != "DEMO" {
		t.Fatalf("trial=%s", got)
	}
	if got := xtreamLineStatus(true, true, false, &future, now); got != "ACTIVE" {
		t.Fatalf("active=%s", got)
	}
}

func TestXtreamPanelRepairSQL(t *testing.T) {
	reg := &mysqlDumpTable{
		Columns: []string{"username", "password", "reseller_dns"},
		Rows: [][]string{
			{"alpha", "$6$rounds=20000$xtreamcodes$abc", "https://Hot3.eu/playlist"},
			{"beta", "not-a-hash", ""},
			{"alpha", "$6$rounds=20000$xtreamcodes$dup", "other.eu"},
			{"gamma", "$2y$10$abcdefghijklmnopqrstuu", "not a host"},
		},
	}
	sqlText, counts := xtreamPanelRepairSQL(reg)
	if counts.Accounts != 3 || counts.Passwords != 2 || counts.DNS != 1 {
		t.Fatalf("counts=%+v", counts)
	}
	if !strings.Contains(sqlText, "hot3.eu") || strings.Contains(sqlText, "https://") || strings.Contains(sqlText, "not-a-hash") {
		t.Fatal("repair SQL kept the wrong DNS or an unusable hash")
	}
	if strings.Contains(sqlText, "other.eu") {
		t.Fatal("duplicate username was written twice")
	}
	mapped, mappedCounts := xtreamPanelRepairSQLMapped(reg, map[string]string{"alpha": "Alpha.Kalyx"})
	if mappedCounts.Accounts != 1 || mappedCounts.Passwords != 1 || mappedCounts.DNS != 1 {
		t.Fatalf("mapped counts=%+v", mappedCounts)
	}
	if !strings.Contains(mapped, "Alpha.Kalyx") || strings.Contains(mapped, "lower('alpha')") {
		t.Fatal("mapped repair targeted the wrong account")
	}
	if !strings.Contains(sqlText, "role IN ('RESELLER', 'SUBRESELLER')") {
		t.Fatal("repair SQL is not limited to reseller roles")
	}
}

func TestEmitXtreamPanelRepairFile(t *testing.T) {
	dumpPath := os.Getenv("KALYX_XTREAM_DUMP")
	outPath := os.Getenv("KALYX_XTREAM_REPAIR_OUT")
	if dumpPath == "" || outPath == "" {
		t.Skip()
	}
	file, err := os.Open(dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	want := []string{"reg_users"}
	if os.Getenv("KALYX_LINE_OWNERS") != "" {
		want = append(want, "users")
	}
	tables, err := parseMysqlDumpTables(file, want)
	if err != nil {
		t.Fatal(err)
	}
	var kalyxByXtream map[string]string
	if mapPath := os.Getenv("KALYX_REPAIR_MAP"); mapPath != "" {
		rawMap, err := os.ReadFile(mapPath)
		if err != nil {
			t.Fatal(err)
		}
		kalyxByXtream = map[string]string{}
		for _, line := range strings.Split(string(rawMap), "\n") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF"))
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.SplitN(line, "|", 2)
			if len(parts) != 2 {
				t.Fatalf("bad map line")
			}
			kalyxByXtream[strings.ToLower(strings.TrimSpace(parts[1]))] = strings.TrimSpace(parts[0])
		}
	}
	sqlText, counts := xtreamPanelRepairSQLMapped(tables["reg_users"], kalyxByXtream)
	if err := os.WriteFile(outPath, []byte(sqlText), 0o600); err != nil {
		t.Fatal(err)
	}
	if reportPath := os.Getenv("KALYX_XTREAM_REPAIR_REPORT"); reportPath != "" {
		reg := tables["reg_users"]
		var report strings.Builder
		seen := map[string]bool{}
		for _, row := range reg.Rows {
			username := strings.TrimSpace(mysqlRowGet(reg.Columns, row, "username"))
			key := strings.ToLower(username)
			if username == "" || seen[key] {
				continue
			}
			seen[key] = true
			fmt.Fprintf(&report, "%s\t%s\n", username, normalizeImportedResellerDNS(mysqlRowGet(reg.Columns, row, "reseller_dns")))
		}
		if err := os.WriteFile(reportPath, []byte(report.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("accounts=%d passwords=%d dns=%d", counts.Accounts, counts.Passwords, counts.DNS)
	ownersPath := os.Getenv("KALYX_LINE_OWNERS")
	if ownersPath == "" {
		return
	}
	raw, err := os.ReadFile(ownersPath)
	if err != nil {
		t.Fatal(err)
	}
	lineOwner := map[string]string{}
	reg := tables["reg_users"]
	byID := map[string]string{}
	for _, row := range reg.Rows {
		byID[strings.TrimSpace(mysqlRowGet(reg.Columns, row, "id"))] = strings.TrimSpace(mysqlRowGet(reg.Columns, row, "username"))
	}
	lineTable := tables["users"]
	for _, row := range lineTable.Rows {
		lineName := strings.ToLower(strings.TrimSpace(mysqlRowGet(lineTable.Columns, row, "username")))
		panelName := byID[strings.TrimSpace(mysqlRowGet(lineTable.Columns, row, "member_id"))]
		if lineName != "" && panelName != "" {
			lineOwner[lineName] = panelName
		}
	}
	votes := map[string]map[string]int{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF"))
		if line == "" || strings.HasPrefix(line, "rows=") {
			continue
		}
		parts := strings.SplitN(line, "|", 2)
		if len(parts) != 2 {
			continue
		}
		kalyxUser := strings.TrimSpace(parts[0])
		xtreamUser := lineOwner[strings.ToLower(strings.TrimSpace(parts[1]))]
		if xtreamUser == "" {
			continue
		}
		if votes[kalyxUser] == nil {
			votes[kalyxUser] = map[string]int{}
		}
		votes[kalyxUser][xtreamUser]++
	}
	for kalyxUser, candidates := range votes {
		bestName := ""
		bestCount := 0
		for name, count := range candidates {
			if count > bestCount {
				bestName = name
				bestCount = count
			}
		}
		t.Logf("match %s -> %s votes=%d candidates=%d", kalyxUser, bestName, bestCount, len(candidates))
	}
}
