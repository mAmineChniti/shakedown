// Package clierr formats command-line errors with focused remediation guidance.
package clierr

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Format returns a stable, user-facing error message and adds a practical
// next step when the error indicates a common environment or input problem.
func Format(err error) string {
	if err == nil {
		return ""
	}

	message := strings.TrimSpace(err.Error())
	hint := remediation(err, strings.ToLower(message))
	if hint == "" {
		return "shakedown: " + message
	}
	return fmt.Sprintf("shakedown: %s\nFix: %s", message, hint)
}

func remediation(err error, lower string) string {
	var cmdErr *exec.Error
	if errors.Is(err, exec.ErrNotFound) || errors.As(err, &cmdErr) || strings.Contains(lower, "docker not found") {
		return "install Docker and make sure the Docker daemon is running; verify with `docker info`, then retry."
	}
	if strings.Contains(lower, "docker not found") {
		return "install Docker and make sure the Docker daemon is running; verify with `docker info`, then retry."
	}
	if strings.Contains(lower, "cannot connect to the docker daemon") || strings.Contains(lower, "is the docker daemon running") || strings.Contains(lower, "permission denied while trying to connect to the docker daemon") {
		return "start Docker Desktop or the Docker service, then verify access with `docker info`; on systemd Linux, start the service with `sudo systemctl start docker`, and check Docker socket permissions/group membership if access is denied."
	}
	if strings.Contains(lower, "docker pull") || strings.Contains(lower, "pull docker image") {
		return "start/check Docker with `docker info`, check network access and image-tag spelling, then retry the shown `docker pull` command."
	}
	if strings.Contains(lower, "docker run") || strings.Contains(lower, "docker ps") || strings.Contains(lower, "docker port") || strings.Contains(lower, "docker rm") {
		return "check that the Docker daemon is running with `docker info`; inspect containers with `docker ps -a` and logs with `docker logs <container>`."
	}
	if strings.Contains(lower, "did not become ready") || strings.Contains(lower, "did not become available") {
		return "the database container did not accept connections before timeout; inspect it with `docker ps -a` and `docker logs <container>`, then retry with `shakedown init <engine> <version>`."
	}
	if strings.Contains(lower, "refusing non-local scratch dsn host") {
		return "use a localhost/socket scratch DSN, or explicitly opt in with `--allow-remote-scratch` only when the remote database is disposable."
	}
	if strings.Contains(lower, "invalid --format") {
		return "choose one of: `text`, `json`, or `markdown`."
	}
	if strings.Contains(lower, "invalid --min-severity") {
		return "choose one of: `info`, `warning`, or `critical`."
	}
	if strings.Contains(lower, "sqlite does not use a container image") {
		return "SQLite runs without Docker; omit `shakedown init` and run the migration directly with `--engine sqlite`."
	}
	if strings.Contains(lower, "for init") && strings.Contains(lower, "unknown engine") {
		return "choose a container engine for `init`: `postgres`, `mysql`, `mssql`, or `oracle`; SQLite does not need an image."
	}
	if strings.Contains(lower, "unknown engine") {
		return "choose one of: `postgres`, `mysql`, `sqlite`, `mssql`, or `oracle`; see `shakedown --help`."
	}
	if strings.Contains(lower, "invalid ") && strings.Contains(lower, " version ") {
		return "check the image tag supported by the selected engine; for example, run `shakedown init <engine> <version>` to verify the image can be pulled."
	}
	if strings.Contains(lower, "configure mysql synthetic row generation") {
		return "the MySQL/MariaDB account must be allowed to set its session recursion limit; otherwise reduce the requested `--stats` row count or use a scratch server that permits this session setting."
	}
	if strings.Contains(lower, "expected 'table rows'") || strings.Contains(lower, "invalid row count") {
		return "edit the stats file so each non-comment line is `<table_name> <nonnegative_integer>`; for example `orders 500000`."
	}
	if strings.Contains(lower, "table ") && strings.Contains(lower, "no insertable columns") {
		return "check that the table exists in the loaded baseline and has writable columns; omit generated/identity-only tables from `--stats`."
	}
	if strings.Contains(lower, "no .sql migration files found") {
		return "pass an existing `.sql` up-migration file or a directory containing them; `*.down.sql` files are rollback companions and are not run as up migrations."
	}
	if strings.Contains(lower, "no such file or directory") {
		return "check that the referenced path exists and is readable, then retry."
	}
	if strings.Contains(lower, "flag provided but not defined") || strings.Contains(lower, "flag needs an argument") || strings.Contains(lower, "invalid value") {
		return "check the flag spelling/value with `shakedown --help`; flags that take values need a value after the flag or `=`."
	}
	if strings.Contains(lower, "connection refused") || strings.Contains(lower, "no such host") || strings.Contains(lower, "i/o timeout") {
		return "verify the database is running and reachable; for Docker-backed runs, check `docker info`, and for `--dsn`, verify the host, port, and credentials."
	}
	if strings.Contains(lower, "migration ") && strings.Contains(lower, " failed") {
		return "inspect the database error and the failing migration statement; verify it against the selected engine/version and check that the baseline matches the expected starting schema."
	}
	if strings.Contains(lower, "context canceled") || strings.Contains(lower, "signal: interrupt") {
		return "the operation was cancelled; rerun the command when ready."
	}
	return "review the error and referenced inputs; run `shakedown --help` for valid flags and verify files/permissions and database connectivity."
}
