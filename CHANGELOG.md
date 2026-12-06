# Changelog

Versions follow semantic versioning. While the module is `v0`, a breaking change to an exported name is a new minor
version, noted here for its users.

## v0.12.0

Additive:

- `cmd/workarounds`: lists a repository's workaround markers and squawk ignores, and fails on a marker without its
  exit (`remove when …`), on a limit without a `measured:`, `derived:` or `choice:` note, and on a Go limit set as a
  margin on another. Its report keeps workarounds and limits without a stated basis in separate sections and counts,
  never one total. It also reads bounds written in
  place (Go: `context.WithTimeout` and `WithDeadline` and their `Cause` forms, `time.After` and `time.NewTimer`, a
  `select` case included, any `Timeout` field set in a literal or by assignment; Dart: `Duration(...)` passed to
  `.timeout`, `Future.delayed`, `Timer` or a `*timeout`/`*limit` argument), and `-limits-max <count>` fails when the
  repository has more limits than the count. A `choice: <who>, <why>` note is a basis, counted on its own
  `choices N` line and held by `-choices-max <count>`; a `measured:` or `derived:` note naming the project's own SPEC,
  REQUIREMENTS or PLATFORM.md without `owner YYYY-MM-DD` is refused; a Go limit set as another limit of the same
  package plus or minus a literal is a margin finding; a constant inheriting an `iota` value is no limit.
  docs/workarounds.md; README G-15 and G-16.

Changed (products running `test-map` follow):

- `test-map`: a README `## Guarantees` entry that names its tests (`Tests:`) is a finding; `TESTS.md` maps them.
- `test-map report`: a row with an empty Test cell is keyed `(3, <File>)` and `(4, <File>)`, no longer
  `(3, , <File>)`; a disposition citing the old key cites the new one.

Changed bounds (no exported name changes; every product using `withdb`, `testdb` or `keycloak` gets them by updating
the module, and every product syncing `scripts/` runs `make sync-scripts`):

- `testdb`: `WaitForLockWait` connects and looks under its own `within` deadline, on a ticker: a server that stops
  answering fails the test at `within` with its "fewer than" message, and a look answered after `within` no longer
  counts.
- `withdb`: the setup has one bound, 8 minutes, over the leftovers listing, Compose's health wait, provisioning and the
  login forms; Compose's own `--wait-timeout` and the per-step and per-call bounds are gone. A setup that runs over
  fails with `setup failed: <step>: the setup took longer than 8m0s: ...`. A Docker call gives up its output pipes
  2 s after it ended, so a Compose plugin holding them no longer stalls the runner.
- `testdb`: its database calls in a test and in its cleanup are bound by `go test -timeout`, no longer by a minute or
  30 s each.
- `keycloak.Browser`: the client has no 30 s `Timeout` of its own; a request is bound by its context, else by
  `go test -timeout`.
- `scripts/install-release.sh`: one download attempt is bound (120 s) and retried; the connect bound and the bound on
  all retries are gone, the job's `timeout-minutes` ends them.
- The reusable `dependabot-group-merge.yml`: its job's `timeout-minutes` is 40, no longer 10, derived for the 100 pull
  requests it lists; a caller's run bills only the minutes it takes.
- docs/ci.md: each `timeout-minutes` a product copies needs its own `measured:` or `derived:` note from its own runs;
  `workarounds` fails on one without.

Fixed:

- `withdb`: a run's removal kills the project before `down`, so a one-off container the command left running
  (`docker compose run`, its client still attached) no longer survives it with the network and volumes it holds; the
  removal command a leftover line prints does the same.

## v0.11.0

Additive:

- `cmd/test-map report [-base <ref>]`: the test map's report: the critical ids with their levels, then the candidates
  (one id at one level in several test rows, one id at several levels not all Kept, rows pinning nothing, with a base
  rows whose rule is gone, specification ids not listed), each by the key a disposition cites; with `-base` the lines
  new or changed since that commit and the critical marks removed. Exit status 0 whatever it finds, 2 when it cannot
  start. docs/test-map.md, "The report"; README G-13 and G-14 take its promises (with a ref it starts only read-only
  `git`, the ref only after `--end-of-options`, and never fetches).
- The block's `spec:` line now names the prefixes the report reads.

## v0.10.0

Additive:

- `cmd/test-map`: the check of a repository's test map, `TESTS.md`, against its tests, run with `go run`: every Go
  test and placed file has its row at its level, every row's test exists, every built feature and README guarantee is
  covered. Exit status 0 (matches), 1 (findings, a missing map included) or 2 (could not run). The format, the CI forms
  and examples: docs/test-map.md. README guarantees G-13 (its exit statuses) and G-14 (it reads only inside the
  repository and starts only git).
