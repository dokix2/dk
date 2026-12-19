#!/bin/sh
# Read-only observations for a host without dk or mise. This is the complete
# script sent over stdin. The two positional arguments are fixed by the caller.
set -uf
case "${1:-}:${2:-}" in bootstrap:offline|bootstrap:github|node:offline) ;; *) exit 64 ;; esac
case "${HOME:-}" in /*) ;; *) exit 65 ;; esac
original_path=${PATH:-}
PATH=/usr/bin:/bin
export PATH LC_ALL=C
unset CDPATH ENV BASH_ENV GH_DEBUG GH_FORCE_TTY
cd / || exit 65
# The production search root is always /. Tests substitute a fixture tree.
root=
os=$(uname -s)
arch=$(uname -m)
printf 'dk-inspect-1\t%s\t%s\t%s\n' "$1" "$os" "$arch"

# Do not execute whatever a repository has put first on PATH. A custom path
# shadows known locations, so report it without printing or invoking it.
effective() (
    IFS=:
    for dir in $original_path; do
        case "$dir" in /*) ;; *) continue ;; esac
        candidate=${dir%/}/$1
        if [ -f "$candidate" ] && [ -x "$candidate" ]; then
            printf '%s' "$candidate"
            return
        fi
    done
)

# Read just the first line of a small prefix. Never run a JS launcher, a
# version manager shim, or a package manager to test its runtime dependency.
launcher() {
    head -c 160 "$1" 2>/dev/null | awk '
      NR == 1 {
        if ($0 !~ /^#!/) print "binary"
        else if ($0 ~ /^#![[:blank:]]*([^[:blank:]]*\/)?env[[:blank:]]+(-S[[:blank:]]+)?node([[:blank:]]|$)/) print "node"
        else if ($0 ~ /^#![[:blank:]]*[^[:blank:]]+\/node([[:blank:]]|$)/) print "node-absolute"
        else if ($0 ~ /^#![[:blank:]]*([^[:blank:]]*\/)?env[[:blank:]]+bun([[:blank:]]|$)/) print "bun"
        else print "script"
        exit
      }'
}

# Retain the caller's process group. On hosts without timeout the controller
# still has a separate deadline for the entire probe.
bounded() {
    if command -v timeout >/dev/null 2>&1; then
        timeout --foreground -k 1 5 "$@"
    else
        "$@"
    fi
}

version() {
    # Don't trigger Apple's install dialog on a clean Mac.
    if [ "$os" = Darwin ] && [ "$1" = /usr/bin/git ] &&
        [ ! -x /Library/Developer/CommandLineTools/usr/bin/git ] &&
        [ ! -d /Applications/Xcode.app ]; then return; fi
    flag=--version
    [ "$2" != dk ] || flag=version
    { bounded env -i PATH=/usr/bin:/bin HOME=/var/empty LC_ALL=C \
        HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_ANALYTICS=1 HOMEBREW_NO_ENV_HINTS=1 \
        GH_NO_UPDATE_NOTIFIER=1 GIT_CONFIG_NOSYSTEM=1 MISE_NO_CONFIG=1 MISE_OFFLINE=1 \
        MISE_SELF_UPDATE_AVAILABLE=false MISE_AUTO_INSTALL=false MISE_NO_HOOKS=1 \
        "$1" "$flag" </dev/null 2>/dev/null
      printf '\nexit=%s\n' "$?"
    } | awk '
        NR == 1 && match($0, /[0-9]+\.[0-9]+(\.[0-9]+)?(\.[0-9]+)?/) {v=substr($0,RSTART,RLENGTH)}
        END {if ($0=="exit=0") print v}'
}

# All printed paths are fixed locations with the user's home replaced by ~.
# The resolved path is used only to infer the source of a symlink.
check_bin() {
    exe=$1/$tool
    [ -f "$exe" ] && [ -x "$exe" ] || return 0
    chosen=0
    if [ "$exe" = "$active" ]; then chosen=1; status=selected; fi
    actual=$(realpath "$exe" 2>/dev/null || printf '%s' "$exe")
    source=$2
    # A mise shim often resolves to Homebrew's mise binary. Its target
    # identifies the dispatcher, not a second installation of the tool.
    if [ "$source" = shim ]; then
        actual=$exe
    fi
    case "$actual" in
      */shims/*) source=shim ;;
      "$HOME"/.nvm/versions/node/*) source=nvm ;;
      "$HOME"/.local/share/mise/installs/*) source=mise ;;
      "$HOME"/.bun/*) source=bun ;;
      "$HOME"/.codex/packages/standalone/*|"$HOME"/.local/share/claude/versions/*) source=standalone ;;
      */lib/node_modules/*) source=npm ;;
      "$root"/opt/homebrew/Cellar/*|"$root"/usr/local/Cellar/*|"$root"/opt/homebrew/Caskroom/*) source=homebrew ;;
    esac
    launch=-
    ver=-
    if [ "$topic" = node ]; then launch=$(launcher "$exe"); fi
    case "$tool" in
      git|gh|brew|dk|mise|node|bun)
        if [ "$source" != shim ] && { [ "$topic" != node ] || [ "$launch" = binary ]; }; then
            ver=$(version "$exe" "$tool")
        fi ;;
    esac
    if [ "$tool" = gh ] && [ "$source" != shim ] && { [ "$chosen" = 1 ] || { [ -z "$active" ] && [ -z "$github" ]; }; }; then github=$exe; fi
    if [ "$tool" = git ] && [ -n "$ver" ] && [ "$ver" != - ] && { [ "$chosen" = 1 ] || { [ -z "$active" ] && [ -z "$gitbin" ]; }; }; then gitbin=$exe; fi
    case "$exe" in
      # Keep the home directory private in the display label.
      "$HOME"/*) label='~'"${exe#"$HOME"}" ;;
      *) label=${exe#"$root"} ;;
    esac
    printf 'B\t%s\t%s\t%s\t%s\t%s\t%s\n' "$tool" "$chosen" "$label" "$source" "${ver:--}" "${launch:--}"
}

# Named top-level user settings are reported as presence only. Do not read
# a repository's local identity or include names, emails or helpers in output.
configured() {
    if [ -z "$gitbin" ]; then printf 'unknown'; return; fi
    if bounded "$gitbin" -C "$HOME" config --includes --get "$1" </dev/null >/dev/null 2>&1; then
        printf 'set'
    elif [ "$?" -eq 1 ]; then printf 'unset'
    else printf 'unknown'; fi
}

# Only called on explicit request. The caller sees HTTP status or a fixed
# failure label, never headers, credentials, login names or raw diagnostics.
api_status() {
    if [ -z "$github" ]; then printf 'unavailable'; return; fi
    { GH_NO_UPDATE_NOTIFIER=1 GH_NO_EXTENSION_UPDATE_NOTIFIER=1 GH_PROMPT_DISABLED=1 GH_PAGER=cat \
      bounded "$github" api --hostname github.com --method GET --include --silent "$1" </dev/null 2>&1
      case "$?" in 124|137) printf '\ntimeout\n' ;; esac
    } | awk '
        /^HTTP\// && $2 ~ /^[1-5][0-9][0-9]$/ {code=$2}
        /-25308|[Kk]eychain|[Kk]eyring/ {key=1}
        /no such host|could not resolve|lookup / {dns=1}
        /[Tt]imed? ?out|timeout|TLS|refused|proxyconnect|unreachable|error connecting/ {net=1}
        /auth login|GH_TOKEN|[Nn]o [Oo][Aa]uth/ {cred=1}
        END {print (code ? code : key ? "credential_store" : dns ? "dns" : net ? "connection" : cred ? "credential_unavailable" : "unknown")}'
}

topic=$1
github=
gitbin=
case "$topic" in
  bootstrap) tools='git gh brew dk mise' ;;
  node) tools='node npm npx pnpm yarn corepack bun bunx codex gemini claude' ;;
esac
for tool in $tools; do
    active=$(effective "$tool")
    status=absent
    [ -z "$active" ] || status=custom
    check_bin "$HOME/.local/bin" local
    check_bin "$root/opt/homebrew/bin" brew-prefix
    check_bin "$root/usr/local/bin" usr-local
    check_bin "$root/usr/bin" system
    if [ "$topic" = node ]; then
        check_bin "$HOME/.bun/bin" bun
        check_bin "$HOME/.volta/bin" shim
        check_bin "$HOME/.local/share/mise/shims" shim
        check_bin "$HOME/.asdf/shims" shim
        set +f
        for base in "$HOME"/.nvm/versions/node/v* "$HOME"/.local/share/mise/installs/node/* "$HOME"/.local/share/mise/installs/bun/*; do
            verdir=${base##*/}
            case "$verdir" in *[!0-9.v]*|''|.*) continue ;; esac
            # A major or minor alias is the same installation.
            [ ! -L "$base" ] || [ "$active" = "$base/bin/$tool" ] || continue
            case "$base" in */.nvm/*) check_bin "$base/bin" nvm ;; *) check_bin "$base/bin" mise ;; esac
        done
        set -f
    fi
    printf 'T\t%s\t%s\n' "$tool" "$status"
done
if [ "$topic" = bootstrap ]; then
    printf 'G\t%s\t%s\n' "$(configured user.name)" "$(configured user.email)"
    if [ "$2" = github ]; then
        printf 'A\t%s\n' "$(api_status user)"
    fi
fi
printf 'end\n'
