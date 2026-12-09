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
  command -v govulncheck >/dev/null || { echo 'Required govulncheck unavailable; security gate NOT RUN.' >&2; exit 2; }
  command -v trivy >/dev/null || { echo 'Required trivy unavailable; image gate NOT RUN.' >&2; exit 2; }
  govulncheck ./...
  scripts/integration.sh
  docker compose build app
  python3 professional-go-dockerization/scripts/verify_target.py --image "${APP_IMAGE:-tgm-v1:local}" --binary-path /app/tgm
  trivy image --exit-code 1 --severity HIGH,CRITICAL --scanners vuln,secret "${APP_IMAGE:-tgm-v1:local}"
fi
printf 'Local CI %s passed.\n' "$mode"
