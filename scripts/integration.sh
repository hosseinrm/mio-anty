#!/usr/bin/env bash
# Runs synthetic tests against an isolated database and private Compose Redis.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
if [[ -n "${GO_MODULE_CACHE:-}" ]]; then
  module_cache="$GO_MODULE_CACHE"
elif command -v go >/dev/null 2>&1; then
  module_cache="$(go env GOMODCACHE)"
else
  module_cache="${GOPATH:-$HOME/go}/pkg/mod"
fi
build_cache="${GO_BUILD_CACHE:-$PWD/.engineering/local/go-build}"
[[ -d "$module_cache" ]] || { echo 'Set GO_MODULE_CACHE to a populated Go module cache (or run go mod download first).' >&2; exit 2; }
mkdir -p "$build_cache"
tmp="$(mktemp -d)"
chmod 700 "$tmp"
db="tgm_test_$(date -u +%Y%m%d%H%M%S)_$$"
created=false
cleanup() {
  local status=$?
  trap - EXIT
  if [[ "$created" == true ]] && ! docker compose exec -T postgres dropdb --username postgres --if-exists --force "$db"; then
    echo "Could not remove disposable test database $db; remove it when safe." >&2
    status=1
  fi
  rm -rf "$tmp"
  exit "$status"
}
trap cleanup EXIT
docker compose up -d --wait postgres redis
docker compose exec -T postgres createdb --username postgres --owner=tgm_migrator "$db"
created=true
docker compose exec -T postgres psql -U postgres -d postgres -v ON_ERROR_STOP=1 -c "REVOKE ALL ON DATABASE \"$db\" FROM PUBLIC; GRANT CONNECT ON DATABASE \"$db\" TO tgm_app, tgm_migrator; GRANT CREATE ON DATABASE \"$db\" TO tgm_migrator;" >/dev/null
config="$(docker compose config --format json)"
python3 - "$db" "$tmp" "$config" <<'PY'
import json, pathlib, sys, urllib.parse
name, dest, raw = sys.argv[1:]
cfg = json.loads(raw)
secret_dir = pathlib.Path(cfg['secrets']['database_url']['file']).parent
for secret in ('database_url', 'migration_database_url'):
    # Compose prunes unreferenced top-level secrets from resolved config.
    spec = cfg['secrets'].get(secret)
    path = pathlib.Path(spec['file']) if spec else secret_dir / secret
    source = path.read_text().strip()
    parsed = urllib.parse.urlsplit(source)
    pathlib.Path(dest, secret).write_text(urllib.parse.urlunsplit(parsed._replace(path='/' + name)))
pathlib.Path(dest, 'redis_password').write_bytes(pathlib.Path(cfg['secrets']['redis_password']['file']).read_bytes())
PY
network="$(printf '%s' "$config" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["networks"]["tgm-backend"]["name"])')"
docker run --rm --platform linux/amd64 --network "$network" \
  -v "$PWD:/src:ro" -v "$module_cache:/go/pkg/mod:ro" -v "$build_cache:/root/.cache/go-build" -v "$tmp:/test-secrets:ro" \
  -w /src -e GOTOOLCHAIN=local -e GOPROXY=off \
  -e TEST_DATABASE_URL_FILE=/test-secrets/database_url \
  -e TEST_MIGRATION_DATABASE_URL_FILE=/test-secrets/migration_database_url \
  -e TEST_REDIS_ADDR=redis:6379 -e TEST_REDIS_USER=tgm -e TEST_REDIS_PASSWORD_FILE=/test-secrets/redis_password \
  golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52 \
  go test -p 1 -count=1 -race ./...
printf 'Private-network integration tests passed with disposable database.\n'

