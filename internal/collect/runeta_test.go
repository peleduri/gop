package collect

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/testutil"
)

// fakeClock is the time of a collection driven by a fake GitHub: requests
// take latency each and sleeps advance it at once.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (c *fakeClock) sleep(ctx context.Context, d time.Duration) error {
	c.advance(d)
	return ctx.Err()
}

// rateLimited makes f take latency of fake time per request and report an
// hourly budget of limit per API (REST, GraphQL) on the clock, resetting
// on the hour from the start. requests counts the requests f served.
type rateLimited struct {
	clock    *fakeClock
	limit    int
	mu       sync.Mutex
	left     map[bool]int
	resetAt  time.Time
	requests int
	resets   int
}

func newRateLimited(f *fakeGitHub, clock *fakeClock, limit int, latency time.Duration) *rateLimited {
	rl := &rateLimited{clock: clock, limit: limit, left: map[bool]int{false: limit, true: limit}, resetAt: clock.now().Add(time.Hour)}
	wrapFake(f, func(w http.ResponseWriter, r *http.Request) bool {
		clock.advance(latency)
		now := clock.now()
		gql := strings.HasSuffix(r.URL.Path, "/graphql")
		rl.mu.Lock()
		if !now.Before(rl.resetAt) {
			rl.left = map[bool]int{false: limit, true: limit}
			for !now.Before(rl.resetAt) {
				rl.resetAt = rl.resetAt.Add(time.Hour)
			}
			rl.resets++
		}
		rl.left[gql]--
		rl.requests++
		left, reset := rl.left[gql], rl.resetAt
		rl.mu.Unlock()
		res := "core"
		if gql {
			res = "graphql"
		}
		w.Header().Set("X-RateLimit-Resource", res)
		w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(max(left, 0)))
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
		return false
	})
	return rl
}

func (rl *rateLimited) served() int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return rl.requests
}

// clockLog records log lines with the fake time they were written at.
type clockLog struct {
	clock *fakeClock
	mu    sync.Mutex
	at    []time.Time
	lines []string
}

func (l *clockLog) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.at = append(l.at, l.clock.now())
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

// A run that waits for two rate-limit resets logs at least every minute of
// (fake) time: the waits carry heartbeat lines with the phase and the ETA.
func TestCollectHeartbeatDuringWaits(t *testing.T) {
	clock := newFakeClock()
	f := newFakeGitHub(t)
	rl := newRateLimited(f, clock, 30, 200*time.Millisecond)
	log := &clockLog{clock: clock}
	c := f.client(t)
	c.now, c.sleep, c.logf = clock.now, clock.sleep, log.logf
	if _, err := Collect(context.Background(), Config{Enterprise: "acme", Client: c, Reserve: 5, Logf: log.logf}); err != nil {
		t.Fatal(err)
	}
	if rl.resets < 2 {
		t.Fatalf("the run waited for %d resets, want at least 2; the fixture is too small for the test", rl.resets)
	}
	beats := 0
	for i, line := range log.lines {
		if strings.HasPrefix(line, "collect: waiting for ") {
			beats++
			if !strings.Contains(line, " left | phase ") || !strings.Contains(line, "| eta ") {
				t.Errorf("heartbeat without position or ETA: %q", line)
			}
		}
		if i == 0 {
			continue
		}
		if gap := log.at[i].Sub(log.at[i-1]); gap > heartbeatEvery {
			t.Errorf("%s of silence before %q", gap, line)
		}
	}
	if beats < 30 {
		t.Errorf("%d heartbeat lines over two waits of up to an hour, want many", beats)
	}
	for _, line := range log.lines {
		if len(line) > 220 {
			t.Errorf("line of %d characters: %q", len(line), line)
		}
	}
}

// Every phase of the run reports progress with a total when it has work.
// No single fixture gives every phase work, so the phases seen across three
// runs must cover them all.
func TestEveryPhaseReportsProgress(t *testing.T) {
	yes := true
	plants := []func(*fakeGitHub){
		func(f *fakeGitHub) {
			botTokenPlant(t, f, &yes, false)
			f.extraWorkflows["acme-app/api/deploy-env.yml"] = envDeployWF
		},
		func(f *fakeGitHub) { plantIndirect(t, f) },
		func(f *fakeGitHub) { botScriptPlant(t, f, "merge.py", false) },
	}
	seen := map[string]Progress{}
	for _, plant := range plants {
		f := newFakeGitHub(t)
		plant(f)
		last := map[string]Progress{}
		cfg := Config{Enterprise: "acme", Client: f.client(t), Progress: func(p Progress) {
			if old, ok := last[p.Phase]; ok && p.Done < old.Done {
				t.Errorf("%s: Done went back from %d to %d", p.Phase, old.Done, p.Done)
			}
			if p.Done > p.Total {
				t.Errorf("%s: Done %d > Total %d", p.Phase, p.Done, p.Total)
			}
			last[p.Phase] = p
		}}
		if _, err := Collect(context.Background(), cfg); err != nil {
			t.Fatal(err)
		}
		for ph, p := range last {
			if p.Total == 0 || p.Done != p.Total {
				t.Errorf("phase %s ended at %d/%d", ph, p.Done, p.Total)
			}
			seen[ph] = p
		}
	}
	for i, ph := range runPhases {
		p, ok := seen[ph]
		if !ok {
			t.Errorf("phase %s: no progress", ph)
			continue
		}
		if p.PhaseIndex != i+1 || p.PhaseCount != len(runPhases) {
			t.Errorf("phase %s position %d/%d, want %d/%d", ph, p.PhaseIndex, p.PhaseCount, i+1, len(runPhases))
		}
	}
}

