// Package report renders migration rehearsal results as text, JSON, or
// markdown (for PR comments).
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/mAmineChniti/shakedown/internal/checks"
	"github.com/mAmineChniti/shakedown/internal/runner"
)

// ansi colors; disabled automatically for non-terminals and NO_COLOR.
const (
	cReset  = "\x1b[0m"
	cBold   = "\x1b[1m"
	cDim    = "\x1b[2m"
	cRed    = "\x1b[31m"
	cGreen  = "\x1b[32m"
	cYellow = "\x1b[33m"
	cCyan   = "\x1b[36m"
)

func useColor(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func paint(color, s string, on bool) string {
	if !on {
		return s
	}
	return color + s + cReset
}

func sevColor(s checks.Severity, on bool) string {
	switch s {
	case checks.Critical:
		return paint(cRed+cBold, string(s), on)
	case checks.Warning:
		return paint(cYellow, string(s), on)
	default:
		return paint(cCyan, string(s), on)
	}
}

// Render writes results in the requested format.
func Render(w io.Writer, results []runner.MigrationResult, format string) error {
	switch format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(results)
	case "markdown", "md":
		return renderMarkdown(w, results)
	default:
		return renderText(w, results, useColor(w))
	}
}

// MaxSeverity returns the highest severity across all findings and
// migration errors, used for threshold exit codes.
func MaxSeverity(results []runner.MigrationResult) checks.Severity {
	max := checks.Info
	consider := func(fs []checks.Finding) {
		for _, f := range fs {
			if f.Severity.Rank() > max.Rank() {
				max = f.Severity
			}
		}
	}
	for _, r := range results {
		if r.Err != "" && checks.Critical.Rank() > max.Rank() {
			max = checks.Critical
		}
		consider(r.Findings)
		consider(r.Rollback)
	}
	return max
}

func renderText(w io.Writer, results []runner.MigrationResult, color bool) error {
	for _, r := range results {
		status := paint(cGreen, "ok", color)
		if r.Err != "" {
			status = paint(cRed+cBold, "FAILED", color) + ": " + r.Err
		}
		_, _ = fmt.Fprintf(w, "%s  %s  %s\n",
			paint(cBold, r.File, color), status,
			paint(cDim, fmt.Sprintf("(%s, %d rows affected, %d lock observations, %d lock samples)",
				r.Duration.Round(1e6), r.RowsAffected, len(r.Locks), r.LockSamples), color))
		if len(r.Statements) > 1 {
			for _, s := range r.Statements {
				line := fmt.Sprintf("    stmt %d: %d rows (%s) %s", s.Index, s.RowsAffected, s.Duration.Round(1e6), s.Preview)
				if s.Err != "" {
					line += " FAILED: " + s.Err
				}
				_, _ = fmt.Fprintln(w, paint(cDim, line, color))
			}
		}
		for _, l := range r.Locks {
			waited := ""
			if l.WaitSeconds > 0 {
				waited = fmt.Sprintf(" (waited %.2fs)", l.WaitSeconds)
			}
			_, _ = fmt.Fprintf(w, "    %s %s on %s (granted=%v)%s\n",
				paint(cDim, "lock:", color), l.Mode, l.Relation, l.Granted, waited)
		}
		if r.Load != nil {
			_, _ = fmt.Fprintf(w, "    %s %s\n", paint(cDim, "load:", color),
				paint(cDim, fmt.Sprintf("%d reader(s), %d writer(s) over %d table(s): %d queries, %d errors, max latency %s",
					r.Load.Readers, r.Load.Writers, r.Load.Tables, r.Load.Queries, r.Load.Errors,
					r.Load.MaxLatency.Round(1e3)), color))
		}
		for _, f := range r.Findings {
			stmt := ""
			if f.Statement > 0 {
				stmt = fmt.Sprintf(" stmt %d", f.Statement)
			}
			_, _ = fmt.Fprintf(w, "    [%s%s] %s", sevColor(f.Severity, color), paint(cDim, stmt, color), f.Message)
			if f.Evidence != "" {
				_, _ = fmt.Fprintf(w, " %s %s", paint(cDim, "—", color), paint(cDim, f.Evidence, color))
			}
			_, _ = fmt.Fprintln(w)
			if f.Suggestion != "" {
				_, _ = fmt.Fprintf(w, "        %s %s\n",
					paint(cDim, "suggestion:", color), paint(cDim, f.Suggestion, color))
			}
		}
		for _, f := range r.Rollback {
			_, _ = fmt.Fprintf(w, "    [%s/%s] %s", paint(cDim, "rollback", color),
				sevColor(f.Severity, color), f.Message)
			if f.Evidence != "" {
				_, _ = fmt.Fprintf(w, " %s %s", paint(cDim, "—", color), paint(cDim, f.Evidence, color))
			}
			_, _ = fmt.Fprintln(w)
		}
	}
	return nil
}

