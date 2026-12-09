#!/usr/bin/env bash
# Runs the scripts of the CI form (the scope action and the Dependabot group merge) the way GitHub runs a bash step,
# bash --noprofile --norc -eo pipefail, against a stubbed gh, and checks what each case writes and how it ends.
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
for script in scope merge; do
  [ -s "$work/$script.sh" ] || { echo "ci form: no run script found for $script: the extraction no longer fits the file"; exit 1; }
done

# The stub answers each API call as the script's --jq filter would (check runs as name, status and conclusion; scope
# asks without the status), records mergeability reads, merges and dispatches in calls, answers the n-th read with
# STUB_MERGEABLE's n-th word (MERGEABLE past its end) and ends the n-th merge as STUB_MERGES' n-th word says: 0 (or
# past its end) merges, modified is GitHub's "Base branch was modified" refusal, any other word another refusal. sleep
# is a stub that records the poll's pauses.
cat >"$work/bin/gh" <<'EOF'
#!/bin/sh
case "$*" in
  "api repos/owner/repo --jq"*) echo main ;;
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
chmod +x "$work/bin/gh" "$work/bin/sleep"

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

exit "$failed"
