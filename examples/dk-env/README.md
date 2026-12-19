# Starter environment

[한국어](README.ko.md) ·
[Environment guide](https://github.com/dokix2/dk/blob/main/docs/environment.md)

This example offers two environments for the same computer. The default
one asks for Node.js 22. Choose `--environment minimal` to skip managed
language runtimes. Both use the `workstation` profile, which leaves an
existing Codex installation alone.

Copy the whole directory, including `.gitignore`, into an empty Git
repository. Start with the machine name and SSH alias.

If you're using [a coding assistant](https://github.com/dokix2/dk/blob/main/docs/agent-setup.md),
ask for a draft first. “Use the same runtime on my laptop and workstation.
Keep the laptop's existing CLI and show which files would change.” Check
that the proposed machine names match the profile filenames.

| File | What to customize |
| --- | --- |
| [dk.toml](dk.toml) | The `minimal` environment. Add `[core.versions]` or `[native]` here if needed. |
| [mise.toml](mise.toml) | Shared tools and the inventory. Change `workstation` in the table and in `host` to the machine name and SSH alias you use. |
| [profiles/workstation.toml](profiles/workstation.toml) | A per-machine exception. Rename the file when you rename the machine. |
| [toolsets/minimal/mise.toml](toolsets/minimal/mise.toml) | An alternative with no managed language runtimes. |
| [optional.toml](optional.toml) | Two opt-in Homebrew examples. Replace or omit them on Linux. |

To compare the two plans without installing development tools, run
`./scripts/check-examples.sh "$PWD/dk"` from a dk source checkout with a
locally built binary. The script uses a temporary home.

The [environment guide](https://github.com/dokix2/dk/blob/main/docs/environment.md)
covers version locks, binding and applying changes. Keep credentials out
of Git and real machine details out of public examples.
