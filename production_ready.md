# Telegram Group Manager — Production Execution Plan

**File:** `production_ready.md`  
**Document type:** Operational Engineering Plan / Agent-Executable Task Specification  
**Version:** 1.0  
**Status:** Ready for controlled implementation  
**Language:** English  
**Primary implementation language:** Go  
**V1 deployment:** Docker Compose  
**V1 runtime:** One Go application + PostgreSQL + Redis

---

## 0. Executive Directive

This document is the single operational task plan for implementing the current V1 Telegram Group Manager.

The team must build the actual working software. This is not a request to redesign the product, recreate the former microservice architecture, or produce another planning document.

The implementation target is a modular Go application deployed as one application container, with separate PostgreSQL and Redis containers.

- **PostgreSQL** is the only authoritative store for durable business data.
- **Redis** is a rebuildable shared runtime cache, a policy-change notification channel, and the atomic store for ephemeral counters such as Flood and Limit.
- **Go in-memory Runtime Policy Snapshots** are immutable, per-group, read-optimized representations used by the Content Checker hot path.
- Normal permission and policy evaluation must not perform a PostgreSQL or Redis network lookup for each message.
- Webhook updates must be durably accepted before Telegram receives a successful acknowledgement.
- Policy updates must be committed to PostgreSQL before they are published to Redis and activated in the in-memory snapshot.
- Moderation actions that require reliable retry must be tracked durably.
- Docker Compose is the V1 deployment target.

**The latest simplified V1 decisions in this document supersede conflicting legacy microservice, NATS, object-storage, and distributed-snapshot deployment instructions.** Do not restore those older patterns unless the project owner explicitly changes the V1 architecture.

The developer agents are expected to make ordinary technical decisions independently, implement them, test them, and record the evidence. Do not interrupt the owner for routine design choices.

---

# 1. Scope and Non-Goals

## 1.1 V1 scope

The V1 implementation includes:

1. Telegram webhook intake and update validation.
2. Durable update inbox and duplicate-update protection.
3. Group and user identity handling.
4. PostgreSQL persistence and migrations.
5. Redis connectivity, cache publication, counters, and notifications.
6. In-memory immutable group runtime snapshots.
7. User role and permission evaluation.
8. Static checker registry derived from DigiAnti command documentation.
9. Dynamic group policies and word filters.
10. Content Checker Engine and deterministic moderation decisions.
11. Command parsing, authorization, and command execution.
12. Telegram action execution, including safe retry behavior.
13. Temporary restrictions and scheduled expiry.
14. Structured logging, metrics, health checks, and auditability.
15. Docker Compose, container hardening, CI/CD, backup, and rollback.

## 1.2 Explicitly excluded from V1

Do not implement these as part of this plan:

- Eleven independent business microservices.
- NATS or NATS JetStream.
- Kafka.
- Kubernetes or Docker Swarm.
- Distributed service-to-service gRPC.
- A separate Snapshot Builder service.
- Multiple competing shared caches.
- A second policy database.
- Object Storage as a mandatory platform dependency.
- Redis as an authoritative store for durable business data.

Telegram `file_id` and available Telegram metadata may be retained where sufficient. Add object storage only when a confirmed product requirement needs the application to own binary objects beyond Telegram's storage model.

## 1.3 No artificial host resource quotas

V1 must not impose arbitrary Docker CPU or memory quotas. Linux schedules CPU and manages memory.

This does not remove the need for bounded queues, connection pools, concurrency control, backpressure, memory profiling, and capacity monitoring. Those are correctness and stability controls, not artificial host resource caps.

---

# 2. Source Authority and Conflict Resolution

Agents must inspect the actual repository before changing code. File names in this section are expected source names; actual names may contain suffixes such as `(1)` or `(2)`.

## 2.1 Authority order for V1

| Priority | Source | Authority |
|---:|---|---|
| 1 | Latest explicit project-owner decisions represented by the simplified V1 direction | Binding V1 architecture decisions |
| 2 | `architecture.md` | Container, PostgreSQL, Redis, snapshot, network, port, startup, and recovery architecture |
| 3 | `Content-Checker-Engine.md` and the approved Content Checker requirements from the current project context | Checker behavior, cache use, permissions, filters, decisions, and acceptance behavior |
| 4 | Simplified main SRS, if present in the repository | Product-wide V1 requirements and module boundaries |
| 5 | `command_detail.md` | Observed DigiAnti command syntax, parameters, roles, side effects, and responses |
| 6 | `detail.md` | DigiAnti menus, workflow explanations, and operational clarifications |
| 7 | `important_edits.md` | Explicit project-specific corrections; inspect it before implementation |
| 8 | `DATA_ACCESS_AND_FLOW_REGISTRY.md` | Applicable security and data-flow principles, adapted to the single-application V1 |
| 9 | Older architecture/SRS versions | Historical reference only where not superseded by the current V1 decisions |

## 2.2 Mandatory legacy-document handling

Earlier documents describe an 11-service architecture with NATS, Object Storage, independent service databases, and distributed runtime components. Those deployment and service-boundary decisions conflict with the later simplified V1 direction.

For V1:

- Do not create M01–M11 as separate deployable services merely because an older document lists them.
- Do not introduce NATS, gRPC service meshes, or Object Storage from the legacy architecture.
- Retain applicable security principles: least privilege, tenant isolation, explicit data ownership, no secret leakage, and no unregistered data access.
- Adapt ownership to one Go application and one PostgreSQL database.
- Preserve product behavior from the DigiAnti command sources unless it conflicts with Telegram API capabilities or a later explicit product decision.

If `important_edits.md` exists in the repository, it MUST be read during the first repository audit. If it contradicts a current explicit V1 decision, the lead agent records the exact conflict and selects the latest explicit owner decision for V1. Do not silently discard the file.

## 2.3 Product-source interpretation

`command_detail.md` is the source for exact command syntax and documented command behavior. `detail.md` explains menus and workflows. The DigiAnti help export states that live group-specific settings could not be inspected because no group was associated during capture. Agents must not invent hidden settings-panel behavior and present it as source-confirmed.

The AI team is responsible for deriving the checker registry, permission rules, command-to-checker mapping, and sensible defaults from the available command documentation. These are implementation tasks, not reasons to stop and ask the owner to approve every individual rule.

For any behavior that is genuinely not documented, the implementation must use a conservative, clearly identified default or keep the unsupported behavior disabled. Record the assumption in the relevant code comment or task evidence. Do not fabricate a claim that DigiAnti documented it.

---

# 3. Target V1 Architecture

## 3.1 Deployable topology

Exactly three continuously running application/data containers are required:

| Compose service | Responsibility |
|---|---|
| `app` | All Go application modules: webhook, command handling, workers, checker, policy manager, action executor, background jobs, and observability |
| `postgres` | Durable business data, update inbox, policy records, outboxes, audit, and scheduled work |
| `redis` | Rebuildable runtime policy cache, revision pointers, Pub/Sub, Flood/Limit counters, and temporary state |

A one-shot migration command may use the same `app` image. It is not a fourth long-running service.

## 3.2 Data and message flow

```text
Telegram
   |
   | HTTPS webhook
   v
Host Reverse Proxy
   |
   | loopback-published app ingress
   v
Go Application
   |
   +--> PostgreSQL
   |      - durable update inbox
   |      - groups/users/roles/permissions
   |      - group policies and filters
   |      - policy outbox
   |      - action outbox
   |      - audit and scheduled records
   |
   +--> Redis
   |      - versioned policy payloads
   |      - active policy revision pointers
   |      - Pub/Sub notifications
   |      - atomic Flood/Limit counters
   |
   +--> In-memory Runtime Policy Snapshot
          - immutable per-group policy
          - permission and role view
          - compiled filters
          - checker configuration
          - revision and content hash
```

## 3.3 Network and port rules

| Endpoint | Port | Exposure |
|---|---:|---|
| Public HTTPS reverse proxy | 443 | Public |
| Go application ingress | 8080 | Host loopback only, normally `127.0.0.1:8080` |
| PostgreSQL | 5432 | Private Docker network only |
| Redis | 6379 | Private Docker network only |
| Metrics/health | Application-defined | Internal only; never publicly routed |

Use Compose DNS names `postgres`, `redis`, and `app`; never hard-code container IP addresses.

Use a private backend network for all three containers and a separate outbound-capable network for `app`. PostgreSQL and Redis must not join the public ingress path and must have no public host port mappings.

## 3.4 Hot-path rules

For ordinary message evaluation:

1. Normalize the Telegram update.
2. Resolve `(bot_id, chat_id)`.
3. Load the group's in-memory snapshot once.
4. Pin that snapshot revision for the complete evaluation.
5. Evaluate permissions, checker settings, filters, and decision rules from that snapshot.
6. Use Redis only for stateful atomic checks such as Flood/Limit when enabled.
7. Send the decision to the Action Executor.

The normal policy/permission path must not query PostgreSQL or Redis per message.

## 3.5 Policy update rules

A policy change follows this order:

1. Validate the command/request.
2. Update the authoritative PostgreSQL records and increment the group revision in one transaction.
3. Insert a policy outbox record in the same transaction.
4. Publish a complete versioned policy payload to Redis.
5. Atomically switch the Redis active-revision pointer only after the payload is complete.
6. Publish a Redis Pub/Sub notification.
7. Fetch, validate, and compile the new policy in the Go process.
8. Atomically replace the group's in-memory snapshot pointer.
9. Report the policy as active only after local activation succeeds.

Pub/Sub is not durable. Startup, reconnect, and periodic revision reconciliation must repair missed notifications. The previous valid snapshot remains usable while a replacement is prepared.

## 3.6 Message and action durability

- Telegram webhook updates are inserted into PostgreSQL `update_inbox` before the webhook returns 2xx.
- A unique key based on `(bot_id, update_id)` prevents duplicate acceptance.
- Workers claim pending inbox records safely and record processing state.
- Moderation actions that require retry are persisted in `telegram.action_jobs` with attempt history in `telegram.action_attempts`.
- Ambiguous Telegram API timeouts must not trigger blind duplicate side effects. Mark the action outcome as unknown and reconcile or retry only when safe.

---

# 4. Agent Roles and Required Skills

Every task has one primary owner. Supporting agents may review, but two agents must not independently edit the same contract or implementation boundary.

| Role ID | Agent profile | Required skills | Primary responsibility |
|---|---|---|---|
| `TL` | Lead Engineer / Integrator | Senior Go architecture, repository stewardship, code review, dependency management, task orchestration | Source authority, task assignment, integration, final decisions, release gates |
| `GO` | Go Backend Engineer | Go, concurrency, HTTP, context, SQL, Redis clients, testing, profiling | Application modules and business logic |
| `DB` | PostgreSQL Engineer | PostgreSQL, SQL, schema design, migrations, indexes, transactions, query plans | Durable data model and database correctness |
| `PLAT` | Platform / Container Engineer | Docker, Docker Compose, Linux, networking, image hardening, CI/CD | Dockerfiles, base images, Compose, deployment and release automation |
| `SEC` | Application Security Engineer | Least privilege, secrets, webhook security, tenant isolation, dependency/image scanning | Security review and negative authorization tests |
| `QA` | QA / Performance Engineer | Go testing, integration testing, race detector, load testing, failure injection, benchmarks | Independent verification and performance evidence |
| `PROD` | Product Reverse-Engineering Engineer | Command-spec extraction, workflow analysis, test-case design | Exact command catalog and DigiAnti behavior mapping |

### 4.1 Delegation rules

- Assign one task to one primary agent.
- Agents may work in parallel only when task dependencies and file ownership do not overlap.
- The TL owns shared interfaces and approves changes to them.
- An agent must not change another module's schema, package API, or task contract.
- If a shared contract must change, the TL updates the contract first, then reassigns dependent tasks.
- Review agents report findings; the implementation owner fixes them.
- The TL integrates all branches/changes and runs the complete quality gate.

### 4.2 Required local engineering skills

The following project skills are mandatory, not optional suggestions:

**Professional backend logging**

- Read `professional-backend-logging/SKILL.md` and its relevant references before implementing or changing logging.
- Apply its event, schema, correlation, error, dependency, worker, security, performance, validation, and migration guidance across the application.
- Do not add ad-hoc `fmt.Printf` or unstructured logging to production paths.
- Do not log bot tokens, webhook secrets, database credentials, full message bodies, or unrestricted user-generated content.

**Professional Go Dockerization**

- Read `professional-go-dockerization/SKILL.md` and its references before choosing or changing the Go base image and Docker build.
- Use its project-discovery, base-image-selection, Go runtime/CGO, target-platform, hardening, supply-chain, build optimization, lifecycle, rollback, and validation guidance.
- Run `professional-go-dockerization/scripts/verify_target.py` where applicable.
- Do not choose Alpine, distroless, scratch, or another base image by habit. Select it based on the actual binary/runtime requirements and validate it.
- Pin image versions/digests for production builds. Do not use floating `latest` tags.

---

# 5. Module Map and Ownership

These are logical code modules inside one Go application, not deployable microservices.

| Module | Name | Primary owner | Boundary |
|---|---|---|---|
| `M00` | Repository and Source Baseline | TL | Existing code/source inspection, reuse decisions, task-state bootstrap |
| `M01` | Go Application Foundation | GO | Application entry point, internal package boundaries, configuration, shared primitives |
| `M02` | PostgreSQL Persistence | DB | Schema, migrations, repositories, transactions, DB pool |
| `M03` | Redis and Runtime Snapshot | GO | Redis access, versioned policy payloads, local snapshots, revision reconciliation |
| `M04` | Telegram Ingress and Update Inbox | GO | Webhook security, Telegram update parsing, durable acceptance and deduplication |
| `M05` | Worker and Message Orchestration | GO | Inbox claims, group ordering, concurrency, retries, backpressure, shutdown |
| `M06` | Content Checker Engine | GO | Static checker registry, permission evaluation, content checks, filters, decision |
| `M07` | Command and Group Management | GO + PROD | Command catalog/router, group settings, roles, filters, user workflows |
| `M08` | Telegram Action Executor | GO | Durable moderation actions and Telegram Bot API execution |
| `M09` | Scheduled and Temporary Operations | GO | Temporary roles/restrictions, expiry, cleanup schedules, recurring jobs |
| `M10` | Observability and Security | SEC + GO + QA | Logging, metrics, health, audit boundaries, tenant/security tests |
| `M11` | Containers, CI/CD, and Release | PLAT | Base image, Dockerfiles, Compose, CI gates, backup, release, rollback |

---

# 6. Cross-Module Contracts

These contracts are frozen for V1. Implementation details inside a module may vary, but the observable behavior must remain consistent.

## 6.1 Identity and tenant scope

- Canonical group scope is `(bot_id, chat_id)`.
- Telegram identifiers must use integer-safe types; do not round-trip them through floating-point JSON numbers.
- Every group-owned database row and cache key must include the bot/group scope.
- A role or permission in one group must never grant access in another group.
- The authenticated Telegram update is the source of sender and chat identity; do not trust caller-supplied identities that conflict with the update.

## 6.2 Persistence ownership

PostgreSQL is authoritative for durable:

- Bot/group associations.
- Group and user membership state required by the product.
- Internal roles and permissions.
- Group settings and checker policies.
- Dynamic word filters.
- Warning/ban/mute and other durable moderation records.
- Webhook update inbox.
- Policy outbox.
- Action outbox.
- Scheduled operation records.
- Required audit records.

Redis and process memory are derived/runtime state.

## 6.3 Runtime policy contract

A runtime policy is identified by:

- `bot_id`
- `chat_id`
- `revision`
- `schema_version`
- `content_hash`

A complete policy includes all information needed for ordinary permission and checker evaluation. It is immutable after publication.

One message evaluation uses one policy revision from start to finish.

## 6.4 Internal Go interfaces

The TL freezes the exact Go interfaces before parallel implementation. The following are conceptual boundaries, not a mandate to use these exact type names:

- `UpdateStore`: durable inbox insert, claim, lease, complete, retry, terminal failure.
- `GroupRepository`: authoritative group and membership operations.
- `PolicyRepository`: authoritative policy and filter reads/writes.
- `PolicyPublisher`: publish a complete revision to Redis and notify subscribers.
- `SnapshotProvider`: resolve and pin one immutable group policy snapshot.
- `Checker`: inspect a normalized message against a pinned policy and permissions.
- `DecisionEngine`: convert violations into one deterministic moderation decision.
- `ActionStore`: persist and claim moderation actions.
- `TelegramClient`: the only application adapter that calls Telegram Bot API.
- `Clock`: injectable time source for expiry and deterministic tests.

Do not create remote gRPC interfaces or service boundaries for these in V1.

---

# 7. Execution Rules

1. Start from the actual repository state; never assume it is empty.
2. Read root and nested `AGENTS.md` files before editing.
3. Read the current source documents and local skills before the relevant task.
4. Inspect Git status and preserve unrelated user changes.
5. Reuse valid existing implementation and tests. Do not rebuild working components without evidence of a defect or conflict.
6. Do not revive the superseded 11-service/NATS architecture.
7. Do not change a frozen contract casually. The TL must approve and record a contract change before implementation proceeds.
8. Implement real behavior; empty scaffolding, TODO-only code, and compile-only success do not complete a task.
9. Every meaningful task must run its required tests before it is marked complete.
10. A task is complete only when its acceptance criteria and Definition of Done are evidenced.
11. Do not claim tests passed unless they were actually executed and the results recorded.
12. Do not use real bot credentials, live group data, or perform real moderation actions during development tests.
13. Do not deploy publicly, push to a remote, or alter host security/daemon configuration without separate authorization.
14. Keep all code, comments, logs, task records, and technical documentation in English.
15. Do not ask the owner about ordinary engineering decisions. Use the best safe, maintainable default and record it.
16. Ask the owner only for an actual product decision that cannot be inferred, a destructive/irreversible operation, or an external action requiring authorization.
17. Keep each agent's changes inside its assigned module and files.
18. The TL integrates and validates the whole system; an agent's local success is not system acceptance.

