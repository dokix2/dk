# Dependency test cases

[한국어](cases.ko.md) · [Documentation](../README.md)

For each [resolver](contract.md) case, record the working release,
propose one change and compare the result with the table. On failure,
run the original release again. For a [managed item](../resource-managers.md),
also compare the client's files and the ownership record. Work with
local sources and stand-ins for clients and providers.

## Version and source selection

| Given | Expected |
| --- | --- |
| Two consumers need `[1.1.0, 2.0.0)` and `[1.4.0, 3.0.0)`. | Keep a compatible installed `1.5.0`. Reject `2.0.0`. |
| A consumer needs exactly `1.3.0` and another needs at least `1.4.0`. | Expose the conflicting consumers without installing a new release. |
| The installed provider and the pin disagree on origin. | Stop before downloading a replacement. A matching display alias changes nothing. |
| Two marketplaces offer an unowned provider. | Request an explicit eligible source when the origin cannot be inferred. |
| An optional provider is installed for another caller. | Keep it unavailable to the caller that did not select it. |
| A replacement drops an old dependency. | Remove its obsolete constraint while protecting other users. |
| The final graph is valid but every intermediate switch would break an active caller. | Request a staged transition. Preserve the working state. |
| An update closes a cycle or reuses a version with a new asset. | Reject it before activation. |

## Resources and recovery

- Connect the [sample skill](skill.json) to Codex and Claude Code. Expect
  two consumers in `dk plugin why wiki`. Disconnect Codex. Claude Code
  should still work and dk should refuse to remove `wiki`.
- Reject changes to files or requirements at the same item version.
  Accept an unrelated commit only after checking the new plan. Preserve
  edits outside the owned fragment.
- Stop on a duplicate target location, unreadable record or missing client.
  An inspection alone must never repair or remove a file.
- Interrupt after preparing, writing and observing separately. Confirm a
  verified desired state, cancel an unchanged transition or preserve an
  ambiguous pending record. Never run through an unconfirmed reference.
- Check fixed arguments and provider identity at invocation. Reject a
  different executable, changed version, disabled option or recursive call.
- Apply a selected environment subset while preserving unselected pins,
  independent installations and selections on other machines. Simulate
  partial remote success and retry only unresolved work.

[Planner tests](../../internal/dependencies/plan_test.go) ·
[Invariants](../../internal/dependencies/invariants_test.go) ·
[CLI and RPC](../../internal/cli/plugin_dependencies_test.go) ·
[Fleet tests](../../internal/environment/resource_fleet_test.go)
