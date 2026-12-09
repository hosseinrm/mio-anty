# Telegram Group Manager — Container, Database, Cache, and Runtime Snapshot Architecture

**Document:** `architecture.md`  
**Version:** 1.0  
**Status:** V1 Deployment Architecture  
**Scope:** Container topology, PostgreSQL, Redis, in-memory runtime snapshots, network connectivity, ports, storage, security, startup, recovery, and Docker Compose deployment.

---

## 1. Purpose and Scope

This document defines how the initial Telegram Group Manager deployment is packaged, connected, secured, and operated.

The V1 deployment consists of:

1. **Go Application** — Telegram webhook intake, command handling, message processing, Content Checker Engine, policy management, and action execution.
2. **PostgreSQL** — the authoritative store for durable business data.
3. **Redis** — a shared, rebuildable runtime cache, policy-change notification channel, and store for ephemeral counters/state.

The Go process also maintains one logical **in-memory Runtime Policy Snapshot** per group. This is the read-optimized representation used by the Content Checker Engine's normal hot path.

The deployment uses Docker Compose on one host.

### 1.1 Explicitly Out of Scope for V1

The following are not part of this architecture:

- Microservices.
- NATS, Kafka, or another message broker.
- Kubernetes or Docker Swarm.
- Distributed cache clusters.
- A separate Snapshot Builder service.
- A separate container for each checker.
- Redis as the authoritative store for business data.

The design should preserve clean internal boundaries so that future scaling remains possible, but V1 must remain operationally simple.

---

## 2. Architectural Principles

| ID | Principle |
|---|---|
| ARC-01 | PostgreSQL is the sole authoritative source for durable business data. |
| ARC-02 | Redis is rebuildable and must never become the only copy of durable business data. |
| ARC-03 | The Go process uses an immutable in-memory group policy snapshot for normal checker evaluation. |
| ARC-04 | Normal policy and permission evaluation must not issue a PostgreSQL query per message. |
| ARC-05 | Normal policy and permission evaluation must not issue a Redis network request per message. |
| ARC-06 | Redis may be accessed for stateful operations such as Flood and Limit counters when those policies are enabled. |
| ARC-07 | A message evaluation pins one complete policy revision for its entire evaluation. |
| ARC-08 | Policy updates are persisted before they are published to runtime consumers. |
| ARC-09 | Snapshot publication is atomic; partially built policies must never become visible. |
| ARC-10 | Redis Pub/Sub is a notification mechanism, not a durable event log. Missed notifications must be recoverable through revision reconciliation. |
| ARC-11 | PostgreSQL and Redis must not be exposed directly to the public network. |
| ARC-12 | Application containers communicate through Docker service DNS names, never fixed container IP addresses. |
| ARC-13 | No Docker CPU or memory quota is imposed by the initial Compose deployment. Resource usage is monitored and managed at host level. |
| ARC-14 | Failure of Redis must not corrupt PostgreSQL or invalidate an already loaded immutable in-memory policy. |

---

## 3. Container Topology

### 3.1 Containers

| Container / Compose service | Responsibility | Persistent data |
|---|---|---|
| `app` | Go application, webhook, commands, checker, workers, policy compiler, action executor | No authoritative local business data |
| `postgres` | Durable business data, policies, roles, permissions, outbox, audit records | PostgreSQL named volume |
| `redis` | Shared policy cache, active revisions, Pub/Sub, Flood/Limit counters, temporary state | Redis named volume for AOF and best-effort counter recovery |

A one-shot migration command may use the same Go application image. It is an execution job, not a fourth continuously running service.

### 3.2 Logical Topology

