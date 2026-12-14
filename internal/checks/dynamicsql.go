package checks

import (
	"regexp"
	"sort"
	"strings"
)

// This file extracts statically-known SQL text from dynamic execution
// constructs (EXEC/EXECUTE/PREPARE/sp_executesql/EXECUTE IMMEDIATE) so the
// data-safety probes can inspect the generated statements instead of only
// flagging that inspection was impossible. Literals, variables assigned a
// literal or folded constant expression earlier in the same file, and
// simple scalar expressions over them are resolved; anything else stays
// "opaque" and is reported by DynamicSQLCoverageCheck.

const sqlLiteralPattern = `(?:[nN]?'(?:[^']|'')*'|[eE]'(?:[^'\\]|\\.|'')*'|\$[A-Za-z_][A-Za-z0-9_]*\$[\s\S]*?\$[A-Za-z_][A-Za-z0-9_]*\$|\$\$[\s\S]*?\$\$)`

var (
	// Assignments capture the whole right-hand side so simple constant
	// expressions (concatenation, UPPER(...), CAST(...)) can be folded,
	// not just bare literals. The RHS extent is found separately so a
	// semicolon inside a literal does not truncate it.
	reSetAssign     = regexp.MustCompile(`(?i)\b(?:SET|SELECT)\s+(@\w+)\s*=\s*`)
	rePGAssign      = regexp.MustCompile(`(?i)\b(@?[A-Za-z_]\w*)\s*:=\s*`)
	rePGDeclare     = regexp.MustCompile(`(?i)\bDECLARE\s+(@?[A-Za-z_]\w*)\s+[^;:=]+?\s*(?::=|=)\s*`)
	reSelectIntoVar = regexp.MustCompile(`(?is)\bSELECT\s+([^;]+?)\s+INTO\s+(@?[A-Za-z_]\w*)\s*(?:FROM\b|;|$)`)
)

type assignment struct {
	start int
	name  string
	expr  string
}

// cloneVars copies a variable map so routine-body analysis cannot leak
// assignments into the caller's scope (or vice versa).
func cloneVars(vars map[string]string) map[string]string {
	out := make(map[string]string, len(vars))
	for k, v := range vars {
		out[k] = v
	}
	return out
}

// scanAssignments records SQL assigned to variables in stmt in order of
// appearance: MSSQL/MySQL @vars, PL/pgSQL := / DECLARE assignments, and
// SELECT ... INTO. Values are folded from literals and simple constant
// expressions so later dynamic SQL using those variables stays resolvable.
// An assignment whose expression cannot be resolved clears the variable so
// a stale earlier value is never used.
func scanAssignments(stmt string, vars map[string]string) {
	masked := maskSQLComments(stmt)
	var assignments []assignment
	collect := func(re *regexp.Regexp, rhsFromMatch, selectInto bool) {
		for _, m := range re.FindAllStringSubmatchIndex(masked, -1) {
			if insideQuoted(masked, m[0]) {
				continue
			}
			name, expr := stmt[m[2]:m[3]], ""
			switch {
			case rhsFromMatch:
				expr = strings.TrimSpace(stmt[m[1]:rhsEnd(masked, m[1])])
			case selectInto:
				name, expr = stmt[m[4]:m[5]], stmt[m[2]:m[3]]
			default:
				expr = stmt[m[4]:m[5]]
			}
			assignments = append(assignments, assignment{
				start: m[0],
				name:  strings.ToUpper(name),
				expr:  expr,
			})
		}
	}
	collect(reSetAssign, true, false)
	collect(rePGAssign, true, false)
	collect(rePGDeclare, true, false)
	collect(reSelectIntoVar, false, true)
	sort.SliceStable(assignments, func(i, j int) bool { return assignments[i].start < assignments[j].start })
	for _, a := range assignments {
		if v, ok := resolveValue(a.expr, vars); ok {
			vars[a.name] = v
		} else {
			delete(vars, a.name)
		}
	}
}

