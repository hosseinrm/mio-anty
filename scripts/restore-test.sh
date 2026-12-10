#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
backup_file="$(scripts/backup.sh)"
gfilter_file="${backup_file%.dump}.global-filters.txt"
[[ -f "$gfilter_file" && -f "${gfilter_file}.sha256" ]] || { echo 'Global filter backup snapshot or checksum missing.' >&2; exit 1; }
python3 - "$gfilter_file" "${gfilter_file}.sha256" <<'PY'
import hashlib, pathlib, sys
target, manifest = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2])
expected = manifest.read_text().strip().split()[0]
h = hashlib.sha256()
with target.open("rb") as f:
    for chunk in iter(lambda: f.read(1024 * 1024), b""):
        h.update(chunk)
if h.hexdigest() != expected:
    sys.stderr.write("Global filter snapshot SHA-256 checksum mismatch.\n")
    sys.exit(1)
PY
restore_db="tgm_restore_drill_$(date -u +%Y%m%d%H%M%S)_$$"
created=false
cleanup() {
  if [[ "$created" == true ]]; then
    docker compose exec -T postgres dropdb --username postgres --if-exists --force "$restore_db"
  fi
}
trap cleanup EXIT
RESTORE_SKIP_LIVE_REDIS=1 scripts/restore.sh "$backup_file" "$restore_db" >/dev/null
created=true
source_count="$(docker compose exec -T postgres psql -U postgres -d tgm -Atc "SELECT count(*) FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema')")"
restore_count="$(docker compose exec -T postgres psql -U postgres -d "$restore_db" -Atc "SELECT count(*) FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog','information_schema')")"
[[ "$source_count" == "$restore_count" && "$source_count" -gt 0 ]]
source_migs="$(docker compose exec -T postgres psql -U postgres -d tgm -Atc "SELECT count(*) FROM tgm_migrations.schema_migrations")"
restore_migs="$(docker compose exec -T postgres psql -U postgres -d "$restore_db" -Atc "SELECT count(*) FROM tgm_migrations.schema_migrations")"
[[ "$source_migs" == "$restore_migs" && "$source_migs" -gt 0 ]]
# Verify least-privilege runtime role can connect and query restored tenant tables.
docker compose exec -T postgres psql -U tgm_app -d "$restore_db" -v ON_ERROR_STOP=1 -Atc "SELECT count(*) FROM platform.bot_accounts" >/dev/null
gfilter_verified="$(python3 - "$gfilter_file" <<'PY'
import pathlib, sys
raw = pathlib.Path(sys.argv[1]).read_bytes()
if not raw:
    sys.stderr.write("Global filter snapshot is empty.\n")
    sys.exit(1)
try:
    text = raw.decode("utf-8")
except UnicodeDecodeError as exc:
    sys.stderr.write(f"Global filter snapshot is not valid UTF-8: {exc}\n")
    sys.exit(1)
words = []
for lineno, line in enumerate(text.splitlines(), start=1):
    s = line.strip()
    if not s or s.startswith("#"):
        continue
    if len(s) > 256:
        sys.stderr.write(f"Global filter snapshot line {lineno} exceeds 256 characters.\n")
        sys.exit(1)
    words.append(s)
if not words:
    sys.stderr.write("Global filter snapshot contains no parseable words.\n")
    sys.exit(1)
print(len(set(words)))
PY
)"
printf 'Restore drill passed: %s tables, %s migrations, %s global filter words verified (live Redis untouched), tgm_app access verified on isolated database %s; backup retained at %s.\n' "$restore_count" "$restore_migs" "$gfilter_verified" "$restore_db" "$backup_file"

