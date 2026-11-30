package report

import (
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
)

// TestRowsCapLongSections: Options.Rows caps AI agents in CI, pinned
// actions and repos on the top paths at their best rows, says how many were
// left out, and keeps the section counts exact; a negative Rows lists every
// row.
func TestRowsCapLongSections(t *testing.T) {
	g := graph.SyntheticLarge(2, graph.LargeSpec{Orgs: 6, Repos: 300, Actions: 400, Principals: 600, Agents: 30, Owners: 6, OwnedOrgs: 3, ExtraMemberships: 1})
	all := build(g, Options{Top: 10, FixBudget: 5, Rows: -1})
	capped := build(g, Options{Top: 10, FixBudget: 5, Rows: 2})
	if len(all.Agents) != 30 || all.AgentsMore != 0 || all.AgentsMoreLine != "" {
		t.Fatalf("Rows -1: %d agent rows, %d more (%q); want all 30", len(all.Agents), all.AgentsMore, all.AgentsMoreLine)
	}
	// Rows 2 keeps 2 ranked rows, or every outsider-triggerable or
	// dangerous-mode agent when there are more of them.
	if want := max(2, flaggedAgents(all.Agents)); len(capped.Agents) != want || capped.AgentsMore != 30-want {
		t.Errorf("Rows 2: %d agent rows, %d more; want %d and %d", len(capped.Agents), capped.AgentsMore, want, 30-want)
	}
	assertAgentSums(t, capped, 30)
	if capped.AgentLine != all.AgentLine {
		t.Errorf("capping changed the agent counts:\n%s\n%s", capped.AgentLine, all.AgentLine)
	}
	for i, r := range capped.Agents {
		if w := all.Agents[i]; r.Workflow != w.Workflow || r.Reach != w.Reach {
			t.Errorf("agent row %d: %s (%s), want the full list's %s (%s)", i, r.Workflow, r.Reach, w.Workflow, w.Reach)
		}
	}
	if want := "grouped below by agent and who can start them (the counts above include them): " + moreHint + "."; !strings.HasSuffix(capped.AgentsMoreLine, want) {
		t.Errorf("AgentsMoreLine = %q, want it to end %q", capped.AgentsMoreLine, want)
	}
	if n := len(all.Pinned); n > 2 {
		if len(capped.Pinned) != 2 || capped.PinnedMore != n-2 || capped.PinLine != all.PinLine {
			t.Errorf("pinned: %d rows, %d more, line %q; want 2, %d, %q", len(capped.Pinned), capped.PinnedMore, capped.PinLine, n-2, all.PinLine)
		}
		for i := 1; i < len(capped.Pinned); i++ {
			a, b := capped.Pinned[i-1], capped.Pinned[i]
			if !a.Path.Confirmed && b.Path.Confirmed {
				t.Errorf("pinned row %d is possible but row %d is confirmed: confirmed rows come first", i-1, i)
			}
		}
	} else {
		t.Errorf("want more than 2 pinned exposures in the test graph, got %d", n)
	}
	if n := len(all.HardenRepos); n > 2 {
		if len(capped.HardenRepos) != 2 || capped.HardenReposMore != n-2 {
			t.Errorf("top-path repos: %d rows, %d more; want 2 and %d", len(capped.HardenRepos), capped.HardenReposMore, n-2)
		}
	} else {
		t.Errorf("want more than 2 top-path repos in the test graph, got %d", n)
	}
	for _, format := range []string{"html", "md"} {
		var b strings.Builder
		if err := Render(&b, g, Options{Format: format, Rows: 2}); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{capped.AgentsMoreLine, capped.PinnedMoreLine, capped.HardenReposMoreLine} {
			if !strings.Contains(b.String(), want) {
				t.Errorf("%s report missing %q", format, want)
			}
		}
	}
}

// TestRowsDefault: a zero Options.Rows is DefaultRows.
func TestRowsDefault(t *testing.T) {
	g := graph.SyntheticLarge(2, graph.LargeSpec{Orgs: 6, Repos: 300, Actions: 120, Principals: 400, Agents: DefaultRows + 3, Owners: 6, OwnedOrgs: 3})
	d := build(g, Options{Top: 10, FixBudget: 5})
	if want := max(agentRanked, flaggedAgents(d.Agents)); len(d.Agents) != want || d.AgentsMore != DefaultRows+3-want {
		t.Errorf("default: %d agent rows, %d more; want %d and %d", len(d.Agents), d.AgentsMore, want, DefaultRows+3-want)
	}
	assertAgentSums(t, d, DefaultRows+3)
}

// flaggedAgents counts the outsider-triggerable or dangerous-mode rows.
func flaggedAgents(rows []agentRow) int {
	n := 0
	for _, r := range rows {
		if r.Outsider || r.Dangerous {
			n++
		}
	}
	return n
}

// assertAgentSums: the ranked table, the groups and the name-only count add
// up to every agent workflow.
func assertAgentSums(t *testing.T, d data, total int) {
	t.Helper()
	n := len(d.Agents) + d.AgentNameOnly
	for _, g := range d.AgentGroups {
		n += g.Count
	}
	if n != total || len(d.AgentAll) != total || len(d.Agents)+d.AgentsMore != total {
		t.Errorf("agents: table %d + groups + name-only %d = %d, all %d, more %d; want %d", len(d.Agents), d.AgentNameOnly, n, len(d.AgentAll), d.AgentsMore, total)
	}
}
