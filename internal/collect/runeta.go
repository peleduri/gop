package collect

import (
	"context"
	"math"
	"slices"
	"sync"
	"time"
)

// This file keeps an operator informed during a long collection: where the
// run is (phase 6/16, units done), when it will end (an ETA from the
// requests left and the rate limit), a heartbeat line at least every
// minute while it waits for a rate limit, and an estimate at the start
// that recommends GitHub App mode when one token would take hours.

// heartbeatEvery is the longest a rate-limit wait stays silent.
const heartbeatEvery = time.Minute

// heartbeat logs while a Client waits for a rate limit. Copies of a Client
// share it; status, set by the collector, describes the run's position.
type heartbeat struct {
	logf func(string, ...any)

	mu     sync.Mutex
	status func() string
	waited time.Duration
}

// withHeartbeat returns a copy of c whose rate-limit waits go through h.
func (c *Client) withHeartbeat(h *heartbeat) *Client {
	cp := *c
	cp.hb = h
	return &cp
}

// waitFor sleeps d for what (for example "the rest rate limit reset"). With
// a heartbeat it sleeps at most heartbeatEvery at a time and logs a line
// between the steps, so a waiting run is never silent for longer.
func (c *Client) waitFor(ctx context.Context, d time.Duration, what string) error {
	h := c.hb
	if h == nil {
		return c.sleep(ctx, d)
	}
	h.mu.Lock()
	h.waited += d
	h.mu.Unlock()
	for left := d; left > 0; {
		step := min(left, heartbeatEvery)
		if err := c.sleep(ctx, step); err != nil {
			return err
		}
		left -= step
		if left > 0 {
			h.beat(what, left)
		}
	}
	return nil
}

// beat logs one heartbeat line.
func (h *heartbeat) beat(what string, left time.Duration) {
	h.mu.Lock()
	logf, status := h.logf, h.status
	h.mu.Unlock()
	if logf == nil {
		return
	}
	line := "collect: waiting for " + what + ": " + formatETA(left) + " left"
	if status != nil {
		if s := status(); s != "" {
			line += " | " + s
		}
	}
	logf("%s", line)
}

// totalWaited is the time the run spent (or is spending) in rate-limit waits.
func (h *heartbeat) totalWaited() time.Duration {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.waited
}

// ---- position and ETA ----

// etaState tracks the run for the ETA: when each phase started (in requests
// sent) and the last progress reported.
type etaState struct {
	k     *collector
	hb    *heartbeat
	start time.Time

	mu         sync.Mutex
	phase      string
	phaseStart int // requests sent when phase started
	last       Progress
	// In PhaseRepos: the repositories of the orgs read completely, and the
	// requests sent when the last of them was done.
	reposDone, reposSent int
}

// startETA begins tracking the run and gives the heartbeat its status line.
func (k *collector) startETA(hb *heartbeat) {
	k.eta = &etaState{k: k, hb: hb, start: k.c.now()}
	hb.mu.Lock()
	hb.status = k.eta.status
	hb.mu.Unlock()
}

// enter records the start of a phase.
func (e *etaState) enter(phase string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.phase, e.phaseStart = phase, e.k.c.stats.sentTotal()
	e.reposDone, e.reposSent = 0, e.phaseStart
}

// note fills p's position and ETA and remembers it for the heartbeat.
func (e *etaState) note(p *Progress) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if p.Phase == PhaseRepos && p.Phase == e.phase && p.SubTotal == 0 {
		// An org is done: its requests (listing, batched reads) are all in.
		done := 0
		for _, o := range e.k.orgs[:min(p.Done, len(e.k.orgs))] {
			done += len(o.repos)
		}
		e.reposDone, e.reposSent = done, e.k.c.stats.sentTotal()
	}
	if i := slices.Index(runPhases, p.Phase); i >= 0 {
		p.PhaseIndex, p.PhaseCount = i+1, len(runPhases)
		if p.Phase == e.phase {
			p.ETA = e.estimate(*p)
		}
	}
	e.last = *p
}