```text
                         Telegram
                            |
                       HTTPS :443
                            |
                  Host Reverse Proxy
                   TLS termination
                            |
                  127.0.0.1:8080
                            |
                 +-------------------+
                 |   Go Application  |
                 |                   |
                 | Webhook / Commands|
                 | Worker Pool       |
                 | Content Checker   |
                 | Policy Manager    |
                 | Action Executor   |
                 |                   |
                 | Runtime Snapshot  |
                 |       (RAM)       |
                 +---------+---------+
                           |
               +-----------+-----------+
               |                       |
          PostgreSQL                 Redis
          :5432                      :6379
          Durable DB                 Cache / Counters
          Outbox                     Pub/Sub
          Audit                      Versioned policies
```

The reverse proxy is an ingress dependency outside the three application containers. It may be an existing host-level proxy. It must not be confused with a new application microservice.

### 3.3 Docker Compose Networks

Use two networks:

- `tgm-backend`: private, internal Docker network shared by `app`, `postgres`, and `redis`.
- `tgm-egress`: outbound-capable network attached only to `app`, allowing calls to the Telegram Bot API and other explicitly approved external endpoints.

`postgres` and `redis` must only join `tgm-backend`.

The application joins both networks because it needs private access to the databases and outbound HTTPS access to Telegram.

The host reverse proxy reaches the application through the loopback-bound host port. If the deployment later uses a containerized reverse proxy, that proxy must be deliberately attached to an ingress network; database services must not be attached to that ingress network.

### 3.4 Service Discovery

Within Compose, use these service DNS names:

| Target | Hostname | Port |
|---|---|---:|
| PostgreSQL | `postgres` | 5432 |
| Redis | `redis` | 6379 |
| Go application | `app` | 8080 |

Do not configure container-to-container connections using static IP addresses.

---

## 4. Port and Exposure Policy

### 4.1 Port Matrix

| Component | Container port | Host published port | Accessible from |
|---|---:|---:|---|
| Go HTTP ingress | TCP 8080 | `127.0.0.1:8080` | Host reverse proxy only |
| Go internal metrics, if separated | TCP 9090 | None | Private monitoring path only |
| PostgreSQL | TCP 5432 | None | `app` on `tgm-backend` |
| Redis | TCP 6379 | None | `app` on `tgm-backend` |
| Host reverse proxy | TCP 443 | Host public 443 | Telegram and approved clients |
| Telegram Bot API | TCP 443 outbound | N/A | `app` outbound |

### 4.2 Mandatory Exposure Rules

1. PostgreSQL must not have a Compose `ports` mapping.
2. Redis must not have a Compose `ports` mapping.
3. Only the Go application ingress may be published to the host, and it must bind to loopback by default.
4. Public HTTPS is terminated by the host reverse proxy on port 443.
5. The reverse proxy forwards only the required webhook and explicitly approved application routes.
6. Health and metrics endpoints must not be publicly routed.
7. The application must validate Telegram's webhook secret token.
8. Host firewall rules must prevent public access to database and cache ports.

If no host reverse proxy exists, TLS termination must be deliberately provided before production deployment. The application must not be exposed as an unauthenticated public HTTP endpoint.

### 4.3 Application HTTP Routes

The application should provide distinct internal routes such as:

- `POST /telegram/webhook` — Telegram update intake.
- `GET /health/live` — process liveness.
- `GET /health/ready` — readiness for safe message intake.
- `GET /health/dependencies` — dependency and degraded-mode details.
- `/metrics` — metrics endpoint, internal only.

Exact route names may follow the existing Go application conventions, but public routing must remain restricted.

---

## 5. PostgreSQL Architecture

### 5.1 Ownership

PostgreSQL is the only authoritative source for durable business information, including:

- Groups and bot-to-group relationships.
- User identities and group membership records.
- Internal roles and permissions.
- Group checker settings and policies.
- Dynamic filter definitions.
- Punishment configuration.
- Durable administrative changes.
- Policy revision numbers.
- Transactional outbox records.
- Required audit and moderation records.
- Durable command or update records where the product requires persistence.

Redis and RAM are derived runtime representations. They must be reconstructible from PostgreSQL wherever the information is durable.

### 5.2 Connection Model

