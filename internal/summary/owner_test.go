package summary

import (
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/ownermap"
	"github.com/peleduri/gop/internal/schema"
)

func TestSummaryOwners(t *testing.T) {
	g, err := graph.LoadFile("../../testdata/acme/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ownermap.ParseCSV([]byte("acme-app/*,acme-app/core\n"))
	if err != nil {
		t.Fatal(err)
	}
	ownermap.Apply(g, m, nil)

	s, err := Build(g, Options{Top: 50})
	if err != nil {
		t.Fatal(err)
	}
	b, err := Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Owners) != 0 || strings.Contains(string(b), "acme-app/core") {
		t.Errorf("team names without --names: %v", s.Owners)
	}

	s, err = Build(g, Options{Top: 50, Names: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Owners) != 1 || s.Owners[0].Team != "acme-app/core" || s.Owners[0].Findings == 0 {
		t.Fatalf("owners = %+v", s.Owners)
	}
	tops := 0
	for _, f := range s.Top {
		if f.Owner == "acme-app/core" {
			tops++
		} else if strings.HasPrefix(f.Repository, "acme-app/") {
			t.Errorf("top %s in %s has no owner", f.ID, f.Repository)
		}
	}
	if tops == 0 {
		t.Error("no top finding carries the owner")
	}
	b, err = Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	probs, err := schema.ValidateSummary(b)
	if err != nil || len(probs) > 0 {
		t.Fatalf("schema: %v %v", err, probs)
	}
}
