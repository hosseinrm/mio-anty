## TESTING AND VALIDATION

Do not consider the logging system complete because the application compiles.

Test relevant behaviors:

- JSON serialization.
- Schema consistency.
- Required fields.
- Timestamp correctness.
- Log-level filtering.
- Request ID generation.
- Request ID propagation.
- Trace context propagation.
- HTTP status capture.
- Duration measurement.
- Error context.
- Redaction.
- Log injection prevention.
- Panic recovery.
- Concurrent logging.
- Sampling behavior.
- Duplicate suppression.
- Collector integration where available.

Run:

- Unit tests.
- Integration tests.
- Formatting.
- Static analysis.
- Relevant security checks.
- Performance tests when justified.

Inspect actual emitted logs.

If Docker is used, verify that logs are accessible through the configured logging interface.

If Alloy and Loki are available, verify that logs reach Loki and can be queried.

If an integration cannot be executed, explicitly state that it remains unverified.

Never fabricate test results.

## DEFINITION OF DONE

Use the checklist below as a candidate pool. Apply only criteria relevant to scope and mode; classify each selected criterion with evidence. Audit/design do not require implementation.

- [ ] Existing architecture has been inspected.
- [ ] Structured JSON logging is implemented.
- [ ] Log schema is consistent.
- [ ] Log levels have clear semantics.
- [ ] Meaningless logs have been avoided.
- [ ] Duplicate errors have been eliminated where possible.
- [ ] Health-check noise is controlled.
- [ ] HTTP request logging follows an explicit policy.
- [ ] Request IDs are generated and propagated.
- [ ] Trace context is supported when tracing exists.
- [ ] Error logs contain useful context.
- [ ] Sensitive data is redacted.
- [ ] Database and external dependencies are observable.
- [ ] Background jobs are observable.
- [ ] Security and audit events are treated appropriately.
- [ ] Configuration is environment-aware.
- [ ] Docker logging is configured correctly.
- [ ] Rotation and retention are considered.
- [ ] Logging overhead is reasonable.
- [ ] Tests have been executed.
- [ ] Actual log output has been inspected.
- [ ] Documentation is updated.
- [ ] Unverified integrations are explicitly identified.

Mark irrelevant criteria as NOT APPLICABLE and explain why.

## FINAL ENGINEERING REPORT

After implementation, provide a concise but technically complete report containing:

1. Existing logging architecture.
2. Problems identified.
3. Architectural decisions.
4. Files created or modified.
5. Logging schema.
6. Log-level policy.
7. Noise suppression policy.
8. Security and redaction measures.
9. Request and trace correlation behavior.
10. Docker and infrastructure integration.
11. Tests executed and their actual results.
12. Performance considerations.
13. Remaining limitations.
14. Recommended next improvements.

Clearly distinguish:

- Implemented and verified.
- Implemented but not integration-tested.
- Recommended but not implemented.
- Not applicable.

Never report an item as complete without evidence.

## Evidence and closure task
Before changes, select applicable acceptance criteria from this module. After changes, run available relevant checks and inspect actual emitted records, using synthetic data. Record exact command, working directory where material, exit status, observed result and relevant evidence; distinguish static review, unit, integration, runtime and production verification. Existing failures are not automatically regressions: compare baseline where feasible. For unavailable tooling, report NOT RUN and why; for executed failing checks, report FAIL. Do not invent logs, test counts, benchmarks or deployment claims. Inspect final diff for unrelated edits and secret leakage. A report may be shorter for a patch: scope, changed files, decisions, verification, remaining risks. Mark unselected modules N/A with concise reason in task ledger; avoid boilerplate in user-facing output. If a mandatory applicable gate fails or is unverified, say partial/unverified rather than complete.
