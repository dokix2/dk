#!/bin/sh
# Build release files locally. This script never creates a tag or publishes.
set -eu
umask 022
usage() {
  echo 'usage: scripts/build-release.sh X.Y.Z github:OWNER/REPO NEW_OUTPUT_DIRECTORY' >&2
  exit 2
}
test "$#" = 3 || usage
version=$1
source=$2
destination=$3
export LC_ALL=C GOWORK=off GOTOOLCHAIN=local GOFLAGS=
case "$version$source" in *[!a-zA-Z0-9./:_-]*) usage ;; esac
case "$source" in *..*) usage ;; esac
printf '%s\n' "$version" | grep -Eq '^(0|[1-9][0-9]{0,4})([.](0|[1-9][0-9]{0,4})){2}$' || usage
printf '%s\n' "$source" | grep -Eq '^github:[a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}$' || usage
test -f cmd/dk/main.go || { echo 'Run at the dk repository root.' >&2; exit 2; }
case "$destination" in /*) ;; *) destination="$PWD/$destination" ;; esac
mkdir "$destination"
out=$(cd "$destination" && pwd -P)
template=$PWD/scripts/install.sh.in
for platform in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
  CGO_ENABLED=0 GOOS=${platform%-*} GOARCH=${platform#*-} \
    go build -mod=readonly -trimpath -buildvcs=false \
      -ldflags="-s -w -X main.version=$version -X github.com/dokix2/dk/internal/app.releaseSource=$source -X github.com/dokix2/dk/internal/app.releaseAccess=public" \
      -o "$out/dk-$platform" ./cmd/dk
done
cp LICENSE THIRD_PARTY_NOTICES "$out/"
cd "$out"
if command -v sha256sum >/dev/null 2>&1; then
  checksum() { sha256sum "$@"; }
else
  checksum() { shasum -a 256 "$@"; }
fi
checksum dk-* > SHA256SUMS
# Resolve latest only once, when downloading install.sh. Its asset names
# and digests stay tied to this tag even if another version ships meanwhile.
awk -v version="$version" -v repo="${source#github:}" '
  NR == FNR { pins["@" substr($2, 4) "@"] = $1; next }
  {
    sub(/@VERSION@/, version)
    sub(/@REPOSITORY@/, repo)
    for (key in pins) sub(key, pins[key])
    print
  }
' SHA256SUMS "$template" > install.sh
if grep -Eq '@[[:alnum:]_-]+@' install.sh; then
  echo 'Missing installer release metadata.' >&2
  exit 1
fi
sh -n install.sh
chmod 755 install.sh
checksum install.sh LICENSE THIRD_PARTY_NOTICES >> SHA256SUMS
cat SHA256SUMS
