package demo

import (
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/peleduri/gop/internal/graph"
)

// The extra-large shape (--size xl) on top of the shared generator. It
// follows one extra-large enterprise run: about 40 orgs and 15,000 repos,
// thousands of workflows, about 250 AI agent workflows, and a Coverage table
// of about 6,500 rows, most of them per-repo gaps on the third of the orgs
// whose owner the token is not. It draws from its own random stream, so the
// smaller sizes keep their bytes.

// Generator rules for the xl additions.
const (
	ruleXLAgent    = "xl-ai-agent"
	ruleXLNotOwner = "xl-not-org-owner"
)

// XLAgents is how many AI agent workflows the xl size adds.
const XLAgents = 250

// xlAgentKind is one kind of AI agent workflow the xl size plants.
type xlAgentKind struct {
	agent, source, confidence, file, detail string
	// danger is the agent_tools value of the dangerous mode of this kind,
	// empty when the kind has none.
	danger string
}

var xlAgentKinds = []xlAgentKind{
	{"claude-code-action", "uses", graph.AgentAction, "claude.yml", "claude-code-action", "dangerously_skip_permissions"},
	{"codex-cli", "run", graph.AgentCLI, "codex.yml", "codex exec", "full_auto"},
	{"gemini-cli", "run", graph.AgentCLI, "gemini.yml", "gemini", "yolo"},
	{"copilot-swe-agent", "uses", graph.AgentAction, "copilot-setup-steps.yml", "copilot", ""},
}

// xlNotOwned reports whether filler org i (0 for acme-org-01) is one the
// token does not own: every third, so 12 of the 36 filler orgs.
func xlNotOwned(i int) bool { return i%3 == 2 }

// xl adds the agent workflows and the not-org-owner coverage gaps.
func (g *gen) xl(seed uint64, orgNames []string, repos map[string][]string) {
	r := rand.New(rand.NewPCG(seed^0x786c, 0x786c2d656e74))
	g.xlAgents(r, orgNames, repos)
	for i, o := range orgNames[4:] {
		if xlNotOwned(i) {
			g.xlNotOwner(r, o, repos[o])
		}
	}
}

