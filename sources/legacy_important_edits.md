# Telegram Group Manager: Read First

This is the single entry point for engineering decisions, module ownership and agent execution. It consolidates the former master implementation prompt, recovery instructions and subsequent engineering refinements. Use the five original sources for their respective authority; use this file to find the exact requirement, contract, task and evidence. Repository documents are reference material, not authorization to expand the current user request.

## 1. Reading order and authority

The root has six main documents and two engineering skills. Read the relevant sections rather than repeatedly loading the complete SRS or historical worker conversations.

| Order | Document | Authority and use |
|---|---|---|
| 1 | [important_edits.md](important_edits.md) | Current engineering navigation, decisions and execution rules. |
| 2 | [Architecture v2](<telegram_group_manager_architecture_v2_final(1).md>) | A2 / TGM-ARCH-001 v2.0: service boundaries, ownership, security and architectural invariants. |
| 3 | [Master SRS v2](<telegram_group_manager_master_srs_production_blueprint_v2_final(2).md>) | TGM-MASTER-SRS-ENG-001 v2.0: requirements, contracts, commands and acceptance. Apply normative sections 19 and 21 over historical examples. |
| 4 | [Data Access and Flow Registry](DATA_ACCESS_AND_FLOW_REGISTRY.md) | TGM-SEC-DAR-001 v2.0: explicit permitted and denied flows, reconciled with SRS sections 19 and 21. Documentation is not proof of effective enforcement. |
| 5 | [Command reference](command_detail.md) | B2: documented command syntax, parameters and behavior. |
| 6 | [Workflow reference](detail.md) | B3: observed menus, setup and workflows. Unobserved behavior must not be invented. |

User instructions govern the requested scope. Architecture governs structural decisions; SRS governs implementation detail; the registry governs explicit access within those boundaries. Approved implementation decisions refine unspecified details without changing these authorities. Never broaden permission to resolve a contradiction. Preserve separate `ARCH-INV-*` and historical SRS `INV-*` namespaces; SRS section 21.1.1 supplies the crosswalk.

Exact source versions, SHA-256 hashes and accepted contract members are maintained in [.engineering/SOURCE_MANIFEST.json](.engineering/SOURCE_MANIFEST.json). The root architecture is byte-identical to the formerly referenced parent-directory copy. Current work must use the root copy; historical evidence retains its original captured paths and hashes.

The two required skills are [Professional Backend Logging](professional-backend-logging/SKILL.md) and [Professional Go Dockerization](professional-go-dockerization/SKILL.md). Read each skill and its task-relevant references before dependent implementation. Keep one shared logging approach and one Linux AMD64 deployment policy.

## 2. Repository and persistent state

```text
group-managment/
  important_edits.md
  telegram_group_manager_architecture_v2_final(1).md
  telegram_group_manager_master_srs_production_blueprint_v2_final(2).md
  DATA_ACCESS_AND_FLOW_REGISTRY.md
  command_detail.md
  detail.md
  professional-backend-logging/       # complete skill and references
  professional-go-dockerization/     # complete skill, references and validator
  services/<approved-module>/        # independently buildable Go services
  libs/                             # shared engineering components
  contracts/                        # typed contracts, generated code, SQL and releases
  docs/adr/                         # immutable rationale cited by accepted contracts
  .engineering/                     # canonical execution state and test provenance
```

Do not create empty service directories to imply implementation. Add deployment, operational or test artifacts when their work is implemented, within the approved ownership boundaries.

