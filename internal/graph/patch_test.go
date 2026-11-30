package graph

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// whatIfNaive is WhatIf as it was before the patched control graph and the
// incremental rescoring: rebuild the control graph for the fixes and score
// every principal on it.
func whatIfNaive(ix *Index, fixes []Fix) Delta {
	before, beforePairs := ix.scoresAndPairs(ix.baseCtl())
	after, afterPairs := ix.scoresAndPairs(ix.buildControl(fixes, ix.MaxAuditAge(0)))
	d := Delta{Before: totalsOf(beforePairs), After: totalsOf(afterPairs), Caveats: fixCaveats(ix, fixes)}
	for _, f := range fixes {
		d.Fixes = append(d.Fixes, f.ID())
	}
	for i := range before {
		d.PerPrincipal = append(d.PerPrincipal, PrincipalDelta{Principal: before[i].Principal, Before: before[i], After: after[i]})
	}
	return d
}

// whatIfSets is the fix sets the equivalence tests try on ix: none, each
// candidate alone, a few pairs and runs of candidates, every candidate at
// once, and the full owner cut.
func whatIfSets(ix *Index) [][]Fix {
	cands := ix.Candidates()
	sets := [][]Fix{nil}
	for _, f := range cands {
		sets = append(sets, []Fix{f})
	}
	for i := 0; i+1 < len(cands); i += 3 {
		sets = append(sets, []Fix{cands[i], cands[i+1]})
	}
	for i := 0; i+4 < len(cands); i += 7 {
		sets = append(sets, slices.Clone(cands[i:i+5]))
	}
	if len(cands) > 1 {
		sets = append(sets, cands)
	}
	_, byOwner := ix.orgOwners()
	var all []OwnerCut
	for p, orgs := range byOwner {
		for _, o := range orgs {
			all = append(all, OwnerCut{Principal: p, Org: o})
		}
	}
	if len(all) > 0 {
		sets = append(sets, []Fix{ReduceOwners{Cuts: all}})
	}
	return sets
}

// TestPatchedControlMatchesBuild: the patched control graph has exactly the
// edges, in the same order and with the same hops, as a control graph
// rebuilt with the fixes.
func TestPatchedControlMatchesBuild(t *testing.T) {
	for seed := uint64(0); seed < equivSeeds; seed++ {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			t.Parallel()
			ix := NewIndex(equivGraph(seed))
			for _, fs := range whatIfSets(ix) {
				got := ix.patchedControl(fs)
				want := ix.buildControl(fs, ix.MaxAuditAge(0))
				nodes := map[string]bool{}
				for u := range ix.baseCtl().out {
					nodes[u] = true
				}
				for u := range want.out {
					nodes[u] = true
				}
				for u := range nodes {
					if g, w := got.edgesOf(u), want.out[u]; !slices.Equal(g, w) {
						t.Fatalf("fixes %v: edges of %s differ\n got: %+v\nwant: %+v", fs, u, g, w)
					}
				}
			}
		})
	}
}

// TestWhatIfMatchesNaive: the incremental WhatIf equals rescoring every
// principal on a rebuilt control graph, and WhatIfChanged is that result
// with the unchanged principals left out.
func TestWhatIfMatchesNaive(t *testing.T) {
	for seed := uint64(0); seed < equivSeeds; seed += 2 {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			t.Parallel()
			ix := NewIndex(equivGraph(seed))
			for _, fs := range whatIfSets(ix) {
				want := whatIfNaive(ix, fs)
				for pass := range 2 { // the second call comes from the cache
					got := ix.WhatIf(fs)
					if !reflect.DeepEqual(got, want) {
						_, jg, jw := jsonEqual(got, want)
						t.Fatalf("WhatIf(%v), call %d, differs from the naive rescoring\n got: %s\nwant: %s", fs, pass+1, jg, jw)
					}
				}
				kept := []PrincipalDelta{}
				for _, pd := range want.PerPrincipal {
					if pd.Before.Confirmed != pd.After.Confirmed || pd.Before.Possible != pd.After.Possible {
						kept = append(kept, pd)
					}
				}
				want.PerPrincipal = kept
				if got := ix.WhatIfChanged(fs); !reflect.DeepEqual(got, want) {
					_, jg, jw := jsonEqual(got, want)
					t.Fatalf("WhatIfChanged(%v) differs\n got: %s\nwant: %s", fs, jg, jw)
				}
			}
		})
	}
}

