package engine

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestPullProgressShowsPercentagesAndStatus(t *testing.T) {
	var buf bytes.Buffer
	p := newPullProgress("postgres:16", &buf)
	chunks := []string{
		"16: Pulling from library/postgres\na1b2c3: Pulling fs layer\na1b2c3: Downloading [===>",
		" ] 25MB/100MB\ra1b2c3: Downloading [======> ] 25MB/100MB\r",
		"d4e5f6: Downloading [=========> ] 90MB/100MB\na1b2c3: Download complete\n",
		"Status: Downloaded newer image for postgres:16\n",
	}
	for _, c := range chunks {
		if _, err := p.Write([]byte(c)); err != nil {
			t.Fatal(err)
		}
	}
	p.Finish(true)

	out := buf.String()
	for _, want := range []string{
		"Pulling postgres:16: layer a1b2c3 25% (25MB/100MB)",
		"layer d4e5f6 90% (90MB/100MB)",
		"a1b2c3: Download complete",
		"Status: Downloaded newer image for postgres:16",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	// The duplicate 25% update must be throttled away.
	if n := strings.Count(out, "layer a1b2c3 25%"); n != 1 {
		t.Errorf("25%% update emitted %d times, want 1:\n%s", n, out)
	}
}

func TestParseProgressUnits(t *testing.T) {
	layer, pct, cur, total, ok := parseProgress("x9: Extracting [===> ] 500KB/2MB")
	if !ok || layer != "x9" || pct != 25 || cur != "500KB" || total != "2MB" {
		t.Fatalf("parseProgress = %q %d %q %q %v", layer, pct, cur, total, ok)
	}
	if _, _, _, _, ok := parseProgress("Status: Image is up to date for postgres:16"); ok {
		t.Fatal("status line parsed as progress")
	}
}

func TestPullHeartbeatReportsElapsedWhenStalled(t *testing.T) {
	var buf bytes.Buffer
	p := newPullProgress("postgres:16", &buf)
	p.Start()
	// Simulate a pull that has been going for a while with nothing new.
	p.start = time.Now().Add(-42 * time.Second)
	p.lastEmit = time.Now().Add(-42 * time.Second)
	p.heartbeat()
	out := buf.String()
	if !strings.Contains(out, "Pulling postgres:16...") || !strings.Contains(out, "42s elapsed") {
		t.Fatalf("heartbeat output missing elapsed report:\n%s", out)
	}
	// A second heartbeat immediately after must stay quiet.
	before := buf.Len()
	p.heartbeat()
	if buf.Len() != before {
		t.Fatalf("heartbeat re-emitted too soon:\n%s", buf.String())
	}
	p.Finish(false)
}
