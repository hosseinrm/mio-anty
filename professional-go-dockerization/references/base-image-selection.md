# Select build and runtime images

First identify actual target toolchain/ABI/native libs, TLS, DNS, timezone, users, writable paths, external programs and operational debug requirements. Exclude incompatible, unsupported, untrusted or unavailable candidates before comparing size. Evaluate maintained versions/platform manifests at time of use; verify exact tag/digest and AMD64 support rather than hardcoding an aging Debian release. Builder and runtime have different purposes; builder may be larger.

| Candidate (illustrative) | Consider when | Constraints to verify |
|---|---|---|
| scratch | True static executable with minimal assets and strict runtime requirements understood | No default shell, CA/zone/user DB or other files; supply only required assets; explicit numeric non-root, directories/permissions and an operable debugging/health strategy |
| distroless/static | Static runtime with baseline system assets | Actual version's contents, target tags, no shell/package manager; check CA/timezone/users and custom files |
| distroless/base or base-nossl | Compatible libc or related system libs required | Check glibc version/loader and exact library set; do not assume all dependencies or SSL exist |
| distroless/cc | Compatible C/C++ library needs | Inspect actual included libraries and compatible ABI, add only necessary extras |
| Alpine | Pure Go or intentionally musl-compatible target build | Validate actual libc, loader, DNS/user behavior, native packages and debugging needs |
| Debian slim or other maintained glibc image | Native packages or operational tooling needed | Pin/patch packages appropriately; limit extra contents; verify libc compatibility |
| Other maintained minimal image | Project/organizational fit | Verify provenance, maintenance, licensing, platform, ABI and operational support |

Use actual versions and official documentation; verify image composition locally if possible. Do not equate OS package count, absence of shell, or small size with guaranteed security. Distinguish image vulnerability visibility/coverage from real exposure. Avoid replacing a working distro solely for size unless benefit is justified. Avoid unnecessary runtime packages, but retain required diagnostics/health strategy (external probe/debug image as appropriate). Assess ease of updates, SBOM, support timelines, signed/trusted origins, operational response, required policy, latent ABI mismatch and native CPU requirements.

Compare viable candidates qualitatively first (compatibility hard gate, security, operational cost, maintainability, debugging, expected bytes and runtime constraints). For a full optimization, if safe and useful build/measure at least two genuinely viable variants, or report why not. Same-binary comparisons isolate base effect only when truly compatible; compare separate glibc/musl/CGO build strategies with same source, equivalent behavior and explicitly differing build flags. Measure exact artifact size, layer data, build/runtime evidence as applicable using benchmark-methodology.md. Do not claim an image is fastest based on base size, guess exact MB, or fabricate rankings.
