-- 004_forecasts: generated 48h solar + load forecasts.
-- Slots are stored as JSONB: forecasts are always read and written whole,
-- and old forecasts are kept (7 days) to measure forecast accuracy.

CREATE TABLE forecasts (
    id            BIGSERIAL PRIMARY KEY,
    home_id       UUID        NOT NULL REFERENCES homes(id) ON DELETE CASCADE,
    generated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    horizon_start TIMESTAMPTZ NOT NULL,
    model         JSONB       NOT NULL,
    slots         JSONB       NOT NULL
);
CREATE INDEX forecasts_home_generated_idx ON forecasts (home_id, generated_at DESC);
