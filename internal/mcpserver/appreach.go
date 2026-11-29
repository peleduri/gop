package mcpserver

import (
	"fmt"
	"io"
	"strings"

	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/sanitize"
)

const whoCanReadDescription = "List who can read a repo's code: anyone (a public repo), every enterprise member (an internal repo), " +
	"org members through the default repository permission, people and teams with push access or more, and GitHub Apps whose " +
	"installation grants contents read or write, each App with its owner class (in_house, vendor, personal or unknown) and " +
	"whether it covers all repositories or selected ones. Pass kind app for \"which apps can read this repo\". " +
	"Read-only grants to people and teams are not collected."

// WhoCanReadInput is the who_can_read tool input.
type WhoCanReadInput struct {
	Repo string `json:"repo" jsonschema:"repo node ID, e.g. repo:acme-app/web"`
	Kind string `json:"kind,omitempty" jsonschema:"only readers of this kind: app, person, team, members, enterprise or anyone; empty for all"`
}

// WhoCanReadOutput answers who can read a repo's code.
type WhoCanReadOutput struct {
	Summary    string         `json:"summary"`
	Repo       string         `json:"repo"`
	Visibility string         `json:"visibility,omitempty"`
	Readers    []graph.Reader `json:"readers" jsonschema:"one entry per principal with its strongest evidence; not_visible readers are possible only"`
	Confirmed  int            `json:"confirmed"`
	Possible   int            `json:"possible"`
	Note       string         `json:"note"`
}

var readerKinds = map[string]bool{graph.ReaderApp: true, graph.ReaderPerson: true, graph.ReaderTeam: true,
	graph.ReaderMembers: true, graph.ReaderEnterprise: true, graph.ReaderAnyone: true}

// WhoCanRead lists the principals that can read a repo's code.
func (e *Engine) WhoCanRead(in WhoCanReadInput) (res WhoCanReadOutput, _ error) {
	defer e.mark(&res.Summary)
	id, err := e.resolve("repo", in.Repo)
	if err != nil {
		return WhoCanReadOutput{}, err
	}
	if graph.KindFromID(id) != graph.KindRepo {
		return WhoCanReadOutput{}, fmt.Errorf("repo must be a repo node ID (repo:OWNER/NAME), got %s", q(id))
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != "" && !readerKinds[kind] {
		return WhoCanReadOutput{}, fmt.Errorf("kind must be one of app, person, team, members, enterprise or anyone, got %s", q(in.Kind))
	}
	r := e.ix.WhoCanRead(id)
	out := WhoCanReadOutput{Repo: id, Visibility: r.Visibility, Readers: []graph.Reader{}, Note: graph.ReadersNote}
	var classes graph.AppClassCounts
	for _, x := range r.Readers {
		if kind != "" && x.Kind != kind {
			continue
		}
		out.Readers = append(out.Readers, x)
		if graph.Verified(x.Evidence) {
			out.Confirmed++
		} else {
			out.Possible++
		}
		if x.Kind == graph.ReaderApp {
			switch x.OwnerClass {
			case graph.AppOwnerInHouse:
				classes.InHouse++
			case graph.AppOwnerVendor:
				classes.Vendor++
			case graph.AppOwnerPersonal:
				classes.Personal++
			default:
				classes.Unknown++
			}
		}
	}
	one, many := "principal", "principals"
	switch kind {
	case "":
	case graph.ReaderApp:
		one, many = "GitHub App", "GitHub Apps"
	default:
		one, many = kind+" reader", kind+" readers"
	}
	out.Summary = fmt.Sprintf("%s can read the code of %s (%d confirmed, %d possible through a not visible fact)",
		plural(len(out.Readers), one, many), q(id), out.Confirmed, out.Possible)
	if n := classes.Total(); n > 0 {
		if kind == graph.ReaderApp {
			out.Summary += "; " + classes.Split()
		} else {
			out.Summary += fmt.Sprintf("; %s: %s", plural(n, "App", "Apps"), classes.Split())
		}
	}
	out.Summary += "."
	return out, nil
}

// WriteReaders prints a who_can_read answer as text.
func WriteReaders(w io.Writer, o WhoCanReadOutput) {
	c := sanitize.Clean
	fmt.Fprintln(w, sanitize.Line(o.Summary))
	for _, x := range o.Readers {
		status := "confirmed"
		if !graph.Verified(x.Evidence) {
			status = "possible: not visible"
		}
		var details []string
		for _, d := range []struct{ k, v string }{{"via", x.Via}, {"permission", x.Permission}, {"owner", x.OwnerClass}, {"repos", x.AppRepos}} {
			if d.v != "" {
				details = append(details, d.k+" "+c(d.v))
			}
		}
		fmt.Fprintf(w, "  %-10s %s  [%s, %s]  %s\n", x.Kind, c(x.ID), x.Evidence, status, strings.Join(details, ", "))
		if x.Reason != "" {
			fmt.Fprintf(w, "      why: %s\n", c(x.Reason))
		}
	}
	fmt.Fprintf(w, "\nNote: %s\n", o.Note)
}