// status is the heartbeat's description of the run: the last position
// with the ETA as of now.
func (e *etaState) status() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.last
	if p.Phase == "" {
		return ""
	}
	if p.PhaseIndex > 0 && p.Phase == e.phase {
		p.ETA = e.estimate(p)
	}
	return p.position()
}

// phaseReqPerRepo is the requests each phase is assumed to cost per
// repository of the run until it starts; from then on its own requests per
// unit are measured. The repos, workflows and protection phases read every
// repository: batched GraphQL reads of DefaultBatchSize repositories, plus
// the per-repository default workflow permissions where the org default
// does not settle them (assumed for half the repositories). The later
// phases read distinct action refs, host repos, followed files, scripts and
// environments, which grow far slower than the repositories, so they are
// assumed small.
var phaseReqPerRepo = map[string]float64{
	PhaseRepos:         0.1,
	PhaseWorkflows:     0.5 + 1.0/DefaultBatchSize,
	PhaseNested:        0.02,
	phaseActionsAccess: 0.01,
	phaseRefs:          0.01,
	phaseTags:          0.01,
	PhaseProtection:    1.0 / DefaultBatchSize,
	phaseIndirect:      0.02,
	phaseBotScripts:    0.01,
	phaseActionsApprov: 0.005,
	phasePolicyFiles:   0.005,
	phaseRefProtection: 0.01,
	phaseEnvironments:  0.02,
}

// repoEstimate is the run's repository count: those listed, and for orgs
// not listed yet the count from the enterprise org list, else the average
// of the listed orgs. 0 when nothing is known yet.
func (k *collector) repoEstimate() (repos, listedOrgs int) {
	unknown := 0
	for _, o := range k.orgs {
		switch {
		case len(o.repos) > 0:
			repos += len(o.repos)
			listedOrgs++
		case o.repoTotal > 0:
			repos += o.repoTotal
		case !o.archived:
			unknown++
		}
	}
	if unknown > 0 && listedOrgs > 0 {
		repos += unknown * repos / max(len(k.orgs)-unknown, 1)
	}
	return repos, listedOrgs
}

// estimate returns the time left in the run at progress p (e.mu held).
func (e *etaState) estimate(p Progress) time.Duration {
	k := e.k
	repos, _ := k.repoEstimate()
	if repos == 0 {
		return 0
	}
	sent := k.c.stats.sentTotal()
	spent := float64(sent - e.phaseStart)
	idx := slices.Index(runPhases, p.Phase)
	left := 0.0
	switch {
	case p.Phase == PhaseRepos:
		// Done and Total count orgs, and an org's batched reads come before
		// its repositories: go by the repositories of the orgs done.
		if e.reposDone > 0 {
			left = float64(max(repos-e.reposDone, 0)) * float64(e.reposSent-e.phaseStart) / float64(e.reposDone)
		} else {
			left = float64(repos) * phaseReqPerRepo[PhaseRepos]
		}
	case p.Done > 0 && p.Total >= p.Done:
		left = float64(p.Total-p.Done) * spent / float64(p.Done)
	case p.Total > p.Done:
		left = float64(repos) * phaseReqPerRepo[p.Phase]
	}
	for _, ph := range runPhases[idx+1:] {
		left += float64(repos) * phaseReqPerRepo[ph]
	}
	return k.timeFor(left, sent, e.start, e.hb.totalWaited())
}

