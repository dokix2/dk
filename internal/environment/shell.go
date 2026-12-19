package environment

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokix2/dk/internal/config"
	"github.com/dokix2/dk/internal/coretools"
	"github.com/dokix2/dk/internal/platform"
	"golang.org/x/sys/unix"
)

// These changes belong to local core setup only. No environment, inventory
// or plugin can name a startup file, supply shell code or edit it remotely.
type shellEdit struct {
	item   Item
	before fileStamp
	add    []byte
}

const pathStart = "# >>> dk global PATH >>>"
const pathEnd = "# <<< dk global PATH <<<"

// Keep this separate from the original PATH block. Existing profiles can be
// upgraded with a single append, without rewriting the user's startup files.
const venvStart = "# >>> dk active venv >>>"
const venvEnd = "# <<< dk active venv <<<"
const zshVenvBlock = venvStart + `
if [[ ${VIRTUAL_ENV-} == /* && $VIRTUAL_ENV != *:* && ":${PATH-}:" == *":${VIRTUAL_ENV%/}/bin:"* ]]; then
  () {
    local -aU dk_dirs
    dk_dirs=("${VIRTUAL_ENV%/}/bin" "$path[@]")
    path=("$dk_dirs[@]")
    export PATH
  }
fi
` + venvEnd + "\n"

func pathBlock(shell string) string {
	code := platform.ShellInit()
	if shell == "zsh" {
		// Deduplicate the two prefixes without replacing the shell's own
		// options or changing the order of the user's remaining directories.
		brew := strings.ReplaceAll(coretools.Native.Brew+"/bin", "'", "'\\''")
		code = fmt.Sprintf(`() {
  local -aU dk_dirs
  dk_dirs=('%s' "$HOME/.local/bin" "$path[@]")
  path=("$dk_dirs[@]")
  export PATH
}
`, brew)
	}
	return pathStart + "\n" + code + pathEnd + "\n"
}

func shellFile(home, name string) ([]byte, fileStamp, error) {
	path := filepath.Join(home, name)
	dir, err := fileParent(home, path, false)
	if err != nil {
		return nil, fileStamp{}, err
	}
	defer dir.Close()
	before, err := stampAt(dir, name)
	if err != nil || before.Hash == "" {
		return nil, before, err
	}
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, before, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 {
		return nil, before, errors.New("unsafe shell file")
	}
	data, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if err != nil || len(data) > 2<<20 || bytes.IndexByte(data, 0) >= 0 {
		return nil, before, errors.New("invalid shell file")
	}
	if now, e := stampAt(dir, name); e != nil || now != before {
		return nil, before, errors.New("shell file changed")
	}
	return data, before, nil
}

// profileAppend recognizes only intact, ordered blocks. User text may appear
// before, between, or after them. A missing suffix is safe to append.
func profileAppend(body, name, shell string) (string, bool) {
	block := pathBlock(shell)
	hasPath := strings.Contains(body, pathStart) || strings.Contains(body, pathEnd)
	hasVenv := shell == "zsh" && (strings.Contains(body, venvStart) || strings.Contains(body, venvEnd))
	if hasPath {
		if strings.Count(body, pathStart) != 1 || strings.Count(body, pathEnd) != 1 || !strings.Contains(body, block) {
			return "", false
		}
		block = ""
	} else if !hasVenv {
		// A standard Homebrew profile is user-managed. Inspect text only.
		brewInit := "eval \"$(" + coretools.Native.Brew + "/bin/brew shellenv)\""
		for _, line := range strings.Split(body, "\n") {
			if strings.TrimSpace(line) == brewInit && (name == ".zprofile" || strings.Contains(body, ".local/bin")) {
				return "", true
			}
		}
	}
	if hasVenv {
		valid := hasPath && strings.Count(body, venvStart) == 1 && strings.Count(body, venvEnd) == 1 &&
			strings.Contains(body, zshVenvBlock) && strings.Index(body, pathEnd) < strings.Index(body, venvStart)
		return "", valid
	}
	if shell == "zsh" {
		block += zshVenvBlock
	}
	if block != "" && body != "" && !strings.HasSuffix(body, "\n") {
		block = "\n" + block
	}
	return block, true
}

