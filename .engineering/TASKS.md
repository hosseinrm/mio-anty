# Execution task index

This is a saved index of the authoritative task definitions in `production_ready.md`, not a second progress ledger. Status, evidence, blockers and next tasks are owned solely by `.engineering/state.json`.

| Task | Outcome | Priority | Owner | Dependencies |
|---|---|---|---|---|
| TASK-M00-01 | Inspect Repository and Preserve Existing Work | P0 | TL | None |
| TASK-M00-02 | Reconcile V1 Source Authority | P0 | TL, with PROD review | `TASK-M00-01` |
| TASK-M01-01 | Establish Modular Go Application Boundaries | P0 | GO | `TASK-M00-01`, `TASK-M00-02` |
| TASK-M01-02 | Implement Configuration and Secret Loading | P0 | GO, SEC review | `TASK-M01-01` |
| TASK-M01-03 | Establish Shared Errors, Context, and Logging | P0 | GO | `TASK-M01-01` |
| TASK-M02-01 | Define V1 Relational Schema and Ownership | P0 | DB | `TASK-M00-02` |
| TASK-M02-02 | Implement Repositories and Transaction Boundaries | P0 | DB + GO | `TASK-M02-01`, `TASK-M01-01` |
| TASK-M02-03 | Implement PostgreSQL Pool and Migration Runner | P0 | DB | `TASK-M02-01`, `TASK-M01-02` |
| TASK-M03-01 | Implement Secure Redis Client and Atomic Counter Adapter | P0 | GO, SEC review | `TASK-M01-02` |
| TASK-M03-02 | Freeze Versioned Runtime Policy Payload | P0 | GO, DB review | `TASK-M02-01`, `TASK-M03-01` |
| TASK-M03-03 | Implement Durable Policy Outbox and Redis Publication | P0 | GO + DB | `TASK-M02-02`, `TASK-M03-02` |
| TASK-M03-04 | Implement In-Process Immutable Snapshot Manager | P0 | GO | `TASK-M03-02`, `TASK-M03-03` |
| TASK-M04-01 | Implement Secure Telegram Webhook Transport | P0 | GO, SEC review | `TASK-M01-02`, `TASK-M01-03` |
| TASK-M04-02 | Implement Durable Update Acceptance and Deduplication | P0 | GO + DB | `TASK-M02-02`, `TASK-M04-01` |
| TASK-M05-01 | Implement Safe Inbox Claiming and Group Ordering | P0 | GO + DB | `TASK-M04-02` |
| TASK-M05-02 | Implement Retry, Backpressure, and Graceful Shutdown | P0 | GO, QA review | `TASK-M05-01` |
| TASK-M06-01 | Derive Static Checker and Permission Registry from Product Sources | P0 | PROD + GO | `TASK-M00-02`, `TASK-M07-01` |
| TASK-M06-02 | Implement Permission Evaluation and Policy Selection | P0 | GO | `TASK-M03-04`, `TASK-M06-01` |
| TASK-M06-03 | Implement Message Normalization and Classification | P0 | GO | `TASK-M04-01`, `TASK-M06-01` |
| TASK-M06-04 | Implement Static Content Checkers and Dynamic Word Filter | P1 | GO | `TASK-M06-02`, `TASK-M06-03`, `TASK-M03-04` |
| TASK-M06-05 | Implement Flood and Message Limit Guards | P1 | GO | `TASK-M03-01`, `TASK-M06-02`, `TASK-M06-03` |
| TASK-M06-06 | Implement Deterministic Policy Decision Engine | P0 | GO, QA review | `TASK-M06-04`, `TASK-M06-05` |
| TASK-M07-01 | Build Complete Product Command Catalog | P0 | PROD | `TASK-M00-02` |
| TASK-M07-02 | Implement Command Parsing, Routing, and Authorization Pipeline | P0 | GO | `TASK-M07-01`, `TASK-M02-02`, `TASK-M06-02` |
| TASK-M07-03 | Implement Group Association and Group Settings Commands | P1 | GO | `TASK-M07-02`, `TASK-M02-02`, `TASK-M03-03` |
| TASK-M07-04 | Implement Role, Permission, and User Panel Commands | P1 | GO | `TASK-M07-02`, `TASK-M02-02`, `TASK-M03-03` |
| TASK-M07-05 | Implement Dynamic Filter Commands and Workflows | P1 | GO | `TASK-M07-02`, `TASK-M06-04`, `TASK-M03-03` |
| TASK-M07-06 | Implement Punishment, Clearing, and Remaining Documented Commands | P1 | GO, PROD review | `TASK-M07-02`, `TASK-M08-01`, `TASK-M09-01` |
| TASK-M08-01 | Implement Persistent Action Outbox and Telegram Client Boundary | P0 | GO + DB | `TASK-M02-01`, `TASK-M02-02`, `TASK-M01-02` |
| TASK-M08-02 | Implement Safe Retry and Ambiguous Outcome Handling | P0 | GO, QA review | `TASK-M08-01` |
| TASK-M09-01 | Implement Durable Scheduled Job and Expiry Processing | P1 | GO + DB | `TASK-M02-01`, `TASK-M02-02`, `TASK-M05-01`, `TASK-M08-01` |
| TASK-M09-02 | Implement Recurring Cleanup and Automation Workflows | P2 | GO | `TASK-M09-01`, `TASK-M08-01`, `TASK-M07-06` |
| TASK-M10-01 | Instrument Application, Database, Redis, Workers, and Checker | P0 | GO, QA review | `TASK-M01-03`, `TASK-M02-03`, `TASK-M03-01`, `TASK-M05-01`, `TASK-M06-02` |
| TASK-M10-02 | Implement Health, Readiness, and Degraded-Mode Reporting | P0 | GO | `TASK-M02-03`, `TASK-M03-01`, `TASK-M03-04`, `TASK-M05-02` |
| TASK-M10-03 | Perform Tenant Isolation and Least-Privilege Security Review | P0 | SEC, TL review | `TASK-M02-01`, `TASK-M03-01`, `TASK-M04-01`, `TASK-M06-02`, `TASK-M07-02`, `TASK-M08-01` |
| TASK-M10-04 | Execute End-to-End, Failure, and Performance Validation | P0 | QA | `TASK-M04-02`, `TASK-M05-02`, `TASK-M06-06`, `TASK-M08-02`, `TASK-M10-01`, `TASK-M10-02` |
| TASK-M11-01 | Build and Validate the Production Go Image | P0 | PLAT | `TASK-M01-01`, `TASK-M01-02` |
| TASK-M11-02 | Implement Docker Compose Deployment | P0 | PLAT, SEC review | `TASK-M02-03`, `TASK-M03-01`, `TASK-M11-01` |
| TASK-M11-03 | Implement CI Quality Gates | P0 | PLAT + QA | `TASK-M01-01`, `TASK-M11-01` |
| TASK-M11-04 | Implement Backup, Release, and Rollback Runbooks | P1 | PLAT + DB | `TASK-M11-02`, `TASK-M11-03`, `TASK-M10-04` |

## Release gates

| Gate | Validation |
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


## Evidence rules

Only executed checks may be reported passed. Unit, integration, race, security, performance, container, failure and restore evidence must retain exact commands and exit status in canonical state. A compiling skeleton or mock alone is not release acceptance. Local scripts replace remote CI; no GitHub, pushes or publication.

## Product decisions requiring conservative handling

SRS OQ-01–OQ-21 remain explicit: AddAdmin privileges; UPanel catalog/layout; fourth strict mode; five AutoLock schedules; ForceJoin destination setup; ForceAdd attribution; Tabchi rules; AutoClean/AutoStats schedules; statistical calculations; Moderator permissions; temporary Moderator typo; emoji classification; external utility providers; Auto-Answer cooldown command; complete membership inventory; untranslated languages; hidden settings UI; SetOwner/RemOwner transfer; remainadd calculation; Filter-session termination. Implement documented behavior, conservatively default only where safe, otherwise return explicit unsupported responses.

## Source baseline

The inspected directory initially had only the five primary documents and no Git repository. No existing Go implementation or history exists to replace. Go is 1.26.0 linux/amd64; Docker 29.1.3; Compose v2.40.3. Local skills subsequently supplied: `professional-backend-logging` and `professional-go-dockerization`.
