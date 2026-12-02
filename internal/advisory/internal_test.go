package advisory

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peleduri/gop/internal/demo"
	"github.com/peleduri/gop/internal/graph"
)

func TestPackagesLeavesOutInternal(t *testing.T) {
	g := &graph.Graph{Enterprise: "acme", Nodes: []graph.Node{
		{ID: "org:Acme-Actions", Kind: graph.KindOrg, Name: "Acme-Actions"},
		{ID: "action:acme-actions/deploy@v1", Kind: graph.KindActionRef},
		{ID: "action:acme-actions/deploy/sub@v1", Kind: graph.KindActionRef},
		{ID: "action:acme-app/build@v1", Kind: graph.KindActionRef, Attrs: map[string]string{"in_enterprise": "true"}},
		{ID: "action:acme-hidden/tool@v1", Kind: graph.KindActionRef, Attrs: map[string]string{"in_enterprise": "unknown"}},
		{ID: "action:acme-oss/checkout-ish@v2", Kind: graph.KindActionRef, Attrs: map[string]string{"in_enterprise": "false"}},
		{ID: "action:acme-oss/lint-ish/sub@v1", Kind: graph.KindActionRef},
	}}
	want := []string{"acme-oss/checkout-ish", "acme-oss/lint-ish", "acme-oss/lint-ish/sub"}
	if got := Packages(g); !reflect.DeepEqual(got, want) {
		t.Errorf("packages %v, want %v", got, want)
	}
	for _, n := range g.Nodes[1:] {
		if in := Internal(g, n); in != !strings.HasPrefix(n.ID, "action:acme-oss/") {
			t.Errorf("Internal(%s) = %v", n.ID, in)
		}
	}
}

func demoOrgs(g *graph.Graph) []string {
	var orgs []string
	for _, n := range g.Nodes {
		if n.Kind == graph.KindOrg {
			orgs = append(orgs, n.Name)
		}
	}
	return orgs
}

func TestPackagesDemoHasNoEnterpriseOrg(t *testing.T) {
	g := demo.Generate(demo.Options{Seed: 1, Size: demo.SizeSmall})
	orgs := demoOrgs(g)
	if len(orgs) == 0 {
		t.Fatal("the demo graph has no org nodes")
	}
	pkgs := Packages(g)
	if len(pkgs) == 0 {
		t.Fatal("the demo graph has public actions to query")
	}
	for _, p := range pkgs {
		owner := strings.SplitN(p, "/", 2)[0]
		for _, o := range orgs {
			if strings.EqualFold(owner, o) {
				t.Errorf("package %s is owned by enterprise org %s", p, o)
			}
		}
	}
}

// TestLiveNeverSendsInternalNames runs live mode on the demo graph against a
// fake OSV API that keeps every request it gets.
func TestLiveNeverSendsInternalNames(t *testing.T) {
	var mu sync.Mutex
	var sent []string // method, path and body of each request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		sent = append(sent, r.Method+" "+r.URL.String()+" "+string(b))
		mu.Unlock()
		if r.URL.Path != "/v1/querybatch" {
			http.NotFound(w, r)
			return
		}
		var q struct {
			Queries []json.RawMessage `json:"queries"`
		}
		if err := json.Unmarshal(b, &q); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res := make([]struct{}, len(q.Queries))
		_ = json.NewEncoder(w).Encode(map[string]any{"results": res})
	}))
	defer srv.Close()

	g := demo.Generate(demo.Options{Seed: 1, Size: demo.SizeSmall})
	var internal []string
	for _, n := range g.Nodes {
		if n.Kind == graph.KindActionRef && Internal(g, n) {
			internal = append(internal, n.ID)
		}
	}
	if len(internal) == 0 {
		t.Fatal("the demo graph has no enterprise-internal action refs")
	}
	db, err := Resolve(context.Background(), g, "", true, srv.Client(), srv.URL, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) == 0 {
		t.Fatal("no request reached the fake OSV API")
	}
	for _, req := range sent {
		low := strings.ToLower(req)
		for _, o := range demoOrgs(g) {
			if strings.Contains(low, `"`+strings.ToLower(o)+`/`) {
				t.Errorf("request names enterprise org %s: %s", o, req)
			}
		}
		for _, id := range internal {
			r, _ := RefOf(graph.Node{ID: id})
			if strings.Contains(low, strings.ToLower(`"`+r.Owner+"/"+r.Repo+`"`)) {
				t.Errorf("request names internal action %s: %s", id, req)
			}
		}
	}
	st := Annotate(g, db)
	if st.NotQueried != len(internal) {
		t.Errorf("not queried %d, want %d", st.NotQueried, len(internal))
	}
	covered := map[string]bool{}
	for _, c := range g.Coverage {
		if c.Fact == graph.CoverageAdvisories && c.Reason == notQueriedReason {
			covered[c.Scope] = true
		}
	}
	for _, id := range internal {
		if !covered[id] {
			t.Errorf("%s has no not-queried coverage entry", id)
		}
	}
	// Offline data is not filtered: an internal ref is still matched.
	offline := NewDB("fixture", time.Now(), nil)
	if st := Annotate(g, offline); st.NotQueried != 0 {
		t.Errorf("offline run marked %d refs not queried", st.NotQueried)
	}
	for _, c := range g.Coverage {
		if c.Reason == notQueriedReason {
			t.Errorf("offline run kept the live coverage entry %+v", c)
		}
	}
}
