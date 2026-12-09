# Content Checker Engine
## Component Software Requirements Specification (SRS)

**Document:** `Content-Checker-Engine.md`  
**Document ID:** TGM-CCE-001  
**Version:** 1.1  
**Status:** Current V1 Baseline  
**Project:** Telegram Group Manager  
**Implementation Language:** Go  
**Durable Data Store:** PostgreSQL  
**Shared Runtime Cache and Ephemeral State:** Redis  
**Runtime Evaluation Representation:** Immutable in-process group snapshots  
**Deployment Model:** Single Go application container with PostgreSQL and Redis  
**Scope:** Message normalization, permission evaluation, content inspection, dynamic filters, Flood/Limit checks, moderation decisions, and checker-specific validation

---

# 1. Purpose

The Content Checker Engine is the message-inspection and moderation-decision component of Telegram Group Manager.

For each eligible incoming group message, it identifies the group and sender, obtains the active immutable runtime snapshot for that group, evaluates the sender's effective permissions, classifies the message, executes only applicable checker functions, and produces a structured moderation decision.

The engine supports group-specific moderation policies, including:

- Prohibited-word filters.
- Link and hidden-link restrictions.
- Message-type and media restrictions.
- Restrictions on message characteristics such as usernames, hashtags, forwards, and other supported Telegram entities.
- Flood detection.
- Message-count limits.
- User-specific permission exceptions.
- Configurable moderation outcomes.

The engine is performance-sensitive. Ordinary policy and permission evaluation must use the in-process snapshot and must not perform a PostgreSQL or Redis network lookup for every message. Flood and Message Limit checks are the explicit exception because their counters require atomic shared state in Redis.

# 2. Document Boundaries and Related Documents

This document defines the Content Checker Engine's behavior and checker-specific requirements. It does not replace the other four project documents.

| Document | Owns | This document must not duplicate |
|---|---|---|
| `Software Requirements Specification (SRS).md` | Product-wide scope, commands, user-visible workflows, and product acceptance | The complete product command catalog or general product workflows |
| `architecture.md` | V1 application/runtime architecture, containers, PostgreSQL and Redis connectivity, snapshot lifecycle, startup, recovery, and deployment | Detailed checker algorithms or the full checker registry |
| `database_schema.md` | PostgreSQL entities and relationships, Redis namespaces and data contracts, constraints, indexes, transactions, and migrations | Checker algorithms or user-facing command behavior |
| `production_ready.md` | Implementation tasks, ownership, dependencies, execution order, engineering gates, and release evidence | A second implementation plan or duplicate task breakdown |
| `Content-Checker-Engine.md` | Checker registry, message normalization/classification, permission evaluation within message checking, filter matching, moderation decisions, and checker-specific tests | Deployment topology, SQL schema, Redis key serialization/TTL, or the project-wide task plan |

When this document refers to PostgreSQL, Redis, or runtime snapshots, it defines only the checker engine's required behavior. Exact container connectivity, Redis key formats, TTLs, snapshot publication/reconciliation mechanics, SQL structures, and migration details remain in `architecture.md` and `database_schema.md`.

# 3. V1 Architectural Principles

The V1 engine MUST follow these principles:

1. PostgreSQL is the authoritative source for durable group policies, roles, permissions, filters, and other persistent business configuration.
2. Redis is the single shared, rebuildable logical runtime cache and the store for the ephemeral/stateful runtime data assigned to it by `architecture.md` and `database_schema.md`.
3. The Go process maintains one immutable, compiled runtime snapshot per active group for normal checker evaluation.
4. The in-process snapshot is a read-optimized runtime representation, not a second authoritative data store and not an independently writable cache.
5. Redis runtime policy payloads are rebuildable from PostgreSQL. Redis must never become the only copy of durable policy or permission data.
6. Normal policy, permission, and dynamic-filter evaluation MUST read from the pinned in-process snapshot. It MUST NOT query PostgreSQL or Redis for each message.
7. Flood and Message Limit checks MAY perform the required atomic Redis counter operation. They MUST NOT use process-local counters as a substitute for the shared V1 counter state.
8. Static checker definitions remain in Go code. Dynamic group policies and filter entries are persisted and can change at runtime.
9. Checker functions execute inside the Go application process. They are not separate services or containers.
10. Checkers inspect and report violations. They do not execute Telegram moderation actions directly.
11. A message evaluation MUST use one complete snapshot revision from beginning to end.
12. Policy updates MUST be persisted before the corresponding runtime revision is published and activated.
13. Runtime snapshot replacement MUST be atomic. A partially built or invalid snapshot must never become visible.
14. The engine MUST preserve group and user isolation in every lookup and decision.
15. Missing or invalid policy data MUST NOT be interpreted as unrestricted access or an automatic allow.

The detailed snapshot lifecycle and Redis recovery process are owned by `architecture.md`. This document specifies how the checker engine consumes snapshots and behaves when its dependencies are unavailable.

# 4. Engine Components

## 4.1 Logical Components

The engine consists of the following in-process components:

| Component | Responsibility |
|---|---|
| Message Normalizer | Extract the relevant Telegram message identity, content, entities, and metadata |
| Runtime Snapshot Provider | Return the active immutable snapshot for the message's bot/group scope |
| Static Checker Registry | Define the checker types implemented by the application |
| Message Classifier | Identify all relevant characteristics of the message |
| Permission Evaluator | Resolve the sender's effective permissions using the pinned snapshot |
| Content Checkers | Inspect applicable text, entity, media, and message characteristics |
| Filter Matcher | Match dynamic prohibited terms using the compiled filter representation |
| Flood Guard | Evaluate message frequency using atomic Redis counters |
| Message Limit Guard | Evaluate configured message limits using atomic Redis counters |
| Policy Decision Engine | Combine violations and permissions into one deterministic decision |
| Action Executor | Execute the selected Telegram operation outside checker functions |

