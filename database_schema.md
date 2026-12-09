# Telegram Group Manager — Database Schema Specification

**File:** `database-schema.md`  
**Document ID:** TGM-DB-001  
**Version:** 1.0  
**Target:** V1 Production  
**Primary Language:** Go  
**Database Engine:** PostgreSQL  
**Runtime Cache:** Redis  
**Deployment:** Docker Compose  
**Status:** Database Design Specification

---

# 1. Purpose and Scope

This document defines the complete logical database structure for Telegram Group Manager V1.

It is the implementation reference for database engineers and backend developers.

It defines:

- PostgreSQL schemas and entity hierarchy.
- Database entities and their responsibilities.
- Primary keys and foreign keys.
- Relationships and cardinalities.
- Multi-tenant isolation requirements.
- Data ownership and lifecycle.
- Indexing and integrity constraints.
- Transaction boundaries.
- Durable event processing and idempotency.
- PostgreSQL, Redis, and in-memory data responsibilities.
- Migration and implementation order.

The database must support the documented DigiAnti product capabilities without introducing unnecessary tables or duplicating authoritative data.

## 1.1 V1 Architecture Constraints

The database design MUST follow these architectural decisions:

1. One PostgreSQL database.
2. Multiple logical PostgreSQL schemas.
3. One modular Go application.
4. One shared Redis deployment.
5. Immutable per-group in-memory runtime policy snapshots.
6. PostgreSQL is the only authoritative source of durable business data.
7. Redis is rebuildable and non-authoritative.
8. No PostgreSQL or Redis network lookup for ordinary checker policy and permission evaluation.
9. No NATS, Kafka, or independently deployed business microservices in V1.
10. All changes requiring runtime policy propagation must use transactional publication intent.

## 1.2 Source Authority

The database implementation must respect the following priority:

1. Latest explicit V1 architectural decisions.
2. `production_ready.md`
3. `architecture.md`
4. `content_checker_engine_srs.md` and approved checker requirements.
5. Simplified main SRS.
6. `command_detail.md`
7. `detail.md`
8. `important_edits.md`
9. `DATA_ACCESS_AND_FLOW_REGISTRY.md`, with applicable security principles adapted to V1.

Legacy microservice ownership and NATS instructions are superseded by the simplified V1 architecture.

Product commands and behaviors must not be silently omitted or merged when their meanings differ.

---

# 2. Database Architecture

## 2.1 Logical Database Topology

```text
telegram_group_manager
│
├── PostgreSQL
│   │
│   ├── platform
│   ├── identity
│   ├── moderation
│   ├── runtime
│   ├── telegram
│   ├── engagement
│   ├── automation
│   ├── analytics
│   ├── profile
│   └── audit
│
├── Redis
│   │
│   ├── runtime_snapshots
│   ├── active_revisions
│   ├── flood_counters
│   ├── message_limit_counters
│   ├── auto_answer_cooldowns
│   ├── interaction_sessions
│   └── temporary_runtime_state
│
└── Go Process Memory
    │
    └── Immutable Runtime Policy Snapshots
```

The PostgreSQL schemas above are logical ownership and organization boundaries, not separate databases.

## 2.2 Data Ownership

| Data | Authoritative location |
|---|---|
| Bot accounts | PostgreSQL / platform |
| Group identity | PostgreSQL / platform |
| Group membership | PostgreSQL / identity |
| Roles and permissions | PostgreSQL / identity |
| Moderation settings | PostgreSQL / moderation |
| Dynamic filters | PostgreSQL / moderation |
| Moderation cases | PostgreSQL / moderation |
| Enforcement records | PostgreSQL / moderation |
| Telegram update inbox | PostgreSQL / telegram |
| Telegram action jobs | PostgreSQL / telegram |
| Policy revision and publication intent | PostgreSQL / runtime |
| Welcome and engagement configuration | PostgreSQL / engagement |
| Scheduled operations | PostgreSQL / automation |
| Statistics | PostgreSQL / analytics |
| Required audit records | PostgreSQL / audit |
| Flood and Limit counters | Redis |
| Interaction sessions | Redis |
| Runtime policy payload | Redis |
| Active checker policy | Go RAM |
| Bot tokens and webhook secrets | External secret storage |

The application MUST NOT store plaintext bot tokens or webhook secrets in PostgreSQL.

---

# 3. Complete PostgreSQL Entity Tree

This is the canonical V1 entity inventory.

```text
telegram_group_manager
│
├── platform
│   │
│   ├── bot_accounts
│   │
│   ├── groups
│   │
│   ├── group_bot_assignments
│   │
│   ├── group_owner_links
│   │
│   ├── group_capabilities
│   │
│   └── group_chat_id_aliases
│
├── identity
│   │
│   ├── users
│   │
│   ├── group_memberships
│   ├── group_membership_events
│   │
│   ├── role_definitions
│   ├── permission_catalog
│   ├── role_permissions
│   │
│   ├── group_role_assignments
│   ├── user_permission_overrides
│   └── user_exemptions
│
├── moderation
│   │
│   ├── group_policies
│   │
│   ├── lock_policies
│   ├── strict_type_policies
│   ├── filter_terms
│   │
│   ├── warning_policies
│   ├── warning_records
│   │
│   ├── moderation_cases
│   ├── case_violations
│   │
│   ├── member_restrictions
│   └── enforcement_actions
│
├── runtime
│   │
│   ├── group_policy_heads
│   ├── policy_revisions
│   └── policy_outbox
│
├── telegram
│   │
│   ├── webhook_states
│   │
│   ├── update_inbox
│   │
│   ├── action_jobs
│   └── action_attempts
│
├── engagement
│   │
│   ├── welcome_configs
│   │
│   ├── force_add_configs
│   ├── force_add_progress
│   │
│   ├── force_join_configs
│   ├── force_join_targets
│   │
│   ├── auto_answer_triggers
│   ├── auto_answer_responses
│   │
│   ├── group_rules
│   ├── group_links
│   ├── group_nicknames
│   │
│   ├── sticker_packs
│   └── sticker_pack_items
│
├── automation
│   │
│   ├── scheduled_jobs
│   └── job_executions
│
├── analytics
│   │
│   ├── group_daily_stats
│   ├── user_daily_stats
│   └── analytics_event_receipts
│
├── profile
│   │
│   ├── bot_user_profile_attributes
│   └── group_user_profile_attributes
│
└── audit
    │
    └── audit_events
```

Every entity in this tree is explained below.

---

# 4. Global Database Modeling Rules

## 4.1 Identifier Strategy

| Identifier | PostgreSQL type | Usage |
|---|---|---|
| Telegram Bot ID | BIGINT | External Telegram bot identifier |
| Telegram Chat ID | BIGINT | External Telegram group/channel identifier |
| Telegram User ID | BIGINT | External Telegram user identifier |
| Telegram Update ID | BIGINT | Telegram update identifier |
| Telegram Message ID | BIGINT | Message identifier |
| Internal entity IDs | UUID | Internal primary keys |
| Revision numbers | BIGINT | Monotonic policy versions |
| Counters | BIGINT or INTEGER | Counts and statistics |
| Timestamps | TIMESTAMPTZ | UTC timestamps |

Telegram identifiers MUST never be converted to floating-point values.

## 4.2 Tenant Isolation

The canonical operational tenant scope is:

```text
(bot_id, chat_id)
```

Every group-owned entity MUST contain both identifiers and MUST have a composite foreign key to the corresponding active or historical group-bot association.

A global Telegram group identity is represented separately from its bot assignment.