| Persistent artifact | Single responsibility |
|---|---|
| [RESUME.md](.engineering/RESUME.md) | Latest checkpoint and the next one to three executable actions. |
| [tasks.json](.engineering/tasks.json) | Canonical 75 work IDs, module ownership, dependencies, claims, status, acceptance and evidence. |
| [commands.json](.engineering/commands.json) | All 255 command IDs, exact ownership, feature disposition and acceptance state. |
| [gates.json](.engineering/gates.json) | F0-F5 integration/release gates and prerequisites. |
| [SOURCE_MANIFEST.json](.engineering/SOURCE_MANIFEST.json) | Source identity, frozen contract releases and candidate integrity. |
| [PROGRESS.md](.engineering/PROGRESS.md) | Generated view of the ledgers; never a separate editable status authority. |
| `.engineering/packets/`, `results/`, `evidence/` | Scoped assignments, immutable worker results and executed checks. |
| `.engineering/discovery/` | Reproducible generators, independent probes, fixtures and per-attempt evidence. Consult through task/result references. |
| `.engineering/history/`, `checkpoint-history.jsonl` | Historical provenance and recovery transitions; not active implementation instructions. |

Store new durable decisions in section 5 of this file and reference their IDs from tasks. Keep detailed test output in evidence, not in additional root prompts or competing status documents. Existing ADRs and rejected reviews remain evidence where frozen releases or repair history depend on their exact bytes.

## 3. Module ownership and source index

Exactly eleven logical services are approved. Agent work lanes may group services, but may not create new service boundaries or share another owner's database. The CORE work package owns shared foundations; it is not a twelfth service.

| Module | Sole responsibility | Approved service directory | SRS section 17 lines | Stable tasks |
|---|---|---|---|---|
| M01 | Telegram tokens/API, durable update intake and action execution | `services/telegram-edge/` | 6175-6610 | TASK-M01-01 through 07 |
| M02 | Commands, private sessions, callbacks and response rendering | `services/interaction-service/` | 6611-6999 | TASK-M02-01 through 06 |
| M03 | Group identity, lifecycle, assignment, capabilities and provisioning | `services/group-control-service/` | 7000-7406 | TASK-M03-01 through 07 |
| M04 | Human authorization, roles, permission templates and access revisions | `services/access-service/` | 7407-7782 | TASK-M04-01 through 06 |
| M05 | Moderation policy/cases, canonical snapshot builder, manifest, gates and recovery | `services/moderation-control-service/` | 7783-8352 | TASK-M05-01 through 11 |
| M06 | Group-affine local checking, immutable snapshot consumption and fenced results | `services/checker-runtime/` | 8353-8798 | TASK-M06-01 through 08 |
| M07 | Durable scheduling and requests to owning services | `services/automation-service/` | 8799-9169 | TASK-M07-01 through 06 |
| M08 | Engagement, welcome/rules/links, membership policies and owned media | `services/engagement-service/` | 9170-9635 | TASK-M08-01 through 08 |
| M09 | Deduplicated analytics, aggregates, rankings and reports | `services/analytics-service/` | 9636-9963 | TASK-M09-01 through 05 |
| M10 | Approved utility providers, bounded media processing and owned objects | `services/utility-service/` | 9964-10327 | TASK-M10-01 through 06 |
| M11 | Append-only audit, security incidents and authorized incident visibility | `services/audit-service/` | 10328-10614 | TASK-M11-01 through 04 |

Each service uses `cmd/server` and `internal/{domain,application,ports,adapters,transport,config}`. This is the OQ-041 disposition in SRS section 19, consistent with section 6.5; do not reopen the conceptual `usecase` versus `application` naming question. Keep domain code independent of infrastructure. Shared protobuf code remains in the independent `tgm.local/contracts` module; business ownership stays in services.

Use the exact task `source_refs` and acceptance mapping in `tasks.json` before coding. Shared reading locations in the unchanged SRS are:

