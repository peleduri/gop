package sarif

import (
	"runtime"
	"runtime/metrics"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/graph"
)

// scaleSpec is graph.LargeEnterprise at a quarter of its repos and
// principals, as in the report scale test.
var scaleSpec = graph.LargeSpec{Orgs: 20, Repos: 2000, Actions: 400, Principals: 5000,
	Agents: 66, Owners: 75, OwnedOrgs: 6, ExtraMemberships: 2}

// Budgets for TestBuildScale. Scoring each fix by rescoring every principal
// took about 2m45s and a 5 GB heap peak on scaleSpec; the incremental
// what-if takes about 2 s and 350 MB.
const (
	scalePeakBytes = 1 << 30 // heap in use over the loaded graph during one Build
	scaleWall      = 30 * time.Second
)

func heapInUse() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

type buildRun struct {
	log  *Log
	peak uint64
	wall time.Duration
}

// buildMeasured runs Build on g and samples the heap while it runs.
func buildMeasured(t testing.TB, g *graph.Graph) buildRun {
	t.Helper()
	runtime.GC()
	base := heapInUse()
	stop, done := make(chan struct{}), make(chan uint64)
	go func() {
		var peak uint64
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			peak = max(peak, heapInUse())
			select {
			case <-stop:
				done <- peak
				return
			case <-tick.C:
			}
		}
	}()
	start := time.Now()
	l, err := Build(g, Options{IncludePossible: true})
	if err != nil {
		t.Fatal(err)
	}
	wall := time.Since(start)
	close(stop)
	peak := <-done
	return buildRun{log: l, peak: peak - min(peak, base), wall: wall}
}

// TestBuildScale builds the SARIF log of a large synthetic enterprise and
// fails when the heap peak or (without -race) the wall time regresses
// badly: per-fix what-if scoring must stay incremental.
func TestBuildScale(t *testing.T) {
	if testing.Short() {
		t.Skip("large synthetic graph in -short mode")
	}
	g := graph.SyntheticLarge(1, scaleSpec)
	r := buildMeasured(t, g)
	t.Logf("%d results, peak heap %d MB over the graph, %s", len(r.log.Runs[0].Results), r.peak>>20, r.wall.Round(time.Millisecond))
	if len(r.log.Runs[0].Results) == 0 {
		t.Fatal("no results on the large synthetic enterprise")
	}
	if r.peak > scalePeakBytes {
		t.Errorf("Build peaked at %d MB of heap over the loaded graph, budget %d MB", r.peak>>20, scalePeakBytes>>20)
	}
	if !raceEnabled && r.wall > scaleWall {
		t.Errorf("Build took %s, budget %s", r.wall, scaleWall)
	}
}

// BenchmarkBuildLarge times Build on graph.LargeEnterprise (40 orgs, 8,000
// repos, about a million edges). Run it with -benchtime=1x.
func BenchmarkBuildLarge(b *testing.B) {
	g := graph.SyntheticLarge(1, graph.LargeEnterprise)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Build(g, Options{IncludePossible: true}); err != nil {
			b.Fatal(err)
		}
	}
}
