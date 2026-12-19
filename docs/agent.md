# Connect agent content

[한국어](agent.ko.md) · [Documentation](README.md)

For [first-time setup with a coding assistant](agent-setup.md), start
with the host. Install the optional `agent` plugin when you want a client
to keep using instructions across conversations.

Try the [dk skill](https://github.com/dokix2/dk-plugins/blob/main/examples/dk-skill/README.md)
to compare tool versions, or follow the handoff example below. Codex,
Claude Code and Antigravity can share one Git source. You pick the clients
for each skill.

## Install the program

[Install agent from the public marketplace](https://github.com/dokix2/dk-plugins/blob/main/docs/agent-setup.md).
You'll review two plans, one for the catalog and one for the program.
If you've already installed it, check the version and current selections.

```sh
dk agent --version
dk agent status
```

On a fresh installation, the command is available and no client files
have changed yet.

## Connect a skill

Follow
[Write a skill](https://github.com/dokix2/dk-plugins/blob/main/plugins/agent/README.md#write-a-skill)
to create a Git repository with `agent-market.json` and one skill.
[Connect one item](https://github.com/dokix2/dk-plugins/blob/main/plugins/agent/README.md#connect-one-item)
shows how to register the source and choose the clients that should receive
it. A hook can run automatically. An MCP connection can start a process
or contact a server. Check the provider and arguments before enabling either.

## Keep it current

| What changed? | What to do |
| --- | --- |
| The skill's source | After the author publishes a new [content version](https://github.com/dokix2/dk-plugins/blob/main/plugins/agent/README.md#version-and-publish-content), preview `dk agent sync skill/brief` on each computer. |
| Your choice of clients | Preview `dk agent remove skill/brief --target codex` to disconnect Codex. Other clients and the source keep their copies. Use `install` to reconnect. |
| The plugin executable | [Refresh the catalog and review the update](marketplaces.md#refresh-update-and-roll-back). A changed origin needs [migration](https://github.com/dokix2/dk-plugins/blob/main/plugins/agent/README.md#move-the-plugin-to-a-different-marketplace). |
| A local edit or partial result | Run `dk agent status skill/brief`. Save the edit and reconcile it with the source. Retry only the targets that still need work. |

To find a file on disk, see
[the paths for each client](agent-architecture.md#target-scope).
