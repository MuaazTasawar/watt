# Production deployment

One Linux server, HTTPS only, with monitoring and daily backups. Read [Known limitations](../README.md#known-limitations--honest-caveats) first.

`scripts/smoke.sh` tests exactly this setup, with a local certificate. It has not been tried with a public domain yet.

## You need

- A server with Docker and Compose 2.24 or newer, and ports 80 and 443 open
- A domain that points to it

## Install

```bash
git clone https://github.com/MuaazTasawar/watt.git && cd watt
sh scripts/setup.sh                                         # creates .env with random secrets
sed -i 's/^WATT_DOMAIN=.*/WATT_DOMAIN=watt.example.com/' .env

alias watt='docker compose -f docker-compose.yml -f docker-compose.prod.yml'
watt up -d --build
watt ps                                                     # all healthy after a few minutes
curl https://watt.example.com/readyz
```

Copy `WATT_SECRETS_KEY` from `.env` to a safe place that is **not** where the backups go.

| Service | Reachable from |
|---|---|
| Caddy | The internet, ports 80 (redirects) and 443 |
| Prometheus | The server itself, port 9091. From your computer: `ssh -L 9091:localhost:9091 server` |
| API, broker, database, metrics | Only each other |

## Build the app

```bash
cd app
flutter build apk --release --dart-define=WATT_API_URL=https://watt.example.com
```

Sign it with [your own key](https://docs.flutter.dev/deployment/android#sign-the-app) before you give it to anyone; the project is set up with debug signing only.

## Connect a home

On the Raspberry Pi (64-bit), with the two lines the app shows:

```bash
docker run -d --name watt-edge --restart unless-stopped --network host \
  -e WATT_EDGE_HOME_ID=... \
  -e WATT_EDGE_DEVICE_SECRET=... \
  -e WATT_EDGE_MODBUS_URL=tcp://192.168.1.50:502 \
  -e WATT_EDGE_REGISTER_MAP=configs/inverters/generic_hybrid.yaml \
  -e WATT_MQTT_URL=wss://watt.example.com/mqtt \
  -e WATT_MQTT_USERNAME=watt-edge \
  -e WATT_MQTT_PASSWORD=...  \
  watt-edge
```

The password is `WATT_MQTT_EDGE_PASSWORD` from the server's `.env`. Build the image with
`docker build --platform linux/arm64 -f deploy/edge.Dockerfile -t watt-edge backend`.

## Backups

A dump is written to `./backups` at every start and then daily, and kept for 14 days. The `backup` container turns unhealthy when the newest is older than 26 hours. **Copy them to another machine**; a backup on the same disk does not survive the disk.

```bash
watt exec backup sh /scripts/backup.sh once       # one right now
```

Restoring always goes into a new database, so a mistake can't overwrite the live one:

```bash
watt exec backup ls /backups
watt exec backup sh /scripts/restore.sh /backups/watt-20261220T120000Z.dump watt_restored
watt exec db psql -U watt -d watt_restored -c 'SELECT count(*) FROM telemetry'   # look before you switch

watt stop api backup
watt exec db psql -U watt -d postgres -c 'ALTER DATABASE watt RENAME TO watt_broken' \
                                     -c 'ALTER DATABASE watt_restored RENAME TO watt'
watt restart db      # needed: renaming stops TimescaleDB's background compression
watt up -d
```

## Update

```bash
watt exec backup sh /scripts/backup.sh once
git pull
watt up -d --build
```

Migrations run by themselves. Devices keep their readings while the API restarts. There is no automatic way back: to undo a migration, restore the backup.

## Alerts

Prometheus evaluates [ten rules](prometheus/alerts.yml), shown at `http://localhost:9091/alerts`. To be notified, run [Alertmanager](https://prometheus.io/docs/alerting/latest/alertmanager/) and fill in the block at the end of `prometheus.yml`. Also watch `https://<domain>/readyz` from outside: a server that is down can't report itself.

## When something is wrong

| Symptom | Look at |
|---|---|
| No certificate | `watt logs caddy`. Does the domain point here? Are ports 80 and 443 open? |
| API not ready | `watt logs api`. It names every missing or wrong setting |
| A device stays offline | Its log. `not Authorized` means the broker password; `no receipt` means the API can't store or does not accept its key |
| `message rejected: invalid signature` | The device has an old key. Make a new one in the app under Settings |
| `cannot decrypt (wrong key or altered data)` | `WATT_SECRETS_KEY` changed. Put the old one back |
| `password authentication failed` | `WATT_DB_PASSWORD` changed after the first start. The database keeps the original |
