package collect

import (
	"net/url"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/peleduri/gop/internal/graph"
)

// The model and provider each agent step calls (docs/agents-in-ci.md "Model
// and provider"), read from the workflow text gop already has: CLI flags,
// action inputs, env vars at step, job and workflow level, the API key names
// a step holds, and cloud auth steps in the same job. No API call. Every
// reading is inferred; when one step's signals disagree all of them are kept
// and the reading is marked possible.

// AgentModel is what an agent job's steps call, taken together.
type AgentModel struct {
	Providers []string // graph.ModelProviders values, sorted
	Models    []string // model ids, default or from:<context>, sorted; empty when no step says (a script's API call)
	Endpoints []string // base URL override hosts, sorted
	Signals   []string // the signals read, sorted (graph.AttrAgentModelSignals)
	DirectKey bool     // a step calls a public model API with a long-lived key
	Possible  bool     // a step's signals conflict
}

// modelAcc accumulates the model readings of one job's agent steps.
type modelAcc struct {
	providers, models, endpoints, signals map[string]bool
	direct, possible                      bool
}

func (m *modelAcc) add(r modelReading) {
	if m.providers == nil {
		m.providers, m.models, m.endpoints, m.signals = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	}
	for _, p := range r.providers {
		m.providers[p] = true
	}
	for _, x := range r.models {
		m.models[x] = true
	}
	for x := range r.endpoints {
		m.endpoints[x] = true
	}
	for x := range r.signals {
		m.signals[x] = true
	}
	m.direct = m.direct || r.direct
	m.possible = m.possible || r.possible
}

func (m *modelAcc) result() AgentModel {
	return AgentModel{Providers: sortedSet(m.providers), Models: sortedSet(m.models), Endpoints: sortedSet(m.endpoints),
		Signals: sortedSet(m.signals), DirectKey: m.direct, Possible: m.possible}
}

// modelCtx is where an agent step sits: the env it inherits and the cloud
// auth steps of its job.
type modelCtx struct {
	jobEnv, wfEnv *yamlMap
	aws, gcp      bool // the job runs aws-actions/configure-aws-credentials / google-github-actions/auth
}

// cloudAuth reports which cloud auth actions the steps run.
func cloudAuth(w *yamlWalk, steps []*yaml.Node) (aws, gcp bool) {
	for _, sn := range steps {
		step, err := w.mapping(sn, "step")
		if err != nil {
			continue
		}
		u, ok := ParseUses(scalarOf(w, field(step, "uses")))
		if !ok {
			continue
		}
		switch strings.ToLower(u.Owner + "/" + u.Repo) {
		case "aws-actions/configure-aws-credentials":
			aws = true
		case "google-github-actions/auth":
			gcp = true
		}
	}
	return aws, gcp
}

// modelStep is the input of one reading: the agent kind, the step's
// with: and env: mappings, the CLI arguments (a run: command line or the
// args inputs of an action) and the run: script.
type modelStep struct {
	kind string
	with *yamlMap
	env  *yamlMap
	args []string // CLI argument strings
	run  string   // the run: script, for inline NAME=value assignments
	// settings is an agent settings input (JSON): its "model" key is read.
	settings string
	// noModel: the step does not say which model it runs (a script's API
	// call): agent_model is left out rather than called default.
	noModel bool
}

// modelReading is one agent step's reading.
type modelReading struct {
	providers []string
	models    []string
	endpoints map[string]bool
	signals   map[string]bool
	direct    bool
	possible  bool
}

