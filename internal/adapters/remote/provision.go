package remote

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
)

// Artifact names a local release executable and an independently trusted
// SHA-256. The zero value omits that executable from provisioning.
type Artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type Bundle struct {
	Platform string   `json:"platform"`
	DK       Artifact `json:"dk"`
	Mise     Artifact `json:"mise"`
}

func (c Client) validateBundle(host string, bundle Bundle) error {
	switch bundle.Platform {
	case "darwin-arm64", "darwin-amd64", "linux-arm64", "linux-amd64":
	default:
		return failure("invalid_request")
	}
	if bundle.DK == (Artifact{}) && bundle.Mise == (Artifact{}) {
		return failure("invalid_request")
	}
	_, err := c.args(host)
	return err
}

// CheckBundle hashes only the local artifacts. It never connects over SSH.
func (c Client) CheckBundle(ctx context.Context, host string, bundle Bundle) error {
	if err := c.validateBundle(host, bundle); err != nil {
		return err
	}
	return stage(ctx, io.Discard, bundle)
}

// Provision is a separate, explicitly requested operation. It never enrolls
// host keys, grants credentials, overwrites existing binaries or runs setup.
func (c Client) Provision(ctx context.Context, host string, bundle Bundle) error {
	if err := c.validateBundle(host, bundle); err != nil {
		return err
	}
	ctx, cancel := c.withTimeout(ctx, 15*time.Minute)
	defer cancel()
	// Single anonymous spool isolates exactly the checked bytes. No project
	// directory, credentials, source archives or original paths cross SSH.
	f, err := os.CreateTemp("", "dk-provision-*")
	if err != nil {
		return failure("provision_failed")
	}
	defer f.Close()
	if err := os.Remove(f.Name()); err != nil {
		return failure("provision_failed")
	}
	if err := stage(ctx, f, bundle); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return failure("provision_failed")
	}

	out, code, err := c.execute(ctx, host, f, install, bundle.Platform,
		strings.ToLower(bundle.DK.SHA256), strings.ToLower(bundle.Mise.SHA256), host)
	if err != nil {
		return err
	}
	switch code {
	case 0:
		if string(bytes.TrimSpace(out)) != "dk-provision-v1" {
			return failure("protocol")
		}
		return nil
	case 40:
		return failure("platform_mismatch")
	case 41:
		return failure("conflict")
	case 42:
		return failure("checksum_failed")
	case 43:
		return failure("prerequisite_missing")
	case 45:
		return failure("invalid_artifact")
	case 46:
		return failure("wrong_machine")
	default:
		return failure("provision_failed")
	}
}

func stage(ctx context.Context, dst io.Writer, bundle Bundle) error {
	w := tar.NewWriter(dst)
	for _, item := range []struct {
		name string
		file Artifact
	}{{"dk", bundle.DK}, {"mise", bundle.Mise}} {
		if item.file == (Artifact{}) {
			continue
		}
		if err := addArtifact(ctx, w, item.name, item.file); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return failure("provision_failed")
	}
	return nil
}

func addArtifact(ctx context.Context, w *tar.Writer, name string, artifact Artifact) error {
	want, err := hex.DecodeString(artifact.SHA256)
	if err != nil || len(want) != sha256.Size {
		return failure("invalid_artifact")
	}
	// Reject symlinks and avoid blocking on a FIFO before checking the type.
	f, err := os.OpenFile(artifact.Path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return failure("invalid_artifact")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 512<<20 {
		return failure("invalid_artifact")
	}
	if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0700, Size: info.Size()}); err != nil {
		return failure("provision_failed")
	}
	h := sha256.New()
	written, err := io.Copy(io.MultiWriter(w, h), contextReader{ctx, f})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || written != info.Size() || !bytes.Equal(h.Sum(nil), want) {
		return failure("checksum_failed")
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Only stdin from stage() and positional arguments are variable. Validate
// both payloads before linking either one. A same-filesystem hard link is an
// atomic no-replace operation; a retry accepts only identical installations.
const install = `set -eu
umask 077
PATH="/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin${PATH:+:$PATH}"
export PATH
case "$(uname -s)" in Darwin) os=darwin ;; Linux) os=linux ;; *) exit 40 ;; esac
case "$(uname -m)" in arm64|aarch64) arch=arm64 ;; x86_64|amd64) arch=amd64 ;; *) exit 40 ;; esac
[ "$os-$arch" = "$1" ] || exit 40
case "$HOME" in /*) ;; *) exit 43 ;; esac
dir="$HOME/.local/bin"
[ ! -L "$HOME/.local" ] && [ ! -L "$dir" ] || exit 41
bound=0
check_binding() {
    config=${XDG_CONFIG_HOME:-"$HOME/.config"}
    case "$config" in /*) ;; *) exit 46 ;; esac
    binding="$config/dk/environment.json"
    if [ -e "$binding" ] || [ -L "$binding" ]; then
        dkbin="$dir/dk"
        if [ ! -e "$dkbin" ] && [ ! -L "$dkbin" ]; then
            dkbin=$(command -v dk) || exit 46
        fi
        case "$dkbin" in /*) ;; *) exit 46 ;; esac
        [ -f "$dkbin" ] && [ -x "$dkbin" ] || exit 46
        "$dkbin" env show --expect-machine "$1" </dev/null >/dev/null 2>&1 || exit 46
        bound=1
    elif [ "$bound" = 1 ]; then
        exit 46
    fi
}
# Check the existing installation before creating directories or reading
# the archive. The incoming dk binary must never attest its own destination.
check_binding "$4"
if command -v sha256sum >/dev/null; then
    digest() { sha256sum <"$1"; }
elif command -v shasum >/dev/null; then
    digest() { shasum -a 256 <"$1"; }
else
    exit 43
fi
check() {
    line=$(digest "$1") || return 1
    [ "${line%% *}" = "$2" ]
}
command -v tar >/dev/null && command -v mktemp >/dev/null || exit 43
mkdir -p "$dir"
stage=$(mktemp -d "$dir/.dk-provision.XXXXXXXX")
trap 'rm -f "$stage/dk" "$stage/mise"; rmdir "$stage"' EXIT
trap 'exit 44' HUP INT TERM
tar -xf - -C "$stage"
verify() {
    [ -n "$2" ] || return 0
    check "$stage/$1" "$2" || exit 42
    if [ -e "$dir/$1" ] || [ -L "$dir/$1" ]; then
        [ ! -L "$dir/$1" ] && [ -f "$dir/$1" ] && [ -x "$dir/$1" ] && check "$dir/$1" "$2" || exit 41
    elif command -v "$1" >/dev/null; then
        exit 41
    fi
}
verify dk "$2"
verify mise "$3"
(
    cd "$stage"
    HOME="$stage"
    export HOME
    if [ -n "$2" ]; then
        ./dk version >/dev/null || exit 45
    fi
    if [ -n "$3" ]; then
        MISE_NO_CONFIG=1 MISE_OFFLINE=1 ./mise bootstrap remote exec --help >/dev/null || exit 45
    fi
)
publish() {
    [ -n "$2" ] || return 0
    if [ ! -e "$dir/$1" ]; then
        ln "$stage/$1" "$dir/" || exit 41
    fi
    verify "$1" "$2"
}
# A transfer may be long enough for a binding to change.
check_binding "$4"
publish mise "$3"
publish dk "$2"
printf '%s\n' dk-provision-v1`