// rhsEnd returns the index of the next top-level semicolon after start.
func rhsEnd(s string, start int) int {
	depth := 0
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '\'', '"', '`', '[':
			i = skipQuoted(s, i) - 1
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth == 0 {
				return i
			}
		}
	}
	return len(s)
}

// maskSQLComments blanks comment text while preserving byte offsets and
// quoted spans, so assignment matches cannot come from comments.
func maskSQLComments(s string) string {
	b := []byte(s)
	for i := 0; i < len(b); {
		switch {
		case b[i] == '\'' || b[i] == '"' || b[i] == '`' || b[i] == '[':
			i = skipQuoted(s, i)
		case b[i] == '-' && i+1 < len(b) && b[i+1] == '-':
			for i < len(b) && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			b[i], b[i+1] = ' ', ' '
			i += 2
			for i+1 < len(b) && (b[i] != '*' || b[i+1] != '/') {
				if b[i] != '\n' {
					b[i] = ' '
				}
				i++
			}
			if i+1 < len(b) {
				b[i], b[i+1] = ' ', ' '
				i += 2
			}
		default:
			i++
		}
	}
	return string(b)
}

// insideQuoted reports whether pos falls inside a single-quoted string,
// quoted identifier, or bracketed identifier. Dollar-quoted bodies are
// code, not strings, so they are deliberately not skipped.
func insideQuoted(s string, pos int) bool {
	for i := 0; i < pos; i++ {
		switch s[i] {
		case '\'', '"', '`', '[':
			end := skipQuoted(s, i)
			if pos < end {
				return true
			}
			i = end - 1
		}
	}
	return false
}

// unquoteLiteral decodes a SQL string literal token ('...', N'...', E'...',
// $tag$...$tag$) into its raw contents.
func unquoteLiteral(tok string) (string, bool) {
	tok = strings.TrimSpace(tok)
	if strings.HasPrefix(tok, "$") {
		end := strings.Index(tok[1:], "$")
		if end < 0 {
			return "", false
		}
		tag := tok[:end+2]
		rest := tok[end+2:]
		closeIdx := strings.Index(rest, tag)
		if closeIdx < 0 {
			return "", false
		}
		return rest[:closeIdx], true
	}
	prefix := byte(0)
	s := tok
	if len(s) >= 2 && (s[0] == 'N' || s[0] == 'n' || s[0] == 'E' || s[0] == 'e') && s[1] == '\'' {
		prefix = s[0]
		s = s[1:]
	}
	if len(s) < 2 || s[0] != '\'' || s[len(s)-1] != '\'' {
		return "", false
	}
	body := s[1 : len(s)-1]
	body = strings.ReplaceAll(body, "''", "'")
	if prefix == 'E' || prefix == 'e' {
		body = strings.NewReplacer(`\n`, "\n", `\t`, "\t", `\\`, `\`, `\'`, "'").Replace(body)
	}
	return body, true
}

// resolveValue resolves a dynamic-SQL argument that is a literal, a
// variable, or a simple constant expression: concatenation with +/||,
// CONCAT/QUOTENAME, UPPER/LOWER/TRIM, CAST/CONVERT, and REPLACE. Anything
// computed from runtime data (columns, catalog lookups, unknown functions)
// stays unresolved.
func resolveValue(expr string, vars map[string]string) (string, bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return "", false
	}
	if inner := trimOuterParens(expr); inner != expr {
		return resolveValue(inner, vars)
	}
	if lhs, rhs, ok := splitConcat(expr); ok {
		l, lok := resolveValue(lhs, vars)
		r, rok := resolveValue(rhs, vars)
		if !lok || !rok {
			return "", false
		}
		return l + r, true
	}
	if name, argstr, ok := parseFuncCall(expr); ok {
		return applyFunc(name, argstr, vars)
	}
	if inner, ok := unquoteLiteral(expr); ok {
		return inner, true
	}
	if strings.HasPrefix(expr, "@") {
		v, ok := vars[strings.ToUpper(expr)]
		return v, ok
	}
	// Bare variable name (PL/pgSQL style).
	if isIdent(expr) {
		v, ok := vars[strings.ToUpper(expr)]
		return v, ok
	}
	return "", false
}