---

# 8. Task Specification

**Status values:** `PLANNED`, `READY`, `IN_PROGRESS`, `BLOCKED`, `REVIEW`, `DONE`.

**Priority values:** `P0` release blocker, `P1` required V1 feature, `P2` important hardening or post-core feature.

Each task below has one primary owner. The task owner may choose implementation details within the frozen module boundary.

## M00 — Repository and Source Baseline

### TASK-M00-01 — Inspect Repository and Preserve Existing Work

- **Priority:** P0
- **Owner:** TL
- **Skills:** Git/repository inspection, Go project assessment, source control hygiene
- **Depends on:** None
- **Inputs:** Current repository; all `AGENTS.md`; current Git status; this document.
- **Scope:** Inspect the actual root, project tree, Go modules, existing code, tests, migrations, Docker assets, CI files, generated contracts, and current task/progress records. Identify reusable V1-compatible code and legacy multi-service artifacts. Do not modify source code during this audit.
- **Outputs:** A verified repository inventory in the canonical progress state; a reuse/retain/defer classification for existing components; exact source filenames discovered.
- **Acceptance:** Given the repository, when the audit completes, then every existing implementation area is classified as reusable, needs adaptation, superseded, or unknown; unrelated changes remain untouched.
- **Tests/evidence:** `git status`; directory inventory; Go module inventory; existing test inventory.
- **DoD:** No source changes; actual repository state and next executable task recorded in `.engineering/state.json`.

### TASK-M00-02 — Reconcile V1 Source Authority

- **Priority:** P0
- **Owner:** TL, with PROD review
- **Skills:** Specification analysis, product reverse engineering, architecture reconciliation
- **Depends on:** `TASK-M00-01`
- **Inputs:** `architecture.md`, `Content-Checker-Engine.md` or its approved current-context version, simplified main SRS if present, `command_detail.md`, `detail.md`, `important_edits.md`, `DATA_ACCESS_AND_FLOW_REGISTRY.md`, older architecture/SRS versions.
- **Scope:** Apply the authority order in Section 2. Identify the exact active file names. Mark conflicting old microservice/NATS/Object Storage instructions as superseded for V1. Preserve applicable security principles and product behavior. Read `important_edits.md` if present.
- **Outputs:** Source authority and conflict status recorded in `.engineering/state.json`; no competing architecture document.
- **Acceptance:** Given conflicting legacy and current documents, when a developer reads the execution state, then the V1 topology and applicable product/security sources are unambiguous.
- **Tests/evidence:** Source filename/content checks; TL review.
- **DoD:** No code changes; no unresolved architecture conflict silently passed to implementation.

## M01 — Go Application Foundation

### TASK-M01-01 — Establish Modular Go Application Boundaries

- **Priority:** P0
- **Owner:** GO
- **Skills:** Go modules, Clean/Hexagonal organization, package design
- **Depends on:** `TASK-M00-01`, `TASK-M00-02`
- **Inputs:** Existing repository, current Go toolchain, module map in Section 5.
- **Scope:** Establish or adapt one Go application with clear internal packages for config, domain, use cases, adapters, transports, workers, and shared infrastructure. Preserve reusable existing code. Do not create deployable microservices.
- **Outputs:** Application entry point and stable internal package layout; buildable application skeleton wired to configuration and shutdown.
- **Acceptance:** Given a clean checkout, when the app build is run, then the single Go application builds without importing implementation details across forbidden module boundaries.
- **Tests/evidence:** `go test ./...`; package dependency inspection; `go vet ./...`.
- **DoD:** Buildable, tested foundation; no empty placeholder module pretending to be implemented.

### TASK-M01-02 — Implement Configuration and Secret Loading

- **Priority:** P0
- **Owner:** GO, SEC review
- **Skills:** Go configuration, secret handling, validation
- **Depends on:** `TASK-M01-01`
- **Inputs:** Deployment architecture, required environment/configuration fields.
- **Scope:** Define typed configuration for HTTP ingress, Telegram webhook, PostgreSQL, Redis, worker settings, logging, health, and shutdown. Validate required values at startup. Support secret files or the repository's approved secret mechanism. Never log secret values.
- **Outputs:** Typed config package, sample non-secret environment template, validation tests.
- **Acceptance:** Missing/invalid production-critical configuration causes a clear startup failure; valid configuration loads without exposing secrets.
- **Tests/evidence:** Unit tests for missing, malformed, boundary, and valid configuration; secret-redaction tests.
- **DoD:** Config validation and tests pass; no credentials committed.

### TASK-M01-03 — Establish Shared Errors, Context, and Logging

- **Priority:** P0
- **Owner:** GO
- **Skills:** Go error design, structured logging, correlation, context propagation
- **Depends on:** `TASK-M01-01`
- **Inputs:** `professional-backend-logging/SKILL.md` and relevant references.
- **Scope:** Read and apply the logging skill. Implement shared structured logging, stable event names, correlation/update context, error classification, redaction, and graceful logger shutdown. Use the project's existing logger if it already satisfies the skill and tests.
- **Outputs:** Shared observability/logging package and usage examples for HTTP, DB, Redis, worker, checker, and Telegram operations.
- **Acceptance:** Given an error in any module, when logged, then the event is structured, correlated, redacted, and does not expose raw secrets or full message bodies by default.
- **Tests/evidence:** JSON schema/event tests, redaction tests, concurrency tests, sink failure and shutdown tests.
- **DoD:** Logging skill guidance applied; production code does not add ad-hoc unstructured logging.

## M02 — PostgreSQL Persistence

### TASK-M02-01 — Define V1 Relational Schema and Ownership

- **Priority:** P0
- **Owner:** DB
- **Skills:** PostgreSQL modeling, normalization, constraints, tenant isolation
- **Depends on:** `TASK-M00-02`
- **Inputs:** Simplified SRS, command sources, Content Checker SRS, applicable data-access security principles.
- **Scope:** Design one PostgreSQL database for the monolithic application. Define tables and relationships for bot/group association, group membership/identity data, roles and permissions, group settings/policies, dynamic filters, update inbox, policy outbox, action outbox, scheduled operations, and required audit records. Use composite tenant keys and constraints. Do not reproduce per-microservice databases.
- **Outputs:** Versioned SQL migrations and a concise schema note in the existing database documentation location.
- **Acceptance:** Every group-owned row is scoped to `(bot_id, chat_id)`; invalid cross-group references are rejected by constraints; duplicate Telegram updates and duplicate logical actions can be prevented by unique keys.
- **Tests/evidence:** Migration up/down or forward-compatibility tests as appropriate; constraint tests; schema inspection.
- **DoD:** Schema reviewed by GO and SEC; no table is introduced without an owning application module and access path.

### TASK-M02-02 — Implement Repositories and Transaction Boundaries

- **Priority:** P0
- **Owner:** DB + GO
- **Skills:** Go SQL repositories, transactions, query design
- **Depends on:** `TASK-M02-01`, `TASK-M01-01`
- **Inputs:** Approved schema and frozen repository interfaces.
- **Scope:** Implement repositories for the tables required by the first vertical slice. Keep SQL in adapters. Use transactions for operations that must be atomic, especially policy update plus outbox insert and webhook inbox acceptance.
- **Outputs:** Tested repository adapters and transaction-level use cases.
- **Acceptance:** A failed transaction leaves neither partial policy changes nor orphaned outbox events; repository calls respect tenant scope.
- **Tests/evidence:** Repository integration tests against isolated PostgreSQL; rollback tests; cross-tenant negative tests.
- **DoD:** No business SQL in HTTP handlers or checker functions; transaction tests pass.

### TASK-M02-03 — Implement PostgreSQL Pool and Migration Runner

- **Priority:** P0
- **Owner:** DB
- **Skills:** PostgreSQL operations, Go connection pooling, migrations
- **Depends on:** `TASK-M02-01`, `TASK-M01-02`
- **Inputs:** DB configuration, migration set, runtime/migrator credential policy.
- **Scope:** Implement a bounded long-lived connection pool, context deadlines, health checks, migration command, and separate migration/runtime credentials. Start with configurable pool defaults and tune from test evidence; do not create one connection per request.
- **Outputs:** DB adapter, migration executable/command, health check, operational configuration.
- **Acceptance:** App reuses pooled connections; runtime credential is not a superuser; migration failure prevents app readiness.
- **Tests/evidence:** Pool reuse test; connection failure test; migration ordering test; runtime privilege test.
- **DoD:** Migrations execute deterministically and all DB integration tests pass.

## M03 — Redis and Runtime Snapshot

### TASK-M03-01 — Implement Secure Redis Client and Atomic Counter Adapter

- **Priority:** P0
- **Owner:** GO, SEC review
- **Skills:** Redis, Go connection pools, ACLs, Lua/atomic operations
- **Depends on:** `TASK-M01-02`
- **Inputs:** `architecture.md`, Redis key namespace and ACL requirements.
- **Scope:** Implement one shared Redis client/pool. Use service DNS `redis:6379`. Implement connection lifecycle, timeouts, health, key namespacing, and the atomic primitives required by Flood/Limit. Use a dedicated ACL identity and least-privilege command/key access.
- **Outputs:** Redis adapter, ACL configuration template, atomic counter operations, integration tests.
- **Acceptance:** Unauthorized Redis commands/keys are denied; concurrent counter increments are correct; connection failures are explicit.
- **Tests/evidence:** Redis integration tests, ACL negative tests, concurrent counter tests, timeout tests.
- **DoD:** No public Redis exposure; no silent success when a Redis operation fails.

