# The CI form

How a repository's GitHub Actions CI is laid out when its minutes are scarce (a private repository on GitHub Free):
fixed job names, one run per pull request, a push to main that repeats nothing the pull request tested, and one weekly
merge of Dependabot's group pull requests. Two shared pieces live here; a caller pins each by its full commit SHA with
the release as a comment, so no tag is needed:

- `.github/actions/scope`, a composite action: what a run must repeat (the action's own file says what it answers).
- `.github/workflows/dependabot-group-merge.yml`, a reusable workflow: the weekly merge of green group pull requests.

## Who may call them

This repository is public. A workflow in a private or public repository may use an action or call a reusable workflow
from a public repository (GitHub Docs, "Reusing workflow configurations", "Access to reusable workflows"), as far as the
caller's Actions policy allows it:

- A repository of the same organization whose policy is "Allow <organization>, and select non-<organization>, actions
  and reusable workflows" may use both: actions and reusable workflows of its own organization are allowed (GitHub
  Docs, "Disabling or limiting GitHub Actions for your organization").
- A repository of another organization adds `zh0platform/commons/.github/actions/scope@*` (an action in a subfolder
  is matched by its full path; `zh0platform/commons@*` does not cover it) and
  `zh0platform/commons/.github/workflows/dependabot-group-merge.yml@*` to its allowed list, comma-separated in one
  field (a newline saves them as one broken entry), or allows all actions.
- "Require actions to be pinned to a full-length commit SHA" holds for the action; the pin below satisfies it.

## ci.yml

The job names are fixed, so rulesets, the merge workflow and the run records name the same checks everywhere: `scope`,
`qa`, `image` and `publish`; a repository adds jobs of its own (a conformance run, a model check) beside them and names
them in `checks`, or in `optional` when a pull request skips them by their paths. A check of an artifact ordinary code
cannot affect (a TLA+ model) runs on a pull request that changes the artifact, and on main it is skipped like qa when
the tree was tested as a pull request head; scope then accepts its skip at that head.

The test map's check runs inside `make qa` in a Go repository; a repository whose qa runs in a container without Go
adds a job `test-map` and names it in `checks` ([test-map.md](test-map.md), "Running it").

Each copied `timeout-minutes` needs its own note in the repository that copies it, `measured:` or `derived:` from that
repository's own runs; the values below are examples, and `workarounds` fails on one without a note
([workarounds.md](workarounds.md)).

```yaml
name: CI

on:
  push:
    branches: [main]
  pull_request:
  workflow_dispatch:

# A new push to a pull request cancels its superseded run; every run on main has a group of its own and finishes.
concurrency:
  group: ci-${{ github.event.pull_request.number || github.run_id }}
  cancel-in-progress: ${{ github.event_name == 'pull_request' }}

permissions:
  contents: read

jobs:
  scope:
    if: github.event_name != 'workflow_dispatch'
    runs-on: ${{ github.event.repository.private && !contains(github.actor, '[bot]') && !contains(github.event.pull_request.user.login, '[bot]') && vars.CI_ARM64_RUNNER || 'ubuntu-slim' }}
    timeout-minutes: 3
    permissions:
      contents: read
      pull-requests: read
      checks: read
    outputs:
      skip: ${{ steps.scope.outputs.skip }}
      unchanged: ${{ steps.scope.outputs.unchanged }}
    steps:
      - id: scope
        uses: zh0platform/commons/.github/actions/scope@<full commit SHA> # v<release>
        with:
          checks: |
            qa (ubuntu-24.04)
          optional: |
            model
          paths: |
            image=Dockerfile|go\.(mod|sum)
            model=spec/.*\.(tla|cfg)

  qa:
    needs: scope
    # !cancelled(): scope is skipped on a dispatch, which runs everything.
    if: ${{ !cancelled() && needs.scope.outputs.skip != 'true' }}
    strategy:
      fail-fast: false
      matrix:
        # x64 only on pull requests (Dependabot's too) and every dispatch (the merge workflow's included): arm64 is the
        # local run before the push (cmd/qa-linux). A push to main that scope did not match runs both. A matrix even for
        # one entry, so the check keeps its name qa (ubuntu-24.04) that scope and dependabot-merge.yml require.
        # Under the fallback one entry (below), which runs on arm64.
        runner: ${{ fromJSON(github.event_name == 'push' && !(github.event.repository.private && !contains(github.actor, '[bot]') && !contains(github.event.pull_request.user.login, '[bot]') && vars.CI_ARM64_RUNNER) && '["ubuntu-24.04","ubuntu-24.04-arm"]' || '["ubuntu-24.04"]') }}
    runs-on: ${{ github.event.repository.private && !contains(github.actor, '[bot]') && !contains(github.event.pull_request.user.login, '[bot]') && vars.CI_ARM64_RUNNER || matrix.runner }}
    timeout-minutes: 30
    steps:
      - run: echo "qa ran on ${{ runner.arch }}, ${{ runner.environment }}" >> "$GITHUB_STEP_SUMMARY"
      # The head commit, not GitHub's merge commit: scope compares main's pushed tree with the head's.
      - uses: actions/checkout@<full commit SHA> # v<release>
        with:
          ref: ${{ github.event.pull_request.head.sha || github.sha }}
          persist-credentials: false
      - uses: actions/setup-go@<full commit SHA> # v<release>
        with:
          go-version-file: go.mod
      - run: TMPDIR="$RUNNER_TEMP" make qa

  # On a pull request only when the model changes; on main skipped like qa when scope found the tree tested.
  model:
    needs: scope
    if: ${{ !cancelled() && needs.scope.outputs.skip != 'true' && (github.event_name != 'pull_request' || !contains(needs.scope.outputs.unchanged, ',model,')) }}
    runs-on: &arm64 ${{ github.event.repository.private && !contains(github.actor, '[bot]') && !contains(github.event.pull_request.user.login, '[bot]') && vars.CI_ARM64_RUNNER || 'ubuntu-24.04-arm' }}
    timeout-minutes: 20
    steps:
      - uses: actions/checkout@<full commit SHA> # v<release>
        with:
          ref: ${{ github.event.pull_request.head.sha || github.sha }}
          persist-credentials: false
      - run: make model

  image:
    needs: scope
    if: ${{ !cancelled() && (github.event_name != 'pull_request' || !contains(needs.scope.outputs.unchanged, ',image,')) }}
    runs-on: *arm64
    timeout-minutes: 40
    steps:
      - uses: actions/checkout@<full commit SHA> # v<release>
        with:
          persist-credentials: false
      - run: TMPDIR="$RUNNER_TEMP" make image

  # Every need succeeded, or qa was skipped because scope found it green on the pull request whose tree this is.
  publish:
    needs: [scope, qa, image]
    if: >-
      !cancelled() && github.ref == 'refs/heads/main' && needs.image.result == 'success'
      && (needs.qa.result == 'success' || needs.scope.outputs.skip == 'true')
    runs-on: *arm64
    timeout-minutes: 10
    concurrency:
      group: publish-${{ github.sha }}
    permissions:
      contents: read
      packages: write
    steps:
      - uses: actions/checkout@<full commit SHA> # v<release>
        with:
          persist-credentials: false
      - run: make publish
```

