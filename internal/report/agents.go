package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/peleduri/gop/internal/graph"
)

// agentRow is one workflow in the "AI agents in CI" section: who can start
// its agent, what the agent holds and reaches, the untrusted text it reads
// and the fixes (see docs/agents-in-ci.md).
type agentRow struct {
	Workflow   string // repo/path
	Kind       string // agent kinds, comma separated
	Confidence string // action | cli | name_only
	NameOnly   bool
	// Exposure is the label of who can start it; Tone crit | high | med | ok.
	Exposure, Tone string
	// Who names the principals that can start it without push access,
	// from its CAN_TRIGGER edges; Possible when none of them is verified.
	Who      string
	Possible bool
	Triggers string
	Holds    string // write scopes and secrets of the agent job, or "read-only token"
	Reach    string // confirmed terminal reach of the workflow
	Prompt   string // untrusted contexts interpolated into the agent steps
	Reads    string // event text the agent reads on its own (comments, issues, pull requests)
	Tools    string // approval or sandbox settings turned off
	// Model is the provider and model the agent calls
	// (graph.AgentModelLine), ModelPossible set when its signals conflict.
	Model         string
	ModelPossible bool
	// Memory is the cross-run agent memory line (graph.AgentMemoryNote),
	// MemoryPossible set when the match is not verified.
	Memory         string
	MemoryPossible bool
	Fixes          []string
	// Exposed: AgentExposed, the rank factor's workflow side.
	Exposed bool
	// Outsider: people without push access can start it (exposure
	// outsiders). Stage is the deepest funnel stage it reaches (funnel.go).
	Outsider bool
	Stage    int
	// Dangerous: the agent runs with its approval or sandbox removed
	// (Tools is set). Detail: the row gets a full detail block, not only
	// its line in the ranked table.
	Dangerous, Detail bool

	id    string // workflow node ID
	tier  int    // rank tier, lower first (agentTier)
	holds int    // holdsRank of what the agent job holds
}

// agentGroup is one row of the grouped table under the ranked agents: the
// agent workflows of one agent kind that the same people can start.
type agentGroup struct {
	Kind, Exposure, Tone string
	Count                int
	// Worst is what the group's most privileged agent job holds.
	Worst string
}

// readsByTrigger is the event text an agent reads by itself on each trigger.
var readsByTrigger = map[string]string{
	"issue_comment": "comment", "issues": "issue", "pull_request_target": "pull request",
	"pull_request_review": "review", "pull_request_review_comment": "review comment",
	"discussion": "discussion", "discussion_comment": "discussion comment", "workflow_run": "upstream run",
}

// agentRows builds the AI agents section, exposed agents first, and keeps
// the first limit rows (negative: all); more is how many it left out. The
// summary line counts every agent workflow. Reach is walked only for the
// rows kept.
// stages[k] counts the workflows that reach funnel stage k or deeper.
func agentRows(ix *graph.Index, limit int) (rows []agentRow, line string, more int, stages [funnelStages + 1]int) {
	rows, line, stages = allAgentRows(ix)
	if keep := rowsCap(len(rows), limit); keep < len(rows) {
		more = len(rows) - keep
		rows = rows[:keep]
	}
	addReach(ix, rows)
	return rows, line, more, stages
}

// addReach walks the confirmed reach of each row that is not a name-only
// match.
func addReach(ix *graph.Index, rows []agentRow) {
	for i := range rows {
		if !rows[i].NameOnly {
			rows[i].Reach = reachPhrase(ix.Reach(rows[i].id, graph.Options{}).Confirmed)
		}
	}
}