```text
GROUP IDENTITY
    │
    └── GROUP BOT ASSIGNMENT
            │
            ├── bot_id
            └── chat_id
                    │
                    └── All group-owned records
```

This permits multiple bot assignments without accidentally sharing group permissions or policies.

## 4.3 Referential Integrity

- Cross-group references MUST be rejected by PostgreSQL constraints.
- Cross-bot references MUST be rejected by PostgreSQL constraints.
- Foreign keys MUST use appropriate deletion behavior.
- Historical records MUST NOT disappear when an active assignment is removed.
- Hard deletion of groups with active dependent records MUST be prohibited.
- Soft deletion or lifecycle transitions SHOULD be used for operational entities.

## 4.4 JSONB Policy

JSONB is permitted for genuinely variable configuration and payload data.

It MUST NOT replace relational modeling for:

- Roles.
- Permissions.
- Group membership.
- Restrictions.
- Filter terms.
- Policy revisions.
- Scheduled job state.

---

# 5. PLATFORM Schema

## 5.1 Entity Tree

```text
platform
│
├── bot_accounts
│   └── bot_id (PK)
│
├── groups
│   └── group_id (PK)
│       └── chat_id (UNIQUE)
│
├── group_bot_assignments
│   ├── bot_id (PK, FK)
│   └── chat_id (PK, FK)
│
├── group_owner_links
│   ├── bot_id (FK)
│   ├── chat_id (FK)
│   └── owner_user_id
│
├── group_capabilities
│   ├── bot_id (FK)
│   ├── chat_id (FK)
│   └── capability_code
│
└── group_chat_id_aliases
    ├── bot_id
    ├── old_chat_id
    └── new_chat_id (FK)
```

## 5.2 Entity Definitions

### 5.2.1 `bot_accounts`

Purpose: Maintain the identity and operational status of registered Telegram bots.

| Field | Type | Constraint |
|---|---|---|
| bot_id | BIGINT | PK |
| username | VARCHAR | Nullable |
| token_secret_ref | TEXT | NOT NULL |
| webhook_secret_ref | TEXT | NOT NULL |
| status | VARCHAR | NOT NULL |
| created_at | TIMESTAMPTZ | NOT NULL |
| updated_at | TIMESTAMPTZ | NOT NULL |

Rules:

- No plaintext bot token.
- No plaintext webhook secret.
- `bot_id` must match the Telegram bot identity.
- Secret retrieval belongs to the Telegram API adapter.

### 5.2.2 `groups`

Purpose: Maintain the canonical identity of Telegram groups independently of bot assignments.

| Field | Type | Constraint |
|---|---|---|
| group_id | UUID | PK |
| chat_id | BIGINT | UNIQUE, NOT NULL |
| chat_type | VARCHAR | NOT NULL |
| title | TEXT | Nullable |
| username | TEXT | Nullable |
| lifecycle_status | VARCHAR | NOT NULL |
| timezone | VARCHAR | NOT NULL |
| created_at | TIMESTAMPTZ | NOT NULL |
| updated_at | TIMESTAMPTZ | NOT NULL |

Group lifecycle values should distinguish at least:

- ACTIVE
- INACTIVE
- MIGRATED
- DISABLED

The exact transition rules belong to the group lifecycle implementation.

### 5.2.3 `group_bot_assignments`

Purpose: Connect a bot to a group.

| Field | Type | Constraint |
|---|---|---|
| bot_id | BIGINT | PK, FK |
| chat_id | BIGINT | PK, FK |
| status | VARCHAR | NOT NULL |
| assigned_at | TIMESTAMPTZ | NOT NULL |
| ended_at | TIMESTAMPTZ | Nullable |

Relationships:

```text
bot_accounts (1)
    │
    └── (N) group_bot_assignments
                    │
                    └── (N:1) groups
```

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id)
```

This composite key is the tenant boundary used by group-owned entities.

### 5.2.4 `group_owner_links`

Purpose: Store the verified original group creator association.

Fields:

- bot_id
- chat_id
- owner_user_id
- verification_status
- verified_at
- created_at
- updated_at

Constraints:

- Composite FK to `group_bot_assignments`.
- FK to `identity.users`.
- One verified original owner per bot/group assignment.

The original Telegram creator must not be confused with an ordinary promoted moderator.

### 5.2.5 `group_capabilities`

Purpose: Store the Telegram administrative capabilities observed for the bot in each group.

Fields:

- bot_id
- chat_id
- capability_code
- enabled
- observed_at

Examples of capabilities:

- DELETE_MESSAGES
- RESTRICT_MEMBERS
- INVITE_USERS
- PIN_MESSAGES
- MANAGE_CHAT

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id, capability_code)
```

### 5.2.6 `group_chat_id_aliases`

Purpose: Resolve old Telegram chat identifiers after group migration.

Fields:

- bot_id
- old_chat_id
- new_chat_id
- migrated_at

Primary key:

```sql
PRIMARY KEY (bot_id, old_chat_id)
```

The new identifier must reference an existing bot/group assignment.

Migration must preserve internal identity and update dependent tenant references transactionally.

---

# 6. IDENTITY Schema

## 6.1 Entity Tree

```text
identity
│
├── users
│   └── user_id (PK)
│
├── group_memberships
│   ├── bot_id
│   ├── chat_id
│   └── user_id
│
├── group_membership_events
│   └── membership_event_id (PK)
│
├── role_definitions
│   └── role_code (PK)
│
├── permission_catalog
│   └── permission_code (PK)
│
├── role_permissions
│   ├── role_code (FK)
│   └── permission_code (FK)
│
├── group_role_assignments
│   └── assignment_id (PK)
│
├── user_permission_overrides
│   └── override_id (PK)
│
└── user_exemptions
    └── exemption_id (PK)
```

## 6.2 Entity Definitions

### 6.2.1 `users`

Purpose: Store minimal global Telegram user identity.

Fields:

- user_id BIGINT PK
- username
- first_name
- last_name
- is_bot
- created_at
- updated_at

Do not store unnecessary user profile information.

### 6.2.2 `group_memberships`

Purpose: Store the current known membership state for a user in a group.

Fields:

- bot_id
- chat_id
- user_id
- membership_status
- telegram_admin_status
- joined_at
- left_at
- last_observed_at
- updated_at

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id, user_id)
```

Membership status must distinguish:

- MEMBER
- ADMINISTRATOR
- CREATOR
- LEFT
- BANNED
- RESTRICTED

Telegram administrative status and internal application roles MUST remain separate.

### 6.2.3 `group_membership_events`

Purpose: Preserve membership lifecycle history.

Fields:

- membership_event_id UUID PK
- bot_id
- chat_id
- user_id
- event_type
- observed_at
- source_update_id
- metadata JSONB

Event types include:

- JOINED
- LEFT
- PROMOTED
- DEMOTED
- RESTRICTED
- UNRESTRICTED

Use this table for historical join-date and membership analysis.

### 6.2.4 `role_definitions`

Purpose: Define system roles.

Initial roles:

| Role | Meaning |
|---|---|
| OWNER | Verified group creator |
| MODERATOR | Promoted group administrator |
| VIP | Entertainment privileges |
| REGULAR | Implicit default role |

`REGULAR` does not need an assignment row.

The Owner role is derived from the verified owner association. It must not be assignable through an ordinary moderator promotion operation.

### 6.2.5 `permission_catalog`

Purpose: Maintain the canonical permission vocabulary.

Fields:

- permission_code PK
- description
- category
- is_active
- created_at

Permission codes should be stable identifiers.

Examples:

- MANAGE_GROUP
- MANAGE_LOCKS
- MANAGE_FILTERS
- MANAGE_WARNINGS
- MANAGE_BANS
- MANAGE_ROLES
- MANAGE_ENGAGEMENT
- EXECUTE_ADMIN_COMMANDS

The catalog must correspond to actual command authorization requirements.

### 6.2.6 `role_permissions`

Purpose: Define the default permissions granted by each role.

Fields:

- role_code FK
- permission_code FK
- created_at

Primary key:

```sql
PRIMARY KEY (role_code, permission_code)
```

This is a many-to-many relationship.

```text
role_definitions
       │
       ├── role_permissions
       │          │
       │          └── permission_catalog
       │
       └── group_role_assignments
