# Workarounds and limits

A workaround carries one marker in one form everywhere: `workaround: <limit>; remove when <exit>`. A limit (a
timeout, a bound, a wait) carries the basis it was set from: a `measured:` or `derived:` note, a `choice:` note when a
required behaviour cannot exist without some value, or a marker when it is a workaround itself. `cmd/workarounds` lists
every marker and squawk ignore of a repository, so the workarounds can be reviewed without a search, and fails on a
marker without its exit, on a limit without a basis and on a Go limit set as a margin on another.

## Running it

`go run github.com/zh0platform/commons/cmd/workarounds [-squawk-floor <migration>] [-limits-max <count>] [-choices-max <count>]`, as test-map is run: a target in
`make qa`, without `@` where the repository requires commons in `go.mod`, else with `@<tag>`. A repository whose qa
runs in a container without Go runs it in a job of its own, as `docs/test-map.md` describes for test-map.

It checks the repository that holds the working directory, from its top, whatever folder it starts in. A default
checkout is enough (it reads the index and the working tree); a sparse one is not, since a tracked file missing on
disk is a finding. Any argument other than these three flags is refused.

## What it reads

Every file Git tracks that is a regular file on disk, through a root opened at the top. Skipped: a path under a
`vendor` or `testdata` folder, a link and a path below a linked folder (never opened), a submodule, a binary file (a
NUL byte in its first 8,000 bytes, Git's own rule), and a generated file: Go by `go/ast`'s rule for the
`// Code generated ... DO NOT EDIT.` line, any other file by a leading comment line `Code generated ... DO NOT EDIT.`
or `GENERATED CODE - DO NOT MODIFY BY HAND`. A byte-order mark and CRLF line ends are read as usual.

**Comments.** In Go every comment the parser returns, one comment group being one block. In Markdown (`.md`) the prose:
a block is a paragraph or a list item, ended by a blank line, a heading, the next list item or a fence; quote markers,
the list marker and a task box are left out, and fences and code spans are not read. An HTML comment is CommonMark's
HTML block: it opens on a line starting `<!--` outside a fence, ending the block above, and closes on the line holding
`-->`; its lines are its text without the two marks, none a heading or a list item, and its end ends its block. In
Dart (`.dart`) the comments are those of Dart's own rules (its row under Limits): a nested block comment's lines are
comment lines, a comment-like line inside a string is none. In every other file a comment line is one whose first text
is `//`, `#`, `-- ` (with its space; in `.sql` any `--`), `/*` or `<!--`, or a line of a `/* */` or `<!-- -->` block
still open; consecutive comment lines are one block.

## Markers

A marker begins where `workaround:` (any case) starts a block line's text or follows a sentence end (`.`, `!` or `?`,
then a space). The block's lines are joined with one space. The limit is the text up to `; remove when`; the exit runs
to the first sentence end followed by a capital letter, the first note (see Limits), the next marker, or the block's
end.

```go
// Exit statuses. workaround: `go run` exits 1 for any non-zero status (golang/go#13440); remove when `go help run`
// no longer says "The exit status of Run is not the exit status of the compiled binary".
```

is listed as ``path:1: workaround: ...; remove when `go help run` no longer says "The exit status of Run is not the exit
status of the compiled binary"``.
A marker without `remove when`, with `remove when` not after `; `, or with an empty limit or exit is a finding. The
check verifies that an exit is present; review judges whether it is observable (an upstream issue or change, a
version, or a condition someone can check). "a
known workaround: restart it" is prose, not a marker; the line `workaround: <limit>; remove when <exit>` explains the
form and is neither listed nor a finding.

## Limits

A limit whose attached comment holds a marker, complete or not, is the marker's: a complete marker is listed as a
workaround, an incomplete one is that marker's finding, and the limit gets no basis or margin finding of its own and
is no choice. Otherwise its comment must hold at least one note and no refused one. A note starts at the word
`measured`, `derived` or `choice` (any case), an optional space and ISO date, then a colon: `measured: 2m24s at most`,
`Derived 2026-12-05: ...`, `choice: design, a poll needs a period`. Its text runs to the next note, the next
`workaround:` or the comment's end. `Measured 2026-11-24, cold: ...` is not one; a comment that names a note word in
prose gets the form added to its finding.

- `measured:` and `derived:` are refused when their own text names the project's own `SPEC`, `REQUIREMENTS` or
  `PLATFORM.md` (a whole word, any case) without the owner's cite in the same note: `owner YYYY-MM-DD`, as in
  `derived: owner 2026-12-01, half the standard's limit (SPEC "Sessions")`. A word standing before the note's head is
  in no note.
