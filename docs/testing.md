# Testing

```bash
cd backend && go test ./...                  # no setup needed
cd app && flutter analyze && flutter test
bash scripts/smoke.sh                        # needs Docker, about 5 minutes
```

Some backend tests need a database and are skipped without one:

```bash
docker run -d --name watt-testdb -p 127.0.0.1:5434:5432 \
  -e POSTGRES_USER=watt -e POSTGRES_PASSWORD=watt -e POSTGRES_DB=watt \
  timescale/timescaledb:2.17.2-pg16

WATT_TEST_DATABASE_URL='postgres://watt:watt@localhost:5434/watt?sslmode=disable' go test ./...
```

## What is tested

| Area | How |
|---|---|
| Forecast, outage and optimizer models | Known results, limits and comparisons ([Models](models.md#how-they-are-checked)) |
| Ingest | Acknowledge only after storing, retry, rejection, shutdown; then the real path against a database |
| Uploader | A broker that confirms and forgets, an hour without the API. Simulated time, so it runs in milliseconds |
| Command checks | Ten kinds of unsafe command |
| Encryption at rest | Wrong key, altered data, a key copied to another home, upgrading old rows |
| Sessions and limits | Tokens in URLs, expired and foreign tokens, rate limits for IPv4 and IPv6 |
| Client address and metrics | Forged headers; nothing a client sends becomes a metric label |
| SQL and Go agree on areas | 1,515 comparisons |
| App | The whole app on a small phone against a fake server with the real one's rules, with large text and without a network |
| Alert rules | Each one fires when it should, and none when all is well |

CI runs the backend tests with Go's race detector.

## The smoke test

[`scripts/smoke.sh`](../scripts/smoke.sh) copies the repository to a temporary folder, creates secrets, and starts the production stack with a simulated home. It then:

1. verifies the HTTPS certificate, registers an account, adds a home and connects the device over `wss`
2. tries to get in: closed ports, anonymous and wrong broker passwords, another home's topics, a forged reading, a token in a URL, a faked address
3. switches autopilot on and waits until the inverter confirms a command
4. stops the database, then kills the API, the broker, and all three together, for 20 seconds each, and checks that no reading is missing
5. makes a backup, restores it into a new database and writes to it
6. checks that Prometheus sees the API

It removes everything afterwards and never touches an existing installation.

## Are the tests any good?

A test that can't fail proves nothing. While the reliability and security code was written, each fix was broken on purpose, 19 ways in total, to see whether a test noticed. One break went unnoticed (retrying forever for a deleted home whose key was not cached), which led to the missing test. All 19 are caught now.

## Not tested

- A real inverter, a real phone, iOS
- A public domain with a Let's Encrypt certificate
- Load: many homes, many viewers
- Failures longer than a few minutes outside simulated time
