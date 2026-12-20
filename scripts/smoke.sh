#!/usr/bin/env bash
# End-to-end test of the production stack, with a simulated home.
#
# Boots a throwaway copy over real TLS, checks security, then stops or kills
# each part in turn and verifies that not one reading is missing. Also makes a
# backup and restores it. Uses its own files, ports and volumes: an existing
# Watt installation is not touched.
#
#   scripts/smoke.sh           (Linux, macOS, or Git Bash on Windows)
set -euo pipefail
export MSYS_NO_PATHCONV=1 # Git Bash: leave container paths alone

repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
domain=watt.internal
passed=0 failed=0

dc() { docker compose -p watt-smoke -f docker-compose.yml -f docker-compose.prod.yml -f smoke.yml --profile demo "$@"; }
say() { printf '\n== %s\n' "$*"; }
ok() { passed=$((passed + 1)); printf '  ok    %s\n' "$*"; }
bad() { failed=$((failed + 1)); printf '  FAIL  %s\n' "$*"; }
check() { # check "what" expected actual
	if [ "$2" = "$3" ]; then ok "$1"; else bad "$1 (want '$2', got '$3')"; fi
}
wait_for() { # wait_for seconds "what" command...
	local end=$((SECONDS + $1)) what=$2
	shift 2
	until "$@" >/dev/null 2>&1; do
		if [ $SECONDS -ge $end ]; then bad "timed out: $what"; return 1; fi
		sleep 0.5
	done
}
cleanup() {
	status=$?
	if [ $status -ne 0 ] || [ $failed -ne 0 ]; then
		say "last log lines"
		dc logs --tail 25 api mqtt edge caddy backup 2>&1 | cut -c1-260 || true
	fi
	# On Linux the backups belong to root, so only a container can delete them.
	dc run --rm --no-deps -T --entrypoint sh backup -c 'rm -rf /backups/*' >/dev/null 2>&1 || true
	dc down --volumes --remove-orphans --timeout 5 >/dev/null 2>&1 || true
	# Leftover files must not turn a passing test into a failing one.
	cd / && rm -rf "$work" || echo "could not delete all of $work" >&2
}
trap cleanup EXIT

say "copy the repository and create secrets"
cd "$repo"
git ls-files -co --exclude-standard | grep -v -e '^app/' -e '^docs/' | while read -r f; do if [ -f "$f" ]; then echo "$f"; fi; done | tar -cf - -T - | tar -xf - -C "$work"
cd "$work"
sh scripts/setup.sh | tail -1
secret() { sed -n "s/^$1=//p" .env; }
{
	echo "WATT_HTTP_PORT=18080"
	echo "WATT_HTTPS_PORT=18443"
	echo "WATT_PROMETHEUS_PORT=19091"
} >>.env
sed "s/^WATT_DOMAIN=.*/WATT_DOMAIN=$domain/" .env >.env.tmp && mv .env.tmp .env
: >root.crt
cat >smoke.yml <<EOF
services:
  caddy:
    networks: { default: { aliases: [$domain] } }
  edge: # exactly as a device outside would connect: wss, password, verified certificate
    environment:
      WATT_MQTT_URL: wss://$domain/mqtt
      WATT_MQTT_USERNAME: watt-edge
      WATT_MQTT_PASSWORD: \${WATT_MQTT_EDGE_PASSWORD}
      SSL_CERT_FILE: /root.crt
    volumes: ["./root.crt:/root.crt:ro"]
EOF

say "build and start"
dc build --quiet
dc up -d --quiet-pull db mqtt api caddy backup prometheus 2>&1 | tail -1
wait_for 60 "Caddy's certificate" sh -c 'docker compose -p watt-smoke -f docker-compose.yml -f docker-compose.prod.yml -f smoke.yml exec -T caddy cat /data/caddy/pki/authorities/local/root.crt > root.crt && [ -s root.crt ]'

