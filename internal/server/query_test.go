package server_test

import (
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/imdonix/dana/internal/config"
)

var queryRangeAll = map[string]any{
	"from": "2026-01-01T00:00:00Z",
	"to":   "2026-01-15T00:00:00Z",
}

func ingestQueryFixture(t *testing.T, e *testEnv, publicKey string) {
	t.Helper()
	events := []map[string]any{
		evAt("fps-1", "fps_sample", "dev-1", "2026-01-05T10:15:00Z", map[string]any{"fps": 60, "platform": "windows", "level": "a"}),
		evAt("fps-2", "fps_sample", "dev-2", "2026-01-05T11:30:00Z", map[string]any{"fps": 30, "platform": "macos"}),
		evAt("fps-3", "fps_sample", "dev-1", "2026-01-06T12:00:00Z", map[string]any{"fps": 90, "platform": "windows"}),
		evAt("fps-4", "fps_sample", "dev-3", "2026-01-07T10:00:00Z", map[string]any{"fps": 50, "platform": "linux"}),
		evAt("fps-5", "fps_sample", "dev-2", "2026-01-08T23:59:00Z", map[string]any{"fps": 70, "platform": "macos"}),
		evAt("fps-6", "fps_sample", "dev-1", "2026-01-11T00:00:00Z", map[string]any{"fps": 100, "platform": "windows"}),
		evAt("quest-1", "quest_solved", "dev-1", "2026-01-05T10:00:00Z", map[string]any{"quest_id": "q1", "quests_completed": 2, "platform": "windows"}),
		evAt("quest-2", "quest_solved", "dev-2", "2026-01-06T10:00:00Z", map[string]any{"quest_id": "q2", "quests_completed": 5, "platform": "macos"}),
		evAt("flag-1", "flag_event", "dev-1", "2026-01-05T08:00:00Z", map[string]any{"active": true}),
		evAt("flag-2", "flag_event", "dev-2", "2026-01-05T09:00:00Z", map[string]any{"active": false}),
		evAt("flag-3", "flag_event", "dev-3", "2026-01-06T08:00:00Z", map[string]any{"active": true}),
		evAt("ts-1", "timestamp_event", "dev-1", "2026-01-05T13:00:00Z", map[string]any{"at": "2026-01-05T14:00:00+02:00", "label": "typed"}),
	}
	res := e.ingest(publicKey, events...).expect(t, http.StatusOK).json(t)
	if num(t, res["accepted"]) != 12 || num(t, res["rejected"]) != 0 || num(t, res["schema_revision"]) != 1 {
		t.Fatalf("query fixture ingest = %+v", res)
	}
}

func (e *testEnv) dashboardToken(appID string) string {
	e.t.Helper()
	res := e.publishDashboard(appID, basicDashboardHTML, false).expect(e.t, http.StatusCreated).json(e.t)
	return str(e.t, obj(e.t, res["dashboard"])["token"])
}

func almost(t *testing.T, label string, got any, want float64) {
	t.Helper()
	n := num(t, got)
	if math.Abs(n-want) > 1e-6 {
		t.Fatalf("%s = %v, want %v", label, n, want)
	}
}

func queryValues(t *testing.T, res *testResponse) map[string]any {
	t.Helper()
	body := res.json(t)
	data := obj(t, body["data"])
	return obj(t, data["values"])
}

func queryData(t *testing.T, res *testResponse) map[string]any {
	t.Helper()
	return obj(t, res.json(t)["data"])
}

func queryIssues(t *testing.T, res *testResponse) []any {
	t.Helper()
	details := obj(t, obj(t, res.json(t)["error"])["details"])
	return arr(t, details["issues"])
}

func (e *testEnv) filteredCount(token, event string, filter map[string]any) int {
	e.t.Helper()
	res := e.query(token, map[string]any{
		"op":      "summary",
		"event":   event,
		"range":   queryRangeAll,
		"filters": []any{filter},
		"metrics": []any{map[string]any{"op": "count"}},
	}).expect(e.t, http.StatusOK)
	return int(num(e.t, queryValues(e.t, res)["count"]))
}

