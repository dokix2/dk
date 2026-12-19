# Working in dk

[한국어](AGENTS.ko.md) · [Documentation](docs/README.md)

For “set up my computer,” follow the [assistant setup guide](docs/agent-setup.md).
For day-to-day environment questions, start with the [connected source](docs/environment.md)
and the smallest read-only check that answers the question. The steps
below apply when changing dk itself.

Read the [documentation index](docs/README.md), [architecture](docs/architecture.md)
and [change guide](docs/change-guide.md) before editing. Build `cmd/dk`
from this checkout. Use the absolute path to that fresh build throughout
development.

## Code and documentation

- Keep host policy independent of specific accounts, users, services and
  machines. Put application behavior in independently distributed plugins.
- Use small interfaces where implementations vary. Wire them explicitly.
  Keep catalog access, executable downloads and version lookup separate.
- Keep manifest, origin, version, approval, integrity and activation checks
  on the common path. Preserve user edits and working state on failure.
- CLI and RPC management commands share validation and behavior. Check
  plan IDs, error handling, retries and parity. Keep interactive terminal
  input separate from the RPC stream. Update both language versions of the
  [method table](docs/connect.md).
- When contracts change, update schemas, examples, validation and
  authoring guidance. Keep documentation focused on current behavior.

## Verification

Run [the local checks](docs/development.md). Use disposable homes and
repositories, fake SSH and stand-in services. Never use real credentials,
installed user tools as replacement targets, real scheduled jobs, client
settings or live remote machines as fixtures. Keep examples fictional.

Submit changes through a pull request targeting `main`. CI runs only on
these pull requests. Stable release tags run a separate build and publication
workflow. Verification requires no CI trigger. Publishing, changing versions,
pushing to remotes and applying to actual installations require an explicit
operator request. Plan migrations of live data and services separately.