The Go application connects to PostgreSQL over the private Docker network using:

```text
postgres:5432
```

The application must use a long-lived connection pool. It must not create a new TCP connection for every query.

Pool settings must be configurable, measured, and bounded. Initial values are deployment defaults, not permanent performance guarantees:

| Setting | Initial recommendation |
|---|---:|
| Maximum open connections | 20 |
| Minimum / idle connections | 2–5 |
| Connection acquire timeout | 2 seconds |
| Query timeout | Use operation-specific context deadlines |
| Idle connection lifetime | 5 minutes |
| Maximum connection lifetime | 30 minutes |

Tune these values using observed concurrency and PostgreSQL capacity. Do not increase pool size blindly; excessive connections can reduce database performance.

### 5.3 Database Roles

Use separate credentials for schema migration and normal application runtime:

- `tgm_migrator`: schema changes and migrations; used only by the one-shot migration job.
- `tgm_app`: only the runtime permissions required by the application.

The runtime application credential must not be a PostgreSQL superuser and must not own the database schema.

Credentials must be supplied through protected secret files or the deployment secret mechanism. Do not commit credentials to source control or place them in image layers.

### 5.4 Storage

Use a Docker named volume:

```text
pg_data -> /var/lib/postgresql/data
```

Do not store PostgreSQL data in the writable container layer.

The database volume must be backed up independently of the container lifecycle. Removing or recreating the PostgreSQL container must not remove the named data volume.

### 5.5 Migration Strategy

Migrations must be versioned and executed before the application version that depends on them is started.

Recommended deployment sequence:

1. Pull/build the target application image.
2. Start PostgreSQL and wait for its health check.
3. Run a one-shot migration command using the target image and migration credentials.
4. Verify migration success.
5. Start or replace the application container.
6. Verify application readiness.

Do not run concurrent migration processes. Prefer backward-compatible expand-and-contract migrations when a deployment requires schema changes across application versions.

### 5.6 Backup and Restore

PostgreSQL backups are mandatory.

Minimum operational requirements:

- Automated scheduled backups.
- Backup storage outside the PostgreSQL container and preferably outside the deployment host.
- Retention policy defined by the operator.
- Periodic restore tests.
- Backup failure alerts.
- Documented recovery procedure.

Redis backups do not replace PostgreSQL backups.

---

## 6. Redis Architecture

### 6.1 Redis Responsibilities

Redis is a shared runtime component with three primary responsibilities:

1. Store versioned, rebuildable group runtime policy payloads and active revision pointers.
2. Provide notification through Pub/Sub when a policy revision changes.
3. Maintain ephemeral, atomic counters and short-lived state such as Flood and Limit counters.

Redis is not the authoritative store for groups, users, permissions, or policy configuration.

### 6.2 Redis Key Organization

Use a namespaced key scheme. A conceptual layout is:

```text
tgm:policy:{bot_id}:{chat_id}:active
tgm:policy:{bot_id}:{chat_id}:revision:{revision}
tgm:counter:{bot_id}:{chat_id}:{user_id}:flood
tgm:counter:{bot_id}:{chat_id}:{user_id}:limit
tgm:state:{scope}:{entity_id}:{state_name}
```

Key names and payload schemas must be versioned. Avoid unbounded user-provided strings in key names.

The active pointer must identify a complete immutable policy revision. A reader must never observe a pointer to a partially written payload.

### 6.3 Redis Access Security

- Redis must have no public host port.
- Disable the default unauthenticated user.
- Use a dedicated ACL user for the application.
- Restrict key access to the `tgm:*` namespace.
- Grant only the commands needed for policy reads/writes, Pub/Sub, counters, scripts, health checks, and cleanup.
- Store Redis credentials as deployment secrets.
- Do not put credentials in command-line arguments or logs.

The exact ACL command list must be validated against the Redis commands used by the final implementation. Do not grant unrestricted administrative access to the application.

