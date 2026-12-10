#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

if [[ "${1:-}" == "--rollback" ]]; then
  [[ $# == 2 && -n "$2" ]] || { echo 'Usage: scripts/deploy.sh [--rollback COMPATIBLE_APP_IMAGE]' >&2; exit 2; }
  target_image="$2"
  docker image inspect "$target_image" >/dev/null 2>&1 || { echo "Rollback image not found locally: $target_image" >&2; exit 1; }
  docker compose config --quiet
  APP_IMAGE="$target_image" docker compose up -d --no-build --wait app
  printf 'Rolled back app to %s (schema-compatible application rollback only; verify /readyz and scripts/smoke.sh).\n' "$target_image"
  exit 0
fi

[[ $# == 0 ]] || { echo 'Usage: scripts/deploy.sh [--rollback COMPATIBLE_APP_IMAGE]' >&2; exit 2; }
docker compose config --quiet
config="$(docker compose config --format json)"
migration_file="$(python3 - "$config" <<'PY'
import json, pathlib, sys
cfg = json.loads(sys.argv[1])
# Compose omits top-level secrets that no service references, so resolve the
# migration credential as a sibling of the app's database_url secret file.
secret_dir = pathlib.Path(cfg["secrets"]["database_url"]["file"]).parent
migration = secret_dir / "migration_database_url"
missing = [name for name, spec in cfg.get("secrets", {}).items() if not pathlib.Path(spec["file"]).is_file()]
if not migration.is_file():
    missing.append("migration_database_url")
if missing:
    sys.stderr.write("Missing secret file(s): " + ", ".join(sorted(missing)) + "; run scripts/init-secrets.py first.\n")
    sys.exit(1)
print(migration)
PY
)"
port="$(printf '%s' "$config" | python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["app"]["ports"][0]["published"])')"
docker compose build app
docker compose up -d --wait postgres redis
docker compose run --rm --no-deps \
  -e MIGRATION_DATABASE_URL_FILE=/run/secrets/migration_database_url \
  -v "$migration_file:/run/secrets/migration_database_url:ro" app migrate
docker compose up -d --wait app
printf 'Local stack ready; webhook is bound to host loopback port %s.\n' "$port"

