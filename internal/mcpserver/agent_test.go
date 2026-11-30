package mcpserver

import (
	"slices"
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/demo"
	"github.com/peleduri/gop/internal/graph"
)

// TestTopRisksAgent: top_risks ranks a principal that can start an exposed
// AI agent workflow first and marks it; explain describes the agent.
func TestTopRisksAgent(t *testing.T) {
	g, err := graph.LoadFile("../../testdata/agents/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(g)
	out, err := e.TopRisks(TopRisksInput{N: 3})
	if err != nil {
		t.Fatal(err)
	}
	if out.Risks[0].AgentExposed == 0 {
		t.Fatalf("risks = %+v", out.Risks)
	}
	if !strings.Contains(out.Summary, "AI agent workflow that holds write, secrets or OIDC without push access [agent_exposed]") {
		t.Errorf("summary = %q", out.Summary)
	}

	ex, err := e.Explain(ExplainInput{From: "external:anyone", To: "workflow:acme-app/docs/.github/workflows/claude.yml"})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"claude-code-action (action)", "people without push access can start it on issue_comment",
		"contents:write", "dangerously_skip_permissions", "Fix: Restrict who can start it"} {
		if !strings.Contains(ex.Agent, w) || !strings.Contains(ex.Summary, w) {
			t.Errorf("explain lacks %q: %q", w, ex.Summary)
		}
	}
	lab, err := e.Explain(ExplainInput{From: "workflow:acme-app/docs/.github/workflows/ai-labeler.yml", To: "repo:acme-app/docs"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(lab.Agent, "name only") {
		t.Errorf("labeler agent note = %q", lab.Agent)
	}
}

// TestAgentModels: agent_models answers which agents call a provider, run
// a model or use a direct API key, on the demo graph.
func TestAgentModels(t *testing.T) {
	e := NewEngine(demo.Generate(demo.Options{Seed: 1}))
	all, err := e.AgentModels(AgentModelsInput{})
	if err != nil {
		t.Fatal(err)
	}
	if all.Counts.Agents != 4 || all.Counts.ByProvider[graph.ProviderAnthropic] != 2 || all.Counts.ByProvider[graph.ProviderBedrock] != 1 ||
		all.Counts.ByProvider[graph.ProviderCustom] != 1 || all.Counts.DirectKey != 2 || all.Matched != 4 {
		t.Errorf("counts = %+v matched %d", all.Counts, all.Matched)
	}
	if !strings.Contains(all.Summary, "4 agent workflows by provider: anthropic 2, aws-bedrock 1, custom-endpoint 1") {
		t.Errorf("summary = %q", all.Summary)
	}
	for _, c := range []struct {
		in   AgentModelsInput
		want []string
	}{
		{AgentModelsInput{Provider: graph.ProviderBedrock}, []string{"workflow:acme-app/web/.github/workflows/ai-review.yml"}},
		{AgentModelsInput{Model: "FROM:vars.CLAUDE_MODEL"}, []string{"workflow:acme-app/api/.github/workflows/claude-fix.yml"}},
		{AgentModelsInput{DirectKey: true}, []string{"workflow:acme-app/api/.github/workflows/claude-fix.yml", "workflow:acme-app/docs/.github/workflows/claude.yml"}},
		{AgentModelsInput{Provider: graph.ProviderOpenAI}, nil},
	} {
		out, err := e.AgentModels(c.in)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range out.Agents {
			got = append(got, a.Workflow)
		}
		if !slices.Equal(got, c.want) || out.Matched != len(c.want) {
			t.Errorf("%+v: got %v (%q), want %v", c.in, got, out.Summary, c.want)
		}
	}
	gw, _ := e.AgentModels(AgentModelsInput{Provider: graph.ProviderCustom})
	if len(gw.Agents) != 1 || !slices.Equal(gw.Agents[0].Endpoints, []string{"llm-gw.acme.example"}) {
		t.Errorf("custom-endpoint = %+v", gw.Agents)
	}
	if _, err := e.AgentModels(AgentModelsInput{Provider: "acme-llm"}); err == nil || !strings.Contains(err.Error(), "aws-bedrock") {
		t.Errorf("unknown provider error = %v", err)
	}
	if n, _ := e.ix.Node("workflow:acme-app/web/.github/workflows/ai-review.yml"); !strings.Contains(AgentNote(n), "calls aws-bedrock, model us.anthropic.") {
		t.Errorf("note = %q", AgentNote(n))
	}
}
