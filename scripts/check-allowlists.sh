#!/bin/sh
# Checks the allow lists, the only places a scanner finding may be silenced (README, "Allow lists"): Betterleaks',
# Trivy's and, where the repository has a ZAP scan, ZAP's with the scan's plan.
#
#   check-allowlists.sh           the repository's .betterleaks.toml, .trivyignore.yaml and, where it exists,
#                                 .trivyignore-base.yaml, test/zap/allowlist.tsv and
#                                 test/zap/plan.yaml where the ZAP scan is, the absence of every other ignore file, and
#                                 the probe: the secret scan must still report a planted token
#   check-allowlists.sh FILE...   only the layout, fields and dates of the given files (*.toml as Betterleaks,
#                                 *plan.yaml as the ZAP plan, *trivyignore-base.yaml as Trivy's base list, other *.yaml
#                                 as Trivy's product list, *.tsv as ZAP), for the fixtures
#                                 that prove this check
#
# Each file must be in its canonical layout, line by line; anything else fails, because a shell check cannot parse
# general TOML or YAML and must not pass what it does not understand. An entry is expired from 00:00 UTC on its date.
# BETTERLEAKS names the pinned binary (the probe needs it). Prints one line per problem and exits 1, or one summary.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd -P)
today=$(date -u +%Y-%m-%d)

# Shared by both layouts: real calendar dates, and the expiry rule.
awk_dates='
function valid_date(d,    y, m, n) {
	if (d !~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]$/) return 0
	y = substr(d, 1, 4) + 0; m = substr(d, 6, 2) + 0; n = substr(d, 9, 2) + 0
	if (m < 1 || m > 12 || n < 1) return 0
	if (m == 2) return n <= ((y % 4 == 0 && y % 100 != 0) || y % 400 == 0 ? 29 : 28)
	return n <= ((m == 4 || m == 6 || m == 9 || m == 11) ? 30 : 31)
}
function problem(line, text) { printf "%s:%d: %s\n", FILENAME, line, text; bad = 1 }
function check_date(line, id, d) {
	if (!valid_date(d)) problem(line, id ": malformed date")
	else if (d <= today) problem(line, id ": expired on " d)
}
'

