# Which AI agents and people can make code run where.

gop report: enterprise **acme**, collected 2026-11-20T12:00:00Z

**AI agents and bots:** 5 non-human actors; none can merge to a default branch without a human.

> identity:bob can push code that runs in 9 repos across 3 orgs (confirmed), including 1 cloud OIDC trust, 2 secret scopes, 1 self-hosted runner pool. 1 repo more possible through facts gop could not see.
>
> Pin acme-actions/deploy@main to a commit SHA in every workflow that uses it to remove 26% of confirmed reach.
>
> Pinning is not enough: 1 action pinned to a commit SHA still runs a mutable ref that someone can push to.

**AI agents in CI:** From 5 workflows that look like an AI agent to 2 confirmed agent paths in dangerous mode to fix first.

| # | Stage | Workflows | Left the funnel |
|---:|---|---:|---|
| 1 | look like an AI agent (name-only matches included) | 5 |  |
| 2 | run a known agent action or CLI | 4 | −1: name-only matches: listed, never ranked |
| 3 | ▲ can be started by people without push access | 2 | −2: need push access, an allow list, or run read-only from a fork |
| 4 | ▲ of those, the agent holds write, secrets or OIDC | 2 |  |
| 5 | ▲ confirmed end-to-end agent paths | 2 |  |
| 6 | ▲ run in dangerous mode (approvals or sandbox off) | 2 |  |

**Also:** bots merge with no human: 0 confirmed, 0 possible; action refs with a known advisory: 0 affected, 0 unknown, 12 total; orgs gop could see: 1 fully, 4 partly.

Confirmed (✓) means every hop was read live (✓), inferred (≈) from other observed facts by a documented rule, or read from a recent audit log entry (↺). Possible (?) means at least one hop is not visible to the token: unknown, not absent.

## Issues

3 issues where facts gop read combine into a path to act on: 2 critical, 1 high, 0 medium. 3 confirmed, 0 possible; the two are never added up.

| # | Severity | Issue | Risk factors | Evidence | Where | Fix |
|---:|---|---|---|---|---|---|
| 1 | critical | Outsiders can start an AI agent holding a write token and secrets, in dangerous mode | Outsiders can start, Dangerous mode, Prompt injection, Write token, Secrets | ✓ confirmed | acme-actions/setup/.github/workflows/codex-review.yml (workflow in acme-actions) | Restrict who can start it: the agent has no actor check of its own, so move it off pull\_request\_target, check the actor's repository permission in a step before the agent runs, or require approval for outside contributors (an environment with required reviewers). |
| 2 | critical | Outsiders can start an AI agent holding a write token and secrets, in dangerous mode | Outsiders can start, Dangerous mode, Write token, Secrets | ✓ confirmed | acme-app/docs/.github/workflows/claude.yml (workflow in acme-app) | Restrict who can start it: remove allowed\_non\_write\_users / allow-users (or allowed\_bots) so the action's write-access check applies, or move it off issue\_comment, or require approval for outside contributors (an environment with required reviewers). |
| 3 | high | SHA-pinned action still runs a mutable ref and reaches OIDC, secrets and self-hosted runners | Mutable ref, Secrets, OIDC, Self-hosted runner | ✓ confirmed | acme-actions/deploy@0123456789abcdef0123456789abcdef01234567 (action in acme-actions) | Pin acme-actions/setup@main to a commit SHA inside acme-actions/deploy@0123456789abcdef0123456789abcdef01234567, or replace the action. |

## Top risks

| Principal | Confirmed repos | Orgs | OIDC | Secrets | Runners | Possible | Score |
|---|---:|---:|---:|---:|---:|---:|---:|
| identity:bob | 9 | 3 | 1 | 2 | 1 | 1 repo | 60.8 |
| members:acme-legacy | 3 | 2 | 0 | 1 | 0 | 1 repo | 19.5 |
| identity:carol | 3 | 2 | 0 | 1 | 0 | 0 repos | 13.0 |
| members:acme-app | 1 | 1 | 0 | 1 | 0 | 0 repos | 12.8 |
| external:anyone | 1 | 1 | 0 | 1 | 0 | 0 repos | 11.0 |
| members:acme-secure | 1 | 1 | 0 | 1 | 0 | 0 repos | 8.5 |
| identity:alice | 13 | 3 | 2 | 3 | 1 | 0 repos + 1 impact | 141.8 |
| members:acme-actions | 9 | 3 | 1 | 2 | 1 | 0 repos | 93.4 |
| 2 principals (team:acme-actions/platform): team:acme-actions/platform, team:acme-actions/platform-oncall | 7 | 2 | 1 | 1 | 1 | 0 repos | 68.6 |
| identity:acme-ai-reviewer\[bot\] | 10 | 1 | 2 | 2 | 1 | 0 repos + 1 impact | 49.0 |

