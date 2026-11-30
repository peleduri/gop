package report

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/peleduri/gop/internal/findings"
	"github.com/peleduri/gop/internal/fixplan"
	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/sanitize"
	"github.com/peleduri/gop/internal/sarif"
	"github.com/peleduri/gop/internal/summary"
)

// FindingsVersion is the schema of gop report --format json
// (schema/gop.findings.v1.schema.json).
const FindingsVersion = "gop.findings/v1"

// Finding statuses across runs (gop report --format json --previous).
const (
	StatusNew       = "new"
	StatusRecurring = "recurring"
	StatusClosed    = "closed"
)

// FindingsDoc is the gop report --format json document: every finding with
// its stable ID (internal/findings), the headline numbers and the coverage,
// grouped and in full. With a previous run each finding has a status and
// first_seen, and the findings the previous run had and this one does not
// are listed once in Closed.
type FindingsDoc struct {
	Schema     string `json:"schema"`
	Enterprise string `json:"enterprise"`
	GopVersion string `json:"gop_version"`
	// RunAt is when the graph was collected (its collected_at).
	RunAt time.Time `json:"run_at"`
	// PreviousRunAt is the run_at of the previous run; nil without one.
	PreviousRunAt *time.Time          `json:"previous_run_at,omitempty"`
	Headline      FindingsHeadline    `json:"headline"`
	Coverage      FindingsCoverage    `json:"coverage"`
	Findings      []Finding           `json:"findings"`
	Closed        []Finding           `json:"closed,omitempty"`
	Rules         []summary.RuleCount `json:"rules"`
}

// FindingsHeadline holds the headline numbers of the report.
type FindingsHeadline struct {
	summary.Headline
	Pairs      summary.Pairs      `json:"pairs"`
	Severities summary.Severities `json:"severities"`
	Findings   int                `json:"findings"`
	Possible   int                `json:"possible"`
	Partial    bool               `json:"partial"`
}

// FindingsCoverage is what the token could not see: the grouped rows of the
// report's Coverage section and every entry.
type FindingsCoverage struct {
	Line    string             `json:"line"`
	Total   int                `json:"total"`
	Groups  []FindingsCovGroup `json:"groups"`
	Entries []graph.Coverage   `json:"entries"`
}

// FindingsCovGroup is one row of the grouped Coverage section.
type FindingsCovGroup struct {
	Where    string `json:"where"`
	Org      string `json:"org,omitempty"`
	Facts    string `json:"facts"`
	N        int    `json:"n"`
	Reason   string `json:"reason"`
	NeedsFix string `json:"needs_fix"`
	Single   bool   `json:"single"`
}

// Finding is one finding: one SARIF result of gop sarif --include-possible.
type Finding struct {
	// ID is findings.ID: the same as the SARIF gopFinding/v1 fingerprint
	// and the gop summary top[].id.
	ID       string `json:"id"`
	Rule     string `json:"rule"`
	RuleName string `json:"rule_name"`
	Severity string `json:"severity"`
	// Evidence is confirmed, or possible when a hop is not visible.
	Evidence string `json:"evidence"`
	// EvidenceLevel is the evidence of the finding's edge (live, inferred,
	// audit, supplied file, not_visible).
	EvidenceLevel string `json:"evidence_level"`
	// ObservedAt is when the finding's org was last read.
	ObservedAt *time.Time `json:"observed_at,omitempty"`
	Org        string     `json:"org,omitempty"`
	Repo       string     `json:"repo,omitempty"`
	Workflow   string     `json:"workflow,omitempty"`
	File       string     `json:"file,omitempty"`
	Line       int        `json:"line,omitempty"`
	Message    string     `json:"message"`
	Edge       string     `json:"edge"`
	Fix        FindingFix `json:"fix"`
	Removes    Removes    `json:"removes"`
	// ConfirmedPrincipals and PossiblePrincipals are who reaches the
	// finding's edge.
	ConfirmedPrincipals []string `json:"confirmed_principals"`
	PossiblePrincipals  []string `json:"possible_principals"`
	Advisories          []string `json:"advisories,omitempty"`
	Agent               string   `json:"agent,omitempty"`
	// Owner is the owning team of Repo (graph owner_team, docs/owners.md),
	// absent when the repo has no known owner.
	Owner *FindingOwner `json:"owner,omitempty"`
	// Status, FirstSeen and ClosedAt are set only with a previous run.
	Status    string     `json:"status,omitempty"`
	FirstSeen *time.Time `json:"first_seen,omitempty"`
	ClosedAt  *time.Time `json:"closed_at,omitempty"`
}

