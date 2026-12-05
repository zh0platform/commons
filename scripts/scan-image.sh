#!/bin/sh
# Scans the image archives make image wrote, bin/image-<arch>.tar, one per shipped platform, for critical
# vulnerabilities with a fix, and for licences outside the allow lists (README, "Allow lists").
#
#   scan-image.sh PLATFORM...     the shipped platforms, for example linux/amd64 linux/arm64
#
# First every archive must hold exactly one image of its platform (read from its own configuration, never loaded into
# Docker); then each is scanned, the second also after a finding in the first. TRIVY names the pinned binary and
# TRIVY_CACHE the database folder every scan on this host shares. Each scan, with its retry, holds a lock on
# TRIVY_CACHE/scan.lock (flock; required on Linux) on a descriptor Trivy inherits, so a Trivy that outlives a killed
# job keeps it until it exits; a Trivy error other than a finding removes the database (TRIVY_CACHE/db, never the lock)
# and scans once more. Exit 1 on a finding or on any failure.
#
# The licences: the base six below are allowed everywhere. Each archive's OS packages may also carry those of
# .trivyignore-base.yaml, the base image's own; the Go modules of go.mod, where it exists, those in the licenses section
# of .trivyignore.yaml. Trivy reads neither file by itself. Both passes need no database and take no lock; each also
# checks that Trivy saw what it judges (OS packages, each with a licence; every module go.mod requires, with a licence),
# so an empty module cache (GOPATH) or an unreadable archive fails instead of passing. The module pass reads go.mod's
# requirements with go mod edit, so a repository with a go.mod needs go on PATH.
set -eu

trivy=${TRIVY:?TRIVY must name the pinned trivy binary}
cache=${TRIVY_CACHE:?TRIVY_CACHE must name the database folder}
case $trivy:$cache in /*:/*) ;; *) echo "image scan: TRIVY and TRIVY_CACHE must be absolute paths" >&2; exit 1 ;; esac
cd "$(dirname "$0")/.."
# One scan's bound. derived: five times the slowest scan measured, 25 s on the Mac with the database download (cold on
# the Ampere, 2026-11-24, both scans with the download took 14 s, the download itself 7 s).
timeout=2m
# How long a scan waits for another to finish with the database. derived: a waiter waits for whole holds; one hold is
# a scan, the database's removal and one more scan, at most 2 x timeout and about 30 s, 270 s, so 300 s covers one
# other job's hold at its worst, or several at the cold figures (about 30 s each; three jobs ran at once on
# 2026-11-24). A longer wait fails the run, naming the lock (the runner's capacity is not readable from a job).
wait=300
findings=3 locked_out=4
base_licences=MIT,BSD-2-Clause,BSD-3-Clause,Apache-2.0,ISC,MPL-2.0

fail() {
	echo "image scan: $*" >&2
	exit 1
}

# Trivy with the flags every pass shares: no config file, no telemetry, the database cache, a time limit.
run_trivy() {
	"$trivy" "$@" --config "" --disable-telemetry --skip-version-check --no-progress --cache-dir "$cache" \
		--cache-backend memory --timeout "$timeout"
}

scan() {
	run_trivy image --input "$1" --scanners vuln --severity CRITICAL --ignore-unfixed --exit-code $findings \
		--ignorefile .trivyignore.yaml
}

# One archive: the scan, and after an error the database's removal and one more scan, whose result is final.
scan_once_more() {
	scan "$1" && return 0 || status=$?
	[ $status -ne $findings ] || return $findings
	# Killed by a signal (a cancel): not a broken database, so nothing is removed.
	[ $status -le 128 ] || return $status
	echo "image scan: Trivy failed (exit $status); removing its database and scanning once more" >&2
	rm -rf "$cache/db"
	scan "$1"
}

# One licence pass: Trivy's JSON with the whole inventory (the allow list removes findings, not the inventory's
# licences). It reads no database and writes nothing to the cache, so it needs no lock.
licences() {
	run_trivy "$@" --scanners license --list-all-pkgs --format json --ignored-licenses "$base_licences" --quiet
}

# Judges one pass's JSON on stdin: KIND os (OS packages) or go (go.mod's modules, given as `go mod edit -json`), and
# the target's name.
judge() {
	python3 -I -c '
import json, sys
kind, target = sys.argv[1], sys.argv[2]
results = json.load(sys.stdin).get("Results") or []
findings = [f for r in results for f in (r.get("Licenses") or [])]
for f in findings:
    print("%s: %s" % (f.get("PkgName"), f.get("Name")))
packages = [p for r in results for p in (r.get("Packages") or [])]
seen = {p["Name"] for p in packages}
licensed = {p["Name"] for p in packages if p.get("Licenses")}
problem = ""
if kind == "os":
    missing = sorted(seen - licensed)
    if not seen:
        problem = "Trivy found no OS package in %s" % target
    elif missing:
        problem = "OS packages without a licence in %s: %s" % (target, " ".join(missing))
else:
    required = {r["Path"] for r in json.loads(sys.argv[3]).get("Require") or []}
    missing = sorted(required - licensed)
    if missing:
        problem = "modules of %s without a licence in Trivy'"'"'s list (an incomplete module cache, or no recognised licence): %s" % (target, " ".join(missing))
sys.stdout.flush()
if problem:
    print("image scan: " + problem, file=sys.stderr)
if findings:
    print("image scan: licences outside the allow list in " + target, file=sys.stderr)
sys.exit(1 if problem or findings else 0)
' "$@"
}

[ $# -gt 0 ] || fail "usage: scan-image.sh PLATFORM..."
archive_of() { echo "bin/image-${1#*/}.tar"; }

