-- 002_auth_homes: users, refresh tokens, homes (solar system specs).

CREATE TABLE users (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email         CITEXT NOT NULL UNIQUE,
    name          TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TRIGGER users_updated_at BEFORE UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Opaque refresh tokens; only a SHA-256 hash is stored.
-- Tokens rotate on every use; all tokens from one login share a family_id so
-- replay of an already-used token revokes the whole family (theft detection).
CREATE TABLE refresh_tokens (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    family_id   UUID NOT NULL,
    token_hash  BYTEA NOT NULL UNIQUE,
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX refresh_tokens_family_idx ON refresh_tokens (family_id);
CREATE INDEX refresh_tokens_user_idx ON refresh_tokens (user_id);

CREATE TABLE homes (
    id                       UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id                 UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name                     TEXT NOT NULL,
    lat                      DOUBLE PRECISION NOT NULL CHECK (lat BETWEEN -90 AND 90),
    lon                      DOUBLE PRECISION NOT NULL CHECK (lon BETWEEN -180 AND 180),
    timezone                 TEXT NOT NULL DEFAULT 'Asia/Karachi',
    pv_kwp                   DOUBLE PRECISION NOT NULL CHECK (pv_kwp > 0),
    panel_tilt_deg           DOUBLE PRECISION NOT NULL DEFAULT 20 CHECK (panel_tilt_deg BETWEEN 0 AND 90),
    panel_azimuth_deg        DOUBLE PRECISION NOT NULL DEFAULT 180 CHECK (panel_azimuth_deg >= 0 AND panel_azimuth_deg < 360),
    battery_kwh              DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (battery_kwh >= 0),
    battery_max_charge_kw    DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (battery_max_charge_kw >= 0),
    battery_max_discharge_kw DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (battery_max_discharge_kw >= 0),
    battery_min_soc          DOUBLE PRECISION NOT NULL DEFAULT 20 CHECK (battery_min_soc BETWEEN 0 AND 90),
    battery_round_trip_eff   DOUBLE PRECISION NOT NULL DEFAULT 0.9 CHECK (battery_round_trip_eff > 0.5 AND battery_round_trip_eff <= 1),
    inverter_max_kw          DOUBLE PRECISION NOT NULL CHECK (inverter_max_kw > 0),
    register_map             TEXT NOT NULL DEFAULT 'generic_hybrid',
    -- Shared HMAC key between the cloud and this home's edge agent.
    -- Production: encrypt at rest (KMS envelope encryption).
    device_secret            BYTEA NOT NULL,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX homes_owner_idx ON homes (owner_id);
CREATE TRIGGER homes_updated_at BEFORE UPDATE ON homes
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
