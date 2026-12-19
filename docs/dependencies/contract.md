# Dependency and ownership contract

[한국어](contract.ko.md) · [Documentation](../README.md)

Two plugins may depend on the same program. Before updating it, dk
checks which releases satisfy both callers on this computer and whether
the switch can keep them working. Start with the [worked example](../dependencies.md)
if you want to see a plan. The rules below explain how dk chooses a release.

The [dependency graph](../../internal/dependencies/graph.go) tracks the
approved origin for each dependency. A release has a command ID, version,
origin and executable requirements. The marketplace alias is a display
name. A catalog entry alone gives no evidence of an installation.

## Declare providers

Use `requires` for tools such as Node.js and `requires_plugins` for dk
commands. This optional dependency lets a program use `renderer` from its
own marketplace. Version `1.2.0` qualifies, but `2.0.0` does not.

```json
{"id":"renderer","from":"self","min":"1.2.0","before":"2.0.0","optional":true}
```

- Give each requirement an `id` and `from`. `self` means the program's own
  distribution market. A direct environment
  manifest and an item use `marketplace` for a separately resolved provider.
- Use `exact` for a single version. For a range, use both `min` (inclusive)
  and `before` (exclusive) and omit `exact`.
  Use full release versions for ranges and keep the upper bound higher.
- Required and enabled optional edges constrain the result. A disabled
  optional provider must remain unavailable to that caller even when an
  unrelated caller has it installed. Omitted selections preserve earlier
  choices where possible. An explicit empty selection clears them.

See the [requirement schema](../../schemas/plugin-requirements.v2.schema.json)
and [resource definition](../../schemas/resource.v1.schema.json).

## Resolve one change

1. Read the verified current state, pending ownership records, policies,
   pins and cached releases. Include active callers outside the request.
2. Replace the requested edges in a proposed snapshot. Check the source
   required by existing installations, pins, selected callers and any
   explicit source choice. One ID cannot span incompatible origins.
3. Intersect every active version constraint. An exact version must belong
   to the intersection. Keep a compatible read-only provider unchanged.
4. Honor an explicit target when allowed by policy and pins. Otherwise
   use the environment pin, a compatible installed release or the version in
   the saved catalog, in that order. An explicit update can prefer the new
   version for that plugin. dk never refreshes catalogs in the background.
5. Recompute transitive requirements if a selected release changes. Drop
   constraints from replaced versions. Refuse cycles, implicit downgrades,
   conflicting metadata or a change with no safe intermediate ordering.
6. Show affected consumers, versions, sources and operations. Approval
   covers this plan only. Under lock, rebuild the plan against current
   state before writing.

The [resolver](../../internal/dependencies/plan.go) considers the available
candidates. It does not search historical releases. If no version fits,
refresh the catalog or plan the change in stages.

| Result | Suggested inspection |
| --- | --- |
| `dependency_in_use` | Run `dk plugin why ID` before detaching consumers. |
| `dependency_unavailable` | Check the provider, platform and catalog. |
| `source_required` | Select an eligible source using `--source ID=ALIAS`. |
| `plugin_source_conflict` | Check existing ownership and pin origins. |
| `dependency_version_conflict`, `downgrade_required` | Compare ranges, exact pins and the active version. |
| `plugin_release_conflict` | Verify the asset and execution metadata associated with this version. |
| `dependency_policy_conflict` | Review the environment's management mode. |
| `dependency_cycle`, `transition_required` | Change the graph or stage smaller compatible changes. |
| `dependency_state_unknown` | Recover missing or unreadable state before proceeding. |

## Record the active release

The [execution record](../../internal/environment/execution.go) binds the
executable, digest, selected providers, tool paths, optional features and
capabilities for a version. Switching or rolling back a binary checks
the corresponding record. Removing a program leaves independently installed
providers in place.

A [resource link](../../protocol/resourcev1/contract.go) identifies one
manager, item and target. A [sample definition](brief.json) shows
the content hash, enabled options and manager-specific payload. The
[host model](../../internal/resources/model.go) checks common fields.
The manager owns the meaning of the payload and the exact client fragment.

## Apply and recover

The [manager](../resource-managers.md#manager-operations) implements five
operations. dk asks it to `describe` the selection, `inspect` the target
and `prepare` a change. Before `activate` or `detach` writes anything,
dk records the pending work and protects both the old dependencies and
the proposed ones. After the write, dk calls `inspect` again.

| What the second inspection finds | What to record |
| --- | --- |
| The target matches the expected result. | Confirm the new state. |
| The old state is intact. | Cancel the transition without reporting a successful change. |
| Neither state can be verified. | Keep the pending record. Status can report `recovery_required`. |

Resolve an uncertain result before reviewing another change. Keep the
ownership record so dk can check which files it manages.

For an external hook or stdio server, pass a host-managed reference to
`dk plugin invoke`. The [launcher](../../internal/environment/resource_launch.go)
rechecks the active link and its providers before forwarding fixed arguments.
A changed, missing or pending link must not launch an arbitrary command.

## Multiple machines

A fleet request fixes its machine selection. Each target computes its own
plan from local sources, choices and state. Inspect each result after
partial success and re-plan affected targets only. Never transfer approval
records or credentials between hosts.

[Recovery cases](cases.md) · [CLI and RPC](../connect.md) ·
[Ownership tests](../../internal/cli/resource_test.go)
