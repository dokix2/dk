# Install dk

[한국어](installation.ko.md) · [Documentation](README.md)

[Ask a coding agent to install dk](../README.md#set-up-with-a-coding-agent)
or use `install.sh` yourself. The installer writes one file,
`~/.local/bin/dk`. Your shell files, development tools and plugins stay
as they are. Already have dk? [Check for an update](self-update.md).

You'll need a POSIX shell, standard macOS or Linux utilities, `curl` and
either `shasum` or `sha256sum`. You can install the public build without
a compiler, package manager, GitHub account or administrator privileges.

## Install the current stable release

Run the [one-line installer](../README.md#install) if you trust the
publisher. To read the script before running it, use a new empty directory.

```sh
curl -qfsSL --proto '=https' https://github.com/dokix2/dk/releases/latest/download/install.sh -o install.sh
cat install.sh
```

Check the repository, version, download target, SHA-256 values and
installation path. Run the saved file once you are ready.

```sh
sh install.sh
"$HOME/.local/bin/dk" version
```

The last command prints the installed version. If `command -v dk`
cannot find it, run `export PATH="$HOME/.local/bin:$PATH"` in this shell.
To keep that setting, add it to the startup file your shell reads.

Run `dk inspect bootstrap` to see the tools dk found. From here, you can
[preview a single file](environment.md#a-single-file) or return to the
[assistant's setup steps](agent-setup.md#draft-only-what-the-user-wants).

### What the script checks

It detects your OS and CPU, downloads the matching binary from the tag
in the script and checks its SHA-256 digest before running it. The script
previews `core install-self` and approves only a fresh install of that
binary. An identical copy needs no change. The script refuses to replace a
different binary or a symlink. An active schedule prevents a new install.
Review the
[installation path and owner](core.md#install-or-replace-dk) before replacing a file.

## Choose a release

Pick an existing stable tag on the
[release page](https://github.com/dokix2/dk/releases). For example, to fetch
the installer for `v0.1.0`, use the versioned URL in a clean directory.

```sh
curl -qfsSL --proto '=https' https://github.com/dokix2/dk/releases/download/v0.1.0/install.sh -o install.sh
```

Read and run the file as above. This copy will keep requesting `v0.1.0`
even after a newer release comes out.

## Install a binary manually

Download the executable, `SHA256SUMS`, `LICENSE` and `THIRD_PARTY_NOTICES`
from the same release. GitHub also lists source archives for developers.

| System | CPU | File |
| --- | --- | --- |
| macOS | Apple silicon | `dk-darwin-arm64` |
| macOS | Intel | `dk-darwin-amd64` |
| Linux | ARM64 | `dk-linux-arm64` |
| Linux | x86-64 | `dk-linux-amd64` |

On an Apple silicon Mac, run the following from the download directory.
Substitute the matching filename on other systems. On Linux you can use
`sha256sum -c` in place of `shasum -a 256 -c`.

```sh
file=dk-darwin-arm64
grep "  $file$" SHA256SUMS > "$file.sha256" && shasum -a 256 -c "$file.sha256"
```

Continue only after a successful check. The checksums and installer come
from the same publisher. They detect corrupted downloads. For independent
verification, compare the digest with a trusted separate source.

```sh
chmod +x "$file"
"./$file" version
"./$file" core install-self
```

Review the destination and plan. To approve, run the same executable with
`core install-self --yes --plan-id ID`, replacing `ID` with the displayed
plan ID. See [manual replacement and removal](core.md#install-or-replace-dk).

To experiment with the source code, see [development](development.md).