# The certificate is really verified: no -k anywhere.
req() { curl -s -m 20 --cacert root.crt --ssl-no-revoke --resolve "$domain:18443:127.0.0.1" "$@"; }
base=https://$domain:18443
# Not "-o /dev/null": Windows' curl can't write there.
code() { req -w '\n%{http_code}' "$@" | tail -n 1; }
# Reads all output before matching, so the sender never sees a closed pipe.
answers() { local text=$1; shift; case "$("$@" 2>/dev/null)" in *"$text"*) return 0 ;; *) return 1 ;; esac; }
is_ready() { [ "$(code $base/readyz)" = 200 ]; }
wait_for 240 "API ready over HTTPS" is_ready && ok "ready over verified HTTPS"
field() { sed -n "s/.*\"$1\":\"\\([^\"]*\\)\".*/\\1/p"; }
sql() { dc exec -T db psql -U watt -d "${2:-watt}" -tAc "$1" | tr -d '\r'; }

say "account, home, device"
json='Content-Type: application/json'
password=smoke-test-password
token=$(req -X POST $base/api/v1/auth/register -H "$json" -d "{\"email\":\"smoke@example.com\",\"password\":\"$password\",\"name\":\"Smoke\"}" | field access_token)
auth="Authorization: Bearer $token"
home=$(req -X POST $base/api/v1/homes -H "$auth" -H "$json" -d '{"name":"Smoke","lat":31.52,"lon":74.36,"pv_kwp":5,"battery_kwh":10,"battery_max_charge_kw":5,"battery_max_discharge_kw":5,"inverter_max_kw":6}')
id=$(echo "$home" | sed -n 's/^{"id":"\([^"]*\)".*/\1/p')
api=$base/api/v1/homes/$id
export WATT_EDGE_HOME_ID=$id
WATT_EDGE_DEVICE_SECRET=$(echo "$home" | field device_secret)
export WATT_EDGE_DEVICE_SECRET
dc up -d --no-deps simulator edge 2>&1 | tail -1
readings() { sql "SELECT count(*) FROM telemetry"; }
has_reading() { [ "$(readings)" -ge 1 ]; }
wait_for 60 "first reading" has_reading && ok "device connected over wss and sent a reading"
start=$(sql "SELECT min(ts) FROM telemetry")

say "security"
check "HTTP redirects to HTTPS" 308 "$(curl -s -o /dev/null -w '%{http_code}' -H "Host: $domain" http://127.0.0.1:18080/)"
for p in "api 8080" "api 9090" "db 5432" "mqtt 1883" "mqtt 9001"; do
	# shellcheck disable=SC2086 # two words on purpose
	published=$(dc port $p 2>/dev/null | grep -v ':0$' || true)
	if [ -z "$published" ]; then ok "not reachable from outside: $p"; else bad "published: $p"; fi
done
check "metrics are not public" 404 "$(code $base/metrics)"
check "token in a normal URL is refused" 401 "$(code "$base/api/v1/me?access_token=$token")"
check "token in the header works" 200 "$(code $base/api/v1/me -H "$auth")"
check "device key is encrypted in the database" 61 "$(sql "SELECT octet_length(device_secret) FROM homes")"

