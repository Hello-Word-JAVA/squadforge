package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/Hello-Word-JAVA/squadforge/server-go/migrations"
)

type Dialect string

const (
	DialectSQLite Dialect = "sqlite"
	DialectMySQL  Dialect = "mysql"
)

type Store struct {
	DB      *sql.DB
	Dialect Dialect
}

type txKey struct{}

type txState struct {
	tx          *sql.Tx
	afterCommit []func()
}

type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func OpenSQLite(dsn string) (*Store, error) {
	if strings.TrimSpace(dsn) == "" {
		dsn = "file:squadforge.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	} else {
		var extraPragmas []string
		if !strings.Contains(dsn, "busy_timeout") {
			extraPragmas = append(extraPragmas, "_pragma=busy_timeout(5000)")
		}
		if !strings.Contains(dsn, ":memory:") && !strings.Contains(dsn, "mode=memory") {
			if !strings.Contains(dsn, "journal_mode") {
				extraPragmas = append(extraPragmas, "_pragma=journal_mode(WAL)")
			}
			if !strings.Contains(dsn, "_txlock=") {
				extraPragmas = append(extraPragmas, "_txlock=immediate")
			}
		}
		if len(extraPragmas) > 0 {
			sep := "?"
			if strings.Contains(dsn, "?") {
				sep = "&"
			}
			dsn = dsn + sep + strings.Join(extraPragmas, "&")
		}
	}
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if strings.Contains(dsn, ":memory:") || strings.Contains(dsn, "mode=memory") {
		conn.SetMaxOpenConns(1)
	}
	return &Store{DB: conn, Dialect: DialectSQLite}, nil
}

func OpenMySQL(dsn string, maxOpen, minIdle int) (*Store, error) {
	conn, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	if maxOpen > 0 {
		conn.SetMaxOpenConns(maxOpen)
	}
	if minIdle > 0 {
		conn.SetMaxIdleConns(minIdle)
	}
	return &Store{DB: conn, Dialect: DialectMySQL}, nil
}

func (s *Store) Close() error {
	return s.DB.Close()
}

func (s *Store) Conn(ctx context.Context) Querier {
	if st, ok := ctx.Value(txKey{}).(*txState); ok && st != nil && st.tx != nil {
		return st.tx
	}
	return s.DB
}

// WithTx runs fn inside a database transaction and fires all registered AfterCommit callbacks strictly after COMMIT succeeds.
func (s *Store) WithTx(ctx context.Context, fn func(txCtx context.Context) error) error {
	if existing, ok := ctx.Value(txKey{}).(*txState); ok && existing != nil && existing.tx != nil {
		return fn(ctx)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	st := &txState{tx: tx}
	txCtx := context.WithValue(ctx, txKey{}, st)
	if err := fn(txCtx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, cb := range st.afterCommit {
		cb()
	}
	return nil
}

func AfterCommit(ctx context.Context, cb func()) {
	if st, ok := ctx.Value(txKey{}).(*txState); ok && st != nil {
		st.afterCommit = append(st.afterCommit, cb)
		return
	}
	cb()
}

// MigrateAndSeed applies the full 141-table canonical schema and seeds community squad templates idempotently.
func (s *Store) MigrateAndSeed(ctx context.Context) error {
	if s.Dialect == DialectMySQL {
		stmts := splitSQLStatements(migrations.CanonicalMySQLSchema)
		for _, stmt := range stmts {
			if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("mysql schema exec failed: %w\nSQL: %s", err, truncateSQL(stmt))
			}
		}
		return s.seedCommunityTemplates(ctx)
	}

	sqliteStmts, err := translateMySQLSchemaToSQLite(migrations.CanonicalMySQLSchema)
	if err != nil {
		return err
	}
	for _, stmt := range sqliteStmts {
		if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("sqlite schema exec failed: %w\nSQL: %s", err, truncateSQL(stmt))
		}
	}
	return s.seedCommunityTemplates(ctx)
}

var setTemplateVarRe = regexp.MustCompile(`(?s)SET\s+@template_[a-zA-Z0-9_]+\s*=\s*'((?:\\.|''|[^'\\])*)'\s*;`)