func renderMarkdown(w io.Writer, results []runner.MigrationResult) error {
	_, _ = fmt.Fprintln(w, "### shakedown migration report")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "| Migration | Result | Duration | Rows | Findings |")
	_, _ = fmt.Fprintln(w, "|---|---|---|---|---|")
	for _, r := range results {
		status := "ok"
		if r.Err != "" {
			status = "**FAILED**: " + r.Err
		}
		n := len(r.Findings) + len(r.Rollback)
		_, _ = fmt.Fprintf(w, "| `%s` | %s | %s | %d | %d |\n",
			r.File, status, r.Duration.Round(1e6), r.RowsAffected, n)
	}
	_, _ = fmt.Fprintln(w)

	sevIcon := func(s checks.Severity) string {
		switch s {
		case checks.Critical:
			return "🔴"
		case checks.Warning:
			return "🟡"
		default:
			return "🔵"
		}
	}
	for _, r := range results {
		var lines []string
		for _, f := range r.Findings {
			lines = append(lines, fmt.Sprintf("- %s **%s**: %s%s%s",
				sevIcon(f.Severity), f.Severity, f.Message, stmtSuffix(f), evSuffix(f)))
			if f.Suggestion != "" {
				lines = append(lines, fmt.Sprintf("  - Suggestion: %s", f.Suggestion))
			}
		}
		if len(r.Statements) > 1 {
			for _, s := range r.Statements {
				line := fmt.Sprintf("- statement %d: %d rows (`%s`)", s.Index, s.RowsAffected, s.Preview)
				if s.Err != "" {
					line += " **FAILED**: " + s.Err
				}
				lines = append(lines, line)
			}
		}
		for _, l := range r.Locks {
			waited := ""
			if l.WaitSeconds > 0 {
				waited = fmt.Sprintf(" (waited %.2fs)", l.WaitSeconds)
			}
			lines = append(lines, fmt.Sprintf("- lock observed: `%s` on `%s`%s", l.Mode, l.Relation, waited))
		}
		if r.LockSamples > 0 {
			lines = append(lines, fmt.Sprintf("- lock samples: %d polls (immediate + adaptive 1ms-to-10ms interval + final sweep)", r.LockSamples))
		}
		if r.Load != nil {
			lines = append(lines, fmt.Sprintf("- concurrent load: %d reader(s), %d writer(s) over %d table(s): %d queries, %d errors, max latency %s",
				r.Load.Readers, r.Load.Writers, r.Load.Tables, r.Load.Queries, r.Load.Errors,
				r.Load.MaxLatency.Round(1e3)))
		}
		for _, f := range r.Rollback {
			lines = append(lines, fmt.Sprintf("- %s **rollback/%s**: %s%s",
				sevIcon(f.Severity), f.Severity, f.Message, evSuffix(f)))
		}
		if len(lines) == 0 {
			continue
		}
		_, _ = fmt.Fprintf(w, "**`%s`**\n\n", r.File)
		for _, l := range lines {
			_, _ = fmt.Fprintln(w, l)
		}
		_, _ = fmt.Fprintln(w)
	}
	return nil
}

func evSuffix(f checks.Finding) string {
	if f.Evidence == "" {
		return ""
	}
	return " (" + f.Evidence + ")"
}

func stmtSuffix(f checks.Finding) string {
	if f.Statement <= 0 {
		return ""
	}
	return fmt.Sprintf(" (statement %d)", f.Statement)
}

// SummaryLine is used by callers that want a one-line verdict.
func SummaryLine(results []runner.MigrationResult) string {
	var b strings.Builder
	for _, r := range results {
		if r.Err != "" {
			fmt.Fprintf(&b, "%s: FAILED; ", r.File)
			continue
		}
		counts := map[checks.Severity]int{}
		for _, f := range r.Findings {
			counts[f.Severity]++
		}
		for _, f := range r.Rollback {
			counts[f.Severity]++
		}
		fmt.Fprintf(&b, "%s: %d critical, %d warnings, %d info; ",
			r.File, counts[checks.Critical], counts[checks.Warning], counts[checks.Info])
	}
	return strings.TrimSuffix(b.String(), "; ")
}
