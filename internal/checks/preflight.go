package checks

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/mAmineChniti/shakedown/internal/engine"
)

// DataSafety is the pre-flight check: it scans migration statements for
// operations that can lose data or fail on existing rows, and counts the
// actual affected rows against the scratch database.
type DataSafety struct {
	Dialect engine.Dialect
}

func (d DataSafety) Name() string { return "data-safety" }

var (
	reIFEXISTS   = regexp.MustCompile(`(?i)^IF\s+EXISTS\s+`)
	reAlterType  = regexp.MustCompile(`(?i)\bTYPE\s+(.+?)(?:\s+USING\b|\s+COLLATE\b|$)`)
	reVarcharLen = regexp.MustCompile(`(?i)^(?:n?var)?char2?(?:acter)?\s*(?:varying)?\s*\(\s*(\d+)\s*\)`)
	reAlgorithm  = regexp.MustCompile(`(?i)ALGORITHM\s*=\s*(\w+)`)
	reFK         = regexp.MustCompile(`(?i)FOREIGN\s+KEY\s*\(([^)]+)\)\s*REFERENCES\s+(\S+)\s*\(([^)]+)\)`)
)

// Analyze implements PreCheck.
func (d DataSafety) Analyze(ctx context.Context, sess Session, statements []string) []Finding {
	vars := map[string]string{}
	var out []Finding
	for i, stmt := range statements {
		scanAssignments(stmt, vars)
		for _, f := range d.analyzeStatement(ctx, sess, Normalize(stmt), vars, 0) {
			if f.Statement == 0 {
				f.Statement = i + 1
			}
			out = append(out, f)
		}
	}
	return out
}

func (d DataSafety) analyzeStatement(ctx context.Context, sess Session, stmt string, vars map[string]string, depth int) []Finding {
	toks := lexSQL(stmt)
	if len(toks) == 0 {
		return nil
	}
	switch {
	case isKw(toks[0], "DROP") && len(toks) > 1 && isKw(toks[1], "TABLE"):
		return d.dropNames(ctx, sess, stmt, toks, 2, "CASCADE", "RESTRICT")
	case isKw(toks[0], "TRUNCATE"):
		i := 1
		if len(toks) > 1 && isKw(toks[1], "TABLE") {
			i = 2
		}
		return d.dropNames(ctx, sess, stmt, toks, i, "RESTART", "CASCADE", "RESTRICT")
	case isKw(toks[0], "CREATE"):
		if len(toks) > 1 && isKw(toks[1], "TABLE") {
			return d.analyzeCreateTable(ctx, sess, stmt, toks)
		}
		// Stored routine definitions carry a body we can still inspect for
		// dynamic SQL; fall through to the extraction block below.
		if createDefinesRoutine(toks) {
			break
		}
		return d.analyzeCreateIndexToks(ctx, sess, stmt, toks)
	case isKw(toks[0], "ALTER") && len(toks) > 1 && isKw(toks[1], "TABLE"):
		return d.analyzeAlterTable(ctx, sess, stmt, toks)
	case isKw(toks[0], "DELETE"):
		return d.analyzeDelete(ctx, sess, stmt, toks)
	case isKw(toks[0], "UPDATE"):
		return d.analyzeUpdate(ctx, sess, stmt, toks)
	}
	// Stored routine calls: read the body from the catalog when possible and
	// probe the statements inside it. The body is not visible in the
	// migration file, so this is the only way to inspect its data effects.
	if depth < 2 {
		if name, ok := routineCallName(d.Dialect, stmt); ok {
			if body, ok := routineBodyFunc(ctx, sess, name); ok {
				var out []Finding
				bodyVars := cloneVars(vars)
				for _, innerStmt := range SplitStatements(body) {
					scanAssignments(innerStmt, bodyVars)
					for _, f := range d.analyzeStatement(ctx, sess, Normalize(innerStmt), bodyVars, depth+1) {
						if f.Evidence != "" {
							f.Evidence = "routine " + name + ": " + f.Evidence
						} else {
							f.Evidence = "routine " + name + " body"
						}
						out = append(out, f)
					}
				}
				return out
			}
		}
	}
	// Dynamic execution with literal SQL: probe the generated statements.
	if depth < 2 && hasDynamicKeyword(stmt) {
		if inners, _ := extractDynamicSQL(stmt, vars); len(inners) > 0 {
			var out []Finding
			for _, inner := range inners {
				for _, innerStmt := range SplitStatements(inner) {
					for _, f := range d.analyzeStatement(ctx, sess, Normalize(innerStmt), vars, depth+1) {
						if f.Evidence != "" {
							f.Evidence = "dynamic SQL: " + f.Evidence
						} else {
							f.Evidence = "dynamic SQL literal"
						}
						out = append(out, f)
					}
				}
			}
			return out
		}
	}
	return nil
}

// createDefinesRoutine reports whether toks start a CREATE statement that
// defines a stored routine, allowing its body to be scanned for dynamic SQL.
func createDefinesRoutine(toks []sqlTok) bool {
	i := 1
	for i < len(toks) && (isKw(toks[i], "OR") || isKw(toks[i], "REPLACE")) {
		i++
	}
	if i >= len(toks) {
		return false
	}
	switch strings.ToUpper(toks[i].text) {
	case "PROCEDURE", "FUNCTION", "TRIGGER", "PACKAGE":
		return true
	}
	return false
}

// analyzeAlterTable extracts the table name token and hands the remaining
// action text to analyzeAlterAction.
func (d DataSafety) analyzeAlterTable(ctx context.Context, sess Session, stmt string, toks []sqlTok) []Finding {
	i := 2
	if i+1 < len(toks) && isKw(toks[i], "IF") && isKw(toks[i+1], "EXISTS") {
		i += 2
	}
	if i < len(toks) && isKw(toks[i], "ONLY") {
		i++
	}
	if i >= len(toks) {
		return nil
	}
	table := toks[i].text
	var out []Finding
	for _, action := range splitActions(stmt[toks[i].end:]) {
		out = append(out, d.analyzeAlterAction(ctx, sess, table, action)...)
	}
	return out
}