// xlAgents plants XLAgents agent workflows on filler repos: mixed kinds,
// about a fifth that anyone on the internet can start, some in dangerous mode.
func (g *gen) xlAgents(r *rand.Rand, orgNames []string, repos map[string][]string) {
	var filler []string
	for _, o := range orgNames {
		for _, id := range repos[o] {
			if strings.Contains(id, "/svc-") {
				filler = append(filler, id)
			}
		}
	}
	r.Shuffle(len(filler), func(i, j int) { filler[i], filler[j] = filler[j], filler[i] })
	exposures := []string{graph.ExposureOutsiders, graph.ExposureOutsiders, graph.ExposureListed, graph.ExposureForkRO, graph.ExposureForkRO,
		graph.ExposureMaintainer, graph.ExposureMaintainer, graph.ExposureMaintainer, graph.ExposureMaintainer, graph.ExposureMaintainer}
	for _, repo := range filler[:min(XLAgents, len(filler))] {
		org, name, _ := strings.Cut(strings.TrimPrefix(repo, "repo:"), "/")
		k := xlAgentKinds[r.IntN(len(xlAgentKinds))]
		exp := exposures[r.IntN(len(exposures))]
		gate, trig := graph.GateWriteAccess, "issues"
		switch exp {
		case graph.ExposureOutsiders:
			gate, trig = []string{graph.GateAnyone, graph.GateNone}[r.IntN(2)], "issue_comment"
		case graph.ExposureListed:
			gate = graph.GateListed
		case graph.ExposureForkRO:
			gate, trig = graph.GateNone, "pull_request"
		}
		perms := []string{"contents:read", "contents:write,pull-requests:write", "contents:write,id-token:write,pull-requests:write", "pull-requests:write"}[r.IntN(4)]
		if exp == graph.ExposureForkRO {
			perms = "contents:read"
		}
		secrets := r.IntN(3)
		if exp == graph.ExposureForkRO {
			secrets = 0
		}
		attrs := map[string]string{
			graph.AttrAgent: k.agent, graph.AttrAgentSource: k.source, graph.AttrAgentConfidence: k.confidence,
			graph.AttrAgentJobs: "agent", graph.AttrAgentGate: gate, graph.AttrAgentExposure: exp,
			graph.AttrAgentPerms: perms, graph.AttrAgentSecrets: fmt.Sprint(secrets), graph.AttrAgentRunner: "hosted",
			"risky_triggers": trig,
		}
		if k.source == "uses" {
			attrs[graph.AttrAgentRefKind] = []string{"sha", "tag", "branch"}[r.IntN(3)]
		}
		if k.danger != "" && r.IntN(4) == 0 {
			attrs[graph.AttrAgentTools] = k.danger
		}
		wf := g.workflow(org, name, k.file, graph.Live, ruleXLAgent)
		wn := g.nodes[wf]
		for a, v := range attrs {
			wn.Attrs[a] = v
		}
		g.nodes[wf] = wn
		if exp == graph.ExposureOutsiders {
			rn := g.nodes[repo]
			rn.Attrs[graph.AttrVisibility] = "public"
			g.nodes[repo] = rn
			g.node("external:anyone", graph.KindExternal, "anyone on the internet", graph.Live, ruleAgent, nil)
			g.edge("external:anyone", graph.CanTrigger, wf, graph.Live, ruleXLAgent, map[string]string{
				"trigger": trig, "exec": "agent", "job": "agent", "detail": k.detail,
				graph.AttrFile: ".github/workflows/" + k.file, graph.AttrLine: "12"})
		}
		if strings.Contains(perms, "contents:write") {
			g.edge(wf, graph.CanPush, repo, graph.Live, ruleXLAgent, map[string]string{graph.AttrVia: graph.ViaTokenWrite, graph.AttrJobs: "agent"})
		}
		if secrets > 0 {
			g.xlTerminal(wf, "secret:"+org+"/"+name, graph.KindSecret)
		}
		if strings.Contains(perms, "id-token:write") {
			g.xlTerminal(wf, "oidc:"+org+"/"+name, graph.KindOIDC)
		}
	}
}

// xlTerminal links wf to a secret or oidc node, declaring the node only when
// the filler did not (so a filler node keeps its source_api).
func (g *gen) xlTerminal(wf, id string, kind graph.NodeKind) {
	if _, ok := g.nodes[id]; !ok {
		g.node(id, kind, afterColon(id), graph.Live, ruleXLAgent, nil)
	}
	g.edge(wf, graph.ExecutesWith, id, graph.Live, ruleXLAgent, nil)
}

// xlNotOwner records an org whose owner the token is not: its IP allow list
// is not visible, and every visible repo lacks its default workflow
// permissions and, for about 45% of them, its Actions access setting.
func (g *gen) xlNotOwner(r *rand.Rand, org string, repoIDs []string) {
	fix := "org owner on " + org
	on := g.nodes["org:"+org]
	on.Attrs[graph.AttrIPAllowList] = "unknown"
	on.AttrEvidence = map[string]graph.Evidence{graph.AttrIPAllowList: graph.NotVisible}
	g.nodes["org:"+org] = on
	reason := "token is not an org owner"
	g.coverage = append(g.coverage,
		graph.Coverage{Scope: "org:" + org, Fact: "ip_allow_list", Reason: reason, NeedsFix: fix},
		graph.Coverage{Scope: "org:" + org, Fact: graph.FactAppInstallations, Reason: reason, NeedsFix: fix},
		graph.Coverage{Scope: "org:" + org, Fact: "can_push:teams", Reason: reason + ": secret teams and their grants are not listed", NeedsFix: fix})
	for _, id := range repoIDs {
		full := afterColon(id)
		need := "admin on " + full + " (or org owner)"
		g.coverage = append(g.coverage, graph.Coverage{Scope: id, Fact: "default_workflow_permissions", Reason: reason, NeedsFix: need})
		if r.IntN(20) < 9 {
			g.coverage = append(g.coverage, graph.Coverage{Scope: id, Fact: "actions_access", Reason: reason, NeedsFix: need})
		}
	}
}
