package collect

import (
	"strings"
	"testing"

	"github.com/peleduri/gop/internal/graph"
)

// writerWF is an issue_comment agent anyone can start that saves a cache.
func writerWF(mode, key string) string {
	m := ""
	if mode != "" {
		m = "    cache-mode: " + mode + "\n"
	}
	return `on: issue_comment
permissions: {contents: read}
jobs:
  agent:
    runs-on: ubuntu-latest
` + m + `    steps:
      - uses: anthropics/claude-code-action@v1
        with:
          anthropic_api_key: ${{ secrets.ANTHROPIC_API_KEY }}
          allowed_non_write_users: "*"
      - uses: actions/cache/save@v4
        with:
          path: |
            ~/.claude/projects
            .claude/memory
          key: ` + key + `
`
}

// readerWF is a push job that restores a cache with the given keys.
func readerWF(perms, key, restoreKeys, paths string) string {
	rk := ""
	if restoreKeys != "" {
		rk = "          restore-keys: " + restoreKeys + "\n"
	}
	return `on: push
permissions: ` + perms + `
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/cache@v4
        with:
          path: ` + paths + `
          key: ` + key + `
` + rk + `      - run: make
`
}

const memPaths = "|\n            ~/.claude/projects\n            .claude/memory"

func TestMemoryPoisons(t *testing.T) {
	cases := []struct {
		name           string
		writer, reader string
		ghes           bool
		want           bool
		how            string
		ev             graph.Evidence
	}{
		{name: "run-scoped key restored by prefix", writer: writerWF("write", "mem-${{ github.run_id }}"),
			reader: readerWF("{contents: write}", "mem-${{ github.sha }}", "mem-", memPaths), want: true, how: MatchPrefix, ev: graph.Live},
		{name: "primary key is prefix matched too", writer: writerWF("write-only", "mem-${{ github.run_id }}"),
			reader: readerWF("{contents: write}", "mem-", "", memPaths), want: true, how: MatchPrefix, ev: graph.Live},
		{name: "same static key", writer: writerWF("write", "agent-memory"),
			reader: readerWF("{id-token: write}", "agent-memory", "", memPaths), want: true, how: MatchExact, ev: graph.Live},
		{name: "same expression key: inferred", writer: writerWF("write", "mem-${{ hashFiles('a.lock') }}"),
			reader: readerWF("{contents: write}", "mem-${{ hashFiles('a.lock') }}", "", memPaths), want: true, how: MatchExpression, ev: graph.Inferred},
		{name: "github.ref is the default branch under issue_comment: inferred", writer: writerWF("write", "mem-${{ github.ref }}"),
			reader: readerWF("{contents: write}", "mem-${{ github.ref }}", "", memPaths), want: true, how: MatchExpression, ev: graph.Inferred},
		{name: "GHES with no cache-mode: possible", writer: writerWF("", "mem-${{ github.run_id }}"), ghes: true,
			reader: readerWF("{contents: write}", "mem-x", "mem-", memPaths), want: true, how: MatchPrefix, ev: graph.NotVisible},

		// negatives
		{name: "github.com read-only default", writer: writerWF("", "mem-${{ github.run_id }}"),
			reader: readerWF("{contents: write}", "mem-x", "mem-", memPaths)},
		{name: "cache-mode read", writer: writerWF("read", "mem-${{ github.run_id }}"),
			reader: readerWF("{contents: write}", "mem-x", "mem-", memPaths)},
		{name: "run-scoped key, exact restore only", writer: writerWF("write", "mem-${{ github.run_id }}"),
			reader: readerWF("{contents: write}", "mem-${{ github.run_id }}", "", memPaths)},
		{name: "per-issue key, exact restore of another run's key", writer: writerWF("write", "mem-${{ github.event.issue.number }}"),
			reader: readerWF("{contents: write}", "mem-${{ github.run_id }}", "", memPaths)},
		{name: "different prefix", writer: writerWF("write", "pr-mem-${{ github.run_id }}"),
			reader: readerWF("{contents: write}", "main-mem-x", "main-mem-", memPaths)},
		{name: "different paths: another cache version", writer: writerWF("write", "mem-${{ github.run_id }}"),
			reader: readerWF("{contents: write}", "mem-x", "mem-", ".claude/memory")},
		{name: "read-only consumer", writer: writerWF("write", "mem-${{ github.run_id }}"),
			reader: readerWF("{contents: read}", "mem-x", "mem-", memPaths)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, err := ParseWorkflow([]byte(c.writer))
			if err != nil {
				t.Fatal(err)
			}
			r, err := ParseWorkflow([]byte(c.reader))
			if err != nil {
				t.Fatal(err)
			}
			got := memoryPoisons([]memoryWF{{ID: "workflow:w", F: w}, {ID: "workflow:r", F: r}}, c.ghes)
			if (len(got) > 0) != c.want {
				t.Fatalf("got %+v, want match %v", got, c.want)
			}
			if !c.want {
				return
			}
			p := got[0]
			if p.Reader != "workflow:r" || p.ReaderJob != "build" || p.WriterJob != "agent" || p.How != c.how || p.Ev != c.ev || p.Line < 11 {
				t.Errorf("poison = %+v, want how %s ev %s", p, c.how, c.ev)
			}
		})
	}
}

