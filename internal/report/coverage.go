package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/mcpserver"
)

// The Coverage section lists what the token could not see. The graph keeps
// one entry per (scope, fact); on an enterprise where the token is not an
// owner of some orgs that is thousands of entries with the same reason and
// fix. The report groups them: one row per (org, reason, access that fixes
// it), then the entries that group with nothing, capped. This is
// presentation only: the graph, gop report --format json and MCP
// check_answerable keep every entry.

// maxCovSingles caps the coverage rows that group with nothing.
const maxCovSingles = 20

// maxCovExamples is how many example scopes a grouped row names.
const maxCovExamples = 3

// covRow is one row of the Coverage table: a group of entries that share an
// org, a reason and an access that fixes them, or one entry that shares them
// with nothing (Single).
type covRow struct {
	// Where is the org of a grouped row, the scope of a single one.
	Where string
	Org   string
	// Facts says what is not visible: "repositories, ip_allow_list on the
	// org; collaborators on 500 repos (e.g. acme-x/a, acme-x/b, +498 more)".
	Facts    string
	N        int // coverage entries in the row
	Reason   string
	NeedsFix string
	Single   bool
}

// covView is the Coverage section: its summary line, its rows and the note
// for the single entries left out.
type covView struct {
	Line     string
	Rows     []covRow
	More     int // single entries left out by maxCovSingles
	MoreLine string
	Total    int // every coverage entry; the rows plus More account for all
}

// fixBase is a fix without its parenthetical note: "org owner on acme-legacy
// (SAML enforced: ...)" and "org owner on acme-legacy" close the same gap.
func fixBase(fix string) string {
	if i := strings.Index(fix, " ("); i > 0 {
		return fix[:i]
	}
	return fix
}

// reasonClass is a reason without its detail: "token is not an org owner:
// only repositories visible to the token are listed" and "token is not an
// org owner" are one class.
func reasonClass(reason string) string {
	if i := strings.Index(reason, ": "); i > 0 {
		return reason[:i]
	}
	return reason
}

// scopeKind is the kind prefix of a coverage scope: org, repo, workflow, ...
func scopeKind(scope string) string {
	if i := strings.IndexByte(scope, ':'); i > 0 {
		return scope[:i]
	}
	return ""
}

// covOrg is the org a coverage entry belongs to; a scope outside any org
// stands for itself, so it only groups with entries on the same scope.
func covOrg(scope string) string {
	if o := orgName(graph.OrgOf(scope)); o != "" {
		return o
	}
	return scope
}

// coverageView groups cov for the Coverage section.
func coverageView(cov []graph.Coverage) covView { return groupCoverage(cov, maxCovSingles) }

// groupCoverage groups cov and keeps at most maxSingles single rows
// (negative: all).
func groupCoverage(cov []graph.Coverage, maxSingles int) covView {
	v := covView{Total: len(cov)}
	if len(cov) == 0 {
		return v
	}
	type key struct{ org, reason, fix string }
	type acc struct {
		entries []graph.Coverage
		reasons map[string]int // full reasons and fixes, for the row's
		fixes   map[string]int // text: the most common, then the longest
	}
	by := map[key]*acc{}
	var order []key
	for _, c := range cov {
		k := key{covOrg(c.Scope), reasonClass(c.Reason), fixBase(c.NeedsFix)}
		a := by[k]
		if a == nil {
			a = &acc{reasons: map[string]int{}, fixes: map[string]int{}}
			by[k] = a
			order = append(order, k)
		}
		a.entries = append(a.entries, c)
		a.reasons[c.Reason]++
		a.fixes[c.NeedsFix]++
	}
	var grouped, singles []covRow
	for _, k := range order {
		a := by[k]
		if len(a.entries) == 1 {
			c := a.entries[0]
			singles = append(singles, covRow{Where: c.Scope, Org: orgName(graph.OrgOf(c.Scope)), Facts: c.Fact, N: 1,
				Reason: c.Reason, NeedsFix: c.NeedsFix, Single: true})
			continue
		}
		reason := k.reason
		if len(a.reasons) == 1 {
			reason = a.entries[0].Reason
		}
		grouped = append(grouped, covRow{Where: k.org, Org: orgName(graph.OrgOf(a.entries[0].Scope)), Facts: covFacts(a.entries),
			N: len(a.entries), Reason: reason, NeedsFix: mostCommon(a.fixes)})
	}
	sort.SliceStable(grouped, func(i, j int) bool {
		if grouped[i].N != grouped[j].N {
			return grouped[i].N > grouped[j].N
		}
		return grouped[i].Where < grouped[j].Where
	})
	if maxSingles >= 0 && len(singles) > maxSingles {
		v.More = len(singles) - maxSingles
		singles = singles[:maxSingles]
	}
	v.Rows = append(grouped, singles...)
	if v.More > 0 {
		v.MoreLine = fmt.Sprintf("%s more %s not listed here (the count above includes them): gop report --format json and the MCP tool check_answerable list every entry.",
			mcpserver.Num(v.More), pluralWord(v.More, "single entry is", "single entries are"))
	}
	v.Line = coverageLine(cov)
	return v
}

