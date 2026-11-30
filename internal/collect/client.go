// Package collect reads a GitHub Enterprise through the REST and GraphQL APIs
// and builds gop's evidence graph.
package collect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultBaseURL is the public GitHub REST API root.
	DefaultBaseURL = "https://api.github.com"

	defaultMaxAttempts = 5
	defaultMaxWait     = 5 * time.Minute
	defaultTimeout     = 60 * time.Second
	maxBodyBytes       = 32 << 20
	maxBackoff         = 30 * time.Second
)

// ClientOptions configures a Client. Only Token is required.
type ClientOptions struct {
	// BaseURL is the REST API root (default https://api.github.com; for GHES
	// "https://HOST/api/v3").
	BaseURL string
	// GraphQLURL defaults to BaseURL + "/graphql" (GHES: "https://HOST/api/graphql").
	GraphQLURL string
	Token      string
	HTTPClient *http.Client
	// MaxAttempts caps tries per request, including the first (default 5).
	MaxAttempts int
	// MaxWait is the longest single rate-limit wait the client accepts before
	// giving up (default 5m).
	MaxWait time.Duration
	// Timeout per HTTP attempt when HTTPClient is nil (default 60s).
	Timeout time.Duration
	// Logf, when set, receives progress lines. It never receives the token.
	Logf func(format string, args ...any)
}

// Client is a small GitHub API client. It sends one request at a time per
// call; in GitHub App mode org workers share installation clients from
// several goroutines (parallel.go).
type Client struct {
	base        *url.URL
	graphqlURL  string
	token       string
	http        *http.Client
	maxAttempts int
	maxWait     time.Duration
	logf        func(string, ...any)
	sleep       func(ctx context.Context, d time.Duration) error
	now         func() time.Time
	// tokens, when set, supplies the token per request instead of token
	// (GitHub App JWTs and installation tokens that expire and are re-minted).
	tokens TokenSource
	// onlyPrefix, when set, limits the client to request paths under it: the
	// App JWT client only ever calls /app/*.
	onlyPrefix string
	// rate holds the last rate-limit values seen. Copies made by WithToken
	// and WithTokenSource share it, so RateState reports the latest response
	// of any of them.
	rate *rateTracker
	// cache, when set, stores GET responses for conditional requests and
	// resume (cache.go). observed records the fetch time of the last
	// response served from it; copies share both.
	cache    *responseCache
	observed *observedTracker
	// budget, when set, enforces Config.MaxRequests and Config.Reserve and
	// stops the run when the rate limit runs out (budget.go). Copies share it.
	budget *requestBudget
	// replay, when set, answers per-repository requests of an incremental
	// run from the previous run's records (incremental.go); copies share it.
	replay *replayStore
	// memo, when set, records responses during a parallel prefetch and
	// replays them in the sequential pass (parallel.go). Only GitHub App
	// installation clients have one.
	memo *responseMemo
	// stats, when set, counts requests per endpoint family
	// (endpointstats.go); copies share it.
	stats *endpointStats
	// hb, when set, logs a heartbeat line at least every minute while a
	// rate-limit wait lasts (runeta.go); copies share it.
	hb *heartbeat
}

// RateState is the last rate-limit budget the client saw. A remaining count
// of -1 means no response has reported it yet.
type RateState struct {
	RESTRemaining int
	// RESTLimit is the hourly REST budget (X-RateLimit-Limit); 0 when not
	// reported yet.
	RESTLimit        int
	RESTReset        time.Time
	GraphQLRemaining int
	GraphQLReset     time.Time
	// GraphQLQueries counts the GraphQL queries sent and GraphQLPoints the
	// rate-limit points they cost: the rateLimit { cost } a query asked for,
	// else 1 (the least a query costs).
	GraphQLQueries int
	GraphQLPoints  int
}

type rateTracker struct {
	mu sync.Mutex
	s  RateState
	// gate is set for a GitHub App installation's tracker: a rate limit seen
	// by one request then pauses every request of that installation until
	// pausedUntil, so parallel workers back off together (parallel.go).
	gate        bool
	pausedUntil time.Time
}

func newRateTracker() *rateTracker {
	return &rateTracker{s: RateState{RESTRemaining: -1, GraphQLRemaining: -1}}
}

