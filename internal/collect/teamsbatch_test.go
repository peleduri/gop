package collect

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/testutil"
)

// The batched and REST team reads give the same graph, coverage and
// not-visible summary: nested teams, a team over one page, a team whose
// members or repositories the token cannot read, secret teams of a
// non-owner org, an org with custom roles (repositories over REST) and
// every reason the batch falls back to REST.
func TestTeamBatchEquivalentToREST(t *testing.T) {
	manyRepos := func(f *fakeGitHub) {
		for i := range f.fx.Orgs {
			if f.fx.Orgs[i].Login != "acme-actions" {
				continue
			}
			for j := range f.fx.Orgs[i].Teams {
				tm := &f.fx.Orgs[i].Teams[j]
				if tm.Slug != "platform" {
					continue
				}
				for n := range 130 {
					tm.Repos = append(tm.Repos, struct {
						Name     string `json:"name"`
						RoleName string `json:"role_name"`
						Push     bool   `json:"push"`
					}{Name: fmt.Sprintf("svc-%03d", n), RoleName: []string{"write", "read", "admin"}[n%3], Push: n%3 != 1})
				}
				for n := range 120 {
					tm.Members = append(tm.Members, fmt.Sprintf("dev-%03d", n))
				}
			}
		}
	}
	cases := []struct {
		name  string
		setup func(*fakeGitHub)
	}{
		{"fixture", nil},
		{"team over 100 repos and members", manyRepos},
		{"small pages", func(f *fakeGitHub) { f.teamPageMax = 1 }},
		{"repositories forbidden", func(f *fakeGitHub) { f.forbidTeamRepos["acme-actions/platform"] = true }},
		{"unsupported schema", func(f *fakeGitHub) { f.teamUnsupported = true }},
		{"resource limits", func(f *fakeGitHub) { f.limitAbove = 2 }},
		{"server error", func(f *fakeGitHub) { f.teamFail = 4 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rest := runCollab(t, tc.setup, true)
			batched := runCollab(t, tc.setup, false)
			if rest.json != batched.json {
				t.Fatalf("batched graph differs from REST:\n%s", testutil.UnifiedDiff(rest.json, batched.json))
			}
			if !slices.Equal(rest.notVis, batched.notVis) {
				t.Errorf("not-visible lines differ:\nREST:    %q\nbatched: %q", rest.notVis, batched.notVis)
			}
			if rest.f.teamQueries != 0 {
				t.Errorf("DisableGraphQLBatch sent %d team queries", rest.f.teamQueries)
			}
		})
	}
}

// restTeamHits counts REST team repository and member listings, by
// "org/slug/list" (pages included).
func restTeamHits(f *fakeGitHub) map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int{}
	for k, n := range f.hits {
		path, _, _ := strings.Cut(k, "?")
		parts := strings.Split(strings.TrimPrefix(path, "/orgs/"), "/")
		if strings.HasPrefix(path, "/orgs/") && len(parts) == 4 && parts[1] == "teams" {
			out[parts[0]+"/"+parts[2]+"/"+parts[3]] += n
		}
	}
	return out
}

// On the acme fixture the batch leaves REST only the lists it cannot
// answer: acme-app's repositories (the org has a custom role, which only
// REST names), acme-app/release's members (forbidden) and acme-legacy's
// repositories (a non-owner cannot read the org's custom roles). Without
// the batch, every team's repositories and every needed member list are
// read over REST.
func TestTeamBatchRequestCount(t *testing.T) {
	rest := runCollab(t, nil, true)
	batched := runCollab(t, nil, false)
	if rest.json != batched.json {
		t.Fatalf("graphs differ:\n%s", testutil.UnifiedDiff(rest.json, batched.json))
	}
	wantREST := map[string]int{
		"acme-actions/platform/repos": 1, "acme-actions/platform-oncall/repos": 1, "acme-actions/readers/repos": 1,
		"acme-actions/release/repos": 1, "acme-actions/platform/members": 1, "acme-actions/platform-oncall/members": 1,
		"acme-app/release/repos": 1, "acme-app/release/members": 1,
		"acme-legacy/legacy-devs/repos": 1, "acme-legacy/legacy-devs/members": 1,
	}
	if got := restTeamHits(rest.f); fmt.Sprint(got) != fmt.Sprint(wantREST) {
		t.Errorf("REST team listings without the batch = %v\nwant %v", got, wantREST)
	}
	wantBatched := map[string]int{
		"acme-app/release/repos": 1, "acme-app/release/members": 1, "acme-legacy/legacy-devs/repos": 1,
	}
	if got := restTeamHits(batched.f); fmt.Sprint(got) != fmt.Sprint(wantBatched) {
		t.Errorf("REST team listings with the batch = %v\nwant %v", got, wantBatched)
	}
	// One query per org with teams: acme-actions, acme-app, acme-legacy.
	if batched.f.teamQueries != 3 {
		t.Errorf("team queries = %d, want 3", batched.f.teamQueries)
	}
}

