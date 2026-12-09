# PostgreSQL and Redis contract extraction

Audit completed: 2026-12-09. Read `database_schema.md` (all 2,853 lines) and `production_ready.md` (all 1,260 lines). No existing implementation or applicable ancestor AGENTS.md found. This is task evidence, not a competing task ledger; canonical progress remains `.engineering/state.json`.

## Binding ownership and reconciliation

- One PostgreSQL database; schemas `platform`, `identity`, `moderation`, `runtime`, `telegram`, `engagement`, `automation`, `analytics`, `profile`, `audit`.
- Canonical operational tenant is `(bot_id, chat_id)`; every group-owned row has both and composite FK to `platform.group_bot_assignments`.
- Use `database_schema.md` as canonical filename; its header's `database-schema.md` is stale. Checker filename is `Content-Checker-Engine.md`, not legacy `content_checker_engine_srs.md`.
- Durable Telegram queue is `telegram.action_jobs`, attempt history `telegram.action_attempts`. `production_ready.md`'s `action_outbox` is a conceptual name for these, not an additional table. Add `UNKNOWN` as a durable action status because approved retry contract requires it; expire an abandoned non-idempotent PROCESSING job to UNKNOWN, not automatic replay.
- Redis is sole shared runtime cache. Flood, message limit, AutoAnswer cooldowns, interactive sessions belong in Redis; no process-local counter or PostgreSQL session substitution.
- Redis namespaces/TTL in DB §19 are conceptual, not frozen final serialization. Lead must freeze exact serialization and TTL. Counters include bot/group/user and bounded expiration. Sessions bind bot/group/user/private chat, expire, validate before consuming callback, and are not durable business data.
- Policy changes plus revision increment, revision metadata, outbox event and audit commit atomically. Payloads derive from relational authoritative rows, not revision JSON. Payload publication precedes atomic Redis active-pointer switch. Reject downgrade, hash mismatch, incomplete scope and schema. Startup/reconnect/periodic reconciliation required; Redis Pub/Sub alone insufficient.
- Migration inventory puts group_owner_links before identity.users and warning_records before moderation_cases: resolve FK dependency with delayed constraints or create referenced tables earlier within transactions. Preserve logical 0001–0010 order.
- Runtime credentials must not own schemas or be superuser; use migrator separately. Audit append-only privileges deny runtime UPDATE/DELETE.

## Complete migration inventory

1. `platform`: bot_accounts, groups, group_bot_assignments, group_owner_links, group_capabilities, group_chat_id_aliases.
2. `identity`: users, group_memberships, group_membership_events, role_definitions, permission_catalog, role_permissions, group_role_assignments, user_permission_overrides, user_exemptions.
3. `moderation`: group_policies, lock_policies, strict_type_policies, filter_terms, warning_policies, warning_records, moderation_cases, case_violations, member_restrictions, enforcement_actions.
4. `runtime`: group_policy_heads, policy_revisions, policy_outbox.
5. `telegram`: webhook_states, update_inbox, action_jobs, action_attempts.
6. `engagement`: welcome_configs, force_add_configs, force_add_progress, force_join_configs, force_join_targets, auto_answer_triggers, auto_answer_responses, group_rules, group_links, group_nicknames, sticker_packs, sticker_pack_items.
7. `automation`: scheduled_jobs, job_executions.
8. `analytics`: group_daily_stats, user_daily_stats, analytics_event_receipts.
9. `profile`: bot_user_profile_attributes, group_user_profile_attributes (feature disabled until consent/privacy contract approved).
10. `audit`: audit_events.

## Required integrity

- UUID internal keys; int64 Telegram IDs; TIMESTAMPTZ timestamps. SQL parameterization; bounded pool.
- Unique membership bot/group/user; active role per user/group; override bot/group/user/permission; active exemption bot/group/user/feature; lock bot/group/code; filter bot/group/normalized/mode; moderation case bot/update/revision; policy bot/group/revision; action global stable idempotency key; scheduled job/window; analytics receipt consumer/bot/update.
- Composite tenant FKs also apply to children of UUID parent: case violations, warning case, enforcement case, action enforcement, response trigger, scheduled executions where appropriate. Parent `(id,bot_id,chat_id)` must be unique to support them.
- Partial indexes active roles/restrictions and pending inbox/action/outbox/jobs. Checks on state enums, nonnegative counters, positive thresholds/windows, duration/range validity, schedule slots 1–5.
- Exemptions are separate from roles. OWNER derives solely from verified group_owner_links; ordinary role assignment restricted to MODERATOR/VIP. Telegram admin status separate.
- Filters normalize before persistence; all actions DELETE/WARN/BAN/MUTE supported. Filter history and audit kept when clearing. Warning records marked CLEARED/REVOKED rather than deleting history.
- AutoAnswer maximum 20 responses: trigger row lock plus count and insert transactionally.
- Restrictions and durable expiry jobs commit together. Replacing a restriction increments state_version; expiry must compare expected state/version.
- Analytics receipt and increments same transaction. No complete message text required for aggregates.
- Inbox accepted before HTTP 2xx; unique bot/update dedup. Purge payload post-processing according approved retention; unapproved retention is release decision, not invented guarantee.
- Outbound action attempts are durable before network call; success only after Telegram confirmation. Unknown outcomes never blind-retry non-idempotent actions.

