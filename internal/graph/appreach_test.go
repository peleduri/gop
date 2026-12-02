package graph

import (
	"testing"
)

// appReachGraph is a synthetic graph with the App reach fixtures: an
// in-house App on all repositories of acme-app, a vendor App on one
// selected repo, a personally owned App with write on all repositories, a
// vendor App whose selected list is not visible, a suspended App, and
// acme-legacy whose installations are not visible.
func appReachGraph() *Graph {
	app := func(slug, class string, extra map[string]string) Node {
		a := map[string]string{AttrAppSlug: slug, AttrAppOwnerClass: class}
		for k, v := range extra {
			a[k] = v
		}
		return Node{ID: "identity:" + slug + "[bot]", Kind: KindIdentity, Name: slug + "[bot]", Evidence: Live, Attrs: a}
	}
	read := func(from, to string, ev Evidence, perm, repos string) Edge {
		return Edge{From: from, To: to, Kind: CanRead, Evidence: ev, SourceAPI: "rest:GET /orgs/{org}/installations",
			Attrs: map[string]string{AttrVia: ViaAppInstall, "permission": perm, AttrAppRepos: repos}}
	}
	return &Graph{Schema: SchemaVersion, Enterprise: "acme", Nodes: []Node{
		{ID: "enterprise:acme", Kind: KindEnterprise, Name: "acme", Evidence: Live},
		{ID: "org:acme-app", Kind: KindOrg, Name: "acme-app", Evidence: Live, Attrs: map[string]string{AttrAppInstallations: "5", AttrDefaultPerm: "read"}},
		{ID: "org:acme-legacy", Kind: KindOrg, Name: "acme-legacy", Evidence: Live, Attrs: map[string]string{AttrAppInstallations: "unknown"},
			AttrEvidence: map[string]Evidence{AttrAppInstallations: NotVisible}},
		{ID: "repo:acme-app/web", Kind: KindRepo, Name: "acme-app/web", Evidence: Live, Attrs: map[string]string{AttrVisibility: "internal"}},
		{ID: "repo:acme-app/api", Kind: KindRepo, Name: "acme-app/api", Evidence: Live, Attrs: map[string]string{AttrVisibility: "private"}},
		{ID: "identity:alice", Kind: KindIdentity, Name: "alice", Evidence: Live},
		{ID: "team:acme-app/core", Kind: KindIdentity, Name: "core", Evidence: Live},
		app("acme-ci", AppOwnerInHouse, nil),
		app("acme-lint", AppOwnerVendor, nil),
		app("alice-helper", AppOwnerPersonal, nil),
		app("acme-scan", AppOwnerVendor, nil),
		app("acme-old", AppOwnerInHouse, map[string]string{AttrAppSuspended: "acme-app"}),
	}, Edges: []Edge{
		{From: "identity:alice", To: "repo:acme-app/web", Kind: CanPush, Evidence: Live, Attrs: map[string]string{AttrVia: ViaDirect, "permission": "admin"}},
		{From: "team:acme-app/core", To: "repo:acme-app/web", Kind: CanPush, Evidence: Live, Attrs: map[string]string{AttrVia: ViaTeam, "permission": "write"}},
		read("identity:acme-ci[bot]", "org:acme-app", Live, "read", "all"),
		read("identity:alice-helper[bot]", "org:acme-app", Live, "write", "all"),
		read("identity:acme-lint[bot]", "repo:acme-app/web", Live, "read", "selected"),
		read("identity:acme-scan[bot]", "org:acme-app", NotVisible, "read", "selected"),
	}}
}

func TestAppReach(t *testing.T) {
	ix := NewIndex(appReachGraph())
	got := ix.AppReach()
	if len(got) != 2 {
		t.Fatalf("AppReach = %+v, want 2 orgs", got)
	}
	app, legacy := got[0], got[1]
	if app.Org != "org:acme-app" || !app.Visible || app.ReadAll != (AppClassCounts{InHouse: 1, Personal: 1}) ||
		app.WriteAll != (AppClassCounts{Personal: 1}) || app.Selected != 2 || app.SelectedNotVisible != 1 || app.Suspended != 1 {
		t.Errorf("acme-app = %+v", app)
	}
	if len(app.AllApps) != 2 || app.AllApps[0].Slug != "alice-helper" || app.AllApps[0].Permission != "write" {
		t.Errorf("all apps = %+v, want the personally owned App first", app.AllApps)
	}
	if legacy.Org != "org:acme-legacy" || legacy.Visible || legacy.ReadAll.Total() != 0 {
		t.Errorf("acme-legacy = %+v", legacy)
	}
	if s := app.ReadAll.Split(); s != "1 in-house, 1 personally owned" {
		t.Errorf("Split = %q", s)
	}
}

func TestWhoCanRead(t *testing.T) {
	ix := NewIndex(appReachGraph())
	r := ix.WhoCanRead("repo:acme-app/web")
	want := []struct {
		id, kind, via string
		ev            Evidence
	}{
		{"enterprise:acme", ReaderEnterprise, "internal", Live},
		{"members:acme-app", ReaderMembers, ViaDefaultPerm, Inferred},
		{"team:acme-app/core", ReaderTeam, ViaTeam, Live},
		{"identity:alice", ReaderPerson, ViaDirect, Live},
		{"identity:acme-ci[bot]", ReaderApp, ViaAppInstall, Live},
		{"identity:acme-lint[bot]", ReaderApp, ViaAppInstall, Live},
		{"identity:acme-scan[bot]", ReaderApp, ViaAppInstall, NotVisible},
		{"identity:alice-helper[bot]", ReaderApp, ViaAppInstall, Live},
	}
	if len(r.Readers) != len(want) {
		t.Fatalf("readers = %+v", r.Readers)
	}
	for i, w := range want {
		g := r.Readers[i]
		if g.ID != w.id || g.Kind != w.kind || g.Via != w.via || g.Evidence != w.ev {
			t.Errorf("reader %d = %+v, want %+v", i, g, w)
		}
	}
	if r.Confirmed != 7 || r.Possible != 1 {
		t.Errorf("confirmed %d possible %d", r.Confirmed, r.Possible)
	}
	if a := r.Apps(); len(a) != 4 || a[3].OwnerClass != AppOwnerPersonal {
		t.Errorf("apps = %+v", a)
	}
	// A repo the vendor App was not selected for: no live edge from it.
	for _, a := range ix.WhoCanRead("repo:acme-app/api").Apps() {
		if a.ID == "identity:acme-lint[bot]" {
			t.Error("acme-lint reads a repo it was not selected for")
		}
	}
	// CAN_READ never adds reach.
	if rr := ix.Reach("identity:alice-helper[bot]", Options{}); len(rr.Confirmed.Repos)+len(rr.Possible.Repos) != 0 {
		t.Errorf("CAN_READ gave reach: %v %v", rr.Confirmed.Repos, rr.Possible.Repos)
	}
}
