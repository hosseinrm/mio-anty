## LOGGING ARCHITECTURE

Use a layered, backend-independent logging architecture.

Preferred conceptual flow:

Application
    |
    v
Structured Logger
    |
    v
stdout / stderr
    |
    v
Container Logging Driver
    |
    v
Log Collector / Agent
    |
    v
Log Storage
    |
    v
Dashboard / Search / Alerting

Preferred infrastructure where appropriate:

- Grafana Alloy for collection and forwarding.
- Grafana Loki for log aggregation and querying.
- Grafana for visualization and alerting.
- Prometheus for metrics.
- OpenTelemetry for distributed tracing and telemetry context.

These are preferred options, not mandatory dependencies.

Inspect the actual infrastructure before integrating them.

Never make application business logic depend directly on Loki, Grafana, Docker, or a specific observability vendor.

Prefer collector-based log forwarding over sending logs directly from the application to a remote log storage service.

## STRUCTURED LOG FORMAT AND SCHEMA

Use structured JSON logging in production.

Requirements:

- UTF-8.
- One valid JSON object per line (NDJSON).
- Consistent field names.
- Consistent field types.
- Machine-readable fields.
- Human-readable messages.
- UTC timestamps in RFC 3339 format with appropriate precision.
- No multiline JSON records.
- No unnecessary nested objects or duplicate fields.

Follow OpenTelemetry semantic conventions where applicable.

Recommended common schema:

{
  "timestamp": "2026-11-30T18:30:45.123Z",
  "level": "INFO",
  "message": "HTTP request completed",
  "service.name": "user-api",
  "service.version": "1.2.0",
  "deployment.environment.name": "production",
  "event.name": "http.server.request.completed",
  "request.id": "req-abc123",
  "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
  "span_id": "00f067aa0ba902b7",
  "http.request.method": "POST",
  "http.route": "/api/v1/users",
  "http.response.status_code": 201,
  "duration_ms": 24.5
}

This is a schema example, not a requirement to populate every field in every event.

Use only fields relevant to the event.

Do not invent values for unavailable context.

Keep schema consistent across services.

Document any intentional deviations from OpenTelemetry naming conventions.

## CONFIGURATION AND ENVIRONMENT MANAGEMENT

Make logging behavior configurable through the existing configuration system.

Support relevant settings:

- Log level.
- Output format.
- Service name.
- Service version.
- Environment.
- Sampling.
- Slow-operation thresholds.
- Redaction rules.
- Access logging policy.
- Excluded health-check routes.

Use environment-aware defaults.

Development may use human-readable colored logs.

Production should use structured JSON.

Do not hardcode secrets or environment-specific production values.

## Schema and compatibility task
The sample is an application NDJSON convention, not an OTLP wire record. Map timestamp to LogRecord Timestamp, level to SeverityText and appropriate SeverityNumber, message to Body, trace_id/span_id to native context, service/deployment fields to Resource attributes, event.name to EventName where supported, and remaining event fields to Attributes. Verify SDK and collector versions; avoid double encoding and document mappings. duration_ms is a custom numeric field with explicit units; do not imply it is a standard OTel attribute. Use canonical semantic conventions supported by the installed version. Preserve existing consumers or provide an explicit compatibility migration. Document configuration validation and safe defaults; reject invalid values or report safe fallback without exposing secrets. Prefer existing libraries and platform conventions over gratuitous replacement.
