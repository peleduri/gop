package collect

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// Progress phases, in the order a run goes through them.
const (
	// PhaseFetch is the parallel prefetch of GitHub App mode (parallel.go),
	// before the other phases: Done counts the orgs whose worker finished.
	PhaseFetch     = "fetch"
	PhaseOrgs      = "orgs"
	PhaseSettings  = "settings"
	PhaseMembers   = "members"
	PhaseRepos     = "repos"
	PhaseWorkflows = "workflows"
	PhaseNested    = "nested"
	// PhaseProtection reads default-branch protection (repo hardening).
	PhaseProtection = "protection"
)

// progressInterval is the shortest gap between two default progress lines.
const progressInterval = 5 * time.Second

// Progress is one progress update of a collection run. Done never decreases
// within a phase. Total is the number of units known so far (for nested, it
// grows as new references are found). A remaining count of -1 means no
// response has reported it yet.
type Progress struct {
	Phase            string
	Done, Total      int
	RESTRemaining    int
	GraphQLRemaining int
	// GraphQLPoints is the GraphQL rate-limit points spent so far in the
	// run (a query costs at least 1; batched queries report their cost).
	GraphQLPoints int
	// ResetAt is when the REST budget resets (zero when unknown).
	ResetAt time.Time
	// Cache holds the response cache counts; nil when the cache is off.
	Cache *CacheStats
	// Installations holds each GitHub App installation's budget, sorted by
	// login, in App mode, where every installation has its own budget and
	// RESTRemaining and GraphQLRemaining are -1.
	Installations []InstallationBudget
	// PhaseIndex is Phase's 1-based position among the PhaseCount phases of
	// a run; 0 for the prefetch, which runs before them.
	PhaseIndex, PhaseCount int
	// SubDone and SubTotal count the repositories of the org being read in
	// PhaseRepos, whose Done and Total count orgs; zero otherwise.
	SubDone, SubTotal int
	// ETA is the estimated time left in the run: the requests left, from
	// the phases' unit counts and the requests per unit seen so far, at the
	// rate the run has sent them, plus the rate-limit resets it must wait
	// for. Zero when not known yet.
	ETA time.Duration
}

// position renders the phase position, counts and ETA, for example
// "phase 5/16 workflows 1200/3000 repos | eta 3h10m".
func (p Progress) position() string {
	var b strings.Builder
	if p.PhaseIndex > 0 && p.PhaseCount > 0 {
		b.WriteString("phase " + strconv.Itoa(p.PhaseIndex) + "/" + strconv.Itoa(p.PhaseCount) + " ")
	}
	b.WriteString(p.Phase + " " + strconv.Itoa(p.Done) + "/" + strconv.Itoa(p.Total))
	if u := phaseUnits[p.Phase]; u != "" {
		b.WriteString(" " + u)
	}
	if p.SubTotal > 0 {
		b.WriteString(" (" + strconv.Itoa(p.SubDone) + "/" + strconv.Itoa(p.SubTotal) + " repos in this org)")
	}
	if p.ETA > 0 {
		b.WriteString(" | eta " + formatETA(p.ETA))
	}
	return b.String()
}

// formatETA renders d as "3h10m", "12m" or "40s".
func formatETA(d time.Duration) string {
	switch {
	case d >= time.Hour:
		d = d.Round(time.Minute)
		h := int(d / time.Hour)
		m := int((d % time.Hour) / time.Minute)
		return strconv.Itoa(h) + "h" + strconv.Itoa(m) + "m"
	case d >= time.Minute:
		return strconv.Itoa(int(d.Round(time.Minute)/time.Minute)) + "m"
	}
	return strconv.Itoa(max(int(d.Round(time.Second)/time.Second), 1)) + "s"
}

// phaseUnits names what a phase counts, for the default progress line.
var phaseUnits = map[string]string{
	PhaseOrgs:          "orgs",
	PhaseSettings:      "steps",
	PhaseMembers:       "steps",
	PhaseRepos:         "orgs",
	PhaseWorkflows:     "repos",
	PhaseNested:        "refs",
	PhaseProtection:    "repos",
	PhaseFetch:         "orgs",
	phaseActionsAccess: "repos",
	phaseRefs:          "refs",
	phaseTags:          "tags",
	phaseIndirect:      "workflows",
	phaseBotScripts:    "workflows",
	phaseActionsApprov: "repos",
	phasePolicyFiles:   "repos",
	phaseRefProtection: "refs",
	phaseEnvironments:  "repos",
}

