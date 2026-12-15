# devsweep CLI reference

The full reference for the `devsweep` command line tool: commands, flags, exit codes, the JSON plan, the apply events, the safety rules and how a scan performs. For an overview of the project, see the [README](../README.md). The formal client contract, with versioning rules and golden fixtures, is in [`contract/README.md`](../contract/README.md).

devsweep is a macOS CLI that finds developer junk you can safely reclaim: stale git worktrees, `node_modules`, tool caches, pnpm store versions and stale nvm Node versions.

There are two commands that work on your files:

- **`scan`** is read-only. It never deletes, moves, or modifies anything on disk. Even `git status` runs with optional locks disabled, so the index is never rewritten.
- **`apply`** reclaims space from a saved scan plan. It is a dry run unless you pass `--yes`.

Two more are about the tool itself: **`version`** and **`update`**.

## Usage

```sh
go build ./cmd/devsweep

devsweep scan                                   # scans ~/Development, prints a table
devsweep scan --root ~/code --root ~/work       # --root can be repeated
devsweep scan --json > plan.json                # one JSON document on stdout
devsweep scan --min-idle-days 7                 # default 3 (applies to worktrees)
devsweep scan --jobs 4                          # concurrency bound; default 2 x GOMAXPROCS
devsweep scan --timings                         # phase timings on stderr (stdout unchanged)
devsweep scan --profile cpu.pprof               # CPU profile; inspect with `go tool pprof`

devsweep apply --plan plan.json ID...           # dry run: reports what it WOULD do
devsweep apply --plan plan.json --all-safe      # dry run over every safe candidate
devsweep apply --plan plan.json --yes ID...     # actually reclaim
devsweep apply --plan plan.json --yes --json --all-safe   # NDJSON progress events

devsweep version                                # prints "devsweep 0.6.0"; also --version
devsweep update --check                         # is there a newer release?
devsweep update                                 # install it
```

Release builds report their release version. A build made with `go build` and no flags reports `dev`. The release process injects the version with `-ldflags "-X github.com/isaacismaelx14/devsweep/internal/version.Version=X.Y.Z"`.

### `scan` exit codes

| Exit code | Meaning |
|---|---|
| 0 | OK (non-permission errors may still appear in `errors`) |
| 1 | Usage error, or a fatal startup error (home or working directory unavailable) |
| 3 | At least one path was denied by the OS. Partial results are still printed. |

### `apply` exit codes

When several conditions hold, the highest code wins: 4, then 3, then 2.

| Exit code | Meaning |
|---|---|
| 0 | Every requested candidate was handled (`removed`, or `would_remove` in a dry run) |
| 1 | Usage error. This includes a missing or unreadable plan, or a `schema_version` other than 1. |
| 2 | At least one candidate was skipped: its state changed, a pnpm runner no longer reports the store path, it is no longer safe, its ID is not in the plan, the plan entry was tampered with, a guard refused it, the tool is missing, or uv is locked. |
| 3 | The OS denied access while checking a candidate |
| 4 | At least one candidate failed during execution, for example because git refused to remove the worktree |

## `update`

`devsweep update` replaces the running executable with the latest GitHub release. `devsweep update --check` only reports whether one exists, and never installs.

How it behaves depends on how this copy was installed, which it works out from the executable's path without running `brew`:

| Installed as | `update` does |
|---|---|
| Inside `Devsweep.app/Contents/Helpers`, or a link to it | Says the Devsweep app updates it. Exit 0. Nothing is downloaded. |
| A Homebrew formula (the path resolves into a `Cellar`) | Prints `brew upgrade devsweep`. Exit 0. |
| The Homebrew cask's linked binary (a Homebrew `bin` link into the app) | Prints `brew upgrade --cask devsweep-app`. Exit 0. |
| Anything else (`install.sh`, a tarball) | Downloads `devsweep_<version>_darwin_<arch>.tar.gz` and `checksums.txt` from the release, compares the tarball's sha256 with `checksums.txt` (from the same release, over HTTPS: it detects corrupt or truncated downloads, it is not a signature), then replaces the executable: a temp file in the same directory, `chmod`, `rename`. A checksum mismatch, a missing entry or a missing asset changes nothing. |

