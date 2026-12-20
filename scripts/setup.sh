#!/bin/sh
# Creates .env, or fills in what is missing. Values that are set are kept.
set -eu
cd "$(dirname "$0")/.."
[ -f .env ] || cp .env.example .env

for name in WATT_JWT_SECRET WATT_SECRETS_KEY WATT_DB_PASSWORD WATT_MQTT_API_PASSWORD WATT_MQTT_EDGE_PASSWORD; do
	grep -q "^$name=." .env && continue
	value=$(openssl rand -hex 32)
	if grep -q "^$name=" .env; then
		sed "s/^$name=.*/$name=$value/" .env >.env.tmp && mv .env.tmp .env
	else
		printf '%s=%s\n' "$name" "$value" >>.env
	fi
	echo "generated $name"
done
chmod 600 .env
echo ".env is ready. Back up WATT_SECRETS_KEY: without it, every device needs a new key."
