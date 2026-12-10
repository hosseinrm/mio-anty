#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
backup_file="$(scripts/backup.sh)"
restore_db="tgm_restore_drill_$(date -u +%Y%m%d%H%M%S)_$$"
created=false
cleanup() {
  if [[ "$created" == true ]]; then
    docker compose exec -T postgres dropdb --username postgres --if-exists --force "$restore_db"
  fi
}
trap cleanup EXIT
scripts/restore.sh "$backup_file" "$restore_db" >/dev/null
created=true
source_count="$(docker compose exec -T postgres psql -U postgres -d tgm -Atc "SELECT count(*) FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema')")"
restore_count="$(docker compose exec -T postgres psql -U postgres -d "$restore_db" -Atc "SELECT count(*) FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema')")"
[[ "$source_count" == "$restore_count" && "$source_count" -gt 0 ]]
source_migs="$(docker compose exec -T postgres psql -U postgres -d tgm -Atc "SELECT count(*) FROM tgm_migrations.schema_migrations")"
restore_migs="$(docker compose exec -T postgres psql -U postgres -d "$restore_db" -Atc "SELECT count(*) FROM tgm_migrations.schema_migrations")"
[[ "$source_migs" == "$restore_migs" && "$source_migs" -gt 0 ]]
# Verify least-privilege runtime role can connect and query restored tenant tables.
docker compose exec -T postgres psql -U tgm_app -d "$restore_db" -v ON_ERROR_STOP=1 -Atc "SELECT count(*) FROM platform.bot_accounts" >/dev/null
printf 'Restore drill passed: %s tables, %s migrations, tgm_app access verified on isolated database %s; backup retained at %s.\n' "$restore_count" "$restore_migs" "$restore_db" "$backup_file"