| Concern | Normative source |
|---|---|
| Global requirements and invariant rules | Section 0, lines 376-670 |
| Go service layout | Section 6.5, lines 1451-1518; OQ-041 in section 19 |
| Original owner API inventory | Section 11.1, lines 2152-2202, supplemented by section 21.5 |
| Command catalogue | Section 15, lines 2921-6038; exact per-command references in `commands.json` |
| Decision/feature dispositions | Section 19, lines 10960-11042 |
| Owner persistence and migration rules | Section 21.2, lines 11169-11207 |
| Snapshot identity, Redis, activation and ordering | Section 21.3, lines 11208-11262 |
| Recovery and critical alerts | Section 21.4, lines 11263-11274 |
| RPC and human authorization | Section 21.5, lines 11275-11306 |
| Events, partitioning and durable processing | Section 21.6, lines 11307-11347 |
| Data flow and Object Storage lifecycle | Section 21.7, lines 11348-11369 |
| Durable intake and fenced side effects | Section 21.8, lines 11370-11379 |
| Compose, observability and privacy | Sections 21.9-21.10, lines 11380-11397 |
| Task refinements, IT-FIN-01 through 16, release gates | Section 21.11, lines 11398-11438 |

Line ranges are navigation aids bound to manifest hashes. If a source changes, refresh its index and impact analysis; never apply old line numbers to different bytes.

## 4. Engineering invariants

1. **Ownership and isolation.** PostgreSQL is authoritative. Every business entity has one owner. Use separate owner databases and migration/runtime/backup roles, scoped grants and applicable forced RLS. No cross-owner SQL, joins or application mounts of PostgreSQL volumes. M06 has no PostgreSQL credentials or connectivity. Bind tenant/group operations to `(bot_id, chat_id)` and separate BOT, GROUP and PRIVATE scopes explicitly.
2. **Authorization.** Deny unknown service identities, methods, commands, data projections, subjects, keys, objects, secrets and network edges. Workload authentication is distinct from human authorization. Scope callbacks, idempotency, events and object delivery. Ambiguous/stale authority cannot permit destructive effects.
3. **Canonical runtime.** One shared Redis; M05 is the sole canonical complete snapshot builder/writer. Payloads are immutable and generation/epoch/assignment are monotonic under the approved protocol. M06 evaluates from one verified immutable RAM materialization. Its normal hot path performs no PostgreSQL, synchronous RPC fan-out, per-message Redis access or Telegram API call.
4. **Cutover and fencing.** M05 durably coordinates manifest, quiescence/drain, prepare/ack, pointer activation, applied/ack, gate opening and current lease/fence. M03 must not publish a group as usable ACTIVE before required defaults and final activation. Reject stale decisions in M05 and stale dispatch in M01. Signature validation alone is not processing authority.
5. **Recovery.** Follow RAM -> canonical Redis -> M05 -> scoped owner API -> owning PostgreSQL -> canonical repair. Continue from RAM only with positively valid gate/lease proof; otherwise pause affected work. Missing owner data is an incident, not an empty default. Audit every fallback. Exceptional database recovery and cross-owner attempts require durable critical administrative alerts.
6. **Telegram durability.** M01 is the only token/Bot API boundary. Commit durable receipt, encrypted raw update and outbox before 2xx. Distinguish known commit, duplicate, conflict and unknown outcome. NATS outage does not discard accepted updates. Never claim exactly-once external API execution or blindly replay an irreversible uncertain action.
7. **Asynchronous work.** JetStream is at-least-once. Use exact physical routing, scoped durable consumers, inbox/outbox deduplication, revision checks, bounded queues/retries and durable quarantine. M06 proposes checks, M05 owns authoritative moderation, M01 executes Telegram effects, M07 requests owner use cases.
8. **Product limits.** Preserve every command ID and documented distinction. Unsupported or uncertain features stay individually disabled with an explicit reason and safe response. Telegram capabilities and retry_after must be honored. Do not invent complete rosters, hidden permissions or a generic product-level per-group message rate limit.
9. **Objects and deployment.** Include private S3-compatible Object Storage from the first integrated environment. M08/M10 own separate namespaces and metadata/staging/lifecycle; M01 obtains only scoped delivery access. Initial deployment is private Docker Compose with durable infrastructure volumes. Target `GOOS=linux GOARCH=amd64 GOAMD64=v1`. Do not impose artificial physical CPU/RAM quotas; software bounds and backpressure remain mandatory. Keep future orchestrator portability without speculative new services.
10. **Observability and security.** Reuse the shared structured NDJSON logger. Never log secrets, raw messages, profiles, SQL parameters, complete snapshots or arbitrary error text. Operational logs do not replace durable audit. Preserve genuine correlation/tracing context, classify failures and test overload/shutdown/sink failure. Collector, trace, metric, audit and alert delivery need their own evidence.

