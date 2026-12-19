# Manage computers over SSH

[한국어](machines.ko.md) · [Documentation](README.md)

“Compare these two machines” starts with a list of names. Run
`dk machine list` to see the local address book and `dk env machines`
to see the computers in a connected environment. Ask your assistant
to report which source and version each machine uses, and list any it
couldn't reach.

You can register an SSH alias before binding an environment. To install
tools or sync skills remotely, you'll also need a
[shared inventory entry](#two-inventories).

## Register a destination

Set up SSH and verify the host key through a trusted channel. Keep keys
and jump hosts in your OpenSSH configuration. In this example `lab-mac`
is an existing SSH alias and `lab` is the shorter name you'll use in dk.

```sh
dk machine add lab --host lab-mac
```

Check the name and destination. To save the entry, repeat the command
with `--yes --plan-id ID` using the ID from the preview. If you omit `--host`, dk uses
the registered name as the SSH alias. You can specify the user and port
separately, for example `dk machine add build --host 192.0.2.10 --user dev --port 2222`.

```sh
dk machine list
dk machine status
dk machine status lab
dk machine status --all --json
```

Names start with a letter or digit and allow letters, digits, underscores,
dots and hyphens, up to 128 characters. The name `local` is reserved.
Use unbracketed IPv6 addresses. A repeated identical add is a no-op.
`--replace` replaces the entire entry. Unspecified user and port settings
come from SSH. Preview `dk machine remove lab` to remove a local registration.

The file is `$XDG_CONFIG_HOME/dk/machines.json`, normally
`~/.config/dk/machines.json`. Listing, adding and removing are local.
Status probes the current machine by default. A name or `--all` selects
the destinations to probe.

## Two inventories

The environment's [root inventory](environment-format.md#accepted-mise-tables)
controls installation targets, provisioning and multi-machine resource
sync. An address book entry alone cannot add a deployment target.

| List entry | Meaning |
| --- | --- |
| `local` | This computer |
| `registered` | Local address book |
| `environment` | Bound environment |
| `both` | Same name and destination in both sources |

Removing a local entry can leave an environment entry. Check `retained_by`.
Edit environment entries in the shared source. Conflicting settings for a
single name produce `name_conflict` and block that probe. A duplicate
destination can skip the local registration. Host comparison ignores case
and a trailing dot, and assumes port 22 when omitted. Distinct aliases can
still refer to one computer.

## Diagnose a probe

Status checks command paths and versions for Git, gh, Homebrew, dk and
mise. It uses noninteractive SSH, strict host key verification and no
agent or port forwarding. It probes at most three machines concurrently
with a 20-second limit per machine.

| Result | What to try |
| --- | --- |
| `ssh_or_probe_failed` | Check the alias, port, known host key, noninteractive authentication and remote shell. |
| `timeout` | Check whether the destination responds within the time limit. |
| `unbound` | Expected if you haven't connected an environment. |
| `unavailable` | Check `dk env machines`. The local address book still works. |
| `state=partial`, exit code 2 | Keep the successful results. Read each missing machine's reason before retrying. |

If a command works on the desktop but fails over SSH, compare the
executable path, account and access to the credential store in both
sessions. Distinguish a local read failure from a network error or a
server denial. Check that the intended account can read the specific
repository before suggesting a new login. Keep credential values out
of transcripts.