These are logical components within one Go application. They MUST NOT be deployed as separate checker services or containers in V1.

## 4.2 Processing Flow

```text
Telegram Update
      |
      v
Message Normalizer
      |
      v
Resolve bot_id, chat_id, user_id
      |
      v
Get and Pin Active In-Process Group Snapshot
      |
      v
Evaluate User Permissions
      |
      v
Message Classifier
      |
      v
Execute Applicable Checkers
      |
      +-------------------------------+
      |                               |
      v                               v
Snapshot-Based Checks          Stateful Checks
(text, links, media,           (Flood / Message Limit)
filters, permissions)                 |
      |                               v
      |                         Redis Atomic Counter
      |                               |
      +---------------+---------------+
                      |
                      v
             Policy Decision Engine
                      |
                      v
               Structured Decision
                      |
                      v
                Action Executor
                      |
                      v
                 Telegram API
```

The normalizer, snapshot lookup, permission evaluation, classification, ordinary content checks, filter matching, and decision construction use in-process function calls.

Only stateful checks such as Flood and Message Limit access Redis during evaluation, and only for their required atomic counter operations. No checker performs a per-message PostgreSQL lookup.

# 5. Message Identity and Normalization

## 5.1 Required Message Information

The Message Normalizer MUST extract the information required for subsequent evaluation.

Minimum fields:

- `bot_id`
- `chat_id`
- `message_id`
- `user_id`, when the update has a user sender
- `message_type`
- `message_text`, when present
- `caption`, when present
- `entities`
- `caption_entities`
- `media_metadata`, when present
- `forward_metadata`, when present
- `message_timestamp`
- `reply/context metadata`, when relevant to the documented checker or command behavior

Fields unavailable in a particular Telegram update MUST remain absent. The normalizer MUST NOT fabricate values.

## 5.2 Identity Resolution

The engine MUST distinguish:

- Telegram user identity.
- Telegram group identity.
- Internal application roles.
- Telegram administrator status.
- Bot identity.

The sender's Telegram user ID and group ID are obtained from the incoming update. Internal application roles and permissions are obtained from the pinned group snapshot.

Telegram administrator status MUST NOT be inferred from the internal Owner, Moderator, VIP, or Exempt role.

The normal message-processing path MUST NOT perform a Telegram API lookup for every sender.

## 5.3 Unsupported or Incomplete Updates

An update that does not contain a supported group message or a usable sender identity MUST be handled according to the update type and product requirements. It MUST NOT cause a panic, cross-group lookup, or fabricated identity.

# 6. Runtime Policy Snapshot

## 6.1 Purpose

The Runtime Policy Snapshot is the engine's read-optimized, immutable representation of the active policies and permissions for one group.

The checker engine reads ordinary policy and permission data from this snapshot rather than querying PostgreSQL or Redis during each message evaluation.

The snapshot is compiled from the current versioned runtime policy payload made available through the shared Redis runtime cache. PostgreSQL remains authoritative for durable policy data. Redis and the in-process snapshot are both rebuildable runtime representations.

## 6.2 Relationship Between PostgreSQL, Redis, and Go Memory

```text
PostgreSQL
  Authoritative durable group configuration,
  roles, permissions, and filter definitions
       |
       | committed policy revision / publication intent
       v
Redis
  One shared, rebuildable runtime cache
  containing versioned policy payloads and active revision
       |
       | load/validate/compile on publication or reconciliation
       v
Go Process Memory
  One immutable compiled snapshot per active group
       |
       | pinned once for the entire evaluation
       v
Content Checker Engine
```

Important rules:

- PostgreSQL is the source of truth for durable business configuration.
- Redis is the shared runtime cache; it is not a second authoritative database.
- Go memory contains the active compiled snapshot used by the checker hot path.
- The in-process snapshot is not independently writable and must not diverge through local mutations.
- The application MUST NOT create separate competing policy caches for individual checkers.
- The checker engine MUST NOT read Redis for ordinary permission, checker-setting, or filter lookups on every message.

The exact Redis namespaces, serialization, versioning, publication, reconciliation, and startup recovery procedures are defined in `architecture.md` and `database_schema.md`.

## 6.3 Snapshot Contents

A group snapshot MUST contain all data required by ordinary checker evaluation, including the applicable subset of:

```text
GroupRuntimeSnapshot
│
├── Identity
│   ├── bot_id
│   ├── chat_id
│   └── revision
│
├── Group State
│   ├── lifecycle/status
│   └── checker-relevant capabilities
│
├── Roles and Permissions
│   ├── user role assignments
│   ├── effective permissions
│   └── user-specific authorization overlays
│
├── Moderation Configuration
│   ├── checker enablement
│   ├── lock settings
│   ├── message restrictions
│   ├── Flood configuration
│   └── Message Limit configuration
│
├── Dynamic Filters
│   ├── active filter terms
│   ├── configured filter actions
│   └── compiled matching representation
│
└── Other Checker Inputs
    └── only settings required by the checker engine
```

The snapshot MUST include a revision and schema/version identity sufficient to validate that the loaded payload is complete and compatible with the running application.

This is a logical content definition, not a duplicate database schema.

## 6.4 Snapshot Read Requirements

