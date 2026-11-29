package collect

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"text/tabwriter"
)

// This file counts a run's requests per endpoint family, so an operator can
// see where a long run's requests went: which reads cost the most, which
// never revalidate (always 200, no 304) and how many came from the cache of
// an interrupted run or from replay. An endpoint family is a path template
// ("GET /repos/{owner}/{repo}/environments") or a GraphQL query kind
// ("graphql collaborators"): no owner, repository, query string or token is
// ever part of it.

// EndpointStat counts the requests of one endpoint family.
type EndpointStat struct {
	// Endpoint is the family: "METHOD /path/{template}" or "graphql KIND".
	Endpoint string `json:"endpoint"`
	// Sent counts the HTTP requests sent, retries included.
	Sent int `json:"sent"`
	// OK counts 2xx answers, NotModified 304 answers (served from the cache).
	OK          int `json:"ok"`
	NotModified int `json:"not_modified"`
	// Resumed were served from the cache of an interrupted run, and Replayed
	// from a parallel prefetch or an incremental run's records, without a
	// request.
	Resumed  int `json:"resumed"`
	Replayed int `json:"replayed"`
	// Retries counts the requests sent again after a 5xx, a transport error
	// or a rate limit (included in Sent).
	Retries int `json:"retries"`
	// Errors counts the other answers by HTTP status, and transport errors
	// as "transport".
	Errors map[string]int `json:"errors,omitempty"`
	// GraphQLPoints is the GraphQL rate-limit points the family's queries cost.
	GraphQLPoints int `json:"graphql_points,omitempty"`
}

// ErrorCount is the sum of Errors.
func (s EndpointStat) ErrorCount() int {
	n := 0
	for _, v := range s.Errors {
		n += v
	}
	return n
}

// RequestStats is a run's request accounting: every endpoint family, most
// requests first, and the totals.
type RequestStats struct {
	Endpoints []EndpointStat `json:"endpoints"`
	Total     EndpointStat   `json:"total"`
	// Cache holds the response cache counts; nil when the cache is off.
	// Cache.Hits equals Total.NotModified.
	Cache *CacheStats `json:"cache,omitempty"`
}

// endpointStats is shared by every copy of a Client.
type endpointStats struct {
	mu sync.Mutex
	m  map[string]*EndpointStat
	// sent is the total of every family's Sent, readable without mu.
	sent atomic.Int64
}

// sentTotal returns the requests sent so far.
func (s *endpointStats) sentTotal() int {
	if s == nil {
		return 0
	}
	return int(s.sent.Load())
}

func newEndpointStats() *endpointStats { return &endpointStats{m: map[string]*EndpointStat{}} }

// withStats returns a copy of c that counts its requests in s.
func (c *Client) withStats(s *endpointStats) *Client {
	cp := *c
	cp.stats = s
	return &cp
}

// count applies f to the family's counts. A nil tracker counts nothing.
func (s *endpointStats) count(family string, f func(*EndpointStat)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.m[family]
	if e == nil {
		e = &EndpointStat{Endpoint: family}
		s.m[family] = e
	}
	f(e)
}

// snapshot returns the counts, most requests sent first (then most served
// without a request, then by name).
func (s *endpointStats) snapshot() RequestStats {
	var out RequestStats
	out.Total.Endpoint = "total"
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.m {
		c := *e
		if len(e.Errors) > 0 {
			c.Errors = make(map[string]int, len(e.Errors))
			for k, v := range e.Errors {
				c.Errors[k] = v
				if out.Total.Errors == nil {
					out.Total.Errors = map[string]int{}
				}
				out.Total.Errors[k] += v
			}
		}
		out.Endpoints = append(out.Endpoints, c)
		t := &out.Total
		t.Sent += c.Sent
		t.OK += c.OK
		t.NotModified += c.NotModified
		t.Resumed += c.Resumed
		t.Replayed += c.Replayed
		t.Retries += c.Retries
		t.GraphQLPoints += c.GraphQLPoints
	}
	sort.Slice(out.Endpoints, func(i, j int) bool {
		a, b := out.Endpoints[i], out.Endpoints[j]
		if a.Sent != b.Sent {
			return a.Sent > b.Sent
		}
		if x, y := a.Resumed+a.Replayed, b.Resumed+b.Replayed; x != y {
			return x > y
		}
		return a.Endpoint < b.Endpoint
	})
	return out
}