for platform in "$@"; do
	archive=$(archive_of "$platform")
	[ -s "$archive" ] || fail "$archive is missing: run make image"
	held=$(python3 -I -c '
import json, sys, tarfile
with tarfile.open(sys.argv[1]) as archive:
    manifest = json.load(archive.extractfile("manifest.json"))
    if len(manifest) != 1:
        sys.exit(1)
    config = json.load(archive.extractfile(manifest[0]["Config"]))
print(config["os"] + "/" + config["architecture"])
' "$archive" 2>/dev/null) || fail "$archive is not a readable archive of exactly one image"
	[ "$held" = "$platform" ] || fail "$archive holds $held, not $platform"
done

mkdir -p "$cache"
locking=yes
if ! command -v flock >/dev/null 2>&1; then
	[ "$(uname -s)" != Linux ] || fail "flock is required on Linux, so that two scans never use $cache at once"
	locking=""
fi

found=""
for platform in "$@"; do
	archive=$(archive_of "$platform")
	echo "scanning $archive ($platform)"
	(
		[ -z "$locking" ] || flock -w "$wait" -E $locked_out 9 || exit $locked_out
		scan_once_more "$archive"
	) 9>"$cache/scan.lock" && status=0 || status=$?
	case $status in
	0) ;;
	"$findings") found="$found $platform" ;;
	"$locked_out") fail "another scan held $cache/scan.lock for more than ${wait}s; nothing was removed" ;;
	*) fail "Trivy failed twice on $archive (exit $status)" ;;
	esac
done

base_list=.trivyignore-base.yaml product_list=.trivyignore.yaml
[ -f "$base_list" ] || base_list=/dev/null
[ -f "$product_list" ] || product_list=/dev/null
unlicensed=""
for platform in "$@"; do
	archive=$(archive_of "$platform")
	echo "licences of $archive ($platform)"
	report=$(licences image --input "$archive" --pkg-types os --ignorefile "$base_list") || fail "Trivy failed on the licences of $archive"
	printf '%s' "$report" | judge os "$archive" || unlicensed="$unlicensed $archive"
done
if [ -f go.mod ]; then
	echo "licences of go.mod"
	report=$(licences fs go.mod --pkg-types library --ignorefile "$product_list") || fail "Trivy failed on the licences of go.mod"
	modules=$(go mod edit -json go.mod) || fail "go mod edit cannot read go.mod"
	printf '%s' "$report" | judge go go.mod "$modules" || unlicensed="$unlicensed go.mod"
fi
[ -z "$found" ] || echo "image scan: critical vulnerabilities with a fix in$found (listed above)" >&2
[ -z "$unlicensed" ] || echo "image scan: licences failed in$unlicensed (listed above)" >&2
[ -z "$found$unlicensed" ] || exit 1
