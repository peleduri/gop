package demo

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/schema"
	"github.com/peleduri/gop/internal/testutil"
)

// xlCounts is the golden summary of the xl graph: counts only, not bytes.
func xlCounts(g *graph.Graph) []byte {
	kinds := map[string]int{}
	for _, n := range g.Nodes {
		kinds["node "+string(n.Kind)]++
	}
	for _, e := range g.Edges {
		kinds["edge "+string(e.Kind)]++
	}
	var agents, outsiders, danger int
	for _, n := range g.Nodes {
		if !graph.IsAgent(n) {
			continue
		}
		agents++
		if n.Attrs[graph.AttrAgentExposure] == graph.ExposureOutsiders {
			outsiders++
		}
		if n.Attrs[graph.AttrAgentTools] != "" {
			danger++
		}
	}
	var notOwner int
	for _, c := range g.Coverage {
		if strings.HasPrefix(c.Reason, "token is not an org owner") {
			notOwner++
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "nodes %d\nedges %d\ncoverage %d\ncoverage not org owner %d\nagent workflows %d\nagent outsiders %d\nagent dangerous mode %d\n",
		len(g.Nodes), len(g.Edges), len(g.Coverage), notOwner, agents, outsiders, danger)
	keys := make([]string, 0, len(kinds))
	for k := range kinds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "%s %d\n", k, kinds[k])
	}
	return b.Bytes()
}

// TestXL: the extra-large size is deterministic, has the enterprise shape it
// promises and validates clean. The golden holds counts only.
func TestXL(t *testing.T) {
	if testing.Short() {
		t.Skip("xl demo graph")
	}
	start := time.Now()
	g := Generate(Options{Seed: 1, Size: SizeXL})
	a := serialize(t, g)
	if el := time.Since(start); el > 30*time.Second {
		t.Errorf("xl took %v, want well under 60s", el)
	}
	if !bytes.Equal(a, serialize(t, Generate(Options{Seed: 1, Size: SizeXL}))) {
		t.Fatal("xl: two runs with the same seed differ")
	}
	testutil.Golden(t, "xl_counts.txt", xlCounts(g))

	if n := countKind(g, graph.KindOrg); n != 40 {
		t.Errorf("xl: %d orgs, want 40", n)
	}
	if n := countKind(g, graph.KindRepo); n < 14000 || n > 16000 {
		t.Errorf("xl: %d repos, want about 15,000", n)
	}
	if n := countKind(g, graph.KindWorkflow); n < 2000 {
		t.Errorf("xl: %d workflows, want thousands", n)
	}
	if n := len(g.Coverage); n < 6000 || n > 7000 {
		t.Errorf("xl: %d coverage entries, want about 6,500", n)
	}
	var agents, outsiders, danger int
	kinds := map[string]bool{}
	for _, n := range g.Nodes {
		if graph.IsAgent(n) {
			agents++
			kinds[n.Attrs[graph.AttrAgent]] = true
			if n.Attrs[graph.AttrAgentExposure] == graph.ExposureOutsiders {
				outsiders++
			}
			if n.Attrs[graph.AttrAgentTools] != "" {
				danger++
			}
		}
	}
	if agents < 240 || agents > 260 || outsiders == 0 || danger == 0 || len(kinds) < 4 {
		t.Errorf("xl agents %d (outsiders %d, dangerous mode %d, kinds %v)", agents, outsiders, danger, kinds)
	}

	r, err := schema.Validate(a)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Valid || len(r.Errors) != 0 || len(r.Warnings) != 0 {
		t.Errorf("xl: valid=%v errors=%v warnings=%v", r.Valid, first(r.Errors), first(r.Warnings))
	}
	for _, n := range g.Nodes {
		if o := graph.OrgOf(n.ID); o != "" && !orgRe.MatchString(strings.TrimPrefix(o, "org:")) {
			t.Fatalf("xl: org name in %s", n.ID)
		}
	}
}

func first[T any](s []T) []T {
	if len(s) > 3 {
		return s[:3]
	}
	return s
}
