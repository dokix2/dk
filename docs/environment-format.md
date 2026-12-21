# Environment file reference

[한국어](environment-format.ko.md) · [Documentation](README.md)

For “Give every machine Node.js, but leave my laptop's CLI alone,” put
the shared version in the root `mise.toml` and the exception in the
laptop's profile. Check [precedence](#precedence) if an edit has no effect.
Ask an assistant to show the diff for each file before you commit it.

[Write a dk environment](environment.md) walks through the [starter](../examples/dk-env).
Use the tables below when you need a specific key or value.

Each TOML file can be up to 1 MiB. dk rejects unknown keys. Only the
[mise tables listed below](#accepted-mise-tables) belong in this
environment. Keep project tasks and shell hooks in their project.

## File layout

| Path | Purpose |
| --- | --- |
| `dk.toml` | `schema = 1`, root policies, named environments and optional toolset |
| `mise.toml` | Default tools, packages, files, dotfiles and the complete machine list |
| `mise.lock` | Exact resolutions for the default toolset |
| `optional.toml` | Optional app and package definitions. Use this or root `[optional]` in `dk.toml`. |
| `profiles/NAME.toml` | Exceptions for one machine. Omit `schema` and `[tools]`. |
| `toolsets/NAME/mise.toml` | The tools, packages, files and dotfiles for a named toolset |
| `toolsets/NAME/mise.lock` | Lock for the alternate toolset |
| `dotfiles/` | Regular source files for copies |
| `plugins/ID.json` | One [portable pin](marketplaces.md#portable-pins) created with `dk plugin pin` |
| `features/ID/manifest.json` | An [environment-owned command](environment-plugins.md) |

A single TOML file outside a Git environment has its own `schema = 1`
and inline `[mise.tools]`. It reads no sibling files. Use the Git layout
for an inventory, alternate toolsets, portable pins or direct manifests.

## Keys in dk.toml

| Key or table | What dk accepts |
| --- | --- |
| `schema` | Set this to `1` in the root file. Omit it from profiles. |
| `toolset` | A directory name under `toolsets/`. Leave it out to use the root tool definitions. |
| `[environments.NAME]` | Defaults selected by `--environment NAME`. The same four overrides as a machine profile apply. |
| `[core.versions]` | `git`, `gh` and `mise` accept an exact version, `">=MIN"` or `"latest"`. Homebrew (`brew`) accepts only a minimum or `"latest"`. See [version policy](core.md#version-policy). |
| `[native]` | `agy`, `claude` and `codex` each take `"latest"` or `"ignore"`. With `"latest"`, dk installs the vendor CLI and the CLI handles future updates. `"ignore"` leaves it alone. |
| `[features.ID]` | A [command supplied by the environment](environment-plugins.md). Set `mode` to `"manage"`, `"observe"` or `"ignore"`. |
| `[optional]` | [Opt-in packages](#optional-packages). Use either this table or `optional.toml`. |
| `[mise]` | Inline tool configuration for a [standalone file](environment.md#a-single-file). A Git environment uses `mise.toml`. |

Profiles and named environments accept `toolset`, `[core.versions]`,
`[native]` and `[features.ID]`. See the examples for
[core versions](../examples/core.toml) and [native CLIs](../examples/native.toml).

## Precedence

dk reads `dk.toml` first, then the named environment, then the machine
profile at `profiles/MACHINE.toml`. An unknown name in `--environment NAME`
stops the plan.

Later layers replace `toolset` and individual entries in `core.versions`
and `native`. A new `features.ID` definition replaces the entire previous
definition for that ID.

Suppose the root `dk.toml` chooses the `frontend` toolset for `web`.

```toml
schema = 1

[native]
codex = "latest"

[environments.web]
toolset = "frontend"
```

A `profiles/laptop.toml` can override both choices.

```toml
toolset = "minimal"

[native]
codex = "ignore"
```

On `laptop`, even with `--environment web`, dk reads
`toolsets/minimal/mise.toml` and leaves Codex alone. That toolset replaces
the root tools, aliases, packages, files and dotfiles. Repeat any shared
definitions in the toolset and give it its own lock file.

Two paths stay rooted in the repository. The machine inventory always
comes from the root `mise.toml`. A file's `source` is relative to the
repository root, even in a toolset.

## Accepted mise tables

| Table | Fields and behavior |
| --- | --- |
| `[tools]` | Supported tool names with version strings or `"latest"`. Compare against the selected lock for exact versions. |
| `[tool_alias]` | A declared ordinary tool can use a same-name `conda:NAME` backend. Core tools and Rust are excluded. |
| `[bootstrap.remote.hosts.NAME]` | `host` plus optional `user`, `port` and `identity_file`. Include the current machine. Keep private keys outside Git. |
| `[bootstrap.packages]` | Keys such as `"brew:jq"` with value `"latest"`. Use `brew:` or `brew-cask:` on macOS and `apt:` or `dnf:` on Linux. dk checks for an existing installation before proposing a new one. |
| `[bootstrap.files."~/path"]` | One of `content` or `source`, plus `mode` set to `"0600"` or `"0644"` |
| `[dotfiles."~/path"]` | `source` with `mode = "copy"` or just `content` |

For example, the following declarations copy one file and write another.

```toml
[bootstrap.files."~/.config/example/settings.toml"]
source = "dotfiles/settings.toml"
mode = "0600"

[dotfiles."~/.example-preferences"]
content = "color=auto\n"
```

Each home path must have one owner. Avoid nested targets, dk's state and
executable paths, and the source checkout. Put ordinary source files of
up to 1 MiB under `dotfiles/`. Avoid symlinks and template expressions.
dk compares the previous file and ownership stamp before replacing it.
For `local_edit_or_unmanaged`, save the local changes and reconcile them
with the source before trying again.

## npm commands

For an unscoped package that publishes a command of the same name, declare
the Node runtime and use the [mise npm backend](https://mise.jdx.dev/dev-tools/backends/npm).
This example uses a fictional package.

```toml
[tools]
node = "22"
"npm:samplecli" = "1"
```

Use a lowercase name starting with a letter, followed by letters, digits,
hyphens or underscores. Choose a Node version supported by the package.
`dk plan --select tool:npm:samplecli` includes Node automatically. After setup,
run `samplecli` in the shell or `dk env exec samplecli` to use the selected Node.
dk only links the matching command. mise installs the package without a
separate global npm installation.

With a lockfile, commit the generated `package.json` and `aube-lock.yaml`
under `.mise/locks/npm-samplecli/VERSION/` alongside the toolset's `mise.lock`.
A missing or inconsistent dependency graph blocks setup for that tool.

## Optional packages

Use a named entry under `[optional]`. For example, `jq = { package = "brew:jq" }`
makes `dk plan --only jq` available on macOS. Browse the
[example file](../examples/optional.toml) or run `dk env choices --json`.

Only `brew-cask:` packages accept these app fields.

| Field | When to use it |
| --- | --- |
| `app` | Required for a cask. Use the bundle name, such as `"Firefox.app"`, without a directory. |
| `bundle_id` | Specify the expected bundle identifier to distinguish apps with the same name. |
| `installer` | Use `"pkg"` for a package installer and supply `bundle_id`. Otherwise omit this field. |
| `check_commands` | List distinct commands the app itself provides. If setup is incomplete, `app_setup_pending` tells you to finish the app's setup and check again. |
| `cli_packages` | Map 1–16 command names to separate `brew-cask:` packages. Each needs a distinct cask. Omit the table if empty. |

For example, `cli_packages = { deskctl = "brew-cask:desk-cli" }` tells dk
to install `deskctl` separately. Each command name must begin with a
lowercase letter. A command can have only one provider, even among
unselected choices. Keep it out of `check_commands` if it appears in `cli_packages`.
Always-on packages and files belong to the full plan. See
[selection examples](environment.md#choose-the-smallest-change).
