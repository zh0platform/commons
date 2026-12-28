# commons

Shared Go code of the owner's products, imported as `github.com/zh0platform/commons`. Today it holds test
tooling: a runner that starts one run's own PostgreSQL (and, if asked, Keycloak and Chromium) as a Compose project and
runs a command against it, per-test databases cloned from a template, a PostgreSQL protocol relay for lost-commit
tests, a test certificate authority, the key side of a test identity provider, Keycloak sign-in helpers and
second-factor codes, and the check that a repository keeps Go's post-quantum TLS defaults. One CI command: the
publish step of a private image (its SBOMs and its package's retention).

**Non-goals.** Anything of one product's own logic: its tables, setting names, tenants or migrations. Secrets or one
deployment's settings. Python or Node tooling. Production code arrives only after its own design.

**What moves in.** Code moves in only when it is the same in several projects for a reason that is not the product.
The owner decides. This module is no place for new code that one project needs: such
code stays in that project until a second one needs the same.

## Packages

| Package | Holds |
|---|---|
| `withdb` | `Run`: starting one run's stack, running the command, removing the stack; the embedded Compose files |
| `testdb` | the product description (`Product`), provisioning, per-test databases, the restore like infrastructure's, the relay |
| `nettest` | a loopback port nothing listens on, the test certificate authority |
| `faultrelay` | a relay between a program and a test system that holds, cuts or loses one stated request or answer, or refuses connections, and records each request's fate |
| `netfault` | the four network faults the products' tests share, put on a Toxiproxy proxy ([Network faults](#network-faults)) |
| `standin` | an identity provider's keys and key set for tests, and tokens signed with exactly the header the caller states |
| `keycloak` | where the run's Keycloak is, a client that trusts it, what a realm file declares, the sign-in through its form |
| `totp` | RFC 6238 codes |
| `pqtls` | `Check`: a repository's test fails when its tracked files leave Go's post-quantum TLS defaults (a `tlsmlkem` or old `default=go1.N` setting, a `go` line before 1.24, `CurvePreferences`, a `tls.Config` without `MinVersion`, a version other than TLS 1.2 or 1.3) |
| `golive` | the go-live record: one strict JSON file per qualification run of a product or a server, its reader and writer ([golive/README.md](golive/README.md)) |
| `capacity` | the k6 load harness: `lib` finds how much load one replica carries and writes a hashed record, `Dockerfile` builds its k6 ([capacity/lib/README.md](capacity/lib/README.md)) |
| `cmd/qa-linux` | the command that runs a repository's `make qa` in a local linux/arm64 container and writes its run record |
| `cmd/golive` | checks a go-live record, or finishes one from a capacity bundle and the operator's file ([golive/README.md](golive/README.md#the-command)) |
| `cmd/disk-fault` | a small volume that a test fills or turns read-only under a running product, as root on Linux ([Disk faults](#disk-faults)) |
| `cmd/sbom-retention` | the publish step's command: a CycloneDX SBOM per platform manifest, then the image package's retention ([docs/ci.md](docs/ci.md#publishing-sbom-and-retention)) |
| `cmd/test-map` | the check of a repository's test map, `TESTS.md`, against its tests: every test has its row at its level, every feature and guarantee is covered ([docs/test-map.md](docs/test-map.md)) |

The CI form other repositories follow on GitHub (fixed job names, a push to main that repeats nothing its pull request
tested, one weekly merge of Dependabot's group pull requests), with its shared action `.github/actions/scope` and
reusable workflow `.github/workflows/dependabot-group-merge.yml`: [docs/ci.md](docs/ci.md). The night mutation job's
steps are the action `.github/actions/night` ([its README](.github/actions/night/README.md)). Callers pin each by full
commit SHA.

## Using it

A product describes its database once, in a `testdb.Product` (its variable prefix, logins, statements, template,
schema, migration step), and its tests call `testdb.New`, `NewMigrated` or `NewPlaintext` with it. Its small runner
`main` wraps that in a `withdb.Product` (the project prefix, the certificate names, the variables it refuses, its root,
realms, Compose files, browser and quiet switches), parses its flags and exits with `withdb.Run(product, command)`; the
package documentation of `withdb` states the exit rule. `internal/selftest` is a complete example: the module's own
test product, a shop.

The services are `postgres` (container port 5432), with a realm folder `keycloak` (8443, network alias `idp.test`) and,
with `Browser`, `chrome` (DevTools on 9222, its address handed to the command as `<prefix>DEVTOOLS`; a product's
Compose file may give its `command` list as Chromium flags), all on ephemeral loopback ports, on a network named after
the run. A runner in a container (`/.dockerenv`) attaches its container to that network once the services are healthy
and hands out their names there instead: `postgres.<run>` port 5432, `https://idp.test.<run>:8443`, chrome's IPv4
address on the network with port 9222, and `WITHDB_NETWORK=<run>`; a product's code that reaches one of its own Compose
services takes its address from `withdb.Service`. The server certificate names `127.0.0.1`, `::1`, `postgres`,
`idp.test` and the product's `Names`, each name also as `<name>.<run>`, never `localhost`. The variables handed to the command and to Compose,
and the server-flag variable a product's own Compose file may set (`<prefix>PG_FLAGS`), are listed in the `withdb`
documentation; they carry the product's prefix.

With a realm folder, the runner opens the login form of each realm its JSON files import once before the command
starts, through Keycloak's built-in `account-console` client, which a realm file must leave in place. Keycloak creates
a realm's missing HMAC or AES key (a realm file that declares key providers without them) on its first use, without a
lock, and parallel first sign-ins to that realm then lose all logins but one; after the opened form the keys exist.

**A fault at a stated request.** `faultrelay` stands between the program under test and a test system, passes every byte
on as it came, and breaks one thing at the request a test names: `CloseFirst` (the client's connection closes before
the target is dialled), `HoldRequest`, `CutBody` (the target gets half of the body), `HoldAnswer` and `CutAnswer`. A hold
ends by `Deliver`, `Drop`, its client leaving (`UntilClientLeaves`) or the test's end. `Requests` records what became of each
request: `sent`, then `landed` with the target's status, `lost` before the target had it whole, `cut` when it landed and the
client did not get the answer, or `unanswered`. All counts only grow, so a wait misses nothing.

```go
// The second PUT is held; its writer dies; it still lands. The observer writes the test's own trace.
relay := faultrelay.New(t, storeAddress)
relay.Observe(func(q faultrelay.Request) error {
	if q.Method != http.MethodPut || q.Fate == faultrelay.Unanswered {
		return nil
	}
	return trace.Write(q.N, string(q.Fate), q.Status) // sent, landed, lost, cut; an error fails the request
})
relay.Arm(faultrelay.Arming{Method: http.MethodPut, Skip: 1, Fault: faultrelay.HoldRequest})
writer := startWriter(t, relay.Endpoint())
relay.Await("the second PUT held", func() bool { return relay.Held() == 1 })
writer.Kill()
relay.Deliver()
relay.Await("it landed", func() bool {
	puts := slices.DeleteFunc(relay.Requests(), func(q faultrelay.Request) bool { return q.Method != http.MethodPut })
	return puts[1].Fate == faultrelay.Landed && puts[1].Status == http.StatusOK
})

// In front of a TLS server: bytes only. Its second connection closes at once; then none is accepted for a while.
raw := faultrelay.NewRaw(t, databaseAddress)
raw.CloseFrom(2)
raw.Refuse()
raw.Resume()
```

```go
// Each DELETE after the first is held until its client gives up.
held, left := relay.Held(), relay.Left()
relay.Arm(faultrelay.Arming{Method: http.MethodDelete, Skip: 1, Every: true,
	Fault: faultrelay.HoldRequest, UntilClientLeaves: true})
cancelled := startDeletion(t, relay.Endpoint())
relay.Await("a DELETE held", func() bool { return relay.Held() == held+1 })
cancelled()
relay.Await("its client gone", func() bool { return relay.Left() == left+1 })
relay.Deliver() // whatever is held by now goes on, and no later DELETE is held

relay.Arm(faultrelay.Arming{Every: true, Fault: faultrelay.CloseFirst}) // the store is unreachable
relay.Arm(faultrelay.Arming{})                                          // and back

// One relay behind the other: a marker before the store sees a request, and one before its answer goes back. A marker
// that cannot be written fails the request.
recorder := faultrelay.New(t, relay.Address())
recorder.Observe(func(q faultrelay.Request) error { return markers.Write(q.Method, q.URL.Path, string(q.Fate)) })
```

**The Linux run before a push** (the arm64 run of a repository whose pull requests run qa on x64 only).
A repository adds one Makefile target:

```make
qa-linux:
	go run github.com/zh0platform/commons/cmd/qa-linux -image '<golang:tag@sha256:digest>' -records <ignored folder>
```

`go run` fetches the command at the version the repository's `go.mod` pins: no copy, no second pin. The image is the
repository's Go image, pinned by digest, with the Go minor version of `go.mod`'s `go` line (a repository with a
Dockerfile reads its build stage's `FROM`, so the run uses the production image's Go, kept current by Dependabot). The
command builds a local image from it with the Docker CLI, Compose and Buildx added (`cmd/qa-linux/Dockerfile`) and
runs `make qa` in it on `linux/arm64`, with the host's Docker socket:

- **Sibling containers.** withdb's and Compose's services, and images a repository's e2e builds, start beside the qa
  container through the socket. A withdb runner in the qa container attaches it to its run's network and hands out
  the services' names there (above); a product's code that reads one of its own services' addresses takes it from
  `withdb.Service`.
- **Host paths.** The checkout, its Git folder (a worktree's too) and the workspace file `GOWORK` names with its modules
  are mounted at their host paths, so a bind mount in a Compose file (a realm folder) names a path the Docker host has.
  The temporary folder (`TMPDIR`) is a Docker volume of the run, removed after it, at its own path on the Docker host:
  a folder from `t.TempDir()` can be bind-mounted too, and file locks hold there, which they do not on a folder Docker
  Desktop shares from macOS. The host's Go module and build caches
  and its user cache folder (`XDG_CACHE_HOME`, otherwise `~/.cache`) are mounted the same way; the repository's `bin/`
  is `bin/linux-arm64/` inside, so the host's tools and the container's never replace each other.
- **Limits.** The qa container gets 4 CPUs and 8 GiB of memory; `-cpus` and `-memory-gib` set others. The services
  beside it have their own.
- **Run record.** `<UTC time>-<short commit>-qa-linux.txt` in the records folder, the full output beside it as `.log`:
  the commit, `tree: clean` or each dirty path with its status and blob, the command, the platform, the image and the
  built image, the Go version, the limits, start and duration, the exit status, go test's counts (packages ok and failed, failing
  tests) and the log's size and SHA-256. Its `result` is `pass` only for exit status 0 with packages tested, none
  failed, on a clean tree that stayed as it was until qa ended (a commit, edit or rebase during the run keeps it from
  `pass`); otherwise it names each reason. The hand-over cites the record; the command exits with
  qa's status.

To run a product against a commons checkout before a release, set `GOWORK` as below: the record then names each other
module of the workspace file with its commit and its own clean or dirty tree, and any dirty one keeps it from `pass`.

## Disk faults

`disk-fault` gives a product a disk that can be full or read-only while the product runs. It needs root, Linux with ext4's
`trigger_fs_error`, and `mkfs.ext4`, `e2fsck` and `mount`; it acts only on volumes it made (G-16).

| Call | Does |
|---|---|
| `disk-fault create <path> <MiB>` | makes a volume of 64 to 16,384 MiB and mounts it at an empty folder; its whole size, with 1 GiB beside it, must be free in `/var/lib/disk-fault`, on ext4 or xfs |
| `disk-fault fill <path>` | fills it to the last block; again: fills what was freed |
| `disk-fault read-only <path>` | makes the file system read-only as after a disk error |
| `disk-fault restore <path>` | removes the filler; a read-only volume it also unmounts, checks and mounts again, so **stop the product first** |
| `disk-fault remove <path>` | unmounts the volume and **deletes it with everything on it**; the folder stays |

Exit 0: done. Exit 1: refused or failed, with one line that names the reason and, where a call can go on, which. Exit 2:
the command line is wrong. One call runs at a time. The path and every folder above it must be root's, and nobody else
may write to them.

What the product meets:

- Full: a new file can be created, its first write fails with `ENOSPC`. A file open since before takes one more write
  when that still fits its last block. The machine's own disk does not get fuller: the size was set aside at creation.
- Read-only: `write` and `fsync` on an open file fail with `EROFS`, as does opening one for writing; reads succeed. The
  mount options then say `emergency_ro`, not `ro`.
- After `restore` the data from before the fault is there.
- The volume's root holds `lost+found` and the filler, so the product's data belongs in a folder below it.

A container that has the volume keeps it in use after `restore` or `remove` unmounted it on the host: the call then says
so and keeps the data; stop the container and call again. Another root process that mounts or swaps files while a
call runs is not defended against.

## Network faults

`netfault.Apply(api, proxy, fault)` puts one fault on a proxy of a Toxiproxy the product's tests run, through
Toxiproxy's own Go client, and returns its removal. `faultrelay` is for one stated request or answer; this is for the
whole connection to a dependency.

| Fault | A client sees | After the removal |
|---|---|---|
| `Down` | a new connection refused or closed at once; open ones closed | new connections work |
| `Slow`, with `Delay` | every answer later by the delay | new and open connections work |
| `Silent` | the connection accepted, the request dropped before the dependency, no answer, no close | connections opened under it are closed; only new ones work |
| `Cut`, with `Bytes` | the answer ends after that many bytes with a normal close, on each connection | only new connections work |

A fault the proxy already has is an error. After any other error of `Apply` or of the removal the proxy's state is
unknown: reset it with the client's `ResetState`, which removes the faults of every proxy. A go-live record names
`down` and `slow` only.

## Development

`make fix` formats and tidies; `make qa` runs every check: format, vet, lint, `go mod tidy -diff`, the check that no Go,
YAML, shell, TOML or template file names a product (`make names`), the check that no script, workflow or hook sleeps
(`make sleeps`), the allow lists and their proof (below), the test map
(`TESTS.md` against the tests, `make test-map`; the format is in [docs/test-map.md](docs/test-map.md)), the unit,
database, network-fault and Keycloak tests on one stack under the module's own runner (`make tests`; `make unit` and `make keycloak`
run them apart), the runner as a real process (`make stack`) and govulncheck (`make vuln`). The tests need Docker;
`make install-betterleaks` installs the pinned scanner the allow-list check runs. `make flake TESTS=<regexp>` repeats
tests; `make mutate` runs mutation testing on the lines changed since `origin/main`. `make hooks` turns on the
pre-commit hook, which scans what is staged for secrets and runs the fast checks.

**CI** runs on every push to main and every pull request: `qa` on `ubuntu-24.04` and `ubuntu-24.04-arm`, and the
disk command as root on both (`make disk-fault`, only there: it mounts and unmounts, and fills the disk), and the
Secrets scan of every commit since `SCAN_SINCE` (Makefile) on a full clone. A finding prints its rule, file:line and
commit, never the value.

**Allow lists.** A scanner finding is silenced only in `.betterleaks.toml` (secrets) or `.trivyignore.yaml` (kept for the
shared check; the module ships no image). Each entry has an ID, a reason and an expiry, and fails `make qa` from its
expiry date; a Betterleaks entry names one file and one exact value. A real secret is rotated, never listed. A
product's ZAP list takes no entry for rule 10021 or 10038, which its scan judges High whatever ZAP's risk. Its URL is an
https host, or an http host of one label with a port (`http://app:8080/...`) for a scan inside the Compose network,
never a public host over http.

**Shared scanning form.** commons is the one source of the scanning scripts products run: `scripts/shared.list`
names them (the install, allow-list, secret and image scan scripts, the findings template, the list itself and the
allow-list fixtures under `test/allowlists/`), and `make shared-list` (part of `make qa`) fails when it names anything
else, misses one, or is not sorted bytewise. A Go product reads the list and the files from the commons version its
`go.mod` requires: its `make check-scripts` fails on any byte that differs, and `make sync-scripts` copies them (it
removes nothing; a file the list no longer names is printed and left to a person). A change goes in that order: change
commons and merge it; the product pins the merged main as a pseudo-version, runs `make sync-scripts` and runs green on
it; then commons is tagged on that commit, and the product moves to the tag. commons itself runs the
allow-list check and its proof, not the image scan.

**Updates.** Dependabot proposes Go modules, the workflows' actions, the three Compose images and the Docker CLI image
of `cmd/qa-linux` weekly, 7 days after a
release; security updates at once. Grouped minor and patch updates merge by themselves once the checks are green;
majors and Keycloak wait for a person.

**Developing commons together with a product.** The workspace root holds an ignored workspace file, `commons.work`
(with its `commons.work.sum`), that lists the product and `commons`. It is not named `go.work`, so no `go` command
below the workspace picks it up by itself. Name it for the commands that should use the checkout:

```bash
GOWORK=$PWD/../commons.work go test ./...
```

Without it, a product builds against the version its `go.mod` names, as CI does; `make qa` and `go mod tidy -diff`
always test that version. A product's `go.mod` moves only to tags.

**A product's CI and its Linux check before a push** need nothing for commons: no `GOPRIVATE`, no token. The module
comes through proxy.golang.org and is verified by sum.golang.org with Go's default settings.

**Leftovers of killed runs.** A run killed hard (SIGKILL, a cancelled CI job) is removed by its cleanup process (G-1).
What that removal could not remove, or a run whose cleanup process was killed too, stays; the next start of the same
product on the same machine prints, for each, a line with the commands that remove it, such as `docker compose -p
<project> kill --remove-orphans; docker compose -p <project> down --volumes --remove-orphans --rmi local && rm -rf
'<folder>'`. The next start removes none of them.

## Releases

Versions are tags `vMAJOR.MINOR.PATCH`, created only by the organization's admins and never moved or deleted: a wrong
release is followed by a higher version. While the module is `v0`, a breaking change to an exported name is a new
minor version with a note in `CHANGELOG.md` for its users. A release is proven by a product's CI on a candidate tag
(`vX.Y.Z-rc.N`) before the release tag goes on the same commit, whose own CI run is green.

Checked by hand before each release, since Dependabot does not see them, each only 7 days after its own release:
gomutants (Makefile), golangci-lint (`scripts/check-tools.sh`), Betterleaks and govulncheck (Makefile), the Go
toolchain (Makefile and `.github/workflows/ci.yml`) and the load generator's images, k6, xk6 and xk6-sse
(`capacity/Dockerfile`; the k6 version stands there twice).

## Guarantees

- **cleanup**: G-1. Runs. A run removes its Compose project (containers, network, volumes, locally built images) and its
  folder on every exit it makes itself: the command's end, a command that could not start, a failure before the
  command, a failed start, INT and TERM; each of these is checked for its containers, volumes, networks and built
  images. A failed removal keeps the folder for the next start to find, names the commands that remove the run, and
  answers at least 1 whatever the command's status; the removal passes only once Docker lists no network of the run's
  name. After a hard kill of the runner (KILL, or TERM then KILL of its process tree) its cleanup process, started
  before the run's folder in a session of its own, removes the run the same way once the runner and every Docker call
  it started have ended, and keeps the folder when that removal fails. Not removed: a run whose cleanup process was
  killed too, or whose container or machine stopped, or whose Docker did not answer; services a killed runner's
  command recreates after the removal; and a request Docker accepted before the kill that lands after the network
  check. What the next start of the same product finds on the same Docker daemon, from the same machine (a container:
  the same container) and the same temporary folder, it names with its removal commands; Docker objects made before the
  first container and folders under another temporary folder are not found.
- **trust**: G-2. A run changes only the project and folder it created; leftovers of other runs are reported, never
  removed. Its cleanup process acts only for that run, armed by the runner through a pipe; a stray stage variable
  changes nothing. Shown across processes, since the package allows one run per process.
- **trust**: G-3. Settings. The command gets this run's settings only (its addresses, the DevTools address,
  `WITHDB_NETWORK`, passwords and certificate material); no inherited setting of another run of the product, no inherited Compose setting and no
  inherited variable the product refuses reaches it.
- **trust**: G-4. Secrets. The run's passwords and the server key are in no file of the run's folder, in none of the
  module's output (standard error, the services' logs of a failed run included), and in no server log line from
  provisioning, whatever logging flags a product gives the server.
- **trust**: G-5. Plaintext. Over TCP without TLS the server admits only the product's plaintext logins (every product login
  when it lists none), and only on the plaintext-prefix databases; every other connection needs TLS (the
  administrator's socket inside the container is unchanged). The plaintext relay (`NewForwarder`) refuses any other
  database.
- **trust**: G-6. Tokens. A stand-in token's protected header is exactly the members its caller stated plus `alg` (and the
  stand-in's key ID when its own key signs), each replacing a caller's member of that name; nothing adds a `typ`, and
  the caller's header is not changed. The stand-in's private keys never leave it: the key set it generates holds public keys only.
- **ordering**: G-7. Realms. The command starts only after each imported realm answered its login form once, so parallel
  first sign-ins to a realm, each in its own browser, all succeed, also when its file declares no HMAC or AES key
  provider.
- **cleanup**: G-8. Tests. A test database and a relay end with the test that made them: the database is dropped and every
  connection the relay accepted is closed, also one blocked writing to a server that stopped reading. A fault relay
  ends the same way with requests and answers held or under way: every connection is closed, no goroutine is left, and
  nothing held is sent on.
- **cleanup**: G-11. Image retention. `sbom-retention` deletes only package versions that no surviving tag reaches and that
  are older than an hour, judged from the listing and tag list the registry gives; any doubt (a read that fails while its tag is present or
  listed again at the end, a malformed manifest, a tag list missing a tag GitHub lists, a listed version without id,
  name, creation time or a tag list in its container metadata) stops it before it deletes anything.
  Without `-delete` it deletes nothing; `-keep` is at least 3, and with `-delete` the image and package must name one
  GHCR package.
- **trust**: G-12. Secrets in commits. A push to main or a pull request fails at the Secrets workflow when a commit since
  `SCAN_SINCE` adds a secret the scanner recognises, in an added, a modified or a merge commit's file.
- **trust**: G-14. Test map reads. `test-map` changes nothing, reads only through tracked paths inside the repository it
  runs in (a link among them is followed only while it stays inside), and starts only `git`, waiting for each git it
  starts: with fixed arguments, and for `report -base <ref>` only read-only commands, with the ref only after
  `--end-of-options`, that never fetch; Git reads its own metadata and configuration as usual, except that `GIT_CONFIG`
  is not passed on.
- **ordering**: G-15. Fault relay. An observer (`Relay.Observe`) has returned from a request's `Sent` before the first byte of
  that request is written to the target, and from its `Landed` before the first byte of the answer is written to the
  client. Where the relay itself ends a request, the client's connection closes only after the observer returned from the
  request's last fate. `Requests` shows a fate the observer heard only after it returned. The relay's own `100 Continue`
  comes before `Sent`. Fates that follow from a connection that already ended (a client that left, `Refuse`, the test's end)
  are heard after it.
- **trust**: G-16. Disk fault's reach. `disk-fault` fills, makes read-only, unmounts and deletes only a volume it made: a
  loop-mounted ext4 file system labelled `disk-fault` whose image is the command's own file for that path. Any other
  path (a folder, a real disk, a loop volume made by hand, with or without the label) is refused before anything on it
  is touched.
