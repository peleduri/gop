package demo

import (
	"bytes"
	"compress/gzip"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/collect"
	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/schema"
)

func serialize(t *testing.T, g *graph.Graph) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := collect.WriteGraph(&b, g); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func small(t *testing.T) *graph.Graph {
	t.Helper()
	return Generate(Options{Seed: 1, Size: SizeSmall})
}

func TestDeterministic(t *testing.T) {
	for _, size := range []string{SizeSmall, SizeMedium} {
		a := serialize(t, Generate(Options{Seed: 1, Size: size}))
		b := serialize(t, Generate(Options{Seed: 1, Size: size}))
		if !bytes.Equal(a, b) {
			t.Fatalf("%s: two runs with the same seed differ", size)
		}
	}
	if bytes.Equal(serialize(t, Generate(Options{Seed: 1})), serialize(t, Generate(Options{Seed: 2}))) {
		t.Error("different seeds gave the same graph")
	}
}

func TestLoadsAndMarksDemo(t *testing.T) {
	g, err := graph.Load(bytes.NewReader(serialize(t, small(t))))
	if err != nil {
		t.Fatal(err)
	}
	if !graph.IsDemo(g) {
		t.Fatal("enterprise node lacks demo=true")
	}
	if !g.CollectedAt.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("collected_at = %v", g.CollectedAt)
	}
	for _, e := range g.Edges {
		demoSrc := strings.HasPrefix(e.SourceAPI, "demo:") || (e.Evidence == graph.Supplied && strings.HasPrefix(e.SourceAPI, graph.SourceSupplied+"demo/"))
		if !demoSrc || e.Evidence == "" {
			t.Errorf("edge %s %s %s: source_api %q evidence %q", e.From, e.Kind, e.To, e.SourceAPI, e.Evidence)
		}
	}
	for _, n := range g.Nodes {
		if !strings.HasPrefix(n.Attrs["source_api"], "demo:") || n.Evidence == "" {
			t.Errorf("node %s: source_api %q evidence %q", n.ID, n.Attrs["source_api"], n.Evidence)
		}
	}
}

func TestPlantedCrossOrgPath(t *testing.T) {
	ix := graph.NewIndex(small(t))
	var found bool
	for _, p := range ix.WhoCanReach("repo:acme-app/web") {
		if p.From != ActionsMembers {
			continue
		}
		found = true
		if p.Unverified {
			t.Fatalf("members:acme-actions -> acme-app/web is not confirmed: %+v", p)
		}
		if !hasHop(p, DeployMain) {
			t.Errorf("path does not go through %s: %+v", DeployMain, p.Hops)
		}
	}
	if !found {
		t.Fatal("members:acme-actions cannot reach repo:acme-app/web")
	}
}

func hasHop(p graph.Path, id string) bool {
	for _, h := range p.Hops {
		if h.From == id || h.To == id {
			return true
		}
	}
	return false
}

func confirmed(ix *graph.Index, from, to string, fixes ...graph.Fix) bool {
	p, ok := ix.Reach(from, graph.Options{Fixes: fixes}).Paths[to]
	return ok && !p.Unverified
}

