# Night

Mutation testing after the merge, on the Mini's night lane, in the caller's own job. Each run:

1. sets its limit: a scheduled run has none and ends when its command does (the caller's `timeout-minutes` stops only a
   stuck run); a dispatch stops after `limit-minutes` (none with `none`);
2. takes as its base the commit of the newest `night-complete` artifact of a run on main, else `first-base`, and fails
   when the base is not an ancestor of HEAD;
3. runs nothing and leaves `night-complete` when no `product` path changed since the base (deletions and `*_test.go`
   files alone count as no change);
4. locks the repository's cache, `<cache-root>/<owner>/<repo>`, without waiting, and empties it when it is over 10 GiB
   (a run that finds it locked uses a fresh one in the runner's temporary folder instead), then runs `command`, a
   dispatch's under `timeout -k 60 <limit>`, with `BASE`, `CACHE` and `SURVIVORS` set and without the token: exit 0 is complete, a dispatch's 124
   or 137 once its limit has passed unfinished, any other status (a 124 or 137 before the limit included) fails the job
   and leaves no artifact;
5. on a complete run, appends a non-empty survivor file as a comment to the open issue labelled `mutation-survivors`
   (label and issue created when missing; nothing is replaced);
6. leaves one artifact, `night-complete` or `night-unfinished`, kept 90 days. The workspace's `red-schedules.py` reads
   them from a workflow named exactly `Night mutation` with a `schedule:` line.

| Input | Default | What it is |
|---|---|---|
| `product` | required | product paths, separated by spaces (`internal cmd`) |
| `first-base` | required | the base before any `night-complete` on main: main's head on the install day |
| `command` | `make mutate` | the mutate command, run by bash in the checkout |
| `limit-minutes` | `180` | a dispatch's limit, at most 200 (inside the job's timeout); `none` runs it to its end as a scheduled run |
| `cache-root` | `$MINI_CI_WORK/night` | the folder of every repository's cache; never inside mini-ci's cleaned `$WORK/cache` |
| `token` | `github.token` | the token for GitHub's API |

The output `state` is `complete` or `unfinished`.

## The caller

- Permissions `contents: read`, `actions: read` (the artifacts) and `issues: write` (the survivor issue).
- A checkout with the whole history (`fetch-depth: 0`) before the action.
- No concurrency group: one would hold a by-hand day run behind a night run waiting in the queue for 01:00. The action
  locks the cache instead; a run that finds it busy mutates with a fresh cache, only slower.
- On a complete run the command writes to `SURVIVORS` every survivor of the base..HEAD range, those whose verdicts it
  read from `CACHE` included: an unfinished run posts none, so a list of only the last run's new verdicts loses some.
- The job runs **without a container**: a composite step runs where the job runs, and slim images lack the tools. The
  job sets up its own language tools (Go; Node and pnpm) itself. The action needs bash, git, gh, GNU coreutils
  (`timeout`, `du`, `sort`, `head`), `flock`, awk and the time zone data for Europe/Berlin; the night runner image has them.
- A repository of another organization adds `zh0platform/commons/.github/actions/night@*` to its allowed actions.
- The by-hand input `runner: fallback-arm64` runs it now on the day runner: a release day's path outside the night,
  which takes no heavy turn.

```yaml
name: Night mutation
on:
  schedule:
    - cron: "7 12 * * *"  # queued until mini-ci's night lane opens at 01:00 Europe/Berlin
  workflow_dispatch:
    inputs:
      runner:
        type: choice
        options: [night-arm64, fallback-arm64]  # fallback-arm64: now, a release day's path
      limit-minutes:
        default: "180"
permissions:
  contents: read
jobs:
  mutate:
    if: vars.CI_ARM64_RUNNER == 'fallback-arm64'
    runs-on: [self-hosted, "${{ inputs.runner || 'night-arm64' }}"]
    timeout-minutes: 720  # only a stuck run: a scheduled run has no limit of its own
    permissions:
      contents: read
      actions: read
      issues: write
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: go.mod
          cache: false
      - uses: zh0platform/commons/.github/actions/night@<full commit SHA> # v<release>
        with:
          product: internal cmd
          first-base: <main's head on the install day>
          limit-minutes: ${{ inputs.limit-minutes }}
```
