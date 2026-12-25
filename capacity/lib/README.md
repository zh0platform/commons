# Capacity harness

Finds how much load one replica carries: arrivals at a fixed rate (an open model), stepped until the knee, each step
20 s, with every component's CPU checked so that a limit of the test rig is never reported as the service's. The
result is a text record in a hashed bundle. This folder knows nothing of the project
that uses it.

The runner, judge and comparison are shell and awk, not Go: they came from the first product unchanged, so its earlier
records stay comparable. A product starts them with `sh` from the module folder of the commons version it requires
(`go list -m -f '{{.Dir}}' github.com/zh0platform/commons`, after `go mod download`), where files carry no executable bit.

## What the project provides

- **A stack** in its own Compose project, addressed by `COMPOSE_PROJECT_NAME` and `COMPOSE_FILE`: the system under
  test, the stand-ins it needs, a long-lived **generator** container with k6 (`tail -f /dev/null` as entrypoint, with `init: true` so it stops at once; the runner starts
  each step with `exec`) and a long-lived **helper** container with a shell and `awk`, started with `cgroup: host` so
  it reads the other containers' cgroups. Every service except the helper is pinned to its own cores (`cpuset`), has
  no CPU quota (`cpus: 0`), has a memory limit and never restarts.
- **Scenario scripts** in the generator container. One imports `steps.js`, exports its `options` and
  `handleSummary`, and its default function performs one arrival: it starts with `arrive()` (a scenario that is not
  an arrival-rate one passes its planned start in ms), requests to the system under test use `sut` as their
  parameters (tag, 500 ms timeout, no redirects) and each answer goes to `answered(response)`, also when the arrival
  then fails, and the arrival ends with `completed()`, `refused(code)` or `failed(code)`. `bar(name, limitMs)` adds a
  latency bar of the script's own, judged like the request bar and reported as `<name>_p50`, `_p95`, `_p99` beside
  `bar.<name>=<limit>`; its recorder takes a value and, optionally, the milliseconds after the scenario's start it
  belongs to. A script with figures of its own returns `summary(data, figures)` from its `handleSummary`: `offered`
  replaces rate x seconds (a script with more than one kind of arrival), `share` lowers the fail share for its step,
  `over` names a bar of its own the step missed (or `none`), the rest is recorded. `arrivals(name, rate, { inFlight, warmFor, fn })` is a
  script's own pair of scenarios (the `warm` ramp, then `name`; one pair per script, `name` not `warm`): `inFlight` for arrivals allowed longer than a quarter
  second, `warmFor` for a warm-up of its own (0: none), `fn` for a function other than the default; `kind` is the step's kind. `streams.js` holds one server-sent-event stream and measures each
  event's latency from a send time in its data (Unix milliseconds); it needs a k6 built with xk6-sse
  (`capacity/Dockerfile`, built with the module's `capacity` folder as its context; the project mounts its scenarios
  read-only at `/capacity/scenarios`, where they import `../lib/steps.js`).
- **The configuration**, as environment variables of `run.sh` (for example a common file and one file per machine):

| Variable | Meaning |
|---|---|
| `CAPACITY_MACHINE` | label of the measuring machine |
| `CAPACITY_TARGET` | base URL of the system under test, as the generator reaches it |
| `CAPACITY_SCENARIOS` | `path:start:top[:seconds]` per scenario, each with a file name of its own (it names the scenario), rates in arrivals per second, seconds per step (20 by default); a start must offer at least 1/`FAIL_SHARE` arrivals in a step; start = top makes the scenario a held check, and `path:rate:rate:cold` a cold one (below) |
| `CAPACITY_SERVICES` | `service:role` each: `sut` (the system under test and the stores it owns), `rig` (stand-ins for what is outside it), one `generator`, one `helper` |
| `CAPACITY_P99_MS`, `CAPACITY_FAIL_SHARE` | the pass bar: p99 of the answers of the system under test, and the share of offered arrivals that may be refused, fail, drop or stay unfinished |
| `CAPACITY_FOREIGN_CPU_MAX`, `CAPACITY_FOREIGN_CPU_BASIS` | cores used outside the listed services that make a step invalid, and how that number was derived |
| `CAPACITY_CODES` | comma-separated codes the scenarios may report (k6 counts per code only for codes it knows before the run) |
| `CAPACITY_SETTINGS` | names of non-secret settings to copy from the first `sut` container into the record |
| `CAPACITY_OUT` | folder for the bundles |
| `CAPACITY_CONDITIONS` | optional: a file of `name=value` lines the project measured before the run |
| `CAPACITY_STEP_PROBE` | optional: a command printing `name=number` counters, read before and after each step |
| `CAPACITY_PREPARE` | optional: a command run with the scenario's name before its warm-up; before a cold scenario it restarts what is to be cold and returns when that is ready |
| `CAPACITY_STEP_CHECK` | optional: a command reading a step's line (with `scenario=` and `kind=`) that prints the name of a project bar the step missed, or nothing |
| `CAPACITY_CLOSING` | optional: a command run after the last scenario, its `name=value` output recorded; it prints `over=none`, or `over=<bar>`, which fails the run (outcome `fail`) |
| `CAPACITY_OVERRIDES` | optional: `NAME=value` pairs applied after the configuration files; any value marks the record a rehearsal |