// FindingOwner is the team a finding is routed to and where it came from.
type FindingOwner struct {
	Team   string `json:"team"`
	Source string `json:"source"`
}

// FindingFix is the fix that closes a finding: its gop fix ID and the spec
// gop fix-plan takes.
type FindingFix struct {
	ID   string          `json:"id"`
	Spec fixplan.FixSpec `json:"spec"`
}

// Removes is what the fix takes away: its share of confirmed (principal,
// repo) pairs and the terminal impact behind the finding.
type Removes struct {
	ReachPct  float64         `json:"reach_pct"`
	Terminals sarif.Terminals `json:"terminals"`
}

// fixID is the gop fix ID of a fix spec, as gop suggest and the report name
// it ("pin:action:acme-actions/deploy@main").
func fixID(s fixplan.FixSpec) string {
	switch s.Type {
	case "pin_ref":
		return graph.PinRef{Action: s.Action}.ID()
	case "lower_default_perm":
		return graph.LowerDefaultPerm{Org: s.Org, To: s.To}.ID()
	case "restrict_token":
		return graph.RestrictToken{Workflow: s.Workflow}.ID()
	case "harden_trigger":
		return graph.HardenTrigger{Workflow: s.Workflow}.ID()
	case "block_bot_merge":
		return graph.BlockBotMerge{Repo: s.Repo}.ID()
	case "reduce_owners":
		return graph.ReduceOwners{Threshold: s.Threshold}.ID()
	}
	return s.Type
}

// BuildFindings computes the findings document of g. version is the gop
// version for gop_version.
func BuildFindings(g *graph.Graph, version string) (*FindingsDoc, error) {
	if version == "" {
		version = "dev"
	}
	ix := graph.NewIndex(g)
	log, err := sarif.BuildIndex(ix, sarif.Options{Version: version, IncludePossible: true})
	if err != nil {
		return nil, err
	}
	sum := summary.FromLog(g, ix, log, summary.Options{Version: version})
	doc := &FindingsDoc{Schema: FindingsVersion, Enterprise: jsName(g.Enterprise), GopVersion: jsName(version),
		RunAt: g.CollectedAt.UTC(), Rules: sum.Rules, Findings: []Finding{}}
	doc.Headline = FindingsHeadline{Headline: sum.Headline, Pairs: sum.Pairs, Severities: sum.Severities,
		Findings: sum.Findings, Partial: g.Partial}
	cv := groupCoverage(g.Coverage, -1)
	doc.Coverage = FindingsCoverage{Line: cv.Line, Total: cv.Total, Groups: []FindingsCovGroup{}, Entries: []graph.Coverage{}}
	for _, r := range cv.Rows {
		doc.Coverage.Groups = append(doc.Coverage.Groups, FindingsCovGroup{Where: jsLine(r.Where), Org: jsName(r.Org), Facts: jsLine(r.Facts),
			N: r.N, Reason: jsLine(r.Reason), NeedsFix: jsLine(r.NeedsFix), Single: r.Single})
	}
	for _, c := range g.Coverage {
		doc.Coverage.Entries = append(doc.Coverage.Entries, graph.Coverage{Scope: jsLine(c.Scope), Fact: jsLine(c.Fact), Reason: jsLine(c.Reason), NeedsFix: jsLine(c.NeedsFix)})
	}
	rules := sarif.Rules()
	seen := map[string]bool{}
	for _, r := range log.Runs[0].Results {
		f := findingOf(g, r, rules)
		if o, ok := ix.RepoOwner("repo:" + f.Repo); ok && f.Repo != "" {
			f.Owner = &FindingOwner{Team: jsName(o.Team), Source: o.Source}
		}
		if seen[f.ID] {
			continue // one ID, one finding
		}
		seen[f.ID] = true
		if f.Evidence == "possible" {
			doc.Headline.Possible++
		}
		doc.Findings = append(doc.Findings, f)
	}
	sortFindings(doc.Findings)
	return doc, nil
}