- `choice: <who>, <why>` records a value a required behaviour cannot exist without: before the first comma who chose
  it, after it the behaviour that needs it, each with a letter or digit. A why that is only a value is refused: with
  its white space and closing `.`, `!` and `?` removed it must read as neither a number nor a Go duration
  (`choice: operator, 30 s` is refused). A choice may name the requirement it serves, SPEC included.
- A limit gets one basis finding at most: the missing basis, or else its first refused note, even when another note
  beside it is valid. The finding names the limit and the refused note word, never the note's text.
- A limit with a valid choice is a choice, counted on the `choices N` line, whatever other notes it has; it stays in
  the limits count.

| Reader | A limit is | Its attached comment |
|---|---|---|
| Go (`.go`, tests included) | a package-level constant or variable typed `time.Duration`, valued by a duration expression (`30 * time.Second`), or a constant whose name ends in `Bound`, `Timeout`, `Limit`, `Max` or `Wait` in that case, unless its value is a text that reads as neither a number nor a duration (`"ADMISSION_LIMIT"`); a constant without a value of its own that inherits one naming `iota` is an enumeration's member and no limit (`XLimit Kind = iota`, with its own value, is judged as before) | the specification's own comment above or on its line; a declaration's comment only without parentheses |
| Go, inline | a duration expression written in place as a bound: passed to `context.WithTimeout`, `context.WithTimeoutCause`, `time.After` or `time.NewTimer`, to `context.WithDeadline` or `context.WithDeadlineCause` as `time.Now().Add(...)`, or set as any `Timeout` field (an `http.Client`'s, a `net.Dialer`'s), in a literal or by assignment; a bound held by a package-level name is judged where the name is declared, and a `<-time.After(d)` statement on its own is a pause, not a bound, while the same receive as a `select` case is one | the comment alone on its lines (only blanks before and after it) ending on the line above and a comment starting on its line |
| Dart (`.dart`) | a column-0 `const` or an indented `static const` valued `Duration(...)`, and a `Duration(...)` written in place as a bound: passed to `.timeout(`, `Future.delayed(` or `Timer(`, or as a named argument ending in `timeout` or `limit` (any first letter's case); in code, read by Dart's own rules: not inside a string (single, triple or raw, which takes no escapes) or a comment (block comments nest), but inside a string's `${...}` interpolation. Date arithmetic (`now.add(Duration(days: 2))`) is no limit | the comment lines directly above, annotations skipped, and a `//` or `/* */` comment on its line; a comment-like line inside a string is none |
| TypeScript (`.ts`, `.tsx`, not test files) | a column-0 `const` or `export const`, UPPER_SNAKE, last part `BOUND`, `TIMEOUT`, `LIMIT`, `MAX`, `MIN`, `WAIT`, `DELAY`, `INTERVAL`, `WINDOW` or `AFTER` (or `WATCHDOG`), with a numeric value | the comment lines directly above and a comment on its line |
| Workflows (`.github/workflows/*.yml`, `*.yaml`) | a `timeout-minutes:` line whose value is no `${{ }}` expression | the `#` lines directly above and a `#` comment on its line |

```go
// derived: two cold runs of the slowest job, 2m24s each, doubled.
const runBound = 5 * time.Minute
```

passes; the same constant without its comment is `path:2: runBound has no basis; record its basis beside it ...`.

**Margins (Go).** A counted package-level limit whose value is a sum, read left to right with `+` and `-`, of exactly
one bare name and at least one literal (a duration expression without names, such as `time.Second` or `2`) is a margin
when that name is a counted limit of the same package: the same folder and the same package clause (`p` and `p_test`
are two). Parentheses around the value and around each term are removed, so `(base + time.Second)` and
`time.Second - base - 2` are margins, while `1 - (base + 2)` is not. A margin is a finding of its own, beside any basis
finding: `path:line: runBound is base plus or minus a number, a margin on a limit of the same package; use base
itself, or give runBound a value and basis of its own, or mark it ...`. What passes: `*` or `/` by a literal
(`window / 2`), an equal value (`b = a`), a sum without a literal or with two names, a selector
(`db.RuntimeOperation + time.Second`), a converted or wrapped name (`time.Duration(a) + time.Second`, `-a`, `2*a`), and
a name that is no counted limit of that package. A marker in the limit's attached comment silences it.

A TypeScript test file is one named `*.test.ts(x)` or `*.spec.ts(x)`, one under a `__tests__`, `e2e`, `test` or
`tests` folder, or one the `testmap` block of the tracked `TESTS.md` places at a level (by test-map's own rule).

## The ceiling

`-limits-max <count>` in the repository's qa line holds its number of limits (all readers together, at the count line's
`limits N`) to at most that count, so the number may shrink and never grow unnoticed. More limits than the count is a
finding, `-limits-max: N limits, more than M; remove one no longer needed, or raise -limits-max in the same change and
write beside the new limit why it exists`, with the four reasons a limit may exist (code-architecture.md, "Written
for a human reader"). A repository that removes limits lowers the count in the same change. Without the flag nothing is held.

`-choices-max <count>` holds the number of choices (the `choices N` line) the same way, independently: more is the
finding `-choices-max: N choices, more than M; remove one no longer needed, or raise -choices-max in the same
change ...`, listed with the limits ceiling's.

## squawk ignores

In `.sql` files a comment beginning `squawk-ignore` (or `squawk-ignore-file`) takes the same two parts, written where
squawk accepts text: after a second `--` on its line when that text holds `; remove when`, or else on the comment lines
of its block. The sentence holding
`; remove when` is its limit and exit; each ignore claims the nearest such sentence above it that no earlier ignore
claimed.

```sql
-- squawk-ignore ban-drop-column -- the column is unused since v1.4; remove when v2 drops the old readers
```

is listed as `path:1: squawk-ignore: the column is unused since v1.4; remove when v2 drops the old readers`; an
ignore without the two parts is a finding.

`-squawk-floor <migration>` names the newest frozen migration, a path from the top. It and the `.sql` files directly
in its folder ordered before it (by the leading number of the name, of any length, then by name) are not judged: their
ignores are listed as `path:line: <directive> (below the floor, not judged)`. A floor that is not a tracked `.sql`
file with a leading number stops the command.

## Output and exit statuses

Standard output keeps workarounds and limits apart, in five sections, each printed under its title only when it has a
line, each list sorted by path bytewise, then by line: `Workarounds:` (the markers and complete squawk ignores, the
ignores below the floor, then the findings on markers and ignores), `Limits without a stated basis:`, `Limits set as a
margin on another:`, `Limits over the ceiling:` (both ceilings) and `Files not read:`. A finding reads `path:line: what is wrong; the fix` (`path: ...` for a file missing on
disk). Then one count line for workarounds, limits, choices and files, also at zero; the limits and choices lines end
with their number, and the ceiling when `-limits-max` or `-choices-max` names one. Margins have no count line:

```text
workarounds: markers 1, squawk ignores 0, below the floor 0; findings 0
limits without a stated basis: Go 0 of 6, Dart 0 of 0, TypeScript 0 of 0, workflow 0 of 5; limits 11, at most 11
choices 0
files not read: missing 0, not parsing 0
```

The counts are never added into one number: a limit without its note is not a workaround. A path holding a control
character is printed in Go's quoted form. A passing limit, file text other than a marker's own and anything of an untracked file are never
printed.

| Status | When |
|---|---|
| 0 | no finding |
| 1 | at least one finding; a tracked file missing on disk and a Go file that does not parse are findings |
| 2 | it could not run: no Git work tree, Git failing, an unknown argument, a bad floor, a `-limits-max` or `-choices-max` that is no count, a tracked file that cannot be read; one line on standard error, `workarounds: <reason>`, nothing on standard output |

Under `go run` a caller sees only 0 or non-zero.

## What it does not check

- Whether an exit is observable (a link, a version, a measurable condition): that is the reviewer's.
- Shapes the line readers miss: a marker in a comment after code outside Go, unless that line is a limit a reader
  judges; a declaration wrapped after `=`.
- Limit shapes no reader counts: a duration named inside a Go function, `net.DialTimeout`, `SetReadDeadline` and
  `SetWriteDeadline`, an `exec.Cmd`'s `WaitDelay`, Dart's `Timer.periodic(`.
- An exit that holds an abbreviation ends at it: `remove when e.g. Docker ships it` is read as `remove when e.g`.
- Outside Go, a generated file's header is recognised on a line comment, not inside a multi-line `/* */` block.
- A tracked path that is a folder on disk is skipped, not listed under files not read.
- A tracked text file is read whole, whatever its size.
- A `Timeout` key of a map or slice literal whose type has a name of its own is read as a field (no type information).
- A `timeout-minutes:` line inside a workflow's `run: |` script is read as a limit (a false finding).
- Margins of inline bounds and in TypeScript, Dart and workflows; a name converted before the sum
  (`int64(x) + 1`); build-tag variants of one package, read as one package; names declared only in a generated file
  or one that does not parse; a margin set on a name no reader counts (untyped, without a limit suffix, such as
  `drainDelay = 14*time.Second - shutdownTimeout`).
- The cite words over- and under-match: "latency requirements" and `SPEC-123` are read as naming the project's own
  documents, `PLATFORM` without `.md` and `specs` are not; a choice's why that is a value written as arithmetic
  (`2*15s`) is read as prose; a note word before a colon in prose ("a hard choice: ...") is read as a note; a note
  ends at a later `workaround:` word in prose.
- A typed `time.Duration` series built on `iota` is no longer counted in its inherited members.
