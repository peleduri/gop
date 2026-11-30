# Which AI agents and people can make code run where.

gop report: enterprise **acme**, collected 2026-11-20T10:00:00Z

**AI agents and bots:** No non-human actors (AI agents, bot merges, bot accounts) in this graph.

> Members of acme-actions can push code that runs in 5 repos across 2 orgs (confirmed), including 2 secret scopes.
>
> Lower the default repository permission of acme-actions to read to remove 100% of confirmed reach.

**AI agents in CI:** No workflow in this graph looks like an AI agent (gop looks for known agent actions and CLIs, and for agent-like names), so there is no agent funnel to draw.

**Also:** bots merge with no human: 0 confirmed, 0 possible; action refs with a known advisory: 0 affected, 0 unknown, 4 total; orgs gop could see: 1 fully, 1 partly.

Confirmed (✓) means every hop was read live (✓), inferred (≈) from other observed facts by a documented rule, or read from a recent audit log entry (↺). Possible (?) means at least one hop is not visible to the token: unknown, not absent.

## Issues

No issue: no AI agent outsiders can start with write, secrets or OIDC, no bot merge without human review, no advisory action reaching secrets or runners, and no pinned action running a mutable ref.

## Top risks

| Principal | Confirmed repos | Orgs | OIDC | Secrets | Runners | Possible | Score |
|---|---:|---:|---:|---:|---:|---:|---:|
| members:acme-actions | 5 | 2 | 0 | 2 | 0 | 0 repos | 20.0 |
| members:acme-app | 0 | 0 | 0 | 0 | 0 | 0 repos | 0.0 |

Score counts confirmed reach only.

## Suggested fixes

| # | Fix | Confirmed pairs removed | Cumulative removed |
|---:|---|---:|---:|
| 1 | Lower the default repository permission of acme-actions to read | 5 | 100% |

## Top paths

### members:acme-actions

- **✓ confirmed** to secret:acme-app/api
  _Context, not part of the score: target org acme-app: SSO unknown, IP allow list unknown_
  1. members:acme-actions → repo:acme-actions/deploy, CAN\_PUSH, ≈ **inferred**, graphql:enterprise.ownerInfo.defaultRepositoryPermissionSettingOrganizations
  2. repo:acme-actions/deploy → action:acme-actions/deploy@main, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-actions/deploy@main → workflow:acme-app/api/.github/workflows/deploy.yml, USES (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  4. workflow:acme-app/api/.github/workflows/deploy.yml → secret:acme-app/api, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
- **✓ confirmed** to secret:acme-app/docs
  _Context, not part of the score: target org acme-app: SSO unknown, IP allow list unknown_
  1. members:acme-actions → repo:acme-actions/deploy, CAN\_PUSH, ≈ **inferred**, graphql:enterprise.ownerInfo.defaultRepositoryPermissionSettingOrganizations
  2. repo:acme-actions/deploy → action:acme-actions/deploy@main, RESOLVES\_TO (reversed), ✓ **live**, derived:workflow.uses+graphql:enterprise.organizations
  3. action:acme-actions/deploy@main → workflow:acme-app/docs/.github/workflows/build.yml, USES (reversed), ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}
  4. workflow:acme-app/docs/.github/workflows/build.yml → secret:acme-app/docs, EXECUTES\_WITH, ✓ **live**, rest:GET /repos/{owner}/{repo}/contents/{path}

## Org settings

| Org | SSO | 2FA | IP allow list | Default permission | Members can create repos | Members can change visibility | Members can delete repos | Members can fork private repos | Members |
|---|---|---|---|---|---|---|---|---|---|
| acme-actions | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) | write | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) |
| acme-app | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) | read | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) | [_unknown_](#why-unknown) |

### Why unknown

- **acme-actions**
  - SSO, 2FA, IP allow list, Members can create repos, Members can change visibility, Members can delete repos, Members can fork private repos, Members: not collected in this graph
- **acme-app**
  - SSO, 2FA, IP allow list, Members can create repos, Members can change visibility, Members can delete repos, Members can fork private repos, Members: not collected in this graph

## Coverage

Action pins (workflow uses: lines): 1 pinned in the workflow file, 2 pinned by actions.lock (2 repos have a lockfile), 1 with a stale actions.lock entry (counted as unpinned, listed below), 1 unpinned.

1 fact not visible to the token on 1 org: actions.lock pins acme-actions/deploy@v1 but the workflow uses acme-actions/deploy@main.

| Where | Not visible | Facts | Why | Access that fixes it |
|---|---|---:|---|---|
| workflow:acme-app/docs/.github/workflows/build.yml | actions\_lock:acme-actions/deploy@main | 1 | actions.lock pins acme-actions/deploy@v1 but the workflow uses acme-actions/deploy@main: the lock is stale, so the use counts as unpinned | rerun gh actions-lock in acme-app/docs |

---

Generated by gop vTEST. This file maps attack paths in your organization. Treat it as sensitive.
