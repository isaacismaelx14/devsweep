# devsweep contract

The `devsweep` CLI is the only place where cleanup rules live. Every client (the macOS app today, a Windows app later) talks to it through exactly two documents:

1. **The plan**: the JSON document printed by `devsweep scan --json`.
2. **Apply events**: the NDJSON stream printed by `devsweep apply --json`.

Nothing else is part of the contract: not the human table output, not log lines on stderr, not file layout. A client must never re-implement a rule (what is safe, what a path means). It renders the plan and asks the CLI to act.

`fixtures/` holds golden files. The Go test `internal/adapters/cli/contract_test.go` proves the CLI's real encoders produce exactly these documents, and every client decodes every fixture in its own test suite.

## Invocation

```sh
devsweep scan  --json [--root PATH ...] [--min-idle-days N]          > plan.json
devsweep apply --plan plan.json --json ID...           # dry run
devsweep apply --plan plan.json --json --yes ID...     # really reclaims
```

- `scan` is read-only. It writes one JSON document to stdout.
- `apply` re-reads the plan from a file. A client writes the plan it received from `scan` to a file it owns, unmodified, and passes that path. `apply` re-verifies every candidate from scratch, so a client cannot make anything unsafe by passing a stale plan; stale entries are skipped.
- `apply` without `--yes` is a dry run and changes nothing. Clients should always show a dry run before asking the human to confirm the real run.
- Diagnostics go to stderr. Clients may show stderr when the exit code is 1, never parse it.

## Exit codes

| Code | `scan` | `apply` |
|---|---|---|
| 0 | OK. Non-permission errors may still be listed in `errors`. | Every requested candidate was handled (`removed`, or `would_remove` in a dry run). |
| 1 | Usage or fatal startup error. No document on stdout. | Usage error, missing or unreadable plan, or an unsupported `schema_version`. No events on stdout. |
| 2 | not used | At least one candidate was `skipped`. |
| 3 | At least one path was denied by the OS. **The plan is still printed** (partial results). | The OS denied access while checking a candidate. |
| 4 | not used | At least one candidate `failed` during execution. |

For `apply`, when several hold, the highest wins in the order 4, 3, 2. Exit codes 2 to 4 are outcomes, not crashes: the full event stream is still printed. Clients should treat any other code (signals, crashes) as an engine failure.

A scan exit code 3 means the client lacks permission. On macOS that is Full Disk Access; see the app README.

## Plan (`scan --json`)

One JSON object. All fields below are always present unless marked optional.

| Field | Type | Notes |
|---|---|---|
| `schema_version` | integer | `1` for this contract. See *Versioning*. |
| `generated_at` | string | RFC 3339 timestamp in UTC, second precision (`2026-12-14T15:42:07Z`). |
| `roots` | array of string | Absolute paths that were scanned. |
| `min_idle_days` | integer | Idle threshold used for worktrees. |
| `candidates` | array of Candidate | Sorted by `path`, then `kind`. Possibly empty, never `null`. |
| `totals` | Totals | |
| `errors` | array of ScanError | Possibly empty, never `null`. |

### Candidate

| Field | Type | Notes |
|---|---|---|
| `id` | string | 16 lowercase hex chars: the first 8 bytes of `sha256(kind + "\0" + path)`. Stable for the same kind and path. This is what `apply` takes. |
| `kind` | string enum | `worktree`, `node_modules`, `cache`, `pnpm_store`, `nvm_node`. |
| `path` | string | Absolute path. |
| `bytes` | integer (int64) | Unique allocated bytes; nested candidates are excluded, so nothing is counted twice. `0` for `pnpm_store` (reclaim unknown) and possibly for empty caches. |
| `reason` | string | One-line human explanation of the verdict. |
| `verdict` | string enum | `safe`, `keep`, `needs_review`. Only `safe` candidates can be applied. |
| `evidence` | array of string | Human-readable facts behind the verdict, in order. Never `null`. Lines starting with `warning:` are warnings a client should highlight before acting. |
| `runner` | Runner, **optional** | Only on a `safe` `pnpm_store`. Omitted (not `null`) otherwise. |

### Runner (pnpm)

