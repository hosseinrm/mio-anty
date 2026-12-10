# Software Requirements Specification (SRS): Two-Tier Content Filtering System (Global Default + Per-Group Overrides)

**Project:** `mio-anty` (Go 1.26 Modular Monolith)  
**Target Subsystem:** `internal/checker`, `internal/redisstate`, `internal/store`, `internal/commands`, `cmd/tgm`, `scripts/`  
**Status:** Approved for Implementation  

---

## 1. Purpose & Problem Statement

Currently, `mio-anty` supports only per-group custom word filters stored in PostgreSQL and cached in per-group in-memory policy snapshots. New groups start with an empty filter list, requiring manual configuration by every group admin.

This specification defines a **Two-Tier Overlay Filtering Architecture** that provides:
1. A **Global Default Filter List** active by default for all groups, updatable at runtime without rebuilding or redeploying the binary.
2. **Per-Group Customizations (Delta/Overrides)** allowing each group to add custom blocked words (`DENY`), exempt specific words from the global default list (`ALLOW`), or toggle the global default list on/off (`use_default_filter`).
3. **Zero-DB / Zero-Network Hot Path** preserving sub-10 microsecond evaluation latency and near-zero heap allocations.

---

## 2. Hard Invariants & Non-Functional Requirements (NFRs)

1. **NFR-01 (Zero DB & Zero Network on Hot Path):** Message evaluation in `internal/checker` MUST NOT execute any PostgreSQL queries or Redis network calls. All matching MUST execute strictly against pre-compiled, immutable L1 in-memory structures via `atomic.Pointer` with zero mutexes/locks.
2. **NFR-02 (No PostgreSQL Storage for Global Words):** The global default word list MUST NOT be stored in PostgreSQL. Its cold/L2 persistence layer is Redis (backed by existing `appendonly yes` / `appendfsync everysec`) seeded from an embedded file.
3. **NFR-03 (Memory Efficiency):** Global default words MUST be compiled and stored **once** per Go process in a shared `GlobalFilterManager`, never duplicated inside per-group `Snapshot` structs.
4. **NFR-04 (Performance Budget):** `BenchmarkFullEvaluation` MUST remain in the single-digit microsecond range (`< 10 µs/op`) with minimal allocations (`0–2 allocs/op` on the hot path).
5. **NFR-05 (Normalization Parity):** Every word ingested (seed file, CLI import, SuperAdmin PV, Group Admin command) MUST pass through the exact same normalization pipeline in `internal/model/text.go` used at message evaluation time.
6. **NFR-06 (Container Hardening Compatibility):** Must remain 100% compatible with `read_only: true`, `cap_drop: [ALL]`, non-root UID/GID `65532:65532`, and `tmpfs` `/tmp`. No runtime writes to the container root filesystem.
7. **NFR-07 (Multi-Node Consistency):** Changes to the global list on any node or via CLI MUST propagate to all running `app` instances via Redis Pub/Sub within `< 1s`, with a periodic reconciliation fallback.
8. **NFR-08 (Go-Only Purity):** No non-Go application runtime files. Follow existing idioms, structured `log/slog` logging, and error handling conventions.

---

## 3. Target Architecture (L1 RAM + L2 Redis + Per-Group Delta)

```text
                       [Message Arrival — Hot Path]
                                    │
                  (0 DB Queries, 0 Redis Calls, 0 Locks)
                                    ▼
┌─────────────────────────────────────────────────────────────────────────┐
│ Go Process L1 RAM                                                       │
│  1. GroupSnapshot.CustomDenyMatcher  ──► Match? ──► VIOLATION (custom)  │
│  2. If GroupSnapshot.UseDefaultFilter == true:                          │
│     GlobalFilterManager.Load().MatchWithExclusions(                     │
│         normText, GroupSnapshot.CustomAllow)                            │
│       └─► Any matched global word NOT in CustomAllow?                   │
│             └─► Yes ──► VIOLATION (global_default)                      │
└───────────────────▲─────────────────────────────────▲───────────────────┘
                    │ (Startup / Pub/Sub / Reconcile) │ (Startup / Pub/Sub)
     ┌──────────────┴──────────────┐   ┌──────────────┴──────────────┐
     │ Redis L2 (Global Default)   │   │ Existing Policy Manager     │
     │ Set:  global_filter:words   │   │ Ch:  tgm:v1:policy:changed  │
     │ Flag: global_filter:seeded  │   │ PG:  Group Delta only       │
     │ Ch:   global_filter:changed │   │  - use_default_filter       │
     │ Seed: //go:embed .txt file  │   │  - custom DENY / ALLOW      │
     └─────────────────────────────┘   └─────────────────────────────┘
```

