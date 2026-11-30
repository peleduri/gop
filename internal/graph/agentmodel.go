package graph

import (
	"sort"
	"strconv"
	"strings"
)

// AgentProviders lists the model providers a workflow's agents call
// (agent_model_provider), sorted; empty when the graph predates them.
func AgentProviders(n Node) []string { return splitAttr(n.Attrs[AttrAgentModelProvider]) }

// AgentModels lists the models a workflow's agents run (agent_model): ids,
// default or from:<context>, sorted.
func AgentModels(n Node) []string { return splitAttr(n.Attrs[AttrAgentModel]) }

// AgentModelEndpoints lists the base URL override hosts (agent_model_endpoint).
func AgentModelEndpoints(n Node) []string { return splitAttr(n.Attrs[AttrAgentModelEndpoint]) }

// AgentDirectKey reports whether an agent step calls a public model API
// with a long-lived API key (agent_model_direct_key).
func AgentDirectKey(n Node) bool { return n.Attrs[AttrAgentModelDirect] == "true" }

// AgentModelPossible reports whether an agent step's model or provider
// signals conflict (agent_model_possible): every reading is listed.
func AgentModelPossible(n Node) bool { return n.Attrs[AttrAgentModelPossible] == "true" }

// AgentModelLine says what a workflow's agents call, for a card or a
// table cell: "anthropic, model default, direct API key",
// "custom-endpoint llm-gw.acme.example, model default", "possible:
// aws-bedrock or gcp-vertex, model default". Empty when there is no reading.
func AgentModelLine(n Node) string {
	provs := AgentProviders(n)
	if len(provs) == 0 {
		return ""
	}
	sep := ", "
	out := ""
	if AgentModelPossible(n) {
		out, sep = "possible: ", " or "
	}
	for i, p := range provs {
		if i > 0 {
			out += sep
		}
		out += p
		if p == ProviderCustom {
			if eps := AgentModelEndpoints(n); len(eps) > 0 {
				out += " " + strings.Join(eps, ", ")
			}
		}
	}
	if m := AgentModels(n); len(m) > 0 {
		out += "; model " + strings.Join(m, sep)
	}
	if AgentDirectKey(n) {
		out += "; direct API key"
	}
	return out
}

// AgentModelCounts counts the confirmed agent workflows by the providers
// and models they call. A workflow counts once under each of its providers
// and models.
type AgentModelCounts struct {
	// Agents is the number of confirmed agent workflows with a reading.
	Agents     int            `json:"agents"`
	ByProvider map[string]int `json:"by_provider"`
	ByModel    map[string]int `json:"by_model"`
	// DirectKey counts the workflows that call a public model API with a
	// long-lived key; Possible those whose signals conflict.
	DirectKey int `json:"direct_key"`
	Possible  int `json:"possible"`
}

// AgentModelCounts counts the confirmed agent workflows by provider and model.
func (ix *Index) AgentModelCounts() AgentModelCounts {
	c := AgentModelCounts{ByProvider: map[string]int{}, ByModel: map[string]int{}}
	for _, id := range ix.AgentWorkflows() {
		n, ok := ix.Node(id)
		if !ok || !AgentConfirmed(n) || len(AgentProviders(n)) == 0 {
			continue
		}
		c.Agents++
		for _, p := range AgentProviders(n) {
			c.ByProvider[p]++
		}
		for _, m := range AgentModels(n) {
			c.ByModel[m]++
		}
		if AgentDirectKey(n) {
			c.DirectKey++
		}
		if AgentModelPossible(n) {
			c.Possible++
		}
	}
	return c
}

// CountLine lists counts as "a 3, b 1", largest first, then by name; at
// most max entries, then "and N more".
func CountLine(m map[string]int, max int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})
	var parts []string
	for i, k := range keys {
		if max > 0 && i == max {
			parts = append(parts, "and "+strconv.Itoa(len(keys)-max)+" more")
			break
		}
		parts = append(parts, k+" "+strconv.Itoa(m[k]))
	}
	return strings.Join(parts, ", ")
}

// AgentModelMatch reports whether a workflow's agents call provider (when
// set), run model (when set, matched case-insensitively) and, when direct is
// set, call a public API with a long-lived key.
func AgentModelMatch(n Node, provider, model string, direct bool) bool {
	if !AgentConfirmed(n) {
		return false
	}
	if provider != "" && !hasAttrValue(n.Attrs[AttrAgentModelProvider], provider) {
		return false
	}
	if model != "" {
		found := false
		for _, m := range AgentModels(n) {
			if strings.EqualFold(m, model) {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return !direct || AgentDirectKey(n)
}