If the executable is reached through a symlink, the file the link points to is replaced and the link is kept. A development build (`dev`) refuses to update. When the project has no release yet, both commands say so and exit 0.

### `update` exit codes

| Exit code | Meaning |
|---|---|
| 0 | Updated, already up to date, no release yet, or the copy is updated by Homebrew or the app |
| 1 | Usage error, or a development build asked to update |
| 4 | The check or the update failed (network, checksum mismatch, no permission to replace the file). The installed binary is unchanged. |

### The update notice

After a `scan` that prints its table, `devsweep` may print one line to stderr when a newer release exists. It is deliberately hard to trigger:

- at most once every 24 hours; a failed check counts, so being offline does not add a delay to every run, and the result is cached in `~/Library/Caches/devsweep/update-check.json`;
- only when stderr is a terminal, and never with `--json`, so scripts and the app never see it;
- never during `apply`, and never for development builds or copies inside the app;
- with a timeout of about 2 seconds, and silent on any failure.

Set `DEVSWEEP_NO_UPDATE_CHECK=1` to turn it off. The README's Privacy section lists every network request.

## `apply`

`apply` never trusts the plan. For each requested candidate, in this order:

1. **Integrity.** The ID is recomputed from `kind` + `path`. If it does not match, the candidate is skipped as tampered. It must also have been `safe` in the plan.
2. **Hard guards** (pure and table-tested; see `cleanup.CheckRemovable`). The path must:
   - Be absolute and clean, with no `..` segment.
   - Not be `/`, the home directory or a scan root itself.
   - Still exist, and be a real directory, not a symlink. No parent may be a symlink.
   - For `node_modules` and worktrees, sit strictly under one of the plan's `roots`.
   - For caches, be exactly one of the known cache paths under the *current* home.

   Per kind:
   - `node_modules`: the basename must be exactly `node_modules`.
   - Worktree: the path must still be a linked worktree, and its `.git` file must resolve to metadata whose `gitdir` points back at this path.
3. **Fresh re-classification.** Immediately before acting, the candidate is classified again from scratch by `scan.Service.Classify`, which uses the same pipeline and rules as `scan`. This means a fresh `git status`, a fresh `lsof` and a fresh idle time. devsweep acts only if the fresh verdict is still `safe`.
4. **Action** (only with `--yes`):

   | Kind | Action |
   |---|---|
   | worktree | `git -C <main repo> worktree remove <path>`, **without `--force`**. Git itself refuses dirty or locked worktrees, and the branch is kept. devsweep never runs `rm -rf` on a worktree. |
   | node_modules | The tree is removed. Symlinks inside it are removed, not followed. |
   | pnpm_store | `<runner> store prune`, run from the home directory with the pnpm that owns this store version. Right before acting, devsweep asks that runner for `store path` again; if it no longer prints this exact directory, or the runner is gone, the store is skipped (exit 2). Corepack runners get `COREPACK_ENABLE_NETWORK=0` and `COREPACK_ENABLE_DOWNLOAD_PROMPT=0`. The event reason carries pnpm's output summary. `freed_bytes` stays 0 because what a prune frees is unknown. A dry run performs the same check and reports the exact command. |
   | nvm_node | `bash -c '. "$NVM_DIR/nvm.sh" && nvm uninstall "$1"' _ <version>` with `NVM_DIR` set. The version is a positional argument, never put into the script. If `$NVM_DIR/nvm.sh` is missing, the version is skipped with "nvm not installed", in dry runs too. The guard requires a direct child of `$NVM_DIR/versions/node` that is not a symlink and is named `vX.Y.Z`. |
   | `~/.npm/_cacache` | `npm cache clean --force` |
   | `~/.cache/uv` | `uv cache prune`, **without `--force`**. If a `uv` or `uvx` process is running (from `lsof`), the cache is skipped at once with "locked by a running uv process", in dry runs too. Otherwise prune runs with `UV_LOCK_TIMEOUT=5`, and a lock or timeout reported by uv is skipped with the same reason. |
   | Homebrew | `brew cleanup -s --prune=all` with `HOMEBREW_NO_AUTOREMOVE=1`, so formulae are never autoremoved. Note that this also prunes old formula versions. |
   | bun cache, Xcode DerivedData | The directory's contents are removed. The directory itself is kept. |

   If a tool binary is missing, the candidate is skipped with "tool not installed".