// dropNames probes row counts for the table names in a DROP TABLE or
// TRUNCATE statement. Name tokens run until a tail keyword (CASCADE,
// RESTRICT, RESTART) or end of statement.
func (d DataSafety) dropNames(ctx context.Context, sess Session, stmt string, toks []sqlTok, i int, tails ...string) []Finding {
	if i+1 < len(toks) && isKw(toks[i], "IF") && isKw(toks[i+1], "EXISTS") {
		i += 2
	}
	start := -1
	end := -1
	for ; i < len(toks); i++ {
		for _, t := range tails {
			if isKw(toks[i], t) {
				goto done
			}
		}
		if start < 0 {
			start = toks[i].start
		}
		end = toks[i].end
	}
done:
	if start < 0 {
		return nil
	}
	var out []Finding
	for _, t := range splitNameList(stmt[start:end]) {
		out = append(out, d.dropProbe(ctx, sess, t)...)
	}
	return out
}

// analyzeCreateIndexToks handles CREATE [UNIQUE] INDEX [CONCURRENTLY]
// [IF NOT EXISTS] name ON table (cols) — extracting the index name and
// table expression for analyzeCreateIndex.
func (d DataSafety) analyzeCreateIndexToks(ctx context.Context, sess Session, stmt string, toks []sqlTok) []Finding {
	i := 1
	isUnique, hasConcurrently := false, false
	if i < len(toks) && isKw(toks[i], "UNIQUE") {
		isUnique = true
		i++
	}
	if i >= len(toks) || !isKw(toks[i], "INDEX") {
		return nil
	}
	i++
	if i < len(toks) && isKw(toks[i], "CONCURRENTLY") {
		hasConcurrently = true
		i++
	}
	if i+2 < len(toks) && isKw(toks[i], "IF") && isKw(toks[i+1], "NOT") && isKw(toks[i+2], "EXISTS") {
		i += 3
	}
	if i >= len(toks) {
		return nil
	}
	idxName := toks[i].text
	i++
	if i >= len(toks) || !isKw(toks[i], "ON") {
		return nil
	}
	i++
	if i >= len(toks) {
		return nil
	}
	// Table expression runs from here to the first '(' (the column list).
	tableStart := toks[i].start
	paren := strings.Index(stmt[tableStart:], "(")
	if paren < 0 {
		return nil
	}
	tableExpr := strings.TrimSpace(stmt[tableStart : tableStart+paren])
	// Strip an optional access-method clause: ON t USING btree (cols).
	if i := indexOfWord(tableExpr, "USING"); i >= 0 {
		tableExpr = strings.TrimSpace(tableExpr[:i])
	}

	var out []Finding
	if isUnique {
		if cols := indexColumns(stmt); cols != "" {
			dupSQL := fmt.Sprintf(
				`SELECT count(*) FROM (SELECT 1 FROM %s GROUP BY %s HAVING count(*) > 1) d`,
				q(d.Dialect, tableExpr), cols)
			if n, err := probe(ctx, sess, dupSQL); err == nil && n > 0 {
				out = append(out, finding(Critical,
					fmt.Sprintf("unique index %s will fail: %d duplicate groups exist", idxName, n),
					fmt.Sprintf("duplicate groups = %d", n),
					"deduplicate before creating the unique index"))
			}
		}
	}
	if d.Dialect == engine.Postgres && !hasConcurrently {
		out = append(out, finding(Warning,
			fmt.Sprintf("CREATE INDEX %s takes a SHARE lock that blocks writes for the build duration", idxName),
			"no CONCURRENTLY in statement",
			"use CREATE INDEX CONCURRENTLY (outside a transaction block)"))
	} else if d.Dialect == engine.MySQL {
		out = append(out, finding(Info,
			fmt.Sprintf("CREATE INDEX %s builds under a metadata lock that blocks writes", idxName),
			"MySQL has no CREATE INDEX CONCURRENTLY; expect brief blocking",
			"on large tables prefer gh-ost/pt-osc online schema change tools"))
	}
	return out
}

// sqlTok is a whitespace-delimited token with byte offsets into the
// source statement. Quoted spans stay intact; comments are skipped.
type sqlTok struct {
	text       string
	start, end int
}

// lexSQL tokenizes a normalized statement: whitespace-separated tokens,
// quote-aware ('...', "...", `...`), comment-skipping (-- and /* */).
func lexSQL(s string) []sqlTok {
	var toks []sqlTok
	i, n := 0, len(s)
	for i < n {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			i++
		case c == '-' && i+1 < n && s[i+1] == '-':
			for i < n && s[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && s[i+1] == '*':
			j := i + 2
			for j+1 < n && (s[j] != '*' || s[j+1] != '/') {
				j++
			}
			if j+1 < n {
				j += 2
			} else {
				j = n
			}
			i = j
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			for j < n {
				if s[j] == c {
					if c == '\'' && j+1 < n && s[j+1] == '\'' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			toks = append(toks, sqlTok{s[i:j], i, j})
			i = j
		default:
			j := i
			for j < n && !strings.ContainsRune(" \t\n\r\f", rune(s[j])) &&
				(s[j] != '-' || j+1 >= n || s[j+1] != '-') &&
				(s[j] != '/' || j+1 >= n || s[j+1] != '*') {
				j++
			}
			toks = append(toks, sqlTok{s[i:j], i, j})
			i = j
		}
	}
	return toks
}

func isKw(t sqlTok, kw string) bool { return strings.EqualFold(t.text, kw) }

// indexOfWord returns the byte offset of kw as a standalone word in s,
// or -1. Used to cut trailing clauses like USING btree from a table expr.
func indexOfWord(s, kw string) int {
	for i := 0; i+len(kw) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(kw)], kw) {
			before := i == 0 || s[i-1] == ' '
			after := i+len(kw) == len(s) || s[i+len(kw)] == ' '
			if before && after {
				return i
			}
		}
	}
	return -1
}

// ---- shared helpers ----