func profileEdits(p config.Paths) []shellEdit {
	home := p.Home
	shell := filepath.Base(os.Getenv("SHELL"))
	if shell == "." {
		shell = "zsh"
	}
	fail := func(reason string) []shellEdit {
		return []shellEdit{{item: blocked(Item{ID: "core:shell", Via: shell}, reason)}}
	}
	var names []string
	switch shell {
	case "zsh":
		if zd := os.Getenv("ZDOTDIR"); zd != "" && filepath.Clean(zd) != filepath.Clean(home) {
			return fail("custom_zdotdir")
		}
		// zshenv covers non-login and SSH commands. On macOS path_helper can
		// move /usr/bin back to the front before the login profile is read.
		names = []string{".zshenv", ".zprofile"}
	case "bash":
		login := ".bash_profile"
		for _, name := range []string{".bash_profile", ".bash_login", ".profile"} {
			if _, err := os.Lstat(filepath.Join(home, name)); !os.IsNotExist(err) {
				login = name
				break
			}
		}
		names = []string{".bashrc", login}
	default:
		return fail("unsupported_shell")
	}
	var edits []shellEdit
	for _, name := range names {
		path := filepath.Join(home, name)
		it := Item{ID: "core:shell" + name, Via: shell, State: "pending", Action: "configure", Path: path, Desired: coretools.Native.Brew + "/bin", Requires: []string{"core:brew", "core:git"}}
		data, stamp, err := shellFile(home, name)
		if err != nil {
			return fail("unsafe_shell_file")
		}
		add, ok := profileAppend(string(data), name, shell)
		if !ok {
			return fail("shell_block_modified")
		}
		if add != "" {
			edits = append(edits, shellEdit{it, stamp, []byte(add)})
		}
	}
	return edits
}

func (e shellEdit) digest() string {
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte(e.before.fingerprint()), e.add...)))
}

// A single append preserves the user's existing bytes, mode, inode and
// extended attributes. Never follow a link, truncate or replace another file.
func (e shellEdit) apply(ctx context.Context, home string) Item {
	it := e.item
	name := filepath.Base(it.Path)
	if ctx.Err() != nil || it.Path != filepath.Join(home, name) || len(e.add) == 0 {
		return blocked(it, "stale_plan")
	}
	before, stamp, err := shellFile(home, name)
	if err != nil || stamp != e.before {
		return blocked(it, "stale_plan")
	}
	dir, err := fileParent(home, it.Path, false)
	if err != nil {
		return blocked(it, "unsafe_shell_file")
	}
	defer dir.Close()
	flags := unix.O_WRONLY | unix.O_APPEND | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if stamp.Hash == "" {
		flags |= unix.O_CREAT | unix.O_EXCL
	}
	fd, err := unix.Openat(int(dir.Fd()), name, flags, 0600)
	if err != nil {
		return blocked(it, "shell_file_changed")
	}
	f := os.NewFile(uintptr(fd), it.Path)
	defer f.Close()
	if unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return blocked(it, "shell_file_busy")
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != int64(len(before)) {
		return blocked(it, "shell_file_changed")
	}
	current, err := os.Lstat(it.Path)
	if err != nil || !os.SameFile(st, current) {
		return blocked(it, "shell_file_changed")
	}
	if now, err := stampAt(dir, name); err != nil || stamp.Hash != "" && now != stamp || ctx.Err() != nil {
		return blocked(it, "stale_plan")
	}
	if n, err := f.Write(e.add); err != nil || n != len(e.add) || f.Sync() != nil {
		return failed(it, "shell_write_failed")
	}
	after, _, err := shellFile(home, name)
	if err != nil || !bytes.Equal(after, append(before, e.add...)) {
		return failed(it, "shell_verify_failed")
	}
	it.State, it.Reason = "ready", "new_shell"
	return it
}