func (s *Store) seedCommunityTemplates(ctx context.Context) error {
	matches := setTemplateVarRe.FindAllStringSubmatch(migrations.CommunityTemplatesSQL, -1)
	if len(matches) == 0 {
		return fmt.Errorf("no community squad templates parsed from autowonder-community-templates.sql")
	}
	for _, m := range matches {
		rawJSON := unescapeMySQLSingleQuoted(m[1])
		var doc map[string]any
		if err := json.Unmarshal([]byte(rawJSON), &doc); err != nil {
			return fmt.Errorf("parse community template json: %w", err)
		}
		tplMeta, _ := doc["template"].(map[string]any)
		if tplMeta == nil {
			continue
		}
		name, _ := tplMeta["name"].(string)
		desc, _ := tplMeta["description"].(string)
		icon, _ := tplMeta["icon"].(string)
		tags, _ := tplMeta["tags"].(string)
		squadSize := 1
		if sz, ok := tplMeta["squadSize"].(float64); ok {
			squadSize = int(sz)
		}
		delete(doc, "template")
		contentBytes, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		contentJSON := string(contentBytes)

		res, err := s.DB.ExecContext(ctx,
			`UPDATE squad_template
			 SET description = ?, squad_size = ?, icon = ?, tags = ?, content_json = ?, status = 'ACTIVE', is_deleted = 0
			 WHERE tenant_id IS NULL AND name = ?`,
			desc, squadSize, icon, tags, contentJSON, name,
		)
		if err != nil {
			return fmt.Errorf("update squad_template %q: %w", name, err)
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			_, err = s.DB.ExecContext(ctx,
				`INSERT INTO squad_template (tenant_id, name, description, squad_size, icon, tags, content_json, status, is_deleted)
				 VALUES (NULL, ?, ?, ?, ?, ?, ?, 'ACTIVE', 0)`,
				name, desc, squadSize, icon, tags, contentJSON,
			)
			if err != nil {
				return fmt.Errorf("insert squad_template %q: %w", name, err)
			}
		}
	}
	return nil
}

func unescapeMySQLSingleQuoted(lit string) string {
	var b strings.Builder
	b.Grow(len(lit))
	for i := 0; i < len(lit); i++ {
		if lit[i] == '\'' && i+1 < len(lit) && lit[i+1] == '\'' {
			b.WriteByte('\'')
			i++
			continue
		}
		if lit[i] == '\\' && i+1 < len(lit) {
			i++
			switch lit[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '0':
				b.WriteByte(0)
			default:
				b.WriteByte(lit[i])
			}
			continue
		}
		b.WriteByte(lit[i])
	}
	return b.String()
}

