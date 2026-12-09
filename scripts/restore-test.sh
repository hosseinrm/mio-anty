#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
backup_file="$(scripts/backup.sh)"
restore_db="tgm_restore_drill_$(date -u +%Y%m%d%H%M%S)_$$"
created=false
cleanup() { if [[ "$created" == true ]]; then docker compose exec -T postgres dropdb --username postgres "$restore_db"; fi; }
trap cleanup EXIT
# Record ownership of this exact disposable DB before invoking the restore path.
docker compose exec -T postgres createdb --username postgres --owner=tgm_migrator "$restore_db"
created=true
docker compose exec -T postgres pg_restore --username postgres --role=tgm_migrator --dbname "$restore_db" --no-owner --exit-on-error < "$backup_file"
source_count="$(docker compose exec -T postgres psql -U postgres -d tgm -Atc "SELECT count(*) FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema')")"
restore_count="$(docker compose exec -T postgres psql -U postgres -d "$restore_db" -Atc "SELECT count(*) FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema')")"
[[ "$source_count" == "$restore_count" && "$source_count" -gt 0 ]]
printf 'Restore drill passed: %s tables, isolated database %s; backup retained at %s.\n' "$restore_count" "$restore_db" "$backup_file"
