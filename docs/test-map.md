# The test map

`TESTS.md` at a repository's top lists every test: its file, its level, the requirements it covers and the guarantees
it proves. `cmd/test-map` checks it against the tests the repository holds, so overlap and gaps show without a hand
audit: every test has its row at the level its suite runs it, every row's test exists, and every built feature and
README guarantee is covered.

## Running it

- **Go repositories:** a target in `make qa` that runs `go run github.com/zh0platform/commons/cmd/test-map`.
  Without `@` where the repository requires commons in `go.mod` (the version comes from there), else with `@<tag>`.
  It works under `GOFLAGS=-mod=readonly` and `GOTOOLCHAIN=local`.
- **Repositories whose qa runs in a container without Go:** a job of its own, named `test-map` and listed among the
  repository's checks: checkout, `actions/setup-go` pinned by commit with a Go at or above commons' `go` line and
  `cache: false`, then `go run github.com/zh0platform/commons/cmd/test-map@<tag>`. Locally the same command runs with
  the host's Go.

`go run` compiles the command on its first run: about 2 s with an empty build cache, under 0.1 s once it is cached
(commons' own checkout, Go 1.27.4 in a linux/arm64 container with 12 cores; a runner with fewer cores takes longer,
and `@<tag>` adds the download of one module).

Without an argument it checks the repository holding the working directory, from its top; `test-map report` prints
the report on it ("The report"). A default checkout is enough (it reads the index and the working tree, no history;
`report -base` also reads the base commit, which the clone must hold); a sparse one is not. It needs the module proxy
and a Go at or above commons' `go` line.

The check's exit status 0: the map matches, and one line gives the number of rows. 1: findings, one per line
(`TESTS.md:<line>: ...`, `<path>: ...`, or `<path>:<line>: ...` for a Go file that does not parse), then the missing
rows ready to paste into the table, then a count; a missing `TESTS.md` is a finding. 2: it could not run (an
argument, no Git work tree, Git failing), with the reason on standard error. Under `go run` a caller sees only 0 or
non-zero: Go reports 2 as 1 and prints `exit status 2`.

What it promises (commons' README, G-13 and G-14): it changes nothing, reads only through tracked paths inside the
repository (a link among them is followed only while it stays inside; one leaving it is a finding), and starts only
`git`: with fixed arguments, and for `report -base <ref>` only read-only commands, with the ref only after
`--end-of-options`. Git itself reads its own metadata and configuration as usual, as every `git` command in the
repository does.

## The format

The file is UTF-8 Markdown; a byte-order mark and CRLF line ends are fine. A line of three or more backticks or
tildes, indented by at most three spaces, opens a fence that a line of only the same character, at least as long,
closes; a backtick line whose text after the run holds another backtick starts a code span, not a fence. Inside a
fence nothing is a heading, a bullet or a table. The title is free. The sections are `## Tests` (required),
`## Features`, `## Kept` and `## Rules` (each optional, at most once); other sections are ignored, and prose is allowed
in all of them.

### The declaration block

One fence with the info string `testmap`, before the first `## ` heading. One fact per line; `#` starts a comment
line (there are no comments at the end of a line).

- `go <level>: <tags>`: the build tags one Go suite passes, separated by spaces, possibly none. One line per level;
  the untagged line, when there is one, comes first.
- `files <level>: <pattern>`: the files a pattern places at a level, one row each. `!` before the pattern excludes
  from that level only.
- `runs: <level> ...`: run levels, which hold hand-listed rows of runs no reader sees (a scanner, a fuzzer, a model
  check). A `go` or `files` line may also name a run level: its tests are still found and checked, and their rows
  count as run rows.
- `spec: <prefix> ...`: the id prefixes the report reads from the specification.

A level name is letters, digits, `_` and `-`; the levels are the ones these lines name.

**Go files.** Every tracked `*_test.go` file outside `testdata` and `vendor` folders, and with no path segment
starting with `.` or `_`, belongs to the Go reader. Its level is the first `go` line, in the block's order, whose tags
build it on linux/amd64 with cgo off and the running Go's release tags. So narrower tag sets come before wider ones:
with `go unit:` then `go database: database`, a file under `//go:build database || int` lands at database, and one
under `//go:build model && database` needs a line with both tags. A file that holds tests and builds under no line is
a finding. Its tests are the top-level functions the Go tool runs: `TestX(t *testing.T)`, `FuzzX(f *testing.F)`, and
`TestMain` only with `*testing.T`; benchmarks and examples are no rows. A file without tests needs no row.

**Patterns** match whole tracked paths from the top, case-sensitively. `*` is any run inside one segment, `?` one
character, `**` a whole segment standing for any folders (as the last segment, everything below). `{a,b}` offers
alternatives, at most 64 patterns in all. Every other character is literal. A level places what its patterns match
minus what its excludes match, in any order. A pattern line that places nothing, an exclude that removes nothing, a
file two levels place and a Go test file a pattern places are findings.

### Features

The ids that are built, one bullet each (an id at most once), continued on lines indented by two spaces:

- `- **FR-001**: label` or `- **FR-010** to **FR-016**: label`, the label in the specification's words (not
  compared);
