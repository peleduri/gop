package graph

import (
	"slices"
	"sort"
)

// fastReach is reach (pairReach when pair is set) on the base control graph
// over the interned graph, without a path for every reached node: the
// confirmed and possible sets are exact, and Paths holds only the confirmed
// paths a score or a cause reads (see needPath), every confirmed repo's
// when repoPaths is set. scoreOf on it equals scoreOf on the full reach.
// entersPop reports whether the full walk entered an org_members population
// other than p (entersPopulation on the full reach).
func (ix *Index) fastReach(p string, pair, repoPaths bool) (r Result, entersPop bool) {
	r = Result{From: p, Paths: map[string]Path{}}
	fx := ix.fast()
	n, ok := fx.num[p]
	if !ok {
		return r, false
	}
	fk := ix.walkKinds()
	ps := ix.getPathScratch()
	defer ix.pathPool.Put(ps)
	conf := ps.bfsAll(fx, n, true, pair)
	w := ix.getWalk()
	defer ix.walkPool.Put(w)
	var all []int32
	w.walk(fx, nil, n, false, pair, func(v int32) { all = append(all, v) })

	inConf := make(map[int32]bool, len(conf))
	for _, v := range conf {
		inConf[v] = true
	}
	slices.Sort(conf)
	slices.Sort(all)
	fill := func(dst *Reached, nodes []int32, skip func(int32) bool) map[int32]bool {
		orgs := map[int32]bool{}
		for _, v := range nodes {
			if skip != nil && skip(v) {
				continue
			}
			id := fx.ids[v]
			switch fk.kind[v] {
			case countRepo:
				dst.Repos = append(dst.Repos, id)
				if o := fk.org[v]; o >= 0 {
					orgs[o] = true
				}
			case countWorkflow:
				dst.Workflows = append(dst.Workflows, id)
			case countAction:
				dst.Actions = append(dst.Actions, id)
			case countSecret:
				dst.Secrets = append(dst.Secrets, id)
			case countOIDC:
				dst.OIDC = append(dst.OIDC, id)
			case countRunner:
				dst.Runners = append(dst.Runners, id)
			case countCloud:
				dst.CloudTargets = append(dst.CloudTargets, id)
			}
		}
		return orgs
	}
	orgIDs := func(set map[int32]bool) []string {
		var out []string
		for o := range set {
			out = append(out, fk.orgID[o])
		}
		sort.Strings(out)
		return out
	}
	co := fill(&r.Confirmed, conf, nil)
	po := fill(&r.Possible, all, func(v int32) bool { return inConf[v] })
	for o := range co {
		delete(po, o)
	}
	r.Confirmed.Orgs, r.Possible.Orgs = orgIDs(co), orgIDs(po)
	for _, v := range all {
		if fx.isPop[v] && v != n {
			entersPop = true
			break
		}
	}
	for _, v := range conf {
		if (repoPaths && fk.kind[v] == countRepo) || ix.needPath(ps, fx, n, v) {
			r.Paths[fx.ids[v]] = pathOf(p, fx.ids[v], ps.hopsTo(fx, v))
		}
	}
	return r, entersPop
}

// needPath reports whether a score reads the confirmed path to v: an AI
// agent workflow (agentExposedOn), the repo such a workflow is defined in
// (pushesWithout), a repo a bot merges into (botMergeOn), or any node whose
// path passes through an action with an advisory (advisoriesOn).
func (ix *Index) needPath(ps *pathScratch, fx *fastIndex, from, v int32) bool {
	id := fx.ids[v]
	if ix.hasAgents() {
		switch ix.Kind(id) {
		case KindWorkflow:
			if AgentExposed(ix.nodeAt(id)) {
				return true
			}
		case KindRepo:
			for _, e := range ix.ins(id) {
				if e.Kind == DefinedIn && AgentExposed(ix.nodeAt(e.From)) {
					return true
				}
			}
		}
	}
	if ix.hasBotMerge() && ix.Kind(id) == KindRepo {
		for _, e := range ix.ins(id) {
			if e.Kind == CanMergeViaBot {
				return true
			}
		}
	}
	if ix.hasAdvisories() {
		for u := ps.firstFrom[v]; u != from; u = ps.ctrlFrom[u] {
			if HasAdvisory(ix.nodeAt(fx.ids[u])) {
				return true
			}
		}
	}
	return false
}

func (ix *Index) getPathScratch() *pathScratch {
	if s, ok := ix.pathPool.Get().(*pathScratch); ok {
		return s
	}
	return newPathScratch(len(ix.fast().ids))
}

