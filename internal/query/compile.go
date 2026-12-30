package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/imdonix/dana/internal/schema"
	"github.com/imdonix/dana/internal/timeutil"
)

const (
	maxMetrics            = 12
	maxFilters            = 20
	maxInValues           = 100
	maxRowFields          = 50
	maxBins               = 100
	maxRowOffset          = 100000
	maxSearchLength       = 200
	defaultRange          = 7 * 24 * time.Hour
	defaultBreakdownLimit = 100
)

var aliasPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

var bucketExpressions = map[string]string{
	"minute": `strftime('%Y-%m-%dT%H:%M:00Z', occurred_at)`,
	"hour":   `strftime('%Y-%m-%dT%H:00:00Z', occurred_at)`,
	"day":    `strftime('%Y-%m-%dT00:00:00Z', occurred_at)`,
	"week":   `strftime('%Y-%m-%dT00:00:00Z', occurred_at, 'weekday 0', '-6 days')`,
	"month":  `strftime('%Y-%m-01T00:00:00Z', occurred_at)`,
}

var percentileValues = map[string]float64{
	"p50": 0.50,
	"p90": 0.90,
	"p95": 0.95,
	"p99": 0.99,
}

type compiledMetric struct {
	op         string
	field      string
	fieldType  string
	path       string
	alias      string
	percentile float64
	isPct      bool
}

type rowField struct {
	name  string
	field schema.Field
}

type compiledQuery struct {
	op         string
	event      string
	eventType  schema.EventType
	from       string
	to         string
	where      string
	whereArgs  []any
	metrics    []compiledMetric
	groupBy    []string
	groupTypes []schema.Field
	interval   string
	bucketExpr string
	limit      int
	offset     int
	allTime    bool
	// distribution
	distField schema.Field
	distName  string
	bins      int
	// rows
	rowFields []rowField
}