func TestPinnedConsumers(t *testing.T) {
	ix := graph.NewIndex(small(t))
	// (2) SHA-pinned consumer of deploy with no nested mutable ref: no path
	// through an action reaches it. acme-secure's own owners still push to
	// vault directly.
	for _, p := range ix.Principals() {
		path, ok := ix.Reach(p, graph.Options{}).Paths["oidc:acme-secure/vault"]
		if !ok {
			continue
		}
		for _, h := range path.Hops {
			if ix.Kind(h.From) == graph.KindActionRef || ix.Kind(h.To) == graph.KindActionRef {
				t.Errorf("%s reaches oidc:acme-secure/vault through an action: %+v", p, path.Hops)
				break
			}
		}
		if path.Hops[0].Kind != graph.CanPush || len(ix.OwnedOrgs(p)) == 0 {
			t.Errorf("%s reaches oidc:acme-secure/vault, not as an owner of acme-secure: %+v", p, path.Hops)
		}
	}
	// (3) SHA-pinned release still runs setup@main: reachable, before and after pinning deploy@main.
	pin := graph.PinRef{Action: DeployMain}
	for _, target := range []string{"oidc:acme-secure/signer", "repo:acme-app/payments"} {
		if !confirmed(ix, ActionsMembers, target) || !confirmed(ix, ActionsMembers, target, pin) {
			t.Errorf("nested-action path to %s missing (before or after pinning deploy@main)", target)
		}
	}
	p := ix.Reach(ActionsMembers, graph.Options{Fixes: []graph.Fix{pin}}).Paths["oidc:acme-secure/signer"]
	if !hasHop(p, SetupMain) || !hasHop(p, ReleaseSHA) {
		t.Errorf("signer path is not through the nested action: %+v", p.Hops)
	}
	// Pinning deploy@main still cuts the direct path and lowers confirmed reach.
	if confirmed(ix, ActionsMembers, "oidc:acme-app/web", pin) {
		t.Error("pinning deploy@main left members:acme-actions -> oidc:acme-app/web")
	}
	d := ix.WhatIf([]graph.Fix{pin})
	if d.After.ConfirmedPairs >= d.Before.ConfirmedPairs {
		t.Errorf("pinning deploy@main did not lower confirmed pairs: %d -> %d", d.Before.ConfirmedPairs, d.After.ConfirmedPairs)
	}
	// Totals count ScoringPrincipals only: filler users whose only edge is an
	// org membership add no pairs of their own.
	if sp := ix.ScoringPrincipals(); d.Before.Principals != len(sp) || len(sp) >= len(ix.Principals()) {
		t.Errorf("totals over %d principals, ScoringPrincipals %d, Principals %d", d.Before.Principals, len(sp), len(ix.Principals()))
	}
	// The report helper names the trap.
	ex := ix.PinnedExposures()
	if len(ex) != 1 || ex[0].Action != ReleaseSHA || ex[0].Via != SetupMain || ex[0].Path.Unverified {
		t.Errorf("PinnedExposures = %+v", ex)
	}
}

func TestPossibleAndCoverage(t *testing.T) {
	g := small(t)
	ix := graph.NewIndex(g)
	p, ok := ix.Reach(LegacyMembers, graph.Options{}).Paths["secret:acme-legacy/old-api"]
	if !ok || !p.Unverified {
		t.Fatalf("want a possible (unverified) path to the legacy secret, got %+v ok=%v", p, ok)
	}
	var cov bool
	for _, c := range g.Coverage {
		cov = cov || (c.Scope == "org:acme-legacy" && c.Fact == "repositories")
	}
	if !cov {
		t.Error("coverage does not list the acme-legacy repositories gap")
	}
}

func TestRunnerPlanted(t *testing.T) {
	if !confirmed(graph.NewIndex(small(t)), ActionsMembers, "runner:acme-app/worker") {
		t.Error("self-hosted runner not reachable")
	}
}

var (
	orgRe  = regexp.MustCompile(`^acme(-[a-z0-9-]+)?$`)
	userRe = regexp.MustCompile(`^(alice|bob|carol|dave|erin|user-\d{3})$`)
)

func TestSyntheticNames(t *testing.T) {
	for _, size := range []string{SizeSmall, SizeMedium} {
		g := Generate(Options{Seed: 7, Size: size})
		for _, n := range g.Nodes {
			id := n.ID
			if o := graph.OrgOf(id); o != "" && !orgRe.MatchString(strings.TrimPrefix(o, "org:")) {
				t.Errorf("%s: org name in %s", size, id)
			}
			if n.Kind == graph.KindIdentity && !userRe.MatchString(strings.TrimPrefix(id, "identity:")) {
				t.Errorf("%s: user name %s", size, id)
			}
		}
		if g.Enterprise != "acme" {
			t.Errorf("enterprise %q", g.Enterprise)
		}
	}
}

