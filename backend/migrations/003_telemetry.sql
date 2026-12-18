-- 003_telemetry: raw inverter telemetry (hypertable) and edge device status.
--
-- Sign conventions (watts):
--   grid_w     > 0 importing from grid,  < 0 exporting to grid
--   battery_w  > 0 discharging to home,  < 0 charging

CREATE TABLE telemetry (
    home_id          UUID        NOT NULL REFERENCES homes(id) ON DELETE CASCADE,
    ts               TIMESTAMPTZ NOT NULL,
    pv_w             REAL        NOT NULL,
    load_w           REAL        NOT NULL,
    grid_w           REAL        NOT NULL,
    battery_w        REAL        NOT NULL,
    battery_soc      REAL        NOT NULL,
    grid_voltage_v   REAL        NOT NULL,
    inverter_temp_c  REAL,
    grid_available   BOOLEAN     NOT NULL,
    PRIMARY KEY (home_id, ts)
);

SELECT create_hypertable('telemetry', 'ts', chunk_time_interval => INTERVAL '1 day');

-- Columnar compression for chunks older than 7 days (~10-20x smaller),
-- segmented by home so per-home range queries stay fast.
ALTER TABLE telemetry SET (
    timescaledb.compress,
    timescaledb.compress_segmentby = 'home_id',
    timescaledb.compress_orderby   = 'ts DESC'
);
SELECT add_compression_policy('telemetry', INTERVAL '7 days');

CREATE TABLE device_status (
    home_id        UUID PRIMARY KEY REFERENCES homes(id) ON DELETE CASCADE,
    online         BOOLEAN     NOT NULL DEFAULT false,
    agent_version  TEXT        NOT NULL DEFAULT '',
    last_seq       BIGINT      NOT NULL DEFAULT 0,
    last_seen_at   TIMESTAMPTZ,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TRIGGER device_status_updated_at BEFORE UPDATE ON device_status
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
