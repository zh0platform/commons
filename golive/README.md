# The go-live record

One JSON file per qualification run. It names what was qualified, on which server, at which data level, and holds the
parts of the run it covers. Whoever runs the qualification writes it; the product, infra and the person deciding the
go-live read it. `golive check <file>` says whether a file is a valid record. Valid means well-formed and consistent,
not successful: a p99 above its bar or an alert that did not fire is a valid record of a bad result.

Rules for every record:

- UTF-8 without a byte-order mark, at most 1 MiB, one JSON object, nothing after it but white space.
- Only the members named here, spelled exactly; no member twice; no `null` anywhere. A member not marked optional is
  required.
- Every number is a whole number from 0 to 9,007,199,254,740,991, written without fraction or exponent. The unit is in
  the member's name: `_ms` milliseconds, `_us` microseconds, `_bytes` bytes, `_ppm` parts per million; what a `rate`
  counts is said at its entry.
- Every string has at least one character that is not white space.
- A reader refuses a `version` it does not know.

## Head

| Member | Type | Meaning | Read by |
|---|---|---|---|
| `version` | number | `1` | every reader, first |
| `subject` | object | `kind`: `product` or `server`; `name`: its name | infra: whose record this is |
| `commit` | string | 40 lowercase hex digits: the commit of the subject's repository that ran (for a server, infra's) | product and infra: which code the figures belong to |
| `server` | object | `name`, `size`, `type`, `plan` (strings): the server the run was on | infra: records of one server; a changed size, type or plan makes them stale |
| `level` | object, product only | `tenants` (number, at least 1) and `reference` (string: what one tenant holds): the data the run was seeded to | product and infra: production passing it starts a re-run |
| `covers` | array of strings | the parts this record holds, from the ten names below, each once | `check`; infra: the scope of a re-run |
| `measured` | object, only with `load` or `cold` | one member for each of the two that is covered, `load` and `cold`, each `rig` (generator and product on one Docker host, by the capacity harness) or `edge` (from another machine through the real edge) | the person: a `rig` load does not replace the edge run |
| `bundle` | object, exactly when a part is measured `rig` | `sha256`: 64 lowercase hex digits, the SHA-256 of the capacity bundle's `SHA256SUMS` file. `foreign_cpu_basis`: the bundle's statement of how its foreign-CPU bound was derived | the person checking the figures against their source |

For a `server` record `subject.name` equals `server.name`, there is no `level`, and neither `load` nor `cold` is covered.

`commit` does not order records: a re-run after a changed server, level or limit can be at the same one. The Git commit
that stored a record does; store one record per commit.

## Parts

Each name in `covers` is a top-level member of the same name, and each of these members present is named in `covers`.

| Part | Type | Read by |
|---|---|---|
| `load` | array of load entries, at least one | product: limits, alert thresholds, the scale-up trigger. Infra: shared settings |
| `cold` | array of cold entries, at least one | product: alert thresholds and readiness settings after a start |
| `start`, `stop`, `restore`, `deploy`, `rollback` | one timing each | infra and product: the setting that bounds the action |
| `disk` | object | infra: the disk alert and the server's summed growth |
| `jobs` | array of strings, each once; may be empty; only with `load` | the person: the load ran with the whole stack |
| `faults` | array of dependency entries, at least one | the person; infra: which alerts exist |

**A load entry** is one scenario at the rate its figures were measured at.

