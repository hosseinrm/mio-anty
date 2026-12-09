#!/usr/bin/env bash
# Local CI entry point; no remote runners, publication or GitHub dependency.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
mode="${1:---core}"
[[ "$mode" == --core || "$mode" == --full ]] || { echo 'Usage: scripts/ci.sh [--core|--full]' >&2; exit 2; }
mapfile -t go_files < <(rg --files -g '*.go' -g '!professional-*')
[[ ${#go_files[@]} -gt 0 ]]
[[ -z "$(gofmt -l "${go_files[@]}")" ]] || { echo 'gofmt validation failed' >&2; exit 1; }
go mod verify
go mod tidy -diff
go vet ./...
go test ./...
go test -race ./...
docker compose config --quiet
if [[ "$mode" == --full ]]; then
  scanner="${GOVULNCHECK:-$PWD/.engineering/tools/govulncheck}"
  [[ -x "$scanner" ]] || { echo 'govulncheck unavailable; security gate NOT RUN.' >&2; exit 2; }
  "$scanner" ./...
  scripts/integration.sh
  docker compose build app
  image="$(docker compose config --format json | python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["app"]["image"])')"
  python3 professional-go-dockerization/scripts/verify_target.py --image "$image" --binary-path /app/tgm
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
