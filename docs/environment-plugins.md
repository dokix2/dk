# Declare a program in an environment

[한국어](environment-plugins.ko.md) · [Documentation](README.md)

If a command belongs to one team, ship it with that team's Git
environment. In the example below, `dk plan hello` previews a shell
script from the same commit as `dk.toml`. The test installs it with
`dk setup hello --yes` in a temporary home.

For search, optional selections or distribution to other environments,
use a [marketplace](publishing.md).

## Try a direct declaration

Run the block from a dk checkout with Git, Go and a [supported version of
mise](core.md#version-policy) on PATH. Read the script and manifest first.
The example uses `--yes` inside a temporary home, creates a local Git
repository and removes it on exit.

```sh
(
  set -eu
  umask 077
  scratch="$(mktemp -d)"
  trap 'rm -rf -- "$scratch"' EXIT
  command -v mise >/dev/null
  go build -mod=readonly -trimpath -buildvcs=false -o "$scratch/dk" ./cmd/dk
  dk="$scratch/dk"
  platform="$(go env GOOS)-$(go env GOARCH)"
  export HOME="$scratch/home" TMPDIR="$scratch"
  export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
  unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_STATE_HOME XDG_CACHE_HOME
  unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY
  mkdir "$HOME"
  repo="$HOME/env"
  "$dk" env init --dir "$repo" --machine demo
  cd "$repo"
  mkdir -p features/hello
  program=features/hello/program
  cat > "$program" <<'PROGRAM'
#!/bin/sh
printf 'Hello, %s!\n' "$1"
PROGRAM
  if command -v sha256sum >/dev/null; then
    digest="$(sha256sum "$program" | cut -d' ' -f1)"
  else
    digest="$(shasum -a 256 "$program" | cut -d' ' -f1)"
  fi
  cat >> dk.toml <<'TOML'

[features.hello]
mode = "manage"
version = "1.0.0"
TOML
  cat > features/hello/manifest.json <<JSON
{
  "id": "hello",
  "version": "1.0.0",
  "protocol": 1,
  "platforms": {
    "$platform": {"source": "program", "sha256": "$digest"}
  }
}
JSON
  git add -- dk.toml mise.toml .gitignore features/hello
  git -c user.name=Example -c user.email=test@example.invalid \
      -c core.hooksPath=/dev/null -c commit.gpgsign=false commit -qm example
  "$dk" env bind --dir "$repo" --machine demo
  "$dk" plan hello
  "$dk" setup hello --yes
  "$dk" hello World
  "$dk" plan hello
  "$dk" feature remove hello --yes
)
```

The output includes `Hello, World!`. The second plan shows `noop` for the
installed command. This example uses a relative path for the asset.

## Installation rules

Set `mode` under `[features.ID]` in `dk.toml`.

| Mode | Effect | Other fields |
| --- | --- | --- |
| `manage` | Install the declared release. | Supply an exact `version`. `manifest` defaults to `features/ID/manifest.json`. An override must be a relative JSON path. |
| `observe` | Inspect the existing installation. | Omit `version` and `manifest`. |
| `ignore` | Exclude the command from this plan. | Omit `version` and `manifest`. |

- Choose supported platform keys and asset digests as in the
  [publisher guide](publishing.md). Relative paths start at the direct
  manifest's directory. HTTPS and GitHub release assets also work.
- Omit discovery metadata such as `description` and `keywords`. For plugin
  dependencies, add `schema: 2` and `requires_plugins` with `from` set to
  `marketplace`. A direct declaration has no marketplace of its own.
- For [structured actions](plugin-commands.md), use schema 4 and declare
  `capabilities.commands` and `requires_plugins`. Include
  `capabilities.management.version` only for a manager.
- Update the asset, manifest digest and version together. Preview
  `dk feature rollback ID` or `dk feature remove ID` to change the local
  executable. Check application data, schedules and environment declarations
  separately. The next setup can restore the configured version.
