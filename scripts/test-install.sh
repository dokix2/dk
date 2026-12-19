#!/bin/sh
# Exercise the shipped installer without Git, Go, gh, a network or a real HOME.
set -eu
umask 077
assets=$(cd "$1" && pwd -P)
version=$2
repo=$3
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
home="$tmp/test home"
scratch="$tmp/private tmp"
bin=$tmp/bin
mkdir "$home" "$scratch" "$bin"
for cmd in cp chmod rm mktemp sed; do
    ln -s "$(command -v "$cmd")" "$bin/$cmd"
done
if command -v sha256sum >/dev/null 2>&1; then
    hash=sha256sum
else
    hash=shasum
fi
ln -s "$(command -v "$hash")" "$bin/$hash"
(
    cd "$assets"
    if [ "$hash" = sha256sum ]; then
        sha256sum -c SHA256SUMS
    else
        shasum -a 256 -c SHA256SUMS
    fi
)
cat > "$bin/uname" <<'EOF'
#!/bin/sh
case "$1" in
    -s) echo "$SYSTEM" ;;
    -m) echo "$MACHINE" ;;
    *) exit 1 ;;
esac
EOF
cat > "$bin/curl" <<'EOF'
#!/bin/sh
set -eu
test "$1" = -q
case " $* " in *" --proto =https --proto-redir =https "*) ;; *) exit 2 ;; esac
while test "$1" != --output; do shift; done
printf '%s\n' "$3" > "$HOME/request"
case "$MODE" in
    offline) exit 22 ;;
    corrupt) printf '%s\n' '#!/bin/sh' 'echo executed > "$HOME/untrusted"' > "$2" ;;
    normal) cp "$ASSETS/${3##*/}" "$2" ;;
    *) exit 2 ;;
esac
EOF
chmod +x "$bin/curl" "$bin/uname"

run() {
    env -i PATH="$bin" HOME="$home" TMPDIR="$scratch" ASSETS="$assets" \
        MODE="$1" SYSTEM="$2" MACHINE="$3" /bin/sh < "$assets/install.sh" > "$tmp/log" 2>&1
}
reject() {
    if run "$@"; then cat "$tmp/log"; exit 1; fi
    test ! -e "$home/untrusted"
    test -z "$(ls -A "$scratch")"
}
expect_url() {
    test "$(cat "$home/request")" = "https://github.com/$repo/releases/download/v$version/dk-$1"
}
host=$(uname -s)
machine=$(uname -m)
dest=$home/.local/bin/dk
reject normal Unsupported sparc
test ! -e "$home/request"
reject offline "$host" "$machine"
for spec in Darwin:arm64:darwin-arm64 Darwin:x86_64:darwin-amd64 Linux:aarch64:linux-arm64 Linux:x86_64:linux-amd64; do
    pair=${spec%:*}
    target=${spec##*:}
    reject corrupt "${pair%:*}" "${pair#*:}"
    grep -q 'SHA-256 mismatch' "$tmp/log"
    expect_url "$target"
    pin=$(awk -v file="dk-$target" '$2 == file {print $1}' "$assets/SHA256SUMS")
    test "${#pin}" = 64
    grep -F "target=$target;" "$assets/install.sh" | grep -Fq "expected='$pin'"
done
test ! -e "$dest"
run normal "$host" "$machine" || { cat "$tmp/log"; exit 1; }
name=$(cat "$home/request")
cmp "$dest" "$assets/${name##*/}"
test "$(HOME="$home" "$dest" version)" = "$version"
run normal "$host" "$machine"
grep -q 'already installed' "$tmp/log"
test ! -e "$home/.profile"
test ! -e "$home/.zshrc"
# A compatible dk with different bytes also requires separate review.
printf '\n' >> "$dest"
cp "$dest" "$tmp/old"
reject normal "$host" "$machine"
grep -q 'different dk' "$tmp/log"
cmp "$dest" "$tmp/old"
rm "$dest"
ln -s "$home/absent" "$dest"
reject normal "$host" "$machine"
test -L "$dest"
test ! -e "$home/absent"
rm "$dest"
printf 'keep me\n' > "$dest"
reject normal "$host" "$machine"
test "$(cat "$dest")" = 'keep me'
printf '%s\n' 'Verified installer selection, integrity, installation, repeat and refusal.'
