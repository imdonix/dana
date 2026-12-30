package query

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/imdonix/dana/internal/schema"
)

// Query validates and executes one analytics request for an application.
func (e *Engine) Query(ctx context.Context, appID string, schemaRevision int, sc *schema.Schema, req Request) (*Response, error) {
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	c, err := compile(req, sc, appID, now().UTC(), e.Options)
	if err != nil {
		return nil, err
	}

	var scanned int64
	if err := e.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE `+c.where, c.whereArgs...).Scan(&scanned); err != nil {
		return nil, fmt.Errorf("count query scope: %w", err)
	}
	if scanned > int64(e.Options.MaxScanRows) {
		return nil, &ScanLimitError{Scanned: scanned, Limit: e.Options.MaxScanRows}
	}

	meta := Meta{Scanned: scanned, All: c.allTime}
	if !c.allTime {
		meta.From = c.from
		meta.To = c.to
	}
	if c.op == "timeseries" || c.op == "breakdown" || c.op == "rows" {
		meta.Limit = c.limit
	}
	if c.op == "rows" {
		meta.Offset = c.offset
	}
	if c.op == "timeseries" {
		meta.Interval = c.interval
	}

	var data any
	switch c.op {
	case "summary":
		data, err = e.executeSummary(ctx, c)
	case "timeseries", "breakdown":
		data, err = e.executeGrouped(ctx, c)
	case "distribution":
		data, err = e.executeDistribution(ctx, c)
	case "rows":
		data, err = e.executeRows(ctx, c)
	default:
		err = fmt.Errorf("unsupported query op %q", c.op)
	}
	if err != nil {
		return nil, err
	}
	return &Response{Op: c.op, SchemaRevision: schemaRevision, Meta: meta, Data: data}, nil
}

func (e *Engine) executeSummary(ctx context.Context, c *compiledQuery) (*SummaryData, error) {
	values := make(map[string]any, len(c.metrics))
	for _, m := range c.metrics {
		values[m.alias] = nil
	}

	// Non-percentile aggregates run in SQL.
	selectParts := make([]string, 0, len(c.metrics))
	selectArgs := make([]any, 0, len(c.metrics))
	nonPct := make([]int, 0, len(c.metrics))
	for i, m := range c.metrics {
		if m.isPct {
			continue
		}
		expr, args := aggregateExpr(m, "m"+strconv.Itoa(i))
		selectParts = append(selectParts, expr)
		selectArgs = append(selectArgs, args...)
		nonPct = append(nonPct, i)
	}
	if len(selectParts) > 0 {
		query := `SELECT ` + strings.Join(selectParts, ", ") + ` FROM events WHERE ` + c.where
		args := append(append([]any{}, selectArgs...), c.whereArgs...)
		rowVals, err := scanOneRow(e.DB.QueryRowContext(ctx, query, args...), len(selectParts))
		if err != nil {
			return nil, fmt.Errorf("summary aggregate: %w", err)
		}
		for pos, metricIdx := range nonPct {
			values[c.metrics[metricIdx].alias] = normalizeSQLValue(rowVals[pos])
		}
	}

	// Percentiles are computed in Go from field values in the same scope.
	pctFields := make([]string, 0)
	pctSeen := make(map[string]struct{})
	hasPct := false
	for _, m := range c.metrics {
		if !m.isPct {
			continue
		}
		hasPct = true
		if _, ok := pctSeen[m.field]; !ok {
			pctSeen[m.field] = struct{}{}
			pctFields = append(pctFields, m.field)
		}
	}
	if hasPct {
		fieldValues := make(map[string][]float64, len(pctFields))
		for _, field := range pctFields {
			path := "$." + field
			query := `SELECT json_extract(payload_json, ?) FROM events WHERE ` + c.where +
				` AND json_extract(payload_json, ?) IS NOT NULL`
			args := make([]any, 0, len(c.whereArgs)+2)
			args = append(args, path)
			args = append(args, c.whereArgs...)
			args = append(args, path)
			vals, err := collectFloatColumn(ctx, e.DB, query, args)
			if err != nil {
				return nil, fmt.Errorf("summary percentile values: %w", err)
			}
			sort.Float64s(vals)
			fieldValues[field] = vals
		}
		for _, m := range c.metrics {
			if !m.isPct {
				continue
			}
			if vals := fieldValues[m.field]; len(vals) > 0 {
				values[m.alias] = percentile(vals, m.percentile)
			}
		}
	}
	return &SummaryData{Values: values}, nil
}

// groupedEntry is one output row while grouped metrics are assembled.
type groupedEntry struct {
	key    string
	bucket string
	group  map[string]any
	values map[string]any
	raw    map[string][]float64
}

func (e *Engine) executeGrouped(ctx context.Context, c *compiledQuery) (*GroupedData, error) {
	isTS := c.op == "timeseries"
	groupPaths := make([]any, len(c.groupBy))
	for i, name := range c.groupBy {
		groupPaths[i] = "$." + name
	}

	aggIdxs := make([]int, 0, len(c.metrics))
	pctFields := make([]string, 0)
	pctSeen := make(map[string]struct{})
	for i, m := range c.metrics {
		if m.isPct {
			if _, ok := pctSeen[m.field]; !ok {
				pctSeen[m.field] = struct{}{}
				pctFields = append(pctFields, m.field)
			}
		} else {
			aggIdxs = append(aggIdxs, i)
		}
	}

	entries := make([]*groupedEntry, 0)
	allowed := make(map[string]int)
	truncated := false
	groupCols := len(c.groupBy)
	if isTS {
		groupCols++
	}

	// Step 1: grouped SQL aggregates provide ordered keys and non-percentile values.
	if len(aggIdxs) > 0 {
		selectParts := make([]string, 0, groupCols+len(aggIdxs))
		selectArgs := make([]any, 0)
		if isTS {
			selectParts = append(selectParts, c.bucketExpr+" AS bucket")
		}
		for i, name := range c.groupBy {
			selectParts = append(selectParts, "json_extract(payload_json, ?) AS g"+strconv.Itoa(i))
			selectArgs = append(selectArgs, "$."+name)
		}
		for j, metricIdx := range aggIdxs {
			expr, args := aggregateExpr(c.metrics[metricIdx], "a"+strconv.Itoa(j))
			selectParts = append(selectParts, expr)
			selectArgs = append(selectArgs, args...)
		}

		query := `SELECT ` + strings.Join(selectParts, ", ") + ` FROM events WHERE ` + c.where
		query += ` GROUP BY ` + columnList(groupCols) + ` ORDER BY ` + columnList(groupCols) + ` LIMIT ?`
		args := make([]any, 0, len(selectArgs)+len(c.whereArgs)+1)
		args = append(args, selectArgs...)
		args = append(args, c.whereArgs...)
		args = append(args, c.limit+1)

		rows, err := e.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("grouped aggregates: %w", err)
		}
		err = func() error {
			defer rows.Close()
			for rows.Next() {
				vals, err := scanDynamicRow(rows, groupCols+len(aggIdxs))
				if err != nil {
					return err
				}
				entry, err := buildEntry(c, vals, isTS, groupCols, groupPaths)
				if err != nil {
					return err
				}
				for j, metricIdx := range aggIdxs {
					entry.values[c.metrics[metricIdx].alias] = normalizeSQLValue(vals[groupCols+j])
				}
				entries = append(entries, entry)
			}
			return rows.Err()
		}()
		if err != nil {
			return nil, fmt.Errorf("grouped aggregates: %w", err)
		}
		if len(entries) > c.limit {
			truncated = true
			entries = entries[:c.limit]
		}
		for i, entry := range entries {
			allowed[entry.key] = i
		}
	}

	// Step 2: percentiles require raw values per group. Only the first limit keys are kept.
	if len(pctFields) > 0 && (len(aggIdxs) == 0 || len(entries) > 0) {
		selectParts := make([]string, 0, groupCols+len(pctFields))
		selectArgs := make([]any, 0)
		if isTS {
			selectParts = append(selectParts, c.bucketExpr+" AS bucket")
		}
		for i, name := range c.groupBy {
			selectParts = append(selectParts, "json_extract(payload_json, ?) AS g"+strconv.Itoa(i))
			selectArgs = append(selectArgs, "$."+name)
		}
		for j, field := range pctFields {
			selectParts = append(selectParts, "json_extract(payload_json, ?) AS p"+strconv.Itoa(j))
			selectArgs = append(selectArgs, "$."+field)
		}

		query := `SELECT ` + strings.Join(selectParts, ", ") + ` FROM events WHERE ` + c.where +
			` ORDER BY ` + columnList(groupCols)
		args := append(append([]any{}, selectArgs...), c.whereArgs...)

		rows, err := e.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("grouped percentile values: %w", err)
		}
		rawIndex := make(map[string]int)
		err = func() error {
			defer rows.Close()
			for rows.Next() {
				vals, err := scanDynamicRow(rows, groupCols+len(pctFields))
				if err != nil {
					return err
				}
				entry, err := buildEntry(c, vals, isTS, groupCols, groupPaths)
				if err != nil {
					return err
				}
				var target *groupedEntry
				if len(aggIdxs) > 0 {
					idx, ok := allowed[entry.key]
					if !ok {
						continue
					}
					target = entries[idx]
				} else {
					idx, exists := rawIndex[entry.key]
					if !exists {
						if len(entries) >= c.limit {
							truncated = true
							break
						}
						idx = len(entries)
						rawIndex[entry.key] = idx
						entries = append(entries, entry)
					}
					target = entries[idx]
				}
				for j, field := range pctFields {
					if f, ok := toFloat64(vals[groupCols+j]); ok {
						if target.raw == nil {
							target.raw = make(map[string][]float64)
						}
						target.raw[field] = append(target.raw[field], f)
					}
				}
			}
			return rows.Err()
		}()
		if err != nil {
			return nil, fmt.Errorf("grouped percentile values: %w", err)
		}
		for _, entry := range entries {
			for field, rawVals := range entry.raw {
				sort.Float64s(rawVals)
				entry.raw[field] = rawVals
			}
			for _, m := range c.metrics {
				if !m.isPct {
					continue
				}
				if vals := entry.raw[m.field]; len(vals) > 0 {
					entry.values[m.alias] = percentile(vals, m.percentile)
				}
			}
		}
	}

	outRows := make([]GroupedRow, 0, len(entries))
	for _, entry := range entries {
		row := GroupedRow{Group: entry.group, Values: entry.values}
		if isTS {
			row.Bucket = entry.bucket
		}
		for k, v := range row.Values {
			row.Values[k] = normalizeSQLValue(v)
		}
		outRows = append(outRows, row)
	}
	return &GroupedData{Rows: outRows, Truncated: truncated}, nil
}

func buildEntry(c *compiledQuery, vals []any, isTS bool, groupCols int, groupPaths []any) (*groupedEntry, error) {
	offset := 0
	bucket := ""
	if isTS {
		var ok bool
		bucket, ok = vals[0].(string)
		if !ok {
			// A non-empty range bucket should never be NULL; convert defensively.
			if vals[0] == nil {
				return nil, errors.New("time bucket is NULL; occurred_at may not be a valid timestamp")
			}
			bucket = fmt.Sprint(vals[0])
		}
		offset = 1
	}
	groupVals := make([]any, len(c.groupBy))
	group := make(map[string]any, len(c.groupBy))
	for j := range c.groupBy {
		v := convertGroupValue(c.groupTypes[j], vals[offset+j])
		groupVals[j] = v
		group[c.groupBy[j]] = v
	}
	keyBytes, err := json.Marshal(groupVals)
	if err != nil {
		return nil, fmt.Errorf("encode group key: %w", err)
	}
	key := bucket + "\x00" + string(keyBytes)
	values := make(map[string]any, len(c.metrics))
	for _, m := range c.metrics {
		values[m.alias] = nil
	}
	return &groupedEntry{key: key, bucket: bucket, group: group, values: values}, nil
}

func (e *Engine) executeDistribution(ctx context.Context, c *compiledQuery) (*DistributionData, error) {
	path := "$." + c.distName
	query := `SELECT json_extract(payload_json, ?) FROM events WHERE ` + c.where +
		` AND json_extract(payload_json, ?) IS NOT NULL`
	args := make([]any, 0, len(c.whereArgs)+2)
	args = append(args, path)
	args = append(args, c.whereArgs...)
	args = append(args, path)
	values, err := collectFloatColumn(ctx, e.DB, query, args)
	if err != nil {
		return nil, fmt.Errorf("distribution values: %w", err)
	}

	stats := DistributionStats{Count: int64(len(values))}
	buckets := make([]HistogramBucket, 0, c.bins)
	if len(values) > 1 {
		sort.Float64s(values)
	}
	if len(values) > 0 {
		minV, maxV := values[0], values[len(values)-1]
		var sum float64
		for _, v := range values {
			sum += v
		}
		avg := cleanFloat(sum / float64(len(values)))
		p50 := percentile(values, 0.50)
		p90 := percentile(values, 0.90)
		p95 := percentile(values, 0.95)
		p99 := percentile(values, 0.99)
		stats.Min = &minV
		stats.Max = &maxV
		stats.Avg = &avg
		stats.P50 = &p50
		stats.P90 = &p90
		stats.P95 = &p95
		stats.P99 = &p99

		if minV == maxV {
			buckets = append(buckets, HistogramBucket{Lower: minV, Upper: maxV, Count: int64(len(values))})
		} else {
			width := (maxV - minV) / float64(c.bins)
			counts := make([]int64, c.bins)
			for _, v := range values {
				idx := int((v - minV) / width)
				if idx >= c.bins {
					idx = c.bins - 1
				}
				if idx < 0 {
					idx = 0
				}
				counts[idx]++
			}
			for i := 0; i < c.bins; i++ {
				buckets = append(buckets, HistogramBucket{
					Lower: cleanFloat(minV + float64(i)*width),
					Upper: cleanFloat(minV + float64(i+1)*width),
					Count: counts[i],
				})
			}
		}
	}
	return &DistributionData{Buckets: buckets, Stats: stats}, nil
}

func (e *Engine) executeRows(ctx context.Context, c *compiledQuery) (*RowsData, error) {
	query := `SELECT id, device_id, occurred_at, payload_json FROM events WHERE ` + c.where +
		` ORDER BY occurred_at DESC, id DESC LIMIT ? OFFSET ?`
	args := make([]any, 0, len(c.whereArgs)+2)
	args = append(args, c.whereArgs...)
	args = append(args, c.limit+1, c.offset)

	rows, err := e.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("rows query: %w", err)
	}
	defer rows.Close()

	out := make([]EventRow, 0, c.limit)
	truncated := false
	for rows.Next() {
		var id, deviceID, occurredAt, payload string
		if err := rows.Scan(&id, &deviceID, &occurredAt, &payload); err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}
		if len(out) >= c.limit {
			truncated = true
			break
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(payload), &raw); err != nil {
			return nil, fmt.Errorf("decode stored payload: %w", err)
		}
		data := make(map[string]any, len(c.rowFields))
		for _, rf := range c.rowFields {
			rawVal, present := raw[rf.name]
			if !present {
				continue
			}
			val, vi := rf.field.ParseValue(rawVal)
			if vi != nil {
				return nil, fmt.Errorf("stored payload field %s is invalid: %s", rf.name, vi.Message)
			}
			data[rf.name] = val
		}
		out = append(out, EventRow{EventID: id, DeviceID: deviceID, OccurredAt: occurredAt, Data: data})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows query: %w", err)
	}
	return &RowsData{Rows: out, Truncated: truncated}, nil
}

func aggregateExpr(m compiledMetric, alias string) (string, []any) {
	path := "$." + m.field
	switch m.op {
	case "count":
		return "COUNT(*) AS " + alias, nil
	case "count_distinct":
		return "COUNT(DISTINCT json_extract(payload_json, ?)) AS " + alias, []any{path}
	case "sum":
		return "SUM(json_extract(payload_json, ?)) AS " + alias, []any{path}
	case "avg":
		return "AVG(json_extract(payload_json, ?)) AS " + alias, []any{path}
	case "min":
		return "MIN(json_extract(payload_json, ?)) AS " + alias, []any{path}
	case "max":
		return "MAX(json_extract(payload_json, ?)) AS " + alias, []any{path}
	default:
		return "NULL AS " + alias, nil
	}
}

func columnList(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = strconv.Itoa(i + 1)
	}
	return strings.Join(parts, ", ")
}

func scanDynamicRow(rows *sql.Rows, n int) ([]any, error) {
	vals := make([]any, n)
	ptrs := make([]any, n)
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	return vals, nil
}

func scanOneRow(row *sql.Row, n int) ([]any, error) {
	vals := make([]any, n)
	ptrs := make([]any, n)
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := row.Scan(ptrs...); err != nil {
		return nil, err
	}
	return vals, nil
}

func collectFloatColumn(ctx context.Context, db *sql.DB, query string, args []any) ([]float64, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	vals := make([]float64, 0)
	for rows.Next() {
		var raw any
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if f, ok := toFloat64(raw); ok {
			vals = append(vals, f)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return vals, nil
}

func percentile(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return cleanFloat(sorted[0])
	}
	pos := float64(n-1) * p
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return cleanFloat(sorted[lo])
	}
	frac := pos - float64(lo)
	return cleanFloat(sorted[lo] + (sorted[hi]-sorted[lo])*frac)
}

// cleanFloat removes binary floating-point noise from derived statistics.
func cleanFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	return math.Round(v*1e6) / 1e6
}

func normalizeSQLValue(v any) any {
	if v == nil {
		return nil
	}
	switch t := v.(type) {
	case []byte:
		return string(t)
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return nil
		}
		return cleanFloat(t)
	default:
		return v
	}
}

func toFloat64(v any) (float64, bool) {
	switch t := v.(type) {
	case nil:
		return 0, false
	case float64:
		if math.IsNaN(t) {
			return 0, false
		}
		return t, true
	case int64:
		return float64(t), true
	case []byte:
		f, err := strconv.ParseFloat(string(t), 64)
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(t, 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func toInt64(v any) (int64, bool) {
	switch t := v.(type) {
	case int64:
		return t, true
	case float64:
		return int64(t), true
	case []byte:
		n, err := strconv.ParseInt(string(t), 10, 64)
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(t, 10, 64)
		return n, err == nil
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	default:
		return 0, false
	}
}

func toString(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case []byte:
		return string(t), true
	default:
		return "", false
	}
}

func convertGroupValue(f schema.Field, v any) any {
	if v == nil {
		return nil
	}
	switch f.Type {
	case schema.TypeBoolean:
		if n, ok := toInt64(v); ok {
			return n != 0
		}
		return nil
	case schema.TypeInteger:
		if n, ok := toInt64(v); ok {
			return n
		}
		return v
	case schema.TypeNumber:
		if n, ok := toFloat64(v); ok {
			return cleanFloat(n)
		}
		return v
	case schema.TypeString, schema.TypeTimestamp:
		if s, ok := toString(v); ok {
			return s
		}
		return v
	default:
		return v
	}
}
