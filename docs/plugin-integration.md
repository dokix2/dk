# Verify a plugin integration

[한국어](plugin-integration.ko.md) · [Documentation](README.md)

Pick one user request and trace it through both the CLI and RPC.
For a write, check the preview, acceptance of the reviewed plan and
rejection after the target changes. Choose the other cases below to
match the integration.

Build dk from the checkout and run the [development checks](development.md).
Use a temporary home, local repositories, fake clients and stand-ins for
external services. Check both sides before publishing a host or plugin.

| Stage | Evidence |
| --- | --- |
| Declaration | The installed program exposes the expected modes and optional manager through `plugin.list`. An unknown action fails without terminal fallback. |
| CLI and RPC | Equivalent selections produce the same policy result and plan ID. A different action, input, host or release invalidates approval. |
| Distribution | Validate the local catalog. Check digests, unsupported platforms, stale candidates, failed replacements and rollback. |
| Dependencies | Cover enabled and disabled features, two consumers, conflicting origins and an update that cannot switch safely. |
| Managed content | Verify fresh install, no-op sync, updates, overlapping ownership, user edits, missing clients and per-target removal. |
| Recovery | Interrupt a write and inspect the ownership record. Reconcile each target before another attempt. Avoid duplicate external effects. |
| Schedules | Listing must not run the action. Use stand-in OS services to check approval, revalidation, interrupted registration and cleanup. |

## Host checks

Run `./scripts/verify.sh` after downloading modules. Focus on
[program installation](../internal/cli/marketplace_test.go),
[structured calls](../internal/cli/plugin_call_test.go),
[dependencies](../internal/cli/plugin_dependencies_test.go),
[manager operations](../internal/cli/resource_test.go) and
[scheduling](../internal/cli/schedule_integration_test.go).

## Cross-repository checks

Put the [matching dk-plugins checkout](https://github.com/dokix2/dk-plugins#test-locally)
beside dk. Follow its README to fetch modules, then run this from
`dk-plugins`.

```sh
./verify-local.sh ../dk
```

The verifier compares the SDK and host types, builds a local catalog,
runs integration tests and installs sample content for stand-in clients.

Before release, compare the candidate with a supported older installation
in a test environment. Document any incompatibility and what users need
to do. Publishing dk, publishing a plugin, refreshing a catalog and
applying a change to a machine each require their own steps.
