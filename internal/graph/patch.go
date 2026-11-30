package graph

import (
	"slices"
	"sort"
	"strings"
	"sync"
)

// patchIndex lets a fix set be applied to the base control graph without
// rebuilding it. A fix only removes evidence edges, and each removable
// evidence edge carries one overlay tag (overlayTag), so a control edge
// changes only when a candidate behind it has an applied tag: it is then the
// best of its remaining candidates under the collapse rule (keepControl), or
// gone when none remain. patchIndex keeps, for every control edge with a
// removable candidate, the tags of all its candidates in derivation order,
// and the candidates themselves when there is more than one.
type patchIndex struct {
	tagNum  map[string]int32
	tagKeys [][]int32 // tag number -> keys with a candidate it removes
	keys    []patchKey
}

// patchKey is one control edge of the base graph with a removable candidate.
type patchKey struct {
	from  string
	at    int32   // index of the edge in base.out[from]
	tags  []int32 // overlay tag of each candidate, -1 when no fix removes it
	cands []cedge // the candidates, nil when there is only one (base.out[from][at])
}

func (ix *Index) patches() *patchIndex {
	ix.patchOnce.Do(func() { ix.patchIx = ix.buildPatches() })
	return ix.patchIx
}

func (ix *Index) buildPatches() *patchIndex {
	type ckey struct {
		from, to string
		ci       bool
	}
	age := ix.MaxAuditAge(0)
	// Two passes over the evidence edges: first the control edges that
	// some fix can change, then every candidate of those edges, so the
	// candidates of edges no fix touches are never held.
	removable := map[ckey]int32{}
	ix.deriveControl(&fixSet{}, age, func(ce cedge, e Edge) {
		if overlayTag(ce, e) != "" {
			removable[ckey{ce.hop.From, ce.to, ce.ci}] = -1
		}
	})
	pi := &patchIndex{tagNum: map[string]int32{}}
	if len(removable) == 0 {
		return pi
	}
	var all [][]cedge
	ix.deriveControl(&fixSet{}, age, func(ce cedge, e Edge) {
		k := ckey{ce.hop.From, ce.to, ce.ci}
		i, ok := removable[k]
		if !ok {
			return
		}
		if i < 0 {
			i = int32(len(pi.keys))
			removable[k] = i
			pi.keys = append(pi.keys, patchKey{from: ce.hop.From})
			all = append(all, nil)
		}
		t := int32(-1)
		if s := overlayTag(ce, e); s != "" {
			t = pi.tag(s)
		}
		pk := &pi.keys[i]
		pk.tags = append(pk.tags, t)
		all[i] = append(all[i], ce)
	})
	pi.tagKeys = make([][]int32, len(pi.tagNum))
	for i := range pi.keys {
		pk := &pi.keys[i]
		es := ix.baseCtl().out[pk.from]
		to, ci := all[i][0].to, all[i][0].ci
		pk.at = int32(sort.Search(len(es), func(j int) bool {
			return es[j].to > to || (es[j].to == to && (!ci || es[j].ci))
		}))
		if len(all[i]) > 1 {
			pk.cands = slices.Clip(all[i])
		}
		pk.tags = slices.Clip(pk.tags)
		seen := map[int32]bool{}
		for _, t := range pk.tags {
			if t >= 0 && !seen[t] {
				seen[t] = true
				pi.tagKeys[t] = append(pi.tagKeys[t], int32(i))
			}
		}
	}
	return pi
}

func (pi *patchIndex) tag(t string) int32 {
	if i, ok := pi.tagNum[t]; ok {
		return i
	}
	i := int32(len(pi.tagNum))
	pi.tagNum[t] = i
	return i
}

