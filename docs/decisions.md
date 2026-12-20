# Design decisions

The main choices, why they were made, and what they cost.

### 1. The device has the last word

Safety limits and the watchdog run on the edge agent, not in the cloud. A bug, a breach or an outage on the server must not be able to damage hardware.
**Cost:** changing a limit means updating every device.

### 2. Commands expire

A command is permission for a limited time, not a lasting state. Silence always leads back to normal mode.
**Cost:** commands must be renewed every 15 minutes, even when nothing changes.

### 3. Receipts from the API, on top of MQTT's own

The broker can't promise that the API stored anything ([why](reliability.md#why-the-brokers-word-is-not-enough)).
**Cost:** one extra small message per batch, and a resend protocol.

### 4. Signatures inside the messages, not only TLS around them

TLS ends at the proxy, and the broker sees everything. A signature per home means neither has to be trusted.
**Cost:** one more key to manage per home.

### 5. A physics model with a learned correction, instead of learning everything

Physics is right on the first day, for any roof, without training data. The correction learns only what physics can't know: shading, dust, age.
**Cost:** effects outside the three sun-height bands are missed.

### 6. Ridge regression instead of a neural network

A home has a few hundred hourly observations. A small linear model trains in milliseconds, can be explained, and does not overfit.
**Cost:** unusual patterns are missed.

### 7. Dynamic programming instead of rules or a solver

Rules can't weigh tomorrow's outage against tonight's tariff. With one battery the problem is small enough to solve exactly, with no external solver.
**Cost:** it does not extend to several batteries or flexible appliances without growing quickly.

### 8. Outage data is pooled by area, with a minimum of three homes

Load-shedding happens to feeders, not to homes, so neighbours know best. Below three homes, a count would point at someone.
**Cost:** early users in an area get weaker predictions, and a 5 km cell does not match real feeder borders.

### 9. One Go program for the API

Ingest, forecasts and planning are packages in one process, not separate services. One thing to deploy, and calls between them can't fail.
**Cost:** they scale together.

### 10. TimescaleDB instead of a separate time-series database

Readings, users and plans can be joined, and one backup covers everything.
**Cost:** restoring needs two extra steps, which `restore.sh` takes care of.

### 11. MQTT through the HTTPS port in production

Home networks and mobile carriers rarely block port 443, and one certificate covers everything.
**Cost:** a few more bytes per message than plain MQTT.
