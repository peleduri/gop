package collect

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestPathTemplate(t *testing.T) {
	for in, want := range map[string]string{
		"/repos/acme-app/web/environments?per_page=100":                              "/repos/{owner}/{repo}/environments",
		"/repos/acme-app/billing/environments/production/deployment-branch-policies": "/repos/{owner}/{repo}/environments/{environment}/deployment-branch-policies",
		"/repos/acme-app/web/contents/.github/workflows/ci.yml":                      "/repos/{owner}/{repo}/contents/{path}",
		"/repos/acme-app/web/contents/.github/workflows":                             "/repos/{owner}/{repo}/contents/{path}",
		"/repos/acme-actions/setup/branches/release/v1":                              "/repos/{owner}/{repo}/branches/{branch}",
		"/repos/acme-actions/setup/branches/main/protection":                         "/repos/{owner}/{repo}/branches/{branch}/protection",
		"/repos/acme-actions/setup/rules/branches/main":                              "/repos/{owner}/{repo}/rules/branches/{branch}",
		"/repos/acme-actions/deploy/commits/main":                                    "/repos/{owner}/{repo}/commits/{ref}",
		"/repos/acme-actions/deploy/rulesets/20":                                     "/repos/{owner}/{repo}/rulesets/{id}",
		"/repos/acme-app/web/actions/permissions/workflow":                           "/repos/{owner}/{repo}/actions/permissions/workflow",
		"/repos/acme-app/web":                                                        "/repos/{owner}/{repo}",
		"/orgs/acme-app":                                                             "/orgs/{org}",
		"/orgs/acme-app/teams/release/members?role=all":                              "/orgs/{org}/teams/{team}/members",
		"/orgs/acme-app/teams/release/repos":                                         "/orgs/{org}/teams/{team}/repos",
		"/orgs/acme-app/members/bob":                                                 "/orgs/{org}/members/{user}",
		"/orgs/acme-app/outside_collaborators":                                       "/orgs/{org}/outside_collaborators",
		"/enterprises/acme/consumed-licenses?page=2":                                 "/enterprises/{enterprise}/consumed-licenses",
		"/app/installations/7/access_tokens":                                         "/app/installations/{id}/access_tokens",
		"/user":                                                                      "/user",
		"/user/42":                                                                   "/user/{id}",
		"/user/orgs":                                                                 "/user/orgs",
		"/installation/repositories":                                                 "/installation/repositories",
		"/rate_limit":                                                                "/rate_limit",
		"/":                                                                          "/",
		// Names that are API words, in a name position, are still names.
		"/orgs/teams/teams/members/members":      "/orgs/{org}/teams/{team}/members",
		"/repos/contents/branches/collaborators": "/repos/{owner}/{repo}/collaborators",
		// An unknown segment never passes through.
		"/repos/acme-app/web/unknown-thing/alice": "/repos/{owner}/{repo}/{}/{}",
	} {
		if got := pathTemplate(in); got != want {
			t.Errorf("pathTemplate(%q) = %q, want %q", in, got, want)
		}
	}
}

