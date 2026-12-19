# Plugin dependencies

[한국어](dependencies.ko.md) · [Documentation](README.md)

To find out why a plugin is still installed, run `dk plugin why ID`.
Look for programs and managed items, including skills on other clients,
that use it. Report those connections before proposing a removal. dk
checks each of them even when your plan covers just one item.

## Start with a program

[message](../examples/dependencies/message/plugin.json) requires `greet`
and can use `mark`. [Register the example catalog](marketplaces.md#choose-dependencies)
as `deps` under a temporary home. Preview this installation.

```sh
dk plugin install deps/message
```

Check the plan. To proceed, repeat it with `--yes --plan-id ID` using the
ID from the preview. `dk plugin why greet --json` should list `message`.

Now preview `dk plugin install deps/message --optional mark`. Approve with
the new ID. Try the [three greetings](../examples/dependencies) and
inspect `dk plugin why mark`. The `why` command reads local records. It
doesn't fetch the catalog or run the plugin.

To stop using `mark`, preview `dk plugin install deps/message --no-optional`.
That choice affects only `message` on this machine. The provider can stay
installed after the last caller stops using it.

## Add a managed item

Suppose `brief` starts saving handoffs to a wiki in version `1.4.0`.
The [manifest](dependencies/skill.json) requires a fictional
`wiki` plugin from version `1.3.0` up to, but excluding, `2.0.0`.
`calendar` is optional. A user selecting the item for two targets would
create two consumers of the same compatible provider.

```text
skill.brief.claude  ─┐
                     ├── wiki >=1.3.0 and <2.0.0
skill.brief.codex   ─┘
```

Removing one target leaves the other requirement active. Editing unrelated
environment settings does not authorize removal of either link. Rollback
also checks the old release's requirements and every current consumer.
When an installed program is still needed, inspect `dk plugin why ID`
and change each caller deliberately.

Keep common tool policies and [pins](marketplaces.md#portable-pins) in the
environment repository. Keep item manifests in their content repository.
Select optional features and targets on each machine. Partial setup
preserves the constraints of consumers outside the selected scope.

[Resolution rules](dependencies/contract.md) ·
[Test scenarios](dependencies/cases.md) ·
[Manager implementation](resource-managers.md) ·
[CLI and RPC tests](../internal/cli/plugin_dependencies_test.go)
