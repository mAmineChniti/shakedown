// Command shakedown verifies database migrations by rehearsing them
// against a throwaway database.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/huh"
	"golang.org/x/term"

	"github.com/mAmineChniti/shakedown/internal/checks"
	"github.com/mAmineChniti/shakedown/internal/clierr"
	"github.com/mAmineChniti/shakedown/internal/engine"
	"github.com/mAmineChniti/shakedown/internal/engine/mssql"
	"github.com/mAmineChniti/shakedown/internal/engine/mysql"
	"github.com/mAmineChniti/shakedown/internal/engine/oracle"
	"github.com/mAmineChniti/shakedown/internal/engine/postgres"
	"github.com/mAmineChniti/shakedown/internal/engine/sqlite"
	"github.com/mAmineChniti/shakedown/internal/report"
	"github.com/mAmineChniti/shakedown/internal/runner"
	"github.com/mAmineChniti/shakedown/internal/synth"
)

// Version is set at release time via -ldflags.
var Version = "0.4.0"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version" || os.Args[1] == "version") {
		fmt.Println("shakedown", Version)
		return
	}
	if len(os.Args) >= 2 && os.Args[1] == "init" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		exitCode := initCmd(ctx, os.Args[2:], os.Stdout, os.Stderr)
		os.Exit(exitCode)
	}
	if len(os.Args) == 2 && (os.Args[1] == "cleanup" || os.Args[1] == "--cleanup") {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		exitCode := cleanupDocker(ctx, os.Stdout, os.Stderr, false)
		os.Exit(exitCode)
	}
	if len(os.Args) == 2 && os.Args[1] == "--cleanup-dry-run" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		exitCode := cleanupDocker(ctx, os.Stdout, os.Stderr, true)
		os.Exit(exitCode)
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// prepareEngines provisions (or validates) the scratch engine and loads
// baseline/data/synthetic rows, returning the engine on success.
func prepareEngines(ctx context.Context, dbEngine, version, dsn string, allowRemote bool, baseline, dataDump, statsFile string, progress io.Writer) (engine.Engine, error) {
	eng, err := newEngine(ctx, dbEngine, version, dsn, allowRemote, progress)
	if err != nil {
		return nil, err
	}
	if err = engSetup(ctx, eng, baseline, dataDump, statsFile); err != nil {
		tctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if teardownErr := eng.Teardown(tctx); teardownErr != nil {
			return nil, errors.Join(err, fmt.Errorf("teardown scratch database after setup failure: %w", teardownErr))
		}
		return nil, err
	}
	return eng, nil
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("shakedown", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() { _, _ = fmt.Fprint(stderr, usage) }

	dbEngine := fs.String("engine", "postgres", "database engine: postgres|mysql|sqlite|mssql|oracle (-e)")
	version := fs.String("version", "", "image version, e.g. 16, 8.4, mariadb:11.4, 2022-latest (-v)")
	dsn := fs.String("dsn", "", "scratch database DSN (must be local unless --allow-remote-scratch) (-d)")
	allowRemote := fs.Bool("allow-remote-scratch", false, "permit non-local scratch DSN hosts")
	baseline := fs.String("baseline", "", "schema-only SQL dump to load before migrations (-b)")
	dataDump := fs.String("data", "", "optional data SQL dump to load after the baseline (-D)")
	statsFile := fs.String("stats", "", "synthetic row counts: lines of 'table rows' (-s)")
	format := fs.String("format", "text", "output format: text|json|markdown (-f)")
	minSev := fs.String("min-severity", "warning", "minimum finding severity that fails the run: info|warning|critical (-m)")
	noInteractive := fs.Bool("no-interactive", false, "disable the interactive setup wizard (use flags only)")
	checksum := fs.Bool("checksum", false, "verify table contents (not just row counts) are restored after rollback")
	requireRollback := fs.Bool("require-rollback", false, "fail when a migration has no paired down migration")
	loadReaders := fs.Int("concurrent-readers", 0, "background reader workers during rehearsal (0 = off) (-r)")
	loadWriters := fs.Int("concurrent-writers", 0, "background writer workers during rehearsal (0 = off) (-w)")
	restoreDrill := fs.Bool("restore-drill", false, "dump the pre-migration state with native tooling, restore it side-by-side afterwards, and verify it matches")

	if err := fs.Parse(expandShorthands(args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		writeCLIError(stderr, err)
		return 2
	}
	migArgs := fs.Args()
	if len(migArgs) == 0 && !*noInteractive {
		if !stdinIsTTY() {
			_, _ = fmt.Fprint(stderr, usage)
			return 2
		}
		var err error
		migArgs, err = interactive(fs, stderr)
		if err != nil {
			writeCLIError(stderr, err)
			return 2
		}
		if len(migArgs) == 0 {
			// The user cancelled with ctrl+c — exit quietly, no usage dump.
			return 0
		}
	}

	threshold, ok := parseSeverity(*minSev)
	if !ok {
		writeCLIError(stderr, fmt.Errorf("invalid --min-severity %q", *minSev))
		return 2
	}
	if !validFormat(*format) {
		writeCLIError(stderr, fmt.Errorf("invalid --format %q", *format))
		return 2
	}
	if *loadReaders < 0 || *loadWriters < 0 {
		writeCLIError(stderr, fmt.Errorf("concurrent worker counts must be >= 0 (got readers=%d, writers=%d)", *loadReaders, *loadWriters))
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	files, err := runner.LoadMigrations(migArgs)
	if err != nil {
		writeCLIError(stderr, err)
		return 2
	}
	if err := validateInputs(files, *baseline, *dataDump, *statsFile); err != nil {
		writeCLIError(stderr, err)
		return 2
	}

	eng, err := prepareEngines(ctx, *dbEngine, *version, *dsn, *allowRemote, *baseline, *dataDump, *statsFile, stderr)
	if err != nil {
		writeCLIError(stderr, err)
		return 2
	}
	defer func() {
		tctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := eng.Teardown(tctx); err != nil {
			writeCLIError(stderr, fmt.Errorf("teardown scratch database: %w", err))
		}
	}()

	return executeMigrations(ctx, eng, files, *checksum, *requireRollback, *loadReaders, *loadWriters, *restoreDrill, *format, threshold, stdout, stderr)
}

// executeMigrations runs the rehearsal, renders the report, and maps the
// outcome to the process exit code: 2 for tool errors, 1 for a failed
// migration or findings at/above the severity threshold, else 0.
func executeMigrations(ctx context.Context, eng engine.Engine, files []string, checksum, requireRollback bool, loadReaders, loadWriters int, restoreDrill bool, format string, threshold checks.Severity, stdout, stderr io.Writer) int {
	r := runner.New(eng, runner.WithChecksum(checksum), runner.WithRequireRollback(requireRollback), runner.WithConcurrentLoad(loadReaders, loadWriters), runner.WithRestoreDrill(restoreDrill))
	results, runErr := r.Run(ctx, files)

	if err := report.Render(stdout, results, format); err != nil {
		writeCLIError(stderr, fmt.Errorf("render report: %w", err))
		return 2
	}

	if runErr != nil {
		// A failed migration is reported as a critical finding, not a
		// tool error — exit 1, matching the severity threshold rules.
		writeCLIError(stderr, runErr)
		return 1
	}
	if report.MaxSeverity(results).Rank() >= threshold.Rank() {
		return 1
	}
	return 0
}

func newEngine(ctx context.Context, name, version, dsn string, allowRemote bool, progress io.Writer) (engine.Engine, error) {
	opts := engine.Options{
		Version:            version,
		DSN:                dsn,
		AllowRemoteScratch: allowRemote,
		Progress:           progress,
	}
	switch engine.Dialect(name) {
	case engine.Postgres:
		opts.Engine = engine.Postgres
		return postgres.New(ctx, opts)
	case engine.MySQL:
		opts.Engine = engine.MySQL
		return mysql.New(ctx, opts)
	case engine.SQLite:
		opts.Engine = engine.SQLite
		return sqlite.New(ctx, opts)
	case engine.MSSQL:
		opts.Engine = engine.MSSQL
		return mssql.New(ctx, opts)
	case engine.Oracle:
		opts.Engine = engine.Oracle
		return oracle.New(ctx, opts)
	default:
		return nil, fmt.Errorf("unknown engine %q (supported: postgres, mysql, sqlite, mssql, oracle)", name)
	}
}

// engSetup loads baseline, data dump, and synthetic rows, then tears down
// its own connection. Called before migrations run.
func engSetup(ctx context.Context, eng engine.Engine, baseline, dataDump, statsFile string) error {
	conn, err := eng.Connect(ctx)
	if err != nil {
		return fmt.Errorf("connect to scratch database: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if baseline != "" {
		if err := loadSQLFile(ctx, conn, baseline); err != nil {
			return fmt.Errorf("load baseline %q: %w", baseline, err)
		}
	}
	if dataDump != "" {
		if err := loadSQLFile(ctx, conn, dataDump); err != nil {
			return fmt.Errorf("load data dump %q: %w", dataDump, err)
		}
	}
	if statsFile != "" {
		stats, err := synth.LoadStats(statsFile)
		if err != nil {
			return fmt.Errorf("read stats file %q: %w", statsFile, err)
		}
		if err := synth.Generate(ctx, conn, eng.Dialect(), stats); err != nil {
			return fmt.Errorf("generate synthetic data: %w", err)
		}
	}
	return nil
}

func parseSeverity(s string) (checks.Severity, bool) {
	switch checks.Severity(s) {
	case checks.Info, checks.Warning, checks.Critical:
		return checks.Severity(s), true
	}
	return "", false
}

func validFormat(format string) bool {
	switch format {
	case "text", "json", "markdown":
		return true
	default:
		return false
	}
}

func validateInputs(migrations []string, baseline, dataDump, statsFile string) error {
	for _, path := range migrations {
		if err := validateReadableFile(path, "migration"); err != nil {
			return err
		}
	}
	for _, input := range []struct{ label, path string }{{"baseline", baseline}, {"data dump", dataDump}} {
		if input.path == "" {
			continue
		}
		if err := validateReadableFile(input.path, input.label); err != nil {
			return err
		}
	}
	if statsFile != "" {
		if err := validateReadableFile(statsFile, "stats"); err != nil {
			return err
		}
		if _, err := synth.LoadStats(statsFile); err != nil {
			return fmt.Errorf("invalid stats file %q: %w", statsFile, err)
		}
	}
	return nil
}

func validateReadableFile(path, label string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s file %q: %w", label, path, err)
	}
	info, statErr := file.Stat()
	closeErr := file.Close()
	if statErr != nil {
		return fmt.Errorf("inspect %s file %q: %w", label, path, statErr)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s path %q is not a regular file", label, path)
	}
	if closeErr != nil {
		return fmt.Errorf("close %s file %q: %w", label, path, closeErr)
	}
	return nil
}

// loadSQLFile executes a dump file statement-by-statement so multi-
// statement files and dump tools' output both work on any driver.
func loadSQLFile(ctx context.Context, db *sql.DB, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, stmt := range checks.SplitStatements(string(data)) {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

const usage = `shakedown — rehearse database migrations against a throwaway database

Usage:
  shakedown [flags] <migration.sql|dir>...

Flags:
  --engine ENGINE        postgres (default), mysql, sqlite, mssql, oracle
  --version VER          image version (pg: 16|latest, mysql: 8.4,
                         mariadb:11.4, mssql: 2022-latest, oracle: 23-slim-faststart)
  --dsn DSN              use an existing scratch DB instead of Docker
  --allow-remote-scratch permit non-local DSN hosts (never use on prod)
  --baseline FILE        schema-only SQL dump to load first
  --data FILE            optional data dump to load after baseline
  --stats FILE           synthetic rows: lines of "table rows"
  --format FMT           text (default), json, or markdown
  --min-severity SEV     info|warning|critical (default warning)
  --no-interactive       disable the interactive setup wizard (use flags only)
  --checksum             verify table contents restored after rollback
                         (content hashes, not just row counts)
  --require-rollback     fail when a migration has no paired down migration
  --concurrent-readers N background reader workers during rehearsal (0 = off)
  --concurrent-writers N background writer workers during rehearsal (0 = off)
  --restore-drill        dump pre-migration state, restore it afterwards
                         into a side database, and verify it matches

Examples:
  shakedown --version 16 --baseline schema.sql migrations/
  shakedown --engine mysql --version 8.4 --data dump.sql migrations/
  shakedown --engine postgres --dsn 'postgres://u:p@localhost:5432/scratch' 001_*.sql

Commands:
  shakedown init <engine> [version]  pull an engine image (version defaults per engine)
  shakedown cleanup                 remove labeled leftover scratch containers
  shakedown --cleanup-dry-run       list matching containers without removing them

Exit codes: 0 clean, 1 findings >= --min-severity, 2 tool/input error.
`

// expandShorthands rewrites single-letter flags to their long forms:
// -e engine, -v version, -d dsn, -b baseline, -D data, -s stats,
// -f format, -m min-severity, -c checksum, -r concurrent-readers,
// -w concurrent-writers. Supports "-f json" and "-f=json".
func expandShorthands(args []string) []string {
	long := map[byte]string{
		'e': "engine", 'v': "version", 'd': "dsn", 'b': "baseline",
		'D': "data", 's': "stats", 'f': "format", 'm': "min-severity",
		'c': "checksum", 'r': "concurrent-readers", 'w': "concurrent-writers",
	}
	out := make([]string, 0, len(args))
	for i := range len(args) {
		a := args[i]
		if len(a) > 0 && a[0] == '-' && len(a) > 1 && a[1] != '-' {
			// Combined or single short flags: -v, -vf, -f=json, -ef=16, etc.
			// Walk each character after the leading '-'.
			for j := 1; j < len(a); j++ {
				c := a[j]
				name, ok := long[c]
				if !ok {
					// Unknown short flag: keep as-is and let flag parsing reject it.
					out = append(out, a)
					break
				}
				if j+1 < len(a) && a[j+1] == '=' {
					out = append(out, "--"+name+"="+a[j+2:])
					break
				}
				out = append(out, "--"+name)
			}
			continue
		}
		if len(a) > 1 && a[0] == '-' && a[1] != '-' && len(a) > 2 && a[2] == '=' {
			// Long flag with inline value: --engine=postgres
			out = append(out, a)
			continue
		}
		out = append(out, a)
	}
	return out
}

// stdinIsTTY reports whether stdin is an interactive terminal. Checking
// ModeCharDevice is not enough: /dev/null is also a character device.
func stdinIsTTY() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

func engineVersionGroup(eng, ver *string) *huh.Group {
	return huh.NewGroup(
		huh.NewSelect[string]().
			Title("Database engine").
			Options(
				huh.NewOption("PostgreSQL", "postgres"),
				huh.NewOption("MySQL / MariaDB", "mysql"),
				huh.NewOption("SQLite (no Docker)", "sqlite"),
				huh.NewOption("SQL Server", "mssql"),
				huh.NewOption("Oracle", "oracle"),
			).
			Value(eng),
		huh.NewInput().
			Title("Image version").
			Description("blank = engine default — e.g. 16, 8.4, mariadb:11.4, 2022-latest").
			Value(ver),
	).Title("Target database").
		Description("Ctrl+C cancels the wizard.")
}

func migrationGroup(mig *string, validate func(string) error) *huh.Group {
	return huh.NewGroup(
		huh.NewFilePicker().
			Title("Migration file or directory").
			Description("an up-migration .sql file, or a directory of migrations — o/→ opens folders").
			FileAllowed(true).
			DirAllowed(true).
			Value(mig).
			Validate(validate),
	).Title("Migrations")
}

func startingStateGroup(base, data, stats *string, validateBase, validateData, validateStats func(string) error) *huh.Group {
	return huh.NewGroup(
		huh.NewFilePicker().
			Title("Baseline schema dump").
			Description("optional — schema-only SQL of the current database — tab skips").
			FileAllowed(true).
			DirAllowed(false).
			AllowedTypes([]string{".sql"}).
			Value(base).
			Validate(validateBase),
		huh.NewFilePicker().
			Title("Data dump").
			Description("optional — data SQL loaded after the baseline — tab skips").
			FileAllowed(true).
			DirAllowed(false).
			AllowedTypes([]string{".sql"}).
			Value(data).
			Validate(validateData),
		huh.NewFilePicker().
			Title("Stats file").
			Description("optional — 'table rows' per line for synthetic volume — tab skips").
			FileAllowed(true).
			DirAllowed(false).
			Value(stats).
			Validate(validateStats),
	).Title("Starting state").
		Description("Optional files; press tab to skip one.")
}

func reportGroup(format *string, checksum, requireRollback *bool) *huh.Group {
	return huh.NewGroup(
		huh.NewSelect[string]().
			Title("Output format").
			Options(
				huh.NewOption("Text (colored)", "text"),
				huh.NewOption("JSON", "json"),
				huh.NewOption("Markdown", "markdown"),
			).
			Value(format),
		huh.NewConfirm().
			Title("Verify table contents after rollback (--checksum)?").
			Description("Fingerprints every table before each migration; catches down migrations that restore different values. Slower on large databases.").
			Value(checksum),
		huh.NewConfirm().
			Title("Require a down migration for every migration (--require-rollback)?").
			Description("A missing down.sql becomes a critical finding instead of informational.").
			Value(requireRollback),
	).Title("Report").
		Description("The rehearsal starts after this step.")
}

// interactive runs a guided setup wizard when shakedown is invoked bare
// on a terminal. Flags the user already passed are used as the wizard's
// defaults. It returns the migration path, or nil if the user cancelled.
func interactive(fs *flag.FlagSet, stderr io.Writer) ([]string, error) {
	flagVal := func(name string) string {
		if f := fs.Lookup(name); f != nil {
			return f.Value.String()
		}
		return ""
	}

	eng, ver := flagVal("engine"), flagVal("version")
	base, data, stats := flagVal("baseline"), flagVal("data"), flagVal("stats")
	format := flagVal("format")
	checksum := flagVal("checksum") == "true"
	requireRollback := flagVal("require-rollback") == "true"
	var mig string

	km := wizardKeyMap()

	form := huh.NewForm(
		engineVersionGroup(&eng, &ver),
		migrationGroup(&mig, validateMigrationPath),
		startingStateGroup(&base, &data, &stats, validateOptionalFile, validateOptionalFile, validateStatsPath),
		reportGroup(&format, &checksum, &requireRollback),
	).WithKeyMap(km).
		WithOutput(stderr)

	if err := form.Run(); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			_, _ = fmt.Fprintln(stderr, "shakedown: setup wizard cancelled")
			return nil, nil
		}
		return nil, fmt.Errorf("setup wizard: %w", err)
	}

	if err := applyWizardValues(fs, eng, ver, base, data, stats, format, checksum, requireRollback); err != nil {
		return nil, err
	}
	return []string{mig}, nil
}

// validateMigrationPath validates exactly what the runner will load, so an
// empty directory or a down-only file fails in the wizard rather than after
// the scratch database has been provisioned.
func validateMigrationPath(s string) error {
	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("choose a migration .sql file or a directory")
	}
	_, err := runner.LoadMigrations([]string{s})
	return err
}

func validateOptionalFile(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	fi, err := os.Stat(s)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return fmt.Errorf("%s is a directory; choose a file", s)
	}
	return nil
}

func validateStatsPath(s string) error {
	if err := validateOptionalFile(s); err != nil {
		return err
	}
	if strings.TrimSpace(s) == "" {
		return nil
	}
	_, err := synth.LoadStats(s)
	return err
}

// wizardKeyMap returns picker keys with vim-style navigation: o/l/right
// descend into directories, h/left/backspace go up. Enter both opens the
// picker and selects the highlighted file or directory; esc closes it.
func wizardKeyMap() *huh.KeyMap {
	km := huh.NewDefaultKeyMap()
	km.FilePicker.Open = key.NewBinding(key.WithKeys("o", "l", "right", "enter"), key.WithHelp("o/→/enter", "browse / select"))
	km.FilePicker.Select = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "select"))
	km.FilePicker.Close = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "close · h/← up"))
	return km
}

