#!/usr/bin/env bash
set -euo pipefail

# Reusable PostgreSQL 17 backup & restore verification drill for LibreDesk escrow DB.
PGHOST="${PGHOST:-127.0.0.1}"
PGPORT="${PGPORT:-5432}"
PGUSER="${PGUSER:-libredesk}"
PGDATABASE="${PGDATABASE:-libredesk}"
DRILL_DB="${DRILL_DB:-libredesk_restore_drill}"
DUMP_PATH="${DUMP_PATH:-/tmp/libredesk_backup_drill_$(date +%Y%m%d_%H%M%S).dump}"

echo "[1/4] Dumping ${PGDATABASE}@${PGHOST}:${PGPORT} -> ${DUMP_PATH}"
pg_dump -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" -Fc -f "$DUMP_PATH" "$PGDATABASE"

echo "[2/4] Restoring into scratch database ${DRILL_DB}"
dropdb --if-exists -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" "$DRILL_DB"
createdb -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" "$DRILL_DB"
pg_restore -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" -d "$DRILL_DB" --no-owner "$DUMP_PATH"

echo "[3/4] Comparing core escrow & conversation row counts"
QUERY="SELECT (SELECT count(*) FROM conversations), (SELECT count(*) FROM conversation_participants), (SELECT count(*) FROM escrow_rooms), (SELECT count(*) FROM cs_staff_identities), (SELECT count(*) FROM conversation_messages);"
SRC=$(psql -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" -d "$PGDATABASE" -tA -c "$QUERY")
DST=$(psql -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" -d "$DRILL_DB" -tA -c "$QUERY")
echo "  Source:   $SRC"
echo "  Restored: $DST"

echo "[4/4] Cleaning up scratch database ${DRILL_DB}"
dropdb --if-exists -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" "$DRILL_DB"

if [ "$SRC" != "$DST" ]; then
  echo "ERROR: Row counts diverged during restore drill!" >&2
  exit 1
fi
echo "PASS: Backup & restore drill verified identically (dump retained at ${DUMP_PATH})."
