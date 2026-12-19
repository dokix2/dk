# Local examples

[한국어](README.ko.md) · [Documentation](../../docs/README.md)

Use these two POSIX shell programs to check a [catalog](marketplace.json)
and the arguments that reach a plugin. Keep the directory layout when
copying the files. Each manifest locates its program by a relative path.

After installation, try both commands below. If a client invokes `count`,
check that it passes `"one argument"` as one value. The result should be
the same as in a terminal.

| Program | Example invocation | Result |
| --- | --- | --- |
| [hello](hello/dk-hello) | `dk hello Ada` | `Hello, Ada!` |
| [count](count/dk-count) | `dk count "one argument" two` | `2` |

Use the [walkthrough](../../docs/marketplaces.md#local-walkthrough) to try
the marketplace under a temporary home. The [authoring guide](../../docs/publishing.md)
explains how to rebuild the catalog, replace local
paths with release assets and calculate new digests.
