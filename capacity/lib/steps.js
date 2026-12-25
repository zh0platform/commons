// One step of a capacity run: arrivals ramped up to a rate over an unjudged warm-up, then at that rate for the judged
// window (an open model: an arrival never waits for an earlier one), each counted once by how it ended. The runner
// (run.sh) passes the target, the rate, the judged seconds, the warm-up's seconds, the outcome codes and the p99 bar;
// a scenario script imports this module, exports `options` and `handleSummary`, and its default function starts each
// arrival with `arrive()`, records every answer of the system under test with `answered(response)` and reports the
// arrival with `completed()`, `refused(code)` or `failed(code)`.
import { Counter, Gauge, Rate, Trend } from 'k6/metrics';
import exec from 'k6/execution';

export const target = __ENV.CAPACITY_TARGET;
export const rate = Number(__ENV.CAPACITY_RATE);
export const seconds = Number(__ENV.CAPACITY_SECONDS);
// The step's kind as the runner names it: warmup, climb, refine, confirm, held or cold.
export const kind = __ENV.CAPACITY_KIND;
const codes = (__ENV.CAPACITY_CODES || '').split(',').filter((code) => code !== '');

// Request settings for the system under test: only requests carrying the tag enter the judged latency. A request
// gets 500 ms at most, so an arrival of up to four requests ends within the 2 s drain.
export const sut = { tags: { capacity: 'sut' }, timeout: '500ms', redirects: 0 };

const done = new Counter('capacity_completed');
// k6 can report a count per code only for codes it knows before the run: the project's codes, k6's error codes by
// family (k6_12xx: TCP) and HTTP statuses by class; anything else is "other".
const families = ['10', '11', '12', '13', '14', '15', '16'].map((f) => `k6_${f}xx`);
const classes = ['1', '2', '3', '4', '5'].map((c) => `http_${c}xx`);
const counters = { refused: {}, failed: {} };
for (const outcome of Object.keys(counters)) {
  for (const code of [...codes, ...families, ...classes, 'other']) {
    counters[outcome][code] = new Counter(`capacity_${outcome}_${code}`);
  }
}

// The step's time series, in half-second bins of each arrival's due time (when the timetable wanted it to start), so
// a burst of overdue arrivals, its refusals and its answers fall into the bins where the generator fell behind. Every
// metric exists before the step: k6 reports only metrics created at start-up.
const binMs = 500;
// Late: started at least this much after its due time. Above the generator's ordinary jitter, so a wall-clock step
// smaller than it marks nothing late, and a larger one stays above it in every later bin (judge.awk).
const lateMs = 10;
const bins = Math.max(1, Math.ceil((seconds * 1000) / binMs));
const series = (name, Kind) => Array.from({ length: bins }, (_, i) => new Kind(`capacity_bin_${name}_${i}`));
const binRefused = series('refused', Counter);
const binRefusedLate = series('refused_late', Counter);
const binLate = series('late', Gauge);
const clamp = (ms) => Math.min(bins - 1, Math.max(0, Math.floor(ms / binMs)));
const vuLate = new Array(bins).fill(0); // this VU's largest lateness per bin: a sample only when it rises
let currentBin = 0; // the arrival this VU runs: its bin, lateness and whether it belongs to the warm-up
let currentLate = 0;
let currentWarm = false;
let phase = ''; // this VU's metric tag, warm or judged: k6's own request latency leaves the warm-up out
// The warm-up: a scenario of its own (`warm`, see `arrivals()`) ramping from 0 to the rate, so every VU's first
// iteration (its connections, its first use) is spread out and a new k6 process on one slow core does not drop or get
// refused the step's first half-second. Its arrivals, answers and outcomes are counted apart
// and never judged.
export const warmSeconds = Number(__ENV.CAPACITY_WARM_SECONDS || 0); // the runner's WARM
const warm = Object.fromEntries(['started', 'completed', 'refused', 'failed', 'answers'].map((n) => [n, new Counter(`capacity_warm_${n}`)]));

