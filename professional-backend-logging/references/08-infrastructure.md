## DOCKER AND CONTAINER LOGGING

For containerized applications:

- Write application logs to stdout/stderr.
- Do not write application logs to container-local files by default.
- Keep the application independent of Docker logging drivers.
- Inspect the configured logging driver.
- Configure rotation and retention at the infrastructure layer.
- Validate collector compatibility with the chosen driver.
- Do not assume Docker's internal log files always use the same format.

When appropriate, use Docker's local logging driver or json-file with explicit rotation settings.

Do not expose Docker sockets unnecessarily.

Never mount the Docker socket into an application container merely for logging.

For Docker Compose, configure reasonable limits and restart behavior according to the actual deployment environment.

## LOG COLLECTION AND STORAGE

Use an external collector where appropriate.

Preferred stack when justified:

- Grafana Alloy.
- Grafana Loki.
- Grafana.
- OpenTelemetry Collector where required.

Validate the real collection pipeline.

Do not assume that JSON fields are automatically extracted or indexed.

For Loki:

- Use low-cardinality labels only.
- Suitable labels may include service name, environment, and carefully selected deployment attributes.
- Never use request_id, trace_id, user_id, session_id, arbitrary URLs, or unique error messages as indexed labels.
- Keep high-cardinality fields in the log body or suitable structured metadata.
- Avoid excessive label combinations.
- Validate actual LogQL queries.

For high-scale distributed deployments, consider buffering, retry policies, retention, storage costs, and ingestion limits.

Never promise lossless delivery without verifying the collector's persistence and retry configuration.

## Pipeline task
Inspect actual driver, collector source, permissions, format, rotation, retention, authentication, TLS and deployment limits. Verify driver/source compatibility rather than assuming access to Docker internal files. Prefer least privilege; a Docker socket is privileged even if mounted read-only. Check version-specific configuration with installed validators where available. Configure bounded retry/storage and independent monitoring of ingestion failures, queue pressure and dropped events. Validate labels and structured metadata support for the deployed Loki version. Query a synthetic correlation ID end-to-end and distinguish app emission, collection, ingestion and query verification. Provide safe migration and rollback; never deploy or restart production without authorization.
