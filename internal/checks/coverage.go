package checks

import (
	"context"
	"strconv"
	"strings"
)

// DynamicSQLCoverageCheck reports statements whose runtime-generated SQL
// cannot be inspected by the static data-safety probes. Dynamic execution
// whose SQL text is a literal (or a variable assigned a literal earlier in
// the file) is extracted and probed by DataSafety instead, so it produces
// no coverage finding; only opaque dynamic execution is flagged here.
type DynamicSQLCoverageCheck struct{}

func (DynamicSQLCoverageCheck) Name() string { return "analysis-coverage" }

func (DynamicSQLCoverageCheck) Analyze(ctx context.Context, sess Session, statements []string) []Finding {
	return coverageFindings(ctx, sess, statements, map[string]string{}, 0, "", 0)
}

// coverageFindings inspects statements and, at the top level, resolves
// stored routine bodies from the catalog so dynamic SQL inside them is
// either extracted and probed or reported as opaque.
func coverageFindings(ctx context.Context, sess Session, statements []string, vars map[string]string, depth int, routine string, callStmt int) []Finding {
	var findings []Finding
	for index, statement := range statements {
		scanAssignments(statement, vars)
		stmtNo := index + 1
		prefix := ""
		if callStmt > 0 {
			stmtNo = callStmt
			prefix = "routine " + routine + ": "
		}
		if depth < 2 {
			if name, ok := routineCallName(sess.Dialect, statement); ok {
				if body, ok := routineBodyFunc(ctx, sess, name); ok {
					findings = append(findings, coverageFindings(ctx, sess, SplitStatements(body), cloneVars(vars), depth+1, name, stmtNo)...)
					continue
				}
			}
		}
		if !hasDynamicKeyword(statement) {
			continue
		}
		inners, opaque := extractDynamicSQL(statement, vars)
		if len(inners) > 0 && !opaque {
			continue // literal SQL was extracted and probed; nothing opaque left
		}
		keyword := "dynamic SQL"
		for _, token := range lexSQL(statement) {
			if dynamicSQLKeyword(token.text) || strings.EqualFold(token.text, "IMMEDIATE") {
				keyword = strings.ToUpper(token.text)
				break
			}
		}
		evidence := prefix + "statement " + strconv.Itoa(stmtNo) + " contains " + keyword
		if len(inners) > 0 {
			evidence += " (literal SQL also extracted and probed)"
		}
		findings = append(findings, Finding{
			Check:      "analysis-coverage",
			Severity:   Info,
			Statement:  stmtNo,
			Message:    "statement may execute SQL that static data-safety probes cannot inspect",
			Evidence:   evidence,
			Suggestion: "review the generated SQL and its data effects manually; runtime catalog and row-count checks still run where supported",
		})
	}
	return findings
}

func dynamicSQLKeyword(token string) bool {
	switch strings.ToUpper(token) {
	case "EXEC", "EXECUTE", "PREPARE", "SP_EXECUTESQL":
		return true
	default:
		return false
	}
}
