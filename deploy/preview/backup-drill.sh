#!/usr/bin/env bash
set -euo pipefail
umask 077

# Compare five business table counts against the same PostgreSQL MVCC snapshot as pg_dump.
export PGHOST="${PGHOST:-127.0.0.1}" PGPORT="${PGPORT:-5432}"
export PGUSER="${PGUSER:-libredesk}" PGDATABASE="${PGDATABASE:-libredesk}"
DRILL_DB="${DRILL_DB:-libredesk_restore_drill_$$}"
export DUMP_PATH="${DUMP_PATH:-/tmp/libredesk_backup_drill_$(date +%Y%m%d_%H%M%S)_$$.dump}"
[[ "$DRILL_DB" =~ ^[a-zA-Z_][a-zA-Z0-9_]{0,62}$ && "$DRILL_DB" != "$PGDATABASE" ]] || {
  echo "Choose a distinct scratch database name." >&2
  exit 1
}
QUERY="SELECT (SELECT count(*) FROM conversations), (SELECT count(*) FROM conversation_participants), (SELECT count(*) FROM escrow_rooms), (SELECT count(*) FROM cs_staff_identities), (SELECT count(*) FROM conversation_messages);"

echo "[1/4] Dumping $PGDATABASE to $DUMP_PATH"
# Keep the exporting transaction open until pg_dump has finished.
SRC=$(psql -XqAt -v ON_ERROR_STOP=1 -v counts="$QUERY" -d "$PGDATABASE" <<'SQL'
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SELECT pg_export_snapshot() AS snap \gset
\setenv DRILL_SNAPSHOT :snap
:counts
\! pg_dump --snapshot="$DRILL_SNAPSHOT" -Fc -f "$DUMP_PATH" "$PGDATABASE"
\if :SHELL_ERROR
  SELECT 1/0;
\endif
COMMIT;
SQL
)

echo "[2/4] Restoring into a new scratch database $DRILL_DB"
# Never remove a database we did not create.
createdb --maintenance-db="$PGDATABASE" "$DRILL_DB"
trap 'dropdb --maintenance-db="$PGDATABASE" "$DRILL_DB"' EXIT
pg_restore --exit-on-error -d "$DRILL_DB" --no-owner "$DUMP_PATH"

echo "[3/4] Comparing core escrow and conversation row counts"
DST=$(psql -XqAt -v ON_ERROR_STOP=1 -d "$DRILL_DB" -c "$QUERY")
echo "  Snapshot: $SRC"
echo "  Restored: $DST"
if [[ -z "$SRC" || "$SRC" != "$DST" ]]; then
  echo "ERROR: Restored row counts differ from the backup snapshot." >&2
  exit 1
fi
echo "[4/4] PASS. Counts match. Cleaning up $DRILL_DB on exit."
