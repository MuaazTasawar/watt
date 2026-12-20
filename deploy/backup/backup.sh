#!/bin/sh
# Dumps the database once a day and deletes dumps older than KEEP_DAYS.
# "backup.sh once" makes a single backup and exits.
set -eu

backup() {
	file="/backups/watt-$(date -u +%Y%m%dT%H%M%SZ).dump"
	# The final name appears only after the dump is complete and readable.
	pg_dump --format=custom --file="$file.partial" 2>/tmp/pg_dump.log || { cat /tmp/pg_dump.log >&2; return 1; }
	pg_restore --list "$file.partial" >/dev/null || return 1
	mv "$file.partial" "$file"
	echo "backup written: $file ($(du -h "$file" | cut -f1))"
	find /backups -name 'watt-*.dump' -mtime "+$KEEP_DAYS" -delete
	find /backups -name 'watt-*.partial' -mtime +1 -delete
}

if [ "${1:-}" = once ]; then
	backup
	exit
fi

trap 'exit 0' TERM INT
while :; do
	if backup; then pause=86400; else
		echo "backup FAILED, trying again in 10 minutes" >&2
		pause=600
	fi
	sleep "$pause" &
	wait $!
done
