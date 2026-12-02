package graph

import (
	"fmt"
	"sort"
	"strings"
)

// Owning team of a repo (repo nodes, see docs/owners.md): who a finding in
// the repo is routed to. Each source gop knows records its candidate in its
// own attr; ResolveOwners picks the first source, in a configurable order,
// that names a team and writes it to owner_team with owner_source. A repo no
// source names has no owner_team: gop never guesses one.
const (
	// AttrOwnerTeam is the owning team, as the source wrote it: a team slug
	// or org/slug from a mapping file or custom property, or the @org/team
	// (or @user) of the CODEOWNERS default rule without the leading @.
	AttrOwnerTeam = "owner_team"
	// AttrOwnerSource is the source of owner_team: supplied |
	// custom_property | codeowners.
	AttrOwnerSource = "owner_source"
	// Candidates, one per source.
	AttrOwnerSupplied       = "owner_supplied"        // from gop enrich --owners (evidence supplied)
	AttrOwnerCustomProperty = "owner_custom_property" // from the repository custom property gop collect --owner-property names
	AttrOwnerCodeowners     = "owner_codeowners"      // the first owner of the CODEOWNERS rule for * (or else .github/workflows/)
)

// Owner sources, the values of owner_source.
const (
	OwnerSupplied       = "supplied"
	OwnerCustomProperty = "custom_property"
	OwnerCodeowners     = "codeowners"
)

// FactOwnerProperty is the coverage fact of an org whose repository custom
// property values the token cannot read: one entry per org, never per repo.
const FactOwnerProperty = "owner_custom_property"

// DefaultOwnerOrder is the order ResolveOwners tries the sources in: a
// mapping file the user supplied overrides the custom property, which
// overrides CODEOWNERS.
var DefaultOwnerOrder = []string{OwnerSupplied, OwnerCustomProperty, OwnerCodeowners}

var ownerSourceAttr = map[string]string{
	OwnerSupplied:       AttrOwnerSupplied,
	OwnerCustomProperty: AttrOwnerCustomProperty,
	OwnerCodeowners:     AttrOwnerCodeowners,
}

// ParseOwnerOrder parses a comma list of owner sources (an empty string is
// DefaultOwnerOrder). Every source must be known and listed once; a source
// left out is not used.
func ParseOwnerOrder(s string) ([]string, error) {
	if strings.TrimSpace(s) == "" {
		return DefaultOwnerOrder, nil
	}
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if _, ok := ownerSourceAttr[f]; !ok {
			return nil, fmt.Errorf("unknown owner source %q (want %s)", f, strings.Join(DefaultOwnerOrder, ", "))
		}
		if seen[f] {
			return nil, fmt.Errorf("owner source %q listed twice", f)
		}
		seen[f] = true
		out = append(out, f)
	}
	return out, nil
}

// ResolveOwner sets owner_team and owner_source on one repo node from its
// candidates, trying the sources in order (nil: DefaultOwnerOrder). With no
// candidate it removes both. The owner_team attr evidence is supplied for a
// mapping file and the node's own for the others.
func ResolveOwner(n *Node, order []string) {
	if n.Kind != KindRepo {
		return
	}
	if order == nil {
		order = DefaultOwnerOrder
	}
	delete(n.Attrs, AttrOwnerTeam)
	delete(n.Attrs, AttrOwnerSource)
	if n.AttrEvidence != nil {
		delete(n.AttrEvidence, AttrOwnerTeam)
		delete(n.AttrEvidence, AttrOwnerSource)
	}
	for _, src := range order {
		v := n.Attrs[ownerSourceAttr[src]]
		if v == "" {
			continue
		}
		if n.Attrs == nil {
			n.Attrs = map[string]string{}
		}
		n.Attrs[AttrOwnerTeam] = v
		n.Attrs[AttrOwnerSource] = src
		if ev, ok := n.AttrEvidence[ownerSourceAttr[src]]; ok {
			n.AttrEvidence[AttrOwnerTeam] = ev
			n.AttrEvidence[AttrOwnerSource] = ev
		}
		return
	}
}

// ResolveOwners runs ResolveOwner on every repo node of g and returns how
// many repos got an owner from each source.
func ResolveOwners(g *Graph, order []string) map[string]int {
	counts := map[string]int{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Kind != KindRepo {
			continue
		}
		ResolveOwner(n, order)
		if s := n.Attrs[AttrOwnerSource]; s != "" {
			counts[s]++
		}
	}
	return counts
}

// RepoIDOf returns the repo node ID "repo:O/R" of a repo, workflow, secret,
// oidc or runner ID scoped to one repo, or "" when the ID is not repo-scoped.
func RepoIDOf(id string) string {
	prefix, rest, ok := strings.Cut(id, ":")
	if !ok {
		return ""
	}
	switch prefix {
	case "repo", "workflow", "secret", "oidc", "runner":
	default:
		return ""
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	name := parts[1]
	if i := strings.IndexAny(name, ":@"); i >= 0 {
		name = name[:i]
	}
	return "repo:" + parts[0] + "/" + name
}

// Owner is the owning team of a repo and where it came from.
type Owner struct {
	Team   string `json:"team"`
	Source string `json:"source"`
}

// RepoOwner returns the owner of the repo that id belongs to (RepoIDOf),
// false when the repo has none.
func (ix *Index) RepoOwner(id string) (Owner, bool) {
	rid := RepoIDOf(id)
	if rid == "" {
		return Owner{}, false
	}
	n, ok := ix.Node(rid)
	if !ok || n.Attrs[AttrOwnerTeam] == "" {
		return Owner{}, false
	}
	return Owner{Team: n.Attrs[AttrOwnerTeam], Source: n.Attrs[AttrOwnerSource]}, true
}

// OwnerTeams lists the distinct owner_team values of the graph's repos, sorted.
func OwnerTeams(g *Graph) []string {
	set := map[string]bool{}
	for _, n := range g.Nodes {
		if n.Kind == KindRepo && n.Attrs[AttrOwnerTeam] != "" {
			set[n.Attrs[AttrOwnerTeam]] = true
		}
	}
	out := make([]string, 0, len(set))
	for t := range set {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}
