# Security

[한국어](SECURITY.ko.md) · [Documentation](docs/README.md)

## Report a vulnerability

Open **Security → Report a vulnerability** on GitHub if available.
If the option is missing, ask a maintainer for a private contact method.
Keep details out of public issues and pull requests.

In the private report, include the affected dk version, OS, expected and
actual results, and a small example using fictional data. Remove account
names, personal paths, credentials and private repository addresses.

## Before approving a change

When an assistant handles [setup](docs/agent-setup.md), review the exact
source, selected computer and proposed edits. Keep private configuration
and credentials on the machine. A plan ID checks whether the plan changed.
You decide whether the proposed operation is appropriate.

- Review the origin, exact version and digest before using a release.
  A digest from the same publisher checks integrity. Verify the publisher
  independently when deciding whether to run the program.
- Only install trusted plugins. They execute with the caller's privileges.
  The plugin protocol, plan ID and ownership checks do not sandbox code.
- Keep real environment and content repositories private as needed.
  Use existing per-machine credential stores. Avoid tokens in URLs,
  templates, plans, logs, issue reports and example artifacts.
- Check the reviewed host, affected paths and external effects before
  approving a write. A schedule can repeat an approved operation without
  another prompt. Review [schedule recovery](docs/schedule-lifecycle.md)
  after an uncertain result.
- A [service](docs/service.md) can restart or run at login without another
  prompt. Check who can change the executable and scripts at the approved
  paths. Keep credentials out of command arguments.
- Preserve local edits and ownership records. Inspect partial results
  before retrying. Check each remote machine independently.