Candidates are processed deepest path first. A worktree's `node_modules` is therefore handled before the worktree that contains it.

**`freed_bytes`** is the candidate's *planned* unique size from the scan. It is not a measurement of free space, because APFS clones, snapshots and purgeable space make before/after free-space numbers unreliable. In a dry run it is the space the candidate *would* free.

### NDJSON events (`apply --json`)

`apply --json` prints one JSON object per line:

```json
{"event":"start","total":2,"dry_run":false}
{"event":"candidate","id":"98bdeb01033138ab","path":"/Users/me/Development/app-wt/node_modules","kind":"node_modules","status":"removed","reason":"owner idle 9 days, not in use","freed_bytes":53248}
{"event":"candidate","id":"deadbeefdeadbeef","path":"","kind":"","status":"skipped","reason":"id not in plan","freed_bytes":0}
{"event":"done","removed":1,"would_remove":0,"skipped":1,"failed":0,"freed_bytes":53248,"dry_run":false}
```

| Field | Values |
|---|---|
| `status` | `would_remove`, `removed`, `skipped` or `failed` |
| `reason` | Why it was skipped or failed. For success, the fresh classification reason. |
| `freed_bytes` | Non-zero only for `removed` and `would_remove` |

## JSON contract (`schema_version: 1`)

The macOS app relies on this document, so treat it as a public contract. The complete field reference, the versioning rules and the golden fixtures are in [`contract/README.md`](../contract/README.md).

```json
{
  "schema_version": 1,
  "generated_at": "2026-12-12T10:30:00Z",
  "roots": ["/Users/me/Development"],
  "min_idle_days": 3,
  "candidates": [
    {
      "id": "6ef7a92a5a365dbf",
      "kind": "worktree",
      "path": "/Users/me/Development/app-feature",
      "bytes": 2500000000,
      "reason": "clean, unlocked, unused, idle 9 days",
      "verdict": "safe",
      "evidence": ["last activity ... from logs/HEAD, idle 9 days", "working tree clean", "..."]
    }
  ],
  "totals": {
    "reclaimable_bytes": 2500000000,
    "by_kind": { "worktree": 2500000000, "node_modules": 0, "cache": 0 }
  },
  "errors": [
    { "path": "/Users/me/Development/secret", "kind": "permission", "message": "open ...: permission denied" }
  ]
}
```

| Field | Notes |
|---|---|
| `id` | First 16 hex characters of `sha256(kind + "\0" + absolute path)`. The same path always gets the same ID, so `apply <ids>` can reference it. |
| `kind` | `worktree`, `node_modules`, `cache`, `pnpm_store` or `nvm_node`. |
| `runner` | Only on a safe `pnpm_store`: the pnpm that would prune it (`exec`, `version`, `corepack`, `active`, `store_path`). Omitted otherwise. |
| `verdict` | `safe`, `keep` or `needs_review`. |
| `bytes` | Unique allocated bytes (see rule 6). A candidate excludes nested candidates, so no byte is counted twice. |
| `evidence` | Always an array of the facts behind the verdict. It is `[]` when empty, never `null`. |
| `totals` | Counts only `safe` candidates. `by_kind` always has every kind. |
| `errors` | Always an array. `kind` is `permission`, `not_found` or `other`. |
| Order | Candidates are sorted by `path`, then `kind`. |

## Safety rules

1. **Worktrees.** A linked worktree is `safe` only if all of these hold:
   - `git status --porcelain` is empty.
   - It is not locked. If `<gitdir>/locked` exists, the verdict is `keep`.
   - No process has its cwd inside it.
   - It has been idle at least `--min-idle-days`.

   A dirty, in-use or recent worktree is `keep`. Its `node_modules` is still a separate candidate and can be `safe`.
