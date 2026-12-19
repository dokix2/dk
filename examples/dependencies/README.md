# Required and optional plugins

[한국어](README.ko.md) · [Documentation](../../docs/README.md)

Why does one installation print `Hello, Ada!` and another
`[Hello, Ada!]`? [message](message/dk-message) always asks
[greet](greet/dk-greet) for the greeting. It adds brackets only when
you select [mark](mark/dk-mark) for `message`.

Compare the [dependency declaration](message/plugin.json) with the
`DK_ENABLED_OPTIONAL` check in the script. Installing `mark` for
another plugin leaves this greeting unchanged.

| Selection | Result of `dk message Ada` |
| --- | --- |
| First install without options | `Hello, Ada!` |
| `--optional mark` | `[Hello, Ada!]` |
| `--no-optional` | `Hello, Ada!` |

Follow the [dependency example](../../docs/marketplaces.md#choose-dependencies)
or use [the local check](../../scripts/check-examples.sh) to run all three
states in a temporary home. This directory uses local relative assets.