func compile(req Request, sc *schema.Schema, appID string, now time.Time, opts Options) (*compiledQuery, error) {
	var issues []Issue
	add := func(path, msg string) {
		issues = append(issues, Issue{Path: path, Message: msg})
	}

	op := strings.TrimSpace(req.Op)
	switch op {
	case "summary", "timeseries", "breakdown", "distribution", "rows":
	default:
		return nil, &ValidationError{Issues: []Issue{{Path: "op", Message: "op must be one of summary, timeseries, breakdown, distribution, rows"}}}
	}

	et, ok := sc.Events[req.Event]
	if req.Event == "" {
		add("event", "event is required")
	} else if !ok {
		add("event", fmt.Sprintf("event type %q is not defined by the current schema", req.Event))
	}
	if !ok {
		return nil, &ValidationError{Issues: issues}
	}

	from, to, allTime, rangeIssues := resolveRange(req.Range, now, opts.MaxRangeDays)
	issues = append(issues, rangeIssues...)

	c := &compiledQuery{
		op:        op,
		event:     req.Event,
		eventType: et,
		from:      from,
		to:        to,
		allTime:   allTime,
	}
	if allTime {
		c.where = `app_id = ? AND type = ?`
		c.whereArgs = []any{appID, req.Event}
	} else {
		c.where = `app_id = ? AND type = ? AND occurred_at >= ? AND occurred_at < ?`
		c.whereArgs = []any{appID, req.Event, from, to}
	}

	// Filters apply to every operation.
	if len(req.Filters) > maxFilters {
		add("filters", fmt.Sprintf("at most %d filters are allowed", maxFilters))
	}
	for i, f := range req.Filters {
		clause, args, fIssues := compileFilter(f, req.Event, et, i)
		if len(fIssues) > 0 {
			issues = append(issues, fIssues...)
			continue
		}
		c.where += " AND " + clause
		c.whereArgs = append(c.whereArgs, args...)
	}

	switch op {
	case "summary":
		if len(req.Metrics) == 0 {
			add("metrics", "metrics must contain at least one metric")
		}
		if len(req.GroupBy) > 0 {
			add("group_by", "group_by is not supported for summary; use breakdown")
		}
		if req.Interval != "" {
			add("interval", "interval is not supported for summary; use timeseries")
		}
		if req.Limit != 0 {
			add("limit", "limit is not supported for summary")
		}
		if req.Field != "" {
			add("field", "field is not supported for summary; use distribution")
		}
		if req.Bins != 0 {
			add("bins", "bins is only supported for distribution")
		}
		if len(req.Fields) > 0 {
			add("fields", "fields is only supported for rows")
		}
		metrics, mIssues := compileMetrics(req.Metrics, req.Event, et)
		issues = append(issues, mIssues...)
		c.metrics = metrics

	case "timeseries":
		if len(req.Metrics) == 0 {
			add("metrics", "metrics must contain at least one metric")
		}
		if _, ok := bucketExpressions[req.Interval]; !ok {
			add("interval", "interval must be one of minute, hour, day, week, month")
		}
		if len(req.GroupBy) > 2 {
			add("group_by", "timeseries supports at most 2 group_by fields")
		}
		if req.Field != "" {
			add("field", "field is not supported for timeseries; use distribution")
		}
		if req.Bins != 0 {
			add("bins", "bins is only supported for distribution")
		}
		if len(req.Fields) > 0 {
			add("fields", "fields is only supported for rows")
		}
		limit, limitIssue := resolveLimit(req.Limit, opts.MaxRows, opts.MaxRows, "limit", add)
		c.limit = limit
		_ = limitIssue
		metrics, mIssues := compileMetrics(req.Metrics, req.Event, et)
		issues = append(issues, mIssues...)
		c.metrics = metrics
		groupNames, groupTypes, gIssues := compileGroupBy(req.GroupBy, req.Event, et)
		issues = append(issues, gIssues...)
		c.groupBy, c.groupTypes = groupNames, groupTypes
		c.interval = req.Interval
		if interval, ok := bucketExpressions[req.Interval]; ok {
			c.bucketExpr = interval
		}

	case "breakdown":
		if len(req.Metrics) == 0 {
			add("metrics", "metrics must contain at least one metric")
		}
		if len(req.GroupBy) == 0 {
			add("group_by", "breakdown requires at least one group_by field")
		}
		if len(req.GroupBy) > 3 {
			add("group_by", "breakdown supports at most 3 group_by fields")
		}
		if req.Interval != "" {
			add("interval", "interval is only supported for timeseries")
		}
		if req.Field != "" {
			add("field", "field is not supported for breakdown; use distribution")
		}
		if req.Bins != 0 {
			add("bins", "bins is only supported for distribution")
		}
		if len(req.Fields) > 0 {
			add("fields", "fields is only supported for rows")
		}
		defaultLimit := min(defaultBreakdownLimit, opts.MaxRows)
		limit, _ := resolveLimit(req.Limit, defaultLimit, opts.MaxRows, "limit", add)
		c.limit = limit
		metrics, mIssues := compileMetrics(req.Metrics, req.Event, et)
		issues = append(issues, mIssues...)
		c.metrics = metrics
		groupNames, groupTypes, gIssues := compileGroupBy(req.GroupBy, req.Event, et)
		issues = append(issues, gIssues...)
		c.groupBy, c.groupTypes = groupNames, groupTypes

	case "distribution":
		if len(req.Metrics) > 0 {
			add("metrics", "metrics is not supported for distribution; use summary or breakdown")
		}
		if len(req.GroupBy) > 0 {
			add("group_by", "group_by is not supported for distribution")
		}
		if req.Interval != "" {
			add("interval", "interval is not supported for distribution")
		}
		if req.Limit != 0 {
			add("limit", "limit is not supported for distribution")
		}
		if len(req.Fields) > 0 {
			add("fields", "fields is only supported for rows")
		}
		if req.Field == "" {
			add("field", "field is required for distribution")
		} else if f, exists := et.Fields[req.Field]; !exists {
			add("field", fmt.Sprintf("field %q is not defined for event %q", req.Field, req.Event))
		} else if !f.IsNumeric() {
			add("field", "distribution requires a number or integer field")
		} else {
			c.distField = f
			c.distName = req.Field
		}
		bins := req.Bins
		if bins == 0 {
			bins = 20
		}
		if bins < 1 || bins > maxBins {
			add("bins", fmt.Sprintf("bins must be between 1 and %d", maxBins))
		}
		c.bins = bins

	case "rows":
		if len(req.Metrics) > 0 {
			add("metrics", "metrics is not supported for rows")
		}
		if len(req.GroupBy) > 0 {
			add("group_by", "group_by is not supported for rows")
		}
		if req.Interval != "" {
			add("interval", "interval is not supported for rows")
		}
		if req.Field != "" {
			add("field", "field is not supported for rows")
		}
		if req.Bins != 0 {
			add("bins", "bins is only supported for distribution")
		}
		defaultLimit := min(100, opts.MaxRawRows)
		limit, _ := resolveLimit(req.Limit, defaultLimit, opts.MaxRawRows, "limit", add)
		c.limit = limit
		if req.Offset < 0 {
			add("offset", "offset must not be negative")
		} else if req.Offset > maxRowOffset {
			add("offset", fmt.Sprintf("offset must not exceed %d", maxRowOffset))
		} else {
			c.offset = req.Offset
		}
		rowFields, fIssues := compileRowFields(req.Fields, req.Event, et)
		issues = append(issues, fIssues...)
		c.rowFields = rowFields
		if term := strings.TrimSpace(req.Search); term != "" {
			if utf8.RuneCountInString(term) > maxSearchLength {
				add("search", fmt.Sprintf("search must be at most %d characters", maxSearchLength))
			} else {
				c.addRowsSearch(et, term)
			}
		}
	}

	if op != "rows" && req.Offset != 0 {
		add("offset", "offset is only supported for rows")
	}
	if op != "rows" && req.Search != "" {
		add("search", "search is only supported for rows")
	}
	if len(issues) > 0 {
		return nil, &ValidationError{Issues: issues}
	}
	return c, nil
}

