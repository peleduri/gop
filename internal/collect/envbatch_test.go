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

// envBatchFixture is envFixture plus acme-app/api, whose environments have
// no branch policy, so the batched read answers it alone: production with
// required reviewers and a wait timer, staging with a wait timer and a
// custom rule, and release with required reviewers and a custom branch
// policy (listed over REST, patterns not read).
func envBatchFixture(f *fakeGitHub) {
	envFixture(f)
	f.extraWorkflows["acme-app/api/deploy.yml"] = envDeployWF
	f.extraWorkflows["acme-app/web/release.yml"] = strings.ReplaceAll(envForbiddenWF, "production", "release")
	f.envs.list["acme-app/api"] = []map[string]any{
		{"name": "production", "protection_rules": []map[string]any{
			{"type": "required_reviewers", "prevent_self_review": false, "reviewers": []map[string]any{
				{"type": "User", "reviewer": map[string]any{"login": "bob"}}}},
			{"type": "wait_timer", "wait_timer": 5},
		}, "deployment_branch_policy": nil},
		{"name": "staging", "protection_rules": []map[string]any{{"type": "wait_timer", "wait_timer": 1}},
			"deployment_branch_policy": nil},
	}
	f.envs.list["acme-app/web"] = []map[string]any{
		{"name": "release", "protection_rules": []map[string]any{
			{"type": "required_reviewers", "prevent_self_review": true, "reviewers": []map[string]any{
				{"type": "Team", "reviewer": map[string]any{"slug": "release"}}}},
			{"type": "branch_policy"},
		}, "deployment_branch_policy": map[string]any{"protected_branches": false, "custom_branch_policies": true}},
	}
	f.envs.custom["acme-app/api/staging"] = []map[string]any{{"id": 2, "enabled": true}}
	f.envs.branches["acme-app/web/release"] = []map[string]any{{"name": "main", "type": "branch"}}
}

// The batched and REST environment reads give the same graph, coverage and
// not-visible summary for every reason a repository falls back to REST.
func TestEnvBatchEquivalentToREST(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*fakeGitHub)
	}{
		{"fixture", nil},
		{"alias error", func(f *fakeGitHub) { f.objectErrors["acme-app/api"] = "FORBIDDEN" }},
		{"more than one page", func(f *fakeGitHub) { f.envs.pageMax = 1 }},
		{"unknown rule type", func(f *fakeGitHub) { f.envs.ruleType = "CUSTOM_APP" }},
		{"unsupported schema", func(f *fakeGitHub) { f.envs.unsupported = true }},
		{"resource limits", func(f *fakeGitHub) { f.limitAbove = 1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup := func(f *fakeGitHub) {
				envBatchFixture(f)
				if tc.setup != nil {
					tc.setup(f)
				}
			}
			rest := runCollab(t, setup, true)
			batched := runCollab(t, setup, false)
			if rest.json != batched.json {
				t.Fatalf("batched graph differs from REST:\n%s", testutil.UnifiedDiff(rest.json, batched.json))
			}
			if !slices.Equal(rest.notVis, batched.notVis) {
				t.Errorf("not-visible lines differ:\nREST:    %q\nbatched: %q", rest.notVis, batched.notVis)
			}
			if rest.f.envs.queries != 0 {
				t.Errorf("DisableGraphQLBatch sent %d environment queries", rest.f.envs.queries)
			}
		})
	}
}

// On the fixture the batch answers acme-app/api and acme-app/mobile alone;
// acme-app/billing and acme-app/web are listed over REST (a needed
// environment has a branch policy) and acme-app/worker too (forbidden).
// Reviewer-gated environments skip their custom rules and patterns on both
// paths.
func TestEnvBatchRequests(t *testing.T) {
	b := runCollab(t, envBatchFixture, false)
	for p, want := range map[string]int{
		"/repos/acme-app/api/environments?per_page=100":                                    0,
		"/repos/acme-app/mobile/environments?per_page=100":                                 0,
		"/repos/acme-app/billing/environments?per_page=100":                                1,
		"/repos/acme-app/web/environments?per_page=100":                                    1,
		"/repos/acme-app/worker/environments?per_page=100":                                 1,
		"/repos/acme-app/api/environments/production/deployment_protection_rules":          0,
		"/repos/acme-app/api/environments/staging/deployment_protection_rules":             1,
		"/repos/acme-app/web/environments/release/deployment_protection_rules":             0,
		"/repos/acme-app/web/environments/release/deployment-branch-policies?per_page=100": 0,
	} {
		if got := b.f.hitCount(p); got != want {
			t.Errorf("%s requested %d times, want %d", p, got, want)
		}
	}
	ix := newIndex(b.g)
	e := ix.mustEdge(t, "workflow:acme-app/api/.github/workflows/deploy.yml", "secret:acme-app/api", graph.ExecutesWith)
	if got, want := e.Attrs[graph.AttrEnvProtection], "production:required_reviewers=1+wait_timer=5+custom_rules=unknown,qa:absent,staging:wait_timer=1+custom_rules=1"; got != want {
		t.Errorf("api env_protection = %q, want %q", got, want)
	}
	// release has reviewers: its custom patterns are not read, so whether
	// the default branch may deploy is unknown (no coverage entry).
	e = ix.mustEdge(t, "workflow:acme-app/web/.github/workflows/release.yml", "oidc:acme-app/web", graph.ExecutesWith)
	if e.Attrs[graph.AttrEnvGate] != graph.EnvGateReviewers || e.Attrs[graph.AttrEnvBranches] != "release=unknown" ||
		e.Attrs[graph.AttrEnvDefaultBranch] != graph.EnvBranchUnknown {
		t.Errorf("web release attrs = %v", e.Attrs)
	}
	for _, c := range b.g.Coverage {
		if c.Scope == "repo:acme-app/web" {
			t.Errorf("coverage entry for a skipped read: %+v", c)
		}
	}
}