// String renders p as one log line, for example
// "workflows 1200/3000 repos | graphql 4100 left, 52 points used | rest 4870 left, resets 14:05Z".
func (p Progress) String() string {
	var b strings.Builder
	b.WriteString(p.position())
	switch {
	case p.GraphQLRemaining >= 0 && p.GraphQLPoints > 0:
		b.WriteString(" | graphql " + strconv.Itoa(p.GraphQLRemaining) + " left, " + strconv.Itoa(p.GraphQLPoints) + " points used")
	case p.GraphQLRemaining >= 0:
		b.WriteString(" | graphql " + strconv.Itoa(p.GraphQLRemaining) + " left")
	case p.GraphQLPoints > 0:
		b.WriteString(" | graphql " + strconv.Itoa(p.GraphQLPoints) + " points used")
	}
	if p.RESTRemaining >= 0 {
		b.WriteString(" | rest " + strconv.Itoa(p.RESTRemaining) + " left")
		if !p.ResetAt.IsZero() {
			b.WriteString(", resets " + p.ResetAt.UTC().Format("15:04") + "Z")
		}
	}
	if len(p.Installations) > 0 {
		b.WriteString(installationsString(p.Installations))
	}
	if p.Cache != nil {
		b.WriteString(" | cache " + strconv.Itoa(p.Cache.Hits) + " hits, " + strconv.Itoa(p.Cache.Fetched) + " fetched")
		if p.Cache.Resumed > 0 {
			b.WriteString(", " + strconv.Itoa(p.Cache.Resumed) + " resumed")
		}
	}
	return b.String()
}

// progressFunc returns cfg.Progress, else a throttled logger on cfg.Logf
// (stderr in the CLI), else nil.
func progressFunc(cfg Config) func(Progress) {
	return progressFuncAt(cfg, time.Now)
}

// progressFuncAt is progressFunc with the logger's clock.
func progressFuncAt(cfg Config, now func() time.Time) func(Progress) {
	if cfg.Progress != nil {
		return cfg.Progress
	}
	if cfg.Logf == nil {
		return nil
	}
	return newProgressLogger(cfg.Logf, now)
}

// newProgressLogger logs at most one progress line every progressInterval,
// and the first line of every phase.
func newProgressLogger(logf func(string, ...any), now func() time.Time) func(Progress) {
	var (
		mu        sync.Mutex
		last      time.Time
		lastPhase string
	)
	return func(p Progress) {
		mu.Lock()
		defer mu.Unlock()
		t := now()
		if !last.IsZero() && t.Sub(last) < progressInterval && p.Phase == lastPhase {
			return
		}
		last, lastPhase = t, p.Phase
		logf("collect: %s", p.String())
	}
}

// progress reports one update with the client's last seen rate budget.
func (k *collector) progress(phase string, done, total int) {
	k.progressSub(phase, done, total, 0, 0)
}

// progressSub is progress with the repositories of the org being read in
// PhaseRepos.
func (k *collector) progressSub(phase string, done, total, subDone, subTotal int) {
	if k.progressFn == nil {
		return
	}
	rs := k.c.RateState()
	p := Progress{
		Phase: phase, Done: done, Total: total, SubDone: subDone, SubTotal: subTotal,
		RESTRemaining: rs.RESTRemaining, GraphQLRemaining: rs.GraphQLRemaining, GraphQLPoints: rs.GraphQLPoints,
		ResetAt: rs.RESTReset,
	}
	if k.app != nil {
		p.RESTRemaining, p.GraphQLRemaining, p.ResetAt = -1, -1, time.Time{}
		p.Installations = k.app.budgets()
	}
	if k.c.cache != nil {
		st := k.c.cache.Stats()
		p.Cache = &st
	}
	k.eta.note(&p)
	k.progressFn(p)
}
