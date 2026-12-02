package main

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/peleduri/gop/internal/cartography"
	"github.com/peleduri/gop/internal/graph"
	"github.com/peleduri/gop/internal/oidc"
	"github.com/peleduri/gop/internal/ownermap"
	"github.com/peleduri/gop/internal/poutine"
)

// trustFlag collects --oidc-trust values: repeatable, each a file, a
// directory or a comma list of them.
type trustFlag []string

func (t *trustFlag) String() string { return strings.Join(*t, ",") }

func (t *trustFlag) Set(v string) error {
	*t = append(*t, splitList(v)...)
	return nil
}

const trustUsage = "cloud OIDC trust file or directory of *.json files (AWS role or trust policy, GCP workload identity provider " +
	"or service account IAM policy, Azure federated credentials); repeatable or comma-separated. Read locally, never from the cloud"

const cartographyUsage = "JSON or cypher-shell export of docs/cartography/oidc-trusts.cypher run against a Cartography Neo4j database: " +
	"AWS role trusts of GitHub Actions and the roles CloudTrail saw each repo assume. Read locally; gop never connects to Neo4j"

const ownersUsage = "owner mapping file: CSV lines of repo glob, team (for example acme-app/payments-*,payments) or YAML " +
	"(.yaml/.yml: a list of {repo, team}); the first matching line names the repo's owning team (owner_team, source supplied). Read locally"

// ownerPropRe is a valid repository custom property name.
var ownerPropRe = regexp.MustCompile(`^[A-Za-z0-9_.$#-]{1,75}$`)

const ownerOrderUsage = "comma list of owner sources to try, first match wins: supplied (--owners), custom_property " +
	"(collect --owner-property) and codeowners (default supplied,custom_property,codeowners)"

const poutineUsage = "poutine JSON report (poutine analyze_org|analyze_repo --format json): marks the workflows its findings name with " +
	"poutine_rules and poutine_severity, and ranks reach into injectable workflows first. Read locally; gop never runs poutine"

