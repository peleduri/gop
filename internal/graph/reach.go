package graph

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// The control graph is directed controller -> controlled. It is derived from the
// evidence graph by these rules (attacker holds the left side, gains the right):
//
//	principal -CAN_PUSH->     repo       push access controls the repo
//	identity  -MEMBER_OF->    members:X  an identity gets what all members of X get
//	repo      -DEFINED_IN->   workflow   (reversed) code pushed to a repo changes its workflows
//	workflow  -DEFINED_IN->   repo       a controlled workflow runs in that repo's CI. The repo
//	                                     is counted as reached ("CI reach") but NOT expanded:
//	                                     running CI is not the same as being able to push.
//	workflow  -CAN_PUSH->     repo       ...unless the workflow's GITHUB_TOKEN has contents: write
//	                                     (via=token_write): then the workflow can push to its repo,
//	                                     so this is a full control hop like any CAN_PUSH and the
//	                                     repo is expanded. A not_visible edge (default workflow
//	                                     permissions not readable) makes that control possible.
//	                                     The token can't edit .github/workflows/, but workflows run
//	                                     repo code, so DEFINED_IN (reversed) still expands. A
//	                                     RestrictToken fix drops the workflow's token_write edges.
//	repo      -RESOLVES_TO->  action     (reversed) pushing to the host repo changes the action,
//	                                     only when the ref is mutable (branch or tag). A sha ref
//	                                     (or a PinRef fix) blocks this hop. Branch protection
//	                                     gates it through the action's ref_protected attr:
//	                                       true:    no repo -> action hop. Instead each CAN_PUSH
//	                                                edge into the host repo with via=ref_bypass
//	                                                and ref equal to the action's ref becomes a
//	                                                principal -> action hop. When bypass=unknown
//	                                                the repo -> action hop stays, not_visible.
//	                                       unknown: the repo -> action hop is not_visible, so the
//	                                                path is possible, never confirmed.
//	                                       false or missing: the hop is unchanged.
//	                                     A tag (node ref_kind=tag) is gated the same way
//	                                     through ref_immutable instead (an immutable release
//	                                     or a tag ruleset blocking update and deletion), with
//	                                     ref_bypass edges whose ref is the tag. A ref with
//	                                     ref_ambiguous=true (both a tag and a branch) is not
//	                                     gated at all: the more mutable reading wins.
//	                                     Only this hop is gated. DEFINED_IN stays unconditional:
//	                                     a push to any unprotected branch runs that branch's copy
//	                                     of an on: push workflow with the repo's secrets.
//	action    -USES->         workflow   (reversed) whoever controls an action's content controls
//	action    -USES->         action     every workflow or composite action that uses it. This
//	                                     hop ignores the ref: a sha-pinned action that itself USES
//	                                     a nested branch/tag action stays controllable through the
//	                                     nested one. A sha pin only blocks a path when the whole
//	                                     nested chain is immutable. The only gate is the host
//	                                     repo's actions_access (Actions "Access" setting), checked
//	                                     against the consumer's repo by actionsAccessAllows: a
//	                                     disallowed hop is dropped, and an unknown setting makes a
//	                                     cross-org hop not_visible. No attr: the hop is unchanged.
//	                                     A USES edge from a workflow with actions_lock=locked is
//	                                     dropped: the repo's actions.lock pins the action and every
//	                                     nested ref under it to commits, so changing the action does
//	                                     not change what the workflow runs. actions_lock=stale
//	                                     changes nothing.
//	principal -CAN_TRIGGER->  workflow   the principal can cause a risky trigger (pull_request_target,
//	                                     workflow_run, issue_comment, ...) of a workflow that runs
//	                                     attacker-controlled code: a forward control hop like CAN_PUSH.
//	                                     The workflow is controlled, so its EXECUTES_WITH terminals are
//	                                     reached, its repo counts as CI reach, and a via=token_write
//	                                     CAN_PUSH expands to the repo. A HardenTrigger fix drops
//	                                     every CAN_TRIGGER edge into its workflow.
//	principal -CAN_MERGE_VIA_BOT-> repo  the principal can open a pull request that the repo's
//	                                     workflows approve and merge with a bot token the default
//	                                     branch's rules let through: a forward control hop like
//	                                     CAN_PUSH (the repo is controlled). A BlockBotMerge fix
//	                                     drops every CAN_MERGE_VIA_BOT edge into its repo.
//	workflow  -EXECUTES_WITH-> secret|oidc|runner   terminal impact
//	workflow  -CAN_ASSUME->   cloud_target  terminal impact: a token the workflow mints matches a
//	                                     supplied cloud trust policy (gop enrich --oidc-trust). The
//	                                     hop starts at the workflow, not at the repo's shared oidc
//	                                     node, because each workflow's own claims (environments,
//	                                     job_workflow_ref) decide the match. Evidence supplied counts
//	                                     as confirmed and sets Path.Supplied; an undecided match is
//	                                     not_visible, so possible.
//
// Every hop takes its evidence edge's evidence, except an audit edge older
// than the maximum audit age (Options.MaxAuditAge): its hop is not_visible
// with Hop.Stale set, so it gives possible reach, never confirmed.
type controlGraph struct {
	out map[string][]cedge
	// A patched graph (patchedControl) is base with the out-edges of the
	// nodes in over replaced; its out is nil. Read edges with edgesOf.
	base *controlGraph
	over map[string][]cedge
}