- Snapshot lookup MUST be scoped by both `bot_id` and `chat_id`.
- A message evaluation MUST pin one snapshot revision before permission and policy evaluation.
- All checker functions participating in that evaluation MUST use the same pinned revision.
- Snapshot data MUST be immutable after publication.
- Concurrent readers MUST be safe.
- User permission lookup MUST be efficient.
- Dynamic filter matching MUST use a precompiled representation.
- Missing, invalid, or incompatible snapshots MUST NOT be treated as an empty policy or unrestricted permission set.

## 6.5 Snapshot Activation and Policy Updates

When an administrator changes a group policy or filter, the effective behavior MUST follow this logical sequence:

1. Validate the requested change and the actor's authorization.
2. Persist the durable configuration change and its policy revision/publication intent in PostgreSQL.
3. Build and publish the complete versioned runtime policy payload through the shared Redis cache.
4. Load and validate the new payload in the Go process.
5. Compile the required runtime structures, including dynamic filter matchers.
6. Atomically replace the active in-process snapshot for that group.
7. Report the new policy revision as active only after activation has succeeded.

A message already evaluating against the previous immutable revision MAY finish using that revision. New evaluations after activation MUST use the new revision.

The implementation MUST NOT mutate a snapshot while concurrent readers are using it.

The exact transaction/outbox mechanics, Redis publication protocol, and missed-notification reconciliation are specified in `architecture.md`, `database_schema.md`, and `production_ready.md`.

## 6.6 Startup, Cache Miss, and Recovery

The checker engine MUST become ready for a group only when it has a valid snapshot for that group.

- A cold application start MUST rebuild or load valid runtime snapshots using the recovery process defined in `architecture.md`.
- Redis policy payloads MUST be recoverable from PostgreSQL.
- If a valid in-process snapshot already exists and Redis becomes temporarily unavailable, ordinary snapshot-based checks MAY continue using the last known valid revision.
- If no valid snapshot exists, the engine MUST NOT silently allow the message or invent default permissions.
- If the active revision cannot be validated or reconciled, the application MUST expose the degraded state through its health/observability mechanisms.
- A failed policy publication MUST NOT be reported as an active policy update.

The checker engine does not define container health checks, retry schedules, or Redis recovery commands; those belong in `architecture.md`.

# 7. Static Checker Registry

## 7.1 Purpose

The Static Checker Registry defines the inspection capabilities implemented by the application.

It is part of the Go application code. It is not a user-editable database table and is not stored as dynamic group configuration.

Group administrators configure which supported checks are enabled and how their results should be handled. Those per-group settings are represented in the active runtime snapshot.

## 7.2 Initial Checker Types

The initial checker types include:

| Checker | Responsibility |
|---|---|
| Link Inspector | Detect ordinary URLs |
| Hyper Inspector | Detect hidden text links |
| Username Inspector | Detect usernames |
| Hashtag Inspector | Detect hashtags |
| Text Inspector | Inspect message text |
| Language Inspector | Detect configured language characteristics |
| Emoji Inspector | Detect emoji usage |
| Photo Inspector | Detect photos |
| Sticker Inspector | Detect stickers |
| Animated Sticker Inspector | Detect animated stickers |
| Video Inspector | Detect videos |
| Video Note Inspector | Detect video notes |
| Audio Inspector | Detect audio |
| Voice Inspector | Detect voice messages |
| Document Inspector | Detect documents |
| Contact Inspector | Detect contacts |
| Location Inspector | Detect locations |
| Forward Inspector | Detect forwarded messages |
| Inline/Game Inspector | Inspect supported inline and game content |
| Filter Matcher | Match prohibited words |
| Flood Guard | Detect excessive message frequency |
| Message Limit Guard | Enforce configured message limits |

The final registry entries, aliases, command mappings, and role interactions MUST be derived from the current DigiAnti command documentation as required by `production_ready.md`.

The registry MUST preserve documented distinctions. Examples:

- Link and Hyper are separate.
- Video and VideoNote are separate.
- Audio and Voice are separate.
- Sticker and AnimatedSticker are separate.
- Lock Command and Lock Cmd are separate.

The registry MUST NOT merge semantically different controls without evidence from the product sources.

## 7.3 Checker Interface and Responsibilities

Checkers MUST follow a consistent internal contract and return structured violations.

Conceptually:

```go
type Checker interface {
    Name() string

    Check(
        ctx context.Context,
        message Message,
        snapshot GroupRuntimeSnapshot,
        permissions UserRuntimePermissions,
    ) ([]Violation, error)
}
```

The concrete Go interface MAY be adapted to the existing codebase, provided the behavioral boundaries below remain intact.

Ordinary content checkers:

- MUST use the message and pinned snapshot supplied to them.
- MUST NOT query PostgreSQL.
- MUST NOT perform Redis lookups for ordinary policy or permission data.
- MUST NOT execute Telegram API operations.
- MUST NOT make external network requests to inspect message content.
- MUST return structured violations rather than applying punishment.

Flood and Message Limit are stateful checker types. They MAY use a narrowly scoped Redis counter adapter for their atomic counter operation. They MUST NOT use Redis as a substitute for the pinned snapshot when reading policy configuration.

# 8. User Permissions

## 8.1 Supported Internal Roles

The engine MUST support the following internal roles:

| Role | Description |
|---|---|
| Owner | Highest internal authority |
| Moderator | Configurable management permissions |
| VIP | Access to the documented entertainment functionality |
| Exempt | Specific documented exemptions |
| Regular | Default group user |

