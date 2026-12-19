# Scheduler registration and recovery

[한국어](schedule-lifecycle.ko.md) · [Documentation](README.md)

A missed notification doesn't tell you whether the job ran. Check the
OS registration, dk's last decision and the plugin's result separately.
A timer can be loaded while dk holds the action. Start with the records
below before considering a retry.

```sh
dk schedule list --live
dk schedule show notes.export --json
```

Replace `notes.export` with the ID from your [job list](schedule.md).
Check `setting.phase` and `setting.last_attempt`. If the outcome is
uncertain, inspect the destination before enabling the job again.

## What runs

A [job declaration](../protocol/commandv1/schedule.go) names an existing
action, a fixed input, a default interval or calendar rule and a title.
The host maps `notes.export` to `dk.schedule.notes.export`. The OS invokes
the installed dk with a job ID and a registration generation. Leave
`schedule dispatch` to the scheduler. A generation alone cannot authorize
execution.

On macOS a per-user LaunchAgent uses the label and a matching `.plist`.
`RunAtLoad` and `KeepAlive` are false. New `1m` intervals use one calendar
entry for every minute to avoid shifting the next check by the duration of
the last process. Other intervals use `StartInterval`. Existing one-minute
registrations remain recognizable for validation and removal.

Linux uses a user `.timer` and `.service` with a `timers.target` link.
Intervals start from timer activation. dk leaves boot settings and the
`loginctl enable-linger` setting for the user unchanged. Across platforms the
dispatcher checks elapsed
time, suppresses duplicates and skips a calendar trigger outside its
selected minute. There is no burst of make-up calls after waking.

## Approval and registration

The [change service](../internal/schedule/change.go) fingerprints current
settings, executable, host, proposed work and OS observations. It checks
again under lock. The host issues a new generation on each activation.

| Phase | What the host permits |
| --- | --- |
| `saved` | Keeps timing preferences and denies execution. |
| `activating` | Saves registration paths, hashes and approval before installing OS files. Execution waits for verification. |
| `enabled` | Rechecks time, machine, generation, files, live state and plugin scope before each attempt. |
| `disabling` | Revokes permission first, then cleans up the known registration. Returns to `saved` after removal. |

dk disables the old registration before installing its replacement.
If that process stops halfway, check the files and preview `disable` again. dk
will not remove changed
or foreign files, take over an unrelated job or override user-disabled
OS permissions. A program running as the same user is outside this
ownership check's security boundary.

## Interpret the last attempt

The [store](../internal/environment/schedule_store.go) keeps one record in
`$XDG_DATA_HOME/dk/schedules/ID.json`. Its default data root is
`~/.local/share`. It records fingerprints and the last attempt, omitting
command output and raw input or review bodies.

The [dispatcher](../internal/schedule/dispatch.go) checks the approval before
starting work. Read-only actions are not run for review. A change action
must reproduce its reviewed proposal. Changes to a destination, version,
rule or input require investigation. The execution lock covers participating
calls on this machine. It cannot exclude direct calls outside dk.

| Attempt or code | Response |
| --- | --- |
| `ok / busy_skipped` | A conflicting execution held the lock. No second command started. |
| `ok / registration_timeout_skipped` | The OS probe timed out before execution. This slot is consumed. The next regular trigger checks registration from scratch. |
| `held / registration_changed` | Check missing, edited, duplicated or differently owned registrations. |
| `held / registration_unverified` | Check the OS query and login session. |
| `scope_changed`, `host_changed` or `preflight_failed` | Inspect the executable, machine, release, configuration and proposed effects. |
| `running`, partial or unknown outcome | Reconcile the actual process and any external effects before another attempt. |

The record changes to `running` before execution. An ambiguous result or
a failed result write blocks more work. A hold can leave the OS timer
loaded. Use a reviewed disable operation to remove the registration or a
new enable plan after resolving the cause. Never infer that a missing
response means a request was not processed.

## Replace or remove the executable

Check `dk schedule list --live` and `dk schedule show ID` before replacing a plugin
or dk. Review disabling affected jobs and detaching dependent links first.
Use [uninstall-self](core.md#uninstall) to check remaining dependencies.
A directly deleted executable can leave timers pointing to a vacant path.
If a different binary occupies that path later, it can receive old arguments.

Keep records when a probe fails. Inspect files and the active OS session
together. Remove unrelated registrations through the tool that owns them.
After reinstalling, review the actual program and enable each intended
job separately. A one-time command approval cannot authorize recurring work.