func splitActions(s string) []string {
	var out []string
	depth := 0
	start := 0
	inS, inD, inB := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inS:
			if c == '\'' {
				inS = false
			}
		case inD:
			if c == '"' {
				inD = false
			}
		case inB:
			if c == '`' {
				inB = false
			}
		case c == '\'':
			inS = true
		case c == '"':
			inD = true
		case c == '`':
			inB = true
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth == 0:
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	if t := strings.TrimSpace(s[start:]); t != "" {
		out = append(out, t)
	}
	return out
}

func splitNameList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		for _, kw := range []string{" CASCADE", " RESTRICT", " IF EXISTS"} {
			if strings.HasSuffix(strings.ToUpper(p), kw) {
				p = strings.TrimSpace(p[:len(p)-len(kw)])
			}
		}
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func probe(ctx context.Context, sess Session, sql string) (int64, error) {
	var n int64
	err := sess.DB.QueryRowContext(ctx, sql).Scan(&n)
	return n, err
}

func finding(sev Severity, msg, evidence, suggestion string) Finding {
	return Finding{Check: "data-safety", Severity: sev, Message: msg, Evidence: evidence, Suggestion: suggestion}
}

// q quotes a possibly-qualified name: schema.table stays qualified; every
// identifier part is dialect-quoted so embedded delimiters cannot leak.
func q(d engine.Dialect, name string) string {
	parts := strings.Split(name, ".")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		p = strings.Trim(p, `"`)
		p = strings.Trim(p, "`")
		p = strings.Trim(p, "[]")
		if p == "" {
			return name
		}
		out = append(out, engine.QuoteIdent(d, p))
	}
	return strings.Join(out, ".")
}

// ---- DROP / TRUNCATE ----

func (d DataSafety) dropProbe(ctx context.Context, sess Session, table string) []Finding {
	n, err := probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s", q(d.Dialect, table)))
	if err != nil {
		return []Finding{finding(Warning, "could not count rows in "+table,
			"probe error: "+err.Error(), "")}
	}
	sev := Info
	if n > 0 {
		sev = Critical
	}
	return []Finding{finding(sev,
		fmt.Sprintf("%s contains %d rows that will be permanently lost", table, n),
		fmt.Sprintf("count(*) = %d", n),
		"take a backup or verify the data is reproducible before shipping")}
}

// ---- CREATE INDEX ----

// indexColumns extracts the first parenthesized group from CREATE INDEX —
// the key column list.
func indexColumns(stmt string) string {
	i := strings.Index(stmt, "(")
	if i < 0 {
		return ""
	}
	depth := 0
	for j := i; j < len(stmt); j++ {
		switch stmt[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return stmt[i+1 : j]
			}
		}
	}
	return ""
}

// ---- ALTER TABLE actions ----

func (d DataSafety) analyzeAlterAction(ctx context.Context, sess Session, table, action string) []Finding {
	a := strings.TrimSpace(action)
	up := strings.ToUpper(a)

	switch {
	case strings.HasPrefix(up, "DROP COLUMN"):
		return d.dropColumnProbe(ctx, sess, table, a)
	case strings.HasPrefix(up, "ALTER COLUMN"):
		return d.alterColumnProbe(ctx, sess, table, a)
	case strings.HasPrefix(up, "MODIFY"), strings.HasPrefix(up, "CHANGE"):
		return d.modifyColumnProbe(ctx, sess, table, a)
	case strings.HasPrefix(up, "ADD COLUMN"):
		return d.addColumnProbe(ctx, sess, table, a)
	case d.Dialect == engine.MSSQL && strings.HasPrefix(up, "ADD ") && !isConstraintAction(up):
		// T-SQL: ALTER TABLE t ADD col type ... (no COLUMN keyword)
		return d.addColumnProbe(ctx, sess, table, "ADD COLUMN "+strings.TrimPrefix(a, "ADD "))
	case d.Dialect == engine.Oracle && strings.HasPrefix(up, "ADD ("):
		// Oracle: ALTER TABLE t ADD (col type, ...)
		inner := strings.TrimPrefix(a, "ADD")
		inner = strings.TrimSpace(inner)
		inner = strings.TrimPrefix(inner, "(")
		return d.addColumnProbe(ctx, sess, table, "ADD COLUMN "+inner)
	case strings.HasPrefix(up, "ALGORITHM=") || strings.Contains(up, " ALGORITHM="):
		return d.algorithmProbe(a)
	default:
		if isConstraintAction(up) {
			return d.addConstraintProbe(ctx, sess, table, a)
		}
	}
	return nil
}

func isConstraintAction(up string) bool {
	for _, p := range []string{"ADD CONSTRAINT", "ADD PRIMARY KEY", "ADD UNIQUE", "ADD CHECK", "ADD FOREIGN KEY"} {
		if strings.HasPrefix(up, p) {
			return true
		}
	}
	return false
}

func colName(rest string) string {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return ""
	}
	if rest[0] == '"' || rest[0] == '`' {
		q := rest[0]
		end := strings.Index(rest[1:], string(q))
		if end < 0 {
			return rest
		}
		return rest[:end+2]
	}
	fields := strings.Fields(rest)
	return fields[0]
}

func (d DataSafety) dropColumnProbe(ctx context.Context, sess Session, table, action string) []Finding {
	rest := strings.TrimSpace(action[len("DROP COLUMN"):])
	rest = reIFEXISTS.ReplaceAllString(rest, "")
	col := colName(rest)
	if col == "" {
		return nil
	}
	n, err := probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s WHERE %s IS NOT NULL",
		q(d.Dialect, table), q(d.Dialect, col)))
	if err != nil {
		return []Finding{finding(Info, "could not probe dropped column "+col,
			"probe error: "+err.Error(), "")}
	}
	sev := Info
	if n > 0 {
		sev = Warning
	}
	return []Finding{finding(sev,
		fmt.Sprintf("dropping column %s discards %d non-null values", col, n),
		fmt.Sprintf("non-null count = %d", n),
		"archive the column data first if it may be needed")}
}

