# Checker implementation evidence

Implemented by checker module owner; lead integration acceptance remains separate.

## Files

- `internal/model/{model.go,text.go}` shared complete model, scope validation, SHA-256 policy seal, shared NFC/case folding and named permission vocabulary.
- `internal/checker/{registry.go,snapshot.go,classify.go,filter.go,engine.go}` static capability registry, immutable compiled snapshots, atomic monotonic registry, scoped permission checks, all source-defined locally detectable content types, stateful counter interface, Unicode filter matching, deterministic decisions.
- Unit/concurrency/fuzz seeds and benchmarks in `internal/checker/*_test.go`, model tests in `internal/model/model_test.go`.
- Command-source catalog `.engineering/command-catalog.json`: 261 exact listed command variants/contexts including gpid; 251 normalized unique strings. Duplicate context entries are intentional. Local simplified V1 IDs do not reuse legacy service implementation claims.

## Verified commands

- `go test ./internal/model ./internal/checker` — passed.
- `go test -race ./internal/model ./internal/checker` — passed after active-plan and allocation changes.
- `go test ./internal/checker -cover` — passed, 91.0% statements at this checkpoint.
- `go test ./internal/checker -run '^$' -bench . -benchmem -benchtime=250ms -count=1` — passed; raw output in checker-benchmarks.txt.
- `TGM_CHECKER_BASELINE=1 go test ./internal/checker -run '^TestMeasuredBaseline$' -v` — passed; 50,000 individually timed samples, raw output checker-percentiles.txt and machine-readable checker-benchmark.json.

## Measured selection

The normalizer/classifier, snapshot lookup, permissions, checker, filter, decision, complete and concurrent evaluation, and snapshot compilation/replacement are benchmarked. Snapshot lookup and permission evaluation allocate zero. A 59-byte clean ASCII message, six content locks and 100 filters used one 64-byte allocation. The recorded raw benchmark label `AC` refers to the compiled matcher wrapper, which selects normalized substring scans for <=128 patterns after the initial comparison showed the simpler scan faster at small counts; it uses Aho-Corasick beyond 128. Both routes preserve identical matching semantics and tests. The 1,000-filter trie outperformed linear contains in the measured synthetic workload.

The percentile baseline currently reports p50 4,391 ns, p95 6,343 ns, p99 11,173 ns, 217,234 evaluations/s, process CPU 0.231 seconds over 0.230 elapsed seconds, heap-in-use 4.63 MB, and runtime reserved memory 12.87 MB. These are local synthetic in-memory measurements, excluding durable intake, Redis counters, Telegram actions, network, queueing, and production traffic. Host workload varied during parallel implementation. No product SLO or capacity acceptance is claimed.

## Explicit limitations

- Unsupported detectors BADWORD, TABCHI, ADVERTISER, BIO remain disabled with source-based reasons; no fabricated detector exists.
- PIN, BOT, CMD, TMEDIA, GROUP are represented operational workflows handled outside synchronous content decision selection.
- Telegram admin status unknown for BotAdder yields explicit unavailable evaluation; it is not inferred from an internal role.
- Emoji scalar ranges cover documented common emoji, flags, keycaps, modifiers, ZWJ, custom entity metadata and dice. Exact future Unicode data coverage is an unresolved product/versioning decision; this is not an identity detector.
- Full external integration and release gates are lead-owned.

## Resident snapshot memory baseline

`TGM_CHECKER_BASELINE=1 go test ./internal/checker -run '^TestSnapshotMemoryBaseline$' -v` passed. Raw output is checker-memory.txt and parsed data checker-memory.json. Synthetic 100-member/100-filter policies retained approximately 6.48 MB at 100 groups and 32.17 MB at 500 groups after GC (about 64.3 KB per group at 500 groups). Compilation of 500 snapshots took 0.298 seconds in this measured run. This is data for capacity planning, not a production deployment claim.
