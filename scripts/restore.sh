#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
[[ $# == 2 ]] || { echo 'Usage: scripts/restore.sh BACKUP.dump NEW_DATABASE_NAME' >&2; exit 2; }
backup_file="$1"
restore_db="$2"
[[ -f "$backup_file" ]] || { echo 'Backup does not exist.' >&2; exit 2; }
[[ "$restore_db" =~ ^tgm_restore_[a-z0-9_]+$ ]] || { echo 'Destination must start with tgm_restore_ and contain lowercase letters, digits, underscores.' >&2; exit 2; }
# createdb deliberately fails when the database exists. Existing databases are never replaced.
docker compose exec -T postgres createdb --username postgres --owner=tgm_migrator "$restore_db"
docker compose exec -T postgres pg_restore --username postgres --role=tgm_migrator --dbname "$restore_db" --no-owner --exit-on-error < "$backup_file"
printf 'Restored backup to %s. Update connection secret deliberately before switching an application.\n' "$restore_db"
