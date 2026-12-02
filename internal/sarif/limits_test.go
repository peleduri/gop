package sarif

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/peleduri/gop/internal/graph"
)

// digest is a hex SHA-256 of parts, for synthetic fingerprints and text.
func digest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

var (
	syntheticOnce sync.Once
	syntheticBase []Result
)

// syntheticLog builds the SARIF log of a generated enterprise and grows it to
// n results by repeating its results with distinct edges and fingerprints:
// Build on a graph with tens of thousands of fixable edges takes minutes,
// and Limit only reads the results.
func syntheticLog(t *testing.T, n int) (*Log, map[string]int) {
	t.Helper()
	syntheticOnce.Do(func() {
		l, err := Build(graph.SyntheticEnterprise(1, 8, 2000, 120, 300), Options{Version: "vTEST"})
		if err == nil {
			syntheticBase = l.Runs[0].Results
		}
	})
	rs := syntheticBase
	if len(rs) == 0 {
		t.Fatal("no results")
	}
	out := make([]Result, 0, n)
	sev := map[string]int{}
	for i := 0; len(out) < n; i++ {
		r := rs[i%len(rs)]
		if k := i / len(rs); k > 0 {
			r.Properties.Edge = fmt.Sprintf("%s#%d", r.Properties.Edge, k)
			r.PartialFingerprints = map[string]string{FingerprintKey: digest(r.PartialFingerprints[FingerprintKey], fmt.Sprint(k))}
		}
		sev[r.Properties.Severity]++
		out = append(out, r)
	}
	sortResults(out)
	return newLog("vTEST", out), sev
}

// TestLimitCapsResults: 30,000 fixable edges become at most MaxResultsPerRun
// results, every critical and high one kept, in the log's order, with one
// notification giving the dropped count, under the gzip size limit.
func TestLimitCapsResults(t *testing.T) {
	l, sev := syntheticLog(t, 30000)
	if sev[SeverityCritical]+sev[SeverityHigh] >= MaxResultsPerRun || sev[SeverityLow]+sev[SeverityMedium] < 30000-MaxResultsPerRun {
		t.Fatalf("fixture severities %v cannot test the cut", sev)
	}
	cut, err := Limit(l, 0)
	if err != nil {
		t.Fatal(err)
	}
	rs := l.Runs[0].Results
	if cut.Total != 30000 || cut.Kept != MaxResultsPerRun || len(rs) != MaxResultsPerRun || cut.Dropped() != 30000-MaxResultsPerRun {
		t.Fatalf("cut %+v, %d results", cut, len(rs))
	}
	kept := map[string]int{}
	for _, r := range rs {
		kept[r.Properties.Severity]++
	}
	if kept[SeverityCritical] != sev[SeverityCritical] || kept[SeverityHigh] != sev[SeverityHigh] {
		t.Errorf("kept %v of %v: every critical and high result must stay", kept, sev)
	}
	// The kept results stay in the log's display order.
	sorted := append([]Result(nil), rs...)
	sortResults(sorted)
	for i := range rs {
		if rs[i].Properties.Edge != sorted[i].Properties.Edge {
			t.Fatalf("result %d out of order: %s, want %s", i, rs[i].Properties.Edge, sorted[i].Properties.Edge)
		}
	}
	inv := l.Runs[0].Invocations
	if len(inv) != 1 || !inv[0].ExecutionSuccessful || len(inv[0].ToolExecutionNotifications) != 1 {
		t.Fatalf("invocations %+v", inv)
	}
	n := inv[0].ToolExecutionNotifications[0]
	if n.Level != "warning" || !strings.Contains(n.Message.Text, "left out 5000 of 30000") || !strings.Contains(n.Message.Text, "--split-by-repo") {
		t.Errorf("notification %+v", n)
	}
	size, err := gzipSize(l)
	if err != nil {
		t.Fatal(err)
	}
	if size > MaxGzipBytes {
		t.Errorf("gzip size %d over %d", size, MaxGzipBytes)
	}
	validate(t, loadSARIFSchema(t), encode(t, l))

	// The same log is always cut the same way.
	l2, _ := syntheticLog(t, 30000)
	if _, err := Limit(l2, 0); err != nil {
		t.Fatal(err)
	}
	for i, r := range l2.Runs[0].Results {
		if r.PartialFingerprints[FingerprintKey] != rs[i].PartialFingerprints[FingerprintKey] {
			t.Fatalf("second cut differs at %d", i)
		}
	}
}

// TestLimitMaxResults: --max-results keeps the most severe first.
func TestLimitMaxResults(t *testing.T) {
	l, _ := syntheticLog(t, 600)
	cut, err := Limit(l, 50)
	if err != nil {
		t.Fatal(err)
	}
	rs := l.Runs[0].Results
	if cut.Kept != 50 || len(rs) != 50 || cut.Reason != "results" {
		t.Fatalf("cut %+v", cut)
	}
	for _, r := range rs {
		if r.Properties.Severity != SeverityCritical {
			t.Fatalf("kept a %s result before every critical one", r.Properties.Severity)
		}
	}
}

// TestLimitSize: a log over the gzip file limit is cut until it fits.
func TestLimitSize(t *testing.T) {
	l, _ := syntheticLog(t, 2000)
	// Locations past the per-result limit are dropped; long incompressible
	// messages make the file too big.
	l.Runs[0].Results[0].Locations = make([]Location, MaxLocationsPerResult+5)
	for i := range l.Runs[0].Results {
		var b strings.Builder
		for j := range 200 {
			b.WriteString(digest(fmt.Sprint(i, j)))
		}
		l.Runs[0].Results[i].Message.Text = b.String()
	}
	cut, err := Limit(l, 0)
	if err != nil {
		t.Fatal(err)
	}
	size, err := gzipSize(l)
	if err != nil {
		t.Fatal(err)
	}
	if cut.Reason != "size" || cut.Dropped() == 0 || size > MaxGzipBytes {
		t.Errorf("cut %+v, gzip size %d", cut, size)
	}
	for _, r := range l.Runs[0].Results {
		if len(r.Locations) > MaxLocationsPerResult {
			t.Errorf("%d locations", len(r.Locations))
		}
	}
}

// TestLimitUnderLimits: a log within the limits is unchanged.
func TestLimitUnderLimits(t *testing.T) {
	l := build(t, load(t), Options{Version: "vTEST"})
	before := encode(t, l)
	cut, err := Limit(l, 0)
	if err != nil {
		t.Fatal(err)
	}
	if cut.Dropped() != 0 || string(encode(t, l)) != string(before) {
		t.Errorf("log under the limits changed: %+v", cut)
	}
}
