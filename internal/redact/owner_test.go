package redact

import (
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/ownermap"
	"github.com/peleduri/gop/internal/schema"
)

func TestOwnerAttrsRenamed(t *testing.T) {
	g := enrichedAcme(t)
	for i := range g.Nodes {
		switch g.Nodes[i].ID {
		case "repo:acme-app/api":
			g.Nodes[i].Attrs[graph.AttrOwnerCodeowners] = "alice"
		case "repo:acme-app/gateway":
			g.Nodes[i].Attrs[graph.AttrOwnerCustomProperty] = "paymentsquad"
		}
	}
	m, err := ownermap.ParseCSV([]byte("acme-app/web,acme-app/frontendcrew\n"))
	if err != nil {
		t.Fatal(err)
	}
	ownermap.Apply(g, m, nil)
	res := redact(t, g, "salt-one")
	out := strings.ToLower(string(marshal(t, res.Graph)))
	for _, name := range []string{"frontendcrew", "paymentsquad", "alice", "acme-app"} {
		if strings.Contains(out, name) {
			t.Errorf("redacted graph contains %q", name)
		}
	}
	sources := map[string]bool{}
	for _, n := range res.Graph.Nodes {
		if n.Attrs[graph.AttrOwnerTeam] != "" {
			sources[n.Attrs[graph.AttrOwnerSource]] = true
		}
	}
	for _, s := range []string{graph.OwnerSupplied, graph.OwnerCustomProperty, graph.OwnerCodeowners} {
		if !sources[s] {
			t.Errorf("no redacted owner from %s: %v", s, sources)
		}
	}
	if v, err := schema.Validate(marshal(t, res.Graph)); err != nil || !v.Valid {
		t.Errorf("validate: %v %+v", err, v)
	}
}
