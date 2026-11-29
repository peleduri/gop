package collect

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/report"
	"github.com/peleduri/gop/internal/schema"
	"github.com/peleduri/gop/internal/testutil"
)

// wrapFake routes every request to f through mw first; when mw returns
// true it has answered the request and f does not see it.
func wrapFake(f *fakeGitHub, mw func(w http.ResponseWriter, r *http.Request) bool) {
	f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !mw(w, r) {
			f.handle(w, r)
		}
	})
}

// fullRunRequests is how many requests an uninterrupted collection of the
// fixture sends.
func fullRunRequests(t *testing.T, cfg Config) (*graph.Graph, int) {
	t.Helper()
	f := newFakeGitHub(t)
	f.etags = true
	cfg.Enterprise, cfg.Client = "acme", f.client(t)
	g, err := Collect(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return g, f.requests
}

func wantPartial(t *testing.T, g *graph.Graph, err error, reason string) {
	t.Helper()
	var pe *PartialError
	if !errors.As(err, &pe) || pe.Reason != reason {
		t.Fatalf("err = %v, want a *PartialError with reason %s", err, reason)
	}
	if g == nil {
		t.Fatal("a stopped run returned no graph")
	}
	if !g.Partial || g.PartialReason != reason {
		t.Fatalf("partial = %v, reason %q; want true, %q", g.Partial, g.PartialReason, reason)
	}
	n := 0
	for _, c := range g.Coverage {
		if strings.HasPrefix(c.Reason, graph.CoverageNotCollected) {
			n++
			if !strings.HasPrefix(c.Fact, "phase:") || c.NeedsFix == "" {
				t.Errorf("stopped coverage %+v: want a phase: fact and a fix", c)
			}
		}
	}
	if n == 0 {
		t.Error("no coverage entry says what the stopped run did not collect")
	}
}

func TestCollectInterruptedWritesPartialGraph(t *testing.T) {
	_, total := fullRunRequests(t, Config{})
	for _, after := range []int{1, total / 4, total / 2, total - 2} {
		t.Run(strconv.Itoa(after), func(t *testing.T) {
			f := newFakeGitHub(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.cancelAfter, f.cancel = after, cancel
			g, err := Collect(ctx, Config{Enterprise: "acme", Client: f.client(t)})
			wantPartial(t, g, err, graph.PartialInterrupted)

			var buf bytes.Buffer
			if err := WriteGraph(&buf, g); err != nil {
				t.Fatal(err)
			}
			res, err := schema.Validate(buf.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if !res.Valid || !res.Partial || res.PartialReason != graph.PartialInterrupted {
				t.Fatalf("validate: valid %v partial %v %q, errors %v", res.Valid, res.Partial, res.PartialReason, res.Errors)
			}
			if !slices.ContainsFunc(res.Warnings, func(p schema.Problem) bool { return p.Pointer == "/partial" }) {
				t.Errorf("validate warnings %v: want one at /partial", res.Warnings)
			}
			for _, p := range res.Warnings {
				if strings.Contains(p.Message, "no coverage entry") {
					t.Errorf("not_visible fact without coverage: %s", p)
				}
			}
			loaded, err := graph.Load(&buf)
			if err != nil {
				t.Fatal(err)
			}
			for format, want := range map[string]string{"html": `class="partial"`, "md": "**Warning:** Partial graph: the run was interrupted"} {
				var out bytes.Buffer
				if err := report.Render(&out, loaded, report.Options{Format: format}); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(out.String(), want) {
					t.Errorf("%s report lacks the partial banner %q", format, want)
				}
			}
		})
	}
}

func TestCollectStopsAtMaxRequests(t *testing.T) {
	want, total := fullRunRequests(t, Config{})
	for _, max := range []int{1, 7, total / 2, total - 1} {
		t.Run(strconv.Itoa(max), func(t *testing.T) {
			f := newFakeGitHub(t)
			g, err := Collect(context.Background(), Config{Enterprise: "acme", Client: f.client(t), MaxRequests: max})
			wantPartial(t, g, err, graph.PartialMaxRequests)
			if f.requests != max {
				t.Errorf("sent %d requests, want exactly the budget %d", f.requests, max)
			}
		})
	}
	f := newFakeGitHub(t)
	g, err := Collect(context.Background(), Config{Enterprise: "acme", Client: f.client(t), MaxRequests: total})
	if err != nil || g.Partial {
		t.Fatalf("a budget of the whole run stopped it: %v (partial %v)", err, g != nil && g.Partial)
	}
	if normalized(t, g) != normalized(t, want) {
		t.Error("a run within its budget differs from an unbudgeted run")
	}
}

var reposPathRe = regexp.MustCompile(`^/orgs/([^/]+)/repos$`)

// repoListOrder collects the fixture with cfg and returns the orgs in the
// order their repositories were first listed.
func repoListOrder(t *testing.T, cfg Config) (*graph.Graph, []string) {
	t.Helper()
	f := newFakeGitHub(t)
	var (
		mu    sync.Mutex
		order []string
	)
	wrapFake(f, func(_ http.ResponseWriter, r *http.Request) bool {
		if m := reposPathRe.FindStringSubmatch(r.URL.Path); m != nil {
			mu.Lock()
			if !slices.Contains(order, m[1]) {
				order = append(order, m[1])
			}
			mu.Unlock()
		}
		return false
	})
	cfg.Enterprise, cfg.Client = "acme", f.client(t)
	g, err := Collect(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return g, order
}

func TestCollectPriorityOrgsFirst(t *testing.T) {
	g, order := repoListOrder(t, Config{Priority: []string{"ACME-secure", "acme-legacy", "acme-nonexistent"}})
	if len(order) < 3 || order[0] != "acme-secure" || order[1] != "acme-legacy" {
		t.Fatalf("repo listing order %v: want acme-secure, acme-legacy first", order)
	}
	// The rest go by member count, largest first.
	def, dorder := repoListOrder(t, Config{})
	members := func(org string) int {
		for _, n := range def.Nodes {
			if n.ID == "org:"+org {
				m, err := strconv.Atoi(n.Attrs[graph.AttrMembers])
				if err != nil {
					return -1
				}
				return m
			}
		}
		return -1
	}
	if !slices.IsSortedFunc(dorder, func(a, b string) int { return members(b) - members(a) }) {
		t.Errorf("default order %v is not by member count, largest first", dorder)
	}
	// Coverage is listed in collection order; everything else is sorted.
	if sortedCoverage(t, g) != sortedCoverage(t, def) {
		t.Error("the collection order changed the graph")
	}
}

// sortedCoverage is normalized with the coverage entries sorted.
func sortedCoverage(t *testing.T, g *graph.Graph) string {
	t.Helper()
	cp := *g
	cp.Coverage = slices.Clone(g.Coverage)
	slices.SortFunc(cp.Coverage, func(a, b graph.Coverage) int {
		return strings.Compare(a.Scope+"\x00"+a.Fact, b.Scope+"\x00"+b.Fact)
	})
	return normalized(t, &cp)
}

// rateFake makes f report a per-API remaining count that every request
// lowers, resetting to start when the client sleeps for the reset. lowest
// is the smallest count a request left. With noReset the reset time is
// never sent.
type rateFake struct {
	mu        sync.Mutex
	remaining map[bool]int
	lowest    int
	start     int
	resets    int
}

func newRateFake(t *testing.T, f *fakeGitHub, start int, noReset bool) (*rateFake, *Client) {
	rf := &rateFake{remaining: map[bool]int{false: start, true: start}, lowest: start, start: start}
	resetAt := time.Now().Add(30 * time.Minute).Unix()
	wrapFake(f, func(w http.ResponseWriter, r *http.Request) bool {
		gql := strings.HasSuffix(r.URL.Path, "/graphql")
		rf.mu.Lock()
		rf.remaining[gql]--
		rem := rf.remaining[gql]
		rf.lowest = min(rf.lowest, rem)
		rf.mu.Unlock()
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(rem))
		if !noReset {
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(resetAt, 10))
		}
		return false
	})
	c := f.client(t)
	var slept time.Duration
	c.sleep = func(ctx context.Context, d time.Duration) error {
		// The reserve wait comes in heartbeat steps of at most a minute;
		// retry backoffs are seconds.
		rf.mu.Lock()
		if slept += d; slept > 20*time.Minute {
			rf.remaining = map[bool]int{false: rf.start, true: rf.start}
			rf.resets++
			slept = 0
		}
		rf.mu.Unlock()
		return ctx.Err()
	}
	return rf, c
}

func TestCollectReserveWaitsForReset(t *testing.T) {
	want, _ := fullRunRequests(t, Config{})
	const reserve = 15
	f := newFakeGitHub(t)
	rf, c := newRateFake(t, f, 40, false)
	g, err := Collect(context.Background(), Config{Enterprise: "acme", Client: c, Reserve: reserve})
	if err != nil {
		t.Fatal(err)
	}
	if rf.lowest < reserve {
		t.Errorf("a request left %d remaining, below the reserve %d", rf.lowest, reserve)
	}
	if rf.resets == 0 {
		t.Error("the run never waited for a reset; the fixture is too small for the test")
	}
	if g.Partial || normalized(t, g) != normalized(t, want) {
		t.Error("waiting for resets changed the graph")
	}
}

func TestCollectReserveStopsWhenItCannotWait(t *testing.T) {
	const reserve = 15
	f := newFakeGitHub(t)
	rf, c := newRateFake(t, f, 40, true)
	g, err := Collect(context.Background(), Config{Enterprise: "acme", Client: c, Reserve: reserve})
	wantPartial(t, g, err, graph.PartialReserve)
	if rf.lowest < reserve {
		t.Errorf("a request left %d remaining, below the reserve %d", rf.lowest, reserve)
	}
}

func TestCollectRateLimitExhaustedWritesPartial(t *testing.T) {
	f := newFakeGitHub(t)
	reset := strconv.FormatInt(time.Now().Add(2*time.Hour).Unix(), 10)
	var (
		mu sync.Mutex
		n  int
	)
	wrapFake(f, func(w http.ResponseWriter, _ *http.Request) bool {
		mu.Lock()
		n++
		limited := n > 10
		mu.Unlock()
		if !limited {
			return false
		}
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", reset)
		writeJSON(w, http.StatusForbidden, map[string]string{"message": "API rate limit exceeded"})
		return true
	})
	g, err := Collect(context.Background(), Config{Enterprise: "acme", Client: f.client(t)})
	wantPartial(t, g, err, graph.PartialRateLimit)
	if n > 12 {
		t.Errorf("sent %d requests after the rate limit ran out, want the run to stop at once", n-10)
	}
}

func TestResumeCompletesPartialRun(t *testing.T) {
	want, total := fullRunRequests(t, Config{DisableGraphQLBatch: true})
	f := newFakeGitHub(t)
	f.etags = true
	dir := filepath.Join(t.TempDir(), "gop-cache")
	g, err := Collect(context.Background(), Config{Enterprise: "acme", Client: f.client(t), CacheDir: dir,
		DisableGraphQLBatch: true, MaxRequests: total / 2})
	wantPartial(t, g, err, graph.PartialMaxRequests)
	f.resetCounts()
	got, err := collectCached(t, context.Background(), f, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Partial {
		t.Error("the resumed run is still partial")
	}
	if f.requests >= total {
		t.Errorf("the resumed run sent %d requests, the whole run takes %d: nothing was resumed", f.requests, total)
	}
	if normalized(t, got) != normalized(t, want) {
		t.Error("the resumed graph differs from an uninterrupted run's")
	}
}

func TestMergeKeepsPartial(t *testing.T) {
	base, _ := fullRunRequests(t, Config{})
	f := newFakeGitHub(t)
	fresh, err := Collect(context.Background(), Config{Enterprise: "acme", Client: f.client(t), Orgs: []string{"acme-app"}, MaxRequests: 5})
	wantPartial(t, fresh, err, graph.PartialMaxRequests)
	merged, err := MergeWith(base, fresh, []string{"acme-app"}, MergeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !merged.Partial || merged.PartialReason != graph.PartialMaxRequests {
		t.Errorf("merged: partial %v reason %q, want the partial re-collection's", merged.Partial, merged.PartialReason)
	}
}

// TestMergeIntoStoppedKeepsOtherOrgs stops a MergeInto run early: Collect
// returns the partial merged graph, which keeps every fact of the orgs it
// did not re-collect and says what the re-collected org is missing.
func TestMergeIntoStoppedKeepsOtherOrgs(t *testing.T) {
	base, _ := fullRunRequests(t, Config{})
	f := newFakeGitHub(t)
	merged, err := Collect(context.Background(), Config{Enterprise: "acme", Client: f.client(t),
		Orgs: []string{"acme-app"}, MergeInto: base, MaxRequests: 5})
	wantPartial(t, merged, err, graph.PartialMaxRequests)
	ids := map[string]bool{}
	for _, n := range merged.Nodes {
		ids[n.ID] = true
	}
	kept := 0
	for _, n := range base.Nodes {
		if o := nodeOrg(n.ID); o != "" && o != "acme-app" {
			kept++
			if !ids[n.ID] {
				t.Errorf("the partial merge dropped %s of an org it did not re-collect", n.ID)
			}
		}
	}
	if kept == 0 {
		t.Fatal("fixture: base should hold nodes of other orgs")
	}
	gap := false
	for _, c := range merged.Coverage {
		gap = gap || (c.Scope == "org:acme-app" && strings.HasPrefix(c.Fact, "phase:"))
	}
	if !gap {
		t.Error("the partial merge does not list the phases acme-app missed in coverage")
	}
	if err := validateMerged(merged); err != nil {
		t.Error(err)
	}
}

// gqlBodies counts GraphQL request bodies.
func gqlBodies(f *fakeGitHub) map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int{}
	for _, b := range f.gqlAll {
		out[b]++
	}
	return out
}

// A run stopped after half of the batched workflow reads, then resumed,
// sends no GraphQL query the first run completed, and its graph equals an
// uninterrupted run's. A run after a completed one sends every query again.
func TestResumeSkipsRecordedGraphQL(t *testing.T) {
	ref := newFakeGitHub(t)
	ref.etags = true
	want, err := Collect(context.Background(), Config{Enterprise: "acme", Client: ref.client(t)})
	if err != nil {
		t.Fatal(err)
	}
	var files []int // request numbers of the batched workflow reads
	for i, b := range ref.gqlAll {
		if strings.Contains(b, "object(expression:") {
			files = append(files, ref.gqlAt[i])
		}
	}
	if len(files) < 2 {
		t.Fatalf("the fixture sends %d batched workflow reads, want at least 2", len(files))
	}
	refQueries := len(ref.gqlAll)

	f := newFakeGitHub(t)
	f.etags = true
	dir := filepath.Join(t.TempDir(), "gop-cache")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.cancelAfter, f.cancel = files[len(files)/2-1], cancel
	if _, err := collectCachedBatch(t, ctx, f, dir, true, nil); err == nil {
		t.Fatal("the interrupted run succeeded")
	}
	first := gqlBodies(f)
	done := 0
	for b := range first {
		if strings.Contains(b, "object(expression:") {
			done++
		}
	}
	if done != len(files)/2 {
		t.Fatalf("the interrupted run completed %d workflow batches, want %d", done, len(files)/2)
	}

	f.resetCounts()
	f.mu.Lock()
	f.cancelAfter = 0
	f.mu.Unlock()
	var st RequestStats
	got, err := collectCachedBatch(t, context.Background(), f, dir, true, &st)
	if err != nil {
		t.Fatal(err)
	}
	for b, n := range gqlBodies(f) {
		if first[b] > 0 {
			t.Errorf("the resumed run sent again (%d times) a query the first run completed: %.120s", n, b)
		}
	}
	t.Logf("GraphQL queries: %d in a full run; %d completed before the stop; %d sent and %d resumed by the resumed run",
		refQueries, len(first), len(f.gqlAll), st.Total.Resumed)
	if fe, _ := endpointByName(st, "graphql files"); fe.Resumed != len(files)/2 {
		t.Errorf("graphql files resumed %d, want %d", fe.Resumed, len(files)/2)
	}
	if st.Cache == nil || st.Cache.Resumed < len(first) {
		t.Errorf("cache stats %+v, want at least the %d recorded GraphQL answers resumed", st.Cache, len(first))
	}
	if normalized(t, got) != normalized(t, want) {
		t.Errorf("the resumed graph differs from an uninterrupted run's:\n%s",
			testutil.UnifiedDiff(normalized(t, want), normalized(t, got)))
	}

	// The resumed run completed: the next run, resume or not, asks again.
	for _, resume := range []bool{false, true} {
		f.resetCounts()
		if _, err := collectCachedBatch(t, context.Background(), f, dir, resume, nil); err != nil {
			t.Fatal(err)
		}
		if n := len(gqlBodies(f)); n == 0 || len(f.gqlAll) != refQueries {
			t.Errorf("resume=%v after a completed run: %d GraphQL queries sent, want all %d", resume, len(f.gqlAll), refQueries)
		}
	}
	checkCacheModes(t, dir)
	grepCache(t, dir, testToken)
}

// collectCachedBatch is collectCached with batched GraphQL reads on.
func collectCachedBatch(t *testing.T, ctx context.Context, f *fakeGitHub, dir string, resume bool, st *RequestStats) (*graph.Graph, error) {
	t.Helper()
	cfg := Config{Enterprise: "acme", Client: f.client(t), CacheDir: dir, Resume: resume}
	if st != nil {
		cfg.Stats = func(s RequestStats) { *st = s }
	}
	return Collect(ctx, cfg)
}
