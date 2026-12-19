# dk

[한국어](README.ko.md) · [Documentation](docs/README.md) ·
[Releases](https://github.com/dokix2/dk/releases)

Keep your development environment in Git and use it on macOS and Linux.
Give your laptop and build machine the same Node.js version, keep the
browser on your laptop and see what would change on each computer.

## Set up with a coding agent

Copy this into Claude Code, Codex or another assistant that can run commands
on the computer you want to set up.

```text
Use this guide to set up dk on this computer.
https://raw.githubusercontent.com/dokix2/dk/main/docs/agent-setup.md
Install dk if needed. Use my existing environment or draft one from
the tools I use. Show me what would change and wait for my approval.
```

The [setup guide](docs/agent-setup.md) walks the assistant through
checking your machine, drafting the files and verifying the result.
You choose what to manage. The assistant handles the commands and checks
that the plan still matches what you approved.

Once you have an environment, try asking for one change at a time.

- “Why does my shell find a different Node.js version than dk?”
- “Add a browser to my list of optional apps. Leave it uninstalled.”
- “Show me what my new laptop needs to match my desktop.”

To make those requests in later sessions, try the optional
[dk skill](https://github.com/dokix2/dk-plugins/blob/main/examples/dk-skill/README.md).
You can use the CLI on its own at any time.

## Install

Prefer the terminal? Install the latest stable release on macOS or Linux
with an ARM64 or x86-64 processor. You'll need `curl` and either `shasum`
or `sha256sum`. You can [inspect the script or choose a version](docs/installation.md).

```sh
curl -qfsSL --proto '=https' https://github.com/dokix2/dk/releases/latest/download/install.sh | sh
```

The installer verifies the download and puts dk in `~/.local/bin/dk`.
It leaves your shell files alone. If the shell can't find dk, run
`export PATH="$HOME/.local/bin:$PATH"` in this terminal.

```sh
dk version
dk inspect bootstrap
```

Check the installed version and the paths dk found for your tools.
The public installer works without Go or a GitHub account.

## Try a plan on one computer

Save this as `laptop.toml` in a new directory.

```toml
schema = 1

[mise.tools]
node = "22"
```

```sh
dk setup --from ./laptop.toml
```

This example previews the changes. You might see Git and shell files
first if dk needs to prepare your machine. [Walk through the plan](docs/environment.md#a-single-file)
to install Node.js and check its version.

## Use dk day to day

| I want to… | Start here |
| --- | --- |
| Use the same tools on another machine | Copy the [starter environment](examples/dk-env) and [connect a shared repository](docs/environment.md#bind-a-shared-repository). A push alone leaves each machine on its current commit. |
| Pick individual tools from a connected environment | Run `dk setup --select` in a terminal, [choose the items](docs/environment.md#select-items-in-a-terminal) and confirm the plan. |
| Share a skill between Claude Code and Codex | [Install the optional `agent` plugin](docs/agent.md) and choose which clients receive it. |
| Check a blocked update | [Inspect the installation and active jobs](docs/self-update.md). |
| Write a plugin or client | [Publish a marketplace](docs/publishing.md) or [call dk over JSON-RPC](docs/connect.md). |

[How approvals work](docs/concepts.md) · [All guides and examples](docs/README.md)

## Try a local example from source

Use Git and Go 1.26 or later. The first build may download Go modules.
The example uses a temporary home, local repositories and shell plugins.

```sh
git clone https://github.com/dokix2/dk.git
cd dk
go build -trimpath -buildvcs=false -o ./dk ./cmd/dk
./scripts/check-examples.sh "$PWD/dk"
```

The script rebuilds two catalogs, installs, updates, rolls back and removes
`hello`, and compares the default and `minimal` environments.
[Try the steps yourself](docs/marketplaces.md#local-walkthrough).

## Contribute

[CI](.github/workflows/ci.yml) tests Linux and macOS when a pull request
to `main` opens, reopens or receives new commits. A merge doesn't repeat
those tests. A stable release tag starts the
[release workflow](docs/development.md#publish-a-stable-host-release).

[Contributing](CONTRIBUTING.md) · [Architecture](docs/architecture.md) ·
[Security](SECURITY.md) · [MIT license](LICENSE) ·
[Third-party notices](THIRD_PARTY_NOTICES)
