# Changelog

All notable changes to this project are documented in this file. The format is
based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

From 0.6.0 on, this file is maintained by
[release-please](https://github.com/googleapis/release-please) from the
Conventional Commit messages on `main`: a new section appears here when its
release pull request is merged, above the history below. Do not edit those
sections by hand; fix the commit message or the release pull request instead.

Nothing was tagged before the release pipeline existed. Sections 0.1.0 to
0.5.0 below are milestones reconstructed from the commit history and the docs:
CLI 0.1 to 0.5 map to 0.1.0 to 0.5.0, and 0.5.0 also contains the first version
of the macOS app and the client contract. 0.5.0 is the baseline the release
pipeline counts from, and these sections have no git tags.

## [0.6.1](https://github.com/isaacismaelx14/devsweep/compare/v0.6.0...v0.6.1) (2026-12-15)


### Bug Fixes

* **packaging:** drop unsupported conflicts_with from the cask ([6f924a9](https://github.com/isaacismaelx14/devsweep/commit/6f924a9c6f4ab5fd1d3aa0e36d1eb967ee28ea27))

## [0.6.0](https://github.com/isaacismaelx14/devsweep/compare/v0.5.0...v0.6.0) (2026-12-15)


### Features

* add Homebrew packaging and install script ([3a1ac02](https://github.com/isaacismaelx14/devsweep/commit/3a1ac02406111223d9f8440b1d741267a1925135))
* **app:** add Sparkle auto-updates ([78b6754](https://github.com/isaacismaelx14/devsweep/commit/78b67545b09908bc868627fd4b4ca8ade0930ff6))
* **cli:** add version and self-update commands ([6961704](https://github.com/isaacismaelx14/devsweep/commit/696170483540de70b3288a0fbdb4eb8e10055757))

## [0.5.0] - 2026-12-14

### Added

- Stale nvm Node versions (`nvm_node`). A version is kept when it is the active
  node, the `default` alias target, the target of a `.nvmrc` or
  `.node-version` pin, used by a running process, referenced by a launch agent,
  shell profile or Claude config, or the host of a pnpm runner a store needs.
  Otherwise it is `safe` and removed with `nvm uninstall` after a fresh re-check
  and path guards.

### Changed

- `lsof` now reads each process's working directory and executable in one
  call.

### Added: the macOS app and the client contract

- Devsweep for macOS: a SwiftUI menu bar panel and window over the CLI, for
  macOS 26 and later. The panel shows the reclaimable total and the largest
  safe items; the window has an overview, a list per kind and an inspector with
  the evidence and warnings behind each verdict.
- A clean flow that always runs `apply --json` as a dry run first, then sends
  only the IDs that passed it, with `--yes`. It never uses `--all-safe`, and a
  real run cannot be cancelled halfway.
- Optional daily or weekly background scans that only scan and notify, launch
  at login, and a choice of scan folders and worktree idle days.
- A demo mode (`--demo`) that reads the contract fixtures instead of running
  the CLI and touches nothing on disk, with preset scenes for screenshots.
- `app/macos/build.sh`, which bundles the CLI at `Contents/Helpers/devsweep`,
  where it inherits the app's Full Disk Access, and signs the helper and the
  app with the hardened runtime.
- `DevsweepKit`, a Swift package with the contract types, the CLI and demo
  engines and the view-model logic, fully unit tested. Unknown kinds, verdicts
  and statuses decode as an explicit unknown case.
- The client contract in `contract/`: the plan and the apply event stream,
  exit codes, versioning rules and golden fixtures. A Go test proves the CLI's
  encoders produce exactly the fixtures, and the Swift tests decode every one.

## [0.4.0] - 2026-12-14

### Added

- pnpm store versions (`pnpm_store`), one candidate per store version
  directory. The pnpm that prunes a store is found by asking every offline
  runner (the pnpm on `PATH`, nvm's binaries, the corepack cache) for its store
  path, never by version number, and that answer is checked again right before
  pruning.
- A warning in the evidence that pnpm 10 and older can empty the store when
  `node_modules` are APFS clones.

### Changed

- A store's recency now comes from the entries inside it, not from the store
  root's mtime.
- A whole store is never `safe` to remove. A store with no runner, no pins and
  30 idle days is only flagged as `needs_review`.

## [0.3.0] - 2026-12-12

### Added

- `scan --jobs`, `--timings` and `--profile`.

### Changed

- Candidates are sized by bounded parallel walkers that overlap discovery,
  `lsof` and git. Shared inodes are attributed afterwards in a fixed priority
  order, so the plan is identical to a sequential run. A scan of
  `~/Development` on the maintainer's machine dropped from about 130 s to about
  16 s.
- `apply` skips the uv cache at once when a `uv` or `uvx` process is running,
  and lowers the uv lock timeout to 5 seconds.

### Fixed

- The pnpm store is no longer sized. `node_modules` are APFS clones of it, so
  what a prune reclaims cannot be estimated and is reported as unknown.

## [0.2.0] - 2026-12-12

### Added

- `apply`, which reclaims candidates from a saved plan by ID or with
  `--all-safe`. Without `--yes` it is a dry run that changes nothing.
- A fresh re-classification of each candidate with the same rules as `scan`
  right before it is touched; it is skipped if it is no longer `safe`.
- Pure guards that refuse symlinks, paths outside the plan's roots, tampered
  IDs and worktrees whose metadata no longer points back at them.
- Worktrees are removed with `git worktree remove` without `--force`, so
  branches survive. Caches are cleaned with their own tools, with Homebrew
  autoremove disabled and uv never forced.
- `apply --json`, which prints NDJSON progress events.

### Changed

- **Breaking:** fatal startup errors now exit 1. Exit 2 means at least one
  candidate was skipped.

## [0.1.0] - 2026-12-12

### Added

- `scan`, a read-only scan of git worktrees, `node_modules` and tool caches
  under the given roots, with a versioned JSON plan and stable candidate IDs.
  `git status` runs without optional locks, so the index is never rewritten.
- Safety rules: worktree metadata is resolved from the `.git` file, idle time
  comes from `logs/HEAD`, broken links after a repo move are flagged for
  review, in-use paths are detected with `lsof`, and sizes are deduplicated by
  inode so hardlinks are not counted twice.