// alterColumnProbe handles Postgres "ALTER COLUMN ..." actions.
func (d DataSafety) alterColumnProbe(ctx context.Context, sess Session, table, action string) []Finding {
	fields := strings.Fields(action)
	if len(fields) < 3 || !strings.EqualFold(fields[1], "COLUMN") {
		return nil
	}
	col := fields[2]
	rest := strings.Join(fields[3:], " ")
	up := strings.ToUpper(rest)

	if strings.HasPrefix(up, "SET NOT NULL") || strings.HasPrefix(up, "SET NOTNULL") {
		n, err := probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s WHERE %s IS NULL",
			q(d.Dialect, table), q(d.Dialect, col)))
		if err != nil {
			return nil
		}
		if n > 0 {
			return []Finding{finding(Critical,
				fmt.Sprintf("SET NOT NULL on %s.%s will fail: %d NULL rows", table, col, n),
				fmt.Sprintf("null count = %d", n),
				"backfill NULLs first, or add the constraint NOT VALID")}
		}
		return nil
	}

	newType := ""
	if m := reAlterType.FindStringSubmatch(rest); m != nil {
		newType = strings.TrimSpace(m[1])
	}
	if newType == "" {
		return nil
	}
	return d.typeChangeProbe(ctx, sess, table, col, newType)
}

// modifyColumnProbe handles MySQL "MODIFY col type ..." and
// "CHANGE old new type ..." actions.
func (d DataSafety) modifyColumnProbe(ctx context.Context, sess Session, table, action string) []Finding {
	fields := strings.Fields(action)
	up := strings.ToUpper(fields[0])
	if up == "CHANGE" {
		// CHANGE old_name new_name type ...
		if len(fields) < 4 {
			return nil
		}
	} else if len(fields) < 3 { // MODIFY col type ...
		return nil
	}
	var col, typePart string
	if up == "CHANGE" {
		col = fields[1] // probe the old name: values live under it pre-change
		typePart = strings.Join(fields[3:], " ")
	} else {
		col = fields[1]
		typePart = strings.Join(fields[2:], " ")
	}

	upType := strings.ToUpper(typePart)
	if strings.Contains(upType, "NOT NULL") {
		if !strings.Contains(upType, "DEFAULT") {
			if n, err := probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s", q(d.Dialect, table))); err == nil && n > 0 {
				return []Finding{finding(Critical,
					fmt.Sprintf("MODIFY %s.%s NOT NULL without DEFAULT will fail on a non-empty table", table, col),
					fmt.Sprintf("existing rows = %d", n),
					"backfill NULLs first or provide a DEFAULT")}
			}
		} else {
			// MySQL does not backfill existing NULLs on MODIFY ... DEFAULT.
			if n, err := probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s WHERE %s IS NULL",
				q(d.Dialect, table), q(d.Dialect, col))); err == nil && n > 0 {
				return []Finding{finding(Warning,
					fmt.Sprintf("%d NULL rows remain in %s.%s after MODIFY — NOT NULL may fail", n, table, col),
					fmt.Sprintf("null count = %d", n),
					"backfill NULLs before tightening nullability")}
			}
		}
	}

	newType := firstTypeToken(typePart)
	if newType == "" {
		return nil
	}
	return d.typeChangeProbe(ctx, sess, table, col, newType)
}

// firstTypeToken pulls the type out of a MODIFY/CHANGE tail, e.g.
// "varchar(50) NOT NULL DEFAULT 'x'" -> "varchar(50)".
func firstTypeToken(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	t := fields[0]
	up := strings.ToUpper(t)
	if up == "DOUBLE" && len(fields) > 1 && strings.EqualFold(fields[1], "precision") {
		return "double precision"
	}
	if (up == "CHARACTER" || up == "NATIONAL") && len(fields) > 1 {
		return t + " " + fields[1]
	}
	return t
}

// algorithmProbe reports on MySQL ALGORITHM= clauses: COPY rebuilds the
// whole table under an exclusive lock; INPLACE/INSTANT are online-ish.
func (d DataSafety) algorithmProbe(action string) []Finding {
	m := reAlgorithm.FindStringSubmatch(action)
	if m == nil {
		return nil
	}
	alg := strings.ToUpper(m[1])
	switch alg {
	case "COPY":
		return []Finding{finding(Warning,
			"ALGORITHM=COPY forces a full table rebuild under an exclusive metadata lock",
			"ALGORITHM=COPY in statement",
			"prefer ALGORITHM=INPLACE or INSTANT where supported; on huge tables use gh-ost/pt-osc")}
	case "INPLACE":
		return []Finding{finding(Info,
			"ALGORITHM=INPLACE rebuilds in place; still holds metadata locks during the operation",
			"ALGORITHM=INPLACE in statement", "")}
	case "INSTANT":
		return nil
	default:
		return []Finding{finding(Info,
			fmt.Sprintf("ALGORITHM=%s: MySQL chooses; may fall back to COPY on unsupported operations", alg),
			"ALGORITHM="+alg+" in statement",
			"pin ALGORITHM=INPLACE to avoid surprise table rebuilds")}
	}
}

func (d DataSafety) addColumnProbe(ctx context.Context, sess Session, table, action string) []Finding {
	up := strings.ToUpper(action)
	fields := strings.Fields(action)
	if len(fields) < 3 {
		return nil
	}
	idx := 2
	if strings.EqualFold(fields[idx], "IF") {
		idx += 3
	}
	if idx >= len(fields) {
		return nil
	}
	col := fields[idx]

	// Inline CHECK on the new column (e.g. SQLite ADD COLUMN ... CHECK
	// (other_col > 0)): existing rows receive NULL for the new column, so
	// probe them with the new column substituted by NULL. A CHECK that
	// the existing rows violate will fail (or silently reject) the change
	// on engines that validate it.
	if expr, ok := parenAfterKeyword(action, reCheckKw); ok {
		probeExpr := replaceIdentWord(expr, col, "NULL")
		if n, err := checkViolationCount(ctx, sess, d.Dialect, table, probeExpr); err == nil && n > 0 {
			return []Finding{finding(Critical,
				fmt.Sprintf("CHECK constraint on new column %s.%s is violated by %d existing rows", table, col, n),
				fmt.Sprintf("violating rows = %d", n),
				"fix the data or relax the CHECK expression")}
		}
	}

	if !strings.Contains(up, "NOT NULL") {
		return nil
	}
	if strings.Contains(up, "DEFAULT") {
		return nil
	}
	if n, err := probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s", q(d.Dialect, table))); err == nil && n > 0 {
		return []Finding{finding(Critical,
			fmt.Sprintf("ADD COLUMN %s NOT NULL without DEFAULT will fail on a non-empty table", col),
			fmt.Sprintf("existing rows = %d", n),
			"add the column nullable, backfill, then SET NOT NULL — or provide a DEFAULT")}
	}
	return nil
}

