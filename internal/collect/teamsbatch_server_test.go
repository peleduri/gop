package collect

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var (
	teamAliasRe   = regexp.MustCompile(`(t\d+): team\(slug: \$(s\d+)\) \{(.*)\}`)
	teamReposRe   = regexp.MustCompile(`repositories\(first: 100, after: \$(r\d+)\)`)
	teamMembersRe = regexp.MustCompile(`members\(membership: ALL, first: 100, after: \$(m\d+)\)`)
)

// teamMemberLogins lists a team's members and its child teams' members,
// like GitHub's role=all REST listing and membership: ALL.
func teamMemberLogins(all []fixtureTeam, visible map[string]fixtureTeam, slug string) []string {
	seen := map[string]bool{}
	var out []string
	var walk func(slug string)
	walk = func(slug string) {
		for _, l := range visible[slug].Members {
			if !seen[l] {
				seen[l] = true
				out = append(out, l)
			}
		}
		for _, c := range all {
			if c.Parent == slug {
				walk(c.Slug)
			}
		}
	}
	walk(slug)
	return out
}

// teamQuery answers a batched organization { tN: team(slug:) { ... } }
// query from the same fixture data the REST team endpoints serve. A team
// the token cannot see gets null and NOT_FOUND; members_forbidden and
// forbidTeamRepos get null for that list and FORBIDDEN on its path;
// teamFail answers 502.
// Cursors are item offsets.
func (f *fakeGitHub) teamQuery(w http.ResponseWriter, q string, vars map[string]any) {
	f.mu.Lock()
	f.teamQueries++
	limit := f.limitAbove
	pageMax := f.teamPageMax
	unsupported := f.teamUnsupported
	fail := f.teamFail > 0
	if fail {
		f.teamFail--
	}
	f.mu.Unlock()
	if fail {
		writeJSON(w, 502, map[string]string{"message": "Server Error"})
		return
	}
	if pageMax == 0 {
		pageMax = 100
	}
	ms := teamAliasRe.FindAllStringSubmatch(q, -1)
	if limit != 0 && len(ms) > limit {
		writeJSON(w, 200, map[string]any{"errors": []map[string]any{{"type": "RESOURCE_LIMITS_EXCEEDED", "message": "query too expensive"}}})
		return
	}
	if unsupported {
		writeJSON(w, 200, map[string]any{"errors": []map[string]any{{"message": "Argument 'membership' on Field 'members' has an invalid value"}}})
		return
	}
	login, _ := vars["org"].(string)
	rl := map[string]any{"cost": 1, "remaining": 4900, "resetAt": "2030-01-01T14:05:00Z"}
	for _, o := range f.fx.Orgs {
		if o.Login != login {
			continue
		}
		visible := map[string]fixtureTeam{}
		for _, t := range o.Teams {
			if o.Owner || t.Privacy != "secret" {
				visible[t.Slug] = t
			}
		}
		org := map[string]any{}
		var errs []map[string]any
		page := func(n int, at any) (int, int) {
			start := 0
			if s, ok := at.(string); ok {
				start, _ = strconv.Atoi(s)
			}
			start = min(start, n)
			return start, min(start+pageMax, n)
		}
		pageInfo := func(end, n int) map[string]any {
			return map[string]any{"hasNextPage": end < n, "endCursor": strconv.Itoa(end)}
		}
		for _, m := range ms {
			alias, slug := m[1], vars[m[2]]
			s, _ := slug.(string)
			t, ok := visible[s]
			if !ok {
				org[alias] = nil
				errs = append(errs, map[string]any{"type": "NOT_FOUND", "path": []string{"organization", alias},
					"message": "Could not resolve to a Team."})
				continue
			}
			team := map[string]any{}
			if rm := teamReposRe.FindStringSubmatch(m[3]); rm != nil {
				f.mu.Lock()
				forbid := f.forbidTeamRepos[o.Login+"/"+s]
				f.mu.Unlock()
				if forbid {
					team["repositories"] = nil
					errs = append(errs, map[string]any{"type": "FORBIDDEN", "path": []string{"organization", alias, "repositories"},
						"message": "Resource not accessible"})
				} else {
					start, end := page(len(t.Repos), vars[rm[1]])
					edges := []map[string]any{}
					for _, rp := range t.Repos[start:end] {
						perm := strings.ToUpper(rp.RoleName)
						if !builtinRoles[rp.RoleName] {
							switch {
							case rp.Push && rp.RoleName != "write":
								perm = "MAINTAIN"
							case rp.Push:
								perm = "WRITE"
							default:
								perm = "READ"
							}
						}
						edges = append(edges, map[string]any{"permission": perm, "node": map[string]any{"name": rp.Name}})
					}
					team["repositories"] = map[string]any{"pageInfo": pageInfo(end, len(t.Repos)), "edges": edges}
				}
			}
			if mm := teamMembersRe.FindStringSubmatch(m[3]); mm != nil {
				if t.MembersForbidden {
					team["members"] = nil
					errs = append(errs, map[string]any{"type": "FORBIDDEN", "path": []string{"organization", alias, "members"},
						"message": "Must have admin rights to Team."})
				} else {
					logins := teamMemberLogins(o.Teams, visible, s)
					start, end := page(len(logins), vars[mm[1]])
					nodes := []map[string]any{}
					for _, l := range logins[start:end] {
						nodes = append(nodes, map[string]any{"login": l})
					}
					team["members"] = map[string]any{"pageInfo": pageInfo(end, len(logins)), "nodes": nodes}
				}
			}
			org[alias] = team
		}
		resp := map[string]any{"data": map[string]any{"organization": org, "rateLimit": rl}}
		if errs != nil {
			resp["errors"] = errs
		}
		writeJSON(w, 200, resp)
		return
	}
	writeJSON(w, 200, map[string]any{"data": map[string]any{"organization": nil, "rateLimit": rl},
		"errors": []map[string]any{{"type": "NOT_FOUND", "path": []string{"organization"}, "message": "Could not resolve to an Organization."}}})
}