### TASK-M03-02 — Freeze Versioned Runtime Policy Payload

- **Priority:** P0
- **Owner:** GO, DB review
- **Skills:** Schema/version design, serialization, data integrity
- **Depends on:** `TASK-M02-01`, `TASK-M03-01`
- **Inputs:** Group policy, permission, checker, and filter domain models.
- **Scope:** Define one complete serializable policy payload with tenant identity, monotonic revision, schema version, and content hash. Include all fields required for ordinary permission/checker evaluation. Keep the payload complete; do not split it into independently authoritative caches.
- **Outputs:** Versioned payload types, validation, canonical serialization/hash tests, compatibility policy.
- **Acceptance:** Incomplete, wrong-scope, unsupported-schema, hash-mismatched, or stale payloads are rejected before publication.
- **Tests/evidence:** Golden serialization tests; invalid payload tests; cross-group identity tests.
- **DoD:** Payload contract is frozen by TL before publisher and snapshot manager work proceeds.

### TASK-M03-03 — Implement Durable Policy Outbox and Redis Publication

- **Priority:** P0
- **Owner:** GO + DB
- **Skills:** Transactional outbox, Redis scripting, idempotent publishers
- **Depends on:** `TASK-M02-02`, `TASK-M03-02`
- **Inputs:** Policy update use cases, PostgreSQL outbox schema, versioned payload contract.
- **Scope:** Commit policy changes, revision increment, and outbox record in one PostgreSQL transaction. Publish a complete versioned payload to Redis. Atomically change the active revision pointer only after the payload is present and validated. Publish a revision notification. Retry pending outbox events idempotently.
- **Outputs:** Policy outbox publisher, Redis publication script/transaction, retry and publication state.
- **Acceptance:** Crash after DB commit but before Redis publish is recovered; duplicate outbox delivery is harmless; active pointer never references incomplete data.
- **Tests/evidence:** Failure-injection tests at each publication boundary; idempotency tests; Redis script tests.
- **DoD:** Durable publication recovery proven by integration tests.

### TASK-M03-04 — Implement In-Process Immutable Snapshot Manager

- **Priority:** P0
- **Owner:** GO
- **Skills:** Go atomics, immutable data, concurrency, Pub/Sub
- **Depends on:** `TASK-M03-02`, `TASK-M03-03`
- **Inputs:** Versioned policy payload and Redis notification contract.
- **Scope:** Build and validate group snapshots, compile derived matchers before publication, maintain one logical in-memory snapshot per group, and atomically replace the active pointer. Subscribe to Redis notifications and reconcile active revisions on startup, reconnect, and periodic intervals. A message evaluation must pin one snapshot revision.
- **Outputs:** Snapshot manager, group snapshot registry, revision reconciliation, safe lifecycle/eviction behavior.
- **Acceptance:** Concurrent readers see only complete revisions; old in-flight readers can finish; stale notifications cannot downgrade a snapshot; missed Pub/Sub events converge through reconciliation.
- **Tests/evidence:** Race tests; concurrent replacement tests; stale/out-of-order notification tests; restart/reconnect tests.
- **DoD:** `go test -race` passes for snapshot packages; no mutable shared policy object is exposed.

## M04 — Telegram Ingress and Update Inbox

### TASK-M04-01 — Implement Secure Telegram Webhook Transport

- **Priority:** P0
- **Owner:** GO, SEC review
- **Skills:** Go HTTP, Telegram Bot API, webhook security, input validation
- **Depends on:** `TASK-M01-02`, `TASK-M01-03`
- **Inputs:** Telegram webhook requirements, app ingress configuration.
- **Scope:** Implement webhook route, method/content validation, Telegram secret-token verification, request size limits, strict update parsing, and safe error responses. Do not log raw request bodies or secrets.
- **Outputs:** HTTP handler and transport tests.
- **Acceptance:** Invalid secret, malformed payload, wrong method, oversized body, and unsupported update shapes are rejected safely; valid updates are passed to the inbox use case.
- **Tests/evidence:** HTTP unit tests; fuzz tests for parser; secret validation tests.
- **DoD:** No business processing or Telegram moderation side effects occur inside the HTTP handler.

### TASK-M04-02 — Implement Durable Update Acceptance and Deduplication

- **Priority:** P0
- **Owner:** GO + DB
- **Skills:** PostgreSQL transactions, idempotency, webhook delivery semantics
- **Depends on:** `TASK-M02-02`, `TASK-M04-01`
- **Inputs:** Telegram update schema, `update_inbox` repository.
- **Scope:** Insert the validated update into PostgreSQL using a unique `(bot_id, update_id)` key. Return HTTP 2xx only after durable acceptance is confirmed. Duplicate updates must be acknowledged without creating duplicate work. Store only the update fields required by processing and retention policy.
- **Outputs:** Inbox acceptance use case and persistence tests.
- **Acceptance:** If the DB transaction fails, the handler does not return success; duplicate delivery creates one logical inbox record; process crash after commit does not lose the update.
- **Tests/evidence:** Duplicate webhook tests; DB failure tests; commit/ack ordering tests.
- **DoD:** Durable acceptance and deduplication proven against isolated PostgreSQL.

## M05 — Worker and Message Orchestration

### TASK-M05-01 — Implement Safe Inbox Claiming and Group Ordering

- **Priority:** P0
- **Owner:** GO + DB
- **Skills:** Go workers, PostgreSQL locking, concurrency, queue design
- **Depends on:** `TASK-M04-02`
- **Inputs:** Inbox schema and worker configuration.
- **Scope:** Implement bounded workers that claim pending inbox records using safe database claiming (for example `FOR UPDATE SKIP LOCKED`). Preserve per-group processing order where message order affects correctness. Ensure only one active processing lane owns a group's ordered work at a time.
- **Outputs:** Worker pool, claim/lease logic, group-affine processing lanes.
- **Acceptance:** Multiple workers do not process the same update concurrently; different groups can progress concurrently; a later update from a group cannot overtake an earlier uncompleted update when ordering is required.
- **Tests/evidence:** Multi-worker integration tests; same-group ordering tests; different-group parallelism tests.
- **DoD:** Worker behavior remains correct under concurrency and process restart.

### TASK-M05-02 — Implement Retry, Backpressure, and Graceful Shutdown

- **Priority:** P0
- **Owner:** GO, QA review
- **Skills:** Go context lifecycle, retry design, backpressure, shutdown
- **Depends on:** `TASK-M05-01`
- **Inputs:** Worker state model and deployment shutdown timeout.
- **Scope:** Add bounded retry with backoff and jitter for transient internal failures, lease recovery for abandoned work, terminal failure state for exhausted/permanent failures, queue-depth visibility, and graceful shutdown. Do not impose a product-level Telegram message rate limit. Use bounded work admission to prevent uncontrolled memory growth.
- **Outputs:** Retry scheduler/claim recovery, terminal failure handling, shutdown hooks, worker metrics.
- **Acceptance:** A killed worker's lease expires and work is recoverable; permanent failures are not retried forever; shutdown stops new claims and allows in-flight work to finish within the configured grace period.
- **Tests/evidence:** Failure injection; lease expiry tests; backpressure tests; shutdown tests.
- **DoD:** No accepted update remains indefinitely stuck without an observable state.

## M06 — Content Checker Engine

### TASK-M06-01 — Derive Static Checker and Permission Registry from Product Sources

- **Priority:** P0
- **Owner:** PROD + GO
- **Skills:** Command documentation extraction, domain modeling, Go registry design
- **Depends on:** `TASK-M00-02`, `TASK-M07-01`
- **Inputs:** Canonical command catalog, `command_detail.md`, `detail.md`, Content Checker SRS.
- **Scope:** Derive the supported checker types, aliases, modes, role interactions, defaults, and command-to-checker mappings from the product sources. Preserve documented distinctions (for example, different command-lock concepts and different role semantics). The AI team owns this derivation; do not ask the owner to manually define each registry entry. Mark unsupported or undocumented behavior explicitly and conservatively.
- **Outputs:** Static checker registry, permission evaluation table, command-to-checker mapping, source references, registry tests.
- **Acceptance:** Every documented lock/checker command maps to a known checker or an explicit unsupported/deferred result; no two distinct documented behaviors are merged without evidence; unknown checker names fail closed.
- **Tests/evidence:** Registry completeness test against command catalog; role matrix tests; unknown-entry negative tests.
- **DoD:** TL and QA review the generated registry and its source traceability.

### TASK-M06-02 — Implement Permission Evaluation and Policy Selection