// allAgentRows is every agent workflow, ranked (agentTier, then what the
// agent job holds, then name), without reach.
func allAgentRows(ix *graph.Index) (rows []agentRow, line string, stages [funnelStages + 1]int) {
	ids := ix.AgentWorkflows()
	if len(ids) == 0 {
		return nil, "", stages
	}
	exposedN, outsiders := 0, 0
	for _, id := range ids {
		n, _ := ix.Node(id)
		r := agentRow{Workflow: strings.TrimPrefix(id, "workflow:"), Kind: n.Attrs[graph.AttrAgent],
			Confidence: n.Attrs[graph.AttrAgentConfidence], NameOnly: !graph.AgentConfirmed(n), Exposed: graph.AgentExposed(n), id: id}
		if r.NameOnly {
			r.Kind = "unknown"
			r.Exposure, r.Tone = "name only: not counted as an agent", "unk"
			rows = append(rows, r)
			continue
		}
		var conf, poss []string
		for _, e := range ix.In(id) {
			if e.Kind != graph.CanTrigger {
				continue
			}
			if graph.Verified(e.Evidence) {
				conf = append(conf, e.From)
			} else {
				poss = append(poss, e.From)
			}
		}
		sort.Strings(conf)
		sort.Strings(poss)
		triggers := strings.Split(n.Attrs["risky_triggers"], ",")
		r.Triggers = strings.Join(triggers, ", ")
		switch n.Attrs[graph.AttrAgentExposure] {
		case graph.ExposureOutsiders:
			outsiders++
			r.Outsider = true
			r.Exposure, r.Tone = "outsiders: people without push access", "crit"
			switch {
			case len(conf) > 0:
				r.Who = whoList(conf)
			case len(poss) > 0:
				r.Who, r.Possible = whoList(poss), true
			default:
				r.Who = "nobody gop can name (see coverage)"
			}
			if n.Attrs[graph.AttrAgentGate] == graph.GateUnknown {
				r.Possible = true
			}
		case graph.ExposureListed:
			r.Exposure, r.Tone = "named users without write access", "high"
		case graph.ExposureForkRO:
			r.Exposure, r.Tone = "anyone, from a fork's pull_request (read-only token, no secrets)", "med"
			r.Triggers = "pull_request"
		default:
			r.Exposure, r.Tone = "maintainers: write access only", "ok"
			r.Triggers = ""
		}
		if !r.Exposed && r.Tone == "crit" {
			r.Tone = "high" // outsiders, but nothing to write or leak
		}
		if imp := graph.AgentImpact(n); len(imp) > 0 {
			r.Holds = strings.Join(imp, ", ")
			if n.Attrs[graph.AttrAgentExposure] == graph.ExposureForkRO {
				r.Holds += " (not given to a fork's pull_request run)"
			}
		} else {
			r.Holds = "read-only token, no secrets"
		}
		if r.Exposed {
			exposedN++
		}
		r.Prompt = strings.ReplaceAll(n.Attrs[graph.AttrAgentPrompt], ",", ", ")
		if r.Tone == "crit" || r.Tone == "high" {
			var reads []string
			for _, t := range triggers {
				if v := readsByTrigger[t]; v != "" {
					reads = append(reads, v)
				}
			}
			if len(reads) > 0 {
				r.Reads = "the triggering " + strings.Join(reads, ", ") + " text"
			}
		}
		r.Tools = strings.Join(graph.AgentUnrestricted(n), ", ")
		r.Model, r.ModelPossible = strings.TrimPrefix(graph.AgentModelLine(n), "possible: "), graph.AgentModelPossible(n)
		r.Dangerous = r.Tools != ""
		r.holds = holdsRank(graph.AgentImpact(n))
		r.Fixes = graph.AgentFixes(n)
		if graph.AgentMemoryPoisoned(n) {
			r.Memory, r.MemoryPossible = graph.AgentMemoryNote(n), !graph.AgentMemoryConfirmed(n)
			r.Fixes = append(r.Fixes, graph.AgentMemoryFixes(n)...)
		}
		rows = append(rows, r)
	}
	for i := range rows {
		rows[i].Stage = agentStage(rows[i])
		for k := stageLooks; k <= rows[i].Stage; k++ {
			stages[k]++
		}
	}
	for i := range rows {
		rows[i].tier = agentTier(rows[i])
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if a.holds != b.holds {
			return a.holds > b.holds
		}
		return a.Workflow < b.Workflow
	})
	verb := "run"
	if len(ids) == 1 {
		verb = "runs"
	}
	line = fmt.Sprintf("%s %s an AI coding agent; %d can be started by people without push access, %d of them while the agent holds write, secrets or OIDC.",
		plural(len(ids), "workflow", "workflows"), verb, outsiders, exposedN)
	return rows, line, stages
}

// Rank tiers of the agents section, most urgent first.
const (
	tierOutsiderDangerous = iota // confirmed outsiders can start it, and it runs with approvals off
	tierOutsider                 // confirmed outsiders can start it
	tierFlagged                  // possibly outsiders, or approvals off
	tierListed                   // named users without write access
	tierFork                     // a fork's read-only pull_request
	tierMaintainers              // write access only
	tierNameOnly                 // a name-only match, never ranked
)

// agentTier ranks confirmed outsider-triggerable and dangerous-mode agents
// first. Every outsider-triggerable or dangerous-mode agent is in a tier up
// to tierFlagged.
func agentTier(r agentRow) int {
	out := r.Outsider && !r.Possible
	switch {
	case r.NameOnly:
		return tierNameOnly
	case out && r.Dangerous:
		return tierOutsiderDangerous
	case out:
		return tierOutsider
	case r.Outsider || r.Dangerous:
		return tierFlagged
	case r.Tone == "high":
		return tierListed
	case r.Tone == "med":
		return tierFork
	}
	return tierMaintainers
}

// holdsRank orders what an agent job holds: OIDC above secrets above a
// write token above nothing.
func holdsRank(imp []string) int {
	best := 0
	for _, x := range imp {
		switch x {
		case "id-token:write":
			best = max(best, 3)
		case "secrets":
			best = max(best, 2)
		default:
			best = max(best, 1)
		}
	}
	return best
}

