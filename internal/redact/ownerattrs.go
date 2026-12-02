package redact

import (
	"strings"

	"github.com/peleduri/gop/internal/graph"
)

// Owning team of a repo (graph/ownerteam.go): team names are renamed like
// teams (org/slug keeps a renamed org), a CODEOWNERS user like a user, and
// the source is gop's vocabulary.
func init() {
	for _, k := range []string{graph.AttrOwnerTeam, graph.AttrOwnerSource, graph.AttrOwnerSupplied,
		graph.AttrOwnerCustomProperty, graph.AttrOwnerCodeowners} {
		DefaultAttrs[k] = true
	}
	policies[graph.AttrOwnerSource] = enum(graph.OwnerSupplied, graph.OwnerCustomProperty, graph.OwnerCodeowners)
	policies[graph.AttrOwnerSupplied] = ownerTeamAttr(false)
	policies[graph.AttrOwnerCustomProperty] = ownerTeamAttr(false)
	policies[graph.AttrOwnerCodeowners] = ownerTeamAttr(true)
	policies[graph.AttrOwnerTeam] = func(r *redactor, c attrCtx, v string) (string, bool, bool) {
		user := c.node != nil && c.node.Attrs[graph.AttrOwnerSource] == graph.OwnerCodeowners
		return ownerTeamAttr(user)(r, c, v)
	}
}

// ownerTeamAttr renames an owner value: org/slug as a team of that org, a
// bare name as a user when it came from CODEOWNERS (an @user owner) and as
// a team without an org otherwise.
func ownerTeamAttr(user bool) policy {
	return func(r *redactor, _ attrCtx, v string) (string, bool, bool) {
		if o, slug, ok := strings.Cut(v, "/"); ok && o != "" && slug != "" {
			return r.owner(o) + "/" + r.team(o, slug), false, true
		}
		if user {
			return r.user(v), false, true
		}
		return r.team("", v), false, true
	}
}