var (
	reCheckKw  = regexp.MustCompile(`(?i)\bCHECK\s*\(`)
	reUniqueKw = regexp.MustCompile(`(?i)\bUNIQUE\b`)
	reRefKw    = regexp.MustCompile(`(?i)\bREFERENCES\s+(\S+?)\s*\(([^)]+)\)`)
	rePKKw     = regexp.MustCompile(`(?i)\bPRIMARY\s+KEY\b`)
)

// parenAfterKeyword returns the contents of the first parenthesized group
// following a keyword match, e.g. the expression in "CHECK (x > 0)".
func parenAfterKeyword(s string, re *regexp.Regexp) (string, bool) {
	loc := re.FindStringIndex(s)
	if loc == nil {
		return "", false
	}
	expr := firstParen(s[loc[0]:])
	return expr, expr != ""
}

// replaceIdentWord replaces whole-word occurrences of ident (quoted or
// bare) in expr with repl.
func replaceIdentWord(expr, ident, repl string) string {
	bare := strings.Trim(ident, "\x22\x60[]")
	expr = strings.ReplaceAll(expr, ident, repl)
	re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(bare) + `\b`)
	return re.ReplaceAllString(expr, repl)
}

// typeChangeProbe checks whether existing values survive a type change.
func (d DataSafety) typeChangeProbe(ctx context.Context, sess Session, table, col, newType string) []Finding {
	if m := reVarcharLen.FindStringSubmatch(newType); m != nil {
		// lengthExpr renders a full-length text form per dialect:
		// bare CHAR casts truncate to char(1) on Postgres.
		lengthExpr := fmt.Sprintf("length(%s::text)", q(d.Dialect, col))
		switch d.Dialect {
		case engine.MySQL:
			lengthExpr = fmt.Sprintf("CHAR_LENGTH(CAST(%s AS CHAR))", q(d.Dialect, col))
		case engine.SQLite:
			lengthExpr = fmt.Sprintf("length(CAST(%s AS TEXT))", q(d.Dialect, col))
		case engine.MSSQL:
			lengthExpr = fmt.Sprintf("LEN(CAST(%s AS NVARCHAR(MAX)))", q(d.Dialect, col))
		case engine.Oracle:
			lengthExpr = fmt.Sprintf("LENGTH(TO_CHAR(%s))", q(d.Dialect, col))
		}
		if n, err := probe(ctx, sess,
			fmt.Sprintf("SELECT count(*) FROM %s WHERE %s IS NOT NULL AND %s > %s",
				q(d.Dialect, table), q(d.Dialect, col), lengthExpr, m[1])); err == nil && n > 0 {
			return []Finding{finding(Critical,
				fmt.Sprintf("type change to %s will fail or truncate: %d values exceed length %s", newType, n, m[1]),
				fmt.Sprintf("over-length count = %d", n),
				"widen the column or clean the data first")}
		}
	}

	nonNull, err := probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s WHERE %s IS NOT NULL",
		q(d.Dialect, table), q(d.Dialect, col)))
	if err != nil {
		return nil
	}
	castSQL := fmt.Sprintf(`SELECT count(*) FROM (SELECT %s AS v FROM %s WHERE %s IS NOT NULL) s`,
		castExpr(d.Dialect, col, newType), q(d.Dialect, table), q(d.Dialect, col))
	if _, err := probe(ctx, sess, castSQL); err != nil {
		return []Finding{finding(Critical,
			fmt.Sprintf("type change on %s.%s to %s will fail on existing data", table, col, newType),
			"cast probe error: "+err.Error(),
			"add a USING/CONVERT clause that safely converts values, or clean data first")}
	}
	if nonNull > 0 {
		return []Finding{finding(Info,
			fmt.Sprintf("type change on %s.%s to %s: all %d non-null values cast cleanly", table, col, newType, nonNull),
			fmt.Sprintf("non-null count = %d", nonNull), "")}
	}
	return nil
}

// castExpr renders a dialect-appropriate cast of a column to a type.
func castExpr(d engine.Dialect, col, typ string) string {
	c := q(d, col)
	if d == engine.MySQL {
		return fmt.Sprintf("CAST(%s AS %s)", c, mysqlCastType(typ))
	}
	if d == engine.SQLite {
		return fmt.Sprintf("CAST(%s AS %s)", c, sqliteCastType(typ))
	}
	if d == engine.MSSQL {
		return fmt.Sprintf("CAST(%s AS %s)", c, typ)
	}
	if d == engine.Oracle {
		return fmt.Sprintf("CAST(%s AS %s)", c, oracleCastType(typ))
	}
	return fmt.Sprintf("(%s)::%s", c, typ)
}

// sqliteCastType maps common type spellings to CAST-compatible forms.
func sqliteCastType(t string) string {
	u := strings.ToUpper(strings.TrimSpace(t))
	switch {
	case strings.Contains(u, "INT"):
		return "INTEGER"
	case strings.Contains(u, "REAL") || strings.Contains(u, "FLOA") || strings.Contains(u, "DOUB"):
		return "REAL"
	case strings.Contains(u, "BLOB"):
		return "BLOB"
	default:
		return "TEXT"
	}
}

