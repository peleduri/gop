package report

import (
	"fmt"
	"strings"

	"github.com/peleduri/gop/internal/graph"
)

// appReachRow is one org of the "App reach" section, shared by the Markdown
// and HTML reports. Every field is plain text; each writer escapes it.
type appReachRow struct {
	Org string // "acme-app"
	// Visible is false when the org's installed Apps could not be listed:
	// the counts are unknown, never zero.
	Visible bool
	// ReadAll and WriteAll are "3 (1 in-house, 2 vendor)" or "0".
	ReadAll, WriteAll string
	// Personal is set when a personally owned App can read all code.
	Personal bool
	// Apps lists the Apps that can read all code, those not built in-house
	// first: "alice-helper (personally owned, write)".
	Apps string
	// Selected is "2 (1 list not visible)" or "0"; Suspended a count.
	Selected  string
	Suspended int
}

// appReachRows builds the section's rows, one per org whose installed Apps
// gop tried to list.
func appReachRows(ix *graph.Index) []appReachRow {
	var out []appReachRow
	for _, r := range ix.AppReach() {
		row := appReachRow{Org: strings.TrimPrefix(r.Org, "org:"), Visible: r.Visible}
		if !r.Visible {
			out = append(out, row)
			continue
		}
		row.ReadAll, row.WriteAll = classCount(r.ReadAll), classCount(r.WriteAll)
		row.Personal = r.ReadAll.Personal > 0
		var apps []string
		for _, a := range r.AllApps {
			apps = append(apps, fmt.Sprintf("%s (%s, %s)", a.Slug, ownerLabel(a.OwnerClass), a.Permission))
		}
		row.Apps = strings.Join(apps, ", ")
		row.Selected = fmt.Sprint(r.Selected)
		if r.SelectedNotVisible > 0 {
			row.Selected += fmt.Sprintf(" (%d list not visible)", r.SelectedNotVisible)
		}
		row.Suspended = r.Suspended
		out = append(out, row)
	}
	return out
}

// classCount is "3 (1 in-house, 2 vendor)", or "0".
func classCount(c graph.AppClassCounts) string {
	if c.Total() == 0 {
		return "0"
	}
	return fmt.Sprintf("%d (%s)", c.Total(), c.Split())
}

// ownerLabel is the reader-facing name of an App owner class.
func ownerLabel(class string) string {
	switch class {
	case graph.AppOwnerInHouse:
		return "in-house"
	case graph.AppOwnerVendor:
		return "vendor"
	case graph.AppOwnerPersonal:
		return "personally owned"
	}
	return "owner unknown"
}

// appReachLine is the section's lede.
func appReachLine(rows []appReachRow) string {
	var read, personal, hidden int
	for _, r := range rows {
		switch {
		case !r.Visible:
			hidden++
		case r.ReadAll != "0":
			read++
			if r.Personal {
				personal++
			}
		}
	}
	s := fmt.Sprintf("GitHub Apps installed on all repositories with contents access can read every repository of %s, including repositories moved in later.",
		plural(read, "org", "orgs"))
	if personal > 0 {
		s += fmt.Sprintf(" In %s a personally owned App can: whoever holds its private key reads the code.", plural(personal, "org", "orgs"))
	}
	if hidden > 0 {
		s += fmt.Sprintf(" %s could not be listed (unknown, not none).", plural(hidden, "org's installed Apps", "orgs' installed Apps"))
	}
	return s + " Context, not part of the score."
}

// writeMDAppReach writes the App reach section of the Markdown report.
func writeMDAppReach(p func(string, ...any), d data) {
	if len(d.AppReach) == 0 {
		return
	}
	p("## App reach\n\n%s\n\n| Org | Apps that can read all code | Of them can write | Apps on selected repos | Suspended | Apps reading all code |\n|---|---|---|---|---:|---|\n", md(d.AppReachLine))
	for _, r := range d.AppReach {
		if !r.Visible {
			p("| %s | _unknown_ | _unknown_ | _unknown_ | | |\n", md(r.Org))
			continue
		}
		p("| %s | %s | %s | %s | %d | %s |\n", md(r.Org), md(r.ReadAll), md(r.WriteAll), md(r.Selected), r.Suspended, md(r.Apps))
	}
	p("\n`gop who --read --apps --target repo:OWNER/NAME` lists the Apps that can read one repo.\n\n")
}