// addRowsSearch appends a case-insensitive substring match across metadata and all
// scalar schema fields. LIKE wildcards in the user term are treated literally.
func (c *compiledQuery) addRowsSearch(et schema.EventType, term string) {
	pattern := "%" + escapeLike(term) + "%"
	parts := []string{`device_id LIKE ? ESCAPE '\'`, `id LIKE ? ESCAPE '\'`}
	args := []any{pattern, pattern}

	names := make([]string, 0, len(et.Fields))
	for name := range et.Fields {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		f := et.Fields[name]
		path := "$." + name
		if f.Type == schema.TypeBoolean {
			parts = append(parts, `CASE json_extract(payload_json, ?) WHEN 1 THEN 'true' WHEN 0 THEN 'false' ELSE '' END LIKE ? ESCAPE '\'`)
		} else {
			parts = append(parts, `CAST(json_extract(payload_json, ?) AS TEXT) LIKE ? ESCAPE '\'`)
		}
		args = append(args, path, pattern)
	}
	c.where += " AND (" + strings.Join(parts, " OR ") + ")"
	c.whereArgs = append(c.whereArgs, args...)
}

func escapeLike(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(s)
}

func resolveRange(r *TimeRange, now time.Time, maxDays int) (string, string, bool, []Issue) {
	if r != nil && r.All {
		if r.From != "" || r.To != "" {
			return "", "", false, []Issue{{Path: "range", Message: "all=true cannot be combined with from or to"}}
		}
		return "", "", true, nil
	}
	now = now.UTC()
	var issues []Issue
	var fromSet, toSet bool
	from := now.Add(-defaultRange)
	to := now

	if r != nil {
		if r.From != "" {
			t, err := timeutil.Parse(r.From)
			if err != nil {
				issues = append(issues, Issue{Path: "range.from", Message: "must be an RFC3339 timestamp"})
			} else {
				from = t.UTC()
				fromSet = true
			}
		}
		if r.To != "" {
			t, err := timeutil.Parse(r.To)
			if err != nil {
				issues = append(issues, Issue{Path: "range.to", Message: "must be an RFC3339 timestamp"})
			} else {
				to = t.UTC()
				toSet = true
			}
		}
	}
	if len(issues) > 0 {
		return "", "", false, issues
	}
	if !fromSet && toSet {
		from = to.Add(-defaultRange)
	}
	if !toSet {
		to = now
	}
	if !from.Before(to) {
		return "", "", false, []Issue{{Path: "range", Message: "from must be earlier than to (the range is half-open: from <= occurred_at < to)"}}
	}
	maxRange := time.Duration(maxDays) * 24 * time.Hour
	if to.Sub(from) > maxRange {
		return "", "", false, []Issue{{Path: "range", Message: fmt.Sprintf("range must not exceed %d days", maxDays)}}
	}
	return timeutil.Format(from), timeutil.Format(to), false, nil
}

