-- 005_outages: neighbourhood geohash on homes + outage events.

-- Geohash encoder (identical to outage.Encode in Go). IMMUTABLE so it can
-- back a generated column: a home's cell is always consistent with lat/lon.
CREATE OR REPLACE FUNCTION geohash_encode(p_lat DOUBLE PRECISION, p_lon DOUBLE PRECISION, p_len INT)
RETURNS TEXT
LANGUAGE plpgsql IMMUTABLE STRICT PARALLEL SAFE AS $$
DECLARE
    alphabet CONSTANT TEXT := '0123456789bcdefghjkmnpqrstuvwxyz';
    lat_lo DOUBLE PRECISION := -90;
    lat_hi DOUBLE PRECISION := 90;
    lon_lo DOUBLE PRECISION := -180;
    lon_hi DOUBLE PRECISION := 180;
    mid    DOUBLE PRECISION;
    is_lon BOOLEAN := true;
    nbits  INT := 0;
    ch     INT := 0;
    result TEXT := '';
BEGIN
    WHILE length(result) < p_len LOOP
        IF is_lon THEN
            mid := (lon_lo + lon_hi) / 2;
            IF p_lon >= mid THEN ch := ch * 2 + 1; lon_lo := mid;
            ELSE ch := ch * 2; lon_hi := mid; END IF;
        ELSE
            mid := (lat_lo + lat_hi) / 2;
            IF p_lat >= mid THEN ch := ch * 2 + 1; lat_lo := mid;
            ELSE ch := ch * 2; lat_hi := mid; END IF;
        END IF;
        is_lon := NOT is_lon;
        nbits := nbits + 1;
        IF nbits = 5 THEN
            result := result || substr(alphabet, ch + 1, 1);
            nbits := 0;
            ch := 0;
        END IF;
    END LOOP;
    RETURN result;
END;
$$;

ALTER TABLE homes ADD COLUMN geohash TEXT GENERATED ALWAYS AS (geohash_encode(lat, lon, 7)) STORED;
CREATE INDEX homes_geohash_idx ON homes (geohash text_pattern_ops);

-- One row per outage seen by one home.
--   detected: edge telemetry showed grid voltage loss (debounced)
--   reported: the user tapped "power is out" in the app
CREATE TABLE outage_events (
    id          BIGSERIAL PRIMARY KEY,
    home_id     UUID        NOT NULL REFERENCES homes(id) ON DELETE CASCADE,
    geohash     TEXT        NOT NULL,
    source      TEXT        NOT NULL CHECK (source IN ('detected', 'reported')),
    started_at  TIMESTAMPTZ NOT NULL,
    ended_at    TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (ended_at IS NULL OR ended_at >= started_at)
);
-- At most one open event per home and source.
CREATE UNIQUE INDEX outage_events_one_open_idx ON outage_events (home_id, source) WHERE ended_at IS NULL;
CREATE INDEX outage_events_area_idx ON outage_events (geohash text_pattern_ops, started_at DESC);
CREATE INDEX outage_events_home_idx ON outage_events (home_id, started_at DESC);