// mysqlCastType maps common type spellings to CAST-compatible forms.
func mysqlCastType(t string) string {
	u := strings.ToUpper(strings.TrimSpace(t))
	switch {
	case strings.HasPrefix(u, "VARCHAR") || strings.HasPrefix(u, "CHAR"):
		return t
	case strings.HasPrefix(u, "INT"):
		return "SIGNED"
	case strings.HasPrefix(u, "BIGINT"):
		return "SIGNED"
	case strings.HasPrefix(u, "DECIMAL") || strings.HasPrefix(u, "NUMERIC"):
		return "DECIMAL(65,30)"
	case strings.HasPrefix(u, "DOUBLE") || strings.HasPrefix(u, "FLOAT"):
		return "DOUBLE"
	case strings.HasPrefix(u, "DATE"):
		return "DATE"
	case strings.HasPrefix(u, "DATETIME") || strings.HasPrefix(u, "TIMESTAMP"):
		return "DATETIME"
	case strings.HasPrefix(u, "TIME"):
		return "TIME"
	case strings.HasPrefix(u, "TEXT"):
		return "CHAR"
	default:
		return t
	}
}

// oracleCastType maps common type spellings to CAST-compatible Oracle
// forms (Oracle CAST accepts its own type names; we normalize the few
// cross-dialect spellings).
func oracleCastType(t string) string {
	u := strings.ToUpper(strings.TrimSpace(t))
	switch {
	case strings.HasPrefix(u, "VARCHAR") || strings.HasPrefix(u, "NVARCHAR") || strings.HasPrefix(u, "CHAR"):
		if strings.HasPrefix(u, "VARCHAR") {
			return "VARCHAR2" + strings.TrimPrefix(t, t[:len("varchar")])
		}
		return t
	case strings.HasPrefix(u, "INT"):
		return "NUMBER"
	case strings.HasPrefix(u, "BIGINT"):
		return "NUMBER"
	case strings.HasPrefix(u, "DECIMAL") || strings.HasPrefix(u, "NUMERIC"):
		return t
	case strings.HasPrefix(u, "DOUBLE") || strings.HasPrefix(u, "FLOAT"):
		return "BINARY_DOUBLE"
	case strings.HasPrefix(u, "DATE"):
		return "DATE"
	case strings.HasPrefix(u, "TIME"):
		return "TIMESTAMP"
	case strings.HasPrefix(u, "TEXT") || strings.HasPrefix(u, "JSON"):
		return "CLOB"
	default:
		return t
	}
}

// ---- constraints ----

func (d DataSafety) addConstraintProbe(ctx context.Context, sess Session, table, action string) []Finding {
	up := strings.ToUpper(action)
	notValid := d.Dialect == engine.Postgres && strings.Contains(up, "NOT VALID")

	switch {
	case strings.Contains(up, "UNIQUE") || strings.Contains(up, "PRIMARY KEY"):
		cols := firstParen(action)
		if cols == "" {
			return nil
		}
		dupSQL := fmt.Sprintf(
			`SELECT count(*) FROM (SELECT 1 FROM %s GROUP BY %s HAVING count(*) > 1) d`,
			q(d.Dialect, table), cols)
		n, err := probe(ctx, sess, dupSQL)
		if err != nil {
			return []Finding{finding(Info,
				"could not probe duplicate groups for uniqueness constraint",
				"probe error: "+err.Error(), "")}
		}
		if n > 0 {
			sev := Critical
			if notValid {
				sev = Warning
			}
			return []Finding{finding(sev,
				fmt.Sprintf("new uniqueness constraint on %s will fail: %d duplicate groups", table, n),
				fmt.Sprintf("duplicate groups = %d", n),
				"deduplicate first, or add NOT VALID then VALIDATE CONSTRAINT")}
		}
	case strings.Contains(up, "CHECK"):
		expr := firstParen(action)
		if expr == "" {
			return nil
		}
		n, err := probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s WHERE NOT (%s)",
			q(d.Dialect, table), expr))
		if err != nil {
			return []Finding{finding(Info,
				"could not evaluate CHECK expression against existing rows",
				"probe error: "+err.Error(), "")}
		}
		if n > 0 {
			sev := Critical
			if notValid {
				sev = Warning
			}
			return []Finding{finding(sev,
				fmt.Sprintf("CHECK constraint on %s is violated by %d rows", table, n),
				fmt.Sprintf("violating rows = %d", n),
				"fix the data or relax the constraint")}
		}
	case strings.Contains(up, "FOREIGN KEY"):
		m := reFK.FindStringSubmatch(action)
		if m == nil {
			return []Finding{finding(Info,
				"unparsed FK on "+table+" — orphan check skipped",
				"unsupported FK shape", "")}
		}
		cols := splitCols(m[1])
		refCols := splitCols(m[3])
		if len(cols) == 0 || len(cols) != len(refCols) {
			return nil
		}
		n, err := orphanCount(ctx, sess, d.Dialect, table, cols, strings.TrimSpace(m[2]), refCols)
		if err != nil {
			return nil
		}
		if n > 0 {
			sev := Critical
			if notValid {
				sev = Warning
			}
			suggestion := "clean orphans first"
			if notValid {
				suggestion += ", or plan a two-step NOT VALID rollout"
			}
			return []Finding{finding(sev,
				fmt.Sprintf("foreign key on %s (%s) has %d orphan rows", table, strings.Join(cols, ", "), n),
				fmt.Sprintf("orphan rows = %d", n), suggestion)}
		}
	}
	return nil
}

// orphanCount counts child rows whose FK values (single or composite) have
// no matching parent row.
func orphanCount(ctx context.Context, sess Session, d engine.Dialect, table string, cols []string, refTable string, refCols []string) (int64, error) {
	var conds, pairs strings.Builder
	for i, c := range cols {
		conds.WriteString("t.")
		conds.WriteString(q(d, c))
		conds.WriteString(" IS NOT NULL AND ")
		if i > 0 {
			pairs.WriteString(" AND ")
		}
		fmt.Fprintf(&pairs, "r.%s = t.%s", q(d, refCols[i]), q(d, c))
	}
	sql := fmt.Sprintf(
		`SELECT count(*) FROM %s t WHERE %sNOT EXISTS (SELECT 1 FROM %s r WHERE %s)`,
		q(d, table), conds.String(), q(d, refTable), pairs.String())
	return probe(ctx, sess, sql)
}

