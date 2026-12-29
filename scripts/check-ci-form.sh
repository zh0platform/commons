#!/usr/bin/env bash
# Runs the scripts of the CI form (the scope and night actions and the Dependabot group merge) the way GitHub runs a bash
# step, bash --noprofile --norc -eo pipefail, against a stubbed gh, and checks what each case writes and how it ends.
set -uo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/bin"

# extract <file> <indent of run:> writes the step's script: the lines under "run: |", without their indentation.
extract() {
  awk -v run="^$2run: [|]\$" -v body="^$2  " '
    $0 ~ run { on = 1; next }
    on && $0 ~ body { sub(body, ""); print; next }
    on && NF { exit }' "$1"
}
extract .github/actions/scope/action.yml "      " >"$work/scope.sh"
extract .github/workflows/dependabot-group-merge.yml "        " >"$work/merge.sh"
extract .github/actions/night/action.yml "      " >"$work/night.sh"
for script in scope merge night; do
  [ -s "$work/$script.sh" ] || { echo "ci form: no run script found for $script: the extraction no longer fits the file"; exit 1; }
done

# The stub answers each API call as the script's --jq filter would (check runs as name, status and conclusion; scope
# asks without the status), records mergeability reads, merges and dispatches in calls, answers the n-th read with
# STUB_MERGEABLE's n-th word (MERGEABLE past its end) and ends the n-th merge as STUB_MERGES' n-th word says: 0 (or
# past its end) merges, modified is GitHub's "Base branch was modified" refusal, any other word another refusal. sleep
# is a stub that records the poll's pauses. For the night action it lists STUB_ARTIFACTS (branch, creation time and
# commit, as the --jq filter writes them), answers the open survivor issue with STUB_ISSUE, and records the label, the
# comment (its body in comment.md; STUB_COMMENT=fail refuses it) and the issue it creates; date tells the Berlin time
# STUB_CLOCK, and as +%s the n-th word of STUB_EPOCHS at its n-th call, du the size STUB_DU, flock refuses the lock
# when STUB_LOCK is busy, and timeout records its arguments and runs the command without a limit.
cat >"$work/bin/gh" <<'EOF'
#!/bin/sh
case "$*" in
  "api repos/owner/repo --jq"*) echo main ;;
  "api --paginate repos/owner/repo/actions/artifacts?name=night-complete"*)
    [ "$STUB_ARTIFACTS" != fail ] || exit 1
    [ -z "$STUB_ARTIFACTS" ] || printf '%s\n' "$STUB_ARTIFACTS" ;;
  "label create mutation-survivors"*) echo label >>"$STUB_DIR/calls" ;;
  "issue list"*) echo "$STUB_ISSUE" ;;
  "issue comment"*)
    echo "comment $3" >>"$STUB_DIR/calls"
    [ "$STUB_COMMENT" != fail ] || exit 1
    cp "$5" "$STUB_DIR/comment.md" ;;
  "issue create"*) echo create >>"$STUB_DIR/calls" ;;
  "pr list"*) printf '%s\n' "$STUB_NUMBERS" ;;
  "pr view"*)
    echo "view $3" >>"$STUB_DIR/calls"
    n=$(grep -c '^view' "$STUB_DIR/calls")
    echo "$STUB_MERGEABLE" | awk -v n="$n" '{ print ($n == "" ? "MERGEABLE" : $n) }' ;;
  "pr merge"*)
    echo "merge $3" >>"$STUB_DIR/calls"
    n=$(grep -c '^merge' "$STUB_DIR/calls")
    case $(echo "$STUB_MERGES" | awk -v n="$n" '{ print $n }') in
      ""|0) ;;
      modified) echo "GraphQL: Base branch was modified. Review and try the merge again. (mergePullRequest)" >&2; exit 1 ;;
      *) echo "GraphQL: Pull Request is not mergeable (mergePullRequest)" >&2; exit 1 ;;
    esac ;;
  "workflow run"*) echo "dispatch $3" >>"$STUB_DIR/calls"; exit "$STUB_DISPATCH" ;;
  *"--paginate repos/owner/repo/pulls/"*/commits*) printf '%s\n' "$STUB_FOREIGN" ;;
  *"/commits/"*"/pulls"*) [ "$STUB_HEAD" != fail ] || exit 1; echo "$STUB_HEAD" ;;
  *"/commits/"*"/check-runs"*".status"*) printf '%s\n' "$STUB_RUNS" ;;
  *"/commits/"*"/check-runs"*) printf '%s\n' "$STUB_RUNS" | cut -f1,3 ;;
  *"/git/commits/pushed"*) echo tree ;;
  *"/git/commits/head"*) echo "$STUB_TESTED" ;;
  *"/pulls/"*"/files"*) [ "$STUB_FILES" != fail ] || exit 1; printf '%s\n' "$STUB_FILES" ;;
  "api repos/owner/repo/pulls/"*" --jq .changed_files") echo "$STUB_COUNT" ;;
  "api repos/owner/repo/pulls/"*)
    printf '%s\towner/repo\t%s\tabc\n' "$STUB_AUTHOR" "$STUB_BRANCH" ;;
  *) echo "stub gh: unexpected call: $*" >&2; exit 1 ;;
