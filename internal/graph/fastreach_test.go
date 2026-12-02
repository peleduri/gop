package graph

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// TestFastReachScoresMatchReach: on the base graph, a score from fastReach
// equals the score of the full reach, full and pair; the population flag
// equals entersPopulation; and the cause read from fastReach's repo paths
// equals causeOf on the full reach.
func TestFastReachScoresMatchReach(t *testing.T) {
	cases := map[string]func() *Graph{}
	for seed := uint64(0); seed < equivSeeds; seed++ {
		cases[fmt.Sprintf("seed=%d", seed)] = func() *Graph { return equivGraph(seed) }
	}
	// The generated graphs have no advisories or agents: the fixtures and a
	// small large-enterprise shape cover the paths a score reads for them.
	files, _ := filepath.Glob("../../testdata/*/*.json")
	files = append(files, "../../cmd/gop/testdata/golden/demo_small.json")
	for _, f := range files {
		cases[f] = func() *Graph {
			g, err := LoadFile(f)
			if err != nil {
				return nil
			}
			return g
		}
	}
	// Advisories on a share of the action refs of generated graphs, so paths
	// through an advisory action are read too.
	for seed := uint64(0); seed < equivSeeds; seed += 4 {
		cases[fmt.Sprintf("advisories seed=%d", seed)] = func() *Graph {
			g := equivGraph(seed)
			n := 0
			for i := range g.Nodes {
				if g.Nodes[i].Kind != KindActionRef {
					continue
				}
				if n%3 == 0 {
					attrs := map[string]string{AttrAdvisories: "GHSA-test-0001"}
					for k, v := range g.Nodes[i].Attrs {
						attrs[k] = v
					}
					g.Nodes[i].Attrs = attrs
				}
				n++
			}
			return g
		}
	}
	cases["large"] = func() *Graph {
		return SyntheticLarge(3, LargeSpec{Orgs: 5, Repos: 80, Actions: 20, Principals: 120, Agents: 8, Owners: 4, OwnedOrgs: 2, ExtraMemberships: 1})
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := mk()
			if g == nil {
				t.Skip("not a graph")
			}
			ix := NewIndex(g)
			base := ix.baseCtl()
			for _, p := range ix.Principals() {
				full := ix.reach(base, p)
				fr, enters := ix.fastReach(p, false, false)
				if got, want := ix.scoreOf(p, fr), ix.scoreOf(p, full); !reflect.DeepEqual(got, want) {
					_, jg, jw := jsonEqual(got, want)
					t.Fatalf("%s: fast score\n got: %s\nwant: %s", p, jg, jw)
				}
				if !reflect.DeepEqual(fr.Confirmed, full.Confirmed) || !reflect.DeepEqual(fr.Possible, full.Possible) {
					t.Fatalf("%s: fast reach sets differ\n got: %+v %+v\nwant: %+v %+v", p, fr.Confirmed, fr.Possible, full.Confirmed, full.Possible)
				}
				if want := ix.entersPopulation(p, full); enters != want {
					t.Fatalf("%s: entersPop %v, want %v", p, enters, want)
				}
				pr, _ := ix.fastReach(p, true, false)
				if got, want := ix.scoreOf(p, pr), ix.scoreOf(p, ix.pairReach(base, p)); !reflect.DeepEqual(got, want) {
					_, jg, jw := jsonEqual(got, want)
					t.Fatalf("%s: fast pair score\n got: %s\nwant: %s", p, jg, jw)
				}
				rr, _ := ix.fastReach(p, false, true)
				for _, id := range full.Confirmed.Repos {
					if !reflect.DeepEqual(rr.Paths[id], full.Paths[id]) {
						t.Fatalf("%s -> %s: path %+v, want %+v", p, id, rr.Paths[id], full.Paths[id])
					}
				}
				if got, want := ix.causeOf(p, rr), ix.causeOf(p, full); got != want {
					t.Fatalf("%s: cause %q, want %q", p, got, want)
				}
			}
		})
	}
}

// TestEachReachedMatchesReach: EachReached reports every node of Reach's
// Paths, in ID order, with the path's evidence, length and last hop.
func TestEachReachedMatchesReach(t *testing.T) {
	for seed := uint64(0); seed < equivSeeds; seed += 2 {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			t.Parallel()
			ix := NewIndex(equivGraph(seed))
			for _, p := range ix.Principals() {
				r := ix.Reach(p, Options{})
				var got []string
				ix.EachReached(p, func(to string, confirmed bool, hops int, lastFrom string) {
					got = append(got, to)
					path, ok := r.Paths[to]
					if !ok {
						t.Fatalf("%s: %s is not in Reach", p, to)
					}
					if confirmed == path.Unverified || hops != len(path.Hops) || lastFrom != path.Hops[len(path.Hops)-1].From {
						t.Fatalf("%s -> %s: confirmed %v hops %d last %s; Reach: %+v", p, to, confirmed, hops, lastFrom, path)
					}
				})
				if len(got) != len(r.Paths) || !sort.StringsAreSorted(got) {
					t.Fatalf("%s: %d nodes (sorted %v), Reach has %d", p, len(got), sort.StringsAreSorted(got), len(r.Paths))
				}
			}
		})
	}
}
