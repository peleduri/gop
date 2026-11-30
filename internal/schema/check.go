package schema

import (
	"fmt"
	"strings"

	"github.com/peleduri/gop/internal/graph"
)

// problems collects up to MaxProblems problems and counts every one.
type problems struct {
	list  []Problem
	total int
}

func (p *problems) add(ps ...Problem) {
	for _, x := range ps {
		p.total++
		if len(p.list) < MaxProblems {
			p.list = append(p.list, x)
		}
	}
}

// checker runs the cross-reference checks a JSON Schema cannot express,
// element by element, keeping only the node IDs, the coverage scopes and the
// not_visible facts that wait for the coverage to be known.
type checker struct {
	version   string
	errors    problems
	ids       map[string]bool
	scopes    map[string]bool
	nodesDone bool
	// endpoints of edges read before the nodes array ended
	deferred []endpoint
	// not_visible facts, checked against coverage at the end
	uncovered []pendingWarning
}

type endpoint struct {
	ptr, id string
}

type pendingWarning struct {
	ids []string // covered when any of them (or its org or repo) has a coverage entry
	p   Problem
}

func newChecker() *checker {
	return &checker{ids: map[string]bool{}, scopes: map[string]bool{}}
}

func (ck *checker) node(i int, n map[string]any) {
	id, isStr := n["id"].(string)
	if isStr {
		ck.ids[id] = true
	}
	nv := string(graph.NotVisible)
	if n["evidence"] == nv {
		ck.uncovered = append(ck.uncovered, pendingWarning{ids: []string{id}, p: Problem{
			Pointer: fmt.Sprintf("/nodes/%d/evidence", i),
			Message: fmt.Sprintf("node %q is not_visible but no coverage entry has scope %s", id, scopeHint(id)),
		}})
	}
	ae, _ := n["attr_evidence"].(map[string]any)
	for _, k := range sortedKeys(ae) {
		if ae[k] == nv {
			ck.uncovered = append(ck.uncovered, pendingWarning{ids: []string{id}, p: Problem{
				Pointer: fmt.Sprintf("/nodes/%d/attr_evidence/%s", i, escape(k)),
				Message: fmt.Sprintf("attribute %q of %q is not_visible but no coverage entry has scope %s", k, id, scopeHint(id)),
			}})
		}
	}
}

func (ck *checker) edge(i int, e map[string]any) {
	for _, end := range []string{"from", "to"} {
		id, ok := e[end].(string)
		if !ok || id == "" {
			continue // missing or mistyped endpoints are schema errors
		}
		ptr := fmt.Sprintf("/edges/%d/%s", i, end)
		if !ck.nodesDone {
			ck.deferred = append(ck.deferred, endpoint{ptr, id})
		} else if !ck.ids[id] {
			ck.errors.add(endpointProblem(ptr, id))
		}
	}
	if e["evidence"] == string(graph.Supplied) {
		attrs, _ := e["attrs"].(map[string]any)
		if f, _ := attrs[graph.AttrFile].(string); f == "" {
			ck.errors.add(Problem{Pointer: fmt.Sprintf("/edges/%d/attrs", i),
				Message: "supplied edge must name the file it was read from in attrs.file"})
		}
		if src, _ := e["source_api"].(string); !strings.HasPrefix(src, graph.SourceSupplied) {
			ck.errors.add(Problem{Pointer: fmt.Sprintf("/edges/%d/source_api", i),
				Message: fmt.Sprintf("supplied edge must have source_api %q<file>, got %q", graph.SourceSupplied, src)})
		}
	}
	if e["evidence"] != string(graph.NotVisible) {
		return
	}
	if attrs, _ := e["attrs"].(map[string]any); e["kind"] == string(graph.CanAssume) && attrs[graph.AttrReason] != nil {
		return // an undecided match from a supplied file: the reason says why
	}
	from, _ := e["from"].(string)
	to, _ := e["to"].(string)
	ck.uncovered = append(ck.uncovered, pendingWarning{ids: []string{from, to}, p: Problem{
		Pointer: fmt.Sprintf("/edges/%d/evidence", i),
		Message: fmt.Sprintf("edge %s -> %s is not_visible but no coverage entry has a scope for either end or its org", from, to),
	}})
}

func (ck *checker) coverage(c map[string]any) {
	if s, ok := c["scope"].(string); ok {
		ck.scopes[s] = true
	}
}

func endpointProblem(ptr, id string) Problem {
	return Problem{Pointer: ptr, Message: fmt.Sprintf("edge endpoint %q is not a declared node", id)}
}

func (ck *checker) covered(ids ...string) bool {
	for _, id := range ids {
		if id != "" && (ck.scopes[id] || ck.scopes[graph.OrgOf(id)] || ck.scopes[workflowRepo(id)]) {
			return true
		}
	}
	return false
}

// result finishes the checks and builds the Result; top holds the
// top-level fields (the streamed arrays may be left empty).
func (ck *checker) result(top map[string]any) *Result {
	for _, d := range ck.deferred {
		if !ck.ids[d.id] {
			ck.errors.add(endpointProblem(d.ptr, d.id))
		}
	}
	var warns problems
	for _, w := range ck.uncovered {
		if !ck.covered(w.ids...) {
			warns.add(w.p)
		}
	}
	r := &Result{Schema: ck.version, Errors: ck.errors.list, Warnings: warns.list}
	if p, _ := top["partial"].(bool); p {
		r.Partial = true
		r.PartialReason, _ = top["partial_reason"].(string)
		note := graph.PartialNote(&graph.Graph{Partial: true, PartialReason: r.PartialReason})
		warns.add(Problem{Pointer: "/partial", Message: note})
		r.Warnings = warns.list
	}
	if r.Errors == nil {
		r.Errors = []Problem{}
	}
	if r.Warnings == nil {
		r.Warnings = []Problem{}
	}
	sortProblems(r.Errors)
	sortProblems(r.Warnings)
	if ck.errors.total > len(r.Errors) {
		r.ErrorCount = ck.errors.total
	}
	if warns.total > len(r.Warnings) {
		r.WarningCount = warns.total
	}
	r.Valid = ck.errors.total == 0
	return r
}