## 5. Consolidated decisions and resolved defects

These are engineering dispositions, not blanket claims that an entire module is verified. Full protocol details remain in the cited frozen artifacts. A change to service/data/security boundaries, snapshot consistency or externally visible behavior requires impact analysis and an ADR; product-owner approval is required when the change exceeds delegated scope.

| ID | Decision or correction | Exact authority/evidence |
|---|---|---|
| EDIT-01 | Reuse the existing Go project state. Initial discovery found no Git repository or earlier implementation in this checkout. A similarly named Rust bot is a different project. Use content hashes for checkpoints. | `.engineering/history/cleanup-2026-12-08/decisions.md`, REC-001 through REC-003; current manifest and ledgers. |
| EDIT-02 | The root architecture is now the current A2 location, with the same approved bytes. Keep the final v2 SRS active; its historical appendix and the older standalone SRS are evidence only. | Manifest `sources`, `historical_sources` and `relocations`; SRS sections 19 and 21. |
| EDIT-03 | Preserve 75 stable tasks and 255 command IDs. Separate contract prerequisites, code dependencies and runtime integration dependencies. A complete F0 gate is not a global block on coding that has its own frozen prerequisites. | `tasks.json` dependency fields; SRS section 21.11; no dependency cycles at the consolidation checkpoint. |
| EDIT-04 | DAR v2 incorporates approved SRS decisions while preserving explicit denials and historical DAR v1. Machine registry, topology and permissions remain inactive candidates; static validation does not activate grants. M06 audit uses durable JetStream/M11, never a new PostgreSQL outbox. | `DATA_ACCESS_AND_FLOW_REGISTRY.md`; `contracts/security/registry.yaml`; `.engineering/results/TASK-CORE-01/foundation-review-003.md`; original DAR v1 retained in discovery. |
| EDIT-05 | Snapshot encoding uses a strict versioned canonical writer, explicit complete projection sets, SHA-256 and Ed25519 over the exact authority tuple. Reject unknown/duplicate/noncanonical input. Exemption/bypass pairs require explicit approval; Exempt never implicitly bypasses ordinary locks. Empty synthetic catalogs enable nothing. Byte validation does not prove a live lease, gate or permission. | [ADR-ENG-001](docs/adr/ADR-ENG-001-foundation-contracts.md); `contracts/runtime/`; frozen payload release and golden vector. ADR-001's original pending status is historical; current acceptance is in the manifest. |
| EDIT-06 | Payload release 1.0.1 corrects metadata coverage to include both generated Go files and the descriptor. The previous ten members and all protocol/generated bytes are unchanged. Retain original 1.0.0 metadata and behavioral review. Generate new control descriptors separately and reject altered frozen bytes or partial/unbound inputs. | [ADR-ENG-002](docs/adr/ADR-ENG-002-payload-integrity-coverage.md); `contracts/releases/history/`; `.engineering/scripts/generate_contracts.py`. |
| EDIT-07 | Group owner SQL separates ten databases and forty roles; M06 has none. M11 dedup binds database-computed immutable semantic metadata as well as the supplied payload digest, so altered metadata cannot masquerade as replay. This is a bounded foundation, not complete business schemas. | `contracts/releases/owner-db-group-v1.json`; `.engineering/results/TASK-CORE-01/owner-db-review-002.md`; 433 executed owner-SQL checks. |
| EDIT-08 | M01 edge/M02 session DDL preserves transport scope, raw-update receipt/sequence/outbox and private callback state. Reconciliation atomically commits observation, state and result event; ATTEMPT and RECONCILIATION identities preserve UNKNOWN history without collisions. Bound provenance and message arrays; arrays are flat, one-based, positive, non-null and at most 100 entries. | [ADR-ENG-003](docs/adr/ADR-ENG-003-edge-session-foundation.md); frozen edge/session release; repaired 194-check run and independent 91-check follow-up. Original rejection remains historical. |
| EDIT-09 | M01 ingress accepts only its frozen five-variant profile over HTTPS at `POST /v1/telegram/webhook/{bot_route_id}`. Enforce singleton secret-header constant-time validation, 1 MiB strict JSON, exact scope derivation, transaction-scoped route checks and empty 204 only after known durable commit. Same identity/same raw bytes deduplicates; changed bytes conflicts. Transport ordering never grants user permission. | `contracts/releases/m01-http-ingress-v1.json`; `contracts/http/m01-ingress-v1/`; seven portable scope/AAD vectors; ingress review. Other update contexts remain disabled. |
| EDIT-10 | AES-256-GCM replay protection reserves a globally unique nonce using a logged positive 63-bit, CACHE 1, NO CYCLE sequence, committed separately before encryption. Nonce bytes are `TGM1` plus big-endian sequence. Fail closed on reservation uncertainty or disabled keys. Restored/forked databases require genuinely fresh encryption material for new writes; production detection, rotation and KMS remain unverified. | `contracts/releases/m01-replay-nonce-v1.json`; `contracts/releases/m01-update-inbox-v1.json`; 115 executed nonce checks and 47 current evidence checks. |
| EDIT-11 | Control API candidate repairs bind recovery replies to trusted assignment, bound sequence to signed int64, prohibit live leases/open gates in PENDING replies, and require future deadlines for successful QUIESCED tickets. These shape helpers do not authenticate peers or implement durable authority. Partial owner descriptors must still include original section 11.1 APIs before parent freeze. | `contracts/releases/runtime-control.v1.candidate.json`; `.engineering/results/TASK-CORE-01/control-review-002.md`; independent 93-boundary re-review. |
| EDIT-12 | Redis ACL globs do not validate numeric group grammar, exact colon count, immutable snapshot semantics, TTL or gate/lease authority. Enforce those in applications. Existing connections need containment on revocation. Fixture TLS does not prove production instance-to-ACL identity binding. | `.engineering/results/TASK-CORE-01/redis-review-001.md`; 2,744 real Redis mTLS checks plus 84 scoped review checks. |
| EDIT-13 | NATS empty allow lists require explicit deny-all in empty directions. Runtime identities cannot administer consumers/streams or use direct reads. Delayed NAK/backoff is explicit. Shared allowed audit subjects do not prove producer identity; forged producer headers remain an application concern. TGM_DLQ is inactive until exact bindings exist. | `.engineering/results/TASK-CORE-01/nats-acl-001.md`; 3,376 real NATS checks; repaired fixture and independent re-review pass within scope; no application publication or grant activation is inferred. |
| EDIT-14 | The shared bounded logger drops/counts overload rather than blocking request work. A partial sink write must be separated before the next JSON record; the repaired framing behavior passed independent re-review. This is framing recovery, not guaranteed log delivery; durable audit is separate. A blocked generic writer cannot be forcibly canceled by the adapter. | `libs/observability/`; `.engineering/results/TASK-CORE-01/shared-logging-review-002.md`; original failed review preserved. |
| EDIT-15 | The pinned pgx TLS/SCRAM integration requires a compatible certificate signature profile. Use ECDSA P-256/SHA256 for the tested PostgreSQL profile while retaining verify-full, hostname/CA validation, TLS 1.2+, SCRAM and channel binding. Do not weaken TLS to make tests pass. Snapshot Ed25519 signing is unchanged. | [ADR-ENG-004](docs/adr/ADR-ENG-004-postgres-tls-certificate-profile.md); actual failed attempts 001-005 and successful M01 runtime attempt 009. |
| EDIT-16 | Current local secret-file bindings pin material per immutable reference within the process, fail closed on mutation and enforce bot/purpose isolation. The executable currently admits only test/development environments. Logical database-size pressure is tested; physical disk monitoring and production secret/restore controls remain required. | `services/telegram-edge/internal/adapters/secrets.go`, `internal/config/config.go`, `internal/adapters/postgres.go`; runtime evidence below. |

