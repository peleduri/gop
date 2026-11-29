package collect

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Batched team reads: one GraphQL query per DefaultBatchSize teams of an
// org reads each team's repositories and members, replacing one REST
// repository listing and one REST member listing per team. A team over one
// page continues in later batched queries, from its cursor, for that list
// only. The answers become the same []apiTeamRepo and member map the REST
// reads decode, so both paths record the same edges and attributes.
//
// A team's list falls back to REST when its alias or the list fails (not
// found, forbidden), when an answer has a value gop does not know, or, for
// repositories, when the org may have custom repository roles: REST names a
// custom role (role_name) where GraphQL gives only a built-in permission.
// members(membership: ALL) lists the members of child teams too, as REST's
// role=all listing does, so the nesting rules in collectTeams apply
// unchanged.

// teamPage is the most items one alias reads from one list.
const teamPage = 100

// teamRead asks for the next page of a team's repositories and/or members.
// A nil cursor asks for the first page.
type teamRead struct {
	slug    string
	repos   bool
	members bool
	reposAt *string
	membsAt *string
}

// teamAnswers collects the batched answers of one org's teams. A list is
// usable when done and not failed.
type teamAnswers struct {
	repos       map[string][]apiTeamRepo
	members     map[string]map[string]string
	reposDone   map[string]bool
	membersDone map[string]bool
	reposFailed map[string]bool
	membsFailed map[string]bool
}

func newTeamAnswers() *teamAnswers {
	return &teamAnswers{repos: map[string][]apiTeamRepo{}, members: map[string]map[string]string{},
		reposDone: map[string]bool{}, membersDone: map[string]bool{},
		reposFailed: map[string]bool{}, membsFailed: map[string]bool{}}
}

// teamRepos returns the batched repository list of a team, if complete.
func (a *teamAnswers) teamRepos(slug string) ([]apiTeamRepo, bool) {
	if a == nil || !a.reposDone[slug] || a.reposFailed[slug] {
		return nil, false
	}
	return a.repos[slug], true
}

// teamMembers returns the batched member list of a team, if complete.
func (a *teamAnswers) teamMembers(slug string) (map[string]string, bool) {
	if a == nil || !a.membersDone[slug] || a.membsFailed[slug] {
		return nil, false
	}
	return a.members[slug], true
}

const teamReposField = `repositories(first: 100, after: $r%s) { pageInfo { hasNextPage endCursor } edges { permission node { name } } }`
const teamMembersField = `members(membership: ALL, first: 100, after: $m%s) { pageInfo { hasNextPage endCursor } nodes { login } }`

// buildTeamQuery returns one query with an alias per read. The org login,
// team slugs and cursors travel as variables only.
func buildTeamQuery(org string, reads []teamRead) (string, map[string]any) {
	vars := map[string]any{"org": org}
	decl := []string{"$org: String!"}
	var body strings.Builder
	for i, r := range reads {
		is := strconv.Itoa(i)
		decl = append(decl, "$s"+is+": String!")
		vars["s"+is] = r.slug
		var fields []string
		if r.repos {
			decl = append(decl, "$r"+is+": String")
			vars["r"+is] = r.reposAt
			fields = append(fields, strings.Replace(teamReposField, "%s", is, 1))
		}
		if r.members {
			decl = append(decl, "$m"+is+": String")
			vars["m"+is] = r.membsAt
			fields = append(fields, strings.Replace(teamMembersField, "%s", is, 1))
		}
		body.WriteString("    t" + is + ": team(slug: $s" + is + ") { " + strings.Join(fields, " ") + " }\n")
	}
	q := "query(" + strings.Join(decl, ", ") + ") {\n  organization(login: $org) {\n" + body.String() +
		"  }\n  rateLimit { cost remaining resetAt }\n}\n"
	return q, vars
}

type gqlPageInfo struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

type gqlTeam struct {
	Repositories *struct {
		PageInfo gqlPageInfo `json:"pageInfo"`
		Edges    []*struct {
			Permission string `json:"permission"`
			Node       *struct {
				Name string `json:"name"`
			} `json:"node"`
		} `json:"edges"`
	} `json:"repositories"`
	Members *struct {
		PageInfo gqlPageInfo `json:"pageInfo"`
		Nodes    []*struct {
			Login string `json:"login"`
		} `json:"nodes"`
	} `json:"members"`
}

// teamPermission turns a GraphQL repository permission into what the REST
// team repository listing decodes for a built-in role.
func teamPermission(perm string) (apiTeamRepo, bool) {
	role := strings.ToLower(perm)
	switch role {
	case "admin":
		return apiTeamRepo{RoleName: role, Permissions: apiPermissions{Push: true, Maintain: true, Admin: true}}, true
	case "maintain":
		return apiTeamRepo{RoleName: role, Permissions: apiPermissions{Push: true, Maintain: true}}, true
	case "write":
		return apiTeamRepo{RoleName: role, Permissions: apiPermissions{Push: true}}, true
	case "read", "triage":
		return apiTeamRepo{RoleName: role}, true
	}
	return apiTeamRepo{}, false
}

