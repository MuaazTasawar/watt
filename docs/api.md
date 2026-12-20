# API reference

Paths start with `/api/v1`. Requests and answers are JSON. Errors look like `{"error": "what went wrong"}`.

Everything except `/auth/*` needs `Authorization: Bearer <access_token>`. A home that belongs to someone else answers 404.

## Accounts

| Request | Body | Answer |
|---|---|---|
| `POST /auth/register` | `email`, `password` (10–128 characters), `name` | 201 with a session |
| `POST /auth/login` | `email`, `password` | A session |
| `POST /auth/refresh` | `refresh_token` | A new session. The old refresh token is used up |
| `POST /auth/logout` | `refresh_token` | 204 |
| `GET /me` | | The signed-in user |

A session is `user`, `access_token` (15 minutes), `expires_at` and `refresh_token` (30 days, works once). Send only one refresh at a time: using a refresh token twice ends the session. Register and login answer 429 after 10 quick attempts, then allow 20 a minute.

## Homes

| Request | |
|---|---|
| `GET /homes`, `GET /homes/{id}` | |
| `POST /homes` | 201. The only answer, besides a rotation, that contains `device_secret` |
| `PUT /homes/{id}` | Replaces the whole description; optional fields left out return to their defaults |
| `DELETE /homes/{id}` | 204. Deletes all its data |
| `POST /homes/{id}/device-secret/rotate` | A new device key; the old one stops working |

| Field | | Default |
|---|---|---|
| `name`, `lat`, `lon` | required | |
| `pv_kwp`, `inverter_max_kw` | required, kW | |
| `battery_kwh` | 0 for none | 0 |
| `battery_max_charge_kw`, `battery_max_discharge_kw` | required with a battery | |
| `battery_min_soc` | percent kept in normal operation | 20 |
| `battery_round_trip_eff` | 0.5–1 | 0.9 |
| `panel_tilt_deg`, `panel_azimuth_deg` | 180 is south | 20, 180 |
| `timezone`, `register_map` | | `Asia/Karachi`, `generic_hybrid` |

## Readings

| Request | |
|---|---|
| `GET /homes/{id}/live` (WebSocket) | The latest reading, then each new one. Browsers pass the token as `?access_token=` |
| `GET /homes/{id}/telemetry/latest` | 404 before the first reading |
| `GET /homes/{id}/telemetry?from=&to=&bucket=5m` | Averages per bucket; RFC 3339 times; the last 24 hours by default |
| `GET /homes/{id}/telemetry/energy?from=&to=` | Totals in kWh; since local midnight by default |
| `GET /homes/{id}/device` | Whether the edge agent is online |

A reading: `ts`, `pv_w`, `load_w`, `grid_w` (positive: importing), `battery_w` (positive: discharging), `battery_soc`, `grid_voltage_v`, `grid_available`, `inverter_temp_c`.

## Forecast

| Request | |
|---|---|
| `GET /homes/{id}/forecast` | 48 hourly slots. `stale: true` when the weather service is down and an older one is served |
| `POST /homes/{id}/forecast/refresh` | Builds a new one, at most every 2 minutes |
| `GET /homes/{id}/forecast/accuracy?days=7` | Error of the day-ahead forecast against measurements |

## Power cuts

| Request | |
|---|---|
| `GET /homes/{id}/outages?days=7` | This home's outages |
| `GET /homes/{id}/outages/forecast?hours=48` | Probability per hour, typical length, confidence |
| `GET /homes/{id}/outages/area?days=1` | Recent ones nearby; empty with fewer than 3 homes |
| `POST /homes/{id}/outages/report` | `{"status": "down"}` or `{"status": "up"}` |

## Plan and control

| Request | |
|---|---|
| `GET /homes/{id}/settings` | Rates and autopilot |
| `PUT /homes/{id}/settings` | Any subset of the fields. Switching autopilot off returns the inverter to normal at once |
| `GET /homes/{id}/plan` | The current plan |
| `POST /homes/{id}/plan/run` | Plans again and, with autopilot on, sends the command |
| `GET /homes/{id}/commands?limit=20` | Commands and what became of them |
| `GET /homes/{id}/savings?days=30` | Compared with buying all electricity |

Settings: `autopilot`, `import_offpeak_rate`, `import_peak_rate`, `peak_start_hour`, `peak_end_hour`, `export_rate`, `outage_cost_rate`, `battery_wear_rate` (per kWh, local hours).

## Health

`GET /healthz` and `GET /readyz`, without the prefix or a token.

## MQTT topics

Under `watt/v1/homes/{home id}/`. Every message is `{"v":1, "body":{...}, "sig":"..."}`, where `sig` is the HMAC-SHA256 of the exact bytes of `body`, in hexadecimal.

| Topic | Direction | Contents |
|---|---|---|
| `telemetry` | device → cloud | Up to 120 readings with a sequence number |
| `receipts` | cloud → device | The sequence number of a stored batch |
| `commands` | cloud → device | Mode, power, minimum charge, expiry |
| `acks` | device → cloud | `applied`, `rejected` or `failed`, with a reason |
| `status` | device → cloud | Online or offline (retained; the broker sends "offline" if the device vanishes) |