// edgesOf returns u's control edges, sorted (target ID, then control before CI).
func (cg *controlGraph) edgesOf(u string) []cedge {
	if cg.base != nil {
		if es, ok := cg.over[u]; ok {
			return es
		}
		return cg.base.out[u]
	}
	return cg.out[u]
}

type cedge struct {
	to  string
	hop Hop
	ci  bool // reaches a repo's CI only; the target is recorded but not expanded
}

// Hop is one step of an attack path, in control order (From controls To).
// Reverse is true when the underlying evidence edge points the other way
// (DEFINED_IN, RESOLVES_TO and USES are traversed backwards).
type Hop struct {
	Kind      EdgeKind `json:"kind"`
	From      string   `json:"from"`
	To        string   `json:"to"`
	Evidence  Evidence `json:"evidence"`
	SourceAPI string   `json:"source_api,omitempty"`
	Reverse   bool     `json:"reverse,omitempty"`
	// Reason says why gop could not decide an undecided CAN_ASSUME match
	// (the edge's attrs.reason); such a hop is not_visible.
	Reason string `json:"reason,omitempty"`
	// Stale is true when the hop's edge is audit evidence older than the
	// maximum audit age: Evidence is then not_visible, and the edge itself
	// stays audit.
	Stale bool `json:"stale,omitempty"`
	// Note is hardening context set by Index.Annotate (HopNote), e.g. "push
	// needs 2 approvals to reach `main`". It never changes evidence.
	Note string `json:"note,omitempty"`
	// Gate is set on an EXECUTES_WITH hop whose edge has env_gate
	// required_reviewers, and on a CAN_ASSUME hop from a workflow whose OIDC
	// edge has it: a human must approve the run first. It never changes
	// evidence; the score weights a gated terminal lower (envgate.go).
	Gate string `json:"gate,omitempty"`
}

// Path is one shortest control path from a principal to a node. Evidence is the
// weakest hop. Unverified is true when any hop is not_visible: such a path is
// "possible" reach, never "confirmed". Supplied is true when a hop comes from a
// user-supplied file (source_api "supplied:<file>"), not from GitHub or the
// cloud: SuppliedNote says which. Stale is true when a hop was demoted to
// not_visible because its audit fact is too old (Hop.Stale).
type Path struct {
	From       string   `json:"from"`
	To         string   `json:"to"`
	Hops       []Hop    `json:"hops"`
	Evidence   Evidence `json:"evidence"`
	Unverified bool     `json:"unverified"`
	Supplied   bool     `json:"supplied,omitempty"`
	Stale      bool     `json:"stale,omitempty"`
	// Gated is true when a hop of the path carries a Gate: the path needs a
	// required reviewer of a deployment environment to approve the run.
	Gated bool `json:"gated,omitempty"`
	// TargetOrgHardening is context only, set by the MCP tools and the CLI
	// (never by Reach) when the path's target repo's org has SSO not
	// enforced or an IP allow list not on, either one possibly unknown. It
	// never changes evidence, counts, scores or rank order.
	TargetOrgHardening *OrgHardening `json:"target_org_hardening,omitempty"`
}

