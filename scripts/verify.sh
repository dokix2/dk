#!/bin/sh
# Use a temporary HOME and only cached modules. No provider installs or live SSH.
set -eu
umask 077
root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
cd "$root"
export GOWORK=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly GOPROXY=off GOSUMDB=off
GOCACHE=$(go env GOCACHE)
GOMODCACHE=$(go env GOMODCACHE)
export GOCACHE GOMODCACHE
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf -- "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
export HOME="$tmp/home" TMPDIR="$tmp/tmp"
mkdir "$HOME" "$TMPDIR"
unset XDG_CONFIG_HOME XDG_CACHE_HOME XDG_DATA_HOME XDG_STATE_HOME
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_ALTERNATE_OBJECT_DIRECTORIES GIT_OBJECT_DIRECTORY
unset GH_TOKEN GITHUB_TOKEN SSH_AUTH_SOCK DK_TEST_NATIVE DK_TEST_MISE DK_TEST_DK DK_TEST_PREVIOUS
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=file
go mod verify
gofmt -l cmd internal protocol testdata > "$tmp/format"
if test -s "$tmp/format"; then
    cat "$tmp/format" >&2
    exit 1
fi
go vet ./...
go build -trimpath -buildvcs=false -o "$tmp/dk" ./cmd/dk
go build -trimpath -buildvcs=false -ldflags="-X main.version=fixture" -o "$tmp/previous" ./cmd/dk
export DK_TEST_DK="$tmp/dk" DK_TEST_PREVIOUS="$tmp/previous"
if test -n "${MISE_BIN:-}"; then
    case "$MISE_BIN" in /*) test -x "$MISE_BIN" && test ! -L "$MISE_BIN" || exit 2 ;; *) exit 2 ;; esac
    export DK_TEST_MISE="$MISE_BIN"
fi
go test -race -count=1 ./...
./scripts/check-examples.sh "$tmp/dk"