// agentRanked is how many agents the ranked table lists by default, before
// it grows to hold every outsider-triggerable or dangerous-mode agent.
const agentRanked = 20

// agentSection fills the AI agents in CI section: a ranked table that holds
// every outsider-triggerable and dangerous-mode agent and at least
// agentRanked rows (rows: Options.Rows, negative lists every agent), full
// detail for the first top of them, the rest grouped by agent kind and who
// can start it, and name-only matches as one count.
func (d *data) agentSection(ix *graph.Index, rows int, top int) (stages [funnelStages + 1]int) {
	all, line, stages := allAgentRows(ix)
	if len(all) == 0 {
		return stages
	}
	d.AgentLine, d.AgentAll = line, all
	d.AgentModelLine = agentModelLine(ix.AgentModelCounts())
	want := agentRanked
	switch {
	case rows < 0:
		want = len(all)
	case rows > 0 && rows < want:
		want = rows
	}
	n := 0
	for n < len(all) && !all[n].NameOnly && (n < want || all[n].tier <= tierFlagged) {
		n++
	}
	ranked := make([]agentRow, n)
	copy(ranked, all[:n])
	addReach(ix, ranked)
	for i := range ranked {
		ranked[i].Detail = i < top
	}
	d.Agents = ranked
	type gkey struct{ kind, exposure string }
	by := map[gkey]*agentGroup{}
	var order []gkey
	worst := map[gkey]int{}
	for _, r := range all[n:] {
		if r.NameOnly {
			d.AgentNameOnly++
			continue
		}
		k := gkey{r.Kind, r.Exposure}
		g := by[k]
		if g == nil {
			g = &agentGroup{Kind: r.Kind, Exposure: r.Exposure, Tone: r.Tone, Worst: r.Holds}
			by[k] = g
			order = append(order, k)
			worst[k] = r.holds
		}
		g.Count++
		if r.holds > worst[k] {
			g.Worst, worst[k] = r.Holds, r.holds
		}
		if toneRank(r.Tone) < toneRank(g.Tone) {
			g.Tone = r.Tone
		}
	}
	for _, k := range order {
		d.AgentGroups = append(d.AgentGroups, *by[k])
	}
	sort.SliceStable(d.AgentGroups, func(i, j int) bool {
		a, b := d.AgentGroups[i], d.AgentGroups[j]
		if toneRank(a.Tone) != toneRank(b.Tone) {
			return toneRank(a.Tone) < toneRank(b.Tone)
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Exposure < b.Exposure
	})
	d.AgentsMore = len(all) - n
	return stages
}

// agentModelLine counts the agent workflows by provider and by model, from
// the workflow text (inferred).
func agentModelLine(c graph.AgentModelCounts) string {
	if c.Agents == 0 {
		return ""
	}
	out := "Model providers (inferred from the workflow text): " + graph.CountLine(c.ByProvider, 0)
	if len(c.ByModel) > 0 {
		out += ". Models: " + graph.CountLine(c.ByModel, 8)
	}
	out += "."
	if c.DirectKey > 0 {
		out += " " + plural(c.DirectKey, "workflow calls", "workflows call") + " a public model API with a long-lived API key."
	}
	if c.Possible > 0 {
		out += " " + plural(c.Possible, "workflow has", "workflows have") + " conflicting signals (possible: every reading listed)."
	}
	return out
}

// toneRank orders tones, most severe first.
func toneRank(t string) int {
	switch t {
	case "crit":
		return 0
	case "high":
		return 1
	case "med":
		return 2
	case "ok":
		return 3
	}
	return 4
}

// whoList names up to three principals, then a count.
func whoList(ps []string) string {
	names := make([]string, 0, 3)
	for i, p := range ps {
		if i == 3 {
			return strings.Join(names, ", ") + fmt.Sprintf(" and %d more", len(ps)-3)
		}
		if p == "external:anyone" {
			p = "anyone on the internet"
		}
		names = append(names, p)
	}
	return strings.Join(names, ", ")
}

// reachPhrase lists confirmed terminal reach: cloud roles, OIDC, secrets,
// runners and repos.
func reachPhrase(r graph.Reached) string {
	var parts []string
	for _, x := range []struct {
		n         int
		one, many string
	}{{len(r.CloudTargets), "cloud role", "cloud roles"}, {len(r.OIDC), "OIDC trust", "OIDC trusts"},
		{len(r.Secrets), "secret scope", "secret scopes"}, {len(r.Runners), "self-hosted runner pool", "self-hosted runner pools"},
		{len(r.Repos), "repo", "repos"}} {
		if x.n > 0 {
			parts = append(parts, plural(x.n, x.one, x.many))
		}
	}
	if len(parts) == 0 {
		return "nothing beyond the workflow"
	}
	return strings.Join(parts, ", ")
}