Internal roles MUST be evaluated separately from Telegram administrator status.

## 8.2 Permission Evaluation

Before executing applicable moderation checks, the engine MUST evaluate the sender's effective permissions using the pinned group snapshot.

The evaluation MUST consider the applicable:

- Internal role.
- Individual permissions.
- UPanel restrictions.
- Group-level policy.
- Explicit exemptions.
- Temporary role/permission expiration state represented in the active snapshot.

All permission decisions MUST be scoped to the current `(bot_id, chat_id, user_id)` context.

## 8.3 VIP

VIP users bypass ordinary bot locks in normal mode unless special restrictions are configured through UPanel.

VIP MUST NOT automatically gain administrative management permissions.

## 8.4 Exempt

Exempt users remain subject to ordinary group locks.

The documented exemptions are limited to:

- ForceAdd.
- ForceJoin.
- Limit.

Exempt MUST NOT be implemented as a global moderation bypass.

## 8.5 Moderator

Moderator permissions are configurable.

The documented Moderator role cannot promote or demote users.

Whether moderators automatically bypass content locks is not established by the current specification and MUST remain an explicit policy decision. Do not introduce a blanket bypass without product-source evidence.

## 8.6 Owner

The internal bot Owner role is separate from Telegram's actual group creator status.

Only the original creator may perform the documented internal Owner assignment and removal operations. The source of verified ownership and its persistence are defined by the product SRS and database schema.

# 9. Dynamic Group Policies

## 9.1 Purpose

Dynamic Group Policies define which checker functions are active and how their results should be handled for each group.

These settings are durable product configuration in PostgreSQL. Their active runtime representation is published through Redis and compiled into the in-process group snapshot.

## 9.2 Policy Categories

The initial categories include:

- Message-type restrictions.
- Content restrictions.
- Link restrictions.
- Text restrictions.
- Emoji restrictions.
- Forward restrictions.
- Command restrictions.
- Strict mode.
- Flood settings.
- Message count limits.
- Character limits.
- Word-filter configuration.
- Punishment configuration.

Each group MUST have independent policy configuration unless a future approved product requirement explicitly introduces shared policies.

## 9.3 Policy Requirements

- Every policy MUST belong to a group and bot scope.
- Unsupported checker types MUST be rejected.
- Invalid actions MUST be rejected.
- Policy changes MUST be persisted in PostgreSQL.
- Runtime policy revisions MUST be identifiable.
- A complete new runtime revision MUST be published and activated without restarting the application.
- The engine MUST NOT observe a partially updated combination of settings.
- The same message evaluation MUST NOT mix policy data from different revisions.

## 9.4 Separation of Static and Dynamic Data

Static checker definitions determine what the software is capable of inspecting.

Dynamic group policies determine:

- Which supported checks are enabled for a group.
- Which settings apply to each enabled check.
- Which configured action applies when a violation is detected.
- Which dynamic filter terms are active.

A user command MUST NOT create an arbitrary executable checker or modify the static registry.

# 10. Dynamic Word Filter System

## 10.1 Purpose

The Word Filter System allows authorized group administrators to define prohibited words or terms dynamically.

Messages matching configured terms MUST produce the corresponding structured violation and configured moderation action.

The matcher MUST use the compiled representation held in the active in-process group snapshot.

## 10.2 Supported Commands

The initial implementation MUST preserve the documented DigiAnti commands:

| Command | Behavior |
|---|---|
| `AddFilter <word>` | Delete matching message |
| `FilterWarn <word>` | Delete message and warn sender |
| `FilterBan <word>` | Delete message and ban sender |
| `FilterMute <word>` | Delete message and mute sender |
| `RemFilter <word>` | Remove a filtered word |
| `FilterList` | Display filtered words |
| `Clean FilterList` | Clear the filter list |
| `Filter` | Start the documented multiple-word filtering workflow |
| `Panel PV` | Access filter management through private chat |

Exact syntax, authorization, responses, and interactive workflow behavior remain governed by the current command/product documentation and the main SRS.

## 10.3 Filter Data and Ownership

Each filter entry logically belongs to a bot/group scope and includes the term, configured action, creation information, and active state as required by `database_schema.md`.

PostgreSQL owns the durable filter definition. Redis carries the rebuildable runtime policy payload. Go memory holds the compiled matcher used by the checker hot path.

This section defines logical requirements only. The actual tables, columns, indexes, constraints, and Redis key formats MUST be defined only in `database_schema.md`.

## 10.4 Filter Compilation

The application MUST compile filter terms into a structure optimized for multi-pattern matching.

A multi-pattern algorithm such as Aho-Corasick SHOULD be evaluated against simpler alternatives using realistic benchmarks. The implementation MUST choose the simplest approach that meets measured requirements.

Compilation MUST occur when a new runtime policy revision is built, including after:

- A filter is added.
- A filter is removed.
- The filter list is cleared.
- A relevant group policy is reloaded.

The normal message hot path MUST NOT compile filter patterns.

## 10.5 Filter Matching

The matcher MUST:

- Support multiple terms.
- Handle messages containing multiple candidate terms.
- Apply the action associated with the matched filter according to the policy decision rules.
- Return structured violation information.
- Avoid PostgreSQL access.
- Avoid Redis policy reads.
- Avoid unnecessary allocations and repeated preprocessing.
- Operate only on the filter matcher from the pinned snapshot revision.

Exact matching semantics, including case sensitivity, Unicode normalization, word boundaries, punctuation, and substring behavior, MUST be settled as checker-specific decisions before final acceptance. Do not silently assume undocumented DigiAnti behavior.

