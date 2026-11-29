package collect

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/graph"
)

// scaleTokenRepos is how many repos with a default-token workflow
// plantTokenRepos adds to acme-app: 1,000, or 100 under the race detector,
// which makes the 1,000-repo collection too slow for CI.
var scaleTokenRepos = func() int {
	if raceEnabled {
		return 100
	}
	return 1000
}()

// plantTokenRepos adds scaleTokenRepos repos to acme-app, each with one
// workflow whose jobs declare no permissions, so the default GITHUB_TOKEN
// permission decides whether it can push. orgPerm is acme-app's default.
func plantTokenRepos(t *testing.T, f *fakeGitHub, orgPerm string) {
	t.Helper()
	for i := range f.fx.Orgs {
		if f.fx.Orgs[i].Login != "acme-app" {
			continue
		}
		f.fx.Orgs[i].WorkflowPerms = orgPerm
		for n := range scaleTokenRepos {
			name := fmt.Sprintf("svc-%04d", n)
			f.fx.Orgs[i].Repos = append(f.fx.Orgs[i].Repos, raw(t, map[string]any{"name": name, "visibility": "private"}))
			f.extraWorkflows["acme-app/"+name+"/ci.yml"] = "on: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: make\n"
		}
	}
}

// repoWorkflowPermHits counts GET /repos/acme-app/svc-*/actions/permissions/workflow.
func repoWorkflowPermHits(f *fakeGitHub) int {
	n := 0
	for i := range scaleTokenRepos {
		n += f.hitCount(fmt.Sprintf("/repos/acme-app/svc-%04d/actions/permissions/workflow", i))
	}
	return n
}

// graphSig is the graph without its collection times, for comparing runs.
func graphSig(t *testing.T, g *graph.Graph) string {
	t.Helper()
	c := *g
	c.CollectedAt, c.OrgCollectedAt = time.Time{}, nil
	c.Edges = append([]graph.Edge(nil), g.Edges...)
	for i := range c.Edges {
		c.Edges[i].ObservedAt = time.Time{}
	}
	var buf bytes.Buffer
	if err := WriteGraph(&buf, &c); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// The org's default workflow permissions are read first. An org default of
// read proves read for every repo (the repo can only be more restrictive),
// so no repo is asked; write, or an org setting the token cannot read, keeps
// the per-repo reads. Either way the graph is the one the per-repo reads
// give.
func TestOrgWorkflowPermsFirst(t *testing.T) {
	if testing.Short() {
		t.Skip("collects many synthetic repos")
	}
	for _, c := range []struct {
		name     string
		orgPerm  string
		wantRepo int // per-repo reads when the org setting is readable
		wantPush bool
	}{
		{"org read", "read", 0, false},
		{"org write", "write", scaleTokenRepos, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The token reads the org setting.
			f := newFakeGitHub(t)
			plantTokenRepos(t, f, c.orgPerm)
			ix := collectFake(t, f)
			if got := repoWorkflowPermHits(f); got != c.wantRepo {
				t.Errorf("per-repo workflow permission reads = %d, want %d", got, c.wantRepo)
			}
			if got := f.hitCount("/orgs/acme-app/actions/permissions/workflow"); got != 1 {
				t.Errorf("org setting read %d times, want 1", got)
			}

			// The token cannot read the org setting: every repo is read.
			fr := newFakeGitHub(t)
			fr.forbidOrgWorkflowPerms = map[string]bool{"acme-app": true}
			plantTokenRepos(t, fr, c.orgPerm)
			ixr := collectFake(t, fr)
			if got := repoWorkflowPermHits(fr); got != scaleTokenRepos {
				t.Errorf("org refused: per-repo reads = %d, want %d", got, scaleTokenRepos)
			}

			// Same graph either way.
			if a, b := graphSig(t, ix.g), graphSig(t, ixr.g); a != b {
				t.Error("graph differs between the org read and the per-repo reads")
			}
			for _, x := range []*index{ix, ixr} {
				wid := "workflow:acme-app/svc-0007/.github/workflows/ci.yml"
				n := x.node(t, wid)
				if n.AttrEvidence[attrTokenWrite] != "" {
					t.Errorf("token_write evidence = %q, want live", n.AttrEvidence[attrTokenWrite])
				}
				if !c.wantPush {
					if n.Attrs[attrTokenWrite] != "false" {
						t.Errorf("token_write = %q, want false", n.Attrs[attrTokenWrite])
					}
					x.noEdge(t, wid, "repo:acme-app/svc-0007", graph.CanPush)
					continue
				}
				e := x.mustEdge(t, wid, "repo:acme-app/svc-0007", graph.CanPush)
				if e.Evidence != graph.Live || e.Attrs[graph.AttrVia] != graph.ViaTokenWrite || e.SourceAPI != srcRepoWorkflowPerms {
					t.Errorf("token edge = %+v", e)
				}
			}
		})
	}
}

// An org that does not allow Actions to approve pull requests proves the
// repo does not either: the repo setting is not read for it.
func TestOrgCanApproveFirst(t *testing.T) {
	no, yes := false, true
	for _, c := range []struct {
		name      string
		org       *bool
		forbidOrg bool
		repo      bool
		want      string
		repoReads bool
	}{
		{"org does not allow", &no, false, false, "false", false},
		{"org allows, repo does", &yes, false, true, "true", true},
		{"org allows, repo does not", &yes, false, false, "false", true},
		{"org refused, repo does", nil, true, true, "true", true},
		{"org refused, repo does not", nil, true, false, "false", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeGitHub(t)
			botTokenPlant(t, f, &c.repo, false)
			if c.forbidOrg {
				f.forbidOrgWorkflowPerms = map[string]bool{"acme-app": true}
			}
			for i := range f.fx.Orgs {
				if f.fx.Orgs[i].Login == "acme-app" {
					// read, so the default workflow permissions do not
					// read the repo either when the org is readable.
					f.fx.Orgs[i].WorkflowPerms = "read"
					f.fx.Orgs[i].CanApprove = c.org
				}
			}
			ix := collectFake(t, f)
			repo := ix.node(t, botRepo)
			if got, ev := repo.Attrs[graph.AttrActionsCanApprove], attrEv(repo, graph.AttrActionsCanApprove); got != c.want || ev != graph.Live {
				t.Errorf("actions_can_approve_prs = %q (%q), want %q (live)", got, ev, c.want)
			}
			if got := f.hitCount("/repos/acme-app/web/actions/permissions/workflow") > 0; got != c.repoReads {
				t.Errorf("repo setting read = %v, want %v", got, c.repoReads)
			}
			if got := f.hitCount("/orgs/acme-app/actions/permissions/workflow"); got != 1 {
				t.Errorf("org setting read %d times, want 1", got)
			}
		})
	}
}

// The org setting is not cached when the context ends during its read.
func TestOrgActionsSettingsCanceled(t *testing.T) {
	f := newFakeGitHub(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	k := newCollector(Config{Enterprise: "acme", Client: f.client(t)}, f.client(t), nil)
	o := &orgState{login: "acme-app"}
	if _, err := k.orgActionsSettings(ctx, o); err == nil {
		t.Fatal("no error on a canceled context")
	}
	if o.actionsWorkflow != nil {
		t.Error("a canceled read was cached")
	}
	ow, err := k.orgActionsSettings(context.Background(), o)
	if err != nil || ow.perm != "write" {
		t.Errorf("perm = %+v, %v", ow, err)
	}
}
