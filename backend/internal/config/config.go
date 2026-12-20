// Package config loads Watt settings from environment variables.
// A .env file (in the working dir or its parent) is loaded first if present;
// real environment variables always win over values in the file.
package config

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// API holds settings for the cloud API server (cmd/api).
type API struct {
	HTTPAddr     string
	LogLevel     slog.Level
	DatabaseURL  string
	JWTSecret    []byte
	JWTTTL       time.Duration
	SecretsKey   []byte // AES-256 key for device secrets at rest
	MetricsAddr  string // empty disables the metrics listener
	TrustProxy   bool   // take the client address from X-Forwarded-For
	MQTT         MQTT
	OpenMeteoURL string
}

// MQTT holds broker connection settings shared by the API and the edge agent.
type MQTT struct {
	URL      string
	Username string
	Password string
}

// Edge holds settings for the on-premise edge agent (cmd/edge).
type Edge struct {
	LogLevel     slog.Level
	HomeID       string
	DeviceSecret []byte
	ModbusURL    string
	RegisterMap  string
	PollInterval time.Duration
	MQTT         MQTT
}

// Sim holds settings for the virtual inverter (cmd/simulator).
type Sim struct {
	LogLevel   slog.Level
	Listen     string
	PVKWp      float64
	BatteryKWh float64
	Lat        float64
	Lon        float64
}

// LoadDotEnv loads the first .env file found in "." or "..".
// Missing files are not an error. A UTF-8 BOM (added by some Windows editors)
// is stripped, and variables already set in the environment are not overridden.
func LoadDotEnv() error {
	for _, p := range []string{".env", "../.env"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
		vals, err := godotenv.UnmarshalBytes(raw)
		if err != nil {
			return fmt.Errorf("parse %s: %w", p, err)
		}
		for k, v := range vals {
			if _, exists := os.LookupEnv(k); !exists {
				_ = os.Setenv(k, v)
			}
		}
		return nil
	}
	return nil
}

// LoadAPI reads and validates API server configuration.
func LoadAPI() (API, error) {
	r := &reader{}
	cfg := API{
		HTTPAddr:     r.str("WATT_HTTP_ADDR", ":8080"),
		LogLevel:     r.level("WATT_LOG_LEVEL", slog.LevelInfo),
		DatabaseURL:  r.required("WATT_DATABASE_URL"),
		JWTSecret:    []byte(r.required("WATT_JWT_SECRET")),
		JWTTTL:       r.duration("WATT_JWT_TTL", 15*time.Minute),
		SecretsKey:   r.key("WATT_SECRETS_KEY"),
		MetricsAddr:  r.str("WATT_METRICS_ADDR", ""),
		TrustProxy:   r.boolean("WATT_TRUST_PROXY", false),
		MQTT:         r.mqtt(),
		OpenMeteoURL: r.str("WATT_OPENMETEO_URL", "https://api.open-meteo.com/v1/forecast"),
	}
	if len(cfg.JWTSecret) > 0 && len(cfg.JWTSecret) < 32 {
		r.errs = append(r.errs, errors.New("WATT_JWT_SECRET must be at least 32 characters"))
	}
	return cfg, r.err()
}

// LoadEdge reads and validates edge agent configuration.
func LoadEdge() (Edge, error) {
	r := &reader{}
	cfg := Edge{
		LogLevel:     r.level("WATT_LOG_LEVEL", slog.LevelInfo),
		HomeID:       r.required("WATT_EDGE_HOME_ID"),
		DeviceSecret: []byte(r.required("WATT_EDGE_DEVICE_SECRET")),
		ModbusURL:    r.str("WATT_EDGE_MODBUS_URL", "tcp://localhost:5020"),
		RegisterMap:  r.str("WATT_EDGE_REGISTER_MAP", "configs/inverters/generic_hybrid.yaml"),
		PollInterval: r.duration("WATT_EDGE_POLL_INTERVAL", 5*time.Second),
		MQTT:         r.mqtt(),
	}
	// Energy totals are integrated per minute, so every minute needs a reading.
	if cfg.PollInterval < time.Second || cfg.PollInterval > time.Minute {
		r.errs = append(r.errs, errors.New("WATT_EDGE_POLL_INTERVAL must be between 1s and 1m"))
	}
	return cfg, r.err()
}

// LoadSim reads simulator configuration.
func LoadSim() (Sim, error) {
	r := &reader{}
	cfg := Sim{
		LogLevel:   r.level("WATT_LOG_LEVEL", slog.LevelInfo),
		Listen:     r.str("WATT_SIM_LISTEN", "tcp://0.0.0.0:5020"),
		PVKWp:      r.float("WATT_SIM_PV_KWP", 5.0),
		BatteryKWh: r.float("WATT_SIM_BATTERY_KWH", 10.0),
		Lat:        r.float("WATT_SIM_LAT", 31.5204),
		Lon:        r.float("WATT_SIM_LON", 74.3587),
	}
	if cfg.PVKWp <= 0 || cfg.BatteryKWh <= 0 {
		r.errs = append(r.errs, errors.New("WATT_SIM_PV_KWP and WATT_SIM_BATTERY_KWH must be > 0"))
	}
	return cfg, r.err()
}

// reader accumulates parse errors so all problems are reported at once.
type reader struct{ errs []error }

func (r *reader) err() error { return errors.Join(r.errs...) }

func (r *reader) str(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func (r *reader) required(key string) string {
	v := r.str(key, "")
	if v == "" {
		r.errs = append(r.errs, fmt.Errorf("%s is required", key))
	}
	return v
}

// key reads a required 32-byte key written as 64 hex characters.
func (r *reader) key(name string) []byte {
	v := r.required(name)
	if v == "" {
		return nil
	}
	b, err := hex.DecodeString(v)
	if err != nil || len(b) != 32 {
		r.errs = append(r.errs, fmt.Errorf("%s must be 64 hexadecimal characters", name))
		return nil
	}
	return b
}

func (r *reader) boolean(key string, def bool) bool {
	v := r.str(key, "")
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s must be true or false", key))
		return def
	}
	return b
}

func (r *reader) duration(key string, def time.Duration) time.Duration {
	v := r.str(key, "")
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s: invalid duration %q", key, v))
		return def
	}
	return d
}

func (r *reader) float(key string, def float64) float64 {
	v := r.str(key, "")
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s: invalid number %q", key, v))
		return def
	}
	return f
}

func (r *reader) level(key string, def slog.Level) slog.Level {
	v := r.str(key, "")
	if v == "" {
		return def
	}
	var l slog.Level
	if err := l.UnmarshalText([]byte(v)); err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s: invalid log level %q", key, v))
		return def
	}
	return l
}

func (r *reader) mqtt() MQTT {
	return MQTT{
		URL:      r.str("WATT_MQTT_URL", "tcp://localhost:1883"),
		Username: r.str("WATT_MQTT_USERNAME", ""),
		Password: r.str("WATT_MQTT_PASSWORD", ""),
	}
}