`make capacity` stays a few lines: bring the stack up, prepare its data, export the configuration, call `run.sh`.

## What a run does

Per scenario a 10 s warm-up (it must complete arrivals without a failure), then steps from the start rate, doubling
until one fails or the top passes, then halving the gap until it is within 5 % or time runs short, then the last pass
once more. Each step (the warm-up too) first ramps its arrivals from 0 to its rate over 2 s in a k6 scenario of its
own, `warm`, unjudged: a new k6 process whose VUs all start at once would otherwise drop and get refused arrivals in
its first half-second on a single slow core (the Ampere, 2026-11-29). The judged scenario starts as the ramp ends, on
the same VUs, with its own arrival index, so its timetable does not depend on how many arrivals k6 started in the ramp
(on the Ampere 3 to 68 fewer than rate x 2 s / 2). A warm-up of 0 starts at the rate, for a step whose onset is the
point; a script with its own warm-up (the streams open over theirs) reports its own `warm_ms`. The ramp's arrivals,
answers, refusals, failures and drops (k6's own `dropped_iterations` of `warm`) are recorded as `warm.*`, never judged
and never discarded; a drop after it is judged as before. The judged window then lasts until 10,000 arrivals (each gives every
latency bar a value, so a p99 has 100 values beyond it): at least 20 s or the entry's own seconds, at most 60 s. A bar
with fewer than 10,000 judged values (a set-aside second's leave them) is named in `samples=` (`<bar>:<values>:<values beyond p99>`, else `enough`); under
1,000 it has no p99 verdict, only its report. A step passes when at most 1 % of each judged latency bar's values lie
above its limit (p99, nearest rank: it fails when 100 × over > values), refused + failed + unfinished ≤ the fail share
of the arrivals offered and the project's step check finds no missed bar; any dropped arrival makes it rig-bound
(below); arrivals still running at the window's end get 2 s to finish. Each scenario has 300 s, the whole run 1,080 s.

**One generator pause is set aside.** After a pause k6 starts every overdue arrival at once, and what the system does
not admit is refused: a single pause would fail a healthy step. So k6 counts each step in half-second bins of its
arrivals' due times (refusals, refusals of arrivals that started at least 10 ms late, the largest lateness, and per
latency bar the values and those over the limit), and the judge (`judge.awk`) takes the second with the most refusals
and, only when the whole step fails, leaves it out when it was that pause: the step's lost arrivals exceed the fail share
(a step that fails only on latency is never excused), more than three quarters of the second's refusals were late arrivals, nothing was dropped and the median lateness of the bins before it and after it was under the floor
(a wall-clock step forward or a lagging generator stays above it; a span in the step's last second shows nothing after
it). The floor, 10 ms, lies above the generator's ordinary jitter, so a clock step smaller than it marks nothing late.
Its refusals, one second of offered arrivals and its latency values then leave the judgement; failed, unfinished and
dropped arrivals never do, and a warm-up never sets aside. Lateness is the generator's alone because every VU exists
before the step (`maxVUs` = `preAllocatedVUs` in `arrivals()`): a due arrival starts at once or is dropped, so a stall
of the system under test shows as drops, never as a late start. The pause it excuses is therefore shorter than the
quarter second of arrivals the VUs hold. The step line says `span=` (its start in seconds, or `none`, with
`span.refused`, `span.refused_late` and `span.late`, its largest lateness), `aside=` (the same when set aside, or
`none`), `aside.why=` (`on-time`, `dropped`, `clock`, `warmup`, `cold`, `within-share`: the step's losses within its share), `slow.<bar>=` (the percent over each
bar outside the span) and `saved=yes` when the step passed only because of it.

A step is **invalid**, and the run stops, when a container was OOM-killed or is gone, a counter cannot be read or
does not move, k6 wrote no summary, the warm-up failed, or CPU outside the run passed the bound. A step is
**rig-bound** when the generator or a `rig` service used more than 80 % of its cores: it is not judged, and the search
stays below its rate.

A **held** scenario (start = top) is one check at a fixed load after its warm-up, judged like any step (with the
script's own bars, such as no lost arrival through `share`). Its outcome is `held`, otherwise `fail`, `rig_bound`,
`out_of_time` or `invalid`.

A **cold** scenario (`path:rate:rate:cold`) measures the first minute after a restart: one step of 60 s at one rate,
without warm-up or ramp, right after `CAPACITY_PREPARE` restarted a `sut` service in place (the same container, as
`docker compose restart` does). The runner compares Docker's start time of every `sut` container before and after that
command and stops with exit 2 when none changed or one is gone; `restarted=` names those that changed. The step is
measured, not judged: no latency bar, fail share (`share=none`), bar of the script's own, set-aside or step check
applies, and the step probe does not run, since it would delay the minute. What spoils the measurement still makes it
invalid, also a script that ramps by itself (`warm-up`), and a generator at its limit rig-bound. Its outcome is `cold`,
otherwise `fail` (nothing completed: `nothing-completed`), `rig_bound`, `out_of_time` or `invalid`. k6's own start, a
second or two after the command returned, is not measured.
Keep its rate well below the knee, since without the ramp k6 itself drops arrivals at high rates, let the command
do nothing after readiness, and do not name a cold scenario with `compare.sh -c`.

Scenario outcomes: `knee` (the last pass repeated and passing again, a judged fail above it; a failed repeat becomes
the first fail and the search goes on below), `below_start`, `at_least_top`, `rig_bound` (no fail below the rate the rig could offer),
`out_of_time`, `invalid`. Every virtual user (10 + the rate times the seconds an arrival may run, a quarter by default) exists before the step starts; a step with
dropped arrivals whose own answers passed is rig-bound (`generator`), otherwise it fails. The CPU guard comes first: a
step in which k6 or a `rig` service passed 80 % of its cores is rig-bound whatever its answers. The run's outcome is `baseline` when every scenario found its knee, held or was measured cold (a held check that fails makes it `fail`, as does a closing bar); `run.sh` then exits 0,
otherwise 1 (2: configuration error).

## The record

`<CAPACITY_OUT>/<time>-<commit>/record.txt`, one fact per line, a kind and `name=value` pairs (spaces, `=` and line
breaks in values become `_`): `run`, `machine`, `image` and `service` per service, `setting`, `condition`, `bar`,
`shape`, `step` per k6 run (rate, the fail share it was judged by (`share`), arrivals by outcome and code, latency percentiles, CPU per service, per completed arrival
(`cpu_us`; `wall` the seconds they cover, k6's start-up and the drain included) and outside, the half-second series (`bin.*`, with `bin_ms` and the lateness floor `late_ms`), the
scenario's wall-clock start (`start_ms`, to align a trace with the bins), the span and its set-aside,
probe deltas, verdict and cause), `closing` (the closing command's figures), `scenario` per scenario (outcome, knee bracket with its width and whether the upper end
was a fail or the rig's limit, served rate, p50, p95 and p99 over every pass at its lower end, ceiling, steps). The `vus`
figure is the largest value k6's gauge of busy virtual users sampled. Overrides are recorded by
name only. Beside it each k6 run's own summary and `SHA256SUMS`, written last. k6's log is discarded and
requests carry a fixed name, so no URL, cookie or body reaches the bundle.

`compare.sh [-c <scenario>] <records or bundles>` compares one commit's records: the first three usable runs in start
order (every other record listed with its reason; a bundle copied or cut short counts once), per scenario the median
knee and its spread in percent (at most 10 %), the latency figures at the knee and each bar's p99 (spreads in ms,
reported), the cost per completed arrival of each `sut` service and the p50 in the scenario `-c` names (spreads below
10 %), and
the steps saved by a set-aside. Exit 0: within the bars; 1: not; 2: refused input; 3: fewer than three usable runs.

A record is admissible only with outcome `baseline`, a clean checkout, no overrides, and a foreign-CPU bound derived
from a rehearsal record on the same machine (its basis names that record). How a project compares records is its own rule.
