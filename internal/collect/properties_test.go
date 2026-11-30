package collect

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/ownermap"
	"github.com/peleduri/gop/internal/schema"
)

// collectOwners runs Collect with --owner-property team and checks the graph
// validates cleanly.
func collectOwners(t *testing.T, f *fakeGitHub) *index {
	t.Helper()
	g, err := Collect(context.Background(), Config{Enterprise: "acme", Client: f.client(t), OwnerProperty: "team"})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	var buf bytes.Buffer
	if err := WriteGraph(&buf, g); err != nil {
		t.Fatal(err)
	}
	r, err := schema.Validate(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !r.Valid || len(r.Warnings) > 0 {
		t.Fatalf("graph does not validate cleanly: errors %v warnings %v", r.Errors, r.Warnings)
	}
	return newIndex(g)
}

// ownerFake plants owner properties on 3 orgs and CODEOWNERS on two repos.
func teamFake(t *testing.T) *fakeGitHub {
	f := newFakeGitHub(t)
	f.props = map[string]map[string]any{
		"acme-app":     {"web": "frontend", "api": "backend", "worker": []any{"platform", "ops"}},
		"acme-actions": {"deploy": "platform"},
		"acme-secure":  {"vault-proxy": "security"},
	}
	f.extraFiles["acme-app/web/.github/CODEOWNERS"] = "* @acme-app/web-owners\n"
	f.extraFiles["acme-app/billing/.github/CODEOWNERS"] = "*.md @alice\n* @carol @acme-app/payments\n"
	return f
}

func wantOwner(t *testing.T, ix *index, repo, team, source string) {
	t.Helper()
	n := ix.node(t, repo)
	if n.Attrs[graph.AttrOwnerTeam] != team || n.Attrs[graph.AttrOwnerSource] != source {
		t.Errorf("%s: owner %q from %q, want %q from %q", repo, n.Attrs[graph.AttrOwnerTeam], n.Attrs[graph.AttrOwnerSource], team, source)
	}
}

func TestOwnerProperty(t *testing.T) {
	f := teamFake(t)
	ix := collectOwners(t, f)
	wantOwner(t, ix, "repo:acme-app/web", "frontend", graph.OwnerCustomProperty)
	wantOwner(t, ix, "repo:acme-app/api", "backend", graph.OwnerCustomProperty)
	wantOwner(t, ix, "repo:acme-app/worker", "platform", graph.OwnerCustomProperty) // first value of a multi-select
	wantOwner(t, ix, "repo:acme-actions/deploy", "platform", graph.OwnerCustomProperty)
	wantOwner(t, ix, "repo:acme-secure/vault-proxy", "security", graph.OwnerCustomProperty)
	// CODEOWNERS fills the rest: the * rule's first team, not the user.
	wantOwner(t, ix, "repo:acme-app/billing", "acme-app/payments", graph.OwnerCodeowners)
	if got := ix.node(t, "repo:acme-app/web").Attrs[graph.AttrOwnerCodeowners]; got != "acme-app/web-owners" {
		t.Errorf("web owner_codeowners = %q", got)
	}
	// No source: no owner, never a guess.
	for _, r := range []string{"repo:acme-app/mobile", "repo:acme-secure/vendor-mirror", "repo:acme-actions/setup"} {
		wantOwner(t, ix, r, "", "")
	}
	// One request per org: every org has fewer than 100 repos.
	for _, org := range []string{"acme-app", "acme-actions", "acme-secure"} {
		if n := f.hitCount("/orgs/" + org + "/properties/values?per_page=100"); n != 1 {
			t.Errorf("%s: %d property requests, want 1", org, n)
		}
	}
	for k := range f.hits {
		if strings.Contains(k, "/properties/values") && strings.Contains(k, "page=2") {
			t.Errorf("unexpected second page: %s", k)
		}
	}
	if _, ok := hasCoverage(ix.g, "org:acme-app", graph.FactOwnerProperty); ok {
		t.Error("coverage entry for a readable org")
	}

	// A mapping file overrides the property; CODEOWNERS still fills the rest.
	m, err := ownermap.ParseCSV([]byte("acme-app/web,web-team\nacme-secure/*,secops\n"))
	if err != nil {
		t.Fatal(err)
	}
	ownermap.Apply(ix.g, m, nil)
	ix = newIndex(ix.g)
	wantOwner(t, ix, "repo:acme-app/web", "web-team", graph.OwnerSupplied)
	wantOwner(t, ix, "repo:acme-secure/vault-proxy", "secops", graph.OwnerSupplied)
	wantOwner(t, ix, "repo:acme-secure/vendor-mirror", "secops", graph.OwnerSupplied)
	wantOwner(t, ix, "repo:acme-app/api", "backend", graph.OwnerCustomProperty)
	wantOwner(t, ix, "repo:acme-app/billing", "acme-app/payments", graph.OwnerCodeowners)
	if ev := ix.node(t, "repo:acme-app/web").AttrEvidence[graph.AttrOwnerTeam]; ev != graph.Supplied {
		t.Errorf("supplied owner_team evidence = %q", ev)
	}
}

// Paging: with 3 repos a page, acme-app's 10 repos take 4 requests and
// every repo still gets its owner.
func TestOwnerPropertyPaged(t *testing.T) {
	f := teamFake(t)
	f.propsPageMax = 3
	f.props["acme-app"]["admin"] = "platform" // the last repo of acme-app
	ix := collectOwners(t, f)
	wantOwner(t, ix, "repo:acme-app/admin", "platform", graph.OwnerCustomProperty)
	wantOwner(t, ix, "repo:acme-app/web", "frontend", graph.OwnerCustomProperty)
	n := 0
	for k, c := range f.hits {
		if strings.HasPrefix(k, "/orgs/acme-app/properties/values") {
			n += c
		}
	}
	if n != 4 {
		t.Errorf("acme-app: %d property requests, want 4", n)
	}
}

func TestOwnerPropertyForbidden(t *testing.T) {
	f := teamFake(t)
	f.propsDenied = map[string]bool{"acme-app": true, "acme-actions": true, "acme-secure": true}
	ix := collectOwners(t, f)
	per := map[string]int{}
	for _, c := range ix.g.Coverage {
		if c.Fact == graph.FactOwnerProperty {
			per[c.Scope]++
			if !strings.Contains(c.NeedsFix, "Custom properties") {
				t.Errorf("fix %q does not name the permission", c.NeedsFix)
			}
		}
	}
	for _, org := range []string{"org:acme-app", "org:acme-actions", "org:acme-secure"} {
		if per[org] != 1 {
			t.Errorf("%s: %d coverage entries, want 1", org, per[org])
		}
	}
	if len(per) != 3 {
		t.Errorf("coverage scopes %v, want only the 3 denied orgs", per)
	}
	wantOwner(t, ix, "repo:acme-app/web", "acme-app/web-owners", graph.OwnerCodeowners)
	wantOwner(t, ix, "repo:acme-app/api", "", "")
}

func TestOwnerPropertyOff(t *testing.T) {
	f := teamFake(t)
	ix := collectFake(t, f)
	for k := range f.hits {
		if strings.Contains(k, "/properties/") {
			t.Errorf("property read without --owner-property: %s", k)
		}
	}
	wantOwner(t, ix, "repo:acme-app/web", "acme-app/web-owners", graph.OwnerCodeowners)
}

func TestCodeownersOwner(t *testing.T) {
	cases := []struct{ text, want string }{
		{"", ""},
		{"* @acme-app/core @alice\n", "acme-app/core"},
		{"* @alice @acme-app/core\n", "acme-app/core"},
		{"* @alice\n", "alice"},
		{"* alice@acme.example\n", ""},
		{"/** @acme-app/core\n", "acme-app/core"},
		{"* @acme-app/old\n* @acme-app/new\n", "acme-app/new"},
		{"/src/ @acme-app/src\n/.github/workflows/ @acme-app/release\n", "acme-app/release"},
		{"* @acme-app/core\n/.github/workflows/ @acme-app/release\n", "acme-app/core"},
		{"/docs/ @acme-app/docs\n", ""},
	}
	for _, tc := range cases {
		if got := ParseCodeowners([]byte(tc.text)).Owner; got != tc.want {
			t.Errorf("%q: owner %q, want %q", tc.text, got, tc.want)
		}
	}
}

// App mode asks for organization_custom_properties only with
// --owner-property and only from installations granted it; the org without
// it gets one coverage entry and CODEOWNERS owners.
func TestOwnerPropertyAppMode(t *testing.T) {
	f, c, _ := appFake(t, nil)
	f.props = map[string]map[string]any{"acme-app": {"web": "frontend"}, "acme-actions": {"deploy": "platform"}}
	f.extraFiles["acme-actions/deploy/.github/CODEOWNERS"] = "* @acme-actions/release\n"
	base := map[string]string{"metadata": "read", "contents": "read", "members": "read", "administration": "read",
		"actions": "read", "organization_administration": "read"}
	withProps := map[string]string{AppPermCustomProperties: "read"}
	for k, v := range base {
		withProps[k] = v
	}
	f.app.installPerms = map[string]map[string]string{"acme-app": withProps, "acme-actions": base}
	f.app.forbid["/orgs/acme-actions/properties/values"] = true
	cfg := appConfig(c, t, "acme-actions", "acme-app")
	cfg.OwnerProperty = "team"
	g, err := Collect(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	ix := newIndex(g)
	wantOwner(t, ix, "repo:acme-app/web", "frontend", graph.OwnerCustomProperty)
	wantOwner(t, ix, "repo:acme-actions/deploy", "acme-actions/release", graph.OwnerCodeowners)
	cov, ok := hasCoverage(g, "org:acme-actions", graph.FactOwnerProperty)
	if !ok || !strings.Contains(cov.NeedsFix, AppPermCustomProperties) {
		t.Errorf("acme-actions coverage = %+v, %v", cov, ok)
	}
	asked := map[bool]int{}
	for _, p := range f.app.perms {
		asked[p[AppPermCustomProperties] == "read"]++
	}
	if asked[true] == 0 || asked[false] == 0 {
		t.Errorf("mint requests with and without the custom properties permission: %v", asked)
	}
	// Without --owner-property no mint asks for it.
	f2, c2, _ := appFake(t, nil)
	f2.app.installPerms = map[string]map[string]string{"acme-app": withProps}
	if _, err := Collect(context.Background(), appConfig(c2, t, "acme-app")); err != nil {
		t.Fatal(err)
	}
	for _, p := range f2.app.perms {
		if _, ok := p[AppPermCustomProperties]; ok {
			t.Errorf("asked for %s without --owner-property", AppPermCustomProperties)
		}
	}
}

func TestDoctorOwnerProperty(t *testing.T) {
	f := teamFake(t)
	f.propsDenied = map[string]bool{"acme-secure": true}
	rep, err := Doctor(context.Background(), DoctorConfig{Enterprise: "acme", Token: testToken, Client: f.client(t),
		Orgs: []string{"acme-app", "acme-secure"}, OwnerProperty: "team", Now: func() time.Time { return doctorNow }})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]CheckStatus{}
	for _, c := range rep.Checks {
		if strings.HasPrefix(c.Name, "owner property ") {
			got[strings.TrimPrefix(c.Name, "owner property ")] = c.Status
		}
	}
	if got["acme-app"] != StatusPass || got["acme-secure"] != StatusWarn {
		t.Errorf("owner property checks = %v", got)
	}
	n := 0
	for _, p := range rep.Predicted {
		if p.Fact == graph.FactOwnerProperty {
			n++
			if p.Scope != "org:acme-secure" {
				t.Errorf("predicted %+v", p)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d predicted owner_custom_property entries, want 1", n)
	}
	// Without the flag doctor does not read properties.
	f2 := teamFake(t)
	if _, err := Doctor(context.Background(), DoctorConfig{Enterprise: "acme", Token: testToken, Client: f2.client(t),
		Now: func() time.Time { return doctorNow }}); err != nil {
		t.Fatal(err)
	}
	for k := range f2.hits {
		if strings.Contains(k, "/properties/") {
			t.Errorf("doctor read %s without --owner-property", k)
		}
	}
}
