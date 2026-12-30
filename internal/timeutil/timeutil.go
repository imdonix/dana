// Package timeutil defines dana's canonical UTC timestamp representation.
// Stored timestamps use a fixed-width layout so SQLite string comparisons are chronological.
package timeutil

import "time"

// Layout is RFC3339 in UTC with a fixed nine-digit fractional second.
const Layout = "2006-01-02T15:04:05.000000000Z"

// Format returns the canonical stored representation of t.
func Format(t time.Time) string {
	return t.UTC().Format(Layout)
}

// Parse parses any RFC3339 timestamp, including fractional seconds and offsets.
func Parse(s string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, s)
}