```

### 6.2.7 `group_role_assignments`

Purpose: Assign temporary or permanent Moderator/VIP roles.

Fields:

- assignment_id UUID PK
- bot_id
- chat_id
- user_id
- role_code
- granted_by
- granted_at
- expires_at
- revoked_at

Rules:

- Roles are group-scoped.
- Temporary Moderator and VIP assignments must have durable expiration timestamps.
- One active promoted role per user/group is the recommended V1 model, reflecting the documented hierarchy.
- Owner verification is handled separately.
- Exempt status is not a substitute for VIP or Moderator.

### 6.2.8 `user_permission_overrides`

Purpose: Implement UPanel's user-specific permission configuration.

Fields:

- override_id UUID PK
- bot_id
- chat_id
- user_id
- permission_code
- effect
- changed_by
- created_at
- expires_at

`effect`:

- ALLOW
- DENY

The application must implement and test a deterministic permission precedence order.

### 6.2.9 `user_exemptions`

Purpose: Store feature-specific exemptions.

Fields:

- exemption_id UUID PK
- bot_id
- chat_id
- user_id
- feature_code
- granted_by
- created_at
- expires_at
- revoked_at

Documented exemptions include:

- FORCE_ADD
- FORCE_JOIN
- MESSAGE_LIMIT

Exemptions must not automatically disable unrelated moderation locks.

---

# 7. MODERATION Schema

This is the primary domain for the Content Checker Engine.

## 7.1 Entity Tree

```text
moderation
│
├── group_policies
│   └── (bot_id, chat_id) PK
│
├── lock_policies
│   └── lock_code
│
├── strict_type_policies
│   └── violation_type
│
├── filter_terms
│   └── filter_id
│
├── warning_policies
│   └── (bot_id, chat_id) PK
│
├── warning_records
│   └── warning_id
│
├── moderation_cases
│   └── case_id
│       │
│       └── case_violations
│           └── violation_id
│
├── member_restrictions
│   └── restriction_id
│
└── enforcement_actions
    └── action_id
```

## 7.2 `group_policies`

Purpose: Store the main group moderation configuration.

Fields:

| Field | Type |
|---|---|
| bot_id | BIGINT |
| chat_id | BIGINT |
| strict_enabled | BOOLEAN |
| strict_mode | VARCHAR |
| strict_duration_seconds | INTEGER |
| flood_enabled | BOOLEAN |
| flood_count | INTEGER |
| flood_window_ms | INTEGER |
| flood_action | VARCHAR |
| message_limit_enabled | BOOLEAN |
| message_limit_count | INTEGER |
| message_limit_window_seconds | INTEGER |
| min_chars | INTEGER |
| max_chars | INTEGER |
| updated_by | BIGINT |
| updated_at | TIMESTAMPTZ |

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id)
```

The table represents group-level policy configuration.

It must not contain every individual lock or every dynamic filter as a JSON array.

Those entities have dedicated relational tables.

## 7.3 `lock_policies`

Purpose: Store independently configurable lock rules.

Fields:

- bot_id
- chat_id
- lock_code
- enabled
- mode
- action
- parameters JSONB
- expires_at
- changed_by
- updated_at

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id, lock_code)
```

### Checker/Lock registry coverage

The database must support the distinct lock codes documented by the product:

```text
LOCK_POLICIES
│
├── LINK
├── HYPERLINK
├── USERNAME
├── HASHTAG
├── ENGLISH
├── PERSIAN
├── TEXT
├── BAD_WORD
├── GAME
├── TELEGRAM_SERVICE
├── INLINE_BUTTON
├── BOT
├── BOT_ADDER
├── FORWARD
├── EMOJI_ONLY
├── ONE_EMOJI
├── JUST_EMOJI
├── EDIT
├── EDIT_MEDIA
├── PHOTO
├── STICKER
├── ANIMATED_STICKER
├── GIF
├── LOCATION
├── CONTACT
├── DOCUMENT
├── PIN
├── COMMAND_MESSAGE
├── SPOILER
├── VIDEO
├── VIDEO_NOTE
├── AUDIO
├── VOICE
├── ENTERTAINMENT_CMD
├── TABCHI
├── ADVERTISER
└── BIO
```

Important distinctions:

- `COMMAND_MESSAGE` and `ENTERTAINMENT_CMD` are different.
- `EDIT` and `EDIT_MEDIA` are different.
- `STICKER` and `ANIMATED_STICKER` are different.
- `VIDEO` and `VIDEO_NOTE` are different.
- `AUDIO` and `VOICE` are different.
- Emoji modes must not be merged into one undocumented behavior.

The canonical registry itself belongs in Go code. This table stores only group-specific configuration.

## 7.4 `strict_type_policies`

Purpose: Store the message types affected by Strict mode.

Fields:

- bot_id
- chat_id
- violation_type
- enabled
- updated_at

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id, violation_type)
```

Strict mode is distinct from ordinary Lock mode.

A normal Lock may delete a message, while Strict mode can apply the configured punishment.

Do not combine these two behaviors into one ambiguous record.

## 7.5 `filter_terms`

Purpose: Store dynamic group-specific word filters.

Fields:

- filter_id UUID PK
- bot_id
- chat_id
- normalized_term
- original_term
- match_mode
- action
- enabled
- created_by
- created_at
- updated_at

Supported documented actions:

- DELETE
- WARN
- BAN
- MUTE

Required uniqueness:

```sql
UNIQUE (
    bot_id,
    chat_id,
    normalized_term,
    match_mode
)
```

Requirements:

- Unicode normalization must be deterministic.
- Normalization must occur before persistence.
- Duplicate filters must be rejected.
- Filter changes must create a new runtime policy revision.
- Compiled matchers must be generated during policy compilation, not for every message.

The exact matching semantics must follow the approved checker contract.

## 7.6 `warning_policies`

Purpose: Define the warning threshold and punishment behavior.

Fields:

- bot_id
- chat_id
- warning_threshold
- punishment_action
- punishment_duration_seconds
- enabled
- updated_by
- updated_at

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id)
```

This supports:

- SetWarn
- SetWarnBan
- SetWarnMute

The actual supported punishment options must be validated against the command contract.

## 7.7 `warning_records`

Purpose: Store individual warning events.

Fields:

- warning_id UUID PK
- bot_id
- chat_id
- user_id
- case_id nullable
- issued_by
- reason
- source
- status
- issued_at
- revoked_at
- cleared_at

Possible status values:

- ACTIVE
- REVOKED
- CLEARED

Warning history should not be silently destroyed by a Clean WarnList operation.

The current active warning count can be derived from active records. If a materialized counter is later needed, it must be maintained transactionally and remain rebuildable.

## 7.8 `moderation_cases`

Purpose: Represent one logical moderation evaluation.

Fields:

- case_id UUID PK
- bot_id
- chat_id
- user_id
- message_id
- update_id
- policy_revision
- decision_code
- status
- created_at
- completed_at

Required idempotency constraint:

```sql
UNIQUE (bot_id, update_id, policy_revision)
```

One Telegram update evaluated under one policy revision must produce one logical moderation case.

## 7.9 `case_violations`

Purpose: Store individual violations identified by the Checker Engine.

Fields:

- violation_id UUID PK
- case_id FK
- bot_id
- chat_id
- checker_code
- violation_type
- violation_key
- sanitized_metadata JSONB
- created_at

A single moderation case can contain multiple violations.

Do not store complete message bodies by default.

Use sanitized evidence metadata only when required for the documented moderation workflow.

## 7.10 `member_restrictions`

Purpose: Maintain the authoritative restriction state of a user in a group.

Fields:

- restriction_id UUID PK
- bot_id
- chat_id
- user_id
- restriction_type
- status
- reason
- source_case_id
- created_by
- starts_at
- expires_at
- revoked_at
- state_version

Supported restriction concepts:

- BAN
- MUTE
- SILENCE
- RESTRICT

A Kick is an enforcement action, not necessarily a persistent restriction.

A Ban must remain authoritative even if the user leaves the group and later attempts to rejoin.

Recommended constraint:

```text
At most one active restriction of the same type
for a given bot/group/user.
```

Historical restrictions must remain available for auditing.

## 7.11 `enforcement_actions`

Purpose: Store the logical actions derived from moderation decisions.

Fields:

- action_id UUID PK
- case_id nullable
- bot_id
- chat_id
- user_id nullable
- action_type
- idempotency_key
- status
- created_at
- completed_at

Examples:

- DELETE_MESSAGE
- WARN_USER
- BAN_USER
- MUTE_USER
- KICK_USER
- RESTRICT_USER
- UNBAN_USER
- UNMUTE_USER

The logical enforcement decision and the actual Telegram API execution are different stages.

The latter is managed through `telegram.action_jobs`.

---

# 8. RUNTIME Schema

## 8.1 Entity Tree

```text
runtime
│
├── group_policy_heads
│
├── policy_revisions
│
└── policy_outbox
```

This schema coordinates authoritative policy revisions and their publication.

It does not store a second authoritative policy database.

## 8.2 `group_policy_heads`

Purpose: Maintain the current durable runtime revision for each bot/group.

Fields:

- bot_id
- chat_id
- current_revision BIGINT
- schema_version INTEGER
- content_hash
- updated_at

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id)
```

The revision is monotonically increasing.

A change to any group configuration that affects the runtime snapshot must advance this revision.

This includes relevant changes to:

- Group lifecycle and capabilities.
- Roles and permissions.
- Moderation policies.
- Dynamic filters.
- Engagement policies that affect message evaluation.

## 8.3 `policy_revisions`

Purpose: Preserve revision metadata.

Fields:

- revision_id UUID PK
- bot_id
- chat_id
- revision
- schema_version
- content_hash
- changed_by
- change_summary JSONB
- created_at

Unique constraint:

```sql
UNIQUE (bot_id, chat_id, revision)
```

Do not store a second full authoritative copy of all group configuration in this table.

## 8.4 `policy_outbox`

Purpose: Guarantee that committed policy changes are eventually published.

Fields:

- event_id UUID PK
- bot_id
- chat_id
- revision
- status
- attempt_count
- next_attempt_at
- created_at
- published_at
- last_error_code

Required relationship:

```text
group_policy_heads
        │
        └── policy_revisions
                    │
                    └── policy_outbox
```

A policy change and its outbox record MUST be committed in the same PostgreSQL transaction.

The publisher may coalesce outdated pending notifications and build the latest committed complete snapshot.

The Redis active pointer must never refer to an incomplete payload.

No separate Snapshot Builder service or per-shard snapshot coordination tables are required in V1.

---

# 9. TELEGRAM Schema

## 9.1 Entity Tree

```text
telegram
│
├── webhook_states
│
├── update_inbox
│
├── action_jobs
│
└── action_attempts
```

## 9.2 `webhook_states`

Purpose: Maintain the current Telegram webhook configuration and health information.

Fields:

- bot_id PK, FK
- configured_url
- allowed_updates JSONB
- pending_update_count
- last_error_at
- last_error_code
- updated_at

Never store the webhook secret itself.

## 9.3 `update_inbox`

Purpose: Provide durable Telegram update acceptance and processing.

Fields:

- bot_id
- update_id
- tenant_chat_id nullable
- update_type
- payload JSONB
- processing_status
- attempt_count
- next_attempt_at
- lease_owner
- lease_until
- received_at
- processed_at
- payload_purged_at
- last_error_code

Primary key:

```sql
PRIMARY KEY (bot_id, update_id)
```

Required behavior:

1. Validate the webhook.
2. Insert the update into PostgreSQL.
3. Commit the transaction.
4. Return HTTP success only after durable acceptance.
5. Acknowledge duplicate deliveries without creating duplicate work.
6. Claim pending work safely.
7. Retry failed work according to the processing policy.
8. Purge or minimize message payload after processing and retention requirements are satisfied.

The stored payload must contain only the fields required to recover and process the update.

## 9.4 `action_jobs`

Purpose: Provide durable outbound Telegram operations.

Fields:

- action_id UUID PK
- bot_id
- chat_id nullable
- user_id nullable
- enforcement_action_id nullable
- action_type
- payload JSONB
- idempotency_key
- status
- attempts
- next_attempt_at
- lease_owner
- lease_until
- requested_at
- completed_at
- last_error_code

Unique constraint:

```sql
UNIQUE (idempotency_key)
```

Possible statuses:

- PENDING
- PROCESSING
- RETRYABLE_FAILURE
- SUCCEEDED
- PERMANENT_FAILURE
- CANCELLED

The payload must never contain a bot token.

## 9.5 `action_attempts`

Purpose: Preserve the execution history of Telegram API actions.

Fields:

- action_id FK
- attempt_no
- started_at
- completed_at
- outcome
- telegram_error_code
- error_code

Primary key:

```sql
PRIMARY KEY (action_id, attempt_no)
```

This table supports failure diagnosis, retries and reliable action execution.

---

# 10. ENGAGEMENT Schema

## 10.1 Entity Tree

```text
engagement
│
├── welcome_configs
│
├── force_add_configs
├── force_add_progress
│
├── force_join_configs
├── force_join_targets
│
├── auto_answer_triggers
│   └── auto_answer_responses
│
├── group_rules
├── group_links
├── group_nicknames
│
├── sticker_packs
│   └── sticker_pack_items
│
```

## 10.2 `welcome_configs`

Purpose: Configure welcome messages.

Fields:

- bot_id
- chat_id
- enabled
- template
- telegram_file_id nullable
- media_type nullable
- delete_after_seconds nullable
- updated_by
- updated_at

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id)
```

The template must support the documented variables:

- `!mention`
- `!firstname`
- `!lastname`
- `!username`
- `!userid`
- `!grouplink`
- `!grouprules`
- `!groupname`
- `!date`
- `!time`
- `!emoji`

## 10.3 `force_add_configs`

Purpose: Configure mandatory member invitation behavior.

Fields:

- bot_id
- chat_id
- enabled
- required_count
- audience_mode
- custom_text
- delete_after_seconds
- updated_at

Audience modes:

- ALL
- NEW

## 10.4 `force_add_progress`

Purpose: Track the number of users added by each member.

Fields:

- bot_id
- chat_id
- user_id
- added_count
- progress_started_at
- updated_at

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id, user_id)
```

