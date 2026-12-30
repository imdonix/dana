// Package config loads dana's deployment-level configuration from the environment.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// MinMasterKeyLength is the minimum accepted master key length in bytes.
const MinMasterKeyLength = 32

// Config holds all runtime settings.
type Config struct {
	Addr              string
	DBPath            string
	MasterKey         string
	PublicURL         string
	MaxIngestBytes    int64
	MaxIngestBatch    int
	MaxFutureSkew     time.Duration
	MaxEventAge       time.Duration
	IngestRatePerSec  float64
	IngestBurst       int
	MaxSchemaBytes    int
	MaxDashboardBytes int
	QueryMaxRangeDays int
	QueryMaxRows      int
	QueryMaxRawRows   int
	QueryMaxScanRows  int
	QueryTimeout      time.Duration
	LogLevel          string
}

// Default returns a configuration with all non-secret defaults populated.
func Default() Config {
	return Config{
		Addr:              ":8080",
		DBPath:            "./dana.db",
		MaxIngestBytes:    256 * 1024,
		MaxIngestBatch:    100,
		MaxFutureSkew:     5 * time.Minute,
		MaxEventAge:       0,
		IngestRatePerSec:  50,
		IngestBurst:       100,
		MaxSchemaBytes:    256 * 1024,
		MaxDashboardBytes: 1024 * 1024,
		QueryMaxRangeDays: 366,
		QueryMaxRows:      1000,
		QueryMaxRawRows:   200,
		QueryMaxScanRows:  250000,
		QueryTimeout:      15 * time.Second,
		LogLevel:          "info",
	}
}

// Load reads the configuration from the environment, applies defaults, and validates it.
func Load() (Config, error) {
	c := Default()
	c.Addr = env("DANA_ADDR", c.Addr)
	c.DBPath = env("DANA_DB_PATH", c.DBPath)
	c.MasterKey = os.Getenv("DANA_MASTER_KEY")
	c.PublicURL = strings.TrimRight(env("DANA_PUBLIC_URL", ""), "/")
	c.LogLevel = strings.ToLower(env("DANA_LOG_LEVEL", c.LogLevel))

	var err error
	if c.MaxIngestBytes, err = envInt64("DANA_MAX_INGEST_BYTES", c.MaxIngestBytes); err != nil {
		return Config{}, err
	}
	if c.MaxIngestBatch, err = envInt("DANA_MAX_INGEST_BATCH", c.MaxIngestBatch); err != nil {
		return Config{}, err
	}
	if c.MaxFutureSkew, err = envDuration("DANA_MAX_FUTURE_SKEW", c.MaxFutureSkew); err != nil {
		return Config{}, err
	}
	if c.MaxEventAge, err = envDuration("DANA_MAX_EVENT_AGE", c.MaxEventAge); err != nil {
		return Config{}, err
	}
	if c.IngestRatePerSec, err = envFloat("DANA_INGEST_RATE_PER_SEC", c.IngestRatePerSec); err != nil {
		return Config{}, err
	}
	if c.IngestBurst, err = envInt("DANA_INGEST_BURST", c.IngestBurst); err != nil {
		return Config{}, err
	}
	if c.MaxSchemaBytes, err = envInt("DANA_MAX_SCHEMA_BYTES", c.MaxSchemaBytes); err != nil {
		return Config{}, err
	}
	if c.MaxDashboardBytes, err = envInt("DANA_MAX_DASHBOARD_BYTES", c.MaxDashboardBytes); err != nil {
		return Config{}, err
	}
	if c.QueryMaxRangeDays, err = envInt("DANA_QUERY_MAX_RANGE_DAYS", c.QueryMaxRangeDays); err != nil {
		return Config{}, err
	}
	if c.QueryMaxRows, err = envInt("DANA_QUERY_MAX_ROWS", c.QueryMaxRows); err != nil {
		return Config{}, err
	}
	if c.QueryMaxRawRows, err = envInt("DANA_QUERY_MAX_RAW_ROWS", c.QueryMaxRawRows); err != nil {
		return Config{}, err
	}
	if c.QueryMaxScanRows, err = envInt("DANA_QUERY_MAX_SCAN_ROWS", c.QueryMaxScanRows); err != nil {
		return Config{}, err
	}
	if c.QueryTimeout, err = envDuration("DANA_QUERY_TIMEOUT", c.QueryTimeout); err != nil {
		return Config{}, err
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Validate checks invariants and secrets.
func (c Config) Validate() error {
	if strings.TrimSpace(c.Addr) == "" {
		return fmt.Errorf("DANA_ADDR must not be empty")
	}
	if strings.TrimSpace(c.DBPath) == "" {
		return fmt.Errorf("DANA_DB_PATH must not be empty")
	}
	if len(c.MasterKey) < MinMasterKeyLength {
		return fmt.Errorf("DANA_MASTER_KEY must be set and at least %d characters long", MinMasterKeyLength)
	}
	if c.MaxIngestBytes < 1 {
		return fmt.Errorf("DANA_MAX_INGEST_BYTES must be positive")
	}
	if c.MaxIngestBatch < 1 {
		return fmt.Errorf("DANA_MAX_INGEST_BATCH must be positive")
	}
	if c.MaxFutureSkew < 0 || c.MaxEventAge < 0 {
		return fmt.Errorf("DANA_MAX_FUTURE_SKEW and DANA_MAX_EVENT_AGE must not be negative")
	}
	if c.IngestRatePerSec < 0 {
		return fmt.Errorf("DANA_INGEST_RATE_PER_SEC must not be negative")
	}
	if c.IngestRatePerSec > 0 && c.IngestBurst < 1 {
		return fmt.Errorf("DANA_INGEST_BURST must be positive when rate limiting is enabled")
	}
	if c.MaxSchemaBytes < 1 || c.MaxDashboardBytes < 1 {
		return fmt.Errorf("DANA_MAX_SCHEMA_BYTES and DANA_MAX_DASHBOARD_BYTES must be positive")
	}
	if c.QueryMaxRangeDays < 1 || c.QueryMaxRows < 1 || c.QueryMaxRawRows < 1 || c.QueryMaxScanRows < 1 {
		return fmt.Errorf("query limits must be positive")
	}
	if c.QueryMaxRawRows > c.QueryMaxRows {
		return fmt.Errorf("DANA_QUERY_MAX_RAW_ROWS must not exceed DANA_QUERY_MAX_ROWS")
	}
	if c.QueryTimeout <= 0 {
		return fmt.Errorf("DANA_QUERY_TIMEOUT must be positive")
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("DANA_LOG_LEVEL must be one of debug, info, warn, error")
	}
	if c.PublicURL != "" && !strings.HasPrefix(c.PublicURL, "http://") && !strings.HasPrefix(c.PublicURL, "https://") {
		return fmt.Errorf("DANA_PUBLIC_URL must start with http:// or https://")
	}
	return nil
}

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	return n, nil
}

func envInt64(key string, fallback int64) (int64, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", key, err)
	}
	return n, nil
}

func envFloat(key string, fallback float64) (float64, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be a number: %w", key, err)
	}
	return n, nil
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration such as 30s or 5m: %w", key, err)
	}
	return d, nil
}
