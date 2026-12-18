-- 006_plans_commands: per-home tariff/autopilot settings, optimised plans,
-- and the audit trail of commands sent to edge agents.

-- Defaults are illustrative Pakistani residential values (PKR/kWh); every
-- user should enter the rates from their own bill.
CREATE TABLE home_settings (
    home_id             UUID PRIMARY KEY REFERENCES homes(id) ON DELETE CASCADE,
    autopilot           BOOLEAN          NOT NULL DEFAULT false,
    import_offpeak_rate DOUBLE PRECISION NOT NULL DEFAULT 45 CHECK (import_offpeak_rate >= 0),
    import_peak_rate    DOUBLE PRECISION NOT NULL DEFAULT 56 CHECK (import_peak_rate >= 0),
    peak_start_hour     INT              NOT NULL DEFAULT 18 CHECK (peak_start_hour BETWEEN 0 AND 23),
    peak_end_hour       INT              NOT NULL DEFAULT 22 CHECK (peak_end_hour BETWEEN 0 AND 24),
    export_rate         DOUBLE PRECISION NOT NULL DEFAULT 10 CHECK (export_rate >= 0),
    -- What an hour without power costs the household per kWh not served
    -- (generator fuel, spoiled food, lost work). Drives backup reserve.
    outage_cost_rate    DOUBLE PRECISION NOT NULL DEFAULT 120 CHECK (outage_cost_rate >= 0),
    -- Battery degradation per kWh cycled (pack price / lifetime throughput).
    battery_wear_rate   DOUBLE PRECISION NOT NULL DEFAULT 6 CHECK (battery_wear_rate >= 0),
    updated_at          TIMESTAMPTZ      NOT NULL DEFAULT now()
);
CREATE TRIGGER home_settings_updated_at BEFORE UPDATE ON home_settings
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE plans (
    id             BIGSERIAL PRIMARY KEY,
    home_id        UUID             NOT NULL REFERENCES homes(id) ON DELETE CASCADE,
    created_at     TIMESTAMPTZ      NOT NULL DEFAULT now(),
    horizon_start  TIMESTAMPTZ      NOT NULL,
    initial_soc    DOUBLE PRECISION NOT NULL,
    expected_cost  DOUBLE PRECISION NOT NULL,
    baseline_cost  DOUBLE PRECISION NOT NULL,
    steps          JSONB            NOT NULL,
    notes          JSONB            NOT NULL DEFAULT '[]'
);
CREATE INDEX plans_home_created_idx ON plans (home_id, created_at DESC);

CREATE TABLE commands (
    id             UUID PRIMARY KEY,
    home_id        UUID        NOT NULL REFERENCES homes(id) ON DELETE CASCADE,
    plan_id        BIGINT      REFERENCES plans(id) ON DELETE SET NULL,
    mode           TEXT        NOT NULL,
    power_w        DOUBLE PRECISION NOT NULL,
    min_soc        DOUBLE PRECISION NOT NULL,
    issued_at      TIMESTAMPTZ NOT NULL,
    expires_at     TIMESTAMPTZ NOT NULL,
    status         TEXT        NOT NULL DEFAULT 'sent'
                   CHECK (status IN ('sent', 'applied', 'rejected', 'expired', 'failed')),
    status_reason  TEXT        NOT NULL DEFAULT '',
    acked_at       TIMESTAMPTZ
);
CREATE INDEX commands_home_issued_idx ON commands (home_id, issued_at DESC);
CREATE INDEX commands_pending_idx ON commands (expires_at) WHERE status = 'sent';