// bfsAll is bfsTo without a target: the whole walk, with the same choices,
// never entering an org_members population other than from when pair is
// set. It returns the nodes it saw, from excluded; until the next walk,
// hopsTo gives the path the walk reports for each.
func (s *pathScratch) bfsAll(fx *fastIndex, from int32, verifiedOnly, pair bool) []int32 {
	s.stamp += 2
	seenMark, candMark := s.stamp, s.stamp+1
	s.seen[from], s.ctrl[from] = seenMark, seenMark
	s.ctrlEdge[from], s.ctrlEv[from] = -1, Live
	s.frontier = append(s.frontier[:0], from)
	var seen []int32
	for len(s.frontier) > 0 {
		s.touched = s.touched[:0]
		for _, u := range s.frontier {
			base := s.ctrlEv[u]
			for e := fx.start[u]; e < fx.start[u+1]; e++ {
				if verifiedOnly && !fx.ok[e] {
					continue
				}
				v := fx.to[e]
				if pair && fx.isPop[v] && v != from {
					continue
				}
				if s.seen[v] == seenMark && (s.ctrl[v] == seenMark || fx.ci[e]) {
					continue
				}
				ctrl := !fx.ci[e]
				ev := weakest(base, fx.ev[e])
				if s.candStamp[v] != candMark {
					s.candStamp[v] = candMark
					s.touched = append(s.touched, v)
				} else if better := (ctrl && !s.candCtrl[v]) || (ctrl == s.candCtrl[v] && evRank(ev) > evRank(s.candEv[v])); !better {
					continue
				}
				s.candEdge[v], s.candCtrl[v], s.candEv[v], s.sourceNode[v] = e, ctrl, ev, u
			}
		}
		sort.Slice(s.touched, func(i, j int) bool { return s.touched[i] < s.touched[j] })
		s.nextFront = s.nextFront[:0]
		for _, v := range s.touched {
			s.candStamp[v] = 0
			if s.seen[v] != seenMark {
				s.seen[v] = seenMark
				s.firstEdge[v], s.firstFrom[v] = s.candEdge[v], s.sourceNode[v]
				seen = append(seen, v)
			}
			if s.candCtrl[v] {
				s.ctrl[v] = seenMark
				s.ctrlEdge[v], s.ctrlFrom[v], s.ctrlEv[v] = s.candEdge[v], s.sourceNode[v], s.candEv[v]
				s.nextFront = append(s.nextFront, v)
			}
		}
		s.frontier, s.nextFront = s.nextFront, s.frontier
	}
	return seen
}

// hopsTo is the path the last bfsAll reports for v: the control path of the
// node that first reached v, plus that hop.
func (s *pathScratch) hopsTo(fx *fastIndex, v int32) []Hop {
	rev := []Hop{fx.hopAt(s.firstFrom[v], s.firstEdge[v])}
	for u := s.firstFrom[v]; s.ctrlEdge[u] >= 0; u = s.ctrlFrom[u] {
		rev = append(rev, fx.hopAt(s.ctrlFrom[u], s.ctrlEdge[u]))
	}
	slices.Reverse(rev)
	return rev
}

// EachReached calls fn for every node Reach(from, Options{}) reports, in ID
// order, with what its reported path says: whether it is confirmed, its
// number of hops and the source of its last hop. It walks the interned
// graph and builds no paths, so a caller that ranks every target of every
// principal pays for the walks only.
func (ix *Index) EachReached(from string, fn func(to string, confirmed bool, hops int, lastFrom string)) {
	fx := ix.fast()
	n, ok := fx.num[from]
	if !ok {
		return
	}
	cs, as := ix.getPathScratch(), ix.getPathScratch()
	defer ix.pathPool.Put(cs)
	defer ix.pathPool.Put(as)
	conf := cs.bfsAll(fx, n, true, false)
	all := as.bfsAll(fx, n, false, false)
	inConf := make(map[int32]bool, len(conf))
	for _, v := range conf {
		inConf[v] = true
	}
	slices.Sort(all)
	for _, v := range all {
		s := as
		if inConf[v] {
			s = cs
		}
		hops := 1
		for u := s.firstFrom[v]; s.ctrlEdge[u] >= 0; u = s.ctrlFrom[u] {
			hops++
		}
		fn(fx.ids[v], inConf[v], hops, fx.ids[s.firstFrom[v]])
	}
}
