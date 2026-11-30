package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/findings"
	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/sarif"
	gschema "github.com/peleduri/gop/internal/schema"
	"github.com/peleduri/gop/internal/summary"
	"github.com/peleduri/gop/internal/testutil"
)

func renderFindings(t *testing.T, g *graph.Graph, prev *FindingsDoc) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := Render(&b, g, Options{Format: "json", Version: "v9.9.9-golden", PreviousFindings: prev}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func validFindings(t *testing.T, out []byte) *FindingsDoc {
	t.Helper()
	ps, err := gschema.ValidateFindings(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		t.Errorf("schema: %s: %s", p.Pointer, p.Message)
	}
	doc, err := ReadFindings(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// TestGoldenFindingsJSON: the acme graph's findings document, valid against
// its schema and byte-identical on two runs.
func TestGoldenFindingsJSON(t *testing.T) {
	g := loadAcme(t)
	out := renderFindings(t, g, nil)
	if again := renderFindings(t, loadAcme(t), nil); !bytes.Equal(out, again) {
		t.Error("two runs on the same graph give different JSON")
	}
	doc := validFindings(t, out)
	if len(doc.Findings) == 0 || doc.Coverage.Total != len(g.Coverage) || len(doc.Coverage.Entries) != len(g.Coverage) {
		t.Errorf("%d findings, coverage %d (%d entries), want findings and %d entries", len(doc.Findings), doc.Coverage.Total, len(doc.Coverage.Entries), len(g.Coverage))
	}
	testutil.Golden(t, "findings.json", out, "v9.9.9-golden")
}

// TestFindingIDsShared: every finding's ID equals the SARIF gopFinding/v1
// fingerprint of the same result and the gop summary top[].id.
func TestFindingIDsShared(t *testing.T) {
	g := loadAcme(t)
	doc := validFindings(t, renderFindings(t, g, nil))
	log, err := sarif.Build(g, sarif.Options{IncludePossible: true})
	if err != nil {
		t.Fatal(err)
	}
	fromSARIF := map[string]bool{}
	for _, r := range log.Runs[0].Results {
		id := r.PartialFingerprints[findings.IDKey]
		if len(id) != findings.IDLength || !strings.HasPrefix(r.PartialFingerprints[sarif.FingerprintKey], id) {
			t.Errorf("SARIF fingerprints %v: gopFinding/v1 is not the prefix of gopFixableEdge/v1", r.PartialFingerprints)
		}
		fromSARIF[id] = true
	}
	s, err := summary.Build(g, summary.Options{Top: summary.MaxTop})
	if err != nil {
		t.Fatal(err)
	}
	fromSummary := map[string]bool{}
	for _, f := range s.Top {
		fromSummary[f.ID] = true
	}
	for _, f := range doc.Findings {
		if !fromSARIF[f.ID] || !fromSummary[f.ID] {
			t.Errorf("finding %s (%s %s): in SARIF %v, in summary %v", f.ID, f.Rule, f.Edge, fromSARIF[f.ID], fromSummary[f.ID])
		}
	}
	if len(doc.Findings) != len(fromSARIF) {
		t.Errorf("%d findings, %d distinct SARIF IDs", len(doc.Findings), len(fromSARIF))
	}
}

// TestFindingsLifecycle: a fixed finding is closed once, an added one is
// new, the rest recur with first_seen kept; a third run does not list the
// closed finding again.
func TestFindingsLifecycle(t *testing.T) {
	g1 := loadAcme(t)
	run1 := validFindings(t, renderFindings(t, g1, nil))
	if len(run1.Findings) < 3 {
		t.Fatalf("want at least 3 findings in the acme graph, got %d", len(run1.Findings))
	}
	// Run 2 of a mutated graph: one finding fixed, one added. Fake both at
	// the document level so the test does not depend on how one graph edit
	// moves the others.
	t1 := run1.RunAt
	g2 := loadAcme(t)
	g2.CollectedAt = t1.Add(24 * time.Hour)
	run2 := validFindings(t, renderFindings(t, g2, nil))
	fixed := run2.Findings[0]
	run2.Findings = run2.Findings[1:]
	added := fixed
	added.ID, added.Edge = findings.ID("GOP001", "acme-app/new", ".github/workflows/ci.yml", "acme-actions/deploy@main"), "workflow:acme-app/new/.github/workflows/ci.yml USES action:acme-actions/deploy@main"
	run2.Findings = append(run2.Findings, added)
	run2.ApplyPrevious(run1)
	var raw bytes.Buffer
	if err := WriteFindings(&raw, run2); err != nil {
		t.Fatal(err)
	}
	run2 = validFindings(t, raw.Bytes())
	counts := map[string]int{}
	for _, f := range run2.Findings {
		counts[f.Status]++
		if f.FirstSeen == nil {
			t.Fatalf("finding %s has no first_seen", f.ID)
		}
		switch f.Status {
		case StatusRecurring:
			if !f.FirstSeen.Equal(t1) {
				t.Errorf("recurring %s first_seen %s, want %s", f.ID, f.FirstSeen, t1)
			}
		case StatusNew:
			if f.ID != added.ID || !f.FirstSeen.Equal(run2.RunAt) {
				t.Errorf("new finding %s first seen %s", f.ID, f.FirstSeen)
			}
		}
	}
	if counts[StatusNew] != 1 || counts[StatusRecurring] != len(run1.Findings)-1 || len(run2.Closed) != 1 || run2.Closed[0].ID != fixed.ID {
		t.Fatalf("statuses %v, %d closed; want 1 new, %d recurring, 1 closed (%s)", counts, len(run2.Closed), len(run1.Findings)-1, fixed.ID)
	}
	if c := run2.Closed[0]; !c.ClosedAt.Equal(run2.RunAt) || !c.FirstSeen.Equal(t1) || c.Status != StatusClosed {
		t.Errorf("closed finding = %+v", c)
	}
	// Run 3, same as run 2: the closed finding is not listed again, and
	// first_seen carries forward from run 2's document.
	g3 := loadAcme(t)
	g3.CollectedAt = t1.Add(48 * time.Hour)
	run3 := validFindings(t, renderFindings(t, g3, run2))
	for _, f := range run3.Closed {
		if f.ID == fixed.ID {
			t.Error("a finding closed in run 2 is listed again in run 3")
		}
	}
	for _, f := range run3.Findings {
		if f.ID == fixed.ID {
			if f.Status != StatusNew {
				t.Errorf("the fixed finding came back as %s, want new", f.Status)
			}
		} else if f.Status != StatusRecurring || !f.FirstSeen.Equal(t1) {
			t.Errorf("run 3 finding %s: %s first seen %s, want recurring since %s", f.ID, f.Status, f.FirstSeen, t1)
		}
	}
}

// TestFindingsHostile: hostile names stay escaped and the document stays
// valid JSON against its schema.
func TestFindingsHostile(t *testing.T) {
	for name, g := range map[string]*graph.Graph{"hostile": hostileGraph(t), "semantic": semanticGraph(t)} {
		out := renderFindings(t, g, nil)
		if r, bad := testutil.RawUnsafe(string(out)); bad {
			t.Errorf("%s: raw unsafe character %U", name, r)
		}
		if bytes.Contains(out, []byte("</script")) || bytes.Contains(out, []byte("<img")) {
			t.Errorf("%s: raw markup from a name", name)
		}
		var v any
		if err := json.Unmarshal(out, &v); err != nil {
			t.Fatalf("%s: not JSON: %v", name, err)
		}
		validFindings(t, out)
	}
}

// TestFindingsLifecycleGraphs: a pair of graphs where one workflow file is
// renamed (its finding is fixed in the old place and appears in the new
// one) gives exactly 1 closed, 1 new and the rest recurring with first_seen
// kept.
func TestFindingsLifecycleGraphs(t *testing.T) {
	g1 := loadAcme(t)
	run1 := validFindings(t, renderFindings(t, g1, nil))
	per := map[string]int{}
	for _, f := range run1.Findings {
		per[f.Workflow]++
	}
	wf := ""
	for _, f := range run1.Findings {
		if f.Workflow != "" && per[f.Workflow] == 1 && f.Rule == sarif.RuleMutableRef {
			wf = f.Workflow
			break
		}
	}
	if wf == "" {
		t.Fatal("no workflow with exactly one GOP001 finding in the acme graph")
	}
	old, moved := "workflow:"+wf, "workflow:"+strings.TrimSuffix(wf, ".yml")+"-moved.yml"
	g2 := loadAcme(t)
	g2.CollectedAt = g1.CollectedAt.Add(24 * time.Hour)
	g2.OrgCollectedAt = nil
	for i := range g2.Nodes {
		if g2.Nodes[i].ID == old {
			g2.Nodes[i].ID = moved
		}
	}
	for i := range g2.Edges {
		if g2.Edges[i].From == old {
			g2.Edges[i].From = moved
		}
		if g2.Edges[i].To == old {
			g2.Edges[i].To = moved
		}
	}
	run2 := validFindings(t, renderFindings(t, g2, run1))
	counts := map[string]int{}
	for _, f := range run2.Findings {
		counts[f.Status]++
		if f.Status == StatusRecurring && !f.FirstSeen.Equal(run1.RunAt) {
			t.Errorf("recurring %s lost its first_seen: %s", f.ID, f.FirstSeen)
		}
	}
	if counts[StatusNew] != 1 || len(run2.Closed) != 1 || counts[StatusRecurring] != len(run1.Findings)-1 {
		t.Fatalf("statuses %v, %d closed; want 1 new, 1 closed, %d recurring", counts, len(run2.Closed), len(run1.Findings)-1)
	}
	if run2.Closed[0].Workflow != wf {
		t.Errorf("closed %s, want the finding of %s", run2.Closed[0].Workflow, wf)
	}
}
