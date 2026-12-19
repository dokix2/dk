# Set up core tools

[한국어](core.ko.md) · [Documentation](README.md)

When setup shows `environment_pending`, dk is preparing the tools it
needs before it can plan the rest of the environment. You can also
check those tools on their own. On a Mac, look for both Apple's Git
and the copy installed by Homebrew.

```sh
command -v git
dk inspect bootstrap
dk core status
dk setup --core --json
```

Compare the paths in the first three results. The last command previews
how dk would prepare Git and mise, plus Homebrew on macOS. Add `--github`
if you also want the GitHub CLI.

Review the package sources, permissions and shell startup files. To approve
the plan, repeat the setup command with `--yes --plan-id ID`. Use a terminal
if the installer needs input. Run `dk core status` again after installation.

If an assistant is setting up your computer, ask it to show which
startup files would change and which copy of Git would run afterwards.
Once the prerequisites are ready, [preview your environment again](environment.md#a-single-file).

## Install or replace dk

For a new installation, use the [release installer](installation.md).
For manual installation or replacement, check the publisher and digest
of the new executable first. Run
`./dk core install-self` from a trusted build outside the target directory.
The destination is `~/.local/bin/dk`. Review `install`, `replace` or `noop`.
For a change, repeat with `--yes --plan-id ID`. The installer checks the
target again, verifies the staged file and runs its version command before
switching files. dk refuses to replace a symlink, a file with the wrong
owner or an executable it cannot identify. A Go module path alone cannot
confirm who built the binary.

Inspect `command -v dk`, `dk version` and `dk core status` afterward.
See [release updates](self-update.md) for fetching a newer dk. A tool
update such as `dk core update git` has a separate scope.

### Uninstall

Run `dk schedule list --live` and then
`~/.local/bin/dk core uninstall-self`. Review `schedules`, `links` and
`issues`. Disable jobs and detach dependent links individually before
requesting a new plan. Approve only the intended `changes` plan with
`--yes --plan-id ID`. The operation removes the executable and preserves
tools, plugins, credentials, configuration and saved timing preferences.
See [scheduler recovery](schedule-lifecycle.md).

## Check paths and ownership

If your shell and dk report different paths, run `type -a git`.
For another tool, substitute its command name for `git`. Multiple paths to the
same file count
as a single installation. A broken link can leave a working executable
in its original directory.

| What you see | What to check |
| --- | --- |
| `/usr/bin/git` on macOS | dk preserves Apple's copy. When developer tools appear to be missing, dk avoids running the system stub just to read a version. |
| `multiple_installations` or `multiple_homebrew_versions` | Compare the paths and versions. Decide which installation to keep before changing anything. |
| `different_manager` | Find the package manager that owns the current file before installing another copy. |
| `dk-legacy` | An earlier installation exists under `dk/core/installs/` in the data directory. Discovery leaves it in place. Check which binary the shell uses. |

### Shell startup files

- For zsh, inspect `.zshenv` and `.zprofile`. dk leaves `.zshrc` alone.
- For bash, inspect `.bashrc` and the first login file that applies among
  `.bash_profile`, `.bash_login` and `.profile`. If a new login file is needed,
  dk uses `.bash_profile`.

dk reads these files without running them. A modified block, symlink,
custom `ZDOTDIR` or unsafe permissions may block an edit. Check aliases,
PATH order, active Python virtual environments and later shell commands
if a new terminal still finds a different copy.

Check Git authorship and GitHub access separately. Test repository access
in the session that fetches it. Leave credentials out of the template.

## Review a tool update

```sh
dk core status git
dk core outdated
dk core update git --json
```

Status is local. Candidate lookup can contact package managers. To apply a
reviewed change, repeat with `--yes --plan-id ID`. Omitting the tool name
can target multiple tools. Check `dk core status` again after any partial
failure. External package managers can change dependencies or metadata.

On macOS the same Homebrew installation handles Git, gh and mise. On Linux
Git and gh use APT or DNF and follow the distribution's upgrade path.
Standalone mise on Linux uses verified release files. If a tool disappears,
review setup again. A higher installed version than the requested pin
can require a separate downgrade decision.

## Version policy

In `dk.toml` you can specify exact, minimum or current stable versions.
These numbers illustrate the syntax. Availability depends on your manager.

```toml
schema = 1

[core.versions]
git = "2.54.0"
gh = "latest"
mise = ">=2026.12.9"
brew = ">=7.0.0"
```

Homebrew itself accepts minimum or `latest` policies. The minimum supported
mise is `2026.12.9`. An unavailable version produces a hold. See
[precedence](environment-format.md#precedence). Keep shared policy at the
root, then inspect `dk status --all` after binding each computer.
