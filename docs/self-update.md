# Update dk

[한국어](self-update.ko.md) · [Documentation](README.md)

To answer “Is there an update for dk?”, run the preview below and
stop there. `dk core update-self` compares the installed executable with
a stable GitHub release. If you want to update, check the source and
review any schedules that depend on this copy.

For a local build or a trusted earlier binary, use
[install-self](core.md#install-or-replace-dk). For Git, gh, Homebrew
or mise, see [core tools](core.md).

## Preview

```sh
dk version
dk core update-self --json
```

Public release binaries use the embedded repository. They read release
metadata and download assets anonymously over HTTPS.
You can update without `gh` or a GitHub login. If GitHub limits anonymous
requests, wait and preview again. No account credentials are used as a fallback.

Development builds require an explicit source such as
`--from github:dokix2/dk`. They use the existing GitHub CLI session, as
do private builds configured for authenticated access. Use `--version 1.2.3`
to request a specific `v1.2.3` tag. Include `--sha256` on both commands if
you have a trusted digest from an independent channel.

Match the executable path, repository, release ID, version, platform asset
and digest to the release you requested.

| Result | Next step |
| --- | --- |
| `ok` with `noop` | The installed file matches that release. You're done. |
| `blocked` with `hold` | dk exits with code 2. Inspect the [active jobs](schedule.md) below. There is no plan to approve. |
| `changes` | Set `PLAN_ID` to the returned `plan_id`. Keep every option from your preview. |

For the default public release, apply the change and check the new version.

```sh
dk core update-self --yes --plan-id "$PLAN_ID"
dk version
```

### When schedules block an update

If dk lists active schedules, inspect their last
attempts. Wait for active work and review disabling each affected job.
Preview the update again. After replacement, review each job before
enabling it with the new executable. Avoid repeating an external effect
whose outcome is uncertain.

## Checks and recovery

The updater rechecks the installed file, repository, release, asset and
digest. It checks the current installation and schedules again under lock
before switching files. The approved executable runs a version check.
Trust the publisher before proceeding. A digest supplied by the same
release provides integrity checking without an independent signature.

For `plan_changed`, preview again. If lookup fails, check the repository,
tag and network in this session. For an authenticated build, check GitHub
CLI access here too.

If dk refuses a replacement, check for a different origin, a draft or
prerelease, a downgrade or different bytes under an existing version.
Unexpected paths, incompatible build metadata and missing digests also
block replacement.

Restart RPC connections using the new binary. [`core.update_self`](connect.md)
takes `from`, `version` and `sha256`. Approve with `approved: true` and
`plan_id` under the same conditions. `applied: true` signals a replacement
during this request. Each machine needs its own review.