- identity:bob can start 1 exposed AI agent workflow without push access (see AI agents in CI).
- members:acme-legacy can start 1 exposed AI agent workflow without push access (see AI agents in CI).
- identity:carol can start 1 exposed AI agent workflow without push access (see AI agents in CI).
- members:acme-app can start 1 exposed AI agent workflow without push access (see AI agents in CI).
- external:anyone can start 1 exposed AI agent workflow without push access (see AI agents in CI).
- members:acme-secure can start 1 exposed AI agent workflow without push access (see AI agents in CI).

Score counts confirmed reach only.

## AI agents in CI

5 workflows run an AI coding agent; 2 can be started by people without push access, 2 of them while the agent holds write, secrets or OIDC. An agent reads the text of whoever starts it and acts with its job's token, secrets and tools, so a prompt injection uses all of them. Ranked below: agents people without push access can start and agents with approvals off first, then by what the agent job holds.

Model providers (inferred from the workflow text): anthropic 2, google 1, openai 1. Models: default 4. 4 workflows call a public model API with a long-lived API key.

| # | Workflow | Agent | Who can start it | Approvals off | Model | What it holds | What it reaches |
|---:|---|---|---|---|---|---|---|
| 1 | acme-actions/setup/.github/workflows/codex-review.yml | codex-cli | outsiders: people without push access: members:acme-actions, members:acme-app, members:acme-legacy and 1 more on pull\_request\_target | ▲ full\_auto | openai; model default; direct API key | pull-requests:write, secrets | 1 secret scope, 1 repo |
| 2 | acme-app/docs/.github/workflows/claude.yml | claude-code-action | outsiders: people without push access: anyone on the internet on issue\_comment | ▲ dangerously\_skip\_permissions | anthropic; model default; direct API key | contents:write, issues:write, pull-requests:write, secrets | 1 secret scope, 1 repo |
| 3 | acme-app/docs/.github/workflows/gemini-review.yml | gemini-cli-action | anyone, from a fork's pull\_request (read-only token, no secrets) on pull\_request | no | google; model default; direct API key | secrets (not given to a fork's pull\_request run) | 1 secret scope, 1 repo |
| 4 | acme-app/docs/.github/workflows/claude-nightly.yml | claude-code-action | maintainers: write access only | no | anthropic; model default; direct API key | contents:write, secrets | 1 secret scope, 1 repo |

### acme-actions/setup/.github/workflows/codex-review.yml (codex-cli)

- Who can start it: outsiders: people without push access: members:acme-actions, members:acme-app, members:acme-legacy and 1 more on pull\_request\_target
- What it holds: pull-requests:write, secrets
- What it reaches: 1 secret scope, 1 repo
- Model (inferred): openai; model default; direct API key
- Prompt injection: github.event.pull\_request.title in the prompt; reads the triggering pull request text
- Approvals off: full\_auto
  1. Restrict who can start it: the agent has no actor check of its own, so move it off pull\_request\_target, check the actor's repository permission in a step before the agent runs, or require approval for outside contributors (an environment with required reviewers).
  2. Give the agent job a read-only token (permissions: contents: read; it now has pull-requests:write) and make changes in a separate job that takes the agent's output.
  3. Drop full\_auto: keep the agent's own approval prompts and sandbox.
  4. Scope the allowed tools to what the job needs, for example --allowedTools "Bash(gh pr comment:\*)".
  5. Stop interpolating github.event.pull\_request.title into the prompt or script: pass it through env or a file, and treat what the agent reads as untrusted.

### acme-app/docs/.github/workflows/claude.yml (claude-code-action)