// scaledEnvFixture replaces f's repos with orgs x repos repositories, each
// with one workflow whose three jobs deploy to production, staging and dev:
// production has required reviewers, a wait timer and a custom rule (and on
// every fourth repository a custom branch policy), staging a wait timer and
// a custom rule, dev no rule.
func scaledEnvFixture(f *fakeGitHub, orgs, repos int) {
	const wf = `on: push
jobs:
  prod:
    environment: production
    runs-on: ubuntu-latest
    steps: [{run: "./d.sh ${{ secrets.PROD_KEY }}"}]
  stage:
    environment: staging
    runs-on: ubuntu-latest
    steps: [{run: "./d.sh ${{ secrets.STAGE_KEY }}"}]
  dev:
    environment: dev
    runs-on: ubuntu-latest
    steps: [{run: "./d.sh ${{ secrets.DEV_KEY }}"}]
`
	f.envs = &fakeEnvs{list: map[string][]map[string]any{}, custom: map[string][]map[string]any{},
		branches: map[string][]map[string]any{}}
	tmpl := f.fx.Orgs[0]
	f.fx.Orgs = f.fx.Orgs[:0]
	n := 0
	for i := range orgs {
		o := tmpl
		o.Login = fmt.Sprintf("acme-%02d", i)
		o.Owner, o.ArchivedAt, o.Teams, o.CustomRoles, o.OutsideCollaborators = true, "", nil, nil, nil
		o.Repos = nil
		for j := range repos {
			name := fmt.Sprintf("svc-%03d", j)
			full := o.Login + "/" + name
			o.Repos = append(o.Repos, json.RawMessage(fmt.Sprintf(`{"name": %q, "visibility": "private", "default_branch": "main"}`, name)))
			f.extraWorkflows[full+"/deploy.yml"] = wf
			prod := map[string]any{"name": "production", "protection_rules": []map[string]any{
				{"type": "required_reviewers", "prevent_self_review": true, "reviewers": []map[string]any{{"type": "User"}, {"type": "Team"}}},
				{"type": "wait_timer", "wait_timer": 10},
			}, "deployment_branch_policy": nil}
			if n%4 == 0 {
				prod["protection_rules"] = append(prod["protection_rules"].([]map[string]any), map[string]any{"type": "branch_policy"})
				prod["deployment_branch_policy"] = map[string]any{"protected_branches": false, "custom_branch_policies": true}
				f.envs.branches[full+"/production"] = []map[string]any{{"name": "main", "type": "branch"}}
			}
			f.envs.list[full] = []map[string]any{prod,
				{"name": "staging", "protection_rules": []map[string]any{{"type": "wait_timer", "wait_timer": 1}}, "deployment_branch_policy": nil},
				{"name": "dev", "protection_rules": []map[string]any{}, "deployment_branch_policy": nil},
			}
			f.envs.custom[full+"/production"] = []map[string]any{{"id": 1, "enabled": true}}
			f.envs.custom[full+"/staging"] = []map[string]any{{"id": 2, "enabled": true}}
			n++
		}
		f.fx.Orgs = append(f.fx.Orgs, o)
	}
	f.pageSize = 100
}

// envRequests sums the environment endpoint families of a run.
func envRequests(s RequestStats) (list, custom, branch int, gql EndpointStat) {
	for _, e := range s.Endpoints {
		switch e.Endpoint {
		case "GET /repos/{owner}/{repo}/environments":
			list = e.Sent
		case "GET /repos/{owner}/{repo}/environments/{environment}/deployment_protection_rules":
			custom = e.Sent
		case "GET /repos/{owner}/{repo}/environments/{environment}/deployment-branch-policies":
			branch = e.Sent
		case "graphql environments":
			gql = e
		}
	}
	return list, custom, branch, gql
}