// Env vars and action inputs, normalized (upper case, - as _).
var (
	modelEnvNames   = map[string]bool{"ANTHROPIC_MODEL": true, "CLAUDE_MODEL": true, "OPENAI_MODEL": true, "GEMINI_MODEL": true, "AIDER_MODEL": true}
	modelInputNames = map[string]bool{"MODEL": true, "ANTHROPIC_MODEL": true, "GEMINI_MODEL": true, "OPENAI_MODEL": true}
	baseURLNames    = map[string]bool{"ANTHROPIC_BASE_URL": true, "OPENAI_BASE_URL": true, "OPENAI_API_BASE": true, "GOOGLE_GEMINI_BASE_URL": true, "BASE_URL": true}
	// routeFlags select a cloud provider (env vars and action inputs).
	routeFlags = map[string]string{
		"CLAUDE_CODE_USE_BEDROCK": graph.ProviderBedrock, "USE_BEDROCK": graph.ProviderBedrock,
		"CLAUDE_CODE_USE_VERTEX": graph.ProviderVertex, "USE_VERTEX": graph.ProviderVertex,
		"USE_VERTEX_AI": graph.ProviderVertex, "GOOGLE_GENAI_USE_VERTEXAI": graph.ProviderVertex,
	}
	// keyNames are the long-lived model API keys, by provider (env names,
	// action inputs and secret names).
	keyNames = map[string]string{
		"ANTHROPIC_API_KEY": graph.ProviderAnthropic, "CLAUDE_CODE_OAUTH_TOKEN": graph.ProviderAnthropic,
		"OPENAI_API_KEY": graph.ProviderOpenAI, "GEMINI_API_KEY": graph.ProviderGoogle, "GOOGLE_API_KEY": graph.ProviderGoogle,
		"OPENROUTER_API_KEY": graph.ProviderOpenRouter, "AZURE_OPENAI_API_KEY": graph.ProviderAzureOpenAI,
	}
	// azureNames point at an Azure OpenAI resource.
	azureNames = map[string]bool{"AZURE_OPENAI_ENDPOINT": true}
	// directProviders are the public model APIs a long-lived key calls directly.
	directProviders = map[string]bool{graph.ProviderAnthropic: true, graph.ProviderOpenAI: true, graph.ProviderGoogle: true,
		graph.ProviderOpenRouter: true, graph.ProviderAzureOpenAI: true}
)

// kindProvider is the provider an agent calls when nothing else is set.
func kindProvider(kind string) string {
	switch {
	case strings.HasPrefix(kind, "claude-"):
		return graph.ProviderAnthropic
	case strings.HasPrefix(kind, "codex-"):
		return graph.ProviderOpenAI
	case strings.HasPrefix(kind, "gemini-"):
		return graph.ProviderGoogle
	case strings.HasPrefix(kind, "copilot-"):
		return graph.ProviderGitHubModels
	}
	return ""
}

// shortModelFlag: the agents whose -m flag is the model (aider's -m is
// --message).
var shortModelFlag = map[string]bool{"codex-cli": true, "codex-action": true, "gemini-cli": true, "gemini-cli-action": true,
	"llm-cli": true, "qwen-cli": true, "qwen-code-action": true, "opencode-cli": true}

// providerNames maps a --provider value or a provider/ model prefix.
var providerNames = map[string]string{
	"anthropic": graph.ProviderAnthropic, "claude": graph.ProviderAnthropic,
	"openai": graph.ProviderOpenAI,
	"google": graph.ProviderGoogle, "gemini": graph.ProviderGoogle, "google-ai": graph.ProviderGoogle,
	"bedrock": graph.ProviderBedrock, "aws-bedrock": graph.ProviderBedrock, "amazon-bedrock": graph.ProviderBedrock,
	"vertex": graph.ProviderVertex, "vertexai": graph.ProviderVertex, "vertex-ai": graph.ProviderVertex,
	"vertex_ai": graph.ProviderVertex, "gcp-vertex": graph.ProviderVertex, "google-vertex": graph.ProviderVertex,
	"azure": graph.ProviderAzureOpenAI, "azure-openai": graph.ProviderAzureOpenAI, "azure_openai": graph.ProviderAzureOpenAI,
	"github": graph.ProviderGitHubModels, "github-models": graph.ProviderGitHubModels, "github-copilot": graph.ProviderGitHubModels,
	"openrouter": graph.ProviderOpenRouter,
}

var (
	// bedrockModelRe is a Bedrock model or inference profile id.
	bedrockModelRe = regexp.MustCompile(`^(?:arn:aws[a-z-]*:bedrock:|(?:[a-z]{2,4}\.)?(?:anthropic|amazon|meta|mistral|cohere)\.)`)
	// exprCtxRe is the first context a ${{ }} expression reads.
	exprCtxRe = regexp.MustCompile(`\b((?:vars|inputs|secrets|env|matrix|needs|steps|github\.event\.inputs)(?:\.[A-Za-z0-9_-]+)+)`)
	// shellVarRe is a shell variable reference: $NAME or ${NAME}.
	shellVarRe = regexp.MustCompile(`^\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?$`)
	// argExprRe is a ${{ }} expression in a CLI argument string.
	argExprRe = regexp.MustCompile(`\$\{\{[^}]*\}\}`)
	// settingsModelRe is the model key of an agent settings JSON input.
	settingsModelRe = regexp.MustCompile(`"model"\s*:\s*"([^"]+)"`)
	// inlineAssignRe is a NAME=value assignment in a run: script.
	inlineAssignRe = regexp.MustCompile(`(?:^|[\s;])(?:export\s+)?([A-Z][A-Z0-9_]*)=("[^"]*"|'[^']*'|\S*)`)
)

