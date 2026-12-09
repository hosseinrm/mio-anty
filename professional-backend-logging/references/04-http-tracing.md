## HTTP REQUEST CORRELATION AND ACCESS LOGGING

For HTTP backends, implement request-aware logging middleware.

Every request should have a reliable correlation identifier.

Requirements:

- Generate a secure request ID if none is provided.
- Validate externally supplied request IDs.
- Prevent log injection through untrusted identifiers.
- Store the ID in request context.
- Propagate it to relevant downstream services.
- Return it in response headers when appropriate.
- Include it in relevant logs.

Record useful request metadata:

- HTTP method.
- Route template.
- Response status.
- Request duration.
- Request ID.
- Trace ID, if available.
- Response size, if available.
- Request size, if available.
- Client information only when justified.

Requirements:

- Capture the actual final HTTP status code.
- Measure duration accurately using a monotonic clock where supported.
- Handle panic recovery.
- Avoid duplicate access logs.
- Do not log full request or response bodies by default.
- Redact sensitive query parameters.
- Avoid raw arbitrary URLs as metric labels.
- Use route templates instead of raw paths.

Respect framework-specific behavior for:

- Streaming responses.
- WebSockets.
- Server-sent events.
- File downloads.
- Hijacked connections.
- Framework-specific response writers.

Do not break response semantics when instrumenting middleware.

## DISTRIBUTED TRACING AND CONTEXT PROPAGATION

Support distributed tracing where the application architecture requires it.

Use OpenTelemetry when appropriate.

Requirements:

- Propagate trace context across service boundaries.
- Include trace_id and span_id in logs when available.
- Preserve context in background jobs where supported.
- Do not generate fake trace IDs and represent them as genuine trace context.
- Do not use trace_id or span_id as high-cardinality Loki labels.
- Make logs searchable by correlation identifiers.

Keep logging functional even if tracing is disabled.

## HTTP and propagation task
Respect trusted proxy boundaries; validate request IDs for length and allowed characters, and replace invalid/untrusted values according to documented policy. Never use correlation IDs as authentication. Use standard W3C propagation via supported instrumentation; validate incoming trace context and treat baggage as untrusted, potentially sensitive data. For middleware, inspect ordering with recovery, authentication, tracing and routing. Preserve optional writer interfaces using framework-supported wrappers; test implicit status, multiple informational responses, committed response on panic, streaming and upgrade behavior as applicable. Do not falsely report a 500 after headers were committed. Define when a long-lived connection emits completion. Use bounded route templates; unknown route fallback must not expose raw paths. Output: context contract and tests for affected paths.