The remaining count is derived:

```text
remaining = max(required_count - added_count, 0)
```

Progress must be updated idempotently from Telegram membership events.

## 10.5 `force_join_configs`

Purpose: Configure the ForceJoin feature.

Fields:

- bot_id
- chat_id
- enabled
- custom_text
- updated_at

## 10.6 `force_join_targets`

Purpose: Store the groups/channels users must join.

Fields:

- bot_id
- chat_id
- target_chat_id
- target_type
- enabled
- created_at

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id, target_chat_id)
```

Target types must distinguish the supported group and channel types.

The membership verification result is runtime state, not a permanent authoritative membership record. It must be bounded and refreshed according to the approved verification strategy.

## 10.7 `auto_answer_triggers`

Purpose: Store trigger phrases and their execution configuration.

Fields:

- trigger_id UUID PK
- bot_id
- chat_id
- normalized_trigger
- audience
- match_mode
- cooldown_seconds
- enabled
- created_at
- updated_at

The audience values documented by the product are:

- ALL_USERS
- PROMOTED_ONLY
- OWNERS_ONLY

## 10.8 `auto_answer_responses`

Purpose: Store multiple responses associated with one trigger.

Fields:

- response_id UUID PK
- trigger_id FK
- response_type
- text_content nullable
- telegram_file_id nullable
- file_unique_id nullable
- weight
- enabled
- created_at

Supported response types must cover the documented text and media capabilities:

- TEXT
- PHOTO
- VIDEO
- AUDIO
- VOICE
- GIF
- STICKER
- FILE
- VIDEO_NOTE

Relationship:

```text
auto_answer_triggers (1)
           │
           └── auto_answer_responses (N)
```

Maximum response count:

```text
20 responses per trigger
```

Enforce this limit transactionally, using a lock on the trigger record.

Anti-spam cooldown counters belong in Redis.

## 10.9 `group_rules`

Purpose: Store the group's custom rules text.

Fields:

- bot_id
- chat_id
- rules_text
- version
- updated_by
- updated_at

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id)
```

## 10.10 `group_links`

Purpose: Store the group link configured or created through the bot.

Fields:

- link_id UUID PK
- bot_id
- chat_id
- link_type
- encrypted_invite_link
- is_primary
- created_by
- created_at
- expires_at
- revoked_at

Invite links must be protected as sensitive values.

Do not expose stored links through ordinary audit metadata or logs.

## 10.11 `group_nicknames`

Purpose: Store custom user nicknames.

Fields:

- bot_id
- chat_id
- user_id
- nickname
- created_by
- created_at
- updated_at

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id, user_id)
```

The original product description is not fully consistent about whether nickname scope is global to a bot or specific to a group. The current model follows the existing group-scoped SRS entity; global nickname behavior remains an explicit review item.

## 10.12 `sticker_packs`

Purpose: Track sticker packs created and managed through the bot.

Fields:

- pack_id UUID PK
- bot_id
- owner_user_id
- telegram_set_name
- title
- status
- created_at
- updated_at

## 10.13 `sticker_pack_items`

Purpose: Track the stickers belonging to a managed pack.

Fields:

- pack_id FK
- telegram_file_id
- file_unique_id
- emoji
- position
- created_at

Primary key:

```sql
PRIMARY KEY (pack_id, file_unique_id)
```

The actual sticker files remain Telegram-managed. PostgreSQL stores references and metadata.

---

# 11. AUTOMATION Schema

## 11.1 Entity Tree

```text
automation
│
├── scheduled_jobs
│   │
│   ├── AUTO_LOCK
│   ├── AUTO_CLEAN
│   ├── AUTO_STATS
│   ├── EXPIRE_ROLE
│   ├── EXPIRE_RESTRICTION
│   ├── UNLOCK_GROUP
│   ├── UNLOCK_MEDIA
│   ├── DELETE_TEMP_MEDIA
│   ├── DELETE_WELCOME_MESSAGE
│   ├── DELETE_FORCE_ADD_MESSAGE
│   ├── AUTO_UNPIN
│   └── OTHER_DOCUMENTED_TEMPORARY_OPERATIONS
│
└── job_executions
```

## 11.2 `scheduled_jobs`

Purpose: Store durable scheduled and temporary operations.

Fields:

- job_id UUID PK
- bot_id
- chat_id nullable
- job_type
- payload JSONB
- run_at
- timezone
- recurrence_spec JSONB nullable
- schedule_slot nullable
- status
- attempts
- lease_owner
- lease_until
- idempotency_key
- created_at
- updated_at

Examples:

- Automatic group locking.
- Automatic message cleanup.
- Automatic statistics publication.
- Temporary role expiration.
- Temporary Ban/Mute expiration.
- Temporary media deletion.
- Automatic message deletion.
- Automatic unpinning.

Important constraints:

- Scheduled operations must survive application restarts.
- Every execution must have an idempotency key.
- Repeated scheduler delivery must not repeat completed operations.
- AutoClean supports the documented maximum of five schedules per group.
- AutoLock's documented schedule modes must be preserved.
- A schedule slot from 1 to 5 can be used for these bounded schedule configurations.

The exact AutoLock schedule modes and recurrence syntax must be derived from the approved command behavior; do not invent them.

## 11.3 `job_executions`

Purpose: Store the execution history of scheduled jobs.

Fields:

- execution_id UUID PK
- job_id FK
- execution_window
- started_at
- finished_at
- outcome
- error_code

Required uniqueness:

```sql
UNIQUE (job_id, execution_window)
```

This prevents duplicate execution within the same logical scheduling window.

---

# 12. ANALYTICS Schema

## 12.1 Entity Tree

```text
analytics
│
├── group_daily_stats
│
├── user_daily_stats
│
└── analytics_event_receipts
```

## 12.2 `group_daily_stats`

Purpose: Store daily group-level aggregates.

Fields:

- bot_id
- chat_id
- stat_date
- messages
- active_users
- deleted_messages
- joins
- leaves
- members_added
- violations
- warnings

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id, stat_date)
```

## 12.3 `user_daily_stats`

Purpose: Store daily statistics per user and group.

Fields:

- bot_id
- chat_id
- user_id
- stat_date
- messages
- violations
- warnings
- members_added

Primary key:

```sql
PRIMARY KEY (bot_id, chat_id, user_id, stat_date)
```

## 12.4 `analytics_event_receipts`

Purpose: Guarantee idempotent aggregation of source events.

Fields:

- consumer_name
- bot_id
- update_id
- processed_at

Primary key:

```sql
PRIMARY KEY (consumer_name, bot_id, update_id)
```

The aggregation update and event receipt must be committed in one transaction.

Statistics commands such as:

- Stats
- AddStats
- RankStats
- TotalStats
- WeeklyStats
- UserStats

must read the corresponding aggregates.

Automatic statistics publication uses `automation.scheduled_jobs`.

Do not store complete message bodies to calculate these statistics.

---

# 13. PROFILE Schema

## 13.1 Entity Tree

```text
profile
│
├── bot_user_profile_attributes
│
└── group_user_profile_attributes
```

This schema is reserved for the documented ASL profile functionality.

The original command documentation includes personal ASL information. This data requires stronger privacy controls than ordinary group configuration.

## 13.2 `bot_user_profile_attributes`

Purpose: Store explicitly consented bot-wide user attributes.

Fields:

- bot_id
- user_id
- attribute_code
- encrypted_value
- encryption_key_version
- consented_at
- created_by
- updated_at
- deleted_at

