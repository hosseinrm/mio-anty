#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
migration_file="$(docker compose config --format json | python3 -c 'import json,sys; import pathlib; print(pathlib.Path(json.load(sys.stdin)["secrets"]["database_url"]["file"]).with_name("migration_database_url"))')"
[[ -f "$migration_file" ]] || { echo 'Missing migration secret; run scripts/init-secrets.py first.' >&2; exit 1; }
docker compose config --quiet
docker compose build app
docker compose up -d --wait postgres redis
docker compose run --rm --no-deps \
  -e MIGRATION_DATABASE_URL_FILE=/run/secrets/migration_database_url \
  -v "$migration_file:/run/secrets/migration_database_url:ro" app migrate
docker compose up -d --wait app
printf 'Local stack ready; webhook is bound to host loopback port %s.\n' "${APP_PORT:-8080}"
