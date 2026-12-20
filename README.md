<div align="center">

# ⚡ Watt

**An energy brain for solar homes, written in Go and Flutter.**

Watt reads a home's inverter every five seconds, forecasts sun, usage and power cuts, and runs the battery to match, with safety limits enforced on the device itself.

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![Flutter](https://img.shields.io/badge/Flutter-3.47-02569B?logo=flutter&logoColor=white)
![TimescaleDB](https://img.shields.io/badge/TimescaleDB-PostgreSQL%2016-336791?logo=postgresql&logoColor=white)
![MQTT](https://img.shields.io/badge/MQTT-Mosquitto%202-3C5280?logo=eclipsemosquitto&logoColor=white)
![Modbus](https://img.shields.io/badge/Modbus-TCP-0f766e)
[![CI](https://github.com/MuaazTasawar/watt/actions/workflows/ci.yml/badge.svg)](https://github.com/MuaazTasawar/watt/actions/workflows/ci.yml)
[![Security audit](https://github.com/MuaazTasawar/watt/actions/workflows/audit.yml/badge.svg)](https://github.com/MuaazTasawar/watt/actions/workflows/audit.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

| Now | Plan | Forecast | Outages |
|:-:|:-:|:-:|:-:|
| <img src="docs/screenshots/now.jpg" width="200" alt="Live energy flow between solar, battery, grid and home"> | <img src="docs/screenshots/plan.jpg" width="200" alt="Battery plan for the next 24 hours"> | <img src="docs/screenshots/forecast.jpg" width="200" alt="Solar and usage forecast with its likely range"> | <img src="docs/screenshots/outages.jpg" width="200" alt="Hourly chance of a power cut"> |

</div>

---

## Table of Contents

1. [Overview](#overview)
2. [The Problem](#the-problem)
3. [The Solution in One Paragraph](#the-solution-in-one-paragraph)
4. [Architecture at a Glance](#architecture-at-a-glance)
5. [How Watt Decides](#how-watt-decides)
6. [Project Status: What Works Today](#project-status-what-works-today)
7. [Getting Started](#getting-started)
8. [Documentation](#documentation)
9. [Bugs This Project Found (and Fixed)](#bugs-this-project-found-and-fixed)
10. [Known Limitations & Honest Caveats](#known-limitations--honest-caveats)
11. [Roadmap](#roadmap)
12. [Tech Stack Summary](#tech-stack-summary)

---

## Overview

Watt is built for homes with rooftop solar, a battery and an unreliable grid. Pakistan is the model case: net-metering that pays little for exported power, an expensive evening peak, and load-shedding.

It is three Go programs and one app:

| Program | Where it runs | Role |
|---|---|---|
| `edge` | In the home, e.g. on a Raspberry Pi | Reads the inverter over Modbus, keeps up to 24 hours of readings until the cloud confirms them, and checks every command before it reaches the hardware. |
| `api` | Server | Stores readings, forecasts, predicts outages, plans the battery, sends signed commands, and serves the app over REST and WebSocket. |
| `simulator` | Anywhere | A virtual hybrid inverter that speaks real Modbus TCP: sun, clouds, household load, load-shedding and battery losses. No hardware needed to develop or test. |
| Flutter app | Android, iOS, web | Live energy flow, plan and autopilot, forecast, outages, settings. |

It works end to end with the simulator. **It has not been connected to a real inverter yet**; [Known limitations](#known-limitations--honest-caveats) says what that means.

---

## The Problem

A hybrid inverter runs on fixed rules: solar first, then battery, then grid. That fails exactly when it matters:

| What the inverter does | Why it costs money or comfort |
|---|---|
| **Uses the battery as soon as the sun drops** | The battery is empty by the evening peak, when power costs the most. |
| **Ignores load-shedding** | The outage arrives and there is nothing left for the fans and the fridge. |
| **Keeps one fixed reserve** | Too small on bad days, and money wasted on good ones. |
| **Sells surplus at noon** | Exported power earns a fraction of what the same energy costs a few hours later. |

The right decision depends on tomorrow's clouds, the household's habits, the tariff and the local feeder's schedule, all at once and every hour.

---

## The Solution in One Paragraph

A small agent next to the inverter sends **signed readings** over MQTT. The API turns them into a 48-hour forecast of solar output and usage, plus an **hourly probability of a power cut** learned from all homes in the neighbourhood. A **stochastic dynamic program** then chooses the battery level for every hour, weighing two futures each time, grid up and grid down, so the plan holds exactly the reserve that the expected outages call for. With autopilot on, the current hour's action goes back as a signed command. The agent checks it against its own safety limits, and if the cloud ever goes silent, the command **expires** and the inverter returns to normal by itself.

---

## Architecture at a Glance

```mermaid
flowchart LR
    subgraph Home["Home"]
        INV["Inverter<br/>solar, battery, grid"]
        EDGE["Edge agent (Go)<br/>24 h buffer<br/>safety limits, watchdog"]
        INV <-- "Modbus TCP" --> EDGE
    end

    subgraph Server["Server"]
        CADDY["Caddy<br/>HTTPS, one open port"]
        MQ{{"Mosquitto<br/>passwords, per-home topics"}}
        subgraph API["API (Go)"]
            ING["Ingest<br/>verify, store, receipt"]
            FC["Forecast<br/>solar + usage"]
            OUT["Outage<br/>detect + predict"]
            OPT["Optimizer<br/>stochastic DP"]
            CTL["Autopilot<br/>signed commands"]
        end
        DB[("TimescaleDB")]
        PROM["Prometheus<br/>10 tested alerts"]
        BAK["Daily backups"]
    end

    APP["Flutter app"]
    WX["Open-Meteo<br/>weather"]

    EDGE <== "MQTT over wss" ==> CADDY
    APP <== "REST + WebSocket" ==> CADDY
    CADDY --> MQ
    CADDY --> API
    MQ -- "readings" --> ING
    ING -- "receipts" --> MQ
    CTL -- "commands" --> MQ
    ING --> DB
    DB --> FC & OUT
    WX --> FC
    FC --> OPT
    OUT --> OPT
    OPT --> CTL
    PROM -. "scrapes" .-> API
    BAK -. "dumps" .-> DB
```

The flows of a reading and a command, step by step, are in [Architecture](docs/architecture.md). What happens when each part fails is in [Reliability](docs/reliability.md).

---

## How Watt Decides

| Question | Method | Detail |
|---|---|---|
| **How much sun?** | Physics plus learning | Sun position, panel tilt and cell temperature turn Open-Meteo irradiance into power. A correction learned from the home's own output, separate for low and high sun, captures shading and dust. |
| **How much will the home use?** | Ridge regression | Time of day, weekends, heating and cooling demand, the same hour last week, and the recent level. New homes start from a typical profile. |
| **Will the power go out?** | Hierarchical Beta-Binomial | By hour of the week, shrunk toward the hour of the day, the area and a national prior, so one outage never makes an hour look certain. A live outage raises the near-term risk. |
| **What should the battery do?** | Stochastic dynamic programming | 100 charge levels over 48 hours. Each hour averages two branches: *grid up* (tariff and battery wear) and *grid down* (the house drains the battery, and unserved energy has a price). |

One test shows why the two branches matter: with three likely outage hours ahead at 1 kWh each, the plan arrives holding **38%**. That is the smallest level that covers them, against 26% without outage risk. The formulas are in [Models](docs/models.md).

---

## Project Status: What Works Today

Everything below is implemented and was run, not only compiled. "Smoke test" means [`scripts/smoke.sh`](scripts/smoke.sh): it boots the production stack over verified TLS with a simulated home and runs 29 checks.

| Capability | Status | Evidence |
|---|:-:|---|
| Inverter → edge → signed MQTT → database → live app | ✅ | Smoke test; watched live in the app, including a simulated power cut |
| **No reading lost** when the database stops, or the broker, the API or all three are killed with `kill -9` | ✅ | Smoke test: after four outages of 20 s, the longest gap is about 6 s at a 5 s interval |
| Readings deleted from the device only after the API confirms storage | ✅ | Unit tests with a broker that forgets its subscribers; a one-hour API outage costs 62 messages, not 720 |
| Forged, replayed and foreign messages refused | ✅ | Unit, database and smoke tests |
| Commands limited on the device: 15 kW, 10–90% charge, 3 h validity, then back to normal | ✅ | 10 unsafe commands refused in tests; expiry watched on the simulator |
| Solar and usage forecast, with accuracy tracked against reality | ✅ | 19 tests; live Open-Meteo weather |
| Outage detection, reports and prediction, anonymous below 3 homes | ✅ | 11 tests; live on the simulator |
| Outage-aware battery plan and autopilot | ✅ | 10 optimizer tests; smoke test applies a real command |
| Device keys encrypted in the database and bound to their home | ✅ | A key copied to another home does not decrypt (tested) |
| HTTPS for everything through one port, with automatic certificates | ✅ | Smoke test verifies the certificate chain. Not yet tried with a public domain |
| Metrics and 10 alert rules | ✅ | Every rule is tested with `promtool` to fire, and to stay quiet when healthy |
| Daily backups and restore | ✅ | Smoke test restores into a new database and writes to it |
| App: five screens, small phones, large text | ✅ | 39 tests; used in a browser. **Not yet run on a physical phone** |
| Real inverter | ❌ | Not tried yet |

---

## Getting Started

### Prerequisites

- **Docker** with Compose 2.24 or newer.
- **Flutter 3.47** or newer for the app.
- **Go** only to work on the backend. The exact version is in `backend/go.mod`, and Go downloads it by itself.

### Run locally

<details open>
<summary><b>Windows (PowerShell)</b></summary>

```powershell
git clone https://github.com/MuaazTasawar/watt.git
cd watt

powershell -ExecutionPolicy Bypass -File scripts\setup.ps1   # creates .env with fresh secrets
docker compose up -d --build                                 # database, broker, API

cd app
flutter run -d chrome
```
</details>

<details>
<summary><b>Linux / macOS (bash)</b></summary>

```bash
git clone https://github.com/MuaazTasawar/watt.git
cd watt

sh scripts/setup.sh             # creates .env with fresh secrets
docker compose up -d --build    # database, broker, API

cd app
flutter run -d chrome
```
</details>

The first start takes a few minutes. The API is up when `http://localhost:8080/readyz` answers `{"status":"ready"}`.

### Connect a simulated home

1. In the app, create an account and add a home. At the end it shows two lines, once.
2. Put them in `.env`, replacing the empty ones:

   ```ini
   WATT_EDGE_HOME_ID=...
   WATT_EDGE_DEVICE_SECRET=...
   ```

3. Start the virtual inverter and its edge agent:

   ```bash
   docker compose --profile demo up -d --build
   ```

Live readings appear within seconds. Weather is real for the location you entered; usage and outage predictions improve as readings build up.

### On a phone

The Android emulator works as is. For a real phone on the same network, use your computer's address:

```bash
flutter run --dart-define=WATT_API_URL=http://192.168.1.20:8080
```

### Next steps

- **Prove it works on your machine:** `bash scripts/smoke.sh` (about five minutes; uses its own ports and data).
- **Run the tests:** see [Testing](docs/testing.md).
- **Put it on a server:** [`deploy/PRODUCTION.md`](deploy/PRODUCTION.md).
- **Connect a real inverter:** read [Safety](docs/security.md#safety-of-the-inverter) first, then [Adding an inverter](docs/architecture.md#adding-an-inverter).

---

## Documentation

| Page | What it covers |
|---|---|
| [Architecture](docs/architecture.md) | Components, the path of a reading and a command as sequence diagrams, data model, source layout, adding an inverter |
| [Models](docs/models.md) | The mathematics of the forecast, the outage prediction and the optimizer, and how they are tested |
| [Reliability](docs/reliability.md) | What happens when each part fails, and why nothing is lost |
| [API reference](docs/api.md) | Every HTTP and WebSocket endpoint, and the MQTT topics |
| [Configuration](docs/configuration.md) | Every environment variable |
| [Security](docs/security.md) | Threats and defences, safety of the inverter, what is not covered |
| [Testing](docs/testing.md) | What is tested, how the tests were checked, the smoke test |
| [Design decisions](docs/decisions.md) | Why the main choices were made, and what they cost |
| [Production deployment](deploy/PRODUCTION.md) | One server with HTTPS, monitoring and backups |
| [Contributing](CONTRIBUTING.md) | Setup, required checks, conventions |
| [Security policy](SECURITY.md) | How to report a vulnerability |
| [Changelog](CHANGELOG.md) | What changed, phase by phase |

---

## Bugs This Project Found (and Fixed)

**1. A killed broker swallowed 42 seconds of readings.** The smoke test kills the broker, the API and the database together. A broker that dies forgets that the API was subscribed, so until the API was back it confirmed readings to the device and dropped them, and the device had already deleted its copy. The fix is end to end: the device deletes a reading only when the **API** sends a signed receipt that it is stored.

**2. The fix flooded the broker.** The first version answered every late receipt with a new, overlapping batch: 87 messages to catch up after an hour's outage. Collecting the outstanding receipts first brought it down to 15.

**3. The optimizer never saved anything for an outage.** It judged each outage hour against the level the plan expected with the grid *up*, so three dark hours looked as cheap as one. Modelling the grid-down branch properly, with the battery draining, fixed it.

**4. An API outage over five minutes lost data.** The broker kept the messages, as promised, and the returning API refused them as too old. The first test had only tried 59 seconds.

**5. A hanging upload could stop the watchdog.** Uploads ran in the same loop that returns the inverter to normal when a command expires. They now run separately.

**6. Savings were inflated.** An hour with two minutes of readings was priced as a full hour. The app showed Rs 29 saved on about Rs 5 of electricity.

**7. Two ways around the login rate limit:** a made-up `X-Forwarded-For` header, and rotating through the addresses of one IPv6 network.

---

## Known Limitations & Honest Caveats

These are listed so no one mistakes the system for something it isn't.

**Hardware and measurements**

1. **No real inverter has been connected.** The simulator speaks real Modbus, but a wrong register address in a map can write a wrong value to real hardware. Check addresses against the manufacturer's document, start with autopilot off, and involve a qualified electrician.
2. **Forecast accuracy on real homes is unknown.** The models were tested on simulated and synthetic readings. Quote no accuracy or savings figure from this repository as a real-world result.
3. **No load test.** Nothing here says how many homes one server can handle.
4. **The app has not run on a physical phone,** and the iOS version has never been built.

**Behaviour and design**

5. **The edge agent's buffer is in memory.** Readings not yet confirmed are lost if the agent itself loses power. Put the Raspberry Pi on the battery-backed circuit.
6. **Outages are treated as independent from hour to hour** in the optimizer. Real outages last, so the plan can slightly underestimate long ones.
7. **The default tariff is an example.** Savings are only as good as the rates entered.
8. **Solar held back by a full battery is not counted** as lost energy, only left out of the model's training.

**Security and operations**

9. **All devices share one broker password.** Topics are limited by client ID, which a device chooses itself. Readings and commands are protected by the per-home signature, not by the broker.
10. **No email verification and no password reset.** Both need a mail service.
11. **An open live view outlives its token.** The token is checked when the connection opens, not afterwards.
12. **A lost reply to a token refresh signs the user out,** because the old token then looks stolen.
13. **The key that encrypts device keys can't be rotated yet.** Losing it means giving every device a new key.
14. **One server, no failover.** Several API instances would work, but each stores every reading again (harmlessly), and rate limits count per instance.
15. **Alerts are evaluated but not sent anywhere** until you add Alertmanager.

---

## Roadmap

**Done**
- [x] Inverter simulator and Modbus edge agent with YAML register maps
- [x] Signed telemetry, live WebSocket, compressed time-series storage
- [x] Solar and usage forecasts with accuracy tracking
- [x] Outage detection, reports and neighbourhood prediction
- [x] Outage-aware optimizer and autopilot with on-device safety limits
- [x] Flutter app: live flow, plan, forecast, outages, settings
- [x] End-to-end receipts: no reading lost when the server side crashes
- [x] One-server production deployment: HTTPS, broker access rules, metrics, tested alerts, backups with tested restore
- [x] Device keys encrypted at rest
- [x] CI: race detector, real database, production smoke test on every push, weekly vulnerability audit

**Next**
- [ ] One real home, read-only, and published forecast accuracy from it
- [ ] Register maps checked on real Growatt and Deye inverters
- [ ] Edge buffer on disk
- [ ] Password reset and email verification
- [ ] Push notifications for power cuts
- [ ] Load test with thousands of simulated homes

---

## Tech Stack Summary

| Layer | Choice | Why |
|---|---|---|
| Language | **Go** | One language from the Raspberry Pi to the server; the edge agent is one static file |
| App | **Flutter**, Riverpod, go_router, fl_chart | One codebase for Android, iOS and web |
| HTTP | **chi** on `net/http` | Standard-library handlers, no framework lock-in |
| Live data | **WebSocket** (`coder/websocket`) | One connection per viewer; slow viewers drop frames instead of slowing ingest |
| Database | **PostgreSQL 16 + TimescaleDB**, pgx | Time partitioning and compression for readings, ordinary SQL for the rest |
| Device messaging | **MQTT 3.1.1** (Mosquitto, paho) | Built for unreliable links; over WebSocket it shares the HTTPS port |
| Inverter | **Modbus TCP**, register maps in YAML | What most hybrid inverters speak; a new model needs no code |
| Numerics | **gonum**, hand-written models | Everything that decides is in this repository and tested |
| Weather | **Open-Meteo** | Hourly irradiance, no key |
| Passwords | **argon2id** | OWASP's first recommendation |
| Sessions | 15-minute JWT, single-use refresh tokens | A stolen refresh token is noticed and ends the session |
| Message signing | **HMAC-SHA256**, one key per home | Cheap on a Raspberry Pi; protects against a compromised broker |
| Keys at rest | **AES-256-GCM**, bound to the home's ID | A key copied to another row does not decrypt |
| TLS | **Caddy** | Certificates renew themselves |
| Monitoring | **Prometheus** | Alert rules live and are tested in this repository |
| CI | **GitHub Actions** | Race detector, real database, production smoke test, vulnerability audit |

---

<div align="center">

**Watt** was built in phases, each one run before it was called done: forecasting, optimization under uncertainty, safe device control and failure recovery, with its limitations documented openly.

Repository: [`github.com/MuaazTasawar/watt`](https://github.com/MuaazTasawar/watt) · Licensed under the [MIT License](LICENSE)

</div>