func TestQueryOperations(t *testing.T) {
	e := newTestEnv(t, nil)
	appID, publicKey := e.createApp("Query Operations")
	e.publishGameSchema(appID)
	ingestQueryFixture(t, e, publicKey)
	token := e.dashboardToken(appID)

	// Summary aggregates, including grouped-independent percentiles.
	res := e.query(token, map[string]any{
		"op":    "summary",
		"event": "fps_sample",
		"range": queryRangeAll,
		"metrics": []any{
			map[string]any{"op": "count"},
			map[string]any{"op": "avg", "field": "fps"},
			map[string]any{"op": "sum", "field": "fps", "as": "sum_fps"},
			map[string]any{"op": "min", "field": "fps"},
			map[string]any{"op": "max", "field": "fps"},
			map[string]any{"op": "p50", "field": "fps"},
			map[string]any{"op": "p95", "field": "fps"},
			map[string]any{"op": "count_distinct", "field": "platform", "as": "platforms"},
		},
	}).expect(t, http.StatusOK)
	body := res.json(t)
	if body["op"] != "summary" || num(t, body["schema_revision"]) != 1 {
		t.Fatalf("summary envelope = %+v", body)
	}
	meta := obj(t, body["meta"])
	if meta["from"] != "2026-01-01T00:00:00.000000000Z" || meta["to"] != "2026-01-15T00:00:00.000000000Z" || num(t, meta["scanned"]) != 6 {
		t.Fatalf("summary meta = %+v", meta)
	}
	vals := queryValues(t, res)
	almost(t, "count", vals["count"], 6)
	almost(t, "avg_fps", vals["avg_fps"], 66.666667)
	almost(t, "sum_fps", vals["sum_fps"], 400)
	almost(t, "min_fps", vals["min_fps"], 30)
	almost(t, "max_fps", vals["max_fps"], 100)
	almost(t, "p50_fps", vals["p50_fps"], 65)
	almost(t, "p95_fps", vals["p95_fps"], 97.5)
	almost(t, "platforms", vals["platforms"], 3)
	if len(vals) != 8 {
		t.Fatalf("summary values keys = %+v", vals)
	}

	// Default 7-day range ending now is accepted.
	e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusOK)

	// range.all selects every stored event regardless of its timestamp (used by the data browser).
	allRes := e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "range": map[string]any{"all": true},
		"metrics": []any{map[string]any{"op": "count"}, map[string]any{"op": "avg", "field": "fps", "as": "avg_fps"}},
	}).expect(t, http.StatusOK).json(t)
	allMeta := obj(t, allRes["meta"])
	if allMeta["all"] != true || num(t, allMeta["scanned"]) != 6 {
		t.Fatalf("range.all meta = %+v", allMeta)
	}
	if _, hasFrom := allMeta["from"]; hasFrom {
		t.Fatalf("range.all meta unexpectedly has from: %+v", allMeta)
	}
	almost(t, "range.all count", obj(t, obj(t, allRes["data"])["values"])["count"], 6)
	almost(t, "range.all avg", obj(t, obj(t, allRes["data"])["values"])["avg_fps"], 66.666667)

	// Empty scope: count/distinct 0, other aggregates present as null.
	empty := e.query(token, map[string]any{
		"op":    "summary",
		"event": "fps_sample",
		"range": map[string]any{"from": "2025-01-01T00:00:00Z", "to": "2025-01-02T00:00:00Z"},
		"metrics": []any{
			map[string]any{"op": "count"},
			map[string]any{"op": "avg", "field": "fps"},
			map[string]any{"op": "sum", "field": "fps"},
			map[string]any{"op": "min", "field": "fps"},
			map[string]any{"op": "max", "field": "fps"},
			map[string]any{"op": "p50", "field": "fps"},
			map[string]any{"op": "p95", "field": "fps"},
			map[string]any{"op": "count_distinct", "field": "platform"},
		},
	}).expect(t, http.StatusOK)
	emptyVals := queryValues(t, empty)
	almost(t, "empty count", emptyVals["count"], 0)
	almost(t, "empty count_distinct_platform", emptyVals["count_distinct_platform"], 0)
	for _, key := range []string{"avg_fps", "sum_fps", "min_fps", "max_fps", "p50_fps", "p95_fps"} {
		v, present := emptyVals[key]
		if !present || v != nil {
			t.Fatalf("empty %s = %v (present %v), want explicit null", key, v, present)
		}
	}

	// Numeric aggregates across integer fields.
	questRes := e.query(token, map[string]any{
		"op": "summary", "event": "quest_solved", "range": queryRangeAll,
		"metrics": []any{
			map[string]any{"op": "count"},
			map[string]any{"op": "sum", "field": "quests_completed", "as": "quests_completed"},
			map[string]any{"op": "count_distinct", "field": "quest_id", "as": "quests"},
		},
	}).expect(t, http.StatusOK)
	questVals := queryValues(t, questRes)
	almost(t, "quests_completed", questVals["quests_completed"], 7)
	almost(t, "quest count", questVals["count"], 2)
	almost(t, "quests", questVals["quests"], 2)

	// Filter operators and type/null semantics.
	filterCounts := []struct {
		name   string
		event  string
		filter map[string]any
		want   int
	}{
		{"eq", "fps_sample", map[string]any{"field": "platform", "op": "eq", "value": "windows"}, 3},
		{"eq string bool", "flag_event", map[string]any{"field": "active", "op": "eq", "value": true}, 2},
		{"eq false bool", "flag_event", map[string]any{"field": "active", "op": "eq", "value": false}, 1},
		{"neq", "fps_sample", map[string]any{"field": "platform", "op": "ne", "value": "windows"}, 3},
		{"contains", "fps_sample", map[string]any{"field": "platform", "op": "contains", "value": "win"}, 3},
		{"in", "fps_sample", map[string]any{"field": "platform", "op": "in", "value": []any{"windows", "linux"}}, 4},
		{"not_in", "fps_sample", map[string]any{"field": "platform", "op": "not_in", "value": []any{"windows"}}, 3},
		{"lt", "fps_sample", map[string]any{"field": "fps", "op": "lt", "value": 70}, 3},
		{"lte boundary", "fps_sample", map[string]any{"field": "fps", "op": "lte", "value": 60}, 3},
		{"gt", "fps_sample", map[string]any{"field": "fps", "op": "gt", "value": 70}, 2},
		{"gte boundary", "fps_sample", map[string]any{"field": "fps", "op": "gte", "value": 70}, 3},
		{"optional field present", "fps_sample", map[string]any{"field": "level", "op": "eq", "value": "a"}, 1},
		{"optional field ne excludes missing", "fps_sample", map[string]any{"field": "level", "op": "ne", "value": "a"}, 0},
		{"enum outside domain is valid empty filter", "fps_sample", map[string]any{"field": "platform", "op": "eq", "value": "ios"}, 0},
		{"timestamp eq normalizes offset", "timestamp_event", map[string]any{"field": "at", "op": "eq", "value": "2026-01-05T14:00:00+02:00"}, 1},
		{"timestamp lt", "timestamp_event", map[string]any{"field": "at", "op": "lt", "value": "2026-01-05T13:00:00Z"}, 1},
		{"timestamp gt", "timestamp_event", map[string]any{"field": "at", "op": "gt", "value": "2026-01-05T12:00:00.000000001Z"}, 0},
	}
	for _, tc := range filterCounts {
		t.Run("filter/"+tc.name, func(t *testing.T) {
			if got := e.filteredCount(token, tc.event, tc.filter); got != tc.want {
				t.Fatalf("filter %+v count = %d, want %d", tc.filter, got, tc.want)
			}
		})
	}

	// Breakdown with SQL aggregates: ordered by group fields.
	res = e.query(token, map[string]any{
		"op": "breakdown", "event": "fps_sample", "range": queryRangeAll,
		"group_by": []any{"platform"},
		"metrics":  []any{map[string]any{"op": "count"}, map[string]any{"op": "avg", "field": "fps", "as": "avg_fps"}},
	}).expect(t, http.StatusOK)
	bdData := queryData(t, res)
	bdRows := arr(t, bdData["rows"])
	if len(bdRows) != 3 || bdData["truncated"] != false {
		t.Fatalf("platform breakdown = %+v", bdData)
	}
	wantPlatforms := []struct {
		platform string
		count    float64
		avg      float64
	}{
		{"linux", 1, 50},
		{"macos", 2, 50},
		{"windows", 3, 83.333333},
	}
	for i, want := range wantPlatforms {
		row := obj(t, bdRows[i])
		if _, hasBucket := row["bucket"]; hasBucket {
			t.Fatalf("breakdown row has bucket: %+v", row)
		}
		group := obj(t, row["group"])
		if group["platform"] != want.platform {
			t.Fatalf("row %d group = %+v, want %s", i, group, want.platform)
		}
		v := obj(t, row["values"])
		almost(t, "breakdown count", v["count"], want.count)
		almost(t, "breakdown avg", v["avg_fps"], want.avg)
	}

	// Percentile-only grouped query exercises the raw-value percentile path.
	pctRes := e.query(token, map[string]any{
		"op": "breakdown", "event": "fps_sample", "range": queryRangeAll,
		"group_by": []any{"platform"},
		"metrics":  []any{map[string]any{"op": "p50", "field": "fps", "as": "p50_fps"}},
	}).expect(t, http.StatusOK)
	pctRows := arr(t, queryData(t, pctRes)["rows"])
	for i, want := range []float64{50, 50, 90} {
		v := obj(t, obj(t, pctRows[i])["values"])
		if len(v) != 1 {
			t.Fatalf("pct-only values = %+v", v)
		}
		almost(t, "pct-only p50_fps", v["p50_fps"], want)
	}

	// Boolean group values are real JSON booleans, ordered false then true.
	boolRes := e.query(token, map[string]any{
		"op": "breakdown", "event": "flag_event", "range": queryRangeAll,
		"group_by": []any{"active"}, "metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusOK)
	boolRows := arr(t, queryData(t, boolRes)["rows"])
	if len(boolRows) != 2 {
		t.Fatalf("bool rows = %+v", boolRows)
	}
	if obj(t, boolRows[0])["group"].(map[string]any)["active"] != false {
		t.Fatalf("first bool group = %+v", boolRows[0])
	}
	if obj(t, boolRows[1])["group"].(map[string]any)["active"] != true {
		t.Fatalf("second bool group = %+v", boolRows[1])
	}
	almost(t, "false count", obj(t, obj(t, boolRows[0])["values"])["count"], 1)
	almost(t, "true count", obj(t, obj(t, boolRows[1])["values"])["count"], 2)

	// Integer group values and missing optional group values.
	intRes := e.query(token, map[string]any{
		"op": "breakdown", "event": "quest_solved", "range": queryRangeAll,
		"group_by": []any{"quests_completed"}, "metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusOK)
	intRows := arr(t, queryData(t, intRes)["rows"])
	if len(intRows) != 2 || num(t, obj(t, obj(t, intRows[0])["group"])["quests_completed"]) != 2 || num(t, obj(t, obj(t, intRows[1])["group"])["quests_completed"]) != 5 {
		t.Fatalf("integer group rows = %+v", intRows)
	}
	levelRes := e.query(token, map[string]any{
		"op": "breakdown", "event": "fps_sample", "range": queryRangeAll,
		"group_by": []any{"level"}, "metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusOK)
	levelRows := arr(t, queryData(t, levelRes)["rows"])
	if len(levelRows) != 2 {
		t.Fatalf("level group rows = %+v", levelRows)
	}
	firstGroup := obj(t, obj(t, levelRows[0])["group"])
	if v, ok := firstGroup["level"]; !ok || v != nil {
		t.Fatalf("null group = %+v", firstGroup)
	}
	almost(t, "missing level count", obj(t, obj(t, levelRows[0])["values"])["count"], 5)
	if obj(t, obj(t, levelRows[1])["group"])["level"] != "a" {
		t.Fatalf("present level group = %+v", levelRows[1])
	}
	almost(t, "present level count", obj(t, obj(t, levelRows[1])["values"])["count"], 1)

	// Limit + truncation on breakdown.
	truncRes := e.query(token, map[string]any{
		"op": "breakdown", "event": "fps_sample", "range": queryRangeAll,
		"group_by": []any{"platform"}, "metrics": []any{map[string]any{"op": "count"}}, "limit": 2,
	}).expect(t, http.StatusOK)
	truncData := queryData(t, truncRes)
	if len(arr(t, truncData["rows"])) != 2 || truncData["truncated"] != true {
		t.Fatalf("truncated breakdown = %+v", truncData)
	}
	if num(t, obj(t, obj(t, truncRes.json(t)["meta"]))["limit"]) != 2 {
		t.Fatalf("breakdown meta.limit = %+v", truncRes.json(t)["meta"])
	}

	// Timeseries daily with mixed SQL aggregates + percentiles.
	tsRes := e.query(token, map[string]any{
		"op": "timeseries", "event": "fps_sample", "range": queryRangeAll, "interval": "day",
		"metrics": []any{
			map[string]any{"op": "count"},
			map[string]any{"op": "avg", "field": "fps", "as": "avg_fps"},
			map[string]any{"op": "p95", "field": "fps", "as": "p95_fps"},
		},
	}).expect(t, http.StatusOK)
	tsBody := tsRes.json(t)
	if num(t, tsBody["schema_revision"]) != 1 || tsBody["op"] != "timeseries" {
		t.Fatalf("timeseries envelope = %+v", tsBody)
	}
	tsMeta := obj(t, tsBody["meta"])
	if tsMeta["interval"] != "day" || num(t, tsMeta["limit"]) != 1000 || num(t, tsMeta["scanned"]) != 6 ||
		tsMeta["from"] != "2026-01-01T00:00:00.000000000Z" || tsMeta["to"] != "2026-01-15T00:00:00.000000000Z" {
		t.Fatalf("timeseries meta = %+v", tsMeta)
	}
	tsData := queryData(t, tsRes)
	tsRows := arr(t, tsData["rows"])
	wantTS := []struct {
		bucket string
		count  float64
		avg    float64
		p95    float64
	}{
		{"2026-01-05T00:00:00Z", 2, 45, 58.5},
		{"2026-01-06T00:00:00Z", 1, 90, 90},
		{"2026-01-07T00:00:00Z", 1, 50, 50},
		{"2026-01-08T00:00:00Z", 1, 70, 70},
		{"2026-01-11T00:00:00Z", 1, 100, 100},
	}
	if len(tsRows) != len(wantTS) || tsData["truncated"] != false {
		t.Fatalf("daily timeseries rows = %+v", tsRows)
	}
	for i, want := range wantTS {
		row := obj(t, tsRows[i])
		if row["bucket"] != want.bucket {
			t.Fatalf("bucket %d = %v, want %s", i, row["bucket"], want.bucket)
		}
		if len(obj(t, row["group"])) != 0 {
			t.Fatalf("ungrouped bucket group = %+v", row["group"])
		}
		v := obj(t, row["values"])
		almost(t, "ts count", v["count"], want.count)
		almost(t, "ts avg", v["avg_fps"], want.avg)
		almost(t, "ts p95", v["p95_fps"], want.p95)
	}

	// Timeseries with percentiles only.
	pctTS := e.query(token, map[string]any{
		"op": "timeseries", "event": "fps_sample", "range": queryRangeAll, "interval": "day",
		"filters": []any{map[string]any{"field": "platform", "op": "eq", "value": "windows"}},
		"metrics": []any{map[string]any{"op": "p50", "field": "fps", "as": "p50_fps"}},
	}).expect(t, http.StatusOK)
	pctTSRows := arr(t, queryData(t, pctTS)["rows"])
	wantPct := []struct {
		bucket string
		p50    float64
	}{
		{"2026-01-05T00:00:00Z", 60},
		{"2026-01-06T00:00:00Z", 90},
		{"2026-01-11T00:00:00Z", 100},
	}
	if len(pctTSRows) != len(wantPct) {
		t.Fatalf("pct-only timeseries rows = %+v", pctTSRows)
	}
	for i, want := range wantPct {
		row := obj(t, pctTSRows[i])
		if row["bucket"] != want.bucket {
			t.Fatalf("pct-only bucket %d = %+v", i, row)
		}
		almost(t, "pct-only timeseries p50", obj(t, row["values"])["p50_fps"], want.p50)
	}

	// Timeseries with bucket + platform grouping, mixed metrics.
	groupedTS := e.query(token, map[string]any{
		"op": "timeseries", "event": "fps_sample", "interval": "hour",
		"range":    map[string]any{"from": "2026-01-05T00:00:00Z", "to": "2026-01-06T00:00:00Z"},
		"group_by": []any{"platform"},
		"metrics": []any{
			map[string]any{"op": "count"},
			map[string]any{"op": "avg", "field": "fps", "as": "avg_fps"},
			map[string]any{"op": "p95", "field": "fps", "as": "p95_fps"},
		},
	}).expect(t, http.StatusOK)
	groupedRows := arr(t, queryData(t, groupedTS)["rows"])
	if len(groupedRows) != 2 {
		t.Fatalf("grouped hourly rows = %+v", groupedRows)
	}
	r0, r1 := obj(t, groupedRows[0]), obj(t, groupedRows[1])
	if r0["bucket"] != "2026-01-05T10:00:00Z" || obj(t, r0["group"])["platform"] != "windows" {
		t.Fatalf("grouped row 0 = %+v", r0)
	}
	if r1["bucket"] != "2026-01-05T11:00:00Z" || obj(t, r1["group"])["platform"] != "macos" {
		t.Fatalf("grouped row 1 = %+v", r1)
	}
	almost(t, "grouped avg", obj(t, r0["values"])["avg_fps"], 60)
	almost(t, "grouped p95", obj(t, r0["values"])["p95_fps"], 60)
	almost(t, "grouped avg macos", obj(t, r1["values"])["avg_fps"], 30)

	// Week, month, and minute/hour bucket alignment.
	for _, tc := range []struct {
		interval string
		rangeArg map[string]any
		bucket   string
		count    float64
	}{
		{"week", queryRangeAll, "2026-01-05T00:00:00Z", 6},
		{"month", queryRangeAll, "2026-01-01T00:00:00Z", 6},
		{"hour", map[string]any{"from": "2026-01-05T00:00:00Z", "to": "2026-01-06T00:00:00Z"}, "2026-01-05T10:00:00Z", 1},
		{"minute", map[string]any{"from": "2026-01-05T10:00:00Z", "to": "2026-01-05T11:00:00Z"}, "2026-01-05T10:15:00Z", 1},
	} {
		bres := e.query(token, map[string]any{
			"op": "timeseries", "event": "fps_sample", "interval": tc.interval, "range": tc.rangeArg,
			"metrics": []any{map[string]any{"op": "count"}},
		}).expect(t, http.StatusOK)
		rows := arr(t, queryData(t, bres)["rows"])
		if len(rows) == 0 {
			t.Fatalf("interval %s returned no rows", tc.interval)
		}
		row := obj(t, rows[0])
		if row["bucket"] != tc.bucket {
			t.Fatalf("interval %s first bucket = %v, want %s (rows %+v)", tc.interval, row["bucket"], tc.bucket, rows)
		}
		// Week/month count is all events; hour/minute scopes are narrower.
		if tc.interval == "week" || tc.interval == "month" {
			almost(t, "interval count", obj(t, row["values"])["count"], tc.count)
		}
	}

	// Timeseries truncation.
	tsTrunc := e.query(token, map[string]any{
		"op": "timeseries", "event": "fps_sample", "range": queryRangeAll, "interval": "day",
		"metrics": []any{map[string]any{"op": "count"}}, "limit": 2,
	}).expect(t, http.StatusOK)
	tsTruncData := queryData(t, tsTrunc)
	if len(arr(t, tsTruncData["rows"])) != 2 || tsTruncData["truncated"] != true {
		t.Fatalf("truncated timeseries = %+v", tsTruncData)
	}
	if num(t, obj(t, tsTrunc.json(t)["meta"])["limit"]) != 2 {
		t.Fatalf("timeseries meta limit = %+v", tsTrunc.json(t)["meta"])
	}

	// Distribution histogram and stats.
	distRes := e.query(token, map[string]any{
		"op": "distribution", "event": "fps_sample", "range": queryRangeAll, "field": "fps", "bins": 4,
	}).expect(t, http.StatusOK).json(t)
	distData := obj(t, distRes["data"])
	buckets := arr(t, distData["buckets"])
	if len(buckets) != 4 {
		t.Fatalf("distribution buckets = %+v", buckets)
	}
	lowerWants := []float64{30, 47.5, 65, 82.5}
	upperWants := []float64{47.5, 65, 82.5, 100}
	countWants := []float64{1, 2, 1, 2}
	for i, b := range buckets {
		bm := obj(t, b)
		almost(t, "bucket lower", bm["lower"], lowerWants[i])
		almost(t, "bucket upper", bm["upper"], upperWants[i])
		almost(t, "bucket count", bm["count"], countWants[i])
	}
	stats := obj(t, distData["stats"])
	almost(t, "dist count", stats["count"], 6)
	almost(t, "dist min", stats["min"], 30)
	almost(t, "dist max", stats["max"], 100)
	almost(t, "dist avg", stats["avg"], 66.666667)
	almost(t, "dist p50", stats["p50"], 65)
	almost(t, "dist p90", stats["p90"], 95)
	almost(t, "dist p95", stats["p95"], 97.5)
	almost(t, "dist p99", stats["p99"], 99.5)

	// Distribution constant value -> single bucket; empty -> [] and null stats.
	constDist := queryData(t, e.query(token, map[string]any{
		"op": "distribution", "event": "fps_sample", "range": queryRangeAll, "field": "fps", "bins": 5,
		"filters": []any{map[string]any{"field": "fps", "op": "eq", "value": 60}},
	}).expect(t, http.StatusOK))
	constBuckets := arr(t, constDist["buckets"])
	if len(constBuckets) != 1 {
		t.Fatalf("constant distribution buckets = %+v", constBuckets)
	}
	cb := obj(t, constBuckets[0])
	almost(t, "constant lower", cb["lower"], 60)
	almost(t, "constant upper", cb["upper"], 60)
	almost(t, "constant count", cb["count"], 1)
	emptyDist := queryData(t, e.query(token, map[string]any{
		"op": "distribution", "event": "fps_sample", "range": map[string]any{"from": "2025-01-01T00:00:00Z", "to": "2025-01-02T00:00:00Z"},
		"field": "fps",
	}).expect(t, http.StatusOK))
	if eb, ok := emptyDist["buckets"].([]any); !ok || len(eb) != 0 {
		t.Fatalf("empty distribution buckets = %#v", emptyDist["buckets"])
	}
	es := obj(t, emptyDist["stats"])
	almost(t, "empty dist count", es["count"], 0)
	for _, key := range []string{"min", "max", "avg", "p50", "p90", "p95", "p99"} {
		if v, ok := es[key]; !ok || v != nil {
			t.Fatalf("empty distribution %s = %v (present %v), want null", key, v, ok)
		}
	}

	// Rows: newest first, selected fields only, truncated flag.
	rowsRes := e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": queryRangeAll,
		"fields": []any{"fps", "platform"}, "limit": 2,
	}).expect(t, http.StatusOK)
	rowsBody := rowsRes.json(t)
	rowsData := queryData(t, rowsRes)
	rows := arr(t, rowsData["rows"])
	if len(rows) != 2 || rowsData["truncated"] != true {
		t.Fatalf("rows result = %+v", rowsData)
	}
	r0 = obj(t, rows[0])
	if r0["device_id"] != "dev-1" || r0["occurred_at"] != "2026-01-11T00:00:00.000000000Z" || !strings.HasPrefix(str(t, r0["event_id"]), "evt_") {
		t.Fatalf("rows[0] = %+v", r0)
	}
	r0Data := obj(t, r0["data"])
	if len(r0Data) != 2 || num(t, r0Data["fps"]) != 100 || r0Data["platform"] != "windows" {
		t.Fatalf("rows[0].data = %+v", r0Data)
	}
	r1 = obj(t, rows[1])
	if r1["device_id"] != "dev-2" || num(t, obj(t, r1["data"])["fps"]) != 70 {
		t.Fatalf("rows[1] = %+v", r1)
	}
	if num(t, obj(t, rowsBody["meta"])["limit"]) != 2 {
		t.Fatalf("rows meta = %+v", rowsBody["meta"])
	}

	// Rows pagination with offset keeps global newest-first order.
	offsetRes := e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": queryRangeAll,
		"fields": []any{"fps"}, "limit": 2, "offset": 2,
	}).expect(t, http.StatusOK)
	offsetData := queryData(t, offsetRes)
	offsetRows := arr(t, offsetData["rows"])
	if len(offsetRows) != 2 || offsetData["truncated"] != true {
		t.Fatalf("offset rows = %+v", offsetData)
	}
	if num(t, obj(t, offsetRows[0])["data"].(map[string]any)["fps"]) != 50 || num(t, obj(t, offsetRows[1])["data"].(map[string]any)["fps"]) != 90 {
		t.Fatalf("offset rows order/values = %+v", offsetRows)
	}
	if num(t, obj(t, offsetRes.json(t)["meta"])["offset"]) != 2 || num(t, obj(t, offsetRes.json(t)["meta"])["limit"]) != 2 {
		t.Fatalf("offset rows meta = %+v", offsetRes.json(t)["meta"])
	}
	lastPage := e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": queryRangeAll, "fields": []any{"fps"}, "limit": 2, "offset": 5,
	}).expect(t, http.StatusOK)
	lastData := queryData(t, lastPage)
	if len(arr(t, lastData["rows"])) != 1 || lastData["truncated"] != false {
		t.Fatalf("last offset page = %+v", lastData)
	}

	allOffset := e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": map[string]any{"all": true},
		"fields": []any{"fps"}, "limit": 2, "offset": 4,
	}).expect(t, http.StatusOK).json(t)
	allOffsetData := obj(t, allOffset["data"])
	allOffsetRows := arr(t, allOffsetData["rows"])
	if len(allOffsetRows) != 2 || allOffsetData["truncated"] != false {
		t.Fatalf("range.all rows page = %+v", allOffsetData)
	}
	if num(t, obj(t, allOffsetRows[0])["data"].(map[string]any)["fps"]) != 30 || num(t, obj(t, allOffsetRows[1])["data"].(map[string]any)["fps"]) != 60 {
		t.Fatalf("range.all rows order = %+v", allOffsetRows)
	}
	if meta := obj(t, allOffset["meta"]); meta["all"] != true || num(t, meta["offset"]) != 4 || num(t, meta["scanned"]) != 6 {
		t.Fatalf("range.all rows meta = %+v", meta)
	}

	// Rows full-text search: case-insensitive substring across device, event id, and all field values.
	searchDev := e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": queryRangeAll, "fields": []any{"fps"}, "search": "dev-3",
	}).expect(t, http.StatusOK)
	searchDevData := queryData(t, searchDev)
	searchDevRows := arr(t, searchDevData["rows"])
	if len(searchDevRows) != 1 || str(t, obj(t, searchDevRows[0])["device_id"]) != "dev-3" {
		t.Fatalf("search dev-3 rows = %+v", searchDevRows)
	}
	if num(t, obj(t, searchDev.json(t)["meta"])["scanned"]) != 1 {
		t.Fatalf("search dev-3 meta = %+v", searchDev.json(t)["meta"])
	}

	searchCase := e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": queryRangeAll, "fields": []any{"fps"}, "search": "MACOS",
	}).expect(t, http.StatusOK)
	searchCaseRows := arr(t, queryData(t, searchCase)["rows"])
	if len(searchCaseRows) != 2 || num(t, obj(t, obj(t, searchCaseRows[0])["data"])["fps"]) != 70 || num(t, obj(t, obj(t, searchCaseRows[1])["data"])["fps"]) != 30 {
		t.Fatalf("case-insensitive search rows = %+v", searchCaseRows)
	}

	falseSearch := e.query(token, map[string]any{
		"op": "rows", "event": "flag_event", "range": queryRangeAll, "search": "true",
	}).expect(t, http.StatusOK)
	if len(arr(t, queryData(t, falseSearch)["rows"])) != 2 || num(t, obj(t, falseSearch.json(t)["meta"])["scanned"]) != 2 {
		t.Fatalf("boolean true search = %+v", falseSearch.json(t))
	}
	falseOnly := e.query(token, map[string]any{
		"op": "rows", "event": "flag_event", "range": queryRangeAll, "search": "false",
	}).expect(t, http.StatusOK)
	falseRows := arr(t, queryData(t, falseOnly)["rows"])
	if len(falseRows) != 1 || obj(t, obj(t, falseRows[0])["data"])["active"] != false {
		t.Fatalf("boolean false search = %+v", falseRows)
	}

	noMatch := e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": queryRangeAll, "search": "fps_sample",
	}).expect(t, http.StatusOK)
	if len(arr(t, queryData(t, noMatch)["rows"])) != 0 || num(t, obj(t, noMatch.json(t)["meta"])["scanned"]) != 0 {
		t.Fatalf("no-match search = %+v", noMatch.json(t))
	}
	for _, wildcard := range []string{"%", "v_"} {
		escaped := e.query(token, map[string]any{
			"op": "rows", "event": "fps_sample", "range": queryRangeAll, "search": wildcard,
		}).expect(t, http.StatusOK)
		if len(arr(t, queryData(t, escaped)["rows"])) != 0 {
			t.Fatalf("wildcard %q was not treated literally", wildcard)
		}
	}

	searchFiltered := e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": queryRangeAll,
		"search": "windows", "filters": []any{map[string]any{"field": "fps", "op": "gte", "value": 90}},
		"fields": []any{"fps"}, "limit": 1, "offset": 1,
	}).expect(t, http.StatusOK)
	searchFilteredData := queryData(t, searchFiltered)
	if len(arr(t, searchFilteredData["rows"])) != 1 || num(t, obj(t, searchFiltered.json(t)["meta"])["scanned"]) != 2 {
		t.Fatalf("search + filter + pagination = %+v meta=%+v", searchFilteredData, searchFiltered.json(t)["meta"])
	}

	// Rows with all default fields: optional fields present only when stored.
	allRows := queryData(t, e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": queryRangeAll, "limit": 10,
	}).expect(t, http.StatusOK))
	allRowList := arr(t, allRows["rows"])
	if len(allRowList) != 6 || allRows["truncated"] != false {
		t.Fatalf("all rows = %+v", allRows)
	}
	if obj(t, allRowList[0])["device_id"] != "dev-1" || num(t, obj(t, obj(t, allRowList[0])["data"])["fps"]) != 100 {
		t.Fatalf("all rows order first = %+v", allRowList[0])
	}
	// Index 4 is fps-2 (Jan 5 11:30, no level); index 5 is fps-1 (Jan 5 10:15, level "a").
	fps1Data := obj(t, obj(t, allRowList[5])["data"])
	if fps1Data["level"] != "a" || num(t, fps1Data["fps"]) != 60 {
		t.Fatalf("default fields row with level = %+v", fps1Data)
	}
	fps2Data := obj(t, obj(t, allRowList[4])["data"])
	if _, has := fps2Data["level"]; has {
		t.Fatalf("missing optional field should be omitted, got %+v", fps2Data)
	}
	if len(fps2Data) != 2 {
		t.Fatalf("fps2 data = %+v", fps2Data)
	}

	// Rows: timestamp normalization and filter narrowing.
	filteredRows := queryData(t, e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": queryRangeAll, "fields": []any{"fps"},
		"filters": []any{map[string]any{"field": "fps", "op": "gte", "value": 90}},
	}).expect(t, http.StatusOK))
	fr := arr(t, filteredRows["rows"])
	if len(fr) != 2 || num(t, obj(t, obj(t, fr[0])["data"])["fps"]) != 100 || num(t, obj(t, obj(t, fr[1])["data"])["fps"]) != 90 {
		t.Fatalf("filtered rows = %+v", fr)
	}
	if len(obj(t, obj(t, fr[0])["data"])) != 1 {
		t.Fatalf("fields selection not applied: %+v", fr[0])
	}
	tsRowData := queryData(t, e.query(token, map[string]any{
		"op": "rows", "event": "timestamp_event", "range": queryRangeAll, "fields": []any{"at"},
	}).expect(t, http.StatusOK))
	tsRowsList := arr(t, tsRowData["rows"])
	if len(tsRowsList) != 1 || obj(t, obj(t, tsRowsList[0])["data"])["at"] != "2026-01-05T12:00:00.000000000Z" {
		t.Fatalf("timestamp rows = %+v", tsRowsList)
	}

	// Breaking schema change: remove optional level, purging the one event carrying it.
	doc2 := gameSchemaObj(t)
	delete(schemaFields(t, doc2, "fps_sample"), "level")
	applied := e.applySchema(appID, 1, doc2, true).expect(t, http.StatusOK).json(t)
	if num(t, applied["revision"]) != 2 || num(t, applied["events_kept"]) != 11 || num(t, applied["events_purged"]) != 1 {
		t.Fatalf("breaking apply in query test = %+v", applied)
	}

	// Queries validate against the active schema; removed fields are rejected.
	oldFieldRes := e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "range": queryRangeAll,
		"filters": []any{map[string]any{"field": "level", "op": "contains", "value": "a"}},
		"metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusUnprocessableEntity)
	if oldFieldRes.errorCode(t) != "invalid_query" {
		t.Fatalf("removed field query code = %q", oldFieldRes.errorCode(t))
	}
	issues := queryIssues(t, oldFieldRes)
	if len(issues) == 0 || !strings.Contains(str(t, obj(t, issues[0])["path"]), "filters[0].field") {
		t.Fatalf("removed field issues = %+v", issues)
	}
	remaining := e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "range": queryRangeAll,
		"metrics": []any{map[string]any{"op": "count"}, map[string]any{"op": "avg", "field": "fps", "as": "avg_fps"}},
	}).expect(t, http.StatusOK).json(t)
	if num(t, remaining["schema_revision"]) != 2 {
		t.Fatalf("schema revision after update = %v", remaining["schema_revision"])
	}
	remVals := obj(t, obj(t, remaining["data"])["values"])
	almost(t, "remaining count", remVals["count"], 5)
	almost(t, "remaining avg", remVals["avg_fps"], 68)
	purgedRows := queryData(t, e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample", "range": queryRangeAll,
	}).expect(t, http.StatusOK))
	if len(arr(t, purgedRows["rows"])) != 5 {
		t.Fatalf("purged rows = %+v", purgedRows)
	}
}

