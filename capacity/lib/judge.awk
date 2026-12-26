# The judge of one step (run.sh, README.md beside this file). Input: three lines of name=value pairs: the counters
# before the step, the counters after it, and k6's summary line (with steps.js's bin and lateness floor). Variables:
# rate, secs, share (the fail share), limit (the rig's CPU limit in percent), foreign (the foreign-CPU bound), roles
# (service=role:cores ...) and kind. Output: the step's line, ending in verdict=, cause= and saved=. A cold step (the
# first minute after a restart) is measured, not judged: no bar, no fail share and no set-aside apply to it.
#
# The set-aside: a generator pause makes k6 send its overdue arrivals at once, and the excess over what the system
# admits is refused. The step's worst second of refusals (two adjacent half-second bins, by due time) is left out of
# the judgement when the whole step fails and that second was the pause: the step's lost arrivals exceed the fail
# share (a step that fails only on latency is never excused), more than three quarters of its refusals were arrivals
# that started late (after a pause the system is still full when the next on-time arrivals come, and refuses some of
# them), nothing was dropped (a drop makes lateness unreliable) and the lateness was under the floor before it and
# back under it after it (a wall-clock step forward or a lagging generator stays). Its refusals, its offered
# arrivals and its latency values then leave the judgement; failed, unfinished and dropped arrivals never do.
{
  for (i = 1; i <= NF; i++) {
    k = substr($i, 1, index($i, "=") - 1); x = substr($i, index($i, "=") + 1)
    if (NR == 3 && k == "share") own_share = x # its text: awk would print a small number as 1e-05
    v[NR, k] = x ~ /^-?[0-9]+(\.[0-9]+)?(e-?[0-9]+)?$/ ? x + 0 : x
  }
}
NR == 3 { figures = " " $0; gsub(/ (offered|share)=[^ ]*/, "", figures); figures = substr(figures, 2) }

# The median of list[a] to list[b - 1] (0 when there are none).
function median(list, a, b,    m, i, j, t, c) {
  m = 0
  for (i = a; i < b; i++) c[m++] = list[i]
  for (i = 1; i < m; i++) { t = c[i]; for (j = i - 1; j >= 0 && c[j] > t; j--) c[j + 1] = c[j]; c[j + 1] = t }
  return m == 0 ? 0 : (m % 2 ? c[int(m / 2)] : (c[m / 2 - 1] + c[m / 2]) / 2)
}
# A comma list into arr[0..n-1]; returns n.
function bins(name, arr,    n, raw, i) {
  n = split(v[3, name], raw, ",")
  for (i = 1; i <= n; i++) arr[i - 1] = raw[i] + 0
  return n
}
# The percent of bar b's values above its limit, the span's two bins from out on left out when out >= 0; -1 when the
# bar has no values.
function over_pct(b, out,    i, n, o) {
  n = 0; o = 0
  for (i = 0; i < nb; i++) if (out < 0 || (i != out && i != out + 1)) { n += bn[b, i]; o += bo[b, i] }
  return n > 0 ? 100 * o / n : -1
}
# Bar b's values, the span's two bins from out on left out when out >= 0.
function kept(b, out) { return count[b] - (out >= 0 ? bn[b, out] + bn[b, out + 1] : 0) }
# The first latency bar more than 1 % of whose judged values lie above its limit (p99, nearest rank); "" when none. A
# bar with fewer than 1,000 judged values has no p99 verdict (its tail is under ten values), only its report.
function slow_bar(out,    b) {
  for (b = 1; b <= nbars; b++) if (kept(b, out) >= 1000 && over_pct(b, out) > 1) return barname[b] == "request" ? "latency" : "bar:" barname[b]
  return ""
}