// PhaseRepos reports the repositories of the org being read.
func TestReposPhaseReportsRepos(t *testing.T) {
	f := newFakeGitHub(t)
	var subs []Progress
	cfg := Config{Enterprise: "acme", Client: f.client(t), Progress: func(p Progress) {
		if p.Phase == PhaseRepos && p.SubTotal > 0 {
			subs = append(subs, p)
		}
	}}
	if _, err := Collect(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if len(subs) < 5 {
		t.Fatalf("%d per-repo updates in the repos phase", len(subs))
	}
	if s := subs[len(subs)-1].String(); !strings.Contains(s, " repos in this org)") || !strings.HasPrefix(s, "phase 4/16 repos ") {
		t.Errorf("line = %q", s)
	}
}

// On a scaled fake that waits for rate-limit resets, the ETA printed once a
// quarter of the requests went out is within 25% of the time the run then
// still took.
func TestETAAccuracy(t *testing.T) {
	if testing.Short() {
		t.Skip("collects many synthetic repos")
	}
	f := newFakeGitHub(t)
	f.pageSize = 100 // GitHub's page size: listing is not the run's main cost
	plantTokenRepos(t, f, "write")
	clock := newFakeClock()
	// A first run counts the requests, the second is timed.
	probe := newRateLimited(f, clock, 1_000_000, 0)
	if _, err := Collect(context.Background(), Config{Enterprise: "acme", Client: f.client(t)}); err != nil {
		t.Fatal(err)
	}
	total := probe.served()

	f = newFakeGitHub(t)
	f.pageSize = 100
	plantTokenRepos(t, f, "write")
	clock = newFakeClock()
	// An hourly budget above the reserve of 40% of the requests, so the
	// run waits for two resets, and a second per request. The quarter mark
	// is well inside a window: the ETA is right when the requests left are
	// estimated within a few tens of percent.
	const reserve = 10
	rl := newRateLimited(f, clock, total*2/5+reserve, time.Second)
	c := f.client(t)
	c.now, c.sleep = clock.now, clock.sleep
	type mark struct {
		at  time.Time
		eta time.Duration
	}
	var at25 *mark
	cfg := Config{Enterprise: "acme", Client: c, Reserve: reserve, Progress: func(p Progress) {
		if at25 == nil && p.ETA > 0 && rl.served() >= total/4 {
			at25 = &mark{clock.now(), p.ETA}
		}
	}}
	if _, err := Collect(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if at25 == nil {
		t.Fatal("no ETA after a quarter of the requests")
	}
	actual := clock.now().Sub(at25.at)
	t.Logf("ETA at 25%% of %d requests = %s, actual %s, resets %d", total, at25.eta, actual, rl.resets)
	if diff := (at25.eta - actual).Abs(); diff > actual/4 {
		t.Errorf("ETA at 25%% of %d requests = %s, the run took %s more (resets %d)", total, at25.eta, actual, rl.resets)
	}
}

func TestFormatETA(t *testing.T) {
	for d, want := range map[time.Duration]string{
		3*time.Hour + 10*time.Minute + 20*time.Second: "3h10m",
		12*time.Minute + 29*time.Second:               "12m",
		40 * time.Second:                              "40s",
		100 * time.Millisecond:                        "1s",
	} {
		if got := formatETA(d); got != want {
			t.Errorf("formatETA(%s) = %q, want %q", d, got, want)
		}
	}
}

// In token mode, collect logs the gop doctor estimate once the orgs are
// listed, and recommends GitHub App mode only above the doctor threshold.
func TestUpfrontEstimate(t *testing.T) {
	var out strings.Builder
	for _, c := range []struct {
		name   string
		totals map[string]int
		rec    bool
	}{
		{"small", nil, false},
		{"large", map[string]int{"acme-app": 40000, "acme-actions": 2500}, true},
	} {
		f := newFakeGitHub(t)
		f.gqlRepoTotals = c.totals
		var lines []string
		cl := f.client(t)
		cl.logf = func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
		if _, err := Collect(context.Background(), Config{Enterprise: "acme", Client: cl}); err != nil {
			t.Fatal(err)
		}
		rec := false
		out.WriteString("## " + c.name + "\n")
		for _, l := range lines {
			if strings.HasPrefix(l, "collect: estimate:") || strings.HasPrefix(l, "collect: recommendation:") {
				out.WriteString(l + "\n")
				rec = rec || strings.HasPrefix(l, "collect: recommendation:")
			}
		}
		if rec != c.rec {
			t.Errorf("%s: recommendation printed = %v, want %v", c.name, rec, c.rec)
		}
	}
	testutil.Golden(t, "collect_estimate.txt", []byte(out.String()))
}