## 10.6 Filter Updates

A successful filter update MUST follow the policy-update lifecycle in Section 6.5.

The command or workflow MUST NOT report that the new filter is active until the corresponding runtime revision has been activated. A durable change that has not yet become active MUST be reported truthfully as pending or failed according to the application contract.

# 11. Message Classification and Inspection

## 11.1 Message Classifier

The Message Classifier identifies the characteristics of each incoming message and provides a normalized representation to applicable checker functions.

Examples include:

- Text message.
- Photo.
- Video.
- Sticker.
- Document.
- Voice.
- Audio.
- Contact.
- Location.
- Forwarded message.
- Message containing URL entities.
- Message containing hidden links.
- Message containing usernames or hashtags.
- Supported inline/game content.

A single message MAY have multiple characteristics.

## 11.2 Checker Execution

Only applicable and enabled checkers SHOULD execute.

For example, a message containing an ordinary URL does not need to execute unrelated media-inspection logic.

The engine MUST avoid unnecessary checker execution while preserving all checks required by the active policy.

## 11.3 Inspection Restrictions

The synchronous checker path MUST NOT:

- Download Telegram media.
- Fetch destination URLs.
- Call external reputation services.
- Execute arbitrary external network requests for content inspection.
- Query PostgreSQL for each message.
- Read ordinary policy or permission data from Redis for each message.
- Perform expensive operations unrelated to the active policy.

The Redis counter operation required by an enabled Flood or Message Limit checker is permitted as specified in Section 12.

# 12. Flood and Message Limits

## 12.1 Flood Guard

Flood Guard detects excessive message frequency.

It MUST use the applicable group policy from the pinned snapshot and the sender identity from the normalized message.

The required counter state MUST be maintained in Redis using atomic operations. The counter scope MUST include:

```text
bot_id + chat_id + user_id
```

The counter operation MUST use bounded expiration appropriate to the configured time window. Exact key serialization, atomic command/Lua implementation, and TTL contract belong in `database_schema.md`.

## 12.2 Message Limit Guard

Message Limit Guard enforces configured message-count and time restrictions.

It MUST evaluate the applicable settings from the pinned snapshot and use the corresponding atomic Redis counter state.

Counter scope MUST prevent interference between bots, groups, and users.

## 12.3 Redis Failure During Stateful Checks

If Redis is unavailable or a required counter operation fails:

- The checker MUST return an explicit dependency failure.
- It MUST NOT fabricate a successful counter result.
- It MUST NOT silently treat the user as under the configured limit.
- It MUST NOT substitute an uncoordinated process-local counter and claim equivalent correctness.
- The degraded result MUST be observable.
- The decision pipeline MUST preserve the distinction between a confirmed violation, a confirmed non-violation, and an unavailable check.

The final handling of an unavailable required check MUST follow the safe decision behavior defined by the application. It MUST NOT be converted into an ordinary `ALLOW` merely because the counter dependency failed.

## 12.4 Scope of Counters

Flood and Message Limit counters are ephemeral runtime state, not durable business configuration. They belong in Redis and may reset according to the Redis lifecycle and the documented recovery behavior.

Persistent analytics or historical moderation records, if required, are separate durable product data and are not substitutes for live counters.

# 13. Policy Decision Engine

## 13.1 Purpose

The Policy Decision Engine combines checker results and applicable permissions into one final moderation decision.

It MUST be the central decision-making component.

Individual checkers MUST NOT independently execute moderation actions.

## 13.2 Decision Output

A decision SHOULD contain:

```text
Decision
├── Bot ID
├── Group ID
├── User ID
├── Message ID
├── Snapshot Revision
├── Violations
├── Selected Action
├── Decision Reason
└── Evaluation Status
```

The output MUST identify the snapshot revision used for evaluation.

## 13.3 Supported Actions

The initial action categories include:

- Allow.
- Delete.
- Warn.
- Ban.
- Mute.
- Restrict.

The final action MUST be determined by the applicable group policy and user permissions.

The engine MUST NOT invent an action when a required policy is missing or invalid.

## 13.4 Multiple Violations

A single message MAY violate multiple policies.

The decision engine MUST handle multiple violations deterministically.

The precedence between conflicting punishment actions MUST be explicit and covered by tests. It MUST NOT depend on incidental checker execution order.

Where the product sources do not define precedence, use a conservative deterministic rule, document that implementation decision in the relevant code/tests, and keep it consistent across executions. Do not claim that an undocumented rule is original DigiAnti behavior.

## 13.5 Evaluation Status

The engine MUST distinguish at least:

- A completed evaluation with no violation.
- A completed evaluation with one or more violations.
- An evaluation that could not complete because required policy/snapshot data was unavailable.
- An evaluation that could not complete because a required stateful dependency, such as Redis counters, failed.

A dependency failure MUST NOT be represented as a successful clean evaluation.

# 14. Action Executor Boundary

## 14.1 Responsibilities

The Action Executor receives the final decision and performs the required Telegram operations.

Examples:

- Delete a message.
- Send a warning.
- Ban a user.
- Mute a user.
- Restrict a user.

## 14.2 Separation of Responsibilities

The Content Checker Engine evaluates messages and produces decisions.

Telegram API execution MUST remain outside individual checker implementations. The Action Executor owns the actual Telegram operation and its outcome.

## 14.3 Failure Handling

The checker engine and decision pipeline MUST preserve the distinction between:

- A moderation decision being produced.
- An action being queued or accepted for execution.
- Telegram successfully applying the action.
- Telegram returning a permanent or transient failure.
- The outcome being uncertain.

The Action Executor's durable job state, attempt history, retry policy, and handling of ambiguous `UNKNOWN` outcomes are defined by `database_schema.md` and `production_ready.md`. This document does not define a second action state machine.

# 15. Data Ownership and Access Boundaries

This section defines only the data-access behavior required by the checker engine. The complete data model is owned by `database_schema.md`.

## 15.1 PostgreSQL

PostgreSQL is authoritative for durable checker-related data, including:

- Group checker configuration.
- Group roles and permissions.
- User-specific permission overrides.
- Dynamic filter definitions.
- Durable punishment configuration.
- Any required durable moderation records.

The checker engine MUST NOT write directly to database tables owned by unrelated application components. Policy changes MUST use the appropriate application use case and persistence boundary.

## 15.2 Redis

Redis is the shared, rebuildable runtime store for checker-related runtime data, including:

- Versioned runtime policy payloads and active revision references.
- Flood counters.
- Message Limit counters.
- Policy-change notifications.

Redis MUST NOT become the only authoritative copy of durable group configuration, permissions, or filters.

Interactive workflow sessions and other Redis-owned runtime data are defined by the main SRS, `architecture.md`, and `database_schema.md`; they are not checker-engine entities.

## 15.3 Go Process Memory

The Go process holds the active immutable compiled snapshot used by normal checker evaluation.

The snapshot is rebuilt from the current valid runtime policy payload and ultimately recoverable from PostgreSQL. It MUST NOT be independently modified by individual checkers.

## 15.4 Access Rules

- Normal checker evaluation MUST use the pinned in-process snapshot.
- Normal checker evaluation MUST NOT query PostgreSQL.
- Ordinary policy and permission lookup MUST NOT issue a Redis network request.
- Flood and Message Limit MAY use Redis atomic counter operations.
- Checkers MUST NOT bypass application use cases to mutate durable policy.
- Runtime snapshot updates MUST use the shared publication/activation lifecycle.
- All reads and decisions MUST preserve `(bot_id, chat_id, user_id)` scope where applicable.

## 15.5 Dependency Failure

If PostgreSQL becomes unavailable while a valid snapshot exists, ordinary snapshot-based evaluation MAY continue using the last known valid revision. Durable configuration changes MUST fail explicitly and MUST NOT be reported as committed.

If Redis becomes unavailable while a valid snapshot exists, ordinary snapshot-based evaluation MAY continue. Redis-dependent Flood and Message Limit checks MUST return explicit dependency failures.

If no valid snapshot exists for a group, the engine MUST NOT invent default permissions or silently treat unknown policy as unrestricted.

# 16. Performance Requirements

The Content Checker Engine is the most performance-sensitive part of the application.

| ID | Requirement |
|---|---|
| PERF-01 | No PostgreSQL query in normal message evaluation |
| PERF-02 | No external network request during synchronous content inspection |
| PERF-03 | Ordinary policy and permission lookup is in-process snapshot-based |
| PERF-04 | No Redis network lookup for ordinary policy, permission, or filter data on every message |
| PERF-05 | Flood and Message Limit use atomic Redis counter operations when enabled |
| PERF-06 | Checker functions avoid unnecessary allocations |
| PERF-07 | Dynamic filter matching uses a compiled representation |
| PERF-08 | Unrelated checkers do not execute unnecessarily |
| PERF-09 | Concurrent message evaluation is safe |
| PERF-10 | Snapshot replacement does not expose partial state or block readers for an extended period |
| PERF-11 | Stateful Redis counter operations have bounded key lifetime |
| PERF-12 | Performance is measured through repeatable benchmarks |

No arbitrary numerical latency or throughput target is imposed by this document.

Concrete p50, p95, and p99 targets MUST be established through benchmarking against the initial implementation and expected deployment workload. Benchmark results and production capacity decisions belong in the implementation/release evidence maintained under `production_ready.md`.

# 17. Concurrency and Consistency

The engine MUST support concurrent incoming messages.

Requirements:

1. Multiple messages MAY be evaluated simultaneously.
2. Each message MUST pin exactly one complete snapshot revision.
3. Snapshot objects MUST be immutable after publication.
4. Snapshot replacement MUST be atomic.
5. Shared Redis counters MUST use atomic operations.
6. Filter compilation MUST NOT block unrelated group evaluations unnecessarily.
7. A message evaluation MUST NOT mix permissions from one revision with checker settings from another.
8. Partial policy updates MUST never become visible.
9. Stale policy notifications MUST NOT cause the active revision to move backwards.
10. A failed snapshot build MUST leave the last valid snapshot intact.

The implementation SHOULD use Go concurrency primitives appropriate to the workload, including atomic pointer replacement and immutable data structures where suitable.

# 18. Security Requirements

- User permissions MUST be evaluated within the correct bot and group context.
- A user's role in one group MUST NOT grant permissions in another group.
- Bot, group, and user identifiers MUST be validated.
- Untrusted message content MUST never be interpreted as executable code.
- Filter terms MUST be validated and safely compiled.
- Invalid policy configurations MUST be rejected.
- Checkers MUST NOT receive database credentials or direct database access.
- Redis access MUST be limited to the application interfaces required by the checker engine.
- Sensitive message content MUST NOT be written to ordinary application logs.
- Administrative policy changes MUST be auditable.
- Missing or unknown permission data MUST NOT become unrestricted permission.

# 19. Observability