- The README's guarantees carry ids (`G-1` to `G-14`) and name no tests; commons' own `TESTS.md` names them, and
  `make qa` runs the check (`make test-map`).

## v0.9.0

Additive:

- `cmd/sbom-retention`: the publish step of a private image as one command, run with `go run`: a CycloneDX SBOM
  attached to each platform manifest that has none (Trivy and ORAS, the consumer's own `bin/` tools), then the image
  package's retention (`-keep N`, default 15, at least 3; `-delete` to carry the plan out). Exit status 0, 1 (a
  platform without SBOM, or retention stopped) or 2 (could not start). docs/ci.md, "Publishing: SBOM and retention";
  README, guarantee "Image retention".

## v0.8.0

Additive (the shared scanning form):

- `scripts/shared.list` names the canonical scanning files products copy; `make shared-list` (part of `make qa`)
  checks it names exactly them, sorted, each a plain path (letters, digits and `._-`, no segment starting with a
  dot). README, "Shared scanning form".
- The canonical scripts take bff's versions: `scan-image.sh` and the ZAP allow-list fixtures join; every failed
  download is retried (`--retry-all-errors`); the allow-list probe no longer hangs when SIGPIPE is ignored.
- `make names` also reads `.tsv` and `.list` files.
- Trivy's allow lists gain a `licenses:` section: `.trivyignore.yaml` may name licences of Go modules beyond the six
  `scan-image.sh` allows (MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, MPL-2.0), never a copyleft one;
  `.trivyignore-base.yaml` names only the licences of the base image's own OS packages. `check-allowlists.sh` checks
  both, section by section.
- `scan-image.sh` adds two licence passes: the image's OS packages against the base list, the Go modules `go.mod`
  requires against the product list. Each fails when Trivy finds no package or one without a licence.

Documentation only:

- docs/ci.md: another organization allows the scope action by its full path,
  `zh0platform/commons/.github/actions/scope@*` (`zh0platform/commons@*` does not cover it: refused on agent's main,
  run 47108004238), with both entries comma-separated in one field (the first refusal was both saved as one entry).
- README, "The Linux run before a push": a test that swaps in a fixed `localhost` reaches the qa container's own
  loopback.

## v0.7.0

Additive; callers move their pin to this version's commit when they use `optional`.

- `scope`: a new input `optional` names checks that count as passing at the merged pull request's head when their
  latest runs there succeeded or were skipped (a model check the pull request skipped by its paths); `checks` still
  needs success. Any other conclusion, or no run, means everything runs.
- docs/ci.md: the reference ci.yml has a model job, run on a pull request that changes the model and skipped on main
  like qa, and runs qa on arm64 only on the Dependabot merge workflow's dispatch (actor `github-actions[bot]`).
- `make ci-form` (part of `make qa`, replacing `make scope-action`) runs the scripts of `scope` and
  `dependabot-group-merge.yml` as GitHub does, under `bash -eo pipefail`, against a stubbed `gh`: the pull request and
  push cases of scope and the merge cases.
- `dependabot-group-merge.yml` reads a pull request through gh's `--jq` and needs neither jq nor bash 4.
- `scope`: the `skip` description says it is empty on a pull request.
- `cmd/qa-linux`: the verdict it prints after a run is the record's; it printed "fail: no go test package ran" after
  every exit-0 run while the record said pass.

## v0.6.1

Fixed in the CI form, same inputs and outputs:

- `scope`: a path set no changed file matched ended the step with an error (GitHub runs a bash step with `-e`, and
  grep's "no match" stopped it), so on such a pull request the scope job failed and every job ran. It now lists the set
  in `unchanged`. A set with an empty expression counts as changed. `make scope-action` runs the action's script as
  GitHub does against a stubbed `gh`.

Callers move their pin to this version's commit.

## v0.6.0

Additive, no breaking change:

- `cmd/qa-linux`: runs a repository's `make qa` in a local linux/arm64 container of its Go image, the arm64 run before a
  push that lets pull requests run qa on x64 only, and writes a run record (README,
  "The Linux run before a push"). Its services start as sibling containers through the host's Docker socket.
- `withdb`: `PublishedHostVariable` (`WITHDB_PUBLISHED_HOST`) and `Published`. With the variable set, the runner hands
  the command its addresses at that host instead of the loopback; a product's code that reads a published port itself
  passes it through `Published`. Unset, nothing changes.

Fixed in the CI form (docs/ci.md), same inputs and outputs:

- `dependabot-group-merge.yml`: a refused merge is tried once more after 10 s (GitHub's "Base branch was modified"
  right after another merge); `workflow` takes one file per line, each dispatched once anything merged, also when the
  run fails later, and a failed dispatch fails the run; a group pull request merges only when every latest GitHub
  Actions run at its head is done as success, skipped or neutral and every named check succeeded.
- `scope`: a named check is green only when every latest run of it succeeded; a pull request of 3,000 files or more
  (GitHub's file-list limit) counts every path set as changed.

Callers move their pin to this version's commit.

Adoption of cmd/qa-linux, per product (bff first; the agent and Membership core in their own stories):

1. `go.mod` requires `github.com/zh0platform/commons v0.6.0`.
2. A Makefile target, with the Go image pinned by digest at `go.mod`'s Go minor version and the product's ignored
   evidence folder:

   ```make
   QA_LINUX_IMAGE := $(shell sed -n 's/^FROM .*\(golang:[^ ]*@sha256:[0-9a-f]*\) AS build$$/\1/p' Dockerfile)
   qa-linux:
   	go run github.com/zh0platform/commons/cmd/qa-linux -image '$(QA_LINUX_IMAGE)' -records <ignored folder>
   ```

   A product without a Dockerfile build stage on `golang` names the image itself (`golang:<version>-<os>@sha256:…`).
3. Code that reads a published port with `docker compose port` (a test helper of its own stack) wraps the answer in
   `withdb.Published`; addresses from the runner need nothing. A bind mount in its own Compose files takes its source
   from the checkout or the temporary folder (`t.TempDir()`), both mounted at their host paths.
4. One green `make qa-linux` on the product's head, its record cited at hand-over, then its pull requests drop qa on
   arm64 (the CI change goes through the story that owns the product's workflows).

The agent: its runner and helpers follow steps 1-4; a helper of its own that dials a published port is step 3.
Membership core: also builds its service image in e2e; that build goes through the same socket and needs nothing more.

## v0.5.0

Additive, no breaking change:

- The CI form (docs/ci.md): the composite action `.github/actions/scope`, which answers what a run must repeat (on a
  push to main, nothing when the pushed tree is a merged pull request's head tested green; on a pull request, which path
  sets are unchanged), and the reusable workflow `.github/workflows/dependabot-group-merge.yml`, one run that merges
  every green Dependabot group pull request and then starts CI on the default branch once. This repository's own CI
  uses the action.

Adoption, per repository on GitHub Free: its ci.yml, dependabot.yml and dependabot-merge.yml take the form of
docs/ci.md, pinning the action and the workflow by full commit SHA with this version as the comment.

## v0.4.3

Fixed:

- `nettest`: `ServerCertificate` issues certificates valid for 397 days, no longer ten years. Apple's TLS stacks (iOS,
  macOS: dart:io, ASWebAuthenticationSession, `security verify-cert`) refuse a server certificate valid for more than
  825 days, even from a trusted private authority; 397 days also stays inside the 398-day rule for public roots. The
  authority from `NewAuthority` keeps its ten years. No API change.

## v0.4.2

Fixed:

- `withdb`: parallel first sign-ins to a freshly imported realm lost all logins but one (a redirect back to the form,
  Keycloak logging `expired_code`) when the realm file declared key providers without an HMAC and an AES one: Keycloak
  creates such a key on first use, without a lock. Before the command starts, the runner now opens each imported
  realm's login form once, through Keycloak's built-in `account-console` client, which a realm file must leave in
  place. No API change.

## v0.4.1

- `withdb`: the Keycloak image is 26.8.2-3, which carries the JDK fix for Java4Shell (CVE-2026-114938, a pre-auth
  heap overflow on x86-64 CPUs with `avx512vbmi`); 26.8.2-2 is affected where CI runs on such hosts. No API change.

## v0.4.0

Breaking, for every product on the module (bff follows in its switch; the agent and Membership in their own stories):

- The runner's fields left `testdb.Product` for the new `withdb.Product`, which embeds a `testdb.Product`: `Project`,
  `Names`, `Refused`, `Root`, `Realms`, `Files`, `Browser` and `Quiet` moved unchanged. `withdb.Run` takes a
  `withdb.Product`; `withdb.Product.Check` checks the database fields (through `testdb.Product.Check`), then its own.
  Migration: keep the database fields in a `testdb.Product` for the tests, and build
  `withdb.Product{Product: <it>, Project: …, Root: …}` in the runner.
- `testdb`: `NewForwarder` returns `(*Forwarder, error)` and refuses a database that did not come from
  `NewPlaintext`, since its relay speaks plaintext. A product's wrapper fails its test on the error.

## v0.3.0

Breaking, for every product on the module (bff follows in its switch; the agent and Membership start on v0.3):

- The module path is `github.com/zh0platform/commons`: a public repository, fetched through proxy.golang.org with Go's
  default settings, with no `GOPRIVATE`, token or integration. A product changes its import lines and its `go.mod`.
  The tags up to v0.2.0 stay in the repository as history; under the new path the Go command refuses them, since
  their `go.mod` names the old path.
- `testdb`: `RestoreLikeInfra` dumps without the rows of unlogged tables (`--no-unlogged-table-data`), as
  infrastructure's dump does. An unlogged table arrives in the copy empty.

Fixed:

- `testdb`: `RestoreLikeInfra`'s server-side programs (pg_dump, pg_restore, the dump's removal) get no rows, so a
  program that exits without reading its input can no longer fail the restore with a broken pipe. A failing program
  still fails the test, naming it.

Additive:

- `standin`: `StandIn.Profile`, the profile a stand-in was made with.

Internal: the embedded Compose files are named `compose.<service>.yaml`.

## v0.2.0

Breaking, for every product on the module (bff follows in its switch; the agent and Membership start on v0.2):

- `withdb`: `Start` and the type `Stack` with its methods `Published`, `Run` and `Close` are gone. A runner `main` parses its flags and exits
  with `withdb.Run(product, command)`, which prints its errors (each line after `withdb: `) and answers the exit
  status by the same rule as before; an empty command is refused before the stack comes up.
- `testdb`: `ClosedPort`, `Authority` (with its methods `PEM` and `ServerCertificate`) and `NewAuthority` moved, unchanged,
  to the new package `nettest`.
- `withdb`: `<prefix>DEVTOOLS` is no longer inherited by any run; with `Product.Browser` the service name `chrome`
  belongs to the module, and a product file's `chrome` block merges into it (give flags as its `command` list only).
- `keycloak`: a `Realm` client holds its `RedirectURIs` slice, so two client values no longer compare with `==`.

Additive:

- `standin`: an identity provider's keys and key set for tests (keycloak and auth0 paths, rotation, failure, held and
  replaced answers, fetch counts) and tokens with exactly the caller's header. Its held fetch answers with the state at
  its release; a stand-in that answered with the state before the wait behaves differently for a test that changes
  the state during a hold.
