# Where to make a change

[한국어](change-guide.ko.md) · [Documentation](README.md)

First decide who should see the change. A Node.js version shared by a
team belongs in its environment repository. Instructions for a coding
assistant belong in [a skill](agent.md). Adding support for a new package
manager changes the host. Use the table to find the code and the
checks for each case.

| Goal | Start here | Check next |
| --- | --- | --- |
| Share supported tools or change defaults | [Environment template](environment.md) | Profiles, selectors and locks |
| Integrate a service or application | [Independent plugin](publishing.md) | Distribution, data ownership and rollback |
| Support another package manager or OS | [Core tool inventory](../internal/coretools) | [Adapters](../internal/adapters), ownership and path discovery |
| Add a management command or result field | [CLI](../internal/cli) and [RPC methods](../internal/rpcapi) | [Method table](connect.md), parity and approval |
| Add a catalog or asset source | [Provider](../internal/marketplace/source.go) or [Transport](../internal/features/transport.go) | Origin identity, credential scope, checksum and failures |
| Add machine selection or remote work | [Machine scopes](machines.md), [SSH](../internal/adapters/remote) | Local versus managed targets, authorization per host and partial results |
| Alter resource ownership | [Manager operations](resource-managers.md) | Recovery after interruption and exact fragment checks |
| Change recurring jobs | [Lifecycle](schedule-lifecycle.md) | [OS adapter](../internal/adapters/scheduler) and approval invalidation |
| Manage a supervised program | [Services](service.md) and [approval](../internal/service) | [OS registration](../internal/adapters/services), explicit stops and original files |

## Interface changes

1. Write down a request, its result type and the errors a caller can handle.
2. Implement validation and execution once in the package that owns the
   operation. Map CLI and RPC arguments to that code. Keep prompts on the
   terminal.
3. Update `hello`, both language versions of the [method table](connect.md)
   and the [schemas](../schemas) when the interface changes.
4. Test an identical plan through both paths. Compare the IDs, then change
   one input or target and verify that the old approval fails.

## Tool and provider changes

Decide the expected owner, path and platform before installation. Handle
missing binaries, broken links, multiple copies, version conflicts and an
already satisfactory installation. Check behavior when PATH differs
between login and remote sessions. Use the
[tool version source](../internal/environment/tool_updates.go) for candidate
lookup. Verify the owner and actual version after applying a change.

Keep discovery of a catalog separate from downloading an executable.
Validate metadata and origins in common code. Test malformed providers,
inaccessible assets and digest mismatches with a previously good install.
Do not silently switch publishers or bypass approval after a failure.

## Protocol changes

Change [wire declarations](../protocol), host validation and schema
examples together. Coordinate with the
[plugin SDK](https://github.com/dokix2/dk-plugins/tree/main/sdk) and
exercise both process boundaries. Document the minimum compatible host
and publisher. Keep target-specific data in the adapter. See
[plugin integration](plugin-integration.md) and [local verification](development.md).
