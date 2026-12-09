#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
umask 077
backup_dir="${BACKUP_DIR:-backups}"
mkdir -p "$backup_dir"
backup_file="$backup_dir/tgm-$(date -u +%Y%m%dT%H%M%SZ)-$$.dump"
temporary="$(mktemp "$backup_dir/.backup.XXXXXX")"
trap 'rm -f "$temporary"' EXIT
docker compose exec -T postgres pg_dump --username postgres --dbname tgm --format=custom > "$temporary"
[[ -s "$temporary" ]]
mv "$temporary" "$backup_file"
printf '%s\n' "$backup_file"