- ` (critical)` before the colon marks an id whose failure loses data, crosses a trust boundary or harms another
  project; it needs a covering row at a test level, not only a run row;
- a README guarantee (`G-n`) appears here only with the mark; every README guarantee counts as built anyway.

An id that is no `G-n` must occur in `spec/REQUIREMENTS.md` or `spec/SPEC.md`, as a whole id or as a member of a range
written there (`NFR-010 to NFR-016`, `H-1–H-3`): the check reads each of the two the repository tracks and takes the
ids of both. A specification is foreign text, so a range there that these rules cannot expand is skipped. With
neither file tracked, the Features list is its own source.

### Tests

One table, `| Test | File | Level | Requirements | Guarantees |`. Who claims a row's file decides its form:

| The file is | Test | Level |
|---|---|---|
| a Go test file | a function the Go reader finds there, one row each | the one its `go` line gives |
| placed by a `files` line | empty, one row for the file | the one its line gives |
| claimed by no reader | the run's name | a run level |

Requirements and Guarantees hold ids separated by commas, ranges joined by an en dash (`G-9–G-14`, `NFR-010–NFR-016`:
both ends have one prefix and plain digits, the second larger; a leading zero keeps its width, so `NFR-9–NFR-010` and
`NFR-009–NFR-10` are findings; at most 1,000 members), or `—` when the row pins none. A hyphen where the en dash
belongs makes one token that is no known id. `G-n` stands only under Guarantees, and a rule's `R-n` under
Requirements. Backticks around Test and File are optional; a pipe never stands inside a cell, not even in code. An
empty cell is a finding ("ids not filled"), so a pasted row stays red until someone fills it. Every id a row names
must be known: a Features id, a README guarantee or a rule.

### Kept

Optional: `| Id | Levels | Reason |`, one id tested at two levels on purpose. The levels (at least two, no run level)
each have a test row citing the id, and the reason names the fault the second level catches.

### Rules

`- **R-n**` bullets: the repository's own rules that its tests check, one line each, each id once.

### README guarantees

The root README's `## Guarantees` entries carry their id in one place, each id once, and name no tests; an entry
starts at a `- ` line and continues on lines indented by two spaces. The map names their tests: an entry line that
holds `Tests:`, `**Tests**:` or `**Tests:**` outside code spans is a finding at that line, which the comparison prints
among its own (it does not stop it, and `report` counts it); prose between entries, fences and other sections are not
read:

```markdown
- **trust**: G-1. Reads only. The command changes nothing it reads.
- **cleanup**: G-2. Ends what it starts. Every process it starts has ended when it exits.
```

## Examples

Each example is a whole `TESTS.md`; a test in commons runs each through the check.

A Go service:

````markdown
# Test map

```testmap
go unit:
go database: database
go e2e: e2e
runs: scan
```

## Features

- **FR-001** (critical): a member signs in only with a valid token.
- **FR-002** to **FR-004**: bookings, cancellations and the waiting list.

## Tests

