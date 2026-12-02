package sarif

import (
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/ownermap"
)

func TestResultsCarryOwner(t *testing.T) {
	g, err := graph.LoadFile("../../testdata/acme/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ownermap.ParseCSV([]byte("acme-app/*,acme-app/core\n"))
	if err != nil {
		t.Fatal(err)
	}
	ownermap.Apply(g, m, nil)
	l, err := Build(g, Options{IncludePossible: true})
	if err != nil {
		t.Fatal(err)
	}
	owned, unowned := 0, 0
	for _, r := range l.Runs[0].Results {
		p := r.Properties
		switch {
		case strings.HasPrefix(p.Repository, "acme-app/"):
			if p.OwnerTeam != "acme-app/core" || p.OwnerSource != graph.OwnerSupplied {
				t.Errorf("%s %s: owner %q from %q", r.RuleID, p.Repository, p.OwnerTeam, p.OwnerSource)
			}
			owned++
		default:
			if p.OwnerTeam != "" {
				t.Errorf("%s %s%s: unexpected owner %q", r.RuleID, p.Repository, p.Org, p.OwnerTeam)
			}
			unowned++
		}
	}
	if owned == 0 || unowned == 0 {
		t.Errorf("owned %d, unowned %d: want both", owned, unowned)
	}
}
