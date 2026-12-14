package postgres

import (
	"strings"
	"testing"
)

func TestDrillDSNRetargetsDatabase(t *testing.T) {
	dsn := "postgres://postgres:shakedown@127.0.0.1:32768/shakedown?sslmode=disable"
	got, err := drillDSN(dsn, "shakedown_drill_ab12")
	if err != nil {
		t.Fatal(err)
	}
	want := "postgres://postgres:shakedown@127.0.0.1:32768/shakedown_drill_ab12?sslmode=disable"
	if got != want {
		t.Errorf("drillDSN = %q, want %q", got, want)
	}
	// User-supplied DSNs with the same shape retarget identically.
	got, err = drillDSN("postgres://alice:p%40ss@localhost:5432/mydb", "drill")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "/drill") || strings.Contains(got, "/mydb") {
		t.Errorf("drillDSN = %q", got)
	}
}
