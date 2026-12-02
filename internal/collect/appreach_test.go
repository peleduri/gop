package collect

import (
	"context"
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
)

// appReachFake plants the App reach fixtures of issue 247 on the synthetic
// enterprise: the default in-house App on all repositories of acme-app (owned
// by acme-app), and in acme-actions a vendor App on selected repositories
// whose list is readable, a vendor App on selected repositories whose list is
// not, a personally owned App with contents write on all repositories and a
// suspended App. acme-legacy refuses the listing (the token is not an owner).
func appReachFake(t *testing.T) *fakeGitHub {
	f := newFakeGitHub(t)
	f.installs["acme-actions"] = []map[string]any{
		{"id": 701, "app_id": 81, "app_slug": "acme-lint", "repository_selection": "selected",
			"permissions": map[string]any{"contents": "read", "checks": "write"}},
		{"id": 702, "app_id": 82, "app_slug": "acme-scan", "repository_selection": "selected",
			"permissions": map[string]any{"contents": "read"}},
		{"id": 703, "app_id": 83, "app_slug": "alice-helper", "repository_selection": "all",
			"permissions": map[string]any{"contents": "write", "metadata": "read"}},
		{"id": 704, "app_id": 84, "app_slug": "acme-old", "repository_selection": "all", "suspended_at": "2026-01-02T03:04:05Z",
			"permissions": map[string]any{"contents": "write"}},
		{"id": 705, "app_id": 85, "app_slug": "acme-notify", "repository_selection": "all",
			"permissions": map[string]any{"issues": "write"}},
	}
	f.appOwners["acme-lint"] = [2]string{"acme-vendor", "Organization"}
	f.appOwners["acme-scan"] = [2]string{"acme-vendor", "Organization"}
	f.appOwners["alice-helper"] = [2]string{"alice", "User"}
	f.appOwners["acme-old"] = [2]string{"acme", "Enterprise"}
	// acme-notify's owner is not readable (a private App): unknown.
	f.installRepos[701] = []string{"acme-actions/deploy"}
	return f
}