The implementation MUST provide structured logging and measurable runtime behavior.

## 19.1 Required Metrics

Initial metric categories:

- `checker_messages_processed_total`
- `checker_violations_total`
- `checker_decisions_total`
- `checker_evaluation_duration_seconds`
- `checker_snapshot_lookups_total`
- `checker_snapshot_revision`
- `checker_snapshot_load_failures_total`
- `checker_snapshot_activation_total`
- `checker_filter_matches_total`
- `checker_flood_counter_operations_total`
- `checker_limit_counter_operations_total`
- `checker_stateful_dependency_failures_total`
- `checker_action_failures_total`
- `checker_active_groups`

Metric labels MUST remain bounded. Raw message text, user-generated strings, and arbitrary IDs MUST NOT be used as unbounded metric labels.

## 19.2 Logging

Important events include:

- Snapshot load or validation failures.
- Snapshot activation and revision changes.
- Policy publication/activation failures as observed by the checker runtime.
- Filter modification outcomes.
- Checker execution errors.
- Stateful Redis counter failures.
- Moderation decisions at the approved audit/logging level.
- Telegram action failures reported by the Action Executor.

Normal successful message processing SHOULD NOT produce excessive logs. Raw message bodies and sensitive content MUST NOT be logged.

# 20. Testing Requirements

## 20.1 Unit Tests

Each checker MUST have unit tests covering:

- Valid input.
- Invalid input.
- Empty input.
- Boundary conditions.
- Enabled and disabled policies.
- Multiple simultaneous violations.
- Missing optional Telegram fields.
- Correct use of the pinned snapshot revision.

## 20.2 Permission Tests

Test all supported roles:

- Owner.
- Moderator.
- VIP.
- Exempt.
- Regular.

Test individual UPanel restrictions, role expiration, missing permission data, and cross-group isolation.

## 20.3 Filter Tests

Test:

- Adding a word.
- Removing a word.
- Multiple filters.
- Multiple matches in one message.
- Different configured punishment actions.
- Clearing the list.
- Unicode and normalization behavior.
- Concurrent filter updates and message evaluation.
- Snapshot activation after filter changes.
- Old in-flight evaluations completing against their pinned revision.

## 20.4 Snapshot Tests

Test:

- Loading a valid versioned group snapshot.
- Rejecting malformed or incompatible payloads.
- Atomic replacement.
- Concurrent readers during replacement.
- One evaluation using exactly one revision.
- Stale notification handling.
- Missed-notification reconciliation behavior at the integration boundary.
- Redis outage while a valid in-process snapshot exists.
- Missing snapshot behavior.
- Snapshot rebuild after application restart.
- No partial snapshot visibility.

The Redis publication and PostgreSQL rebuild mechanics are tested according to `architecture.md` and `database_schema.md`.

## 20.5 Stateful Counter Tests

Test:

- Atomic Flood counter operations.
- Atomic Message Limit counter operations.
- Counter scoping by bot, group, and user.
- Expiration behavior.
- Concurrent updates.
- Redis timeout and unavailable behavior.
- Explicit dependency failure propagation.
- No substitution with process-local counters that claim shared correctness.

## 20.6 Integration Tests

Test the complete flow:

```text
Telegram Update
    -> Message Normalization
    -> Snapshot Pinning
    -> Permission Evaluation
    -> Message Classification
    -> Applicable Checker Execution
    -> Optional Redis Stateful Counter
    -> Policy Decision
    -> Action Executor
```

Integration tests MUST verify:

- Ordinary policy and permission evaluation does not query PostgreSQL.
- Ordinary policy and permission evaluation does not issue Redis network lookups.
- Enabled Flood/Limit checks use Redis atomic operations.
- Redis counter failure is not converted into a successful clean evaluation.
- Checkers do not call Telegram API operations directly.

## 20.7 Performance Tests

Benchmark:

- Snapshot lookup.
- User permission lookup.
- Message classification.
- Filter matching.
- Individual checker execution.
- Complete ordinary message evaluation.
- Flood/Limit Redis counter path separately.
- Concurrent message evaluation.
- Snapshot replacement during message processing.

Benchmarks MUST distinguish the ordinary in-memory path from the stateful Redis counter path.

# 21. Acceptance Criteria

The V1 checker implementation is acceptable only when the following conditions are satisfied.

**AC-01 — Normal Message**

Given a valid group snapshot and user permissions, when a normal message arrives, the engine evaluates it using the pinned in-process snapshot and returns the correct decision.

**AC-02 — No Database Hot-Path Reads**

Given a valid loaded snapshot, when an ordinary message is evaluated, the checker engine MUST NOT issue a PostgreSQL query.

**AC-03 — No Ordinary Redis Hot-Path Reads**

Given a valid loaded snapshot, when an ordinary policy, permission, or filter check is evaluated, the engine MUST NOT issue a Redis network lookup.

**AC-04 — Stateful Redis Counters**

Given an enabled Flood or Message Limit policy, the relevant checker uses the atomic Redis counter operation defined for that policy.

**AC-05 — User Permissions**

Given different internal roles and UPanel configurations, when messages arrive, applicable permissions are correctly evaluated within the correct group.

**AC-06 — Dynamic Filter**

Given a configured prohibited word, when a message matches it, the configured violation and action are selected.

**AC-07 — Filter Modification**

Given an authorized administrator adds or removes a filter, when the new policy revision becomes active, subsequent evaluations use the new filter without restarting the application.

**AC-08 — Atomic Snapshot Update**

