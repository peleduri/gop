package ownermap

import (
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
)

func TestReadFileCSVAndYAML(t *testing.T) {
	for _, p := range []string{"../../testdata/owners/teams.csv", "../../testdata/owners/teams.yaml"} {
		m, err := ReadFile(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if len(m.Rules) != 4 {
			t.Fatalf("%s: %d rules", p, len(m.Rules))
		}
		for full, want := range map[string]string{
			"acme-app/web": "acme-app/frontend", "acme-app/billing": "payments", "ACME-APP/Billing": "payments",
			"acme-actions/deploy": "platform", "acme-app/api": "",
		} {
			if got, _ := m.Team(full); got != want {
				t.Errorf("%s: Team(%q) = %q, want %q", p, full, got, want)
			}
		}
	}
}

func TestParseFirstMatchWins(t *testing.T) {
	m, err := ParseCSV([]byte("acme-app/web,first\nacme-app/*,second\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Team("acme-app/web"); got != "first" {
		t.Errorf("web = %q", got)
	}
	if got, _ := m.Team("acme-app/api"); got != "second" {
		t.Errorf("api = %q", got)
	}
}

func TestParseErrors(t *testing.T) {
	for _, in := range []string{
		"",                        // no lines
		"acme-app/web\n",          // one field
		"acme-app/web,a,b\n",      // three fields
		"web,team\n",              // no org
		"acme-app/web/x,team\n",   // too deep
		"acme-app/[,team\n",       // bad glob
		"acme-app/web,bad team\n", // space in team
		"acme-app/web,<script>\n", // markup
		"acme-app/web,\x1b[31m\n", // control
	} {
		if _, err := ParseCSV([]byte(in)); err == nil {
			t.Errorf("%q: no error", in)
		}
	}
	if _, err := ParseYAML([]byte("owners:\n  - repo: web\n    team: x\n")); err == nil {
		t.Error("yaml: no error for a glob without org")
	}
}

func TestApply(t *testing.T) {
	g := &graph.Graph{Nodes: []graph.Node{
		{ID: "repo:acme-app/web", Kind: graph.KindRepo, Evidence: graph.Live, Attrs: map[string]string{graph.AttrOwnerCustomProperty: "frontend"}},
		{ID: "repo:acme-app/api", Kind: graph.KindRepo, Evidence: graph.Live, Attrs: map[string]string{graph.AttrOwnerCodeowners: "acme-app/core"}},
		{ID: "repo:acme-app/docs", Kind: graph.KindRepo, Evidence: graph.Live},
		{ID: "org:acme-app", Kind: graph.KindOrg, Evidence: graph.Live},
	}}
	m, err := ParseCSV([]byte("acme-app/web,web-team\nacme-legacy/*,old\n"))
	if err != nil {
		t.Fatal(err)
	}
	st := Apply(g, m, nil)
	if st.Repos != 3 || st.Matched != 1 || len(st.Unused) != 1 || !strings.HasPrefix(st.Unused[0].Glob, "acme-legacy") {
		t.Errorf("stats = %+v", st)
	}
	if st.Owners[graph.OwnerSupplied] != 1 || st.Owners[graph.OwnerCodeowners] != 1 {
		t.Errorf("owners = %v", st.Owners)
	}
	web := g.Nodes[0]
	if web.Attrs[graph.AttrOwnerTeam] != "web-team" || web.AttrEvidence[graph.AttrOwnerSupplied] != graph.Supplied {
		t.Errorf("web = %v %v", web.Attrs, web.AttrEvidence)
	}
	if _, ok := g.Nodes[2].Attrs[graph.AttrOwnerTeam]; ok {
		t.Error("docs got an owner")
	}
	// A second mapping replaces the first.
	m2, _ := ParseCSV([]byte("acme-app/docs,docs-team\n"))
	Apply(g, m2, nil)
	if g.Nodes[0].Attrs[graph.AttrOwnerTeam] != "frontend" || g.Nodes[2].Attrs[graph.AttrOwnerTeam] != "docs-team" {
		t.Errorf("after re-apply: web %v docs %v", g.Nodes[0].Attrs, g.Nodes[2].Attrs)
	}
}
