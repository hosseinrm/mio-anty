## PERFORMANCE AND RESOURCE EFFICIENCY

Logging must not become a performance bottleneck.

Requirements:

- Use an efficient structured logging implementation.
- Avoid expensive serialization when a level is disabled.
- Avoid unnecessary allocations on hot paths.
- Avoid huge payload serialization.
- Avoid logging inside high-frequency loops without justification.
- Use sampling and rate limiting where appropriate.
- Avoid blocking application requests on remote log storage.
- Define buffering and backpressure behavior.
- Handle collector unavailability gracefully.
- Avoid unbounded in-memory queues.
- Benchmark logging overhead for latency-sensitive systems.

Do not sacrifice important error visibility through indiscriminate sampling.

Never claim zero overhead.

Measure performance where necessary.

## Failure policy task
Define explicit bounded queue size, enqueue timeout, retry budget/backoff with jitter, persistence limits, overflow behavior, recovery and shutdown drain deadline at each applicable pipeline stage. Choose synchronous or asynchronous delivery based on measured requirements; never block indefinitely. For routine application logs, prefer bounded degradation over unbounded memory or request stalls; protect important events where supported, count losses by bounded category and expose independent health/metrics. Avoid recursively logging logger failures. Rate-limit a minimal safe stderr fallback if viable. For disk full, collector outage, storage rejection, process crash and shutdown, document actual guarantees and what may be lost. Test simulated failures in a safe environment; never induce production outages. Account for at-least-once duplicates if relevant. Audit guarantees are governed by the separate security module. Measure representative throughput, allocations and latency against baseline when warranted; otherwise explicitly mark performance unmeasured. Do not add a custom queue when existing infrastructure meets requirements.
