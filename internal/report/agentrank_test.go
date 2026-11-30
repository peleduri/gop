package report

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
)

// manyAgentsGraph has 250 agent workflows across kinds and exposures: 10
// people without push access can start (confirmed: external:anyone), 5 run
// in dangerous mode with write access only, 5 are name-only matches and the
// rest are maintainer, listed-user and fork read-only agents.
func manyAgentsGraph() *graph.Graph {
	g := &graph.Graph{Schema: graph.SchemaVersion, Enterprise: "acme"}
	g.Nodes = append(g.Nodes, graph.Node{ID: "org:acme", Kind: graph.KindOrg, Name: "acme", Evidence: graph.Live},
		graph.Node{ID: "external:anyone", Kind: graph.KindExternal, Name: "anyone", Evidence: graph.Live})
	kinds := []string{"claude-code-action", "codex-cli", "gemini-cli", "copilot-swe-agent"}
	for i := range 250 {
		repo := fmt.Sprintf("acme/r%03d", i)
		wf := "workflow:" + repo + "/.github/workflows/agent.yml"
		g.Nodes = append(g.Nodes, graph.Node{ID: "repo:" + repo, Kind: graph.KindRepo, Name: repo, Evidence: graph.Live})
		a := map[string]string{graph.AttrAgent: kinds[i%len(kinds)], graph.AttrAgentConfidence: graph.AgentAction,
			graph.AttrAgentGate: graph.GateWriteAccess, graph.AttrAgentExposure: graph.ExposureMaintainer,
			graph.AttrAgentPerms: "contents:read", graph.AttrAgentSecrets: "0", "risky_triggers": "push"}
		switch {
		case i < 10:
			a[graph.AttrAgentExposure], a[graph.AttrAgentGate], a["risky_triggers"] = graph.ExposureOutsiders, graph.GateAnyone, "issue_comment"
			a[graph.AttrAgentPerms] = "contents:write"
			g.Edges = append(g.Edges, graph.Edge{From: "external:anyone", To: wf, Kind: graph.CanTrigger, Evidence: graph.Live,
				SourceAPI: "workflow file", Attrs: map[string]string{"trigger": "issue_comment", "exec": "agent"}})
		case i < 15:
			a[graph.AttrAgentTools] = "dangerously_skip_permissions"
		case i < 20:
			a[graph.AttrAgentConfidence] = graph.AgentNameOnly
		case i < 60:
			a[graph.AttrAgentExposure], a[graph.AttrAgentGate], a["risky_triggers"] = graph.ExposureListed, graph.GateListed, "issues"
		case i < 100:
			a[graph.AttrAgentExposure], a[graph.AttrAgentGate], a["risky_triggers"] = graph.ExposureForkRO, graph.GateNone, "pull_request"
			a[graph.AttrAgentSecrets] = "1"
		case i%3 == 0:
			a[graph.AttrAgentPerms] = "contents:write,id-token:write"
		}
		g.Nodes = append(g.Nodes, graph.Node{ID: wf, Kind: graph.KindWorkflow, Name: "agent.yml", Attrs: a, Evidence: graph.Live})
		g.Edges = append(g.Edges, graph.Edge{From: wf, To: "repo:" + repo, Kind: graph.DefinedIn, Evidence: graph.Live, SourceAPI: "contents"})
	}
	return g
}

// TestAgentsSectionRanksAndGroups: with 250 agent workflows the Markdown
// section stays short, every outsider-triggerable and dangerous-mode agent
// is in the ranked table (outsiders first), and the table, the groups and
// the name-only count add up to every agent workflow.
func TestAgentsSectionRanksAndGroups(t *testing.T) {
	g := manyAgentsGraph()
	d := build(g, Options{Top: 10, FixBudget: 5})
	assertAgentSums(t, d, 250)
	if d.AgentNameOnly != 5 {
		t.Errorf("name-only = %d, want 5", d.AgentNameOnly)
	}
	if len(d.Agents) != agentRanked {
		t.Errorf("ranked table has %d rows, want %d", len(d.Agents), agentRanked)
	}
	for i, r := range d.Agents[:10] {
		if !r.Outsider || r.Possible {
			t.Errorf("ranked row %d = %s, want a confirmed outsider-triggerable agent", i, r.Workflow)
		}
	}
	for i, r := range d.Agents[10:15] {
		if !r.Dangerous {
			t.Errorf("ranked row %d = %s, want a dangerous-mode agent", i+10, r.Workflow)
		}
	}
	details := 0
	for _, r := range d.Agents {
		if r.Detail {
			details++
		}
	}
	if details != 10 {
		t.Errorf("%d detail blocks, want --top 10", details)
	}
	// Groups: most severe tone first, and each says the most its agents hold.
	for i := 1; i < len(d.AgentGroups); i++ {
		if toneRank(d.AgentGroups[i-1].Tone) > toneRank(d.AgentGroups[i].Tone) {
			t.Errorf("group %d (%s) ranks after a less severe group", i, d.AgentGroups[i].Tone)
		}
	}
	maint := false
	for _, gr := range d.AgentGroups {
		if gr.Exposure == "maintainers: write access only" && gr.Worst == "contents:write, id-token:write" {
			maint = true
		}
	}
	if !maint {
		t.Errorf("no maintainer group names id-token:write as the most it holds: %+v", d.AgentGroups)
	}

	var md bytes.Buffer
	if err := Render(&md, g, Options{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	out := md.String()
	i := strings.Index(out, "## AI agents in CI")
	if i < 0 {
		t.Fatal("no agents section")
	}
	sec := out[i:]
	if j := strings.Index(sec[3:], "\n## "); j >= 0 {
		sec = sec[:j+3]
	}
	if n := strings.Count(sec, "\n"); n > 150 {
		t.Errorf("agents section is %d lines, want at most 150", n)
	}
	if !strings.Contains(sec, "5 workflows look like an agent only by name") {
		t.Error("name-only count line missing")
	}
	var html bytes.Buffer
	if err := Render(&html, g, Options{Format: "html"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html.String(), `<details class="card agall" id="agents-all"><summary>Every agent workflow (250)</summary>`) {
		t.Error("HTML lacks the folded full list of 250 agent workflows")
	}
}