func applyWizardValues(fs *flag.FlagSet, eng, ver, base, data, stats, format string, checksum, requireRollback bool) error {
	for _, flagValue := range []struct{ name, value string }{
		{"engine", eng},
		{"version", ver},
		{"baseline", base},
		{"data", data},
		{"stats", stats},
		{"format", format},
		{"checksum", strconv.FormatBool(checksum)},
		{"require-rollback", strconv.FormatBool(requireRollback)},
	} {
		if err := fs.Set(flagValue.name, flagValue.value); err != nil {
			return fmt.Errorf("apply wizard value for --%s: %w", flagValue.name, err)
		}
	}
	return nil
}

// cleanupDocker removes any leftover shakedown-* scratch containers.
// Useful after a crash or kill that bypassed normal teardown. With dryRun
// set it only lists what would be removed.
func cleanupDocker(ctx context.Context, stdout, stderr io.Writer, dryRun bool) int {
	args := []string{"ps", "-aq", "--filter", "label=shakedown=true"}
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		writeCLIError(stderr, fmt.Errorf("docker ps for leftover containers: %w: %s", err, strings.TrimSpace(string(out))))
		return 2
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		_, _ = fmt.Fprintln(stdout, "no leftover shakedown containers")
		return 0
	}
	if dryRun {
		_, _ = fmt.Fprintf(stdout, "would remove %d leftover shakedown container(s)\n", len(ids))
		return 0
	}
	args = append([]string{"rm", "-f"}, ids...)
	if o, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput(); err != nil {
		writeCLIError(stderr, fmt.Errorf("docker rm leftover containers: %w: %s", err, strings.TrimSpace(string(o))))
		return 2
	}
	_, _ = fmt.Fprintf(stdout, "removed %d leftover shakedown container(s)\n", len(ids))
	return 0
}

