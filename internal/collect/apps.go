package collect

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/peleduri/gop/internal/graph"
)

// appInstallFix is the access GET /orgs/{org}/installations needs (GitHub
// REST docs: the user must be an org owner; classic tokens need the scope
// the docs name, fine-grained tokens and Apps Organization "Administration"
// read).
const appInstallFix = "an org owner's token (classic: the scope GitHub documents for GET /orgs/{org}/installations; fine-grained or GitHub App: Organization permission Administration: read)"

// srcAppInstallations is the source of App push edges.
const srcAppInstallations = "rest:GET /orgs/{org}/installations"

// appSelectedFix is the fix for an App installed on selected repositories:
// GitHub lists them only to the App itself (GET /installation/repositories
// takes the App's installation token, GET /user/installations/{id}/repositories
// a GitHub App user access token), never to an org owner's token.
const appSelectedFix = "none with an org token: GitHub lists an installation's selected repositories only to the App's own tokens; " +
	"an org owner can read the list in the org settings (GitHub Apps, Configure) and narrow it or drop contents: write"

// srcAppInstallRepos is the source of App edges to the selected
// repositories of an installation, read with a token that can list them.
const srcAppInstallRepos = "rest:GET /user/installations/{installation_id}/repositories"

// appOwnerFix is the access that makes an App's owner readable.
const appOwnerFix = "none for a private App owned by another account: GET /apps/{app_slug} answers only for public Apps and Apps the token's owner can see; " +
	"an org owner can read the owner in the org settings (GitHub Apps)"

// appGrant is one installation in an org with contents access.
type appGrant struct {
	id        int64  // installation ID
	identity  string // identity:<slug>[bot]
	slug      string
	selection string // all | selected
	contents  string // read | write
	workflows bool   // workflows: write
	// repos are the repository node IDs of a selected installation, read
	// with a token that can list them; listed is false when the list was not
	// readable (App mode, or the call was refused), reason says why.
	repos  []string
	listed bool
	reason string
}

// apiInstallation is the part of an org installation gop keeps.
type apiInstallation struct {
	ID                  int64             `json:"id"`
	AppID               int64             `json:"app_id"`
	AppSlug             string            `json:"app_slug"`
	RepositorySelection string            `json:"repository_selection"`
	Permissions         map[string]string `json:"permissions"`
	SuspendedAt         *string           `json:"suspended_at"`
}

// appOwner is an App's owner (GET /apps/{slug}); ok is false when it could
// not be read.
type appOwner struct {
	login, typ string
	ok         bool
}

