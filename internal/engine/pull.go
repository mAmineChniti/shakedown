package engine

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// pullHeartbeatEvery is how often PullImage reports elapsed time when
// docker has not emitted visible progress (slow or stalled downloads).
const pullHeartbeatEvery = 5 * time.Second

// PullImage pulls a container image with `docker pull`, streaming a
// human-readable progress summary to progress (layer downloads with
// percentages, completions, Docker's final status line, and an elapsed-time
// heartbeat every few seconds while a download is slow or stalled). It waits
// for the pull to finish and returns an error wrapping any failure, so
// callers never start a container against a half-pulled or missing image
// with no feedback. A nil progress writer discards output but still waits.
func PullImage(ctx context.Context, image string, progress io.Writer) error {
	if progress == nil {
		progress = io.Discard
	}
	pw := newPullProgress(image, progress)
	pw.Start()
	done := make(chan struct{})
	go pw.watchHeartbeats(done)
	cmd := exec.CommandContext(ctx, "docker", "pull", image)
	cmd.Stdout = pw
	cmd.Stderr = pw
	err := cmd.Run()
	close(done)
	if err != nil {
		pw.Finish(false)
		return fmt.Errorf("docker pull %s: %w", image, err)
	}
	pw.Finish(true)
	return nil
}

// pullProgress turns docker's interleaved layer-progress stream (lines
// terminated by \r or \n, progress bars like "[====> ]  25MB/100MB") into
// throttled one-line updates: a layer's percentage is only re-emitted when
// it changes. Status lines pass through verbatim.
type pullProgress struct {
	mu       sync.Mutex
	w        io.Writer
	image    string
	buf      []byte
	lastPct  map[string]int
	lineOpen bool // last emit was a \r progress update without newline
	finished bool
	start    time.Time
	lastEmit time.Time
}

func newPullProgress(image string, w io.Writer) *pullProgress {
	now := time.Now()
	return &pullProgress{w: w, image: image, lastPct: map[string]int{}, start: now, lastEmit: now}
}

// Start prints the opening "Pulling <image>..." line so the user gets
// feedback immediately, before docker's first output arrives.
func (p *pullProgress) Start() {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = fmt.Fprintf(p.w, "Pulling %s...\n", p.image)
	p.lastEmit = time.Now()
}

// watchHeartbeats reports elapsed pull time every pullHeartbeatEvery while
// no visible progress has been emitted, until done is closed.
func (p *pullProgress) watchHeartbeats(done <-chan struct{}) {
	ticker := time.NewTicker(pullHeartbeatEvery)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			p.heartbeat()
		}
	}
}

// heartbeat emits one elapsed-time line if nothing visible has been emitted
// for at least pullHeartbeatEvery. It is a no-op after Finish.
func (p *pullProgress) heartbeat() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished {
		return
	}
	now := time.Now()
	if now.Sub(p.lastEmit) < pullHeartbeatEvery {
		return
	}
	p.lastEmit = now
	_, _ = fmt.Fprintf(p.w, "\rPulling %s... %s elapsed", p.image, now.Sub(p.start).Round(time.Second))
	p.lineOpen = true
}

var pullSizeRe = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*([KMGT]?B)\s*/\s*([0-9]+(?:\.[0-9]+)?)\s*([KMGT]?B)`)

func (p *pullProgress) Write(data []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.buf = append(p.buf, data...)
	for {
		i := indexLineEnd(p.buf)
		if i < 0 {
			break
		}
		line := string(p.buf[:i])
		p.buf = p.buf[i+1:]
		p.emit(line)
	}
	return len(data), nil
}

// Finish flushes any partial trailing line and terminates an open progress
// line with a newline. On success it also reports the total pull time when
// the pull took more than a second. Safe to call once after the command
// exits.
func (p *pullProgress) Finish(success bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.finished {
		return
	}
	p.finished = true
	if len(p.buf) > 0 {
		p.emit(string(p.buf))
		p.buf = nil
	}
	if p.lineOpen {
		_, _ = fmt.Fprintln(p.w)
		p.lineOpen = false
	}
	if success {
		if elapsed := time.Since(p.start).Round(time.Second); elapsed >= time.Second {
			_, _ = fmt.Fprintf(p.w, "Pulled %s in %s\n", p.image, elapsed)
		}
	}
}

func indexLineEnd(b []byte) int {
	for i, c := range b {
		if c == '\n' || c == '\r' {
			return i
		}
	}
	return -1
}

func (p *pullProgress) emit(raw string) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return
	}
	if layer, pct, cur, total, ok := parseProgress(line); ok {
		if p.lastPct[layer] == pct {
			return
		}
		p.lastPct[layer] = pct
		p.lastEmit = time.Now()
		_, _ = fmt.Fprintf(p.w, "\rPulling %s: layer %s %d%% (%s/%s)", p.image, layer, pct, cur, total)
		p.lineOpen = true
		return
	}
	if p.lineOpen {
		_, _ = fmt.Fprintln(p.w)
		p.lineOpen = false
	}
	p.lastEmit = time.Now()
	_, _ = fmt.Fprintln(p.w, line)
}

// parseProgress extracts (layerID, percent, current, total) from a docker
// progress segment such as "a1b2c3: Downloading [====> ] 25MB/100MB".
func parseProgress(line string) (string, int, string, string, bool) {
	m := pullSizeRe.FindStringSubmatch(line)
	if m == nil {
		return "", 0, "", "", false
	}
	layer := line
	if i := strings.IndexByte(line, ':'); i > 0 {
		layer = strings.TrimSpace(line[:i])
	}
	curVal, err1 := strconv.ParseFloat(m[1], 64)
	totVal, err2 := strconv.ParseFloat(m[3], 64)
	if err1 != nil || err2 != nil || totVal <= 0 {
		return "", 0, "", "", false
	}
	curBytes := curVal * unitMultiplier(m[2])
	totBytes := totVal * unitMultiplier(m[4])
	pct := int(curBytes * 100 / totBytes)
	return layer, pct, m[1] + m[2], m[3] + m[4], true
}

func unitMultiplier(u string) float64 {
	switch strings.ToUpper(u) {
	case "KB", "K":
		return 1e3
	case "MB", "M":
		return 1e6
	case "GB", "G":
		return 1e9
	case "TB", "T":
		return 1e12
	default:
		return 1
	}
}