// TestWhatIfCacheKey: a fix set is the same set in any order and with
// repeats, and a different set is not served from another's cache entry.
func TestWhatIfCacheKey(t *testing.T) {
	a, b := PinRef{Action: "action:acme-actions/x@main"}, HardenTrigger{Workflow: "workflow:acme/app/.github/workflows/ci.yml"}
	if whatIfKey([]Fix{a, b}) != whatIfKey([]Fix{b, a, b}) {
		t.Error("the key depends on the order or repeats of the fixes")
	}
	if whatIfKey([]Fix{a}) == whatIfKey([]Fix{a, b}) {
		t.Error("two different fix sets share a key")
	}
}

// TestFastWalkCountsMatchReach: the counting walk gives the counts of Reach
// and of pairReach, on the base graph and under each fix set.
func TestFastWalkCountsMatchReach(t *testing.T) {
	for seed := uint64(0); seed < equivSeeds; seed += 5 {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			t.Parallel()
			ix := NewIndex(equivGraph(seed))
			fx, fk := ix.fast(), ix.walkKinds()
			w := newFastWalk(len(fx.ids), fk.orgs)
			for _, fs := range whatIfSets(ix) {
				cg := ix.patchedControl(fs)
				ov := fx.overlay(cg)
				for _, p := range ix.Principals() {
					for _, pair := range []bool{false, true} {
						r := ix.reach(cg, p)
						if pair {
							r = ix.pairReach(cg, p)
						}
						c, ps := w.counts(fx, fk, ov, fx.num[p], pair)
						if c != countsOf(r.Confirmed) || ps != countsOf(r.Possible) {
							t.Fatalf("fixes %v, %s (pair %v): counts %+v / %+v, reach says %+v / %+v",
								fs, p, pair, c, ps, countsOf(r.Confirmed), countsOf(r.Possible))
						}
					}
				}
			}
		})
	}
}

// confirmedSigNaive is confirmedSig from a full Reach.
func confirmedSigNaive(ix *Index, p string) string {
	r := ix.reach(ix.baseCtl(), p)
	if k := ix.GroupKey(r); k != "" {
		h := sha256.Sum256([]byte(k))
		return string(h[:])
	}
	return ""
}

// lostConfirmedNaive is LostConfirmed from full Reach results.
func lostConfirmedNaive(ix *Index, fixes []Fix, ps []string) Counts {
	lost := map[string]bool{}
	cg := ix.buildControl(fixes, ix.MaxAuditAge(0))
	for _, p := range ps {
		before, after := ix.reach(ix.baseCtl(), p).Confirmed, ix.reach(cg, p).Confirmed
		have := map[string]bool{}
		for _, l := range [][]string{after.Repos, after.Workflows, after.Secrets, after.OIDC, after.Runners, after.CloudTargets} {
			for _, id := range l {
				have[id] = true
			}
		}
		for _, l := range [][]string{before.Repos, before.Workflows, before.Secrets, before.OIDC, before.Runners, before.CloudTargets} {
			for _, id := range l {
				if !have[id] {
					lost[id] = true
				}
			}
		}
	}
	var c Counts
	for id := range lost {
		switch ix.Kind(id) {
		case KindRepo:
			c.Repos++
		case KindWorkflow:
			c.Workflows++
		case KindSecret:
			c.Secrets++
		case KindOIDC:
			c.OIDC++
		case KindRunner:
			c.Runners++
		case KindCloudTarget:
			c.CloudTargets++
		}
	}
	return c
}

// TestGroupSigAndLostConfirmedMatchReach: the counting walks give the
// digest of GroupKey and the lost targets that full Reach results give.
func TestGroupSigAndLostConfirmedMatchReach(t *testing.T) {
	for seed := uint64(0); seed < equivSeeds; seed += 5 {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			t.Parallel()
			ix := NewIndex(equivGraph(seed))
			ps := ix.Principals()
			for _, p := range ps {
				if got, want := ix.GroupSig(p), confirmedSigNaive(ix, p); got != want {
					t.Fatalf("GroupSig(%s) = %x, want %x", p, got, want)
				}
			}
			for _, fs := range whatIfSets(ix) {
				if got, want := ix.LostConfirmed(fs, ps), lostConfirmedNaive(ix, fs, ps); got != want {
					t.Fatalf("LostConfirmed(%v) = %+v, want %+v", fs, got, want)
				}
			}
		})
	}
}