## 13.3 `group_user_profile_attributes`

Purpose: Store explicitly consented group-scoped user attributes.

Fields:

- bot_id
- chat_id
- user_id
- attribute_code
- encrypted_value
- encryption_key_version
- consented_at
- created_by
- updated_at
- deleted_at

Requirements:

- Sensitive values must be encrypted.
- Subject-user consent must be verified.
- Access must be permission-controlled.
- Values must not appear in logs, traces, or ordinary audit metadata.
- Deletion and retention behavior must be explicitly defined.
- The feature must remain disabled until the consent and privacy contracts are approved.

Do not treat the ability to issue `SetAsl` against another user as permission to store sensitive information without that user's consent.

---

# 14. AUDIT Schema

## 14.1 Entity Tree

```text
audit
│
└── audit_events
```

## 14.2 `audit_events`

Purpose: Preserve attributable records of sensitive and administrative operations.

Fields:

- event_id UUID PK
- bot_id nullable
- chat_id nullable
- actor_user_id nullable
- actor_type
- action_code
- target_type
- target_id
- outcome
- reason_code
- metadata JSONB
- occurred_at

Examples:

- GROUP_REGISTERED
- OWNER_VERIFIED
- ROLE_ASSIGNED
- ROLE_REMOVED
- PERMISSION_CHANGED
- POLICY_CHANGED
- FILTER_ADDED
- FILTER_REMOVED
- WARNING_ISSUED
- BAN_CREATED
- BAN_REMOVED
- MUTE_CREATED
- MUTE_REMOVED
- GROUP_LOCKED
- GROUP_UNLOCKED
- ACTION_FAILED
- SECRET_ACCESS_DENIED

Security requirements:

1. Audit records must be append-only.
2. Ordinary application operations must not update or delete audit records.
3. Sensitive values must not be stored in metadata.
4. Every administrative change must identify the actor where available.
5. Audit retention must be configurable and documented.

Audit records and ordinary diagnostic logs are different data classes.

---

# 15. Complete Entity Relationship Trees

The following trees describe the important foreign-key relationships across the database.

## 15.1 Platform and Identity Relationships

```text
bot_accounts
│
└── group_bot_assignments
    │
    ├── groups
    │
    ├── group_owner_links
    │       └── users
    │
    ├── group_capabilities
    │
    ├── group_chat_id_aliases
    │
    └── group_memberships
            │
            ├── users
            │
            └── group_membership_events
                    └── users
```

## 15.2 Role and Permission Relationships

```text
role_definitions
│
├── role_permissions
│       │
│       └── permission_catalog
│
└── group_role_assignments
        │
        ├── users
        ├── group_bot_assignments
        └── user_permission_overrides
                │
                └── permission_catalog

group_bot_assignments
    │
    └── user_exemptions
            ├── users
            └── feature_code
```

`user_exemptions` are independent feature-specific permissions and must not be modeled as ordinary VIP role assignments.

## 15.3 Moderation Relationships

```text
group_bot_assignments
│
└── group_policies
    │
    ├── lock_policies
    │
    ├── strict_type_policies
    │
    ├── filter_terms
    │
    └── warning_policies

moderation_cases
│
├── case_violations
│
├── warning_records
│
└── enforcement_actions
        │
        └── telegram.action_jobs
                │
                └── telegram.action_attempts

users
│
├── warning_records
│
└── member_restrictions
```

## 15.4 Runtime Policy Relationships

```text
Group / Access / Moderation / Engagement Changes
                    │
                    ▼
             PostgreSQL Transaction
                    │
                    ├── Domain Table Updates
                    │
                    ├── group_policy_heads
                    │
                    ├── policy_revisions
                    │
                    └── policy_outbox
                            │
                            ▼
                     Outbox Publisher
                            │
                            ▼
                          Redis
                            │
                            ├── Versioned Snapshot Payload
                            │
                            ├── Active Revision Pointer
                            │
                            └── Pub/Sub Notification
                                    │
                                    ▼
                              Go RAM Snapshot
                                    │
                                    ▼
                              Content Checker
```

## 15.5 Engagement and Automation Relationships

```text
group_bot_assignments
│
├── welcome_configs
│
├── force_add_configs
│   └── force_add_progress
│
├── force_join_configs
│   └── force_join_targets
│
├── auto_answer_triggers
│   └── auto_answer_responses
│
├── group_rules
│
├── group_links
│
├── group_nicknames
│
└── scheduled_jobs
    └── job_executions

sticker_packs
│
└── sticker_pack_items
```

## 15.6 Analytics Relationships

```text
Telegram Update Inbox
        │
        ▼
Processed Update
        │
        ├── analytics_event_receipts
        │
        ├── group_daily_stats
        │
        └── user_daily_stats
```

The update identity must be preserved during aggregation so that duplicate update delivery cannot increment statistics twice.

---

# 16. Critical Foreign Key and Constraint Requirements

The following constraints are mandatory implementation requirements.

## 16.1 Group Tenant Constraints

Every operational group-owned table must include:

```sql
bot_id BIGINT NOT NULL,
chat_id BIGINT NOT NULL
```

And:

```sql
FOREIGN KEY (bot_id, chat_id)
REFERENCES platform.group_bot_assignments (bot_id, chat_id)
```

This rule applies to:

- Memberships.
- Role assignments.
- Permission overrides.
- Exemptions.
- Group policies.
- Lock policies.
- Strict policies.
- Filters.
- Warnings.
- Restrictions.
- Moderation cases.
- Runtime revisions.
- Engagement configuration.
- Scheduled group operations.
- Group analytics.

For nullable group context, such as a private Telegram update, the relationship must be handled explicitly rather than inventing a group assignment.

## 16.2 Uniqueness Constraints

At minimum:

| Entity | Required uniqueness |
|---|---|
| Bot | bot_id |
| Group | chat_id |
| Bot/group assignment | bot_id + chat_id |
| Membership | bot_id + chat_id + user_id |
| Role assignment | Active role per user/group |
| Permission override | bot + group + user + permission |
| Exemption | bot + group + user + feature |
| Group policy | bot + group |
| Lock policy | bot + group + lock code |
| Filter | bot + group + normalized term + match mode |
| Warning policy | bot + group |
| Moderation case | bot + update + policy revision |
| Policy revision | bot + group + revision |
| Auto-Answer response | response ID |
| Analytics group aggregate | bot + group + date |
| Analytics user aggregate | bot + group + user + date |
| Telegram update | bot + update ID |
| Telegram action | idempotency key |
| Scheduled execution | job + execution window |

Partial unique indexes must be used for active assignments and active restrictions where historical rows are retained.

## 16.3 Check Constraints

Use database-level checks for:

- Non-negative counters.
- Positive warning thresholds.
- Positive flood windows.
- Valid message limits.
- Valid character-length ranges.
- Non-negative deletion intervals.
- Valid job attempts.
- Valid expiration intervals.
- Valid status values.
- Valid role and permission effects.

Do not rely exclusively on Go validation for data integrity.

---

# 17. Indexing Strategy

Initial index requirements:

| Table | Index |
|---|---|
| groups | UNIQUE(chat_id) |
| group_bot_assignments | PK(bot_id, chat_id) |
| group_memberships | PK(bot_id, chat_id, user_id) |
| group_role_assignments | Active user/group lookup |
| user_permission_overrides | bot_id, chat_id, user_id |
| user_exemptions | bot_id, chat_id, user_id, feature_code |
| lock_policies | bot_id, chat_id, enabled |
| filter_terms | bot_id, chat_id, enabled, normalized_term |
| moderation_cases | bot_id, chat_id, created_at DESC |
| case_violations | case_id |
| warning_records | bot_id, chat_id, user_id, issued_at DESC |
| member_restrictions | Active user/group restriction lookup |
| enforcement_actions | status, created_at |
| policy_outbox | status, next_attempt_at |
| update_inbox | bot_id, update_id UNIQUE |
| update_inbox | Pending status, next_attempt_at |
| action_jobs | Pending status, next_attempt_at |
| action_attempts | action_id, attempt_no |
| scheduled_jobs | status, run_at |
| job_executions | job_id, execution_window |
| group_daily_stats | bot_id, chat_id, stat_date |
| user_daily_stats | bot_id, chat_id, user_id, stat_date |
| audit_events | bot_id, chat_id, occurred_at DESC |

Use partial indexes for frequently queried active or pending records.

Do not partition every table in advance.

Partition only high-volume tables after measuring actual growth, query patterns and retention requirements.

---

# 18. Transaction Boundaries

## 18.1 Webhook Acceptance

```text
BEGIN
  |
  ├── Validate bot identity
  │
  ├── INSERT update_inbox
  │
  ├── Enforce UNIQUE(bot_id, update_id)
  │
  └── COMMIT
        |
        ▼
   HTTP 2xx Response
```

The application must not acknowledge an update successfully before durable acceptance.

## 18.2 Policy Mutation

```text
BEGIN
  |
  ├── Validate authorization
  │
  ├── UPDATE domain configuration
  │
  ├── Increment group runtime revision
  │
  ├── INSERT policy_revisions
  │
  ├── INSERT policy_outbox
  │
  └── COMMIT
        |
        ▼
   Redis Publication
        |
        ▼
   Snapshot Activation
```

No Redis publication may precede the PostgreSQL commit.

## 18.3 Warning and Punishment

```text
BEGIN
  |
  ├── INSERT warning_records
  │
  ├── Calculate active warning count
  │
  ├── Evaluate warning threshold
  │
  ├── INSERT member_restrictions if required
  │
  ├── INSERT enforcement_actions
  │
  ├── INSERT corresponding action_jobs
  │
  └── INSERT audit_events
        |
        ▼
      COMMIT
```

The actual Telegram API request occurs after commit.

## 18.4 Temporary Restriction

```text
BEGIN
  |
  ├── INSERT / UPDATE member_restrictions
  │
  ├── INSERT scheduled_jobs
  │
  ├── INSERT audit_events
  │
  └── COMMIT
```

The restriction and its expiration operation must never become partially committed.

## 18.5 Analytics Aggregation

```text
BEGIN
  |
  ├── INSERT analytics_event_receipts
  │
  ├── Reject duplicate receipt
  │
  ├── UPDATE group_daily_stats
  │
  ├── UPDATE user_daily_stats
  │
  └── COMMIT
```

---

# 19. Redis and Runtime Data Requirements

Redis must not contain the only authoritative copy of durable business data.

## 19.1 Redis Tree

```text
redis
│
├── policy
│   │
│   ├── snapshots
│   │   └── bot_id:chat_id:revision
│   │
│   ├── active_revision
│   │   └── bot_id:chat_id
│   │
│   └── notifications
│
├── moderation
│   │
│   ├── flood
│   │   └── bot_id:chat_id:user_id
│   │
│   ├── message_limit
│   │   └── bot_id:chat_id:user_id
│   │
│   └── temporary_runtime_state
│
├── engagement
│   │
│   └── auto_answer_cooldowns
│
└── interaction
    │
    └── sessions
```

The key names above describe logical namespaces; final key serialization and TTL values belong to the Redis implementation contract.

## 19.2 Runtime Snapshot Rules

Each snapshot must contain:

- bot_id
- chat_id
- revision
- schema_version
- content_hash
- group lifecycle/capability projection
- role and permission projection
- user-specific authorization overlays where needed
- moderation settings
- lock configuration
- compiled filter data
- engagement settings needed by the checker

Rules:

1. Snapshot objects are immutable after publication.
2. One evaluation pins exactly one revision.
3. Stale notifications must not downgrade the current revision.
4. Redis payloads must be complete before the active pointer changes.
5. A missed Pub/Sub event must be recoverable through reconciliation.
6. Redis failure must not corrupt PostgreSQL.
7. The last valid in-memory snapshot remains available during a temporary Redis outage.
8. A cold application restart must rebuild snapshots from authoritative PostgreSQL data.
9. Normal checker policy evaluation must not perform PostgreSQL or Redis network lookups.

## 19.3 Stateful Counter Rules

Flood and Message Limit require atomic Redis operations.

Counters must be scoped by:

```text
bot_id + chat_id + user_id
```

Use atomic operations with bounded expiration.

A Redis failure must not fabricate a successful counter result.

Auto-Answer cooldowns also belong in Redis rather than permanent PostgreSQL records.

---

# 20. Data Retention and Lifecycle

| Data | Lifecycle |
|---|---|
| Bot accounts | Until decommissioned |
| Groups | Lifecycle-controlled |
| Membership state | Updated from Telegram events |
| Membership events | Retention-controlled history |
| Role assignments | Revoke or expire; retain history |
| Permission overrides | Revoke or expire |
| Filters | Enable, disable or remove with audit |
| Warning records | Active, revoked or cleared |
| Restrictions | Active, expired, revoked |
| Moderation cases | Retention-controlled |
| Action jobs | Retain execution result and required history |
| Update inbox payload | Purge/minimize after processing |
| Policy revisions | Retention-controlled history |
| Policy outbox | Remove/archive after successful delivery according to retention |
| Scheduled jobs | Active until completion/cancellation |
| Job executions | Retention-controlled |
| Analytics aggregates | Long-term aggregate retention |
| Audit events | Append-only, retention-controlled |
| Sensitive profile data | Explicit consent, encryption and deletion policy |

Exact retention periods must be approved before production deployment. They must not be invented from architectural examples.

---

# 21. Entities Intentionally Not Stored in PostgreSQL

The following data must remain outside PostgreSQL in V1.

```text
NOT STORED AS POSTGRESQL BUSINESS TABLES
│
├── Static Command Registry
│   └── Go source/configuration
│
├── Static Checker Registry
│   └── Go source/configuration
│
├── Interaction Sessions
│   └── Redis
│
├── Flood Counters
│   └── Redis
│
├── Message Limit Counters
│   └── Redis
│
├── Auto-Answer Cooldowns
│   └── Redis
│
├── Runtime Policy Snapshot Payload
│   └── Redis
│
├── Active Checker Snapshot
│   └── Go RAM
│
└── Telegram Bot Tokens
    └── External Secret Storage
```

The following documented commands are primarily transient operations and do not require dedicated durable domain tables:

- Font
- News
- Time
- Calendar
- Fortune
- Joke
- Azan
- Currency
- Weather
- Translate
- Meaning
- Echo
- Tag
- Telegram profile lookup
- Profile-picture lookup

Their execution may produce normal audit or action records where appropriate, but should not create unnecessary persistent entities.

---

# 22. Migration Implementation Order

Migrations must be versioned and applied in dependency order.

