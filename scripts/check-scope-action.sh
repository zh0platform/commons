#!/usr/bin/env bash
# Runs the scope action's script the way GitHub runs a bash step (bash --noprofile --norc -eo pipefail) against a
# stubbed gh, and checks the output each case writes. A script that ends early under -e writes nothing and fails here.
set -uo pipefail
action=.github/actions/scope/action.yml
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# The step's script: the lines under "run: |", without their indentation.
awk '/^      run: \|$/ { on = 1; next } on && /^        / { sub(/^        /, ""); print; next } on && NF { exit }' \
  "$action" >"$work/run.sh"
mkdir "$work/bin"
# The stub answers each API call as the action's --jq filter would.
cat >"$work/bin/gh" <<'EOF'
#!/bin/sh
case "$*" in
  */commits/*/pulls*) echo "$STUB_HEAD" ;;
  */commits/*/check-runs*) printf '%s\n' "$STUB_RUNS" ;;
  */git/commits/pushed*) echo tree ;;
  */git/commits/head*) echo "$STUB_TESTED" ;;
  */pulls/*/files*) printf '%s\n' "$STUB_FILES" ;;
  */pulls/*) echo "$STUB_COUNT" ;;
  *) echo "stub gh: unexpected call: $*" >&2; exit 1 ;;
esac
EOF
chmod +x "$work/bin/gh"

failed=0
# expect <case> <wanted output> <VARIABLE=value>...
expect() {
  local name=$1 want=$2 got
  shift 2
  : >"$work/output"
  env GH_REPO=owner/repo SHA=pushed DEFAULT_BRANCH=main PR=1 CHECKS="qa (x64)" PATHS= STUB_HEAD=head STUB_TESTED=tree \
    STUB_RUNS="qa (x64)	success" STUB_COUNT=2 STUB_FILES= "$@" PATH="$work/bin:$PATH" GITHUB_OUTPUT="$work/output" \
    bash --noprofile --norc -eo pipefail "$work/run.sh" >"$work/log" 2>&1
  got=$(cat "$work/output")
  if [ "$got" != "$want" ]; then
    echo "scope action, $name: wrote '$got', want '$want'; its log:"
    cat "$work/log"
    failed=1
  fi
}

pr=(EVENT=pull_request REF=refs/pull/1/merge)
expect "a set some file matches and one none matches" "unchanged=,docs," "${pr[@]}" \
  STUB_FILES=$'go.mod\nREADME.md' PATHS=$'image=Dockerfile|go\\.(mod|sum)\ndocs=docs/.*'
expect "an empty and an invalid expression count as changed" "unchanged=,docs," "${pr[@]}" \
  STUB_FILES=README.md PATHS=$'image=\nbad=(\ndocs=docs/.*'
expect "every set changed" "unchanged=" "${pr[@]}" STUB_FILES=go.mod PATHS='image=go\.mod'

push=(EVENT=push REF=refs/heads/main)
expect "the merged head's tree, tested green" "skip=true" "${push[@]}"
expect "a failure beside a success of the same check" "skip=false" "${push[@]}" \
  STUB_RUNS=$'qa (x64)\tsuccess\nqa (x64)\tfailure'
expect "another tree than the merged head's" "skip=false" "${push[@]}" STUB_TESTED=other

exit "$failed"