// writeCLIError is the single rendering path for command-line errors.
func writeCLIError(w io.Writer, err error) {
	_, _ = fmt.Fprintln(w, clierr.Format(err))
}

// initImage maps an engine name plus version to a container image tag.
// Returns "" for engines that do not use a container image.
func initImage(engineName, version string) string {
	switch engineName {
	case "postgres":
		if version == "" {
			version = "16"
		}
		return "postgres:" + version
	case "mysql":
		if version == "" {
			version = "8.4"
		}
		if strings.HasPrefix(version, "mariadb") {
			v := strings.TrimPrefix(strings.TrimPrefix(version, "mariadb"), ":")
			if v == "" {
				v = "11"
			}
			return "mariadb:" + v
		}
		if strings.HasPrefix(version, "mysql") {
			v := strings.TrimPrefix(strings.TrimPrefix(version, "mysql"), ":")
			if v == "" {
				v = "8.4"
			}
			return "mysql:" + v
		}
		if strings.HasPrefix(version, "11") || strings.HasPrefix(version, "10.") {
			return "mariadb:" + version
		}
		return "mysql:" + version
	case "mssql":
		if version == "" {
			version = "2022-latest"
		}
		return "mcr.microsoft.com/mssql/server:" + version
	case "oracle":
		if version == "" {
			version = "23-slim-faststart"
		}
		return "gvenzl/oracle-free:" + version
	case "sqlite":
		return ""
	default:
		return ""
	}
}

// initCmd implements the `shakedown init <engine> <version>` command: it
// pulls the requested container image without provisioning a database.
func initCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 || len(args) > 2 {
		_, _ = fmt.Fprintln(stderr, "Usage: shakedown init <engine> [version] (e.g. shakedown init postgres 16; omit version for the default)")
		return 2
	}
	engineName, version := args[0], ""
	if len(args) == 2 {
		version = args[1]
	}
	image := initImage(engineName, version)
	if engineName == "sqlite" {
		writeCLIError(stderr, fmt.Errorf("SQLite does not use a container image; no init or Docker pull is required"))
		return 2
	}
	if image == "" {
		writeCLIError(stderr, fmt.Errorf("unknown engine %q for init (supported container engines: postgres, mysql, mssql, oracle)", engineName))
		return 2
	}
	if err := engine.PullImage(ctx, image, stderr); err != nil {
		writeCLIError(stderr, err)
		return 2
	}
	_, _ = fmt.Fprintf(stdout, "shakedown: pulled %s\n", image)
	return 0
}
