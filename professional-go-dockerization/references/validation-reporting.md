# Acceptance tests, evidence and reporting

Select checks in advance according to mode and risks; complete applicable checks actually possible with authorized environment. Audits/designs cite observed source/config/evidence and recommended tests, not pretend all implementation done. For implementation and optimization run scoped build/tests/validation, inspect true emitted artifacts, fix in-scope failures and rerun. Use safe fixtures, redact secrets and record actual tool versions, commands, exit status/results and exact artifact identity. Build success is not proof of runtime, architecture, ABI, security or performance.

| Gate | Evidence examples (where applicable) |
|---|---|
| Platform (mandatory) | Actual linux/amd64 image inspect/manifest, exact image executable ELF x86-64, go build settings (Linux/amd64/default v1), native ABI and CPU flags, target consistency in Compose/CI/commands. Mismatch blocks release; missing required evidence unverified. Record emulated vs native. |
| Go and build | Correct package, Go version/toolchain/tags/CGO, dependencies, actual build, build context/ignored files, reproducibility controls, go test and relevant static checks; preserve source and existing contracts. |
| Image contents | Confirm target base/digest/size/layers/assets/user/entrypoint, needed native interpreter/libs and permissions; no unwanted source/toolchain/credentials. |
| Runtime function | Run selected image in safe environment; correct service/DB/dependency/TLS/DNS/timezone/files/args/port/worker operations as applicable, real readiness, graceful SIGTERM, restart, persistent/writable paths and non-root behavior. |
| Security | Effective privileges/readonly/mounts/config where applicable, source/config/target-image dependency and secret scans, Go vulnerabilities, SBOM/provenance/support if required. Report tool/DB/coverage/exception. |
| Optimization | Comparable baseline and repeated measurements, source/binary/build strategy, target hardware, workload/logging/limits/cache conditions, actual size, layer/build/startup/resource/throughput/latency/error metrics as applicable. |
| Migration | Consumer contract preserved or explicit migration, staged test and rollback plan/exercised state; no unrelated edits or deployment. |

Check final diff and exact candidate. If Docker, target hardware, scanner, service/dependencies or permissions unavailable, do feasible static checks/build/tests and mark missing evidence explicitly NOT RUN; do not simulate passing a Docker build. Local test != native test != production readiness. Separate FAIL (observed failure), NOT RUN (not attempted/unavailable), PASS (observed scope), N/A (not relevant). For changed code/artifacts distinguish implemented-but-unverified and verified. Never report production-ready if mandatory platform/function/security criteria are missing or failing; explain scope and actual residual risk. Preserve user files/volumes; clean only owned isolated test artifacts.

## User deliverable

Proportional to scope: Audit findings by priority with path/evidence, impact, recommended fix/criteria. Patch lists minimal changes and focused checks. Broad implementation provides actual files (Dockerfile, .dockerignore, Compose/CI/scripts if necessary), architecture/CGO/base decisions, rejected candidates and why, build and runtime commands, security results including limitations, measured comparison and rollout/rollback where applicable.

For comparison use this table or relevant subset:

| Metric | Baseline | Selected | Alternative |
|---|---|---|---|
| Target architecture / binary / CGO | | | |
| Image size (defined units) / layers | | | |
| Build time cold/warm | | | |
| Startup to readiness | | | |
| Idle / loaded RAM & peak | | | |
| Idle / loaded CPU & throttling | | | |
| Correct throughput & error rate | | | |
| P95 / P99 latency | | | |
| Security findings / coverage | | | |

Populate cells with actual observations or NOT RUN/N/A/unavailable plus reason; no placeholder numbers, fabricated CVEs or unverifiable optimization. State environment, repeated trials and units/variability, and distinguish base-only vs full build-strategy comparison. Explain selected option, measured benefits/remaining tradeoffs, tests passed/failed/not-run, unresolved blockers, steps for actual target environment, and limitations. Do not require all metrics for a narrow patch or unrelated workload. Record the platform gate independently; a tiny image with wrong architecture is a failure.
