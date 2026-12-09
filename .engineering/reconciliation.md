# V1 implementation reconciliation

The user directive and each primary document's ownership contract determine implementation. This note records only blocking legacy contradictions; it does not replace those documents.

| Issue | Binding interpretation | Evidence |
|---|---|---|
| Topology | One modular Go application, PostgreSQL, one shared Redis; exactly app/postgres/redis continuous Compose services | User directive; architecture sections 1–3 |
| Checker filename/version | `Content-Checker-Engine.md` version 1.1 is canonical; `content_checker_engine_srs.md` references in production_ready are obsolete | Existing file header and user authority table |
| Database filename | `database_schema.md` is canonical | Existing file and user directive |
| Flood/Limit counters | Atomic Redis state with explicit expiry/failure; no substitute process-local counters | CCE 1.1; architecture 11.2 |
| Interactive sessions | Redis sessions, feature/user/group/message bindings, bounded TTL; durable business results in PostgreSQL | Current SRS 2.1; database authority |
| Telegram action naming | Durable `action_jobs` plus `action_attempts`; `action_outbox` is a conceptual older name and must not become competing table | User directive; database_schema owns SQL |
| Policy lifecycle | Commit authoritative records/revision/outbox transaction first; complete Redis version before atomic active switch and notification; compile before atomic in-memory activation; no stale downgrades; startup/reconnect/periodic reconciliation | architecture 7–9 |
| Publication confirmation | Say active only after local snapshot activation; committed but inactive is pending/degraded | production_ready section 16 |
| Redis policy TTL/namespace | Exact database_schema contracts supersede architecture's explicitly conceptual keys; active/current policy non-expiring; bounded old-version retention | architecture 6.2; database_schema authority |
| CI | Local validation scripts only; no GitHub or remote CI creation | User directive overrides production plan's generic CI/PR language |
| CPU architecture | Target linux/amd64, GOAMD64=v1 because supplied Dockerization skill explicitly defines target and actual host/toolchain supports it | professional-go-dockerization/SKILL.md section 1 |
| Missing original product exports | Do not fabricate observed hidden group-settings behavior; command catalog source coverage must identify unavailable export versus SRS-derived syntax | production_ready 2.3; SRS open questions |

Safe defaults from production_ready section 16 remain applicable: normalized case/Unicode filters with explicit matching tests; deterministic violation precedence; no blanket Moderator bypass; explicit stateful dependency error; preserve valid snapshot during Redis outage; UNKNOWN ambiguous action outcomes; retain active group snapshots initially; measured performance baselines without invented SLOs.
