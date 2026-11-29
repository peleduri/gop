package graph

import (
	"fmt"
	"sort"
	"strings"
)

// Who owns an installed GitHub App (identity attr app_owner_class).
const (
	// AppOwnerInHouse: owned by one of the enterprise's orgs or the enterprise itself.
	AppOwnerInHouse = "in_house"
	// AppOwnerVendor: owned by an organization outside the enterprise.
	AppOwnerVendor = "vendor"
	// AppOwnerPersonal: owned by a user account. Whoever holds the App's
	// private key acts with every installation's access.
	AppOwnerPersonal = "personal"
	// AppOwnerUnknown: the owner could not be read (GET /apps/{slug} refused
	// or not found, e.g. a private App).
	AppOwnerUnknown = "unknown"
)

// ClassifyAppOwner classifies an App by its owner's login and type
// (Organization, User or Enterprise, as GET /apps/{slug} returns them). ours
// reports whether a login is one of the enterprise's orgs or the enterprise.
func ClassifyAppOwner(login, typ string, ours func(login string) bool) string {
	switch {
	case login == "" || typ == "":
		return AppOwnerUnknown
	case strings.EqualFold(typ, "User"):
		return AppOwnerPersonal
	case ours != nil && ours(login):
		return AppOwnerInHouse
	}
	return AppOwnerVendor
}

// AppOwnerClass is an App identity's owner class, AppOwnerUnknown when it
// was not read.
func AppOwnerClass(n Node) string {
	switch c := n.Attrs[AttrAppOwnerClass]; c {
	case AppOwnerInHouse, AppOwnerVendor, AppOwnerPersonal:
		return c
	}
	return AppOwnerUnknown
}

// AppClassCounts counts Apps by owner class.
type AppClassCounts struct {
	InHouse  int `json:"in_house"`
	Vendor   int `json:"vendor"`
	Personal int `json:"personal"`
	Unknown  int `json:"unknown"`
}

func (c *AppClassCounts) add(class string) {
	switch class {
	case AppOwnerInHouse:
		c.InHouse++
	case AppOwnerVendor:
		c.Vendor++
	case AppOwnerPersonal:
		c.Personal++
	default:
		c.Unknown++
	}
}

// Total is the number of Apps counted.
func (c AppClassCounts) Total() int { return c.InHouse + c.Vendor + c.Personal + c.Unknown }

// Split is "2 in-house, 1 vendor, 1 personally owned", leaving out zero
// classes; "" when the total is zero.
func (c AppClassCounts) Split() string {
	var parts []string
	for _, p := range []struct {
		n    int
		name string
	}{{c.InHouse, "in-house"}, {c.Vendor, "vendor"}, {c.Personal, "personally owned"}, {c.Unknown, "owner unknown"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.name))
		}
	}
	return strings.Join(parts, ", ")
}

// OrgAppReach is what the GitHub Apps installed in one org can do with its
// code (CAN_READ edges, see types.go).
type OrgAppReach struct {
	Org string `json:"org"` // org node ID
	// Visible is false when the org's installations could not be listed
	// (app_installations unknown): every count is then zero and unknown,
	// never "no Apps".
	Visible bool `json:"visible"`
	// ReadAll counts the Apps installed on all repositories with contents
	// read or write, WriteAll those of them with contents write.
	ReadAll  AppClassCounts `json:"read_all"`
	WriteAll AppClassCounts `json:"write_all"`
	// Selected counts the Apps with contents access on selected
	// repositories; SelectedNotVisible those whose list was not readable.
	Selected           int `json:"selected"`
	SelectedNotVisible int `json:"selected_not_visible"`
	// Suspended counts the suspended installations (no access while suspended).
	Suspended int `json:"suspended"`
	// AllApps lists the Apps that can read all code, by owner class then slug.
	AllApps []AppAccess `json:"all_apps,omitempty"`
}

// AppAccess is one App's contents access in an org.
type AppAccess struct {
	ID         string `json:"id"`
	Slug       string `json:"slug"`
	OwnerClass string `json:"owner_class"`
	Owner      string `json:"owner,omitempty"`
	Permission string `json:"permission"` // read | write
}