edge_pw=$(secret WATT_MQTT_EDGE_PASSWORD)
pub() { local body=$1; shift; dc exec -T mqtt mosquitto_pub -V 5 -q 1 -m "$body" "$@" 2>&1 || true; }
topic=watt/v1/homes/$id/telemetry
case "$(pub x -t "$topic")" in *"ot authori"*) ok "broker refuses anonymous clients" ;; *) bad "broker accepted an anonymous client" ;; esac
case "$(pub x -u watt-edge -P wrong -t "$topic")" in *"ot authori"*) ok "broker refuses a wrong password" ;; *) bad "broker accepted a wrong password" ;; esac
case "$(pub x -u watt-edge -P "$edge_pw" -i another-home -t "$topic")" in *"ot authori"*) ok "a device can't publish for another home" ;; *) bad "a device published for another home" ;; esac
metric() { dc exec -T prometheus wget -qO- http://api:9090/metrics | sed -n "s/^$1 //p" | tr -d '\r'; }
before=$(readings)
pub '{"v":1,"body":{},"sig":"00"}' -u watt-edge -P "$edge_pw" -i "$id" -t "$topic" >/dev/null
rejected() { [ "$(metric 'watt_ingest_messages_total{kind="telemetry",result="rejected"}')" -ge 1 ]; }
wait_for 15 "forged reading rejected" rejected && ok "a reading with a forged signature is rejected"

say "autopilot"
code -X PUT "$api/settings" -H "$auth" -H "$json" -d '{"autopilot":true}' >/dev/null
applied() { answers '"status":"applied"' req "$api/commands?limit=1" -H "$auth"; }
wait_for 30 "command confirmed" applied && ok "command signed, sent, applied and confirmed"

say "break things while the device keeps reading every 5 seconds"
fresh() { [ "$(sql "SELECT count(*) FROM telemetry WHERE ts > now() - interval '8 seconds'" 2>/dev/null)" -ge 1 ]; }
outage() { # outage stop|kill "what" service...
	local how=$1 what=$2
	shift 2
	dc "$how" "$@" >/dev/null 2>&1
	sleep 20 # the outage itself
	dc start "$@" >/dev/null 2>&1
	wait_for 120 "recovery after: $what" is_ready || return 0
	wait_for 120 "readings after: $what" fresh && ok "recovered: $what"
}
outage stop "database stopped for 20 s" db
outage kill "API killed (kill -9) for 20 s" api
outage kill "broker killed (kill -9) for 20 s" mqtt
outage kill "database, broker and API killed together for 20 s" db mqtt api
gap() { sql "SELECT coalesce(max(extract(epoch FROM d)), 0)::numeric(8,1) FROM (SELECT ts - lag(ts) OVER (ORDER BY ts) AS d FROM telemetry WHERE ts >= '$start') x"; }
no_gap() { awk -v g="$(gap)" 'BEGIN { exit !(g > 0 && g < 7) }'; }
if wait_for 60 "backlog uploaded without a gap" no_gap; then
	ok "no reading lost: $(readings) stored, longest gap $(gap) s at a 5 s interval"
else
	bad "longest gap is $(gap) s"
fi

say "backup and restore"
dc exec -T backup sh /scripts/backup.sh once | sed 's/^/  /'
file=$(dc exec -T backup sh -c 'ls -t /backups/*.dump | head -1' | tr -d '\r')
dc exec -T backup sh /scripts/restore.sh "$file" watt_restored >/dev/null
check "restored homes" "$(sql 'SELECT count(*) FROM homes')" "$(sql 'SELECT count(*) FROM homes' watt_restored)"
n=$(sql 'SELECT count(*) FROM telemetry' watt_restored)
if [ "$n" -ge "$before" ]; then ok "restored $n readings"; else bad "restored only $n readings"; fi
check "restored database accepts new data" 1 "$(sql "WITH i AS (INSERT INTO telemetry SELECT id, now(), 0, 0, 0, 0, 0, 0, 0, true FROM homes LIMIT 1 RETURNING 1) SELECT count(*) FROM i" watt_restored)"
if dc exec -T backup sh /scripts/restore.sh "$file" watt >/dev/null 2>&1; then bad "restore overwrote the live database"; else ok "restore refuses to overwrite the live database"; fi

say "monitoring"
prom() { curl -s -m 10 -G http://127.0.0.1:19091/api/v1/query --data-urlencode "query=$1"; }
up() { answers '"1"]' prom 'up{job="watt-api"}'; }
wait_for 60 "Prometheus scraping" up && ok "Prometheus reads the API's metrics"
if [ "$(metric 'watt_ingest_messages_total{kind="telemetry",result="stored"}')" -ge 1 ]; then ok "ingest metrics are counted"; else bad "ingest metrics missing"; fi

say "login rate limit with a forged client address"
limited=0
for i in $(seq 25); do
	if [ "$(code -X POST $base/api/v1/auth/login -H "$json" -H "X-Forwarded-For: 10.0.0.$i" -d '{"email":"smoke@example.com","password":"wrong-password"}')" = 429 ]; then limited=$((limited + 1)); fi
done
if [ $limited -ge 5 ]; then ok "$limited of 25 rapid attempts refused"; else bad "only $limited of 25 rapid attempts refused"; fi

printf '\n%s passed, %s failed\n' "$passed" "$failed"
[ $failed -eq 0 ]
