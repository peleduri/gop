<p><img src="brand/logo/gop-logo.svg" alt="gop" height="48"></p>

# gop

**Which AI agents and people can make code run where.**

gop reads a GitHub Enterprise read-only and shows which AI agents and people can make code run where, with evidence per hop and fixes ranked.

It finds the AI coding agent in CI that anyone on the internet can start with a comment while it holds a write token and secrets, and the Action that members of one org can push to and that runs in another org's workflows with that org's OIDC trust. Every hop names its evidence level, and the fixes are ranked by how much confirmed reach each removes. The name comes from GitHub Enterprise Org Posture.

[![ci](https://github.com/peleduri/gop/actions/workflows/ci.yml/badge.svg)](https://github.com/peleduri/gop/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/peleduri/gop/badge)](https://scorecard.dev/viewer/?uri=github.com/peleduri/gop)
[![Go Report Card](https://goreportcard.com/badge/github.com/peleduri/gop)](https://goreportcard.com/report/github.com/peleduri/gop)
[![License](https://img.shields.io/github/license/peleduri/gop)](LICENSE)
[![Release](https://img.shields.io/github/v/release/peleduri/gop?include_prereleases&sort=semver)](https://github.com/peleduri/gop/releases)
[![Site](https://img.shields.io/badge/site-demo%20report-3a46c9)](https://peleduri.github.io/gop/)

[![The gop HTML report for the synthetic demo enterprise: a critical-exposure verdict, a funnel from the workflows that look like an AI agent down to the confirmed agent paths in dangerous mode, confirmed reach figures, then ranked fixes with the share of confirmed reach each removes](docs/assets/report-light.png)](https://peleduri.github.io/gop/)

**[Site and live demo report](https://peleduri.github.io/gop/)** · [Quickstart](docs/quickstart.md) · [Docs](docs/) · [AI agents in CI guide](docs/agents-in-ci.md) · [Agent skill](skills/gop/README.md) · [How gop compares](docs/compare.md) · [Support](SUPPORT.md)

## Try it in 60 seconds

No token, no network, synthetic data:

```sh
go install github.com/peleduri/gop/cmd/gop@latest   # or brew, a signed archive, a container: see docs/install.md
gop report --demo --out report.html                 # then open report.html
gop report --demo --out - --format md               # or read it in the terminal
```

Then your own enterprise, with a read-only token ([Quickstart](docs/quickstart.md) has the token and GitHub App setup in the fewest steps):

```sh
export GITHUB_TOKEN=...                              # classic token of an enterprise owner: read:enterprise, read:org, repo
gop doctor  --enterprise acme                        # preflight: scopes, SSO gaps, rate limit, time estimate, what will be not_visible
gop collect --enterprise acme --out graph.json       # read-only
gop report  --graph graph.json --out report.html
```

### What you'll see

- **A verdict** in one sentence: which AI agents and people can make code run where, and the single change that removes the most confirmed reach.
- **AI agents in CI:** workflows that run a coding agent, who can start each one (including people without push access), what untrusted text reaches its prompt, and what its token, secrets and tools let it do.
- **Agent paths:** the same agents drawn as a path you can step through, from who can start the agent to the last thing it reaches, with each agent in a dangerous mode (approvals or sandbox turned off) marked, and toggles that show where a fix cuts the path.
- **Cross-org reach:** members of one org who can push to an Action that runs in other orgs' workflows, including Actions nested inside composite Actions and SHA pins that still run a mutable ref.
- **Suggested fixes** ranked by the share of confirmed reach each removes, with the exact change (`gop fix-plan` prints the steps).
- **Confirmed vs possible:** every hop is `live`, `inferred`, `audit`, `supplied` or `not_visible`. A hop the token could not see makes a path *possible*, never "no path".
- **Every path, hop by hop**, with the API each fact came from.

### Read-only, local, never phones home

- gop sends only GET requests and GraphQL queries to the GitHub API; its client refuses anything else before sending it (the one exception: GitHub App mode mints read-only installation tokens).
- No telemetry, no account, no server. graph.json and the report stay on your disk (mode `0600`).
- Ask your AI agent over MCP (`gop serve`), use the CLI, or run the GitHub Action. Details in [Security and privacy](#security-and-privacy).

## How it works

gop is read-only. It joins org settings (default repository permission, 2FA, SSO), push access, workflows and the Actions they consume, including Actions nested inside composite Actions, and follows reach across org boundaries: members of one org push to a shared Action, and that Action runs inside another org's workflows with that org's secrets, OIDC trust and runners. You query the graph from an AI agent over MCP, from the CLI, or from a GitHub Action that builds an HTML report.

## 10-second demo

Real output from the synthetic enterprise in [`testdata/acme/graph.json`](testdata/acme/graph.json), trimmed where marked `...`:

```console
$ gop paths --graph testdata/acme/graph.json --from members:acme-actions
members:acme-actions has confirmed paths to 29 nodes; 0 more possible

Confirmed (every hop live, inferred, audit or supplied) (29):
  ...
  members:acme-actions -> oidc:acme-app/web  [confirmed]
      members:acme-actions =[CAN_PUSH, inferred]=> repo:acme-actions/deploy  source: rest:/orgs/{org}
      repo:acme-actions/deploy =[RESOLVES_TO (reversed), live]=> action:acme-actions/deploy@main  source: contents:.github/workflows
      action:acme-actions/deploy@main =[USES (reversed), live]=> workflow:acme-app/web/.github/workflows/ci.yml  source: contents:.github/workflows
      workflow:acme-app/web/.github/workflows/ci.yml =[EXECUTES_WITH, live]=> oidc:acme-app/web  source: contents:.github/workflows
  ...

$ gop report --graph testdata/acme/graph.json --out - --format md
> Members of acme-actions can push code that runs in 12 repos across 2 orgs (confirmed), including 1 cloud OIDC trust, 1 secret scope, 1 self-hosted runner pool.
>
> Pin acme-actions/deploy@main to a commit SHA in every workflow that uses it to remove 75% of confirmed reach.
...
| # | Fix | Confirmed pairs removed | Cumulative removed |
|---:|---|---:|---:|
| 1 | Pin acme-actions/deploy@main to a commit SHA in every workflow that uses it | 18 | 75% |
| 2 | Lower the default repository permission of acme-actions to read | 3 | 88% |
| 3 | Pin acme-actions/deploy@v1 to a commit SHA in every workflow that uses it | 1 | 92% |
...

$ gop who --graph testdata/acme/graph.json --target secret:acme-legacy/old-api
0 principals can control secret:acme-legacy/old-api (confirmed); 1 more possible through a not visible hop

Possible (at least one hop not visible) (1):
  members:acme-legacy -> secret:acme-legacy/old-api  [possible: a hop is not visible]
      members:acme-legacy =[CAN_PUSH, not visible]=> repo:acme-legacy/old-api  source: rest:/orgs/{org}
      ...
```

The last answer is the point of the tool: the token could not read acme-legacy's repositories, so gop reports a *possible* path, not "no path".

To record the demo GIF yourself with [vhs](https://github.com/charmbracelet/vhs): `vhs docs/demo.tape` (no token: `gop doctor`, then the demo report's verdict, AI agents section and fixes; it writes `docs/assets/demo.gif`).

## The nested-action trap

In the demo fixture, pinning `deploy@main` is the right first fix. Change one detail and it stops working. In the collector's end-to-end fixture ([`internal/collect/testdata`](internal/collect/testdata)), `acme-actions/deploy` is a composite Action whose first step is `uses: acme-actions/setup@main`:

1. Members of acme-actions (default permission Write) can push to `acme-actions/setup`.
2. `setup@main` runs inside every `deploy`, including in acme-secure, which pins `deploy` to a full commit SHA.
3. Pinning `acme-actions/deploy@main` to a SHA removes **0** of the acme-actions members' confirmed (principal, repo) pairs: whoever controls `setup` still controls every `deploy` consumer. (It does cut reach for bob and erin, whose direct grants cover `deploy` only, and for the `platform` team and its child team `platform-oncall`, whose grant covers `deploy` only.)
4. gop's fix planner picks pinning `deploy@main` first (23 of 64 confirmed pairs, 36%), because of those direct and team grants, then **lowering acme-actions' default permission to read** (12 more pairs), the only fix that cuts the members' reach. The rest comes from org owners and other direct and team grants, which neither fix touches.
5. Reproduce it: `go test ./internal/collect -run TestEndToEndAcme -v`.

gop counts a SHA pin as blocking a path only when the whole nested chain under it is immutable.

`gop demo` plants the same trap: `acme-secure/signer` pins `acme-actions/release` to a SHA, but `release` calls `acme-actions/setup@main`. `gop demo | gop report --graph - --out - --format md` lists it under "Pinned, still reachable", and `what_if` pinning `deploy@main` leaves that path in place.

## Why gop

Good tools already cover GitHub security. Most of them answer "is this repo or org configured well?" or "is this workflow file safe?". gop answers a different question: across every org in the enterprise, **who can make code run where, and through which hops?**

| | Checks | Scope | Output | Examples |
|---|---|---|---|---|
| Posture checklists | Org and repo settings against best practice | One repo or one org at a time | Pass/fail findings | [OpenSSF Scorecard](https://github.com/ossf/scorecard), [Legitify](https://github.com/Legit-Labs/legitify), ghqr, gitsec |
| Workflow linters | Dangerous patterns in workflow files: injection, `pull_request_target`, unpinned refs, broad permissions | Workflow files | Findings per file and line | [zizmor](https://github.com/zizmorcore/zizmor), [poutine](https://github.com/boostsecurityio/poutine), [actionlint](https://github.com/rhysd/actionlint) |
| Offensive tooling | What an attacker holding a token can exploit: runners, pwn requests, secrets | What one token can reach | Attack paths for red teams | [Gato-X](https://github.com/AdnaneKhan/gato-x) |
| **gop** | Who can push code that ends up running in which repo's CI, with which secrets, OIDC trusts and runners | The whole enterprise, across orgs and nested Actions | A graph with evidence on every hop, confirmed vs possible reach, and the fewest changes that remove the most reach | |

A longer, sourced comparison, including where each of those tools is better than gop, is in [docs/compare.md](docs/compare.md).

Use them together. A linter tells you a workflow is unsafe; Scorecard tells you a repo lacks branch protection; gop tells you that the members of another org can change what that workflow runs. gop does not lint workflow contents for injection, and it is not an exploitation tool.

## Try it without a token

`gop demo` writes a synthetic enterprise (`acme`, orgs `acme-*`, users `alice`, `bob`, `carol`, `dave`, `erin`, `user-NNN`) with no token and no network. It plants the cross-org `acme-actions/deploy@main` path, a SHA-pinned consumer that is safe, a SHA-pinned composite action that is not (it calls `acme-actions/setup@main` inside), one hop the token cannot see in `acme-legacy`, a self-hosted runner, an AI agent anyone can start by commenting, three accounts that own most orgs (grouped by cause, with a `reduce_owners` fix), an AI approve + self-merge chain that lands code on `acme-app/web` without human review, branch protection notes on the top paths, and an AI agent in dangerous mode on `acme-app/api` (`claude-code-action@main` with `--dangerously-skip-permissions`, started by anyone's comment, merging to `main` with no human and reaching a production AWS role through a supplied trust), next to a safer `codex --full-auto` agent only maintainers can start.

```sh
go install github.com/peleduri/gop/cmd/gop@latest
gop demo | gop report --graph - --out - --format md   # the headline, fixes, and "Pinning is not enough"
claude mcp add gop -- gop serve --demo                # then ask: who can make code run in acme-app/web?
```

`gop demo [--size small|medium|large|xl] [--seed N] [--out graph.json]` writes the graph (stdout by default); `small` is 7 orgs and about 65 repos, `medium` about 1,000, `large` about 10,000. `xl` is the extra-large enterprise shape for scale testing: 40 orgs, about 15,000 repos, about 11,000 workflows, about 250 AI agent workflows (mixed kinds, some anyone can start, some in dangerous mode) and about 6,500 coverage entries, most of them per-repo gaps on the third of the orgs the token does not own. The same size and seed give a byte-identical file. `gop serve --demo` and `gop report --demo` build the small graph in memory. Demo graphs say so: the enterprise node carries `demo=true`, every `source_api` starts with `demo:` (the one supplied cloud trust edge uses `supplied:demo/...`), and every MCP summary and report title starts with `[demo data]`.

## Quick start

```sh
go install github.com/peleduri/gop/cmd/gop@latest                  # or Homebrew / a signed release, see Install
GITHUB_TOKEN=... gop collect --enterprise acme --out graph.json     # read-only, see "Token and permissions"
gop report --graph graph.json --out report.html                     # or ask your agent, below
```

No enterprise handy? Every read command works on the fixture: `--graph testdata/acme/graph.json`.

`gop report --demo --out report.html` builds the HTML report from the synthetic demo graph: the verdict, the fixes that remove the most confirmed reach, the top risks, what gop could not see and every path hop by hop ([docs/report.md](docs/report.md)).

### Install in your AI assistant

gop is an MCP server (`gop serve --graph graph.json`, stdio, every tool read-only) plus an agent skill. Collect a graph first, then:

| Assistant | One step |
|---|---|
| **Claude Code** | `/plugin marketplace add peleduri/gop` then `/plugin install gop@gop`: the server and the skill; it asks for your graph.json path |
| **Claude Desktop** | Download `gop_<version>_<os>_<arch>.mcpb` (releases after v0.6.0) from the [latest release](https://github.com/peleduri/gop/releases/latest) and open it; it bundles gop and asks for your graph.json |
| **Cursor** | [Add gop to Cursor](https://cursor.com/link/mcp/install?name=gop&config=eyJjb21tYW5kIjoiZ29wIiwiYXJncyI6WyJzZXJ2ZSIsIi0tZ3JhcGgiLCIke3VzZXJIb21lfS9nb3AvZ3JhcGguanNvbiJdfQ%3D%3D) (reads `~/gop/graph.json`) or [try it on the demo graph](https://cursor.com/link/mcp/install?name=gop-demo&config=eyJjb21tYW5kIjoiZ29wIiwiYXJncyI6WyJzZXJ2ZSIsIi0tZGVtbyJdfQ%3D%3D) |
| **Codex** | `codex mcp add gop -- gop serve --graph /path/to/graph.json`; skill: `codex plugin marketplace add peleduri/gop` then `codex plugin add gop@gop` |
| **VS Code** | `gop mcp-config --client vscode --graph graph.json` prints `.vscode/mcp.json` |
| **Other MCP clients** | `io.github.peleduri/gop` in the [official MCP Registry](https://registry.modelcontextprotocol.io) (container image or `.mcpb`), published on each stable release after v0.6.0 |

Claude Code without the plugin: `claude mcp add gop -- gop serve --graph /path/to/graph.json`. `gop mcp-config --client claude|codex|cursor|cursor-link|vscode --graph graph.json` prints each client's config with the absolute path filled in. Every client except Claude Desktop and the container needs `gop` on its `PATH`. Use an absolute path, and keep the graph out of shared or synced folders. Details, the skill on its own and the sources for each format: [docs/mcp-clients.md](docs/mcp-clients.md).

Agent skill: [skills/gop](skills/gop/README.md) gives Claude Code, Codex, Cursor and other skill-aware agents the triage flow (coverage and `check_answerable` before any claim) and reports every finding as confirmed, needs validation or rejected.

Then ask: "Who can make code run in acme-app/web?", "What happens if we pin acme-actions/deploy@main to a SHA?", or "What couldn't the token see?"

### MCP tools

Every tool is annotated read-only, and every answer keeps confirmed and possible reach apart.

| Tool | Answers |
|---|---|
| `who_can_reach` | Which principals can make code run in a target repo, workflow, action, secret scope, OIDC trust or runner pool, with one shortest path each. |
| `who_can_read` | Who can read a repo's code: anyone (public), enterprise members (internal), org members, people and teams with push or more, and GitHub Apps with contents access, each App with its owner class (in-house, vendor, personally owned). `kind=app` lists only the Apps. |
| `blast_radius` | Everything one principal (an org's members, a user, a team, an app) can make code run in, with a score. |
| `paths` | The concrete hops from a principal, optionally to one target, each with its edge kind, evidence level and API source. |
| `top_risks` | Principals ranked by confirmed blast radius. Principals whose confirmed reach is the same set of targets share one row that lists every member (for example the owners of one org); principals whose reach comes mostly through the same cause (owning many orgs, one team) and overlaps by 90% share a row with the range of their reach. |
| `what_if` | Reach before and after hypothetical fixes: `pin_ref` (pin an action to a SHA), `lower_default_perm` (set an org's default permission to read or none), `restrict_token` (set a workflow's `GITHUB_TOKEN` to `contents: read`), `harden_trigger` (stop a workflow from running attacker-controlled code on its risky triggers) or `reduce_owners` (remove standing org ownership from accounts that own 5 or more orgs, keeping at least 2 owners per org). |
| `suggest_fixes` | A greedy plan: the fixes that remove the most confirmed (principal, repo) pairs, with the cumulative percentage. |
| `fix_plan` | Concrete change steps for one fix (`fix`, or `suggestion_rank` from `suggest_fixes`): every workflow line to edit with a one-line diff, or the org setting with its REST call as text. gop never runs the steps. |
| `explain` | Why an edge exists: evidence, `source_api`, `observed_at` and attributes, the `rule` of an `inferred` edge, and `age_days` and `stale` of an `audit` edge. |
| `coverage` | What the token could not see, and the access that would make it visible. |
| `agent_models` | The AI agent workflows by the model provider (`anthropic`, `aws-bedrock`, `gcp-vertex`, `custom-endpoint`, ...) and model they call, inferred from the workflow text: which agents call provider X, run model Y, or call a public API with a long-lived key (`direct_key`). |
| `check_answerable` | Before an answer is trusted: whether gop could see the facts a query tool's answer about a subject depends on (`yes`, `partial` for a lower bound, or `no`), with each missing fact, its scope and the access that fixes it. Deterministic; the server instructions ask agents to call it before giving a security conclusion. Required facts per question: [docs/mcp-clients.md](docs/mcp-clients.md#check-before-you-answer). |
| `diff` | What changed since a baseline snapshot (`gop serve --graph new.json --baseline old.json`): new and removed paths, settings, edges, score deltas and coverage, filterable by principal and target kind. Same report as `gop diff --format json`; lost visibility is never reported as a fix. |

### MCP resources and prompts

Resources give an agent cheap context before its first tool call:

| Resource | Contents |
|---|---|
| `gop://graph/summary` | Enterprise, `collected_at`, age in hours, schema, node and edge counts by kind, evidence mix (live, inferred, audit, not_visible), orgs with `default_perm`, `two_factor` and `sso`, and the top 5 principals by confirmed score (JSON). |
| `gop://graph/coverage` | The `coverage` tool's answer (JSON). |
| `gop://graph/schema` | Node ID conventions and edge semantics: [docs/schema.md](docs/schema.md) (Markdown). |
| `gop://node/{+id}` | One node with its in and out edges, e.g. `gop://node/repo:acme-app/web` (JSON; the ID may be raw or percent-encoded). |

Prompts start a guided flow: `triage_enterprise` (optional `focus`: `oidc`, `secrets`, `runners` or `all`), `review_action` (`action`, e.g. `action:acme-actions/deploy@main`) and `explain_path` (`from`, `to`). Each keeps confirmed and possible apart and never reports a not-visible fact as off. When the snapshot is more than 7 days old, the summary and every prompt say "snapshot is N days old".

### CLI

```
gop collect --enterprise <slug> --out graph.json [--orgs a,b] [--app-id N --app-key-file PATH [--parallel N]] [--oidc-trust <files>] [--cache-dir DIR [--resume] [--incremental [--full-every DAYS]]] [--max-requests N] [--reserve N] [--priority a,b] [--stats-out stats.json] [--verbose] [--advisories <zip|dir> | --advisories-live]
gop enrich  --graph graph.json [--oidc-trust <file|dir>[,...]] [--cartography export.json] [--poutine report.json] [--advisories <zip|dir> | --advisories-live] --out graph2.json
gop advisories update [--out PATH]
gop doctor  --enterprise <slug> [--github-url URL] [--orgs a,b] [--format text|json] [--app-id N --app-key-file PATH [--parallel N]]
gop demo    [--size small|medium|large|xl] [--seed N] [--out graph.json] [--indent]
gop serve   --graph graph.json | --demo  [--baseline old.json]
gop report  --graph graph.json | --demo  --out report.html [--format html|md|json] [--top N] [--rows N] [--previous old.json]
gop paths   --graph graph.json --from <principal> [--to <node>]
gop who     --graph graph.json --target <node>
gop validate --graph graph.json [--format text|json] [--stats]
gop redact  --graph graph.json --out shareable.json [--salt-file key] [--keep-attr k1,k2] [--map-out mapping.json]
gop diff    OLD.json NEW.json [--format text|json|markdown] [--fail-on confirmed-increase|any-new-path]
gop fix-plan --graph graph.json --pin <action> | --lower-default-perm <org> [--to read|none] | --restrict-token <workflow> | --harden-trigger <workflow> [--format text|markdown|json]
gop what-if --graph graph.json | --demo  [--pin <action>]... [--lower-default-perm <org>]... [--to read|none] [--restrict-token <workflow>]... [--harden-trigger <workflow>]... [--reduce-owners N] [--top N] [--limit N] [--format text|markdown|json]
gop sarif   --graph graph.json --out gop.sarif | --split-by-repo DIR [--top N] [--min-severity low|medium|high|critical] [--include-possible]
gop pin     --action <owner/repo@ref> [--graph graph.json [--repo owner/repo] [--offline]] [--github-url URL] [--format diff|text|json]
gop export  --format cypher graph.json [--out gop.cypher] [--github-url URL]
gop export  --format sql graph.json [graph2.json ...] [--out gop.sql]
gop mcp-config --client claude|codex|cursor|cursor-link|vscode --graph graph.json
gop version
```

`gop fix-plan` turns a fix into a checklist: for `--pin action:acme-actions/deploy@main`, every workflow and nested action that uses the ref, sorted by repo and file, with the line and a one-line diff when the graph has line attributes; for `--lower-default-perm org:acme-actions`, the setting with its UI path and REST call, and the repos where members lose push; for `--restrict-token workflow:acme-app/web/.github/workflows/ci.yml`, where to set `permissions: contents: read` (a top-level block when the jobs take the repo's default, the listed jobs when the file grants write); for `--harden-trigger workflow:acme-app/docs/.github/workflows/preview.yml`, the job and line of each head checkout or script injection, with the change to make. Markdown output pastes into a ticket. gop never runs the steps or calls write APIs.

`gop what-if` re-scores the graph with one or more fixes applied together, before you plan any of them. It takes the `fix-plan` flags, in any mix (`--pin`, `--lower-default-perm`, `--restrict-token` and `--harden-trigger` may each be given more than once), and prints the confirmed and possible (principal, repo) pairs before and after, the paths that disappear (confirmed to gone, confirmed to possible, possible to gone; terminal impact first, `--limit` of them, 0 for all) and the `--top` principals that still have reach, each with its most telling remaining path. For example, `gop what-if --demo --reduce-owners 5 --pin action:acme-actions/deploy@main`. The numbers are the MCP `what_if` tool's: both call the same function. `--format json` is stable for scripts. Nothing is changed.

`gop pin --action acme-actions/deploy@main` resolves the ref to its commit SHA with one read-only call (`GET /repos/{owner}/{repo}/commits/{ref}`), says whether the ref is a tag or a branch (tags can move too), and prints the replacement `uses:` value. With `--graph`, it also fetches each consuming workflow file (read-only) and prints a unified diff per file that applies with `git apply`; use `--repo acme-app/web` to get one repo's part, then `gop pin ... --repo acme-app/web | git apply` in that checkout. `--offline` skips the file reads and prints the one-line hunks `fix-plan` shows. It warns when the action itself uses mutable refs, since pinning the outer ref does not close those. The token comes from `GITHUB_TOKEN` (or `GH_TOKEN`); gop pin sends only GET requests and writes to stdout only. To keep pins current afterwards, use Dependabot or Renovate.

`gop advisories update` downloads the [OSV](https://osv.dev) GitHub Actions advisories into the user cache dir. `gop collect` and `gop enrich --advisories` then mark action refs whose version an advisory lists as affected (a hijacked tag, for example), and every path through one ranks first in `top_risks`, the report, SARIF and `fix-plan`. The check is offline by default (`--advisories-live` asks the OSV API instead) and is skipped, with a coverage entry, when there is no data. See [docs/advisories.md](docs/advisories.md).

`gop sarif` writes one SARIF 2.1.0 result per fixable edge for code-scanning style triage: `GOP001` for each `uses:` line of a mutable action ref that principals outside the consuming org can change (with the file and line), `GOP002` for an org whose default permission gives members push, `GOP003` (ranked first) for each `uses:` line of an action version with a known advisory. `--split-by-repo DIR` writes one file per repo. SARIF lists attack paths, so uploading it to code scanning shows them to everyone with alert access on the repo: gop never uploads it, and [docs/sarif.md](docs/sarif.md) explains the trade-off.
`gop redact` makes a graph safe to attach to a bug report. Every org, repo, user, team, action, workflow file, secret name, runner label, environment and cloud name becomes a stable synthetic name (`acme-org-03`, `acme-org-03/repo-012`, `user-007`, `.github/workflows/wf-004.yml`; SHAs become other 40-hex strings, tags `v1.N`, branches `branch-N`), member, IP allow list and observed role-use (`times_used`) counts are bucketed and timestamps, including `last_used`, shift by one offset. Structure, evidence and the attrs reach depends on are kept, so reach and scores are the same as on the real graph. Attr keys gop does not define are dropped unless `--keep-attr` names them. Names come from HMAC-SHA256 under the salt: `--salt-file` gives the same names on every run, and without it each run uses a random salt. Before writing, it checks that no original name of 3 or more characters appears in the output and fails, writing nothing, if one does. `--map-out` writes the real-to-synthetic mapping to a local file: keep it, never share it. Regenerate a report from the redacted graph instead of redacting report.html.

`gop diff` compares two snapshots and reports posture drift: new and removed paths, setting changes, score deltas and coverage gaps. Facts the newer token cannot see are reported as lost visibility, never as removed. See [docs/drift.md](docs/drift.md). `gop report --graph new.json --previous old.json` opens the HTML report with the same changes as a "What changed" banner; [docs/report.md](docs/report.md) describes the report, the banner and its accessibility checks.

`gop export --format cypher graph.json > gop.cypher` writes an idempotent Neo4j script that loads gop's nodes, edges and computed reach next to [Cartography](https://github.com/cartography-cncf/cartography) data, linked to its GitHub repo, org and AWS role nodes. See [docs/cartography.md](docs/cartography.md#export-gop-to-neo4j).

`gop export --format sql graph.json --out gop.sql` writes the graph, its computed reach and its ranked findings (top risks and fix candidates) as a SQL script for SQLite or DuckDB (`sqlite3 gop.db < gop.sql`), for questions that count and group, BI tools and text-to-SQL tools. Several graphs load as several runs, so trends work; loading a run again replaces it. The file lists attack paths: keep it private. See [docs/sql.md](docs/sql.md) for the schema and example queries.

`--graph -` reads the graph from stdin for `report`, `paths` and `who`. Node IDs look like `members:acme-actions`, `identity:bob`, `repo:acme-app/web`, `action:acme-actions/deploy@main`, `oidc:acme-app/web`. An unknown ID returns suggestions.

## No half truths

Every node and edge in the graph carries an evidence level:

| Evidence | Meaning |
|---|---|
| `live` | Read from current state through the GitHub API. |
| `inferred` | Derived from other observed facts by a documented rule, named in the edge's `rule` attribute. Members' push access from an org's default permission (`default_perm`) and an org owner's admin access to every repo (`org_owner`) are inferred: gop read the setting, not each repo's permission list. Counts as confirmed; double-check these hops first. |
| `audit` | Read from the enterprise audit log. Retention is bounded, so it may be stale or incomplete: an audit fact older than half the recorded retention (90 days by default) counts as `not_visible`, and paths through it are marked stale. The schema and engine support it; the collector does not read the audit log yet (planned). |
| `supplied` | Read from a file you supplied (a cloud OIDC trust policy, see [Paths out of GitHub](#paths-out-of-github)). gop did not observe it live. |
| `not_visible` | The token cannot read this fact. The hop is **unknown, not absent**. |

gop never turns "couldn't see" into "off". A path with any `not_visible` hop is **possible** reach and is never counted in headline numbers, scores or fix suggestions. A path where every hop is `live`, `inferred`, (recent) `audit` or `supplied` is **confirmed**; a path with a `supplied` hop is flagged and every summary of it names the file. The `coverage` list says what was missing and the access that would close the gap, for example "org owner on acme-legacy (SSO enforced: join through the identity provider first)".

How the engine reasons, briefly: push access controls a repo; a repo controls the workflows defined in it and every Action it hosts on a mutable ref (a branch, a tag, or a ref gop could not classify: it never assumes a pin it did not see); an Action controls every workflow and composite Action that uses it; a controlled workflow runs in its repo's CI with that workflow's secrets, OIDC token and runners. Running CI in a repo is counted as reach, not as push access to it. The rules are documented at the top of [`internal/graph/reach.go`](internal/graph/reach.go).

## Paths out of GitHub

An OIDC token is only half the story: what matters is the cloud role it turns into. Export your cloud trust configuration and give it to gop:

```sh
aws iam get-role --role-name deploy > trust/aws/deploy.json
gcloud iam workload-identity-pools providers describe github --workload-identity-pool=github \
  --location=global --project=acme-prod --format=json > trust/gcp/provider.json
az ad app federated-credential list --id <app-id> > trust/azure/web.json

gop enrich --graph graph.json --oidc-trust ./trust/ --out graph2.json
# or in one step: gop collect ... --oidc-trust ./trust/
```

`gop enrich` is offline: no token, no cloud API call. It matches each trust's `sub` and other claim conditions (AWS `StringEquals`/`StringLike`, GCP attribute conditions, Azure subjects and claims matching expressions) against what every workflow's token can carry, and adds `workflow -CAN_ASSUME-> cloud:<provider>:<role>`. Then:

```
$ gop who --graph graph2.json --target cloud:aws:arn:aws:iam::111111111111:role/deploy
2 principals can control cloud:aws:arn:aws:iam::111111111111:role/deploy (confirmed); 0 more possible
through a not visible hop (cloud hop from supplied trust file trust/aws/deploy.json, not read from the cloud)
  members:acme-actions -> cloud:aws:arn:aws:iam::111111111111:role/deploy  [confirmed]
      members:acme-actions =[CAN_PUSH, live]=> repo:acme-actions/deploy
      repo:acme-actions/deploy =[RESOLVES_TO (reversed), live]=> action:acme-actions/deploy@main
      action:acme-actions/deploy@main =[USES (reversed), live]=> workflow:acme-app/web/.github/workflows/release.yml
      workflow:acme-app/web/.github/workflows/release.yml =[CAN_ASSUME, supplied file]=> cloud:aws:arn:aws:iam::111111111111:role/deploy
```

Members of acme-actions can push code that assumes `role/deploy` in AWS account 111111111111, because `release.yml` runs in the `prod` environment that the role trusts (`repo:acme-app/web:environment:prod`) and uses an action they can push to.

Works with Cartography: if you run [Cartography](https://github.com/cartography-cncf/cartography), run the shipped query [`docs/cartography/oidc-trusts.cypher`](docs/cartography/oidc-trusts.cypher) and pass the export with `gop enrich --cartography export.json` instead of exporting trust files by hand (AWS only). Roles CloudTrail saw a repo assume are marked `observed_use` on the matching edge. See [docs/cartography.md](docs/cartography.md).

AI coding agents in CI: `gop collect` finds workflows that run an AI coding agent (`claude-code-action`, the Codex action and CLI, the Copilot coding agent, AI reviewers, agent CLIs in `run:` steps), records who can start each one, what untrusted text reaches its prompt, and what its token, secrets and tools give it. An agent that people without push access can start while it holds write, secrets or OIDC ranks first after advisories (`agent_exposed`), gets its own report section and SARIF rule `GOP004`. See [docs/agents-in-ci.md](docs/agents-in-ci.md).

Works with poutine: run [poutine](https://github.com/boostsecurityio/poutine) with `--format json` and pass the report with `gop enrich --poutine report.json`. Each finding marks its workflow with `poutine_rules` and `poutine_severity`, and a principal whose confirmed reach includes a workflow with an injection finding ranks first in `top_risks` and the report: "possible trigger path" becomes "confirmed injectable path". gop never runs poutine; unmatched findings are listed in coverage. See [docs/poutine.md](docs/poutine.md).

Routes findings to teams: each repo gets an owning team from a mapping file (`gop enrich --owners owners.csv`), a repository custom property (`gop collect --owner-property team`, one request per 100 repos) or its CODEOWNERS default rule, first match wins and never a guess. SARIF results, `gop summary --names` and the HTML report carry it, and the Issues view filters by it. See [docs/owners.md](docs/owners.md).

The evidence caveat: the cloud hop comes from your file, not from the cloud. gop counts it as confirmed because you assert the file is what is deployed, but it carries evidence `supplied`, `Path.Supplied` is set, and every summary, report and MCP answer says "cloud hop from supplied trust file <file>, not read from the cloud". A stale export gives stale answers.

When gop cannot decide a match, the edge is `not_visible` with a `reason` (possible reach), never dropped and never confirmed: a branch- or tag-scoped `sub` (gop does not read workflow triggers), an environment set by an expression, a condition it could not parse, a claim only known at run time, or a workflow that may have id-token jobs both with and without an environment. A trust with no `sub` condition matches every workflow that can mint a token, and its `cloud_target` carries the warning `no_sub_condition`. An `oidc` node that no supplied trust matches gets a `cloud_trust` coverage entry. gop assumes the default `sub` format; a `sub` pattern that names the repository in another format (a custom sub template) is possible, not dropped. The token's audience is not checked: the workflow chooses it. What the role can do once assumed is out of scope.

Scoring: each cloud role a principal reaches adds 13 to its blast radius score. The full formula (`internal/graph/score.go`) is `1×repos + 0.5×workflows + 2×orgs + 3×runners + 5×secrets + 8×oidc + 13×cloud roles`, multiplied by 1.5 for each weak control of the principal's org (2FA not required, SSO not enforced). Confirmed and possible reach are scored separately; only confirmed counts in the headline.

## What gop collects today

- Enterprise orgs, default repository permission, 2FA and SSO policy, and org settings: member repo creation, visibility changes, repo deletion, private forks, IP allow lists.
- Org membership counts and the repositories of each org.
- `CAN_PUSH` from an org's members to every repo in that org when the default repository permission is Write or Admin.
- `identity:` nodes for licensed users with `MEMBER_OF` their orgs, and `CAN_PUSH` from org owners (every repo in the org), direct collaborators and outside collaborators with push (including custom repository roles). When a repo's collaborators can't be listed, license-listed repo grants become `not_visible` (possible) edges.
- `CAN_PUSH` from installed GitHub Apps with `contents: write` (`identity:<slug>[bot]`, from `GET /orgs/{org}/installations`, org owner token): every repo of the org when installed on all repositories (inferred), possible only when installed on selected repositories, whose list an org token cannot read. `workflows: write` is noted on the edge.
- App reach: which GitHub Apps can read or write each repo's code. Each installed App's owner (`GET /apps/{slug}`) classifies it as built in-house (owned by the enterprise or one of its orgs), vendor (another organization) or personally owned (a user account: whoever holds its private key gets the access). `CAN_READ` edges from apps with contents read or write: live to the org when installed on all repositories (every repo, including ones moved in later), live to each selected repository when the token can list them (`GET /user/installations/{id}/repositories`, token mode only), otherwise `not_visible` (possible) with coverage; in App mode selected lists are always `not_visible`. Suspended installations get no edges. The report's App reach section counts per org the apps that can read and write all code by owner class, and `gop who --read [--apps] --target repo:OWNER/NAME` (MCP `who_can_read`) answers who can read one repo: people and teams with push or more, org members, and apps. `CAN_READ` never changes reach or scores.
- `team:` nodes with nested teams (`MEMBER_OF` the parent team), direct team members (`MEMBER_OF` the team), and `CAN_PUSH` from each team repository grant with push. Members of a child team reach the parent's repos through the nesting. A non-owner token can't see secret teams; that gap is recorded in coverage.
- Workflow files: the Actions and reusable workflows they use, `id-token: write`, secrets and self-hosted runners. Composite Actions and reusable workflows are expanded recursively at the referenced ref.
- The Actions access setting of each private or internal repo that hosts a referenced Action. A workflow in another org can only use the Action when the setting allows it; when the setting can't be read (it needs repo admin), cross-org paths through the Action are possible, not confirmed.
- Branch protection and rulesets: the effective default-branch protection of each repo (classic protection plus repo, org and enterprise rulesets, with bypass actors), and protection of the branches that mutable Action refs point at. A protected ref narrows who can change what runs; who can bypass it gets a `ref_bypass` edge. See [docs/schema.md](docs/schema.md).
- AI coding agents in CI: workflows that run a known agent action or CLI, who can start each one, what untrusted text reaches its prompt and what its token, secrets and tools give it ([docs/agents-in-ci.md](docs/agents-in-ci.md)).
- Deployment environment protection rules (required reviewers, wait timer, branch policy, custom rules) as conditions on the secrets and OIDC edges behind an environment. A path through a required-reviewer environment is marked gated and weighted lower, not removed ([docs/schema.md](docs/schema.md#environment-protection)).
- Known compromised Actions from OSV GitHub Actions advisories (`gop advisories update`, [docs/advisories.md](docs/advisories.md)) and Actions pinned by `.github/workflows/actions.lock` ([docs/actions-lock.md](docs/actions-lock.md)).

What gop does with it, beyond reach: top risks grouped by cause (for example standing org ownership), org ownership concentration, ranked fixes including `reduce_owners`, a redesigned HTML report that opens with a verdict ([docs/report.md](docs/report.md)), and drift between two snapshots with `gop diff` ([docs/drift.md](docs/drift.md)).

Refreshing some orgs: `gop collect --enterprise acme --orgs acme-actions --merge-into graph.json --out graph2.json` re-collects only those orgs into an existing graph (library: `collect.Config.MergeInto` with `Orgs`, or `collect.Merge`), so cross-org paths survive without a full run. Their facts and coverage are replaced and every other org's are kept; the result is validated before it is written, and a stopped run writes a partial merged graph. The merged graph mixes observation times: `org_collected_at` records when each org was last read, and `explain` shows each edge's `observed_at`. Both graphs must come from the same enterprise, host and token mode. Run `gop enrich` again after a merge: cloud trust edges of re-collected workflows are kept, but their coverage is not.

Not collected yet (planned): GitHub App grants, org-level custom roles, enterprise teams, and audit log facts.
Not collected yet (planned): org-level custom roles, enterprise teams, audit log facts and environment protection rules.

GitHub Enterprise Server: `gop collect --github-url https://github.acme.example` (or `GOP_GITHUB_URL`) reads `/api/v3` and `/api/graphql` on that host and leaves the APIs its version lacks `not_visible`. See [docs/ghes.md](docs/ghes.md).

## Install

```sh
brew install peleduri/tap/gop                         # Homebrew (tap coming soon, see docs/install.md)
go install github.com/peleduri/gop/cmd/gop@latest     # from source
gh extension install peleduri/gh-gop                  # as `gh gop`, reusing your gh login (coming soon, see docs/install.md)
# or a signed archive from Releases: https://github.com/peleduri/gop/releases
```

Release archives are signed keyless with cosign and ship with SPDX SBOMs and SLSA build provenance. Checksum, signature and provenance steps, plus a "verify what you run" checklist, are in [docs/install.md](docs/install.md).

## Token and permissions

gop only reads, and it takes the token only from `GITHUB_TOKEN` (or `GH_TOKEN`), never as a flag; in GitHub App mode it takes the App ID and private key instead (below). Use a classic token from an **enterprise owner** with these scopes, or the equivalent read permissions on a GitHub App:

| Scope | Used for | If missing |
|---|---|---|
| `read:enterprise` | Enterprise ownerInfo: org list, enterprise-level default permissions, 2FA and SSO policy, membership | Enterprise settings are `not_visible`; orgs come from `--orgs`, or are discovered only where the token is a member (`GET /user/orgs`) or installed (`GET /installation/repositories`) |
| `read:org` | Org settings, repositories, IP allow lists | That org's settings and `CAN_PUSH` edges are `not_visible` |
| `repo` | Workflow and action file contents in private and internal repositories (`USES`, `EXECUTES_WITH` edges) | Workflows in those repos are `not_visible`, so cross-org paths through them are unknown |
| `read:audit_log` | Facts that only the audit log records (planned, not used yet) | No `audit` evidence |

Under SAML SSO enforcement the token must also be authorized for each org.

Before a long first collection, run `GITHUB_TOKEN=... gop doctor --enterprise acme`. In a handful of read-only requests it reports the token kind and mode (below), missing or broader-than-needed scopes, a classic token with no expiry, orgs where the token is not authorized for SSO, orgs the token does not own (the org facts collect will record as `not_visible` there; for such an org doctor prints the repo count as a lower bound, "at least N visible to this token", or `unknown` when it sees none, because neither the enterprise GraphQL `totalCount` nor `GET /orgs/{org}` returns the real total to a token that is not an org owner; only an owned org gets an exact count), the remaining REST and GraphQL budget, an estimate of requests (REST requests, GraphQL queries and the GraphQL points they cost) and minutes for `collect` (with a recommendation to use GitHub App mode, and its expected time, when the token-mode estimate is above 3 hours or 2 rate-limit resets), and what will come out `not_visible`, each with the fix. It never prints the token. Exit 0 all pass, 1 any fail, 3 warnings only. The token kind comes from GitHub's documented prefixes (`ghp_`, `github_pat_`, `ghs_`, ...); fine-grained and installation-token permissions are not exposed in headers, so doctor cannot check them. In App mode (`gop doctor --app-id N --app-key-file PATH`) doctor lists the App's installations, flags each `--orgs` entry without one, checks that every granted permission is `read` and that the App has each permission collect requests, mints one read-only token per org to probe it, and predicts what App mode leaves `not_visible`.

### Token modes

| Mode | What gop sees |
|---|---|
| (a) Enterprise-owner token, run locally | Full enterprise settings plus every org and repo the owner can see. **The intended mode.** |
| (b) GitHub App, one read-only installation token per org | gop signs an App JWT, lists the App's installations and mints an installation token per org (`POST /app/installations/{id}/access_tokens`, read permissions only: the one non-GET REST call gop makes, which changes no repository or org state). Each org's requests carry that org's token, so one run covers every installed org and cross-org paths still join. Enterprise APIs are not called: enterprise ownerInfo settings, SSO state, the enterprise org list and consumed licenses are `not_visible` (members come from each org's members API). Settings the org API returns (`GET /orgs/{org}`: default permission, 2FA, repo creation, private forks) stay `live`. A `uses:` owner outside the installed orgs gets `in_enterprise=unknown`. An `--orgs` entry without an installation is `not_visible` with coverage "install the App on X with read-only permissions"; a missing App permission gives coverage naming it. Run it with `gop collect --enterprise acme --out graph.json --app-id 123456 --app-key-file app.pem`, or set `GOP_APP_ID` and `GOP_APP_PRIVATE_KEY` (the PEM contents); App credentials and `GITHUB_TOKEN` are mutually exclusive. The key is read once, held in memory and never logged or written, and gop warns when the key file's mode is wider than `0600`; in CI it is itself a high-value credential. Grant the App read-only permissions: repository Metadata, Contents, Administration and Actions, and organization Members and Administration. Creating and installing the App is a manual step: see [docs/github-app-token.md](docs/github-app-token.md). Without App credentials, a single installation token passed as the token still works for its one org. |
| (c) A repository's `GITHUB_TOKEN` | One repository only. gop is not useful in this mode. |

### Rate limits

A token gets 5,000 REST requests per hour (GitHub Apps scale with installation size). Large enterprises take a while to collect with one token: it reads one request at a time, retries transient errors and waits out rate limits. In GitHub App mode each org installation has its own hourly budget, so `gop collect` reads `--parallel N` orgs at once (default 4, at most 16), each on its own installation token, and a rate limit pauses only the installation that hit it; the graph is identical at any `--parallel` (see [docs/github-app-token.md](docs/github-app-token.md#large-enterprises-one-rate-limit-budget-per-org)). When a token-mode collect would take more than 3 hours or more than 2 rate-limit resets, `gop doctor` recommends App mode and estimates its time. Workflow and action files, default-branch protection, direct collaborators, team repositories and members, and deployment environment listings are read in batched GraphQL queries (25 repositories or teams per query by default, halved automatically when GitHub reports a query too expensive), so they do not cost one REST request per file, per repository or per team; a repository or team the batch cannot read falls back to REST, with the same result. While it runs, `gop collect` prints a progress line to stderr at most every 5 seconds (and when a phase starts) with the phase and its position (`phase 5/16 workflows 1200/3000 repos`; in the repos phase also the repositories of the org being read), an ETA, the remaining REST and GraphQL budget and the GraphQL points spent so far (in App mode, the budgets of the installations closest to running out). The ETA counts the requests left from each phase's units and the requests per unit seen so far, at the rate the run has sent them, plus a wait for every rate-limit reset the budget (minus `--reserve`) runs out before them; phases that have not started yet are rough guesses until they do. While it waits for a rate limit (`--reserve`, a primary or a secondary limit) it logs a line at least every minute with the time left, the phase position and the ETA, so a waiting run never looks hung. In token mode, once the orgs are listed it logs the `gop doctor` estimate of the run, and above the doctor threshold (3 hours or 2 rate-limit resets) recommends GitHub App mode with its expected time; the run goes on. Repositories the token cannot fully read (for example collaborators it cannot list) are not logged one by one: at the end of each org it prints one line such as `org acme-actions: collaborators not visible on 27 repos (HTTP 404: 26, HTTP 403: 1); see coverage`, and the details are in the graph's coverage. `--verbose` (or `GOP_VERBOSE=1`) logs every repository. With `--cache-dir DIR` (off by default) gop keeps REST responses on disk and revalidates them on the next run with conditional requests, which GitHub does not count against the primary rate limit when the answer is `304 Not Modified`; add `--resume` to continue an interrupted collection of the same enterprise and orgs without re-requesting what it already fetched, GraphQL queries included (their answers are recorded in the directory and reused only by `--resume`). The directory holds API responses as sensitive as graph.json: delete it after use and never commit it (see [docs/threat-model.md](docs/threat-model.md)).

A collection that stops early still writes the graph it has. On Ctrl-C or SIGTERM, when `--max-requests N` requests have gone out, when the rate limit runs out with a reset further away than gop waits, or when `--reserve` cannot be kept, `gop collect` writes the graph so far with `"partial": true` and `partial_reason`, exits 3, and records everything it did not read as not visible, with a coverage entry per org and collection phase (`phase:repos`, `phase:workflows`, ...; reason `not collected: run stopped`). `gop validate` warns that the graph is partial, the report opens with a banner and MCP summaries start with `[partial graph]`. With `--cache-dir`, re-running the same command with `--resume` completes it. Orgs are collected in priority order, so a budgeted or interrupted run covers what matters most: `--priority a,b` first, in that order, then the rest by member count, largest first (each phase walks the orgs in this order). `--reserve N` keeps N requests of the hourly budget (REST requests, GraphQL points) unspent for other jobs on the same token: when the last response says N or fewer remain, gop waits for the reset instead of spending them, and stops with a partial graph when it cannot wait (no reset time, or more than an hour away).

At the end of every run, complete or partial, `gop collect` prints where its requests went: a table of the 15 endpoint families with the most requests (path templates such as `GET /repos/{owner}/{repo}/environments`, and GraphQL query kinds such as `graphql collaborators`), with requests sent, 2xx, 304 (revalidated from `--cache-dir`), reused (resumed from the cache or replayed), errors, retries and GraphQL points. `--stats-out stats.json` writes the full table as JSON, with errors by status. It holds templates only: no owner, repository, file name, query string or token. `gop doctor --format json` breaks its estimate down by the same families (`estimate.endpoints`), so an estimate and a run can be compared.

## Running in GitHub Actions: token risk

The Action (`uses: peleduri/gop/action@<sha>`) downloads a release, verifies the keyless cosign signature on its `checksums.txt` against gop's release workflow and the archive's checksum, runs `gop collect` and `gop report`, and uploads both files as an artifact. On a runner without cosign (GitHub-hosted runners have none) it first installs a pinned cosign with `sigstore/cosign-installer`. If the signature cannot be verified the step fails; `verify-signature: "false"` turns the check off for a runner that cannot reach GitHub releases or Sigstore. A Windows ARM64 runner needs cosign on `PATH`: the installer has no Windows ARM64 build.

It runs on Linux, macOS and Windows runners (x64 and ARM64). Every step uses `shell: bash`: GitHub-hosted Windows runners have Git Bash; a self-hosted Windows runner needs Git for Windows (bash, `sha256sum`, `unzip`) and `gh` on `PATH`. Setting up the GitHub App (permissions, installation, where to keep the key, per-org tokens and the coverage you get) is in [docs/github-app-token.md](docs/github-app-token.md).

```yaml
permissions:
  contents: read
jobs:
  posture:
    runs-on: ubuntu-latest
    steps:
      - uses: peleduri/gop/action@<full-commit-sha> # vX.Y.Z
        with:
          version: vX.Y.Z # the gop release the pinned SHA belongs to
          enterprise: acme
          app-id: ${{ vars.GOP_APP_ID }}
          app-private-key: ${{ secrets.GOP_APP_PRIVATE_KEY }}
          retention-days: 1
```

With `app-id` and `app-private-key` set, the Action runs gop in App mode (mode b): one read-only installation token per org the App is installed on, so a single run covers every installed org. The Action masks every line of the key and passes it only to `gop collect`. Without them it uses `token`, for example a token from a create-app-token step.

Read this before you set it up:

- **Prefer a read-only GitHub App** (App mode, or an installation token minted per run) over a PAT. An enterprise-owner PAT stored in Actions secrets creates exactly the high-value CI path gop reports: anyone who can change a workflow in that repository can use it.
- With App tokens, enterprise settings and any org the App is not installed in show as `not_visible` in the report (mode b above). The App private key in secrets is a high-value credential; keep it in a dedicated private repository with restricted workflow edit access.
- **Artifacts are readable by anyone with read access to the repository.** graph.json and report.html are an attack map. Run the Action only in a **private** repository, and keep `retention-days` at 1 (the default).
- For full coverage, run gop locally with an enterprise-owner token (mode a) instead.
- **Set `version` next to the pinned SHA.** Pinning the Action's commit does not pin the gop binary it downloads: `version` defaults to `latest`, so every run would install whatever the newest release is. That binary is the process that receives the App key or token, so pin both to the same release.

### Large enterprises: a weekly full run, daily incremental runs and a cache

Tens of orgs and thousands of repositories do not fit one plain run. The Action's `cache-dir`, `incremental`, `full-every`, `parallel`, `max-requests`, `reserve` and `report-format` inputs give a scheduled recipe: a weekly full collection, daily incremental runs from a cache restored with `actions/cache`, a collection that stops before the job timeout and resumes on the next run, and runner sizes for each enterprise size. [docs/large-enterprises.md](docs/large-enterprises.md) has the copy-paste workflow and the measured runtime and cost table.

### Fail the job when confirmed reach grows

A scheduled run nobody reads catches nothing. With `fail-on-reach-increase: "true"`, the Action compares this run's graph with the `gop-posture` artifact (or the name in `baseline-artifact`) of the newest previous successful `push`, `schedule` or `workflow_dispatch` run of the same workflow on the default branch of this repository (never a pull request run, so a fork branch named like the default branch cannot become the baseline), using `gop diff --fail-on confirmed-increase`. When confirmed (principal, repo) pairs grew, for example a new unpinned ref or a raised default permission, the job fails after the artifact upload, so the normal Actions failure notification reaches you and the artifact is kept. The run's `report.html` then opens with what changed since the baseline.

```yaml
on:
  schedule:
    - cron: "17 3 * * *"
permissions:
  contents: read
  actions: read # list previous runs and download their artifact
jobs:
  posture:
    runs-on: ubuntu-latest
    steps:
      - uses: peleduri/gop/action@<full-commit-sha> # vX.Y.Z
        with:
          version: vX.Y.Z # the gop release the pinned SHA belongs to
          enterprise: acme
          app-id: ${{ vars.GOP_APP_ID }}
          app-private-key: ${{ secrets.GOP_APP_PRIVATE_KEY }}
          fail-on-reach-increase: "true"
          retention-days: 2 # at least the schedule interval, or the baseline is gone
```

- The diff stays private: `diff.md` and `diff.json` (and `diff-stderr.txt`, when `gop diff` printed anything) go only into the artifact. The log and the step summary never name nodes; the summary gets one line, "confirmed reach increased; see artifact". No PR comments, issues or annotations.
- With no previous artifact (first run, or it expired) the gate logs "no baseline, skipping" and passes. If `gop diff` cannot compare the graphs (a different enterprise, a major schema change), the job fails after the upload, with the error in `diff-stderr.txt`.
- The gate needs `actions: read`. With the input off (the default) the Action makes no extra calls and needs no extra permissions.

### gop Cloud (optional, not live yet)

`cloud: "true"` with a `cloud-url` makes the Action POST a small summary (`gop summary`: counts, coverage and the top findings as hash IDs, at most 64 KB) authenticated with a GitHub OIDC token; the workflow needs `permissions: id-token: write`. graph.json, the report, names, logins and tokens are never sent. Off by default. [docs/cloud.md](docs/cloud.md) lists every field.
- **Retention trade-off.** The baseline is the previous run's artifact, so it must outlive the schedule interval: with the default `retention-days: 1` and a weekly schedule, every run finds no baseline and the gate never fires. Set `retention-days` to at least the interval (2 for a nightly run, to absorb delays). Longer retention keeps the attack map readable for longer by anyone with read access to the repository, so keep the interval short rather than the retention long.
- A failed run is not successful, so the next run still compares against the last good baseline and stays red until the reach goes back down. To accept the new state, run the workflow once with the gate off (for example through a `workflow_dispatch` input).

## Security and privacy

- **Read-only.** gop makes no write calls to GitHub. The API client refuses every non-GET REST request and every GraphQL mutation before sending it; the only allowlisted exception is GitHub App mode minting a read-only installation token, which changes no repository or org state.
- **No telemetry.** gop sends nothing anywhere except read requests to the GitHub API. The one opt-in exception is the Action's `cloud` input, which sends only the summary listed in [docs/cloud.md](docs/cloud.md).
- **Data stays local.** graph.json and the report are written to your disk with file mode 0600. Treat them as sensitive and never commit them.
- **MCP answers go to your agent.** When you connect `gop serve` to an agent, its answers flow to that agent and to whichever model provider it uses. gop itself sends nothing anywhere.

See [docs/threat-model.md](docs/threat-model.md) and [docs/schema.md](docs/schema.md). Report vulnerabilities through [SECURITY.md](SECURITY.md).

## Architecture

![gop collect writes graph.json; the engine reads it and serves the MCP server, the CLI and the HTML report](docs/assets/architecture.svg)

`gop collect` writes one JSON document (`gop.graph/v2`, [schema](docs/schema.md), [JSON Schema](schema/gop.graph.v2.schema.json); check a file with `gop validate`; v1 graphs still load). Everything else reads that file: the engine indexes it once and answers reach, scoring, what-if and fix-planning queries for the MCP server, the CLI and the report. The fix planner is a budgeted greedy over grouped fixes, not an exact min-cut, and it never suggests a fix whose edges are all `not_visible`.

Contributors: [docs/architecture.md](docs/architecture.md) has the package map, the data flow, the control-graph rules and the invariants to keep.

## Roadmap

The direction, without dates, is in [ROADMAP.md](ROADMAP.md): collection that scales to large enterprises, better AI agent detection, more of the control graph (App push grants, audit log evidence) and distribution. Shipped items move to [What gop collects today](#what-gop-collects-today) and [CHANGELOG.md](CHANGELOG.md).
The direction, without dates, is in [ROADMAP.md](ROADMAP.md): collection that scales to large enterprises, better AI agent detection, more of the control graph (audit log evidence, environment protection rules) and distribution. Shipped items move to [What gop collects today](#what-gop-collects-today) and [CHANGELOG.md](CHANGELOG.md).

## Community

- [GOVERNANCE.md](GOVERNANCE.md): how decisions are made and how maintainers are added or removed.
- [MAINTAINERS.md](MAINTAINERS.md): who maintains gop, and how to become a maintainer.
- [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md): gop follows the CNCF Code of Conduct.
- [ADOPTERS.md](ADOPTERS.md): using gop? Add yourself.
- [ROADMAP.md](ROADMAP.md): where the project is heading.
- [docs/cncf.md](docs/cncf.md): readiness for a possible CNCF Sandbox application (gop is not a CNCF project).

## Contributing

Issues and PRs are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) first (it includes the contributor ladder): commits need a DCO sign-off, and all fixtures, examples and issues use synthetic names only (`acme`, `acme-actions`, `acme-app`). Never paste a real graph.json anywhere. Report security issues through [SECURITY.md](SECURITY.md). Changes are tracked in [CHANGELOG.md](CHANGELOG.md). Name, voice, colors, logo and graph styles follow [BRAND.md](BRAND.md).

## Status

Alpha. The graph schema (`gop.graph/v2`) and CLI flags may change before v1.0.

## License

[Apache-2.0](LICENSE)