// patchedControl is buildControl(fixes, default audit age) as a patch on
// the base graph: only the out-edge lists of nodes whose control edges the
// fixes change are rebuilt. It is ix.base when the fixes change nothing.
func (ix *Index) patchedControl(fixes []Fix) *controlGraph {
	if len(fixes) == 0 {
		return ix.baseCtl()
	}
	pi := ix.patches()
	applied := map[int32]bool{}
	for _, f := range fixes {
		for _, t := range fixTags(f) {
			if n, ok := pi.tagNum[t]; ok {
				applied[n] = true
			}
		}
	}
	if len(applied) == 0 {
		return ix.baseCtl()
	}
	byFrom := map[string][]int32{}
	for t := range applied {
		for _, k := range pi.tagKeys[t] {
			byFrom[pi.keys[k].from] = append(byFrom[pi.keys[k].from], k)
		}
	}
	over := map[string][]cedge{}
	for from, ks := range byFrom {
		base := ix.baseCtl().out[from]
		es := slices.Clone(base)
		drop := map[int32]bool{}
		changed := false
		for _, k := range ks {
			pk := &pi.keys[k]
			if drop[pk.at] {
				continue // listed twice: two applied tags back it
			}
			var win *cedge
			for i, t := range pk.tags {
				if t >= 0 && applied[t] {
					continue
				}
				c := &base[pk.at]
				if pk.cands != nil {
					c = &pk.cands[i]
				}
				if win == nil || !keepControl(*win, *c) {
					win = c
				}
			}
			if win == nil {
				drop[pk.at] = true
				changed = true
				continue
			}
			if *win != base[pk.at] {
				es[pk.at] = *win
				changed = true
			}
		}
		if !changed {
			continue
		}
		if len(drop) > 0 {
			kept := es[:0]
			for i, e := range es {
				if !drop[int32(i)] {
					kept = append(kept, e)
				}
			}
			es = kept
		}
		over[from] = es
	}
	if len(over) == 0 {
		return ix.baseCtl()
	}
	return &controlGraph{base: ix.baseCtl(), over: over}
}

// affectedBy marks the nodes whose walk over cg can differ from their walk
// over the base graph: a walk reads only the out-edges of the nodes it
// controls, so these are the nodes of cg.over and every node that controls
// one of them over base control (not CI) edges. nil when cg is the base.
func (ix *Index) affectedBy(cg *controlGraph) []bool {
	if cg == ix.baseCtl() || cg.base != ix.baseCtl() {
		return nil
	}
	fx := ix.fast()
	hit := make([]bool, len(fx.ids))
	var queue []int32
	for u := range cg.over {
		if n, ok := fx.num[u]; ok && !hit[n] {
			hit[n] = true
			queue = append(queue, n)
		}
	}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		for _, e := range fx.redge[fx.rstart[x]:fx.rstart[x+1]] {
			if fx.ci[e] {
				continue
			}
			if u := fx.from(e); !hit[u] {
				hit[u] = true
				queue = append(queue, u)
			}
		}
	}
	return hit
}

// whatIfResult is the effect of one fix set on the scoring principals: the
// after totals, and the principals (by index into ScoringPrincipals) whose
// confirmed or possible counts change, with their after scores.
type whatIfResult struct {
	after Totals
	idx   []int32
	full  []Score
}

// baseScoresAndPairs is scoresAndPairs(ix.base), computed once per Index.
// Callers must not modify the slices.
func (ix *Index) baseScoresAndPairs() (full, pair []Score) {
	ix.pairsOnce.Do(func() {
		ix.baseFull, ix.basePair = ix.scoresAndPairs(ix.baseCtl())
		ix.baseTotals = totalsOf(ix.basePair)
	})
	return ix.baseFull, ix.basePair
}

// whatIfKey identifies a fix set regardless of order and repeats.
func whatIfKey(fixes []Fix) string {
	ids := make([]string, 0, len(fixes))
	for _, f := range fixes {
		ids = append(ids, f.ID())
	}
	slices.Sort(ids)
	return strings.Join(slices.Compact(ids), "\n")
}

// maxCachedScores bounds the scores the what-if cache holds per Index, so a
// caller that tries many fix sets keeps a bounded heap; past it, results are
// computed again on each call.
const maxCachedScores = 1 << 20