// AppReach is the App reach of every org whose installations were collected
// (orgs with app_installations), sorted by org ID. Nil when none was.
func (ix *Index) AppReach() []OrgAppReach {
	byOrg := map[string]*OrgAppReach{}
	var orgs []string
	for _, n := range ix.g.Nodes {
		if n.Kind != KindOrg {
			continue
		}
		v, ok := n.Attrs[AttrAppInstallations]
		if !ok {
			continue
		}
		byOrg[n.ID] = &OrgAppReach{Org: n.ID, Visible: v != "unknown" && n.AttrEvidence[AttrAppInstallations] != NotVisible}
		orgs = append(orgs, n.ID)
	}
	if len(orgs) == 0 {
		return nil
	}
	selected := map[string]map[string]bool{} // org -> app -> seen
	for _, e := range ix.g.Edges {
		if e.Kind != CanRead {
			continue
		}
		org := OrgOf(e.To)
		r := byOrg[org]
		if r == nil {
			continue
		}
		app, _ := ix.Node(e.From)
		if e.Attrs[AttrAppRepos] == "all" && KindFromID(e.To) == KindOrg && Verified(e.Evidence) {
			class := AppOwnerClass(app)
			r.ReadAll.add(class)
			perm := e.Attrs["permission"]
			if perm == "write" {
				r.WriteAll.add(class)
			}
			r.AllApps = append(r.AllApps, AppAccess{ID: e.From, Slug: appSlug(app, e.From), OwnerClass: class,
				Owner: app.Attrs[AttrAppOwner], Permission: perm})
			continue
		}
		if selected[org] == nil {
			selected[org] = map[string]bool{}
		}
		if !selected[org][e.From] {
			selected[org][e.From] = true
			r.Selected++
			if e.Evidence == NotVisible {
				r.SelectedNotVisible++
			}
		}
	}
	for _, n := range ix.g.Nodes {
		if n.Kind != KindIdentity {
			continue
		}
		for _, o := range splitAttr(n.Attrs[AttrAppSuspended]) {
			if r := byOrg["org:"+o]; r != nil {
				r.Suspended++
			}
		}
	}
	rank := map[string]int{AppOwnerPersonal: 0, AppOwnerVendor: 1, AppOwnerUnknown: 2, AppOwnerInHouse: 3}
	sort.Strings(orgs)
	out := make([]OrgAppReach, 0, len(orgs))
	for _, o := range orgs {
		r := byOrg[o]
		sort.Slice(r.AllApps, func(i, j int) bool {
			a, b := r.AllApps[i], r.AllApps[j]
			if rank[a.OwnerClass] != rank[b.OwnerClass] {
				return rank[a.OwnerClass] < rank[b.OwnerClass]
			}
			return a.Slug < b.Slug
		})
		out = append(out, *r)
	}
	return out
}

// appSlug is an App identity's slug: its app_slug attr, else the login
// without "[bot]".
func appSlug(n Node, id string) string {
	if s := n.Attrs[AttrAppSlug]; s != "" {
		return s
	}
	return strings.TrimSuffix(strings.TrimPrefix(id, "identity:"), "[bot]")
}

// Reader kinds (Reader.Kind).
const (
	ReaderPerson     = "person"
	ReaderTeam       = "team"
	ReaderMembers    = "members"    // every member of an org
	ReaderEnterprise = "enterprise" // every member of the enterprise (internal repo)
	ReaderAnyone     = "anyone"     // anyone on the internet (public repo)
	ReaderApp        = "app"
)

// Reader is one principal that can read a repo's code.
type Reader struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // Reader* values
	// Via is how the access is granted: a CAN_PUSH via value (direct, team,
	// org_owner, default_perm, ...), app_install, public or internal.
	Via        string   `json:"via"`
	Permission string   `json:"permission,omitempty"` // read | write | admin | ... when known
	Evidence   Evidence `json:"evidence"`
	// OwnerClass and AppRepos are set for Apps: who owns the App, and
	// whether its installation covers all repositories or selected ones.
	OwnerClass string `json:"owner_class,omitempty"`
	AppRepos   string `json:"app_repos,omitempty"`
	// Reason says why a not_visible reader is only possible.
	Reason string `json:"reason,omitempty"`
}

// RepoReaders answers "who can read this repo's code".
type RepoReaders struct {
	Repo       string   `json:"repo"`
	Visibility string   `json:"visibility,omitempty"`
	Readers    []Reader `json:"readers"`
	// Confirmed and Possible count the readers by evidence.
	Confirmed int `json:"confirmed"`
	Possible  int `json:"possible"`
}

// ReadersNote is the limit every "who can read" answer carries.
const ReadersNote = "People and teams are listed when they can push (direct, team, owner and default-permission grants): " +
	"read-only grants to people and teams are not collected. Apps are listed from their installations' contents permission."

