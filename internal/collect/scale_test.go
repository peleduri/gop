package collect

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/graph"
)

// The scaled fake GitHub API: a generated synthetic enterprise of N orgs x
// M repos served by fakeGitHub, with workflows, teams, collaborators, rate
// limit headers and a request count per endpoint. Normal CI runs the medium
// size; GOP_SCALE=large or GOP_SCALE=xl runs the bigger ones (the xl shape
// is the one gop demo --size xl draws: 40 orgs, about 15,000 repos).

// scaleSpec sizes a generated fake enterprise.
type scaleSpec struct {
	Orgs, ReposPerOrg int
	// Agents is how many repos also run an AI agent workflow.
	Agents int
}

var scaleSpecs = map[string]scaleSpec{
	"medium": {Orgs: 6, ReposPerOrg: 40, Agents: 12},
	"large":  {Orgs: 20, ReposPerOrg: 250, Agents: 100},
	"xl":     {Orgs: 40, ReposPerOrg: 375, Agents: 250},
}

// scaleRequestsPerHour is the request rate the simulated collect time is
// counted at: a GitHub token's 5,000 an hour, less headroom for secondary
// limits and other users of the token.
const scaleRequestsPerHour = 3500

// scaleSettings is every enterprise settings field the org queries read.
var scaleSettings = map[string]string{
	"samlIdentityProviderSettingOrganizations":                 "CONFIGURED",
	"twoFactorRequiredSettingOrganizations":                    "true",
	"defaultRepositoryPermissionSettingOrganizations":          "READ",
	"membersCanCreateRepositoriesSettingOrganizations":         "PRIVATE",
	"membersCanChangeRepositoryVisibilitySettingOrganizations": "false",
	"membersCanDeleteRepositoriesSettingOrganizations":         "false",
	"allowPrivateRepositoryForkingSettingOrganizations":        "false",
}

// scaleOrg names org i (0-based); org 0 hosts the shared actions.
func scaleOrg(i int) string { return fmt.Sprintf("acme-s%02d", i+1) }

// scaleNotOwned: the token does not own every third org (but never org 0).
func scaleNotOwned(i int) bool { return i%3 == 2 }

const scaleCI = `name: ci
on: [push, pull_request]
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: %s
        with:
          token: ${{ secrets.DEPLOY_TOKEN }}
`

const scaleAgent = `name: claude
on:
  issue_comment:
    types: [created]
permissions:
  contents: write
  pull-requests: write
jobs:
  agent:
    runs-on: ubuntu-latest
    steps:
      - uses: anthropics/claude-code-action@v1
        with:
          anthropic_api_key: ${{ secrets.ANTHROPIC_API_KEY }}
          allowed_non_write_users: "*"
`

const scaleAction = `name: deploy
runs:
  using: composite
  steps:
    - uses: %s
`

