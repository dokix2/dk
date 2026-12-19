# Schedule a plugin action

[한국어](schedule.ko.md) · [Documentation](README.md)

A job can appear in `dk schedule list` as soon as you install a plugin.
Only a separate approval on this machine lets the OS run it on a timer.
dk doesn't need a daemon.

To check whether a job will run, ask “Show me the next scheduled action
and the last result. Leave the schedule as it is.” Compare the declaration
with the OS registration below.

## Inspect before changing

```sh
dk schedule list
dk schedule list --live
```

Pick an ID from the list. In the
[SDK example](https://github.com/dokix2/dk-plugins/blob/main/sdk/README.md),
a fictional `notes` plugin offers `notes.export`. It calls the `export`
action with `{"format":"markdown"}` every six hours by default.

```sh
dk schedule show notes.export
dk schedule show dk.schedule.notes.export --json
```

Both names refer to the same job. Check its title, release, timing and
what the action can change. The expected OS label tells you how dk
names the job. Check the observed label, registration, service and
executable paths to see what's actually installed.

## Select timing and approve recurring work

Choose one timing form. The first example sets a two-hour interval.
The second runs twice a day in local time. Both commands preview an edit.

```sh
dk schedule edit notes.export --every 2h
dk schedule edit notes.export --at 09:00,18:30 --timezone local
```

- Intervals must be whole seconds from one minute through 31 days.
  `90m` and `1h30m` mean the same interval.
- For daily schedules, specify 1–48 distinct `HH:MM` values. The default
  time zone is `local`. On macOS, use a zone compatible with this machine.

Review `changes` and repeat the chosen command with `--yes --plan-id ID`.
A `noop` needs no action. For `blocked`, resolve the reason and preview
again. A new attempt, changed executable or different OS registration
can invalidate a plan.

### Start or stop a job

Editing a disabled job saves only the time. To start it, preview
`dk schedule enable notes.export` using the installed `~/.local/bin/dk`.
Check the machine, action, input, review, timing, executable and OS files.
Approve separately with the ID from the enable plan. **The effects can
repeat without another prompt.** Editing an enabled job replaces the
registration and requires fresh approval.

To stop, preview `dk schedule disable notes.export` and approve its plan.
dk revokes future calls before removing verified registrations. A running
command can finish. The time settings and last result remain.

Duplicate prevention is local to one machine. If several computers can
perform the same external action, designate one to run it.

## Read the status

The normal listing inspects the installed declarations, local records and
registration files. `--live` also queries the OS in the caller's session.
A remote login and a desktop login can observe different jobs.

| Platform | Registration | Live observation |
| --- | --- | --- |
| macOS | XML property lists in `~/Library/LaunchAgents` | `launchctl list` |
| Linux | User timers and services under `$XDG_CONFIG_HOME/systemd/user`, usually `~/.config/systemd/user` | `systemctl --user list-units` |

| Observation | Interpretation |
| --- | --- |
| `available`, `saved` | A declaration or saved timing without permission to run |
| `held` | Future calls are blocked. Inspect the last attempt before authorizing again. |
| `running_or_interrupted` | A start was recorded. Verify the process and external effects. |
| `cleanup_required` | Revisit the disable plan after an interrupted change. |
| `file_present` | A registration file exists. Live state was not requested. |
| `loaded`, `running` | The OS observed the registration or a process. Inspect the last result separately. |
| `inactive`, `failed` | The Linux user service reported this state. |
| `not_observed`, `unknown` | Check the login context or the failed query. |
| `unmatched` | No corresponding verified installed declaration was found. |
| `check`, `multiple` | Inspect individual registrations and `issues` before acting. |

The JSON fields `setting.phase`, `setting.when` and `setting.last_attempt`
describe authorization, timing and the latest attempt. See
[registration and recovery](schedule-lifecycle.md) for skipped and held
attempts. Use [JSON-RPC](connect.md) methods `schedule.list`, `schedule.show`,
`schedule.edit`, `schedule.enable` and `schedule.disable` from a client.