// arrive starts an arrival and returns its index, unique over the step's warm-up and judged window (a judged index
// follows every index the ramp can use). A judged arrival of an arrival-rate scenario is due at its index over the
// rate, from that scenario's own start; any other (a stream opening on its own schedule) passes its planned start in
// milliseconds after its scenario's start and has no lateness. k6 starts a due arrival at once on a free VU or drops it
// (every VU exists before the step), so lateness is the generator's alone: a stall of the system under test holds VUs
// and shows as drops.
export function arrive(plannedMs) {
  const info = exec.scenario; // k6 builds this object anew on every access
  const index = info.iterationInTest;
  const perSecond = Number(__ENV.CAPACITY_ARRIVAL_RATE || 0);
  currentLate = 0;
  currentWarm = __ENV.CAPACITY_WARM === '1';
  if (phase !== (currentWarm ? 'warm' : 'judged')) {
    phase = currentWarm ? 'warm' : 'judged';
    exec.vu.metrics.tags.phase = phase;
  }
  if (currentWarm) {
    warm.started.add(1);
    return index;
  }
  const after = Number(__ENV.CAPACITY_FIRST_INDEX || 0);
  if (plannedMs !== undefined || perSecond === 0) {
    currentBin = clamp((plannedMs || 0) - Number(__ENV.CAPACITY_WARM_MS || 0));
    return index + after;
  }
  const due = (index * 1000) / perSecond;
  currentBin = clamp(due);
  currentLate = Date.now() - info.startTime - due;
  if (currentLate >= lateMs && currentLate > vuLate[currentBin]) {
    vuLate[currentBin] = currentLate;
    binLate[currentBin].add(currentLate);
  }
  return index + after;
}

// bar is a latency bar: per bin, how many values and how many above the limit (ms), and the values' percentiles. A
// value counts in the current arrival's bin, or in the bin of atMs (milliseconds after the judged window's start) when
// given; a value of the warm-up is not judged.
const bars = {};
export function bar(name, limit) {
  const values = series(name, Rate);
  const trend = name === 'request' ? undefined : new Trend(`capacity_${name}`, true); // k6 keeps the requests' own
  bars[name] = { limit, values };
  return (value, atMs) => {
    if (atMs === undefined ? currentWarm : atMs < 0) {
      return;
    }
    values[atMs === undefined ? currentBin : clamp(atMs)].add(value > limit);
    if (trend) {
      trend.add(value);
    }
  };
}
const request = bar('request', Number(__ENV.CAPACITY_P99_MS));
// answered records one answer of the system under test (a request sent with `sut`), also when the arrival fails.
export const answered = (response) => (currentWarm ? warm.answers.add(1) : request(response.timings.duration));

export const completed = () => (currentWarm ? warm.completed : done).add(1);
export const refused = (code) => {
  if (currentWarm) {
    warm.refused.add(1);
    return;
  }
  binRefused[currentBin].add(1);
  if (currentLate >= lateMs) {
    binRefusedLate[currentBin].add(1);
  }
  count('refused', code);
};
export const failed = (code) => (currentWarm ? warm.failed.add(1) : count('failed', code));

const keys = {}; // a code's counter key: refusals come by the thousand in an overloaded step
function count(outcome, code) {
  let key = keys[code];
  if (key === undefined) {
    key = code;
    if (/^\d{4}$/.test(code)) {
      key = `k6_${code.slice(0, 2)}xx`;
    } else if (/^\d{3}$/.test(code)) {
      key = `http_${code[0]}xx`;
    }
    keys[code] = key;
  }
  (counters[outcome][key] || counters[outcome].other).add(1);
}