---

## 4. Data & Storage Specification

### 4.1 Embedded Seed File (`internal/checker/seeds/default_filters.txt`)
- Plain UTF-8 text file embedded via `//go:embed`.
- Format: one word/phrase per line; ignore empty/whitespace-only lines and lines starting with `#`.
- Include a clean, minimal starter set of baseline words (and comments explaining format) so the seed mechanism is functional and testable out of the box.

### 4.2 Redis L2 Schema (`internal/redisstate/global_filter.go`)
- **Keys & Channel:**
  - `tgm:v1:global_filter:words` (`SET`): normalized global filter words.
  - `tgm:v1:global_filter:seeded` (`STRING`): idempotent seed guard flag (`"1"`).
  - `tgm:v1:global_filter:changed` (`PUBSUB CHANNEL`): invalidation/reload notification payload (e.g., unix timestamp or revision counter).
- **Idempotent Seeding Rule (`EnsureSeeded`):**
  - On startup, execute atomic `SET tgm:v1:global_filter:seeded "1" NX`.
  - Only if `SET NX` succeeds (first-ever boot on a fresh Redis), normalize and `SADD` all words from `default_filters.txt` into `tgm:v1:global_filter:words`.
  - If the flag already exists, do NOT re-insert seed words (ensuring words intentionally removed by SuperAdmin never reappear after restart).
- **Required Methods:**
  - `EnsureSeeded(ctx context.Context, rawWords []string) (seeded bool, count int, err error)`
  - `ListGlobalFilters(ctx context.Context) ([]string, error)`
  - `AddGlobalFilters(ctx context.Context, normWords ...string) (added int64, err error)` (must publish to `tgm:v1:global_filter:changed` if `added > 0`)
  - `RemoveGlobalFilters(ctx context.Context, normWords ...string) (removed int64, err error)` (must publish to `tgm:v1:global_filter:changed` if `removed > 0`)
  - `SubscribeGlobalFilterChanges(ctx context.Context)` (or integrate into existing Redis Pub/Sub subscriber loop)
- **Redis ACL Alignment:**
  - Inspect `scripts/init-secrets.py` (and any ACL templates/tests). Ensure the `tgm` Redis user has explicit permissions for `tgm:v1:global_filter:*` keys (`+@read`, `+@write`, `+@set`) and Pub/Sub channel `tgm:v1:global_filter:changed`.

### 4.3 PostgreSQL Per-Group Delta (`internal/store/migrations/0021_filter_overrides.sql`)
- **Inspect First:** Read `internal/store/migrations/0003_moderation.sql` and `internal/store/policy.go` to match exact existing table names, column names, constraints, and `tgm_app` grants.
- **Required Schema Changes:**
  1. Add `use_default_filter BOOLEAN NOT NULL DEFAULT TRUE` to the group policy/settings table.
  2. Add `action TEXT NOT NULL DEFAULT 'DENY' CHECK (action IN ('DENY', 'ALLOW'))` to the group filter words table.
  3. Ensure uniqueness on `(group_id, word_norm)` (or the existing tenant/group + normalized word unique key) so a word cannot simultaneously be both `DENY` and `ALLOW` for the same group.
  4. Verify `tgm_app` role retains least-privilege `SELECT/INSERT/UPDATE/DELETE` permissions without superuser escalation.
- **Migration Integrity:** Ensure `TestEmbeddedMigrationsOrderAndIntegrity` reflects the new `0001..0021` sequence cleanly.

---

## 5. Hot-Path Evaluation Logic (`internal/checker/`)

### 5.1 `GlobalFilterManager` (`internal/checker/global_filter.go`)
- Holds `matcher atomic.Pointer[<ExistingMatcherType>]`, `wordCount atomic.Int64`, `ready atomic.Bool`.
- **Startup Lifecycle:**
  1. Call `EnsureSeeded` with embedded seed words.
  2. Call `ListGlobalFilters` from Redis, compile immutable matcher, swap into `atomic.Pointer`, set `ready = true` and update `wordCount`.