| EDIT-17 | M01 ingress rejects query markers, empty charset values and ambiguous configuration keys. Independent repair review, native runtime attempt010, guarded race/vet/fuzz checks and actual hardened AMD64 image checks passed within scope. | `services/telegram-edge/`; `.engineering/results/TASK-M01-01/m01-intake-review-002.md`; `.engineering/discovery/m01-runtime/attempt-010/summary.json`. |
| EDIT-18 | CI uses a separate portable, pinned protobuf generator lock and compares all ten generated outputs byte-for-byte. Clean-copy verification rejects symlinks before input reads. The actual M01 image runs against isolated TLS PostgreSQL in CI; hosted GitHub execution is still unverified. | `deploy/ci/`; `.github/workflows/ci.yml`; clean-ci-checkout-004 and m01-ci-runtime-step-001 evidence; platform independent review. |
| EDIT-19 | M03 storage uses forced tenant RLS, immutable identities, serialized deferred prerequisite checks and safe alias lifecycle. Runtime writes remain denied. Stored confirmation/proof tuples do not authenticate remote owners or establish a live M05/M06 fence. | [ADR-ENG-006](docs/adr/ADR-ENG-006-m03-storage-contract.md); `contracts/releases/m03-storage-v1.json`; independent 11-assertion/29-operation review. |
| EDIT-20 | Add durable first-committing M01 request/origin context without changing frozen receipt/encryption bytes. Correlation and causation explicitly identify that ingress request. Legacy rows stay held without invented context; publication requires authenticated transport and a truthful legacy disposition. Strict envelope validation rejects control strings and invalid calendar/clock values. | [ADR-ENG-005](docs/adr/ADR-ENG-005-m01-receipt-context.md); `.engineering/discovery/m01-event-review/evidence-002.json`; `contracts/releases/m01-receipt-context-v1.json`. |