| Test | File | Level | Requirements | Guarantees |
|---|---|---|---|---|
| `TestTokenChecks` | `auth/token_test.go` | unit | FR-001 | G-1 |
| `TestSignInAgainstTheDatabase` | `auth/store_test.go` | database | FR-001 | — |
| `TestBookings` | `booking/booking_test.go` | database | FR-002–FR-004 | G-2 |
| `TestE2EBookAndCancel` | `test/journey_e2e_test.go` | e2e | FR-002, FR-003 | — |
| `zap` | `.zap/rules.tsv` | scan | — | G-1 |

## Kept

| Id | Levels | Reason |
|---|---|---|
| FR-001 | unit, database | the database test finds a token row the unit test cannot see |
````

A Dart app:

````markdown
# Test map

```testmap
files host: test/**/*_test.dart
files host: !test/guards/**
files guard: test/guards/*_test.dart
files device: integration_test/*_test.dart
```

## Features

- **F-1** (critical): a member signs in through the tenant's realm.

## Tests

| Test | File | Level | Requirements | Guarantees |
|---|---|---|---|---|
|  | `test/sign_in/sign_in_test.dart` | host | F-1 | G-1 |
|  | `test/guards/imports_test.dart` | guard | R-1 | — |
|  | `integration_test/sign_in_test.dart` | device | F-1 | — |

## Rules

- **R-1**: a feature is used only through its public file.
````

A Node frontend:

````markdown
# Test map

```testmap
files unit: src/**/*.test.ts
files e2e: e2e/*.spec.ts
runs: a11y
```

## Features

- **FR-101**: the booking page lists the week's sessions.

## Tests

| Test | File | Level | Requirements | Guarantees |
|---|---|---|---|---|
|  | `src/booking/week.test.ts` | unit | FR-101 | — |
|  | `e2e/booking.spec.ts` | e2e | FR-101 | G-1 |
| `axe` | `e2e/axe.config.json` | a11y | FR-101 | — |
````

Scripts:

````markdown
# Test map

```testmap
files script: scripts/check-*.sh
```

## Tests

| Test | File | Level | Requirements | Guarantees |
|---|---|---|---|---|
|  | `scripts/check-allowlists.sh` | script | — | G-1 |
|  | `scripts/check-names.sh` | script | R-1 | — |

## Rules

- **R-1**: no file names a product.
````

## The findings

Each finding is printed once and says what to change. A map that does not read as the format gets only its format
findings; a Go file that does not parse is reported once, and its rows are not reported again.

| Finding | Fix |
|---|---|
| A test or placed file has no row | paste the printed row and fill its ids, or first extend a row the message names |
| A row's test is not found, or its file is not in Git, or nothing places it | fix the row, stage the file, add a `files` line, or remove the row |
| A token is no known id, or an id stands in the wrong column | list the id, or move it |
| A Features id, a README guarantee or a critical id is not covered | map the test that proves it |
| A row's level differs from the derived one | write the derived level |
| An id cell is empty | write the ids, or `—` |
| The map does not read as the format | the message names the line and the expected form |
| A pattern places nothing, an exclude removes nothing, two levels place one file | fix the pattern |
| A Kept entry no longer holds | fix or remove the entry |
| A Features id is not in the specification | list only ids the specification names |
| A tracked file is no regular file on disk | check out the whole repository, or remove the link leaving it |
| A Go test file builds under no `go` line, or does not parse | add the `go` line its suite needs, or fix the file |

## Limits

- One level per Go file, judged on linux/amd64 with the running Go's release tags; a test file only for another
  platform or for cgo is a finding.
- Tracked files only: a new file counts once `git add` has staged it.
- `.plimsoll.toml`'s test kinds are a separate declaration; nothing compares them with this block.

## The report

`test-map report [-base <ref>]` shows where tests overlap or are missing, from the map, the tests the check finds and
the specification. It exits 0 whatever it finds, and 2 when it cannot start, with the reason on standard error:
an argument, no Git work tree, Git failing, anything that stops the check before it compares (no `TESTS.md`, one not
in Git, a map or README guarantees that do not read as their format), a specification file that cannot be read, or
a base it cannot read. Other findings of the check do not stop it; its first lines then say how many there are, since
its lines may move once they are fixed.