// timeFor is how long left requests take: at the rate the run sent its
// requests so far (rate-limit waits excluded), plus a wait for every reset
// the budget left (remaining minus Config.Reserve, then the hourly limit
// minus the reserve per reset) runs out before them. In App mode it reads
// the budget of the installation of the org being read.
func (k *collector) timeFor(left float64, sent int, start time.Time, waited time.Duration) time.Duration {
	now := k.c.now()
	perReq := float64(estLatencyMillis) / 1000
	if busy := now.Sub(start) - waited; sent >= 20 && busy > 0 {
		perReq = busy.Seconds() / float64(sent)
	}
	rs := k.c.RateState()
	if k.app != nil && len(k.orgs) > 0 {
		rs = k.cl(k.orgs[min(k.phaseOrg, len(k.orgs)-1)].login).RateState()
	}
	secs := left * perReq
	reserve := k.cfg.Reserve
	if rs.RESTRemaining >= 0 && rs.RESTLimit > reserve {
		avail := float64(max(rs.RESTRemaining-reserve, 0))
		per := float64(rs.RESTLimit - reserve)
		if left > avail {
			windows := math.Ceil((left - avail) / per)
			resetIn := max(rs.RESTReset.Sub(now), 0).Seconds()
			lastWindow := left - avail - (windows-1)*per
			secs = max(avail*perReq, resetIn) + (windows-1)*3600 + lastWindow*perReq
		}
	}
	return time.Duration(secs * float64(time.Second))
}

// ---- the estimate at the start ----

// tokenModeMinutes estimates the minutes of a token-mode collect of
// requests requests, restRequests of them REST, with remaining of limit
// REST requests left and the reset resetIn away (remaining < 0: unknown,
// no waits), and the rate-limit resets it waits for. gop doctor and the
// estimate at the start of gop collect share it.
func tokenModeMinutes(requests, restRequests, remaining, limit int, resetIn time.Duration) (minutes, waits int) {
	m := float64(requests) * estLatencyMillis / 1000 / 60
	if remaining >= 0 && limit > 0 && restRequests > remaining {
		waits = int(math.Ceil(float64(restRequests-remaining) / float64(limit)))
		m += max(resetIn, 0).Minutes() + float64(waits-1)*60
	}
	return max(int(math.Ceil(m)), 1), waits
}

// upfrontEstimate logs, in token mode once the orgs are listed with their
// repository counts, the gop doctor estimate of the run, and recommends
// GitHub App mode when it is above the doctor threshold. The run goes on.
func (k *collector) upfrontEstimate() {
	if k.app != nil || k.eta == nil {
		return
	}
	var orgReqs []int
	repos := 0
	for _, o := range k.orgs {
		if o.archived {
			continue
		}
		if o.repoTotal < 0 {
			return // counts not returned: no estimate
		}
		repos += o.repoTotal
		orgReqs = append(orgReqs, estOrgRequests(o.repoTotal))
	}
	if len(orgReqs) == 0 {
		return
	}
	requests := estEnterprise + sum(orgReqs)
	rs := k.c.RateState()
	remaining, limit := rs.RESTRemaining, rs.RESTLimit
	if remaining < 0 || limit <= 0 {
		// Not reported yet: GitHub's hourly budget for a token.
		remaining, limit = estAppBudget, estAppBudget
	}
	reserve := k.cfg.Reserve
	resetIn := time.Hour
	if !rs.RESTReset.IsZero() {
		resetIn = rs.RESTReset.Sub(k.c.now())
	}
	minutes, waits := tokenModeMinutes(requests, requests, max(remaining-reserve, 0), max(limit-reserve, 1), resetIn)
	k.logf("collect: estimate: about %d requests for %d repositories in %d orgs, about %s with this token (%d rate-limit resets)",
		requests, repos, len(orgReqs), formatETA(time.Duration(minutes)*time.Minute), waits)
	if minutes <= recommendAppMinutes && waits <= recommendAppWaits {
		return
	}
	parallel := (Config{Parallel: k.cfg.Parallel}).parallel()
	appMin, _ := appSchedule(orgReqs, requests-sum(orgReqs), estAppBudget, estAppBudget, time.Hour, parallel)
	k.logf("collect: recommendation: one token has one hourly rate limit; in GitHub App mode each org installation has its own and "+
		"up to %d orgs are read at a time: about %s (see %s). This run goes on.",
		parallel, formatETA(time.Duration(max(int(math.Ceil(appMin)), 1))*time.Minute), AppModeDoc)
}