END {
  wall = v[2, "uptime"] - v[1, "uptime"]; listed = 0
  if (v[1, "busy"] == "" || v[2, "busy"] == "" || v[1, "uptime"] == "" || v[2, "uptime"] == "" || wall <= 0) { cause = "counter:machine"; wall = 1 }
  if (!cause && v[3, "completed"] == "") cause = "no-summary"
  n = split(roles, entries, " ")
  for (i = 1; i <= n; i++) {
    split(entries[i], e, "[=:]"); s = e[1]; role[s] = e[2]; delta = v[2, "cpu." s] - v[1, "cpu." s]
    if (v[2, "cpu." s] == "" || v[1, "cpu." s] == "" || delta < 0) { cause = cause ? cause : "gone:" s; continue }
    if (v[1, "oom." s] == "" || v[2, "oom." s] == "") cause = cause ? cause : "gone:" s
    if (v[2, "oom." s] > v[1, "oom." s]) cause = cause ? cause : "oom:" s
    used[s] = delta / 1e6 / wall; listed += used[s]
    busy[s] = 100 * delta / 1e6 / (secs + v[3, "warm_ms"] / 2000) / e[3] # over the arrivals (the ramp's half its time)
    cores = cores sprintf(" cores.%s=%.2f", s, used[s])
    if (v[2, "peak." s] != "") cores = cores sprintf(" peak_mib.%s=%d", s, v[2, "peak." s] / 1048576) # since the start
    # CPU per completed arrival: precise where two-decimal cores are not (the steady cost).
    cores = cores (v[3, "completed"] > 0 ? sprintf(" cpu_us.%s=%.1f", s, delta / v[3, "completed"]) : " cpu_us." s "=none")
    if ((role[s] == "sut" || role[s] == "generator") && v[3, "completed"] > 0 && delta == 0) cause = cause ? cause : "still:" s
  }
  outside = (v[2, "busy"] - v[1, "busy"]) / 100 / wall - listed
  if (!cause && outside > foreign) cause = "foreign-cpu"

  # The series: every list has one value per half-second bin; a missing or short list makes the step invalid.
  nb = bins("bin.refused", refused); late_n = bins("bin.late", late); late_floor = v[3, "late_ms"]
  if (!cause && (v[3, "bin_ms"] <= 0 || nb != int((secs * 1000 + v[3, "bin_ms"] - 1) / v[3, "bin_ms"]) || late_n != nb || bins("bin.refused_late", refused_late) != nb)) cause = "no-summary"
  nbars = 0; answers = 0
  # The summary's names first: reading a missing element creates it, which must not happen while v is iterated.
  for (key in v) { split(key, kk, SUBSEP); if (kk[1] == 3) given[kk[2]] = 1 }
  for (key in given) {
    if (key ~ /^bar\./ && !(("bin." substr(key, 5) ".n") in given)) cause = cause ? cause : "no-summary"
    if (key !~ /^bin\..*\.n$/) continue
    name = substr(key, 5, length(key) - 6); barname[++nbars] = name
    if (!(("bin." name ".over") in given) || split(v[3, key], raw, ",") != nb || split(v[3, "bin." name ".over"], over, ",") != nb) cause = cause ? cause : "no-summary"
    for (i = 1; i <= nb; i++) { bn[nbars, i - 1] = raw[i] + 0; bo[nbars, i - 1] = over[i] + 0; count[nbars] += raw[i] }
    if (name == "request") answers = count[nbars]
  }
  # Every answer of the system under test reaches the request bar: a script that forgot one cannot hide it.
  if (!cause && answers != v[3, "requests"]) cause = "answers"
  if (!cause && kind == "cold" && (v[3, "warm.started"] > 0 || v[3, "warm.dropped"] > 0 || v[3, "warm_ms"] > 0)) cause = "warm-up"
  verdict = cause ? "invalid" : ""

  # A script that offers more than one kind of arrival counts its offered arrivals itself; one may allow fewer lost.
  offered = v[3, "offered"] != "" ? v[3, "offered"] : rate * secs; failed = v[3, "failed"]; refusals = v[3, "refused"]
  judged_by = share ""
  if (v[3, "share"] != "" && v[3, "share"] < share) { share = v[3, "share"]; judged_by = own_share }
  if (kind == "cold") judged_by = "none"
  unfinished = offered - v[3, "completed"] - refusals - failed - v[3, "dropped"]; if (unfinished < 0) unfinished = 0

  # The span: the second with the most refusals, the earliest on a tie.
  span = -1; most = 0
  for (i = 0; i + 1 < nb; i++) if (refused[i] + refused[i + 1] > most) { most = refused[i] + refused[i + 1]; span = i }
  aside = -1; why = ""
  if (span >= 0) {
    span_late = refused_late[span] + refused_late[span + 1]
    peak = late[span] > late[span + 1] ? late[span] : late[span + 1]
    after = median(late, span + 2, nb); before = median(late, 0, span)
    if (kind == "warmup" || kind == "cold") why = kind
    else if (v[3, "dropped"] > 0) why = "dropped"
    else if (4 * span_late <= 3 * most) why = "on-time"
    else if (nb - span - 2 < 2 || after >= late_floor || before >= late_floor) why = "clock"
    else if (refusals + failed + unfinished <= share * offered) why = "within-share"
    else aside = span
  }
  rest_refused = refusals - (aside >= 0 ? most : 0); rest_offered = offered - (aside >= 0 ? offered / secs : 0)

  if (kind == "warmup" && !verdict && (v[3, "completed"] == 0 || failed > 0)) { verdict = "invalid"; cause = "setup" }
  for (s in role) if (!verdict && (role[s] == "generator" || role[s] == "rig") && busy[s] > limit) { verdict = "rig-bound"; cause = s }
  if (kind != "cold") {
    if (!verdict && (bar = slow_bar(aside)) != "") { verdict = "fail"; cause = bar }
    if (!verdict && v[3, "over"] != "" && v[3, "over"] != "none") { verdict = "fail"; cause = "bar:" v[3, "over"] }
    if (!verdict && rest_refused + failed + unfinished > share * rest_offered) { verdict = "fail"; cause = "refused-or-failed" }
  }
  # Dropped arrivals are a limit of the generator, unless the answers of the system already failed the bar.
  if (!verdict && v[3, "dropped"] > 0) { verdict = "rig-bound"; cause = "generator" }
  if (!verdict && kind == "cold" && v[3, "completed"] == 0) { verdict = "fail"; cause = "nothing-completed" }
  if (!verdict) verdict = "pass"
  # Saved: passed only because of the set-aside.
  saved = verdict == "pass" && aside >= 0 ? "yes" : "no" # a span is set aside only when the whole step fails

  probes = ""
  for (key in v) {
    split(key, kk, SUBSEP)
    if (kk[1] > 2 || kk[2] !~ /^probe\./ || seen[kk[2]]++) continue
    if (!((1, kk[2]) in v) || !((2, kk[2]) in v) || v[1, kk[2]] == "" || v[2, kk[2]] == "" || v[2, kk[2]] < v[1, kk[2]]) { if (verdict != "invalid") { verdict = "invalid"; cause = "counter:" kk[2]; saved = "no" } }
    else probes = probes sprintf(" %s=%s", kk[2], v[2, kk[2]] - v[1, kk[2]])
  }

  spans = " span=none"
  if (span >= 0) {
    spans = sprintf(" span=%g span.refused=%d span.refused_late=%d span.late=%d", span / 2, most, span_late, peak)
  }
  spans = spans (aside >= 0 ? sprintf(" aside=%g", aside / 2) : " aside=none") (why != "" ? " aside.why=" why : "")
  for (b = 1; b <= nbars; b++) {
    spans = spans " slow." barname[b] "=" ((pct = over_pct(b, aside)) < 0 ? "none" : sprintf("%.2f", pct))
    # A p99 over fewer than 10,000 judged values (100 beyond it) is named: n and its tail.
    if ((n = kept(b, aside)) < 10000) samples = samples sprintf("%s%s:%d:%d", samples ? "," : "", barname[b], n, n / 100)
  }
  # wall: the interval the CPU figures cover (k6's start-up and the drain included).
  printf "offered=%d share=%s unfinished=%d served=%.1f %s%s wall=%.1f outside=%.2f%s%s verdict=%s cause=%s saved=%s\n", offered,
    judged_by, unfinished, v[3, "completed"] / secs, figures, cores, wall, outside, probes, spans " samples=" (samples ? samples : "enough"), verdict, cause ? cause : "none", saved
}
