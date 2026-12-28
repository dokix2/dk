# dk documentation

[한국어](README.ko.md) · [Get started](../README.md) ·
[Pull request checks](../CONTRIBUTING.md#pull-request-checks)

[Ask a coding agent to set up this computer](../README.md#set-up-with-a-coding-agent)
or [install dk yourself](installation.md). Both paths start with the
tools you already have. To see exactly what an assistant will do, read
[the setup steps](agent-setup.md).

Have a shared configuration? [Connect it](environment.md#bind-a-shared-repository)
and [check the plan](concepts.md#preview-approve-and-apply). If you have a
source checkout, [try the local examples](../README.md#try-a-local-example-from-source)
in a temporary home.

## Set up your tools

| Task | Guide | Example or reference |
| --- | --- | --- |
| Install or update dk | [Installation methods](installation.md) | [Release updates](self-update.md) |
| Prepare Git, mise and a shell | [Core tools](core.md) | [Check paths and ownership](core.md#check-paths-and-ownership) |
| Write a shared environment | [Authoring guide](environment.md) | [Starter repository](../examples/dk-env) |
| Use a different toolset on one machine | [File reference](environment-format.md) | [Profile](../examples/dk-env/profiles/workstation.toml) |
| Inspect other computers | [SSH machines](machines.md) | [Inventory](../examples/dk-env/mise.toml) |
| Install and update plugins | [Marketplaces](marketplaces.md) | [Local programs](../examples/marketplace) |
| Share selected AI skills | [Agent walkthrough](agent.md) | [Content market](https://github.com/dokix2/dk-plugins/tree/main/examples/agent-market) |
| Run recurring actions | [Schedules](schedule.md) | [Registration and recovery](schedule-lifecycle.md) |
| Supervise a foreground program | [Services](service.md) | [Login and stop behavior](service.md#login-and-current-session) |

## Build an integration

- [Create a marketplace](publishing.md) or
  [declare a program directly](environment-plugins.md).
- [Choose an interface](plugin-interface.md) and expose
  [typed commands](plugin-commands.md).
- [Call dk from a client](connect.md) using [example requests](../examples/connect.jsonl).
- [Declare dependencies](dependencies.md) and try
  [optional providers](../examples/dependencies).
- [Implement a manager](resource-managers.md) or study
  [agent's ownership model](agent-architecture.md).
- Review the [resolution contract](dependencies/contract.md),
  [test cases](dependencies/cases.md)
  and [machine-readable schemas](../schemas).

## Work on dk

Use the [architecture overview](architecture.md) and [change guide](change-guide.md)
to find the code and tests for a change. Follow the [development guide](development.md)
and run the relevant [plugin integration checks](plugin-integration.md).

[Contributing](../CONTRIBUTING.md) · [Security](../SECURITY.md) ·
[MIT license](../LICENSE)