// newScaleGitHub serves a generated enterprise of spec's size. Deterministic:
// repo j of org i gets the same workflow, collaborators and teams every run.
func newScaleGitHub(t *testing.T, spec scaleSpec) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{t: t, pageSize: 100, failures: map[string]int{}, hits: map[string]int{}, forbidCollab: map[string]bool{},
		collabStatus: map[string]int{}, extraWorkflows: map[string]string{}, extraFiles: map[string]string{},
		installsDenied: map[string]bool{}, installs: map[string][]map[string]any{}, secAnalysis: map[string]any{},
		objectErrors: map[string]string{}, truncated: map[string]bool{},
		conditional: map[string]int{}, notModified: map[string]int{}, ok200: map[string]bool{},
		endpoints: map[string]int{}, rateHeaders: true, noRecord: true}
	f.fx.Enterprise = "acme"
	actions := scaleOrg(0)
	// The shared actions: deploy@main calls setup@main (a nested mutable ref).
	f.extraFiles[actions+"/deploy/action.yml"] = fmt.Sprintf(scaleAction, actions+"/setup@main")
	f.extraFiles[actions+"/setup/action.yml"] = "name: setup\nruns:\n  using: node20\n  main: index.js\n"
	uses := []string{actions + "/deploy@main", actions + "/deploy@v1", actions + "/setup@main",
		actions + "/deploy@3f2c9a8e1b7d4c6f0a5e9d8c7b6a5f4e3d2c1b0a", "actions/setup-go@v5"}
	users := map[string][]string{} // login -> license roles
	agents := 0
	for i := range spec.Orgs {
		login := scaleOrg(i)
		perm := "read"
		if i%5 == 0 {
			perm = "write"
		}
		org := struct {
			Login                string            `json:"login"`
			Owner                bool              `json:"owner"`
			ArchivedAt           string            `json:"archived_at"`
			IPAllowList          string            `json:"ip_allow_list"`
			IPEntries            int               `json:"ip_entries"`
			IPActive             *int              `json:"ip_active"`
			IPApps               string            `json:"ip_apps"`
			Settings             map[string]string `json:"settings"`
			Repos                []json.RawMessage `json:"repos"`
			OutsideCollaborators []string          `json:"outside_collaborators"`
			CustomRoles          []json.RawMessage `json:"custom_roles"`
			Teams                []fixtureTeam     `json:"teams"`
			OrgREST              map[string]any    `json:"org_rest"`
			WorkflowPerms        string            `json:"actions_workflow_permissions"`
		}{Login: login, Owner: !scaleNotOwned(i), IPAllowList: "DISABLED", IPApps: "DISABLED", Settings: scaleSettings,
			OrgREST:       map[string]any{"default_repository_permission": perm, "two_factor_requirement_enabled": true},
			WorkflowPerms: []string{"read", "write"}[i%2]}
		var names []string
		for j := range spec.ReposPerOrg {
			name := fmt.Sprintf("svc-%03d", j+1)
			if i == 0 && j < 2 {
				name = []string{"deploy", "setup"}[j]
			}
			names = append(names, name)
			dev := fmt.Sprintf("user-%04d", (i*spec.ReposPerOrg+j)%(spec.Orgs*25)+1)
			repo := map[string]any{"name": name, "visibility": "private", "default_branch": "main",
				"collaborators": []map[string]any{{"login": dev, "role_name": "write",
					"permissions": map[string]bool{"pull": true, "triage": true, "push": true, "maintain": false, "admin": false}}}}
			if name == "deploy" || name == "setup" {
				repo["visibility"] = "internal"
				repo["refs"] = map[string]any{"tags": []string{"v1"}, "branches": []string{"main"}}
			}
			b, _ := json.Marshal(repo)
			org.Repos = append(org.Repos, b)
			users[dev] = append(users[dev], login+":Member")
			if (i*spec.ReposPerOrg+j)%4 != 3 { // three in four repos have a workflow
				f.extraWorkflows[login+"/"+name+"/ci.yml"] = fmt.Sprintf(scaleCI, uses[(i+j)%len(uses)])
			}
			if agents < spec.Agents && (i*spec.ReposPerOrg+j)%max(1, spec.Orgs*spec.ReposPerOrg/max(1, spec.Agents)) == 1 {
				agents++
				f.extraWorkflows[login+"/"+name+"/claude.yml"] = scaleAgent
			}
		}
		// Two teams per org: a writers team on every other repo, a readers
		// team on all; owners are two accounts per org.
		var writes, reads []struct {
			Name     string `json:"name"`
			RoleName string `json:"role_name"`
			Push     bool   `json:"push"`
		}
		for j, n := range names {
			r := struct {
				Name     string `json:"name"`
				RoleName string `json:"role_name"`
				Push     bool   `json:"push"`
			}{Name: n, RoleName: "read"}
			reads = append(reads, r)
			if j%2 == 0 {
				r.RoleName, r.Push = "write", true
				writes = append(writes, r)
			}
		}
		lead := fmt.Sprintf("user-%04d", i*25+1)
		org.Teams = []fixtureTeam{
			{ID: int64(i*10 + 1), Slug: "writers", Privacy: "closed", Members: []string{lead}, Repos: writes},
			{ID: int64(i*10 + 2), Slug: "readers", Privacy: "closed", Members: []string{fmt.Sprintf("user-%04d", i*25+2)}, Repos: reads},
		}
		for k := range 2 {
			owner := fmt.Sprintf("owner-%02d", (i+k)%max(1, spec.Orgs/4)+1)
			users[owner] = append(users[owner], login+":Owner")
		}
		b, _ := json.Marshal(org)
		var fo fixture
		if err := json.Unmarshal([]byte(`{"orgs":[`+string(b)+`]}`), &fo); err != nil {
			t.Fatal(err)
		}
		f.fx.Orgs = append(f.fx.Orgs, fo.Orgs...)
	}
	logins := make([]string, 0, len(users))
	for u := range users {
		logins = append(logins, u)
	}
	sort.Strings(logins)
	for _, u := range logins {
		b, _ := json.Marshal(map[string]any{"github_com_login": u, "github_com_member_roles": users[u]})
		f.fx.Users = append(f.fx.Users, b)
	}
	f.indexScale()
	f.loadProtection(t)
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

