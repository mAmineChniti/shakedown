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
		// Literal SQL inside EXECUTE is extracted and probed: no finding.
		`DO $$ BEGIN EXECUTE 'DELETE FROM orders'; END $$;`,
		// Opaque variable execution still flagged.
		`DO $$ BEGIN EXECUTE v_sql; END $$;`,
		// Executing a prepared statement by name is opaque.
		`EXECUTE prepared_stmt(1);`,
	})
	if len(findings) != 2 {
		t.Fatalf("got %d coverage findings (%v), want 2", len(findings), findings)
	}
	for _, f := range findings {
		if f.Severity != Info {
			t.Errorf("severity = %q, want info", f.Severity)
		}
	}
	if findings[0].Evidence != "statement 5 contains EXECUTE" {
		t.Errorf("evidence[0] = %q, want statement 5 EXECUTE", findings[0].Evidence)
	}
	if findings[1].Evidence != "statement 6 contains EXECUTE" {
		t.Errorf("evidence[1] = %q, want statement 6 EXECUTE", findings[1].Evidence)
	}
	if findings[0].Statement != 5 || findings[1].Statement != 6 {
		t.Errorf("statements = %d, %d; want 5, 6", findings[0].Statement, findings[1].Statement)
	}
}

func TestDynamicSQLCoverageResolvedVariable(t *testing.T) {
	check := DynamicSQLCoverageCheck{}
	findings := check.Analyze(context.Background(), Session{}, []string{
		`SET @sql = N'DROP TABLE logs';`,
		`EXEC sp_executesql @sql;`,
	})
	if len(findings) != 0 {
		t.Fatalf("resolved @sql should not be flagged opaque, got %v", findings)
	}
}