func findingOf(g *graph.Graph, r sarif.Result, rules []sarif.Rule) Finding {
	p := r.Properties
	f := Finding{ID: r.PartialFingerprints[findings.IDKey], Rule: r.RuleID, Severity: p.Severity, Evidence: "confirmed",
		EvidenceLevel: string(p.Evidence), Message: jsLine(r.Message.Text), Edge: jsLine(p.Edge),
		Fix:                 FindingFix{ID: jsLine(fixID(p.Fix)), Spec: p.Fix},
		Removes:             Removes{ReachPct: p.ReachRemovedPct, Terminals: p.Terminals},
		ConfirmedPrincipals: jsNames(p.ConfirmedPrincipals), PossiblePrincipals: jsNames(p.PossiblePrincipals),
		Advisories: jsNames(p.Advisories), Agent: jsName(p.Agent)}
	if r.RuleIndex >= 0 && r.RuleIndex < len(rules) {
		f.RuleName = rules[r.RuleIndex].Name
	}
	if p.Possible {
		f.Evidence = "possible"
	}
	f.Repo, f.Org = p.Repository, p.Org
	for _, loc := range r.Locations {
		if pl := loc.PhysicalLocation; pl != nil {
			f.File = pl.ArtifactLocation.URI
			if pl.Region != nil {
				f.Line = pl.Region.StartLine
			}
		}
		for _, ll := range loc.LogicalLocations {
			switch ll.Kind {
			case "workflow":
				f.Workflow = strings.TrimPrefix(ll.FullyQualifiedName, "workflow:")
			case "repo":
				if f.Repo == "" {
					f.Repo = strings.TrimPrefix(ll.FullyQualifiedName, "repo:")
				}
			}
		}
	}
	if f.Repo == "" && f.Workflow != "" {
		if parts := strings.SplitN(f.Workflow, "/", 3); len(parts) == 3 {
			f.Repo = parts[0] + "/" + parts[1]
		}
	}
	if f.Org == "" && f.Repo != "" {
		f.Org, _, _ = strings.Cut(f.Repo, "/")
	}
	if t, ok := g.OrgCollectedAt[f.Org]; ok && !t.IsZero() {
		t = t.UTC()
		f.ObservedAt = &t
	} else if !g.CollectedAt.IsZero() {
		t := g.CollectedAt.UTC()
		f.ObservedAt = &t
	}
	f.Org, f.Repo, f.Workflow, f.File = jsName(f.Org), jsName(f.Repo), jsName(f.Workflow), jsName(f.File)
	return f
}

// sortFindings orders findings most severe first, confirmed before
// possible, then by rule and ID: the same graph gives the same order.
func sortFindings(fs []Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if sa, sb := findingSevRank(a.Severity), findingSevRank(b.Severity); sa != sb {
			return sa > sb
		}
		if a.Evidence != b.Evidence {
			return a.Evidence == "confirmed"
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		return a.ID < b.ID
	})
}

func findingSevRank(s string) int {
	switch s {
	case sarif.SeverityCritical:
		return 3
	case sarif.SeverityHigh:
		return 2
	case sarif.SeverityMedium:
		return 1
	}
	return 0
}

// name is a GitHub-written name made safe: unsafe characters escaped,
// capped at sanitize.MaxValue runes (as gop summary does).
func jsName(s string) string { return sanitize.Truncate(s, sanitize.MaxValue) }

