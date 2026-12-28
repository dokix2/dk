# Manage a per-user service

[한국어](service.ko.md) · [Documentation](README.md) · [JSON-RPC](connect.md)

Use `dk service` for a server or bot on this machine. Choose a foreground
program that can run without terminal input under your account. It can be
written in any language and can run independently of dk plugins. For a
finite action that repeats on a timer, use [schedules](schedule.md).

## Register a command

This example registers a board server. Substitute the absolute paths to
its working directory and executable on your computer.

```sh
dk service add board --cwd "$HOME/projects/board" --restart always --json -- \
  /opt/example/bin/python3 -B server.py --port 18787 --proxy 18443
```

- Start the name with a lowercase ASCII letter. Use up to 63 lowercase
  letters, digits and hyphens.
- Put all dk options before `--`. The words after it form an argument array
  beginning with the executable. dk preserves empty arguments and uses no
  shell or PATH lookup. Supply up to 256 words and 32 KiB total. Control
  characters are invalid.
- The default `--restart on-failure` asks the OS to recover after abnormal
  exits. Choose `always` to recover after clean exits too. Both respect
  explicit stops.
- dk leaves your terminal environment out of new registrations. Arguments
  appear in the registry, OS files, status and plans. Have the application
  read credentials from its own secure store.

Each change starts with a preview. Check the machine, command, directory
and restart policy. For `state=changes`, repeat the exact request with
`--yes --plan-id ID`. Use the reviewed `plan_id` for `ID`.

```sh
dk service add board --cwd "$HOME/projects/board" --restart always --json \
  --yes --plan-id ID -- /opt/example/bin/python3 -B server.py --port 18787 --proxy 18443
```

The new service is stopped with login startup off. An identical registration
returns `state=ok` and `action=noop`. A second name for the same command
and working directory is blocked. For `state=blocked`, the CLI exits with
code 2. Check `reason` before retrying. Request a fresh preview when the
machine, registry, program or observed state changes.

## Login and current session

Approve each command separately. To run the program now and at login,
review both `enable` and `start`.

| Command | This session | Next login |
| --- | --- | --- |
| `dk service enable board` | Unchanged | Start |
| `dk service disable board` | Unchanged | Stay stopped |
| `dk service start board` | Start with the chosen recovery policy | Unchanged |
| `dk service stop board` | Stop the process and cancel pending restarts | Unchanged |
| `dk service restart board` | Restart or start a stopped service | Unchanged |
| `dk service remove board` | Unregister after stopping | Stay stopped |

After `stop`, the service stays down until you start it or the next login
with startup enabled. To keep it stopped across logins, also approve
`disable`.

## Inspect failures

```sh
dk service list --json
dk service status board
dk service logs board --lines 50
```

Both `list` and `status` query the user service manager by default.
Only `status` includes the command and its arguments.
Check `enabled` for the login registration, `loaded` for the manager's
definition and `running` for the process. Look for `pid`, `last_exit` and
`reason` when available. For `state=unknown`, inspect the user session
and registration files. After an interruption or lost reply check status
and logs before previewing the remaining work. If `removing` is set, review
`remove` to finish cleanup. dk preserves changed and foreign registrations.

Logs show the last 50 lines by default. Choose 1–1,000 lines per source,
up to 128 KiB. Logs may contain sensitive output. Removing a service keeps
its logs and application data.

## Adopt one existing LaunchAgent

```sh
dk service discover
dk service import org.example.reader --name reader --json
```

Discovery lists candidates in `~/Library/LaunchAgents` without running
anything or showing arguments and environment values. Select one
`available` label. Check the original command, environment and log paths,
the plan's `original_sha256` and live state. Approval adopts the label
and original file in place. A running agent keeps its PID. An unloaded
agent stays unloaded.

Use a user-owned XML plist whose filename matches its `Label`.
`KeepAlive` must be true or a dictionary containing `SuccessfulExit=false`.
A missing `WorkingDirectory` means `/`. Log files must be under
`~/Library/Logs`. Binary plists, timers, unknown triggers, links and
unsafe files are ineligible. A changed file or mismatched live command
blocks control and removal. Removing an imported service preserves the
original outside the login folder at the path shown in `before.private_file`
in the removal plan.

## Storage and supervision

The private registry lives at `$XDG_DATA_HOME/dk/services/registry.json`
with mode 0600. The data root defaults to `~/.local/share`. dk runs no daemon.

- On macOS, [user launchd](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/CreatingLaunchdJobs.html)
  loads login plists from `~/Library/LaunchAgents`. dk keeps disabled files
  in `~/Library/Application Support/dk/services`. A stop uses `bootout` for
  this label in the current GUI session. New services combine stdout and
  stderr in `~/Library/Logs/dk/NAME.log`.
- On Linux, dk manages a [systemd user service](https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html)
  under `$XDG_CONFIG_HOME/systemd/user` and a separate link in
  `default.target.wants`. Logs come from the user journal. Login here means
  user-manager startup. dk leaves system units and linger settings alone.

Approval grants permission to execute the specified path. Later application
updates and script contents are not pinned. Check separately for processes
launched by hand or on other machines.
