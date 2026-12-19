# Set up dk with a coding agent

[한국어](agent-setup.ko.md) · [Copy the request](../README.md#set-up-with-a-coding-agent) · [Documentation](README.md)

Use this guide when someone asks you to set up their computer. You can
do this with the dk executable alone. The optional [`agent` plugin](agent.md)
shares skills, hooks and MCP connections between clients.

## Check the computer

Work on the machine the user named. If you can't run commands there,
offer the [terminal walkthrough](installation.md) and say what you couldn't verify.

1. Check the OS, CPU, shell and `command -v dk`. If the shell can't find
   dk, check `~/.local/bin/dk` before installing another copy. For an
   existing installation, confirm the path and `dk version`.
2. If dk is missing and the user requested installation, use the
   [release installer](installation.md#install-the-current-stable-release).
   Check `"$HOME/.local/bin/dk" version` and the path the shell resolves.
   If the user only wants the executable, report the version and stop.
3. For environment setup, run `dk inspect bootstrap --json` and
   `dk env show --json`. A fresh installation can report that no environment
   is configured. Investigate any other error before creating a new one.
4. For a connected environment, read `dk env choices --json` and
   `dk status --json`. These cover the configured tools. Check the paths
   and versions of other tools the user mentions. Keep project dependencies
   in their projects and credentials out of the draft.

If a new repository needs Git, preview `dk setup --core --json`. This
[core plan](core.md) may include mise, Homebrew on macOS and shell edits.
Review the whole list with the user. If the request is only for a draft,
you can show the proposed files without installing anything.

## Draft only what the user wants

Ask about choices you can't infer, such as which machines should share a
tool. Show the proposed list, versions, optional apps and exceptions.
For instance, a laptop might share Node.js with a desktop but already
have its own copy of a CLI. Leave that CLI alone in the laptop's profile.

| Starting point | Next step |
| --- | --- |
| Existing environment | Keep its source, machine name and profile. Edit the source checkout, never a downloaded cache. For a comparison, stop after reporting differences. |
| One computer | Draft [one file](environment.md#a-single-file) in an unused location. Show the contents and path. |
| Several computers | Start with the [example repository](../examples/dk-env) or preview `dk env init --dir "$HOME/dev-environment" --machine workstation --preview --json`. Use a new directory and the actual machine name. |
| Existing shared repository | Check the address and the machine entry. Follow [the shared setup](environment.md#bind-a-shared-repository) with the user's values. |

For a new repository, review the [file layout](environment-format.md)
and diff before committing. A local checkout needs a commit before binding.
Keep it local unless the user wants to publish it. Adding an optional app
to the list leaves installation up to each machine.

## Show the plan and wait for a decision

For a draft alone, show the proposed diff and stop. To apply it, make
sure the file exists at the agreed path or the repository has the
reviewed commit. A new local repository also needs
[a binding](environment.md#bind-a-local-checkout).

For a new file, run `dk setup --from ./laptop.toml --json` with the actual
path. For a connected environment, use `dk plan --json` with the
[requested selectors](environment.md#choose-the-smallest-change).
Use `--preview` for `dk env init` and `dk env bind`. Both write by default.

Explain the changes in plain language. Include the target, source,
installations, replacements, files to edit, privileges needed and anything
blocked. Here's an example of a first review.

> Git is already installed. On this Mac, dk would add Homebrew to the
> shell path in `.zshenv`. The Node.js plan comes next. May I apply the
> shell change?

Keep the [approval details](concepts.md#preview-approve-and-apply) in the
session. The user decides what to apply. You supply the values from the
reviewed output.

- For `setup`, keep the options and append `--plan-id "$PLAN_ID" --yes`
  with the current machine's `plan_id`. When starting from `dk plan`,
  use `dk setup` with the same selection.
- If `scope` is `core` and `reason` is `environment_pending`, this approval
  covers prerequisites only. Preview again and show the environment plan.
  For a remote `local` plan, pass its `revision` as `--revision "$REVISION"`.
- For `env init` or `env bind`, replace `--preview` with `--plan-id "$PLAN_ID"`.
  If a source would change, explain the old and new locations before
  proposing `--replace`.
- If the plan changes, show the difference and get a new decision. Never
  reuse an ID on another machine or retry with fewer checks.

## Check the result

Compare `dk env show --json` with the chosen source. Check `dk status --json`
and repeat the same preview. For Node.js, compare `dk env exec node --version`
with `node --version` in the same directory. Report what changed, what stayed
as it was and what's still pending. If some items failed, check their
current state before proposing another attempt.