// countResponse counts one HTTP attempt and its answer: status 0 is a
// transport error.
func (s *endpointStats) countResponse(family string, attempt, status int) {
	if s == nil {
		return
	}
	s.sent.Add(1)
	s.count(family, func(e *EndpointStat) {
		e.Sent++
		if attempt > 1 {
			e.Retries++
		}
		switch {
		case status >= 200 && status < 300:
			e.OK++
		case status == http.StatusNotModified:
			e.NotModified++
		default:
			k := "transport"
			if status != 0 {
				k = strconv.Itoa(status)
			}
			if e.Errors == nil {
				e.Errors = map[string]int{}
			}
			e.Errors[k]++
		}
	})
}

// ---- endpoint families ----

type gqlKindKey struct{}

// withGraphQLKind names the kind of the GraphQL queries sent with ctx.
func withGraphQLKind(ctx context.Context, kind string) context.Context {
	return context.WithValue(ctx, gqlKindKey{}, kind)
}

// graphQLKind is the kind withGraphQLKind set, else "query".
func graphQLKind(ctx context.Context) string {
	if k, _ := ctx.Value(gqlKindKey{}).(string); k != "" {
		return k
	}
	return "query"
}

// endpointFamily returns the family of a request: the GraphQL query kind
// for the GraphQL endpoint, else the method and the path template.
func (c *Client) endpointFamily(ctx context.Context, method string, u *url.URL) string {
	if method == http.MethodPost && (u.String() == c.graphqlURL || strings.HasSuffix(u.Path, "/graphql")) {
		return "graphql " + graphQLKind(ctx)
	}
	rel := u.Path
	if c.base != nil && u.Host == c.base.Host {
		rel = c.relPath(u)
	}
	return method + " " + pathTemplate(rel)
}

// apiWords are the literal path segments of the endpoints gop reads. Any
// other segment is a name or id and becomes a placeholder.
var apiWords = map[string]bool{
	"repos": true, "orgs": true, "enterprises": true, "users": true, "user": true, "app": true,
	"installation": true, "installations": true, "access_tokens": true, "repositories": true,
	"actions": true, "permissions": true, "workflow": true, "access": true, "contents": true,
	"branches": true, "protection": true, "collaborators": true, "rules": true, "rulesets": true,
	"commits": true, "environments": true, "deployment-branch-policies": true, "deployment_protection_rules": true, "teams": true,
	"members": true, "memberships": true, "outside_collaborators": true, "custom-repository-roles": true,
	"consumed-licenses": true, "rate_limit": true, "meta": true, "graphql": true, "secrets": true,
	"variables": true, "hooks": true, "git": true, "ref": true, "refs": true, "tags": true,
	"trees": true, "blobs": true, "properties": true, "values": true, "settings": true,
	"oidc": true, "customization": true, "sub": true, "runners": true, "runner-groups": true,
	"workflows": true, "runs": true, "pulls": true, "issues": true, "codeowners": true, "errors": true,
	"audit-log": true, "credential-authorizations": true, "personal-access-tokens": true,
	"organizations": true, "selected-actions": true, "admin": true, "orgs-list": true,
}