// scaleEndpointRe turns a request path into its endpoint template.
var scaleEndpointRe = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`^/repos/[^/]+/[^/]+/contents/.*$`), "/repos/{o}/{r}/contents/{path}"},
	{regexp.MustCompile(`^/repos/[^/]+/[^/]+/rules/branches/.*$`), "/repos/{o}/{r}/rules/branches/{b}"},
	{regexp.MustCompile(`^/repos/[^/]+/[^/]+/branches/[^/]+(/protection)?$`), "/repos/{o}/{r}/branches/{b}$1"},
	{regexp.MustCompile(`^/repos/[^/]+/[^/]+/rulesets/\d+$`), "/repos/{o}/{r}/rulesets/{id}"},
	{regexp.MustCompile(`^/repos/[^/]+/[^/]+/releases/tags/.*$`), "/repos/{o}/{r}/releases/tags/{tag}"},
	{regexp.MustCompile(`^/repos/[^/]+/[^/]+/environments/[^/]+/(.*)$`), "/repos/{o}/{r}/environments/{env}/$1"},
	{regexp.MustCompile(`^/repos/[^/]+/[^/]+(/.*)?$`), "/repos/{o}/{r}$1"},
	{regexp.MustCompile(`^/orgs/[^/]+/teams/[^/]+(/.*)?$`), "/orgs/{o}/teams/{t}$1"},
	{regexp.MustCompile(`^/orgs/[^/]+/memberships/.*$`), "/orgs/{o}/memberships/{u}"},
	{regexp.MustCompile(`^/orgs/[^/]+(/.*)?$`), "/orgs/{o}$1"},
	{regexp.MustCompile(`^/enterprises/[^/]+(/.*)?$`), "/enterprises/{e}$1"},
	{regexp.MustCompile(`^/user/\d+$`), "/user/{id}"},
}

var (
	gqlOpRe    = regexp.MustCompile(`^\s*(query|mutation)\s+(\w+)`)
	gqlFieldRe = regexp.MustCompile(`\{\s*(\w+)`)
)

// scaleEndpoint names the endpoint of one request: the REST path template,
// or "graphql <operation>" (or the first fragment spread) for GraphQL.
func scaleEndpoint(method, path, query string) string {
	if path == "/graphql" {
		if m := gqlOpRe.FindStringSubmatch(query); m != nil {
			return "graphql " + m[2]
		}
		if i := strings.Index(query, "...gop"); i >= 0 {
			rest := query[i+3:]
			if j := strings.IndexAny(rest, " \n}"); j > 0 {
				rest = rest[:j]
			}
			return "graphql batch " + rest
		}
		if m := gqlFieldRe.FindStringSubmatch(query); m != nil {
			return "graphql " + m[1]
		}
		return "graphql"
	}
	for _, e := range scaleEndpointRe {
		if e.re.MatchString(path) {
			return method + " " + e.re.ReplaceAllString(path, e.repl)
		}
	}
	return method + " " + path
}

// scaleReport is what one scaled collect run measured.
type scaleReport struct {
	Spec      scaleSpec
	Requests  int
	Endpoints map[string]int
	Wall      time.Duration
	Graph     *graph.Graph
}

// String prints the requests by endpoint, the total and the simulated hours.
func (r scaleReport) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "scale %d orgs x %d repos (%d agent workflows): %d requests, %.1f simulated hours at %d requests an hour, %v wall\n",
		r.Spec.Orgs, r.Spec.ReposPerOrg, r.Spec.Agents, r.Requests, float64(r.Requests)/scaleRequestsPerHour, scaleRequestsPerHour, r.Wall.Round(time.Millisecond))
	keys := make([]string, 0, len(r.Endpoints))
	for k := range r.Endpoints {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if r.Endpoints[keys[i]] != r.Endpoints[keys[j]] {
			return r.Endpoints[keys[i]] > r.Endpoints[keys[j]]
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		fmt.Fprintf(&b, "  %7d  %s\n", r.Endpoints[k], k)
	}
	return b.String()
}

// runScale collects the generated enterprise of spec with the fake clock.
func runScale(t *testing.T, spec scaleSpec) scaleReport {
	t.Helper()
	f := newScaleGitHub(t, spec)
	start := time.Now()
	g, err := Collect(context.Background(), Config{Enterprise: "acme", Client: f.client(t)})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	eps := make(map[string]int, len(f.endpoints))
	for k, v := range f.endpoints {
		eps[k] = v
	}
	return scaleReport{Spec: spec, Requests: f.requests, Endpoints: eps, Wall: time.Since(start), Graph: g}
}