// normName upper-cases a key and turns - into _.
func normName(s string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), "-", "_"))
}

// readModel reads one agent step.
func readModel(w *yamlWalk, s modelStep, c modelCtx) modelReading {
	r := modelReading{endpoints: map[string]bool{}, signals: map[string]bool{}}
	strong, maybe, keys := map[string]bool{}, map[string]bool{}, map[string]bool{}
	models := map[string]bool{}
	// env is the env a name resolves to: step, then job, then workflow, then
	// an inline assignment in the script.
	inline := map[string]string{}
	for _, m := range inlineAssignRe.FindAllStringSubmatch(s.run, -1) {
		if _, ok := inline[m[1]]; !ok {
			inline[m[1]] = strings.Trim(m[2], `"'`)
		}
	}
	env := func(name string) (string, bool) {
		for _, m := range []*yamlMap{s.env, c.jobEnv, c.wfEnv} {
			if m == nil {
				continue
			}
			if _, v := m.get(name); v != nil {
				return scalarOf(w, v), true
			}
		}
		v, ok := inline[name]
		return v, ok
	}
	// value resolves a model or provider value to a literal, from:<context>
	// or "".
	value := func(v string) string {
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		for depth := 0; depth < 2; depth++ {
			if strings.Contains(v, "${{") {
				if m := exprCtxRe.FindStringSubmatch(v); m != nil {
					return graph.ModelFromPrefix + m[1]
				}
				return graph.ModelFromPrefix + "expression"
			}
			m := shellVarRe.FindStringSubmatch(v)
			if m == nil {
				return v
			}
			ev, ok := env(m[1])
			if !ok {
				return graph.ModelFromPrefix + "env." + m[1]
			}
			v = strings.Trim(strings.TrimSpace(ev), `"'`)
		}
		return ""
	}
	addModel := func(v, signal string) {
		v = value(v)
		if v == "" {
			return
		}
		r.signals[signal] = true
		models[v] = true
		if strings.HasPrefix(v, graph.ModelFromPrefix) {
			return
		}
		if bedrockModelRe.MatchString(strings.ToLower(v)) {
			strong[graph.ProviderBedrock] = true
			return
		}
		if p, _, ok := strings.Cut(v, "/"); ok {
			if prov, ok := providerNames[strings.ToLower(p)]; ok {
				strong[prov] = true
			}
		}
	}
	addProvider := func(v, signal string) {
		v = value(v)
		if v == "" || strings.HasPrefix(v, graph.ModelFromPrefix) {
			if v != "" {
				r.signals[signal] = true
			}
			return
		}
		r.signals[signal] = true
		if p, ok := providerNames[strings.ToLower(v)]; ok {
			strong[p] = true
		} else {
			strong[graph.ProviderUnknown] = true
		}
	}
	addBaseURL := func(v, signal string) {
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if v == "" {
			return
		}
		r.signals[signal] = true
		host := ""
		if lit := value(v); lit != "" && !strings.HasPrefix(lit, graph.ModelFromPrefix) {
			host = urlHost(lit)
		}
		p := hostProvider(host)
		strong[p] = true
		if p == graph.ProviderCustom && host != "" {
			r.endpoints[host] = true
		}
	}
	addRoute := func(v, name, signal string) {
		v = strings.TrimSpace(v)
		p := routeFlags[name]
		switch {
		case strings.Contains(v, "${{") || strings.HasPrefix(v, "$"):
			// A flag an expression sets counts when the job also authenticates
			// to that cloud; otherwise it is a possible reading only.
			r.signals[signal] = true
			if (p == graph.ProviderBedrock && c.aws) || (p == graph.ProviderVertex && c.gcp) {
				strong[p] = true
			} else {
				maybe[p] = true
			}
		case truthy(v):
			r.signals[signal] = true
			strong[p] = true
		}
	}
	addKey := func(name, signal string) {
		if p, ok := keyNames[name]; ok {
			r.signals[signal] = true
			keys[p] = true
		}
	}
	// read reads one env: or with: mapping. input says it is with:.
	read := func(m *yamlMap, input bool) {
		if m == nil {
			return
		}
		for _, k := range m.keys {
			n := normName(k)
			v := scalarOf(w, field(m, k))
			sig := "env:" + n
			if input {
				sig = "input:" + strings.ToLower(k)
			}
			switch {
			case input && modelInputNames[n], !input && modelEnvNames[n]:
				addModel(v, sig)
			case input && n == "PROVIDER":
				addProvider(v, sig)
			case baseURLNames[n] && (input || n != "BASE_URL"):
				addBaseURL(v, sig)
			case routeFlags[n] != "":
				addRoute(v, n, sig)
			case azureNames[n] && v != "":
				r.signals[sig] = true
				strong[graph.ProviderAzureOpenAI] = true
			case keyNames[n] != "" && v != "":
				addKey(n, sig)
			}
			for _, ref := range secretRefRe.FindAllStringSubmatch(v, -1) {
				if sn := normName(ref[1]); sn != n {
					addKey(sn, "secret:"+sn)
				}
			}
		}
	}
	read(s.with, true)
	// The step's env wins over the job's and the workflow's; inline
	// assignments in the script come last.
	seen := map[string]bool{}
	for _, m := range []*yamlMap{s.env, c.jobEnv, c.wfEnv} {
		if m == nil {
			continue
		}
		sub := &yamlMap{key: map[string]*yaml.Node{}, val: map[string]*yaml.Node{}}
		for _, k := range m.keys {
			if seen[k] {
				continue
			}
			seen[k] = true
			sub.keys = append(sub.keys, k)
			sub.key[k], sub.val[k] = m.key[k], m.val[k]
		}
		read(sub, false)
	}
	for _, m := range inlineAssignRe.FindAllStringSubmatch(s.run, -1) {
		if seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		v := strings.Trim(m[2], `"'`)
		n, sig := m[1], "env:"+m[1]
		switch {
		case modelEnvNames[n]:
			addModel(v, sig)
		case baseURLNames[n] && n != "BASE_URL":
			addBaseURL(v, sig)
		case routeFlags[n] != "":
			addRoute(v, n, sig)
		case azureNames[n] && v != "":
			r.signals[sig] = true
			strong[graph.ProviderAzureOpenAI] = true
		case keyNames[n] != "" && v != "":
			addKey(n, sig)
		}
	}
	for _, a := range s.args {
		readModelArgs(s.kind, a, addModel, addProvider)
	}
	if m := settingsModelRe.FindStringSubmatch(s.settings); m != nil {
		addModel(m[1], "input:settings")
	}
	if c.aws && (strong[graph.ProviderBedrock] || maybe[graph.ProviderBedrock]) {
		r.signals["step:aws-actions/configure-aws-credentials"] = true
	}
	if c.gcp && (strong[graph.ProviderVertex] || maybe[graph.ProviderVertex]) {
		r.signals["step:google-github-actions/auth"] = true
	}

	providers := map[string]bool{}
	def := kindProvider(s.kind)
	switch {
	case len(strong) > 0:
		for p := range strong {
			providers[p] = true
		}
		r.possible = len(strong) > 1
	case def != "" && (len(keys) == 0 || keys[def]):
		providers[def] = true
	case def != "":
		// A key for another provider than the agent's own: keep both.
		providers[def] = true
		for p := range keys {
			providers[p] = true
		}
		r.possible = true
	case len(keys) > 0:
		for p := range keys {
			providers[p] = true
		}
		r.possible = len(keys) > 1
	}
	if len(maybe) > 0 {
		if len(providers) == 0 {
			providers[graph.ProviderUnknown] = true
		}
		for p := range maybe {
			providers[p] = true
		}
		r.possible = true
	}
	if len(providers) == 0 {
		providers[graph.ProviderUnknown] = true
	}
	r.providers = sortedSet(providers)
	// Direct: the one provider is a public API and the step holds its key.
	if len(providers) == 1 && !r.possible {
		for p := range providers {
			r.direct = directProviders[p] && keys[p]
		}
	}
	if len(models) > 1 {
		r.possible = true
	}
	switch {
	case len(models) > 0:
		r.models = sortedSet(models)
	case !s.noModel:
		r.models = []string{graph.ModelDefault}
	}
	return r
}