### Current frozen facets

Contract baseline is `PARTIALLY_FROZEN 0.1.0-foundation.6`: reviewed M03 storage and additive M01 receipt context join the prior six facets. Only the following exact facets are frozen; their parent contracts and F0 are not thereby complete. Manifest members and review hashes govern, not a broad filename or a worker's completion message.

| Facet | Version | Release |
|---|---|---|
| CT-RUNTIME-SNAPSHOT:payload-v1 | 1.0.1 | [runtime-snapshot-payload-v1.json](contracts/releases/runtime-snapshot-payload-v1.json) |
| CT-OWNER-DB-FOUNDATION:group-v1 | 1.0.0 | [owner-db-group-v1.json](contracts/releases/owner-db-group-v1.json) |
| CT-OWNER-DB-FOUNDATION:edge-session-v1 | 1.0.0 | [owner-db-edge-session-v1.json](contracts/releases/owner-db-edge-session-v1.json) |
| CT-M01-HTTP-INGRESS | 1.0.0 | [m01-http-ingress-v1.json](contracts/releases/m01-http-ingress-v1.json) |
| CT-M01-REPLAY-NONCE | 1.0.0 | [m01-replay-nonce-v1.json](contracts/releases/m01-replay-nonce-v1.json) |
| CT-M01-UPDATE-INBOX | 1.0.0 | [m01-update-inbox-v1.json](contracts/releases/m01-update-inbox-v1.json) |
| CT-M03-DB:storage-v1 | 1.0.0 | [m03-storage-v1.json](contracts/releases/m03-storage-v1.json) |
| CT-M01-RECEIPT-CONTEXT | 1.0.0 | [m01-receipt-context-v1.json](contracts/releases/m01-receipt-context-v1.json) |

