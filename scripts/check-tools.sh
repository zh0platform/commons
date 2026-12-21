#!/bin/sh
# Verifies Go and fetches the pinned linters into bin/ when missing or of another
# version, each checked against its SHA-256 for this platform. Every make target uses bin/<tool>.
set -eu

GO_VERSION=$1
GOLANGCI_LINT_VERSION=2.16.0
BIN=bin

test "$(go env GOVERSION)" = "go$GO_VERSION" || { echo "Go $GO_VERSION is required, found $(go env GOVERSION)"; exit 1; }
platform="$(go env GOHOSTOS)-$(go env GOHOSTARCH)"

sha256() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }

# fetch <url> <sha256> <target>: downloads to a temporary file and moves it into place only when the hash matches.
fetch() {
	mkdir -p "$BIN"
	work="$BIN/.fetch.$$"
	trap 'rm -rf "$work"' EXIT
	curl --fail --silent --show-error --location --max-time 300 -o "$work" "$1"
	actual=$(sha256 "$work")
	if [ "$actual" != "$2" ]; then echo "$1: SHA-256 $actual, expected $2; not installed"; exit 1; fi
	mv "$work" "$3"
}

if [ "$("$BIN/golangci-lint" version --short 2>/dev/null || true)" != "$GOLANGCI_LINT_VERSION" ]; then
	case $platform in
	darwin-amd64) sum=7710ab59de86192b35ec8426689c2f872a76ee4bd9bb32d1b5250a46bcdbe073 ;;
	darwin-arm64) sum=8f3104e0d219eab74e020263cc3b7a19f5b8868bbf4778ccce2eaaa86bfe5bcf ;;
	linux-amd64) sum=9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758 ;;
	linux-arm64) sum=528fd13315d32c624407cbd1f8e0193cbb469c3911ff5c998fbc5a40091e1066 ;;
	*) echo "golangci-lint: no pinned build for $platform"; exit 1 ;;
	esac
	name=golangci-lint-$GOLANGCI_LINT_VERSION-$platform
	fetch "https://github.com/golangci/golangci-lint/releases/download/v$GOLANGCI_LINT_VERSION/$name.tar.gz" "$sum" "$BIN/golangci-lint.tar.gz"
	tar -xzOf "$BIN/golangci-lint.tar.gz" "$name/golangci-lint" > "$BIN/golangci-lint"
	rm "$BIN/golangci-lint.tar.gz"
	chmod 755 "$BIN/golangci-lint"
fi