// WhoCanRead lists the principals that can read repo's code: anyone (a
// public repo), every enterprise member (an internal repo), org members
// through the default repository permission, people and teams with push
// access or more (CAN_PUSH edges), and GitHub Apps with contents access
// (CAN_READ edges to the repo or its org). One entry per principal, the
// strongest evidence kept; sorted by kind, then ID.
func (ix *Index) WhoCanRead(repo string) RepoReaders {
	out := RepoReaders{Repo: repo, Readers: []Reader{}}
	n, _ := ix.Node(repo)
	out.Visibility = n.Attrs[AttrVisibility]
	best := map[string]Reader{}
	add := func(r Reader) {
		if old, ok := best[r.ID]; ok && evRank(old.Evidence) >= evRank(r.Evidence) {
			return
		}
		best[r.ID] = r
	}
	visEv := n.Evidence
	if ev, ok := n.AttrEvidence[AttrVisibility]; ok {
		visEv = ev
	}
	switch out.Visibility {
	case "public":
		add(Reader{ID: "external:anyone", Kind: ReaderAnyone, Via: "public", Permission: "read", Evidence: visEv})
	case "internal":
		if g := ix.g.Enterprise; g != "" {
			add(Reader{ID: "enterprise:" + g, Kind: ReaderEnterprise, Via: "internal", Permission: "read", Evidence: visEv})
		}
	}
	org := OrgOf(repo)
	if on, ok := ix.Node(org); ok {
		perm := on.Attrs[AttrDefaultPerm]
		ev := on.Evidence
		if e, ok := on.AttrEvidence[AttrDefaultPerm]; ok {
			ev = e
		}
		members := "members:" + strings.TrimPrefix(org, "org:")
		switch {
		case ev == NotVisible || perm == "unknown":
			add(Reader{ID: members, Kind: ReaderMembers, Via: ViaDefaultPerm, Evidence: NotVisible,
				Reason: "the org's default repository permission is not visible"})
		case perm == "read" || perm == "write" || perm == "admin":
			if ev == Live {
				ev = Inferred
			}
			add(Reader{ID: members, Kind: ReaderMembers, Via: ViaDefaultPerm, Permission: perm, Evidence: ev})
		}
	}
	for _, e := range ix.In(repo) {
		switch e.Kind {
		case CanPush:
			k := readerKind(e.From)
			if k == "" {
				continue // a workflow's own token
			}
			r := Reader{ID: e.From, Kind: k, Via: e.Attrs[AttrVia], Permission: e.Attrs["permission"], Evidence: e.Evidence,
				Reason: e.Attrs[AttrReason]}
			if r.Permission == "" || r.Permission == "unknown" {
				r.Permission = "write"
			}
			if k == ReaderApp {
				r.AppRepos = e.Attrs[AttrAppRepos]
				if a, ok := ix.Node(e.From); ok {
					r.OwnerClass = AppOwnerClass(a)
				}
			}
			add(r)
		case CanRead:
			add(ix.appReader(e))
		}
	}
	for _, e := range ix.In(org) {
		if e.Kind == CanRead {
			add(ix.appReader(e))
		}
	}
	for _, r := range best {
		out.Readers = append(out.Readers, r)
		if Verified(r.Evidence) {
			out.Confirmed++
		} else {
			out.Possible++
		}
	}
	order := map[string]int{ReaderAnyone: 0, ReaderEnterprise: 1, ReaderMembers: 2, ReaderTeam: 3, ReaderPerson: 4, ReaderApp: 5}
	sort.Slice(out.Readers, func(i, j int) bool {
		a, b := out.Readers[i], out.Readers[j]
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		return a.ID < b.ID
	})
	return out
}

// appReader is the reader of a CAN_READ edge.
func (ix *Index) appReader(e Edge) Reader {
	r := Reader{ID: e.From, Kind: ReaderApp, Via: e.Attrs[AttrVia], Permission: e.Attrs["permission"], Evidence: e.Evidence,
		AppRepos: e.Attrs[AttrAppRepos], Reason: e.Attrs[AttrReason], OwnerClass: AppOwnerUnknown}
	if a, ok := ix.Node(e.From); ok {
		r.OwnerClass = AppOwnerClass(a)
	}
	return r
}

// readerKind is the reader kind of a CAN_PUSH source, "" for one that is
// not a principal (a workflow).
func readerKind(id string) string {
	switch KindFromID(id) {
	case KindOrgMembers:
		return ReaderMembers
	case KindExternal:
		return ReaderAnyone
	case KindIdentity:
		if strings.HasPrefix(id, "team:") {
			return ReaderTeam
		}
		if strings.HasSuffix(strings.ToLower(id), "[bot]") {
			return ReaderApp
		}
		return ReaderPerson
	}
	return ""
}

// Apps returns only the App readers.
func (r RepoReaders) Apps() []Reader {
	var out []Reader
	for _, x := range r.Readers {
		if x.Kind == ReaderApp {
			out = append(out, x)
		}
	}
	return out
}