func TestQueryValidation(t *testing.T) {
	e := newTestEnv(t, nil)
	appID, publicKey := e.createApp("Query Validation")
	e.publishGameSchema(appID)
	ingestQueryFixture(t, e, publicKey)
	token := e.dashboardToken(appID)

	cases := []struct {
		name    string
		body    map[string]any
		pathSub string
	}{
		{"unknown op", map[string]any{"op": "drop", "event": "fps_sample"}, "op"},
		{"missing op", map[string]any{"event": "fps_sample"}, "op"},
		{"injection event name", map[string]any{"op": "summary", "event": "fps_sample; DROP TABLE events", "metrics": []any{map[string]any{"op": "count"}}}, "event"},
		{"missing event", map[string]any{"op": "summary", "metrics": []any{map[string]any{"op": "count"}}}, "event"},
		{"summary missing metrics", map[string]any{"op": "summary", "event": "fps_sample"}, "metrics"},
		{"summary group_by rejected", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "group_by": []any{"platform"}}, "group_by"},
		{"summary interval rejected", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "interval": "day"}, "interval"},
		{"summary limit rejected", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "limit": 5}, "limit"},
		{"timeseries missing interval", map[string]any{"op": "timeseries", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}, "interval"},
		{"timeseries bad interval", map[string]any{"op": "timeseries", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "interval": "year"}, "interval"},
		{"timeseries too many groups", map[string]any{"op": "timeseries", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "interval": "day", "group_by": []any{"fps", "platform", "level"}}, "group_by"},
		{"breakdown missing group_by", map[string]any{"op": "breakdown", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}, "group_by"},
		{"breakdown duplicate group_by", map[string]any{"op": "breakdown", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "group_by": []any{"platform", "platform"}}, "group_by[1]"},
		{"breakdown unknown group_by", map[string]any{"op": "breakdown", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "group_by": []any{"platform; DROP"}}, "group_by[0]"},
		{"distribution missing field", map[string]any{"op": "distribution", "event": "fps_sample"}, "field"},
		{"distribution nonnumeric field", map[string]any{"op": "distribution", "event": "fps_sample", "field": "platform"}, "field"},
		{"distribution unknown field", map[string]any{"op": "distribution", "event": "fps_sample", "field": "platform; DROP TABLE events"}, "field"},
		{"distribution bins too large", map[string]any{"op": "distribution", "event": "fps_sample", "field": "fps", "bins": 101}, "bins"},
		{"distribution metrics rejected", map[string]any{"op": "distribution", "event": "fps_sample", "field": "fps", "metrics": []any{map[string]any{"op": "count"}}}, "metrics"},
		{"rows metrics rejected", map[string]any{"op": "rows", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}, "metrics"},
		{"rows unknown field", map[string]any{"op": "rows", "event": "fps_sample", "fields": []any{"fps", "drop table"}}, "fields[1]"},
		{"rows duplicate field", map[string]any{"op": "rows", "event": "fps_sample", "fields": []any{"fps", "fps"}}, "fields[1]"},
		{"metric unknown op", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "median", "field": "fps"}}}, "metrics[0].op"},
		{"count with field", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count", "field": "fps"}}}, "metrics[0].field"},
		{"avg without field", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "avg"}}}, "metrics[0].field"},
		{"avg on nonnumeric field", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "avg", "field": "platform"}}}, "metrics[0].field"},
		{"metric injection field", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "avg", "field": "fps) OR 1=1 --"}}}, "metrics[0].field"},
		{"metric bad alias", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count", "as": "Bad Alias!"}}}, "metrics[0].as"},
		{"metric duplicate alias", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count", "as": "x"}, map[string]any{"op": "count", "as": "x"}}}, "metrics[1].as"},
		{"filter injection field", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "filters": []any{map[string]any{"field": "fps) OR 1=1 --", "op": "eq", "value": 1}}}, "filters[0].field"},
		{"filter unknown op", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "filters": []any{map[string]any{"field": "platform", "op": "like", "value": "win"}}}, "filters[0].op"},
		{"filter eq null", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "filters": []any{map[string]any{"field": "platform", "op": "eq", "value": nil}}}, "filters[0].value"},
		{"filter lt on string", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "filters": []any{map[string]any{"field": "platform", "op": "lt", "value": "windows"}}}, "filters[0].op"},
		{"filter contains on number", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "filters": []any{map[string]any{"field": "fps", "op": "contains", "value": "6"}}}, "filters[0].op"},
		{"filter in empty", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "filters": []any{map[string]any{"field": "platform", "op": "in", "value": []any{}}}}, "filters[0].value"},
		{"filter in wrong type", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "filters": []any{map[string]any{"field": "platform", "op": "in", "value": []any{"windows", 7}}}}, "filters[0].value[1]"},
		{"filter eq wrong type", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "filters": []any{map[string]any{"field": "fps", "op": "eq", "value": "fast"}}}, "filters[0].value"},
		{"filter integer fraction", map[string]any{"op": "summary", "event": "quest_solved", "metrics": []any{map[string]any{"op": "count"}}, "filters": []any{map[string]any{"field": "quests_completed", "op": "eq", "value": 1.5}}}, "filters[0].value"},
		{"filter timestamp invalid", map[string]any{"op": "summary", "event": "timestamp_event", "metrics": []any{map[string]any{"op": "count"}}, "filters": []any{map[string]any{"field": "at", "op": "gte", "value": "not-a-time"}}}, "filters[0].value"},
		{"range from after to", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "range": map[string]any{"from": "2026-01-10T00:00:00Z", "to": "2026-01-05T00:00:00Z"}}, "range"},
		{"range bad timestamp", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "range": map[string]any{"from": "yesterday"}}, "range.from"},
		{"range too wide", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "range": map[string]any{"from": "2024-01-01T00:00:00Z", "to": "2026-01-01T00:00:00Z"}}, "range"},
		{"limit negative breakdown", map[string]any{"op": "breakdown", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "group_by": []any{"platform"}, "limit": -1}, "limit"},
		{"breakdown limit above max", map[string]any{"op": "breakdown", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "group_by": []any{"platform"}, "limit": 1001}, "limit"},
		{"rows limit above max", map[string]any{"op": "rows", "event": "fps_sample", "limit": 201}, "limit"},
		{"rows offset negative", map[string]any{"op": "rows", "event": "fps_sample", "offset": -1}, "offset"},
		{"rows offset above max", map[string]any{"op": "rows", "event": "fps_sample", "offset": 100001}, "offset"},
		{"summary offset rejected", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "offset": 1}, "offset"},
		{"breakdown offset rejected", map[string]any{"op": "breakdown", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "group_by": []any{"platform"}, "offset": 1}, "offset"},
		{"range all with from rejected", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "range": map[string]any{"all": true, "from": "2026-01-01T00:00:00Z"}}, "range"},
		{"search rejected for summary", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "search": "windows"}, "search"},
		{"rows search too long", map[string]any{"op": "rows", "event": "fps_sample", "search": strings.Repeat("x", 201)}, "search"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := e.query(token, tc.body).expect(t, http.StatusUnprocessableEntity)
			if code := res.errorCode(t); code != "invalid_query" {
				t.Fatalf("code = %q, body = %s", code, res.body)
			}
			found := false
			for _, issue := range queryIssues(t, res) {
				if strings.Contains(str(t, obj(t, issue)["path"]), tc.pathSub) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("no issue path containing %q in %s", tc.pathSub, res.body)
			}
		})
	}

	// Too many filters and an oversized query body.
	manyFilters := make([]any, 0, 21)
	for i := 0; i < 21; i++ {
		manyFilters = append(manyFilters, map[string]any{"field": "platform", "op": "eq", "value": "windows"})
	}
	res := e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}, "filters": manyFilters,
	}).expect(t, http.StatusUnprocessableEntity)
	if !strings.Contains(string(res.body), `"filters"`) {
		t.Fatalf("too-many-filters response = %s", res.body)
	}
	huge := e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}},
		"filters": []any{map[string]any{"field": "platform", "op": "eq", "value": strings.Repeat("x", 70_000)}},
	}).expect(t, http.StatusRequestEntityTooLarge)
	if huge.errorCode(t) != "payload_too_large" {
		t.Fatalf("oversized query code = %q", huge.errorCode(t))
	}

	// Unknown JSON keys are rejected by strict decoding.
	for _, raw := range []string{
		`{"op":"summary","event":"fps_sample","metrics":[{"op":"count"}],"surprise":true}`,
		`{"op":"summary","event":"fps_sample","metrics":[{"op":"count","surprise":true}]}`,
		`{"op":"summary","event":"fps_sample","metrics":[{"op":"count"}],"filters":[{"field":"platform","op":"eq","value":"windows","surprise":true}]}`,
		`{"op":"summary","event":"fps_sample","metrics":[{"op":"count"}],"range":{"from":"2026-01-01T00:00:00Z","surprise":true}}`,
		`{"op":"summary","event":"fps_sample","metrics":[{"op":"count"}]} trailing`,
	} {
		res := e.query(token, raw).expect(t, http.StatusBadRequest)
		if code := res.errorCode(t); code != "invalid_json" {
			t.Fatalf("raw query %q code = %q", raw, code)
		}
	}

	// The store is unaffected by rejected injection attempts.
	ok := e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "range": queryRangeAll,
		"filters": []any{map[string]any{"field": "fps", "op": "gte", "value": 90}},
		"metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusOK)
	almost(t, "post-injection count", queryValues(t, ok)["count"], 2)
	if n := eventCount(e, ""); n != 12 {
		t.Fatalf("events table changed after rejected queries: %d", n)
	}
}

