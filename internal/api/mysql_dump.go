package api

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
	"unicode"
)

type mysqlDumpTable struct {
	Name    string
	Columns []string
	Rows    [][]string
}

// Keep only the Xtream fields we import so huge bouquet/JSON columns stay out of RAM.
var mysqlDumpKeepColumns = map[string][]string{
	"member_groups": {"group_id", "group_name", "is_admin", "is_reseller"},
	"reg_users":     {"id", "username", "password", "member_group_id", "credits", "status", "owner_id", "reseller_dns"},
	"users":         {"id", "member_id", "username", "password", "exp_date", "admin_enabled", "enabled", "bouquet", "max_connections", "is_trial"},
	"bouquets":      {"id", "bouquet_name"},
}

func parseMysqlDumpTables(r io.Reader, want []string) (map[string]*mysqlDumpTable, error) {
	wanted := map[string]bool{}
	out := map[string]*mysqlDumpTable{}
	for _, name := range want {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		wanted[name] = true
		out[name] = &mysqlDumpTable{Name: name}
	}
	if len(wanted) == 0 {
		return out, nil
	}
	reader := bufio.NewReaderSize(r, 1<<20)
	var buf bytes.Buffer
	for {
		chunk := make([]byte, 1<<20)
		n, err := reader.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	data := buf.Bytes()
	for name := range wanted {
		tbl := out[name]
		tbl.Columns = extractMysqlCreateColumns(data, name)
		keep := mysqlDumpKeepColumns[name]
		inserts := extractMysqlInsertBlobs(data, name)
		for _, blob := range inserts {
			rows, err := parseMysqlValuesBlob(blob)
			if err != nil {
				return nil, fmt.Errorf("parse INSERT %s: %w", name, err)
			}
			if len(keep) > 0 {
				rows = projectMysqlRows(tbl.Columns, rows, keep)
			}
			tbl.Rows = append(tbl.Rows, rows...)
		}
		if len(keep) > 0 {
			tbl.Columns = keep
		}
	}
	return out, nil
}

func extractMysqlCreateColumns(data []byte, table string) []string {
	needle := []byte("CREATE TABLE `" + table + "`")
	idx := bytes.Index(data, needle)
	if idx < 0 {
		idx = indexInsensitive(data, needle)
	}
	if idx < 0 {
		return nil
	}
	rest := data[idx:]
	open := bytes.IndexByte(rest, '(')
	if open < 0 {
		return nil
	}
	depth := 0
	end := -1
	for i := open; i < len(rest); i++ {
		switch rest[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				end = i
				i = len(rest)
			}
		}
	}
	if end <= open {
		return nil
	}
	body := string(rest[open+1 : end])
	var cols []string
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(line, "`") {
			continue
		}
		line = strings.TrimSuffix(line, ",")
		name, _, ok := strings.Cut(strings.TrimPrefix(line, "`"), "`")
		if !ok || name == "" {
			continue
		}
		cols = append(cols, name)
	}
	return cols
}

func extractMysqlInsertBlobs(data []byte, table string) [][]byte {
	prefix := []byte("INSERT INTO `" + table + "` VALUES")
	var blobs [][]byte
	start := 0
	for {
		idx := bytes.Index(data[start:], prefix)
		if idx < 0 {
			idx = indexInsensitive(data[start:], prefix)
		}
		if idx < 0 {
			return blobs
		}
		idx += start
		bodyStart := idx + len(prefix)
		end, ok := findMysqlStatementEnd(data, bodyStart)
		if !ok {
			blobs = append(blobs, bytes.TrimSpace(data[bodyStart:]))
			return blobs
		}
		blobs = append(blobs, bytes.TrimSpace(data[bodyStart:end]))
		start = end + 1
	}
}

func findMysqlStatementEnd(data []byte, from int) (int, bool) {
	inQuote := false
	esc := false
	for i := from; i < len(data); i++ {
		c := data[i]
		if inQuote {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '\'' {
				if i+1 < len(data) && data[i+1] == '\'' {
					i++
					continue
				}
				inQuote = false
			}
			continue
		}
		if c == '\'' {
			inQuote = true
			continue
		}
		if c == ';' {
			return i, true
		}
	}
	return 0, false
}

