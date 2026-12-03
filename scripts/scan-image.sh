#!/bin/sh
# Scans the image archives make image wrote, bin/image-<arch>.tar, one per shipped platform, for critical
# vulnerabilities with a fix.
#
#   scan-image.sh PLATFORM...     the shipped platforms, for example linux/amd64 linux/arm64
#
# First every archive must hold exactly one image of its platform (read from its own configuration, never loaded into
# Docker); then each is scanned, the second also after a finding in the first. TRIVY names the pinned binary and
# TRIVY_CACHE the database folder every scan on this host shares. Each scan, with its retry, holds a lock on
# TRIVY_CACHE/scan.lock (flock; required on Linux) on a descriptor Trivy inherits, so a Trivy that outlives a killed
# job keeps it until it exits; a Trivy error other than a finding removes the database (TRIVY_CACHE/db, never the lock)
# and scans once more. Exit 1 on a finding or on any failure.
set -eu

trivy=${TRIVY:?TRIVY must name the pinned trivy binary}
cache=${TRIVY_CACHE:?TRIVY_CACHE must name the database folder}
case $trivy:$cache in /*:/*) ;; *) echo "image scan: TRIVY and TRIVY_CACHE must be absolute paths" >&2; exit 1 ;; esac
cd "$(dirname "$0")/.."
# One scan's bound. Cold on the Ampere (2026-11-24): both scans with the database download took 14 s, the download
# itself 7 s; on the Mac the download took 25 s. Two minutes leave five times the slowest.
timeout=2m
# How long a scan waits for another to finish with the database: one holder keeps it for a scan, the database's
# removal and one more scan, at most 2 x 2 min and about 30 s at the cold figures above; 300 s covers one other image
# job at its worst, or several at the cold figures. A longer wait fails the run, naming the lock (the runner's
# configured capacity is not readable from a job; three jobs ran at once on 2026-11-24).
wait=300
findings=3 locked_out=4

fail() {
	echo "image scan: $*" >&2
	exit 1
}

scan() {
	"$trivy" image --input "$1" --scanners vuln --severity CRITICAL --ignore-unfixed --exit-code $findings \
		--ignorefile .trivyignore.yaml --config "" --disable-telemetry --skip-version-check --no-progress \
		--cache-dir "$cache" --cache-backend memory --timeout "$timeout"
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
[ -z "$found" ] || fail "critical vulnerabilities with a fix in$found (listed above)"
