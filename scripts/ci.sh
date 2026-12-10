#!/usr/bin/env bash
# Local CI entry point; no remote runners, publication or GitHub dependency.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
mode="${1:---core}"
[[ "$mode" == --core || "$mode" == --full ]] || { echo 'Usage: scripts/ci.sh [--core|--full]' >&2; exit 2; }
mapfile -t go_files < <(find cmd internal -type f -name '*.go' | sort)
[[ ${#go_files[@]} -gt 0 ]] || { echo 'no Go files found under cmd/ or internal/' >&2; exit 1; }
[[ -z "$(gofmt -l "${go_files[@]}")" ]] || { echo 'gofmt validation failed' >&2; exit 1; }
go mod verify
go mod tidy -diff
go vet ./...
go test ./...
go test -race ./...
docker compose config --quiet
compose_config="$(docker compose config --format json)"
python3 - "$compose_config" <<'PY'
import json, sys

cfg = json.loads(sys.argv[1])
services = cfg.get("services", {})
assert set(services) == {"app", "postgres", "redis"}, f"unexpected compose services: {sorted(services)}"
for name, svc in services.items():
    assert svc.get("platform") == "linux/amd64", f"{name}: platform must be linux/amd64"
    deploy_res = (svc.get("deploy") or {}).get("resources") or {}
    assert not deploy_res.get("limits"), f"{name}: V1 forbids Docker CPU/memory quotas"
    for forbidden in ("cpus", "mem_limit", "memswap_limit"):
        assert forbidden not in svc, f"{name}: V1 forbids {forbidden}"
for name in ("postgres", "redis"):
    assert not services[name].get("ports"), f"{name} must not publish host ports"
    assert "@sha256:" in services[name].get("image", ""), f"{name} image must be digest-pinned"
    assert set(services[name].get("networks", {})) == {"tgm-backend"}, f"{name} must join only tgm-backend"
app = services["app"]
assert app.get("read_only") is True, "app must use read_only root filesystem"
assert "ALL" in (app.get("cap_drop") or []), "app must drop ALL capabilities"
assert "no-new-privileges:true" in (app.get("security_opt") or []), "app must set no-new-privileges"
assert app.get("ports"), "app must bind loopback ingress port"
for binding in app["ports"]:
    assert binding.get("host_ip") == "127.0.0.1", f"app port must bind loopback only: {binding}"
assert cfg.get("networks", {}).get("tgm-backend", {}).get("internal") is True, "tgm-backend must be internal"
PY
if [[ "$mode" == --full ]]; then
  scanner="${GOVULNCHECK:-$PWD/.engineering/tools/govulncheck}"
  [[ -x "$scanner" ]] || { echo 'govulncheck unavailable; security gate NOT RUN.' >&2; exit 2; }
  "$scanner" ./...
  scripts/integration.sh
  docker compose build app
  image="$(docker compose config --format json | python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["app"]["image"])')"
  python3 professional-go-dockerization/scripts/verify_target.py --image "$image" --binary-path /app/tgm
  img_user="$(docker image inspect --format '{{.Config.User}}' "$image")"
  [[ -n "$img_user" && "$img_user" != "0" && "$img_user" != "0:0" && "$img_user" != "root" && "$img_user" != "root:root" ]] || {
    echo "app image must run as non-root user (got: '$img_user')" >&2
    exit 1
  }
  mkdir -p .engineering/evidence .engineering/local/trivy-cache
  archive="$(mktemp)"
  trap 'rm -f "$archive"' EXIT
  docker image save "$image" -o "$archive"
  scanner_image='aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36'
  secret_dir="$(docker compose config --format json | python3 -c 'import json,sys,pathlib; p=pathlib.Path(json.load(sys.stdin)["secrets"]["database_url"]["file"]).resolve().parent; root=pathlib.Path.cwd(); print("/src/"+str(p.relative_to(root)) if p.is_relative_to(root) else "/src/.secrets")')"
  [[ "$secret_dir" != /src/. ]] || { echo 'Secret directory must not be the project root.' >&2; exit 2; }
  docker run --rm --network none -v "$PWD/.engineering/local/trivy-cache:/root/.cache/trivy" -v "$PWD:/src:ro" -v "$PWD/.engineering/evidence:/reports" "$scanner_image" fs --skip-db-update --skip-files /src/.env --skip-dirs "$secret_dir" --skip-dirs /src/.engineering --severity HIGH,CRITICAL --scanners vuln,secret --exit-code 1 --format json -o /reports/trivy-source.json /src
  docker run --rm --network none -v "$PWD/.engineering/local/trivy-cache:/root/.cache/trivy" -v "$archive:/image.tar:ro" -v "$PWD/.engineering/evidence:/reports" "$scanner_image" image --skip-db-update --severity HIGH,CRITICAL --scanners vuln,secret --exit-code 1 --format json -o /reports/trivy-image.json --input /image.tar
fi
printf 'Local CI %s passed.\n' "$mode"

