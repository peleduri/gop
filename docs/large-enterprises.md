# Running gop on a large enterprise

A single `gop collect` of a few hundred repositories fits in one Actions job.
An enterprise with tens of orgs and thousands of repositories needs a schedule:
a weekly full collection, daily incremental runs that re-read only what
changed, a response cache between runs, and a way to stop before the job
timeout and resume on the next run. The composite Action
(`peleduri/gop/action`) does all of this with the inputs below.

## The recipe

Copy this workflow into a **private** repository (graph, report and cache are
an attack map of the enterprise), with the GitHub App set up as in
[github-app-token.md](github-app-token.md):

```yaml
name: gop posture
on:
  schedule:
    - cron: "17 2 * * 1" # weekly full run, Monday
    - cron: "17 2 * * 0,2-6" # daily incremental runs
  workflow_dispatch:
    inputs:
      full:
        description: Run a full collection
        type: boolean
        default: false
permissions:
  contents: read
  actions: read # the reach gate lists previous runs and downloads their artifact
concurrency:
  group: gop-posture-acme # two runs never share the cache
  cancel-in-progress: false
jobs:
  posture:
    runs-on: ubuntu-latest # xl with report-format html: a 16 GB larger or self-hosted runner
    timeout-minutes: 360
    environment: gop-posture
    steps:
      - uses: peleduri/gop/action@<full-commit-sha> # vX.Y.Z
        with:
          version: vX.Y.Z # the gop release the pinned SHA belongs to
          enterprise: acme
          app-id: ${{ vars.GOP_APP_ID }}
          app-private-key: ${{ secrets.GOP_APP_PRIVATE_KEY }}
          parallel: 8
          cache-dir: ${{ runner.temp }}/gop-cache
          incremental: ${{ github.event.schedule != '17 2 * * 1' && !inputs.full }}
          full-every: 7
          max-requests: 200000 # stop partial before the job timeout; the next run resumes
          reserve: 500
          report-format: md
          fail-on-reach-increase: "true"
          retention-days: 2
```

What each part does:

- **Weekly full, daily incremental.** The Monday schedule runs with
  `incremental: false`; the other days run with `incremental: true`, which
  re-reads only the repositories whose push time or listing changed since the
  previous run (org-level reads are always repeated). `full-every: 7` forces a
  full run if the Monday one did not happen. `workflow_dispatch` with
  `full: true` runs a full collection by hand.
- **App mode with `parallel`.** Each org installation has its own hourly
  budget, so `parallel: 8` reads eight orgs at a time. One token has one
  budget and reads the orgs one after another (`parallel` is ignored).
- **The cache (`cache-dir`).** The Action restores gop's response cache
  before collecting and saves it after, with `actions/cache`, keyed by
  enterprise and ISO week. A run falls back to the newest earlier entry, so the
  weekly full run starts from last week's responses: unchanged ones come back
  as `304 Not Modified`, which does not spend the REST rate limit. The cache
  is saved even when the collection stops early or fails.
- **Stopping and resuming.** `max-requests` (and `reserve`, or the rate limit
  itself) stops a collection before the job hits `timeout-minutes`. The job
  then succeeds with a warning, the step summary says the graph is partial,
  the Action's `partial` output is `"true"`, the partial graph is uploaded, and
  the next run, which always passes `--resume` with a cache, continues where
  it stopped without sending the requests again.
- **`concurrency`.** Two runs must never write the same cache at once; the
  group queues the second one.
- **`report-format`.** `md` is small at any size; `html` needs more memory on
  large graphs (table below); `json` writes every finding (`gop.findings/v1`);
  `none` uploads the graph only.
- **The graph** is uploaded as `graph.json.gz`; the reach gate
  (`fail-on-reach-increase`) reads a baseline in either form.
- **`stats.json`.** Every run uploads gop's request accounting per endpoint
  family (requests sent, `304`s, resumed, retries, GraphQL points): the numbers
  to size `max-requests` and the schedule for your enterprise.

