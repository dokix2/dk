# Structured plugin commands

[한국어](plugin-commands.ko.md) · [Documentation](README.md)

Suppose an assistant can check a notes app and add a note. “What's
the status?” should return a result immediately. “Add a note called
Design review” should show the title and wait for approval. Both calls
go through `dk plugin call` or [`plugin.call` over RPC](connect.md).
Declare which actions read and which ones need review.

## Declare and discover

This fragment of a [schema 4 manifest](../schemas/plugin.v4.schema.json)
declares both actions for a fictional `notes` plugin.

```json
{
  "schema": 4,
  "protocol": 1,
  "requires_plugins": [],
  "capabilities": {
    "commands": {
      "version": 1,
      "actions": {"status": "read", "note.add": "review"}
    }
  }
}
```

- Declare 1–64 actions. Use up to 63 characters. Each dot-separated
  segment starts with a lowercase letter and can include lowercase letters,
  digits and underscores.
- Use `read` for a query. Document any remote access. Use `review` for
  writes, sends, deletion, charges and mixed operations.
- Check the host's `hello` response for `plugin.call`. Check `plugin.list`
  or `dk plugin list --json` for the installed command version and actions.
  A cached marketplace may offer a different release.
- A [resource manager](resource-managers.md) also declares
  `capabilities.management.version = 1` and reserves management verbs.
  An optional `scheduled_jobs` map refers to actions in the same declaration.
  A [schedule](schedule.md) requires a separate recurring approval.

## Read and plan

```sh
dk plugin call notes status --json
dk plugin call notes note.add --input '{"title":"Design review"}' --json
```

The equivalent application requests are one JSON object per line.

```jsonl
{"jsonrpc":"2.0","id":1,"method":"plugin.call","params":{"name":"notes","action":"status"}}
{"jsonrpc":"2.0","id":2,"method":"plugin.call","params":{"name":"notes","action":"note.add","input":{"title":"Design review"}}}
```

`status` returns a result. The first `note.add` call returns a plan and
must leave the notes unchanged. Check `stage`, `state`, `data` and
`can_apply`. If you approve, set `PLAN_ID` to the returned `plan_id`.
Repeat the same request through one interface.

```sh
dk plugin call notes note.add --input '{"title":"Design review"}' \
  --yes --plan-id "$PLAN_ID" --json
```

An RPC approval adds `approved: true` and `plan_id` to the same parameters.
The plan binds the host version and path, release, selected providers,
action, normalized input and review. dk reruns planning before apply.
The plugin must still check the destination and revision at the point of
use. A plan ID identifies reviewed content. It may recur for identical
requests and cannot provide exactly-once delivery.

## Implement the process interface

For [command protocol v1](../protocol/commandv1/contract.go) dk launches
the verified executable with `--dk-command-v1`. Read one JSON object on
stdin and write a single response on stdout. Keep diagnostics separate.
Each line below illustrates a different invocation.

```jsonl
{"schema":1,"name":"notes","action":"status","stage":"read","input":{}}
{"schema":1,"name":"notes","action":"note.add","stage":"plan","input":{"title":"Design review"}}
{"schema":1,"name":"notes","action":"note.add","stage":"apply","input":{"title":"Design review"},"review":{"title":"Design review","revision":7}}
```

Send a UTF-8 object of up to 1 MiB. Keys must match `^[a-z][a-z0-9_]*$`.
dk and the SDK reject inputs with duplicate keys, null values or more
than ten levels of nesting. A review must be repeatable and fit within
64 KiB. The complete response can be up to 32 MiB.

Echo the requested name, action and stage. For instance, this plan adds
the store revision to the title. If the revision changes before the
write, the plugin must detect it.

```json
{"schema":1,"name":"notes","action":"note.add","stage":"plan","state":"ok","data":{"title":"Design review","revision":7},"error":null}
```

| State | Exit | Handling |
| --- | --- | --- |
| `ok` | 0 | Return a data object. A successful plan still needs approval. |
| `failed` | 1–3 | Explain the failure using a stable code and safe message. For `plan_changed`, re-plan. |
| `partial` | 1–3 | Describe completed work. Retry only the remaining scope after review. |
| `unknown` | 1–3 | Reconcile external state before attempting another change. |

Keep secrets out of inputs, previews, results and logs. Use a destination
revision or a conditional write for mutable stores. Test invalid inputs,
stale approvals, duplicate requests and malformed responses.

[Wire schema](../schemas/command.v1.schema.json) ·
[Go example](https://github.com/dokix2/dk-plugins/tree/main/examples/greeter) ·
[Integration checks](plugin-integration.md)
