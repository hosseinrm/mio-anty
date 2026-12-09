#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
[[ $# == 2 ]] || { echo 'Usage: scripts/restore.sh BACKUP.dump NEW_DATABASE_NAME' >&2; exit 2; }
backup_file="$1"
restore_db="$2"
[[ -f "$backup_file" ]] || { echo 'Backup does not exist.' >&2; exit 2; }
[[ "$restore_db" =~ ^tgm_restore_[a-z0-9_]+$ ]] || { echo 'Destination must start with tgm_restore_ and contain lowercase letters, digits, underscores.' >&2; exit 2; }
if [[ -f "${backup_file}.sha256" ]]; then
  python3 - "$backup_file" "${backup_file}.sha256" <<'PY'
import hashlib, pathlib, sys
backup, manifest = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2])
expected = manifest.read_text().strip().split()[0]
h = hashlib.sha256()
with backup.open("rb") as f:
    for chunk in iter(lambda: f.read(1024 * 1024), b""):
        h.update(chunk)
if h.hexdigest() != expected:
    sys.stderr.write("Backup SHA-256 checksum mismatch.\n")
    sys.exit(1)
PY
fi
created=false
succeeded=false
cleanup() {
  local status=$?
  trap - EXIT
  if [[ "$created" == true && "$succeeded" != true ]]; then
    docker compose exec -T postgres dropdb --username postgres --if-exists --force "$restore_db" >/dev/null 2>&1 || true
  fi
  exit "$status"
}
trap cleanup EXIT
# createdb deliberately fails when the database exists. Existing databases are never replaced.
docker compose exec -T postgres createdb --username postgres --owner=tgm_migrator "$restore_db"
created=true
docker compose exec -T postgres psql -U postgres -d "$restore_db" -v ON_ERROR_STOP=1 -v db="$restore_db" <<'SQL' >/dev/null
REVOKE ALL ON DATABASE :"db" FROM PUBLIC;
GRANT CONNECT ON DATABASE :"db" TO tgm_app, tgm_migrator;
GRANT CREATE ON DATABASE :"db" TO tgm_migrator;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
SQL
docker compose exec -T postgres pg_restore --username postgres --role=tgm_migrator --dbname "$restore_db" --no-owner --exit-on-error < "$backup_file"
succeeded=true
printf 'Restored backup to %s. Update connection secret deliberately before switching an application.\n' "$restore_db"

