# Fair, reproducible benchmark methodology

Choose measurements tied to user goal and scope. Full image optimization should compare at least two feasible candidates when justified and tooling/authorization allows; small patches or audit may need only focused checks or no benchmark. Capture actual existing baseline where available; do not fabricate a missing baseline. Build/run only safe isolated fixtures; use approved local targets, synthetic payloads, bounded requests/time, cleanup of owned containers only. No production load, OOM tests, public exposures or global cache prune without authorization.

## Separate comparisons

- Base-only: same source, **same binary hash** and compatible runtime assets/config/platform; compare base differences under equivalent settings.
- Build-strategy: same source revision, tests and equivalent behavior, potentially different Go/toolchain/CGO/libc/compiler/linker settings; disclose differences and do not attribute results solely to base distro.
- Keep host/architecture (native Intel target vs emulation), Docker/runner version, OS/kernel, CPU, limits, dependencies/data, request mix, load generator/location, concurrency, duration, warm-up, logging and network controlled for fair comparisons. Note unavoidable differences. Do not combine emulated and native performance measurements or claim Intel performance under emulator.

Measure as applicable:
| Measure | Definition/controls |
|---|---|
| Image size | Exact image ID/digest/platform; clarify local logical/uncompressed, shared/reused layers, transfer/registry compressed size and units; not interchangeable. Use inspect/history/manifest evidence, not estimated sizes as actual. |
| Layer count/size | Distinguish filesystem layers from metadata history; inspect actual image; report shared vs unique if relevant. |
| Build time | Separate clean/dependency pull and cold cache from warm-cache rebuild; comparable cache state, network and builder. No global prune. Repeat controlled builds; distinguish total vs step durations. |
| Startup | Cold pull separately; time start to actual readiness from safe probe, not docker run -d returning. Separate container creation and application startup where meaningful. |
| Idle/loaded CPU/RAM | Comparable cgroups, sampling/window and definitions; report peak and variation, quota/throttle/OOM if applicable. |
| Throughput/latency | Correct successful operations/s, errors/timeouts and P50/P95/P99 with adequate sample counts, same inputs and duration/concurrency. Validate response/side effect correctness. |
| Limits | Safe isolated tests under selected CPU/memory bounds, error/latency/GC/OOM/recovery; no destructive tests on live workloads. |

Use existing tools or readily available permitted equivalents (docker inspect/history/stats, cgroup metrics, dive, hyperfine/custom clock, hey/wrk, protocol-specific load clients). Do not install tools without authorization or require a particular benchmark tool. For HTTP/gRPC/WebSocket/TCP/UDP/workers use protocol-appropriate successful exchanges/work units; omit P95/P99 when unavailable/unmeaningful and say why. Use preflight smoke and then representative concurrency, repeated iterations with sufficient warm-up and sample counts; report median/mean and range/variability with clear definitions (percentiles computed per-run or pooled as stated; never average percentiles without labeling). Monitor load-generator saturation, service errors, timeout and environment noise; avoid misinterpreting throughput improvements due to failed requests or skipped work.

Record exact commands, source/binary/image identity, environment, settings/durations/iterations, raw or summarized actual results, failed attempts and limitations. Compare percent change only with comparable measured baseline; don't imply statistical significance or production performance from narrow samples. Explicitly distinguish expected/estimated, observed measurements, design preference and untested. If tool/daemon/target unavailable, still deliver safe in-scope static findings/build preparation and mark each missing test NOT RUN; never invent a table.
