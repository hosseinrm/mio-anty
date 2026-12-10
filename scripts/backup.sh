#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
umask 077
backup_dir="${BACKUP_DIR:-backups}"
mkdir -p "$backup_dir"
backup_file="$backup_dir/tgm-$(date -u +%Y%m%dT%H%M%SZ)-$$.dump"
gfilter_file="${backup_file%.dump}.global-filters.txt"
temporary="$(mktemp "$backup_dir/.backup.XXXXXX")"
gfilter_temporary="$(mktemp "$backup_dir/.gfilter.XXXXXX")"
trap 'rm -f "$temporary" "$gfilter_temporary"' EXIT
docker compose exec -T postgres pg_dump --username postgres --dbname tgm --format=custom > "$temporary"
[[ -s "$temporary" ]] || { echo 'PostgreSQL backup produced an empty file.' >&2; exit 1; }
docker compose exec -T postgres pg_restore --list < "$temporary" >/dev/null
docker compose exec -T app /app/tgm global-filter list > "$gfilter_temporary"
mv "$temporary" "$backup_file"
mv "$gfilter_temporary" "$gfilter_file"
python3 - "$backup_file" "$gfilter_file" <<'PY'
import hashlib, pathlib, sys
for arg in sys.argv[1:]:
    p = pathlib.Path(arg)
    h = hashlib.sha256()
    with p.open("rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            h.update(chunk)
    p.with_suffix(p.suffix + ".sha256").write_text(f"{h.hexdigest()}  {p.name}\n")
PY
printf '%s\n' "$backup_file"

