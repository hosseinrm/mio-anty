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
[[ -s "$temporary" ]] || { echo 'PostgreSQL backup produced an empty file.' >&2; exit 1; }
docker compose exec -T postgres pg_restore --list < "$temporary" >/dev/null
mv "$temporary" "$backup_file"
python3 - "$backup_file" <<'PY'
import hashlib, pathlib, sys
p = pathlib.Path(sys.argv[1])
h = hashlib.sha256()
with p.open("rb") as f:
    for chunk in iter(lambda: f.read(1024 * 1024), b""):
        h.update(chunk)
p.with_suffix(p.suffix + ".sha256").write_text(f"{h.hexdigest()}  {p.name}\n")
PY
printf '%s\n' "$backup_file"