// cmdEnrich adds CAN_ASSUME paths into cloud roles from supplied trust files
// and a Cartography export, and poutine findings to workflows. It is
// offline: no token, no network.
func (a *app) cmdEnrich(args []string) error {
	fs := a.flags("enrich")
	gp := graphFlag(fs)
	out := fs.String("out", "", `path to write the enriched graph.json ("-" for stdout)`)
	indent := indentFlag(fs)
	var trusts trustFlag
	fs.Var(&trusts, "oidc-trust", trustUsage)
	carto := fs.String("cartography", "", cartographyUsage)
	pout := fs.String("poutine", "", poutineUsage)
	owners := fs.String("owners", "", ownersUsage)
	ownerOrder := fs.String("owner-order", "", ownerOrderUsage)
	adv := addAdvisoryFlags(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if err := required("enrich", "graph", *gp, "out", *out); err != nil {
		return err
	}
	if err := adv.check("enrich"); err != nil {
		return err
	}
	order, err := graph.ParseOwnerOrder(*ownerOrder)
	if err != nil {
		return usagef("enrich: --owner-order: %v", err)
	}
	if len(trusts) == 0 && *carto == "" && *pout == "" && *owners == "" && *ownerOrder == "" && !adv.set() {
		return usagef("enrich: --oidc-trust, --cartography, --poutine or --owners (or --advisories, --advisories-live) is required")
	}
	var om *ownermap.Map
	if *owners != "" {
		if om, err = ownermap.ReadFile(*owners); err != nil {
			return usagef("enrich: --owners: %v", err)
		}
	}
	g, err := a.loadGraph("enrich", *gp, false)
	if err != nil {
		return err
	}
	if len(trusts) > 0 || *carto != "" {
		if err := a.enrich(g, trusts, *carto); err != nil {
			return err
		}
	}
	if *pout != "" {
		if err := a.enrichPoutine(g, *pout); err != nil {
			return err
		}
	}
	if adv.set() {
		a.applyAdvisories(context.Background(), "enrich", g, adv)
	}
	switch {
	case om != nil:
		a.enrichOwners(g, om, order)
	case *ownerOrder != "":
		st := graph.ResolveOwners(g, order)
		fmt.Fprintf(a.stderr, "gop enrich: owners re-resolved in order %s: %s\n", strings.Join(order, ","), ownerCounts(st))
	}
	return a.writeFile(*out, func(w io.Writer) error { return graph.Write(w, g, *indent) })
}

// enrich parses the trust files and the Cartography export (either may be
// empty) and adds their CAN_ASSUME edges to g in one oidc.Enrich call.
func (a *app) enrich(g *graph.Graph, paths []string, cartographyPath string) error {
	var files []string
	res := &oidc.Result{}
	if len(paths) > 0 {
		var err error
		if files, err = oidc.TrustFiles(paths...); err != nil {
			return fmt.Errorf("--oidc-trust: %w", err)
		}
		if res, err = oidc.Parse(oidc.Options{}, paths...); err != nil {
			return fmt.Errorf("--oidc-trust: %w", err)
		}
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(a.stderr, "gop enrich: warning: %s\n", w)
	}
	trusts := res.Trusts
	var cr *cartography.Result
	if cartographyPath != "" {
		var err error
		if cr, err = cartography.ReadFile(cartographyPath); err != nil {
			return fmt.Errorf("--cartography: %w", err)
		}
		for _, w := range cr.Warnings {
			fmt.Fprintf(a.stderr, "gop enrich: warning: %s\n", w)
		}
		trusts = append(append([]oidc.Trust(nil), trusts...), cr.Trusts...)
		files = append(files, cr.File)
	}
	st := oidc.Enrich(g, trusts, files, res.Warnings)
	fmt.Fprintf(a.stderr, "gop enrich: %d trusts from %d files: %d confirmed and %d possible paths into %d cloud targets; %d oidc nodes match no supplied trust (cloud hops come from supplied files, not from the cloud)\n",
		len(trusts), len(files), st.Confirmed, st.Possible, st.Targets, st.Unmatched)
	if cr != nil {
		warns, ast := cartography.Annotate(g, cr)
		for _, w := range warns {
			fmt.Fprintf(a.stderr, "gop enrich: warning: %s\n", w)
		}
		fmt.Fprintf(a.stderr, "gop enrich: cartography %s: %d trusts from %d trust rows, %d observed-use rows; %d CAN_ASSUME edges marked observed_use, %d observations match no trust (not added)\n",
			cr.File, len(cr.Trusts), cr.TrustRows, len(cr.Observations), ast.Observed, ast.Orphans)
	}
	return nil
}

// enrichPoutine reads a poutine JSON report and annotates the workflows its
// findings name. Unmatched findings become coverage entries and warnings.
func (a *app) enrichPoutine(g *graph.Graph, path string) error {
	r, err := poutine.ReadFile(path)
	if err != nil {
		return fmt.Errorf("--poutine: %w", err)
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(a.stderr, "gop enrich: warning: %s\n", w)
	}
	st := poutine.Annotate(g, r)
	for _, u := range st.Unmatched {
		job := ""
		if u.Finding.Job != "" {
			job = ", job " + u.Finding.Job
		}
		fmt.Fprintf(a.stderr, "gop enrich: warning: %s: finding %d (rule %s%s) matches no workflow: %s\n", r.File, u.Finding.Index, u.Finding.RuleID, job, u.Reason)
	}
	fmt.Fprintf(a.stderr, "gop enrich: poutine %s: %d findings: %d matched %d workflows (%d with an injection finding), %d unmatched (listed in coverage); findings are cited from poutine, evidence is unchanged\n",
		r.File, st.Findings, st.Matched, st.Workflows, st.Injectable, len(st.Unmatched))
	return nil
}

// enrichOwners applies a supplied owner mapping and prints what it did.
func (a *app) enrichOwners(g *graph.Graph, m *ownermap.Map, order []string) {
	st := ownermap.Apply(g, m, order)
	for _, r := range st.Unused {
		fmt.Fprintf(a.stderr, "gop enrich: warning: %s line %d: %s matches no repo\n", m.File, r.Line, r.Glob)
	}
	none := st.Repos
	for _, n := range st.Owners {
		none -= n
	}
	fmt.Fprintf(a.stderr, "gop enrich: owners %s: %d rules matched %d of %d repos; owners by source: %s; %d repos have no owner (never guessed)\n",
		m.File, len(m.Rules), st.Matched, st.Repos, ownerCounts(st.Owners), none)
}

// ownerCounts renders repos per owner source in graph.DefaultOwnerOrder.
func ownerCounts(c map[string]int) string {
	parts := make([]string, 0, len(graph.DefaultOwnerOrder))
	for _, s := range graph.DefaultOwnerOrder {
		parts = append(parts, fmt.Sprintf("%s %d", s, c[s]))
	}
	return strings.Join(parts, ", ")
}
