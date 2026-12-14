package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitImage(t *testing.T) {
	tests := []struct {
		engine, version, want string
	}{
		{"postgres", "", "postgres:16"},
		{"mysql", "8.4", "mysql:8.4"},
		{"mysql", "11.4", "mariadb:11.4"},
		{"mysql", "mariadb:11.4", "mariadb:11.4"},
		{"mssql", "2022-latest", "mcr.microsoft.com/mssql/server:2022-latest"},
		{"oracle", "", "gvenzl/oracle-free:23-slim-faststart"},
		{"sqlite", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.engine+"/"+tt.version, func(t *testing.T) {
			if got := initImage(tt.engine, tt.version); got != tt.want {
				t.Fatalf("initImage(%q, %q) = %q, want %q", tt.engine, tt.version, got, tt.want)
			}
		})
	}
}

func TestValidateInputs(t *testing.T) {
	dir := t.TempDir()
	migration := filepath.Join(dir, "001.sql")
	stats := filepath.Join(dir, "stats.txt")
	if err := os.WriteFile(migration, []byte("SELECT 1;"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stats, []byte("orders 10\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateInputs([]string{migration}, "", "", stats); err != nil {
		t.Fatalf("valid inputs rejected: %v", err)
	}
	if err := validateInputs([]string{filepath.Join(dir, "missing.sql")}, "", "", ""); err == nil {
		t.Fatal("missing migration should be rejected before provisioning")
	}
}

func TestRunRejectsNegativeConcurrentWorkers(t *testing.T) {
	for _, args := range [][]string{
		{"--concurrent-readers=-1", "mig.sql"},
		{"--concurrent-writers=-2", "mig.sql"},
		{"-r=-1", "mig.sql"},
		{"-w=-1", "mig.sql"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Errorf("run(%v) = %d, want 2 (stderr: %s)", args, code, stderr.String())
		}
		if !strings.Contains(stderr.String(), ">= 0") {
			t.Errorf("run(%v) stderr missing validation message: %q", args, stderr.String())
		}
	}
}

func TestExpandShorthandsConcurrentLoad(t *testing.T) {
	got := expandShorthands([]string{"-r", "2", "-w=1"})
	want := []string{"--concurrent-readers", "2", "--concurrent-writers=1"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("expandShorthands = %v, want %v", got, want)
	}
}

func TestValidFormat(t *testing.T) {
	for _, format := range []string{"text", "json", "markdown"} {
		if !validFormat(format) {
			t.Errorf("validFormat(%q) = false", format)
		}
	}
	if validFormat("yaml") {
		t.Error("validFormat(yaml) = true, want false")
	}
}
