package server_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/imdonix/dana/internal/config"
)

func TestIngestValidationAndIdempotency(t *testing.T) {
	e := newTestEnv(t, func(c *config.Config) {
		c.MaxIngestBatch = 2
		c.MaxIngestBytes = 2048
		c.MaxFutureSkew = 5 * time.Minute
		c.MaxEventAge = 24 * time.Hour
	})
	appID, publicKey := e.createApp("Ingest Test")
	now := time.Now().UTC()

	// Ingestion before a schema exists is rejected at the request level.
	res := e.ingest(publicKey, ev("fps_sample", "dev-1", map[string]any{"fps": 60, "platform": "windows"})).expect(t, http.StatusConflict)
	if code := res.errorCode(t); code != "schema_not_published" {
		t.Fatalf("no-schema ingest code = %q", code)
	}
	_ = appID

	// Publish the game schema.
	e.publishGameSchema(appID)

	// Request-level validation.
	res = e.do(http.MethodPost, "/v1/ingest", "", map[string]any{"events": []any{}}).expect(t, http.StatusUnauthorized)
	if code := res.errorCode(t); code != "invalid_public_key" {
		t.Fatalf("missing key code = %q", code)
	}
	res = e.do(http.MethodPost, "/v1/ingest", "dpk_not_a_real_key", map[string]any{"events": []any{}}).expect(t, http.StatusUnauthorized)
	if code := res.errorCode(t); code != "invalid_public_key" {
		t.Fatalf("bad key code = %q", code)
	}
	for _, body := range []any{"{", "", `{"events":[],"extra":1}`, `{"events":[{"type":"flag_event","device_id":"d","data":{"active":true},"extra":1}]}`} {
		res = e.do(http.MethodPost, "/v1/ingest", publicKey, body).expect(t, http.StatusBadRequest)
		if code := res.errorCode(t); code != "invalid_json" {
			t.Fatalf("malformed/envelope body %q code = %q", body, code)
		}
	}
	res = e.ingest(publicKey).expect(t, http.StatusUnprocessableEntity)
	if code := res.errorCode(t); code != "invalid_request" {
		t.Fatalf("empty batch code = %q", code)
	}
	res = e.ingest(publicKey,
		ev("flag_event", "d1", map[string]any{"active": true}),
		ev("flag_event", "d2", map[string]any{"active": true}),
		ev("flag_event", "d3", map[string]any{"active": true}),
	).expect(t, http.StatusUnprocessableEntity)
	if code := res.errorCode(t); code != "batch_too_large" {
		t.Fatalf("large batch code = %q", code)
	}
	if batch := obj(t, obj(t, res.json(t)["error"])["details"]); num(t, batch["max_batch"]) != 2 || num(t, batch["received"]) != 3 {
		t.Fatalf("batch_too_large details = %+v", batch)
	}
	res = e.do(http.MethodPost, "/v1/ingest", publicKey, map[string]any{"events": []any{
		map[string]any{"type": "flag_event", "device_id": strings.Repeat("d", 3000), "data": map[string]any{"active": true}},
	}}).expect(t, http.StatusRequestEntityTooLarge)
	if code := res.errorCode(t); code != "payload_too_large" {
		t.Fatalf("large body code = %q", code)
	}

	// Per-event rejections. Each request contains one event and returns 200.
	rejectCases := []struct {
		name     string
		event    map[string]any
		code     string
		field    any // expected data.<field> for schema_violation cases, or details.field
		issueKey string
	}{
		{"blank type", map[string]any{"type": " ", "device_id": "d", "data": map[string]any{}}, "invalid_event", nil, ""},
		{"blank device", ev("flag_event", "   ", map[string]any{"active": true}), "invalid_device_id", nil, ""},
		{"control char device", ev("flag_event", "dev\n1", map[string]any{"active": true}), "invalid_device_id", nil, ""},
		{"long device", ev("flag_event", strings.Repeat("x", 129), map[string]any{"active": true}), "invalid_device_id", nil, ""},
		{"bad event id", evAt("bad id!", "flag_event", "d", "", map[string]any{"active": true}), "invalid_event_id", nil, ""},
		{"bad occurred_at", evAt("", "flag_event", "d", "yesterday", map[string]any{"active": true}), "invalid_occurred_at", nil, ""},
		{"future occurred_at", evAt("", "flag_event", "d", now.Add(10*time.Minute).Format(time.RFC3339Nano), map[string]any{"active": true}), "occurred_at_in_future", nil, ""},
		{"too old occurred_at", evAt("", "flag_event", "d", now.Add(-48*time.Hour).Format(time.RFC3339Nano), map[string]any{"active": true}), "occurred_at_too_old", nil, ""},
		{"missing data", map[string]any{"type": "flag_event", "device_id": "d"}, "invalid_event", nil, ""},
		{"null data", map[string]any{"type": "flag_event", "device_id": "d", "data": nil}, "invalid_event", nil, ""},
		{"array data", map[string]any{"type": "flag_event", "device_id": "d", "data": []any{true}}, "invalid_event", nil, ""},
		{"unknown event type", ev("nope", "d", map[string]any{}), "unknown_event_type", nil, ""},
		{"unknown data field", ev("fps_sample", "d", map[string]any{"fps": 60, "platform": "windows", "extra": 1}), "schema_violation", "data.extra", "unknown_field"},
		{"fps too high", ev("fps_sample", "d", map[string]any{"fps": 1200, "platform": "windows"}), "schema_violation", "data.fps", "max"},
		{"fps wrong type", ev("fps_sample", "d", map[string]any{"fps": "fast", "platform": "windows"}), "schema_violation", "data.fps", "invalid_type"},
		{"bad platform enum", ev("fps_sample", "d", map[string]any{"fps": 60, "platform": "ios"}), "schema_violation", "data.platform", "enum"},
		{"missing required", ev("fps_sample", "d", map[string]any{"platform": "windows"}), "schema_violation", "data.fps", "required"},
		{"fractional integer", ev("quest_solved", "d", map[string]any{"quest_id": "q", "quests_completed": 1.5, "platform": "windows"}), "schema_violation", "data.quests_completed", "not_integer"},
		{"boolean wrong type", ev("flag_event", "d", map[string]any{"active": "yes"}), "schema_violation", "data.active", "invalid_type"},
	}
	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			res := e.ingest(publicKey, tc.event).expect(t, http.StatusOK).json(t)
			if num(t, res["accepted"]) != 0 || num(t, res["rejected"]) != 1 || num(t, res["schema_revision"]) != 1 {
				t.Fatalf("response = %+v", res)
			}
			result := obj(t, arr(t, res["results"])[0])
			if result["status"] != "rejected" || result["code"] != tc.code {
				t.Fatalf("result = %+v, want code %s", result, tc.code)
			}
			details := obj(t, result["details"])
			if tc.code == "schema_violation" {
				if num(t, details["current_revision"]) != 1 {
					t.Fatalf("details current_revision = %+v", details)
				}
				issues := arr(t, details["issues"])
				if len(issues) != 1 {
					t.Fatalf("issues = %+v", issues)
				}
				issue := obj(t, issues[0])
				if issue["field"] != tc.field || issue["code"] != tc.issueKey {
					t.Fatalf("issue = %+v, want %v/%v", issue, tc.field, tc.issueKey)
				}
			}
			if tc.name == "blank type" {
				if details["field"] != "type" {
					t.Fatalf("invalid_event details = %+v", details)
				}
			}
		})
	}
	if n := eventCount(e, ""); n != 0 {
		t.Fatalf("rejected events were stored: %d", n)
	}

	// Accepted event: trimmed device, valid idempotency id, explicit past timestamp within age limit.
	okAt := now.Add(-1 * time.Hour).Format(time.RFC3339Nano)
	res = e.ingest(publicKey, evAt("valid.id:1-x", "fps_sample", "  dev-trim  ", okAt, map[string]any{"fps": 58.5, "platform": "windows", "level": "citadel"})).expect(t, http.StatusOK)
	if res.header.Get("X-Dana-Schema-Revision") != "1" {
		t.Fatalf("schema header = %q", res.header.Get("X-Dana-Schema-Revision"))
	}
	okResp := res.json(t)
	if num(t, okResp["accepted"]) != 1 || num(t, okResp["rejected"]) != 0 {
		t.Fatalf("accepted response = %+v", okResp)
	}
	okResult := obj(t, arr(t, okResp["results"])[0])
	if okResult["status"] != "accepted" || !strings.HasPrefix(str(t, okResult["event_id"]), "evt_") {
		t.Fatalf("accepted result = %+v", okResult)
	}
	if _, has := okResult["duplicate"]; has {
		t.Fatalf("first insert marked duplicate: %+v", okResult)
	}
	var storedDevice string
	if err := e.store.DB().QueryRow(`SELECT device_id FROM events WHERE idempotency_key = ?`, "valid.id:1-x").Scan(&storedDevice); err != nil {
		t.Fatal(err)
	}
	if storedDevice != "dev-trim" {
		t.Fatalf("device_id = %q, want trimmed", storedDevice)
	}

	// Missing occurred_at defaults to receive time; timestamp payload fields normalize to UTC.
	before := time.Now().UTC().Add(-2 * time.Second)
	tsResp := e.ingest(publicKey, ev("timestamp_event", "dev-time", map[string]any{"at": "2026-01-05T14:00:00+02:00", "label": "x"})).expect(t, http.StatusOK).json(t)
	if num(t, tsResp["accepted"]) != 1 {
		t.Fatalf("timestamp event response = %+v", tsResp)
	}
	var occ, payload string
	if err := e.store.DB().QueryRow(`SELECT occurred_at, payload_json FROM events WHERE type = 'timestamp_event'`).Scan(&occ, &payload); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(occ, before.Format("2006-01-02T15:04")) {
		t.Fatalf("default occurred_at = %q, want around %s", occ, before)
	}
	if !strings.Contains(payload, `"at":"2026-01-05T12:00:00.000000000Z"`) {
		t.Fatalf("stored payload = %s", payload)
	}

	// Partial batch: one accepted, one rejected.
	partial := e.ingest(publicKey,
		ev("fps_sample", "dev-ok", map[string]any{"fps": 55, "platform": "windows"}),
		ev("fps_sample", "dev-bad", map[string]any{"fps": -1, "platform": "windows"}),
	).expect(t, http.StatusOK).json(t)
	if num(t, partial["accepted"]) != 1 || num(t, partial["rejected"]) != 1 {
		t.Fatalf("partial response = %+v", partial)
	}
	partialResults := arr(t, partial["results"])
	if obj(t, partialResults[0])["status"] != "accepted" || obj(t, partialResults[1])["status"] != "rejected" {
		t.Fatalf("partial results = %+v", partialResults)
	}
	if num(t, obj(t, partialResults[1])["index"]) != 1 {
		t.Fatalf("rejected index = %+v", partialResults[1])
	}

	// Idempotency inside one batch and across requests, including a different payload.
	dupBatch := e.ingest(publicKey,
		evAt("dup-1", "fps_sample", "dev-dup", "", map[string]any{"fps": 55, "platform": "windows"}),
		evAt("dup-1", "fps_sample", "dev-dup", "", map[string]any{"fps": 99, "platform": "windows"}),
	).expect(t, http.StatusOK).json(t)
	if num(t, dupBatch["accepted"]) != 2 || num(t, dupBatch["rejected"]) != 0 {
		t.Fatalf("dup batch response = %+v", dupBatch)
	}
	dupResults := arr(t, dupBatch["results"])
	first := obj(t, dupResults[0])
	second := obj(t, dupResults[1])
	if first["status"] != "accepted" || second["status"] != "accepted" || second["duplicate"] != true {
		t.Fatalf("dup results = %+v", dupResults)
	}
	if first["event_id"] != second["event_id"] {
		t.Fatalf("duplicate returned a different event id: %v vs %v", first["event_id"], second["event_id"])
	}
	// A retry later with the same key but a different payload still maps to the original event.
	dupAgain := e.ingest(publicKey, evAt("dup-1", "fps_sample", "dev-dup", "", map[string]any{"fps": 12, "platform": "windows"})).expect(t, http.StatusOK).json(t)
	dupResult := obj(t, arr(t, dupAgain["results"])[0])
	if dupResult["duplicate"] != true || dupResult["event_id"] != first["event_id"] {
		t.Fatalf("later duplicate = %+v", dupResult)
	}
	var dupCount, dupFPS int
	if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE idempotency_key = 'dup-1'`).Scan(&dupCount); err != nil {
		t.Fatal(err)
	}
	if err := e.store.DB().QueryRow(`SELECT CAST(json_extract(payload_json, '$.fps') AS INTEGER) FROM events WHERE idempotency_key = 'dup-1'`).Scan(&dupFPS); err != nil {
		t.Fatal(err)
	}
	if dupCount != 1 || dupFPS != 55 {
		t.Fatalf("duplicate storage = count %d fps %d, want 1/55", dupCount, dupFPS)
	}
}

func TestIngestSchemaDiscoveryAndCORS(t *testing.T) {
	e := newTestEnv(t, nil)
	appID, publicKey := e.createApp("CORS Test")
	e.publishGameSchema(appID)

	// OPTIONS preflight needs no credentials and returns CORS headers.
	pre := e.do(http.MethodOptions, "/v1/ingest", "", nil).expect(t, http.StatusNoContent)
	if pre.header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("preflight ACAO = %q", pre.header.Get("Access-Control-Allow-Origin"))
	}
	if got := pre.header.Get("Access-Control-Allow-Headers"); !strings.Contains(got, "Authorization") || !strings.Contains(got, "Content-Type") {
		t.Fatalf("preflight allow headers = %q", got)
	}
	if got := pre.header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, "POST") || !strings.Contains(got, "GET") {
		t.Fatalf("preflight allow methods = %q", got)
	}
	if len(pre.body) != 0 {
		t.Fatalf("preflight body = %q, want empty", pre.body)
	}

	// CORS headers are present on errors as well as successes.
	errRes := e.do(http.MethodPost, "/v1/ingest", "", map[string]any{"events": []any{}}).expect(t, http.StatusUnauthorized)
	if errRes.header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("error response missing ACAO: %+v", errRes.header)
	}
	okRes := e.ingest(publicKey, ev("flag_event", "dev-1", map[string]any{"active": true})).expect(t, http.StatusOK)
	if okRes.header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("success response missing ACAO")
	}

	// GET /v1/schema returns schema + ETag + revision header and supports If-None-Match.
	res := e.get("/v1/schema", publicKey).expect(t, http.StatusOK)
	if res.header.Get("ETag") != `"schema-1"` || res.header.Get("X-Dana-Schema-Revision") != "1" || res.header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("schema headers = %+v", res.header)
	}
	if res.header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("schema response missing ACAO")
	}
	schemaRes := res.json(t)
	if num(t, schemaRes["revision"]) != 1 || obj(t, schemaRes["schema"])["events"] == nil {
		t.Fatalf("schema response = %+v", schemaRes)
	}

	req, err := http.NewRequest(http.MethodGet, e.server.URL+"/v1/schema", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+publicKey)
	req.Header.Set("If-None-Match", `"schema-1"`)
	httpRes, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	notModified, _ := io.ReadAll(httpRes.Body)
	httpRes.Body.Close()
	if httpRes.StatusCode != http.StatusNotModified || len(notModified) != 0 {
		t.Fatalf("If-None-Match = status %d body %q", httpRes.StatusCode, notModified)
	}
	if httpRes.Header.Get("ETag") != `"schema-1"` || httpRes.Header.Get("X-Dana-Schema-Revision") != "1" {
		t.Fatalf("304 headers = %+v", httpRes.Header)
	}
	// A weak ETag also matches; a different revision does not.
	req.Header.Set("If-None-Match", `W/"schema-1"`)
	httpRes, err = e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	httpRes.Body.Close()
	if httpRes.StatusCode != http.StatusNotModified {
		t.Fatalf("weak ETag status = %d", httpRes.StatusCode)
	}
	req.Header.Set("If-None-Match", `"schema-0"`)
	httpRes, err = e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	httpRes.Body.Close()
	if httpRes.StatusCode != http.StatusOK {
		t.Fatalf("non-matching ETag status = %d", httpRes.StatusCode)
	}

	// Disabled applications reject ingestion and schema reads.
	e.do(http.MethodPatch, "/v1/admin/apps/"+appID, testMaster, map[string]any{"status": "disabled"}).expect(t, http.StatusOK)
	disabled := e.ingest(publicKey, ev("flag_event", "dev-1", map[string]any{"active": true})).expect(t, http.StatusForbidden)
	if disabled.errorCode(t) != "app_disabled" || disabled.header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("disabled response = %+v", disabled)
	}
	e.get("/v1/schema", publicKey).expect(t, http.StatusForbidden)
	// Preflight still works for disabled apps.
	e.do(http.MethodOptions, "/v1/ingest", "", nil).expect(t, http.StatusNoContent)
	e.do(http.MethodPatch, "/v1/admin/apps/"+appID, testMaster, map[string]any{"status": "active"}).expect(t, http.StatusOK)
	e.ingest(publicKey, ev("flag_event", "dev-1", map[string]any{"active": true})).expect(t, http.StatusOK)
}

func TestIngestRateLimit(t *testing.T) {
	e := newTestEnv(t, func(c *config.Config) {
		c.IngestRatePerSec = 1
		c.IngestBurst = 1
	})
	appID, publicKey := e.createApp("Rate Test")
	e.publishGameSchema(appID)

	// Preflight must not consume a token.
	e.do(http.MethodOptions, "/v1/ingest", "", nil).expect(t, http.StatusNoContent)
	e.ingest(publicKey, ev("flag_event", "dev-1", map[string]any{"active": true})).expect(t, http.StatusOK)

	limited := e.ingest(publicKey, ev("flag_event", "dev-1", map[string]any{"active": true})).expect(t, http.StatusTooManyRequests)
	if code := limited.errorCode(t); code != "rate_limited" {
		t.Fatalf("rate limit code = %q", code)
	}
	if retry := limited.header.Get("Retry-After"); retry == "" || retry == "0" {
		t.Fatalf("Retry-After = %q", retry)
	}
	if limited.header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("rate limited response missing CORS header")
	}
	details := obj(t, obj(t, limited.json(t)["error"])["details"])
	if num(t, details["retry_after_seconds"]) < 1 {
		t.Fatalf("retry details = %+v", details)
	}
}

func TestIngestSchemaNotPublishedDetail(t *testing.T) {
	e := newTestEnv(t, nil)
	appID, publicKey := e.createApp("No Schema")
	res := e.get("/v1/schema", publicKey).expect(t, http.StatusOK).json(t)
	if num(t, res["revision"]) != 0 || res["schema"] != nil {
		t.Fatalf("schema before publish = %+v", res)
	}
	e.ingest(publicKey, ev("fps_sample", "d", map[string]any{"fps": 1, "platform": "windows"})).expect(t, http.StatusConflict)
	// Publishing a schema makes ingestion available.
	e.publishGameSchema(appID)
	e.ingest(publicKey, ev("fps_sample", "d", map[string]any{"fps": 1, "platform": "windows"})).expect(t, http.StatusOK)
}
