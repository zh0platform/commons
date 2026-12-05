#!/bin/sh
# Installs one release binary after checking the SHA-256 the caller recorded and, when asked, its Sigstore signature.
#
#   install-release.sh NAME DEST URL SHA256 [MEMBER [BUNDLE_URL IDENTITY ISSUER COSIGN]]
#
# NAME     the file name to install under, in the directory DEST
# URL      the release asset; SHA256 its expected digest
# MEMBER   the binary's path inside a .tar.gz asset; empty when the asset is the binary itself
# BUNDLE_URL, IDENTITY, ISSUER, COSIGN
#          verify the asset with `COSIGN verify-blob` against that Sigstore bundle, certificate identity and OIDC
#          issuer; COSIGN is an absolute path, so no other cosign on PATH is used
#
# RELEASE_CACHE, when set, names a download cache shared by every checkout and job on the host: assets are kept under
# their SHA-256. A cached asset whose digest matches is used without a download or a signature check (it passed both
# when it arrived); anything else is downloaded into a temporary file there and renamed over the asset's name only
# after every check passed, so nothing unverified is ever found under that name. Without it, nothing is cached.
#
# Needs curl, tar, and sha256sum or shasum. Every failed download (network error or any HTTP error: GitHub's CDN has
# answered 618 for an expired signed URL) is retried three times; a wrong digest, a failed signature or a missing member
# is not. On any failure DEST/NAME is unchanged.
set -eu

# Bounds per download: one attempt 120 s, all retries together 240 s. derived: about five times the slowest download
# measured, Trivy's database on the Mac, 25 s (cold on the Ampere, 2026-11-24, cosign (146 MB), Trivy and its bundle
# with both image scans took 14 s; in a product's CI the longest install took 2.5 s, 2026-12-05), and two attempts.
max_time=120
retry_max_time=240

if [ $# -ne 4 ] && [ $# -ne 5 ] && [ $# -ne 9 ]; then
	echo "usage: install-release.sh NAME DEST URL SHA256 [MEMBER [BUNDLE_URL IDENTITY ISSUER COSIGN]]" >&2
	exit 2
fi
name=$1 dest=$2 url=$3 want=$4 member=${5:-} cosign=""
cache=${RELEASE_CACHE:-}

fail() {
	echo "$name: $*" >&2
	exit 1
}

for program in curl tar; do
	command -v "$program" >/dev/null 2>&1 || fail "$program is required"
done
if command -v sha256sum >/dev/null 2>&1; then
	digest() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
	digest() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
	fail "sha256sum or shasum is required"
fi
[ ! -d "$dest/$name" ] || fail "$dest/$name is a directory"
if [ $# -eq 9 ]; then
	cosign=$9
	case $cosign in /*) ;; *) fail "the cosign path must be absolute, not $cosign" ;; esac
	[ -f "$cosign" ] && [ -x "$cosign" ] || fail "cosign not found at $cosign: run make install-cosign"
fi

mkdir -p "$dest"
work=$(mktemp -d "$dest/.$name.install.XXXXXX")
download=""
trap 'rm -rf "$work" ${download:+"$download"}' EXIT
binary=$work/binary bundle=$work/bundle

fetch() {
	curl --fail --silent --show-error --location --connect-timeout 20 --max-time "$max_time" \
		--retry 3 --retry-all-errors --retry-max-time "$retry_max_time" -o "$2" "$1" || fail "download failed: $1"
}

# Downloads the asset to $1 and checks its digest.
fetch_verified() {
	fetch "$url" "$1"
	got=$(digest "$1")
	[ "$got" = "$want" ] || fail "SHA-256 mismatch for ${url##*/}: recorded $want, computed $got"
}

# Checks the asset at $1 against its Sigstore bundle, when the caller asked for it.
verified="" source=downloaded
verify_signature() {
	[ -n "$cosign" ] || return 0
	fetch "$bundle_url" "$bundle"
	if ! output=$("$cosign" verify-blob "$1" --bundle "$bundle" \
		--certificate-identity "$identity" --certificate-oidc-issuer "$issuer" 2>&1); then
		printf '%s\n' "$output" >&2
		fail "signature verification failed for ${url##*/}"
	fi
	verified=", signed by $identity"
}
if [ $# -eq 9 ]; then bundle_url=$6 identity=$7 issuer=$8; fi

if [ -n "$cache" ]; then
	mkdir -p "$cache"
	asset=$cache/$want
	if [ -f "$asset" ] && [ "$(digest "$asset")" = "$want" ]; then
		source="from the cache"
	else
		download=$(mktemp "$cache/.download.XXXXXX")
		fetch_verified "$download"
		verify_signature "$download"
		mv -f "$download" "$asset"
		download=""
	fi
else
	asset=$work/asset
	fetch_verified "$asset"
	verify_signature "$asset"
fi

if [ -n "$member" ]; then
	tar -xzOf "$asset" "$member" >"$binary" 2>/dev/null || fail "$member is not in ${url##*/}"
else
	cp "$asset" "$binary"
fi
chmod 755 "$binary"
mv -f "$binary" "$dest/$name"
echo "$name: installed ${url##*/} into $dest ($source, SHA-256 matched$verified)"