## 6. Current implementation checkpoint

At the 2026-12-08 consolidation checkpoint, the ledger contains 75 tasks, 255 command forms, 55 historical OQs, 42 GRs and 65 module FRs plus seven FR-SYS requirements. CORE, M01-01 and M03-01 are IN_PROGRESS; F0 and F1 are IN_PROGRESS. No whole task is VERIFIED, and no product command is enabled. This accurately distinguishes reviewed foundation facets and real partial software from full task acceptance. Read [RESUME.md](.engineering/RESUME.md) for later changes and executable next actions.

Actual reusable software exists in `contracts/`, `libs/observability/` and `services/telegram-edge/`. M03 migration implementation now proceeds in its claimed module after storage-facet freeze. M01 includes an executable HTTPS server, strict parser, secret validation, scoped PostgreSQL adapter, durable intake, replay encryption, private health/readiness/metrics and bounded shutdown. Other service directories have not been populated merely to suggest progress.

The repaired real-process [M01 runtime attempt 010](.engineering/discovery/m01-runtime/attempt-010/summary.json) records 26 passing scoped checks, unchanged captured inputs and resource cleanup. It covers native AMD64 binary execution; real HTTPS and verify-full PostgreSQL; commit, duplicate, conflict and malformed/unauthorized intake; deferred COMMIT failure; concurrent group sequencing; disabled key; wrong CA; absent NATS; logical database storage pressure; PostgreSQL outage/restart; shutdown and emitted log privacy. It is local integration evidence, not complete IT-FIN-10, a production deployment or independent acceptance of the whole task.

M01 has scoped independent review, race/vet/fuzz, native AMD64 image build and real image/TLS PostgreSQL evidence. Remaining acceptance includes durable M11 security/conflict alerts, complete trace/collector integration, physical disk pressure, production key/restore controls, full Compose and required failure/load evidence. Receipt-context service integration and M03 migration execution have separate active claims. NATS application routing, remaining owner APIs/schemas, canonical gate/lease/recovery runtime and remaining services are still required. Preserve valid evidence; run only changed, missing or required checks. Exact current claims and evidence are in the ledgers.

## 7. Module-based agent execution

Only the lead edits canonical ledgers, shared contracts, common configuration and integration acceptance. Workers implement within a persisted claim's module paths and its result/evidence directories. Reviewers inspect relevant boundaries read-only and write their own probes/results. Never assign overlapping writes. Small `AGENTS.md` entry points in `services/`, `libs/`, `contracts/` and `.engineering/` link here for automatic scoped guidance. Reuse available agents and independent work lanes; if workers are unavailable or quota-limited, record that fact and follow the same packet protocol sequentially.

Before dispatch, save a packet in `.engineering/packets/<TASK-ID>/` containing the stable task and claim IDs, source paths/hashes and exact sections, FR/GR/INV/CT references, relevant frozen contract versions/member hashes, allowed/denied write paths and data flows, dependency classes, selected skill references, required deliverables, acceptance tests and reviewer. Use existing task records; do not invent a second task inventory or one task per function.

A worker result in `.engineering/results/<TASK-ID>/<claim-id>.md` must identify scope, changed files, implemented requirements, actual commands/exit codes, evidence paths, negative cases, assumptions, contract issues and next action. A worker report is a candidate for lead acceptance, not a task status change. Security/integrity work needs independent review, especially CORE, M01 durability/dispatch, M03 activation, M04 authorization, M05-11, M06 fencing and M11 audit.