2. **Idle time** comes from the mtime of `<worktree-gitdir>/logs/HEAD`, falling back to `HEAD`. It is read *before* `git status` runs. It never uses the index mtime.
3. **Metadata resolution.** A worktree's metadata dir comes from its `.git` file (`gitdir: ...`), never from its basename. `git status` runs with an explicit `GIT_DIR`/`GIT_WORK_TREE` pair.
4. **Broken worktrees are `needs_review`.** The evidence includes a `git -C <main> worktree repair <path>` hint. A worktree is broken in three cases:
   - Its `.git` points at a gitdir that no longer exists, for example because the main repo moved.
   - Its metadata registers a different path, for example because the worktree moved. Running `git worktree prune` here would delete its metadata.
   - The main repo registers a path that no longer exists.

   devsweep never runs status through a broken link. The exception is the moved-main case: if exactly one main repo's `worktrees/*/gitdir` *content* points at this worktree, that metadata is read read-only.
5. **Main repos are never candidates.** Only their `node_modules` can be, and only after 14 idle days. Idle time is the latest of three signals:
   - `logs/HEAD`
   - The `node_modules` mtime
   - The newest uncommitted edit

   Linked worktrees found inside a repo, such as `.claude/worktrees/*`, are classified on their own. Their `node_modules` belong to them.
6. **Size accounting** counts each `(device, inode)` pair once across the whole scan and sums `st_blocks * 512`. Non-safe candidates are measured first, so blocks they share with safe candidates through hardlinks never count as reclaimable. The evidence notes hardlinked files and that APFS clones can make the space actually freed lower.
7. **In-use detection** parses `lsof -a -d cwd,txt -Fcfn`: each process's cwd and its executable (the first `txt` entry). If lsof fails, nothing can be `safe` (it becomes `needs_review`), and the failure is listed in `errors`.
8. **Tool caches** are always `safe` and reported only if they exist:
   - `~/.npm/_cacache`
   - `~/.bun/install/cache`
   - `~/Library/Developer/Xcode/DerivedData`
   - `~/Library/Caches/Homebrew`
   - `~/.cache/uv`

   The evidence suggests each tool's own clean command. For uv, it warns that a running uv process holds a lock and that a forced clean breaks running uvx-based tools.

   pnpm stores are their own kind; see the next rule.
9. **pnpm stores** (`pnpm_store`): one candidate per store version directory (`v3`, `v10`, `v11`, ...). These live under the parent of the PATH pnpm's `store path`, falling back to `~/Library/pnpm/store`.
   - **Runners** are the pnpm on `PATH`, every `~/.nvm/versions/node/*/bin/pnpm`, and every version in the corepack cache (`corepack pnpm@<version>`, offline). Each one runs `store path` from the home directory. The store a runner owns is whatever it prints, never inferred from its version number.
   - **Safe** when a runner reports this exact directory. The action is `store prune` with that runner. If several runners report it, the PATH pnpm is preferred, then the highest version. `bytes` is 0: projects import from the store as APFS clones or hardlinks, so reclaim is unknown. With pnpm 10 or older, prune decides what is unreferenced by link count, and APFS clones have a single link, so it can empty the whole store: installed projects keep working, but the next `pnpm install` in pinned checkouts re-downloads everything. The evidence carries this warning.
   - **needs_review** when no runner reports it, no checkout pins it, and it has been idle for at least 30 days. The evidence suggests removing the whole store by hand. devsweep never deletes a whole store.
   - **keep** otherwise: no matching pnpm is installed, and the store is pinned, was written recently, or its last write is unknown.
   - **Last write** is the newest mtime of the entries up to two levels inside the store (for example `files/ab` or `index`). The store's own mtime is ignored: it only changes when top-level entries are added.
   - **Pinned by** counts checkouts (main repos and linked worktrees) whose `package.json` `packageManager` is `pnpm@<major>...`, where some discovered runner of that major reports this store.