func TestMemoryPoisonsWriterSide(t *testing.T) {
	reader := readerWF("{contents: write}", "mem-x", "mem-", memPaths)
	cases := []struct{ name, writer string }{
		{"pull_request writes the merge ref's scope", `on: pull_request
jobs:
  agent:
    runs-on: ubuntu-latest
    cache-mode: write
    steps:
      - uses: anthropics/claude-code-action@v1
        with: {allowed_non_write_users: "*"}
      - uses: actions/cache/save@v4
        with: {path: "` + "~/.claude/projects\\n.claude/memory" + `", key: mem-1}
`},
		{"agent keeps the write-access check", `on: issue_comment
jobs:
  agent:
    runs-on: ubuntu-latest
    cache-mode: write
    steps:
      - uses: anthropics/claude-code-action@v1
      - uses: actions/cache/save@v4
        with: {path: "` + "~/.claude/projects\\n.claude/memory" + `", key: mem-1}
`},
		{"the save is in another job", `on: issue_comment
cache-mode: write
jobs:
  agent:
    runs-on: ubuntu-latest
    steps:
      - uses: anthropics/claude-code-action@v1
        with: {allowed_non_write_users: "*"}
  other:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/cache/save@v4
        with: {path: "` + "~/.claude/projects\\n.claude/memory" + `", key: mem-1}
`},
	}
	r, err := ParseWorkflow([]byte(reader))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, err := ParseWorkflow([]byte(c.writer))
			if err != nil {
				t.Fatal(err)
			}
			if got := memoryPoisons([]memoryWF{{ID: "workflow:w", F: w}, {ID: "workflow:r", F: r}}, false); len(got) > 0 {
				t.Errorf("got %+v, want none", got)
			}
		})
	}
}

