# Use a plugin marketplace

[한국어](marketplaces.ko.md) · [Documentation](README.md)

If you want to share a skill, [install the agent plugin](agent.md).
For another command, start by finding the marketplace that publishes it.
An assistant can look it up and show you the source, version and
dependencies before you decide to install.

Registering a marketplace lets you search its catalog. Installing a
plugin adds an executable that runs with your permissions. Review how
the publisher distributes it. If you remove the marketplace later,
installed commands keep working.

## Local walkthrough

Try removing the marketplace while `hello` is still installed. Run this whole
block in a POSIX shell at the root of a dk checkout. It builds dk, uses
the [bundled marketplace](../examples/marketplace) under a temporary home
and cleans up on exit.

```sh
(
  set -eu
  tmp=$(mktemp -d)
  tmp=$(cd "$tmp" && pwd -P)
  trap 'rm -rf "$tmp"' EXIT
  go build -trimpath -buildvcs=false -o "$tmp/dk" ./cmd/dk
  export HOME="$tmp/home" TMPDIR="$tmp"
  unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME
  mkdir "$HOME"
  "$tmp/dk" marketplace validate examples/marketplace --local
  "$tmp/dk" marketplace add demo examples/marketplace --yes
  "$tmp/dk" plugin search --marketplace demo greeting
  "$tmp/dk" plugin install demo/hello --yes
  "$tmp/dk" hello World
  "$tmp/dk" marketplace remove demo --yes
  "$tmp/dk" hello --version
  "$tmp/dk" plugin remove hello --yes
)
```

Expect `Hello, World!` followed later by `hello 1.0.0`. Removing the
registration leaves the installed program available. Removing the program
leaves its own data and any environment pin intact. This example uses
`--yes` only for known local fixtures in the disposable home.

## Register and search

Replace `github:example/tools` and `notes` below with a repository
and plugin you trust. Start by checking the source under the local
alias `team`.

```sh
dk marketplace add team github:example/tools
```

To register it, repeat the command with `--yes --plan-id ID` and the ID
from this preview. Search the saved catalog and inspect the plugin.

```sh
dk marketplace list
dk plugin search
dk plugin search --marketplace team notes --json
dk plugin info team/notes
dk plugin install team/notes
```

The last command previews installation. Check the publisher, version
and affected commands. Repeat it with `--yes --plan-id ID` and the new ID.

Aliases are local. Search matches all supplied terms across the qualified
ID, marketplace name, description and keywords, ignoring case. Search
reads the cached catalogs. `dk search` and `dk marketplace search` offer
the same search. Use `team/notes` to disambiguate across marketplaces.

One installed ID belongs to one origin per user. An alias cannot overwrite
another address. A different origin, even a mirror using the same alias,
cannot take over an existing installation. Check dependencies and pins
before changing sources.

| Source | Catalog reader | Allowed assets |
| --- | --- | --- |
| `github:owner/repo` | `gh api` reads the default branch | GitHub releases or HTTPS |
| Git over SSH or HTTPS | Shallow Git fetch into temporary storage | GitHub releases or HTTPS |
| `git:/absolute/repository` | Committed local Git snapshot | GitHub releases or HTTPS |
| Directory or local JSON file | Direct local read | The preceding sources and relative paths |

A Git fetch can transfer other files in that commit. Registration does
not execute downloaded programs. Private GitHub assets require the local
GitHub CLI to read the release as well as the catalog. Regular Git uses
local SSH or Git credentials. Direct HTTPS assets must be readable without
credentials. Keep credentials out of manifests and environment repositories.

Registration and refresh previews can contact the source. Registering the
same alias and address again reuses the saved catalog. Refresh explicitly.
A failed refresh preserves the last working catalog.

## Choose dependencies

In a dk checkout, preview `dk marketplace add deps examples/dependencies`
and approve the registration. The [message example](../examples/dependencies/README.md)
uses `greet` to print a greeting. Compare the following install plans to
see how `mark` adds brackets.

```sh
dk plugin install deps/message
dk plugin install deps/message --optional mark
dk plugin install deps/message --no-optional
```

Approve one plan to try `dk message Ada`. Run `dk plugin why greet` to see
which installed plugin needs it.

An explicit list replaces the active set for that caller on this machine.
Omitting the choice preserves an existing selection. Other callers have
their own selections. Use `--source renderer=team` when an ambiguous
provider needs a decision. The option can repeat for different IDs.
See [dependency resolution](dependencies.md) for version and origin rules.

## Refresh, update and roll back

1. Preview `dk marketplace update team`. Approve with `--yes --plan-id ID`
   to refresh the catalog. The installed executable stays in place.
2. Run `dk plugin outdated`. Plugins that match the catalog are omitted.
3. To change the executable, preview `dk plugin update team/notes` and
   approve separately with the new ID.

If you need the previous version, preview `dk plugin rollback notes`.
Rollback requires a compatible release still on disk. It restores only
the program. Check data compatibility with the author before approving.

| Result from `outdated` | What to inspect |
| --- | --- |
| `update` | A newer candidate is in the catalog. |
| `pinned` or `setup` | Review the pin or apply the reviewed environment. |
| `environment_managed` | Check the environment policy for this ID. |
| `unsupported` | Check the platform map. |
| `newer_installed` or `release_conflict` | Check for an older catalog or a changed release with the same version. |
| `not_in_index` | Check the registered source and its catalog. |

## Portable pins

A pin records one release in your [environment repository](environment.md).
Preview the change from a machine with the catalog registered.

```sh
dk plugin pin team/notes --dir "$HOME/dev-environment"
```

After approval, inspect `plugins/notes.json`, including newly created files
that may be absent from `git diff`. Commit the reviewed pin and apply the
new environment revision on each machine. The pin includes the alias,
origin digest and full release metadata. Asset locations can disclose
repository names. Relative local assets cannot be pinned.

Pin all required providers to install without prior catalog registration.
Otherwise each missing provider needs a compatible installation or a
registered candidate. A machine needs registration to search a catalog.
Avoid declaring the same ID under root `features`. A machine profile can
set its feature mode to `ignore`.

Preview `dk plugin unpin notes --dir "$HOME/dev-environment"` to remove
only the pin. A local rollback with a pin still in place can be reversed
by the next setup.
