# Mandatory Linux AMD64 platform compatibility

The core contract is Linux/amd64 (Intel-compatible x86-64); default GOAMD64=v1 where supported. The deployment host's ISA, not the build machine, defines compatibility.

## Configure every relevant build path

Inspect Docker context/daemon, actual hardware/runner and builder platforms (not just workstation `uname -m`). Use explicit platform selection in the production build command, including Buildx where supported:

```sh
docker buildx build --platform linux/amd64 --load -t myapp:local .
```

Example only; adapt tags/context/Dockerfile and output mode to the project. Use --load for a supported local single-platform build; do not push without authorization. Verify effective platform if using a default driver, environment override, build scripts, Compose or CI. For new or repaired BuildKit production Dockerfiles, consider a fail-fast guard in a shell-capable build stage to reject accidental host-default builds rather than produce mismatched images:

```dockerfile
ARG TARGETOS
ARG TARGETARCH
RUN test "$TARGETOS/$TARGETARCH" = "linux/amd64"
```

Automatic target arguments must be redeclared within the stage. Use a compatible equivalent check in the existing CI/build script if the builder lacks these features; do not silently depend on unspecified defaults. Configure Compose's applicable service `platform: linux/amd64`; make build platform configuration consistent (including build.platforms if configured and supported). Do not silently use ARM, a mixed manifest, unresolved host-default build or incompatible artifact. Validate rendered configuration without disclosing secrets. Use implicit target platform in runtime FROM unless explicit selection is needed; don't hardcode an incompatible builder platform in a reusable Dockerfile.

For pure Go cross-compilation, use a compatible native builder stage (`FROM --platform=$BUILDPLATFORM ...` when appropriate), redeclare target build args in the stage and compile for `GOOS=linux GOARCH=amd64 GOAMD64=v1`; use TARGETOS/TARGETARCH with a validated fixed target if useful. Use correct main package path and actual version. Native compiler may run ARM only if cross-compile is supported; the final artifacts must never be ARM. For CGO, use a suitable linux/amd64 builder (native preferred; emulated possible for functional checks) or verified cross-toolchain with matching target sysroot, headers, libraries and linker. Do not disable CGO or use host-native .so files simply to make cross-build pass. See go-runtime-cgo.md. Check C/C++ compile flags and packaged dependencies for baseline CPU support; default v1 does not constrain native code. Do not use -march=native or higher ISA without verified user requirements and server compatibility.

## Gate: inspect exact deliverable

- Verify locally: `docker image inspect --format '{{.Os}}/{{.Architecture}} {{.Id}}' <tag-or-id>` must show linux/amd64. Image labels/tags and Dockerfile declarations alone are not proof. For an authorized registry artifact use its exact digest and inspect the manifest/index (e.g., buildx imagetools inspect); ensure the runnable manifest selects linux/amd64 and no unintended production architectures are published. Distinguish attestation metadata descriptors from runnable platforms.
- Inspect actual executable path from effective entrypoint/command, including wrapper-launched binaries. Obtain a copy from that **exact image**, not merely a host build: create a stopped temporary container, cp the binary out, remove only that container and its own anonymous volumes; no execution or shell required. Do not create it for a read-only audit unless permitted. `file`, `readelf -h/-l/-d`, and where available `go version -m` help establish ELF x86-64, target settings and dynamic ABI. A Linux image plus ELF machine alone does not establish complete runtime or CPU compatibility. Verify build metadata/settings and actual linked libs; validate every relevant executable/native helper, loader and .so, not only app main.
- Optional local helper: `python3 <skill-dir>/scripts/verify_target.py --image myapp:local --binary-path /app/app`. This checks inspected image OS/architecture and copies the specified executable from a never-started temporary container to validate ELF class/machine. Supply the actual executable path; the helper does not infer it. Or use `--elf <local-binary>` for binary-only evidence; it does not verify a container. Exit 0 means the stated structural checks passed, not native execution or full release readiness. Record results, Go build settings, linkage/dependencies, CI/Compose configuration and functional tests separately. Use native tools if Python/Docker is unavailable.
- Run smoke/integration tests on an actual compatible target or labeled emulator where appropriate. Verify architecture and relevant runtime assets before claiming release readiness. Test on representative native Intel hardware for performance; emulation results are not native results. If only emulation is available, record its limitations and do not extrapolate.

Fail the release gate on any known manifest, image, binary, dependency, OS/ISA or ABI mismatch; if required evidence is missing, label unverified and do not declare production-compatible. Never fix mismatch by changing target to arm64, adopting higher GOAMD64, copying incompatible libraries or silently changing business dependencies.
