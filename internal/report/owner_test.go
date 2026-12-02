package report

import (
	"regexp"
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/ownermap"
)

var ownerRowRe = regexp.MustCompile(`<li class="is-row" [^>]*data-k="([a-z_]+)" data-o="([^"]*)">`)

func TestIssuesOwnerFilter(t *testing.T) {
	g := loadGraph(t, "../../testdata/agents/graph.json")
	if out := renderAll(t, g, "html"); strings.Contains(out, `<select name="o">`) || strings.Contains(out, "data-o=") {
		t.Fatal("owner filter without any owner")
	}
	// Route the repo of the first agent issue to a team.
	ix := graph.NewIndex(g)
	rows, _ := buildIssues(ix, nil, nil)
	var repo string
	for _, r := range rows {
		if r.WhereKind == "workflow" {
			repo = strings.TrimPrefix(graph.RepoIDOf("workflow:"+r.Where), "repo:")
			break
		}
	}
	if repo == "" {
		t.Fatal("no workflow issue in the agents fixture")
	}
	m, err := ownermap.ParseCSV([]byte(repo + ",acme-app/agents-team\n"))
	if err != nil {
		t.Fatal(err)
	}
	ownermap.Apply(g, m, nil)
	out := renderAll(t, g, "html")
	if !strings.Contains(out, `<label>Owner <select name="o"><option value="">any</option><option value="acme-app/agents-team">acme-app/agents-team</option><option value="-">no known owner</option></select></label>`) {
		t.Error("no owner filter")
	}
	owned := 0
	for _, m := range ownerRowRe.FindAllStringSubmatch(out, -1) {
		switch m[2] {
		case "acme-app/agents-team":
			owned++
		case "-":
		default:
			t.Errorf("row owner %q", m[2])
		}
	}
	if owned == 0 {
		t.Error("no row carries the owner")
	}
	if !strings.Contains(out, ", owner acme-app/agents-team</span>") {
		t.Error("the row does not name its owner")
	}
	if !strings.Contains(out, `o=form.elements.o?form.elements.o.value:""`) {
		t.Error("the filter script ignores the owner")
	}
}

func TestFindingsCarryOwner(t *testing.T) {
	g := loadAcme(t)
	m, err := ownermap.ParseCSV([]byte("acme-app/*,acme-app/core\n"))
	if err != nil {
		t.Fatal(err)
	}
	ownermap.Apply(g, m, nil)
	doc := validFindings(t, renderFindings(t, g, nil))
	owned := 0
	for _, f := range doc.Findings {
		switch {
		case strings.HasPrefix(f.Repo, "acme-app/"):
			if f.Owner == nil || f.Owner.Team != "acme-app/core" || f.Owner.Source != graph.OwnerSupplied {
				t.Errorf("%s in %s: owner %+v", f.ID, f.Repo, f.Owner)
			}
			owned++
		case f.Owner != nil:
			t.Errorf("%s in %s: unexpected owner %+v", f.ID, f.Repo, f.Owner)
		}
	}
	if owned == 0 {
		t.Error("no finding carries the owner")
	}
}