func splitCols(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// dupGroupCount counts duplicate groups for a column list on a table.
func dupGroupCount(ctx context.Context, sess Session, d engine.Dialect, table string, cols string) (int64, error) {
	return probe(ctx, sess, fmt.Sprintf(
		`SELECT count(*) FROM (SELECT 1 FROM %s GROUP BY %s HAVING count(*) > 1) d`,
		q(d, table), cols))
}

// checkViolationCount counts rows where expr is false (not true).
func checkViolationCount(ctx context.Context, sess Session, d engine.Dialect, table, expr string) (int64, error) {
	return probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s WHERE NOT (%s)", q(d, table), expr))
}

// firstParen returns the contents of the first parenthesized group.
func firstParen(s string) string {
	i := strings.Index(s, "(")
	if i < 0 {
		return ""
	}
	depth := 0
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[i+1 : j]
			}
		}
	}
	return ""
}

// ---- CREATE TABLE inline constraints ----

// analyzeCreateTable probes inline CHECK/UNIQUE/PRIMARY KEY/FOREIGN KEY
// constraints declared in a CREATE TABLE against rows the target table
// already holds (e.g. CREATE TABLE IF NOT EXISTS recreating an existing
// table shape, or a table-rebuild script). A brand-new table holds no rows
// yet, so its inline constraints cannot be violated by existing data and
// the probe is skipped when the table does not exist.
func (d DataSafety) analyzeCreateTable(ctx context.Context, sess Session, stmt string, toks []sqlTok) []Finding {
	i := 2 // skip CREATE TABLE
	for i < len(toks) {
		t := strings.ToUpper(toks[i].text)
		if t == "IF" || t == "NOT" || t == "EXISTS" || t == "TEMP" || t == "TEMPORARY" || t == "UNLOGGED" || t == "GLOBAL" || t == "LOCAL" {
			i++
			continue
		}
		break
	}
	if i >= len(toks) {
		return nil
	}
	table := strings.TrimSuffix(toks[i].text, "(")
	body := firstParen(stmt[toks[i].end:])
	if body == "" {
		return nil // CREATE TABLE ... AS / LIKE: no inline constraint body
	}
	if _, err := probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s", q(d.Dialect, table))); err != nil {
		return nil // fresh table: no existing rows to violate constraints
	}
	var out []Finding
	for _, part := range splitActions(body) {
		out = append(out, d.createTablePartProbe(ctx, sess, table, part)...)
	}
	return out
}

func (d DataSafety) createTablePartProbe(ctx context.Context, sess Session, table, part string) []Finding {
	up := strings.ToUpper(part)
	var out []Finding

	if expr, ok := parenAfterKeyword(part, reCheckKw); ok {
		if n, err := checkViolationCount(ctx, sess, d.Dialect, table, expr); err == nil && n > 0 {
			out = append(out, finding(Critical,
				fmt.Sprintf("CHECK constraint in CREATE TABLE %s is violated by %d existing rows", table, n),
				fmt.Sprintf("violating rows = %d", n),
				"fix the data or relax the CHECK expression"))
		}
	}

	isTableLevel := func(kw string) bool { return strings.HasPrefix(up, kw) }
	col := colName(part)

	switch {
	case isTableLevel("UNIQUE"):
		if cols := firstParen(part); cols != "" {
			out = append(out, d.uniqueDupFinding(ctx, sess, table, cols)...)
		}
	case isTableLevel("PRIMARY KEY"):
		if cols := firstParen(part); cols != "" {
			out = append(out, d.pkFinding(ctx, sess, table, cols)...)
		}
	case isTableLevel("FOREIGN KEY"):
		if m := reFK.FindStringSubmatch(part); m != nil {
			cols, refCols := splitCols(m[1]), splitCols(m[3])
			if len(cols) > 0 && len(cols) == len(refCols) {
				if n, err := orphanCount(ctx, sess, d.Dialect, table, cols, strings.TrimSpace(m[2]), refCols); err == nil && n > 0 {
					out = append(out, finding(Critical,
						fmt.Sprintf("foreign key in CREATE TABLE %s (%s) has %d orphan rows", table, strings.Join(cols, ", "), n),
						fmt.Sprintf("orphan rows = %d", n), "clean orphans first"))
				}
			}
		}
	case strings.HasPrefix(up, "CONSTRAINT"), strings.HasPrefix(up, "CHECK"):
		// Named table-level constraint; CHECK handled above, UNIQUE/PK/FK
		// after the constraint name fall through to the keyword checks below.
		out = append(out, d.namedConstraintProbe(ctx, sess, table, part, up)...)
	default:
		// Column definition: inline UNIQUE / PRIMARY KEY / REFERENCES.
		if reUniqueKw.MatchString(part) && !strings.Contains(up, "PRIMARY KEY") {
			out = append(out, d.uniqueDupFinding(ctx, sess, table, col)...)
		}
		if rePKKw.MatchString(part) {
			out = append(out, d.pkFinding(ctx, sess, table, col)...)
		}
		if m := reRefKw.FindStringSubmatch(part); m != nil {
			refCols := splitCols(m[2])
			if len(refCols) == 1 {
				if n, err := orphanCount(ctx, sess, d.Dialect, table, []string{col}, strings.TrimSpace(m[1]), refCols); err == nil && n > 0 {
					out = append(out, finding(Critical,
						fmt.Sprintf("foreign key in CREATE TABLE %s.%s has %d orphan rows", table, col, n),
						fmt.Sprintf("orphan rows = %d", n), "clean orphans first"))
				}
			}
		}
	}
	return out
}

func (d DataSafety) namedConstraintProbe(ctx context.Context, sess Session, table, part, up string) []Finding {
	switch {
	case strings.Contains(up, "UNIQUE"):
		if cols := firstParen(part); cols != "" {
			return d.uniqueDupFinding(ctx, sess, table, cols)
		}
	case strings.Contains(up, "PRIMARY KEY"):
		if cols := firstParen(part); cols != "" {
			return d.pkFinding(ctx, sess, table, cols)
		}
	case strings.Contains(up, "FOREIGN KEY"):
		if m := reFK.FindStringSubmatch(part); m != nil {
			cols, refCols := splitCols(m[1]), splitCols(m[3])
			if len(cols) > 0 && len(cols) == len(refCols) {
				if n, err := orphanCount(ctx, sess, d.Dialect, table, cols, strings.TrimSpace(m[2]), refCols); err == nil && n > 0 {
					return []Finding{finding(Critical,
						fmt.Sprintf("foreign key in CREATE TABLE %s (%s) has %d orphan rows", table, strings.Join(cols, ", "), n),
						fmt.Sprintf("orphan rows = %d", n), "clean orphans first")}
				}
			}
		}
	}
	return nil
}