# .betterleaks.toml: the [extend] header, then entries of description, paths, regexes and condition, in that order;
# the file's own header says why an entry is global and narrowed to one file and one exact value.
check_betterleaks() {
	awk -v today="$today" "$awk_dates"'
	function literal(v) { return v ~ /^\^([A-Za-z0-9\/_@:=-]|\\[.+\/-])+\$$/ }
	function close_entry() {
		if (state != "" && state != "condition") problem(start, id ": missing field " next_field[state])
		state = ""
	}
	BEGIN { next_field["entry"] = "description"; next_field["description"] = "paths"
		next_field["paths"] = "regexes"; next_field["regexes"] = "condition" }
	/^[ \t]*#.*betterleaks\/betterleaks#300/ { noted = 1 }
	/^[ \t]*(#.*)?$/ { next }
	header < 2 {
		if (header == 0 && $0 == "[extend]") { header = 1; next }
		if (header == 1 && $0 == "useDefault = true") { header = 2; next }
		problem(NR, "not the canonical layout: the file starts with [extend] and useDefault = true"); exit
	}
	$0 == "[[allowlists]]" {
		if (!noted) problem(NR, "not the canonical layout: the header comment naming betterleaks/betterleaks#300 is missing")
		noted = 1; close_entry(); state = "entry"; start = NR; id = "entry at line " NR; next
	}
	/^\[/ { problem(NR, "table not allowed (only [extend] and [[allowlists]])"); next }
	/^[A-Za-z]+ = / && $1 !~ /^(description|paths|regexes|condition)$/ {
		problem(NR, "key not allowed (an entry has only description, paths, regexes and condition)"); next
	}
	state == "entry" && /^description = "BL-[0-9]+: .*; expires=[^"]*"$/ {
		text = $0; sub(/^description = "/, "", text); sub(/"$/, "", text)
		id = text; sub(/:.*/, "", id)
		date = text; sub(/.*; expires=/, "", date)
		reason = text; sub(/^[^:]*: /, "", reason); sub(/; expires=[^;]*$/, "", reason)
		if (reason !~ /[^[:space:]]/ || reason ~ /["\\]|expires=/) problem(NR, id ": the reason is empty or holds \", \\ or expires=")
		if (seen[id]++) problem(NR, id ": duplicate ID")
		check_date(NR, id, date); state = "description"; next
	}
	state == "description" && /^paths = \[\047[^\047]*\047\]$/ {
		if (!literal(substr($0, 11, length($0) - 12))) problem(NR, id ": path not an anchored literal (one file)")
		state = "paths"; next
	}
	state == "paths" && /^regexes = \[\047[^\047]*\047\]$/ {
		if (!literal(substr($0, 13, length($0) - 14))) problem(NR, id ": regex not an anchored literal (one exact value)")
		state = "regexes"; next
	}
	state == "regexes" && $0 == "condition = \"AND\"" { state = "condition"; next }
	{ problem(NR, "not the canonical layout" (state == "" ? "" : ", expected " next_field[state] " of " id)) }
	END {
		if (header < 2) { if (!bad) problem(NR, "not the canonical layout: no [extend] header") }
		else if (!noted) problem(NR, "not the canonical layout: the header comment naming betterleaks/betterleaks#300 is missing")
		close_entry(); exit bad
	}
	' "$1"
}

# Trivy's lists: sections of entries of id, statement and expired_at, an empty section written "<key>: []", each section
# once. A product list (.trivyignore.yaml) has vulnerabilities and may have licenses, the Go modules' licences beyond
# the base six of scripts/scan-image.sh, never a copyleft one (GPL, AGPL, LGPL, SSPL, EUPL, OSL, RPL, CPAL). A base
# list (.trivyignore-base.yaml) has only licenses: those of the base image's own OS packages, copyleft included, which
# the image is allowed to carry.
check_trivy() {
	awk -v today="$today" -v kind="$2" "$awk_dates"'
	function close_entry() {
		if (state == "id") problem(start, id ": missing field statement")
		else if (state == "statement") problem(start, id ": missing field expired_at")
		state = ""
	}
	function close_section() {
		close_entry()
		if (section != "" && !entries) problem(opened, "not the canonical layout: an empty list is written " section ": []")
		section = ""
	}
	BEGIN { allowed = kind == "base" ? " licenses " : " vulnerabilities licenses " }
	/^[ \t]*(#.*)?$/ { next }
	/^[a-z]+:( \[\])?$/ {
		close_section(); key = $1; sub(/:$/, "", key)
		if (index(allowed, " " key " ") == 0) problem(NR, key ": section not allowed in a " kind " list (allowed:" allowed ")")
		if (count[key]++) problem(NR, key ": section repeated")
		if ($2 != "[]") { section = key; opened = NR; entries = 0 }
		next
	}
	section == "" { problem(NR, "not the canonical layout"); next }
	/^  - id: / {
		close_entry(); value = substr($0, 9); id = "entry at line " NR; start = NR; entries++; state = "id"
		if (section == "licenses" ? value !~ /^[A-Za-z0-9][A-Za-z0-9.+-]*$/ : value !~ /^[A-Z]+-[A-Za-z0-9._-]+$/) problem(NR, id ": malformed " section " id")
		else if (seen[section, value]++) problem(NR, id ": duplicate ID")
		if (section == "licenses" && kind == "product" && tolower(value) ~ /^(a?gpl|lgpl|sspl|eupl|osl|rpl|cpal)/) problem(NR, id ": copyleft licence " value " (a product list may not allow it)")
		next
	}
	state == "id" && /^    statement: "[^"\\]*[^"\\[:space:]][^"\\]*"$/ { state = "statement"; next }
	state == "statement" && /^    expired_at: [^ ]+$/ { check_date(NR, id, substr($0, 17)); state = ""; next }
	state != "" && /^    statement:/ { problem(NR, id ": malformed statement"); next }
	state != "" && /^    expired_at:/ { problem(NR, id ": malformed expired_at"); next }
	{ problem(NR, "not the canonical layout") }
	END {
		close_section()
		want = kind == "base" ? "licenses" : "vulnerabilities"
		if (!count[want]) problem(NR, "not the canonical layout: no " want " key")
		exit bad
	}
	' "$1"
}

# test/zap/allowlist.tsv: ID, rule, URL, expiry and reason, tab-separated. The URL is an anchored pattern of one https
# host, or one http host of a single label with a letter and an explicit port (a scan inside the Compose network, such
# as http://agent:8080), and a path of at least two segments, none of them . or .., optionally ending in /.*; it holds
# no quote, class, group, alternation or other quantifier, so it cannot widen past that path. Rules 10021 (no nosniff)
# and 10038 (HTML without a Content-Security-Policy) take no entry: the scan judges them High whatever ZAP's risk, and
# an entry would drop the very instances it exists to catch.
check_zap_list() {
	awk -F '\t' -v today="$today" "$awk_dates"'
	function url_ok(u,    path, n, i, segment) {
		if (u !~ /^\^(https:\/\/[A-Za-z0-9-]+(\\\.[A-Za-z0-9-]+)*|http:\/\/[A-Za-z0-9-]*[A-Za-z][A-Za-z0-9-]*:[0-9]+)(\/([A-Za-z0-9_~-]|\\\.)+)(\/([A-Za-z0-9_~-]|\\\.)+)+(\/\.\*)?\$$/) return 0
		path = u; sub(/^\^https?:\/\/[^\/]*\//, "", path); sub(/(\/\.\*)?\$$/, "", path)
		n = split(path, segment, "/")
		for (i = 1; i <= n; i++) if (segment[i] ~ /^(\\\.)+$/) return 0
		return 1
	}
	BEGIN { split("ID rule URL expiry reason", field, " ") }
	/^[ \t]*(#.*)?$/ { next }
	{
		id = $1 ~ /^ZAP-[0-9]+$/ ? $1 : "entry at line " NR
		if (NF < 5) { problem(NR, id ": missing field " field[NF + 1]); next }
		if (NF > 5) { problem(NR, id ": extra field (five tab-separated fields: ID, rule, URL, expiry, reason)"); next }
		if ($1 !~ /^ZAP-[0-9]+$/) problem(NR, id ": ID not ZAP-<number>")
		else if (seen[$1]++) problem(NR, id ": duplicate ID")
		if ($2 !~ /^[0-9]+$/) problem(NR, id ": rule not a ZAP rule number")
		else if ($2 == "10021" || $2 == "10038") problem(NR, id ": rule " $2 " is always High in the scan; an always-High rule takes no exception")
		if (!url_ok($3)) problem(NR, id ": URL not ^https://<host>/<segment>/<segment>[/.*]$ or ^http://<single-label host>:<port>/<segment>/<segment>[/.*]$, with each dot written \\. (no . or .. segment, no other regex)")
		check_date(NR, id, $4)
		if ($5 !~ /[^[:space:]]/) problem(NR, id ": blank reason")
	}
	END { exit bad }
	' "$1"
}

# test/zap/plan.yaml in its canonical block layout: each line blank, a whole-line comment, or one bare key at an even
# indent with a plain value (a word, a path, a number, "${NAME}" or ["${NAME}"]); a job's type only as
# "  - type: <job>" under the one top-level jobs key, each of the four the scan needs exactly once. So no flow mapping, quoted key, explicit key, anchor, tag, escape or
# inline comment can hide another job or an alert filter that changes what the report holds (the test judges the
# report, test/zap).
check_zap_plan() {
	awk "$awk_dates"'
	BEGIN { split("openapi activeScan passiveScan-wait report", needed, " ") }
	/^[ \t]*(#.*)?$/ { next }
	/^[^ ]/ { section = $0 }
	/^(  )*(- )?jobs:/ { jobs++; if ($0 == "jobs:") toplevel = 1 }
	section == "jobs:" && /^  [^ -]/ { problem(NR, "under jobs, a line that is not a job entry (\"  - type: <job>\"): jobs must be a list") }
	/^(  )*(- )?type:/ {
		if ($0 !~ /^  - type: (openapi|activeScan|passiveScan-wait|report)$/) problem(NR, "a job other than openapi, activeScan, passiveScan-wait or report, or not written \"  - type: <job>\"; an exception goes in test/zap/allowlist.tsv, never in a plan job")
		else if (section != "jobs:") problem(NR, "job " $3 " outside the top-level jobs key")
		else job[$3]++
		next
	}
	!/^(  )*(- )?[A-Za-z][A-Za-z]*:( ([A-Za-z0-9_.\/-]+|"\$\{[A-Z]+\}"|\["\$\{[A-Z]+\}"\]))?$/ {
		problem(NR, "not the canonical plan layout (one bare key, a plain value, block style, no inline comment)")
	}
	END {
		if (jobs != 1 || !toplevel) problem(NR, "jobs key " jobs + 0 " times, want it once, bare, at the top level")
		for (i = 1; i <= 4; i++) if (job[needed[i]] != 1) problem(NR, "job " needed[i] ": " job[needed[i]] + 0 " times, want exactly once (the scan needs openapi, activeScan, passiveScan-wait and report)")
		exit bad
	}
	' "$1"
}

check_file() {
	case $1 in
	*.toml) check_betterleaks "$1" ;;
	*plan.yaml) check_zap_plan "$1" ;;
	*trivyignore-base.yaml) check_trivy "$1" base ;;
	*.yaml) check_trivy "$1" product ;;
	*.tsv) check_zap_list "$1" ;;
	*) echo "$1: neither a Betterleaks (.toml), Trivy (.yaml), ZAP plan (plan.yaml) nor ZAP (.tsv) allow list"; return 1 ;;
	esac
}