// whatIf scores the fix set incrementally. Only the principals affectedBy
// the patched control graph can change. For each, a counting walk over the
// interned graph (fastWalk) gives its confirmed and possible counts, full
// and pair, under the fixes; a fix only removes or weakens edges, so equal
// counts mean equal reach sets, and the totals and counts depend on the
// sets alone. Only principals whose counts change get a full path walk for
// their score. Results are cached per Index by fix set, so gop sarif, gop
// summary and the findings JSON that share an Index score each fix once.
func (ix *Index) whatIf(fixes []Fix) *whatIfResult {
	key := whatIfKey(fixes)
	ix.wiMu.Lock()
	if r, ok := ix.wiCache[key]; ok {
		ix.wiMu.Unlock()
		return r
	}
	ix.wiMu.Unlock()

	full, pair := ix.baseScoresAndPairs()
	res := &whatIfResult{after: ix.baseTotals}
	cg := ix.patchedControl(fixes)
	if todo := ix.affectedPrincipals(cg); len(todo) > 0 {
		fx, fk := ix.fast(), ix.walkKinds()
		ov := fx.overlay(cg)
		sps := ix.scoringPrincipals()
		type out struct {
			full, pair   Score
			fullD, pairD bool
		}
		outs := make([]out, len(todo))
		nw := workers()
		walks := make([]*fastWalk, nw)
		parallelFor(len(todo), nw, func(w, j int) {
			if walks[w] == nil {
				walks[w] = newFastWalk(len(fx.ids), fk.orgs)
			}
			i := todo[j]
			p := sps[i]
			n := fx.num[p]
			o := &outs[j]
			if c, ps := walks[w].counts(fx, fk, ov, n, false); c != full[i].Confirmed || ps != full[i].Possible {
				o.full, o.fullD = ix.scoreOf(p, ix.reach(cg, p)), true
			}
			if c, ps := walks[w].counts(fx, fk, ov, n, true); c != pair[i].Confirmed || ps != pair[i].Possible {
				o.pair, o.pairD = ix.scoreOf(p, ix.pairReach(cg, p)), true
			}
		})
		var after []Score
		for j, i := range todo {
			o := outs[j]
			if o.fullD {
				res.idx = append(res.idx, int32(i))
				res.full = append(res.full, o.full)
			}
			if o.pairD {
				if after == nil {
					after = slices.Clone(pair)
				}
				after[i] = o.pair
			}
		}
		if after != nil {
			res.after = totalsOf(after)
		}
	}

	ix.wiMu.Lock()
	defer ix.wiMu.Unlock()
	if ix.wiCache == nil {
		ix.wiCache = map[string]*whatIfResult{}
	}
	if ix.wiScores+len(res.idx) <= maxCachedScores {
		ix.wiCache[key] = res
		ix.wiScores += len(res.idx)
	}
	return res
}

// affectedPrincipals lists, by index into ScoringPrincipals, the scoring
// principals affectedBy cg.
func (ix *Index) affectedPrincipals(cg *controlGraph) []int {
	hit := ix.affectedBy(cg)
	if hit == nil {
		return nil
	}
	fx := ix.fast()
	var todo []int
	for i, p := range ix.scoringPrincipals() {
		if n, ok := fx.num[p]; ok && hit[n] {
			todo = append(todo, i)
		}
	}
	return todo
}

// pathScored reports whether a score has parts that depend on the paths and
// not only on the reach sets: advisories passed through, agent workflows
// started through the principal's own trigger, repos merged through a bot.
func (ix *Index) pathScored() bool {
	return ix.hasAdvisories() || ix.hasAgents() || ix.hasBotMerge()
}

// whatIfCache holds an Index's what-if results by fix set (see whatIf),
// up to maxCachedScores changed scores in all.
type whatIfCache struct {
	wiMu     sync.Mutex
	wiCache  map[string]*whatIfResult
	wiScores int
}

// --- counting walks over the interned graph ------------------------------

// fedge is one control edge of a patched node, interned.
type fedge struct {
	to     int32
	ci, ok bool
}

// overlay interns cg.over: the out-edges of each patched node.
func (fx *fastIndex) overlay(cg *controlGraph) map[int32][]fedge {
	ov := make(map[int32][]fedge, len(cg.over))
	for from, es := range cg.over {
		fs := make([]fedge, len(es))
		for i, ce := range es {
			fs[i] = fedge{to: fx.num[ce.to], ci: ce.ci, ok: Verified(ce.hop.Evidence)}
		}
		ov[fx.num[from]] = fs
	}
	return ov
}