// collectInstallations reads the GitHub Apps installed in an org and records
// each as an identity node. It never reads the selected repository list
// (that needs the App's own credentials).
func (k *collector) collectInstallations(ctx context.Context, o *orgState) error {
	if !o.ownerVisible {
		// The endpoint answers org owners only: the same fix as the other
		// owner-only facts (gop doctor predicts it).
		setAttr(o.node, graph.AttrAppInstallations, "unknown", graph.NotVisible)
		k.cover(o.node.ID, graph.FactAppInstallations, "token is not an org owner", k.ownerFix(o))
		return nil
	}
	var all []apiInstallation
	err := k.cl(o.login).GetPages(ctx, "/orgs/"+url.PathEscape(o.login)+"/installations?per_page=100", func(page []byte) error {
		var p struct {
			Installations []apiInstallation `json:"installations"`
		}
		if err := json.Unmarshal(page, &p); err != nil {
			return fmt.Errorf("decoding installations: %w", err)
		}
		all = append(all, p.Installations...)
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		setAttr(o.node, graph.AttrAppInstallations, "unknown", graph.NotVisible)
		k.cover(o.node.ID, graph.FactAppInstallations, "could not list installed GitHub Apps: "+err.Error(), appInstallFix)
		return nil
	}
	setAttr(o.node, graph.AttrAppInstallations, strconv.Itoa(len(all)), graph.Live)
	for _, in := range all {
		if in.AppSlug == "" || in.AppID == 0 {
			continue
		}
		n := k.identity(in.AppSlug + "[bot]")
		if err := k.appOwnerAttrs(ctx, o, n, in.AppSlug); err != nil {
			return err
		}
		setAttr(n, graph.AttrAppID, strconv.FormatInt(in.AppID, 10), graph.Live)
		setAttr(n, graph.AttrAppSlug, in.AppSlug, graph.Live)
		setAttr(n, graph.AttrAppOrgs, addToList(n.Attrs[graph.AttrAppOrgs], o.login), graph.Live)
		write := splitList(n.Attrs[graph.AttrAppWrite])
		for p, lvl := range in.Permissions {
			if lvl == "write" || lvl == "admin" {
				write = append(write, p)
			}
		}
		setAttr(n, graph.AttrAppWrite, joinSet(write), graph.Live)
		repos := in.RepositorySelection
		if n.Attrs[graph.AttrAppRepos] == "all" || repos != "all" && repos != "selected" {
			repos = n.Attrs[graph.AttrAppRepos]
		}
		if repos != "" {
			setAttr(n, graph.AttrAppRepos, repos, graph.Live)
		}
		if graph.AppNamesAI(in.AppSlug) {
			setAttr(n, graph.AttrAppAI, "name", graph.Live)
		}
		if in.SuspendedAt != nil && *in.SuspendedAt != "" {
			// A suspended installation has no access until it is unsuspended.
			setAttr(n, graph.AttrAppSuspended, addToList(n.Attrs[graph.AttrAppSuspended], o.login), graph.Live)
			continue
		}
		contents := in.Permissions["contents"]
		if contents != "read" && !writes(contents) {
			continue
		}
		a := appGrant{id: in.ID, identity: n.ID, slug: in.AppSlug, selection: in.RepositorySelection, contents: "read",
			workflows: writes(in.Permissions["workflows"])}
		if writes(contents) {
			a.contents = "write"
		}
		o.appRead = append(o.appRead, a)
	}
	return nil
}

// appOwnerAttrs sets an App identity's owner attrs from GET /apps/{slug},
// read once per App. An owner gop cannot read is unknown (not_visible),
// never a guess.
func (k *collector) appOwnerAttrs(ctx context.Context, o *orgState, n *graph.Node, slug string) error {
	key := strings.ToLower(slug)
	if k.appOwners == nil {
		k.appOwners = map[string]appOwner{}
	}
	ow, done := k.appOwners[key]
	if !done {
		var app struct {
			Owner *struct {
				Login string `json:"login"`
				Type  string `json:"type"`
			} `json:"owner"`
		}
		err := k.cl(o.login).GetJSON(ctx, "/apps/"+url.PathEscape(slug), &app)
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && app.Owner != nil && app.Owner.Login != "" && app.Owner.Type != "" {
			ow = appOwner{login: app.Owner.Login, typ: app.Owner.Type, ok: true}
		} else if err != nil {
			k.logf("collect: app %s: owner not readable: %v", slug, err)
		}
		k.appOwners[key] = ow
	}
	if !ow.ok {
		k.cover(n.ID, graph.FactAppOwner, "could not read the App's owner (GET /apps/{app_slug}), so gop cannot tell in-house, vendor or personally owned", appOwnerFix)
		setAttr(n, graph.AttrAppOwner, "unknown", graph.NotVisible)
		setAttr(n, graph.AttrAppOwnerType, "unknown", graph.NotVisible)
		setAttr(n, graph.AttrAppOwnerClass, graph.AppOwnerUnknown, graph.NotVisible)
		return nil
	}
	setAttr(n, graph.AttrAppOwner, ow.login, graph.Live)
	setAttr(n, graph.AttrAppOwnerType, ow.typ, graph.Live)
	setAttr(n, graph.AttrAppOwnerClass, graph.ClassifyAppOwner(ow.login, ow.typ, k.inHouse), graph.Live)
	return nil
}

// inHouse reports whether login is the enterprise or one of its orgs.
func (k *collector) inHouse(login string) bool {
	l := strings.ToLower(login)
	if strings.EqualFold(login, k.enterprise) || k.byLower[l] != nil {
		return true
	}
	_, ok := k.entOrgs[l]
	return ok
}

// collectInstallationRepos reads the selected repositories of the org's
// installations with contents access. Run after collectRepos: listed
// repositories are matched to the org's collected ones.
func (k *collector) collectInstallationRepos(ctx context.Context, o *orgState) error {
	for i := range o.appRead {
		if o.appRead[i].selection == "all" {
			continue
		}
		if err := k.listInstallationRepos(ctx, o, &o.appRead[i]); err != nil {
			return err
		}
	}
	return nil
}

// listInstallationRepos reads the selected repositories of an installation
// (GET /user/installations/{id}/repositories). GitHub answers it only to a
// GitHub App user access token, so in App mode it is not called and with a
// classic or fine-grained token a refusal is expected: a.listed stays false
// and a.reason says why, so the repositories stay not_visible.
func (k *collector) listInstallationRepos(ctx context.Context, o *orgState, a *appGrant) error {
	id := a.id
	if k.app != nil || id == 0 {
		a.reason = "installed on selected repositories; GitHub lists them only to the App's own tokens, not to gop's App"
		return nil
	}
	byName := map[string]string{}
	for _, r := range o.repos {
		byName[strings.ToLower(strings.TrimPrefix(r.ID, "repo:"))] = r.ID
	}
	var repos []string
	err := k.cl(o.login).GetPages(ctx, "/user/installations/"+strconv.FormatInt(id, 10)+"/repositories?per_page=100", func(page []byte) error {
		var p struct {
			Repositories []struct {
				FullName string `json:"full_name"`
			} `json:"repositories"`
		}
		if err := json.Unmarshal(page, &p); err != nil {
			return fmt.Errorf("decoding installation repositories: %w", err)
		}
		for _, r := range p.Repositories {
			if rid, ok := byName[strings.ToLower(r.FullName)]; ok {
				repos = append(repos, rid)
			}
		}
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		a.reason = "installed on selected repositories; the list is not visible to this token"
		return nil
	}
	sort.Strings(repos)
	a.repos, a.listed = repos, true
	return nil
}

// writes reports whether a permission level allows writing.
func writes(lvl string) bool { return lvl == "write" || lvl == "admin" }

// appPushEdges turns the org's App installations with contents: write into
// CAN_PUSH edges from the App identity to the org's collected repositories.
// An installation on all repositories gives inferred edges (rule
// app_install: the installation's scope applied to the org's repository
// list). An installation on selected repositories gives not_visible edges
// (possible reach only) and a coverage entry: an org token cannot read which
// repositories were selected, so gop does not guess. Run after the other
// push grants: k.edge keeps the first edge per (from, kind, to).
func (k *collector) appPushEdges(o *orgState) {
	var selected []string
	for _, a := range o.appRead {
		if a.contents != "write" {
			continue
		}
		if a.selection != "all" && a.listed {
			for _, r := range a.repos {
				attrs := map[string]string{graph.AttrVia: graph.ViaAppInstall, attrPermission: "write", graph.AttrAppRepos: "selected"}
				if a.workflows {
					attrs[graph.AttrAppWorkflows] = "write"
				}
				k.edge(a.identity, r, graph.CanPush, graph.Live, srcAppInstallRepos, attrs)
			}
			continue
		}
		ev, attrs := graph.Inferred, map[string]string{
			graph.AttrVia: graph.ViaAppInstall, graph.AttrRule: graph.RuleAppInstall, attrPermission: "write", graph.AttrAppRepos: "all",
		}
		if a.selection != "all" {
			ev, attrs = graph.NotVisible, map[string]string{
				graph.AttrVia: graph.ViaAppInstall, attrPermission: "write", graph.AttrAppRepos: "selected",
				graph.AttrReason: "installed on selected repositories; the list is not visible to an org token",
			}
			selected = append(selected, a.slug)
		}
		if a.workflows {
			attrs[graph.AttrAppWorkflows] = "write"
		}
		for _, r := range o.repos {
			e := make(map[string]string, len(attrs))
			for key, v := range attrs {
				e[key] = v
			}
			k.edge(a.identity, r.ID, graph.CanPush, ev, srcAppInstallations, e)
		}
	}
	if len(selected) > 0 {
		sort.Strings(selected)
		k.cover(o.node.ID, graph.FactAppPush, "GitHub Apps with contents: write on selected repositories, which an org token cannot list: "+
			strings.Join(selected, ", ")+" (each counts as possible push to every repository of the org)", appSelectedFix)
	}
}

// appReadEdges turns the org's App installations with contents read or
// write into CAN_READ edges. An installation on all repositories gives one
// live edge to the org (every repository of it, including ones created
// later). An installation on selected repositories gives a live edge to each
// listed repository when the list was readable, else one not_visible edge to
// the org (possible read of any of its repositories) and a coverage entry.
func (k *collector) appReadEdges(o *orgState) {
	var hidden []string
	for _, a := range o.appRead {
		attrs := map[string]string{graph.AttrVia: graph.ViaAppInstall, attrPermission: a.contents, graph.AttrAppRepos: "all"}
		switch {
		case a.selection == "all":
			k.edge(a.identity, o.node.ID, graph.CanRead, graph.Live, srcAppInstallations, attrs)
		case a.listed:
			for _, r := range a.repos {
				k.edge(a.identity, r, graph.CanRead, graph.Live, srcAppInstallRepos,
					map[string]string{graph.AttrVia: graph.ViaAppInstall, attrPermission: a.contents, graph.AttrAppRepos: "selected"})
			}
		default:
			attrs[graph.AttrAppRepos] = "selected"
			attrs[graph.AttrReason] = a.reason
			k.edge(a.identity, o.node.ID, graph.CanRead, graph.NotVisible, srcAppInstallations, attrs)
			hidden = append(hidden, a.slug)
		}
	}
	if len(hidden) > 0 {
		sort.Strings(hidden)
		k.cover(o.node.ID, graph.FactAppRead, "GitHub Apps with contents access on selected repositories whose list is not visible: "+
			strings.Join(hidden, ", ")+" (each counts as possible read of every repository of the org)", appSelectedFix)
	}
}

// addToList adds v to a sorted comma list.
func addToList(list, v string) string { return joinSet(append(splitList(list), v)) }

// joinSet is the sorted, de-duplicated comma list of vs, or "none".
func joinSet(vs []string) string {
	set := map[string]bool{}
	for _, v := range vs {
		if v != "" && v != "none" {
			set[v] = true
		}
	}
	if len(set) == 0 {
		return "none"
	}
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}
