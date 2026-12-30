// Package query validates schema-aware dashboard queries and executes them
// against dana's event store without exposing raw SQL.
package query

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Options are the engine's hard limits.
type Options struct {
	MaxRangeDays int
	MaxRows      int
	MaxRawRows   int
	MaxScanRows  int
}

// Engine executes read-only analytics queries.
type Engine struct {
	DB      *sql.DB
	Options Options
	Now     func() time.Time
}

// New creates an Engine.
func New(db *sql.DB, opts Options) *Engine {
	return &Engine{DB: db, Options: opts, Now: time.Now}
}

// Issue is a query validation problem.
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ValidationError is returned for invalid query requests.
type ValidationError struct {
	Issues []Issue `json:"issues"`
}

func (e *ValidationError) Error() string {
	if len(e.Issues) == 0 {
		return "invalid query"
	}
	return fmt.Sprintf("invalid query: %s: %s", e.Issues[0].Path, e.Issues[0].Message)
}

// ScanLimitError is returned when a query would inspect too many events.
type ScanLimitError struct {
	Scanned int64
	Limit   int
}

func (e *ScanLimitError) Error() string {
	return fmt.Sprintf("query would scan %d events, exceeding the limit of %d; narrow the time range or add filters", e.Scanned, e.Limit)
}

// Filter is one predicate on a payload field.
type Filter struct {
	Field string          `json:"field"`
	Op    string          `json:"op"`
	Value json.RawMessage `json:"value"`
}

// TimeRange is a half-open interval [From, To). Missing bounds default to the last 7 days.
// All selects every stored event regardless of its timestamp and cannot be combined with From/To.
type TimeRange struct {
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	All  bool   `json:"all,omitempty"`
}

// Metric is an aggregate computed on one field.
type Metric struct {
	Op    string `json:"op"`
	Field string `json:"field,omitempty"`
	As    string `json:"as,omitempty"`
}

// Request is a dashboard analytics query.
type Request struct {
	Op       string     `json:"op"`
	Event    string     `json:"event"`
	Filters  []Filter   `json:"filters,omitempty"`
	Range    *TimeRange `json:"range,omitempty"`
	Metrics  []Metric   `json:"metrics,omitempty"`
	GroupBy  []string   `json:"group_by,omitempty"`
	Interval string     `json:"interval,omitempty"`
	Limit    int        `json:"limit,omitempty"`
	Offset   int        `json:"offset,omitempty"`
	Search   string     `json:"search,omitempty"`
	Field    string     `json:"field,omitempty"`
	Bins     int        `json:"bins,omitempty"`
	Fields   []string   `json:"fields,omitempty"`
}

// Meta describes the executed scope.
type Meta struct {
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	All      bool   `json:"all,omitempty"`
	Scanned  int64  `json:"scanned"`
	Limit    int    `json:"limit,omitempty"`
	Offset   int    `json:"offset,omitempty"`
	Interval string `json:"interval,omitempty"`
}

// Response is the common query response envelope.
type Response struct {
	Op             string `json:"op"`
	SchemaRevision int    `json:"schema_revision"`
	Meta           Meta   `json:"meta"`
	Data           any    `json:"data"`
}

// SummaryData holds the values for a summary query.
type SummaryData struct {
	Values map[string]any `json:"values"`
}

// GroupedRow is one time bucket or group in a timeseries/breakdown result.
type GroupedRow struct {
	Bucket string         `json:"bucket,omitempty"`
	Group  map[string]any `json:"group"`
	Values map[string]any `json:"values"`
}

// GroupedData holds grouped query rows.
type GroupedData struct {
	Rows      []GroupedRow `json:"rows"`
	Truncated bool         `json:"truncated"`
}

// HistogramBucket is one distribution bin.
type HistogramBucket struct {
	Lower float64 `json:"lower"`
	Upper float64 `json:"upper"`
	Count int64   `json:"count"`
}

// DistributionStats summarizes the numeric field used for a distribution.
type DistributionStats struct {
	Count int64    `json:"count"`
	Min   *float64 `json:"min"`
	Max   *float64 `json:"max"`
	Avg   *float64 `json:"avg"`
	P50   *float64 `json:"p50"`
	P90   *float64 `json:"p90"`
	P95   *float64 `json:"p95"`
	P99   *float64 `json:"p99"`
}

// DistributionData holds histogram buckets and summary statistics.
type DistributionData struct {
	Buckets []HistogramBucket `json:"buckets"`
	Stats   DistributionStats `json:"stats"`
}

// EventRow is one raw event selected by a rows query.
type EventRow struct {
	EventID    string         `json:"event_id"`
	DeviceID   string         `json:"device_id"`
	OccurredAt string         `json:"occurred_at"`
	Data       map[string]any `json:"data"`
}

// RowsData holds raw event rows.
type RowsData struct {
	Rows      []EventRow `json:"rows"`
	Truncated bool       `json:"truncated"`
}