### 6.4 Persistence and Rebuildability

Redis data is rebuildable from PostgreSQL for durable policy information.

Recommended V1 Redis configuration:

- Enable AOF persistence with `appendfsync everysec` to improve recovery of recent runtime state and counters.
- Use a named volume for Redis persistence.
- Use `noeviction` as the eviction policy so Redis does not silently evict keys that the application assumes are present.
- Monitor memory usage, rejected writes, persistence health, and eviction-related events.
- Do not treat AOF as a substitute for PostgreSQL durability.

Flood and Limit counters are ephemeral runtime state. A Redis data loss or counter reset may reset those counters; the application must detect the condition and must not claim that counter history is intact.

Do not impose Docker CPU or memory quotas in the initial deployment. Monitor host and Redis memory headroom. A Redis write failure must be surfaced rather than silently converted into a successful counter update.

---

## 7. In-Memory Runtime Policy Snapshot

### 7.1 Purpose

The Content Checker Engine must not perform Redis or PostgreSQL network reads for ordinary policy and permission evaluation.

The Go process maintains one logical in-memory Runtime Policy Cache. It contains one immutable runtime policy snapshot per group.

The snapshot is a compiled, read-only representation of the current Redis-published policy revision. It is not an independent source of truth and is not independently writable.

### 7.2 Snapshot Contents

A group snapshot may contain:

```text
GroupRuntimeSnapshot
├── SchemaVersion
├── BotID
├── ChatID
├── Revision
├── ContentHash
├── LoadedAt
├── GroupSettings
├── UserRoles
├── UserPermissions
├── CheckerSettings
├── CompiledDynamicFilters
├── PunishmentPolicies
└── LimitSettings
```

The payload must include enough metadata to validate its identity, schema, revision, and integrity before publication.

Compiled structures such as filter matchers are built before the snapshot is published.

### 7.3 Hot-Path Read

For an ordinary message:

1. Identify `bot_id` and `chat_id`.
2. Resolve the group's snapshot pointer from the in-process cache.
3. Load the immutable snapshot once.
4. Evaluate user permissions and all applicable policies against that same snapshot.
5. Produce the decision.

The message evaluation must pin one snapshot revision. It must not reload the group pointer halfway through evaluation.

No PostgreSQL query or Redis policy GET is permitted in this ordinary policy evaluation path.

Stateful checkers such as Flood and Limit may perform atomic Redis operations when enabled. Those operations are distinct from policy lookup and must be measured separately.

### 7.4 Atomic Replacement

A policy update must never mutate the snapshot currently used by readers.

Recommended replacement model:

1. Fetch the complete new revision.
2. Validate schema version, group identity, revision, and content hash.
3. Compile all derived structures.
4. Build a complete immutable snapshot.
5. Atomically replace the group's active snapshot pointer.
6. Allow in-flight evaluations holding the old pointer to finish.
7. Reclaim the old snapshot when no references remain.

An implementation may use a concurrency-safe group registry and an atomic pointer per group. The exact Go data structure is an implementation detail, but the consistency behavior is mandatory.

### 7.5 Revision Rules

Each group policy must have a monotonically increasing revision.

A snapshot must be identified by at least:

- `bot_id`
- `chat_id`
- `revision`
- `schema_version`
- `content_hash`

A process must reject a revision older than its current valid revision unless it is performing an explicitly controlled recovery operation.

Duplicate notifications for the same revision must be harmless.

---

## 8. Policy Update and Cache Publication Flow

Policy changes must be durable before they become active.

### 8.1 Required Sequence

```text
Admin Command / Management Request
               |
               v
        Validate Request
               |
               v
      PostgreSQL Transaction
      - update authoritative policy
      - increment group revision
      - insert outbox event
               |
               v
          COMMIT
               |
               v
        Outbox Publisher
               |
               v
     Build complete policy payload
               |
               v
     Write versioned payload to Redis
               |
               v
  Atomically switch Redis active revision
               |
               v
       Publish Redis notification
               |
               v
       Go process receives event
               |
               v
      Fetch and validate revision
               |
               v
       Compile immutable snapshot
               |
               v
      Atomic in-memory replacement
```

