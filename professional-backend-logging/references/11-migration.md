# Compatibility, migration and rollback

Trigger: changing existing schema, logger, configuration, collection pipeline or operational guarantees.

1. Inventory consumers: parsers, dashboards, alerts, queries, SIEM, audit/billing integrations, and config defaults. Establish baseline and identify breaking changes in names, types, units, severity, labels, and retention.
2. Prefer additive changes or compatible mappings. Use schema versioning when consumers need it; avoid duplicate fields/events unless a bounded migration requires them. Document dual-read/dual-write costs and expiry. Never dual-write secrets.
3. Plan staged rollout, test fixtures and consumer verification; define measurable acceptance and abort conditions, owners and rollback steps. Use feature flags or reversible configuration where appropriate. Keep old consumers functional until migration completes.
4. For retention or audit changes, preserve mandated records and approvals. Do not delete or rewrite historical logs as a default migration step.
5. Validate rollback in safe environment when feasible; distinguish planned from executed. Do not claim deployment or change production without authorization.

Output: compatibility matrix, migration steps, rollback and evidence, scaled to impact.
