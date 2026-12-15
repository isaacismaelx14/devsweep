<img src="docs/images/banner.png" alt="Devsweep" width="100%">

# Devsweep

[![CI](https://github.com/isaacismaelx14/devsweep/actions/workflows/ci.yml/badge.svg)](https://github.com/isaacismaelx14/devsweep/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Devsweep finds the space your development tools leave behind on a Mac and
reclaims only what it can prove is safe to remove: stale git worktrees,
`node_modules` folders, tool caches (npm, bun, uv, Homebrew, Xcode
DerivedData), pnpm store versions and old nvm Node versions.

It comes in two parts. The `devsweep` command line tool holds every rule and
does all the work. Devsweep for macOS is a menu bar app and window on top of
it, which bundles the CLI and talks to it only through a documented JSON
contract.

<img src="docs/images/overview.png" alt="The Devsweep window, showing reclaimable space by kind" width="100%">

## Why

Cleaning up developer junk by hand is easy to get wrong. A worktree that looks
abandoned can hold uncommitted work, a `node_modules` can belong to a dev
server that is still running, and a cache can be locked by a tool in use.
Devsweep is built around not making those mistakes:

- **Scanning only reads.** `scan` never deletes, moves or modifies anything.
  Even `git status` runs with optional locks disabled, so the index is never
  rewritten.
- **Every clean starts as a dry run.** `apply` changes nothing unless you pass
  `--yes`. The app always runs the dry run first and then sends only the items
  that passed it.
- **Each item is checked again right before it is touched.** `apply` does not
  trust the plan. It recomputes the candidate's ID, runs hard path guards, and
  classifies the candidate again from scratch with a fresh `git status`, a fresh
  `lsof` and a fresh idle time. If the verdict is no longer `safe`, it skips it.
- **Worktrees go through git, and branches survive.** A worktree is removed
  with `git worktree remove`, never with `--force` and never with `rm -rf`, so
  git itself refuses dirty or locked worktrees and the branch is kept.
- **Symlinks are never followed.** The walk does not follow them, the guards
  refuse a symlinked path or parent, and symlinks inside a `node_modules` are
  removed, not followed.
- **Sizes are honest.** Each `(device, inode)` pair is counted once across the
  whole scan, and blocks shared with something devsweep will not remove never
  count as reclaimable. The evidence says when APFS clones can make the space
  actually freed smaller.

Every candidate gets a verdict, `safe`, `keep` or `needs_review`, and the
evidence behind it. Only `safe` candidates can be cleaned.

## Features

- Finds linked git worktrees, `node_modules`, tool caches, pnpm store versions
  and nvm Node versions under the folders you choose (`~/Development` by
  default).
- Explains every verdict: whether a worktree is clean, locked or in use, how
  long it has been idle, which pin or process keeps a Node version, which pnpm
  owns a store.
- Cleans caches with each tool's own command (`npm cache clean`,
  `uv cache prune`, `brew cleanup`, `pnpm store prune`, `nvm uninstall`), with
  Homebrew autoremove turned off and uv never forced.
- Prunes each pnpm store version with the pnpm that owns it, found by asking
  every installed pnpm for its store path rather than guessing from version
  numbers.
- A menu bar panel with the reclaimable total and the largest safe items.
- A window with an overview, a list per kind, and an inspector that shows the
  evidence and warnings for each item.
- Optional daily or weekly background scans that only scan and notify. They
  never clean.
- A command line tool that works on its own, with a JSON plan and NDJSON
  progress events for scripting.

## Screenshots

| | |
|---|---|
| ![Overview](docs/images/overview.png) | ![Inspector](docs/images/inspector.png) |
| ![Clean sheet](docs/images/clean.png) | ![Menu bar panel](docs/images/menubar.png) |

## Requirements

- macOS. The CLI uses Darwin-specific file system calls and currently builds
  only for macOS.
- The app needs macOS 26 or later on Apple silicon, and Xcode 26 or later to
  build it. Its only third-party dependency is [Sparkle](https://sparkle-project.org),
  which updates the app. The command line tool has none.
- Go, at the version in [`go.mod`](go.mod), to build the CLI. The standard
  library is its only dependency.
- `git` and `lsof`, which macOS provides. If `lsof` fails, nothing can be
  `safe`: those candidates become `needs_review`.

## Install

Pick one. All of them install the same release.

| You want | Use |
|---|---|
| The command line tool only | `brew install isaacismaelx14/tap/devsweep`, or `install.sh` |
| The app, and the command line tool with it | `brew install --cask isaacismaelx14/tap/devsweep-app`, or `install.sh --app` |
| To build it yourself | [Build from source](#build-from-source) |

The app needs macOS 26 or later on Apple silicon. The command line tool runs on
any Mac, Apple silicon or Intel.

### Homebrew

```sh
# Once: add the tap and let Homebrew load it
brew tap isaacismaelx14/tap
brew trust isaacismaelx14/tap

# The command line tool only
brew install isaacismaelx14/tap/devsweep

# The app, with its command line tool linked as `devsweep`
brew install --cask isaacismaelx14/tap/devsweep-app
```

The formula and the cask conflict, because both provide the `devsweep`
command: install one. The cask installs `Devsweep.app` and links the CLI bundled
inside it, so you get both.

### install.sh

For people without Homebrew. It downloads over HTTPS only and compares every
download with the release's `checksums.txt`, installing nothing if they differ.
That check guards against a corrupt or truncated download. `checksums.txt` comes
from the same GitHub release, so it is not a signature and does not protect
against a compromised release; the app's own updates are the ones that carry
a signature (Sparkle's EdDSA).

```sh
# The command line tool, to ~/.local/bin
curl -fsSL https://raw.githubusercontent.com/isaacismaelx14/devsweep/main/install.sh | sh

# The app, to /Applications, with its CLI linked into ~/.local/bin
curl -fsSL https://raw.githubusercontent.com/isaacismaelx14/devsweep/main/install.sh | sh -s -- --app
```

It asks for administrator rights only if `/Applications` is not writable by
your user, and says so first. Pass `--version X.Y.Z` to pick a release.
Read the script first if you like; it is short.

### Opening an app that is not notarized

When a release is signed with a Developer ID certificate and notarized, the app
opens normally. When it is not, the release notes say so, and the first time
you open a copy from the DMG macOS says it cannot verify Devsweep: open
**System Settings > Privacy & Security**, scroll down and click **Open
Anyway**. You do this once. `install.sh` does not trigger the warning, because
curl does not mark its downloads as coming from the internet. Homebrew casks do
get that mark, so an un-notarized release needs **Open Anyway** after a cask
install too. Updates that the app installs itself do not ask again.

### Build from source

```sh
git clone https://github.com/isaacismaelx14/devsweep.git
cd devsweep
DEVSWEEP_SIGN_IDENTITY=- app/macos/build.sh
open app/macos/build/Devsweep.app
```

`build.sh` compiles the Go CLI, builds the SwiftUI app, generates the icon and
assembles `app/macos/build/Devsweep.app` with the CLI at
`Contents/Helpers/devsweep` and Sparkle in `Contents/Frameworks`. It signs
everything with the hardened runtime, and verifies the result.

The signing identity comes from `DEVSWEEP_SIGN_IDENTITY`. Its default is the
maintainer's own Apple Development certificate, so on your machine set it to
your own identity, or to `-` for an ad-hoc signature as above. macOS ties
privacy grants to the signature, so with an ad-hoc signature it may ask for
Full Disk Access again after a rebuild. A build from source has no update feed
key, so it does not update itself.

See [`app/macos/README.md`](app/macos/README.md) for the bundle layout, demo
mode and the app's architecture.

To build just the command line tool:

```sh
go build ./cmd/devsweep
./devsweep scan
```

### Updates

| Installed with | How it updates |
|---|---|
| The app (DMG, cask or `install.sh --app`) | The app asks once, on its second launch, whether it may check for updates, then offers new versions. **Devsweep > Check for Updates...** and **Settings > Updates** check on demand. |
| Homebrew formula | `brew upgrade devsweep` |
| Homebrew cask | `brew upgrade --cask devsweep-app`, or let the app update itself |
| `install.sh` or a release tarball | `devsweep update` |

`devsweep update --check` only reports whether a newer release exists.
`devsweep update` downloads the tarball for your Mac, compares its sha256 with
the release's `checksums.txt` (an integrity check against corrupt or truncated
downloads, from the same release and not a signature), and replaces the binary
in one atomic rename. On a mismatch it changes nothing. If the CLI is the copy inside
the app, or one Homebrew manages, it tells you what to run instead and does
nothing itself.

### Full Disk Access

macOS blocks some folders until an app has Full Disk Access. When a scan is
denied a path, devsweep still returns the partial results, lists the denied
paths, and the app shows a card that opens the right pane in System Settings.

Grant it once, to the app: **System Settings › Privacy & Security › Full Disk
Access**, turn on **Devsweep**, then scan again. The CLI inside the bundle is
always started by the app, so it inherits the app's grant; you do not grant it
separately. When you run the CLI yourself from a terminal, it runs with
whatever access your terminal app has.

## Use the app

1. Click the Devsweep icon in the menu bar. The panel shows how much is
   reclaimable, how many items are safe, and the largest safe items. If there
   is no saved scan yet, one starts on its own.
2. Choose **Open Devsweep** to see everything. The sidebar has an overview and
   one list per kind. Select an item and open the inspector to see why devsweep
   decided what it did, the action it would take, and any warnings. **Reveal in
   Finder** and **Copy Path** are there too.
3. Select the items you want to reclaim. Only `safe` items can be selected.
   Then choose **Clean Selected…** (⌘↩), or **Review & Clean…** in the panel.
4. The clean sheet runs a dry run first and shows which items passed and which
   will be skipped, with the reason. Nothing has changed yet.
5. Choose **Clean** to run it for real. Only the items that passed the dry run
   are sent. A real run cannot be cancelled halfway, because stopping it could
   leave a `git`, `nvm` or `pnpm` command half done; it finishes and reports
   what was freed, skipped or failed.

**Scan Now** (⌘R) scans again at any time. In Settings you choose the folders
to scan, how many idle days a worktree needs before it can be `safe` (3 by
default), background scans (off, daily or weekly) and launch at login. A
background scan notifies you only when at least 1 GB is reclaimable.

To try the app without touching anything on disk, launch it in demo mode,
which reads the contract fixtures instead of running the CLI:

```sh
open app/macos/build/Devsweep.app --args --demo
```

<img src="docs/images/clean.png" alt="The clean sheet after a dry run" width="100%">

## Command line

```sh
devsweep scan                                   # scans ~/Development, prints a table
devsweep scan --root ~/code --root ~/work       # --root can be repeated
devsweep scan --json > plan.json                # the plan, as one JSON document

devsweep apply --plan plan.json ID...           # dry run: reports what it would do
devsweep apply --plan plan.json --all-safe      # dry run over every safe candidate
devsweep apply --plan plan.json --yes ID...     # actually reclaim

devsweep version                                # also: devsweep --version
devsweep update --check                         # is there a newer release?
devsweep update                                 # install it (standalone installs only)
```

`scan` exits 3 when the OS denied a path, and still prints partial results.
`apply` exits 2 when something was skipped, 3 on a permission error and 4 when
something failed. The full reference, with every flag, exit code, the JSON
plan, the NDJSON events and the performance notes, is in
[docs/cli.md](docs/cli.md).

## How it works

```mermaid
flowchart LR
    subgraph app["Devsweep.app"]
        views["SwiftUI views"] --> kit["DevsweepKit<br/>contract types, view-model logic"]
    end
    kit -- "scan --json<br/>apply --json [--yes]" --> cli["devsweep CLI<br/>Contents/Helpers/devsweep"]
    cli -- "plan JSON<br/>NDJSON events" --> kit
    cli --> scan["scan<br/>walk, git, lsof, sizing"]
    cli --> apply["apply<br/>guards, re-classify, reclaim"]
```

- **The Go engine holds every rule.** It follows a hexagonal layout: pure
  classification rules and removal guards in `internal/cleanup` with no I/O,
  the `scan` and `apply` use cases on top, and adapters for the file system,
  git, `lsof`, pnpm, Node and the CLI. `internal/adapters/reclaim` is the only
  code that removes anything.
- **The JSON contract is the seam.** A client talks to the CLI through exactly
  two documents: the plan printed by `scan --json` and the event stream printed
  by `apply --json`. [`contract/README.md`](contract/README.md) defines both,
  with versioning rules and golden fixtures. A Go test proves the CLI's real
  encoders produce the fixtures, and the app's tests decode every one.
- **The UI is thin.** The app makes no cleanup decisions and never
  re-implements a rule. `DevsweepKit` decodes the contract, tolerates unknown
  fields and values, and holds the view-model logic; the app target is views
  only.

## Safety rules

The short version:

1. A worktree is `safe` only when `git status` is empty, it is not locked, no
   process has its working directory inside it, and it has been idle for at
   least the configured number of days.
2. Main repositories are never candidates. Their `node_modules` can be, after
   14 idle days.
3. Broken worktrees, for example after a repo moved, are `needs_review`, with a
   `git worktree repair` hint. devsweep never runs git through a broken link.
4. A Node version is kept when it is active, the `default` alias, pinned by a
   `.nvmrc` or `.node-version`, running, referenced by a launch agent, shell
   profile or Claude config, or hosting the pnpm a store needs.
5. A whole pnpm store is never deleted. A store with no runner, no pins and 30
   idle days is only flagged for review.
6. Before acting, every path must be absolute and clean, must not be `/`, the
   home directory or a scan root, must be a real directory with no symlink in
   it or above it, and must sit where its kind belongs: under a scan root, at a
   known cache path, or at a store or Node version directory of the right
   shape. Then the candidate must classify as `safe` again.

The full rules are in [docs/cli.md](docs/cli.md#safety-rules).

## Privacy

Devsweep has no accounts, no analytics and no server of its own. It reads your
disk and removes what you confirm; it never uploads anything about your files.

The only network requests it makes are update checks and downloads, to GitHub:

| What | When | Where |
|---|---|---|
| The app's update check: it downloads `appcast.xml`, a small feed file | Only after you answer yes to Sparkle's one-time question (asked on the second launch), then about once a day, or when you choose **Check for Updates...**. Turn it off in **Settings > Updates**. | `github.com`, which redirects to GitHub's download hosts (`githubusercontent.com`) |
| The app downloads a new version | Only when an update is found and you choose to install it | The same |
| The CLI's update notice: one request for the latest release | After `devsweep scan`, at most once every 24 hours, only when stderr is a terminal and you did not pass `--json`, never during `apply`. It gives up after about 2 seconds and fails silently. The result is cached in `~/Library/Caches/devsweep/update-check.json`. | `api.github.com` |
| `devsweep update` and `devsweep update --check` | Only when you run them, and only for a standalone install | `api.github.com`, and for `update`, `github.com` and its download hosts |

Set `DEVSWEEP_NO_UPDATE_CHECK=1` to turn the CLI's automatic notice off. The app
calls the CLI with `--json`, so the CLI never checks for updates on its behalf.
Neither the app nor the CLI sends anything that identifies you or your
machine: these are plain HTTPS requests, so GitHub sees your IP address and the
CLI's `User-Agent` (`devsweep/<version>`), as for any download. Sparkle's
requests carry the app's name and version; it does not send a system profile.
Installs managed by Homebrew or the app never make the CLI's requests.

Everything else stays local:

- Scanning and cleaning never touch the network. The CLI's only network code
  is the update client in `internal/adapters/updates`, and the app's only
  network traffic is Sparkle's. There is no other analytics, crash reporting
  or telemetry. The only URLs the app opens are the Full Disk Access pane in
  System Settings and Finder, for **Reveal in Finder**. Notifications are
  local.
- To do its work, devsweep runs local tools: `git`, `lsof`, `pnpm`, and during
  a real clean `npm`, `uv`, `brew` and `nvm`. pnpm through corepack runs with
  `COREPACK_ENABLE_NETWORK=0`. What the other tools do is up to those tools.
- The app keeps the latest plan in `~/Library/Application Support/Devsweep`
  and its settings in the app's user defaults.

## Roadmap

- A Windows client is possible. The contract exists so that another client can
  drive the same engine; [`app/macos/README.md`](app/macos/README.md) sketches
  what a Windows port would reimplement. Nothing for Windows exists yet.

## Contributing

Bug reports and pull requests are welcome. See
[CONTRIBUTING.md](CONTRIBUTING.md) for the build and test commands and the
rules a change has to follow. Report security issues privately, as described
in [SECURITY.md](SECURITY.md). Changes are listed in
[CHANGELOG.md](CHANGELOG.md).

```sh
go test ./...
(cd app/macos/DevsweepKit && swift test)
```

## License

MIT. See [LICENSE](LICENSE).
