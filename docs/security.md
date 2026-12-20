# Security

## Safety of the inverter

A battery inverter moves enough current to start a fire. The edge agent therefore trusts nobody, the cloud included. It refuses a command unless all of this holds:

| Check | Limit |
|---|---|
| Signature | Made with this home's key |
| Age | Issued within 2 minutes of the device's clock, so an old command can't be replayed |
| Expiry | In the future, and at most 3 hours after it was issued |
| Power | 0 to 15 kW |
| Minimum charge | 10% to 90% |
| Mode | One of four known ones |
| Identity | For this home, and not seen before |

When a command expires, or the agent starts, the inverter goes back to normal mode.

**These limits are general.** They don't know your battery. Set the inverter's own current and voltage limits correctly, because they are what protects the hardware. Nothing here has been tried on a real inverter.

## Threats and defences

| Threat | Defence |
|---|---|
| Forged or altered readings and commands | HMAC-SHA256 with a separate 256-bit key per home. Holds even if the broker is compromised. |
| Replay | Readings are stored once however often they arrive; commands must be fresh and unseen. |
| Stolen database or backup | Passwords hashed with argon2id, refresh tokens with SHA-256, device keys encrypted with AES-256-GCM. The encryption key lives in the environment, not in the database. |
| Someone with database access swaps device keys | Each encrypted key is bound to its home and does not decrypt elsewhere. |
| Password guessing | 20 attempts a minute per address (per /64 for IPv6); unknown emails take as long as wrong passwords. |
| Faked client address | `X-Forwarded-For` is ignored unless `WATT_TRUST_PROXY` is set, and then only the entry the proxy added counts. |
| Stolen refresh token | Each works once. Using one twice ends the session on every copy. |
| Tokens in logs | Accepted in a URL only to open a WebSocket, where browsers allow nothing else. The API logs paths without their query, and Caddy keeps no access log. |
| Finding other people's homes | Someone else's home is "not found", the same as one that does not exist. |
| Identifying a neighbour | Area counts are hidden below three homes. |
| Eavesdropping | Production offers HTTPS only, for the app and for devices. |
| Too much exposed | Only Caddy has ports open to the internet. The API runs as an ordinary user with a read-only file system and no capabilities. |
| Known vulnerabilities | `govulncheck` runs weekly and when dependencies change. |

## Not covered

- **Device identity at the broker.** All devices share one password, and the client ID that limits their topics is chosen by the device. Someone who knows the password and a home's ID could listen for its commands or push it off the broker. They can't forge anything.
- **Email verification and password reset.**
- **Ending open live views** when a session ends.
- **Rotating `WATT_SECRETS_KEY`.**
- **Physical access** to the Raspberry Pi: the device key is in its configuration.
- **An administrator of the server** can read the environment, and so everything.
- **Denial of service** beyond the rate limits.

## Secrets

`scripts/setup` creates all of them at random. Keep a copy of `WATT_SECRETS_KEY` apart from the database backups: without it, every device needs a new key; together with a backup, it reveals them all.

To report a vulnerability, see [SECURITY.md](../SECURITY.md).
