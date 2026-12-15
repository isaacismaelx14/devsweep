# Contributing to Devsweep

Thanks for looking. Devsweep deletes things on people's machines, so this file
is mostly about the rules that keep it from deleting the wrong thing.

Bug reports and small, focused pull requests are welcome. For anything larger,
such as a new candidate kind, a change to a safety rule or a change to the
contract, open an issue first so the design can be agreed before you write it.

## Setting up

You need a Mac, Go at the version in [`go.mod`](go.mod), and for the app
macOS 26 or later with Xcode 26 or later on Apple silicon. There are no
third-party dependencies to install: the CLI uses only the Go standard library,
and Swift Package Manager fetches Sparkle, the app's updater, on the first app
build.

```sh
go build ./cmd/devsweep                      # the CLI
DEVSWEEP_SIGN_IDENTITY=- app/macos/build.sh  # the app, ad-hoc signed
open app/macos/build/Devsweep.app --args --demo
```

Demo mode reads the contract fixtures instead of running the CLI, and touches
nothing on disk. Use it for UI work and screenshots. See
[`app/macos/README.md`](app/macos/README.md) for the demo options.

## Checks

CI runs these, and all of them have to pass:

```sh
go vet ./...
gofmt -l .                                    # must print nothing
go test ./...
go test -race ./...
(cd app/macos/DevsweepKit && swift test)
```

`go test -short ./...` skips the one test that runs the real `lsof`. If you
change the app target, also run `app/macos/build.sh` and make sure it builds
and signs.

## Tests first

Development here is strict TDD: write the failing test, make it pass, then
clean up. A change to a rule, a guard or the contract without a test that
would have caught the old behaviour will not be merged.

- Classification rules and removal guards in `internal/cleanup` are pure and
  table-tested. Add a row for every new case, including the ones that must be
  refused.
- Tests that need git build real, isolated repositories in temp directories
  with `internal/testgit`, which also isolates git from your global config.
- Never run `devsweep apply --yes` against real data from a test, and never
  point a test at your home directory. The Go end-to-end tests drive the CLI
  in-process against a temp-dir world with a fake process list and fake pnpm
  runners. The Swift tests never run the real CLI: they use a throwaway fake
  executable or a stub engine.
- Tests must not depend on your machine. They should pass with an empty
  `HOME` and nothing installed besides `git` and `lsof`.

## The contract

The CLI and every client meet only at the JSON contract in
[`contract/`](contract/README.md). If you change what `scan --json` or
`apply --json` prints:

1. Update the golden files in `contract/fixtures` in the same change.
   `internal/adapters/cli/contract_test.go` proves the CLI's real encoders
   produce exactly these documents, and `DevsweepKit`'s tests decode every
   fixture, so both sides have to agree.
2. Follow the versioning rules in `contract/README.md`: additive changes keep
   `schema_version`, breaking changes bump it.
3. Never move a rule into a client. A client renders the plan and asks the CLI
   to act; it does not decide what is safe.

## Layout

| Path | What lives there |
|---|---|
| `cmd/devsweep/` | Wiring only |
| `internal/cleanup/` | Domain: candidates, verdicts, pure rules and guards, no I/O |
| `internal/scan/`, `internal/apply/`, `internal/update/` | Use cases, behind ports |
| `internal/adapters/` | File system, git, `lsof`, pnpm, Node, CLI, GitHub releases; `reclaim` is the only code that removes anything |
| `contract/` | The client contract and its golden fixtures |
| `app/macos/DevsweepKit/` | Contract types, engines and view-model logic, fully unit tested |
| `app/macos/Devsweep/` | The SwiftUI app target, views only |

[`docs/cli.md`](docs/cli.md) documents the CLI and its safety rules in full.
Keep it in step with the code when you change behaviour.

## Branches and commits

Branch names are `<type>/<short-kebab-description>`, using the Conventional
Commits types: `feat`, `fix`, `refactor`, `chore`, `docs`, `test`, `perf`,
`ci`, `build`. For example `feat/bun-cache-prune` or `fix/worktree-backlink`.

Commit messages are Conventional Commits, `type(scope): subject`, in the
imperative, with a body that explains why when it is not obvious. The existing
history is the reference:

```
feat: detect stale nvm Node versions
feat: prune each pnpm store version with its own pnpm
perf: parallelize scan and fix cache estimates
```

Mark a breaking change to the CLI's behaviour or exit codes with a
`BREAKING CHANGE:` footer. Do not add `Co-Authored-By`, "Generated with..." or
any other AI attribution line to commits or pull requests.

### Commit types decide versions

Releases are automatic, and your commit messages are the input. After a change
lands on `main`, [release-please](https://github.com/googleapis/release-please)
reads the Conventional Commits since the last release and keeps a release pull
request open that proposes the next version and its changelog entry. Merging it
tags the release and publishes the CLI and the app, both under the same
version.

| Commit | Effect while the version is below 1.0 |
|---|---|
| `feat:` | Minor bump (0.5.0 to 0.6.0), listed under Features |
| `fix:`, `perf:` | Patch bump (0.6.0 to 0.6.1) |
| `BREAKING CHANGE:` footer or `feat!:` | Minor bump, called out in the changelog |
| `docs:`, `test:`, `refactor:`, `build:`, `ci:`, `chore:` | No release on their own, and not in the changelog |

So pick the type for what the user sees, not for the size of the diff, and
write the subject as a changelog line. `CHANGELOG.md` is generated: do not edit
it for a release. [docs/releasing.md](docs/releasing.md) has the details.

## Pull requests

One concern per pull request. Say what changed, why, and how you checked it.
If the change affects what devsweep removes, say which safety rule it touches
and which test proves the new behaviour.
