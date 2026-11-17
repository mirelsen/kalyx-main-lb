package api

import (
	"strings"
	"testing"
)

func TestParseMysqlValuesBlobEscapes(t *testing.T) {
	blob := `(1,'it''s','a\\b','ok',NULL),(2,'ok',3,'[\"1\",\"6\"]',0)`
	rows, err := parseMysqlValuesBlob([]byte(blob))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows=%d", len(rows))
	}
	if rows[0][1] != "it's" {
		t.Fatalf("escaped quote: %q", rows[0][1])
	}
	if rows[0][2] != `a\b` {
		t.Fatalf("backslash: %q", rows[0][2])
	}
	if rows[0][4] != "" {
		t.Fatalf("NULL should be empty, got %q", rows[0][4])
	}
	if rows[1][3] != `["1","6"]` {
		t.Fatalf("json: %q", rows[1][3])
	}
}

func TestParseMysqlDumpTablesXtreamShape(t *testing.T) {
	dump := strings.Join([]string{
		"CREATE TABLE `users` (",
		"  `id` int(11) NOT NULL,",
		"  `member_id` int(11) DEFAULT NULL,",
		"  `username` varchar(255) NOT NULL,",
		"  `password` varchar(255) NOT NULL,",
		"  `exp_date` int(11) DEFAULT NULL",
		") ENGINE=InnoDB;",
		"INSERT INTO `users` VALUES (173,2,'stefanrapea','123456',NULL),(174,10,'o''reilly','secret',1893456000);",
	}, "\n")
	tables, err := parseMysqlDumpTables(strings.NewReader(dump), []string{"users"})
	if err != nil {
		t.Fatal(err)
	}
	tbl := tables["users"]
	if tbl == nil || len(tbl.Rows) != 2 {
		t.Fatalf("rows=%v", tbl)
	}
	if mysqlRowGet(tbl.Columns, tbl.Rows[0], "username") != "stefanrapea" {
		t.Fatalf("username=%q", mysqlRowGet(tbl.Columns, tbl.Rows[0], "username"))
	}
	if mysqlRowGet(tbl.Columns, tbl.Rows[0], "exp_date") != "" {
		t.Fatalf("NULL exp_date=%q", mysqlRowGet(tbl.Columns, tbl.Rows[0], "exp_date"))
	}
	if mysqlRowGet(tbl.Columns, tbl.Rows[1], "username") != "o'reilly" {
		t.Fatalf("escaped username=%q", mysqlRowGet(tbl.Columns, tbl.Rows[1], "username"))
	}
	if mysqlColIndex(tbl.Columns, "password") < 0 {
		t.Fatalf("projected columns missing password: %v", tbl.Columns)
	}
}
