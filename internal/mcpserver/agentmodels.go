package mcpserver

import (
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/peleduri/gop/internal/graph"
)

// AgentModelCounts is graph.AgentModelCounts, in the summary resource.
type AgentModelCounts = graph.AgentModelCounts

// AgentModelsInput filters the AI agent workflows by what they call.
type AgentModelsInput struct {
	Provider  string `json:"provider,omitempty" jsonschema:"only agents that call this provider: anthropic, openai, google, aws-bedrock, gcp-vertex, azure-openai, github-models, openrouter, custom-endpoint or unknown"`
	Model     string `json:"model,omitempty" jsonschema:"only agents that run this model: a model id, default (the tool's built-in default) or from:<context> (e.g. from:vars.MODEL); case-insensitive"`
	DirectKey bool   `json:"direct_key,omitempty" jsonschema:"only agents that call a public model API with a long-lived API key and no base URL override"`
	Limit     int    `json:"limit,omitempty" jsonschema:"maximum agents listed (default 50, at most 500); counts cover every match"`
}

// AgentModelRow is one agent workflow and what it calls.
type AgentModelRow struct {
	Workflow  string   `json:"workflow" jsonschema:"workflow node ID"`
	Agent     string   `json:"agent" jsonschema:"agent kinds"`
	Providers []string `json:"providers"`
	Models    []string `json:"models,omitempty"`
	Endpoints []string `json:"endpoints,omitempty" jsonschema:"hosts of base URL overrides (custom-endpoint)"`
	Signals   []string `json:"signals,omitempty" jsonschema:"what the reading comes from: env:<NAME>, input:<name>, flag:<flag>, secret:<NAME>, step:<action>"`
	DirectKey bool     `json:"direct_key,omitempty"`
	Possible  bool     `json:"possible,omitempty" jsonschema:"the step's signals conflict: every reading is listed, none is picked"`
	Exposure  string   `json:"exposure,omitempty" jsonschema:"who can start the agent job (agent_exposure)"`
}

// AgentModelsOutput lists the matching agents and counts every agent.
type AgentModelsOutput struct {
	Summary string                 `json:"summary"`
	Counts  graph.AgentModelCounts `json:"counts" jsonschema:"every confirmed agent workflow by provider and model, before the filter"`
	Matched int                    `json:"matched"`
	Agents  []AgentModelRow        `json:"agents"`
	Note    string                 `json:"note"`
}

const agentModelsNote = "Provider and model are inferred from the workflow text (CLI flags, action inputs, env vars, API key names, " +
	"cloud auth steps); gop makes no API call for them. default means nothing in the workflow sets the model; " +
	"from:<context> means an expression gop does not resolve sets it."

// AgentModels lists the agent workflows by the provider and model they call.
func (e *Engine) AgentModels(in AgentModelsInput) (res AgentModelsOutput, _ error) {
	defer e.mark(&res.Summary)
	if in.Provider != "" && !slices.Contains(graph.ModelProviders, in.Provider) {
		return res, fmt.Errorf("unknown provider %q: use one of %s", in.Provider, strings.Join(graph.ModelProviders, ", "))
	}
	limit := in.Limit
	switch {
	case limit <= 0:
		limit = 50
	case limit > 500:
		limit = 500
	}
	out := AgentModelsOutput{Counts: e.ix.AgentModelCounts(), Agents: []AgentModelRow{}, Note: agentModelsNote}
	for _, id := range e.ix.AgentWorkflows() {
		n, ok := e.ix.Node(id)
		if !ok || len(graph.AgentProviders(n)) == 0 || !graph.AgentModelMatch(n, in.Provider, in.Model, in.DirectKey) {
			continue
		}
		out.Matched++
		if len(out.Agents) >= limit {
			continue
		}
		a := n.Attrs
		out.Agents = append(out.Agents, AgentModelRow{Workflow: id, Agent: a[graph.AttrAgent], Providers: graph.AgentProviders(n),
			Models: graph.AgentModels(n), Endpoints: graph.AgentModelEndpoints(n), Signals: strings.Split(a[graph.AttrAgentModelSignals], ","),
			DirectKey: graph.AgentDirectKey(n), Possible: graph.AgentModelPossible(n), Exposure: a[graph.AttrAgentExposure]})
		if a[graph.AttrAgentModelSignals] == "" {
			out.Agents[len(out.Agents)-1].Signals = nil
		}
	}
	var what []string
	if in.Provider != "" {
		what = append(what, "call "+in.Provider)
	}
	if in.Model != "" {
		what = append(what, "run "+in.Model)
	}
	if in.DirectKey {
		what = append(what, "use a direct API key")
	}
	switch {
	case out.Counts.Agents == 0:
		out.Summary = "no AI agent workflow has a model reading (no agent, or the graph predates agent_model_provider)"
	case len(what) == 0:
		out.Summary = fmt.Sprintf("%s by provider: %s", plural(out.Counts.Agents, "agent workflow", "agent workflows"),
			graph.CountLine(out.Counts.ByProvider, 0))
	default:
		out.Summary = fmt.Sprintf("%s of %d %s", plural(out.Matched, "agent workflow", "agent workflows"), out.Counts.Agents,
			strings.Join(what, " and "))
	}
	if out.Matched > len(out.Agents) {
		out.Summary += fmt.Sprintf(" (first %d listed)", len(out.Agents))
	}
	return out, nil
}

func addAgentModelsTool(s *mcp.Server, e *Engine) {
	addTool(s, "agent_models",
		"List the AI agent workflows by the model provider and model they call: which agents call provider X, "+
			"which run model Y, which use a direct API key (a public API with a long-lived key, no gateway). "+
			"Filter by provider, model and direct_key; counts cover every agent.",
		e.AgentModels, func(o AgentModelsOutput) string { return o.Summary })
}