Its first line gives the number of the map's rows, run rows included. It counts each test row once, at the level the
check derives, with the ids the check knows; a row whose test the check does not find in a file it read (for instance a
gone test or file, a Test cell the check refuses, or a file whose own finding is printed) counts nowhere. Run rows take
no part. A row's ids are a set. Then it prints the critical ids, each with the levels of its test rows in map order; one
count line per kind of candidate; and the candidates, each by the key a disposition cites, with its rows below (map
line, Test, File, level):

- (1) one id cited by several test rows at one level: `(1, <id>, <level>)`;
- (2) one id cited at several levels, unless its Kept entry names every one: `(2, <id>)`; rows at levels Kept names
  are marked `kept`;
- (3) a test row whose two id cells are `—`: `(3, <Test>, <File>)`, or `(3, <File>)` for a placed file;
- (4) with a base, a test row whose base version cited an `R-n` that the base's Rules listed and Rules no longer lists:
  `(4, <Test>, <File>)`, or `(4, <File>)` for a placed file;
- (5) a specification id no Features entry lists: `(5, <id>)`. Specification ids are the whole ids of the two
  specification files, range members included, of the form `<prefix>-<digits>` with an optional capital letter, whose
  prefix the block's `spec:` line names, else one a Features id that is no `G-n` has before its numbered end
  (`NFR-SEC-01` gives `NFR-SEC`).

A test row that is the only test row of a critical id is marked `protected` in every line it is in, naming each such id:
it is never a candidate for removal, though it still counts when another row's duplicate is judged. Lines of (1) to
(4) are grouped by kind, then ordered by the map line of their first row, then by key; (5) by id.

On the Go service example above (with a specification naming FR-001 to FR-004), `test-map report` prints:

```text
TESTS.md report: 5 rows

Critical ids:
  FR-001: unit, database

Candidates:
  (1) one id at one level in several test rows: 0
  (2) one id at several levels, not all Kept: 2
  (3) rows pinning nothing: 0
  (4) rows whose rule is gone: 0
  (5) specification ids no Features entry lists: 0

(2, FR-002)
  line 21: TestBookings in booking/booking_test.go at database
  line 22: TestE2EBookAndCancel in test/journey_e2e_test.go at e2e

(2, FR-003)
  line 21: TestBookings in booking/booking_test.go at database
  line 22: TestE2EBookAndCancel in test/journey_e2e_test.go at e2e
```

**`-base <ref>`** marks the lines that changed since that commit, so a slice close and a merge look only at their own.
Pass the commit the branch started from (`git merge-base origin/main HEAD`), one that passed the check: the report
reads the base's `TESTS.md`, `spec/REQUIREMENTS.md` and `spec/SPEC.md` from Git, takes the base map as written (each
row at its written level, with the ids its cells name) and does not read the base's tests. The header then names the
ref and its commit, each count line adds how many are new and changed, and each line is marked:

- `[new]`: no line with its key was in the base's report; every (4) line is new, and against a base without
  `TESTS.md`, or whose `TESTS.md` has no `testmap` block, every line is;
- `[changed]`: one of the test rows citing its id (for (3) its row) has another level or other ids, joined or
  left, or for (2) its Kept levels changed.

A last line lists the critical marks removed since the base, in the base's order, or `none`. The ref is verified as a
commit first (a ref the clone lacks, an empty one or one that names no commit stops it); only the commit's id reaches
`git ls-tree` and only the object ids it lists reach `git cat-file blob`. A link at one of the three files is followed
inside the base tree, from file to file; one leaving it, missing, written with `..` after a folder name (`a/../b`) or
not ending in a file's name (`map.md/`, `map.md/.`), passing through a linked folder, or more than 40 in a row stops it,
as does a folder or submodule at one of the paths; a linked folder in one of the paths makes that file absent, as the
check reads it. A base map that has a `testmap` fence and does not read as the format (a block after the first heading
included) stops it, with its findings as `<ref>:TESTS.md:<line>: ...`.

Every `git` it starts runs with `GIT_NO_LAZY_FETCH=1`, so in a partial clone a base object the clone lacks stops it
instead of being fetched; that needs Git 2.45 or later, and in a partial clone `-base` refuses an older Git. With a
ref given, the trust promise reads: it starts only read-only `git` commands, with the ref only after
`--end-of-options`.
