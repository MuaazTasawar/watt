# Configuration

Everything is an environment variable. `scripts/setup` writes them to `.env` from [`.env.example`](../.env.example) and fills in the secrets; values already set are kept. Docker Compose replaces the addresses between services by itself.

A program that is missing something, or finds a bad value, lists every problem and stops.

## API

| Variable | Default | Meaning |
|---|---|---|
| `WATT_JWT_SECRET` | required | Signs logins; 32 characters or more. Changing it signs everyone out within 15 minutes |
| `WATT_SECRETS_KEY` | required | Encrypts device keys in the database; 64 hexadecimal characters. **Changing it makes every device key unreadable** |
| `WATT_DATABASE_URL` | required | PostgreSQL with TimescaleDB |
| `WATT_HTTP_ADDR` | `:8080` | Listen address |
| `WATT_JWT_TTL` | `15m` | Lifetime of an access token |
| `WATT_METRICS_ADDR` | off | Address for Prometheus metrics. Keep it private |
| `WATT_TRUST_PROXY` | `false` | Take the client's address from `X-Forwarded-For`. Only when a proxy is the only way in |
| `WATT_OPENMETEO_URL` | Open-Meteo | Weather service |
| `WATT_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

## Broker (API and edge agent)

| Variable | Default | Meaning |
|---|---|---|
| `WATT_MQTT_URL` | `tcp://localhost:1883` | `tcp://`, `ssl://`, `ws://` or `wss://` |
| `WATT_MQTT_USERNAME`, `WATT_MQTT_PASSWORD` | empty | Login |
| `WATT_MQTT_CLIENT_ID` | from the host name | API only. Must stay the same across restarts and differ between instances |
| `WATT_MQTT_BIND` | `127.0.0.1` | Development Compose only: where the broker listens |

## Edge agent

| Variable | Default | Meaning |
|---|---|---|
| `WATT_EDGE_HOME_ID`, `WATT_EDGE_DEVICE_SECRET` | required | Shown once by the app |
| `WATT_EDGE_MODBUS_URL` | `tcp://localhost:5020` | The inverter |
| `WATT_EDGE_REGISTER_MAP` | `configs/inverters/generic_hybrid.yaml` | Its register map |
| `WATT_EDGE_POLL_INTERVAL` | `5s` | 1 second to 1 minute |

## Production Compose

| Variable | Default | Meaning |
|---|---|---|
| `WATT_DOMAIN` | required | Your domain |
| `WATT_DB_PASSWORD`, `WATT_MQTT_API_PASSWORD`, `WATT_MQTT_EDGE_PASSWORD` | created by setup | |
| `WATT_BACKUP_DIR`, `WATT_BACKUP_KEEP_DAYS` | `./backups`, `14` | |
| `WATT_HTTP_PORT`, `WATT_HTTPS_PORT`, `WATT_PROMETHEUS_PORT` | `80`, `443`, `9091` | |

## Simulator

`WATT_SIM_LISTEN`, `WATT_SIM_PV_KWP`, `WATT_SIM_BATTERY_KWH`, `WATT_SIM_LAT`, `WATT_SIM_LON`. The sun follows the real time of day at that place.

## App

Set at build time: `--dart-define=WATT_API_URL=https://watt.example.com`. Without it, the app uses this computer (from the Android emulator, the computer it runs on).