// Node kinds a Counts field counts.
const (
	countNone uint8 = iota
	countRepo
	countWorkflow
	countSecret
	countOIDC
	countRunner
	countCloud
	countAction // in reach sets and group keys, not in Counts
)

// fastKinds is, per interned node, the Counts field it adds to and, for a
// repo, the number of its org (-1 when the ID names none).
type fastKinds struct {
	kind  []uint8
	org   []int32
	orgs  int
	orgID []string // org number -> "org:X"
}

func (ix *Index) walkKinds() *fastKinds {
	ix.kindsOnce.Do(func() {
		fx := ix.fast()
		fk := &fastKinds{kind: make([]uint8, len(fx.ids)), org: make([]int32, len(fx.ids))}
		orgNum := map[string]int32{}
		for i, id := range fx.ids {
			fk.org[i] = -1
			switch ix.Kind(id) {
			case KindRepo:
				fk.kind[i] = countRepo
				if o := OrgOf(id); o != "" {
					n, ok := orgNum[o]
					if !ok {
						n = int32(len(orgNum))
						orgNum[o] = n
						fk.orgID = append(fk.orgID, o)
					}
					fk.org[i] = n
				}
			case KindWorkflow:
				fk.kind[i] = countWorkflow
			case KindSecret:
				fk.kind[i] = countSecret
			case KindOIDC:
				fk.kind[i] = countOIDC
			case KindRunner:
				fk.kind[i] = countRunner
			case KindCloudTarget:
				fk.kind[i] = countCloud
			case KindActionRef:
				fk.kind[i] = countAction
			}
		}
		fk.orgs = len(orgNum)
		ix.kinds = fk
	})
	return ix.kinds
}

// fastWalk is one worker's buffers for counts. Stamps avoid clearing the
// per-node arrays between walks.
type fastWalk struct {
	stamp      uint32
	ctrl, seen []uint32
	conf       []uint32 // reached by the verified walk of the current call
	orgConf    []uint32
	orgSeen    []uint32
	queue      []int32
}

// getWalk takes a fastWalk sized for ix from its pool; put it back with
// ix.walkPool.Put.
func (ix *Index) getWalk() *fastWalk {
	if w, ok := ix.walkPool.Get().(*fastWalk); ok {
		return w
	}
	return newFastWalk(len(ix.fast().ids), ix.walkKinds().orgs)
}

func newFastWalk(nodes, orgs int) *fastWalk {
	return &fastWalk{ctrl: make([]uint32, nodes), seen: make([]uint32, nodes), conf: make([]uint32, nodes),
		orgConf: make([]uint32, orgs), orgSeen: make([]uint32, orgs)}
}

// walk visits the nodes Reach from p reaches over the base graph with the
// overlay's nodes patched, p excluded, each once: over verified edges only
// when verified is set, never entering an org_members population other
// than p when pair is set (pairReach). Like bfs it expands a node only once
// it is controlled and records the targets of CI edges; the set it visits
// is the reach set, whatever the order. It returns the walk's stamp: a node
// v was visited when w.seen[v] equals it, until the next walk.
func (w *fastWalk) walk(fx *fastIndex, ov map[int32][]fedge, p int32, verified, pair bool, visit func(v int32)) uint32 {
	w.stamp++
	mark := w.stamp
	w.ctrl[p], w.seen[p] = mark, mark
	w.queue = append(w.queue[:0], p)
	step := func(v int32, ci, ok bool) {
		if (verified && !ok) || w.ctrl[v] == mark || (ci && w.seen[v] == mark) || (pair && fx.isPop[v]) {
			return
		}
		if w.seen[v] != mark {
			w.seen[v] = mark
			visit(v)
		}
		if !ci {
			w.ctrl[v] = mark
			w.queue = append(w.queue, v)
		}
	}
	for i := 0; i < len(w.queue); i++ {
		u := w.queue[i]
		if es, ok := ov[u]; ok {
			for _, e := range es {
				step(e.to, e.ci, e.ok)
			}
			continue
		}
		for e := fx.start[u]; e < fx.start[u+1]; e++ {
			step(fx.to[e], fx.ci[e], fx.ok[e])
		}
	}
	return mark
}