- **Priority:** P0
- **Owner:** GO
- **Skills:** Go domain logic, immutable policy access, authorization
- **Depends on:** `TASK-M03-04`, `TASK-M06-01`
- **Inputs:** Runtime snapshot and derived permission registry.
- **Scope:** Evaluate the sender's internal role and group-specific permissions against one pinned snapshot. Keep Telegram administrator status distinct from internal application roles. Implement documented Owner, Moderator, VIP, Exempt, and Regular behavior. Ensure all decisions are group-scoped.
- **Outputs:** Permission evaluator and deterministic tests.
- **Acceptance:** A role in one group grants no permission in another; VIP and Exempt semantics remain distinct; missing permission data never becomes unrestricted access.
- **Tests/evidence:** Full role matrix tests; cross-tenant negative tests; stale/missing policy tests.
- **DoD:** Checker path uses only the pinned in-memory snapshot for ordinary permission evaluation.

### TASK-M06-03 — Implement Message Normalization and Classification

- **Priority:** P0
- **Owner:** GO
- **Skills:** Telegram update modeling, Go parsing, content classification
- **Depends on:** `TASK-M04-01`, `TASK-M06-01`
- **Inputs:** Telegram update schema and checker registry.
- **Scope:** Normalize relevant message fields and classify all documented content types and Telegram entities. Support text, caption, links/entities, hidden links, media, forwards, commands, edits, and other types evidenced by the product sources. Do not download media in the synchronous checker path.
- **Outputs:** Normalized message model and classifier.
- **Acceptance:** A message can have multiple characteristics; missing Telegram fields remain absent; unsupported Telegram update shapes do not crash processing.
- **Tests/evidence:** Fixture-based classifier tests; fuzz tests; Telegram update compatibility tests.
- **DoD:** Classifier output is deterministic and independent of DB/Redis access.

### TASK-M06-04 — Implement Static Content Checkers and Dynamic Word Filter

- **Priority:** P1
- **Owner:** GO
- **Skills:** Go algorithms, Unicode/text processing, pattern matching, benchmarking
- **Depends on:** `TASK-M06-02`, `TASK-M06-03`, `TASK-M03-04`
- **Inputs:** Static checker registry, group policy snapshot, filter requirements from DigiAnti sources.
- **Scope:** Implement applicable text, link, username, hashtag, language, emoji modes, media/content, forward, command, spoiler, and other documented checkers. Implement dynamic word-filter CRUD integration through policy updates and a compiled multi-pattern matcher. The matcher is built during policy compilation, not per message.
- **Outputs:** Checker implementations, compiled filter matcher, structured violations.
- **Acceptance:** Enabled checkers run only when relevant; disabled checkers do not run; a newly activated filter applies to subsequent evaluations without restart; one message can return multiple violations.
- **Tests/evidence:** Per-checker unit tests; Unicode and normalization tests; multiple-match tests; benchmarks; race tests.
- **DoD:** No checker queries PostgreSQL; no checker performs external network calls; no Telegram action is executed from a checker.

### TASK-M06-05 — Implement Flood and Message Limit Guards

- **Priority:** P1
- **Owner:** GO
- **Skills:** Redis atomic operations, time windows, concurrency, testing
- **Depends on:** `TASK-M03-01`, `TASK-M06-02`, `TASK-M06-03`
- **Inputs:** Group Flood/Limit settings in snapshot and Redis atomic counter adapter.
- **Scope:** Implement the documented Flood and message-limit semantics using atomic Redis operations and bounded-expiry keys. Do not add an unrelated product-level rate limiter. Treat Telegram platform limits separately from group moderation policy.
- **Outputs:** Flood/Limit checkers and counter key/expiry tests.
- **Acceptance:** Concurrent updates cannot corrupt counters; counters are scoped by bot, group, and user; Redis failure is explicit and does not fabricate an allow/deny count.
- **Tests/evidence:** Concurrent Redis tests; time-window tests; Redis-unavailable tests; load benchmark.
- **DoD:** Counter behavior and failure semantics are documented and tested.

### TASK-M06-06 — Implement Deterministic Policy Decision Engine

- **Priority:** P0
- **Owner:** GO, QA review
- **Skills:** Domain modeling, deterministic rules, test design
- **Depends on:** `TASK-M06-04`, `TASK-M06-05`
- **Inputs:** Checker violations, permission evaluation, group punishment settings.
- **Scope:** Convert all violations into one structured decision. Derive deterministic action precedence from documented product behavior where possible; where the product sources are silent, use a conservative deterministic default and record it in code/test evidence. Keep decision creation separate from Telegram execution.
- **Outputs:** Decision model, precedence implementation, explanation/reason codes.
- **Acceptance:** The same message, user, and policy revision always produce the same decision; multiple violations do not depend on incidental checker execution order.
- **Tests/evidence:** Table-driven decision tests; conflicting-violation tests; permission-exemption tests.
- **DoD:** Decision engine is pure with respect to external I/O and uses one policy revision.

## M07 — Command and Group Management

### TASK-M07-01 — Build Complete Product Command Catalog

- **Priority:** P0
- **Owner:** PROD
- **Skills:** Product reverse engineering, Markdown extraction, command taxonomy, traceability
- **Depends on:** `TASK-M00-02`
- **Inputs:** `command_detail.md`, `detail.md`, and all current product documentation.
- **Scope:** Extract every documented command, alias, parameter, reply requirement, role requirement, side effect, response, workflow, and edge case. Group commands by the source documentation's feature categories. Do not invent command names or syntax. Identify duplicate names with distinct contexts and preserve them.
- **Outputs:** Machine-readable command catalog in the repository's existing product-spec location and a command coverage report with source anchors.
- **Acceptance:** Every command entry points to source evidence; no documented command is silently omitted; undocumented hidden group settings are not invented.
- **Tests/evidence:** Catalog validation script/test; count and source-anchor checks.
- **DoD:** Product command catalog is reviewed by TL and used as the only command inventory for implementation.

### TASK-M07-02 — Implement Command Parsing, Routing, and Authorization Pipeline

- **Priority:** P0
- **Owner:** GO
- **Skills:** Go parsing, Telegram message context, authorization, routing
- **Depends on:** `TASK-M07-01`, `TASK-M02-02`, `TASK-M06-02`
- **Inputs:** Canonical command catalog and permission evaluator.
- **Scope:** Implement command normalization, parsing, alias resolution, argument validation, reply/mention/user-ID target resolution, role checks, and routing to command use cases. Keep parsing separate from business logic. Do not execute a command solely because its text resembles a known command.
- **Outputs:** Command router, parser, command context, authorization adapter.
- **Acceptance:** Valid commands route to one owner use case; malformed arguments return documented safe responses; unauthorized commands cause no side effects.
- **Tests/evidence:** Parser table tests; alias tests; target-resolution tests; unauthorized negative tests.
- **DoD:** Every catalog command has an owner route or an explicit deferred/unsupported status.

### TASK-M07-03 — Implement Group Association and Group Settings Commands

- **Priority:** P1
- **Owner:** GO
- **Skills:** Telegram group lifecycle, PostgreSQL transactions, command workflows
- **Depends on:** `TASK-M07-02`, `TASK-M02-02`, `TASK-M03-03`
- **Inputs:** Product catalog, group identity and policy repositories.
- **Scope:** Implement documented group onboarding/association, creator verification, group settings view/update, locks/unlocks, strict mode, media settings, group lock, and other group-configuration commands from the catalog.
- **Outputs:** Group management use cases and handlers.
- **Acceptance:** Only authorized group actors can change the correct group; changes persist before becoming active; active policy revision advances and reaches the local snapshot.
- **Tests/evidence:** Command integration tests; cross-group authorization tests; policy publication tests.
- **DoD:** No group setting is changed outside the policy update transaction/publication flow.

### TASK-M07-04 — Implement Role, Permission, and User Panel Commands

- **Priority:** P1
- **Owner:** GO
- **Skills:** Authorization domain logic, PostgreSQL transactions, temporary roles
- **Depends on:** `TASK-M07-02`, `TASK-M02-02`, `TASK-M03-03`
- **Inputs:** Product command catalog and derived role registry.
- **Scope:** Implement Owner/Moderator/VIP/Exempt assignment/removal, temporary role operations, and UPanel permission configuration exactly where documented. Preserve rank constraints and group scope.
- **Outputs:** Role and permission use cases, handlers, audit records, runtime policy updates.
- **Acceptance:** A lower role cannot perform a higher-rank operation; role changes affect only the intended group; temporary roles have durable expiry records.
- **Tests/evidence:** Role hierarchy tests; UPanel tests; expiry tests; cross-group negative tests.
- **DoD:** Role/permission changes are persisted, audited, and reflected in the active snapshot.

### TASK-M07-05 — Implement Dynamic Filter Commands and Workflows

- **Priority:** P1
- **Owner:** GO
- **Skills:** Command handling, text matching, policy update workflow
- **Depends on:** `TASK-M07-02`, `TASK-M06-04`, `TASK-M03-03`
- **Inputs:** Filter commands and workflows from the command catalog.
- **Scope:** Implement add/remove/list/clear filter commands and any documented multi-word/private-panel workflow. Preserve exact syntax and configured punishment actions. All modifications use the policy update/outbox flow.
- **Outputs:** Filter command use cases and integration tests.
- **Acceptance:** Successful confirmation occurs only after the updated filter revision is active; invalid or unauthorized changes do not alter DB or Redis state.
- **Tests/evidence:** Command tests; filter activation tests; duplicate and rollback tests.
- **DoD:** Filter commands and Checker matcher operate on the same versioned policy model.