// noCustomRoles reports whether o is known to have no custom repository
// roles, so a team's GraphQL permission is the role REST names. It reads
// the org's custom roles once when the collaborator reads did not; a
// failure is not recorded here (baseRole records it when a custom role is
// met), and sends team repository listings to REST.
func (k *collector) noCustomRoles(ctx context.Context, o *orgState) bool {
	if !o.rolesLoaded {
		var body struct {
			CustomRoles []struct {
				Name     string `json:"name"`
				BaseRole string `json:"base_role"`
			} `json:"custom_roles"`
		}
		if err := k.cl(o.login).GetJSON(ctx, "/orgs/"+url.PathEscape(o.login)+"/custom-repository-roles", &body); err != nil {
			return false
		}
		o.rolesLoaded = true
		o.customRoles = map[string]string{}
		for _, r := range body.CustomRoles {
			o.customRoles[strings.ToLower(r.Name)] = r.BaseRole
		}
	}
	return !o.rolesFailed && len(o.customRoles) == 0
}

// prefetchTeams reads the repositories and members of o's teams in batched
// queries. Lists missing from the answers are read over REST. The only
// error returned is the context's.
func (k *collector) prefetchTeams(ctx context.Context, o *orgState, slugs []string) (*teamAnswers, error) {
	a := newTeamAnswers()
	if k.batch.off || k.teamsOff || len(slugs) == 0 {
		return a, nil
	}
	wantRepos := k.noCustomRoles(ctx, o)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	pending := make([]teamRead, 0, len(slugs))
	for _, s := range slugs {
		pending = append(pending, teamRead{slug: s, repos: wantRepos, members: true})
	}
	c := k.cl(o.login)
	for len(pending) > 0 && !k.teamsOff {
		var next []teamRead
		for start := 0; start < len(pending); {
			end := min(start+k.batch.size, len(pending))
			more, err := k.fetchTeams(ctx, c, o, pending[start:end], a)
			if err != nil {
				return nil, err
			}
			next = append(next, more...)
			start = end
		}
		pending = next
	}
	if k.teamsOff {
		// Batching stopped part way: lists not complete go to REST.
		for _, s := range slugs {
			if !a.reposDone[s] {
				a.reposFailed[s] = true
			}
			if !a.membersDone[s] {
				a.membsFailed[s] = true
			}
		}
	}
	return a, nil
}

// fetchTeams runs one batched query and stores what it answered in a. It
// returns the reads that continue on a next page. A query GitHub finds too
// expensive, or a server error, splits it in two, down to one read, after
// which that read's lists go to REST.
func (k *collector) fetchTeams(ctx context.Context, c *Client, o *orgState, reads []teamRead, a *teamAnswers) ([]teamRead, error) {
	if k.teamsOff || len(reads) == 0 {
		return nil, nil
	}
	q, vars := buildTeamQuery(o.login, reads)
	var data struct {
		Organization map[string]json.RawMessage `json:"organization"`
		RateLimit    *struct {
			Remaining *int      `json:"remaining"`
			ResetAt   time.Time `json:"resetAt"`
		} `json:"rateLimit"`
	}
	k.batch.queries++
	gqlErrs, err := c.GraphQL(withGraphQLKind(ctx, "teams"), q, vars, &data)
	failAll := func() {
		for _, r := range reads {
			a.fail(r, true, true)
		}
	}
	split := func() ([]teamRead, error) {
		if len(reads) <= 1 {
			failAll()
			return nil, nil
		}
		h := (len(reads) + 1) / 2
		m1, err := k.fetchTeams(ctx, c, o, reads[:h], a)
		if err != nil {
			return nil, err
		}
		m2, err := k.fetchTeams(ctx, c, o, reads[h:], a)
		return append(m1, m2...), err
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if s := StatusOf(err); s == 0 || s >= http.StatusInternalServerError {
			return split()
		}
		k.disableTeamsBatch(err.Error())
		failAll()
		return nil, nil
	}
	if isLimitError(gqlErrs) {
		return split()
	}
	if data.Organization == nil {
		if len(gqlErrs) == 0 || gqlErrs.HasType("NOT_FOUND") || gqlErrs.HasType("FORBIDDEN") {
			failAll() // the org itself: REST reports it the way it always has
			return nil, nil
		}
		k.disableTeamsBatch(gqlErrs.Error())
		failAll()
		return nil, nil
	}
	if data.RateLimit != nil && data.RateLimit.Remaining != nil {
		c.noteGraphQLRate(*data.RateLimit.Remaining, data.RateLimit.ResetAt)
	}
	// Errors fail the list they name, or the whole alias.
	failRepos, failMembs := map[int]bool{}, map[int]bool{}
	for _, e := range gqlErrs {
		i, field := teamErrorPath(e.Path)
		if i < 0 {
			failAll() // not tied to one team: REST for the whole batch
			return nil, nil
		}
		if field != "members" {
			failRepos[i] = true
		}
		if field != "repositories" {
			failMembs[i] = true
		}
	}
	var more []teamRead
	for i, r := range reads {
		raw, present := data.Organization["t"+strconv.Itoa(i)]
		var gt gqlTeam
		if !present || string(raw) == "null" || json.Unmarshal(raw, &gt) != nil {
			a.fail(r, true, true)
			continue
		}
		cont := teamRead{slug: r.slug}
		if r.repos {
			if failRepos[i] {
				a.fail(r, true, false)
			} else if at, ok := a.addRepos(r.slug, &gt); !ok {
				a.fail(r, true, false)
			} else if at != nil {
				cont.repos, cont.reposAt = true, at
			}
		}
		if r.members {
			if failMembs[i] {
				a.fail(r, false, true)
			} else if at, ok := a.addMembers(r.slug, &gt); !ok {
				a.fail(r, false, true)
			} else if at != nil {
				cont.members, cont.membsAt = true, at
			}
		}
		if cont.repos || cont.members {
			more = append(more, cont)
		}
	}
	return more, nil
}