- **Live Sync:**
  - Listen on `tgm:v1:global_filter:changed`; on event, reload from Redis, compile a brand-new immutable matcher off the hot path, and atomically `Store()` the new pointer.
  - Run periodic fallback reconciliation (aligned with `RECONCILE_INTERVAL` or a dedicated 5-minute ticker) to recover from missed Pub/Sub messages during transient Redis disconnects.
  - On transient reload failure, log a structured warning and **retain the last known good matcher** (fail-safe, never wipe L1 cache on Redis blip).

### 5.2 Group `Snapshot` Updates (`internal/checker/snapshot.go`)
- Extend per-group `Snapshot` with:
  - `UseDefaultFilter bool`
  - `CustomAllow map[string]struct{}` (nil/empty when group has no overrides, avoiding allocation overhead)
- Existing `CustomDeny` matcher compiles only entries with `action == 'DENY'`.

### 5.3 Exclusion-Aware Matching (`internal/checker/filter.go` & `engine.go`)
- **Critical Edge Case (Mixed Allowed + Forbidden Words):**
  If a message contains BOTH a word exempted via `CustomAllow` AND another forbidden word from the Global Default List, the matcher **MUST NOT** short-circuit on the first match and return `ALLOW`.
- **Required Algorithm:**
  1. Check `GroupSnapshot.CustomDeny` matcher first. If matched → return Violation (source: `custom_filter`).
  2. If `GroupSnapshot.UseDefaultFilter` is `true`:
     - Load `gm := engine.globalFilter.Load()`.
     - If `gm != nil`: invoke `gm.MatchWithExclusions(normText, GroupSnapshot.CustomAllow)`.
     - `MatchWithExclusions` iterates over all candidate matches in `normText`:
       - If a matched word exists in `CustomAllow`, ignore it and continue scanning.
       - On the first matched word NOT in `CustomAllow`, immediately return `(matchedWord, true)` → Violation (source: `global_filter`).
     - If `len(CustomAllow) == 0`, fast-path directly to standard `Match(normText)` with zero map lookups.

---

## 6. Management Interfaces (Single Entry Point via `tgm` Binary)

Direct manual editing of Redis or DB is forbidden. All mutations must go through normalized `tgm` interfaces:

### 6.1 Group Admin Commands (`internal/commands/policy.go`)
Follow existing Persian/English command conventions and permission checks in `internal/commands/`:
1. **Add Filter Word (Group):**
   - Normalize input via `internal/model/text.go`.
   - If word currently exists as `ALLOW` in this group:
     - If word is in the Global Default List → delete the `ALLOW` override (restoring default block).
     - Otherwise → upsert as `action = 'DENY'`.
   - Else → upsert as `action = 'DENY'`.
   - Trigger existing group policy revision + Redis Pub/Sub (`tgm:v1:policy:changed`).
2. **Remove Filter Word (Group):**
   - Normalize input via `internal/model/text.go`.
   - If word exists in group's `CustomDeny` → delete it from group table.
   - If word exists in the Global Default List (check via `GlobalFilterManager.Contains(normWord)`) → upsert `action = 'ALLOW'` for this group so the word is exempted for this group.
   - Trigger existing group policy revision + Redis Pub/Sub.
3. **Toggle Global Default Filter (Group):**
   - Add command/toggle to set `use_default_filter = true | false` for the group and publish policy change.

### 6.2 SuperAdmin Telegram PV Commands
- Restricted strictly to configured SuperAdmin / Bot Owner IDs (align with existing owner/superadmin authorization logic in the codebase).
- Commands in private chat:
  - `/gfilter add <word1> [word2 ...]` — normalize, `AddGlobalFilters`, reply with count added.
  - `/gfilter remove <word1> [word2 ...]` — normalize, `RemoveGlobalFilters`, reply with count removed.
  - `/gfilter count` or `/gfilter list` — display total count (and safe truncated/paginated preview to respect Telegram 4096-char limit).

### 6.3 CLI Subcommand (`cmd/tgm/main.go`)
Add `tgm global-filter <subcommand>` supporting the same secret-file env vars (`REDIS_ADDR`, `REDIS_USER`, `REDIS_PASSWORD_FILE`) so operators can run `docker compose exec -T app /app/tgm global-filter ...`:
- `tgm global-filter add <word...>`
- `tgm global-filter remove <word...>`
- `tgm global-filter import [--file <path>]` (reads from `stdin` if `--file` omitted; parses line-by-line UTF-8, strips `#` comments and blanks, normalizes, batches `SADD`, publishes Pub/Sub event, prints summary JSON/text).
- `tgm global-filter list` (prints sorted normalized words to `stdout`, one per line — usable for backups).