// splitConcat splits expr at the first top-level + or || operator.
func splitConcat(s string) (lhs, rhs string, ok bool) {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'', '"', '`', '[':
			i = skipQuoted(s, i) - 1
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case '|':
			if depth == 0 && i+1 < len(s) && s[i+1] == '|' {
				return s[:i], s[i+2:], true
			}
		case '+':
			if depth == 0 {
				return s[:i], s[i+1:], true
			}
		}
	}
	return "", "", false
}

// trimOuterParens removes one pair of parentheses that wraps the whole
// expression.
func trimOuterParens(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '(' {
		return s
	}
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'', '"', '`', '[':
			i = skipQuoted(s, i) - 1
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				if strings.TrimSpace(s[i+1:]) == "" {
					return strings.TrimSpace(s[1:i])
				}
				return s
			}
		}
	}
	return s
}

// parseFuncCall parses NAME(args) covering the whole expression.
func parseFuncCall(s string) (name, args string, ok bool) {
	i := 0
	for i < len(s) && (isIdentByte(s[i]) || (i == 0 && (s[i] == '@'))) {
		i++
	}
	if i == 0 {
		return "", "", false
	}
	name = s[:i]
	rest := strings.TrimSpace(s[i:])
	if len(rest) < 2 || rest[0] != '(' || rest[len(rest)-1] != ')' {
		return "", "", false
	}
	depth := 0
	for j := 0; j < len(rest); j++ {
		switch rest[j] {
		case '\'', '"', '`', '[':
			j = skipQuoted(rest, j) - 1
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && j != len(rest)-1 {
				return "", "", false
			}
		}
	}
	if depth != 0 {
		return "", "", false
	}
	return name, rest[1 : len(rest)-1], true
}

// applyFunc folds a deterministic scalar function over resolvable
// arguments. Unknown functions stay unresolved rather than guessed.
func applyFunc(name, args string, vars map[string]string) (string, bool) {
	switch strings.ToUpper(name) {
	case "QUOTENAME":
		return resolveValue(args, vars)
	case "UPPER", "LOWER", "TRIM", "LTRIM", "RTRIM", "REVERSE":
		v, ok := resolveValue(args, vars)
		if !ok {
			return "", false
		}
		switch strings.ToUpper(name) {
		case "UPPER":
			return strings.ToUpper(v), true
		case "LOWER":
			return strings.ToLower(v), true
		case "LTRIM":
			return strings.TrimLeft(v, " "), true
		case "RTRIM":
			return strings.TrimRight(v, " "), true
		case "REVERSE":
			r := []rune(v)
			for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
				r[i], r[j] = r[j], r[i]
			}
			return string(r), true
		default:
			return strings.TrimSpace(v), true
		}
	case "CONCAT":
		parts := splitTopLevel(args, ',')
		var b strings.Builder
		for _, p := range parts {
			v, ok := resolveValue(p, vars)
			if !ok {
				return "", false
			}
			b.WriteString(v)
		}
		return b.String(), true
	case "CAST":
		if i := topLevelKeyword(args, "AS"); i >= 0 {
			args = args[:i]
		}
		return resolveValue(args, vars)
	case "CONVERT":
		// SQL Server CONVERT(type, expr) and MySQL CONVERT(expr, type).
		parts := splitTopLevel(args, ',')
		if len(parts) != 2 {
			return "", false
		}
		if v, ok := resolveValue(parts[0], vars); ok {
			return v, true
		}
		return resolveValue(parts[1], vars)
	case "REPLACE":
		parts := splitTopLevel(args, ',')
		if len(parts) != 3 {
			return "", false
		}
		v, ok := resolveValue(parts[0], vars)
		if !ok {
			return "", false
		}
		from, ok := resolveValue(parts[1], vars)
		if !ok {
			return "", false
		}
		to, ok := resolveValue(parts[2], vars)
		if !ok {
			return "", false
		}
		return strings.ReplaceAll(v, from, to), true
	}
	return "", false
}

