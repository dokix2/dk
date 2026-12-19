# Create a plugin marketplace

[한국어](publishing.ko.md) · [Documentation](README.md)

To distribute a new command, put `marketplace.json` at the root of
a Git repository. Each entry points to an executable for each supported
platform. You can keep source code and build scripts elsewhere. Skills,
hooks and MCP connections use a [content repository](agent.md).

To try it with a coding assistant, give it this request from a dk checkout.

```text
Follow the local catalog example in this guide.
https://raw.githubusercontent.com/dokix2/dk/main/docs/publishing.md
Build the sample marketplace in a temporary directory, compare it
with the checked-in catalog and explain any differences. Keep all
files local. Do not publish a release.
```

## Build a local catalog

Start at the root of a dk checkout.
[Build `./dk`](../README.md#try-a-local-example-from-source),
then open [examples/marketplace](../examples/marketplace). You'll rebuild
the catalog from the manifests next to the two shell programs and compare
it with the checked-in file.

```text
marketplace.json
hello/
  dk-hello
  plugin.json
count/
  dk-count
  plugin.json
```

1. Open [dk-hello](../examples/marketplace/hello/dk-hello). Run
   `examples/marketplace/hello/dk-hello Ada`. It should print `Hello, Ada!`.
2. Calculate the SHA-256 of the exact file with
   `shasum -a 256 examples/marketplace/hello/dk-hello` on macOS or
   `sha256sum examples/marketplace/hello/dk-hello` on Linux. Compare it with
   [plugin.json](../examples/marketplace/hello/plugin.json).
3. Validate both manifests and rebuild the catalog in a temporary directory.

```sh
(
  set -eu
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  cp -R examples/marketplace "$work/market"
  ./dk plugin validate "$work/market/hello/plugin.json" --local
  ./dk plugin validate "$work/market/count/plugin.json" --local
  ./dk marketplace build --local --name 'Local examples' \
    "$work"/market/*/plugin.json > "$work/market/marketplace.json"
  ./dk marketplace validate "$work/market" --local
  cmp "$work/market/marketplace.json" examples/marketplace/marketplace.json
)
```

`cmp` is silent on success. Complete the
[local installation](marketplaces.md#local-walkthrough).
Run `./scripts/check-examples.sh "$PWD/dk"` to try an update and rollback.
The check edits a temporary copy of `hello`, changes its version and hashes,
refreshes the catalog, updates the executable and restores the old version.

## Turn the example into your own command

Copy the `hello/` directory into your project. Replace `hello` in the
command ID, file name, help and version output. Make the file executable
and update `plugin.json`. Use paths relative to the final catalog, even
if you keep the manifests in subdirectories.

Keep only the platforms you can test. If the exact same script runs on
two platforms, its digest is the same for both. Hash each distinct binary
separately.

| Field | Requirements |
| --- | --- |
| `schema` | `1` for a terminal command, `2` for plugin dependencies, `3` for resource management, `4` for structured commands and optional management |
| `id` | Start with a lowercase ASCII letter. Use up to 63 lowercase letters, digits and hyphens. Avoid [reserved IDs](../schemas/plugin.v1.schema.json). |
| `version` | One full semantic version, optionally prefixed with `v`, at most 100 characters |
| `protocol` | `1` for the executable interface |
| `description` and `keywords` | A single-line description of 1–200 characters. Up to 16 distinct keywords of 1–40 characters each. |
| `platforms` | Map OS and CPU to `source` and `sha256`. Supported keys are `darwin-arm64`, `darwin-amd64`, `linux-arm64` and `linux-amd64`. |
| `requires` and `requires_plugins` | [Dependencies](dependencies.md) required for installation or execution. Supply the plugin array when required by the schema. |
| `capabilities` | Declare supported actions and management according to the [schema](../schemas/plugin.v4.schema.json). |

The host passes terminal arguments, working directory, streams and exit
status through to the executable. Package a single file up to 512 MiB.
Use a shebang for scripts and document the required interpreter. Compile
native code before distributing it. Installation has no unpacking step,
custom shell commands or install hooks. A program owns its login, data
and compatibility across upgrades.

For another plugin, declare the dependency and use `"$DK_EXECUTABLE"` with
the command ID and arguments. Check optional IDs individually as shown in
[message](../examples/dependencies/message/dk-message). For typed JSON,
approval and scheduled actions see [commands](plugin-commands.md). For a complete
Go example see the
[SDK tutorial](https://github.com/dokix2/dk-plugins/blob/main/sdk/README.md).

## Publish a remote catalog

1. Build and test the executable on each target. Assign a unique release
   version. Keep older asset URLs usable for existing pins and rollbacks.
2. Upload the files to a location your users can read. Use
   `github-release:owner/repo/hello-v1.0.0/dk-hello_linux_arm64` for an
   exact release asset or an HTTPS file URL without credentials, query or
   fragment. Relative paths are for local catalogs only.
3. Download each asset independently. Set its digest to the 64 lowercase
   hexadecimal characters of the full file's SHA-256. Check the license,
   notices and permissions for redistributed files.
4. Validate your manifests and generate the root catalog without `--local`.
   For example, run these commands in a clean staging directory containing
   the updated `hello/plugin.json` and a new output path.

```sh
dk plugin validate hello/plugin.json
dk marketplace build --name "Example tools" hello/plugin.json > marketplace.json
dk marketplace validate marketplace.json
```

Review the diff and submit the new catalog to your marketplace repository.
If it uses pull requests, merge the reviewed catalog into the default
branch. Test registration and installation under a temporary home before
sharing the address. Existing users can preview `dk marketplace update ALIAS`.

### Catalog limits and version changes

The builder prints JSON to stdout. Write to a new file so a failed build
can't truncate the working catalog. Keep a copy of the last good catalog
until validation passes.

A UTF-8 catalog can contain up to 512 unique plugin IDs in 1 MiB. Give it
a name of 1–80 characters. dk rejects duplicate keys, unknown fields,
null values and control characters. Use the [JSON schemas](../schemas)
in an editor and the CLI for semantic checks. Download and test the assets
separately.

Keep one current version per ID. Bump the version when a file, URL,
platform or runtime requirement changes. Build metadata alone won't
increase version precedence. You can correct a description or keyword
without replacing the release.