func parseMysqlValuesBlob(blob []byte) ([][]string, error) {
	s := bytes.TrimSpace(blob)
	var rows [][]string
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ',' || unicode.IsSpace(rune(s[i]))) {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] != '(' {
			return rows, fmt.Errorf("expected '(' at %d", i)
		}
		row, next, err := parseMysqlTuple(s, i)
		if err != nil {
			return rows, err
		}
		rows = append(rows, row)
		i = next
	}
	return rows, nil
}

func parseMysqlTuple(s []byte, start int) ([]string, int, error) {
	if start >= len(s) || s[start] != '(' {
		return nil, start, fmt.Errorf("tuple must start with '('")
	}
	i := start + 1
	var row []string
	for i < len(s) {
		for i < len(s) && unicode.IsSpace(rune(s[i])) {
			i++
		}
		if i >= len(s) {
			return nil, i, fmt.Errorf("unterminated tuple")
		}
		if s[i] == ')' {
			return row, i + 1, nil
		}
		val, next, err := parseMysqlValue(s, i)
		if err != nil {
			return nil, i, err
		}
		row = append(row, val)
		i = next
		for i < len(s) && unicode.IsSpace(rune(s[i])) {
			i++
		}
		if i < len(s) && s[i] == ',' {
			i++
			continue
		}
		if i < len(s) && s[i] == ')' {
			return row, i + 1, nil
		}
		return nil, i, fmt.Errorf("expected ',' or ')' in tuple")
	}
	return nil, i, fmt.Errorf("unterminated tuple")
}

func parseMysqlValue(s []byte, i int) (string, int, error) {
	for i < len(s) && unicode.IsSpace(rune(s[i])) {
		i++
	}
	if i >= len(s) {
		return "", i, fmt.Errorf("missing value")
	}
	if hasPrefixFold(s[i:], []byte("NULL")) && (i+4 == len(s) || !isIdentByte(s[i+4])) {
		return "", i + 4, nil
	}
	if s[i] == '\'' {
		var b strings.Builder
		i++
		for i < len(s) {
			c := s[i]
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(mysqlUnescape(s[i]))
				i++
				continue
			}
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					b.WriteByte('\'')
					i += 2
					continue
				}
				return b.String(), i + 1, nil
			}
			b.WriteByte(c)
			i++
		}
		return "", i, fmt.Errorf("unterminated string")
	}
	j := i
	for j < len(s) && s[j] != ',' && s[j] != ')' && !unicode.IsSpace(rune(s[j])) {
		j++
	}
	return string(s[i:j]), j, nil
}

func mysqlUnescape(c byte) byte {
	switch c {
	case '0':
		return 0
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	case 'Z':
		return 26
	default:
		return c
	}
}

func indexInsensitive(data, needle []byte) int {
	if len(needle) == 0 {
		return 0
	}
	lowerNeedle := bytes.ToLower(needle)
	for i := 0; i+len(needle) <= len(data); i++ {
		if bytes.EqualFold(data[i:i+len(needle)], lowerNeedle) || bytes.EqualFold(data[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}

func hasPrefixFold(s, prefix []byte) bool {
	if len(s) < len(prefix) {
		return false
	}
	return bytes.EqualFold(s[:len(prefix)], prefix)
}

func isIdentByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func mysqlColIndex(cols []string, name string) int {
	name = strings.ToLower(strings.TrimSpace(name))
	for i, c := range cols {
		if strings.EqualFold(c, name) {
			return i
		}
	}
	return -1
}

func mysqlRowGet(cols []string, row []string, name string) string {
	idx := mysqlColIndex(cols, name)
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return row[idx]
}

func projectMysqlRows(cols []string, rows [][]string, keep []string) [][]string {
	if len(keep) == 0 || len(rows) == 0 {
		return rows
	}
	idxs := make([]int, len(keep))
	for i, name := range keep {
		idxs[i] = mysqlColIndex(cols, name)
	}
	out := make([][]string, len(rows))
	for r, row := range rows {
		next := make([]string, len(keep))
		for i, idx := range idxs {
			if idx >= 0 && idx < len(row) {
				next[i] = row[idx]
			}
		}
		out[r] = next
	}
	return out
}