// splitTopLevel splits s on sep outside quotes and parentheses.
func splitTopLevel(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\'', '"', '`', '[':
			i = skipQuoted(s, i) - 1
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case sep:
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	out = append(out, strings.TrimSpace(s[start:]))
	return out
}

// topLevelKeyword returns the index of keyword at parenthesis depth zero,
// or -1.
func topLevelKeyword(s, keyword string) int {
	depth := 0
	for i := 0; i+len(keyword) <= len(s); i++ {
		switch s[i] {
		case '\'', '"', '`', '[':
			i = skipQuoted(s, i) - 1
			continue
		case '(':
			depth++
			continue
		case ')':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth != 0 || !strings.EqualFold(s[i:i+len(keyword)], keyword) {
			continue
		}
		before := i == 0 || !isIdentByte(s[i-1])
		after := i+len(keyword) == len(s) || !isIdentByte(s[i+len(keyword)])
		if before && after {
			return i
		}
	}
	return -1
}

// skipQuoted returns the index just after the quoted token starting at i.
func skipQuoted(s string, i int) int {
	q := s[i]
	closing := q
	if q == '[' {
		closing = ']'
	}
	for i++; i < len(s); i++ {
		if s[i] == closing {
			if i+1 < len(s) && s[i+1] == closing {
				i++
				continue
			}
			return i + 1
		}
		if q == '\'' && s[i] == '\\' && i+1 < len(s) {
			i++
		}
	}
	return i
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if i == 0 && (s[i] == '@' || isIdentByte(s[i])) {
			continue
		}
		if !isIdentByte(s[i]) {
			return false
		}
	}
	return true
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

var (
	reExecSQLKw      = regexp.MustCompile(`(?i)\bEXEC(?:UTE)?\b`)
	rePrepareKw      = regexp.MustCompile(`(?i)\bPREPARE\b`)
	reDynSpExec      = regexp.MustCompile(`(?i)\bEXEC(?:UTE)?\s+(?:\w+\.)?sp_executesql\s+(` + sqlLiteralPattern + `|@\w+)`)
	reDynExecParen   = regexp.MustCompile(`(?i)\bEXEC(?:UTE)?\s*\(\s*(` + sqlLiteralPattern + `|@\w+)`)
	reDynExecLit     = regexp.MustCompile(`(?i)\bEXEC(?:UTE)?\s+(` + sqlLiteralPattern + `|@\w+)`)
	reDynExecVar     = regexp.MustCompile(`(?i)\bEXEC(?:UTE)?\s+(@?\w+)\s*(?:;|$)`)
	reDynImmediate   = regexp.MustCompile(`(?i)\bIMMEDIATE\s+(` + sqlLiteralPattern + `|@\w+)`)
	reDynPrepareFrom = regexp.MustCompile(`(?i)\bPREPARE\s+\w+\s+FROM\s+(` + sqlLiteralPattern + `|@\w+)`)
	reDynPrepareAs   = regexp.MustCompile(`(?i)\bPREPARE\s+\w+\s*(?:\([^)]*\)\s*)?AS\s+([\s\S]+)`)

	// Concatenated dynamic SQL: EXECUTE 'DROP TABLE ' || v_t / EXEC 'DROP ' + @t.
	// Operands may be literals, variables, QUOTENAME(...), or simple
	// function calls such as UPPER('logs') or CAST('logs' AS VARCHAR(20)).
	operandPattern = `(?:@?[A-Za-z_]\w*\s*\([^()]*(?:\([^()]*\)[^()]*)*\)|` + sqlLiteralPattern + `|@?\w+)`
	reDynConcat    = regexp.MustCompile(`(?i)\b(?:EXEC(?:UTE)?\s+(?:IMMEDIATE\s+)?|IMMEDIATE\s+)((?:` + operandPattern + `)(?:\s*(?:\+|\|\|)\s*(?:` + operandPattern + `))+)`)

	// Postgres format(): EXECUTE format('DROP TABLE %I', 'logs').
	formatArgPattern = `(?:` + operandPattern + `)(?:\s*(?:\+|\|\|)\s*(?:` + operandPattern + `))*`
	reDynFormat      = regexp.MustCompile(`(?i)\bEXEC(?:UTE)?\s+format\s*\(\s*('(?:[^']|'')*')\s*((?:,\s*(?:` + formatArgPattern + `))*)\s*\)`)
)

type dynMatch struct {
	start, end int
	inner      string
}

// extractDynamicSQL returns literal SQL statements generated by dynamic
// execution constructs in stmt, and whether any dynamic execution in stmt
// could not be resolved to literal SQL. Matching is regex-based on the
// raw statement text because the whitespace lexer cannot tokenize forms
// like N'DROP TABLE x' or EXEC('...') reliably. Concatenations, format()
// calls, and simple scalar expressions resolve when every operand/argument
// is a literal or a variable holding a folded constant.
func extractDynamicSQL(stmt string, vars map[string]string) (inners []string, opaque bool) {
	// Concatenation spans are attempted as a whole: a single-literal
	// prefix inside an unresolved concatenation (e.g. 'DROP TABLE ' || x
	// with x unknown) must not leak through as a resolved inner.
	var concatSpans [][2]int
	for _, m := range reDynConcat.FindAllStringIndex(stmt, -1) {
		concatSpans = append(concatSpans, [2]int{m[0], m[1]})
	}
	inConcat := func(start int) bool {
		for _, sp := range concatSpans {
			if start >= sp[0] && start < sp[1] {
				return true
			}
		}
		return false
	}

	var matches []dynMatch
	collect := func(re *regexp.Regexp, resolve func(groups []string) (string, bool)) {
		for _, m := range re.FindAllStringSubmatchIndex(stmt, -1) {
			if re != reDynConcat && inConcat(m[0]) {
				continue
			}
			var groups []string
			for g := 2; g < len(m); g += 2 {
				if m[g] < 0 {
					groups = append(groups, "")
				} else {
					groups = append(groups, stmt[m[g]:m[g+1]])
				}
			}
			if inner, ok := resolve(groups); ok {
				matches = append(matches, dynMatch{start: m[0], end: m[1], inner: inner})
			}
		}
	}
	single := func(groups []string) (string, bool) { return resolveValue(groups[0], vars) }
	collect(reDynSpExec, single)
	collect(reDynExecParen, single)
	collect(reDynExecLit, single)
	collect(reDynExecVar, single)
	collect(reDynImmediate, single)
	collect(reDynPrepareFrom, single)
	collect(reDynConcat, func(groups []string) (string, bool) { return resolveConcat(groups[0], vars) })
	collect(reDynFormat, func(groups []string) (string, bool) { return resolveFormat(groups[0], groups[1], vars) })

	// Prefer longer matches where patterns overlap (a concatenation span
	// subsumes the single-literal prefix match).
	sort.Slice(matches, func(a, b int) bool {
		if matches[a].start != matches[b].start {
			return matches[a].start < matches[b].start
		}
		return matches[a].end > matches[b].end
	})
	lastEnd := -1
	for _, m := range matches {
		if m.start < lastEnd {
			continue
		}
		lastEnd = m.end
		inners = append(inners, m.inner)
	}

	stripped := stripSQLLiterals(stmt)
	constructs := len(reExecSQLKw.FindAllStringIndex(stripped, -1)) + len(rePrepareKw.FindAllStringIndex(stripped, -1))
	if constructs == 0 {
		return nil, false
	}
	if len(inners) == 0 {
		// Postgres PREPARE name AS <query> carries the SQL inline.
		if m := reDynPrepareAs.FindStringSubmatch(stmt); m != nil {
			if inner := strings.TrimSpace(m[1]); inner != "" {
				return []string{inner}, false
			}
		}
	}
	return inners, len(inners) < constructs
}

// resolveConcat joins literal/variable operands of a + or || concatenation.
func resolveConcat(expr string, vars map[string]string) (string, bool) {
	return resolveValue(expr, vars)
}

// resolveFormat substitutes %I/%s/%L placeholders in a format() string
// with resolved arguments.
func resolveFormat(fmtLit, argsStr string, vars map[string]string) (string, bool) {
	formatStr, ok := unquoteLiteral(fmtLit)
	if !ok {
		return "", false
	}
	argsStr = strings.TrimSpace(argsStr)
	argsStr = strings.TrimPrefix(argsStr, ",")
	var args []string
	if strings.TrimSpace(argsStr) != "" {
		for _, part := range splitTopLevel(argsStr, ',') {
			v, ok := resolveValue(strings.TrimSpace(part), vars)
			if !ok {
				return "", false
			}
			args = append(args, v)
		}
	}
	var b strings.Builder
	argIdx := 0
	for i := 0; i < len(formatStr); i++ {
		if formatStr[i] != '%' {
			b.WriteByte(formatStr[i])
			continue
		}
		if i+1 >= len(formatStr) {
			return "", false
		}
		verb := formatStr[i+1]
		i++
		switch verb {
		case '%':
			b.WriteByte('%')
		case 'I', 's':
			if argIdx >= len(args) {
				return "", false
			}
			b.WriteString(args[argIdx])
			argIdx++
		case 'L':
			if argIdx >= len(args) {
				return "", false
			}
			b.WriteByte('\'')
			b.WriteString(strings.ReplaceAll(args[argIdx], "'", "''"))
			b.WriteByte('\'')
			argIdx++
		default:
			return "", false
		}
	}
	return b.String(), true
}

func hasDynamicKeyword(stmt string) bool {
	stripped := stripSQLLiterals(stmt)
	return reExecSQLKw.MatchString(stripped) || rePrepareKw.MatchString(stripped)
}

// stripSQLLiterals blanks out string contents, quoted identifiers, and
// comments so keyword scans only see executable SQL text. Dollar-quoted
// bodies are code and are passed through (their inner literals still get
// blanked by the normal string handling).
func stripSQLLiterals(s string) string {
	var b strings.Builder
	i, n := 0, len(s)
	for i < n {
		c := s[i]
		switch {
		case c == '-' && i+1 < n && s[i+1] == '-':
			for i < n && s[i] != '\n' {
				b.WriteByte(' ')
				i++
			}
		case c == '/' && i+1 < n && s[i+1] == '*':
			b.WriteString("  ")
			i += 2
			for i+1 < n && (s[i] != '*' || s[i+1] != '/') {
				b.WriteByte(' ')
				i++
			}
			if i+1 < n {
				b.WriteString("  ")
				i += 2
			}
		case c == '\'':
			b.WriteByte('\'')
			i++
			for i < n {
				if s[i] == '\'' {
					if i+1 < n && s[i+1] == '\'' {
						b.WriteString("  ")
						i += 2
						continue
					}
					b.WriteByte('\'')
					i++
					break
				}
				b.WriteByte(' ')
				i++
			}
		case c == '"' || c == '`':
			q := c
			b.WriteByte(q)
			i++
			for i < n && s[i] != q {
				b.WriteByte(' ')
				i++
			}
			if i < n {
				b.WriteByte(q)
				i++
			}
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}