// line is free text made safe and capped at sanitize.MaxLine runes.
func jsLine(s string) string { return sanitize.Line(s) }

func jsNames(ss []string) []string {
	if ss == nil {
		return []string{}
	}
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = jsName(s)
	}
	return out
}

// ApplyPrevious sets each finding's status and first_seen from the previous
// run and lists the findings it had and this run does not in Closed, with
// closed_at this run's run_at. A finding the previous run already listed as
// closed is not listed again. A previous document without statuses (the
// first run) counts every one of its findings as first seen at its run_at.
func (doc *FindingsDoc) ApplyPrevious(prev *FindingsDoc) {
	pt := prev.RunAt.UTC()
	doc.PreviousRunAt = &pt
	type seenAt struct {
		f     Finding
		first time.Time
	}
	before := map[string]seenAt{}
	for _, f := range prev.Findings {
		first := pt
		if f.FirstSeen != nil {
			first = f.FirstSeen.UTC()
		}
		before[f.ID] = seenAt{f, first}
	}
	now := doc.RunAt
	for i := range doc.Findings {
		f := &doc.Findings[i]
		if b, ok := before[f.ID]; ok {
			first := b.first
			f.Status, f.FirstSeen = StatusRecurring, &first
			delete(before, f.ID)
			continue
		}
		n := now
		f.Status, f.FirstSeen = StatusNew, &n
	}
	doc.Closed = make([]Finding, 0, len(before))
	for _, b := range before {
		c := b.f
		first, closed := b.first, now
		c.Status, c.FirstSeen, c.ClosedAt = StatusClosed, &first, &closed
		doc.Closed = append(doc.Closed, c)
	}
	sortFindings(doc.Closed)
}

// ReadFindings parses a gop report --format json document.
func ReadFindings(r io.Reader) (*FindingsDoc, error) {
	var doc FindingsDoc
	dec := json.NewDecoder(r)
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("findings: %w", err)
	}
	if doc.Schema != FindingsVersion {
		return nil, fmt.Errorf("findings: schema %q, want %q", doc.Schema, FindingsVersion)
	}
	return &doc, nil
}

// WriteFindings streams doc as JSON: the header fields, then one finding
// per line, so the document is never held as one string. Unsafe runes are
// escaped (sanitize.JSON). The same document gives the same bytes.
func WriteFindings(w io.Writer, doc *FindingsDoc) error {
	b := bufio.NewWriter(w)
	var err error
	put := func(s string) {
		if err == nil {
			_, err = b.WriteString(s)
		}
	}
	val := func(v any) {
		if err != nil {
			return
		}
		var raw []byte
		if raw, err = json.Marshal(v); err == nil {
			_, err = b.Write(sanitize.JSON(raw))
		}
	}
	field := func(k string, v any, last bool) {
		put("  " + `"` + k + `": `)
		val(v)
		if !last {
			put(",")
		}
		put("\n")
	}
	list := func(k string, fs []Finding, last bool) {
		put("  " + `"` + k + `": [`)
		for i, f := range fs {
			if i == 0 {
				put("\n    ")
			} else {
				put(",\n    ")
			}
			val(f)
		}
		if len(fs) > 0 {
			put("\n  ")
		}
		put("]")
		if !last {
			put(",")
		}
		put("\n")
	}
	put("{\n")
	field("schema", doc.Schema, false)
	field("enterprise", doc.Enterprise, false)
	field("gop_version", doc.GopVersion, false)
	field("run_at", doc.RunAt, false)
	if doc.PreviousRunAt != nil {
		field("previous_run_at", doc.PreviousRunAt, false)
	}
	field("headline", doc.Headline, false)
	field("rules", doc.Rules, false)
	field("coverage", doc.Coverage, false)
	if doc.PreviousRunAt != nil {
		list("closed", doc.Closed, false)
	}
	list("findings", doc.Findings, true)
	put("}\n")
	if err != nil {
		return err
	}
	return b.Flush()
}
