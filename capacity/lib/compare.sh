#!/bin/sh
# Compares one commit's capacity records (README.md beside this file): the first three usable runs in the order they
# ran, every other record with the reason it was not used, per scenario the median knee and its spread, the latency
# figures at the knee, the cost per completed arrival and p50 of the scenario named by -c, and the steps that passed only
# because of a set-aside. It checks what the records show; whether a baseline is admissible beyond that (the
# foreign-CPU bound's basis, the recording commit) is the project's rule. Usage: compare.sh [-c scenario] record or
# bundle folder ... Exit 0: three runs whose knees (and cost) lie within their bars; 1: they do not; 2: refused input,
# nothing compared; 3: fewer than three usable runs, nothing judged.
set -eu
export LC_ALL=C
refuse() { echo "compare: $*" >&2; exit 2; }
cost=""
if [ "${1:-}" = -c ]; then cost=${2:?compare: -c names a scenario}; shift 2; fi
[ $# -gt 0 ] || refuse "name the records (record.txt files or bundle folders)"
for arg; do
  record=$arg
  [ ! -d "$record" ] || record="$record/record.txt"
  [ -r "$record" ] || refuse "$record cannot be read"
  [ "$(head -n 1 "$record")" = "capacity-record version=2" ] || refuse "$record is not a version 2 record"
  set -- "$@" "$record"
  shift
done
awk -v cost="$cost" '
  function field(line, name) { return match(" " line " ", " " name "=[^ ]*") ? substr(" " line " ", RSTART + length(name) + 2, RLENGTH - length(name) - 2) : "" }
  # The median of three, and the largest distance from it in d_ms and, in percent of the median, in d_pct (-1 when the
  # median is not above 0). " name=none" when a value is missing.
  function spread(name, a, b, c, pct,    m, lo, hi) {
    if (a == "" || b == "" || c == "" || a == "none" || b == "none" || c == "none") { d_pct = -1; return " " name "=none" }
    a += 0; b += 0; c += 0; lo = a < b ? (a < c ? a : c) : (b < c ? b : c); hi = a > b ? (a > c ? a : c) : (b > c ? b : c)
    m = a + b + c - lo - hi; d = hi - m > m - lo ? hi - m : m - lo; d_pct = m > 0 ? 100 * d / m : -1
    if (!pct) return sprintf(" %s=%g %s_spread_ms=%g", name, m, name, d)
    return sprintf(" %s=%g %s_spread=%s", name, m, name, d_pct < 0 ? "none" : sprintf("%.1f", d_pct))
  }
  BEGIN {
    split("served p50 p95 p99", qn, " ")
    for (i = 1; i < ARGC; i++) {
      f = ARGV[i]; done = 0; text = ""
      if (f in read) continue
      read[f] = 1
      while ((getline line < f) > 0) {
        split(line, w, " "); text = text line "\n"
        if (w[1] == "run") { done = field(line, "seconds") != ""; start[f] = field(line, "start") + 0; commit[f] = field(line, "commit"); machine[f] = field(line, "machine")
          outcome[f] = field(line, "outcome"); reason[f] = field(line, "reason"); dirty[f] = field(line, "dirty"); over[f] = field(line, "overrides") }
        if (w[1] == "service" && field(line, "role") == "sut") sut[f, field(line, "name")] = 1
        if (w[1] == "scenario") scen[f, field(line, "name")] = line
        if (w[1] == "step") steps[f, ++ns[f]] = line
      }
      close(f)
      # A run is its start: a record copied (under any name) is one run, a copy cut short (before the last field of its run
      # line) gives way to the complete one, and two different complete records of one start are refused. Nothing is
      # printed before every record is read.
      if (!done) { others = others "other record=" f " reason=incomplete\n"; continue }
      if (start[f] <= 0) { print "compare: " f " names no start" > "/dev/stderr"; exit 2 }
      if (start[f] in run) {
        if (run[start[f]] != text) { print "compare: two different records of the run started at " start[f] " (one may be a copy cut inside its last value)" > "/dev/stderr"; exit 2 }
        others = others "other record=" f " reason=duplicate\n"; continue
      }
      run[start[f]] = text
      if (commits != "" && commit[f] != commits) { print "compare: records of more than one commit" > "/dev/stderr"; exit 2 }
      if (machines != "" && machine[f] != machines) { print "compare: records of more than one machine" > "/dev/stderr"; exit 2 }
      commits = commit[f]; machines = machine[f]; complete[++nc] = f
    }
    for (i = 2; i <= nc; i++) for (j = i; j > 1 && start[complete[j - 1]] > start[complete[j]]; j--) { t = complete[j]; complete[j] = complete[j - 1]; complete[j - 1] = t }
    printf "%s", others
    for (i = 1; i <= nc; i++) {
      f = complete[i]
      why = outcome[f] != "baseline" ? outcome[f] "_" reason[f] : dirty[f] != "false" ? "dirty" : over[f] != "none" ? "overrides" : nu == 3 ? "extra" : ""
      if (why != "") print "other record=" f " reason=" why; else used[++nu] = f
    }
    printf "compare commit=%s machine=%s runs=%d usable=%d used=%s,%s,%s\n", commits, machines, nc, nu, used[1], used[2], used[3]
    if (nu < 3) { print "verdict knees=none cost=none outcome=incomplete"; exit 3 }
    knees = "pass"; costs = cost == "" ? "none" : "stop"
    for (key in sut) { split(key, k, SUBSEP); if (k[1] == used[1]) svcs[k[2]] = 1 } # one commit: the same services
    for (key in scen) { split(key, k, SUBSEP); if (k[1] == used[1]) names[k[2]] = 1 }
    for (s in names) {
      # Per run: the scenario line, and over the passing steps at its knee the largest p99 of each bar and the cost figures.
      for (r = 1; r <= 3; r++) {
        line = scen[used[r], s]; lower[r] = field(line, "lower")
        for (q = 1; q <= 4; q++) val[r, q] = field(line, qn[q])
        for (j = 1; j <= ns[used[r]]; j++) {
          st = steps[used[r], j]
          if (field(st, "scenario") != s || field(st, "verdict") != "pass" || field(st, "rate") != lower[r] || field(st, "kind") == "warmup") continue
          m = split(st, w, " ")
          for (x = 1; x <= m; x++) if (w[x] ~ /^bar\./) { b = substr(w[x], 5, index(w[x], "=") - 5); v = field(st, b "_p99"); barnames[s, b] = 1; if (barv[s, r, b] == "" || v + 0 > barv[s, r, b] + 0) barv[s, r, b] = v }
          if (s == cost) { cpu[r, "p50"] = field(st, "p50"); for (svc in svcs) cpu[r, svc] = field(st, "cpu_us." svc) }
        }
      }
      out = "scenario name=" s " outcome=" field(scen[used[1], s], "outcome") " knees=" lower[1] "," lower[2] "," lower[3]
      if (field(scen[used[1], s], "outcome") == "knee") { out = out spread("knee", lower[1], lower[2], lower[3], 1); if (d_pct < 0 || d_pct > 10) knees = "stop" }
      out = out spread("served", val[1, 1], val[2, 1], val[3, 1], 1)
      for (q = 2; q <= 4; q++) out = out spread(qn[q], val[1, q], val[2, q], val[3, q], 0)
      for (key in barnames) { split(key, k, SUBSEP); if (k[1] == s) out = out spread(k[2] "_p99", barv[s, 1, k[2]], barv[s, 2, k[2]], barv[s, 3, k[2]], 0) }
      print out
      if (s == cost) {
        costs = "pass"; out = "cost scenario=" s " rate=" lower[1] spread("p50", cpu[1, "p50"], cpu[2, "p50"], cpu[3, "p50"], 1)
        if (d_pct < 0 || d_pct >= 10) costs = "stop"
        for (svc in svcs) { out = out spread("cpu_us." svc, cpu[1, svc], cpu[2, svc], cpu[3, svc], 1); if (d_pct < 0 || d_pct >= 10) costs = "stop" }
        print out
      }
    }
    if (cost != "" && !(cost in names)) print "cost scenario=" cost " missing"
    for (r = 1; r <= 3; r++) for (j = 1; j <= ns[used[r]]; j++) if (field(steps[used[r], j], "saved") == "yes") { nsaved++; where[field(steps[used[r], j], "scenario")] = 1 }
    for (s in where) saved_in = saved_in (saved_in ? "," : "") s
    printf "saved steps=%d scenarios=%s\n", nsaved, saved_in ? saved_in : "none"
    ok = knees == "pass" && costs != "stop"
    print "verdict knees=" knees " cost=" costs " outcome=" (ok ? "baseline" : "stop")
    exit ok ? 0 : 1
  }' "$@"
