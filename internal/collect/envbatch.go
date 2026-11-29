package collect

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Batched deployment environments: one GraphQL query per DefaultBatchSize
// repositories of an owner replaces the REST environments listing of each
// repository (GET /repos/{o}/{r}/environments). GraphQL gives each
// environment's required reviewers (count and prevent self review), its
// wait timer, and whether it has a deployment branch policy, but not which
// one (protected branches or custom patterns), and not its custom
// deployment protection rules. So a repository falls back to the REST
// listing when one of the environments gop needs has a branch policy, when
// it has more environments or rules than one page holds, when GraphQL
// returns a rule type gop does not know, or when its alias fails. Custom
// rules and branch patterns are read over REST on both paths, by the same
// rules (readEnvironments).

// envPage is the most environments one alias reads; a repository with more
// is read over REST. A small page keeps the query cheap: GitHub counts one
// request per environment for its rules and one per rule for its reviewers.
const envPage = 10

const envFragment = `fragment gopEnvironments on Repository {
  environments(first: 10) {
    pageInfo { hasNextPage }
    nodes {
      name
      protectionRules(first: 5) {
        pageInfo { hasNextPage }
        nodes { type timeout preventSelfReview reviewers(first: 1) { totalCount } }
      }
    }
  }
}
`

type gqlEnvRepo struct {
	Environments *struct {
		PageInfo struct {
			HasNextPage bool `json:"hasNextPage"`
		} `json:"pageInfo"`
		Nodes []*struct {
			Name            string `json:"name"`
			ProtectionRules *struct {
				PageInfo struct {
					HasNextPage bool `json:"hasNextPage"`
				} `json:"pageInfo"`
				Nodes []*struct {
					Type              string `json:"type"`
					Timeout           *int   `json:"timeout"`
					PreventSelfReview *bool  `json:"preventSelfReview"`
					Reviewers         *struct {
						TotalCount int `json:"totalCount"`
					} `json:"reviewers"`
				} `json:"nodes"`
			} `json:"protectionRules"`
		} `json:"nodes"`
	} `json:"environments"`
}

// gqlEnvs is one repository's batched answer: its environments' rules by
// lower-case name, and the environments that have a branch policy.
type gqlEnvs struct {
	envs         map[string]*envRules
	branchPolicy map[string]bool
}

// buildEnvQuery returns one query with an alias per repository ("owner/name").
// Owner and name travel as variables only.
func buildEnvQuery(repos []string) (string, map[string]any) {
	vars := map[string]any{}
	var decl, body strings.Builder
	for i, full := range repos {
		is := strconv.Itoa(i)
		owner, name, _ := strings.Cut(full, "/")
		decl.WriteString("$o" + is + ": String!, $n" + is + ": String!, ")
		vars["o"+is], vars["n"+is] = owner, name
		body.WriteString("  r" + is + ": repository(owner: $o" + is + ", name: $n" + is + ") { ...gopEnvironments }\n")
	}
	q := "query(" + strings.TrimSuffix(decl.String(), ", ") + ") {\n" + body.String() +
		"  rateLimit { cost remaining resetAt }\n}\n" + envFragment
	return q, vars
}

// envPlan is the plan of a batched environments query.
func envPlan(repos []string) *aliasPlan {
	return &aliasPlan{repos: repos, build: func(idx []int) (string, map[string]any) {
		sub := make([]string, len(idx))
		for j, i := range idx {
			sub[j] = repos[i]
		}
		return buildEnvQuery(sub)
	}}
}

// prefetchEnvironments reads the environments of repos ("owner/name",
// sorted) in batched queries, one owner at a time. A repository missing
// from the result is listed over REST. The only error returned is the
// context's.
func (k *collector) prefetchEnvironments(ctx context.Context, repos []string) (map[string]*gqlEnvs, error) {
	out := map[string]*gqlEnvs{}
	if k.batch.off || k.envOff {
		return out, nil
	}
	for start := 0; start < len(repos); {
		owner, _, _ := strings.Cut(repos[start], "/")
		end := start
		for end < len(repos) && end-start < k.batch.size {
			if o, _, _ := strings.Cut(repos[end], "/"); o != owner {
				break
			}
			end++
		}
		if err := k.fetchEnvironments(ctx, k.cl(owner), repos[start:end], out); err != nil {
			return nil, err
		}
		start = end
	}
	return out, nil
}