- Who can start it: outsiders: people without push access: anyone on the internet on issue\_comment
- What it holds: contents:write, issues:write, pull-requests:write, secrets
- What it reaches: 1 secret scope, 1 repo
- Model (inferred): anthropic; model default; direct API key
- Prompt injection: reads the triggering comment text
- Approvals off: dangerously\_skip\_permissions
- Memory across runs [GOP006]: the agent job saves the cache .claude/memory (agent memory: .claude) on issue\_comment, and acme-app/docs/.github/workflows/claude-nightly.yml restores it with secrets or a write token (prefix key match)
  1. Restrict who can start it: remove allowed\_non\_write\_users / allow-users (or allowed\_bots) so the action's write-access check applies, or move it off issue\_comment, or require approval for outside contributors (an environment with required reviewers).
  2. Give the agent job a read-only token (permissions: contents: read; it now has contents:write, issues:write, pull-requests:write) and make changes in a separate job that takes the agent's output.
  3. Pin the agent action to a full commit SHA: a tag can be moved to code that runs with this job's token and secrets.
  4. Drop dangerously\_skip\_permissions: keep the agent's own approval prompts and sandbox.
  5. Scope the allowed tools to what the job needs, for example --allowedTools "Bash(gh pr comment:\*)".
  6. Do not let the agent job save caches: drop cache-mode: write (or write-only) so issue\_comment keeps GitHub's read-only default, or in that job replace actions/cache with actions/cache/restore and set cache: false on actions/setup-go, setup-node, setup-python and setup-java.
  7. Never restore the agent's cache in a job that holds secrets or a write token: give the privileged job its own key prefix and drop restore-keys that match the agent's key.
  8. Keep agent memory out of caches: rebuild it on each run from reviewed files on the default branch (CLAUDE.md, AGENTS.md), so changes to it go through code review.

### acme-app/docs/.github/workflows/gemini-review.yml (gemini-cli-action)