// readModelArgs reads --model, -m, --provider and codex -c model=... from
// one CLI argument string.
func readModelArgs(kind, args string, addModel, addProvider func(v, signal string)) {
	// An expression is one word: --model ${{ vars.MODEL }}.
	args = argExprRe.ReplaceAllStringFunc(args, func(e string) string { return strings.Join(strings.Fields(e), "") })
	f := strings.Fields(args)
	if kind == "ollama-cli" && len(f) >= 2 && strings.EqualFold(f[0], "run") {
		addModel(f[1], "flag:run")
	}
	for i := 0; i < len(f); i++ {
		a := strings.Trim(f[i], `"'`)
		name, val, eq := strings.Cut(a, "=")
		next := func() string {
			if eq {
				return val
			}
			if i+1 < len(f) {
				i++
				return f[i]
			}
			return ""
		}
		switch {
		case name == "--model", name == "-m" && shortModelFlag[kind]:
			addModel(next(), "flag:"+name)
		case name == "--provider":
			addProvider(next(), "flag:--provider")
		case (name == "-c" || name == "--config") && strings.HasPrefix(kind, "codex-"):
			k, v, ok := strings.Cut(strings.Trim(next(), `"'`), "=")
			switch {
			case !ok:
			case k == "model":
				addModel(v, "flag:-c model")
			case k == "model_provider":
				addProvider(v, "flag:-c model_provider")
			}
		}
	}
}