### 8.2 Transactional Outbox

The PostgreSQL policy update and its outbox event must be committed in the same transaction.

This prevents the following failure:

- The database policy changes successfully.
- The application crashes before publishing the Redis update.
- The runtime cache remains stale indefinitely.

The outbox publisher must retry pending events safely. Publishing the same revision more than once must be idempotent.

### 8.3 Redis Atomic Publication

The versioned policy payload must be fully written before the active revision pointer is changed.

The pointer switch must be atomic, using an appropriate Redis transaction or Lua script.

The active pointer must never refer to a missing or incomplete payload.

Old policy versions must be cleaned up using a bounded retention strategy. Do not delete a version before the application has had a reasonable opportunity to load it.

### 8.4 Pub/Sub and Reconciliation

Redis Pub/Sub is not durable. A disconnected subscriber can miss notifications.

Therefore:

- Subscribe before or during initial reconciliation.
- On startup, compare local revisions with Redis active revisions.
- On reconnect, perform full revision reconciliation.
- Periodically compare active revisions to local revisions.
- Fetch any missing newer revision.
- Do not rely on Pub/Sub delivery as the only correctness mechanism.

For the single-process V1 deployment, reconciliation is still required because Redis and the Go process can restart independently.

---

## 9. Startup and Readiness

### 9.1 Startup Order

Docker Compose should start dependencies before the application:

1. PostgreSQL starts and passes `pg_isready`.
2. Redis starts and passes authenticated `PING`.
3. The migration job completes successfully when a migration is required.
4. The Go application starts.
5. The application establishes database and Redis pools.
6. The application loads authoritative active policies from PostgreSQL and/or validates the corresponding Redis revisions.
7. The application builds and publishes in-memory snapshots.
8. The application starts outbox, reconciliation, and background workers.
9. The application reports readiness when required state is available.

`depends_on` health conditions help order startup but do not replace runtime reconnect and failure handling.

### 9.2 Health Semantics

| Endpoint / check | Meaning |
|---|---|
| Liveness | The process is alive and not irrecoverably stuck |
| Readiness | The process can safely accept the work required by the currently active configuration |
| Dependency status | Detailed PostgreSQL, Redis, snapshot, outbox, and worker status |

A Redis outage does not automatically invalidate an already loaded policy snapshot. However, if an enabled policy requires Redis-backed counters and those counters cannot be evaluated safely, the application must report degraded readiness and must not silently skip the required check.

Health endpoints must not disclose secrets, connection strings, internal payloads, or sensitive message data.

---

## 10. Runtime Communication Matrix

| Source | Destination | Protocol | Purpose | Hot-path? |
|---|---|---|---|---|
| Telegram | Host reverse proxy | HTTPS | Webhook delivery | Yes |
| Reverse proxy | Go app | HTTP over loopback | Forward webhook | Yes |
| Go app | PostgreSQL | PostgreSQL TCP | Durable reads/writes, commands, outbox, audit | No policy lookup in normal checker path |
| Go app | Redis | RESP/TCP | Policy publication/read, Pub/Sub, counters | Only stateful checks and control-plane operations |
| Go app | Telegram Bot API | HTTPS | Delete, warn, ban, mute, restrict, send messages | Action path |
| Go app | Redis | Pub/Sub | Policy revision notification | No; control plane |
| Go app | PostgreSQL | SQL | Startup/reconciliation/recovery and durable operations | No; control plane |

The application must use bounded timeouts and connection pools for PostgreSQL and Redis. External Telegram API calls must use explicit request deadlines and controlled retry behavior.

---

## 11. Message Hot Path

### 11.1 Ordinary Policy Evaluation