// arrivals is the scenarios of one arrival rate: `warm`, from 0 up to perSecond over warmFor seconds (0: none, for a
// step whose onset is the point), then `name` at perSecond for the judged window, from the warm-up's end. The ramp
// ends at once (no graceful stop): k6 hands its VUs, with their connections, to the judged scenario only when the two
// do not overlap, and a ramp arrival still running then is cut off, unjudged. Every virtual user exists before the
// first arrival: one made during the step comes too late, and its arrival is dropped. inFlight is the seconds of
// arrivals that may run at once: a quarter second is far beyond what the pass bar allows, so a drop means the system
// held its arrivals too long; an arrival allowed longer (a route's whole deadline) needs that long. fn names the
// script's function the arrivals run, when not the default.
export function arrivals(name, perSecond, { inFlight = 0.25, warmFor = warmSeconds, fn } = {}) {
  const vus = 10 + Math.ceil(perSecond * inFlight);
  const shared = { timeUnit: '1s', preAllocatedVUs: vus, maxVUs: vus, ...(fn ? { exec: fn } : {}) };
  const env = { CAPACITY_ARRIVAL_RATE: String(perSecond) };
  const first = Math.ceil((perSecond * warmFor) / 2) + 1; // the ramp starts at most rate x its seconds / 2 arrivals
  const judged = {
    ...shared, executor: 'constant-arrival-rate', rate: perSecond, duration: `${seconds}s`, startTime: `${warmFor}s`,
    gracefulStop: '2s', env: { ...env, CAPACITY_FIRST_INDEX: String(first) }, // the drain: arrivals still running after it count as unfinished
  };
  if (warmFor === 0) {
    return { [name]: judged };
  }
  const ramp = { ...shared, executor: 'ramping-arrival-rate', startRate: 0, stages: [{ target: perSecond, duration: `${warmFor}s` }] };
  return { warm: { ...ramp, gracefulStop: '0s', env: { ...env, CAPACITY_WARM: '1' } }, [name]: judged };
}

export const options = {
  scenarios: arrivals('step', rate),
  thresholds: { // a threshold makes k6 report the tagged figures
    'http_req_duration{capacity:sut,phase:judged}': ['max>=0'],
    'dropped_iterations{scenario:warm}': ['count>=0'],
  },
  summaryTrendStats: ['p(50)', 'p(95)', 'p(99)', 'max', 'count'],
};

// The step's figures as one line of name=value pairs for the runner, then k6's own summary for the bundle. A scenario
// may add its own figures: `offered` replaces the runner's rate x seconds, `share` lowers the share of offered
// arrivals that may be lost, `over` names a bar of its own the step missed (the runner fails the step), or none.
export function handleSummary(data, own = {}) {
  const metric = (name) => (data.metrics[name] ? data.metrics[name].values : {});
  const latency = metric('http_req_duration{capacity:sut,phase:judged}');
  const drops = metric('dropped_iterations').count || 0;
  const warmDropped = metric('dropped_iterations{scenario:warm}').count || 0; // the warm-up's are never judged
  const list = (metrics, value) => metrics.map((m) => value(metric(m.name)) || 0).join(',');
  const figures = {
    completed: metric('capacity_completed').count || 0,
    dropped: drops - warmDropped,
    'warm.dropped': warmDropped,
    vus: metric('vus').max || 0, // k6's busy virtual users, as its gauge samples them
    p50: latency['p(50)'],
    p95: latency['p(95)'],
    p99: latency['p(99)'],
    max: latency.max,
    requests: latency.count || 0,
    warm_ms: warmSeconds * 1000, // a script with a warm-up of its own gives its own
    bin_ms: binMs,
    late_ms: lateMs,
    ...own,
  };
  for (const outcome of Object.keys(counters)) {
    figures[outcome] = 0;
    for (const code of Object.keys(counters[outcome])) {
      const n = metric(`capacity_${outcome}_${code}`).count || 0;
      figures[outcome] += n;
      if (n > 0) {
        figures[`${outcome}.${code}`] = n;
      }
    }
  }
  for (const name of Object.keys(warm)) {
    figures[`warm.${name}`] = metric(`capacity_warm_${name}`).count || 0;
  }
  figures['bin.refused'] = list(binRefused, (v) => v.count);
  figures['bin.refused_late'] = list(binRefusedLate, (v) => v.count);
  figures['bin.late'] = list(binLate, (v) => v.max);
  for (const [name, { limit, values }] of Object.entries(bars)) {
    if (name !== 'request') {
      const trend = metric(`capacity_${name}`);
      figures[`bar.${name}`] = limit;
      figures[`${name}_p50`] = trend['p(50)'];
      figures[`${name}_p95`] = trend['p(95)'];
      figures[`${name}_p99`] = trend['p(99)'];
    }
    figures[`bin.${name}.n`] = list(values, (v) => (v.passes || 0) + (v.fails || 0));
    figures[`bin.${name}.over`] = list(values, (v) => v.passes);
  }
  const line = Object.entries(figures).map(([name, value]) => `${name}=${value === undefined ? 'none' : value}`);
  return { stdout: `${line.join(' ')}\n${JSON.stringify(data)}\n` };
}