// fail marks a read's lists failed and done: they go to REST.
func (a *teamAnswers) fail(r teamRead, repos, members bool) {
	if repos && r.repos {
		a.reposFailed[r.slug], a.reposDone[r.slug] = true, true
		delete(a.repos, r.slug)
	}
	if members && r.members {
		a.membsFailed[r.slug], a.membersDone[r.slug] = true, true
		delete(a.members, r.slug)
	}
}

// addRepos appends a page of a team's repositories. It returns the cursor
// of the next page (nil when complete), or false when the answer cannot be
// used.
func (a *teamAnswers) addRepos(slug string, gt *gqlTeam) (*string, bool) {
	rs := gt.Repositories
	if rs == nil || len(rs.Edges) > teamPage {
		return nil, false
	}
	for _, e := range rs.Edges {
		if e == nil || e.Node == nil || e.Node.Name == "" {
			return nil, false
		}
		tr, ok := teamPermission(e.Permission)
		if !ok {
			return nil, false
		}
		tr.Name = e.Node.Name
		a.repos[slug] = append(a.repos[slug], tr)
	}
	if a.repos[slug] == nil {
		a.repos[slug] = []apiTeamRepo{}
	}
	if rs.PageInfo.HasNextPage {
		if rs.PageInfo.EndCursor == "" {
			return nil, false
		}
		at := rs.PageInfo.EndCursor
		return &at, true
	}
	a.reposDone[slug] = true
	return nil, true
}

// addMembers adds a page of a team's members; same results as addRepos.
func (a *teamAnswers) addMembers(slug string, gt *gqlTeam) (*string, bool) {
	ms := gt.Members
	if ms == nil || len(ms.Nodes) > teamPage {
		return nil, false
	}
	if a.members[slug] == nil {
		a.members[slug] = map[string]string{}
	}
	for _, n := range ms.Nodes {
		if n == nil || n.Login == "" {
			return nil, false
		}
		a.members[slug][strings.ToLower(n.Login)] = n.Login
	}
	if ms.PageInfo.HasNextPage {
		if ms.PageInfo.EndCursor == "" {
			return nil, false
		}
		at := ms.PageInfo.EndCursor
		return &at, true
	}
	a.membersDone[slug] = true
	return nil, true
}

// teamErrorPath returns the alias index and list of an error path such as
// ["organization", "t3", "members"]: index -1 when the error is not tied
// to one team, field "" when it is tied to the whole team.
func teamErrorPath(path []any) (int, string) {
	if len(path) < 2 || path[0] != "organization" {
		return -1, ""
	}
	s, ok := path[1].(string)
	if !ok || !strings.HasPrefix(s, "t") {
		return -1, ""
	}
	n, err := strconv.Atoi(s[1:])
	if err != nil || n < 0 {
		return -1, ""
	}
	if len(path) >= 3 {
		if f, ok := path[2].(string); ok {
			return n, f
		}
	}
	return n, ""
}

func (k *collector) disableTeamsBatch(why string) {
	if !k.teamsOff {
		k.teamsOff = true
		k.logf("collect: batched GraphQL team reads disabled, using REST: %s", why)
	}
}