esac
EOF
printf '#!/bin/sh\necho "pause $1" >>"$STUB_DIR/calls"\n' >"$work/bin/sleep"
cat >"$work/bin/date" <<'EOF'
#!/bin/sh
[ "$1" = +%s ] || { echo "$STUB_CLOCK"; exit 0; }
echo x >>"$STUB_DIR/epochs"
echo "$STUB_EPOCHS" | awk -v n="$(wc -l <"$STUB_DIR/epochs")" '{ print $n }'
EOF
printf '#!/bin/sh\nprintf "%%s\\t%%s\\n" "$STUB_DU" "$2"\n' >"$work/bin/du"
printf '#!/bin/sh\necho "timeout $1 $2 $3" >>"$STUB_DIR/calls"\nshift 3\nexec "$@"\n' >"$work/bin/timeout"
printf '#!/bin/sh\n[ "$STUB_LOCK" != busy ]\n' >"$work/bin/flock"
chmod +x "$work/bin/gh" "$work/bin/sleep" "$work/bin/date" "$work/bin/du" "$work/bin/timeout" "$work/bin/flock"

failed=0
# run <script> <VARIABLE=value>... runs a script with the stub's defaults, any of them overridden by the arguments.
run() {
  local script=$1
  shift
  : >"$work/output"
  : >"$work/calls"
  env GH_REPO=owner/repo SHA=pushed DEFAULT_BRANCH=main PR=1 CHECKS="qa (x64)" OPTIONAL= PATHS= BOT='dependabot[bot]' \
    GROUP_BRANCH='^dependabot/go_modules/minor-and-patch-[0-9a-f]+$' WORKFLOW=ci.yml STUB_DIR="$work" STUB_HEAD=head \
    STUB_TESTED=tree STUB_RUNS=$'qa (x64)\tcompleted\tsuccess' STUB_COUNT=2 STUB_FILES= STUB_NUMBERS=7 \
    STUB_AUTHOR='dependabot[bot]' STUB_BRANCH=dependabot/go_modules/minor-and-patch-0a1b STUB_FOREIGN= STUB_MERGES=0 \
    STUB_DISPATCH=0 STUB_MERGEABLE= "$@" PATH="$work/bin:$PATH" GITHUB_OUTPUT="$work/output" \
    bash --noprofile --norc -eo pipefail "$work/$script.sh" >"$work/log" 2>&1
}
fail() {
  echo "ci form, $1; its log:"
  cat "$work/log"
  failed=1
}

# scope <case> <wanted output> <VARIABLE=value>...: the scope script ends with status 0 and writes the wanted output.
scope() {
  local name=$1 want=$2 got
  shift 2
  run scope "$@" || { fail "scope, $name: ended with status $?"; return; }
  got=$(cat "$work/output")
  [ "$got" = "$want" ] || fail "scope, $name: wrote '$got', want '$want'"
}

pr=(EVENT=pull_request REF=refs/pull/1/merge)
scope "a set some file matches and one none matches" "unchanged=,docs," "${pr[@]}" \
  STUB_FILES=$'go.mod\nREADME.md' PATHS=$'image=Dockerfile|go\\.(mod|sum)\ndocs=docs/.*'
scope "a renamed file counts under its old name" "unchanged=" "${pr[@]}" \
  STUB_FILES=$'new.md\ngo.mod' PATHS='image=go\.mod'
