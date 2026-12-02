# Routing findings to owning teams

At thousands of findings, a central team cannot hand them out by hand. gop
records an owning team on each repo node, with the source it came from, and
carries it into SARIF, `gop summary --names` and the HTML report, so findings
can be split by team.

## Sources

gop knows three sources. Each one writes its own candidate attr on the repo
node; the first source in the order that names a team becomes `owner_team`,
with `owner_source` saying which:

| Source (`owner_source`) | Candidate attr | Where it comes from |
|---|---|---|
| `supplied` | `owner_supplied` | A mapping file: `gop enrich --owners owners.csv`. Attr evidence `supplied`. |
| `custom_property` | `owner_custom_property` | A repository custom property: `gop collect --owner-property NAME`. One paginated `GET /orgs/{org}/properties/values` per org, about one request per 100 repos. |
| `codeowners` | `owner_codeowners` | The CODEOWNERS file gop already reads: the first `@org/team` (else `@user`) of the last rule for every file (`*` or `**`), or else of the last rule matching `.github/workflows/`. Email owners are never kept. |

The default order is `supplied,custom_property,codeowners`: a mapping file
overrides the custom property, which overrides CODEOWNERS. Change it with
`--owner-order` on `gop collect` or `gop enrich`; a source left out of the
list is not used. A repo no source names gets no `owner_team`: gop never
guesses an owner.

## Mapping file

CSV, one `repo glob, team` per line. `*` and `?` match within one segment
and matching ignores case; the first matching line wins. Blank lines and
lines starting with `#` are skipped, and a first line `repo,team` is a header.

```csv
repo,team
acme-app/payments-*,payments
acme-app/web,acme-app/frontend
acme-actions/*,platform
```

Or YAML (a `.yaml` or `.yml` file), a list at the top level or under
`owners:`:

```yaml
owners:
  - repo: acme-app/payments-*
    team: payments
  - repo: acme-actions/*
    team: platform
```

```bash
gop enrich --graph graph.json --owners owners.csv --out graph.json
```

The file is read locally. Re-running with a new file replaces the previous
mapping. A line that matches no repo is printed as a warning.

## Custom property

```bash
gop doctor  --enterprise acme --owner-property team
gop collect --enterprise acme --owner-property team --out graph.json
```

The property's value is the team (the first value of a multi-select). The
read needs the Custom properties organization permission (read) for a GitHub
App or fine-grained token, or `read:org` for a classic token (see
[github-app-token.md](github-app-token.md)). An org whose values the token
cannot read gets one coverage entry, fact `owner_custom_property`, not one per
repo, and its repos fall back to the next source.

## Where the owner shows up

- **`gop report --format json`:** `owner` (`team`, `source`) on every finding
  whose repo has an owner ([report.md](report.md)).
- **SARIF:** `properties.owner_team` and `properties.owner_source` on every
  result whose repo has an owner ([sarif.md](sarif.md)).
- **`gop summary --names`:** `top[].owner`, and `owners`: findings per team,
  most first, at most 100 teams. Without `--names` the summary carries no team
  names.
- **HTML report:** each issue names its repo's owner, and the Issues view has
  an Owner filter (with "no known owner") when any repo has one.
- **Graph:** the repo attrs above ([schema.md](schema.md)); `gop redact`
  renames team and user names.