// SuppliedFiles lists the supplied files the path's hops were read from, in
// hop order without repeats.
func (p Path) SuppliedFiles() []string {
	var out []string
	seen := map[string]bool{}
	for _, h := range p.Hops {
		if f, ok := strings.CutPrefix(h.SourceAPI, SourceSupplied); ok && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// SuppliedNote is the caveat every summary of a supplied path carries:
// "cloud hop from supplied trust file F, not read from the cloud". "" when the
// path has no supplied hop.
func (p Path) SuppliedNote() string {
	fs := p.SuppliedFiles()
	if len(fs) == 0 {
		return ""
	}
	return "cloud hop from supplied trust file " + strings.Join(fs, ", ") + ", not read from the cloud"
}

func hopsStale(hops []Hop) bool {
	for _, h := range hops {
		if h.Stale {
			return true
		}
	}
	return false
}

func hopsSupplied(hops []Hop) bool {
	for _, h := range hops {
		if h.Evidence == Supplied || strings.HasPrefix(h.SourceAPI, SourceSupplied) {
			return true
		}
	}
	return false
}

// Reached lists node IDs by kind. Orgs are the orgs of the reached repos.
type Reached struct {
	Repos     []string `json:"repos"`
	Workflows []string `json:"workflows"`
	Actions   []string `json:"actions"`
	Secrets   []string `json:"secrets"`
	OIDC      []string `json:"oidc"`
	Runners   []string `json:"runners"`
	Orgs      []string `json:"orgs"`
	// CloudTargets are cloud roles reached through CAN_ASSUME (supplied trust files).
	CloudTargets []string `json:"cloud_targets,omitempty"`
}

// Result of Reach. Confirmed holds nodes reachable through a path where every hop
// is verified (live, inferred, fresh audit or supplied). Possible holds nodes reachable only through paths with at least
// one not_visible hop; it never overlaps Confirmed. Paths has one shortest path for
// every node in either set (confirmed nodes get a fully verified path).
type Result struct {
	From      string          `json:"from"`
	Confirmed Reached         `json:"confirmed"`
	Possible  Reached         `json:"possible"`
	Paths     map[string]Path `json:"paths"`
}

// Options tune a traversal.
type Options struct {
	// Fixes are applied hypothetically before traversal (see WhatIf).
	Fixes []Fix
	// MaxAuditAge is how old (before the graph's CollectedAt) an audit edge
	// may be and still count as confirmed. 0 means half of the graph's
	// AuditRetentionDays when set, else DefaultMaxAuditAge.
	MaxAuditAge time.Duration
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// actionMutable decides whether pushing to an action's host repo changes what
// consumers run. Order: node attr ref_kind, then incoming USES ref_kind attrs
// (any branch/tag wins), then the ref itself (40 hex = sha). Unknown is treated
// as mutable: gop does not assume a pin it did not see.
func (ix *Index) actionMutable(action string) bool {
	if n, ok := ix.Node(action); ok {
		switch n.Attrs[AttrRefKind] {
		case "sha":
			return false
		case "branch", "tag":
			return true
		}
	}
	sawSha := false
	for _, e := range ix.ins(action) {
		if e.Kind != Uses {
			continue
		}
		switch e.Attrs[AttrRefKind] {
		case "branch", "tag":
			return true
		case "sha":
			sawSha = true
		}
	}
	if sawSha {
		return false
	}
	if i := strings.LastIndex(action, "@"); i >= 0 && shaRe.MatchString(action[i+1:]) {
		return false
	}
	return true
}

// refLock is the one gate on an action's repo -> action hop, shared by branch
// protection and tag immutability: "true" (pushing alone cannot change the
// ref; only ref_bypass principals can), "unknown" (not visible: the hop stays,
// not_visible) or "" (no gate). A tag reads ref_immutable, anything else reads
// ref_protected, and ref_ambiguous=true (both a tag and a branch) is never
// gated.
func refLock(n Node) string {
	if n.Attrs[AttrRefAmbiguous] == "true" {
		return ""
	}
	v := n.Attrs[AttrRefProtected]
	if n.Attrs[AttrRefKind] == "tag" {
		v = n.Attrs[AttrRefImmutable]
	}
	if v == "true" || v == "unknown" {
		return v
	}
	return ""
}

// RefState says whether an action ref can change without a new pin (see
// Index.RefState).
type RefState string

const (
	// RefPinned: the ref is a commit SHA.
	RefPinned RefState = "pinned"
	// RefLocked: a branch or tag that refLock gates ("true"), with known
	// bypass actors and no via=ref_bypass edge for it: pushing cannot move it.
	RefLocked RefState = "locked"
	// RefPossiblyMutable: the gate is not visible (refLock "unknown", or
	// locked with bypass=unknown). Reach keeps the hop as not_visible.
	RefPossiblyMutable RefState = "possibly_mutable"
	// RefMutable: unlocked, ambiguous (tag and branch), or locked with a
	// bypass edge that applies.
	RefMutable RefState = "mutable"
)

// RefState classifies action with the same decision buildControl makes for
// its repo -> action hop: actionMutable first (a SHA pin is RefPinned), then
// refLock and the via=ref_bypass edges into each RESOLVES_TO host.
func (ix *Index) RefState(action string) RefState {
	if !ix.actionMutable(action) {
		return RefPinned
	}
	n := ix.nodeAt(action)
	switch refLock(n) {
	case "unknown":
		return RefPossiblyMutable
	case "true":
		for _, e := range ix.outs(action) {
			if e.Kind == ResolvesTo && len(ix.bypassEdges(n, e.To)) > 0 {
				return RefMutable
			}
		}
		if n.Attrs[AttrBypass] == "unknown" {
			return RefPossiblyMutable
		}
		return RefLocked
	}
	return RefMutable
}

// MutabilityNote is the label for a RefPossiblyMutable action ref, naming the
// gate gop could not see; it is "" for any other state.
func (ix *Index) MutabilityNote(action string) string {
	if ix.RefState(action) != RefPossiblyMutable {
		return ""
	}
	n := ix.nodeAt(action)
	switch {
	case refLock(n) == "true":
		return "possibly mutable (bypass actors not visible)"
	case n.Attrs[AttrRefKind] == "tag":
		return "possibly mutable (immutability not visible)"
	default:
		return "possibly mutable (protection not visible)"
	}
}

// bypassEdges lists the via=ref_bypass CAN_PUSH edges into host that apply to
// action node n (their ref is the action's ref).
func (ix *Index) bypassEdges(n Node, host string) []Edge {
	ref := actionRef(n)
	var out []Edge
	for _, p := range ix.ins(host) {
		if p.Kind == CanPush && p.Attrs[AttrVia] == ViaRefBypass && p.Attrs[AttrRef] == ref {
			out = append(out, p)
		}
	}
	return out
}

// addResolves adds the control hops for one RESOLVES_TO edge of a mutable,
// unpinned action, gated by refLock (see the rules above).
func (ix *Index) addResolves(e Edge, add func(from, to string, e Edge, reverse, ci bool)) {
	n := ix.nodeAt(e.From)
	hidden := e
	hidden.Evidence = NotVisible
	switch refLock(n) {
	case "true":
		if n.Attrs[AttrBypass] == "unknown" {
			add(e.To, e.From, hidden, true, false)
		}
		for _, p := range ix.bypassEdges(n, e.To) {
			add(p.From, e.From, p, false, false)
		}
	case "unknown":
		add(e.To, e.From, hidden, true, false)
	default:
		add(e.To, e.From, e, true, false)
	}
}

// lockedNoBypass reports whether the RESOLVES_TO edge e is fully gated: its
// action's ref is locked (refLock "true"), its bypass actors are known, and no
// ref_bypass edge applies. A pin then changes nothing.
func (ix *Index) lockedNoBypass(e Edge) bool {
	n := ix.nodeAt(e.From)
	return refLock(n) == "true" && n.Attrs[AttrBypass] != "unknown" && len(ix.bypassEdges(n, e.To)) == 0
}

// actionRef is the ref of an action_ref node: its ref attr, else the part of
// the ID after the last "@".
func actionRef(n Node) string {
	if r := n.Attrs[AttrRef]; r != "" {
		return r
	}
	if i := strings.LastIndex(n.ID, "@"); i >= 0 {
		return n.ID[i+1:]
	}
	return ""
}

func (ix *Index) membersOf(orgID string) string {
	if strings.HasPrefix(orgID, "org:") {
		return "members:" + strings.TrimPrefix(orgID, "org:")
	}
	return orgID
}

func (ix *Index) buildControl(fixes []Fix, maxAuditAge time.Duration) *controlGraph {
	return ix.buildControlRec(fixes, maxAuditAge, nil)
}

// buildControlRec is buildControl that also hands every control edge it
// derives to rec (when set), with the evidence edge it came from (after a
// stale audit edge is demoted to not_visible), before parallel edges
// collapse. The fix overlay (overlay.go) uses it to learn which fixes can
// remove each control edge.
func (ix *Index) buildControlRec(fixes []Fix, maxAuditAge time.Duration, rec func(ce cedge, e Edge)) *controlGraph {
	controlBuilds.Add(1)
	var fs fixSet
	for _, f := range fixes {
		f.apply(&fs)
	}
	// Collect every derived edge in one slice, sort it by (source, target,
	// control before CI) keeping derivation order among parallel edges,
	// then collapse each run with keepControl: the same edges a map from
	// key to the best edge so far keeps, with one backing array instead of
	// a map entry per key and a list per source.
	n := len(ix.g.Edges)
	for _, e := range ix.g.Edges {
		if e.Kind == DefinedIn {
			n++
		}
	}
	all := make([]cedge, 0, n)
	ix.deriveControl(&fs, maxAuditAge, func(ce cedge, e Edge) {
		if rec != nil {
			rec(ce, e)
		}
		all = append(all, ce)
	})
	sort.SliceStable(all, func(i, j int) bool {
		a, b := &all[i], &all[j]
		if a.hop.From != b.hop.From {
			return a.hop.From < b.hop.From
		}
		if a.to != b.to {
			return a.to < b.to
		}
		return !a.ci && b.ci
	})
	kept := all[:0]
	for _, ce := range all {
		if k := len(kept) - 1; k >= 0 && kept[k].hop.From == ce.hop.From && kept[k].to == ce.to && kept[k].ci == ce.ci {
			if !keepControl(kept[k], ce) {
				kept[k] = ce
			}
			continue
		}
		kept = append(kept, ce)
	}
	kept = slices.Clip(kept)
	cg := &controlGraph{out: map[string][]cedge{}}
	for lo := 0; lo < len(kept); {
		hi := lo + 1
		for hi < len(kept) && kept[hi].hop.From == kept[lo].hop.From {
			hi++
		}
		cg.out[kept[lo].hop.From] = kept[lo:hi:hi]
		lo = hi
	}
	return cg
}

// keepControl reports whether control edge old stays when nw, a parallel
// candidate (same source, target and CI flag) derived after it, comes in.
// Parallel evidence edges collapse to one control edge: the strongest
// evidence wins, ties go to the smallest (kind, source_api). Without the
// tie-break the kept hop, and so the source_api in reported paths, depended
// on the order of g.Edges. Last, a fresh hop beats a stale one (both
// not_visible); on a full tie the first one stays.
func keepControl(old, nw cedge) bool {
	or, nr := evRank(old.hop.Evidence), evRank(nw.hop.Evidence)
	return or > nr || (or == nr && (old.hop.Kind < nw.hop.Kind || (old.hop.Kind == nw.hop.Kind && (old.hop.SourceAPI < nw.hop.SourceAPI ||
		(old.hop.SourceAPI == nw.hop.SourceAPI && (!old.hop.Stale || nw.hop.Stale))))))
}

// deriveControl hands emit every control edge the evidence edges give under
// fs and maxAuditAge, in g.Edges order, before parallel edges collapse, with
// the evidence edge it came from (a stale audit edge demoted to
// not_visible). The edge's source is ce.hop.From.
func (ix *Index) deriveControl(fs *fixSet, maxAuditAge time.Duration, emit func(ce cedge, e Edge)) {
	add := func(from, to string, e Edge, reverse, ci bool) {
		ce := cedge{to: to, ci: ci, hop: Hop{Kind: e.Kind, From: from, To: to, Evidence: e.Evidence, SourceAPI: e.SourceAPI, Reverse: reverse}}
		if e.Kind == CanAssume && e.Evidence == NotVisible {
			ce.hop.Reason = e.Attrs[AttrReason]
		}
		switch {
		case EnvGated(e):
			ce.hop.Gate = envGateNote(e)
		case e.Kind == CanAssume:
			ce.hop.Gate = ix.oidcGate[e.From]
		}
		if ix.AuditStale(e, maxAuditAge) {
			e.Evidence = NotVisible
			ce.hop.Evidence = NotVisible
			ce.hop.Stale = true
		}
		emit(ce, e)
	}
	mutable := map[string]bool{}
	for i, e := range ix.g.Edges {
		switch e.Kind {
		case CanPush:
			if fs.removesPush(e) {
				continue
			}
			add(e.From, e.To, e, false, false)
		case MemberOf:
			add(e.From, ix.membersOf(e.To), e, false, false)
		case DefinedIn:
			add(e.To, e.From, e, true, false)
			add(e.From, e.To, e, false, true)
		case ResolvesTo:
			m, ok := mutable[e.From]
			if !ok {
				m = ix.actionMutable(e.From)
				mutable[e.From] = m
			}
			if m && !fs.pinned[e.From] {
				ix.addResolves(e, add)
			}
		case Uses:
			if e.Attrs[AttrActionsLock] == LockLocked {
				continue
			}
			if ix.gates != nil {
				switch ix.gates[i] {
				case gateClosed:
					continue
				case gateHidden:
					e.Evidence = NotVisible
				}
			}
			add(e.To, e.From, e, true, false)
		case CanTrigger:
			if fs.removesTrigger(e) {
				continue
			}
			add(e.From, e.To, e, false, false)
		case CanMergeViaBot:
			if fs.removesBotMerge(e) {
				continue
			}
			add(e.From, e.To, e, false, false)
		case ExecutesWith, CanAssume:
			add(e.From, e.To, e, false, false)
		}
	}
}

// control returns the control graph for these fixes and audit age (0: the
// graph default), reusing the base graph when neither changes it.
func (ix *Index) control(fixes []Fix, maxAuditAge time.Duration) *controlGraph {
	age := ix.MaxAuditAge(maxAuditAge)
	if age == ix.MaxAuditAge(0) {
		return ix.patchedControl(fixes)
	}
	return ix.buildControl(fixes, age)
}

type visit struct {
	path       []Hop // first (shortest) path found, reported
	ctrlPath   []Hop // shortest path that gives full control (used for expansion)
	controlled bool
	ctrlEv     Evidence // pathEvidence(ctrlPath)
}

func pathEvidence(hops []Hop) Evidence {
	ev := Live
	for _, h := range hops {
		ev = weakest(ev, h.Evidence)
	}
	return ev
}

// bfs walks the control graph in layers. Among equally short candidate paths it
// keeps the one with the strongest evidence (ties: first in sorted order), so the
// output is deterministic. verifiedOnly skips not_visible hops; skip, when
// set, names nodes the walk never enters.
//
// A candidate is the control path of the node it leaves plus one hop; its
// path is copied only when it wins its node, so a walk allocates one path
// per reached node, not one per edge it looks at. Its evidence is folded
// from the parent's (weakest is a running minimum, as in pathEvidence).
func (cg *controlGraph) bfs(from string, verifiedOnly bool, skip func(string) bool) map[string]*visit {
	seen := map[string]*visit{from: {controlled: true, ctrlEv: Live}}
	frontier := []string{from}
	type cand struct {
		base []Hop
		hop  *Hop
		ev   Evidence
		ctrl bool
	}
	for len(frontier) > 0 {
		next := map[string]cand{}
		for _, u := range frontier {
			src := seen[u]
			es := cg.edgesOf(u)
			for k := range es {
				e := &es[k]
				if (verifiedOnly && !Verified(e.hop.Evidence)) || (skip != nil && skip(e.to)) {
					continue
				}
				if st := seen[e.to]; st != nil && (st.controlled || e.ci) {
					continue
				}
				c := cand{base: src.ctrlPath, hop: &e.hop, ev: weakest(src.ctrlEv, e.hop.Evidence), ctrl: !e.ci}
				old, ok := next[e.to]
				if !ok || (c.ctrl && !old.ctrl) || (c.ctrl == old.ctrl && evRank(c.ev) > evRank(old.ev)) {
					next[e.to] = c
				}
			}
		}
		frontier = frontier[:0]
		for _, v := range sortedCandKeys(next) {
			c := next[v]
			p := make([]Hop, len(c.base)+1)
			copy(p, c.base)
			p[len(c.base)] = *c.hop
			st := seen[v]
			if st == nil {
				st = &visit{path: p}
				seen[v] = st
			}
			if c.ctrl {
				st.controlled = true
				st.ctrlPath = p
				st.ctrlEv = c.ev
				frontier = append(frontier, v)
			}
		}
	}
	return seen
}

func sortedCandKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Reach is a BFS over the control graph from a principal (e.g. "members:acme-actions",
// "identity:bob" or "repo:O/R"). The start node itself is not listed.
func Reach(g *Graph, from string, opts Options) Result {
	return NewIndex(g).Reach(from, opts)
}

// Reach on a prebuilt index.
func (ix *Index) Reach(from string, opts Options) Result {
	return ix.reach(ix.control(opts.Fixes, opts.MaxAuditAge), from)
}

// ReachEach is Reach for each principal in from, in order, with the control
// graph for opts built once and shared by every walk. A loop of Reach calls
// with fixes rebuilds the whole control graph on every call.
func (ix *Index) ReachEach(from []string, opts Options, fn func(Result)) {
	if len(from) == 0 {
		return
	}
	cg := ix.control(opts.Fixes, opts.MaxAuditAge)
	for _, p := range from {
		fn(ix.reach(cg, p))
	}
}

// ReachEachChanged is ReachEach that skips every principal whose reach the
// fixes cannot change: fn gets the reach with opts for each principal in from
// that may differ from its reach without the fixes (same audit age), and no
// call for the rest, whose reach with the fixes is exactly their reach
// without them. A walk only reads the out-edges of nodes it reaches, so a
// principal that reaches no node whose out-edges the fixes change walks the
// same graph either way.
//
// The walks run on a worker pool and fn is called once per changed
// principal, never concurrently, in no fixed order: callers must not depend
// on the order of the calls.
func (ix *Index) ReachEachChanged(from []string, opts Options, fn func(Result)) {
	if len(from) == 0 || len(opts.Fixes) == 0 {
		return
	}
	before := ix.control(nil, opts.MaxAuditAge)
	after := ix.control(opts.Fixes, opts.MaxAuditAge)
	hit := ix.upstreamOfChanges(before, after)
	var changed []string
	for _, p := range from {
		if hit[p] {
			changed = append(changed, p)
		}
	}
	var mu sync.Mutex
	parallelFor(len(changed), workers(), func(_, i int) {
		r := ix.reach(after, changed[i])
		mu.Lock()
		defer mu.Unlock()
		fn(r)
	})
}

// upstreamOfChanges returns the nodes of before whose out-edges differ in
// after, and every node with a path in before to one of them.
func (ix *Index) upstreamOfChanges(before, after *controlGraph) map[string]bool {
	hit := map[string]bool{}
	var queue []string
	mark := func(u string) {
		if !hit[u] {
			hit[u] = true
			queue = append(queue, u)
		}
	}
	if after.base == before {
		for u := range after.over {
			mark(u)
		}
	} else {
		for u, es := range before.out {
			if !slices.Equal(es, after.edgesOf(u)) {
				mark(u)
			}
		}
		for u, es := range after.out {
			if _, ok := before.out[u]; !ok && len(es) > 0 {
				mark(u)
			}
		}
	}
	if len(queue) == 0 {
		return hit
	}
	rev := ix.reverseOf(before)
	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		for _, u := range rev[v] {
			mark(u)
		}
	}
	return hit
}

// reverseOf maps each node of cg to the nodes with a control edge into it.
// The base graph's map is built once and kept.
func (ix *Index) reverseOf(cg *controlGraph) map[string][]string {
	build := func() map[string][]string {
		rev := map[string][]string{}
		for u, es := range cg.out {
			for _, e := range es {
				rev[e.to] = append(rev[e.to], u)
			}
		}
		return rev
	}
	if cg != ix.baseCtl() {
		return build()
	}
	ix.revOnce.Do(func() { ix.baseRev = build() })
	return ix.baseRev
}

func (ix *Index) reach(cg *controlGraph, from string) Result { return ix.reachSkip(cg, from, nil) }

// pairReach is what from contributes to the (principal, repo) pair totals:
// its reach without entering an org_members population (members:X) other
// than from itself. Every population is a scoring principal of its own, so
// what an identity reaches only through its MEMBER_OF org edge is already
// counted once on the members:X row; counting it again for each member would
// multiply the org's default-permission reach by the number of members who
// happen to qualify for another reason (a team, a grant elsewhere). Reach the
// identity also holds through its own grants or teams is still counted.
// Individual scores, paths and top_risks use the full reach.
func (ix *Index) pairReach(cg *controlGraph, from string) Result {
	return ix.reachSkip(cg, from, func(id string) bool { return id != from && ix.Kind(id) == KindOrgMembers })
}

// PairReach is Reach (no fixes, default audit age) restricted to what from
// adds to the pair totals: nothing it reaches only through an org_members
// population other than itself, which that population's own row counts.
func (ix *Index) PairReach(from string) Result { return ix.pairReach(ix.baseCtl(), from) }

// reachSkip is reach with a walk that never enters a node skip names.
func (ix *Index) reachSkip(cg *controlGraph, from string, skip func(string) bool) Result {
	conf := cg.bfs(from, true, skip)
	all := cg.bfs(from, false, skip)
	res := Result{From: from, Paths: map[string]Path{}}
	confOrgs, possOrgs := map[string]bool{}, map[string]bool{}
	for _, id := range sortedCandKeys(all) {
		if id == from {
			continue
		}
		var (
			hops []Hop
			r    *Reached
		)
		if v, ok := conf[id]; ok {
			hops, r = v.path, &res.Confirmed
		} else {
			hops, r = all[id].path, &res.Possible
		}
		res.Paths[id] = pathOf(from, id, hops)
		switch ix.Kind(id) {
		case KindRepo:
			r.Repos = append(r.Repos, id)
			if o := OrgOf(id); o != "" {
				if r == &res.Confirmed {
					confOrgs[o] = true
				} else {
					possOrgs[o] = true
				}
			}
		case KindWorkflow:
			r.Workflows = append(r.Workflows, id)
		case KindActionRef:
			r.Actions = append(r.Actions, id)
		case KindSecret:
			r.Secrets = append(r.Secrets, id)
		case KindOIDC:
			r.OIDC = append(r.OIDC, id)
		case KindRunner:
			r.Runners = append(r.Runners, id)
		case KindCloudTarget:
			r.CloudTargets = append(r.CloudTargets, id)
		}
	}
	res.Confirmed.Orgs = sortedKeys(confOrgs)
	for o := range confOrgs {
		delete(possOrgs, o)
	}
	res.Possible.Orgs = sortedKeys(possOrgs)
	return res
}

// pathOf is the Path for hops from a principal to a node.
func pathOf(from, to string, hops []Hop) Path {
	ev := pathEvidence(hops)
	return Path{From: from, To: to, Hops: hops, Evidence: ev, Unverified: !Verified(ev), Supplied: hopsSupplied(hops), Stale: hopsStale(hops), Gated: hopsGated(hops)}
}

// WhoCanReach lists, for each principal that can control target (a repo, workflow,
// action, terminal or cloud_target), one shortest path. Confirmed paths come first, then
// unverified ones; within each group shorter paths first, then by principal ID.
func WhoCanReach(g *Graph, target string) []Path {
	return NewIndex(g).WhoCanReach(target)
}

// WhoCanReach on a prebuilt index. It walks back from target to find the
// principals that can reach it, then traverses forward only from those (see
// whoCanReach in fast.go).
func (ix *Index) WhoCanReach(target string) []Path { return ix.whoCanReach(target) }

// PinnedExposure is a SHA-pinned (or locked) action that a principal can still
// change, because the pinned action (a composite action or reusable workflow)
// itself uses a mutable ref. Pinning the outer action alone does not block the
// path.
type PinnedExposure struct {
	Action    string `json:"action"`             // the SHA-pinned or locked action ref
	Via       string `json:"via"`                // the mutable action ref on the path that opens it
	ViaNote   string `json:"via_note,omitempty"` // MutabilityNote of Via, when it is only possibly mutable
	Consumers int    `json:"consumers"`          // workflows that use Action directly, not counting uses an actions.lock pins
	Path      Path   `json:"path"`               // one shortest path to Action, confirmed preferred
}

// PinnedExposures lists every action that cannot change without a new pin
// (RefState RefPinned or RefLocked), and is not LockCovered, that some
// principal can still control
// through a nested mutable action, sorted by action ID. The paths come from
// Reach, so a nested ref that refLock locks opens nothing, and one whose gate
// is not visible gives a possible path with ViaNote set. Each gets one path,
// chosen like WhoCanReach: confirmed first, then fewer hops, then principal
// ID.
func (ix *Index) PinnedExposures() []PinnedExposure {
	cands := map[string]bool{}
	for _, e := range ix.g.Edges {
		if e.Kind == Uses && ix.Kind(e.From) == KindActionRef && !cands[e.From] && !ix.LockCovered(e.From) {
			if st := ix.RefState(e.From); st == RefPinned || st == RefLocked {
				cands[e.From] = true
			}
		}
	}
	if len(cands) == 0 {
		return nil
	}
	// The best path per action is WhoCanReach's first (confirmed, then
	// fewer hops, then principal ID), found without walking every
	// principal (bestPathTo).
	acts := sortedKeys(cands)
	paths := make([]Path, len(acts))
	found := make([]bool, len(acts))
	parallelFor(len(acts), workers(), func(_, i int) { paths[i], found[i] = ix.bestPathTo(acts[i]) })
	best := map[string]Path{}
	for i, a := range acts {
		if found[i] {
			best[a] = paths[i]
		}
	}
	out := make([]PinnedExposure, 0, len(best))
	for _, a := range sortedCandKeys(best) {
		pe := PinnedExposure{Action: a, Path: best[a]}
		for _, h := range pe.Path.Hops {
			// The hop into the nested ref: host -> action (RESOLVES_TO,
			// reversed), or a via=ref_bypass CAN_PUSH straight into it.
			if h.Kind == ResolvesTo || (h.Kind == CanPush && ix.Kind(h.To) == KindActionRef) {
				pe.Via = h.To
			}
		}
		if pe.Via != "" {
			pe.ViaNote = ix.MutabilityNote(pe.Via)
		}
		for _, e := range ix.ins(a) {
			if e.Kind == Uses && ix.Kind(e.From) == KindWorkflow && e.Attrs[AttrActionsLock] != LockLocked {
				pe.Consumers++
			}
		}
		out = append(out, pe)
	}
	return out
}