scope "a malformed line, an empty and an invalid expression count as changed" "unchanged=,docs," "${pr[@]}" \
  STUB_FILES=README.md PATHS=$'Image=x\nimage=\nbad=(\ndocs=docs/.*'
scope "a failed file list counts every set as changed" "unchanged=" "${pr[@]}" STUB_FILES=fail PATHS='docs=docs/.*'
scope "3,000 files count every set as changed" "unchanged=" "${pr[@]}" STUB_COUNT=3000 STUB_FILES=go.mod \
  PATHS='docs=docs/.*'

push=(EVENT=push REF=refs/heads/main)
scope "the merged head's tree, tested green" "skip=true" "${push[@]}"
scope "a failure beside a success of the same check" "skip=false" "${push[@]}" \
  STUB_RUNS=$'qa (x64)\tcompleted\tsuccess\nqa (x64)\tcompleted\tfailure'
scope "a named check that did not run" "skip=false" "${push[@]}" STUB_RUNS=$'lint\tcompleted\tsuccess'
scope "another tree than the merged head's" "skip=false" "${push[@]}" STUB_TESTED=other
scope "no merged pull request" "skip=false" "${push[@]}" STUB_HEAD=
scope "a failed pull request lookup" "skip=false" "${push[@]}" STUB_HEAD=fail
scope "a push to another branch" "skip=false" EVENT=push REF=refs/heads/topic
green=$'qa (x64)\tcompleted\tsuccess'
scope "an optional check skipped" "skip=true" "${push[@]}" OPTIONAL=model STUB_RUNS="$green"$'\nmodel\tcompleted\tskipped'
scope "an optional check failed" "skip=false" "${push[@]}" OPTIONAL=model STUB_RUNS="$green"$'\nmodel\tcompleted\tfailure'
scope "an optional check missing" "skip=false" "${push[@]}" OPTIONAL=model
scope "a named check skipped" "skip=false" "${push[@]}" STUB_RUNS=$'qa (x64)\tcompleted\tskipped'

# merge <case> <wanted status> <wanted merges and dispatches, one line each> <VARIABLE=value>...
merge() {
  local name=$1 want=$2 calls=$3 status=0 got
  shift 3
  run merge "$@" || status=$?
  got=$(cat "$work/calls")
  [ "$status" = "$want" ] || fail "merge, $name: ended with status $status, want $want"
  [ "$got" = "$calls" ] || fail "merge, $name: called '$got', want '$calls'"
}

merge "a green group pull request merges, then CI runs" 0 $'view 7\nmerge 7\ndispatch ci.yml'
merge "each named workflow runs once" 0 $'view 7\nmerge 7\ndispatch ci.yml\ndispatch deploy.yml' WORKFLOW=$'ci.yml\ndeploy.yml'
merge "no open pull request" 0 "" STUB_NUMBERS=
merge "another author" 0 "" STUB_AUTHOR=someone
merge "not a group branch" 0 "" STUB_BRANCH=dependabot/go_modules/golang.org/x/net-0.40.0
merge "a commit by someone else" 0 "" STUB_FOREIGN=def
merge "a check still running" 0 "" STUB_RUNS=$'qa (x64)\tin_progress\t'
merge "a failure beside a success" 0 "" STUB_RUNS=$'qa (x64)\tcompleted\tsuccess\nlint\tcompleted\tfailure'
merge "a named check missing" 0 "" STUB_RUNS=$'lint\tcompleted\tsuccess'
merge "the merge waits while mergeability is unknown" 0 $'view 7\npause 2\nview 7\npause 2\nview 7\nmerge 7\ndispatch ci.yml' \
  STUB_MERGEABLE="UNKNOWN UNKNOWN CONFLICTING"
unknown=$(for _ in $(seq 29); do printf 'view 7\npause 2\n'; done; printf 'view 7')
merge "mergeability unknown after 30 reads: the merge decides" 0 "$unknown"$'\nmerge 7\ndispatch ci.yml' \
  STUB_MERGEABLE="$(printf 'UNKNOWN %.0s' $(seq 30))"
merge "a base-modified refusal waits for mergeability, then succeeds on its retry" 0 \
  $'view 7\nmerge 7\nview 7\npause 2\nview 7\nmerge 7\ndispatch ci.yml' STUB_MERGES="modified 0" STUB_MERGEABLE="MERGEABLE UNKNOWN"