- `testdb.Product.Browser` and `testdb.Product.PlaintextLogins`; `Forwarder.DropAnswerAfter(tag, skip)`;
  `keycloak.Realm` clients' `RedirectURIs`. The module requires `github.com/go-jose/go-jose/v4`.
- `withdb`: provisioning has a bound of its own instead of what is left of the start's, so an expired one is named
  truthfully. A test pins the relay's cleanup against a server that stopped reading.

## v0.1.1

Fixes, no change to an exported name:

- `withdb`: a run removes a folder only once it made it; a failure to make it leaves everything as it was. The leftover
  report's Compose call gets the run's filtered environment and ends on a stop signal. A setup error names the bound
  that expired (start, provisioning or a port lookup) instead of always the start bound. Each bound states how it was
  measured.
- `testdb`: `Check` refuses `localhost` among `Names` in any case and with a final dot, and a relative `Realms`. The
  relay's cleanup closes the server side of each connection too, so a relay blocked writing to a server that stopped
  reading ends.
- `RestoreLikeInfra` (in `v0.1.0` already, noted here): the dump's removal reads the copied row first, so it no longer
  races the server's write (a broken pipe).

## v0.1.0

The database test tooling, moved from bff's `test/` and freed of every product name:

- `withdb`: a library around one run's stack (`Start`, `Stack.Published`, `Stack.Run`, `Stack.Close`) instead of a
  command; a product keeps a small runner `main` with its flags. Compose files ship embedded and are written to a
  per-run folder. Every Compose call and the command get the inherited environment without the product's refused
  variables, without Compose's own and without the runner's names. Leftover reports cover run folders too.
- `testdb`: a `Product` describes a product (prefixes, logins, statements, template, schema, migration step, refused
  variables, Compose files); `Check` validates it before any Docker call. Settings come back as plain `Settings`.
  Provisioning turns off every statement-logging setting. `RestoreLikeInfra` takes the logins that get CONNECT. The
  relay's message cap is 1 MiB; a connection that ends either way closes both sockets; the test's cleanup closes every
  accepted connection.
- `keycloak`, `totp`: as they were.
