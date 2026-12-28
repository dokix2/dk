# Integrate with dk over JSON-RPC

[한국어](connect.ko.md) · [Documentation](README.md)

Use `dk connect` when an editor or coding assistant needs structured
results. A client can display the proposed changes, keep the plan ID and
send it back after the user confirms. To check what the installed host
can do, start with `hello`. It works even on an unconfigured machine.

```sh
dk connect --request '{"jsonrpc":"2.0","id":1,"method":"hello"}'
```

Look in `result` for `schema`, `version`, `methods` and `modes`. A client can
use `modes` to decide whether to show a result, ask for approval or open
a terminal.

For several calls, run `dk connect` as a child process. Write one UTF-8
[JSON-RPC 2.0](https://www.jsonrpc.org/specification) message per line to
stdin. Read one response or batch per line from stdout. Each host reads
its own configuration and checks its own installations.

To see why each response matters, run `./dk connect < examples/connect.jsonl`
from a local build with an empty home. The second request, `machine.list`,
returns `environment: "unbound"`. The third, `setup.choices`, returns
`error.data: "unavailable"`. The remaining queries still run. Check each
response's `result` or `error` even if the process exits with code 0.

## Transport

- Limit each input line to 1 MiB and each batch to 32 requests. Requests run
  in order without a shared transaction. Responses can exceed the input size.
- Supply a string or signed 64-bit integer `id`. Notifications without IDs are
  ignored. Use a named `params` object or omit empty parameters. Avoid null
  values, duplicate keys and unknown fields.
- Close stdin to finish outstanding work and wait for the process to exit. A
  termination signal requests cancellation. If output fails, the server stops
  starting new work. Read back the actual state after a connection drops.
- Use argument arrays for `--request`. Keep secrets out of process arguments.
  The service runs with the user's privileges and belongs on local pipes.

Use the [message schema](../schemas/connect.v1.schema.json) for framing and the
[registry](../internal/rpcapi/registry.go) for dispatch.

## Review and approval

| Mode | Client behavior |
| --- | --- |
| `read` | Display the result. Discovery can contact requested hosts and providers. Some reads return a plan. |
| `review` | Call once without approval. For a requested change, repeat the input with `approved: true` and the reviewed `plan_id`. |
| `apply` | Supply the inputs reviewed by the paired plan method, plus both approval fields. |
| `terminal` | Check the returned `mode` and `argv`. With permission, launch a separate terminal using the same trusted dk binary. |

The plan ID detects changes. The client must ask for consent and show
the plan again if it changes. Select machine names from `env.machines`
and item IDs from `setup.choices`.

```jsonl
{"jsonrpc":"2.0","id":1,"method":"env.machines"}
{"jsonrpc":"2.0","id":2,"method":"setup.choices"}
{"jsonrpc":"2.0","id":3,"method":"env.plan","params":{"machines":["laptop"],"items":["tool:node"]}}
```

Inspect `items` for dependencies, conflicts and versions to retire.
For multiple computers, inspect each entry in `results`. Offer to apply
only when `can_apply` is true. Replace `REVIEWED_PLAN_ID` with the
top-level plan ID the user approved.

```json
{"jsonrpc":"2.0","id":4,"method":"env.apply","params":{"machines":["laptop"],"items":["tool:node"],"approved":true,"plan_id":"REVIEWED_PLAN_ID"}}
```

## Command reference

`?` marks an optional field. `[]` denotes an array. Keep output flags such
as `--json` on the CLI. The [registry test](../internal/rpcapi/registry_test.go)
checks both guides against the host and schema, then compares the command
and parameter names across languages.

The RPC methods `env.init` and `env.bind` always start with review. Their
[CLI counterparts](concepts.md#preview-approve-and-apply) need `--preview`
to avoid an immediate write.

| CLI | RPC method | Mode | Inputs and result |
| --- | --- | --- | --- |
| `version` | `hello` | read | Discover schema, version, methods and modes. |
| `inspect`, `inspect bootstrap`, `inspect node` | `inspect` | read | `subject?`, `ssh[]?`, `check_github?`. SSH targets require a diagnostic subject. |
| `core status` | `core.status` | read | `tool?` |
| `core outdated` | `core.outdated` | read | `tool?` |
| `core update` | `core.update` | review | `tool?`, `version?` |
| `core uninstall-self` | `core.uninstall_self` | review | Remove the installed host after checking dependents. |
| `core update-self` | `core.update_self` | review | `from?`, `version?`, `sha256?`. See [self-update](self-update.md). |
| `core install-self` | `core.install_self` | review | Install this build. Reconnect after replacement. |
| `core shellenv` | `core.shellenv` | read | Returns a shell `script` for review. |
| `env init` | `env.init` | review | `directory`, `machine` |
| `env bind` | `env.bind` | review | `directory`, `machine`, `environment?`, `replace?` |
| `env show` | `env.show` | read | `expect_machine?` |
| `env machines` | `env.machines` | read | List only environment targets without connecting to them. |
| `machine list` | `machine.list` | read | List all known machines, including locally registered SSH destinations. |
| `machine status` | `machine.status` | read | `name` or `all: true`. The default checks the current host. |
| `machine add` | `machine.add` | review | `name`, `host?`, `user?`, `port?`, `replace?` |
| `machine remove` | `machine.remove` | review | `name`. Check `retained_by` if the name stays visible. |
| `provision` | `machine.provision` | review | `machine`, `bundle`. Transfer explicitly identified files to one host. |
| `env outdated` | `env.outdated` | read | `tool?` |
| `env choices` | `setup.choices` | read | Read `local`, `revision` and each machine's available `items`. |
| `setup --core` or `setup --from` | `setup.plan` | read | Choose core tools or a source. See [setup scopes](#setup-scopes). |
| `setup --yes --plan-id ID` | `setup.apply` | apply | Use the reviewed setup parameters. |
| `status` | `env.status` | read | Supply environment targets and scope. |
| `plan` | `env.plan` | read | Review changes for the supplied targets and scope. Selecting `tool:npm:NAME` includes `tool:node`. |
| `setup --yes --plan-id` | `env.apply` | apply | Use the reviewed targets and scope. |
| `marketplace list` | `marketplace.list` | read | List saved catalogs. |
| `marketplace add` | `marketplace.add` | review | `alias`, `source` |
| `marketplace update` | `marketplace.update` | review | `alias` or `all: true` |
| `marketplace remove` | `marketplace.remove` | review | `alias` |
| `marketplace validate` | `marketplace.validate` | read | `path?`, `local?` |
| `marketplace build` | `marketplace.build` | read | `name`, `files[]`, `local?`. Returns a catalog. |
| `plugin search` | `marketplace.search` | read | `query?`, `marketplace?`. Searches saved catalogs. |
| `plugin info` | `plugin.info` | read | `name`. Returns the catalog entry. |
| `schedule edit ID` | `schedule.edit` | review | `name`, `every` or `at[]` with optional `timezone`. |
| `schedule enable ID` | `schedule.enable` | review | `name`. Review recurring effects and registration files. |
| `schedule disable ID` | `schedule.disable` | review | `name`. Revoke approval and remove verified registrations. |
| `schedule list` | `schedule.list` | read | `live?`. Include OS observations when requested. |
| `schedule show NAME` | `schedule.show` | read | `name`, `live?`. Accepts a job ID, label or filename. |
| `service list` | `service.list` | read | List managed services and live states. |
| `service status NAME` | `service.status` | read | `name`. Include the command and last exit. |
| `service logs NAME` | `service.logs` | read | `name`, `lines?`. Read the tail of each log. |
| `service discover` | `service.discover` | read | List user LaunchAgents on macOS. |
| `service add NAME --cwd /DIR -- /PROGRAM [ARGS...]` | `service.add` | review | `name`, `cwd`, `argv[]`, `restart?`. Save stopped with login startup off. |
| `service import LABEL --name NAME` | `service.import` | review | `label`, `name`. Adopt one LaunchAgent in place. |
| `service enable NAME` | `service.enable` | review | `name`. Start at login. |
| `service disable NAME` | `service.disable` | review | `name`. Clear login startup. |
| `service start NAME` | `service.start` | review | `name`. Start in this session. |
| `service stop NAME` | `service.stop` | review | `name`. Stop supervision for this session. |
| `service restart NAME` | `service.restart` | review | `name`. Restart or start now. |
| `service remove NAME` | `service.remove` | review | `name`. Unregister a stopped service. Preserve imported files. |
| `plugin list` | `plugin.list` | read | List installed plugins with origins. |
| `plugin call ID ACTION` | `plugin.call` | review | `name`, `action`, `input?`. Read actions return directly. |
| `plugin why` | `plugin.why` | read | `name`. Return use paths and version constraints. |
| `feature list` | `feature.list` | read | Inspect versions, executable paths and state. |
| `plugin outdated` | `plugin.outdated` | read | Compare installed versions with locally saved catalogs. |
| `plugin validate` | `plugin.validate` | read | `path?`, `local?` |
| `plugin install` | `plugin.install` | review | `name`, `enabled_optional[]?`, `sources[]?` |
| `plugin update` | `plugin.update` | review | `name`, `enabled_optional[]?`, `sources[]?` |
| `plugin pin` | `plugin.pin` | review | `name`, `directory?`. Write a portable pin to the environment tree. |
| `plugin unpin` | `plugin.unpin` | review | `name`, `directory?` |
| `plugin rollback`, `feature rollback` | `plugin.rollback` | review | `name`. Select the previous installed version. |
| `plugin remove`, `feature remove` | `plugin.remove` | review | `name`. Preserve plugin-owned configuration and data. |
| `env exec TOOL` | `env.exec` | terminal | `name`, `args[]?` |
| `dk NAME` | `plugin.run` | terminal | `name`, `args[]?` |
| `NAME market list` | `resource.markets` | read | `manager` |
| `NAME list` | `resource.list` | read | `manager`, `from?`, `path?`, `query?` |
| `NAME status` | `resource.status` | read | `manager`, `item?`, `targets[]?` |
| `NAME install / sync / remove / market add / market remove` | `resource.plan` | read | `manager`, `action` and the inputs for the selected operation. |
| `NAME … --yes --plan-id ID` | `resource.apply` | apply | Repeat the reviewed resource request with approval. |

## Setup scopes

- For `setup.plan`, select `core: true` or `from`. Add `github` if needed.
  With a source you can specify `as`, `environment`, `replace`, `revision`,
  `with[]` or `only`. A result of `environment_pending` means only the
  prerequisites were considered. Re-plan the environment separately.
- For `env.plan`, provide a nonempty `machines` array and one of `items`,
  `base: true`, `feature` or `only: true`. Use `with` to extend `base` or
  specify the choices required by `only`. A `revision` fixes the Git input.
  `machine.list` also includes addresses outside the environment's scope.
- A single `app:…` choice can add CLI packages. Review their separate
  rows. Repeating the choice keeps working installations.
- For `plugin.install` and `plugin.update`, omit `enabled_optional` to retain
  the selection or pass an empty list to clear it. Choose a provider with
  `"sources":[{"id":"index","marketplace":"team"}]`. Inspect dependency paths
  with `plugin.why`.
- For `machine.provision`, the bundle contains `platform` and a `dk` or `mise`
  object with an absolute `path` and `sha256`. The sender verifies the bytes
  again before transfer. Use Homebrew for mise on macOS.

## Plugins and managed content

`plugin.list` exposes the capabilities of installed programs. To call a
structured action, use the [command contract](plugin-commands.md). A valid
response can describe a failed operation. Check `stage`, `state`, `data`,
`error` and `exit_code`.

```json
{"jsonrpc":"2.0","id":7,"method":"plugin.call","params":{"name":"notes","action":"status","input":{}}}
```

For a [resource manager](resource-managers.md), check for
`capabilities.management.version = 1` or the schema 3 declaration
`capabilities.resources = 1`. The next requests assume the
[agent plugin](agent.md) is installed and the content source is registered as
`writing`.

```jsonl
{"jsonrpc":"2.0","id":10,"method":"resource.markets","params":{"manager":"agent"}}
{"jsonrpc":"2.0","id":11,"method":"resource.list","params":{"manager":"agent","from":"writing"}}
{"jsonrpc":"2.0","id":12,"method":"resource.plan","params":{"manager":"agent","action":"install","from":"writing","item":"skill/brief","targets":["claude"]}}
```

Repeat the exact selection in `resource.apply` with approval after review.
Check for partial completion. Manager calls are reserved for external clients.
Plugins cannot nest them through a terminal command.

## Handling failures

JSON-RPC errors include parse failure (`-32700`), invalid request (`-32600`),
unknown method (`-32601`) and invalid input (`-32602`). For application errors
check `error.data`.

| Condition | Recovery |
| --- | --- |
| `unavailable`, `resource_source`, `mixed_market` | Check the binding, repository and content type. Keep executable catalogs and agent content separate. |
| `machine_conflict`, `machine_store` | Resolve duplicate SSH destinations or repair the existing inventory. Preserve the original file. |
| `plan_changed`, `busy`, `canceled` | Read current state and request a new plan when ready. |
| `plugin_call_denied`, `command_unsupported`, `command_contract`, `command_failed` | Check caller, installed capabilities, response shape and process exit code. |
| `service_missing`, `service_unsupported` | Check the [service](service.md) name, platform and original plist format. |
| `service_registration`, `service_state`, `service_logs` | Preserve the registry and original files. Check the login session, ownership and log paths. |
| `schedule_missing`, `schedule_ambiguous` | List jobs and choose the exact job ID. |
| `schedule_registration`, `schedule_state`, `schedule_host`, `schedule_in_use` | Check the [scheduler](schedule.md), host identity and existing grants. Preserve ownership records. |
| `resource_state`, `resource_contract` | Check the installed manager and its ownership records. Keep locally edited files. |
| `terminal_required` | Run the reviewed operation in an interactive local terminal. |

Even a successful response can report `state=partial`. Keep the known
results and list unavailable machines separately. If the reply was lost
during apply, check the current state before retrying.