func TestAppReachCollect(t *testing.T) {
	f := appReachFake(t)
	ix := collectMode(t, f, false)

	for id, want := range map[string]map[string]string{
		"identity:acme-ai-reviewer[bot]": {graph.AttrAppOwner: "acme-app", graph.AttrAppOwnerType: "Organization", graph.AttrAppOwnerClass: graph.AppOwnerInHouse},
		"identity:acme-lint[bot]":        {graph.AttrAppOwner: "acme-vendor", graph.AttrAppOwnerClass: graph.AppOwnerVendor},
		"identity:alice-helper[bot]":     {graph.AttrAppOwner: "alice", graph.AttrAppOwnerType: "User", graph.AttrAppOwnerClass: graph.AppOwnerPersonal},
		"identity:acme-old[bot]":         {graph.AttrAppOwnerClass: graph.AppOwnerInHouse, graph.AttrAppSuspended: "acme-actions"},
		"identity:acme-notify[bot]":      {graph.AttrAppOwner: "unknown", graph.AttrAppOwnerClass: graph.AppOwnerUnknown},
	} {
		wantAttrs(t, id, ix.node(t, id), want)
	}
	if ev := ix.node(t, "identity:acme-notify[bot]").AttrEvidence[graph.AttrAppOwnerClass]; ev != graph.NotVisible {
		t.Errorf("unknown owner class evidence = %s, want not_visible", ev)
	}
	if _, ok := hasCoverage(ix.g, "identity:acme-notify[bot]", graph.FactAppOwner); !ok {
		t.Error("no app_owner coverage for the App whose owner is not readable")
	}

	// All repositories: one live edge to the org.
	e := ix.mustEdge(t, "identity:acme-ai-reviewer[bot]", "org:acme-app", graph.CanRead)
	if e.Evidence != graph.Live || e.SourceAPI != srcAppInstallations {
		t.Errorf("in-house all: evidence %s source %s", e.Evidence, e.SourceAPI)
	}
	wantEdgeAttrs(t, "in-house", e, map[string]string{graph.AttrVia: graph.ViaAppInstall, attrPermission: "write", graph.AttrAppRepos: "all"})
	p := ix.mustEdge(t, "identity:alice-helper[bot]", "org:acme-actions", graph.CanRead)
	wantEdgeAttrs(t, "personal", p, map[string]string{attrPermission: "write", graph.AttrAppRepos: "all"})
	ix.mustEdge(t, "identity:alice-helper[bot]", "repo:acme-actions/deploy", graph.CanPush)

	// Selected, list readable: live edges to the listed repos only.
	l := ix.mustEdge(t, "identity:acme-lint[bot]", "repo:acme-actions/deploy", graph.CanRead)
	if l.Evidence != graph.Live || l.SourceAPI != srcAppInstallRepos {
		t.Errorf("vendor listed: evidence %s source %s", l.Evidence, l.SourceAPI)
	}
	wantEdgeAttrs(t, "vendor listed", l, map[string]string{attrPermission: "read", graph.AttrAppRepos: "selected"})
	ix.noEdge(t, "identity:acme-lint[bot]", "repo:acme-actions/setup", graph.CanRead)
	ix.noEdge(t, "identity:acme-lint[bot]", "org:acme-actions", graph.CanRead)

	// Selected, list refused: one not_visible edge to the org with a reason and coverage.
	s := ix.mustEdge(t, "identity:acme-scan[bot]", "org:acme-actions", graph.CanRead)
	if s.Evidence != graph.NotVisible || s.Attrs[graph.AttrReason] == "" {
		t.Errorf("vendor hidden: evidence %s attrs %v", s.Evidence, s.Attrs)
	}
	if c, ok := hasCoverage(ix.g, "org:acme-actions", graph.FactAppRead); !ok || !strings.Contains(c.Reason, "acme-scan") || strings.Contains(c.Reason, "acme-lint") {
		t.Errorf("can_read coverage = %+v, %v", c, ok)
	}

	// Suspended and contents-less installations reach nothing.
	for _, app := range []string{"identity:acme-old[bot]", "identity:acme-notify[bot]"} {
		ix.noEdge(t, app, "org:acme-actions", graph.CanRead)
		ix.noEdge(t, app, "repo:acme-actions/deploy", graph.CanPush)
	}

	gi := graph.NewIndex(ix.g)
	byOrg := map[string]graph.OrgAppReach{}
	for _, r := range gi.AppReach() {
		byOrg[r.Org] = r
	}
	if r := byOrg["org:acme-app"]; !r.Visible || r.ReadAll != (graph.AppClassCounts{InHouse: 1}) || r.WriteAll != (graph.AppClassCounts{InHouse: 1}) {
		t.Errorf("acme-app reach = %+v", r)
	}
	if r := byOrg["org:acme-actions"]; !r.Visible || r.ReadAll != (graph.AppClassCounts{Personal: 1}) || r.WriteAll != (graph.AppClassCounts{Personal: 1}) ||
		r.Selected != 2 || r.SelectedNotVisible != 1 || r.Suspended != 1 {
		t.Errorf("acme-actions reach = %+v", r)
	}
	if r, ok := byOrg["org:acme-legacy"]; !ok || r.Visible {
		t.Errorf("acme-legacy (listing refused) reach = %+v, %v; want present and not visible", r, ok)
	}

	rd := gi.WhoCanRead("repo:acme-actions/deploy")
	apps := map[string]graph.Reader{}
	for _, a := range rd.Apps() {
		apps[a.ID] = a
	}
	if a := apps["identity:acme-lint[bot]"]; a.Evidence != graph.Live || a.OwnerClass != graph.AppOwnerVendor {
		t.Errorf("lint reader = %+v", a)
	}
	if a := apps["identity:alice-helper[bot]"]; a.Evidence != graph.Live || a.OwnerClass != graph.AppOwnerPersonal || a.Permission != "write" {
		t.Errorf("personal reader = %+v", a)
	}
	if a := apps["identity:acme-scan[bot]"]; a.Evidence != graph.NotVisible {
		t.Errorf("hidden reader = %+v", a)
	}
	if _, ok := apps["identity:acme-old[bot]"]; ok {
		t.Error("suspended App listed as a reader")
	}
	// CAN_READ never makes code run: a read-only App has no reach.
	if r := gi.Reach("identity:acme-lint[bot]", graph.Options{}); len(r.Confirmed.Repos)+len(r.Possible.Repos) != 0 {
		t.Errorf("read-only App reach %v %v", r.Confirmed.Repos, r.Possible.Repos)
	}
}

