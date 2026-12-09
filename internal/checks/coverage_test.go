package checks

import (
	"context"
	"testing"
)

func TestDynamicSQLCoverageCheck(t *testing.T) {
	check := DynamicSQLCoverageCheck{}
	findings := check.Analyze(context.Background(), Session{}, []string{
		`ALTER TABLE orders DROP COLUMN legacy;`,
		`-- EXECUTE is only a comment here`,
		`SELECT 'EXECUTE is only string data';`,
		`DO $$ BEGIN EXECUTE 'DELETE FROM orders'; END $$;`,
	})
	if len(findings) != 1 {
		t.Fatalf("got %d coverage findings, want one", len(findings))
	}
	if findings[0].Severity != Info {
		t.Errorf("severity = %q, want info", findings[0].Severity)
	}
	if findings[0].Evidence != "statement 4 contains EXECUTE" {
		t.Errorf("evidence = %q", findings[0].Evidence)
	}
}
