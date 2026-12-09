## ERROR LOGGING AND EXCEPTION MANAGEMENT

Implement a consistent error-logging strategy.

Requirements:

- Preserve original errors and their causes.
- Include useful operation context.
- Include error classification where possible.
- Capture stack traces where justified.
- Avoid duplicate reporting.
- Distinguish business errors from infrastructure and programming failures.
- Never silently ignore unexpected errors.
- Never treat logging as a substitute for error handling.

Do not expose internal stack traces, database details, infrastructure information, or secrets in public API responses.

Prefer structured error fields over concatenating everything into a single string.

When supported, use stable error codes or error types.

Do not log expected errors as unexpected failures.

## DATABASE, CACHE AND EXTERNAL DEPENDENCIES

Add meaningful observability for dependencies.

Capture relevant events:

- Connection failures.
- Connection pool exhaustion.
- Query timeouts.
- Transaction failures.
- Deadlocks.
- Redis connectivity failures.
- External API timeouts.
- Retry attempts.
- Circuit breaker state changes.
- Message broker failures.
- Dependency recovery.

For slow operations:

- Use configurable thresholds.
- Include operation name.
- Include duration.
- Include dependency identity.
- Avoid sensitive query values and payloads.

Do not log every successful query or cache operation.

Use metrics for aggregate rates, latency distributions, connection counts, and cache hit ratios.

## BACKGROUND JOBS AND MESSAGE PROCESSING

For workers, scheduled tasks, and asynchronous systems, log meaningful lifecycle events:

- Job type.
- Safe job identifier.
- Correlation ID.
- Execution start and completion where useful.
- Duration.
- Retry count.
- Failure classification.
- Final status.

Propagate tracing context where supported.

Do not log complete message payloads by default.

Ensure failed jobs can be investigated without exposing private data.

Avoid repetitive logs for routine successful processing at high throughput.

Use metrics for job throughput, queue depth, retries, and processing latency.

## Boundary task
Identify who owns error reporting; wrap and return at lower layers, log at actionable boundary. Preserve cancellation, timeout and retry semantics; distinguish transient retry from terminal failure. Use safe error classification and operation names; do not blindly stringify exceptions or driver errors. For jobs distinguish job ID from attempt ID, acknowledge/retry only as existing business semantics require, and propagate context without leaking message contents. Define recovery events and aggregate metrics where useful. Output: boundary event map and verified behavior.
