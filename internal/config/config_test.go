package config

import (
	"strings"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	valid := Default()
	valid.MasterKey = strings.Repeat("k", 32)
	if err := valid.Validate(); err != nil {
		t.Fatalf("default with master key should validate: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"missing master", func(c *Config) { c.MasterKey = "" }, "DANA_MASTER_KEY"},
		{"short master", func(c *Config) { c.MasterKey = strings.Repeat("k", 31) }, "at least 32"},
		{"empty addr", func(c *Config) { c.Addr = " " }, "DANA_ADDR"},
		{"empty db path", func(c *Config) { c.DBPath = "" }, "DANA_DB_PATH"},
		{"zero ingest bytes", func(c *Config) { c.MaxIngestBytes = 0 }, "DANA_MAX_INGEST_BYTES"},
		{"zero batch", func(c *Config) { c.MaxIngestBatch = 0 }, "DANA_MAX_INGEST_BATCH"},
		{"negative skew", func(c *Config) { c.MaxFutureSkew = -time.Second }, "must not be negative"},
		{"negative age", func(c *Config) { c.MaxEventAge = -time.Second }, "must not be negative"},
		{"negative rate", func(c *Config) { c.IngestRatePerSec = -1 }, "DANA_INGEST_RATE_PER_SEC"},
		{"zero burst with rate", func(c *Config) { c.IngestBurst = 0 }, "DANA_INGEST_BURST"},
		{"zero raw rows", func(c *Config) { c.QueryMaxRawRows = 0 }, "query limits"},
		{"raw rows exceed rows", func(c *Config) { c.QueryMaxRawRows = c.QueryMaxRows + 1 }, "must not exceed"},
		{"zero timeout", func(c *Config) { c.QueryTimeout = 0 }, "DANA_QUERY_TIMEOUT"},
		{"bad log level", func(c *Config) { c.LogLevel = "trace" }, "DANA_LOG_LEVEL"},
		{"bad public url", func(c *Config) { c.PublicURL = "dana.example.com" }, "DANA_PUBLIC_URL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := Default()
			c.MasterKey = strings.Repeat("k", 32)
			tc.mutate(&c)
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() error = %v, want substring %q", err, tc.want)
			}
		})
	}

	// Zero rate disables the burst requirement.
	c := valid
	c.IngestRatePerSec = 0
	c.IngestBurst = 0
	if err := c.Validate(); err != nil {
		t.Fatalf("disabled rate limit config should validate: %v", err)
	}
}

func TestLoadFromEnvironment(t *testing.T) {
	t.Setenv("DANA_MASTER_KEY", strings.Repeat("m", 40))
	t.Setenv("DANA_ADDR", "127.0.0.1:9999")
	t.Setenv("DANA_DB_PATH", "/tmp/dana-config-test.db")
	t.Setenv("DANA_PUBLIC_URL", "https://dana.example.com/")
	t.Setenv("DANA_QUERY_TIMEOUT", "1500ms")
	t.Setenv("DANA_MAX_INGEST_BATCH", "7")
	t.Setenv("DANA_INGEST_RATE_PER_SEC", "2.5")
	t.Setenv("DANA_LOG_LEVEL", "DEBUG")
	for _, key := range []string{
		"DANA_MAX_INGEST_BYTES", "DANA_MAX_FUTURE_SKEW", "DANA_MAX_EVENT_AGE", "DANA_INGEST_BURST",
		"DANA_MAX_SCHEMA_BYTES", "DANA_MAX_DASHBOARD_BYTES", "DANA_QUERY_MAX_RANGE_DAYS",
		"DANA_QUERY_MAX_ROWS", "DANA_QUERY_MAX_RAW_ROWS", "DANA_QUERY_MAX_SCAN_ROWS",
	} {
		t.Setenv(key, "")
	}

	c, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if c.Addr != "127.0.0.1:9999" || c.DBPath != "/tmp/dana-config-test.db" || c.PublicURL != "https://dana.example.com" {
		t.Fatalf("loaded basic config = %+v", c)
	}
	if c.QueryTimeout != 1500*time.Millisecond || c.MaxIngestBatch != 7 || c.IngestRatePerSec != 2.5 || c.LogLevel != "debug" {
		t.Fatalf("loaded overrides = %+v", c)
	}
	if c.MaxDashboardBytes != 1024*1024 || c.QueryTimeout != 1500*time.Millisecond {
		t.Fatalf("loaded defaults = %+v", c)
	}

	t.Setenv("DANA_QUERY_TIMEOUT", "fast")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DANA_QUERY_TIMEOUT") {
		t.Fatalf("bad duration error = %v", err)
	}
	t.Setenv("DANA_QUERY_TIMEOUT", "15s")
	t.Setenv("DANA_MASTER_KEY", "too-short")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DANA_MASTER_KEY") {
		t.Fatalf("short master error = %v", err)
	}
}