```text
MIGRATIONS
│
├── 0001_platform
│   ├── bot_accounts
│   ├── groups
│   ├── group_bot_assignments
│   ├── group_owner_links
│   ├── group_capabilities
│   └── group_chat_id_aliases
│
├── 0002_identity
│   ├── users
│   ├── group_memberships
│   ├── group_membership_events
│   ├── role_definitions
│   ├── permission_catalog
│   ├── role_permissions
│   ├── group_role_assignments
│   ├── user_permission_overrides
│   └── user_exemptions
│
├── 0003_moderation
│   ├── group_policies
│   ├── lock_policies
│   ├── strict_type_policies
│   ├── filter_terms
│   ├── warning_policies
│   ├── warning_records
│   ├── moderation_cases
│   ├── case_violations
│   ├── member_restrictions
│   └── enforcement_actions
│
├── 0004_runtime
│   ├── group_policy_heads
│   ├── policy_revisions
│   └── policy_outbox
│
├── 0005_telegram
│   ├── webhook_states
│   ├── update_inbox
│   ├── action_jobs
│   └── action_attempts
│
├── 0006_engagement
│   ├── welcome_configs
│   ├── force_add_configs
│   ├── force_add_progress
│   ├── force_join_configs
│   ├── force_join_targets
│   ├── auto_answer_triggers
│   ├── auto_answer_responses
│   ├── group_rules
│   ├── group_links
│   ├── group_nicknames
│   ├── sticker_packs
│   └── sticker_pack_items
│
├── 0007_automation
│   ├── scheduled_jobs
│   └── job_executions
│
├── 0008_analytics
│   ├── group_daily_stats
│   ├── user_daily_stats
│   └── analytics_event_receipts
│
├── 0009_profile
│   ├── bot_user_profile_attributes
│   └── group_user_profile_attributes
│
└── 0010_audit
    └── audit_events
```

Each migration must:

- Be deterministic.
- Be version controlled.
- Support clean database initialization.
- Include appropriate constraints and indexes.
- Be tested against PostgreSQL.
- Avoid destructive changes without an approved migration strategy.

---

# 23. Required Database Acceptance Tests

The database design is not accepted merely because all tables exist.

The following tests are mandatory.

## 23.1 Referential Integrity

- Invalid bot/group associations are rejected.
- Cross-group foreign keys are rejected.
- Cross-bot foreign keys are rejected.
- Invalid role references are rejected.
- Invalid permission references are rejected.
- Missing referenced moderation cases are rejected.

## 23.2 Tenant Isolation

- A user role in Group A must not grant permission in Group B.
- A filter in Group A must not affect Group B.
- A restriction in Group A must not create a restriction in Group B.
- A bot assignment must not grant another bot access to the same tenant.
- Every repository query must apply the correct bot/group scope.

## 23.3 Idempotency

- Duplicate Telegram updates create one inbox record.
- Duplicate moderation evaluations do not create duplicate logical cases.
- Duplicate enforcement requests do not create duplicate logical actions.
- Duplicate scheduled execution does not repeat the business operation.
- Duplicate analytics ingestion does not increment counters twice.

## 23.4 Transaction Safety

- Policy update failure leaves no outbox record.
- Outbox insertion failure rolls back the policy change.
- Restriction creation and expiry scheduling are atomic.
- Warning and associated punishment state remain consistent.
- Action job creation and logical enforcement intent remain consistent.

## 23.5 Runtime Consistency

- A policy revision cannot decrease.
- A partially constructed Redis snapshot cannot become active.
- Redis failure does not destroy PostgreSQL state.
- Missed Pub/Sub notifications are recovered.
- Concurrent readers never observe a partially replaced RAM snapshot.
- One message evaluation cannot mix policy revisions.

## 23.6 Performance

Benchmark at least:

- Group membership lookup.
- Role projection loading.
- Permission projection loading.
- Policy snapshot construction.
- Filter loading and compilation.
- Pending update claiming.
- Pending action claiming.
- Due scheduled job claiming.
- Analytics aggregation.

The Content Checker hot path must be measured separately from database-backed control-plane operations.

---

# 24. Open Design Decisions Requiring Explicit Closure

These are not reasons to omit the schema. They are decisions that must be resolved before enabling the corresponding behavior in production.

| ID | Topic | Required closure |
|---|---|---|
| DB-OQ-01 | Nickname scope | Confirm bot-global versus group-specific behavior |
| DB-OQ-02 | ASL storage | Approve consent, privacy, access and deletion requirements |
| DB-OQ-03 | UPanel precedence | Freeze ALLOW/DENY precedence and inherited permissions |
| DB-OQ-04 | AutoLock | Freeze the exact five schedule modes and recurrence behavior |
| DB-OQ-05 | AutoClean | Freeze schedule payload and execution semantics |
| DB-OQ-06 | Filter matching | Freeze normalization, matching modes and duplicate semantics |
| DB-OQ-07 | Warning punishment | Confirm exact threshold and punishment semantics |
| DB-OQ-08 | Auto-Answer | Freeze trigger matching and cooldown scope |
| DB-OQ-09 | Statistics | Define exact formulas for active users, additions and rankings |
| DB-OQ-10 | Retention | Approve retention periods for inbox, cases, actions and audit |
| DB-OQ-11 | RLS | Decide whether PostgreSQL Row-Level Security is required as additional defense |
| DB-OQ-12 | Group ownership | Confirm creator verification and reassignment lifecycle |
| DB-OQ-13 | Checker schema | Reconcile all checker-specific configuration fields with the approved Content Checker SRS |
| DB-OQ-14 | Product corrections | Reconcile this specification with all applicable `important_edits.md` decisions |

Where the source material does not establish behavior, the implementation must not invent a product guarantee.

---

# 25. Final Engineering Invariants

The following rules are non-negotiable for the V1 database implementation.

1. PostgreSQL owns every durable business record.
2. Redis never becomes the only source of durable policy or permission data.
3. The in-memory snapshot is immutable and rebuildable.
4. Every operational group record is bot/group scoped.
5. All cross-tenant relationships are validated by database constraints.
6. Every external Telegram update is durably deduplicated.
7. Every logical external action has a stable idempotency key.
8. Policy changes and publication intent are transactionally committed.
9. Temporary restrictions have durable expiry information.
10. Scheduled jobs survive application restarts.
11. Role and permission changes are audited.
12. Full message bodies are not retained by default.
13. Secrets never enter ordinary database fields.
14. Static checker definitions remain in code.
15. No table is created without a documented owner, purpose, relationship and access path.
16. No redundant cache or second authoritative policy store is introduced.
17. Database performance must be measured, not assumed.
18. Schema evolution must use versioned, tested migrations.

---

# 26. Implementation Completion Criteria

The database work is complete only when:

- [ ] All approved schemas exist.
- [ ] All approved entities exist.
- [ ] Primary keys are implemented.
- [ ] Foreign keys are implemented.
- [ ] Composite tenant constraints are implemented.
- [ ] Unique and partial indexes are implemented.
- [ ] Check constraints are implemented.
- [ ] Seed data for roles and permissions is available.
- [ ] Migration ordering is verified.
- [ ] Repository queries respect tenant boundaries.
- [ ] Transaction boundaries are tested.
- [ ] Inbox idempotency is tested.
- [ ] Action idempotency is tested.
- [ ] Policy outbox recovery is tested.
- [ ] Scheduled job recovery is tested.
- [ ] Audit write protection is tested.
- [ ] PostgreSQL restore is tested.
- [ ] Redis rebuild from PostgreSQL is tested.
- [ ] Database query performance is benchmarked.
- [ ] Security review is completed.
- [ ] All blocking open questions are closed.

**Final rule:** No application feature should independently invent its own persistence model. Every Go repository, use case and worker must implement the ownership, relationships and constraints defined by this document.

---

**End of Document — TGM-DB-001**