# The probe: a throw-away repository where one commit modifies a file and adds another, and a merge commit adds a third
# of its own, each line holding a fresh github-pat token and an inline allow comment; the real history scan must report
# all three, each as rule, file:line and the commit that added it, and nothing it
# writes, on either stream, may hold a planted token or the planted line's text. It runs with Git's repository
# variables cleared and no global or system configuration, so inside a pre-commit hook it never touches the commit
# being made, and it stops at the first failed step: it runs as a condition, where set -e does not apply. Exit 2 when
# the scan printed what it must not, 1 when it did not report the three findings.
probe() (
	repository_variables=$(git rev-parse --local-env-vars) && [ -n "$repository_variables" ] || return 1
	unset $repository_variables || return 1
	export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
	dir=$(mktemp -d) && [ -d "$dir" ] || return 1
	trap 'rm -rf "$dir"' EXIT
	tokens=""
	plant() {
		token=ghp_0123456789abcdef0123456789abcdef$(od -An -N2 -tx1 /dev/urandom | tr -d ' \n') &&
			tokens="$tokens $token" && printf 'token = "%s" # gitleaks:allow betterleaks:allow\n' "$token" >>"$dir/$1"
	}
	in_probe() { git -C "$dir" -c user.name=probe -c user.email=probe@example.invalid -c commit.gpgsign=false \
		-c core.hooksPath=/dev/null "$@"; }
	git -c init.defaultBranch=main init -q "$dir" && echo base >"$dir/modified.txt" &&
		in_probe add -A && in_probe commit -q -m base || return 1
	base=$(in_probe rev-parse HEAD) || return 1
	in_probe checkout -q -b side && echo side >"$dir/side.txt" && in_probe add -A && in_probe commit -q -m side &&
		in_probe checkout -q main && plant modified.txt && plant added.txt && in_probe add -A && in_probe commit -q -m probe &&
		planted=$(in_probe rev-parse HEAD) &&
		in_probe merge -q --no-ff --no-commit side >/dev/null 2>&1 && plant merged.txt && in_probe add -A && in_probe commit -q -m merge &&
		merge=$(in_probe rev-parse HEAD) || return 1
	report=$(sh "$root/scripts/scan-secrets.sh" history "$base" "$dir" 2>&1) && return 1
	for token in $tokens betterleaks:allow 'token = "'; do
		case $report in *"$token"*) return 2 ;; esac
	done
	# Each finding is exactly one line of scripts/findings.tmpl's three fields: rule, file:line, the adding commit.
	for record in "modified.txt:2 $planted" "added.txt:1 $planted" "merged.txt:1 $merge"; do
		printf '%s\n' "$report" | grep -qFx "github-pat $record" || return 1
	done
)