// RateState returns the last rate-limit values seen in response headers
// (X-RateLimit-Remaining and X-RateLimit-Reset) and GraphQL rateLimit fields.
func (c *Client) RateState() RateState {
	if c.rate == nil {
		return RateState{RESTRemaining: -1, GraphQLRemaining: -1}
	}
	c.rate.mu.Lock()
	defer c.rate.mu.Unlock()
	return c.rate.s
}

// noteRateHeaders records the rate-limit headers of one response. graphql
// marks a response of the GraphQL endpoint, whose budget is separate.
func (c *Client) noteRateHeaders(h http.Header, graphql bool) {
	if c.rate == nil {
		return
	}
	rem, err := strconv.Atoi(strings.TrimSpace(h.Get("X-RateLimit-Remaining")))
	if err != nil {
		return
	}
	var reset time.Time
	if secs, err := strconv.ParseInt(strings.TrimSpace(h.Get("X-RateLimit-Reset")), 10, 64); err == nil {
		reset = time.Unix(secs, 0).UTC()
	}
	switch h.Get("X-RateLimit-Resource") {
	case "":
	case "graphql":
		graphql = true
	case "core":
		graphql = false
	default:
		return // search and other separate budgets
	}
	c.rate.mu.Lock()
	defer c.rate.mu.Unlock()
	if graphql {
		c.rate.s.GraphQLRemaining, c.rate.s.GraphQLReset = rem, reset
	} else {
		c.rate.s.RESTRemaining, c.rate.s.RESTReset = rem, reset
		if lim, err := strconv.Atoi(strings.TrimSpace(h.Get("X-RateLimit-Limit"))); err == nil && lim > 0 {
			c.rate.s.RESTLimit = lim
		}
	}
}

// noteGraphQLCost counts one GraphQL query and the points it cost, from
// its data's rateLimit { cost } when the query asked for it, and returns
// the points.
func (c *Client) noteGraphQLCost(data json.RawMessage) int {
	cost := 1
	var d struct {
		RateLimit *struct {
			Cost *int `json:"cost"`
		} `json:"rateLimit"`
	}
	if len(data) > 0 && json.Unmarshal(data, &d) == nil && d.RateLimit != nil && d.RateLimit.Cost != nil && *d.RateLimit.Cost > 0 {
		cost = *d.RateLimit.Cost
	}
	if c.rate == nil {
		return cost
	}
	c.rate.mu.Lock()
	defer c.rate.mu.Unlock()
	c.rate.s.GraphQLQueries++
	c.rate.s.GraphQLPoints += cost
	return cost
}

// noteGraphQLRate records a GraphQL rateLimit { remaining resetAt } result.
func (c *Client) noteGraphQLRate(remaining int, resetAt time.Time) {
	if c.rate == nil {
		return
	}
	c.rate.mu.Lock()
	defer c.rate.mu.Unlock()
	// The same response's headers were noted first. When both report a
	// remaining count, keep the lower one and the earlier reset, so a stale
	// or optimistic body never lets a request dip into Config.Reserve.
	if cur := c.rate.s.GraphQLRemaining; cur < 0 || remaining < cur {
		c.rate.s.GraphQLRemaining = remaining
	}
	if !resetAt.IsZero() {
		if cur := c.rate.s.GraphQLReset; cur.IsZero() || resetAt.Before(cur) {
			c.rate.s.GraphQLReset = resetAt.UTC()
		}
	}
}

// TokenSource supplies the bearer token for a request. Token is called before
// every attempt, so a source may refresh an expiring token. Its errors must
// not contain a token or key.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// WithToken returns a copy of c that authenticates with tok. The copy shares
// the HTTP client, retry settings, clock and logger.
func (c *Client) WithToken(tok string) *Client {
	cp := *c
	cp.token = tok
	cp.tokens = nil
	return &cp
}

// WithTokenSource returns a copy of c that asks ts for the token before every
// request attempt.
func (c *Client) WithTokenSource(ts TokenSource) *Client {
	cp := *c
	cp.token = ""
	cp.tokens = ts
	return &cp
}

// authToken returns the bearer token for the next attempt.
func (c *Client) authToken(ctx context.Context) (string, error) {
	if c.tokens == nil {
		return c.token, nil
	}
	return c.tokens.Token(ctx)
}

