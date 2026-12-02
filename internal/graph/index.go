package graph

import (
	"fmt"
	"io"
	"iter"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Load decodes a serialized Graph and checks its schema version. It reads
// SchemaVersion and SchemaV1 documents; a v1 document is upgraded in memory
// (Schema becomes SchemaVersion, nothing else changes) and may not use the
// inferred evidence level, which v1 does not define. Gzip-compressed input
// is detected by its magic bytes and read transparently.
func Load(r io.Reader) (*Graph, error) {
	r, closeZ, err := Decompress(r)
	if err != nil {
		return nil, err
	}
	defer func() { _ = closeZ() }()
	g, err := decodeGraph(r)
	if err != nil {
		return nil, fmt.Errorf("graph: decode: %w", err)
	}
	v1 := g.Schema == SchemaV1
	if g.Schema != SchemaVersion && !v1 {
		return nil, fmt.Errorf("graph: unsupported schema %q (want %q or %q)", g.Schema, SchemaVersion, SchemaV1)
	}
	for i := range g.Edges {
		e := &g.Edges[i]
		if e.From == "" || e.To == "" || e.Kind == "" {
			return nil, fmt.Errorf("graph: edge %d: from, to and kind are required", i)
		}
		switch e.Evidence {
		case Live, Audit, Supplied, NotVisible:
		case Inferred:
			if v1 {
				return nil, fmt.Errorf("graph: edge %d (%s %s %s): evidence %q needs schema %q, the document claims %q",
					i, e.From, e.Kind, e.To, e.Evidence, SchemaVersion, SchemaV1)
			}
		default:
			return nil, fmt.Errorf("graph: edge %d (%s %s %s): bad evidence %q", i, e.From, e.Kind, e.To, e.Evidence)
		}
	}
	if g.AuditRetentionDays < 0 {
		return nil, fmt.Errorf("graph: audit_retention_days %d is negative", g.AuditRetentionDays)
	}
	g.Schema = SchemaVersion
	return g, nil
}

// LoadFile is Load on a file path (plain or gzip-compressed JSON).
func LoadFile(path string) (*Graph, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return Load(f)
}

// Index holds adjacency lookups over a Graph. It is read-only after NewIndex
// and safe for concurrent use. It stores positions into g.Nodes and g.Edges,
// never copies of them, so indexing adds a few bytes per node and edge.
type Index struct {
	g     *Graph
	nodes map[string]int32   // node ID -> position in g.Nodes (the last one for a repeated ID)
	out   map[string][]int32 // From -> positions in g.Edges, sorted by edgeLess
	in    map[string][]int32 // To -> positions in g.Edges, sorted by edgeLess

	baseOnce sync.Once
	base     *controlGraph // control graph with no fixes applied, default audit age; see baseCtl
	gates    []usesGate    // actions access gate per g.Edges index; nil when no repo has actions_access
	// oidcGate maps a workflow whose OIDC edge is environment-gated to its
	// gate note (envgate.go); nil when no edge is gated.
	oidcGate map[string]string

	princOnce   sync.Once
	princs      []string // Principals, built on first use
	scoringOnce sync.Once
	scoring     []string // ScoringPrincipals, built on first use

	scoresOnce sync.Once
	scores     []Score // allScores(base), built on first use (fix.go)

	revOnce sync.Once
	baseRev map[string][]string // reverse adjacency of base, built on first use (reach.go)

	fastOnce sync.Once
	fastIx   *fastIndex // interned base control graph and fix overlay, built on first use (fast.go)

	patchOnce sync.Once
	patchIx   *patchIndex // removable control edges, for patched control graphs (patch.go)

	pairsOnce  sync.Once
	baseFull   []Score // scoresAndPairs(base), built on first use (patch.go)
	basePair   []Score
	baseTotals Totals

	kindsOnce sync.Once
	kinds     *fastKinds // Counts field per interned node, for counting walks (patch.go)
	walkPool  sync.Pool  // *fastWalk buffers for one-off counting walks (patch.go)
	pathPool  sync.Pool  // *pathScratch buffers for fastReach (fastreach.go)

	whatIfCache // per fix set what-if results (patch.go)

	advOnce   sync.Once
	advAny    bool // some action carries an advisory (advisory.go)
	agentOnce sync.Once
	agentAny  bool // some workflow is AgentExposed (agent.go)
	botOnce   sync.Once
	botAny    bool // some edge is CAN_MERGE_VIA_BOT (botmerge.go)
	envOnce   sync.Once
	envAny    bool // some EXECUTES_WITH edge is environment-gated (envgate.go)
}

// controlBuilds counts control graph builds, for ControlBuilds.
var controlBuilds atomic.Int64

// ControlBuilds returns how many control graphs this process has built (one
// per NewIndex, one for the fast index, one per fix set walked). Tests and
// benchmarks use it to keep the number of builds per command bounded.
func ControlBuilds() int64 { return controlBuilds.Load() }

// NewIndex builds adjacency lookups. Edge lists are sorted (kind, to/from, source_api)
// so every traversal is deterministic. A nil graph is treated as empty.
func NewIndex(g *Graph) *Index {
	if g == nil {
		g = &Graph{Schema: SchemaVersion}
	}
	if len(g.Nodes) > math.MaxInt32 || len(g.Edges) > math.MaxInt32 {
		panic("graph: more than 2^31 nodes or edges")
	}
	ix := &Index{g: g, nodes: make(map[string]int32, len(g.Nodes)), out: map[string][]int32{}, in: map[string][]int32{}}
	for i := range g.Nodes {
		ix.nodes[g.Nodes[i].ID] = int32(i)
	}
	for i := range g.Edges {
		e := &g.Edges[i]
		ix.out[e.From] = append(ix.out[e.From], int32(i))
		ix.in[e.To] = append(ix.in[e.To], int32(i))
	}
	less := func(es []int32) func(i, j int) bool {
		return func(i, j int) bool { return edgeLess(&g.Edges[es[i]], &g.Edges[es[j]]) }
	}
	for _, m := range []map[string][]int32{ix.out, ix.in} {
		for _, es := range m {
			// Positions start in g.Edges order, so a stable sort keeps
			// equal edges in file order, as before.
			sort.SliceStable(es, less(es))
		}
	}
	ix.gates = ix.usesGates()
	ix.oidcGate = oidcGates(g.Edges, ix.Kind)
	return ix
}

// baseCtl is the control graph with no fixes and the default audit age,
// built on first use: commands that only read nodes and edges never pay for
// it.
func (ix *Index) baseCtl() *controlGraph {
	ix.baseOnce.Do(func() { ix.base = ix.buildControl(nil, ix.MaxAuditAge(0)) })
	return ix.base
}

// outs yields the edges whose From is id, sorted, with their rank in that order.
func (ix *Index) outs(id string) iter.Seq2[int, Edge] { return ix.edgesAt(ix.out[id]) }

// ins yields the edges whose To is id, sorted, with their rank in that order.
func (ix *Index) ins(id string) iter.Seq2[int, Edge] { return ix.edgesAt(ix.in[id]) }

func (ix *Index) edgesAt(pos []int32) iter.Seq2[int, Edge] {
	return func(yield func(int, Edge) bool) {
		for k, p := range pos {
			if !yield(k, ix.g.Edges[p]) {
				return
			}
		}
	}
}

// allNodes yields every declared node by ID (the last one for a repeated
// ID), in map order.
func (ix *Index) allNodes() iter.Seq2[string, Node] {
	return func(yield func(string, Node) bool) {
		for id, p := range ix.nodes {
			if !yield(id, ix.g.Nodes[p]) {
				return
			}
		}
	}
}

// nodeAt is the node with this ID, or the zero Node.
func (ix *Index) nodeAt(id string) Node {
	if p, ok := ix.nodes[id]; ok {
		return ix.g.Nodes[p]
	}
	return Node{}
}

func (ix *Index) edgeList(pos []int32) []Edge {
	if len(pos) == 0 {
		return nil
	}
	out := make([]Edge, len(pos))
	for k, p := range pos {
		out[k] = ix.g.Edges[p]
	}
	return out
}

func edgeLess(a, b *Edge) bool {
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	if a.From != b.From {
		return a.From < b.From
	}
	if a.To != b.To {
		return a.To < b.To
	}
	return a.SourceAPI < b.SourceAPI
}

// Graph returns the indexed graph.
func (ix *Index) Graph() *Graph { return ix.g }

// Node returns the node with this ID, if the graph declares it.
func (ix *Index) Node(id string) (Node, bool) {
	p, ok := ix.nodes[id]
	if !ok {
		return Node{}, false
	}
	return ix.g.Nodes[p], true
}

// Out returns edges whose From is id (sorted), as a new slice.
func (ix *Index) Out(id string) []Edge { return ix.edgeList(ix.out[id]) }

// In returns edges whose To is id (sorted), as a new slice.
func (ix *Index) In(id string) []Edge { return ix.edgeList(ix.in[id]) }

// Kind returns the node's kind, or infers it from the ID prefix when the node is undeclared.
func (ix *Index) Kind(id string) NodeKind {
	if n, ok := ix.Node(id); ok && n.Kind != "" {
		return n.Kind
	}
	return KindFromID(id)
}

// KindFromID infers a node kind from the ID convention ("repo:O/R", "members:X", ...).
func KindFromID(id string) NodeKind {
	prefix, _, _ := strings.Cut(id, ":")
	switch prefix {
	case "enterprise":
		return KindEnterprise
	case "org":
		return KindOrg
	case "members":
		return KindOrgMembers
	case "identity", "user", "team", "app":
		return KindIdentity
	case "repo":
		return KindRepo
	case "workflow":
		return KindWorkflow
	case "action":
		return KindActionRef
	case "secret":
		return KindSecret
	case "oidc":
		return KindOIDC
	case "runner":
		return KindRunner
	case "cloud":
		return KindCloudTarget
	case "external":
		return KindExternal
	}
	return ""
}

// OrgOf returns "org:O" for "repo:O/R", "workflow:O/R/...", "secret:O/R", "team:O/slug"
// style IDs and "members:O"/"org:O"; "" when the ID carries no org.
func OrgOf(id string) string {
	prefix, rest, ok := strings.Cut(id, ":")
	if !ok || rest == "" {
		return ""
	}
	switch prefix {
	case "org", "members":
		return "org:" + rest
	case "repo", "workflow", "secret", "oidc", "runner", "action", "team":
		o, _, _ := strings.Cut(rest, "/")
		return "org:" + o
	}
	return ""
}

// Principals returns every node that can start an attack: org_members, identity
// and external nodes, plus undeclared sources of MEMBER_OF edges and
// org_members, identity or external sources of CAN_PUSH and CAN_TRIGGER edges.
// A workflow with a write token (workflow -CAN_PUSH-> repo, via=token_write)
// is controlled, never a principal. Sorted. This is the full set used by
// WhoCanReach and accepted by Reach and BlastRadius; totals use
// ScoringPrincipals instead.
func (ix *Index) Principals() []string { return slices.Clone(ix.principals()) }

// principals is Principals, computed once per Index. Callers must not
// modify it.
func (ix *Index) principals() []string {
	ix.princOnce.Do(func() { ix.princs = ix.findPrincipals() })
	return ix.princs
}

func (ix *Index) findPrincipals() []string {
	set := map[string]bool{}
	for id, n := range ix.allNodes() {
		if isPrincipalKind(n.Kind) {
			set[id] = true
		}
	}
	for _, e := range ix.g.Edges {
		switch e.Kind {
		case MemberOf:
			set[e.From] = true
		case CanPush, CanTrigger, CanMergeViaBot:
			if isPrincipalKind(ix.Kind(e.From)) {
				set[e.From] = true
			}
		}
	}
	return sortedKeys(set)
}

func isPrincipalKind(k NodeKind) bool {
	return k == KindOrgMembers || k == KindIdentity || k == KindExternal
}

// ScoringPrincipals is the subset of Principals that TopPaths, WhatIf and
// SuggestFixes score and sum into (principal, repo) pair totals: every
// org_members and external principal (each a population), plus each identity
// with at least one CAN_PUSH, CAN_TRIGGER or CAN_MERGE_VIA_BOT edge or a
// MEMBER_OF edge to something other than an org (a team). Team principals ("team:O/slug")
// qualify through their CAN_PUSH grants or their MEMBER_OF edge to a parent
// team; a team with neither reaches nothing. An identity whose only edges are
// org MEMBER_OF reaches exactly what members:X reaches, so counting it again
// would multiply the totals by the number of licensed users without adding
// reach. An identity that does qualify still reaches what members:X
// reaches through its MEMBER_OF org edge; its score shows that, but the pair
// totals leave it out and count it once, on the members:X row (see
// Index.pairReach and Totals). Sorted.
func (ix *Index) ScoringPrincipals() []string { return slices.Clone(ix.scoringPrincipals()) }

// scoringPrincipals is ScoringPrincipals, computed once per Index. Callers
// must not modify it.
func (ix *Index) scoringPrincipals() []string {
	ix.princOnce.Do(func() { ix.princs = ix.findPrincipals() })
	ix.scoringOnce.Do(func() { ix.scoring = ix.findScoring() })
	return ix.scoring
}

func (ix *Index) findScoring() []string {
	var out []string
	for _, p := range ix.princs {
		if k := ix.Kind(p); k == KindOrgMembers || k == KindExternal {
			out = append(out, p)
			continue
		}
		for _, e := range ix.outs(p) {
			if e.Kind == CanPush || e.Kind == CanTrigger || e.Kind == CanMergeViaBot || (e.Kind == MemberOf && ix.Kind(e.To) != KindOrg) {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// evRank orders evidence: not_visible (and unknown) < supplied < audit <
// inferred < live.
func evRank(e Evidence) int {
	switch e {
	case Live:
		return 4
	case Inferred:
		return 3
	case Audit:
		return 2
	case Supplied:
		return 1
	}
	return 0
}

// Verified reports whether a hop with this evidence counts toward confirmed
// reach: live, inferred, audit, or supplied (from a user-supplied file; such
// paths carry Path.Supplied). It is the single evidence test; an audit edge
// can still be stale by age (see Index.EdgeVerified).
func Verified(e Evidence) bool { return e == Live || e == Inferred || e == Audit || e == Supplied }

// DefaultMaxAuditAge is how old an audit fact may be, relative to the graph's
// CollectedAt, before it counts as stale when the graph does not record its
// audit log retention.
const DefaultMaxAuditAge = 90 * 24 * time.Hour

// MaxAuditAge is the effective maximum audit age: override when it is
// positive, else half of the graph's AuditRetentionDays when set, else
// DefaultMaxAuditAge.
func (ix *Index) MaxAuditAge(override time.Duration) time.Duration {
	switch {
	case override > 0:
		return override
	case ix.g.AuditRetentionDays > 0:
		return time.Duration(ix.g.AuditRetentionDays) * 24 * time.Hour / 2
	}
	return DefaultMaxAuditAge
}

// AuditStale reports whether e is an audit edge observed more than maxAge
// before the graph's CollectedAt. An edge or graph without a timestamp is
// never stale: gop does not guess an age it did not record.
func (ix *Index) AuditStale(e Edge, maxAge time.Duration) bool {
	if e.Evidence != Audit || e.ObservedAt.IsZero() || ix.g.CollectedAt.IsZero() || maxAge <= 0 {
		return false
	}
	return e.ObservedAt.Before(ix.g.CollectedAt.Add(-maxAge))
}

// AuditAgeDays is the whole number of days between e's ObservedAt and the
// graph's CollectedAt (never negative), and false when either is unknown.
func (ix *Index) AuditAgeDays(e Edge) (int, bool) {
	if e.ObservedAt.IsZero() || ix.g.CollectedAt.IsZero() {
		return 0, false
	}
	d := ix.g.CollectedAt.Sub(e.ObservedAt)
	if d < 0 {
		d = 0
	}
	return int(d / (24 * time.Hour)), true
}

// EdgeVerified reports whether the evidence edge counts toward confirmed
// reach with the default audit age: Verified evidence, and not a stale audit
// fact.
func (ix *Index) EdgeVerified(e Edge) bool {
	return Verified(e.Evidence) && !ix.AuditStale(e, ix.MaxAuditAge(0))
}

func weakest(a, b Evidence) Evidence {
	if evRank(a) <= evRank(b) {
		if evRank(a) == 0 {
			return NotVisible
		}
		return a
	}
	return b
}