merge "a base-modified refusal twice fails the run" 1 $'view 7\nmerge 7\nview 7\nmerge 7' STUB_MERGES="modified modified"
merge "another refusal is not retried and fails the run" 1 $'view 7\nmerge 7' STUB_MERGES="refused"
merge "a failed dispatch fails the run" 1 $'view 7\nmerge 7\ndispatch ci.yml' STUB_DISPATCH=1
merge "no named check merges nothing" 1 "" CHECKS=$'\n  '

# The night action runs in a repository whose history is c0 (a product file), c1 (the product file changed) and c2 (a
# test file and a document only, HEAD); off is a commit beside it. The stand-in command records its base.
repo=$work/repo
commit() { git -C "$repo" add -A && git -C "$repo" -c user.name=ci -c user.email=ci@example.test -c commit.gpgsign=false \
  commit -qm "$1" && git -C "$repo" rev-parse HEAD; }
git init -q "$repo" && mkdir "$repo/internal"
echo one >"$repo/internal/a.go" && c0=$(commit c0)
echo two >"$repo/internal/a.go" && c1=$(commit c1)
git -C "$repo" switch -qc side && echo side >"$repo/internal/b.go" && off=$(commit off) && git -C "$repo" switch -q -
echo test >"$repo/internal/a_test.go" && echo doc >"$repo/README.md" && commit c2 >/dev/null
mutate='echo "mutate $BASE" >>"$STUB_DIR/calls"'
cache=$work/volume/night/owner/repo

# night <case> <wanted status> <wanted output> <wanted calls, one a line> <VARIABLE=value>...: a written state is also
# the artifact's file.
night() {
  local name=$1 want=$2 output=$3 calls=$4 status=0 got
  shift 4
  rm -f "$work/epochs" "$cache.lock"
  : >"$work/summary"
  (cd "$repo" && run night EVENT=schedule FIRST_BASE="$c0" PRODUCT=internal COMMAND="$mutate" LIMIT_MINUTES=180 \
    CACHE_ROOT= MINI_CI_WORK="$work/volume" RUNNER_TEMP="$work/temp" GITHUB_STEP_SUMMARY="$work/summary" \
    RUN_URL=https://example.test/run STUB_CLOCK=02:00:00 STUB_DU=0 STUB_ARTIFACTS= STUB_ISSUE= STUB_COMMENT= GH_TOKEN=token \
    STUB_EPOCHS="1000 1005" STUB_LOCK= "$@") || status=$?
  got=$(cat "$work/output")
  [ "$status" = "$want" ] || fail "night, $name: ended with status $status, want $want"
  [ "$got" = "$output" ] || fail "night, $name: wrote '$got', want '$output'"
  [ "$(cat "$work/calls")" = "$calls" ] || fail "night, $name: called '$(cat "$work/calls")', want '$calls'"
  [ -z "$output" ] || [ "state=$(cat "$work/temp/night/state.txt" 2>/dev/null)" = "$output" ] ||
    fail "night, $name: the artifact's file does not hold its state"
}

night "the base is the newest night-complete on main, not another branch's" 0 state=complete "mutate $c0" \
  STUB_ARTIFACTS="main"$'\t'"2026-12-20T01:00:00Z"$'\t'"$c0"$'\n'"topic"$'\t'"2026-12-24T01:00:00Z"$'\t'"$c1"
night "no night-complete on main: the first base" 0 state=complete "mutate $c0" \
  FIRST_BASE="$c0" STUB_ARTIFACTS="topic"$'\t'"2026-12-24T01:00:00Z"$'\t'"$c1"
night "a failed artifact list fails the job" 1 "" "" STUB_ARTIFACTS=fail
night "a base that is not an ancestor of HEAD is refused" 1 "" "" FIRST_BASE="$off"
night "no product change since the base: complete, nothing mutated" 0 state=complete "" \
  STUB_ARTIFACTS="main"$'\t'"2026-12-24T01:00:00Z"$'\t'"$c1"
night "a scheduled run has no limit, also when it starts at 08:56" 0 state=complete "mutate $c0" STUB_CLOCK=08:56:00
night "a scheduled run's 124 fails the job: no limit stopped it" 124 "" "" COMMAND='exit 124' STUB_EPOCHS="1000 11800"
night "the command does not see the token" 0 state=complete "" \
  COMMAND='[ -z "${GH_TOKEN:-}" ] || echo "token seen" >>"$STUB_DIR/calls"'
