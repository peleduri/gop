package graph

import (
	"slices"
	"testing"
)

func TestParseOwnerOrder(t *testing.T) {
	if got, err := ParseOwnerOrder(""); err != nil || !slices.Equal(got, DefaultOwnerOrder) {
		t.Errorf("default = %v, %v", got, err)
	}
	if got, err := ParseOwnerOrder("codeowners, supplied"); err != nil || !slices.Equal(got, []string{OwnerCodeowners, OwnerSupplied}) {
		t.Errorf("custom = %v, %v", got, err)
	}
	for _, bad := range []string{"guess", "supplied,supplied", "supplied,"} {
		if _, err := ParseOwnerOrder(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestResolveOwner(t *testing.T) {
	n := Node{ID: "repo:acme-app/web", Kind: KindRepo, Evidence: Live, Attrs: map[string]string{
		AttrOwnerCodeowners: "acme-app/web-owners", AttrOwnerCustomProperty: "frontend", AttrOwnerSupplied: "web-team"},
		AttrEvidence: map[string]Evidence{AttrOwnerSupplied: Supplied}}
	ResolveOwner(&n, nil)
	if n.Attrs[AttrOwnerTeam] != "web-team" || n.Attrs[AttrOwnerSource] != OwnerSupplied || n.AttrEvidence[AttrOwnerTeam] != Supplied {
		t.Errorf("default order: %v %v", n.Attrs, n.AttrEvidence)
	}
	ResolveOwner(&n, []string{OwnerCodeowners, OwnerSupplied})
	if n.Attrs[AttrOwnerTeam] != "acme-app/web-owners" || n.Attrs[AttrOwnerSource] != OwnerCodeowners {
		t.Errorf("codeowners first: %v", n.Attrs)
	}
	if _, ok := n.AttrEvidence[AttrOwnerTeam]; ok {
		t.Errorf("codeowners owner keeps supplied evidence: %v", n.AttrEvidence)
	}
	none := Node{ID: "repo:acme-app/api", Kind: KindRepo, Attrs: map[string]string{AttrOwnerTeam: "stale", AttrOwnerSource: OwnerSupplied}}
	ResolveOwner(&none, nil)
	if _, ok := none.Attrs[AttrOwnerTeam]; ok {
		t.Errorf("owner kept without a candidate: %v", none.Attrs)
	}
}

func TestRepoIDOf(t *testing.T) {
	for id, want := range map[string]string{
		"repo:acme-app/web": "repo:acme-app/web",
		"workflow:acme-app/web/.github/workflows/ci.yml": "repo:acme-app/web",
		"secret:acme-app/billing":                        "repo:acme-app/billing",
		"oidc:acme-app/web":                              "repo:acme-app/web",
		"org:acme-app":                                   "",
		"action:acme-actions/deploy@main":                "",
		"repo:acme-app":                                  "",
	} {
		if got := RepoIDOf(id); got != want {
			t.Errorf("RepoIDOf(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestRepoOwnerAndTeams(t *testing.T) {
	g := &Graph{Nodes: []Node{
		{ID: "repo:acme-app/web", Kind: KindRepo, Attrs: map[string]string{AttrOwnerTeam: "frontend", AttrOwnerSource: OwnerCustomProperty}},
		{ID: "repo:acme-app/api", Kind: KindRepo, Attrs: map[string]string{AttrOwnerTeam: "backend", AttrOwnerSource: OwnerCodeowners}},
		{ID: "repo:acme-app/docs", Kind: KindRepo},
	}}
	ix := NewIndex(g)
	if o, ok := ix.RepoOwner("workflow:acme-app/web/.github/workflows/ci.yml"); !ok || o.Team != "frontend" || o.Source != OwnerCustomProperty {
		t.Errorf("web owner = %+v %v", o, ok)
	}
	if _, ok := ix.RepoOwner("repo:acme-app/docs"); ok {
		t.Error("docs has an owner")
	}
	if got := OwnerTeams(g); !slices.Equal(got, []string{"backend", "frontend"}) {
		t.Errorf("OwnerTeams = %v", got)
	}
}