// mintPathRe matches the one non-GET REST call gop makes: minting a GitHub App
// installation access token. It changes no repository or organization state.
var mintPathRe = regexp.MustCompile(`^/app/installations/[0-9]+/access_tokens$`)

// checkRequest is the read-only guard. It runs before any request is built,
// so a refused request never leaves the process. Allowed: GET anywhere under
// the API host, POST to the GraphQL endpoint (queries only, see GraphQL), and
// POST /app/installations/{id}/access_tokens. Everything else is an error.
func (c *Client) checkRequest(method string, u *url.URL) error {
	if c.onlyPrefix != "" && !strings.HasPrefix(u.Path, c.onlyPrefix) {
		return fmt.Errorf("collect: refusing %s %s: this client may only call %s*", method, redactedPath(u), c.onlyPrefix)
	}
	if method == http.MethodGet {
		return nil
	}
	if method == http.MethodPost {
		if g, err := url.Parse(c.graphqlURL); err == nil && g.Scheme == u.Scheme && g.Host == u.Host && g.Path == u.Path {
			return nil
		}
		if u.Scheme == c.base.Scheme && u.Host == c.base.Host && strings.HasPrefix(u.Path, c.base.Path+"/") &&
			mintPathRe.MatchString(strings.TrimPrefix(u.Path, c.base.Path)) {
			return nil
		}
	}
	return fmt.Errorf("collect: refusing %s %s: gop is read-only (only GET, GraphQL queries and the GitHub App installation-token POST are allowed)",
		method, redactedPath(u))
}

// NewClient builds a Client from options.
func NewClient(o ClientOptions) (*Client, error) { return newClient(o, true) }

// newClient is NewClient; requireToken is false in GitHub App mode, where
// every request gets its token from a TokenSource.
func newClient(o ClientOptions, requireToken bool) (*Client, error) {
	if requireToken && o.Token == "" {
		return nil, errors.New("collect: token is required")
	}
	if o.BaseURL == "" {
		o.BaseURL = DefaultBaseURL
	}
	base, err := url.Parse(strings.TrimRight(o.BaseURL, "/"))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("collect: invalid base URL %q", o.BaseURL)
	}
	if o.GraphQLURL == "" {
		o.GraphQLURL = base.String() + "/graphql"
	}
	hc := o.HTTPClient
	if hc == nil {
		t := o.Timeout
		if t <= 0 {
			t = defaultTimeout
		}
		hc = &http.Client{Timeout: t}
	}
	hc = withRedirectGuard(hc, base, o.GraphQLURL)
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = defaultMaxAttempts
	}
	if o.MaxWait <= 0 {
		o.MaxWait = defaultMaxWait
	}
	logf := o.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Client{
		base:        base,
		graphqlURL:  o.GraphQLURL,
		token:       o.Token,
		http:        hc,
		maxAttempts: o.MaxAttempts,
		maxWait:     o.MaxWait,
		logf:        logf,
		sleep:       sleepCtx,
		now:         time.Now,
		rate:        newRateTracker(),
		observed:    &observedTracker{},
	}, nil
}

// maxRedirects matches net/http's default redirect limit.
const maxRedirects = 10

// withRedirectGuard returns a copy of hc whose redirects never carry the
// token off the configured API hosts. net/http already drops Authorization
// when a redirect leaves the original domain, but keeps it for a subdomain
// and for an https to http downgrade on the same host; gop strips it for any
// redirect whose scheme and host are not the REST or GraphQL endpoint's. A
// CheckRedirect already set on hc still runs first.
func withRedirectGuard(hc *http.Client, base *url.URL, graphqlURL string) *http.Client {
	allowed := map[string]bool{strings.ToLower(base.Scheme + "://" + base.Host): true}
	if g, err := url.Parse(graphqlURL); err == nil && g.Host != "" {
		allowed[strings.ToLower(g.Scheme+"://"+g.Host)] = true
	}
	prev := hc.CheckRedirect
	cp := *hc
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if prev != nil {
			if err := prev(req, via); err != nil {
				return err
			}
		} else if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if !allowed[strings.ToLower(req.URL.Scheme+"://"+req.URL.Host)] {
			req.Header.Del("Authorization")
		}
		return nil
	}
	return &cp
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// APIError is a non-retryable (or exhausted) HTTP error. It never contains the token.
type APIError struct {
	Method     string
	Path       string
	StatusCode int
	Message    string
	// header holds the response headers, for callers that inspect
	// X-GitHub-SSO or rate-limit headers through ResponseHeader. It is never
	// printed: header values are not part of Error().
	header http.Header
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("github api %s %s: HTTP %d", e.Method, e.Path, e.StatusCode)
	}
	return fmt.Sprintf("github api %s %s: HTTP %d: %s", e.Method, e.Path, e.StatusCode, e.Message)
}