func splitSQLStatements(sqlText string) []string {
	var stmts []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	inBacktick := false
	inLineComment := false
	inBlockComment := false

	for i := 0; i < len(sqlText); i++ {
		ch := sqlText[i]
		next := byte(0)
		if i+1 < len(sqlText) {
			next = sqlText[i+1]
		}

		if inLineComment {
			if ch == '\n' {
				inLineComment = false
				cur.WriteByte('\n')
			}
			continue
		}
		if inBlockComment {
			if ch == '*' && next == '/' {
				inBlockComment = false
				i++
			}
			continue
		}
		if inSingle {
			cur.WriteByte(ch)
			if ch == '\\' && i+1 < len(sqlText) {
				i++
				cur.WriteByte(sqlText[i])
			} else if ch == '\'' && next == '\'' {
				i++
				cur.WriteByte('\'')
			} else if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			cur.WriteByte(ch)
			if ch == '\\' && i+1 < len(sqlText) {
				i++
				cur.WriteByte(sqlText[i])
			} else if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inBacktick {
			cur.WriteByte(ch)
			if ch == '`' {
				inBacktick = false
			}
			continue
		}

		if ch == '-' && next == '-' {
			inLineComment = true
			i++
			continue
		}
		if ch == '/' && next == '*' {
			inBlockComment = true
			i++
			continue
		}
		if ch == '\'' {
			inSingle = true
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' {
			inDouble = true
			cur.WriteByte(ch)
			continue
		}
		if ch == '`' {
			inBacktick = true
			cur.WriteByte(ch)
			continue
		}
		if ch == ';' {
			s := strings.TrimSpace(cur.String())
			if s != "" {
				stmts = append(stmts, s)
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		stmts = append(stmts, s)
	}
	return stmts
}

var (
	createTableHeadRe = regexp.MustCompile(`(?i)^CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?` + "`?" + `([a-zA-Z0-9_]+)` + "`?")
	onUpdateNowRe     = regexp.MustCompile(`(?i)\s+ON\s+UPDATE\s+CURRENT_TIMESTAMP(?:\(\d+\))?`)
	currentTSPrecRe   = regexp.MustCompile(`(?i)\bCURRENT_TIMESTAMP\(\d+\)`)
	datetimePrecRe    = regexp.MustCompile(`(?i)\bDATETIME\(\d+\)`)
	timestampPrecRe   = regexp.MustCompile(`(?i)\bTIMESTAMP\(\d+\)`)
	charSetCollateRe  = regexp.MustCompile(`(?i)\s+CHARACTER\s+SET\s+[a-zA-Z0-9_]+(?:\s+COLLATE\s+[a-zA-Z0-9_]+)?`)
	collateOnlyRe     = regexp.MustCompile(`(?i)\s+COLLATE\s+[a-zA-Z0-9_]+`)
	unsignedRe        = regexp.MustCompile(`(?i)\b(BIGINT|INT|INTEGER|TINYINT|SMALLINT|MEDIUMINT)\s+UNSIGNED\b`)
	intTypesRe        = regexp.MustCompile(`(?i)\b(BIGINT|TINYINT|SMALLINT|MEDIUMINT|INT)(?:\s*\(\d+\))?\b`)
	indexPrefixLenRe  = regexp.MustCompile("(`?[a-zA-Z0-9_]+`?)\\s*\\(\\d+\\)")
	idempGenRe        = regexp.MustCompile(`(?is)idempotency_key\s+REGEXP\s+'\^\[0-9\]\+:\[0-9\]\+:\[0-9\]\+\$'\s+THEN\s+CONCAT\('WORKITEM:',\s*idempotency_key\)`)
)

func translateMySQLSchemaToSQLite(mysqlSQL string) ([]string, error) {
	rawStmts := splitSQLStatements(mysqlSQL)
	var out []string
	var indexStmts []string

	for _, stmt := range rawStmts {
		upper := strings.ToUpper(strings.TrimSpace(stmt))
		if strings.HasPrefix(upper, "SET ") {
			continue
		}
		if strings.HasPrefix(upper, "INSERT IGNORE INTO") {
			rewritten := "INSERT OR IGNORE INTO" + stmt[len("INSERT IGNORE INTO"):]
			rewritten = regexp.MustCompile(`(?i)ROUND\s*\(\s*UNIX_TIMESTAMP\s*\(\s*NOW\s*\(\s*\d*\s*\)\s*\)\s*\*\s*1000\s*\)`).
				ReplaceAllString(rewritten, "(CAST(strftime('%s','now') AS INTEGER) * 1000)")
			out = append(out, rewritten)
			continue
		}
		if strings.HasPrefix(upper, "INSERT INTO") {
			// Replace MySQL `ON DUPLICATE KEY UPDATE ...` with SQLite `ON CONFLICT DO NOTHING`
			if idx := strings.Index(upper, "ON DUPLICATE KEY UPDATE"); idx != -1 {
				out = append(out, strings.TrimSpace(stmt[:idx])+" ON CONFLICT DO NOTHING")
			} else {
				out = append(out, stmt)
			}
			continue
		}
		if m := createTableHeadRe.FindStringSubmatch(stmt); m != nil {
			tableName := m[1]
			tblSQL, idxSQLs, err := convertCreateTableToSQLite(tableName, stmt)
			if err != nil {
				return nil, err
			}
			out = append(out, tblSQL)
			indexStmts = append(indexStmts, idxSQLs...)
			continue
		}
		out = append(out, stmt)
	}
	out = append(out, indexStmts...)
	return out, nil
}

func convertCreateTableToSQLite(tableName, stmt string) (string, []string, error) {
	openParen := strings.IndexByte(stmt, '(')
	closeParen := findMatchingParen(stmt, openParen)
	if openParen == -1 || closeParen == -1 {
		return "", nil, fmt.Errorf("malformed CREATE TABLE for %s", tableName)
	}
	inner := stmt[openParen+1 : closeParen]
	items := splitTopLevelComma(inner)

	// Pre-scan whether PRIMARY KEY (`col`) is single-column so `AUTO_INCREMENT` maps cleanly to `INTEGER PRIMARY KEY AUTOINCREMENT`
	singlePKCol := ""
	for _, it := range items {
		trim := strings.TrimSpace(it)
		up := strings.ToUpper(trim)
		if strings.HasPrefix(up, "PRIMARY KEY") {
			pOpen := strings.IndexByte(trim, '(')
			pClose := strings.LastIndexByte(trim, ')')
			if pOpen != -1 && pClose > pOpen {
				cols := splitTopLevelComma(trim[pOpen+1 : pClose])
				if len(cols) == 1 {
					singlePKCol = strings.Trim(strings.TrimSpace(cols[0]), "`")
				}
			}
		}
	}

	var keptDefs []string
	var extraIndexes []string
	autoIncHandledInline := false

	for idx, rawItem := range items {
		item := strings.TrimSpace(stripColumnComment(rawItem))
		if item == "" {
			continue
		}
		up := strings.ToUpper(item)

		if strings.HasPrefix(up, "PRIMARY KEY") {
			if autoIncHandledInline {
				continue
			}
			pOpen := strings.IndexByte(item, '(')
			pClose := strings.LastIndexByte(item, ')')
			if pOpen != -1 && pClose > pOpen {
				cleanedCols := indexPrefixLenRe.ReplaceAllString(item[pOpen+1:pClose], "$1")
				keptDefs = append(keptDefs, "PRIMARY KEY ("+cleanedCols+")")
			} else {
				keptDefs = append(keptDefs, item)
			}
			continue
		}

		if strings.HasPrefix(up, "UNIQUE KEY ") || strings.HasPrefix(up, "UNIQUE INDEX ") {
			idxSQL := buildSQLiteIndex(tableName, item, true, idx)
			if idxSQL != "" {
				extraIndexes = append(extraIndexes, idxSQL)
			}
			continue
		}

		if strings.HasPrefix(up, "KEY ") || strings.HasPrefix(up, "INDEX ") || strings.HasPrefix(up, "FULLTEXT ") {
			if strings.HasPrefix(up, "FULLTEXT ") {
				continue
			}
			idxSQL := buildSQLiteIndex(tableName, item, false, idx)
			if idxSQL != "" {
				extraIndexes = append(extraIndexes, idxSQL)
			}
			continue
		}

		if strings.HasPrefix(up, "CONSTRAINT ") {
			keptDefs = append(keptDefs, item)
			continue
		}

		// Column definition
		colDef := item
		colDef = idempGenRe.ReplaceAllString(
			colDef,
			"idempotency_key GLOB '[0-9]*:[0-9]*:[0-9]*' THEN ('WORKITEM:' || idempotency_key)",
		)
		colDef = onUpdateNowRe.ReplaceAllString(colDef, "")
		colDef = currentTSPrecRe.ReplaceAllString(colDef, "CURRENT_TIMESTAMP")
		colDef = datetimePrecRe.ReplaceAllString(colDef, "TEXT")
		colDef = timestampPrecRe.ReplaceAllString(colDef, "TEXT")
		colDef = charSetCollateRe.ReplaceAllString(colDef, "")
		colDef = collateOnlyRe.ReplaceAllString(colDef, "")
		colDef = unsignedRe.ReplaceAllString(colDef, "$1")
		colDef = intTypesRe.ReplaceAllString(colDef, "INTEGER")

		colName := extractLeadingIdentifier(colDef)
		if strings.Contains(strings.ToUpper(colDef), "AUTO_INCREMENT") {
			colDef = regexp.MustCompile(`(?i)\s+AUTO_INCREMENT\b`).ReplaceAllString(colDef, "")
			if singlePKCol != "" && strings.EqualFold(colName, singlePKCol) {
				// Replace leading `<col> INTEGER ...` with `<col> INTEGER PRIMARY KEY AUTOINCREMENT`
				colDef = "`" + colName + "` INTEGER PRIMARY KEY AUTOINCREMENT"
				autoIncHandledInline = true
			}
		}

		keptDefs = append(keptDefs, colDef)
	}

	sqlOut := fmt.Sprintf("CREATE TABLE IF NOT EXISTS `%s` (\n  %s\n)", tableName, strings.Join(keptDefs, ",\n  "))
	return sqlOut, extraIndexes, nil
}

func buildSQLiteIndex(tableName, clause string, unique bool, seq int) string {
	pOpen := strings.IndexByte(clause, '(')
	pClose := strings.LastIndexByte(clause, ')')
	if pOpen == -1 || pClose <= pOpen {
		return ""
	}
	head := strings.TrimSpace(clause[:pOpen])
	parts := strings.Fields(head)
	rawName := fmt.Sprintf("idx_%d", seq)
	if len(parts) >= 2 {
		rawName = strings.Trim(parts[len(parts)-1], "`")
	}
	idxName := fmt.Sprintf("%s__%s", tableName, rawName)
	cols := indexPrefixLenRe.ReplaceAllString(clause[pOpen+1:pClose], "$1")
	u := ""
	if unique {
		u = "UNIQUE "
	}
	return fmt.Sprintf("CREATE %sINDEX IF NOT EXISTS `%s` ON `%s` (%s)", u, idxName, tableName, cols)
}

func extractLeadingIdentifier(def string) string {
	s := strings.TrimSpace(def)
	if strings.HasPrefix(s, "`") {
		end := strings.IndexByte(s[1:], '`')
		if end != -1 {
			return s[1 : 1+end]
		}
	}
	fields := strings.Fields(s)
	if len(fields) > 0 {
		return strings.Trim(fields[0], "`")
	}
	return ""
}

// stripColumnComment removes `COMMENT '...'` clauses outside nested strings accurately.
func stripColumnComment(item string) string {
	var out strings.Builder
	inSingle := false
	inBacktick := false
	for i := 0; i < len(item); i++ {
		ch := item[i]
		if inSingle {
			out.WriteByte(ch)
			if ch == '\\' && i+1 < len(item) {
				i++
				out.WriteByte(item[i])
			} else if ch == '\'' && i+1 < len(item) && item[i+1] == '\'' {
				i++
				out.WriteByte('\'')
			} else if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inBacktick {
			out.WriteByte(ch)
			if ch == '`' {
				inBacktick = false
			}
			continue
		}
		if ch == '`' {
			inBacktick = true
			out.WriteByte(ch)
			continue
		}
		if ch == '\'' {
			inSingle = true
			out.WriteByte(ch)
			continue
		}
		// Match word boundary COMMENT '...'
		if (i == 0 || isSpaceOrParen(item[i-1])) && len(item)-i >= 8 && strings.EqualFold(item[i:i+7], "COMMENT") && isSpaceOrQuote(item[i+7]) {
			j := i + 7
			for j < len(item) && (item[j] == ' ' || item[j] == '\t') {
				j++
			}
			if j < len(item) && item[j] == '\'' {
				j++
				for j < len(item) {
					if item[j] == '\\' && j+1 < len(item) {
						j += 2
						continue
					}
					if item[j] == '\'' && j+1 < len(item) && item[j+1] == '\'' {
						j += 2
						continue
					}
					if item[j] == '\'' {
						j++
						break
					}
					j++
				}
				i = j - 1
				continue
			}
		}
		out.WriteByte(ch)
	}
	return out.String()
}

func isSpaceOrParen(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == ')' }
func isSpaceOrQuote(b byte) bool { return b == ' ' || b == '\t' || b == '\'' }

func findMatchingParen(s string, openIdx int) int {
	if openIdx < 0 || openIdx >= len(s) || s[openIdx] != '(' {
		return -1
	}
	depth := 0
	inSingle := false
	inBacktick := false
	for i := openIdx; i < len(s); i++ {
		ch := s[i]
		if inSingle {
			if ch == '\\' && i+1 < len(s) {
				i++
			} else if ch == '\'' && i+1 < len(s) && s[i+1] == '\'' {
				i++
			} else if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inBacktick {
			if ch == '`' {
				inBacktick = false
			}
			continue
		}
		switch ch {
		case '\'':
			inSingle = true
		case '`':
			inBacktick = true
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func splitTopLevelComma(s string) []string {
	var parts []string
	var cur strings.Builder
	depth := 0
	inSingle := false
	inBacktick := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inSingle {
			cur.WriteByte(ch)
			if ch == '\\' && i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
			} else if ch == '\'' && i+1 < len(s) && s[i+1] == '\'' {
				i++
				cur.WriteByte('\'')
			} else if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inBacktick {
			cur.WriteByte(ch)
			if ch == '`' {
				inBacktick = false
			}
			continue
		}
		switch ch {
		case '\'':
			inSingle = true
			cur.WriteByte(ch)
		case '`':
			inBacktick = true
			cur.WriteByte(ch)
		case '(':
			depth++
			cur.WriteByte(ch)
		case ')':
			depth--
			cur.WriteByte(ch)
		case ',':
			if depth == 0 {
				parts = append(parts, cur.String())
				cur.Reset()
				continue
			}
			cur.WriteByte(ch)
		default:
			cur.WriteByte(ch)
		}
	}
	if strings.TrimSpace(cur.String()) != "" {
		parts = append(parts, cur.String())
	}
	return parts
}

func truncateSQL(s string) string {
	if len(s) <= 320 {
		return s
	}
	return s[:320] + "..."
}