**The fallback runner** (workspace CI policy point 11). Past $9 of an organization's $12, its private repositories' CI
moves to a self-hosted arm64 runner: the repository variable `CI_ARM64_RUNNER`, set on each of its private
repositories (GitHub Free gives private repositories no organization variables), names the runner's label. Every job's `runs-on` reads it, `scope` included (at $12 GitHub Free starts no hosted
job at all), and only `runs-on`, so every check keeps its name; unset, the jobs run hosted as before. A public
repository, a run a bot started (the merge workflow's dispatch) and a bot's pull request (Dependabot's: third-party code
would reach the runner) stay hosted. While the fallback is on, x64 is unchecked: `qa (ubuntu-24.04)` runs on arm64, its
step summary names the architecture, and an unmatched push runs qa once. On the fallback runner a job skips GitHub's
cache, whose transfers its slow link cannot carry in a job's bound: `actions/setup-*` takes
`cache: ${{ runner.environment == 'github-hosted' }}` and each `actions/cache` step
`if: runner.environment == 'github-hosted'`; the runner keeps its own caches. A template does not carry the switch.

A consumer's `if:` starts with `!cancelled()` and tests `!= 'true'` and `!contains(…)`, never `== 'false'`: an empty
output, from a scope job that failed or was skipped, then runs the job. Without `!cancelled()` GitHub skips a job whose
need did not succeed.

## dependabot.yml

One grouped minor and patch pull request per ecosystem each Monday, a release only after 7 days; security updates in a
group of their own, opened at once. Majors form no group, so they come as single pull requests for a person.

```yaml
version: 2
updates:
  - package-ecosystem: gomod
    directory: /
    schedule:
      interval: weekly
      day: monday
      time: "04:00"
      timezone: Etc/UTC
    cooldown:
      default-days: 7
    groups:
      minor-and-patch:
        applies-to: version-updates
        update-types: [minor, patch]
      security-minor-and-patch:
        applies-to: security-updates
        update-types: [minor, patch]
  # github-actions and docker the same way, one group per shipped image.
```

## dependabot-merge.yml

Two hours after Dependabot opens the week's pull requests, so their CI has finished; a dispatch merges an urgent
security update at once.

```yaml
name: Dependabot merge

on:
  schedule:
    - cron: "17 6 * * 1"
  workflow_dispatch:

permissions: {}

concurrency:
  group: dependabot-merge

jobs:
  merge:
    permissions:
      contents: write
      pull-requests: read
      checks: read
      actions: write
    uses: zh0platform/commons/.github/workflows/dependabot-group-merge.yml@<full commit SHA> # v<release>
    with:
      workflow: ci.yml
      checks: |
        qa (ubuntu-24.04)
      group-branch: ^dependabot/(go_modules|github_actions|docker)/(minor-and-patch|group-security-[a-z_]+)-[0-9a-f]+$
```

The group branch expression is the caller's: Dependabot names a group branch `dependabot/<ecosystem>/<group>-<hash>`
(with the directory between them when it is not `/`) and a grouped security update
`dependabot/<ecosystem>/group-security-<ecosystem>-<hash>`.

## Publishing: SBOM and retention

A repository that publishes a private image to GHCR ends its publish job with one command, after it pushed one
multi-platform index for the commit and checked it:

```yaml
      - uses: actions/setup-go@<full commit SHA> # v<release>
        with:
          go-version-file: go.mod
          cache: false
      - name: SBOM and retention
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          make install-trivy install-oras
          go run github.com/zh0platform/commons/cmd/sbom-retention -image "$IMAGE" -package "$PACKAGE" \
            -digest "$digest" -keep 15 -delete
```

`$IMAGE` is `ghcr.io/<owner>/<name>`, `$PACKAGE` `orgs/<owner>/packages/container/<name>` (`users/…` for a personal
account; a `/` in the name written `%2F`), `$digest` the index the job pushed; the push step leaves all three in the
job's environment, or the command runs at the end of that step. The job needs `packages: write`. A module that imports
no commons package keeps the requirement with a `tool` line
(`go get -tool github.com/zh0platform/commons/cmd/sbom-retention`). A project without `go.mod` can run
`go run github.com/zh0platform/commons/cmd/sbom-retention@<tag>`; untested until a template uses it.

**What it does.** For each platform manifest of the index: when ORAS finds no CycloneDX referrer, Trivy writes one
from the pushed manifest into `RUNNER_TEMP`, the command checks that it describes that manifest with its Go modules and
Debian packages, and ORAS attaches it under the fallback tag `sha256-<hex>` (GHCR has no referrers API). An SBOM is
never replaced. Then retention, whatever the SBOMs did: it keeps the newest `-keep` releases (versions whose tags are
all 40-hex commit SHAs) and everything a surviving tag reaches, read from the registry's own tag list (platform
manifests, SBOMs and their fallback indexes), deletes nothing younger than an hour, and stops before deleting anything
when in doubt (the main cases are listed in the README's guarantee **cleanup**). A tag in its last tag list that its
first did not have deletes nothing: a warning, and the run ends with status 0. Not covered: a publish of another
commit that pushes, after that last list and before the deletes, a manifest byte for byte equal to a retiring one.
Every line goes to standard output, prefixed `sbom:` or `retention:` (warnings `::warning::retention:`).

**Exit status.** 0: every platform has an SBOM and retention finished. 1: a platform has no SBOM (the last line names
it; rerun the job) or retention stopped; retention runs either way. 2: it could not start, so nothing was attached or
deleted: a bad flag, a missing tool or `RUNNER_TEMP`, an index it cannot read, or one that breaks the platform rule.
Under `go run` every failure reaches the shell as 1, and Go prints the command's own status after its last line.

**What the consumer provides.** `bin/oras` and `bin/trivy` in the top folder, pinned and installed by its own Makefile
(tested with ORAS 1.4.0 and Trivy 0.76.2; moving either pin is rechecked on the first publish), `gh` on the runner,
`GH_TOKEN`, and registry credentials in `DOCKER_CONFIG` (`docker/login-action` or a `docker login` in the job writes
them there).

**Preconditions.**

- One multi-platform index per run, built with `--provenance=false`: each entry a platform manifest with a plain `os`
  and `architecture`, each architecture once. A single-platform digest or an attestation entry is refused (status 2).
- A Go binary on a Debian-family base (such as `distroless/static-debian13`); another base fails the content check on
  its first publish.
- Release tags are the full lowercase commit SHA. Short SHAs or version tags are stray tags: kept forever, with what
  they reach.
- With `-delete`, `-image` and `-package` name the same GHCR package; otherwise status 2. Retention walks the tags of
  one and deletes in the other, and a job token may delete in every package linked to its repository.
- The publish job has `concurrency` per commit and a time limit well under an hour, so a parallel run's push is younger
  than the hour retention never touches.
- Never move a tag by hand and attach nothing by hand; rerun only a recent failed publish (one whose image was already
  retired rebuilds it under a new digest). A stray tag retention cannot read stops every run until a person removes it.

**Deriving `-keep`.** The storage limit divided by one release's distinct compressed size, with room left: for example
500 MB of private package storage on GitHub Free and an image of 10 MB give at most 50; 15 uses 150 MB. The floor is
3: whatever `-keep` says, the newest three releases stay (the newest, the one before it as the usual rollback target,
and one more). A consumer's first run goes without `-delete`: its log shows the plan (`would delete` lines and
`kept <n> releases (-keep N)`), and deleting is switched on once the plan is right.