10. **nvm Node versions** (`nvm_node`): one candidate per `$NVM_DIR/versions/node/vX.Y.Z`. `NVM_DIR` defaults to `~/.nvm`. Bytes are measured like any other candidate. A version is `keep` if any of the following holds, and each reason is listed in the evidence:
    - It is the active node: the node on `PATH`, symlinks resolved, lives inside it.
    - It is the target of the `default` alias. nvm semantics apply: an exact version; `node`/`stable` means the highest installed; `lts/*` and `lts/<name>` follow the alias files; a partial version like `24` means the highest installed match. A default that resolves to nothing is noted in the evidence and ignored.
    - A `.nvmrc` or `.node-version` file anywhere the walk visits resolves to it with the same semantics. Pins to versions that are not installed resolve to nothing and are listed in the evidence.
    - A running process executes from inside it.
    - Its path appears in one of these files: `~/Library/LaunchAgents/*`, `/Library/LaunchAgents/*`, `/Library/LaunchDaemons/*`, `~/.zshrc`, `~/.zprofile`, `~/.bashrc`, `~/.profile`, `~/.claude.json`, or Claude Desktop's `claude_desktop_config.json`. Unreadable files go to `errors`.
    - It hosts the pnpm runner devsweep chose for a `pnpm_store` candidate. Removing it would leave that store without a runner.

    If lsof failed, a version with no keep reason is `needs_review`. Otherwise it is `safe`. Every version's evidence also lists:
    - its global packages besides npm and corepack, which disappear with it;
    - how many checkouts' `engines.node` ranges it satisfies (informational);
    - `bin/node`'s access time. This is a weak signal: macOS updates atime lazily, so it never makes a version safe.
11. **Walking.** devsweep:
   - Never follows symlinks. Only the `--root` paths themselves are resolved.
   - Never descends into `node_modules` or `.git`.
   - Skips `.Trash`, `.Trashes`, `~/Library` and `$NVM_DIR`, except for the explicit cache paths above.
   - Records paths the OS denies in `errors` and keeps going.

## Performance

`scan` walks discovery, runs `git status` and sizes trees with a bounded pool of `--jobs` workers (default `2 x GOMAXPROCS`; the work is syscall-bound). Sizing starts right after discovery and overlaps `lsof` and the git phase.

The output does not depend on `--jobs`:

- Discovery results are merged in directory-entry order, and git facts are applied in walk order.
- Sizing has two steps. Concurrent walkers add up blocks of files with one link and record files with several links. Then a sequential pass attributes each shared `(device, inode)` to the first candidate in priority order (non-safe first, then by path).

`--timings` prints the duration of each phase (`walk`, `lsof`, `git`, `pnpm`, `nvm`, `sizing`). pnpm runner discovery runs in the background from the start, so the `pnpm` phase only shows what is left to wait for. Timings go to stderr. `sizing` is the time left after `git`, because the two overlap. `--profile PATH` writes a CPU profile.

## Architecture

Hexagonal, with a screaming layout:

```
cmd/devsweep/            wiring only
internal/cleanup/        domain: Candidate, verdicts, pure classification rules and removal guards (no I/O)
internal/scan/           use case: walks roots, orchestrates ports (ports.go), returns a Plan;
                         Classify re-classifies one path with the same pipeline
internal/apply/          use case: re-verifies and reclaims plan candidates (Classifier/Executor ports)
internal/update/         use case: self-update. Version comparison, install detection, checksum and
                         archive handling behind Source/Replacer/Cache ports
internal/version/        the build version, injected with -ldflags
internal/adapters/fsys/     read-only filesystem and inode-deduplicating sizer
internal/adapters/gitrepo/  git metadata reader and read-only git status
internal/adapters/procs/    lsof-based lister of process cwds and executables
internal/adapters/pnpmrun/  finds offline pnpm runners and asks each for its store path
internal/adapters/nodeenv/  resolves the node on PATH
internal/adapters/command/  external command port shared by adapters
internal/adapters/updates/  net/http GitHub releases source, atomic executable replacer, update-check cache
internal/adapters/reclaim/  the only code that removes anything; commands go through a Runner port
internal/adapters/cli/      flag parsing, JSON contract, NDJSON events, human output
internal/testgit/        helpers that build real, isolated git repos in tests
```

The standard library is the only dependency, `net/http` included. Run the tests with `go test ./...`, or `go test -short ./...` to skip the test that runs the real `lsof`.