// mostCommon is the key with the highest count; ties go to the longest,
// then the first in order.
func mostCommon(m map[string]int) string {
	best, bn := "", 0
	for k, n := range m {
		if n > bn || (n == bn && (len(k) > len(best) || (len(k) == len(best) && k < best))) {
			best, bn = k, n
		}
	}
	return best
}

// pluralWord is one or many by n, without the number.
func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// covFacts says what a grouped row cannot see: its facts by scope kind, most
// common first, with the scope count and a few example scopes.
func covFacts(entries []graph.Coverage) string {
	type kindAcc struct {
		facts  map[string]int
		scopes map[string]bool
		order  []string // scopes in first-seen order, for the examples
	}
	kinds := map[string]*kindAcc{}
	var korder []string
	for _, c := range entries {
		k := scopeKind(c.Scope)
		a := kinds[k]
		if a == nil {
			a = &kindAcc{facts: map[string]int{}, scopes: map[string]bool{}}
			kinds[k] = a
			korder = append(korder, k)
		}
		a.facts[c.Fact]++
		if !a.scopes[c.Scope] {
			a.scopes[c.Scope] = true
			a.order = append(a.order, c.Scope)
		}
	}
	// The org itself first, then repos, workflows and other scopes.
	rank := func(k string) int {
		switch k {
		case "org":
			return 0
		case "repo":
			return 1
		case "workflow":
			return 2
		}
		return 3
	}
	sort.SliceStable(korder, func(i, j int) bool { return rank(korder[i]) < rank(korder[j]) })
	parts := make([]string, 0, len(korder))
	for _, k := range korder {
		a := kinds[k]
		facts := make([]string, 0, len(a.facts))
		for f := range a.facts {
			facts = append(facts, f)
		}
		sort.Slice(facts, func(i, j int) bool {
			if a.facts[facts[i]] != a.facts[facts[j]] {
				return a.facts[facts[i]] > a.facts[facts[j]]
			}
			return facts[i] < facts[j]
		})
		n := len(a.order)
		var on string
		switch {
		case k == "org" && n == 1:
			on = "the org"
		case k == "org":
			on = numPlural(n, "org", "orgs")
		case k == "repo":
			on = numPlural(n, "repo", "repos")
		case k == "workflow":
			on = numPlural(n, "workflow", "workflows")
		default:
			on = numPlural(n, "scope", "scopes")
		}
		s := strings.Join(facts, ", ") + " on " + on
		if k != "org" {
			ex := make([]string, 0, maxCovExamples+1)
			for _, sc := range a.order[:min(n, maxCovExamples)] {
				if i := strings.IndexByte(sc, ':'); i > 0 {
					sc = sc[i+1:]
				}
				ex = append(ex, sc)
			}
			if n > maxCovExamples {
				ex = append(ex, "+"+mcpserver.Num(n-maxCovExamples)+" more")
			}
			s += " (e.g. " + strings.Join(ex, ", ") + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "; ")
}

// coverageLine is the summary above the Coverage table: how many facts are
// not visible on how many orgs, and the most common reason.
func coverageLine(cov []graph.Coverage) string {
	orgs := map[string]bool{}
	byReason := map[string]int{}
	reasonOrgs := map[string]map[string]bool{}
	var outside int
	for _, c := range cov {
		o := orgName(graph.OrgOf(c.Scope))
		if o == "" {
			outside++
		} else {
			orgs[o] = true
		}
		r := reasonClass(c.Reason)
		byReason[r]++
		if reasonOrgs[r] == nil {
			reasonOrgs[r] = map[string]bool{}
		}
		if o != "" {
			reasonOrgs[r][o] = true
		}
	}
	where := numPlural(len(orgs), "org", "orgs")
	if outside > 0 {
		where += fmt.Sprintf(" and %s outside any org", numPlural(outside, "scope", "scopes"))
	}
	line := fmt.Sprintf("%s not visible to the token on %s", numPlural(len(cov), "fact", "facts"), where)
	// The most common reason class, named only when it leads alone.
	top, topN, second := "", 0, 0
	for r, n := range byReason {
		switch {
		case n > topN:
			top, topN, second = r, n, topN
		case n > second:
			second = n
		}
	}
	switch {
	case len(byReason) == 1:
		line += ": " + top
	case topN > 1 && topN > second:
		line += "; " + mcpserver.Num(topN) + " of them"
		if j := len(reasonOrgs[top]); j > 0 {
			line += " on " + numPlural(j, "org", "orgs")
		}
		line += ": " + top
	}
	return line + "."
}

// numPlural is plural with a thousands separator.
func numPlural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return mcpserver.Num(n) + " " + many
}
