package collect

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// scheduleConfig is what the Action passes on every run of the
// large-enterprise recipe (docs/large-enterprises.md): a cache with
// --resume always on, --incremental and --full-every 7.
func scheduleConfig(dir string) Config {
	return Config{CacheDir: dir, Resume: true, Incremental: true, FullEvery: 7 * 24 * time.Hour}
}

// TestScheduledRecipe runs the recipe's sequence against the fake: the first
// run is full, the second incremental from the cache, a third stops early
// (partial graph), and the fourth, with the same flags, resumes it and ends
// with the graph a full run gives.
func TestScheduledRecipe(t *testing.T) {
	f := newFakeGitHub(t)
	f.etags = true
	dir := filepath.Join(t.TempDir(), "gop-cache")
	cfg := scheduleConfig(dir)

	full := collectRun(t, f, cfg)
	if !full.logged("incremental: full run") {
		t.Fatalf("first run is not a full run: %q", full.logs)
	}
	inc := collectRun(t, f, cfg)
	if !inc.logged("incremental: reusing unchanged repositories") {
		t.Fatalf("second run is not incremental: %q", inc.logs)
	}
	if inc.requests >= full.requests {
		t.Errorf("incremental run sent %d requests, the full run %d", inc.requests, full.requests)
	}
	if normalized(t, inc.g) != normalized(t, full.g) {
		t.Error("the incremental graph differs from the full run's")
	}

	// A run that stops early (the Action's max-requests, or the rate limit).
	stop := cfg
	stop.MaxRequests = 3
	f.resetCounts()
	c := f.client(t)
	stop.Enterprise, stop.Client = "acme", c
	g, err := Collect(context.Background(), stop)
	var pe *PartialError
	if !errors.As(err, &pe) || g == nil || !g.Partial {
		t.Fatalf("stopped run: err %v, partial graph %v", err, g != nil && g.Partial)
	}
	if _, err := os.Stat(filepath.Join(dir, cacheRunFile)); err != nil {
		t.Fatalf("the stopped run left no %s to resume: %v", cacheRunFile, err)
	}

	// The next scheduled run, same flags, resumes and completes.
	next := collectRun(t, f, cfg)
	if next.g.Partial {
		t.Fatal("the resumed run is still partial")
	}
	if normalized(t, next.g) != normalized(t, full.g) {
		t.Error("the resumed graph differs from a full run's")
	}
	if _, err := os.Stat(filepath.Join(dir, cacheRunFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s is left after a complete run: %v", cacheRunFile, err)
	}
}

// scheduleShapes are the enterprise sizes of the runtime table in
// docs/large-enterprises.md, as orgs x repositories of the scaled App fake.
var scheduleShapes = []struct {
	name        string
	orgs, repos int
}{
	{"small", 7, 10}, {"medium", 20, 50}, {"large", 60, 165}, {"xl", 40, 375},
}

// TestScheduleMeasure measures the numbers of the runtime and cost table in
// docs/large-enterprises.md on the scaled App fake (appmemory_test.go: every
// repository has two workflow files and a collaborator): requests of a full
// and of an unchanged incremental run (the per-endpoint accounting), peak
// live heap of collect, and graph.json size raw and gzipped. Hours come from
// gop's own time model (the one gop doctor and the upfront estimate use) over
// the measured requests: one token at 5,000 requests an hour, and App mode
// with --parallel 4, one 5,000 budget per org. Opt in with GOP_MEASURE=1 (all
// sizes) or GOP_MEASURE=<size>.
func TestScheduleMeasure(t *testing.T) {
	want := os.Getenv("GOP_MEASURE")
	if want == "" {
		t.Skip("set GOP_MEASURE=1 to measure")
	}
	for _, s := range scheduleShapes {
		if want != "1" && want != s.name {
			continue
		}
		t.Run(s.name, func(t *testing.T) {
			_, c := scaledAppFake(t, s.orgs, s.repos)
			var stats RequestStats
			cfg := appConfig(c, t)
			cfg.CacheDir = filepath.Join(t.TempDir(), "gop-cache")
			cfg.Incremental, cfg.Resume, cfg.FullEvery = true, true, 7*24*time.Hour
			cfg.Parallel = DefaultParallel
			cfg.Stats = func(st RequestStats) { stats = st }
			stop := heapPeak()
			g, err := Collect(context.Background(), cfg)
			peak := stop()
			if err != nil {
				t.Fatal(err)
			}
			fullReqs := stats.Total.Sent
			var raw bytes.Buffer
			if err := WriteGraph(&raw, g); err != nil {
				t.Fatal(err)
			}
			var gz bytes.Buffer
			zw := gzip.NewWriter(&gz)
			if _, err := zw.Write(raw.Bytes()); err != nil {
				t.Fatal(err)
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := Collect(context.Background(), cfg); err != nil {
				t.Fatal(err)
			}
			incReqs := stats.Total.Sent
			perOrg := make([]int, s.orgs)
			for i := range perOrg {
				perOrg[i] = fullReqs / s.orgs
			}
			tokenMin, _ := tokenModeMinutes(fullReqs, fullReqs, estAppBudget, estAppBudget, time.Hour)
			appMin, _ := appSchedule(perOrg, fullReqs-sum(perOrg), estAppBudget, estAppBudget, time.Hour, DefaultParallel)
			t.Logf("| %s | %d x %d | %d | %d | %s | %s | %.0f MB | %s | %s |", s.name, s.orgs, s.repos, fullReqs, incReqs,
				clock(float64(tokenMin)), clock(math.Ceil(appMin)), float64(peak)/1e6, size(raw.Len()), size(gz.Len()))
		})
	}
}

// clock renders minutes as the table does.
func clock(min float64) string {
	if min < 60 {
		return fmt.Sprintf("%d min", int(math.Max(min, 1)))
	}
	return fmt.Sprintf("%.1f h", min/60)
}

// size renders bytes as the table does.
func size(n int) string {
	switch {
	case n >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	default:
		return fmt.Sprintf("%d KB", (n+999)/1000)
	}
}