// StatusOf returns the HTTP status of an *APIError in err's chain, or 0.
func StatusOf(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.StatusCode
	}
	return 0
}

// ResponseHeader returns the response headers of an *APIError in err's
// chain, or nil.
func ResponseHeader(err error) http.Header {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.header
	}
	return nil
}

// IsNotFound reports whether err is an HTTP 404.
func IsNotFound(err error) bool { return StatusOf(err) == http.StatusNotFound }

// IsForbidden reports whether err is an HTTP 401 or 403.
func IsForbidden(err error) bool {
	s := StatusOf(err)
	return s == http.StatusForbidden || s == http.StatusUnauthorized
}

// redactedPath returns the request path and query for messages.
func redactedPath(u *url.URL) string {
	if u.RawQuery == "" {
		return u.Path
	}
	return u.Path + "?" + u.RawQuery
}

type response struct {
	status int
	header http.Header
	body   []byte
	// servedAt is the fetch time of a body served from the cache of an
	// interrupted run without a request; zero otherwise.
	servedAt time.Time
}

// do sends one logical request with retries for 5xx, network errors and rate limits.
func (c *Client) do(ctx context.Context, method string, u *url.URL, body []byte) (*response, error) {
	return c.doAccept(ctx, method, u, body, jsonAccept)
}

// jsonAccept is the default media type of every request.
const jsonAccept = "application/vnd.github+json"