| Member | Type | Meaning |
|---|---|---|
| `scenario` | string | its name, once within `load` |
| `rate` | number, at least 1 | the scenario's rate the figures were measured at: arrivals a second, unless its script defines it otherwise (open streams, for one). For a searched scenario: the highest rate that passed |
| `offered`, `seconds` | numbers, at least 1 | the arrivals offered in the measured step and its length: the real load, whatever `rate` counts |
| `lost` | number, at most `offered` | those of them that were refused, failed or stayed unfinished, unadjusted: where the harness set one pause of its own generator aside, the share can be above the allowed one and the bundle's step says `saved=yes` |
| `fail_share_ppm` | number, at most 1,000,000 | the share of offered arrivals that was allowed to be refused, fail or stay unfinished |
| `bars` | array of bars, at least one | each latency bar of the scenario, by `name` (once per entry); one is `request` |
| `breaks` | object, optional | marks a searched scenario: `rate`, the lowest rate that failed (above the entry's `rate`), and `cause`, the string naming what failed first |

**A bar**: `name` (string; `request` is the answer of the system under test), `limit_us` (at least 1: the p99 limit),
`p50_us`, `p95_us`, `p99_us`, with p50 not above p95 and p95 not above p99. The three are absent together when no value was
measured (an own bar of the script that nothing reached). A streamed answer is one scenario with two bars: its first
piece and the whole answer.

**A cold entry** is a minute of service right after a restart, at a fixed rate, with no warm-up: `scenario` (once within
`cold`), `rate` (at least 1), `restarted` (at least one string, each once: the services seen restarted for it; for one not
named no restart was seen), `offered` (at least 1: the minute's arrivals) and their outcomes, `completed` (at least 1), `refused`,
`failed`, `unfinished`, and `bars` as above but without `limit_us`: no limit was applied. The minute starts when the load
does, a second or two after the service was ready. The outcomes together are not fewer than `offered`, and the lost ones
not more. A minute in which nothing completed is a failed run, not a record.

**A timing** is the product's as a whole, up to its slowest process: `runs_ms` (at least five numbers, each at least 1: every run, none left out), `unit_ms` (at least 1: the
unit of the setting that uses the bound, 1000 for a setting in seconds) and `bound_ms`, which is exactly the slowest
run times 1.2, rounded up to the unit: `unit_ms` x ceil(6 x slowest / (5 x `unit_ms`)). `restore` has one member more,
`complete` (`true` or `false`): whether every run's restored data was checked and nothing was missing.

**`disk`**: `free_bytes` (free space on the data's file system at the run), `growth_bytes_per_day` (from the run's
write rate), `days_until_full` (optional: absent when the growth is 0, otherwise exactly `free_bytes` divided by the
growth, rounded down) and `alert`: `name` and `free_bytes` (at least 1: the free space at which it fires).

**`jobs`**: the names of the scheduled jobs that ran during the load (backup dump, maintenance, partitions). An empty
array says none ran.

**A dependency entry**: `dependency` (its name, once within `faults`) and its tests. A network dependency has exactly
`down`, `slow` and `restart`; a disk has exactly `full` and `read-only`. No other fault name exists in version 1.
`restart` of a dependency nobody can restart (a model provider, an object store) is that it goes away and comes back,
for example `down` applied and removed. Each test is an object of `alert` (the name of the alert that should fire),
`fired` (`true` or `false`), with the fault held long enough for it, and optionally `none_expected`: a sentence naming
the shorter case that should stay quiet, how long it was held and why.

**Not passed.** A record with a `fired` or a `complete` that is `false` is valid and has not passed. `golive check` names
each one and ends with an exit code of its own.

## Example: a product

```json
{
  "version": 1,
  "subject": {"kind": "product", "name": "shop"},
  "commit": "8c1f0a6d2b9e47305f6a1c3d9e8b7a6f5d4c3b2a",
  "server": {"name": "cell-1", "size": "4 cores, 24 GB", "type": "arm64 VM", "plan": "standard"},
  "level": {"tenants": 500, "reference": "200 members and 2,000 orders per tenant"},
  "covers": ["load", "cold", "start", "stop", "restore", "deploy", "rollback", "disk", "jobs", "faults"],
  "measured": {"load": "rig", "cold": "rig"},
  "bundle": {
    "sha256": "4b7e1c9a0d3f5a6288c4e1b07f92d3a65e0c1b4d7a8f93620b5c6d7e8f9a0b1c",
    "foreign_cpu_basis": "rehearsal_record_20261129T115158Z:_outside_at_most_0.37_cores_under_load,_plus_0.10"
  },
  "load": [
    {"scenario": "steady", "rate": 800, "offered": 16000, "seconds": 20, "lost": 0, "fail_share_ppm": 1000,
     "bars": [{"name": "request", "limit_us": 100000, "p50_us": 786, "p95_us": 2559, "p99_us": 7722}]},
    {"scenario": "sign-in", "rate": 406, "offered": 10150, "seconds": 25, "lost": 3, "fail_share_ppm": 1000,
     "bars": [{"name": "request", "limit_us": 100000, "p50_us": 2712, "p95_us": 29415, "p99_us": 82500}],
     "breaks": {"rate": 421, "cause": "latency"}},
    {"scenario": "updates", "rate": 500, "offered": 28500, "seconds": 70, "lost": 0, "fail_share_ppm": 0,
     "bars": [{"name": "request", "limit_us": 100000, "p50_us": 877, "p95_us": 2870, "p99_us": 4743},
              {"name": "chunk", "limit_us": 50000, "p50_us": 1204, "p95_us": 6310, "p99_us": 11870}]}
  ],
  "cold": [
    {"scenario": "first-minute", "rate": 50, "restarted": ["shop"], "offered": 3000, "completed": 2950, "refused": 41, "failed": 0, "unfinished": 9,
     "bars": [{"name": "request", "p50_us": 1210, "p95_us": 180400, "p99_us": 912000}]}
  ],
  "start": {"runs_ms": [4210, 4388, 4102, 4675, 4290], "unit_ms": 1000, "bound_ms": 6000},
  "stop": {"runs_ms": [1820, 1795, 2140, 1903, 1850], "unit_ms": 1000, "bound_ms": 3000},
  "restore": {"runs_ms": [182400, 176950, 190300, 185120, 179800], "unit_ms": 60000, "bound_ms": 240000,
              "complete": true},
  "deploy": {"runs_ms": [38200, 41050, 39800, 40120, 37900], "unit_ms": 1000, "bound_ms": 50000},
  "rollback": {"runs_ms": [21400, 20950, 23800, 22100, 21760], "unit_ms": 1000, "bound_ms": 29000},
  "disk": {"free_bytes": 40000000000, "growth_bytes_per_day": 120000000, "days_until_full": 333,
           "alert": {"name": "DiskFreeLow", "free_bytes": 8000000000}},
  "jobs": ["backup dump", "partition maintenance"],
  "faults": [
    {"dependency": "database",
     "down": {"alert": "DatabaseUnreachable", "fired": true},
     "slow": {"alert": "DatabaseSlow", "fired": true},
     "restart": {"alert": "DatabaseUnreachable", "fired": true}},
    {"dependency": "identity provider",
     "down": {"alert": "SignInFailing", "fired": true},
     "slow": {"alert": "SignInSlow", "fired": false},
     "restart": {"alert": "SignInFailing", "fired": true, "none_expected": "5 s: back within the retry window"}},
    {"dependency": "data volume",
     "full": {"alert": "DiskFull", "fired": true},
     "read-only": {"alert": "DatabaseWriteErrors", "fired": true}}
  ]
}
```

The `slow` alert of the identity provider did not fire: the record is valid, says so, and has not passed. In `updates`
`rate` counts open streams; its load was 28,500 arrivals in 70 s.

## Example: a server

```json
{
  "version": 1,
  "subject": {"kind": "server", "name": "cell-1"},
  "commit": "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d",
  "server": {"name": "cell-1", "size": "4 cores, 24 GB", "type": "arm64 VM", "plan": "standard"},
  "covers": ["start", "stop", "disk"],
  "start": {"runs_ms": [61200, 58900, 64750, 60300, 59800], "unit_ms": 1000, "bound_ms": 78000},
  "stop": {"runs_ms": [12400, 11950, 13100, 12800, 12250], "unit_ms": 1000, "bound_ms": 16000},
  "disk": {"free_bytes": 150000000000, "growth_bytes_per_day": 0,
           "alert": {"name": "DiskFreeLow", "free_bytes": 20000000000}}
}
```

No `level`, no `measured`, no `bundle`; the growth is 0, so there is no `days_until_full`.

## What `check` refuses

Each row is planted in `golive_test.go`.

| # | Refused |
|---|---|
| 1 | not JSON, not UTF-8, a byte-order mark, an empty file, a top-level value that is not an object |
| 2 | anything but white space after the object |
| 3 | a member name the format does not have (a wrongly cased name is one) |
| 4 | a member name twice in one object |
| 5 | `null` as any value, also of an optional member |
| 6 | a required member absent, also where its zero is valid (`fired`, a count); a fault test with only `none_expected` |
| 7 | a value of the wrong kind; a number that is not `0` or digits without a leading zero (a fraction, an exponent, a sign, `-0`), or above 9,007,199,254,740,991 |
| 8 | a file above 1 MiB |
| 9 | `version` other than 1 |
| 10 | a string that is empty or only white space |
| 11 | `subject.kind` other than `product` or `server` |
| 12 | a `server` record whose `subject.name` differs from `server.name` |
| 13 | `commit` that is not 40 lowercase hex digits |
| 14 | a `product` record without `level`; a `server` record with `level`, `load` or `cold`; `jobs` without `load` |
| 15 | `level.tenants` 0 |
| 16 | `covers` empty, holding a name that is not a part, or holding a name twice |
| 17 | a part named in `covers` and absent |
| 18 | a part present and not named in `covers` |
| 19 | `measured` absent although `load` or `cold` is covered, or present although neither is; its members not exactly the covered ones of the two; a value other than `rig` or `edge` |
| 20 | a part measured `rig` without `bundle`; `bundle` without one |
| 21 | `bundle.sha256` that is not 64 lowercase hex digits |
| 22 | `load`, `cold`, `faults` or a cold entry's `restarted` as an empty array; an entry without a `request` bar |
| 23 | a scenario twice within `load` or within `cold`; a bar twice in one entry; a dependency, a job or a restarted service twice |
| 24 | a `rate`, `offered` or `seconds` of 0; in a load entry `lost` above `offered`; in a cold one `refused`, `failed` and `unfinished` together above `offered`, or all four outcomes together below it |
| 25 | `fail_share_ppm` above 1,000,000 |
| 26 | `limit_us` 0, absent in a load entry or present in a cold one |
| 27 | p50 above p95, or p95 above p99; one or two of the three without the rest |
| 28 | `breaks.rate` not above the entry's `rate` |
| 29 | a cold entry with `completed` 0 |
| 30 | a timing with fewer than five runs |
| 31 | a run of 0; `unit_ms` 0 |
| 32 | `bound_ms` different from `unit_ms` x ceil(6 x slowest / (5 x `unit_ms`)), above or below |
| 33 | `days_until_full` present with a growth of 0 |
| 34 | `days_until_full` absent with a growth above 0, or different from `free_bytes` / growth rounded down |
| 35 | `disk.alert.free_bytes` 0 |
| 36 | a dependency entry whose tests are neither exactly `down`, `slow`, `restart` nor exactly `full`, `read-only` |

What it cannot see: a dependency nobody listed, a job nobody named, whether the rig's foreign-CPU bound was derived
properly, and whether the operator's figures are true. It records what the operator states.

## The command

A product runs it from the commons version its `go.mod` requires:
`go run github.com/zh0platform/commons/cmd/golive check <record>`. `go run` turns every failure into exit 1; a script that
reads the exits below builds the command first (`go build -o <file> github.com/zh0platform/commons/cmd/golive`).

### `golive check <record>`

One line on standard output naming subject, server and the covered parts, then `not passed: <member path>` for each
`fired` or `complete` that is `false`; refusals go to standard error. Nothing else of the content is printed, and never
"passed": bars and breaking point are for the person to judge. A script that gates on it stops at every exit but 0, and 0 says
"valid, nothing named false", not "qualified".

| Exit | Meaning |
|---|---|
| 0 | a valid record without a not-passed line |
| 1 | not a valid record |
| 2 | a wrong command line, or a file that cannot be read |
| 3 | a valid record with not-passed lines |

### `golive fill <operator's file> <bundle folder>`

Writes the finished record to standard output, or nothing: every check runs before the first byte. Exit 0 when it is
written (whether it passed is `check`'s to say), 1 when refused, 2 as for `check`.

**The operator's file** is a record in which every part measured `rig` is left out, and `bundle` with it, while `covers`
and `measured` already name the part. It holds everything the bundle does not know: subject, commit, server, level, the
timings, disk, jobs and faults, and a part measured `edge` whole. So one record can hold an `edge` load beside a `rig`
cold minute. The file is not a valid record by itself (rows 14, 17 and 20 can refuse it); `fill` makes it one.

**Which source wins.** Nothing is overridden silently:

| Member | Source | When both have it |
|---|---|---|
| a part measured `rig`, `bundle` | the bundle only | the operator's file holding one is refused |
| `commit` | the operator's file | refused unless equal to the bundle's `run commit=` |
| `server.name` | the operator's file | refused unless equal to the bundle's `run machine=` (`CAPACITY_MACHINE`) |
| a part measured `edge` | the operator's file only | a bundle with scenarios of that part is refused |
| everything else | the operator's file only | the bundle's settings, conditions, images and service names are not copied |

**What is taken from the bundle**, per `scenario` line of `record.txt`:

- outcome `held`: a load entry, `rate` = `lower`;
- outcome `knee`: a load entry, `rate` = `lower`, `breaks.rate` = `upper`, `breaks.cause` = `first_fail`;
- outcome `cold`: a cold entry, everything from its one `kind=cold` step, which must have passed with the
  same scenario and rate and 60 seconds: `offered`, the outcomes, `restarted`, and the bars' percentiles without limit or
  share.

A load entry's bars come from the scenario's passing steps at that rate, warm-up left out (the rule the scenario line and
`compare.sh` already use): `request` with the limit of the `bar` line's `p99_ms`, and each `bar.<name>` of the script
with its own limit; per bar the highest p50, p95 and p99 over those steps. `offered`, `seconds` and `lost` are those of
the step among them with the highest `lost` / `offered`, compared as whole numbers; on a tie the one with more offered,
then the later one. Milliseconds become microseconds, rounded to the nearest (half up, on the decimal text). A bar whose
three figures are `none` gets none. A negative figure of a script's own bar (a difference of two requests can be one)
becomes 0: it lies below what was measurable. `fail_share_ppm` is the `share` those steps were judged by
(`capacity/lib/README.md`) times one million. `bundle.sha256` is the hash of the `SHA256SUMS` file's bytes; `foreign_cpu_basis` is the
`bar` line's `basis` as written there.

#### What `fill` refuses

| # | Refused |
|---|---|
| F1 | no `record.txt` or no `SHA256SUMS` in the folder; `record.txt` not listed in `SHA256SUMS` |
| F2 | a listed name other than `./<name>` with no further `/`, or one that is a link |
| F3 | a listed file missing, or with another hash |
| F4 | a first line other than `capacity-record version=2` |
| F5 | not exactly one `run` line, or an incomplete one; `dirty` other than `false`; `overrides` other than `none`; `outcome` other than `baseline` |
| F6 | the bundle's commit differs from the file's `commit`; its machine differs from `server.name` |
| F7 | a load step to be read has no `share` (a bundle of a harness before this change), or steps of one scenario differ in it; a cold scenario without exactly one matching step |
| F8 | a load step's share that is not a whole number of ppm; a load bar's limit that is not a whole number of microseconds; a figure that is neither a number nor, for a bar's three together, `none` |
| F9 | the bundle's kinds of scenario (load: held or searched; cold) are not exactly the parts measured `rig` |
| F10 | the operator's file holds a part measured `rig` or `bundle`, or measures no part `rig` |

A finished record that breaks a rule of `check` is not written: the writer refuses it. Files of the folder that
`SHA256SUMS` does not list are ignored: they are not part of what the hash pins.