- Who can start it: anyone, from a fork's pull\_request (read-only token, no secrets) on pull\_request
- What it holds: secrets (not given to a fork's pull\_request run)
- What it reaches: 1 secret scope, 1 repo
- Model (inferred): google; model default; direct API key
  1. Pin the agent action to a full commit SHA: a tag can be moved to code that runs with this job's token and secrets.

### acme-app/docs/.github/workflows/claude-nightly.yml (claude-code-action)

- Who can start it: maintainers: write access only
- What it holds: contents:write, secrets
- What it reaches: 1 secret scope, 1 repo
- Model (inferred): anthropic; model default; direct API key
  1. Give the agent job a read-only token (permissions: contents: read; it now has contents:write) and make changes in a separate job that takes the agent's output.
  2. Pin the agent action to a full commit SHA: a tag can be moved to code that runs with this job's token and secrets.

1 workflow looks like an agent only by name (no known agent action or CLI): not counted as an agent.

Agents are found by known actions and CLIs (docs/agents-in-ci.md). A name-only match is counted but never ranked. An action whose actor check gop does not know counts as possible, never as closed.

## Agent paths

4 agent paths; 2 in dangerous mode, 2 that people without push access can start.

1. Anyone on GitHub → claude-code-action (▲ dangerous mode: dangerously\_skip\_permissions) in acme-app/docs/.github/workflows/claude.yml → Push to acme-app/docs. Evidence: live 6, inferred 1.
2. People without push access → codex-cli (▲ dangerous mode: full\_auto) in acme-actions/setup/.github/workflows/codex-review.yml → 1 secret in the agent job. Evidence: live 5, inferred 1.
3. Maintainers with write access → claude-code-action in acme-app/docs/.github/workflows/claude-nightly.yml → Push to acme-app/docs. Evidence: live 5.
4. Anyone, from a fork → gemini-cli-action in acme-app/docs/.github/workflows/gemini-review.yml → gemini-cli-action. Evidence: live 3.

The HTML report steps through each path and shows where a fix cuts it.

## Org ownership

10% of confirmed reach depends on standing org ownership: removing every org owner grant would remove 7 of 72 confirmed (principal, repo) pairs.

| Orgs owned | Accounts |
|---|---:|
| 1 org | 1 |
| 2–4 orgs | 1 |
| 5–9 orgs | 0 |
| 10+ orgs | 0 |

2 accounts own at least one org. An org owner is admin on every repo of the org, so an account that owns many orgs can push code that runs across all of them. gop counts owners from org owner grants on repos: an org with no repos shows no owners. The gop://graph/summary resource lists the accounts in each bucket.

## Suggested fixes

| # | Fix | Confirmed pairs removed | Cumulative removed |
|---:|---|---:|---:|
| 1 | Pin acme-actions/deploy@main to a commit SHA in every workflow that uses it | 19 | 26% |
| 2 | Lower the default repository permission of acme-actions to read | 8 | 38% |
| 3 | Harden acme-actions/setup/.github/workflows/codex-review.yml (untrusted code runs, and untrusted text reaches an AI step, on pull\_request\_target) | 4 | 43% |
| 4 | Pin acme-actions/deploy@v1 to a commit SHA in every workflow that uses it | 4 | 49% |
| 5 | Lower the default repository permission of acme-legacy to read | 2 | 51% |

## Pinned, still reachable

A SHA pin blocks a path only when everything the pinned action runs is pinned too. These pinned actions run a nested branch or tag ref:

- **acme-actions/deploy@0123456789abcdef0123456789abcdef01234567** (used by 3 workflows) runs **acme-actions/setup@main**. identity:alice can change it (✓ confirmed):
  1. identity:alice → repo:acme-actions/setup, CAN\_PUSH, ≈ **inferred**, rest:GET /enterprises/{enterprise}/consumed-licenses
     note: push reaches the default branch directly
  2. repo:acme-actions/setup → action:acme-actions/setup@main, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-actions/setup@main → action:acme-actions/deploy@0123456789abcdef0123456789abcdef01234567, USES (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}?ref={ref}

## Top paths

### identity:bob

- **✓ confirmed** to oidc:acme-app/billing
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. identity:bob → repo:acme-actions/deploy, CAN\_PUSH, ✓ **live**, rest:GET /repos/{owner}/{repo}/collaborators?affiliation=direct
     note: push reaches the default branch directly
  2. repo:acme-actions/deploy → action:acme-actions/deploy@main, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-actions/deploy@main → workflow:acme-app/billing/.github/workflows/deploy.yml, USES (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  4. workflow:acme-app/billing/.github/workflows/deploy.yml → oidc:acme-app/billing, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to secret:acme-actions/setup
  _Context, not part of the score: target org acme-actions: SSO not enforced (configured), IP allow list off_
  1. identity:bob → members:acme-app, MEMBER\_OF, ✓ **live**, rest:GET /enterprises/{enterprise}/consumed-licenses
  2. members:acme-app → workflow:acme-actions/setup/.github/workflows/codex-review.yml, CAN\_TRIGGER, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  3. workflow:acme-actions/setup/.github/workflows/codex-review.yml → secret:acme-actions/setup, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to secret:acme-app/mobile
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. identity:bob → repo:acme-actions/deploy, CAN\_PUSH, ✓ **live**, rest:GET /repos/{owner}/{repo}/collaborators?affiliation=direct
     note: push reaches the default branch directly
  2. repo:acme-actions/deploy → action:acme-actions/deploy@main, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-actions/deploy@main → workflow:acme-app/mobile/.github/workflows/release.yml, USES (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  4. workflow:acme-app/mobile/.github/workflows/release.yml → secret:acme-app/mobile, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **? possible: a hop is not visible** to repo:acme-secure/vault-proxy
  1. identity:bob → members:acme-legacy, MEMBER\_OF, ✓ **live**, rest:GET /enterprises/{enterprise}/consumed-licenses
  2. members:acme-legacy → repo:acme-legacy/hidden-tool, CAN\_PUSH, ≈ **inferred**, graphql:enterprise.ownerInfo.defaultRepositoryPermissionSettingOrganizations
  3. repo:acme-legacy/hidden-tool → action:acme-legacy/hidden-tool@v2, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  4. action:acme-legacy/hidden-tool@v2 → workflow:acme-secure/vault-proxy/.github/workflows/ci.yml, USES (reversed), ? **not visible**, rest:GET /repos/{owner}/{repo}/contents/{path}
  5. workflow:acme-secure/vault-proxy/.github/workflows/ci.yml → repo:acme-secure/vault-proxy, DEFINED\_IN, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/.github/workflows

### members:acme-legacy

- **✓ confirmed** to secret:acme-actions/setup
  _Context, not part of the score: target org acme-actions: SSO not enforced (configured), IP allow list off_
  1. members:acme-legacy → workflow:acme-actions/setup/.github/workflows/codex-review.yml, CAN\_TRIGGER, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  2. workflow:acme-actions/setup/.github/workflows/codex-review.yml → secret:acme-actions/setup, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **? possible: a hop is not visible** to repo:acme-secure/vault-proxy
  1. members:acme-legacy → repo:acme-legacy/hidden-tool, CAN\_PUSH, ≈ **inferred**, graphql:enterprise.ownerInfo.defaultRepositoryPermissionSettingOrganizations
  2. repo:acme-legacy/hidden-tool → action:acme-legacy/hidden-tool@v2, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-legacy/hidden-tool@v2 → workflow:acme-secure/vault-proxy/.github/workflows/ci.yml, USES (reversed), ? **not visible**, rest:GET /repos/{owner}/{repo}/contents/{path}
  4. workflow:acme-secure/vault-proxy/.github/workflows/ci.yml → repo:acme-secure/vault-proxy, DEFINED\_IN, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/.github/workflows

### identity:carol

- **✓ confirmed** to secret:acme-actions/setup
  _Context, not part of the score: target org acme-actions: SSO not enforced (configured), IP allow list off_
  1. identity:carol → members:acme-secure, MEMBER\_OF, ✓ **live**, rest:GET /enterprises/{enterprise}/consumed-licenses
  2. members:acme-secure → workflow:acme-actions/setup/.github/workflows/codex-review.yml, CAN\_TRIGGER, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  3. workflow:acme-actions/setup/.github/workflows/codex-review.yml → secret:acme-actions/setup, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}

### members:acme-app

- **✓ confirmed** to secret:acme-actions/setup
  _Context, not part of the score: target org acme-actions: SSO not enforced (configured), IP allow list off_
  1. members:acme-app → workflow:acme-actions/setup/.github/workflows/codex-review.yml, CAN\_TRIGGER, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  2. workflow:acme-actions/setup/.github/workflows/codex-review.yml → secret:acme-actions/setup, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}

### external:anyone

- **✓ confirmed** to secret:acme-app/docs
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. external:anyone → workflow:acme-app/docs/.github/workflows/claude.yml, CAN\_TRIGGER, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  2. workflow:acme-app/docs/.github/workflows/claude.yml → secret:acme-app/docs, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}

