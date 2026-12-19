# Choose a plugin interface

[한국어](plugin-interface.ko.md) · [Documentation](README.md)

Choose an interface for each caller. A person signing in needs a
terminal. An assistant listing notes needs structured results and a way
to confirm a write. An editor can use both interfaces in one plugin.

| Need | Interface | Result |
| --- | --- | --- |
| Interactive prompt, login or full-screen UI | `dk NAME ARGS...` | Native terminal, streams and exit code |
| Prepare an external terminal | `plugin.run` | A checked argument vector for a separate process |
| Return structured data or review a write | [`plugin.call`](plugin-commands.md) | One typed result or change plan |
| Manage individual items and their dependencies | [`resource.*`](resource-managers.md) | Offers, selections, ownership and plans |
| Run an eligible action repeatedly | [`schedule.*`](schedule.md) | Job settings and explicit approval per machine |

Before you call a plugin, check the methods and modes in the host's
[`hello` response](connect.md). Then use `plugin.list` to see what the
installed release supports. Both lookups read metadata. They can succeed
even if a client is missing or a download has disappeared.

If a structured call fails, show the error. Launching the terminal
command would require a separate decision by the user.

## Keep the caller in control

An external client talks to `dk connect` over its own stream. Keep terminal
input out of that stream. The host checks the current machine, requested
action, installed release and active dependencies before dispatch. The
plugin handles its application state, credentials and service-specific
authorization. The host does not log in on the plugin's behalf.

An ordinary command can call declared direct providers through
`DK_EXECUTABLE`. The host guards the call path and provider identity.
Avoid recursion, undeclared calls and nested management requests.
`DK_CALL_PATH` is protocol state. Never treat an environment marker as
a sandbox or a credential.

## Trust and recovery

Installing an executable gives it access to the current user's resources
when run. Review both the publisher and what a command will do. Digest
checks detect changed bytes. A plugin still needs to validate its inputs,
preserve unrelated state and limit its own side effects.

A concurrent update or dependency change can invalidate a plan. Inspect
the new state and ask for a fresh review. After a timeout, check whether the
destination already received the change before retrying. Group
multi-machine results by host and isolate retries to the failed selection.
Keep approvals, credentials and local paths on their original machine.

See [the dependency contract](dependencies/contract.md) for the checks
around activation, nested execution and recovery.
