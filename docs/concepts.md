# How dk applies a change

[한국어](concepts.ko.md) · [Documentation](README.md)

Your laptop and build machine both need Node.js 22. Only the laptop
needs a browser. Put the Node.js requirement and the optional browser
in one Git repository. On the laptop, preview `dk plan --with browser`.
On the build machine, run `dk plan`. Each plan accounts for the tools
already installed there.

## One source, several computers

| Name | Example | Where to set it |
| --- | --- | --- |
| Environment | The tools and files the team shares | Start with [one file or a repository](environment.md). A named environment such as `minimal` selects different defaults. |
| Machine | `workstation` | Register the computer in `mise.toml`. A [local SSH entry](machines.md#two-inventories) has a different scope. |
| Profile | Leave an existing Codex installation alone on this computer | Put the exception in [profiles/workstation.toml](../examples/dk-env/profiles/workstation.toml). |
| Toolset | Use the smaller list of tools on a build machine | Pick `toolsets/minimal/mise.toml` with `toolset = "minimal"`. A toolset replaces the root tools, packages and files. |

Once you bind the repository, the machine profile takes precedence over the
named environment. The root
inventory still applies. See [file precedence](environment-format.md#precedence).

## Preview, approve and apply

A **plan** lists what dk would change. Suppose you reviewed a plan for
Node.js, then someone added another tool to the source. With the earlier
plan ID, dk will stop and ask you to review what changed.

In the [terminal picker](environment.md#select-items-in-a-terminal), you
review the selection and press `y`. dk supplies the ID for you. With
[a coding agent](agent-setup.md), you review the changes in chat and the
assistant passes the ID back to dk.

For separate commands, `--yes` authorizes the operation. `--plan-id ID`
checks that the plan still matches the one you saw. Replace `ID` with the
value next to `plan` in the terminal or `plan_id` in JSON.

The commands below start with `dk`. To avoid writing files when you
try `env init` or `env bind`, request a preview first.

| Command | Preview | Apply |
| --- | --- | --- |
| `setup`, `marketplace add`, `plugin install`, `machine add`, `core install-self` | Run without `--yes`. Use `dk plan` for an existing environment or `--json` on setup to avoid an interactive menu. | Prefer `--yes --plan-id ID`. These commands also accept `--yes` alone, which authorizes the current operation without checking a previous plan ID. |
| `schedule edit`, `schedule enable`, `schedule disable`, `core update-self`, `core uninstall-self`, managed content changes and reviewable `plugin call` actions | Run without either approval flag. | Repeat with **both** `--yes --plan-id ID`. |
| [Commands that change a service](service.md) | Run without either approval flag. | Repeat with **both** `--yes --plan-id ID`. For `service add`, put both flags before `--`. |
| `env init`, `env bind` | Add **`--preview`**. These commands write by default. | Replace `--preview` with `--plan-id ID` to check the plan before writing. |

Use the ID from the same computer and keep the original options. For
`setup --from`, a prerequisite plan can appear before the environment
plan. With just `--yes`, setup can continue through both stages. To approve
one stage at a time, follow
[the shared repository example](environment.md#bind-a-shared-repository).

## Which repository supplies the change?

| What you want | Where it comes from | How to change it |
| --- | --- | --- |
| A tool such as Node.js | Your environment and its package manager | Commit the requirement or lock, then preview `dk setup --from …` on each computer. |
| A new dk command | A **marketplace** publishes a **catalog**, `marketplace.json`. Each **plugin** is an executable. | [Register the marketplace and install a plugin](marketplaces.md). |
| A command used only in one environment | A **feature** is a command dk can run. The environment can [declare one directly](environment-plugins.md) in `[features.ID]`. | `dk feature list` shows the executable. Marketplace plugins use the same execution protocol. |
| An AI client's instructions or integrations | An **agent content market** has an `agent-market.json` and the items you choose. | Install the `agent` plugin once, then [select content for each client](agent.md). |

A **skill** supplies instructions and references. A **hook** runs an action
when a client event occurs. An **MCP connection** tells the client how to
start or contact a server. Review what can run before enabling a hook or
server.

## What changes after an update?

- **Install** adds the selected program or content to this computer.
- **Refresh** with `dk marketplace update ALIAS` to fetch a new catalog.
  **Update** with `dk plugin update ALIAS/ID` to change the executable.
- **Sync** with `dk agent sync skill/brief` to update an existing selection.
  A new item in the source stays unselected.
- **Pin** records a release for the environment. A **rollback** restores
  a retained executable and leaves its data in place.
- **Remove** has a specific target. Removing a marketplace leaves its
  installed plugins available. Removing a skill from one client keeps
  both the source and the other clients' copies.

See [plugin updates and pins](marketplaces.md#refresh-update-and-roll-back)
and [updating dk itself](self-update.md).
