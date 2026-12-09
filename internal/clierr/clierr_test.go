package clierr

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestFormatAddsActionableFixes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"docker missing", &exec.Error{Name: "docker", Err: exec.ErrNotFound}, "docker info"},
		{"docker daemon unavailable", errors.New("docker ps: Cannot connect to the Docker daemon at unix:///var/run/docker.sock"), "start Docker Desktop"},
		{"invalid severity", errors.New(`invalid --min-severity "fatal"`), "info`, `warning`, or `critical"},
		{"migrations missing", errors.New("no .sql migration files found in [migrations]"), "*.down.sql"},
		{"remote dsn", errors.New(`refusing non-local scratch DSN host "db.example"`), "--allow-remote-scratch"},
		{"fallback", errors.New("unexpected failure"), "shakedown --help"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Format(tt.err)
			if !strings.Contains(got, tt.want) {
				t.Fatalf("Format(%v) = %q, want substring %q", tt.err, got, tt.want)
			}
		})
	}
}
