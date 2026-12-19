# How agent connections work

[한국어](agent-architecture.ko.md) · [Documentation](README.md)

When you [connect one skill](agent.md) to two clients, dk keeps two
records. Updating the Codex copy should leave the Claude Code copy
untouched unless you selected both. For example, you can try a new version
of the [dk skill](https://github.com/dokix2/dk-plugins/blob/main/examples/dk-skill/README.md)
on one client first.

The [host](../internal/environment/resource_manager.go) records which
selection owns each location. The
[agent adapter](https://github.com/dokix2/dk-plugins/tree/main/plugins/agent/internal)
knows the format each client uses for skills, hooks and MCP entries.

## From a commit to one target

1. dk resolves the content source and optional subdirectory. For Git, it
   materializes regular files from one commit. Uncommitted working files
   are outside that snapshot. A request reuses its source result, including
   a failure.
2. The adapter returns offers or target-specific definitions. The
   [extended `brief` example](dependencies/skill.json) adds a wiki and an
   optional calendar at version `1.4.0`. Compare it with the [definition for
   Codex](dependencies/brief.json). The host checks
   providers and the selection. The adapter owns the opaque payload.
3. Each manager and key such as `agent` and `skill.brief.codex`
   has one owner. Different keys cannot claim the same location. The host
   checks active links and pending changes across targets.
4. `content_sha256` covers the published item, including its manifest and
   references. A target has its own expected projection, location and
   installed fragment stamp. The same item version must keep its content
   and requirements. The same target cannot silently change its projection
   at that version. Optional choices can change independently.
5. dk rebuilds the plan before writing. A changed commit or consumer can
   invalidate approval. The manager checks the current fragment again
   before replacing or removing it. Preserve unrelated settings and
   investigate location changes, unknown formats and local edits.

A source alias is a discovery aid. Removing the alias does not relinquish
ownership of an installed link. A newer publication triggers no automatic
downgrade, source switch or selection of extra clients.

## Target scope

These are the default locations written by the adapter. Check the actual
plan when client configuration directories are overridden.

| Client | Skills | Hooks | MCP |
| --- | --- | --- | --- |
| Claude Code | `~/.claude/skills/` | `~/.claude/settings.json` | `~/.claude.json` |
| Codex | `$CODEX_HOME/skills/` | `$CODEX_HOME/hooks.json` | `$CODEX_HOME/config.toml` |
| Antigravity | `~/.gemini/antigravity-cli/skills/` | `~/.gemini/config/hooks.json` | `~/.gemini/config/mcp_config.json` |

Codex uses a per-client compatibility path for skills. Antigravity uses
the CLI skill scope and shared app/CLI hooks and MCP settings. A client
may require reload or additional trust. HTTPS credential references are
supported for the Codex target only. Store the actual credential in the
client's own environment.

`CODEX_HOME` defaults to `~/.codex`. Claude Code can use `CLAUDE_CONFIG_DIR`
for skills and hooks. If that changes the default directory, dk refuses MCP
edits with `custom_claude_mcp_path` because `~/.claude.json` sits outside it.
For a custom directory, use an absolute path inside your home, outside
`.agents`, `.gemini`, `.claude` and `.codex`.

For Codex and Antigravity, an existing skill of the same name in
`~/.agents/skills` blocks installation with `other_skill_root`.
Antigravity also checks `~/.gemini/skills` and `~/.gemini/config/skills`.

## Calls after installation

[Hooks](dependencies/hook.json) and [local MCP servers](dependencies/mcp.json)
use a declared provider and fixed arguments. dk installs a managed launch
reference so a future invocation can check the active link, executable,
provider, version and path again. Pending changes block an unsafe launch.
A [remote MCP example](dependencies/mcp-remote.json) uses an HTTPS address
and a credential name. Never embed the credential in the source.

[Content schema](dependencies/agent-market.schema.json) ·
[Item schemas](dependencies/agent-item.schema.json) ·
[Manager lifecycle](resource-managers.md) · [Recovery scenarios](dependencies/cases.md)