// TestAppReachSelectedListed: a token that can list an installation's
// selected repositories turns the App's CAN_PUSH into live edges to those
// repositories only, with no coverage entry.
func TestAppReachSelectedListed(t *testing.T) {
	f := newFakeGitHub(t)
	f.installs["acme-actions"] = []map[string]any{{"id": 601, "app_id": 77, "app_slug": "acme-deploy", "repository_selection": "selected",
		"permissions": map[string]any{"contents": "write"}}}
	f.installRepos[601] = []string{"acme-actions/setup", "elsewhere/not-collected"}
	ix := collectMode(t, f, false)
	e := ix.mustEdge(t, "identity:acme-deploy[bot]", "repo:acme-actions/setup", graph.CanPush)
	if e.Evidence != graph.Live || e.SourceAPI != srcAppInstallRepos {
		t.Errorf("listed push: evidence %s source %s", e.Evidence, e.SourceAPI)
	}
	ix.noEdge(t, "identity:acme-deploy[bot]", "repo:acme-actions/deploy", graph.CanPush)
	if _, ok := hasCoverage(ix.g, "org:acme-actions", graph.FactAppPush); ok {
		t.Error("coverage for a listed installation")
	}
	if _, ok := hasCoverage(ix.g, "org:acme-actions", graph.FactAppRead); ok {
		t.Error("can_read coverage for a listed installation")
	}
}

// TestAppReachAppMode: in App mode gop never asks for an installation's
// selected repositories (GitHub lists them only to the App's own tokens):
// the edge stays not_visible.
func TestAppReachAppMode(t *testing.T) {
	f, c, _ := appFake(t, nil)
	f.installs["acme-app"] = append(f.installs["acme-app"], map[string]any{"id": 801, "app_id": 91, "app_slug": "acme-scan",
		"repository_selection": "selected", "permissions": map[string]any{"contents": "read"}})
	f.installRepos[801] = []string{"acme-app/web"}
	g, err := Collect(context.Background(), appConfig(c, t, "acme-app"))
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	for _, req := range f.app.allRequests() {
		if strings.Contains(req, "/user/installations/") {
			t.Errorf("App mode asked for an installation's repositories: %s", req)
		}
	}
	ix := newIndex(g)
	e := ix.mustEdge(t, "identity:acme-scan[bot]", "org:acme-app", graph.CanRead)
	if e.Evidence != graph.NotVisible {
		t.Errorf("App mode selected: evidence %s, want not_visible", e.Evidence)
	}
	ix.noEdge(t, "identity:acme-scan[bot]", "repo:acme-app/web", graph.CanRead)
}

func TestClassifyAppOwner(t *testing.T) {
	ours := func(l string) bool { return l == "acme" || l == "acme-app" }
	for _, c := range []struct{ login, typ, want string }{
		{"acme-app", "Organization", graph.AppOwnerInHouse},
		{"acme", "Enterprise", graph.AppOwnerInHouse},
		{"acme-vendor", "Organization", graph.AppOwnerVendor},
		{"alice", "User", graph.AppOwnerPersonal},
		{"acme-app", "User", graph.AppOwnerPersonal},
		{"", "", graph.AppOwnerUnknown},
	} {
		if got := graph.ClassifyAppOwner(c.login, c.typ, ours); got != c.want {
			t.Errorf("ClassifyAppOwner(%q, %q) = %s, want %s", c.login, c.typ, got, c.want)
		}
	}
}
