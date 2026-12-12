#!/usr/bin/env bash
# Back up the Harbor database with pg_dump and keep the last 14 dumps.
set -euo pipefail

dest="${BACKUP_DIR:-/var/backups/harbor}"
keep=14
stamp="$(date +%Y%m%d-%H%M%S)"

mkdir -p "$dest"
pg_dump --format=custom --no-owner "$DATABASE_URL" >"$dest/harbor-$stamp.dump"

# Rotate: delete the oldest dumps beyond the retention count.
ls -1t "$dest"/harbor-*.dump | tail -n +$((keep + 1)) | xargs -r rm --
echo "backup written to $dest/harbor-$stamp.dump"