func TestMemoryPoisonsSelfRead(t *testing.T) {
	src := `on: issue_comment
jobs:
  agent:
    runs-on: ubuntu-latest
    cache-mode: write
    permissions: {contents: write}
    steps:
      - uses: actions/cache@v4
        with:
          path: memory-bank
          key: bank-${{ github.run_id }}
          restore-keys: bank-
      - uses: openai/codex-action@v1
        with:
          openai-api-key: ${{ secrets.OPENAI_API_KEY }}
          allow-users: "*"
`
	f, err := ParseWorkflow([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := memoryPoisons([]memoryWF{{ID: "workflow:w", F: f}}, false)
	if len(got) != 1 || got[0].Reader != "workflow:w" || got[0].How != MatchPrefix || got[0].Ev != graph.Live {
		t.Fatalf("got %+v", got)
	}
}

func TestReadCaches(t *testing.T) {
	f, err := ParseWorkflow([]byte(`on: push
cache-mode: read
jobs:
  a:
    runs-on: ubuntu-latest
    cache-mode: write
    steps:
      - uses: actions/cache@v4
        with: {path: x, key: k, lookup-only: true}
      - uses: actions/cache/restore@v4
        with: {path: x, key: k}
      - uses: actions/cache@v4
        with: {path: x}
  b:
    runs-on: ubuntu-latest
    steps:
      - uses: Actions/Cache/Save@v4
        with: {path: x, key: k}
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Caches) != 3 || !f.Caches[0].Save || f.Caches[0].Restore || f.Caches[1].Save || !f.Caches[1].Restore || !f.Caches[2].Save {
		t.Errorf("caches = %+v", f.Caches)
	}
	if f.cacheModeOf("a") != "write" || f.cacheModeOf("b") != "read" {
		t.Errorf("modes = %q %q", f.cacheModeOf("a"), f.cacheModeOf("b"))
	}
}

func TestMemoryDir(t *testing.T) {
	for p, want := range map[string]string{
		"~/.claude/projects": ".claude", ".claude/memory": ".claude", "${{ github.workspace }}/memory-bank": "memory-bank",
		"~/.codex": ".codex", "AGENTS.md": "AGENTS.md", "notes/memories/x": "memory", "~/.npm": "", "node_modules": "",
		".agentrun/snapshot.json": ".agentrun", "~/.gemini": ".gemini",
	} {
		if got := MemoryDir(p); got != want {
			t.Errorf("MemoryDir(%q) = %q, want %q", p, got, want)
		}
	}
}

// setupAgentWF is an agent anyone can start on the given trigger whose job
// runs a setup action with the given with: block (empty for none).
func setupAgentWF(on, mode, uses, with string) string {
	m := ""
	if mode != "" {
		m = "    cache-mode: " + mode + "\n"
	}
	w := ""
	if with != "" {
		w = "        with: " + with + "\n"
	}
	return `on: ` + on + `
permissions: {contents: read}
jobs:
  agent:
    runs-on: ubuntu-latest
` + m + `    steps:
      - uses: ` + uses + `
` + w + `      - uses: anthropics/claude-code-action@v1
        with:
          anthropic_api_key: ${{ secrets.ANTHROPIC_API_KEY }}
          allowed_non_write_users: "*"
`
}

// releaseWF is a release job on main that holds a write token and runs a
// setup action with the given with: block.
func releaseWF(uses, with string) string {
	w := ""
	if with != "" {
		w = "        with: " + with + "\n"
	}
	return `on:
  push:
    branches: [main]
permissions: {contents: write}
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: ` + uses + `
` + w + `      - run: make release
`
}

func TestMemoryPoisonsSetupActions(t *testing.T) {
	cases := []struct {
		name           string
		writer, reader string
		want           bool
	}{
		{name: "setup-go default cache, pull_request_target with cache-mode write",
			writer: setupAgentWF("pull_request_target", "write", "actions/setup-go@v5", "{go-version: '1.24'}"),
			reader: releaseWF("actions/setup-go@v5", "{go-version: '1.24'}"), want: true},
		{name: "setup-go default cache, issue_comment, SHA ref",
			writer: setupAgentWF("issue_comment", "write", "actions/setup-go@0aaccfd150d50ccaeb58ebd88d36e91967a5f35b", "{go-version: '1.24'}"),
			reader: releaseWF("actions/setup-go@v6", "{go-version: '1.24'}"), want: true},
		{name: "setup-node cache npm",
			writer: setupAgentWF("issue_comment", "write", "actions/setup-node@v4", "{node-version: 22, cache: npm}"),
			reader: releaseWF("actions/setup-node@v4", "{node-version: 20, cache: npm}"), want: true},
		{name: "setup-python cache pip",
			writer: setupAgentWF("workflow_run", "write-only", "actions/setup-python@v5", "{python-version: '3.13', cache: pip}"),
			reader: releaseWF("actions/setup-python@v5", "{python-version: '3.13', cache: pip}"), want: true},
		{name: "setup-java cache gradle",
			writer: setupAgentWF("issue_comment", "write", "actions/setup-java@v4", "{distribution: temurin, java-version: 21, cache: gradle}"),
			reader: releaseWF("actions/setup-java@v4", "{distribution: temurin, java-version: 21, cache: gradle}"), want: true},

		// negatives
		{name: "setup-go default cache in a pull_request workflow: merge ref scope",
			writer: setupAgentWF("pull_request", "write", "actions/setup-go@v5", "{go-version: '1.24'}"),
			reader: releaseWF("actions/setup-go@v5", "{go-version: '1.24'}")},
		{name: "setup-go cache false in the agent job",
			writer: setupAgentWF("issue_comment", "write", "actions/setup-go@v5", "{go-version: '1.24', cache: false}"),
			reader: releaseWF("actions/setup-go@v5", "{go-version: '1.24'}")},
		{name: "setup-go cache false in the release job",
			writer: setupAgentWF("issue_comment", "write", "actions/setup-go@v5", "{go-version: '1.24'}"),
			reader: releaseWF("actions/setup-go@v5", "{go-version: '1.24', cache: false}")},
		{name: "setup-go v3 does not cache by default",
			writer: setupAgentWF("issue_comment", "write", "actions/setup-go@v3", "{go-version: '1.24'}"),
			reader: releaseWF("actions/setup-go@v5", "{go-version: '1.24'}")},
		{name: "github.com read-only default",
			writer: setupAgentWF("issue_comment", "", "actions/setup-go@v5", "{go-version: '1.24'}"),
			reader: releaseWF("actions/setup-go@v5", "{go-version: '1.24'}")},
		{name: "different go versions: different keys",
			writer: setupAgentWF("issue_comment", "write", "actions/setup-go@v5", "{go-version: '1.23'}"),
			reader: releaseWF("actions/setup-go@v5", "{go-version: '1.24'}")},
		{name: "different package managers: another cache version",
			writer: setupAgentWF("issue_comment", "write", "actions/setup-node@v4", "{cache: npm}"),
			reader: releaseWF("actions/setup-node@v4", "{cache: pnpm}")},
		{name: "setup-node without cache input",
			writer: setupAgentWF("issue_comment", "write", "actions/setup-node@v4", "{node-version: 22}"),
			reader: releaseWF("actions/setup-node@v4", "{node-version: 22}")},
		{name: "setup cache never matches an actions/cache step",
			writer: setupAgentWF("issue_comment", "write", "actions/setup-go@v5", "{go-version: '1.24'}"),
			reader: readerWF("{contents: write}", "setup-go-x", "setup-go-", "~/go/pkg/mod")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, err := ParseWorkflow([]byte(c.writer))
			if err != nil {
				t.Fatal(err)
			}
			r, err := ParseWorkflow([]byte(c.reader))
			if err != nil {
				t.Fatal(err)
			}
			got := memoryPoisons([]memoryWF{{ID: "workflow:w", F: w}, {ID: "workflow:r", F: r}}, false)
			var cross []memoryPoison
			for _, p := range got {
				if p.Reader == "workflow:r" {
					cross = append(cross, p)
				}
			}
			if (len(cross) > 0) != c.want {
				t.Fatalf("got %+v, want match %v", got, c.want)
			}
			if !c.want {
				return
			}
			p := cross[0]
			if p.ReaderJob != "build" || p.WriterJob != "agent" || p.How != MatchExpression || p.Ev != graph.Inferred || p.Line != 8 {
				t.Errorf("poison = %+v, want an inferred expression match from line 8", p)
			}
		})
	}
}

func TestReadCachesSetupActions(t *testing.T) {
	f, err := ParseWorkflow([]byte(`on: push
jobs:
  a:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/setup-go@v5
        with: {go-version-file: go.mod, cache-dependency-path: "tools/go.sum"}
      - uses: actions/setup-node@v4
        with: {cache: yarn}
      - uses: actions/setup-python@v5
        with: {python-version: "3.13", cache: poetry}
      - uses: actions/setup-java@v4
        with: {java-version: 21, cache: maven}
      - uses: actions/setup-go@v2
      - uses: actions/setup-python@v5
      - uses: actions/setup-java@v4
        with: {cache: bazel}
      - uses: actions/setup-node@v5
      - uses: actions/setup-node@v5
        with: {package-manager-cache: false}
      - uses: actions/setup-dotnet@v4
        with: {cache: true}
      - uses: ruby/setup-ruby@v1
        with: {bundler-cache: false}
      - uses: gradle/actions/setup-gradle@v4
      - uses: gradle/actions/setup-gradle@v4
        with: {cache-disabled: true}
      - uses: actions/checkout@v4
`))
	if err != nil {
		t.Fatal(err)
	}
	var vias []string
	for _, c := range f.Caches {
		if !c.Save || !c.Restore || c.Job != "a" || c.Line == 0 {
			t.Errorf("cache %+v: want a save and restore in job a with a line", c)
		}
		vias = append(vias, c.Via)
	}
	if want := "actions/setup-go actions/setup-node actions/setup-python actions/setup-java"; strings.Join(vias, " ") != want {
		t.Errorf("vias = %v, want %s", vias, want)
	}
	if k := f.Caches[0].Key; !strings.Contains(k, "file:go.mod") || !strings.Contains(k, "tools/go.sum") {
		t.Errorf("setup-go key = %q", k)
	}
	var gaps []string
	for _, g := range f.CacheGaps {
		gaps = append(gaps, g.Action)
	}
	if want := "actions/setup-java actions/setup-node actions/setup-dotnet gradle/actions/setup-gradle"; strings.Join(gaps, " ") != want {
		t.Errorf("gaps = %v, want %s", gaps, want)
	}
}

func TestMemoryGaps(t *testing.T) {
	f, err := ParseWorkflow([]byte(setupAgentWF("issue_comment", "write", "actions/setup-dotnet@v4", "{cache: true}")))
	if err != nil {
		t.Fatal(err)
	}
	if got := memoryGaps(f, false); len(got) != 1 || got[0] != "actions/setup-dotnet" {
		t.Errorf("gaps = %v", got)
	}
	// github.com's read-only default: the agent job cannot save
	f, err = ParseWorkflow([]byte(setupAgentWF("issue_comment", "", "actions/setup-dotnet@v4", "{cache: true}")))
	if err != nil {
		t.Fatal(err)
	}
	if got := memoryGaps(f, false); len(got) != 0 {
		t.Errorf("gaps = %v, want none", got)
	}
	if got := memoryGaps(f, true); len(got) != 1 {
		t.Errorf("GHES gaps = %v, want one", got)
	}
}

// TestSetupCacheMemoryGraph collects the acme fixture with a public
// acme-app/docs whose comment agent caches Go modules through setup-go's
// default cache and whose release job on main restores them with a write
// token, plus an agent whose setup-dotnet cache gop does not model.
func TestSetupCacheMemoryGraph(t *testing.T) {
	ix := collectWith(t, func(f *fakeGitHub) {
		setVisibility(t, f, "acme-app", "docs", "public")
		f.extraWorkflows["acme-app/docs/go-agent.yml"] = setupAgentWF("issue_comment", "write", "actions/setup-go@v5", "{go-version: '1.24'}")
		f.extraWorkflows["acme-app/docs/release.yml"] = releaseWF("actions/setup-go@v5", "{go-version: '1.24'}")
		f.extraWorkflows["acme-app/docs/dotnet-agent.yml"] = setupAgentWF("issue_comment", "write", "actions/setup-dotnet@v4", "{cache: true}")
	})
	const (
		agentWF   = "workflow:acme-app/docs/.github/workflows/go-agent.yml"
		releaseID = "workflow:acme-app/docs/.github/workflows/release.yml"
		dotnetWF  = "workflow:acme-app/docs/.github/workflows/dotnet-agent.yml"
	)
	n := ix.node(t, agentWF)
	for k, v := range map[string]string{
		graph.AttrAgentMemoryStore: graph.MemoryStoreCache, graph.AttrAgentMemoryReaders: agentWF + "," + releaseID,
		graph.AttrAgentMemoryTriggers: "issue_comment", graph.AttrAgentMemoryPaths: "$(go env GOCACHE),$(go env GOMODCACHE)",
		graph.AttrAgentMemoryMatch: MatchExpression, graph.AttrAgentMemoryLine: "8",
	} {
		if n.Attrs[k] != v {
			t.Errorf("%s = %q, want %q", k, n.Attrs[k], v)
		}
	}
	if !graph.AgentMemoryPoisoned(n) || n.AttrEvidence[graph.AttrAgentMemoryReaders] != graph.Inferred {
		t.Errorf("memory evidence = %v", n.AttrEvidence)
	}
	if d := ix.node(t, dotnetWF); d.Attrs[graph.AttrAgentMemoryReaders] != "" {
		t.Errorf("dotnet agent attrs = %v", d.Attrs)
	}
	found := false
	for _, c := range ix.g.Coverage {
		if c.Fact == "agent_memory_setup_cache" {
			if c.Scope != dotnetWF || !strings.Contains(c.Reason, "actions/setup-dotnet") {
				t.Errorf("coverage = %+v", c)
			}
			found = true
		}
	}
	if !found {
		t.Error("no coverage entry for the setup-dotnet cache")
	}
}
