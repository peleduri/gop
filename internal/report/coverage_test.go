package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
)

// notOwnerCoverage is 3 orgs whose token is not an owner (500 repos x 4
// facts each) plus 10 repos with a unique error.
func notOwnerCoverage() []graph.Coverage {
	var cov []graph.Coverage
	for _, org := range []string{"acme-a", "acme-b", "acme-c"} {
		for r := range 500 {
			for _, f := range []string{"collaborators", "branch_protection", "workflow_defaults", "environments"} {
				cov = append(cov, graph.Coverage{Scope: fmt.Sprintf("repo:%s/r%03d", org, r), Fact: f,
					Reason: "token is not an org owner", NeedsFix: "org owner on " + org})
			}
		}
	}
	for i := range 10 {
		cov = append(cov, graph.Coverage{Scope: fmt.Sprintf("repo:acme-app/svc%d", i), Fact: "workflows",
			Reason: fmt.Sprintf("unexpected contents response %d", i), NeedsFix: fmt.Sprintf("check acme-app/svc%d", i)})
	}
	return cov
}

func TestCoverageViewGroupsByOrg(t *testing.T) {
	cov := notOwnerCoverage()
	v := coverageView(cov)
	if v.Total != len(cov) {
		t.Fatalf("Total = %d, want %d", v.Total, len(cov))
	}
	if len(v.Rows) != 13 || v.More != 0 {
		t.Fatalf("%d rows, %d more; want 3 grouped + 10 single", len(v.Rows), v.More)
	}
	for i, r := range v.Rows[:3] {
		if r.Single || r.N != 2000 || r.Reason != "token is not an org owner" || r.NeedsFix != "org owner on "+r.Where {
			t.Errorf("grouped row %d = %+v", i, r)
		}
		want := "branch_protection, collaborators, environments, workflow_defaults on 500 repos (e.g. " + r.Where + "/r000, " + r.Where + "/r001, " + r.Where + "/r002, +497 more)"
		if r.Facts != want {
			t.Errorf("row %d facts = %q, want %q", i, r.Facts, want)
		}
	}
	for _, r := range v.Rows[3:] {
		if !r.Single || r.N != 1 {
			t.Errorf("single row = %+v", r)
		}
	}
	if want := "6,010 facts not visible to the token on 4 orgs; 6,000 of them on 3 orgs: token is not an org owner."; v.Line != want {
		t.Errorf("Line = %q, want %q", v.Line, want)
	}
	if got := covSum(v); got != len(cov) {
		t.Errorf("rows sum to %d, want %d", got, len(cov))
	}
}

func covSum(v covView) int {
	n := v.More
	for _, r := range v.Rows {
		n += r.N
	}
	return n
}

// TestCoverageViewSinglesCapped: entries that group with nothing are capped
// with a "more" line and still counted.
func TestCoverageViewSinglesCapped(t *testing.T) {
	var cov []graph.Coverage
	for i := range 45 {
		cov = append(cov, graph.Coverage{Scope: fmt.Sprintf("repo:acme-app/r%d", i), Fact: "workflows",
			Reason: fmt.Sprintf("error %d", i), NeedsFix: fmt.Sprintf("fix %d", i)})
	}
	v := coverageView(cov)
	if len(v.Rows) != maxCovSingles || v.More != 45-maxCovSingles || covSum(v) != 45 {
		t.Fatalf("%d rows, %d more, sum %d", len(v.Rows), v.More, covSum(v))
	}
	if !strings.HasPrefix(v.MoreLine, "25 more single entries are not listed here") {
		t.Errorf("MoreLine = %q", v.MoreLine)
	}
}

// TestCoverageViewSumProperty: on random coverage no entry is dropped, the
// rows never exceed orgs + maxCovSingles, and the summary counts every entry.
func TestCoverageViewSumProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	for iter := range 200 {
		n := rng.IntN(400)
		orgs := map[string]bool{}
		var cov []graph.Coverage
		for range n {
			org := fmt.Sprintf("acme-%d", rng.IntN(6))
			scope := "org:" + org
			switch rng.IntN(3) {
			case 1:
				scope = fmt.Sprintf("repo:%s/r%d", org, rng.IntN(50))
			case 2:
				scope = fmt.Sprintf("workflow:%s/r%d/.github/workflows/ci.yml", org, rng.IntN(50))
			}
			orgs[org] = true
			cov = append(cov, graph.Coverage{Scope: scope, Fact: fmt.Sprintf("f%d", rng.IntN(5)),
				Reason: fmt.Sprintf("reason %d: detail %d", rng.IntN(3), rng.IntN(4)), NeedsFix: fmt.Sprintf("fix %d on %s", rng.IntN(2), org)})
		}
		v := coverageView(cov)
		if covSum(v) != n || v.Total != n {
			t.Fatalf("iter %d: rows sum to %d (total %d), want %d", iter, covSum(v), v.Total, n)
		}
		grouped := 0
		for _, r := range v.Rows {
			if !r.Single {
				grouped++
			}
		}
		// At most one grouped row per (org, reason class, fix) and the
		// capped singles.
		if limit := len(orgs)*3*2 + maxCovSingles; len(v.Rows) > limit {
			t.Fatalf("iter %d: %d rows, limit %d", iter, len(v.Rows), limit)
		}
		if n > 0 && !strings.HasPrefix(v.Line, numPlural(n, "fact", "facts")+" not visible") {
			t.Fatalf("iter %d: line %q does not count %d", iter, v.Line, n)
		}
	}
}

// TestCoverageSectionScale: the Markdown table and the HTML embedded data
// hold the grouped rows, not one row per entry.
func TestCoverageSectionScale(t *testing.T) {
	g := loadAcme(t)
	g.Coverage = notOwnerCoverage()
	var md bytes.Buffer
	if err := Render(&md, g, Options{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	sec := md.String()[strings.Index(md.String(), "## Coverage"):]
	rows := 0
	for _, l := range strings.Split(sec, "\n") {
		if strings.HasPrefix(l, "| ") && !strings.HasPrefix(l, "| Where ") {
			rows++
		}
	}
	if rows != 13 {
		t.Errorf("Markdown Coverage table has %d rows, want 13", rows)
	}
	if !strings.Contains(sec, "6,010 facts not visible to the token on 4 orgs") {
		t.Errorf("summary line missing:\n%s", sec[:min(len(sec), 400)])
	}
	var page bytes.Buffer
	if err := Render(&page, g, Options{Format: "html"}); err != nil {
		t.Fatal(err)
	}
	var e embedded
	if err := json.Unmarshal([]byte(embeddedJSON(t, page.String())), &e); err != nil {
		t.Fatal(err)
	}
	sum := 0
	for _, c := range e.Coverage {
		sum += c.N
	}
	if len(e.Coverage) != 13 || sum != len(g.Coverage) {
		t.Errorf("embedded %d coverage rows summing to %d, want 13 summing to %d", len(e.Coverage), sum, len(g.Coverage))
	}
	if n := strings.Count(page.String(), "<td><code>repo:acme-a/"); n != 0 {
		t.Errorf("HTML lists %d per-repo coverage rows of a grouped org", n)
	}
}