status=0
if [ $# -gt 0 ]; then
	for file in "$@"; do check_file "$file" || status=1; done
	exit $status
fi

: "${BETTERLEAKS:?BETTERLEAKS must name the pinned betterleaks binary (the probe needs it)}"
cd "$root"
for ignore in .betterleaksignore .gitleaksignore .trivyignore; do
	if [ -e "$ignore" ]; then echo "$ignore: ignore file present; the only allow lists are .betterleaks.toml and .trivyignore.yaml"; status=1; fi
done
lists=".betterleaks.toml .trivyignore.yaml"
if [ -e .trivyignore-base.yaml ]; then lists="$lists .trivyignore-base.yaml"; fi
# The ZAP list and plan are checked wherever the ZAP scan (test/zap or its workflow) is, so deleting either fails
# instead of passing unchecked; a repository without a ZAP scan has neither.
if [ -d test/zap ] || [ -e .github/workflows/zap.yml ] || [ -e .github/workflows/zap.yaml ]; then lists="$lists test/zap/allowlist.tsv test/zap/plan.yaml"; fi
for list in $lists; do
	if [ -f "$list" ]; then check_file "$list" || status=1; else echo "$list: file missing"; status=1; fi
done
if [ $status -eq 0 ]; then
	probe && fired=0 || fired=$?
	case $fired in
	0) ;;
	2) echo "probe leaked: the secret scan printed a planted token or the planted line"; status=1 ;;
	*) echo "probe did not fire: the secret scan did not report the three planted github-pat tokens, each with its line and commit, through scripts/scan-secrets.sh"; status=1 ;;
	esac
fi
[ $status -ne 0 ] || echo "allow lists: canonical, none expired, probe fired"
exit $status
