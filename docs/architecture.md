# Architecture

[한국어](architecture.ko.md) · [Documentation](README.md)

When a coding assistant checks the Node.js version on a laptop, it can
run `dk plan` or send `env.plan` over [JSON-RPC](connect.md). Both paths
use the same planner. With the same inputs and machine state, they return
the same plan ID. Only the interface changes how the user sees the plan.

The CLI and JSON-RPC server share one executable. Plugins run as separate
programs. The host works without an assistant, marketplace, account or
machine inventory.

## Four layers

| Layer | Responsibility | Key code |
| --- | --- | --- |
| Interface | Parse arguments, validate request shape, select operations and format results. | [Entry point](../cmd/dk/main.go), [CLI](../internal/cli), [transport](../internal/rpc), [RPC methods](../internal/rpcapi) |
| Core | Compare desired and observed state. Decide ownership, dependencies, versions, approval scope and execution order. | [Environment](../internal/environment), [tools](../internal/coretools), [market](../internal/marketplace), [dependencies](../internal/dependencies), [schedules](../internal/schedule), [services](../internal/service) |
| Plugins | Implement application behavior, login, data formats, recovery and independent releases. | [Shell examples](../examples/marketplace), [Go plugins](https://github.com/dokix2/dk-plugins) |
| Infrastructure | Interact with the filesystem, package managers, subprocesses, SSH and OS services. | [Adapters](../internal/adapters), [paths](../internal/config), [platform](../internal/platform) |

The [runtime](../internal/app/runtime.go) assembles the dependencies. Use
small interfaces where the caller needs a replaceable implementation.
Adapters report what happened. Keep policy and approval decisions in the
shared host logic.

## Trace a request

```text
CLI or JSON-RPC
    → read a binding, explicit source or installed release
    → observe the target and resolve the affected dependencies
    → display the plan, fingerprints and any holds
    → on approval, compare current state with the reviewed conditions
    → perform allowed changes and record verified results
```

Each approval covers one operation. For instance, refreshing a catalog
can make a newer plugin available. Installing it changes the executable
and capabilities on this machine. Syncing content updates the selected
items. Enabling a schedule gives the OS permission to run the reviewed
action repeatedly. Check each operation's own state when recovering from
a failure.

## Names and boundaries

- **Tool** means a program used globally or required by another program,
  such as Node. A **plugin** adds a command under dk.
- **Feature** is the term dk uses for an executable in `[features.ID]`
  and `dk feature list`. A [direct declaration](environment-plugins.md)
  and a plugin installed from a marketplace share an execution protocol.
  `dk plugin list` also shows the active source and capabilities.
- A **machine** is a destination, a named **environment** selects a set
  of defaults and a **profile** supplies machine-specific overrides.
- A **resource** is a manager-owned link between an item and a target.
  A skill installed for three clients has three ownership records.
- Host and plugin releases have independent versions. A `schema` number
  describes a document. A `protocol` number describes invocation.

Keep shared settings in Git. Each machine retains its own observations,
plan IDs, execution records and credentials. See the [change guide](change-guide.md)
to locate the code for a specific change.
