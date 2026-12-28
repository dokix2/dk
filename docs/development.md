# Development and verification

[한국어](development.ko.md) · [Documentation](README.md)

On macOS or Linux, start with a clean checkout, Git, Go 1.26 and a C
compiler for the race detector. CI and release builds use Go `1.26.12`.
Use that toolchain to reproduce their checksums.

Run the checks at the repository root. Keep them away from your installed
dk, personal environment, SSH hosts, client files and registered jobs.

## Local checks

```sh
go mod download
./scripts/verify.sh
```

The first command fetches Go modules. The [verifier](../scripts/verify.sh)
uses the module cache, local Go toolchain, isolated Git settings and a
temporary home. It checks module integrity and formatting, runs `go vet`,
builds fresh binaries, runs race
tests and [exercises the examples](../scripts/check-examples.sh). It does
not ask for a GitHub login or publish any artifacts.

For the optional mise integration cases, point `MISE_BIN` to an absolute,
verified executable file. Symlinks are rejected. Check the
[minimum version](../internal/adapters/mise/client.go) and
[distribution metadata](../internal/adapters/mise/install.go) before use.

```sh
MISE_BIN=/absolute/path/to/mise ./scripts/verify.sh
```

On macOS the [multi-machine test](../internal/adapters/remote/fleet_integration_test.go)
builds a separate dk executable. It looks for Homebrew in the temporary
homes so the test can run even if Homebrew already supplies mise on your Mac.

### Which binaries the tests use

| Variable | Role |
| --- | --- |
| `DK_TEST_DK` | A fresh test build of dk. |
| `DK_TEST_PREVIOUS` | A fixture with a different version string. It tests replacement in a temporary home. |
| `DK_TEST_MISE` | When you pass `MISE_BIN`, the verifier sets this to the verified mise path for integration tests. |

The replacement test covers the two builds above. Check any data
migration separately. The default suite skips vendor CLI installers.
Run `go test -v -count=1 ./...` in isolation to see why individual tests
were skipped.

### Test the setup instructions

Read the [setup request](../README.md#set-up-with-a-coding-agent) against
the [assistant guide](agent-setup.md) in both languages. Use a fresh build
and a disposable home. Check an unbound machine, a repository with one
commit and a second preview after an input changes. Verify that the
first preview leaves the target alone and the old approval fails.
Use the [installer fixtures](#build-release-files) for release URLs.

## Focused checks

| Change | Useful starting points |
| --- | --- |
| Startup, selectors and paths | `go test ./internal/coretools ./internal/environment ./internal/cli` |
| Requests and responses | `go test ./internal/rpc ./internal/rpcapi ./internal/cli` |
| Programs and dependencies | `go test ./internal/marketplace ./internal/features ./internal/dependencies` |
| Managed content | [Integration checklist](plugin-integration.md) and `go test ./internal/resources` |
| Schedules | `go test ./internal/schedule ./internal/adapters/scheduler` |
| User services | `go test ./internal/service ./internal/adapters/services` |
| SSH | `go test ./internal/adapters/remote ./internal/sshhost` |

Use temporary repositories, loopback fixtures and stand-in processes.
Test changed approvals, missing binaries, failed checks and preservation
of prior state. For a fleet, simulate one unreachable destination and
confirm that successful results remain available. For schedule work,
use the [scheduler fixtures](../testdata/scheduletest) and skip real
launch agents, system services and external notifications.

## Pull request CI

Run the full checks after focused tests. [CI](../.github/workflows/ci.yml)
runs only for pull requests targeting `main`, including drafts. Opening or
reopening the pull request and pushing new commits to it start checks.
A newer run cancels the previous run for the same pull request. To start
checks after changing the base to `main`, push an update or reopen the PR.

Each runner has read-only repository access. Linux and macOS test the
host, build the four targets with a fixture version and exercise both
the generated installer and a mock publisher. Check the results for
the latest revision before merging. A merge triggers no additional CI.

## Build locally

To run a development binary from a checkout, follow the
[local example](../README.md#try-a-local-example-from-source).
Go users can also run `go install github.com/dokix2/dk/cmd/dk@latest`.
Go chooses the install directory. These binaries report `dev` and require
an explicit update source. Keep them separate from a managed installation.

## Build release files

Run the following at the repository root after `go mod download`. Use a
new output directory. The publisher test requires Python 3.9 or newer
with the standard library. Python is used only for release engineering.

```sh
./scripts/build-release.sh 1.2.3 github:example/dk ./dist
./scripts/test-install.sh ./dist 1.2.3 example/dk
python3 -I scripts/test-publish.py
```

The [builder](../scripts/build-release.sh) produces four executables,
`install.sh`, `LICENSE`, `THIRD_PARTY_NOTICES` and `SHA256SUMS`. The
[installer template](../scripts/install.sh.in) receives the repository,
tag version and all four binary digests during the build. Distribute
the generated script with the matching release. The public binaries
use anonymous requests to their embedded repository for self-updates.
If the build fails, discard the partial output and start in a new directory.

The [installer checks](../scripts/test-install.sh) use a temporary home,
a small PATH and local files in place of network downloads. They cover
platform selection, checksum errors, repeat installation and conflicts.
The [publication tests](../scripts/test-publish.py) use a fake GitHub
service. These checks create no tags or published releases.

## Publish a stable host release

The [release workflow](../.github/workflows/release.yml) runs for a new
stable version tag pushed to the public `dokix2/dk` repository. Reserve
permission to create matching tags for maintainers. Ordinary branch and PR
checks cannot publish. Host and plugin releases have independent versions.

1. Review the exact commit on `main`, release files, dependency notices,
   [installer](installation.md), [update behavior](self-update.md) and
   [plugin contract](plugin-interface.md). Confirm both checks passed on
   the merged pull request. For an initial import with no PR, verify the
   exact source snapshot on both platforms before tagging.
2. Choose a higher version in canonical `vMAJOR.MINOR.PATCH` form. Each
   component has one to five digits and no extra leading zeros. Keep the
   Go toolchain aligned across the CI and release workflows. Check the
   local commit, remote `main` and intended origin before tagging.
3. When authorized to publish, create a new tag at that commit and push
   only that tag. This starts publication automatically. For example,
   with `TAG` set to the reviewed version and `COMMIT` to the full commit ID,
   run `git tag -a "$TAG" "$COMMIT" -m "dk $TAG"` and then
   `git push origin "refs/tags/$TAG"`. Leave `main` at the reviewed commit
   until verification finishes.
4. Both runners build the tagged release with the same Go toolchain.
   The PR test suite stays separate. The [publisher](../scripts/publish.py)
   compares the independent macOS and Linux checksums. Only the publish job
   has write access. It checks the tag, `main`, visibility and version, then
   uploads the eight assets to a draft. It verifies every name, size and GitHub
   digest before marking the release as latest and checking it again.
5. Verify the release page, versioned and latest installer downloads and
   `dk version` in a clean environment before announcing the release.

For a failed run, inspect the logs, refs, draft and files. Rerunning the
same workflow can upload missing assets to its matching draft. A changed
tag, conflicting digest or unrelated draft stops publication. An existing
matching release is checked without another upload. Never move a published
tag or replace individual assets. Fix a published version with a new release.
