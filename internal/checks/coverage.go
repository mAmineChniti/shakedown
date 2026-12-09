package checks

import (
	"context"
	"strconv"
	"strings"
)

// DynamicSQLCoverageCheck reports statements whose runtime-generated SQL
// cannot be inspected by the static data-safety probes. It is an informational
// coverage warning: shakedown still executes the migration and observes its
// runtime effects where the selected engine exposes them.
type DynamicSQLCoverageCheck struct{}

func (DynamicSQLCoverageCheck) Name() string { return "analysis-coverage" }

func (DynamicSQLCoverageCheck) Analyze(_ context.Context, _ Session, statements []string) []Finding {
	var findings []Finding
	for index, statement := range statements {
		tokens := lexSQL(statement)
		for _, token := range tokens {
			if !dynamicSQLKeyword(token.text) {
				continue
			}
			keyword := strings.ToUpper(token.text)
			findings = append(findings, Finding{
				Check:      "analysis-coverage",
				Severity:   Info,
				Message:    "statement may execute SQL that static data-safety probes cannot inspect",
				Evidence:   "statement " + strconv.Itoa(index+1) + " contains " + keyword,
				Suggestion: "review the generated SQL and its data effects manually; runtime catalog and row-count checks still run where supported",
			})
			break
		}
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