// scaledTeamsFixture replaces f's orgs with orgs x teams synthetic teams:
// every fifth team is a parent of the next four, every other team can
// push to the org's one repository, and each has two direct members.
func scaledTeamsFixture(f *fakeGitHub, orgs, teams int) {
	type repo = struct {
		Name     string `json:"name"`
		RoleName string `json:"role_name"`
		Push     bool   `json:"push"`
	}
	tmpl := f.fx.Orgs[0]
	f.fx.Orgs = f.fx.Orgs[:0]
	for i := range orgs {
		o := tmpl
		o.Login = fmt.Sprintf("acme-%02d", i)
		o.Owner, o.ArchivedAt, o.CustomRoles, o.OutsideCollaborators = true, "", nil, nil
		o.Repos = []json.RawMessage{json.RawMessage(`{"name": "app", "visibility": "private", "default_branch": "main"}`)}
		o.Teams = nil
		for j := range teams {
			tm := fixtureTeam{ID: int64(i*teams + j + 1), Slug: fmt.Sprintf("team-%03d", j), Privacy: "closed",
				Members: []string{"alice", fmt.Sprintf("dev-%03d", j)}}
			if j%5 != 0 {
				tm.Parent = fmt.Sprintf("team-%03d", j-j%5)
			}
			if j%2 == 0 {
				tm.Repos = []repo{{Name: "app", RoleName: "write", Push: true}}
			} else {
				tm.Repos = []repo{{Name: "app", RoleName: "read"}}
			}
			o.Teams = append(o.Teams, tm)
		}
		f.fx.Orgs = append(f.fx.Orgs, o)
	}
	f.pageSize = 100
}

// At scale (40 orgs x 200 teams), the batch cuts the REST team listings by
// more than 80%, spends fewer GraphQL points than the REST requests it
// saves, and the graph does not change.
func TestTeamBatchScaled(t *testing.T) {
	if testing.Short() {
		t.Skip("scaled fake run")
	}
	const orgs, teams = 40, 200
	run := func(disable bool) (RequestStats, string) {
		f := newFakeGitHub(t)
		scaledTeamsFixture(f, orgs, teams)
		var st RequestStats
		g, err := Collect(context.Background(), Config{Enterprise: "acme", Client: f.client(t),
			DisableGraphQLBatch: disable, Stats: func(s RequestStats) { st = s }})
		if err != nil {
			t.Fatal(err)
		}
		return st, string(stableGraphJSON(t, g))
	}
	restStats, restJSON := run(true)
	batchStats, batchJSON := run(false)
	if restJSON != batchJSON {
		t.Fatalf("graphs differ:\n%s", testutil.UnifiedDiff(restJSON, batchJSON))
	}
	sent := func(s RequestStats, name string) EndpointStat {
		e, _ := endpointByName(s, name)
		return e
	}
	const reposEP, membersEP, rolesEP = "GET /orgs/{org}/teams/{team}/repos", "GET /orgs/{org}/teams/{team}/members",
		"GET /orgs/{org}/custom-repository-roles"
	before := sent(restStats, reposEP).Sent + sent(restStats, membersEP).Sent + sent(restStats, rolesEP).Sent
	after := sent(batchStats, reposEP).Sent + sent(batchStats, membersEP).Sent + sent(batchStats, rolesEP).Sent
	gql := sent(batchStats, "graphql teams")
	t.Logf("team reads at %d orgs x %d teams: REST %d requests (repos %d, members %d); batched %d REST (custom roles %d) + %d GraphQL queries, %d points; total requests %d -> %d",
		orgs, teams, before, sent(restStats, reposEP).Sent, sent(restStats, membersEP).Sent,
		after, sent(batchStats, rolesEP).Sent, gql.Sent, gql.GraphQLPoints, restStats.Total.Sent, batchStats.Total.Sent)
	if before == 0 || float64(after+gql.Sent) > 0.2*float64(before) {
		t.Errorf("team requests %d -> %d REST + %d GraphQL, want a drop of at least 80%%", before, after, gql.Sent)
	}
	if gql.GraphQLPoints >= before-after {
		t.Errorf("GraphQL points %d, want fewer than the %d REST requests saved", gql.GraphQLPoints, before-after)
	}
}

