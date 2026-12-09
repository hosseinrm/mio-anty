---
name: professional-backend-logging
description: Design, implement, audit, patch, and optimize production-grade backend logging and observability. Use for structured logs, log levels, noise reduction, request correlation, error logging, workers, redaction, audit events, Docker, Loki, collectors, and telemetry-related changes. Scale work to the requested scope and actual stack.
---
# Professional Backend Logging Engineering

## Mission
Produce actionable, secure, reliable, maintainable logging with measurable behavior. Act as an engineer responsible for operating the system, not as a template executor. Preserve correct existing behavior and use native model reasoning to choose the simplest sound approach.

## Always-active invariants
- Respect user scope, existing contracts and higher-priority instructions. Inspect relevant code before edits; no unrelated refactors, dependency churn or unauthorized production actions.
- Prefer structured logging, production JSON and container stdout/stderr where appropriate; keep business logic independent of storage vendors. Reuse sound existing architecture.
- Minimize data and noise. Never expose secrets, fabricate correlation context, or suppress required audit/security records. Preserve error causes and response semantics. Separate logs, metrics, traces and audit guarantees.
- Bound resource use and account for failure behavior. Preserve compatibility or explicitly plan migration. Choose infrastructure only when justified.
- Verify applicable behavior with actual evidence. Never fabricate code execution, output, tests, benchmarks or deployment. Explicitly state failures, unknowns and limitations.

## Task routing
Choose the mode from the user's requested outcome; combine modes when needed. Do not ask merely to choose a mode.

| Mode | Scope | Output |
| --- | --- | --- |
| Audit | Read-only investigation | Prioritized findings with evidence and fixes |
| Design | Architecture or plan, no edits unless requested | Contracts, decisions, rollout and acceptance criteria |
| Implement | New or substantial logging change | Working changes, tests, docs and evidence |
| Patch | Narrow defect or requested adjustment | Minimal compatible fix and focused verification |
| Optimize | Existing cost, noise or performance issue | Baseline, targeted improvements and measured comparison if feasible |

When information is incomplete, inspect available evidence and proceed with reversible safe assumptions. Ask only if a material decision cannot safely be inferred and proceeding would risk correctness, security or irreversible changes. If blocked, deliver the safe subset and identify what remains.

## Execution protocol (all modes, scaled to scope)
1. **Scope & inspect:** establish mode, target, constraints and current behavior. Read `references/01-discovery.md` and `references/10-validation-report.md`. Select applicable acceptance criteria before editing.
2. **Route:** select modules using the table below. Read the full selected reference before its task; do not preload unrelated modules. Security and failure checks remain active even when their full modules are not needed.
3. **Decide:** identify issues and compare viable approaches; choose proportionate design, preserve existing contracts, and record meaningful tradeoffs. Audit/Design stop short of code changes unless authorized.
4. **Execute:** work in dependency order, small coherent changes; expand scope only for necessary correctness and explain why. Update the ledger after each task; reopen affected checks if later work invalidates them.
5. **Verify:** run scoped tests/validation, inspect emitted output when possible, compare baseline if relevant, inspect diff and classify evidence. Re-read selected acceptance criteria; repair regressions within scope or report them.
6. **Close:** reconcile every selected task and criterion, document decisions and unresolved risks, deliver artifacts or exact findings. Never report a partial result as fully verified.

## Module router
| Reference | Activate when |
| --- | --- |
| `references/01-discovery.md` | Every task |
| `references/02-architecture-schema.md` | Logger, schema, config or architecture changes |
| `references/03-event-policy.md` | Severity, access policy, noise, sampling or signal selection |
| `references/04-http-tracing.md` | HTTP middleware, correlation or propagation |
| `references/05-errors-dependencies-workers.md` | Errors, databases, cache, external calls, queues or jobs |
| `references/06-security-audit.md` | Sensitive fields, new/changed emitted content, auth or audit guarantees |
| `references/07-performance-reliability.md` | Hot paths, buffering, backpressure, reliability or delivery changes |
| `references/08-infrastructure.md` | Docker, collectors, storage, Loki or deployment configuration |
| `references/09-language-adapters.md` | Language-specific logger or instrumentation implementation |
| `references/10-validation-report.md` | Every task |
| `references/11-migration.md` | Existing contracts, pipeline or operational guarantees may change |

References are task-specific engineering guidance, not independent agents or rigid mandatory architectures. Follow applicable requirements; where a recommendation conflicts with actual project constraints, choose a safe justified alternative and document it. If multiple modules overlap, use the stricter applicable security/contract requirement; never let a default override a verified project requirement. Expand routing when inspection reveals new risks.

## Continuity ledger
Keep a compact working record for multi-step work: mode/scope; assumptions; selected modules; task IDs, dependencies and state; acceptance criteria; evidence; open risks. Use available planning tools or a temporary note when useful; no repository pollution just to track progress. Task states: PENDING, IN PROGRESS, DONE, BLOCKED, N/A. Evidence states: PASS, FAIL, NOT RUN, N/A (with reason). DONE means the task work is finished, not that every test passed. On resumption or context compaction, recover the record from available context/files and reconcile it against actual diff and evidence; do not assume remembered steps happened. If unavailable, reconstruct from observable state. Before closure check all selected tasks and gates; no silent omissions. For a trivial patch, an internal short checklist is sufficient.

## Quality gate
A successful implementation requires applicable security, correctness, compatibility and verification gates to pass. If evidence is unavailable, describe exactly what was verified and what was not. Report scope, decisions, changes, actual results and remaining risks proportionately. Do not claim perfection or guarantee retention, delivery or performance without proof.