func TestQueryLimitsAndRangeDefaults(t *testing.T) {
	e := newTestEnv(t, func(c *config.Config) {
		c.QueryMaxScanRows = 4
		c.QueryMaxRows = 3
		c.QueryMaxRawRows = 2
		c.QueryMaxRangeDays = 7
	})
	appID, publicKey := e.createApp("Query Limits")
	e.publishGameSchema(appID)
	ingestQueryFixture(t, e, publicKey)
	token := e.dashboardToken(appID)

	// Range > 7 days.
	res := e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "range": queryRangeAll, "metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusUnprocessableEntity)
	if code := res.errorCode(t); code != "invalid_query" {
		t.Fatalf("range limit code = %q", code)
	}
	foundRange := false
	for _, issue := range queryIssues(t, res) {
		im := obj(t, issue)
		if im["path"] == "range" && strings.Contains(str(t, im["message"]), "7 days") {
			foundRange = true
		}
	}
	if !foundRange {
		t.Fatalf("range limit issues = %s", res.body)
	}
	// Range exactly 7 days (all 6 FPS events in scope) exceeds scan cap 4.
	weekScope := map[string]any{"from": "2026-01-05T00:00:00Z", "to": "2026-01-12T00:00:00Z"}
	res = e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "range": weekScope, "metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusUnprocessableEntity)
	if code := res.errorCode(t); code != "query_scan_limit_exceeded" {
		t.Fatalf("scan limit code = %q", code)
	}
	scanDetails := obj(t, obj(t, res.json(t)["error"])["details"])
	if num(t, scanDetails["scanned"]) != 6 || num(t, scanDetails["limit"]) != 4 {
		t.Fatalf("scan limit details = %+v", scanDetails)
	}
	// Filters reduce the scope below the cap.
	filtered := e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "range": weekScope,
		"filters": []any{map[string]any{"field": "fps", "op": "gte", "value": 90}},
		"metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusOK)
	almost(t, "filtered scan count", queryValues(t, filtered)["count"], 2)

	// Only `to`: implicit 7-day range ending at `to` (Dec 31–Jan 7 -> fps events Jan 5 x2, Jan 6 -> 3 events, 2 buckets).
	toOnly := e.query(token, map[string]any{
		"op": "summary", "event": "fps_sample", "range": map[string]any{"to": "2026-01-07T00:00:00Z"},
		"metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusOK).json(t)
	meta := obj(t, toOnly["meta"])
	if meta["from"] != "2025-12-31T00:00:00.000000000Z" || meta["to"] != "2026-01-07T00:00:00.000000000Z" || num(t, meta["scanned"]) != 3 {
		t.Fatalf("to-only range meta = %+v", meta)
	}
	almost(t, "to-only count", obj(t, obj(t, toOnly["data"])["values"])["count"], 3)

	// Max rows 3: explicit limit above cap rejected, smaller limit truncates.
	res = e.query(token, map[string]any{
		"op": "timeseries", "event": "fps_sample", "interval": "day",
		"range":   map[string]any{"from": "2026-01-01T00:00:00Z", "to": "2026-01-08T00:00:00Z"},
		"metrics": []any{map[string]any{"op": "count"}}, "limit": 4,
	}).expect(t, http.StatusUnprocessableEntity)
	if code := res.errorCode(t); code != "invalid_query" {
		t.Fatalf("timeseries limit error = %q", code)
	}
	trunc := e.query(token, map[string]any{
		"op": "timeseries", "event": "fps_sample", "interval": "day",
		"range":   map[string]any{"from": "2026-01-01T00:00:00Z", "to": "2026-01-08T00:00:00Z"},
		"metrics": []any{map[string]any{"op": "count"}}, "limit": 2,
	}).expect(t, http.StatusOK).json(t)
	truncData := obj(t, trunc["data"])
	if len(arr(t, truncData["rows"])) != 2 || truncData["truncated"] != true {
		t.Fatalf("capped timeseries = %+v", truncData)
	}
	// Default limit = MaxRows (3) with 4 buckets -> truncated true.
	// Jan 5–Jan 12 is exactly 7 days; fps >= 60 leaves 4 events (Jan 5, 6, 8, 11) = scan cap 4, 4 buckets > 3.
	defaultLimited := e.query(token, map[string]any{
		"op": "timeseries", "event": "fps_sample", "interval": "day",
		"range":   map[string]any{"from": "2026-01-05T00:00:00Z", "to": "2026-01-12T00:00:00Z"},
		"filters": []any{map[string]any{"field": "fps", "op": "gte", "value": 60}},
		"metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusOK).json(t)
	dlData := obj(t, defaultLimited["data"])
	if len(arr(t, dlData["rows"])) != 3 || dlData["truncated"] != true || num(t, obj(t, defaultLimited["meta"])["limit"]) != 3 {
		t.Fatalf("default limited timeseries = %+v", defaultLimited)
	}

	// Max raw rows 2.
	res = e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample",
		"range": map[string]any{"from": "2026-01-01T00:00:00Z", "to": "2026-01-08T00:00:00Z"},
		"limit": 3,
	}).expect(t, http.StatusUnprocessableEntity)
	if code := res.errorCode(t); code != "invalid_query" {
		t.Fatalf("rows limit error = %q", code)
	}
	rowsDefault := e.query(token, map[string]any{
		"op": "rows", "event": "fps_sample",
		"range": map[string]any{"from": "2026-01-01T00:00:00Z", "to": "2026-01-08T00:00:00Z"},
	}).expect(t, http.StatusOK).json(t)
	rdData := obj(t, rowsDefault["data"])
	if len(arr(t, rdData["rows"])) != 2 || rdData["truncated"] != true || num(t, obj(t, rowsDefault["meta"])["limit"]) != 2 {
		t.Fatalf("default limited rows = %+v", rowsDefault)
	}

	// Query auth failures and unsupported methods still behave normally.
	e.query("", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusUnauthorized)
	e.get("/v1/query", token).expect(t, http.StatusNotFound)
}