---

## 7. Observability, Security & Disaster Recovery

1. **Health Endpoint (`/health/dependencies`):**
   - Add `global_filter_ready: bool` to dependency health payload.
2. **Prometheus Metrics (`/metrics`):**
   - `tgm_global_filter_words_total` (Gauge): current number of compiled words in L1 `GlobalFilterManager`.
   - `tgm_global_filter_reloads_total{result="ok|error"}` (Counter): tracks live reloads.
3. **Backup & Restore (`scripts/backup.sh`, `scripts/restore.sh`, `scripts/restore-test.sh`):**
   - Update `scripts/backup.sh` to also export `tgm:v1:global_filter:words` (via `tgm global-filter list` or Redis `SMEMBERS`) into a companion `.txt` artifact with a SHA-256 checksum alongside the PostgreSQL dump.
   - Update `scripts/restore.sh` and `scripts/restore-test.sh` to verify and restore the global filter snapshot cleanly if present.
4. **Secret Hygiene:** Never log Redis passwords or raw secrets in CLI or runtime logs.

---

## 8. Verification & Acceptance Criteria (Mandatory Gates)

Implementation is NOT complete until ALL of the following pass with zero skips on affected suites:

1. **Unit & Concurrency Tests (`go test -race -count=1 ./...`):**
   - `TestGlobalFilterMatchWithExclusions`:
     - Word in Global only + `UseDefaultFilter=true` → `VIOLATION`.
     - Word in Global + `UseDefaultFilter=false` → `ALLOW`.
     - Word in Global + in `CustomAllow` → `ALLOW`.
     - **Mixed message** containing one `CustomAllow` word AND one other Global word → `VIOLATION`.
     - Word in `CustomDeny` + `UseDefaultFilter=false` → `VIOLATION`.
   - `TestGlobalFilterConcurrentSwapRace`: concurrent hot-path `Evaluate` goroutines while continuously swapping `GlobalFilterManager` under `-race`.
   - `TestGlobalFilterCommandWorkflow`: Group Admin removing a global word creates `ALLOW` override; re-adding it removes `ALLOW` override.
2. **Live Integration Tests (`./scripts/ci.sh` & `./scripts/integration.sh` with `-race`):**
   - Migration `0021_filter_overrides.sql` applies cleanly on fresh and existing schemas; `TestEmbeddedMigrationsOrderAndIntegrity` passes (`0001..0021`).
   - **Idempotent Seeding Test:** Boot → seed populates Redis → remove one seeded word → recreate `GlobalFilterManager` → confirm removed word does NOT return.
   - **Cross-Node Pub/Sub Sync Test:** Two `GlobalFilterManager` instances connected to live Redis; `AddGlobalFilters` on instance A updates instance B's L1 RAM automatically within timeout.
   - **CLI Import Test:** Piping a multi-line text with comments and unnormalized Persian/Arabic characters (`ك`/`ي`/ZWNJ) into `global-filter import` normalizes and syncs correctly.
3. **Performance Benchmarks (`go test -bench=. -benchmem -run=^$ ./internal/checker/...`):**
   - Confirm `FullEvaluation` latency and `allocs/op` do not regress significantly compared to baseline (`~5.5 µs/op`, `1 alloc/op`).
4. **Local Stack & DR Verification:**
   - `./scripts/deploy.sh`, `./scripts/smoke.sh`, and `./scripts/restore-test.sh` all exit `0`.

---

## 9. Agent Execution Protocol

1. **Inspect First:** Before editing any code, inspect:
   - `internal/checker/filter.go`, `snapshot.go`, `engine.go`
   - `internal/model/text.go`
   - `internal/store/migrations/0003_moderation.sql`, `internal/store/policy.go`
   - `internal/redisstate/` (existing Pub/Sub & client patterns)
   - `internal/commands/policy.go`
   - `cmd/tgm/main.go`
   - `scripts/init-secrets.py`, `scripts/backup.sh`, `scripts/restore.sh`, `scripts/restore-test.sh`
2. **Minimal, Idiomatic Diff:** Reuse the existing word matcher data structure and normalization helpers rather than duplicating logic.
3. **No Test Cheating:** Never skip tests, relax SQL constraints, or disable `-race`.
4. **Final Output:** Provide a concise summary of files added/modified, benchmark before/after comparison, and command exit codes for `ci.sh`, `integration.sh`, `deploy.sh`, `smoke.sh`, and `restore-test.sh`.