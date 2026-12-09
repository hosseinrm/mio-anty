# PostgreSQL repository verification

Verified 2026-12-09 against the isolated synthetic local PostgreSQL 18.7 deployment on Docker network `tgm-v1-dev_tgm-backend`, using separate migrator/runtime credentials supplied by mounted secret files. No live Telegram request, public port, production database, or secret value was used in this verification.

## Final changes

- Preserved all ten business schemas and the complete 54-table implemented inventory, including the consent-disabled profile schema. Startup checks verify every expected table through PostgreSQL catalogs, reject superuser/database-owner/schema-owner membership credentials, and reject runtime audit mutation privileges. Runtime still cannot read profile tables.
- Inbox claims are bot-bound, preserve per-chat update order, and fence expired workers. Acceptance serializes bounded pending quota accounting, acknowledges duplicates even at saturation, and releases capacity only on the first committed terminal transition. Restart quota reconciliation shares the quota row lock. ProcessInbox locks the durable origin, permitting an unregistered-group setup reply only to that exact origin.
- Outbound validation rejects foreign negative group destinations and explicit/payload user mismatches while permitting an authorized private panel destination with a registered group scope. Changed tenant, method, user, meaningful metadata or body under an existing action idempotency key returns ErrConflict. Payload comparison normalizes nested JSON key formatting and retains caller options in the identity.
- Durable attempts are committed before network execution. A second attempt cannot start on the same unfinished lease. Completion reloads the stored action identity/payload; expired or cross-bot workers cannot finish or retry. Unsafe abandoned operations become UNKNOWN with an attempt record and are never blindly replayed.
- Safe desired-restriction retries are cancelled when their original restriction version is replaced/revoked/expired. Completion only changes the recorded matching version. Explicit queue sequence ordering keeps KICK ban/unban ordered and prevents later user-state operations overtaking unfinished earlier work.
- Scheduled jobs retain an immutable occurrence timestamp independently of retry backoff. Reusing a job key for a different tenant/type/body/occurrence conflicts. Job callbacks and execution receipts are atomic and expired workers are fenced. Private temporary-message deletion executes against its actual private destination.
- GROUP lock/unlock permissions, captured restoration state, policy revision, receipt, publication intent and audit now commit together. Temporary expiry jobs retain their original captured restoration semantics.
- Permission, exemption and content-restriction expiration timestamps round-trip in their respective per-key model maps. An unrelated policy rewrite preserves temporary expiry rather than making it permanent. Expired entries remain in projections for stable revision hashes; the checker owns evaluation against time.
- Group invite links use AES-256-GCM with random nonces, authenticated version framing and bot/group associated data. Configuration copies a single immutable startup key. Dedicated authenticated set/get/delete APIs keep links outside policy snapshots and audit metadata. Private invite text in the outbound queue is encrypted at rest and decrypted only in the claimed in-memory action. Confirmed CreateLink completion atomically stores the actual link and queues the encrypted result reply.
- Self-ASL deletion uses a narrow SECURITY DEFINER function with a fixed catalog search path and fully qualified tables. PUBLIC execution is revoked; runtime is granted only this deletion entry point, while profile creation/read permissions remain absent. The application API binds the bot and authenticated subject; audit records include only the subject and deleted count.
- Sticker packs now use durable CREATING/ACTIVE/DELETING/UNKNOWN/FAILED/DISABLED states. Operations enforce fresh group entertainment authority, bot/user ownership and unfinished-operation guards. Create/add remain unsafe to replay; pack/item state changes only on confirmed completion. Photo conversions require the actual uploaded file and unique identifiers. Deletion selects the owned persisted sticker file reference. Unknown outcomes protect packs from repeated mutation.
- Added bot-scoped queue metrics, pending policy age excluding SUPERSEDED revisions, denial auditing, and a one-query active policy-head inventory for reconciliation.

## Forward migrations

Applied and verified in sequence: `0015_job_occurrence.sql`, `0016_self_profile_deletion.sql`, `0017_pack_lifecycle.sql`, `0018_pack_original_status.sql`. Existing migrations were not edited. Migration 0018 explicitly removes the original restrictive pack-status check while retaining the new lifecycle check. Every integration fixture reruns the migration runner twice, exercising immutable checksum verification and repeatability against the applied inventory.

## Executed evidence

- `.engineering/evidence/store-integration.txt`: all 14 real PostgreSQL integration tests pass under `go test -count=1 -race -v ./internal/store`.
- Coverage includes tenant FK rejection, policy rollback and revision receipts, duplicate concurrent inbox acceptance, lane ordering and reclaim fencing, atomic inbox/actions, quota saturation/release, action identity conflicts, private expiry jobs, stale restriction cancellation, KICK sequencing, encrypted link confidentiality/tenant authentication, confirmed link results, private profile access denial/self deletion, atomic GROUP intent, per-key expiry preservation, and confirmed/unknown sticker-pack lifecycle.
- `.engineering/evidence/store-benchmarks.txt`: all nine real PostgreSQL control-plane benchmark paths pass with 20 measured iterations. Fixture: 100 filters, one promoted member and one permission override.

| Control-plane operation | Observed mean |
|---|---:|
| Membership lookup | 112 microseconds |
| Role projection query | 88 microseconds |
| Permission projection query | 59 microseconds |
| Load 100 filters | 210 microseconds |
| Build complete policy projection | 2.05 milliseconds |
| Claim inbox row | 426 microseconds |
| Claim outbound action including recovery | 1.48 milliseconds |
| Claim due scheduled job | 275 microseconds |
| Atomic analytics receipt/aggregation | 561 microseconds |

These are small local fixtures, not production capacity measurements or an SLO. Fixture setup/completion is excluded from claim timings. PostgreSQL restore verification is owned and reported by the release-validation agent, not repeated here.

## Explicit boundaries

- The encryption implementation supports one configured startup key. Preserve that key with encrypted backups; no untested online key-rotation guarantee is made.
- Pack and invite-link network behavior is tested through the application owner's synthetic Bot API integration, not a live Telegram account. Store tests prove durable state and confirmed-result transaction handling.
- UNKNOWN external effects require explicit reconciliation; the repository deliberately supplies no blind replay operation.
- ASL creation remains disabled pending consent/privacy approval. The self-deletion entry point does not enable profile reads or creation.
- No new temporary UPanel/exemption command syntax or uncertain recurrence/ownership behavior was invented. The repository preserves expiration metadata supplied by the approved domain model.
