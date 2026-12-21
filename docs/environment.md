# Write a dk environment

[한국어](environment.ko.md) · [Documentation](README.md)

For one computer, try a single file. To share versions or give a computer
its own exceptions, use a Git repository. You can [ask an assistant to
draft the configuration](agent-setup.md) or follow the examples below.

Each computer uses one source. Choose a [local checkout](#bind-a-local-checkout)
for edits here or a [shared repository](#bind-a-shared-repository) to
apply a specific commit on multiple machines.

## Ask for a draft

Copy this request and substitute your own tools. The assistant needs
access to the computer you want it to inspect.

```text
Use this guide to draft a dk environment for my laptop and desktop.
https://raw.githubusercontent.com/dokix2/dk/main/docs/environment.md
Share Node.js 22. Keep the existing Codex on my laptop, and make Firefox
optional on macOS. Ask me for any missing machine names. Show me the
files before committing, pushing or applying anything.
```

Expect a shared `mise.toml`, a laptop profile and an optional Firefox entry.
Check the [file reference](environment-format.md) to see which setting
wins on each computer.

## A single file

Save the following as `laptop.toml` in a new directory. dk reads just this file.

```toml
schema = 1

[mise.tools]
node = "22"
```

Preview the plan in the same directory. Add `--json` if you're reading the
output in a script.

```sh
dk setup --from ./laptop.toml
```

On a Mac that needs shell configuration, you might see the following
excerpt. The paths, versions and plan ID are omitted here.

```text
core  darwin-arm64  changes  dk …  environment_pending
  core:git            ready    noop
  core:shell.zshenv   pending  configure
```

Git stays in place. The second row proposes editing `.zshenv`. When you
see `environment_pending`, only the [prerequisites](core.md) are ready for
review. If you approve this step, replace `ID` with the value next to
`plan` in your output.

```sh
dk setup --from ./laptop.toml --yes --plan-id ID
```

Preview again after the prerequisites finish. When the plan says `local`,
check the Node.js version and paths, then apply with that plan's **own ID**.
If your first plan was already local, there's just one step to approve.
Verify the result with `dk env exec node --version`. The version should
start with `v22.`.

Already connected to a different source? Check `dk env show --json` before
deciding to switch. See [how to change sources](#bind-a-shared-repository).

## Share an environment across computers

Start at the root of the dk checkout. Pick an unused directory and copy
the [starter environment](../examples/dk-env), including its hidden files.
If the directory already exists, set `envdir` to a different path.

```sh
envdir="$HOME/dev-environment"
mkdir "$envdir" && cp -R examples/dk-env/. "$envdir/"
```

In the copy, change `workstation` in `mise.toml` and rename
`profiles/workstation.toml` to match. Set `host` to your SSH alias.
Adjust Node.js and the optional Homebrew packages. Keep real machine
details in a private repository.

```sh
cd "$envdir" && git init &&
  git add dk.toml mise.toml optional.toml profiles toolsets .gitignore README.md README.ko.md &&
  git diff --cached
```

Read the staged changes and run `git commit -m "Define workstation tools"`.
The examples below keep the name `workstation`. Substitute yours throughout.

For an empty starter, preview
`dk env init --dir "$HOME/another-environment" --machine workstation --preview`.
Both `env init` and `env bind` **write by default**. To create the new
directory and Git repository, replace `--preview` with `--plan-id ID`,
using the ID you reviewed.

### Pin tool versions

The policy `node = "22"` permits a range of versions. Check in a lock for
reproducible selections. With mise installed, review a candidate from the
directory containing the chosen `mise.toml`.

```sh
mise lock --dry-run --bump -p macos-arm64 node
```

Set `-p` to the platform you support. Check the sources and checksums. Run
the command without `--dry-run`, inspect `mise.lock` and commit it with the
declaration. Each [toolset](environment-format.md) owns its lock. Keep
project-specific dependencies in their project.

For [npm commands](environment-format.md#npm-commands), use the full
`npm:NAME` in the lock command and include the generated files under
`.mise/locks/` in your review.

### Bind a local checkout

```sh
dk env bind --dir "$envdir" --machine workstation --preview
```

A binding records the source and the name of this computer. It leaves
installation for later. Start with a clean working tree. To bind the
starter's `minimal` environment, add `--environment minimal`. To change
an existing binding, add `--replace` and review the new plan.

Keep those options when you replace `--preview` with `--plan-id ID`.
Check the recorded values with `dk env show --json`. Use `dk plan` to
see what installing the tools would change.

### Bind a shared repository

Push the template to your own Git remote. Replace the source and
machine name below. A `github:` source uses an authenticated GitHub CLI.
A Git URL uses the machine's Git or SSH credentials.

Already using `laptop.toml` or a local checkout? Check `dk env show --json`.
To switch sources, add `--replace` to **both** the preview and apply
commands. You'll need a new plan for the new binding.

```sh
dk setup --from github:example/dev-environment --as workstation --json
```

1. If `scope` is `core` and `reason` is `environment_pending`, review the
   prerequisites. Set `PLAN_ID` to `plan_id`. Repeat the preview command
   with `--plan-id "$PLAN_ID" --yes` to apply just this stage. Preview again.
2. When `scope` is `local`, check the source and each action. Set `REVISION`
   and `PLAN_ID` to `revision` and `plan_id` from **this computer's local plan**.
3. Apply the reviewed commit. Compare the source and commit in `env show`
   with the plan and check for pending work.

```sh
dk setup --from github:example/dev-environment --as workstation \
  --revision "$REVISION" --plan-id "$PLAN_ID" --yes
dk env show --json
dk status --json
dk plan --json
```

Subsequent commands use the selected snapshot. To advance it, preview the
same `setup --from` command after publishing the new commit. Edit the Git
source, leaving the local snapshot cache alone.

## Choose the smallest change

| Request | Preview |
| --- | --- |
| Default tools, files and managed plugins | `dk plan` |
| Default configuration plus one optional app | `dk plan --with browser` |
| One optional app, without the base | `dk plan --only browser` |
| Every optional choice | `dk plan --only all` |
| Specific tools and apps with prerequisites | `dk plan --select tool:node,app:browser` |
| An explicit list of environment machines | `dk plan --machines workstation,laptop --select tool:node` |

`dk env choices --json` lists candidates. `dk status --only all` checks
their installation state. `--all` selects machines. `--only all` selects
items. Use `dk setup --select` in a terminal for interactive selection.
For a reviewed command-line plan, keep the same selectors and replace
`plan` with `setup`, adding `--plan-id "$PLAN_ID" --yes`.

### Select items in a terminal

Run `dk setup --select` in a terminal. If the menu lists several
computers, select the ones you want before choosing items.
Use the arrows or `j` and `k` to move. Space toggles one row and `a`
toggles all rows. Press Enter to advance. SSH checks start when you
review the selection.

The separate optional apps menu in `dk setup` also accepts `b` to
include or skip the base configuration.

Check the plan and paths. At the confirmation prompt, `y` applies the
changes and Enter declines them. Esc cancels.

## Verify and recover

- Compare `dk env exec node --version` with `node --version` from the same
  directory. If they differ, check `type -a node`, project overrides and shell
  initialization.
- `dk env outdated node --json` queries available versions. Review the lock
  change before acting. A version switch can retire an earlier managed
  installation. Check global packages and tool references first.
- For a package conflict, check the paths and owner in the report before
  installing another copy. If the bundle ID differs, check which edition
  of the app is installed.
- A locally edited managed file is held for review. Preserve it and reconcile
  the intended contents in the template.
- After a partial result, check each computer and re-plan only the failed
  selections. Reapplying the environment leaves unmanaged local plugins
  in place.

See the [configuration reference](environment-format.md), [SSH guide](machines.md)
and [plugin pins](marketplaces.md#portable-pins).