### TASK-M07-06 — Implement Punishment, Clearing, and Remaining Documented Commands

- **Priority:** P1
- **Owner:** GO, PROD review
- **Skills:** Telegram moderation workflows, command integration, product compatibility
- **Depends on:** `TASK-M07-02`, `TASK-M08-01`, `TASK-M09-01`
- **Inputs:** Complete command catalog and DigiAnti workflows.
- **Scope:** Implement documented warning, ban, mute, kick, unban, clearing, lists, cleanup, greetings, ForceAdd/ForceJoin, Auto-Answer, statistics, and other supported command families. Split this task into child tasks only when the catalog proves the feature set is too large for one focused agent; preserve the same M07 owner and catalog traceability.
- **Outputs:** Remaining command use cases and command coverage evidence.
- **Acceptance:** Every command in the catalog is implemented or has an explicit unsupported/deferred reason based on missing source behavior or Telegram API capability; no command silently disappears.
- **Tests/evidence:** Command coverage tests; role/permission tests; Telegram adapter mocks; workflow integration tests.
- **DoD:** No undocumented behavior is falsely marked complete; all implemented command paths are tested.

## M08 — Telegram Action Executor

### TASK-M08-01 — Implement Persistent Action Jobs and Telegram Client Boundary

- **Priority:** P0
- **Owner:** GO + DB
- **Skills:** Telegram Bot API, durable work queues, idempotency, adapter design
- **Depends on:** `TASK-M02-01`, `TASK-M02-02`, `TASK-M01-02`
- **Inputs:** Decision model, action schema, Telegram credentials policy.
- **Scope:** Implement one Telegram API client boundary owned by the Go application. Persist required actions before execution. Track action ID, tenant scope, target, action type, source update, attempt state, and outcome. Do not allow checker or command packages to create independent Telegram clients.
- **Outputs:** Action outbox, Telegram client adapter, action repository, mocked API tests.
- **Acceptance:** All Telegram side effects pass through one adapter; actions can be recovered after process restart; duplicate enqueue is prevented by a stable logical idempotency key.
- **Tests/evidence:** Repository tests; adapter contract tests; restart recovery tests.
- **DoD:** No direct Telegram API call exists outside the approved adapter.

### TASK-M08-02 — Implement Safe Retry and Ambiguous Outcome Handling

- **Priority:** P0
- **Owner:** GO, QA review
- **Skills:** Distributed operation semantics, retries, reconciliation
- **Depends on:** `TASK-M08-01`
- **Inputs:** Telegram API error/response model.
- **Scope:** Classify permanent, transient, rate-limit, and ambiguous timeout outcomes. Retry only operations known to be safe or confirmed not applied. For ambiguous operations, record `UNKNOWN` and reconcile when the API supports it; do not blindly repeat non-idempotent effects.
- **Outputs:** Retry policy, action state machine, `retry_after` handling, outcome reconciliation.
- **Acceptance:** 429 honors Telegram's retry delay; permanent authorization errors do not retry forever; an ambiguous timeout is not falsely marked completed or blindly repeated.
- **Tests/evidence:** Mocked 429/timeout/permission tests; duplicate side-effect tests; state-machine tests.
- **DoD:** Action outcomes are truthful, durable, and observable.

## M09 — Scheduled and Temporary Operations

### TASK-M09-01 — Implement Durable Scheduled Job and Expiry Processing

- **Priority:** P1
- **Owner:** GO + DB
- **Skills:** Time handling, durable schedulers, PostgreSQL claiming
- **Depends on:** `TASK-M02-01`, `TASK-M02-02`, `TASK-M05-01`, `TASK-M08-01`
- **Inputs:** Temporary roles/restrictions and scheduled cleanup requirements from command sources.
- **Scope:** Persist expiry timestamps and scheduled actions in PostgreSQL. Implement a restart-safe scheduler that claims due work safely and routes effects through Action Executor or the relevant policy update use case.
- **Outputs:** Scheduled job repository, scheduler worker, expiry use cases.
- **Acceptance:** Restart does not lose scheduled work; expired temporary roles/restrictions are processed once logically; clock/time-zone behavior is deterministic.
- **Tests/evidence:** Fake-clock tests; duplicate claim tests; restart/recovery tests.
- **DoD:** No temporary feature relies only on an in-memory timer.

### TASK-M09-02 — Implement Recurring Cleanup and Automation Workflows

- **Priority:** P2
- **Owner:** GO
- **Skills:** Scheduler design, command workflows, Telegram API
- **Depends on:** `TASK-M09-01`, `TASK-M08-01`, `TASK-M07-06`
- **Inputs:** Documented cleanup schedules, auto-lock, greeting, and automation commands.
- **Scope:** Implement only workflows present in the command catalog and supported by Telegram. Persist schedule definitions and execution state. Ensure recurring jobs are idempotent and scoped to the correct group.
- **Outputs:** Automation use cases and schedule integration.
- **Acceptance:** A recurring job survives restart, does not run twice for the same scheduled occurrence, and can be disabled/updated through authorized commands.
- **Tests/evidence:** Scheduler integration tests; duplicate execution tests; group isolation tests.
- **DoD:** All enabled automation paths have persistence and operational visibility.

## M10 — Observability and Security

### TASK-M10-01 — Instrument Application, Database, Redis, Workers, and Checker

- **Priority:** P0
- **Owner:** GO, QA review
- **Skills:** Professional backend logging, metrics, tracing, profiling
- **Depends on:** `TASK-M01-03`, `TASK-M02-03`, `TASK-M03-01`, `TASK-M05-01`, `TASK-M06-02`
- **Inputs:** Logging skill and current metric/log conventions.
- **Scope:** Add structured logs, correlation IDs, metrics, and tracing at ingress, DB/Redis adapters, workers, snapshot publication, checker evaluation, and Telegram action execution. Use bounded metric labels; do not use raw `chat_id`, `user_id`, message text, or arbitrary input as metric labels.
- **Outputs:** Instrumentation, metric definitions, trace propagation, dashboards or dashboard definitions where the repository supports them.
- **Acceptance:** Each critical operation is measurable and traceable; sensitive fields are redacted; labels have bounded cardinality.
- **Tests/evidence:** Logger tests; metric registration tests; redaction tests; trace propagation tests.
- **DoD:** Logging skill applied throughout the application, not only in one shared package.

### TASK-M10-02 — Implement Health, Readiness, and Degraded-Mode Reporting

- **Priority:** P0
- **Owner:** GO
- **Skills:** Health checks, dependency resilience, operational design
- **Depends on:** `TASK-M02-03`, `TASK-M03-01`, `TASK-M03-04`, `TASK-M05-02`
- **Inputs:** Deployment architecture and dependency behavior.
- **Scope:** Implement liveness, readiness, and internal dependency status. Report PostgreSQL, Redis, snapshot revision lag, outbox backlog, worker health, and degraded state without leaking secrets. Readiness must reflect whether the application can safely accept and process the required workload.
- **Outputs:** Health endpoints and operational status model.
- **Acceptance:** Redis outage with valid snapshots is reported as degraded but does not falsely mark ordinary policy evaluation unavailable; missing required policy or failed durable inbox is not reported fully ready.
- **Tests/evidence:** Dependency failure tests; readiness transition tests; secret-redaction tests.
- **DoD:** Health behavior matches documented failure modes.

### TASK-M10-03 — Perform Tenant Isolation and Least-Privilege Security Review

- **Priority:** P0
- **Owner:** SEC, TL review
- **Skills:** Application security, SQL authorization, Redis ACL, secrets, webhook security
- **Depends on:** `TASK-M02-01`, `TASK-M03-01`, `TASK-M04-01`, `TASK-M06-02`, `TASK-M07-02`, `TASK-M08-01`
- **Inputs:** Applicable rules from `DATA_ACCESS_AND_FLOW_REGISTRY.md`, current V1 data flows, Compose configuration.
- **Scope:** Verify tenant scoping, role boundaries, DB runtime privileges, Redis ACL/key namespace, secret handling, webhook authentication, log redaction, private network exposure, and command authorization. Adapt legacy service-level registry principles to the single-app topology; do not recreate legacy service identities.
- **Outputs:** Security test results and actionable findings linked to task IDs.
- **Acceptance:** Cross-group reads/writes and privilege escalation attempts fail; PostgreSQL/Redis are not publicly exposed; secrets are absent from logs and image layers.
- **Tests/evidence:** Negative authorization tests; secret scan; port scan of isolated Compose stack; dependency scan.
- **DoD:** No unresolved critical/high security finding in the V1 release path.

### TASK-M10-04 — Execute End-to-End, Failure, and Performance Validation