| Field | Type | Notes |
|---|---|---|
| `exec` | string | Absolute path of the binary (`pnpm` or `corepack`). |
| `version` | string | pnpm version, e.g. `10.33.0`. |
| `corepack` | bool | True when run as `corepack pnpm@<version>`. |
| `active` | bool | True when this is the pnpm on `PATH`. |
| `store_path` | string | The store directory this runner reports. |

### Totals

| Field | Type | Notes |
|---|---|---|
| `reclaimable_bytes` | integer | Sum of `bytes` over `safe` candidates only. |
| `by_kind` | object: kind to integer | Same sum per kind. Every known kind is present, with `0` when empty. |

### ScanError

| Field | Type | Notes |
|---|---|---|
| `path` | string | |
| `kind` | string enum | `permission`, `not_found`, `other`. |
| `message` | string | OS message, for display only. |

## Apply events (`apply --json`)

One JSON object per line (NDJSON), UTF-8, `\n`-terminated, flushed as they happen. The `event` field discriminates.

1. Exactly one `start`, first.
2. Zero or more `candidate`, one per requested ID, in processing order (deepest path first).
3. Exactly one `done`, last.

### `start`

| Field | Type | Notes |
|---|---|---|
| `event` | `"start"` | |
| `total` | integer | Number of `candidate` events that will follow. |
| `dry_run` | bool | True unless `--yes` was passed. |

### `candidate`

| Field | Type | Notes |
|---|---|---|
| `event` | `"candidate"` | |
| `id` | string | The requested ID. |
| `path` | string | Empty when the ID is not in the plan. |
| `kind` | string | Empty when the ID is not in the plan. |
| `status` | string enum | `would_remove` (dry run), `removed`, `skipped`, `failed`. |
| `reason` | string | Why it was skipped or failed; for success the fresh classification reason or the command that ran (`would run <cmd> from <dir>`, `<cmd>: <tool output summary>`). |
| `freed_bytes` | integer | The candidate's planned unique size; non-zero only for `removed` and `would_remove`. Not a free-space measurement. |

### `done`

| Field | Type | Notes |
|---|---|---|
| `event` | `"done"` | |
| `removed`, `would_remove`, `skipped`, `failed` | integer | Counts of the candidate events by status. |
| `freed_bytes` | integer | Sum of `freed_bytes`. |
| `dry_run` | bool | |

## Versioning

- **Additive changes keep `schema_version`.** New optional fields, new enum values (a new `kind`, `verdict`, error `kind`, event `status` or `event` type) and new keys in `by_kind` are additive.
- **Breaking changes bump `schema_version`.** Removing or renaming a field, changing a type or the meaning of a value, or making an optional field required.
- `apply` refuses a plan whose `schema_version` it does not support (exit 1).

Clients must therefore:

- Ignore unknown fields.
- Decode unknown enum values into an explicit "unknown" case instead of failing, and never treat an unknown verdict as selectable. Only the literal `safe` is.
- Ignore unknown event types in the apply stream.
- Refuse (and say so) a plan whose `schema_version` is greater than the one they were built for.

`fixtures/future/plan-unknown-fields.json` exercises these rules. It is not produced by the current CLI, so the Go round-trip test only checks that the CLI itself tolerates it.

## Fixtures

Paths are anonymized from a real scan (`/Users/demo/...`); IDs are recomputed for the anonymized paths, and totals agree with the candidates.

| File | Producer | Exit code | Shows |
|---|---|---|---|
| `plan.json` | `scan --json` | 0 | Every kind and verdict, a pnpm `runner`, warnings in evidence, empty `errors`. |
| `plan-with-errors.json` | `scan --json` | 0 | `not_found` and `other` errors. |
| `plan-permission-denied.json` | `scan --json` | 3 | `permission` errors with partial results. |
| `plan-empty.json` | `scan --json` | 0 | Nothing found; zeroed totals. |
| `apply-dry-run.ndjson` | `apply --json` | 0 | Dry run of one candidate of each actionable kind. |
| `apply-success.ndjson` | `apply --json --yes` | 0 | The same candidates, removed. |
| `apply-mixed.ndjson` | `apply --json --yes` | 4 | Removed, skipped (state changed, unknown ID, uv lock) and failed. |
| `future/plan-unknown-fields.json` | hand-written | n/a | Forward compatibility. |