// At 1,000 repositories x 3 environments the batch replaces the REST
// listing of every repository whose needed environments have no branch
// policy, and the graph does not change.
func TestEnvBatchScaled(t *testing.T) {
	if testing.Short() {
		t.Skip("scaled fake run")
	}
	const orgs, repos = 10, 100
	run := func(disable bool) (RequestStats, string) {
		f := newFakeGitHub(t)
		scaledEnvFixture(f, orgs, repos)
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
	rl, rc, rb, _ := envRequests(restStats)
	bl, bc, bb, gql := envRequests(batchStats)
	total := orgs * repos
	t.Logf("environments at %d repos x 3: REST path %d (list %d, custom rules %d, branch policies %d); batched %d REST (list %d, custom rules %d, branch policies %d) + %d GraphQL queries, %d points",
		total, rl+rc+rb, rl, rc, rb, bl+bc+bb, bl, bc, bb, gql.Sent, gql.GraphQLPoints)
	// Every repo lists over REST without the batch; with it only the
	// fourth with a branch policy on production does.
	if rl != total || bl != total/4 {
		t.Errorf("REST listings: %d without the batch, %d with it; want %d and %d", rl, bl, total, total/4)
	}
	// Custom rules: staging and dev of every repository, never production
	// (required reviewers); no branch patterns (only production has them).
	if rc != 2*total || bc != 2*total || rb != 0 || bb != 0 {
		t.Errorf("custom rules %d/%d, branch policies %d/%d; want %d and 0", rc, bc, rb, bb, 2*total)
	}
	if want := total / DefaultBatchSize; gql.Sent != want {
		t.Errorf("environment queries = %d, want %d", gql.Sent, want)
	}
}

func TestBuildEnvQueryKeepsValuesOutOfText(t *testing.T) {
	var repos []string
	for _, h := range hostile {
		repos = append(repos, h+"/"+h)
	}
	q, vars := buildEnvQuery(repos)
	for _, h := range hostile {
		if strings.Contains(q, h) {
			t.Errorf("query text contains %q", h)
		}
	}
	if strings.ContainsAny(q, `"#`) {
		t.Errorf("query text has a string literal or comment:\n%s", q)
	}
	if vars["o0"] != hostile[0] || vars["n1"] != hostile[1] {
		t.Errorf("variables = %v", vars)
	}
	if isMutation(q) {
		t.Error("batched query is not a query")
	}
}

func TestGQLEnvironments(t *testing.T) {
	parse := func(js string) *gqlEnvRepo {
		gr := &gqlEnvRepo{}
		if err := json.Unmarshal([]byte(js), gr); err != nil {
			t.Fatal(err)
		}
		return gr
	}
	ge, ok := gqlEnvironments(parse(`{"environments":{"pageInfo":{"hasNextPage":false},"nodes":[
		{"name":"Prod","protectionRules":{"pageInfo":{"hasNextPage":false},"nodes":[
			{"type":"REQUIRED_REVIEWERS","preventSelfReview":true,"reviewers":{"totalCount":3}},
			{"type":"WAIT_TIMER","timeout":15,"reviewers":{"totalCount":0}},
			{"type":"BRANCH_POLICY","reviewers":{"totalCount":0}}]}}]}}`))
	if !ok {
		t.Fatal("answer refused")
	}
	r := ge.envs["prod"]
	if r == nil || r.reviewers != 3 || !r.preventSelf || r.waitTimer != 15 || !ge.branchPolicy["prod"] {
		t.Errorf("prod = %+v, branch policy %v", r, ge.branchPolicy)
	}
	if _, ok := ge.listed(map[string]bool{"Prod": true}); ok {
		t.Error("a needed environment with a branch policy was not sent to REST")
	}
	if envs, ok := ge.listed(map[string]bool{"qa": true}); !ok || envs["prod"] == nil {
		t.Error("environments without a needed branch policy were not used")
	}
	for _, js := range []string{
		`{"environments":null}`,
		`{"environments":{"pageInfo":{"hasNextPage":true},"nodes":[]}}`,
		`{"environments":{"pageInfo":{"hasNextPage":false},"nodes":[{"name":"x","protectionRules":{"pageInfo":{"hasNextPage":true},"nodes":[]}}]}}`,
		`{"environments":{"pageInfo":{"hasNextPage":false},"nodes":[{"name":"x","protectionRules":{"pageInfo":{"hasNextPage":false},"nodes":[{"type":"OTHER"}]}}]}}`,
		`{"environments":{"pageInfo":{"hasNextPage":false},"nodes":[{"name":"x","protectionRules":{"pageInfo":{"hasNextPage":false},"nodes":[{"type":"WAIT_TIMER"}]}}]}}`,
	} {
		if _, ok := gqlEnvironments(parse(js)); ok {
			t.Errorf("%s: batched answer accepted", js)
		}
	}
}