// fetchEnvironments runs one batched query and stores each repository it
// fully answered in out. A query GitHub finds too expensive, or a server
// error, is split in two, down to one repository.
func (k *collector) fetchEnvironments(ctx context.Context, c *Client, repos []string, out map[string]*gqlEnvs) error {
	if k.batch.off || k.envOff || len(repos) == 0 {
		return nil
	}
	q, vars := buildEnvQuery(repos)
	var data map[string]json.RawMessage
	k.batch.queries++
	gqlErrs, err := c.GraphQL(withGraphQLKind(withAliasPlan(ctx, envPlan(repos)), "environments"), q, vars, &data)
	split := func() error {
		if len(repos) <= 1 {
			return nil
		}
		h := (len(repos) + 1) / 2
		if err := k.fetchEnvironments(ctx, c, repos[:h], out); err != nil {
			return err
		}
		return k.fetchEnvironments(ctx, c, repos[h:], out)
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if s := StatusOf(err); s == 0 || s >= http.StatusInternalServerError {
			return split()
		}
		k.disableEnvBatch(err.Error())
		return nil
	}
	if isLimitError(gqlErrs) {
		return split()
	}
	if data == nil {
		k.disableEnvBatch(gqlErrs.Error())
		return nil
	}
	failed := map[int]bool{}
	for _, e := range gqlErrs {
		i := aliasIndex(e.Path)
		if i < 0 {
			return nil // not tied to one repository: REST for the whole batch
		}
		failed[i] = true
	}
	for i, full := range repos {
		raw, present := data["r"+strconv.Itoa(i)]
		if failed[i] || !present || string(raw) == "null" {
			continue
		}
		var gr gqlEnvRepo
		if json.Unmarshal(raw, &gr) != nil {
			continue
		}
		if ge, ok := gqlEnvironments(&gr); ok {
			out[full] = ge
		}
	}
	if raw, ok := data["rateLimit"]; ok {
		var rl struct {
			Remaining *int      `json:"remaining"`
			ResetAt   time.Time `json:"resetAt"`
		}
		if json.Unmarshal(raw, &rl) == nil && rl.Remaining != nil {
			c.noteGraphQLRate(*rl.Remaining, rl.ResetAt)
		}
	}
	return nil
}

func (k *collector) disableEnvBatch(why string) {
	if !k.envOff {
		k.envOff = true
		k.logf("collect: batched GraphQL environment reads disabled, using REST: %s", why)
	}
}

// gqlEnvironments turns one repository's batched answer into the rules the
// REST listing gives, or reports false (REST fallback) when the answer is
// incomplete or has a rule gop does not know.
func gqlEnvironments(gr *gqlEnvRepo) (*gqlEnvs, bool) {
	es := gr.Environments
	if es == nil || es.PageInfo.HasNextPage || len(es.Nodes) > envPage {
		return nil, false
	}
	out := &gqlEnvs{envs: map[string]*envRules{}, branchPolicy: map[string]bool{}}
	for _, n := range es.Nodes {
		if n == nil || n.Name == "" || n.ProtectionRules == nil || n.ProtectionRules.PageInfo.HasNextPage {
			return nil, false
		}
		r := &envRules{exists: true, branch: "all"}
		for _, p := range n.ProtectionRules.Nodes {
			if p == nil {
				return nil, false
			}
			switch p.Type {
			case "REQUIRED_REVIEWERS":
				if p.Reviewers == nil {
					return nil, false
				}
				r.reviewers = p.Reviewers.TotalCount
				r.preventSelf = p.PreventSelfReview != nil && *p.PreventSelfReview
			case "WAIT_TIMER":
				if p.Timeout == nil {
					return nil, false
				}
				r.waitTimer = *p.Timeout
			case "BRANCH_POLICY":
				out.branchPolicy[strings.ToLower(n.Name)] = true
			default:
				return nil, false
			}
		}
		out.envs[strings.ToLower(n.Name)] = r
	}
	return out, true
}

// listed returns the batched environments of a repository when they are
// all gop needs: false when one of the wanted environments has a branch
// policy, whose kind only the REST listing gives.
func (ge *gqlEnvs) listed(want map[string]bool) (map[string]*envRules, bool) {
	if ge == nil {
		return nil, false
	}
	for w := range want {
		if ge.branchPolicy[strings.ToLower(w)] {
			return nil, false
		}
	}
	return ge.envs, true
}