func resolveLimit(requested, defaultLimit, maxLimit int, path string, add func(string, string)) (int, bool) {
	if requested == 0 {
		return defaultLimit, false
	}
	if requested < 0 {
		add(path, "limit must be positive")
		return defaultLimit, true
	}
	if requested > maxLimit {
		add(path, fmt.Sprintf("limit must not exceed %d", maxLimit))
		return defaultLimit, true
	}
	return requested, false
}

func compileMetrics(metrics []Metric, eventName string, et schema.EventType) ([]compiledMetric, []Issue) {
	var issues []Issue
	add := func(path, msg string) { issues = append(issues, Issue{Path: path, Message: msg}) }
	if len(metrics) > maxMetrics {
		add("metrics", fmt.Sprintf("at most %d metrics are allowed", maxMetrics))
	}
	compiled := make([]compiledMetric, 0, len(metrics))
	aliases := make(map[string]struct{}, len(metrics))
	for i, m := range metrics {
		path := fmt.Sprintf("metrics[%d]", i)
		cm := compiledMetric{op: m.Op, field: m.Field}
		switch m.Op {
		case "count":
			if m.Field != "" {
				add(path+".field", "field must be omitted for count")
			}
		case "count_distinct", "sum", "avg", "min", "max", "p50", "p90", "p95", "p99":
			if m.Field == "" {
				add(path+".field", "field is required for this metric")
				break
			}
			f, ok := et.Fields[m.Field]
			if !ok {
				add(path+".field", fmt.Sprintf("field %q is not defined for event %q", m.Field, eventName))
				break
			}
			if m.Op != "count_distinct" && !f.IsNumeric() {
				add(path+".field", "numeric metrics require a number or integer field")
			}
			cm.fieldType = f.Type
			cm.path = "$." + m.Field
			if p, ok := percentileValues[m.Op]; ok {
				cm.isPct = true
				cm.percentile = p
			}
		default:
			add(path+".op", "op must be one of count, count_distinct, sum, avg, min, max, p50, p90, p95, p99")
		}

		alias := m.As
		if alias == "" {
			if m.Op == "count" {
				alias = "count"
			} else if m.Field != "" {
				alias = m.Op + "_" + m.Field
			}
		}
		if alias == "" {
			alias = "invalid"
		}
		if !aliasPattern.MatchString(alias) {
			add(path+".as", "alias must match ^[a-z][a-z0-9_]{0,31}$")
		}
		if _, dup := aliases[alias]; dup {
			add(path+".as", fmt.Sprintf("duplicate metric alias %q; set unique as values", alias))
		}
		aliases[alias] = struct{}{}
		cm.alias = alias
		compiled = append(compiled, cm)
	}
	return compiled, issues
}