```text
Telegram Update
      |
      v
Webhook Handler
      |
      v
Message Normalizer
      |
      v
Group Snapshot Lookup (RAM)
      |
      v
Pin Snapshot Revision
      |
      v
Permission Evaluation (RAM)
      |
      v
Message Classification
      |
      v
Applicable Checkers (RAM)
      |
      v
Policy Decision
      |
      v
Action Executor
      |
      v
Telegram Bot API
```

Ordinary permission, checker configuration, and dynamic filter reads come from the pinned in-memory snapshot.

### 11.2 Stateful Counter Check

When a Flood or Limit policy requires shared counters:

```text
Checker
  |
  v
Redis Atomic Counter Operation
  |
  v
Counter Result
  |
  v
Policy Decision
```

Use atomic Redis operations or a bounded Lua script so concurrent messages cannot corrupt counters. Counter keys must have explicit expiration behavior.

If Redis is unavailable, the checker must return an explicit dependency failure. It must not fabricate a counter result or silently treat the user as under the limit.

### 11.3 Telegram Action Execution

A checker must not call Telegram directly. It returns structured violations. The decision engine selects the action, and the Action Executor performs it.

Telegram API failures must be distinguished from the moderation decision itself. A decision to delete a message is not proof that Telegram successfully deleted it.

---

## 12. Failure and Recovery Matrix

| Failure | Expected behavior | Recovery |
|---|---|---|
| Go process restarts | In-memory snapshots are lost | Rebuild from PostgreSQL and validate/publish Redis state |
| Redis restarts | Existing Go snapshots remain usable for ordinary policy checks | Reconnect, validate/rebuild Redis policy cache, reconcile revisions |
| Redis loses policy keys | PostgreSQL remains authoritative | Rebuild complete versioned policy payloads |
| Redis loses counters | Counter history may reset | Detect reset/restart; do not claim counter continuity |
| PostgreSQL becomes unavailable | Existing valid snapshots may continue serving ordinary policy checks | Reconnect; durable writes fail explicitly until restored |
| PostgreSQL unavailable during startup | Do not claim full readiness without valid recoverable state | Retry connection and load authoritative state |
| Pub/Sub notification missed | Local snapshot may be behind | Reconcile active revisions from Redis |
| Outbox publisher crashes | Committed outbox events remain pending | Resume and publish idempotently |
| Snapshot payload invalid | Do not publish it to the active in-memory cache | Retry fetch/rebuild and alert |
| Telegram API timeout | Action outcome may be uncertain | Record outcome as unknown; retry only when safe |
| Docker host restarts | Containers restart according to policy | Named volumes preserve database and Redis files; app rebuilds snapshots |

### 12.1 Fail-Safe Rules

- Never replace a valid snapshot with an invalid or incomplete one.
- Never treat a missing permission record as unrestricted permission.
- Never acknowledge a durable policy update before PostgreSQL commits it.
- Never claim a Redis counter operation succeeded when Redis rejected or timed out.
- Never claim a Telegram moderation action succeeded without a successful API result.
- Keep the last known valid snapshot available while a newer revision is being built.
- Alert when the active local revision cannot converge to the authoritative revision.

---

## 13. Docker Compose Deployment Requirements

### 13.1 Compose Services

The production Compose file should define:

- `app`
- `postgres`
- `redis`

It should define named volumes:

- `pg_data`
- `redis_data`

It should define networks:

- `tgm-backend` with `internal: true`
- `tgm-egress` for application outbound access

Only `app` joins both networks. PostgreSQL and Redis join only `tgm-backend`.

### 13.2 Container Lifecycle

All long-running services should have an explicit restart policy, normally `unless-stopped`.

Use health checks:

- PostgreSQL: `pg_isready`.
- Redis: authenticated `PING`.
- Go application: liveness endpoint.

Application startup must still handle dependencies becoming unavailable after startup. Docker health checks do not replace reconnect logic.

### 13.3 Volumes