// Without the batch, members are read only for teams that hold a push
// grant or sit below one (the REST path's cost).
func TestTeamRESTRequests(t *testing.T) {
	r := runCollab(t, nil, true)
	f := r.f
	for p, want := range map[string]int{
		"/orgs/acme-actions/teams?per_page=100":                                  1,
		"/orgs/acme-actions/teams/readers/repos?per_page=100":                    1,
		"/orgs/acme-actions/teams/readers/members?role=all&per_page=100":         0,
		"/orgs/acme-actions/teams/platform-oncall/members?role=all&per_page=100": 1,
	} {
		if got := f.hitCount(p); got != want {
			t.Errorf("%s requested %d times, want %d", p, got, want)
		}
	}
}

func TestBuildTeamQueryKeepsValuesOutOfText(t *testing.T) {
	at := hostile[1]
	reads := []teamRead{{slug: hostile[0], repos: true, members: true}, {slug: hostile[2], members: true, membsAt: &at}}
	q, vars := buildTeamQuery(hostile[1], reads)
	for _, h := range hostile {
		if strings.Contains(q, h) {
			t.Errorf("query text contains %q", h)
		}
	}
	if strings.ContainsAny(q, `"#`) {
		t.Errorf("query text has a string literal or comment:\n%s", q)
	}
	if vars["org"] != hostile[1] || vars["s0"] != hostile[0] || vars["s1"] != hostile[2] || vars["m1"] != &at {
		t.Errorf("variables = %v", vars)
	}
	if _, ok := vars["r1"]; ok || strings.Contains(q, "$r1") {
		t.Error("a members-only read asks for repositories")
	}
	if isMutation(q) {
		t.Error("batched query is not a query")
	}
}

func TestTeamPermissionAndErrorPath(t *testing.T) {
	for perm, want := range map[string]string{"ADMIN": "admin", "MAINTAIN": "maintain", "WRITE": "write", "TRIAGE": "", "READ": ""} {
		r, ok := teamPermission(perm)
		if !ok {
			t.Errorf("%s not known", perm)
			continue
		}
		got := ""
		if r.Permissions.canPush() {
			got = pushRole(r.RoleName, r.Permissions)
		}
		if got != want {
			t.Errorf("%s: push role %q, want %q", perm, got, want)
		}
	}
	if _, ok := teamPermission("OWNER"); ok {
		t.Error("unknown permission accepted")
	}
	for _, tc := range []struct {
		path  []any
		i     int
		field string
	}{
		{[]any{"organization", "t3", "members"}, 3, "members"},
		{[]any{"organization", "t0"}, 0, ""},
		{[]any{"organization", "t1", "repositories", "edges", 0.0}, 1, "repositories"},
		{[]any{"organization"}, -1, ""},
		{[]any{"rateLimit"}, -1, ""},
		{[]any{"organization", "x1"}, -1, ""},
		{nil, -1, ""},
	} {
		if i, f := teamErrorPath(tc.path); i != tc.i || f != tc.field {
			t.Errorf("teamErrorPath(%v) = %d, %q, want %d, %q", tc.path, i, f, tc.i, tc.field)
		}
	}
}

// The org's custom roles decide whether team repositories can be batched:
// an org with one keeps its REST listings and its custom role names.
func TestTeamBatchCustomRole(t *testing.T) {
	setup := func(f *fakeGitHub) {
		for i := range f.fx.Orgs {
			if f.fx.Orgs[i].Login == "acme-app" {
				f.fx.Orgs[i].Teams[0].Repos[0].RoleName = "deployer"
			}
		}
	}
	rest := runCollab(t, setup, true)
	batched := runCollab(t, setup, false)
	if rest.json != batched.json {
		t.Fatalf("graphs differ:\n%s", testutil.UnifiedDiff(rest.json, batched.json))
	}
	e := newIndex(batched.g).mustEdge(t, "team:acme-app/release", "repo:acme-app/docs", graph.CanPush)
	if e.Attrs["permission"] != "deployer" {
		t.Errorf("release edge permission = %q, want the custom role", e.Attrs["permission"])
	}
}