- **Priority:** P0
- **Owner:** QA
- **Skills:** Go integration tests, race detector, load testing, fault injection, profiling
- **Depends on:** `TASK-M04-02`, `TASK-M05-02`, `TASK-M06-06`, `TASK-M08-02`, `TASK-M10-01`, `TASK-M10-02`
- **Inputs:** Running isolated Compose environment and acceptance requirements.
- **Scope:** Validate the complete path from webhook acceptance to checker decision and action completion. Exercise PostgreSQL outage, Redis outage/restart, missed Pub/Sub, outbox backlog, app crash, duplicate webhook, worker lease expiry, Telegram 429, and ambiguous action timeout. Benchmark the hot path with realistic synthetic groups and policies.
- **Outputs:** Repeatable test suite, benchmark results, failure matrix evidence, prioritized defects.
- **Acceptance:** No lost durably accepted update; no cross-tenant access; no race detected; ordinary checker policy/permission evaluation makes no DB/Redis network call; failure behavior matches this plan.
- **Tests/evidence:** `go test ./...`; `go test -race ./...`; Compose integration; load/benchmark; failure injection.
- **DoD:** All P0 defects fixed and tests rerun; performance results recorded rather than guessed.

## M11 — Containers, CI/CD, and Release

### TASK-M11-01 — Build and Validate the Production Go Image

- **Priority:** P0
- **Owner:** PLAT
- **Skills:** `professional-go-dockerization`, Go build, Linux runtime, supply-chain security
- **Depends on:** `TASK-M01-01`, `TASK-M01-02`
- **Inputs:** `professional-go-dockerization/SKILL.md`, all relevant references, current Go module and target deployment platform.
- **Scope:** Read the complete Dockerization skill workflow. Inspect CGO/runtime needs, target architecture, certificate requirements, signal handling, user permissions, binary dependencies, and image size. Choose the base image based on evidence. Implement a multi-stage Dockerfile, non-root runtime, pinned base images, deterministic build arguments, and target-platform verification.
- **Outputs:** Production Dockerfile, `.dockerignore`, image build configuration, target verification evidence.
- **Acceptance:** Image runs on the intended Linux target, starts as non-root, receives termination signals correctly, contains no build toolchain unless required, and passes the skill's validation checks.
- **Tests/evidence:** Build and run smoke test; `verify_target.py`; image inspection; vulnerability scan.
- **DoD:** Base-image choice and runtime assumptions are documented; no unpinned floating image tags.

### TASK-M11-02 — Implement Docker Compose Deployment

- **Priority:** P0
- **Owner:** PLAT, SEC review
- **Skills:** Docker Compose, private networking, volumes, secrets, health checks
- **Depends on:** `TASK-M02-03`, `TASK-M03-01`, `TASK-M11-01`
- **Inputs:** `architecture.md` and verified runtime configuration.
- **Scope:** Implement Compose services `app`, `postgres`, and `redis`; private backend network; app outbound network; PostgreSQL and Redis named volumes; health checks; restart policy; secrets/config mounts; no public DB/cache ports; loopback-only app ingress. Do not add NATS, Object Storage, or microservice containers.
- **Outputs:** Production Compose file, non-secret environment template, deployment README/run commands.
- **Acceptance:** Clean Compose deployment becomes healthy; only approved ingress is published; data survives container recreation; app resolves DB/cache by service DNS.
- **Tests/evidence:** Compose config validation; isolated stack smoke test; port exposure inspection; volume persistence test.
- **DoD:** Deployment can be reproduced from documented commands without manual container mutation.

### TASK-M11-03 — Implement CI Quality Gates

- **Priority:** P0
- **Owner:** PLAT + QA
- **Skills:** CI/CD, Go quality tooling, container builds, security automation
- **Depends on:** `TASK-M01-01`, `TASK-M11-01`
- **Inputs:** Existing CI provider/configuration, Go toolchain, project skill guidance.
- **Scope:** Extend the existing CI system where present. Pipeline stages: formatting, module verification, unit tests, vet/static analysis, race tests, integration tests, migration checks, generated artifact checks where applicable, secret/dependency/image scanning, Docker build, and smoke tests. Do not create a second CI system if one already exists.
- **Outputs:** CI workflow and reproducible quality-gate scripts.
- **Acceptance:** A failing required test or security gate blocks the build; a clean checkout can run the same core validation locally and in CI.
- **Tests/evidence:** Deliberately failing test and scan fixture; clean CI run; reproducibility check.
- **DoD:** CI evidence is retained and linked to the commit/task state.

### TASK-M11-04 — Implement Backup, Release, and Rollback Runbooks

- **Priority:** P1
- **Owner:** PLAT + DB
- **Skills:** PostgreSQL operations, Compose deployment, release engineering
- **Depends on:** `TASK-M11-02`, `TASK-M11-03`, `TASK-M10-04`
- **Inputs:** Final migrations, Compose configuration, tested backup/restore process.
- **Scope:** Provide PostgreSQL backup/restore automation, release sequence, migration ordering, health verification, rollback compatibility rules, and recovery steps. Redis policy cache must be rebuildable from PostgreSQL. Do not claim rollback is safe after an irreversible schema migration.
- **Outputs:** Backup/restore scripts, release and rollback runbook, restore-test evidence.
- **Acceptance:** A test deployment can be backed up, restored into an isolated environment, upgraded, and rolled back where schema compatibility permits.
- **Tests/evidence:** Restore drill; upgrade smoke test; rollback test; Redis rebuild test.
- **DoD:** Recovery procedures are executable and verified, not prose-only promises.

---

# 9. Dependency Graph and Execution Waves

The task dependency graph is authoritative. Agents must not start a task before its dependencies are `DONE` or explicitly accepted by the TL as a compatible pre-existing implementation.

## Wave 0 — Repository truth

- `TASK-M00-01`
- `TASK-M00-02`

## Wave 1 — Foundation and parallel infrastructure design

- `TASK-M01-01`
- `TASK-M02-01`
- `TASK-M11-01` may begin after the Go module and target platform are verified.
- `TASK-M07-01` may run in parallel after source authority is reconciled.

## Wave 2 — Durable infrastructure

- `TASK-M01-02`
- `TASK-M01-03`
- `TASK-M02-02`
- `TASK-M02-03`
- `TASK-M03-01`
- `TASK-M04-01`

## Wave 3 — Runtime cache and durable ingress

- `TASK-M03-02`
- `TASK-M04-02`
- `TASK-M03-03`
- `TASK-M05-01`

## Wave 4 — Snapshot, worker, and domain behavior

- `TASK-M03-04`
- `TASK-M05-02`
- `TASK-M06-01`
- `TASK-M07-02`

## Wave 5 — Checker and product commands

- `TASK-M06-02`
- `TASK-M06-03`
- `TASK-M07-03`
- `TASK-M07-04`

## Wave 6 — Moderation and command completion

- `TASK-M06-04`
- `TASK-M06-05`
- `TASK-M06-06`
- `TASK-M07-05`
- `TASK-M08-01`

## Wave 7 — Reliable actions and product workflows

- `TASK-M08-02`
- `TASK-M07-06`
- `TASK-M09-01`
- `TASK-M10-01`
- `TASK-M10-02`

## Wave 8 — Integration, security, and release

- `TASK-M09-02`
- `TASK-M10-03`
- `TASK-M10-04`
- `TASK-M11-02`
- `TASK-M11-03`
- `TASK-M11-04`

The TL may reorder independent tasks if dependencies remain satisfied and shared-file conflicts are avoided.

---

# 10. CI/CD and Quality Gates

Every pull request or integration change must pass the relevant gates. The final release must pass all gates.

| Gate | Required validation |
|---|---|
| `G-01` Formatting | `gofmt` and repository formatting checks |
| `G-02` Module integrity | `go mod tidy` verification / dependency consistency |
| `G-03` Static checks | `go vet` and configured static analysis |
| `G-04` Unit tests | All affected package tests |
| `G-05` Race tests | Race detector for concurrency-sensitive packages |
| `G-06` Database integration | Migrations, constraints, transactions, repositories |
| `G-07` Redis integration | ACL, atomic counters, publication, Pub/Sub, reconciliation |
| `G-08` Contract/behavior tests | Command catalog, checker registry, policy payload, action outcomes |
| `G-09` Security | Secret scan, dependency scan, image scan, negative authorization tests |
| `G-10` Container | Reproducible build, target validation, non-root runtime, smoke test |
| `G-11` Full integration | Webhook → inbox → worker → checker → action outbox → Telegram mock |
| `G-12` Recovery | App restart, Redis restart, DB interruption, outbox recovery, backup restore |
| `G-13` Performance | Hot-path benchmarks, concurrent workload, allocation and profiling review |

A green compile is not a green release. A task must pass the tests relevant to its behavior.

---

# 11. Performance and Reliability Acceptance

The team must measure rather than invent performance claims.

Required measurements:

- Webhook validation and durable inbox latency.
- Inbox claim/worker queue age.
- Snapshot lookup latency.
- Permission evaluation latency.
- Checker execution latency by checker family.
- Filter matcher throughput and allocations.
- Redis counter operation latency.
- Policy publication-to-snapshot-activation latency.
- Action job queue delay and Telegram API latency.
- PostgreSQL pool wait time and query latency.
- Memory growth as active group and policy counts increase.

