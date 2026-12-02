package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/collect"
	"github.com/peleduri/gop/internal/graph"
)

func TestEnrichOwners(t *testing.T) {
	for _, file := range []string{"teams.csv", "teams.yaml"} {
		out := filepath.Join(t.TempDir(), "graph.json")
		r := runApp(t, nil, nil, "enrich", "--graph", fixture, "--owners", "../../testdata/owners/"+file, "--out", out)
		if r.code != 0 {
			t.Fatalf("%s: %+v", file, r)
		}
		if !strings.Contains(r.stderr, "matches no repo") || !strings.Contains(r.stderr, "never guessed") {
			t.Errorf("%s: stderr %q", file, r.stderr)
		}
		g, err := graph.LoadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		ix := graph.NewIndex(g)
		for repo, want := range map[string]string{
			"repo:acme-app/web": "acme-app/frontend", "repo:acme-app/billing": "payments",
			"repo:acme-actions/deploy": "platform", "repo:acme-app/api": "",
		} {
			o, _ := ix.RepoOwner(repo)
			if o.Team != want {
				t.Errorf("%s: %s owner %q, want %q", file, repo, o.Team, want)
			}
		}
	}
}

func TestEnrichOwnersUsage(t *testing.T) {
	r := runApp(t, nil, nil, "enrich", "--graph", fixture, "--owners", "../../testdata/owners/teams.csv", "--owner-order", "guess", "--out", "-")
	if r.code != exitUsage || !strings.Contains(r.stderr, "--owner-order") {
		t.Errorf("bad order: %+v", r)
	}
	bad := filepath.Join(t.TempDir(), "bad.csv")
	if err := os.WriteFile(bad, []byte("acme-app/web\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r = runApp(t, nil, nil, "enrich", "--graph", fixture, "--owners", bad, "--out", "-")
	if r.code != exitUsage || !strings.Contains(r.stderr, "--owners") {
		t.Errorf("bad file: %+v", r)
	}
	r = runApp(t, nil, nil, "collect", "--enterprise", "acme", "--owner-property", "bad name", "--out", "-")
	if r.code != exitUsage || !strings.Contains(r.stderr, "--owner-property") {
		t.Errorf("bad property: %+v", r)
	}
}

func TestCollectOwnerFlags(t *testing.T) {
	var got collect.Config
	fake := func(_ context.Context, cfg collect.Config) (*graph.Graph, error) {
		got = cfg
		g, err := graph.LoadFile(fixture)
		if err != nil {
			return nil, err
		}
		for i := range g.Nodes {
			if g.Nodes[i].ID == "repo:acme-app/web" {
				g.Nodes[i].Attrs[graph.AttrOwnerCodeowners] = "acme-app/web-owners"
				g.Nodes[i].Attrs[graph.AttrOwnerCustomProperty] = "frontend"
			}
		}
		graph.ResolveOwners(g, nil)
		return g, nil
	}
	out := filepath.Join(t.TempDir(), "graph.json")
	r := runApp(t, map[string]string{"GITHUB_TOKEN": "test-token-value-123"}, fake, "collect", "--enterprise", "acme",
		"--owner-property", "team", "--owner-order", "codeowners,custom_property", "--out", out)
	if r.code != 0 {
		t.Fatalf("%+v", r)
	}
	if got.OwnerProperty != "team" {
		t.Errorf("OwnerProperty = %q", got.OwnerProperty)
	}
	g, err := graph.LoadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := graph.NewIndex(g).RepoOwner("repo:acme-app/web"); o.Team != "acme-app/web-owners" || o.Source != graph.OwnerCodeowners {
		t.Errorf("owner %+v, want codeowners first", o)
	}
}
