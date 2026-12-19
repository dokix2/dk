# Build a resource manager

[한국어](resource-managers.ko.md) · [Documentation](README.md)

When someone says “Update my Codex skill and leave Claude Code alone,”
the plugin needs to know which files belong to which client. A
**resource manager** tracks an item at a specific target, checks for
local edits and changes only the settings it owns. The [agent
adapter](agent-architecture.md) shows how one implementation handles
skills, hooks and MCP connections.

For a command that returns data or proposes a single write, start with
[structured commands](plugin-commands.md).

## Divide the work

| The host owns | The manager owns |
| --- | --- |
| Catalog access, snapshot selection and source identity | Content schema, item names and supported targets |
| Version selection, tool checks and provider installation | Per-item requirements, fixed launch arguments and review details |
| Approval, operation order, ownership records and recovery | Inspecting and updating the exact client fragment |
| Rechecking a managed launch | Client-specific formatting and readiness |

List program-wide requirements in the [distribution manifest](publishing.md).
Return item-specific requirements only when describing that selection.
For example, a notes skill can require a renderer without making the
renderer a prerequisite for installing the entire manager.

## Register the manager

A schema 4 program declares `capabilities.commands` and opts into
`capabilities.management.version = 1`. A schema 3 resource program can
declare `capabilities.resources = 1`. The host reserves `market`, `list`,
`status`, `install`, `sync`, `remove` and `resource` for registered managers.
Implement all five operations. Leave source authoring to the program's
ordinary commands.

## Manager operations

The [process adapter](../internal/environment/resource_manager.go) invokes
`resource v1 OP`. Exchange one bounded JSON request and response on the
standard streams. Keep diagnostics out of stdout. Use the
[wire contract](../protocol/resourcev1/contract.go) and
[manager schema](../schemas/resource-manager.v1.schema.json). Messages are
limited to 1 MiB. A catalog can return up to 512 items.

| Operation | Required behavior |
| --- | --- |
| `describe` | Read the source root. Return `offers` for discovery or `descriptions` for the exact requested choices. Return an explicit empty array for an empty list. |
| `inspect` | Observe a previous or desired link. Report the location, actual and expected fingerprints where available and any client readiness checks. |
| `prepare` | Examine the previous and desired fragments and change ID without writing client files. Return a `prepared` fingerprint specific to this operation. |
| `activate` | Require a desired link and the preparation fingerprint. Check conditions immediately before writing only the owned fragment. |
| `detach` | Use the previous link, change ID and preparation fingerprint to remove only the verified fragment. |

The host restricts the environment forwarded to manager invocations.
Do not assume access to ambient credentials. Use an external credential
reference for applications that support one.

## Verify a transition

Trace one change through [planning](../internal/environment/resource_plan.go),
[application](../internal/environment/resource_apply.go) and the
[store](../internal/environment/resource_store.go). The host records the
pending change before it calls `activate` or `detach`. It then calls
`inspect` again. A successful process exit alone cannot confirm that the
target changed. If neither the old nor the new state is verifiable, retain
both records for [recovery](dependencies/contract.md#apply-and-recover).

Exercise the [test manager](../internal/cli/testdata/manager/main.go) and
[process tests](../internal/cli/resource_test.go). For a Go implementation
see the [SDK](https://github.com/dokix2/dk-plugins/tree/main/sdk) and
[agent manager](https://github.com/dokix2/dk-plugins/tree/main/plugins/agent/internal/manager).