// apiParams names the placeholder of the segment after a collection.
var apiParams = map[string]string{
	"orgs": "{org}", "enterprises": "{enterprise}", "users": "{user}", "teams": "{team}",
	"members": "{user}", "memberships": "{user}", "collaborators": "{user}",
	"outside_collaborators": "{user}", "installations": "{id}", "rulesets": "{id}",
	"environments": "{environment}", "commits": "{ref}", "tags": "{tag}", "trees": "{sha}",
	"blobs": "{sha}", "hooks": "{id}", "runs": "{id}", "pulls": "{number}", "issues": "{number}",
	"secrets": "{name}", "variables": "{name}", "workflows": "{id}", "runner-groups": "{id}",
}

// pathTemplate turns an API path into its template:
// /repos/acme/web/branches/main/protection becomes
// /repos/{owner}/{repo}/branches/{branch}/protection.
func pathTemplate(p string) string {
	p, _, _ = strings.Cut(p, "?")
	segs := strings.Split(strings.Trim(p, "/"), "/")
	if len(segs) == 1 && segs[0] == "" {
		return "/"
	}
	out := make([]string, 0, len(segs))
	i := 0
	if segs[0] == "repos" && len(segs) >= 3 {
		out = append(out, "repos", "{owner}", "{repo}")
		i = 3
	}
	for ; i < len(segs); i++ {
		s := segs[i]
		// The segment before, as written to the template: a placeholder
		// never names the next segment.
		prev := ""
		if len(out) > 0 {
			prev = out[len(out)-1]
		}
		switch {
		case prev == "user" && i == 1:
			if apiWords[s] {
				out = append(out, s)
			} else {
				out = append(out, "{id}")
			}
		case apiParams[prev] != "":
			out = append(out, apiParams[prev])
		case s == "contents" && i > 0:
			out = append(out, "contents")
			if i+1 < len(segs) {
				out = append(out, "{path}")
			}
			return "/" + strings.Join(out, "/")
		case s == "branches" && i > 0:
			// A branch name may hold a slash: everything up to a final
			// "protection" is the branch.
			out = append(out, "branches")
			if rest := segs[i+1:]; len(rest) > 0 {
				out = append(out, "{branch}")
				if len(rest) > 1 && rest[len(rest)-1] == "protection" {
					out = append(out, "protection")
				}
			}
			return "/" + strings.Join(out, "/")
		case apiWords[s]:
			out = append(out, s)
		default:
			out = append(out, "{}")
		}
	}
	return "/" + strings.Join(out, "/")
}

// ---- the end-of-run table ----

// StatsTableRows is how many endpoint families WriteStatsTable lists.
const StatsTableRows = 15

// WriteStatsTable writes the end-of-run table: the StatsTableRows families
// with the most requests, the rest in one line, and the totals. It writes at
// most StatsTableRows+4 lines.
func WriteStatsTable(w io.Writer, s RequestStats) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	row := func(e EndpointStat) {
		pts := ""
		if e.GraphQLPoints > 0 {
			pts = strconv.Itoa(e.GraphQLPoints)
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%s\n", e.Endpoint, e.Sent, e.OK, e.NotModified,
			e.Resumed+e.Replayed, e.ErrorCount(), e.Retries, pts)
	}
	fmt.Fprintf(tw, "endpoint\tsent\t2xx\t304\treused\terrors\tretries\tgraphql points\n")
	shown := s.Endpoints
	if len(shown) > StatsTableRows {
		shown = shown[:StatsTableRows]
	}
	for _, e := range shown {
		row(e)
	}
	if rest := s.Endpoints[len(shown):]; len(rest) > 0 {
		o := EndpointStat{Endpoint: strconv.Itoa(len(rest)) + " more endpoints"}
		for _, e := range rest {
			o.Sent += e.Sent
			o.OK += e.OK
			o.NotModified += e.NotModified
			o.Resumed += e.Resumed
			o.Replayed += e.Replayed
			o.Retries += e.Retries
			o.GraphQLPoints += e.GraphQLPoints
			for k, v := range e.Errors {
				if o.Errors == nil {
					o.Errors = map[string]int{}
				}
				o.Errors[k] += v
			}
		}
		row(o)
	}
	row(s.Total)
	return tw.Flush()
}