// truthy is a literal flag value that turns a setting on.
func truthy(v string) bool {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(v), `"'`)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// urlHost is the host of a base URL, lower case, without port or
// credentials; "" when it does not parse.
func urlHost(s string) string {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	if strings.ContainsAny(h, "${} ") {
		return ""
	}
	return h
}

// hostProvider maps a base URL host to a provider: the public endpoints of
// the providers, else custom-endpoint (a gateway or proxy, or a host gop
// cannot read).
func hostProvider(h string) string {
	switch {
	case h == "api.anthropic.com":
		return graph.ProviderAnthropic
	case h == "api.openai.com":
		return graph.ProviderOpenAI
	case h == "generativelanguage.googleapis.com":
		return graph.ProviderGoogle
	case h == "openrouter.ai":
		return graph.ProviderOpenRouter
	case h == "models.github.ai" || h == "models.inference.ai.azure.com":
		return graph.ProviderGitHubModels
	case strings.HasSuffix(h, ".openai.azure.com"):
		return graph.ProviderAzureOpenAI
	case strings.HasPrefix(h, "bedrock-runtime.") && strings.HasSuffix(h, ".amazonaws.com"):
		return graph.ProviderBedrock
	case strings.HasSuffix(h, "aiplatform.googleapis.com"):
		return graph.ProviderVertex
	}
	return graph.ProviderCustom
}

// addModelFacts writes the agent_model* attrs of a workflow's agent jobs
// (evidence inferred).
func addModelFacts(wn *graph.Node, f *WorkflowFacts) {
	prov, models, eps, sigs := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	direct, possible := false, false
	for _, a := range f.Agents {
		for _, set := range []struct {
			m  map[string]bool
			xs []string
		}{{prov, a.Model.Providers}, {models, a.Model.Models}, {eps, a.Model.Endpoints}, {sigs, a.Model.Signals}} {
			for _, x := range set.xs {
				set.m[x] = true
			}
		}
		direct = direct || a.Model.DirectKey
		possible = possible || a.Model.Possible
	}
	set := func(k string, m map[string]bool) {
		if len(m) > 0 {
			setAttr(wn, k, strings.Join(sortedSet(m), ","), graph.Inferred)
		}
	}
	set(graph.AttrAgentModelProvider, prov)
	set(graph.AttrAgentModel, models)
	set(graph.AttrAgentModelEndpoint, eps)
	set(graph.AttrAgentModelSignals, sigs)
	if direct {
		setAttr(wn, graph.AttrAgentModelDirect, "true", graph.Inferred)
	}
	if possible {
		setAttr(wn, graph.AttrAgentModelPossible, "true", graph.Inferred)
	}
}
