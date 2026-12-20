#!/bin/sh
# restore.sh FILE DATABASE: restores a backup into a NEW database.
# It never writes to an existing one, so a mistake can't destroy live data.
set -eu
[ $# -eq 2 ] || { echo "usage: restore.sh /backups/watt-....dump new_database_name" >&2; exit 2; }
file=$1 target=$2
[ -r "$file" ] || { echo "cannot read $file" >&2; exit 1; }

run() { psql --quiet --no-psqlrc --set=ON_ERROR_STOP=1 --dbname="$target" --command="$1" >/dev/null; }

createdb --template=template0 "$target" # fails if it already exists
run 'CREATE EXTENSION IF NOT EXISTS timescaledb'
run 'SELECT timescaledb_pre_restore()'
pg_restore --exit-on-error --no-owner --dbname="$target" "$file"
run 'SELECT timescaledb_post_restore()'
run 'ANALYZE'
echo "restored $file into database $target"
