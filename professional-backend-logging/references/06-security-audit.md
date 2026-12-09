## SECURITY, PRIVACY AND REDACTION

Security is mandatory.

Never log:

- Passwords.
- Access tokens.
- Refresh tokens.
- API keys.
- Private keys.
- Session secrets.
- Authorization headers.
- Full cookies.
- Complete payment card details.
- Sensitive personal information.
- Unredacted authentication payloads.
- Database credentials.
- Connection strings containing secrets.

Implement structured redaction or filtering.

Apply data minimization.

Do not assume hashing makes sensitive data safe to log.

Sanitize untrusted input to prevent newline injection and log forgery.

Prevent secrets from leaking through error messages and stack traces.

Define separate retention and access-control policies for audit logs.

Security-related events must not be accidentally removed by ordinary noise suppression.

## AUDIT LOGGING

Treat audit logs as a distinct category from ordinary application logs.

When required, capture:

- Actor identity or safe identifier.
- Action.
- Target resource.
- Timestamp.
- Outcome.
- Relevant authorization context.
- Correlation ID.
- Source context where justified.

Audit logs must be designed for integrity, access control, and appropriate retention.

Do not mix audit-retention guarantees with ordinary debug/application-log retention.

Do not record sensitive data merely because an event is classified as an audit event.

Do not invent audit requirements. Inspect the project's business and compliance context.

## Security and audit task
Prefer allowlisted event fields for sensitive boundaries. Redact recursively before serialization/export, including nested maps, arrays, error chains, headers, URLs, stack traces and third-party output; ensure fallback paths cannot bypass policy. Bound event size, depth, field lengths and collection sizes; truncate safely without breaking JSON or required audit fields. Do not serialize arbitrary objects solely to redact afterward. Apply access controls, encryption in transit/at rest where appropriate, retention and deletion rules across collectors, storage and backups. Use synthetic canary secrets in tests; do not expose real secrets in reports. Never assume hashing anonymizes identifiers.

For required audit events, determine delivery, integrity, retention and access guarantees with the actual business owner/policy. Consider append-only or tamper-evident storage, restricted writers/readers, durable queues or transactional outbox where justified. Define failure behavior explicitly: fail closed only when required by the operation's policy; otherwise use approved durable fallback and alerting. Do not claim ordinary stdout or Loki is an immutable or guaranteed audit ledger. Verify audit completeness and failure behavior separately. If a required policy is unknown, flag the decision and avoid silently weakening existing guarantees.
