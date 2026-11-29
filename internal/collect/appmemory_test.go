package collect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// scaledAppFake is a GitHub App host with orgs org installations of repos
// repositories each; every repository has two workflow files of about
// 1.5 KB and a direct collaborator.
func scaledAppFake(t *testing.T, orgs, repos int) (*fakeGitHub, *Client) {
	t.Helper()
	clk := newTestClock()
	f := newFakeGitHub(t)
	f.enterpriseForbidden = true
	f.pageSize = 100
	installs := map[string]int64{}
	tmpl := f.fx.Orgs[0]
	f.fx.Orgs = f.fx.Orgs[:0]
	for i := range orgs {
		o := tmpl
		o.Login = fmt.Sprintf("acme-%02d", i)
		o.Owner, o.ArchivedAt, o.Teams, o.CustomRoles, o.OutsideCollaborators = true, "", nil, nil, nil
		o.Repos = nil
		for j := range repos {
			name := fmt.Sprintf("svc-%03d", j)
			o.Repos = append(o.Repos, json.RawMessage(fmt.Sprintf(`{"name": %q, "visibility": "private", "default_branch": "main",
				"collaborators": [{"login": "alice", "role_name": "write", "permissions": {"pull": true, "push": true}}]}`, name)))
			for _, wf := range []string{"ci.yml", "deploy.yml"} {
				// Steps that differ per file, so the files compress about as
				// well as real ones.
				var steps strings.Builder
				for k := range 12 {
					sum := sha256.Sum256([]byte(o.Login + name + wf + strconv.Itoa(k)))
					steps.WriteString("      - run: ./build.sh --target " + hex.EncodeToString(sum[:])[:40] + " --step " + strconv.Itoa(k) + "\n")
				}
				f.extraWorkflows[o.Login+"/"+name+"/"+wf] = "on: [push, pull_request]\npermissions:\n  contents: read\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v4\n" + steps.String()
			}
		}
		installs[o.Login] = int64(1000 + i)
		f.fx.Orgs = append(f.fx.Orgs, o)
	}
	f.app = newFakeApp(t, clk.now, installs)
	c, err := newClient(ClientOptions{BaseURL: f.srv.URL, MaxAttempts: 3}, false)
	if err != nil {
		t.Fatal(err)
	}
	c.sleep = func(context.Context, time.Duration) error { return nil }
	c.now = clk.now
	return f, c
}

// heapPeak samples the live Go heap (after a forced GC) every 20ms until
// stop is called and returns the highest value seen: what the run holds,
// independent of when the collector would have run.
func heapPeak() (stop func() uint64) {
	runtime.GC()
	var peak atomic.Uint64
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		var ms runtime.MemStats
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			runtime.GC()
			runtime.ReadMemStats(&ms)
			if ms.HeapAlloc > peak.Load() {
				peak.Store(ms.HeapAlloc)
			}
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	})
	return func() uint64 {
		close(done)
		wg.Wait()
		return peak.Load()
	}
}

// TestAppPrefetchMemory measures, on a scaled App-mode fake, the peak Go
// heap of a collection and the peak size of the prefetch memo for
// --parallel 1, 4 and 8. It runs only with GOP_MEMORY=1 (24 orgs x 200
// repos) or GOP_MEMORY=xl (40 x 375): it is slow, and the heap of other
// tests running at the same time would blur it.
func TestAppPrefetchMemory(t *testing.T) {
	if os.Getenv("GOP_MEMORY") == "" {
		t.Skip("set GOP_MEMORY=1 to measure")
	}
	orgs, repos := 24, 200
	if os.Getenv("GOP_MEMORY") == "xl" {
		orgs, repos = 40, 375 // about 15k repositories
	}
	var graphs []string
	for _, par := range []int{1, 4, 8} {
		// One subtest per run: its fake and graph are freed before the next
		// run is measured.
		t.Run(strconv.Itoa(par), func(t *testing.T) {
			_, c := scaledAppFake(t, orgs, repos)
			var memo memoPeak
			c.logf = memo.logf
			cfg := appConfig(c, t)
			cfg.Parallel = par
			stop := heapPeak()
			start := time.Now()
			g, err := Collect(context.Background(), cfg)
			peak := stop()
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256([]byte(normalized(t, g)))
			graphs = append(graphs, hex.EncodeToString(sum[:]))
			t.Logf("parallel %d: %d orgs x %d repos, %d nodes, %d edges: peak live heap %.1f MB, memo peak %.1f MB (%d responses), %s",
				par, orgs, repos, len(g.Nodes), len(g.Edges), float64(peak)/1e6, float64(memo.bytes)/1e6, memo.entries, time.Since(start).Round(time.Millisecond))
		})
	}
	for i := 1; i < len(graphs); i++ {
		if graphs[i] != graphs[0] {
			t.Errorf("graph %d differs from the --parallel 1 graph", i)
		}
	}
}

// memoPeak reads the memo summary line endPrefetch logs.
type memoPeak struct {
	mu      sync.Mutex
	bytes   int64
	entries int
}

func (m *memoPeak) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	_, rest, ok := strings.Cut(line, "; memo peak ")
	if !ok {
		return
	}
	var entries int
	var mb float64
	if n, _ := fmt.Sscanf(rest, "%f MB in %d responses", &mb, &entries); n == 2 {
		m.mu.Lock()
		m.bytes, m.entries = int64(mb*1e6), entries
		m.mu.Unlock()
	}
}
