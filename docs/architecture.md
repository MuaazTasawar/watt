# Architecture

## Components

| Package (`backend/internal/`) | Responsibility |
|---|---|
| `modbus` | Register maps: which address holds what, in which type and scale. Reads all telemetry in one request. |
| `edge` | The agent: polling, buffer, uploader, command checks, watchdog. |
| `mqttx` | MQTT client that reconnects and resubscribes; topic names; message signing. |
| `telemetry` | Ingest, storage, live fan-out, energy totals. |
| `weather`, `forecast` | Open-Meteo client; solar and usage models; accuracy. |
| `outage` | Grid-loss detector, reports, area grouping, prediction. |
| `optimizer` | Tariff and dynamic program. Pure functions, no I/O. |
| `plan` | Turns forecasts into plans and commands; savings. |
| `auth`, `home`, `secretbox` | Accounts and sessions; homes; encryption of device keys. |
| `scheduler` | Hourly forecasts and 15-minute autopilot runs, one instance at a time (database lock). |
| `httpx`, `metrics`, `config`, `db` | Shared plumbing. |

## The path of a reading

```mermaid
sequenceDiagram
    participant I as Inverter
    participant E as Edge agent
    participant B as Broker
    participant A as API
    participant D as TimescaleDB
    participant P as App

    loop every 5 s
        E->>I: read registers (Modbus)
        I-->>E: solar, load, grid, battery, voltage
        E->>E: add to buffer
    end
    E->>B: batch, signed with the home's key
    B->>A: deliver
    A->>A: check signature, time, plausibility
    A->>D: insert (duplicates ignored)
    A->>B: acknowledge delivery
    A->>B: signed receipt "batch N is stored"
    B->>E: receipt
    E->>E: delete batch N from the buffer
    A-->>P: newest reading over WebSocket
```

Two confirmations do different jobs. The *acknowledgement* tells the broker it may forget the message. The *receipt* tells the device it may forget the reading. [Reliability](reliability.md) explains why both are needed.

## The path of a command

```mermaid
sequenceDiagram
    participant S as Scheduler (every 15 min)
    participant A as API
    participant E as Edge agent
    participant I as Inverter

    S->>A: run autopilot
    A->>A: forecast + outage risk + tariff + battery level
    A->>A: optimize 48 hours
    A->>E: signed command for this hour, with an expiry
    E->>E: check signature, age, power and charge limits
    alt safe
        E->>I: write limits, then the mode
        E-->>A: applied
    else unsafe
        E-->>A: rejected, with the reason
    end
    Note over E,I: no newer command before the expiry:<br/>back to normal mode
```

The limits are written before the mode, so the inverter never starts a new mode with an old power setting.

## Data model

| Table | Contents |
|---|---|
| `users`, `refresh_tokens` | Accounts; only hashes of refresh tokens |
| `homes` | Location, panels, battery, encrypted device key, and a generated area code (geohash) |
| `telemetry` | Readings, partitioned by day, compressed after 7 days |
| `device_status` | Last contact with each edge agent |
| `forecasts` | Kept 7 days to measure accuracy |
| `outage_events` | Detected and reported outages |
| `home_settings`, `plans`, `commands` | Tariff and autopilot; plans; an audit trail of every command |

Power is in watts. **Grid** is positive when importing; **battery** is positive when discharging.

Migrations are compiled into the API and applied at startup, under a lock.

## Source layout

```text
app/
  lib/core/            API client, theme, routing, time zones
  lib/features/        one folder per screen
  lib/services/        one class per part of the API
  test/                unit and full-app tests with a fake server
backend/
  cmd/                 api, edge, simulator
  configs/inverters/   register maps
  internal/            see Components
  migrations/          SQL
deploy/                Dockerfiles, Caddy, Mosquitto, Prometheus, backups
docs/                  this documentation
scripts/               setup and smoke test
```

## Adding an inverter

Read [Safety of the inverter](security.md#safety-of-the-inverter) first.

1. Copy `backend/configs/inverters/generic_hybrid.yaml`.
2. Enter the addresses, types and scales from the manufacturer's Modbus document. Mind the signs: grid is positive for import, battery is positive for discharge. A negative `scale` flips a sign.
3. Set `WATT_EDGE_REGISTER_MAP` and `WATT_EDGE_MODBUS_URL` for the agent.
4. Leave autopilot off and compare the app with the inverter's own display for a few days, through charging, discharging, export and a power cut.
5. Only then fill in and try the `controls` section, with someone next to the inverter.

Work modes differ between brands. Watt writes 0 (normal), 1 (charge), 2 (discharge) and 3 (hold); an inverter with other codes needs a change in `internal/edge/safety.go`.