Given concurrent message evaluations, when a group policy changes, each evaluation uses one complete snapshot revision and no partial policy becomes visible.

**AC-09 — Snapshot Recovery**

Given the application restarts, when the runtime recovery process completes, valid snapshots are rebuilt or loaded from the authoritative policy data through the shared runtime cache.

**AC-10 — Redis Failure With Valid Snapshot**

Given Redis is unavailable while a valid snapshot is already active, ordinary snapshot-based checks may continue using that snapshot.

**AC-11 — Redis Failure During Flood/Limit**

Given Redis is unavailable during a required Flood or Message Limit counter operation, the checker returns an explicit dependency failure and does not fabricate a successful counter result.

**AC-12 — Missing Snapshot**

Given no valid snapshot exists for a group, the engine MUST NOT silently allow unrestricted processing or invent permissions.

**AC-13 — Multiple Violations**

Given a message violates multiple active policies, the decision engine produces a deterministic result independent of incidental checker execution order.

**AC-14 — Action Failure**

Given a moderation decision is produced but Telegram rejects or does not confirm the requested operation, the failure or uncertain outcome is not reported as successful enforcement.

**AC-15 — Performance and Concurrency**

Given concurrent message traffic, the engine passes the defined load and concurrency tests without policy corruption, data races, or unbounded counter growth.

# 22. V1 Scope Boundaries

The following are deliberately excluded from the V1 Content Checker Engine:

- Separate checker microservices.
- Separate containers for individual checkers.
- NATS, Kafka, or another message broker for checker execution.
- A separate Snapshot Builder service.
- Multiple competing or independently writable policy caches.
- Redis as the authoritative store for durable business data.
- PostgreSQL or Redis network lookups for ordinary policy evaluation on every message.
- Distributed checker execution.
- Distributed Flood counters outside the shared Redis runtime store.
- External URL reputation services.
- Media downloading in the synchronous checker hot path.
- Arbitrary external network calls from checker functions.
- Premature snapshot eviction/complex cache management before memory measurements justify it.

Redis itself is NOT excluded from V1. It is required for the shared runtime cache and the stateful Flood/Limit counter operations defined by the current V1 architecture.

# 23. Open Checker Decisions

The following are checker-specific decisions. They must be resolved from the current product sources or through a documented conservative implementation choice. They must not be duplicated as deployment or database design questions.

| ID | Decision | Required handling |
|---|---|---|
| CCE-OD-01 | Filter matching semantics | Define case sensitivity, Unicode normalization, word boundaries, punctuation, and substring behavior |
| CCE-OD-02 | Moderator content-lock bypass | No blanket bypass unless the product source explicitly grants it; preserve UPanel-specific permissions |
| CCE-OD-03 | Multiple violation precedence | Define deterministic action precedence; never depend on checker execution order |
| CCE-OD-04 | Flood semantics | Derive the exact thresholds/windows from the product sources; do not invent command behavior |
| CCE-OD-05 | Message Limit semantics | Derive count/window/reset behavior from the product sources |
| CCE-OD-06 | Filter workflow completion | Preserve the documented multiple-word `Filter` workflow and define its termination behavior from the command source |
| CCE-OD-07 | Missing/invalid snapshot | Fail safely; do not invent permissions or silently allow unrestricted processing |
| CCE-OD-08 | Redis counter dependency failure | Propagate an explicit unavailable-check result; do not fabricate a counter outcome |

A feature whose essential behavior is not supported by the product sources MUST remain disabled or use a clearly documented conservative default until the decision is resolved.

# 24. Checker Component Completion Criteria

The Content Checker Engine V1 is complete when:

- All required checker types derived from the documented product command surface are represented in the static registry.
- Message normalization and classification handle the supported Telegram message shapes.
- User permissions are evaluated from one pinned group snapshot.
- Dynamic group policies work without restarting the application.
- Dynamic filters are persisted, published, compiled, and activated correctly.
- Ordinary message evaluation performs no PostgreSQL or Redis policy lookup.
- Flood and Message Limit use atomic Redis counter operations.
- Redis stateful-check failures are propagated explicitly.
- Runtime snapshot replacement is atomic and safe under concurrency.
- Multiple violations produce deterministic decisions.
- Checkers do not execute Telegram API operations.
- Action outcomes are not confused with moderation decisions.
- Error handling, structured logs, and metrics are implemented.
- Unit, integration, concurrency, and performance tests pass.
- The checker engine runs successfully within the approved V1 Go application and Docker Compose deployment.

The task sequence, agent ownership, CI/CD gates, and release handoff are defined only in `production_ready.md`.

---

# 25. Final V1 Checker Decision

The V1 Content Checker Engine is an in-process Go component.

PostgreSQL remains authoritative for durable group policies, roles, permissions, and filter definitions. Redis is the single shared, rebuildable runtime cache and provides atomic ephemeral counter state for Flood and Message Limit. The Go process maintains one immutable, compiled snapshot per active group and uses that snapshot for ordinary permission and policy evaluation.

Static checker definitions determine what the software can inspect. Dynamic group policies determine what must be inspected and how violations must be handled. Flood and Message Limit use Redis only for their required shared atomic counter operations.

The Policy Decision Engine determines the final moderation result. The Action Executor performs the required Telegram operations and reports their actual outcomes.

**The central objective is to implement the simplest correct checker engine that meets the current V1 architecture: PostgreSQL for durable truth, one shared Redis runtime cache, immutable in-process snapshots for the ordinary hot path, and atomic Redis counters only where stateful checks require them.**

---

**End of Document — TGM-CCE-001**
