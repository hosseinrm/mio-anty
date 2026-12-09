## LOG LEVEL POLICY

Use a consistent severity policy.

DEBUG:
- Detailed diagnostic information.
- Development and troubleshooting.
- Internal details only when genuinely useful.
- Disabled by default in production.

INFO:
- Application startup and shutdown.
- Important business or operational state transitions.
- Meaningful background job lifecycle events.
- Important successful operations when they provide operational value.

WARN:
- Recoverable abnormal conditions.
- Unexpected retries.
- Degraded dependencies.
- Slow operations exceeding defined thresholds.
- Approaching resource limits.

ERROR:
- Failed operations requiring investigation.
- Unexpected infrastructure failures.
- Unhandled application errors.
- Background job failures.
- Unexpected server-side failures.

FATAL:
- Only when supported by the selected logging framework and justified by unrecoverable application termination.

Do not invent unsupported log levels.

Do not classify every HTTP 4xx response as ERROR.

Do not use ERROR for expected business outcomes.

Do not use WARN for normal application decisions.

Define a configurable production log level. INFO is a reasonable starting default, not an absolute requirement.

## LOG VALUE AND NOISE PREVENTION

This section is mandatory.

Never log everything.

Before adding a log statement, evaluate whether it provides meaningful operational, diagnostic, security, or audit value.

## 7.1 Events Not Logged by Default

Do not log:

- Every function entry and exit.
- Every internal method call.
- Every variable assignment.
- Every conditional branch.
- Normal object creation.
- Trivial successful operations.
- Every successful database query.
- Every successful Redis GET/SET.
- Every successful cache hit.
- Every successful message acknowledgment.
- Every successful internal RPC call.
- Every routine successful health check.
- Every static asset request.
- Every favicon request.
- Every routine polling request.
- Large objects or complete application state.
- Full request or response bodies.
- Every successful external API call without operational justification.

Do not replace metrics with repetitive logs.

## 7.2 Health Check Suppression

By default, suppress successful routine health-check logs for configured endpoints, such as:

- /health
- /healthz
- /live
- /livez
- /ready
- /readyz

Log failures or meaningful state transitions when appropriate.

Keep health-check metrics available.

Identify actual configured health-check routes. Do not blindly exclude every route containing the word "health".

## 7.3 HTTP Access Logging Policy

Access logging must be configurable.

Support:

- All requests.
- Errors only.
- Slow requests only.
- Sampled successful requests.
- Excluded routes.
- Environment-specific policies.

Recommended initial production policy:

- Log unexpected server errors.
- Log diagnostically meaningful client errors.
- Log slow requests above a configurable threshold.
- Sample successful requests in high-volume systems.
- Suppress successful health checks.
- Preserve security and audit events independently.

For low-traffic applications, logging every request may be reasonable.

For high-traffic applications, sampling or selective logging may be more appropriate.

Do not silently discard logs required for auditing, billing, compliance, or security investigations.

## 7.4 Duplicate Error Prevention

Do not log the same error at every layer.

Prefer logging at the layer that has enough context to make the failure actionable.

Lower layers should return properly wrapped errors rather than repeatedly logging and rethrowing the same failure.

## 7.5 Noise Reduction

When necessary, implement:

- Rate limiting.
- Sampling.
- Deduplication.
- Aggregation.
- Suppression windows.
- Exponential backoff for repeated failure reporting.

Preserve the first occurrence of important failures.

Do not suppress security-critical or audit-required events.

For repeated incidents, retain enough information to identify the failure category, affected dependency, occurrence count, first occurrence, latest occurrence, and recovery state where practical.

## METRICS AND TRACES ARE NOT LOGS

Use the correct telemetry signal.

Prefer metrics for:

- Request counts.
- Error rates.
- Latency distributions.
- CPU utilization.
- Memory usage.
- Active connections.
- Cache hit ratios.
- Queue depth.
- Job throughput.
- Retry counts.
- Resource utilization.

Prefer traces for:

- Request execution paths.
- Cross-service operation sequences.
- Dependency latency breakdown.
- Span relationships.

Prefer logs for:

- Detailed failure explanations.
- Important state transitions.
- Diagnostic context.
- Individual operational incidents.

Prefer audit logs for:

- Security-sensitive actions.
- Administrative changes.
- Business actions requiring accountability.

Never create a log event for every metric update.

Do not use logs as a substitute for metrics or traces.

## Event ownership task
Define event, purpose, owner, severity, fields, frequency and signal. One failure can legitimately produce distinct boundary events (e.g. request outcome and dependency transition), but not repeated copies of the same diagnostic error. Define policy precedence: required audit/security events independent of access-log exclusion; unexpected failures and slow requests before success sampling; routine successes last. Rate-limit repetitive operational failures only with retained incident context and counters. Do not sample away required records. Make policy testable and document exceptions.