func (d DataSafety) uniqueDupFinding(ctx context.Context, sess Session, table, cols string) []Finding {
	quoted := make([]string, 0, len(splitCols(cols)))
	for _, c := range splitCols(cols) {
		quoted = append(quoted, q(d.Dialect, c))
	}
	n, err := dupGroupCount(ctx, sess, d.Dialect, table, strings.Join(quoted, ", "))
	if err != nil || n == 0 {
		return nil
	}
	return []Finding{finding(Critical,
		fmt.Sprintf("uniqueness constraint in CREATE TABLE %s will fail: %d duplicate groups", table, n),
		fmt.Sprintf("duplicate groups = %d", n),
		"deduplicate first")}
}

func (d DataSafety) pkFinding(ctx context.Context, sess Session, table, cols string) []Finding {
	var out []Finding
	out = append(out, d.uniqueDupFinding(ctx, sess, table, cols)...)
	var conds []string
	for _, c := range splitCols(cols) {
		conds = append(conds, q(d.Dialect, c)+" IS NULL")
	}
	if len(conds) > 0 {
		if n, err := probe(ctx, sess, fmt.Sprintf("SELECT count(*) FROM %s WHERE %s",
			q(d.Dialect, table), strings.Join(conds, " OR "))); err == nil && n > 0 {
			out = append(out, finding(Critical,
				fmt.Sprintf("PRIMARY KEY in CREATE TABLE %s will fail: %d rows have NULL key values", table, n),
				fmt.Sprintf("null-key rows = %d", n),
				"backfill key columns or drop the inline PRIMARY KEY"))
		}
	}
	return out
}

// ---- DELETE / UPDATE probes ----

// findKwToken returns the index of the first token equal-fold to kw at
// paren depth zero after position from, or -1.
func findKwToken(toks []sqlTok, kw string, from int) int {
	depth := 0
	for i := from; i < len(toks); i++ {
		if depth == 0 && isKw(toks[i], kw) {
			return i
		}
		depth += strings.Count(toks[i].text, "(") - strings.Count(toks[i].text, ")")
		if depth < 0 {
			depth = 0
		}
	}
	return -1
}

// aliasAfterTable returns an optional table alias ("AS name" or bare name)
// appearing between the table token at idx and the first token in stopKws.
func aliasAfterTable(toks []sqlTok, idx int, stopKws ...string) string {
	j := idx + 1
	if j >= len(toks) {
		return ""
	}
	if isKw(toks[j], "AS") && j+1 < len(toks) {
		return toks[j+1].text
	}
	for _, kw := range stopKws {
		if isKw(toks[j], kw) {
			return ""
		}
	}
	if strings.ContainsAny(toks[j].text, "(),;") {
		return ""
	}
	return toks[j].text
}

func (d DataSafety) dmlCountProbe(ctx context.Context, sess Session, table, alias, where string) (int64, error) {
	from := q(d.Dialect, table)
	if alias != "" {
		from += " AS " + q(d.Dialect, alias)
	}
	sql := "SELECT count(*) FROM " + from
	if where != "" {
		sql += " WHERE " + where
	}
	return probe(ctx, sess, sql)
}

func (d DataSafety) analyzeDelete(ctx context.Context, sess Session, stmt string, toks []sqlTok) []Finding {
	var tableIdx int
	switch {
	case len(toks) > 2 && isKw(toks[1], "FROM"):
		tableIdx = 2
	case len(toks) > 3 && isKw(toks[2], "FROM"):
		tableIdx = 3 // DELETE alias FROM t alias
	default:
		return nil
	}
	if tableIdx >= len(toks) {
		return nil
	}
	table := toks[tableIdx].text
	alias := aliasAfterTable(toks, tableIdx, "WHERE")
	where := ""
	if w := findKwToken(toks, "WHERE", tableIdx+1); w >= 0 {
		where = strings.TrimSpace(stmt[toks[w].end:])
	}
	n, err := d.dmlCountProbe(ctx, sess, table, alias, where)
	if err != nil || n == 0 {
		return nil
	}
	if where == "" {
		return []Finding{finding(Critical,
			fmt.Sprintf("DELETE without WHERE will remove all %d rows from %s", n, table),
			fmt.Sprintf("matching rows = %d", n),
			"add a WHERE clause, or archive the rows first")}
	}
	return []Finding{finding(Warning,
		fmt.Sprintf("DELETE will remove %d rows from %s matching its predicate", n, table),
		fmt.Sprintf("matching rows = %d", n),
		"verify the predicate selects only rows meant to be deleted")}
}

func (d DataSafety) analyzeUpdate(ctx context.Context, sess Session, stmt string, toks []sqlTok) []Finding {
	i := 1
	if i < len(toks) && isKw(toks[i], "ONLY") {
		i++
	}
	if i+1 >= len(toks) {
		return nil
	}
	table := toks[i].text
	setIdx := findKwToken(toks, "SET", i+1)
	if setIdx < 0 {
		return nil
	}
	alias := aliasAfterTable(toks, i, "SET")
	where := ""
	if w := findKwToken(toks, "WHERE", setIdx+1); w >= 0 {
		where = strings.TrimSpace(stmt[toks[w].end:])
	}
	n, err := d.dmlCountProbe(ctx, sess, table, alias, where)
	if err != nil || n == 0 {
		return nil
	}
	if where == "" {
		return []Finding{finding(Warning,
			fmt.Sprintf("UPDATE without WHERE will touch all %d rows in %s", n, table),
			fmt.Sprintf("matching rows = %d", n),
			"confirm a whole-table update is intended; consider a batched backfill")}
	}
	return []Finding{finding(Info,
		fmt.Sprintf("UPDATE will touch %d rows in %s matching its predicate", n, table),
		fmt.Sprintf("matching rows = %d", n), "")}
}