Required correctness properties:

1. No PostgreSQL query for ordinary per-message permission/policy evaluation.
2. No Redis GET for ordinary per-message permission/policy evaluation.
3. Stateful Flood/Limit operations use atomic Redis semantics.
4. Every evaluation uses one snapshot revision.
5. No stale revision can replace a newer revision.
6. No webhook 2xx before durable inbox acceptance.
7. No duplicate logical inbox record for the same Telegram update.
8. No unbounded in-memory work queue.
9. No unbounded retry loop.
10. No blind retry of an ambiguous non-idempotent Telegram action.
11. No cross-group permission or data leakage.
12. No hidden assumption that Telegram permits an action without checking Bot API capability and bot admin rights.

There is no product-level rate limit added by this plan. Telegram's own API limits and operational backpressure must still be handled.

---

# 12. Definition of Done — Global

A task may be marked `DONE` only when all applicable conditions are met:

- The actual implementation exists in the assigned module.
- The task's acceptance criteria pass.
- Required unit/integration/contract/race/load tests have run.
- Error and failure paths are implemented, not only happy paths.
- Logs and metrics follow the project's logging skill.
- Security and tenant scope are respected.
- No secret or sensitive message body is exposed.
- No unrelated module or frozen contract was changed.
- Documentation/configuration is updated where the behavior requires it.
- The exact test commands and results are recorded in `.engineering/state.json`.
- The TL or assigned reviewer has accepted the implementation.

A task must not be marked complete merely because:
- files were created,
- a Docker image built,
- the program compiled,
- an endpoint returned 200,
- a test was written but not executed,
- a mocked test passed while the required integration path remains untested.

---

# 13. Agent Handoff and Parallel Work Protocol

## 13.1 Before an agent starts

The orchestrator gives the agent:

1. This complete `production_ready.md`.
2. The exact task ID and task section.
3. The relevant source files and local skill references.
4. The allowed module/file boundary.
5. The task dependencies and expected output.
6. Existing test evidence and current Git status.

The agent must read the task and relevant sources before editing.

## 13.2 During implementation

- One task, one primary owner.
- Do not edit outside the assigned module without TL approval.
- Do not silently change shared interfaces, SQL ownership, Redis payload schemas, or command syntax.
- Run focused tests after each meaningful change.
- Report blockers with the exact failing command, error, and affected contract.
- Continue unaffected work rather than stopping the entire project for a local blocker.

## 13.3 Review

The reviewer checks:

- Correctness against task acceptance criteria.
- Tenant isolation and authorization.
- Error and retry behavior.
- Race/concurrency safety.
- Logging and secret redaction.
- Test quality and execution evidence.
- Scope discipline and contract compatibility.

## 13.4 Integration

The TL integrates completed tasks in dependency order, resolves merge conflicts, runs cross-module tests, and updates the single canonical progress state.

---

# 14. Persistent Progress and Continue Protocol

The project must remain resumable after context or token exhaustion.

Use:

- `production_ready.md` — authoritative task definitions and dependencies.
- `.engineering/state.json` — the single canonical machine-readable progress state.

Do not create a second competing task inventory or multiple progress ledgers.

`.engineering/state.json` must contain:

- document version/hash,
- repository commit or working-tree identifier,
- current execution wave,
- task status by task ID,
- assigned agent,
- completion evidence and test commands,
- blockers and their exact reason,
- next ready task IDs,
- last update timestamp,
- current continuation summary.

After every completed task and every meaningful integration checkpoint:

1. Update the task status.
2. Record exact changed files.
3. Record commands actually executed and their exit results.
4. Record review outcome.
5. Record any contract/assumption decision.
6. Set the next executable task.
7. Save the state before moving to another task.

When the user says `continue`, the lead agent must:

1. Read `production_ready.md`.
2. Read `.engineering/state.json`.
3. Inspect Git status and current commit.
4. Verify the last task's actual files and tests.
5. Resume from the first dependency-satisfied task not marked `DONE`.
6. Never restart completed work without evidence that it is invalid.

If `.engineering/state.json` does not exist, initialize it from the actual repository and this task plan. If an older task ledger exists, inspect it and reconcile only once; do not create competing task systems. Legacy tasks for the superseded microservice architecture must not be executed as V1 tasks.

---

# 15. Master Task Index

All task definitions are in Section 8. This index is the complete task-ID inventory for V1.

| Module | Task IDs | Primary owner |
|---|---|---|
| M00 | `TASK-M00-01` – `TASK-M00-02` | TL / PROD |
| M01 | `TASK-M01-01` – `TASK-M01-03` | GO |
| M02 | `TASK-M02-01` – `TASK-M02-03` | DB / GO |
| M03 | `TASK-M03-01` – `TASK-M03-04` | GO / DB |
| M04 | `TASK-M04-01` – `TASK-M04-02` | GO |
| M05 | `TASK-M05-01` – `TASK-M05-02` | GO |
| M06 | `TASK-M06-01` – `TASK-M06-06` | PROD / GO |
| M07 | `TASK-M07-01` – `TASK-M07-06` | PROD / GO |
| M08 | `TASK-M08-01` – `TASK-M08-02` | GO / DB |
| M09 | `TASK-M09-01` – `TASK-M09-02` | GO / DB |
| M10 | `TASK-M10-01` – `TASK-M10-04` | GO / SEC / QA |
| M11 | `TASK-M11-01` – `TASK-M11-04` | PLAT / QA / DB |

**Total logical modules:** 12 (`M00`–`M11`)  
**Total implementation tasks:** 40  
**Deployable V1 containers:** 3 (`app`, `postgres`, `redis`)  
**Business microservices in V1:** 0

---

# 16. Genuine Open Decisions and Default Handling

The following are not reasons to stop implementation. The team should use the stated default unless an actual product source or test disproves it.

| Topic | V1 default | Handling |
|---|---|---|
| Filter matching semantics | Normalize Unicode and case; preserve documented behavior where known | Implement explicit tests; do not silently equate substring and whole-word matching |
| Multiple simultaneous violations | Deterministic documented precedence; conservative fallback for undocumented conflicts | Record reason codes and test order independence |
| Moderator lock bypass | No blanket bypass unless the product source explicitly grants it; UPanel controls individual exceptions | Derive from source, preserve role distinctions |
| Redis outage during Flood/Limit | Explicit checker dependency failure; do not fabricate a counter result | Report degraded mode and alert |
| Redis outage with valid snapshot | Continue ordinary policy evaluation using last known valid snapshot | Durable policy changes remain pending publication |
| Policy activation acknowledgement | Confirm active only after snapshot replacement | If durable but not active, report pending/degraded truthfully |
| Ambiguous Telegram action timeout | Mark outcome `UNKNOWN`; reconcile or retry only if safe | Never blindly repeat non-idempotent effects |
| Active group snapshot retention | Keep active group policies resident initially; measure memory before adding eviction | Do not add premature LRU complexity |
| Object Storage | Not required in V1 | Revisit only when the product needs owned binary storage |
| CI provider | Extend the repository's existing CI provider | Do not create a second pipeline system |
| Numeric SLOs | Establish from measured baseline and owner workload | Do not invent achieved availability or latency claims |

---

# 17. Final Handoff Checklist

The TL must verify these items before declaring V1 complete:

- [ ] Actual repository and existing work were inspected; no valid implementation was discarded.
- [ ] Current V1 source authority is clear and legacy microservice instructions are not accidentally executed.
- [ ] `important_edits.md` was inspected if present.
- [ ] All documented DigiAnti commands are represented in the canonical command catalog.
- [ ] Every implemented command has syntax, authorization, behavior, response, and tests.
- [ ] The app, PostgreSQL, and Redis are the only continuously running V1 containers.
- [ ] PostgreSQL is the only authoritative store for durable business data.
- [ ] Redis is rebuildable and has no public port.
- [ ] Runtime snapshots are immutable, versioned, and atomically replaced.
- [ ] Normal checker policy/permission evaluation has no DB or Redis network lookup.
- [ ] Flood/Limit counters use atomic Redis operations and explicit failure semantics.
- [ ] Webhook updates are durable before 2xx acknowledgement.
- [ ] Duplicate Telegram updates do not create duplicate logical processing.
- [ ] Per-group ordering and worker recovery are tested.
- [ ] Actions are durable and ambiguous outcomes are not blindly retried.
- [ ] Temporary operations survive restart.
- [ ] Logging and Dockerization skills were applied throughout.
- [ ] Base image selection and target architecture were validated.
- [ ] Compose networks, ports, volumes, secrets, and health checks are correct.
- [ ] CI gates run from a clean checkout.
- [ ] Race, integration, failure, and performance tests have evidence.
- [ ] Backup restore and release/rollback procedures have been exercised.
- [ ] `.engineering/state.json` records the final task status and test evidence.

**Final execution instruction:** Build the software in dependency order, keep tasks small and agent-owned, preserve the current V1 architecture, and validate real behavior. Do not return to architecture redesign unless implementation evidence exposes a genuine correctness or security defect.