// doAccept is do with a custom Accept media type.
func (c *Client) doAccept(ctx context.Context, method string, u *url.URL, body []byte, accept string) (*response, error) {
	if err := c.checkRequest(method, u); err != nil {
		return nil, err
	}
	if c.replay != nil && method == http.MethodGet && !replayBypassed(ctx) {
		return c.replay.get(ctx, c, u, accept)
	}
	if c.memo != nil {
		return c.memoDo(ctx, method, u, body, accept)
	}
	var lastErr error
	lastLimited := false // lastErr is a rate limit
	backoff := time.Second
	var (
		key string      // cache key of the current token
		ent *cacheEntry // cached entry for key, nil when none
	)
	for attempt := 1; attempt <= c.maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if attempt == 1 {
			if err := c.waitPaused(ctx); err != nil {
				return nil, err
			}
		}
		tok, err := c.authToken(ctx)
		if err != nil {
			return nil, fmt.Errorf("github api %s %s: %w", method, redactedPath(u), err)
		}
		if c.cacheable(method) {
			// The key stays the same across attempts and token re-mints: it
			// names the credential, not the token (cacheIdentity).
			if k := cacheKey(method, u, accept, c.cacheIdentity(tok)); k != key {
				key, ent = k, c.cache.load(k)
				if ent != nil && c.cache.resumable(ent) {
					c.cache.count(func(s *CacheStats) { s.Resumed++ })
					c.stats.count(c.endpointFamily(ctx, method, u), func(e *EndpointStat) { e.Resumed++ })
					c.observed.set(ent.FetchedAt)
					r := ent.response()
					r.servedAt = ent.FetchedAt
					return r, nil
				}
			}
		}
		if err := c.beforeSend(ctx, method == http.MethodPost && strings.HasSuffix(u.Path, "/graphql")); err != nil {
			return nil, err
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
		if err != nil {
			return nil, fmt.Errorf("github api %s %s: %w", method, redactedPath(u), err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Accept", accept)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "gop-collector")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if ent != nil {
			if ent.ETag != "" {
				req.Header.Set("If-None-Match", ent.ETag)
			} else if ent.LastModified != "" {
				req.Header.Set("If-Modified-Since", ent.LastModified)
			}
		}
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			c.stats.countResponse(c.endpointFamily(ctx, method, u), attempt, 0)
			// Transport errors (timeouts, resets) are retried. The URL carries no secret.
			lastLimited = false
			lastErr = fmt.Errorf("github api %s %s: transport error: %w", method, redactedPath(u), unwrapURLError(err))
			if attempt < c.maxAttempts {
				if err := c.sleep(ctx, backoff); err != nil {
					return nil, err
				}
				backoff = nextBackoff(backoff)
			}
			continue
		}
		data, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
		_ = resp.Body.Close()
		if rerr != nil {
			c.stats.countResponse(c.endpointFamily(ctx, method, u), attempt, 0)
			lastLimited = false
			lastErr = fmt.Errorf("github api %s %s: reading body: %w", method, redactedPath(u), rerr)
			continue
		}
		c.stats.countResponse(c.endpointFamily(ctx, method, u), attempt, resp.StatusCode)
		r := &response{status: resp.StatusCode, header: resp.Header, body: data}
		c.noteRateHeaders(resp.Header, method == http.MethodPost && strings.HasSuffix(u.Path, "/graphql"))
		c.observed.set(time.Time{})
		if r.status == http.StatusNotModified && ent != nil {
			return c.cacheRevalidated(key, ent), nil
		}
		if r.status >= 200 && r.status < 300 {
			if c.cacheable(method) {
				c.cacheStore(key, u, r)
			}
			return r, nil
		}
		apiErr := &APIError{Method: method, Path: redactedPath(u), StatusCode: r.status, Message: errorMessage(data), header: r.header}
		if wait, limited := c.rateLimitWait(r); limited {
			lastErr, lastLimited = apiErr, true
			if wait > c.maxWait {
				err := fmt.Errorf("%w (rate limited; wait %s exceeds max wait %s)", apiErr, wait.Round(time.Second), c.maxWait)
				if c.budget != nil {
					return nil, fmt.Errorf("%w: %w", c.budget.halt(ErrRateLimited), err)
				}
				return nil, err
			}
			c.pauseFor(wait)
			if attempt < c.maxAttempts {
				c.logf("collect: rate limited on %s, waiting %s", redactedPath(u), wait.Round(time.Second))
				if err := c.waitFor(ctx, wait, "a rate limit to clear"); err != nil {
					return nil, err
				}
			}
			continue
		}
		if r.status >= 500 {
			lastErr, lastLimited = apiErr, false
			if attempt < c.maxAttempts {
				c.logf("collect: HTTP %d on %s, retrying", r.status, redactedPath(u))
				if err := c.sleep(ctx, backoff); err != nil {
					return nil, err
				}
				backoff = nextBackoff(backoff)
			}
			continue
		}
		return nil, apiErr
	}
	if lastLimited && c.budget != nil {
		return nil, fmt.Errorf("%w: gave up after %d attempts: %w", c.budget.halt(ErrRateLimited), c.maxAttempts, lastErr)
	}
	return nil, fmt.Errorf("gave up after %d attempts: %w", c.maxAttempts, lastErr)
}

func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func nextBackoff(d time.Duration) time.Duration {
	d *= 2
	if d > maxBackoff {
		d = maxBackoff
	}
	return d
}

// rateLimitWait detects primary and secondary rate limits and returns how long to wait.
func (c *Client) rateLimitWait(r *response) (time.Duration, bool) {
	if r.status != http.StatusTooManyRequests && r.status != http.StatusForbidden {
		return 0, false
	}
	if ra := r.header.Get("Retry-After"); ra != "" {
		if secs, err := strconv.Atoi(strings.TrimSpace(ra)); err == nil && secs >= 0 {
			return time.Duration(secs) * time.Second, true
		}
		if t, err := http.ParseTime(ra); err == nil {
			return clampWait(t.Sub(c.now())), true
		}
	}
	if r.header.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(r.header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return clampWait(time.Unix(reset, 0).Sub(c.now()) + time.Second), true
		}
		return time.Minute, true
	}
	if r.status == http.StatusTooManyRequests ||
		strings.Contains(strings.ToLower(string(r.body)), "secondary rate limit") {
		// GitHub asks clients to wait at least one minute without a header.
		return time.Minute, true
	}
	return 0, false
}

func clampWait(d time.Duration) time.Duration {
	if d < time.Second {
		return time.Second
	}
	return d
}

