#!/bin/sh
# Run only the bundled examples. The host, test HOME and Git repository are local.
set -eu
umask 077
here=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
cd "$here"
dk=${1:?pass the absolute path to a freshly built dk}
case "$dk" in /*) test -x "$dk" ;; *) echo "Expected an absolute path" >&2; exit 2 ;; esac
scratch=$(mktemp -d)
scratch=$(cd "$scratch" && pwd -P)
trap 'rm -rf -- "$scratch"' EXIT
trap 'exit 1' HUP INT TERM
export HOME="$scratch/home" TMPDIR="$scratch/tmp" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_ALLOW_PROTOCOL=file GIT_TERMINAL_PROMPT=0
unset XDG_CACHE_HOME XDG_CONFIG_HOME XDG_DATA_HOME XDG_STATE_HOME GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
unset GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES SSH_AUTH_SOCK GH_TOKEN GITHUB_TOKEN
mkdir "$HOME" "$TMPDIR"
"$dk" connect < examples/connect.jsonl > "$scratch/session.jsonl"
grep -q '"unbound"' "$scratch/session.jsonl"
grep -q '"unavailable"' "$scratch/session.jsonl"
grep -q '"services":\[\]' "$scratch/session.jsonl"
test "$(wc -l < "$scratch/session.jsonl")" -eq "$(wc -l < examples/connect.jsonl)"
check_market() {
    demo=$1
    name=$2
    shift 2
    "$dk" marketplace validate "$demo" --local
    "$dk" marketplace build --local --name "$name" "$@" > "$scratch/marketplace.json"
    cmp "$scratch/marketplace.json" "$demo/marketplace.json"
}
check_market examples/marketplace "Local examples" examples/marketplace/*/plugin.json
check_market examples/dependencies "Dependency examples" examples/dependencies/*/plugin.json
market="$scratch/market"
cp -R examples/marketplace "$market"
"$dk" marketplace add demo "$market" --yes
"$dk" plugin install demo/hello
"$dk" plugin install demo/hello --yes
test "$("$dk" hello World)" = 'Hello, World!'
# Refresh the catalog, update one program, then restore its previous version.
program="$market/hello/dk-hello"
original=examples/marketplace/hello
sed 's/1[.]0[.]0/1.0.1/g' "$original/dk-hello" > "$program"
if command -v sha256sum >/dev/null; then
  digest="$(sha256sum "$program" | cut -d' ' -f1)"
else
  digest="$(shasum -a 256 "$program" | cut -d' ' -f1)"
fi
sed -e 's/"version": "1[.]0[.]0"/"version": "1.0.1"/' \
    -e "s/[0-9a-f]\\{64\\}/$digest/g" \
    "$original/plugin.json" > "$market/hello/plugin.json"
"$dk" plugin validate "$market/hello/plugin.json" --local
"$dk" marketplace build --local --name 'Local examples' \
    "$market"/*/plugin.json > "$market/marketplace.json"
"$dk" marketplace validate "$market" --local
"$dk" marketplace update demo --yes
"$dk" plugin outdated
test "$("$dk" hello --version)" = 'hello 1.0.0'
"$dk" plugin update demo/hello
"$dk" plugin update demo/hello --yes
test "$("$dk" hello --version)" = 'hello 1.0.1'
"$dk" plugin rollback hello --yes
test "$("$dk" hello --version)" = 'hello 1.0.0'
"$dk" marketplace remove demo --yes
test "$("$dk" hello --version)" = 'hello 1.0.0'
"$dk" plugin remove hello --yes

# Optional dependencies apply only when the caller selects them.
"$dk" marketplace add deps examples/dependencies --yes
"$dk" plugin install deps/message --yes
test "$("$dk" message Ada)" = 'Hello, Ada!'
"$dk" plugin install deps/message --optional mark --yes
test "$("$dk" message Ada)" = '[Hello, Ada!]'
"$dk" plugin install deps/message --no-optional --yes
test "$("$dk" message Ada)" = 'Hello, Ada!'
"$dk" plugin remove message --yes

repo="$scratch/env"
cp -R examples/dk-env "$repo"
git -C "$repo" init -q
git -C "$repo" add .
git -C "$repo" -c user.email=test@example.invalid -c user.name=Example commit -qm "Example environment"
"$dk" env bind --dir "$repo" --machine workstation
"$dk" env show --expect-machine workstation --json
"$dk" env choices --json > "$scratch/choices"
grep -q '"tool:node"' "$scratch/choices"
grep -q '"app:browser"' "$scratch/choices"
"$dk" env bind --dir "$repo" --machine workstation --environment minimal --replace
"$dk" env choices --json > "$scratch/minimal"
if grep -q '"tool:node"' "$scratch/minimal"; then
    echo 'Unexpected root tools in the minimal environment' >&2
    exit 1
fi
echo 'Verified the local catalogs, plugin lifecycle, RPC and environment example.'
