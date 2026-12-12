# devsweep

A macOS CLI that finds developer junk you can safely reclaim: stale git worktrees, `node_modules`, and tool caches.

**v0.1 only scans.** It never deletes, moves, or modifies anything on disk. Even `git status` runs with optional locks disabled, so the index is never rewritten.

## Usage

```sh
go build ./cmd/devsweep

devsweep scan                                   # scans ~/Development, prints a table
devsweep scan --root ~/code --root ~/work       # --root can be repeated
devsweep scan --json                            # one JSON document on stdout
devsweep scan --min-idle-days 7                 # default 3 (applies to worktrees)
```

| Exit code | Meaning |
|---|---|
| 0 | OK (non-permission errors may still appear in `errors`) |
| 1 | Usage error |
| 2 | Fatal startup error (home or working directory unavailable) |
| 3 | At least one path was denied by the OS. Partial results are still printed. |

## JSON contract (`schema_version: 1`)

The future menu-bar app relies on this document, so treat it as a public contract.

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
| `id` | First 16 hex characters of `sha256(kind + "\0" + absolute path)`. The same path always gets the same ID, so a future `apply <ids>` can reference it. |
| `kind` | `worktree`, `node_modules` or `cache`. |
| `verdict` | `safe`, `keep` or `needs_review`. |
| `bytes` | Unique allocated bytes (see rule 6). A candidate excludes nested candidates, so no byte is counted twice. |
| `evidence` | Always an array of the facts behind the verdict. It is `[]` when empty, never `null`. |
| `totals` | Counts only `safe` candidates. `by_kind` always has all three kinds. |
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
7. **In-use detection** parses `lsof -a -d cwd -Fcn`. If lsof fails, nothing can be `safe` (it becomes `needs_review`), and the failure is listed in `errors`.
8. **Tool caches** are always `safe` and reported only if they exist:
   - `~/.npm/_cacache`
   - `~/.bun/install/cache`
   - `~/Library/Developer/Xcode/DerivedData`
   - `~/Library/Caches/Homebrew`
   - `~/.cache/uv`
   - `~/Library/pnpm/store`

   The evidence suggests each tool's own clean command. For uv, it warns that a running uv process holds a lock and that a forced clean breaks running uvx-based tools.
9. **Walking.** devsweep:
   - Never follows symlinks. Only the `--root` paths themselves are resolved.
   - Never descends into `node_modules` or `.git`.
   - Skips `.Trash`, `.Trashes` and `~/Library`, except for the explicit cache paths above.
   - Records paths the OS denies in `errors` and keeps going.

## Architecture

Hexagonal, with a screaming layout:

```
cmd/devsweep/            wiring only
internal/cleanup/        domain: Candidate, verdicts, pure classification rules (no I/O)
internal/scan/           use case: walks roots, orchestrates ports (ports.go), returns a Plan
internal/adapters/fsys/     read-only filesystem and inode-deduplicating sizer
internal/adapters/gitrepo/  git metadata reader and read-only git status
internal/adapters/procs/    lsof-based process cwd lister
internal/adapters/cli/      flag parsing, JSON contract, human table
internal/testgit/        helpers that build real, isolated git repos in tests
```

The standard library is the only dependency. Run the tests with `go test ./...`, or `go test -short ./...` to skip the test that runs the real `lsof`.