func countKind(g *graph.Graph, k graph.NodeKind) (n int) {
	for _, nd := range g.Nodes {
		if nd.Kind == k {
			n++
		}
	}
	return n
}

func TestSizes(t *testing.T) {
	for _, tc := range []struct {
		size           string
		orgs, min, max int
	}{
		{SizeSmall, 7, 55, 75},
		{SizeMedium, 20, 900, 1100},
	} {
		g := Generate(Options{Seed: 1, Size: tc.size})
		if n := countKind(g, graph.KindOrg); n != tc.orgs {
			t.Errorf("%s: %d orgs, want %d", tc.size, n, tc.orgs)
		}
		if n := countKind(g, graph.KindRepo); n < tc.min || n > tc.max {
			t.Errorf("%s: %d repos, want %d..%d", tc.size, n, tc.min, tc.max)
		}
	}
	g := Generate(Options{Seed: 1, Orgs: 2, ReposPerOrg: 3})
	if n := countKind(g, graph.KindOrg); n != 4 {
		t.Errorf("Orgs below the planted four: got %d orgs, want 4", n)
	}
}

func TestLarge(t *testing.T) {
	if testing.Short() {
		t.Skip("large demo graph")
	}
	start := time.Now()
	g := Generate(Options{Seed: 1, Size: SizeLarge})
	b := serialize(t, g)
	if el := time.Since(start); el > 5*time.Second {
		t.Errorf("large took %v, want < 5s", el)
	}
	lg, err := graph.Load(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if n := countKind(lg, graph.KindRepo); n < 9000 || n > 11000 {
		t.Errorf("large: %d repos", n)
	}
}

// TestLargeFileSize: on the large demo the compact graph file is at least
// 25% smaller than the indented one, its gzip at most 15% of the indented
// size, all three load to the same graph, and the stats add up to the file.
func TestLargeFileSize(t *testing.T) {
	if testing.Short() {
		t.Skip("large demo graph")
	}
	g := Generate(Options{Seed: 1, Size: SizeLarge})
	var indented, compact, gz bytes.Buffer
	if err := graph.Write(&indented, g, true); err != nil {
		t.Fatal(err)
	}
	if err := graph.Write(&compact, g, false); err != nil {
		t.Fatal(err)
	}
	zw := gzip.NewWriter(&gz)
	if _, err := zw.Write(compact.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	in, c, z := indented.Len(), compact.Len(), gz.Len()
	t.Logf("large demo: indented %d bytes, compact %d (%.1f%%), gzip %d (%.1f%%)", in, c, 100*float64(c)/float64(in), z, 100*float64(z)/float64(in))
	if c > in*3/4 {
		t.Errorf("compact %d bytes is more than 75%% of indented %d", c, in)
	}
	if z > in*15/100 {
		t.Errorf("gzip %d bytes is more than 15%% of indented %d", z, in)
	}
	var want *graph.Graph
	for _, data := range [][]byte{compact.Bytes(), indented.Bytes(), gz.Bytes()} {
		lg, err := graph.Load(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if want == nil {
			want = lg
		} else if !reflect.DeepEqual(want, lg) {
			t.Fatal("the compact, indented and gzip files load to different graphs")
		}
	}
	st, err := graph.ComputeStats(bytes.NewReader(gz.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if st.JSONBytes != int64(c) {
		t.Errorf("stats total %d bytes, compact file %d", st.JSONBytes, c)
	}
}

func TestValidatesClean(t *testing.T) {
	for _, size := range []string{SizeSmall, SizeMedium} {
		r, err := schema.Validate(serialize(t, Generate(Options{Seed: 1, Size: size})))
		if err != nil {
			t.Fatal(err)
		}
		if !r.Valid || len(r.Errors) != 0 || len(r.Warnings) != 0 {
			t.Errorf("%s: valid=%v errors=%v warnings=%v", size, r.Valid, r.Errors, r.Warnings)
		}
	}
}

// TestAgentStory: the planted AI agent workflow is exposed, and anyone on
// the internet who can start it ranks right after the advisory.
func TestAgentStory(t *testing.T) {
	g := Generate(Options{Seed: 1})
	ix := graph.NewIndex(g)
	n, ok := ix.Node(AgentWorkflow)
	if !ok || !graph.AgentExposed(n) {
		t.Fatalf("agent workflow %+v", n)
	}
	top := ix.TopPaths(3)
	if len(top[0].Advisories) == 0 || top[1].Principal != "external:anyone" || top[1].AgentExposed != 1 {
		t.Errorf("top = %+v", top)
	}
}

// TestOwnersStory (story 8): carol, dave and erin own five or more orgs and
// share one risk row grouped by cause; reduce_owners cuts all three and
// leaves every org its two local owners.
func TestOwnersStory(t *testing.T) {
	ix := graph.NewIndex(small(t))
	for _, p := range MultiOrgOwners {
		if n := len(ix.OwnedOrgs(p)); n < graph.DefaultOwnerThreshold {
			t.Errorf("%s owns %d orgs, want %d or more", p, n, graph.DefaultOwnerThreshold)
		}
	}
	var found bool
	for _, g := range ix.TopGroups(5) {
		if g.Cause != graph.CauseOrgOwner {
			continue
		}
		found = true
		if strings.Join(g.Members, ",") != strings.Join(MultiOrgOwners, ",") || g.Range == nil {
			t.Errorf("owner cause group = %+v", g)
		}
	}
	if !found {
		t.Error("no org_owner cause group in the top five rows")
	}
	f := ix.ReduceOwners(0)
	if strings.Join(f.Accounts(), ",") != strings.Join(MultiOrgOwners, ",") || len(f.Kept) != 0 {
		t.Errorf("reduce_owners cuts %v, keeps %v", f.Accounts(), f.Kept)
	}
	sugg := ix.SuggestFixesOwners(5, 0)
	if len(sugg) == 0 {
		t.Fatal("no suggested fixes")
	}
	if _, ok := sugg[0].Fix.(graph.ReduceOwners); !ok {
		t.Errorf("first fix = %s, want reduce_owners", sugg[0].FixID)
	}
}

// TestBotMergeStory (story 9): anyone who can open a pull request on the
// public acme-app/web gets code onto main through the AI approve +
// self-merge chain, which merges in a script with an App that bypasses the
// rules, and reaches web's OIDC trust.
func TestBotMergeStory(t *testing.T) {
	ix := graph.NewIndex(small(t))
	n, _ := ix.Node(BotMergeRepo)
	if !graph.ReviewBypassConfirmed(n) || n.Attrs[graph.AttrReviewBypassReason] != graph.ReviewBypassApp || graph.BotMergeScript(n) != MergeScript ||
		n.Attrs[graph.AttrReviewBypassAppMatch] != graph.AppMatched || graph.BotMergeApp(n) == "" {
		t.Fatalf("web review bypass attrs = %v", n.Attrs)
	}
	if got := ix.BotMergeRepos(); len(got) != 2 || got[0] != DangerRepo || got[1] != BotMergeRepo {
		t.Errorf("BotMergeRepos = %v, want story 11's %s and story 9's %s", got, DangerRepo, BotMergeRepo)
	}
	if !confirmed(ix, "external:anyone", "oidc:acme-app/web") {
		t.Error("external:anyone does not reach oidc:acme-app/web")
	}
	if s := ix.BlastRadius("external:anyone"); s.BotSelfMerge != 2 { // web (story 9) and api (story 11)
		t.Errorf("external:anyone bot_self_merge = %d", s.BotSelfMerge)
	}
	if !confirmed(ix, ActionsMembers, "oidc:acme-app/web", graph.BlockBotMerge{Repo: BotMergeRepo}) ||
		confirmed(ix, "external:anyone", "oidc:acme-app/web", graph.BlockBotMerge{Repo: BotMergeRepo}) {
		t.Error("block_bot_merge on web does not cut only the bot merge path")
	}
}

// TestDangerAgentStory (story 11): anyone can start an AI agent in dangerous
// mode on the public acme-app/api; it holds write, secrets and id-token, its
// App merges to main with no human, AGENTS.md has no code owner, and a
// supplied AWS trust reaches acme-prod-deploy. The contrast agent on
// acme-secure/infra runs in full-auto but only maintainers can start it.
func TestDangerAgentStory(t *testing.T) {
	g := small(t)
	ix := graph.NewIndex(g)
	wf, ok := ix.Node(DangerWorkflow)
	if !ok {
		t.Fatal("no claude-fix.yml workflow")
	}
	if wf.Attrs[graph.AttrAgentTools] != "dangerously_skip_permissions" || wf.Attrs[graph.AttrAgentExposure] != graph.ExposureOutsiders ||
		wf.Attrs[graph.AttrAgentGate] != graph.GateAnyone || wf.Attrs[graph.AttrAgentRefKind] != "branch" ||
		!strings.Contains(wf.Attrs[graph.AttrAgentPerms], "id-token:write") || wf.Attrs[graph.AttrAgentSecrets] != "2" {
		t.Errorf("claude-fix.yml agent attrs = %v", wf.Attrs)
	}
	var trigger, assume bool
	for _, e := range g.Edges {
		if e.From == "external:anyone" && e.To == DangerWorkflow && e.Kind == graph.CanTrigger && e.Attrs["trigger"] == "issue_comment" && e.Evidence == graph.Live {
			trigger = true
		}
		if e.From == DangerWorkflow && e.To == DangerRole && e.Kind == graph.CanAssume && e.Evidence == graph.Supplied &&
			e.Attrs[graph.AttrMatchedSub] == "repo:acme-app/*" {
			assume = true
		}
	}
	if !trigger || !assume {
		t.Errorf("outsider trigger edge %v, supplied CAN_ASSUME edge %v", trigger, assume)
	}
	repo, _ := ix.Node(DangerRepo)
	if !graph.ReviewBypassConfirmed(repo) || repo.Attrs[graph.AttrPolicyFilesUnowned] != "AGENTS.md" {
		t.Errorf("api repo attrs = %v", repo.Attrs)
	}
	if !confirmed(ix, "external:anyone", DangerRole) {
		t.Error("external:anyone does not reach acme-prod-deploy")
	}
	if !confirmed(ix, "external:anyone", "oidc:acme-app/api") {
		t.Error("external:anyone does not reach oidc:acme-app/api")
	}
	c, ok := ix.Node(ContrastAgentWF)
	if !ok || c.Attrs[graph.AttrAgentTools] != "full_auto" || c.Attrs[graph.AttrAgentExposure] != graph.ExposureMaintainer ||
		c.Attrs[graph.AttrAgentSecrets] != "0" {
		t.Errorf("contrast codex.yml attrs = %v", c.Attrs)
	}
	if confirmed(ix, "external:anyone", ContrastRepo) {
		t.Error("external:anyone reaches the contrast repo")
	}
}

// TestProtectionStory (story 10): a top path pushes into one protected repo
// (deploy: one approval) and one unprotected repo (setup).
func TestProtectionStory(t *testing.T) {
	ix := graph.NewIndex(small(t))
	notes := map[string]string{}
	for _, to := range []string{"oidc:acme-app/web", "oidc:acme-app/payments"} {
		p := ix.Reach(ActionsMembers, graph.Options{}).Paths[to]
		for _, h := range p.Hops {
			if n := ix.HopNote(h); n != "" {
				notes[h.To] = n
			}
		}
	}
	if notes["repo:acme-actions/deploy"] != "push needs 1 approval to reach `main`" ||
		notes["repo:acme-actions/setup"] != graph.NoteDirect {
		t.Errorf("hop notes = %v", notes)
	}
}