## Proposed repository API to freeze with lead

Use Go module name chosen by lead; repository package `internal/store`; pgx v5 pool. Domain types live in lead-owned `internal/domain` or equivalent. Store owns SQL only. Methods always accept context; group operations require typed Scope.

```go
type Scope struct { BotID, ChatID int64 }
type Store struct { /* private pgxpool.Pool */ }
func Open(ctx context.Context, dsn string, maxConns int32) (*Store, error)
func (s *Store) Close()
func (s *Store) Ping(ctx context.Context) error
func Migrate(ctx context.Context, dsn string) error
// migrations embedded in internal/store/migrations; schema_migrations version + checksum.

// Shared transaction boundary: closure receives a scoped repository, never raw SQL to transport/checker.
func (s *Store) InTx(ctx context.Context, scope Scope, fn func(Tx) error) error
// Root can instead own specific atomic application-level Store methods to avoid Tx API surface.

// Inbox: nullable tenant for pre-registration/private updates, immutable original update identity.
AcceptUpdate(ctx, botID, updateID int64, chatID *int64, kind string, payload []byte) (inserted bool, err error)
ClaimUpdates(ctx, owner string, limit int, lease time.Duration) ([]InboxItem, error)
CompleteUpdate(ctx, botID, updateID int64, owner string) error
RetryUpdate(ctx, botID, updateID int64, owner, code string, next time.Time, terminal bool) error

// Policy reads in repeatable-read transaction to avoid mixed revisions; writes use head FOR UPDATE.
LoadPolicies(ctx) ([]PolicyPayload, error)
LoadPolicy(ctx, scope Scope) (PolicyPayload, error)
MutatePolicy(ctx, scope Scope, actor int64, mutation PolicyMutation) (revision int64, err error)
PendingPolicies(ctx, limit int) ([]PolicyEvent, error)
MarkPolicyPublished(ctx, eventID string, revision int64) error
MarkPolicyRetry(ctx, eventID, code string, next time.Time) error

// Actions: queue logical enforcement and durable action job in same transaction.
EnqueueAction(ctx, action Action) error
ClaimActions(ctx, owner string, limit int, lease time.Duration) ([]Action, error)
StartActionAttempt(ctx, id, owner string) (attempt int, err error)
FinishAction(ctx, id, owner string, attempt int, outcome ActionOutcome) error
// Unknown/lease recovery policy must be frozen at claim boundary.

// Jobs: unique logical occurrence and guarded expiry mutation.
ClaimJobs(ctx, owner string, limit int, lease time.Duration) ([]Job, error)
CompleteJob(ctx, id, owner string, outcome JobOutcome) error
```

Lead must freeze concrete payload, mutation, action and job types before repository implementation. High-level atomic methods for registration, role/filter changes, warnings and moderation decisions are preferable to generic SQL escaping ownership.

## Verification to implement

- Migrations clean and idempotent; checksum drift rejected; serialization lock blocks concurrent runners.
- Cross-bot/group FK rejection including UUID children; invalid role/permission and status rejection.
- Inbox/update/action/case/job/analytics idempotency; warning threshold concurrency; transaction rollback including outbox insertion failure.
- Strict per-group ordered inbox claiming; lease recovery fencing with owner/token; no old worker completion after lease loss.
- Runtime DB least privilege; audit updates/deletes rejected.
- Cold restart policy rebuild, missed Redis publication recover, policy read consistency and monotonic revision.
- Due expiry survives restart and cannot revert newer role/lock/restriction state.
- Isolated PostgreSQL backup/restore and repository query benchmarks.

## Source-open behavior (do not silently enable)

SetOwner/RemOwner transfer, AutoLock five recurrence modes, ASL consent/privacy, global nickname scope, exact UPanel inheritance and warning threshold semantics, retention periods, statistics formulas beyond defined counts. Conservative defaults must be recorded by lead. Feature tables still exist; lack of behavior evidence is not reason to omit approved schema.