func addCount(c *Counts, k uint8) {
	switch k {
	case countRepo:
		c.Repos++
	case countWorkflow:
		c.Workflows++
	case countSecret:
		c.Secrets++
	case countOIDC:
		c.OIDC++
	case countRunner:
		c.Runners++
	case countCloud:
		c.CloudTargets++
	}
}

// counts is the Confirmed and Possible counts of Reach from p over the base
// graph with the overlay's nodes patched (pairReach's when pair is set): a
// verified-only walk gives the confirmed nodes, a walk over every edge the
// rest, as reachSkip fills them.
func (w *fastWalk) counts(fx *fastIndex, fk *fastKinds, ov map[int32][]fedge, p int32, pair bool) (conf, poss Counts) {
	cm := w.stamp + 1 // the verified walk's stamp
	w.walk(fx, ov, p, true, pair, func(v int32) {
		w.conf[v] = cm
		addCount(&conf, fk.kind[v])
		if o := fk.org[v]; o >= 0 && w.orgConf[o] != cm {
			w.orgConf[o] = cm
			conf.Orgs++
		}
	})
	am := w.stamp + 1
	w.walk(fx, ov, p, false, pair, func(v int32) {
		if w.conf[v] == cm {
			return
		}
		addCount(&poss, fk.kind[v])
		if o := fk.org[v]; o >= 0 && w.orgConf[o] != cm && w.orgSeen[o] != am {
			w.orgSeen[o] = am
			poss.Orgs++
		}
	})
	return conf, poss
}

// confirmedIDs is confirmedTargets(Reach(p)) from a verified walk over the
// base graph: every confirmed-reached target and the org of every
// confirmed repo, sorted.
func (w *fastWalk) confirmedIDs(fx *fastIndex, fk *fastKinds, p int32) []string {
	var ids []string
	cm := w.stamp + 1
	w.walk(fx, nil, p, true, false, func(v int32) {
		if fk.kind[v] == countNone {
			return
		}
		ids = append(ids, fx.ids[v])
		if o := fk.org[v]; o >= 0 && w.orgConf[o] != cm {
			w.orgConf[o] = cm
			ids = append(ids, fk.orgID[o])
		}
	})
	slices.Sort(ids)
	return ids
}

// LostConfirmed counts the distinct targets that at least one of the
// principals confirmed-reaches on the graph as collected and no longer does
// with the fixes applied (Orgs is left 0): what the fixes take away from
// them together. Each principal is walked twice over the interned graph,
// without paths.
func (ix *Index) LostConfirmed(fixes []Fix, principals []string) Counts {
	cg := ix.patchedControl(fixes)
	if cg == ix.baseCtl() || len(principals) == 0 {
		return Counts{}
	}
	fx, fk := ix.fast(), ix.walkKinds()
	ov := fx.overlay(cg)
	nw := workers()
	walks := make([]*fastWalk, nw)
	lost := make([][]bool, nw)
	parallelFor(len(principals), nw, func(w, i int) {
		if walks[w] == nil {
			walks[w] = newFastWalk(len(fx.ids), fk.orgs)
			lost[w] = make([]bool, len(fx.ids))
		}
		n, ok := fx.num[principals[i]]
		if !ok {
			return
		}
		wk := walks[w]
		var had []int32
		wk.walk(fx, nil, n, true, false, func(v int32) { had = append(had, v) })
		after := wk.walk(fx, ov, n, true, false, func(int32) {})
		for _, v := range had {
			if wk.seen[v] != after {
				lost[w][v] = true
			}
		}
	})
	var c Counts
	for v := range fx.ids {
		for w := range lost {
			if lost[w] != nil && lost[w][v] {
				addCount(&c, fk.kind[v])
				break
			}
		}
	}
	return c
}
