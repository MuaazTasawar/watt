# Reliability

The goal: **no reading is lost, and no inverter is left in a bad state**, whichever part fails.

## What happens when something fails

| Failure | Readings | Inverter |
|---|---|---|
| Internet down at home | Buffered on the device, up to 24 h at one reading per 5 s; uploaded with their original times | The current command runs out, then normal mode |
| Broker crashes | Stay on the device until the API confirms them | As above |
| API down | Broker queues them; the device keeps its copy | As above |
| Database down | The API holds them unacknowledged and retries | As above |
| All of them killed at once | The device sends everything again | As above |
| Inverter does not answer | No readings; the agent reconnects by itself | Keeps its last mode |
| Edge agent restarts | Unconfirmed readings are lost: the buffer is in memory | Set to normal mode at startup |
| Edge agent dies | None are taken | Keeps its last mode until the agent is back |

The smoke test performs the server-side rows with `kill -9` and measures the longest gap between stored readings: about 6 s at a 5 s interval.

## Why the broker's word is not enough

MQTT with QoS 1 sounds sufficient: the device sends, the broker confirms, the broker delivers. But the broker only promises delivery to clients *it knows about*. When it crashes, it forgets that the API was subscribed. Until the API reconnects, it confirms every message and drops it.

So Watt confirms end to end:

1. The device keeps a reading until it gets a **receipt** from the API, signed with the home's key.
2. The API sends the receipt only after the database has the row.
3. Without a receipt, the device sends the batch again. Inserting twice is harmless, because home and time identify a reading.

The wait for a receipt grows from 10 to 60 seconds, so an hour without the API costs about 62 messages per home instead of 720. Once receipts flow again, the device collects the outstanding ones before it sends more: catching up takes about 15 messages.

A batch that can never be stored also gets a receipt. Otherwise the device would send it forever, with everything newer waiting behind it.

## Commands

- A command is valid until 15 minutes after the hour it is for. Autopilot renews it every 15 minutes.
- The agent's watchdog checks the expiry at every reading. It does not depend on the network.
- Uploading runs separately, so a hanging connection can't delay the watchdog.
- If the agent itself dies, nothing on the device can act. Most inverters have their own timeout for remote control; switch it on where it exists.

## Monitoring

Metrics are served on a separate address (`WATT_METRICS_ADDR`) that the production setup never exposes.

| Metric | Meaning |
|---|---|
| `watt_ingest_messages_total{kind,result}` | `stored`, `rejected` (never will be) or `retried` (database trouble) |
| `watt_ingest_samples_total` | New readings stored |
| `watt_ingest_queue_length` | Messages waiting |
| `watt_mqtt_connected` | 1 while the broker is reachable |
| `watt_job_last_success_timestamp_seconds{job}` | Last good run of `forecasts` and `autopilot` |
| `watt_commands_total{status}` | What became of inverter commands |
| `watt_http_requests_total`, `watt_http_request_duration_seconds` | By route pattern, never by ID |
| `watt_live_connections`, `watt_db_connections_*` | Open live views; database pool |

The ten alert rules are in [`deploy/prometheus/alerts.yml`](../deploy/prometheus/alerts.yml), with tests next to them. Prometheus evaluates them; sending them somewhere needs Alertmanager.

`/healthz` says the process runs. `/readyz` also checks the database and the broker.