Keep the workflow on `schedule` and `workflow_dispatch` only. A cache entry
saved on the default branch is restored by later runs; a workflow that
outsiders can start (`pull_request_target`, `issue_comment`) must never share
it (gop reports that pattern as GOP006, agent memory poisoning).

## Runtime and cost

All numbers are measured on synthetic fakes, never on a real enterprise. Your
enterprise has more workflows, teams and collaborators per repository than the
fakes, so expect more requests; run `gop doctor` for an estimate of yours and
read `stats.json` after the first run.

**Collect**, on the scaled GitHub App fake of the collector tests (every
repository has two workflow files and a direct collaborator), in App mode
with `--parallel 4`, a cache and `--incremental`
(`GOP_MEASURE=1 go test ./internal/collect -run TestScheduleMeasure -v`).
Requests are counted by the per-endpoint accounting; hours apply gop's own
time model (the one `gop doctor` uses: 300 ms per sequential request, 5,000
REST requests an hour per token or per App installation) to the measured
requests.

| Size | Orgs x repos | Requests, full run | Requests, unchanged incremental run | One token | App mode, `--parallel 4` | Peak collect heap | graph.json | graph.json.gz |
|---|---|---:|---:|---|---|---:|---:|---:|
| small | 7 x 10 | 92 | 71 | 1 min | 1 min | 11 MB | 296 KB | 8 KB |
| medium | 20 x 50 | 321 | 201 | 2 min | 1 min | 28 MB | 4.1 MB | 68 KB |
| large | 60 x 165 | 1,921 | 661 | 10 min | 3 min | 316 MB | 40.0 MB | 640 KB |
| xl | 40 x 375 | 2,321 | 521 | 12 min | 3 min | 458 MB | 60.7 MB | 963 KB |

**Report**, `gop report` peak RSS and wall time on one laptop, on
`gop demo --size small|medium|large --seed 1` and, for xl, the synthetic
large-enterprise graph of the report benchmarks
(`graph.SyntheticLarge`: 40 orgs, 15,000 repos, 250 agent workflows, about
1.7 million edges):

| Size | graph.json | graph.json.gz | html: peak RSS, time, size | md: peak RSS, time, size |
|---|---:|---:|---|---|
| small (7 orgs, 67 repos) | 210 KB | 9 KB | 33 MB, 0.1 s, 0.8 MB | 27 MB, 0.1 s, 41 KB |
| medium (20 orgs, 954 repos) | 1.4 MB | 38 KB | 63 MB, 0.2 s, 2.3 MB | 46 MB, 0.1 s, 45 KB |
| large (60 orgs, 9,857 repos) | 10.5 MB | 253 KB | 242 MB, 0.9 s, 2.9 MB | 250 MB, 0.5 s, 59 KB |
| xl (40 orgs, 15,000 repos) | 555 MB | 9.6 MB | 7.4 GB, 180 s, 4.3 MB | 6.6 GB, 58 s, 118 KB |

What this means for the runner:

- **Up to large**, a standard GitHub-hosted runner fits collect and every
  report format.
- **xl**: the HTML and Markdown reports need about 7 GB of memory, more than a
  standard hosted runner has. Use `report-format: none` (or `json`) in the
  scheduled job and render the report elsewhere, or run the job on a larger
  runner (16 GB) or a self-hosted one.
- **The job timeout.** GitHub-hosted jobs stop after 6 hours
  (`timeout-minutes: 360` is the most they allow). In App mode the collection
  is far below it. With one token, a real enterprise of this size can need
  more hours than that: set `max-requests` to what fits in one job and let the
  next runs resume, or switch to App mode.
- **Artifacts.** The uploaded graph is gzip-compressed: under 10 MB at every size here.
  Keep `retention-days` short: the artifact is readable by anyone with read
  access to the repository. With `fail-on-reach-increase`, it must still be at
  least the schedule interval (2 for a daily run).