```text
pg_data     -> PostgreSQL data directory
redis_data  -> Redis AOF/RDB data directory
```

Do not mount the Docker socket into the application container.

Do not mount the host root filesystem or unrelated host directories into the containers.

Configuration and secret mounts must be read-only wherever possible.

### 13.4 Resource Policy

The initial deployment must not impose Docker CPU or memory quotas.

The host Linux kernel schedules CPU and manages memory. The application and Redis must nevertheless expose metrics and alerts for:

- Process memory.
- Redis memory.
- PostgreSQL memory and connections.
- Open file descriptors.
- Goroutine count.
- Connection pool saturation.
- Disk capacity and I/O.
- Database volume growth.
- Redis persistence and rejected writes.

No resource quota does not mean resource usage can be ignored. Capacity must be observed and reviewed.

---

## 14. Security Boundaries

### 14.1 Network

- PostgreSQL and Redis are private-only.
- Only the application ingress is host-published, loopback-bound.
- The reverse proxy exposes HTTPS publicly.
- The application has outbound access only as required for Telegram and approved dependencies.
- Database and Redis ports must be blocked by the host firewall from public interfaces.

### 14.2 Secrets

Use protected secret files for:

- PostgreSQL migration password.
- PostgreSQL runtime password.
- Redis ACL credential.
- Telegram bot token.
- Telegram webhook secret.
- Any TLS or external integration credentials.

Do not commit secrets, print them in logs, or bake them into Docker images.

### 14.3 Application Runtime

Run the Go application as a non-root user. Use a minimal, pinned container base image appropriate for the Go binary and its runtime requirements. The final image must be scanned and reproducibly built through CI.

PostgreSQL and Redis must use supported official images pinned to an explicit version or digest rather than floating `latest` tags.

---

## 15. Observability

At minimum, expose metrics for:

### Go Application

- HTTP request count and duration.
- Telegram update processing count and duration.
- Checker evaluation duration.
- Active local group snapshots.
- Snapshot revision lag.
- Snapshot build and replacement failures.
- Outbox pending count and oldest event age.
- PostgreSQL pool usage and wait duration.
- Redis pool usage and operation duration.
- Flood/Limit counter failures.
- Telegram API request count, errors, and latency.
- Worker queue depth and processing failures.

### PostgreSQL

- Active and idle connections.
- Connection saturation.
- Query latency.
- Transaction failures.
- Lock waits.
- Disk usage.
- Backup success/failure.

### Redis

- Memory usage.
- Connected clients.
- Command latency.
- Rejected writes.
- AOF status and rewrite activity.
- Keyspace size by namespace.
- Pub/Sub subscriber status where available.
- Counter operation failures.

Logs must be structured and correlated by update, group, user, and operation identifiers where appropriate. Avoid logging full message bodies, bot tokens, credentials, or other secrets.

---

## 16. Backup, Upgrade, and Rollback

### 16.1 Backup

PostgreSQL is the critical backup target.

- Back up PostgreSQL on a defined schedule.
- Store backups outside the database container.
- Prefer a separate host or object storage destination.
- Test restoration regularly.
- Document the recovery point and recovery time objectives when product requirements establish them.

Redis may use AOF for faster runtime recovery, but its policy data must remain reconstructible from PostgreSQL.

### 16.2 Upgrade

1. Back up PostgreSQL.
2. Pull/build immutable application and database image versions.
3. Verify configuration and secret availability.
4. Run migrations using the one-shot migration job.
5. Start the new application version.
6. Rebuild and validate runtime snapshots.
7. Verify readiness, policy revision convergence, and Telegram webhook behavior.
8. Monitor error rates and database/cache health.

### 16.3 Rollback

Application rollback is allowed only when the older application version is compatible with the current database schema.

Use backward-compatible migrations. If a migration is destructive or irreversible, rollback must be a documented restore or forward-fix operation, not an assumption that the old image will work.