// statsRun collects f with a cache in dir and returns the request stats.
func statsRun(t *testing.T, f *fakeGitHub, dir string) RequestStats {
	t.Helper()
	var st *RequestStats
	cfg := Config{Enterprise: "acme", Client: f.client(t), CacheDir: dir, Stats: func(s RequestStats) { st = &s }}
	if _, err := Collect(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if st == nil {
		t.Fatal("Stats was not called")
	}
	return *st
}

func endpointByName(s RequestStats, name string) (EndpointStat, bool) {
	for _, e := range s.Endpoints {
		if e.Endpoint == name {
			return e, true
		}
	}
	return EndpointStat{}, false
}

// Two runs with a cache: the second shows 304s where the fake serves ETags
// and 200s where it does not, and every count adds up to what the fake saw.
func TestRequestStatsCachedRerun(t *testing.T) {
	f := newFakeGitHub(t)
	f.etags = true
	f.noETag = "/actions/permissions/access"
	dir := filepath.Join(t.TempDir(), "gop-cache")

	for run := 1; run <= 2; run++ {
		f.resetCounts()
		s := statsRun(t, f, dir)
		sent, nm := 0, 0
		for _, e := range s.Endpoints {
			sent += e.Sent
			nm += e.NotModified
		}
		f.mu.Lock()
		requests, fake304 := f.requests, 0
		for _, n := range f.notModified {
			fake304 += n
		}
		f.mu.Unlock()
		if sent != requests || s.Total.Sent != sent {
			t.Errorf("run %d: per-endpoint sent sums to %d (total %d), the fake saw %d requests", run, sent, s.Total.Sent, requests)
		}
		if s.Cache == nil || nm != s.Cache.Hits || nm != fake304 || s.Total.NotModified != nm {
			t.Errorf("run %d: per-endpoint 304s sum to %d, cache hits %+v, the fake answered %d", run, nm, s.Cache, fake304)
		}
		access, ok := endpointByName(s, "GET /repos/{owner}/{repo}/actions/permissions/access")
		if !ok || access.OK == 0 || access.NotModified != 0 {
			t.Errorf("run %d: actions access (no ETag) = %+v, want 200s only", run, access)
		}
		repos, ok := endpointByName(s, "GET /orgs/{org}/repos")
		switch {
		case !ok:
			t.Errorf("run %d: no GET /orgs/{org}/repos in %+v", run, s.Endpoints)
		case run == 1 && (repos.OK == 0 || repos.NotModified != 0):
			t.Errorf("first run: org repos = %+v, want 200s only", repos)
		case run == 2 && (repos.NotModified == 0 || repos.OK != 0):
			t.Errorf("second run: org repos = %+v, want 304s only", repos)
		}
		if gq, ok := endpointByName(s, "graphql collaborators"); !ok || gq.Sent == 0 || gq.GraphQLPoints < gq.Sent {
			t.Errorf("run %d: graphql collaborators = %+v", run, gq)
		}
	}
}

// The table and the JSON hold templates only: no owner, repository, file,
// query string or token, even for a repository with an odd name.
func TestRequestStatsNoNames(t *testing.T) {
	f := newFakeGitHub(t)
	const hostile = "zz.hostile_repo-name"
	for i := range f.fx.Orgs {
		if f.fx.Orgs[i].Login == "acme-app" {
			f.fx.Orgs[i].Repos = append(f.fx.Orgs[i].Repos, raw(t, map[string]any{"name": hostile, "visibility": "private"}))
		}
	}
	f.extraWorkflows["acme-app/"+hostile+"/build.yml"] = "on: push\njobs:\n  b:\n    runs-on: ubuntu-latest\n    steps:\n      - run: make\n"
	s := statsRun(t, f, "")
	var buf bytes.Buffer
	if err := WriteStatsTable(&buf, s); err != nil {
		t.Fatal(err)
	}
	js, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{buf.String(), string(js)} {
		for _, bad := range []string{"acme", "hostile", "alice", "bob", ".yml", "?", "=", "per_page", testToken, "Bearer"} {
			if strings.Contains(out, bad) {
				t.Errorf("stats output contains %q:\n%s", bad, out)
			}
		}
	}
	if n := strings.Count(buf.String(), "\n"); n > 20 {
		t.Errorf("table has %d lines, want at most 20:\n%s", n, buf.String())
	}
}

// More families than the table shows fold into one line.
func TestWriteStatsTableFolds(t *testing.T) {
	st := newEndpointStats()
	for i := range 30 {
		fam := "GET /x" + strings.Repeat("y", i)
		for range i + 1 {
			st.countResponse(fam, 1, 200)
		}
	}
	st.countResponse("GET /x", 2, 502)
	st.countResponse("GET /x", 3, 0)
	s := st.snapshot()
	if s.Total.Sent != 30*31/2+2 || s.Total.Retries != 2 || s.Total.Errors["502"] != 1 || s.Total.Errors["transport"] != 1 {
		t.Errorf("total = %+v", s.Total)
	}
	var buf bytes.Buffer
	if err := WriteStatsTable(&buf, s); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != StatsTableRows+3 || !strings.HasPrefix(lines[len(lines)-2], "15 more endpoints") || !strings.HasPrefix(lines[len(lines)-1], "total") {
		t.Errorf("table:\n%s", buf.String())
	}
}