func compileGroupBy(groupBy []string, eventName string, et schema.EventType) ([]string, []schema.Field, []Issue) {
	var issues []Issue
	names := make([]string, 0, len(groupBy))
	types := make([]schema.Field, 0, len(groupBy))
	seen := make(map[string]struct{}, len(groupBy))
	for i, name := range groupBy {
		path := fmt.Sprintf("group_by[%d]", i)
		f, ok := et.Fields[name]
		if !ok {
			issues = append(issues, Issue{Path: path, Message: fmt.Sprintf("field %q is not defined for event %q", name, eventName)})
			continue
		}
		if _, dup := seen[name]; dup {
			issues = append(issues, Issue{Path: path, Message: fmt.Sprintf("duplicate group_by field %q", name)})
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
		types = append(types, f)
	}
	return names, types, issues
}

func compileRowFields(fields []string, eventName string, et schema.EventType) ([]rowField, []Issue) {
	var issues []Issue
	if len(fields) > maxRowFields {
		issues = append(issues, Issue{Path: "fields", Message: fmt.Sprintf("at most %d fields are allowed", maxRowFields)})
	}
	chosen := fields
	if len(chosen) == 0 {
		chosen = make([]string, 0, len(et.Fields))
		for name := range et.Fields {
			chosen = append(chosen, name)
		}
		sort.Strings(chosen)
	}
	out := make([]rowField, 0, len(chosen))
	seen := make(map[string]struct{}, len(chosen))
	for i, name := range chosen {
		f, ok := et.Fields[name]
		if !ok {
			issues = append(issues, Issue{Path: fmt.Sprintf("fields[%d]", i), Message: fmt.Sprintf("field %q is not defined for event %q", name, eventName)})
			continue
		}
		if _, dup := seen[name]; dup {
			issues = append(issues, Issue{Path: fmt.Sprintf("fields[%d]", i), Message: fmt.Sprintf("duplicate field %q", name)})
			continue
		}
		seen[name] = struct{}{}
		out = append(out, rowField{name: name, field: f})
	}
	return out, issues
}

func compileFilter(filter Filter, eventName string, et schema.EventType, index int) (string, []any, []Issue) {
	path := fmt.Sprintf("filters[%d]", index)
	var issues []Issue
	add := func(sub, msg string) { issues = append(issues, Issue{Path: path + sub, Message: msg}) }

	if filter.Field == "" {
		add(".field", "field is required")
	}
	f, ok := et.Fields[filter.Field]
	if filter.Field != "" && !ok {
		add(".field", fmt.Sprintf("field %q is not defined for event %q", filter.Field, eventName))
	}
	if len(issues) > 0 {
		return "", nil, issues
	}
	raw := bytes.TrimSpace(filter.Value)
	if len(raw) == 0 {
		add(".value", "value is required")
		return "", nil, issues
	}
	fieldPath := "$." + filter.Field
	expr := "json_extract(payload_json, ?)"

	switch filter.Op {
	case "eq", "ne":
		val, vi := f.ParseFilterValue(filter.Value)
		if vi != nil {
			add(".value", vi.Message)
			return "", nil, issues
		}
		sqlOp := "="
		if filter.Op == "ne" {
			sqlOp = "!="
		}
		return expr + " " + sqlOp + " ?", []any{fieldPath, bindValue(val)}, nil

	case "in", "not_in":
		var items []json.RawMessage
		if err := json.Unmarshal(filter.Value, &items); err != nil || items == nil {
			add(".value", "value must be a non-empty array of values")
			return "", nil, issues
		}
		if len(items) == 0 || len(items) > maxInValues {
			add(".value", fmt.Sprintf("value must contain between 1 and %d items", maxInValues))
			return "", nil, issues
		}
		placeholders := make([]string, 0, len(items))
		args := []any{fieldPath}
		for j, item := range items {
			val, vi := f.ParseFilterValue(item)
			if vi != nil {
				add(fmt.Sprintf(".value[%d]", j), vi.Message)
				continue
			}
			args = append(args, bindValue(val))
			placeholders = append(placeholders, "?")
		}
		if len(issues) > 0 {
			return "", nil, issues
		}
		sqlOp := "IN"
		if filter.Op == "not_in" {
			sqlOp = "NOT IN"
		}
		return expr + " " + sqlOp + " (" + strings.Join(placeholders, ", ") + ")", args, nil

	case "lt", "lte", "gt", "gte":
		if f.Type != schema.TypeNumber && f.Type != schema.TypeInteger && f.Type != schema.TypeTimestamp {
			add(".op", "lt, lte, gt, and gte are only valid for number, integer, and timestamp fields")
			return "", nil, issues
		}
		val, vi := f.ParseFilterValue(filter.Value)
		if vi != nil {
			add(".value", vi.Message)
			return "", nil, issues
		}
		sqlOp := map[string]string{"lt": "<", "lte": "<=", "gt": ">", "gte": ">="}[filter.Op]
		return expr + " " + sqlOp + " ?", []any{fieldPath, bindValue(val)}, nil

	case "contains":
		if f.Type != schema.TypeString {
			add(".op", "contains is only valid for string fields")
			return "", nil, issues
		}
		val, vi := f.ParseFilterValue(filter.Value)
		if vi != nil {
			add(".value", vi.Message)
			return "", nil, issues
		}
		return "instr(" + expr + ", ?) > 0", []any{fieldPath, bindValue(val)}, nil

	default:
		add(".op", "op must be one of eq, ne, lt, lte, gt, gte, in, not_in, contains")
		return "", nil, issues
	}
}

func bindValue(v any) any {
	if b, ok := v.(bool); ok {
		if b {
			return int64(1)
		}
		return int64(0)
	}
	return v
}
