package report

import (
	"io"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/demo"
	"github.com/peleduri/gop/internal/graph"
)

// controlBuildsFor renders g as HTML and returns how many control graphs the
// render built.
func controlBuildsFor(t *testing.T, g *graph.Graph) int64 {
	t.Helper()
	before := graph.ControlBuilds()
	if err := Render(io.Discard, g, Options{}); err != nil {
		t.Fatal(err)
	}
	return graph.ControlBuilds() - before
}

// TestRenderControlBuildsBounded keeps the number of control graph builds per
// report independent of the graph's size: the base graph, the fast index,
// the ReduceOwners what-if and one per Graph tab what-if fix. Rebuilding per
// principal (a Reach with fixes in a loop) made a 10k-repo report take hours.
// Not parallel: graph.ControlBuilds is process-wide.
func TestRenderControlBuildsBounded(t *testing.T) {
	const bound = 3 + graphWhatIfFixes
	small := controlBuildsFor(t, graph.SyntheticEnterprise(3, 4, 200, 40, 60))
	big := controlBuildsFor(t, graph.SyntheticEnterprise(3, 4, 800, 80, 600))
	if small > bound || big > bound {
		t.Errorf("control graph builds per report: %d (small), %d (10x principals); want at most %d each", small, big, bound)
	}
}

// BenchmarkRender times a full HTML report on the 10k-repo enterprise of the
// engine benchmarks (10 orgs, 10,000 repos, 2,000 action refs, 2,000
// identities and teams).
func BenchmarkRender(b *testing.B) {
	g := graph.SyntheticEnterprise(1, 10, 10000, 2000, 2000)
	b.Run("10k", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := Render(io.Discard, g, Options{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// Budgets for TestRenderXL on gop demo --size xl (40 orgs, about 15,000
// repos, about 250 agent workflows): the targets of the extra-large report
// issue, an HTML page a browser opens (under 5 MB), and a heap peak that
// keeps the whole run well under 8 GB.
const (
	xlHTMLBytes = 5 << 20
	xlPeakBytes = 1 << 30 // heap in use over the loaded graph during one Render (about 250 MB now)
	xlWall      = 2 * time.Minute
)

// TestRenderXL renders both formats on gop demo --size xl and fails on a
// page over 5 MB, a heap peak over the budget or (without -race) a render
// slower than the budget.
func TestRenderXL(t *testing.T) {
	if testing.Short() {
		t.Skip("extra-large demo graph in -short mode")
	}
	g := demo.Generate(demo.Options{Seed: 1, Size: demo.SizeXL})
	for _, format := range []string{"html", "md"} {
		r := renderMeasured(t, g, format)
		t.Logf("%s: %d bytes, peak heap %d MB over the graph, %d MB allocated, %s", format, len(r.out), r.peak>>20, r.alloc>>20, r.wall.Round(time.Millisecond))
		if format == "html" && len(r.out) > xlHTMLBytes {
			t.Errorf("HTML report is %d bytes, budget %d", len(r.out), xlHTMLBytes)
		}
		if r.peak > xlPeakBytes {
			t.Errorf("%s report peaked at %d MB of heap over the loaded graph, budget %d MB", format, r.peak>>20, xlPeakBytes>>20)
		}
		if !raceEnabled && r.wall > xlWall {
			t.Errorf("%s report took %s, budget %s", format, r.wall, xlWall)
		}
	}
}

// BenchmarkRenderXL times both formats on gop demo --size xl and reports
// the bytes written and the heap peak. Run it with -benchtime=1x.
func BenchmarkRenderXL(b *testing.B) {
	g := demo.Generate(demo.Options{Seed: 1, Size: demo.SizeXL})
	for _, format := range []string{"html", "md"} {
		b.Run(format, func(b *testing.B) {
			b.ReportAllocs()
			var r scaleRun
			for b.Loop() {
				r = renderMeasured(b, g, format)
			}
			b.ReportMetric(float64(len(r.out))/(1<<20), "MB/page")
			b.ReportMetric(float64(r.peak)/(1<<20), "MB-peak-heap")
		})
	}
}