Redis can be flushed and rebuilt from PostgreSQL for policy data. Do not flush Redis casually while the application is active because doing so also resets ephemeral counters and may disrupt active state.

---

## 17. Initial Deployment Configuration Defaults

The following are recommended V1 defaults. They are not claims that the existing repository already implements them.

| Setting | Recommended default |
|---|---|
| Compose project | `telegram-group-manager` |
| Go service name | `app` |
| PostgreSQL service name | `postgres` |
| Redis service name | `redis` |
| App container port | `8080/tcp` |
| Host app binding | `127.0.0.1:8080:8080` |
| PostgreSQL port | `5432/tcp`, internal only |
| Redis port | `6379/tcp`, internal only |
| PostgreSQL volume | `pg_data` |
| Redis volume | `redis_data` |
| Backend network | `tgm-backend`, internal |
| App egress network | `tgm-egress` |
| PostgreSQL auth | SCRAM-SHA-256 |
| Redis auth | Dedicated ACL user; default user disabled |
| Redis persistence | AOF, `appendfsync everysec` |
| Redis eviction | `noeviction` |
| Container restart policy | `unless-stopped` |
| Docker CPU/memory quotas | Not set in V1 |
| App DB pool | Start with max 20; tune by measurement |
| App Redis pool | Bounded and configurable; tune by measurement |

All versions and image digests must be pinned in the actual Compose deployment. Do not use floating `latest` tags in production.

---

## 18. Deployment Acceptance Criteria

The deployment architecture is accepted when all of the following are verified:

1. The Go application, PostgreSQL, and Redis run as separate Compose services.
2. PostgreSQL data survives container recreation through its named volume.
3. Redis data directory is persistent, but Redis remains rebuildable from PostgreSQL for durable policy information.
4. PostgreSQL and Redis have no public host port mappings.
5. The application is reachable through the configured HTTPS ingress path.
6. The application connects to PostgreSQL and Redis using Compose service DNS names.
7. PostgreSQL and Redis credentials are not embedded in the image or committed configuration.
8. Runtime application credentials are not database superusers.
9. Normal checker policy and permission evaluation performs no PostgreSQL or Redis network lookup.
10. Flood/Limit checks use atomic Redis operations when enabled.
11. A policy update commits to PostgreSQL before Redis publication.
12. The outbox recovers policy publication after an application crash.
13. Redis active revision pointers never refer to incomplete policy payloads.
14. Pub/Sub loss is recovered by revision reconciliation.
15. In-memory snapshots are immutable and atomically replaced.
16. An evaluation uses one policy revision from beginning to end.
17. Redis failure does not destroy the last valid in-memory policy.
18. PostgreSQL remains authoritative after Redis loss.
19. Health checks distinguish liveness, readiness, and degraded dependencies.
20. Backup restoration and application rollback procedures are tested.
21. The application can restart and rebuild its runtime snapshots.
22. No Docker CPU or memory quota is introduced unless a later measured operational requirement justifies it.

---

## 19. Final Architecture Decision

The approved V1 deployment is a single-host Docker Compose system containing one Go application, one PostgreSQL database, and one Redis instance.

PostgreSQL owns durable business data. Redis provides a shared rebuildable runtime cache, policy revision notification, and atomic ephemeral counters. The Go application maintains one immutable in-memory runtime policy snapshot per group so that the Content Checker Engine can evaluate ordinary messages without network access to either database or cache.

Policy changes are committed to PostgreSQL with a revision and outbox event, published as complete versioned Redis data, announced through Pub/Sub, and atomically applied to the local in-memory snapshot. Reconciliation repairs missed notifications.

Only the application ingress is exposed through the host's HTTPS reverse proxy. PostgreSQL and Redis remain private on the Docker backend network. The application has a separate outbound network path for Telegram API calls.

This architecture intentionally keeps V1 small while establishing clear data ownership, safe policy publication, recoverable cache behavior, private database connectivity, and a clean path to future horizontal scaling.
