package collect

import (
	"net/http"
	"regexp"
	"strings"
)

var envAliasRe = regexp.MustCompile(`(r\d+): repository\(owner: \$(o\d+), name: \$(n\d+)\) \{ \.\.\.gopEnvironments \}`)

// envQuery answers a batched repository { ...gopEnvironments } query from
// the same fakeEnvs the REST environments endpoints serve. A repo whose
// list REST answers 403 gets environments:null and FORBIDDEN on
// [alias, environments]; objectErrors fail the whole alias.
func (f *fakeGitHub) envQuery(w http.ResponseWriter, q string, vars map[string]any) {
	f.mu.Lock()
	e := f.envs
	if e == nil {
		e = &fakeEnvs{}
		f.envs = e
	}
	e.queries++
	limit, pageMax, unsupported, ruleType := f.limitAbove, e.pageMax, e.unsupported, e.ruleType
	f.mu.Unlock()
	if pageMax == 0 {
		pageMax = 10
	}
	ms := envAliasRe.FindAllStringSubmatch(q, -1)
	if limit != 0 && len(ms) > limit {
		writeJSON(w, 200, map[string]any{"errors": []map[string]any{{"type": "RESOURCE_LIMITS_EXCEEDED", "message": "query too expensive"}}})
		return
	}
	if unsupported {
		writeJSON(w, 200, map[string]any{"errors": []map[string]any{{"message": "Field 'environments' doesn't exist on type 'Repository'"}}})
		return
	}
	data := map[string]any{"rateLimit": map[string]any{"cost": 1, "remaining": 4900, "resetAt": "2030-01-01T14:05:00Z"}}
	var errs []map[string]any
	for _, m := range ms {
		alias := m[1]
		owner, _ := vars[m[2]].(string)
		repo, _ := vars[m[3]].(string)
		full := owner + "/" + repo
		f.mu.Lock()
		typ := f.objectErrors[full]
		f.mu.Unlock()
		switch {
		case typ != "":
			data[alias] = nil
			errs = append(errs, map[string]any{"type": typ, "path": []string{alias}, "message": "refused"})
			continue
		case e.forbid[full]:
			data[alias] = map[string]any{"environments": nil}
			errs = append(errs, map[string]any{"type": "FORBIDDEN", "path": []string{alias, "environments"},
				"message": "Resource not accessible by personal access token"})
			continue
		}
		nodes := []map[string]any{}
		envs := e.list[full]
		for _, env := range envs {
			if len(nodes) == pageMax {
				break
			}
			rules := []map[string]any{}
			ps, _ := env["protection_rules"].([]map[string]any)
			for _, p := range ps {
				r := map[string]any{"type": strings.ToUpper(p["type"].(string)), "timeout": nil, "preventSelfReview": nil,
					"reviewers": map[string]any{"totalCount": 0}}
				switch p["type"] {
				case "required_reviewers":
					rv, _ := p["reviewers"].([]map[string]any)
					r["reviewers"] = map[string]any{"totalCount": len(rv)}
					r["preventSelfReview"] = p["prevent_self_review"] == true
				case "wait_timer":
					r["timeout"] = p["wait_timer"]
				}
				if ruleType != "" {
					r["type"] = ruleType
				}
				rules = append(rules, r)
			}
			nodes = append(nodes, map[string]any{"name": env["name"],
				"protectionRules": map[string]any{"pageInfo": map[string]any{"hasNextPage": false}, "nodes": rules}})
		}
		data[alias] = map[string]any{"environments": map[string]any{
			"pageInfo": map[string]any{"hasNextPage": len(envs) > len(nodes)},
			"nodes":    nodes,
		}}
	}
	resp := map[string]any{"data": data}
	if errs != nil {
		resp["errors"] = errs
	}
	writeJSON(w, 200, resp)
}