// TestScaleCollect runs a full Collect on a generated enterprise: medium in
// normal CI, GOP_SCALE=large or xl for the big sizes. It checks the graph
// has every repo, the agent workflows and the not-owner coverage, and logs
// the requests by endpoint (go test -v -run TestScaleCollect).
func TestScaleCollect(t *testing.T) {
	size := os.Getenv("GOP_SCALE")
	if size == "" {
		size = "medium"
	}
	spec, ok := scaleSpecs[size]
	if !ok {
		t.Fatalf("GOP_SCALE=%q: want medium, large or xl", size)
	}
	if size != "medium" && testing.Short() {
		t.Skip("big scale run")
	}
	r := runScale(t, spec)
	t.Log("\n" + r.String())
	if r.Wall > 5*time.Minute {
		t.Errorf("collect took %v, want under 5 minutes", r.Wall)
	}
	kinds := map[graph.NodeKind]int{}
	agents := 0
	for _, n := range r.Graph.Nodes {
		kinds[n.Kind]++
		if graph.IsAgent(n) {
			agents++
		}
	}
	if kinds[graph.KindOrg] != spec.Orgs || kinds[graph.KindRepo] < spec.Orgs*spec.ReposPerOrg {
		t.Errorf("%d orgs, %d repos; want %d orgs, %d repos or more", kinds[graph.KindOrg], kinds[graph.KindRepo], spec.Orgs, spec.Orgs*spec.ReposPerOrg)
	}
	if kinds[graph.KindWorkflow] < spec.Orgs*spec.ReposPerOrg/2 {
		t.Errorf("%d workflows", kinds[graph.KindWorkflow])
	}
	if agents != spec.Agents {
		t.Errorf("%d agent workflows, want %d", agents, spec.Agents)
	}
	notOwner := 0
	for _, c := range r.Graph.Coverage {
		if strings.Contains(c.Reason, "not an org owner") {
			notOwner++
		}
	}
	if notOwner == 0 {
		t.Error("no coverage entry for the orgs the token does not own")
	}
	if r.Endpoints["GET /orgs/{o}/repos"] < spec.Orgs || r.Requests == 0 {
		t.Errorf("endpoint counts look wrong: %v", r.Endpoints)
	}
	sum := 0
	for _, v := range r.Endpoints {
		sum += v
	}
	if sum != r.Requests {
		t.Errorf("endpoint counts sum to %d, requests %d", sum, r.Requests)
	}
}

// TestScaleDeterministic: the same spec gives the same graph and request count.
func TestScaleDeterministic(t *testing.T) {
	spec := scaleSpec{Orgs: 3, ReposPerOrg: 12, Agents: 3}
	a, b := runScale(t, spec), runScale(t, spec)
	if a.Requests != b.Requests || len(a.Graph.Nodes) != len(b.Graph.Nodes) || len(a.Graph.Edges) != len(b.Graph.Edges) {
		t.Errorf("runs differ: %d/%d requests, %d/%d nodes, %d/%d edges",
			a.Requests, b.Requests, len(a.Graph.Nodes), len(b.Graph.Nodes), len(a.Graph.Edges), len(b.Graph.Edges))
	}
}

// indexScale indexes the generated fixture's repos and planted workflows by
// "owner/repo", so per-request lookups stay constant time at xl size. Only
// the scaled fake uses it: other tests change the fixture after building it.
func (f *fakeGitHub) indexScale() {
	f.scaleRepos = map[string]scaleRepo{}
	for i, o := range f.fx.Orgs {
		for _, raw := range o.Repos {
			var m struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(raw, &m)
			f.scaleRepos[o.Login+"/"+m.Name] = scaleRepo{org: i, raw: raw}
		}
	}
	f.scaleExtra = map[string]map[string]string{}
	for k, v := range f.extraWorkflows {
		i := strings.LastIndex(k, "/")
		if f.scaleExtra[k[:i]] == nil {
			f.scaleExtra[k[:i]] = map[string]string{}
		}
		f.scaleExtra[k[:i]][k[i+1:]] = v
	}
}

// scaleRepo is one indexed repo of the scaled fixture.
type scaleRepo struct {
	org int // index in fx.Orgs
	raw json.RawMessage
}