func errorMessage(body []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &m) == nil && m.Message != "" {
		return truncate(m.Message, 200)
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// resolve turns an API path ("/orgs/x/repos?type=all") into a URL under BaseURL.
func (c *Client) resolve(path string) (*url.URL, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u, err := url.Parse(c.base.String() + path)
	if err != nil {
		return nil, fmt.Errorf("collect: bad path %q: %w", path, err)
	}
	return u, nil
}

// GetJSON fetches one REST resource and decodes it into out.
func (c *Client) GetJSON(ctx context.Context, path string, out any) error {
	_, err := c.GetJSONHeader(ctx, path, out)
	return err
}

// GetJSONHeader is GetJSON that also returns the response headers. On an
// HTTP error the headers are available through ResponseHeader(err).
func (c *Client) GetJSONHeader(ctx context.Context, path string, out any) (http.Header, error) {
	u, err := c.resolve(path)
	if err != nil {
		return nil, err
	}
	r, err := c.do(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if out != nil {
		if err := json.Unmarshal(r.body, out); err != nil {
			return r.header, fmt.Errorf("github api GET %s: decoding response: %w", redactedPath(u), err)
		}
	}
	return r.header, nil
}

// postJSON sends one JSON POST to a REST path and decodes the response into
// out. checkRequest allows it only for the installation-token mint.
func (c *Client) postJSON(ctx context.Context, path string, in, out any) error {
	u, err := c.resolve(path)
	if err != nil {
		return err
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	r, err := c.do(ctx, http.MethodPost, u, body)
	if err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(r.body, out); err != nil {
			return fmt.Errorf("github api POST %s: decoding response", redactedPath(u))
		}
	}
	return nil
}

// GetRaw fetches one REST resource with the given Accept media type (for
// example application/vnd.github.sha or application/vnd.github.raw) and
// returns the body as is. An empty accept means application/vnd.github+json.
func (c *Client) GetRaw(ctx context.Context, path, accept string) ([]byte, error) {
	u, err := c.resolve(path)
	if err != nil {
		return nil, err
	}
	if accept == "" {
		accept = jsonAccept
	}
	r, err := c.doAccept(ctx, http.MethodGet, u, nil, accept)
	if err != nil {
		return nil, err
	}
	return r.body, nil
}

// GetPages fetches a REST collection, following Link rel="next" headers, and
// calls fn with each page's raw JSON body. Next links must stay on the
// BaseURL's scheme and host so the token is never sent elsewhere.
func (c *Client) GetPages(ctx context.Context, path string, fn func(page []byte) error) error {
	u, err := c.resolve(path)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for u != nil {
		if seen[u.String()] {
			return fmt.Errorf("github api GET %s: pagination loop", redactedPath(u))
		}
		seen[u.String()] = true
		r, err := c.do(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		if err := fn(r.body); err != nil {
			return err
		}
		next := parseLinkNext(r.header.Get("Link"))
		if next == "" {
			return nil
		}
		nu, err := u.Parse(next)
		if err != nil {
			return fmt.Errorf("github api GET %s: bad next link: %w", redactedPath(u), err)
		}
		if nu.Scheme != c.base.Scheme || nu.Host != c.base.Host {
			return fmt.Errorf("github api GET %s: next link points off the API host, refusing to follow", redactedPath(u))
		}
		u = nu
	}
	return nil
}

// parseLinkNext returns the rel="next" target of an RFC 8288 Link header.
func parseLinkNext(h string) string {
	for _, part := range strings.Split(h, ",") {
		segs := strings.Split(part, ";")
		if len(segs) < 2 {
			continue
		}
		target := strings.TrimSpace(segs[0])
		if !strings.HasPrefix(target, "<") || !strings.HasSuffix(target, ">") {
			continue
		}
		for _, p := range segs[1:] {
			p = strings.TrimSpace(p)
			if strings.EqualFold(p, `rel="next"`) || strings.EqualFold(p, "rel=next") {
				return target[1 : len(target)-1]
			}
		}
	}
	return ""
}

// GraphQLError is one entry of a GraphQL "errors" array.
type GraphQLError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Path    []any  `json:"path"`
}

// GraphQLErrors is a list of field-level GraphQL errors returned with partial data.
type GraphQLErrors []GraphQLError

func (e GraphQLErrors) Error() string {
	if len(e) == 0 {
		return "graphql: no errors"
	}
	types := make([]string, 0, len(e))
	for _, x := range e {
		t := x.Type
		if t == "" {
			t = truncate(x.Message, 120)
		}
		types = append(types, t)
	}
	return "graphql errors: " + strings.Join(types, ", ")
}

// HasType reports whether any error has the given type (e.g. "FORBIDDEN").
func (e GraphQLErrors) HasType(t string) bool {
	for _, x := range e {
		if x.Type == t {
			return true
		}
	}
	return false
}

// GraphQL runs a query. Data (possibly partial) is decoded into out; field
// errors are returned as GraphQLErrors alongside a nil error. Transport and
// HTTP failures are returned as error.
func (c *Client) GraphQL(ctx context.Context, query string, vars map[string]any, out any) (GraphQLErrors, error) {
	if isMutation(query) {
		return nil, errors.New("collect: refusing a GraphQL mutation: gop is read-only")
	}
	if p := aliasPlanFrom(ctx); p != nil && c.replay != nil {
		return c.replay.graphql(ctx, c, p, query, vars, out)
	}
	u, err := url.Parse(c.graphqlURL)
	if err != nil {
		return nil, fmt.Errorf("collect: invalid GraphQL URL: %w", err)
	}
	payload, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return nil, err
	}
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors GraphQLErrors   `json:"errors"`
	}
	decode := func() (GraphQLErrors, error) {
		if out != nil && len(env.Data) > 0 && string(env.Data) != "null" {
			if err := json.Unmarshal(env.Data, out); err != nil {
				return env.Errors, fmt.Errorf("graphql: decoding data: %w", err)
			}
		}
		return env.Errors, nil
	}
	key := ""
	if c.gqlRecordable() {
		var ent *cacheEntry
		key, ent, err = c.gqlCacheLookup(ctx, u, payload)
		if err != nil {
			return nil, err
		}
		if ent != nil {
			c.cache.count(func(s *CacheStats) { s.Resumed++ })
			c.stats.count("graphql "+graphQLKind(ctx), func(e *EndpointStat) { e.Resumed++ })
			c.observed.set(ent.FetchedAt)
			if err := json.Unmarshal(ent.Body, &env); err != nil {
				return nil, fmt.Errorf("graphql: decoding a resumed answer: %w", err)
			}
			return decode()
		}
	}
	for attempt := 1; ; attempt++ {
		r, err := c.do(ctx, http.MethodPost, u, payload)
		if err != nil {
			return nil, err
		}
		env.Data, env.Errors = nil, nil
		if err := json.Unmarshal(r.body, &env); err != nil {
			return nil, fmt.Errorf("graphql: decoding response: %w", err)
		}
		if env.Errors.HasType("RATE_LIMITED") && attempt < c.maxAttempts {
			wait, ok := c.rateLimitWait(&response{status: http.StatusTooManyRequests, header: r.header, body: r.body})
			if !ok {
				wait = time.Minute
			}
			if wait > c.maxWait {
				err := fmt.Errorf("graphql: rate limited; wait %s exceeds max wait", wait.Round(time.Second))
				if c.budget != nil {
					return nil, fmt.Errorf("%w: %w", c.budget.halt(ErrRateLimited), err)
				}
				return nil, err
			}
			c.pauseFor(wait)
			c.logf("collect: GraphQL rate limited, waiting %s", wait.Round(time.Second))
			if err := c.waitFor(ctx, wait, "the GraphQL rate limit to clear"); err != nil {
				return nil, err
			}
			c.stats.count("graphql "+graphQLKind(ctx), func(e *EndpointStat) { e.Retries++ })
			continue
		}
		cost := c.noteGraphQLCost(env.Data)
		c.stats.count("graphql "+graphQLKind(ctx), func(e *EndpointStat) { e.GraphQLPoints += cost })
		if key != "" && r.servedAt.IsZero() {
			c.gqlCacheStore(key, u, r.body, env.Data, env.Errors)
		}
		return decode()
	}
}

// isMutation reports whether a GraphQL document's first operation is a mutation
// or subscription. gop only sends queries.
func isMutation(query string) bool {
	q := strings.TrimSpace(query)
	for strings.HasPrefix(q, "#") { // skip comment lines
		_, rest, _ := strings.Cut(q, "\n")
		q = strings.TrimSpace(rest)
	}
	q = strings.ToLower(q)
	return strings.HasPrefix(q, "mutation") || strings.HasPrefix(q, "subscription")
}
