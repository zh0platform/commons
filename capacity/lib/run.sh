#!/bin/sh
# Measures a running stack's capacity step by step and writes a hashed record (README.md beside this file). The stack
# is the project's: this script only reads it (COMPOSE_PROJECT_NAME and COMPOSE_FILE name it) and runs each step with
# k6 inside the generator container. Exit 0: every scenario found its knee; 1: the record says why not; 2:
# configuration error, nothing measured.
# Scripts in single quotes run inside the helper; lists of ids and figures are split into words on purpose.
# shellcheck disable=SC2016,SC2046,SC2086
set -eu
export LC_ALL=C # numbers with a decimal point, whatever the machine's locale

STEP=20 WARM=2 SAMPLES=10000 STEP_MAX=60 DRAIN=2 WARMUP=10 STEP_COST=30 SCENARIO_SECONDS=300 RUN_SECONDS=1080 BRACKET_PERCENT=5 SHARE_PERCENT=80
started=$(date +%s)
lib=$(dirname "$0")

fail() { echo "capacity: $*" >&2; exit 2; }
for name in MACHINE TARGET SCENARIOS SERVICES P99_MS FAIL_SHARE FOREIGN_CPU_MAX FOREIGN_CPU_BASIS CODES SETTINGS OUT; do
  eval "value=\${CAPACITY_$name:-}"
  [ -n "$value" ] || fail "CAPACITY_$name is not set"
done
# One entry of CAPACITY_SCENARIOS: path, start, top and the step's least judged seconds, or `cold`: the first minute
# after CAPACITY_PREPARE restarted a system under test, at one rate and without a ramp.
fields() {
  old=$IFS IFS=:
  set -- $1
  IFS=$old path=$1 start=$2 top=$3 seconds=${4:-$STEP} warm=$WARM cold=false
  [ "$seconds" != cold ] || cold=true seconds=60 warm=0
}
for entry in $CAPACITY_SCENARIOS; do
  fields "$entry"
  [ "$start" -le "$top" ] || fail "$entry: the start rate is above the top"
  if $cold; then
    [ "$start" -eq "$top" ] || fail "$entry: a cold entry has one rate"
    continue
  fi
  awk -v r="$start" -v s="$CAPACITY_FAIL_SHARE" -v t="$seconds" 'BEGIN { exit !(r * t * s >= 1) }' ||
    fail "$entry: a step at the start rate offers too few arrivals for the fail share"
done

twice=$(for entry in $CAPACITY_SCENARIOS; do basename "${entry%%:*}" .js; done | sort | uniq -d)
[ -z "$twice" ] || fail "two entries have the scenario name" $twice

# A step's judged seconds at a rate: long enough for SAMPLES arrivals (each gives every latency bar a value, so a p99
# has 100 values beyond it), at most STEP_MAX, at least the entry's seconds.
window() { awk -v r="$1" -v s="$seconds" -v n="$SAMPLES" -v m="$STEP_MAX" 'BEGIN { w = int((n + r - 1) / r); if (w > m) w = m; print (w < s ? s : w) }'; }

# One line of the record: a kind, then name=value pairs; a value never holds a space, = or a line break.
clean() { printf '%s' "$1" | tr ' =\n' '___'; }
put() { printf '%s\n' "$*" >> "$record"; }
now() { date +%s; }
hash() { if command -v sha256sum > /dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }
inside() { docker exec "$helper" sh -c "$@"; }
field() { echo "$1" | tr ' ' '\n' | sed -n "s/^$2=//p"; }

commit=$(git rev-parse HEAD)
dirty=false
[ -z "$(git status --porcelain)" ] || dirty=true
bundle="$CAPACITY_OUT/$(date -u +%Y%m%dT%H%M%SZ)-$(git rev-parse --short HEAD)"
mkdir -p "$bundle"
record="$bundle/record.txt"
put "capacity-record version=2"

ids="" roles="" sut="" suts=""
for entry in $CAPACITY_SERVICES; do
  service=${entry%%:*} role=${entry#*:}
  container=$(docker compose ps -q "$service")
  [ -n "$container" ] || fail "service $service is not running"
  ids="$ids $service=$container"
  case $role in helper) helper=$container ;; generator) generator=$container ;; sut) sut=${sut:-$container} suts="$suts $container" ;; esac
done

# The helper sees every container's cgroup (host cgroup namespace) and the machine's /proc. Each service's folder is
# found once, by full container id.
folders=$(inside 'for pair; do printf "%s=%s " "${pair%%=*}" "$(find /sys/fs/cgroup -maxdepth 4 -type d -name "*${pair#*=}*" | head -n 1)"; done' sh $ids)

