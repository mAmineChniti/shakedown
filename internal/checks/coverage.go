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

func (DynamicSQLCoverageCheck) Analyze(_ context.Context, _ Session, statements []string) []Finding {
	vars := map[string]string{}
	var findings []Finding
	for index, statement := range statements {
		scanAssignments(statement, vars)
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
		evidence := "statement " + strconv.Itoa(index+1) + " contains " + keyword
		if len(inners) > 0 {
			evidence += " (literal SQL also extracted and probed)"
		}
		findings = append(findings, Finding{
			Check:      "analysis-coverage",
			Severity:   Info,
			Statement:  index + 1,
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
