# Contributing to dk

[한국어](CONTRIBUTING.ko.md) · [Documentation](docs/README.md)

Show the smallest example that reproduces the issue. Include `dk version`,
the OS and CPU, what you expected and what happened. Replace real settings
with fictional data and remove credentials, personal paths and private
sources. Report sensitive issues [privately](SECURITY.md).

## Pull request checks

Work on a topic branch and open a pull request against `main`.
[CI](.github/workflows/ci.yml) runs on Linux and macOS when the pull
request opens, reopens or receives new commits. A newer run cancels the
previous run for that pull request. Check both results before merging.
CI skips pushes without an open PR and the merge itself.

## Before opening a pull request

1. Use the [change guide](docs/change-guide.md) to locate the owning layer.
   Keep the change focused. A new integration can often live in a
   [plugin](docs/publishing.md).
2. Add tests for the intended behavior, a repeated request and the relevant
   failure or recovery case. For management commands exercise both the CLI
   and [JSON-RPC](docs/connect.md).
3. Update the matching documentation, examples and schemas. For wire
   changes coordinate the [plugin SDK](https://github.com/dokix2/dk-plugins).
4. Run the [isolated checks](docs/development.md) with Git, Go 1.26 and a
   C compiler for race detection.

```sh
go mod download
./scripts/verify.sh
```

For installation, CI or packaging changes, also run the
[local release checks](docs/development.md#build-release-files).

Explain user-visible changes, the tests you ran and any platform you
could not check. Flag changes to paths, approval scope, persisted state
or compatibility. Never include your own environment repository or real
client settings in a test.

## Documentation

Keep the English guide and its sibling `*.ko.md` in sync. Link the two
languages at the top of each page. In Korean guides, use Korean headings
and link directly to `README.ko.md` when a directory has a guide.
Start at each README and follow section links and links to the other
repository. If readers will copy a code block into a new file, try the
instructions in a clean directory and check the resulting paths.

When changing the [setup request](README.md#set-up-with-a-coding-agent),
test the linked [assistant guide](docs/agent-setup.md) as a reader would.
A request to draft a file should end with a reviewable draft. A request
to install should end with a version check on the requested machine.

For coding assistants, see [AGENTS.md](AGENTS.md) and [CLAUDE.md](CLAUDE.md).

Contributions are accepted under [MIT](LICENSE). Update distribution
notices when adding dependencies. Release publication is a separate task.
