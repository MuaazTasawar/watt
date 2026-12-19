# Watt

> An energy brain for solar homes: it forecasts sun, usage and power cuts, then runs the battery to match.

## Overview

Homes with rooftop solar in Pakistan usually run on fixed inverter settings. They sell power cheaply at noon, buy it back at the evening peak, and find the battery empty when load-shedding starts.

Watt reads the inverter every few seconds and predicts the next 48 hours of solar output, household use and outages. It then plans the battery hour by hour to lower the expected cost, including the cost of sitting in the dark. With autopilot on, it carries that plan out, with safety limits enforced on the device itself.

The backend, forecasting, optimizer and device software are written in Go. The app is Flutter.

| Now | Plan | Forecast | Outages |
|---|---|---|---|
| ![Live energy flow](docs/screenshots/now.jpg) | ![Battery plan](docs/screenshots/plan.jpg) | ![Solar forecast](docs/screenshots/forecast.jpg) | ![Outage outlook](docs/screenshots/outages.jpg) |

**Status:** works end to end with the included inverter simulator. It has not been connected to a real inverter yet. Read [Safety and limits](#safety-and-limits) before you try.

## How it works

```
                    at home                                     in the cloud
┌──────────┐  Modbus  ┌────────────┐   signed MQTT   ┌───────────┐     ┌─────────────────────────────┐
│ Inverter │◄────────►│ Edge agent │◄───────────────►│ Mosquitto │◄───►│ API (Go)                    │
└──────────┘          │ (Go, Pi)   │                 └───────────┘     │  ingest → TimescaleDB       │
                      │ 24 h buffer│                                   │  solar + load forecast      │
                      │ safety +   │     ┌─────────────┐  REST + WS    │  outage prediction          │
                      │ watchdog   │     │ Flutter app │◄─────────────►│  battery optimizer          │
                      └────────────┘     └─────────────┘               └─────────────────────────────┘
```

### The models

| Question | Method |
|---|---|
| How much sun? | A physics model (sun position, panel tilt, cell temperature) driven by Open-Meteo irradiance, scaled by a correction learned from each home's own output. The correction has separate factors for low and high sun, so shading shows up. |
| How much will the home use? | Ridge regression on time of day, weekends, temperature, the same hour last week and the recent level. New homes start from a typical profile. |
| Will the power go out? | A hierarchical Beta-Binomial model by hour of the week, pooled over a neighbourhood of about 5 km. Live outages raise the near-term risk, which fades over the usual outage length. |
| What should the battery do? | Stochastic dynamic programming over the battery's charge level. Each hour weighs two branches, grid up and grid down, so the plan keeps a reserve sized to the outages it expects. |

Forecasts are checked against what happened: see `GET /homes/{id}/forecast/accuracy`.

### Design decisions

- **No data lost when things fail.** The edge agent buffers 24 hours of readings and deletes one only after the broker confirms it. The broker holds messages while the API restarts. Duplicate deliveries are ignored.
- **The device has the last word.** The edge agent checks every command's signature, age, power and charge limits. Commands expire, and an expired command returns the inverter to its normal mode, so a cloud outage can't leave a battery stuck charging.
- **Every home has its own key.** Telemetry and commands are signed with HMAC-SHA256.
- **Neighbourhood data stays anonymous.** Counts are hidden when fewer than three homes are in an area.
- **Stolen sessions are detected.** Refresh tokens work once. Using one twice ends the session.

## Features

- Live energy flow over WebSocket, with battery level and time remaining
- 48-hour solar and usage forecast with a likely range
- Hourly outage risk, automatic outage detection and one-tap reports
- A 24-hour battery plan in plain language, and autopilot to carry it out
- Savings priced with your own electricity rates
- New inverter models through a YAML register map, without code changes
- A realistic inverter simulator, so no hardware is needed for development

## Tech stack

| Layer | Technology |
|---|---|
| API, edge agent, simulator | Go 1.26, chi, pgx, gonum |
| App | Flutter, Riverpod, go_router, fl_chart |
| Database | PostgreSQL 16 with TimescaleDB |
| Device messaging | MQTT (Mosquitto), Modbus TCP |
| Weather | Open-Meteo (no API key) |
| Packaging | Docker Compose |

## Getting started

You need [Docker](https://docs.docker.com/get-docker/) and, for the app, [Flutter](https://docs.flutter.dev/get-started/install) 3.47 or newer. Go 1.26 is needed only to work on the backend.

### 1. Get the code and create your settings

```bash
git clone https://github.com/MuaazTasawar/watt.git
cd watt
```

Copy `.env.example` to `.env` and fill in `WATT_JWT_SECRET`. This does both.

Windows (PowerShell):

```powershell
$b = New-Object byte[] 32; [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($b); (Get-Content .env.example) -replace '^WATT_JWT_SECRET=$', ('WATT_JWT_SECRET=' + -join ($b | ForEach-Object { $_.ToString('x2') })) | Set-Content .env
```

macOS or Linux:

```bash
sed "s/^WATT_JWT_SECRET=$/WATT_JWT_SECRET=$(openssl rand -hex 32)/" .env.example > .env
```

### 2. Start the backend

```bash
docker compose up -d --build
```

The first start takes a few minutes. When `http://localhost:8080/readyz` answers `{"status":"ready"}`, it is running.

### 3. Run the app

```bash
cd app
flutter run -d chrome
```

The Android emulator works without changes. For a phone, use your computer's network address:

```bash
flutter run --dart-define=WATT_API_URL=http://192.168.1.20:8080
```

Create an account and add a home. The app then shows two lines, `WATT_EDGE_HOME_ID` and `WATT_EDGE_DEVICE_SECRET`. Put them in `.env`, replacing the empty ones.

### 4. Connect the simulated inverter

```bash
docker compose --profile demo up -d
```

Live readings appear in the app within a few seconds. The solar forecast uses real weather for your location. Usage and outage predictions improve as readings build up.

To stop everything, run `docker compose --profile demo down`. Your data stays in `.data/`.

## Connecting a real inverter

1. Read [Safety and limits](#safety-and-limits).
2. Copy `backend/configs/inverters/generic_hybrid.yaml` and fill in your inverter's Modbus addresses from its protocol document.
3. Build the agent for a 64-bit Raspberry Pi:

   ```bash
   docker build --platform linux/arm64 -f deploy/edge.Dockerfile -t watt-edge backend
   ```

4. Run it on the Pi with the `WATT_EDGE_*` and `WATT_MQTT_*` settings from `.env.example`. Set `WATT_MQTT_BIND=0.0.0.0` on the computer that runs the broker.
5. Leave autopilot off until the live readings match the inverter's own display.

## Safety and limits

- **Not tested on real hardware.** Wrong register addresses can write wrong values to an inverter. Check them against the manufacturer's document, and have a qualified electrician involved.
- **The development stack is not ready for the public internet.** Before exposing it:
  - put the API behind HTTPS
  - give Mosquitto passwords and TLS (`deploy/mosquitto/mosquitto.conf` allows anonymous access)
  - change the database password
  - encrypt the device keys stored in the database
- **The default tariff is an example.** Enter the rates from your own bill before trusting the savings figures.
- **Run one API instance.** Live updates reach only the instance that received them.

## Configuration

All settings are environment variables, listed with their defaults in [`.env.example`](.env.example). Under Docker Compose, the addresses between services are set for you.

| Variable | Purpose |
|---|---|
| `WATT_JWT_SECRET` | Signs logins. Required, at least 32 characters |
| `WATT_JWT_TTL` | How long an access token lasts (default 15 minutes) |
| `WATT_DATABASE_URL` | PostgreSQL connection |
| `WATT_MQTT_URL`, `_USERNAME`, `_PASSWORD` | Broker connection |
| `WATT_MQTT_BIND` | Address the Compose broker listens on (default: this computer only) |
| `WATT_MQTT_CLIENT_ID` | Fixed name for the API, so the broker can queue messages for it |
| `WATT_OPENMETEO_URL` | Weather service |
| `WATT_EDGE_HOME_ID`, `WATT_EDGE_DEVICE_SECRET` | Link an edge agent to a home. Shown once by the app |
| `WATT_EDGE_MODBUS_URL`, `WATT_EDGE_REGISTER_MAP` | The inverter's address and register map |
| `WATT_EDGE_POLL_INTERVAL` | How often to read the inverter (1 second to 1 minute) |
| `WATT_SIM_*` | Size and location of the simulated system |

## API

All paths start with `/api/v1`. Everything except `/auth` needs `Authorization: Bearer <token>`.

| Path | Methods | Purpose |
|---|---|---|
| `/auth/register`, `/login`, `/refresh`, `/logout` | POST | Accounts and sessions |
| `/me` | GET | The signed-in user |
| `/homes`, `/homes/{id}` | GET, POST, PUT, DELETE | Homes and their systems |
| `/homes/{id}/device-secret/rotate` | POST | Replace the device key |
| `/homes/{id}/live` | WebSocket | Live readings |
| `/homes/{id}/telemetry`, `/latest`, `/energy` | GET | Past readings and energy totals |
| `/homes/{id}/device` | GET | Edge agent status |
| `/homes/{id}/forecast`, `/refresh`, `/accuracy` | GET, POST | Solar and usage forecast |
| `/homes/{id}/outages`, `/forecast`, `/area`, `/report` | GET, POST | Outages |
| `/homes/{id}/settings` | GET, PUT | Electricity rates and autopilot |
| `/homes/{id}/plan`, `/plan/run` | GET, POST | Battery plan |
| `/homes/{id}/commands`, `/savings` | GET | Command history and savings |

`/healthz` and `/readyz` are for monitoring.

## Development

To run the backend outside Docker, start only the database and broker:

```bash
docker compose up -d db mqtt
cd backend
go run ./cmd/api
```

`go run ./cmd/simulator` and `go run ./cmd/edge` run the other two programs.

Run the tests:

```bash
cd backend && go test ./...
cd app && flutter analyze && flutter test
```

One backend test compares SQL and Go code and is skipped unless `WATT_TEST_DATABASE_URL` points to a running database.

### Project structure

```
watt/
├── app/                    Flutter app
│   ├── lib/core/           API client, theme, routing
│   ├── lib/features/       one folder per screen
│   └── test/
├── backend/
│   ├── cmd/                api · edge · simulator
│   ├── configs/inverters/  Modbus register maps
│   ├── migrations/         SQL, applied when the API starts
│   └── internal/
│       ├── auth · home     accounts, homes, device keys
│       ├── telemetry       ingest, storage, live stream
│       ├── forecast        solar and load models
│       ├── outage          detection and prediction
│       ├── optimizer       tariff and dynamic program
│       ├── plan            plans, commands, savings
│       └── edge · modbus   device agent
├── deploy/                 Dockerfiles, broker config
└── docker-compose.yml
```

## License

[MIT](LICENSE)