### members:acme-secure

- **✓ confirmed** to secret:acme-actions/setup
  _Context, not part of the score: target org acme-actions: SSO not enforced (configured), IP allow list off_
  1. members:acme-secure → workflow:acme-actions/setup/.github/workflows/codex-review.yml, CAN\_TRIGGER, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  2. workflow:acme-actions/setup/.github/workflows/codex-review.yml → secret:acme-actions/setup, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}

### identity:alice

- **✓ confirmed** to oidc:acme-app/billing
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. identity:alice → repo:acme-app/billing, CAN\_PUSH, ≈ **inferred**, rest:GET /enterprises/{enterprise}/consumed-licenses
  2. repo:acme-app/billing → workflow:acme-app/billing/.github/workflows/deploy.yml, DEFINED\_IN (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/.github/workflows
  3. workflow:acme-app/billing/.github/workflows/deploy.yml → oidc:acme-app/billing, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to oidc:acme-app/search
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. identity:alice → repo:acme-app/search, CAN\_PUSH, ≈ **inferred**, rest:GET /enterprises/{enterprise}/consumed-licenses
  2. repo:acme-app/search → workflow:acme-app/search/.github/workflows/index.yaml, DEFINED\_IN (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/.github/workflows
  3. workflow:acme-app/search/.github/workflows/index.yaml → oidc:acme-app/search, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to secret:acme-actions/setup
  _Context, not part of the score: target org acme-actions: SSO not enforced (configured), IP allow list off_
  1. identity:alice → members:acme-actions, MEMBER\_OF, ✓ **live**, rest:GET /enterprises/{enterprise}/consumed-licenses
  2. members:acme-actions → workflow:acme-actions/setup/.github/workflows/codex-review.yml, CAN\_TRIGGER, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  3. workflow:acme-actions/setup/.github/workflows/codex-review.yml → secret:acme-actions/setup, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **? possible: a hop is not visible** to runner:acme-app/search
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. identity:alice → repo:acme-app/search, CAN\_PUSH, ≈ **inferred**, rest:GET /enterprises/{enterprise}/consumed-licenses
  2. repo:acme-app/search → workflow:acme-app/search/.github/workflows/index.yaml, DEFINED\_IN (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/.github/workflows
  3. workflow:acme-app/search/.github/workflows/index.yaml → runner:acme-app/search, EXECUTES\_WITH, ? **not visible**, rest:GET /repos/{owner}/{repo}/contents/{path}

### members:acme-actions

- **✓ confirmed** to oidc:acme-app/billing
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. members:acme-actions → repo:acme-actions/deploy, CAN\_PUSH, ≈ **inferred**, graphql:enterprise.ownerInfo.defaultRepositoryPermissionSettingOrganizations
     note: push reaches the default branch directly
  2. repo:acme-actions/deploy → action:acme-actions/deploy@main, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-actions/deploy@main → workflow:acme-app/billing/.github/workflows/deploy.yml, USES (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  4. workflow:acme-app/billing/.github/workflows/deploy.yml → oidc:acme-app/billing, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to secret:acme-actions/setup
  _Context, not part of the score: target org acme-actions: SSO not enforced (configured), IP allow list off_
  1. members:acme-actions → workflow:acme-actions/setup/.github/workflows/codex-review.yml, CAN\_TRIGGER, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  2. workflow:acme-actions/setup/.github/workflows/codex-review.yml → secret:acme-actions/setup, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to secret:acme-app/mobile
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. members:acme-actions → repo:acme-actions/deploy, CAN\_PUSH, ≈ **inferred**, graphql:enterprise.ownerInfo.defaultRepositoryPermissionSettingOrganizations
     note: push reaches the default branch directly
  2. repo:acme-actions/deploy → action:acme-actions/deploy@main, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-actions/deploy@main → workflow:acme-app/mobile/.github/workflows/release.yml, USES (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  4. workflow:acme-app/mobile/.github/workflows/release.yml → secret:acme-app/mobile, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}

### team:acme-actions/platform, one of 2 principals (team:acme-actions/platform)

- **✓ confirmed** to oidc:acme-app/billing
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. team:acme-actions/platform → repo:acme-actions/deploy, CAN\_PUSH, ✓ **live**, rest:GET /orgs/{org}/teams/{team\_slug}/repos
     note: push reaches the default branch directly
  2. repo:acme-actions/deploy → action:acme-actions/deploy@main, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-actions/deploy@main → workflow:acme-app/billing/.github/workflows/deploy.yml, USES (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  4. workflow:acme-app/billing/.github/workflows/deploy.yml → oidc:acme-app/billing, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to secret:acme-app/mobile
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. team:acme-actions/platform → repo:acme-actions/deploy, CAN\_PUSH, ✓ **live**, rest:GET /orgs/{org}/teams/{team\_slug}/repos
     note: push reaches the default branch directly
  2. repo:acme-actions/deploy → action:acme-actions/deploy@main, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-actions/deploy@main → workflow:acme-app/mobile/.github/workflows/release.yml, USES (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  4. workflow:acme-app/mobile/.github/workflows/release.yml → secret:acme-app/mobile, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to runner:acme-app/infra
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. team:acme-actions/platform → repo:acme-actions/deploy, CAN\_PUSH, ✓ **live**, rest:GET /orgs/{org}/teams/{team\_slug}/repos
     note: push reaches the default branch directly
  2. repo:acme-actions/deploy → action:acme-actions/deploy@main, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-actions/deploy@main → workflow:acme-app/infra/.github/workflows/apply.yml, USES (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  4. workflow:acme-app/infra/.github/workflows/apply.yml → runner:acme-app/infra, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}

### identity:acme-ai-reviewer\[bot\]

- **✓ confirmed** to oidc:acme-app/billing
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. identity:acme-ai-reviewer\[bot\] → repo:acme-app/billing, CAN\_PUSH, ≈ **inferred**, rest:GET /orgs/{org}/installations
  2. repo:acme-app/billing → workflow:acme-app/billing/.github/workflows/deploy.yml, DEFINED\_IN (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/.github/workflows
  3. workflow:acme-app/billing/.github/workflows/deploy.yml → oidc:acme-app/billing, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to oidc:acme-app/search
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. identity:acme-ai-reviewer\[bot\] → repo:acme-app/search, CAN\_PUSH, ≈ **inferred**, rest:GET /orgs/{org}/installations
  2. repo:acme-app/search → workflow:acme-app/search/.github/workflows/index.yaml, DEFINED\_IN (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/.github/workflows
  3. workflow:acme-app/search/.github/workflows/index.yaml → oidc:acme-app/search, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to secret:acme-app/docs
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. identity:acme-ai-reviewer\[bot\] → repo:acme-app/docs, CAN\_PUSH, ≈ **inferred**, rest:GET /orgs/{org}/installations
  2. repo:acme-app/docs → workflow:acme-app/docs/.github/workflows/build.yml, DEFINED\_IN (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/.github/workflows
  3. workflow:acme-app/docs/.github/workflows/build.yml → secret:acme-app/docs, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **? possible: a hop is not visible** to runner:acme-app/search
  _Context, not part of the score: target org acme-app: SSO not enforced (configured), IP allow list off_
  1. identity:acme-ai-reviewer\[bot\] → repo:acme-app/search, CAN\_PUSH, ≈ **inferred**, rest:GET /orgs/{org}/installations
  2. repo:acme-app/search → workflow:acme-app/search/.github/workflows/index.yaml, DEFINED\_IN (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/.github/workflows
  3. workflow:acme-app/search/.github/workflows/index.yaml → runner:acme-app/search, EXECUTES\_WITH, ? **not visible**, rest:GET /repos/{owner}/{repo}/contents/{path}

## Org settings

| Org | SSO | 2FA | IP allow list | Default permission | Members can create repos | Members can change visibility | Members can delete repos | Members can fork private repos | Members |
|---|---|---|---|---|---|---|---|---|---|
| acme-actions | configured | not\_required | off (0 active entries, installed apps off) | write | true | false | false | true | 1 |
| acme-app | configured | required | off (0 active entries, installed apps off) | read | false | true | false | false | 3 |
| acme-archive | none | not\_required | [_unknown_](#why-unknown) | none | false | false | false | false | 0 |
| acme-legacy | enforced | not\_required | [_unknown_](#why-unknown) | write | true | true | true | true | 1 |
| acme-secure | enforced | required | on (4 active entries, installed apps on) | read | false | false | false | false | 1 |

### Why unknown

- **acme-archive**
  - IP allow list: not collected in this graph
- **acme-legacy**
  - IP allow list: not visible: token is not an org owner. Access that fixes it: org owner on acme-legacy (SSO enforced: join through the identity provider first)

## App reach

GitHub Apps installed on all repositories with contents access can read every repository of 1 org, including repositories moved in later. 1 org's installed Apps could not be listed (unknown, not none). Context, not part of the score.

| Org | Apps that can read all code | Of them can write | Apps on selected repos | Suspended | Apps reading all code |
|---|---|---|---|---:|---|
| acme-actions | 0 | 0 | 0 | 0 |  |
| acme-app | 1 (1 in-house) | 1 (1 in-house) | 0 | 0 | acme-ai-reviewer (in-house, write) |
| acme-legacy | _unknown_ | _unknown_ | _unknown_ | | |
| acme-secure | 0 | 0 | 0 | 0 |  |

`gop who --read --apps --target repo:OWNER/NAME` lists the Apps that can read one repo.

## Repo hardening

Context only: these facts never change evidence, counts or scores. Each cell is repos where it holds / repos with the fact; unknown (not visible to the token) is counted separately, never as off.

| Org | Repos | Protected default branch | Required reviews | CODEOWNERS covers workflows | Secret scanning | Push protection |
|---|---:|---|---|---|---|---|
| acme-actions | 2 | 2/2 | 1/2 | 0/2 | 2/2 | 0/2 |
| acme-app | 9 | 0/0 | 0/0 | 0/9 | 9/9 | 0/9 |
| acme-legacy | 1 | 0/0 | 0/0 | 0/1 | 0/1 (1 unknown) | 0/1 (1 unknown) |
| acme-secure | 2 | 0/0 | 0/0 | 0/2 | 2/2 | 0/2 |

Repos on the top paths:

- **acme-actions/deploy**: default branch \`main\`: protected (ruleset:7), 1 approval, force push allowed; no CODEOWNERS; secret scanning on, push protection off
- **acme-app/infra**: no CODEOWNERS; secret scanning on, push protection off
- **acme-app/mobile**: no CODEOWNERS; secret scanning on, push protection off
- **acme-app/web**: no CODEOWNERS; secret scanning on, push protection off
- **acme-app/worker**: no CODEOWNERS; secret scanning on, push protection off
- **acme-legacy/old-site**: no CODEOWNERS; secret scanning unknown, push protection unknown
- **acme-secure/vault-proxy**: no CODEOWNERS; secret scanning on, push protection off
- **acme-secure/vendor-mirror**: no CODEOWNERS; secret scanning on, push protection off
- **acme-app/docs**: no CODEOWNERS; secret scanning on, push protection off
- **acme-actions/setup**: default branch \`main\`: protected (ruleset:8), no approvals required, force push allowed; no CODEOWNERS; secret scanning on, push protection off
- **acme-app/api**: no CODEOWNERS; secret scanning on, push protection off
- **acme-app/billing**: no CODEOWNERS; secret scanning on, push protection off
- **acme-app/notify**: no CODEOWNERS; secret scanning on, push protection off
- **acme-app/search**: no CODEOWNERS; secret scanning on, push protection off

Hardening suggestions (advisory: not counted as removing confirmed reach):

- Enable secret scanning push protection on acme-actions/deploy (secret scanning push protection is off)
- Enable secret scanning push protection on acme-app/infra (secret scanning push protection is off)
- Enable secret scanning push protection on acme-app/mobile (secret scanning push protection is off)
- Enable secret scanning push protection on acme-app/web (secret scanning push protection is off)
- Enable secret scanning push protection on acme-app/worker (secret scanning push protection is off)

## Coverage

17 facts not visible to the token on 4 orgs; 4 of them on 1 org: token is not an org owner.

| Where | Not visible | Facts | Why | Access that fixes it |
|---|---|---:|---|---|
| acme-legacy | app\_installations, can\_push:teams, ip\_allow\_list, repositories on the org | 4 | token is not an org owner | org owner on acme-legacy (SSO enforced: join through the identity provider first) |
| org:acme-app | team\_members:release | 1 | could not list members of team release: github api GET /orgs/acme-app/teams/release/members?role=all&amp;per\_page=100: HTTP 403: Must have admin rights to Team. | org owner on acme-app, or maintainer of team release |
| org:acme-legacy | secret\_scanning | 1 | security\_and\_analysis not returned for 1 of 1 repositories (shown only to repo admins, org owners and security managers) | admin on those repositories, or org owner or security manager in acme-legacy |
| org:acme-legacy | outside\_collaborators | 1 | could not list outside collaborators: github api GET /orgs/acme-legacy/outside\_collaborators?per\_page=100: HTTP 403: Must have push access to view repository collaborators.; direct grants are labelled via=direct | org owner on acme-legacy (SSO enforced: join through the identity provider first) |
| org:acme-legacy | can\_push:collaborators | 1 | could not list collaborators on 1 repos (needs push access) | org owner on acme-legacy (SSO enforced: join through the identity provider first), or push access on each repository |
| org:acme-archive | repositories | 1 | organization is archived; not collected | none: archived organizations cannot run workflows |
| workflow:acme-app/search/.github/workflows/index.yaml | runner\_labels | 1 | runs-on gpu,linux is not a GitHub-hosted label: the runner may be self-hosted | org owner (runner groups and self-hosted runners are not read yet) |
| workflow:acme-app/search/.github/workflows/index.yaml | dynamic\_uses | 1 | uses: is an expression; the action cannot be resolved statically | none: replace the expression with literal owner/repo@sha references to make them visible |
| repo:acme-legacy/old-site | default\_workflow\_permissions | 1 | could not read the default workflow permissions: repo: github api GET /repos/acme-legacy/old-site/actions/permissions/workflow: HTTP 403: Must have admin rights to Repository.; org: github api GET /orgs/acme-legacy/actions/permissions/workflow: HTTP 403: Must have admin rights to Repository. | admin on acme-legacy/old-site (or org owner) |
| repo:acme-secure/vendor-mirror | workflows | 1 | unexpected contents response for .github/workflows | check .github/workflows in acme-secure/vendor-mirror is a directory |
| action:acme-legacy/hidden-tool@v2 | nested\_uses | 1 | action.yaml not found at v2 (missing, or repository not visible to the token) | read access to contents on acme-legacy/hidden-tool |
| repo:acme-legacy/hidden-tool | can\_push | 1 | host repository not listed for the token | read access to acme-legacy/hidden-tool |
| repo:acme-legacy/hidden-tool | actions\_access | 1 | could not read the Actions access setting of acme-legacy/hidden-tool: github api GET /repos/acme-legacy/hidden-tool/actions/permissions/access: HTTP 404: Not Found | admin on acme-legacy/hidden-tool (or org owner) |
| action:acme-legacy/hidden-tool@v2 | ref\_kind | 1 | repository acme-legacy/hidden-tool not found or not visible to the token (NOT\_FOUND: Could not resolve to a Repository with the name 'acme-legacy/hidden-tool'.); ref\_kind is a guess from the name | read access to acme-legacy/hidden-tool |

---

Generated by gop v0.0.0-test. This file maps attack paths in your organization. Treat it as sensitive.
