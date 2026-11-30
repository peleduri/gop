package collect

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/peleduri/gop/internal/graph"
)

// TestAgentModelFixtures reads the model and provider of the synthetic acme
// workflows in testdata/agents/models.
func TestAgentModelFixtures(t *testing.T) {
	cases := []struct {
		file string
		want AgentModel
	}{
		{"claude-cli-key.yml", AgentModel{Providers: []string{graph.ProviderAnthropic}, Models: []string{graph.ModelDefault},
			Signals: []string{"env:ANTHROPIC_API_KEY"}, DirectKey: true}},
		{"model-pinned.yml", AgentModel{Providers: []string{graph.ProviderAnthropic}, Models: []string{"claude-sonnet-4-5"},
			Signals: []string{"flag:--model", "input:anthropic_api_key"}, DirectKey: true}},
		{"bedrock.yml", AgentModel{Providers: []string{graph.ProviderBedrock}, Models: []string{"us.anthropic.claude-sonnet-4-5-20250929-v1:0"},
			Signals: []string{"env:ANTHROPIC_MODEL", "env:CLAUDE_CODE_USE_BEDROCK", "step:aws-actions/configure-aws-credentials"}}},
		{"vertex.yml", AgentModel{Providers: []string{graph.ProviderVertex}, Models: []string{graph.ModelDefault},
			Signals: []string{"input:use_vertex", "step:google-github-actions/auth"}}},
		{"gateway.yml", AgentModel{Providers: []string{graph.ProviderCustom}, Models: []string{graph.ModelDefault},
			Endpoints: []string{"llm-gw.acme.example"}, Signals: []string{"env:OPENAI_API_KEY", "env:OPENAI_BASE_URL"}}},
		{"vars-model.yml", AgentModel{Providers: []string{graph.ProviderAnthropic}, Models: []string{"from:vars.MODEL"},
			Signals: []string{"flag:--model", "input:anthropic_api_key"}, DirectKey: true}},
		{"conflict.yml", AgentModel{Providers: []string{graph.ProviderBedrock, graph.ProviderVertex}, Models: []string{graph.ModelDefault},
			Signals: []string{"env:CLAUDE_CODE_USE_VERTEX", "input:use_bedrock"}, Possible: true}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("testdata", "agents", "models", c.file))
			if err != nil {
				t.Fatal(err)
			}
			f := parseAgents(t, string(b))
			if len(f.Agents) != 1 {
				t.Fatalf("agents = %+v", f.Agents)
			}
			if got := f.Agents[0].Model; !reflect.DeepEqual(got, c.want) {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

// TestAgentModelSignals covers the other signals: CLI flags, inline env,
// provider prefixes, codex -c, ollama, a heuristic step and expression
// flags with and without cloud auth.
func TestAgentModelSignals(t *testing.T) {
	cases := []struct {
		name, src string
		providers []string
		models    []string
		direct    bool
		possible  bool
	}{
		{"gemini -m with a Gemini key", `on: workflow_dispatch
jobs:
  g:
    runs-on: ubuntu-latest
    steps:
      - run: gemini -m gemini-2.5-pro -p "review"
        env: {GEMINI_API_KEY: "${{ secrets.GEMINI_API_KEY }}"}
`, []string{graph.ProviderGoogle}, []string{"gemini-2.5-pro"}, true, false},
		{"aider -m is the message, --model has a provider prefix", `on: workflow_dispatch
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - run: aider --model openrouter/anthropic/claude-sonnet-4 -m "fix it" --yes
        env: {OPENROUTER_API_KEY: "${{ secrets.OPENROUTER_API_KEY }}"}
`, []string{graph.ProviderOpenRouter}, []string{"openrouter/anthropic/claude-sonnet-4"}, true, false},
		{"codex -c model and inline env", `on: workflow_dispatch
jobs:
  c:
    runs-on: ubuntu-latest
    steps:
      - run: OPENAI_API_KEY=$KEY codex exec -c model=o3 "go"
`, []string{graph.ProviderOpenAI}, []string{"o3"}, true, false},
		{"ollama run model", `on: workflow_dispatch
jobs:
  o:
    runs-on: ubuntu-latest
    steps:
      - run: ollama run llama3 "summarize"
`, []string{graph.ProviderUnknown}, []string{"llama3"}, false, false},
		{"shell variable resolved through env", `on: workflow_dispatch
jobs:
  c:
    runs-on: ubuntu-latest
    env:
      M: ${{ inputs.model }}
    steps:
      - run: claude -p "go" --model "$M"
`, []string{graph.ProviderAnthropic}, []string{"from:inputs.model"}, false, false},
		{"flag and env disagree on the model", `on: workflow_dispatch
jobs:
  c:
    runs-on: ubuntu-latest
    env:
      ANTHROPIC_MODEL: claude-opus-4-1
    steps:
      - run: claude -p "go" --model claude-sonnet-4-5
`, []string{graph.ProviderAnthropic}, []string{"claude-opus-4-1", "claude-sonnet-4-5"}, false, true},
		{"expression Bedrock flag without AWS auth is possible", `on: workflow_dispatch
jobs:
  c:
    runs-on: ubuntu-latest
    steps:
      - uses: anthropics/claude-code-action@v1
        with:
          use_bedrock: ${{ vars.USE_BEDROCK }}
          anthropic_api_key: ${{ secrets.ANTHROPIC_API_KEY }}
`, []string{graph.ProviderAnthropic, graph.ProviderBedrock}, []string{graph.ModelDefault}, false, true},
		{"expression Bedrock flag with AWS auth", `on: workflow_dispatch
jobs:
  c:
    runs-on: ubuntu-latest
    steps:
      - uses: aws-actions/configure-aws-credentials@v4
      - uses: anthropics/claude-code-action@v1
        with:
          use_bedrock: ${{ vars.USE_BEDROCK }}
`, []string{graph.ProviderBedrock}, []string{graph.ModelDefault}, false, false},
		{"a key for another provider than the agent's", `on: workflow_dispatch
jobs:
  c:
    runs-on: ubuntu-latest
    steps:
      - run: claude -p "go"
        env: {OPENAI_API_KEY: "${{ secrets.OPENAI_API_KEY }}"}
`, []string{graph.ProviderAnthropic, graph.ProviderOpenAI}, []string{graph.ModelDefault}, false, true},
		{"public base URL is the provider, not a gateway", `on: workflow_dispatch
jobs:
  c:
    runs-on: ubuntu-latest
    steps:
      - run: codex exec "go"
        env:
          OPENAI_BASE_URL: https://api.openai.com/v1
          OPENAI_API_KEY: ${{ secrets.OPENAI_API_KEY }}
`, []string{graph.ProviderOpenAI}, []string{graph.ModelDefault}, true, false},
		{"Azure OpenAI endpoint", `on: workflow_dispatch
jobs:
  c:
    runs-on: ubuntu-latest
    steps:
      - run: llm -m gpt-4o "go"
        env:
          AZURE_OPENAI_ENDPOINT: ${{ vars.AZURE_ENDPOINT }}
          AZURE_OPENAI_API_KEY: ${{ secrets.AZURE_OPENAI_API_KEY }}
`, []string{graph.ProviderAzureOpenAI}, []string{"gpt-4o"}, true, false},
		{"heuristic step: provider from its key, no model", `on: pull_request_target
jobs:
  h:
    runs-on: ubuntu-latest
    steps:
      - run: gh pr diff | python review.py
        env: {OPENAI_API_KEY: "${{ secrets.OPENAI_API_KEY }}"}
`, []string{graph.ProviderOpenAI}, nil, true, false},
		{"settings JSON model", `on: workflow_dispatch
jobs:
  c:
    runs-on: ubuntu-latest
    steps:
      - uses: anthropics/claude-code-action@v1
        with:
          settings: '{"model": "claude-opus-4-1"}'
`, []string{graph.ProviderAnthropic}, []string{"claude-opus-4-1"}, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := parseAgents(t, c.src)
			if len(f.Agents) != 1 {
				t.Fatalf("agents = %+v", f.Agents)
			}
			m := f.Agents[0].Model
			if !reflect.DeepEqual(m.Providers, c.providers) || !reflect.DeepEqual(m.Models, c.models) || m.DirectKey != c.direct || m.Possible != c.possible {
				t.Errorf("got %+v, want providers %v models %v direct %v possible %v", m, c.providers, c.models, c.direct, c.possible)
			}
		})
	}
}

// TestAgentModelAttrs checks the workflow attrs: the union of the jobs,
// evidence inferred.
func TestAgentModelAttrs(t *testing.T) {
	f := parseAgents(t, `on: workflow_dispatch
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - run: claude -p "go"
        env: {ANTHROPIC_API_KEY: "${{ secrets.ANTHROPIC_API_KEY }}"}
  b:
    runs-on: ubuntu-latest
    steps:
      - run: codex exec "go"
        env: {OPENAI_BASE_URL: "https://llm-gw.acme.example:8443/v1"}
`)
	wn := &graph.Node{ID: "workflow:acme-app/api/.github/workflows/agents.yml", Kind: graph.KindWorkflow, Evidence: graph.Live, Attrs: map[string]string{}}
	addAgentFacts(wn, f)
	want := map[string]string{
		graph.AttrAgentModelProvider: "anthropic,custom-endpoint",
		graph.AttrAgentModel:         "default",
		graph.AttrAgentModelEndpoint: "llm-gw.acme.example",
		graph.AttrAgentModelSignals:  "env:ANTHROPIC_API_KEY,env:OPENAI_BASE_URL",
		graph.AttrAgentModelDirect:   "true",
	}
	for k, v := range want {
		if wn.Attrs[k] != v || wn.AttrEvidence[k] != graph.Inferred {
			t.Errorf("%s = %q (%s), want %q inferred", k, wn.Attrs[k], wn.AttrEvidence[k], v)
		}
	}
	if _, ok := wn.Attrs[graph.AttrAgentModelPossible]; ok {
		t.Errorf("possible set: %v", wn.Attrs)
	}
}