night "another exit of the command fails the job" 2 "" "" COMMAND='exit 2'
limit=$'timeout -k 60 10800'
hit="1000 11800"
night "a dispatch stopped at its limit (124): unfinished" 0 state=unfinished "$limit" COMMAND='exit 124' \
  STUB_EPOCHS="$hit" EVENT=workflow_dispatch
night "a dispatch killed after its limit (137): unfinished" 0 state=unfinished "$limit" COMMAND='exit 137' \
  STUB_EPOCHS="$hit" EVENT=workflow_dispatch
night "a dispatch's own 124 before its limit fails the job" 124 "" "$limit" COMMAND='exit 124' EVENT=workflow_dispatch
night "a dispatch's own 137 before its limit fails the job" 137 "" "$limit" COMMAND='exit 137' EVENT=workflow_dispatch
night "a dispatch's limit is limit-minutes" 0 state=complete $'timeout -k 60 900\n'"mutate $c0" EVENT=workflow_dispatch \
  LIMIT_MINUTES=15
night "a limit-minutes of 200 is taken" 0 state=complete $'timeout -k 60 12000\n'"mutate $c0" EVENT=workflow_dispatch \
  LIMIT_MINUTES=200
night "a limit-minutes above 200 is refused" 1 "" "" EVENT=workflow_dispatch LIMIT_MINUTES=201
night "a limit-minutes of none runs a dispatch to its end, as a schedule" 0 state=complete "mutate $c0" \
  EVENT=workflow_dispatch LIMIT_MINUTES=none
night "no cache-root and no MINI_CI_WORK is refused" 1 "" "" MINI_CI_WORK=
grep -q "::error::cache-root" "$work/log" || fail "night, no cache-root and no MINI_CI_WORK: not refused by name"
mkdir -p "$cache" && echo verdicts >"$cache/old"
night "a cache over 10 GiB is emptied before the command" 0 state=complete "cache $cache" \
  STUB_DU=10485761 COMMAND='echo "cache $CACHE" >>"$STUB_DIR/calls"'
[ ! -e "$cache/old" ] || fail "night, a cache over 10 GiB: its old file stayed"
echo verdicts >"$cache/old"
night "a cache of 10 GiB stays" 0 state=complete "" STUB_DU=10485760 COMMAND=true
[ -e "$cache/old" ] || fail "night, a cache of 10 GiB: its file was removed"
night "a free lock gives the repository's cache, locked" 0 state=complete "cache $cache" \
  COMMAND='echo "cache $CACHE" >>"$STUB_DIR/calls"'
[ -e "$cache.lock" ] || fail "night, a free lock: the cache's lock file was not taken"
night "a busy lock gives a fresh cache under the runner's temporary folder" 0 state=complete fresh \
  STUB_LOCK=busy COMMAND='case $CACHE in "$RUNNER_TEMP"/?*) echo fresh >>"$STUB_DIR/calls" ;; esac'
grep -q "cache busy: mutating with a fresh cache" "$work/summary" || fail "night, a busy lock: the summary does not say so"
night "a busy lock never empties the cache, even over 10 GiB" 0 state=complete "" STUB_LOCK=busy \
  STUB_DU=10485761 COMMAND=true
[ -e "$cache/old" ] || fail "night, a busy lock over 10 GiB: the other run's cache was emptied"
survive='echo "internal/a.go:1 survived" >"$SURVIVORS"'
night "survivors are appended to the open issue" 0 state=complete $'label\ncomment 12' STUB_ISSUE=12 \
  COMMAND="$survive"
grep -q "internal/a.go:1 survived" "$work/comment.md" || fail "night, survivors appended: the comment lacks them"
night "a refused survivor comment fails the job, leaving no state" 1 "" $'label\ncomment 12' STUB_ISSUE=12 \
  STUB_COMMENT=fail COMMAND="$survive"
night "survivors with no open issue create it" 0 state=complete $'label\ncreate' COMMAND="$survive"
night "an unfinished run reports no survivors" 0 state=unfinished "$limit" COMMAND="$survive; exit 124" \
  STUB_EPOCHS="$hit" EVENT=workflow_dispatch

exit "$failed"
