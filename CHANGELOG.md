# Changelog

## Phase 10: Production hardening

**Added**
- Production deployment for one server: HTTPS through Caddy for the app and devices, broker passwords and access rules, daily backups with a tested restore, Prometheus with ten tested alerts
- Receipts: a device keeps each reading until the API confirms it is stored
- Device keys encrypted in the database. Existing ones are converted at the first start
- Setup scripts that create all secrets
- A smoke test of the production stack, CI, and a weekly vulnerability audit
- Documentation in `docs/`

**Fixed**
- Readings lost when the broker crashed, when the database was down, or when the API was away for more than five minutes
- A hanging upload could delay readings and the watchdog
- The login rate limit could be bypassed with a forged header or by rotating IPv6 addresses
- Access tokens were accepted in the URL of every request
- Go updated from 1.26.1 to 1.26.12, which fixes 33 known vulnerabilities in its standard library

**To upgrade:** run `scripts/setup` once (the API now needs `WATT_SECRETS_KEY`), and update edge agents together with the API.

## Phases 0–9

| Phase | |
|---|---|
| 9 | Docker images, one-command stack |
| 8 | App: live energy flow, plan and autopilot, forecast, outages, settings. Fixed inflated savings |
| 7 | App foundation: sign-in, token refresh, home setup |
| 6 | Battery optimizer, signed commands, watchdog, savings |
| 5 | Outage detection, reports and prediction |
| 4 | Solar and usage forecasts |
| 3 | Edge agent, simulator, signed telemetry, live stream |
| 2 | Accounts and homes |
| 1 | Backend core |
| 0 | Project setup |