# Facts of the run before any step: the machine, the images, the services' cores and quotas, the settings, the bar.
inside 'printf "machine kernel=%s architecture=%s cpus=%s memory_kb=%s" "$(uname -r)" "$(uname -m)" \
  "$(grep -c ^processor /proc/cpuinfo)" "$(awk "/MemTotal/ { print \$2 }" /proc/meminfo)"' >> "$record"
put " docker=$(docker version --format '{{.Server.Version}}') cgroup_driver=$(docker info --format '{{.CgroupDriver}}')" \
  "busy=user+nice+system+irq+softirq+steal"
pinned=""
for entry in $CAPACITY_SERVICES; do
  service=${entry%%:*} role=${entry#*:} folder=$(field "$folders" "${entry%%:*}")
  set -- $(docker inspect --format '{{.Image}} {{.Config.Image}} {{.HostConfig.Memory}} x{{.HostConfig.CpusetCpus}}' "$(field "$ids" "$service")")
  cores=$(inside "cat '$folder/cpuset.cpus.effective'" 2> /dev/null || true)
  quota=$(inside "cut -d' ' -f1 '$folder/cpu.max'" 2> /dev/null || true)
  put "image service=$service id=$1 reference=$2"
  put "service name=$service role=$role cpuset=${cores:-unreadable} quota=${quota:-unreadable} memory=$3"
  width=$(echo "$cores" | tr ',' '\n' | awk -F- '{ n += NF == 2 ? $2 - $1 + 1 : 1 } END { print n + 0 }')
  roles="$roles $service=$role:$width"
  [ "$role" = helper ] && continue
  { [ "$quota" = max ] && [ "$4" != x ]; } || unpinned="${unpinned:-}$service "
  pinned="$pinned $service:$cores"
done
overlap=$(echo "$pinned" | tr ' ' '\n' | awk -F: 'NF == 2 { n = split($2, ranges, ",")
  for (i = 1; i <= n; i++) { m = split(ranges[i], ends, "-"); for (c = ends[1]; c <= ends[m]; c++) if (seen[c]++) print $1 } }')
environ=$(docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$sut")
for name in $CAPACITY_SETTINGS; do
  put "setting $name=$(clean "$(echo "$environ" | sed -n "s/^$name=//p")")"
done
[ -z "${CAPACITY_CONDITIONS:-}" ] || while IFS= read -r line; do
  [ -z "$line" ] || put "condition ${line%%=*}=$(clean "${line#*=}")"
done < "$CAPACITY_CONDITIONS"
# The generator's collector settings, as every step's k6 inherits them from its container.
genv=$(docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' "$generator")
for name in GOGC GOMEMLIMIT; do
  value=$(echo "$genv" | sed -n "s/^$name=//p")
  put "condition generator_$name=$(clean "${value:-unset}")"
done
put "bar p99_ms=$CAPACITY_P99_MS fail_share=$CAPACITY_FAIL_SHARE share_percent=$SHARE_PERCENT" \
  "foreign_cpu_max=$CAPACITY_FOREIGN_CPU_MAX basis=$(clean "$CAPACITY_FOREIGN_CPU_BASIS")"
put "shape model=open step=$STEP warm=$WARM samples=$SAMPLES step_max=$STEP_MAX drain=$DRAIN warmup=$WARMUP scenario=$SCENARIO_SECONDS run=$RUN_SECONDS" \
  "bracket_percent=$BRACKET_PERCENT virtual_users=10+rate/4_made_before_the_step"

finish() { # outcome, reason
  overridden=$(for pair in ${CAPACITY_OVERRIDES:-none}; do printf '%s,' "${pair%%=*}"; done) # names only, never values
  put "run start=$started commit=$commit dirty=$dirty overrides=${overridden%,}" \
    "machine=$CAPACITY_MACHINE outcome=$1 reason=$(clean "$2") seconds=$(($(now) - started))"
  (cd "$bundle" && hash ./* > SHA256SUMS.partial && mv SHA256SUMS.partial SHA256SUMS)
  echo "capacity: $1 ($2); record $record" >&2
  [ "$1" = baseline ] && exit 0
  exit 1
}
[ -z "${unpinned:-}" ] || finish invalid "not-pinned:${unpinned% }"
[ -z "$overlap" ] || finish invalid "shared-core:$(echo "$overlap" | head -n 1)"

# Each read prints name=value pairs: the clock, the machine's busy time, per service its CPU time and OOM kills, and
# the project's probe counters.
counters() {
  { inside '
    printf "uptime=%s " "$(cut -d" " -f1 /proc/uptime)"
    awk "/^cpu / { printf \"busy=%d \", \$2 + \$3 + \$4 + \$7 + \$8 + \$9 }" /proc/stat
    for pair; do
      awk -v s="${pair%%=*}" "/^usage_usec/ { printf \"cpu.%s=%s \", s, \$2 }" "${pair#*=}/cpu.stat"
      awk -v s="${pair%%=*}" "/^oom_kill / { printf \"oom.%s=%s \", s, \$2 }" "${pair#*=}/memory.events"
      awk -v s="${pair%%=*}" "{ printf \"peak.%s=%s \", s, \$1 }" "${pair#*=}/memory.peak" 2> /dev/null || true
    done' sh $folders 2> /dev/null || true # one argument per service: word splitting intended
    if [ -n "${CAPACITY_STEP_PROBE:-}" ] && [ "$kind" != cold ]; then sh -c "$CAPACITY_STEP_PROBE" | sed 's/^/probe./'; fi
  } | tr '\n' ' '
  echo
}

# One k6 run at $rate for $1 seconds (k6 learns the step's kind too), then its step line; sets verdict (pass, fail, invalid, rig-bound), cause and
# the figures the scenario line needs.
n=0
step() {
  n=$((n + 1))
  before=$(counters)
  output=$(docker exec -e CAPACITY_TARGET -e CAPACITY_CODES -e CAPACITY_P99_MS -e CAPACITY_RATE="$rate" -e CAPACITY_SECONDS="$1" -e CAPACITY_WARM_SECONDS="$warm" -e CAPACITY_KIND="$kind" \
    "$generator" k6 run --quiet --no-color --log-output=none "$path" 2> /dev/null || true)
  after=$(counters)
  echo "$output" | sed 1d > "$bundle/step-$n.json"
  line=$(printf '%s\n%s\n%s\n' "$before" "$after" "$(echo "$output" | head -n 1)" | awk -v rate="$rate" -v secs="$1" \
    -v share="$CAPACITY_FAIL_SHARE" -v limit="$SHARE_PERCENT" \
    -v foreign="$CAPACITY_FOREIGN_CPU_MAX" -v roles="$roles" -v kind="$kind" -f "$lib/judge.awk")
  # The project's own bars over the whole step line (probe deltas included): a missed one fails a step that passed or
  # dropped arrivals; a check that cannot run makes the step invalid.
  case "$(field "$line" verdict):$(field "$line" cause)" in pass:none | rig-bound:generator)
    if [ -z "${CAPACITY_STEP_CHECK:-}" ] || [ "$kind" = cold ]; then :
    elif missed=$(echo "scenario=$scenario kind=$kind $line" | sh -c "$CAPACITY_STEP_CHECK"); then
      missed=$(echo "$missed" | tr -c 'A-Za-z0-9_\n' '_' | paste -sd, -)
      [ -z "$missed" ] || line="${line% verdict=*} verdict=fail cause=bar:$missed saved=no"
    else
      line="${line% verdict=*} verdict=invalid cause=step-check saved=no"
    fi ;;
  esac
  put "step scenario=$scenario number=$n kind=$kind rate=$rate seconds=$1${restarted:+ restarted=$restarted} $line"
  verdict=$(field "$line" verdict) cause=$(field "$line" cause)
  served=$(field "$line" served) p50=$(field "$line" p50) p95=$(field "$line" p95) p99=$(field "$line" p99)
}

# When Docker last started each system under test; it fails when one of the containers is gone. One call: after the
# restart its time is lost from the cold minute.
starts() { docker inspect --format '{{index .Config.Labels "com.docker.compose.service"}}={{.State.StartedAt}}' $suts 2> /dev/null; }

# The highest of a list of rates below a limit (0 when none), and the lowest of a list (0 when empty).
below() { echo "$1" | tr ' ' '\n' | awk -v l="$2" '$1 != "" && $1 < l && $1 > m { m = $1 } END { print m + 0 }'; }
lowest() { echo "$1" | tr ' ' '\n' | awk '$1 != "" && (m == "" || $1 < m) { m = $1 } END { print m + 0 }'; }
max() { awk -v a="$1" -v b="$2" 'BEGIN { print (a + 0 > b + 0) ? a : b }'; }

outcomes="" worst=""
for entry in $CAPACITY_SCENARIOS; do
  fields "$entry"
  cost=$(($(window "$start") + warm + STEP_COST - STEP)) # the longest step (its rate is the lowest), drain and reads
  scenario=$(basename "$path" .js) began=$(now) first=$((n + 1)) restarted=""
  if $cold; then times=$(starts) || fail "$scenario: a system under test is gone"; fi
  [ -z "${CAPACITY_PREPARE:-}" ] || sh -c "$CAPACITY_PREPARE \"\$1\"" sh "$scenario" || fail "$scenario: CAPACITY_PREPARE failed"
  if $cold; then
    again=$(starts) || again=$times
    restarted=$(echo "$again" | grep -vxF "$times" | cut -d= -f1 | paste -sd, -)
    [ -n "$restarted" ] || fail "$scenario: no service was restarted in place"
  fi
  deadline=$((began + SCENARIO_SECONDS))
  [ "$deadline" -le $((started + RUN_SECONDS)) ] || deadline=$((started + RUN_SECONDS))
  passes="" fails="" rig="" measured="" confirmed="" outcome="" ceiling=0 first_fail=none hi=0 upper=0 lo=0
  rate=$start kind=cold
  if ! $cold; then
    kind=warmup
    step "$WARMUP"
    [ "$verdict" != invalid ] || outcome=invalid
    kind=climb
    [ "$start" -ne "$top" ] || kind=held # one check at a fixed load
  fi
  while [ -z "$outcome" ]; do
    [ $(($(now) + cost)) -le "$deadline" ] || { outcome=out_of_time; break; }
    step "$(window "$rate")"
    [ "$verdict" = invalid ] || ceiling=$(max "$ceiling" "$served")
    case $verdict in
      invalid) outcome=invalid; break ;;
      rig-bound) rig="$rig $rate" ;;
      pass) passes="$passes $rate" measured="$measured $rate:$served:$p50:$p95:$p99"; [ "$kind" = confirm ] && confirmed=$rate ;;
      # A failed repeat is the first fail: near the knee one pass can be luck, so the search goes on below it.
      fail) fails="$fails $rate"; [ "$rate" -ne "$(lowest "$fails")" ] || first_fail=$cause
        [ "$kind" != confirm ] || passes=$(echo "$passes" | tr ' ' '\n' | grep -vx "$rate" | tr '\n' ' ') ;;
    esac
    hi=$(lowest "$fails") upper=$(lowest "$fails $rig")
    [ "$upper" -gt 0 ] || upper=$((top + 1))
    lo=$(below "$passes" "$upper")
    if [ "$upper" -gt "$top" ]; then
      [ "$lo" -lt "$top" ] || { outcome=at_least_top; break; }
      rate=$((lo * 2)) kind=climb
      [ "$rate" -le "$top" ] || rate=$top
    elif [ "$lo" -eq 0 ]; then
      if [ "$upper" = "$hi" ]; then outcome=below_start; else outcome=rig_bound; fi
    elif [ "$confirmed" = "$lo" ]; then
      if [ "$upper" = "$hi" ]; then outcome=knee; else outcome=rig_bound; fi
    elif [ $(((upper - lo) * 100)) -le $((lo * BRACKET_PERCENT)) ] || [ $(($(now) + 2 * cost)) -gt "$deadline" ]; then
      rate=$lo kind=confirm
    else
      rate=$(((lo + upper) / 2)) kind=refine
    fi
  done
  case $kind:$outcome in held:at_least_top) outcome=held ;; cold:at_least_top) outcome=cold ;; held:below_start | cold:below_start) outcome=fail ;; esac
  # At the knee's lower bound (a held entry's rate), over every pass there: the lowest served rate and the highest p50,
  # p95 and p99.
  set -- none none none none
  case $outcome in knee | held | cold) set -- $(echo "$measured" | tr ' ' '\n' | awk -F: -v r="$lo" '$1 == r {
    if (s == "" || $2 < s) s = $2; if ($3 > m) m = $3; if ($4 > p) p = $4; if ($5 > q) q = $5 } END { print s, m, p, q }') ;;
  esac
  # The upper end only when one was observed: a judged fail or a rate the rig could not offer.
  kind_of_upper=none
  if [ "$upper" -gt 0 ] && [ "$upper" -le "$top" ]; then
    kind_of_upper=fail
    [ "$upper" = "$hi" ] || kind_of_upper="rig-bound"
  else
    upper=0
  fi
  put "scenario name=$scenario outcome=$outcome lower=$lo upper=$upper upper_kind=$kind_of_upper" \
    "bracket_percent=$(awk -v l="$lo" -v u="$upper" 'BEGIN { if (l && u) printf "%.1f", 100 * (u - l) / l; else printf "none" }')" \
    "served=$1 p50=$2 p95=$3 p99=$4 ceiling=$ceiling first_fail=$first_fail steps=$((n - first + 1)) seconds=$(($(now) - began))"
  [ "$outcome" != invalid ] || finish invalid "$scenario:$cause"
  outcomes="$outcomes $scenario=$outcome"
  case $outcome in knee | held | cold) ;; *) worst=${worst:-$outcome} ;; esac
done
# The project's measurements after the last scenario, while the stack still holds what the run produced.
if [ -n "${CAPACITY_CLOSING:-}" ]; then
  closing=$(CAPACITY_FOLDERS="$folders" sh -c "$CAPACITY_CLOSING") || finish invalid closing
  put "closing $(echo "$closing" | tr '\n' ' ')"
  over=$(field "$(echo "$closing" | tr '\n' ' ')" over)
  [ "$over" = none ] || finish fail "closing:${over:-no_bar}"
fi
finish "${worst:-baseline}" "$outcomes"