The persisted lifecycle is `PENDING -> READY -> IN_PROGRESS -> IMPLEMENTED_UNVERIFIED -> REVIEW_REQUIRED -> VERIFIED`, with BLOCKED identifying a precise cause and unblock condition. Task-level DEFERRED requires explicit authorization and a cited source/decision, rationale and safety guard. A disabled product command is a separate feature disposition and does not count as implemented functionality. READY requires the task's own prerequisites, not every unrelated F0 artifact. VERIFIED requires its outputs, contracts, permissions, applicable acceptance/fault tests, independent review and integrated evidence to pass. Compilation, directory creation, service startup or a large test count alone cannot satisfy it.

For an interruption, confirm no worker is still writing, inspect actual artifacts and immutable evidence, then recover or reassign the claim. Do not erase rejected reviews, relabel old results under new inputs, repeat valid implementations or restart the project. A source/contract change requires an impact scan, coordinated versioning and proportionate invalidation/reverification.

## 8. Resume, validation and release

For development, read sections 1-7, `.engineering/RESUME.md`, the manifest and the selected task. Inspect current repository state, then validate persisted state:

```sh
python3 -B .engineering/scripts/check_state.py
python3 -B .engineering/scripts/progress.py
```

Use `.engineering/scripts/record_check.py --help` for immutable command evidence with pre/post input guards. Use `checkpoint.py --note ... --next ...` after each meaningful claim, implementation, test, review or decision transition. Record exact modified-file hashes, results, contract changes, blockers and one to three next actions. Regenerate progress from the canonical ledgers. Do not imply a Git commit exists when this checkout has no Git repository.

The existing contract checks are:

```sh
python3 -B .engineering/scripts/generate_contracts.py --check
GOWORK=off go -C contracts test -race ./...
GOWORK=off go -C contracts vet ./...
```

Select service unit, contract, real-infrastructure, race, fuzz, concurrency, failure, security and measured performance tests according to the task and SRS IT-FIN matrix. Do not rerun expensive valid suites merely for a fresh count. Isolated fixtures use synthetic data and must clean only their own resources. Never read protected credential input for development, print secrets, access live Telegram data, perform real moderation, expose public services, change host security/daemon settings, install system packages, globally prune resources, deploy or push without the required separate authorization. The protected local input was moved unopened to `.engineering/private/` and is excluded from source inventories and build contexts.

| Gate | Required integrated outcome |
|---|---|
| F0 | Synchronized registry, typed/versioned contracts, generated permissions, migrations, topology and foundational negative tests. |
| F1 | Durable M01 intake; M03/M04/M05/M08 authoritative records and authorization; M11 audit. |
| F2 | M05 canonical builder/manifest/gates/recovery, M03 activation and M06 immutable runtime/fencing. |
| F3 | Fenced M01 effects, M07 durable jobs and private M08/M10 Object Storage lifecycle. |
| F4 | M02 workflows, all command dispositions, M09 analytics and approved utility/media features. |
| F5 | All required end-to-end, security, failure, restore, performance, AMD64 image/binary and operational evidence. |

A gate organizes integration acceptance without unnecessarily serializing independent implementation. Production approval additionally requires environment-specific validation and owner review of the synchronized data-flow registry, snapshot cutover/fencing and recovery/critical administrative alerts with negative/failure evidence. A fully populated ledger or starting Compose stack is not production readiness.

## 9. Keeping the repository concise

Keep these six root documents as the human entry points. Update this file for new durable decisions, the ledgers for execution state, contracts for protocol truth, and module-local code/tests for implementation. Link exact IDs and evidence instead of copying the SRS, creating parallel prompts or scattering TODO/status files.

The obsolete standalone SRS, former master prompt and former root agent note were removed from the root after their useful guidance was consolidated. Their exact historical bytes and pre-cleanup inventory are preserved under `.engineering/history/cleanup-2026-12-08/` solely for provenance. The old logging wrapper directory was flattened without changing skill content. Disposable bytecode caches were removed. Accepted contracts, generated bindings, implementation, original five source contents and test evidence were preserved.

Future cleanup must distinguish redundant prose/caches from source authority, executable fixtures, frozen artifact members and failed-test provenance. Do not delete valuable evidence to make the project appear simpler or more complete.
