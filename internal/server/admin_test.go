package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAdminAppsAndAuth(t *testing.T) {
	e := newTestEnv(t, nil)

	// Missing and wrong master keys are rejected; non-admins never reach handlers.
	for _, token := range []string{"", "wrong-master-key-that-is-long-enough-0000"} {
		res := e.do(http.MethodPost, "/v1/admin/apps", token, map[string]any{"name": "Nope"}).expect(t, http.StatusUnauthorized)
		if code := res.errorCode(t); code != "invalid_master_key" {
			t.Fatalf("error code = %q", code)
		}
	}

	// Create trims the name and generates app id + public key.
	created := e.do(http.MethodPost, "/v1/admin/apps", testMaster, map[string]any{"name": "  Aurora Runner  "}).expect(t, http.StatusCreated).json(t)
	app := obj(t, created["app"])
	appID := str(t, app["id"])
	publicKey := str(t, app["public_key"])
	if app["name"] != "Aurora Runner" {
		t.Fatalf("name = %v", app["name"])
	}
	if !strings.HasPrefix(appID, "app_") || !strings.HasPrefix(publicKey, "dpk_") {
		t.Fatalf("unexpected id/key: %v / %v", appID, publicKey)
	}
	if app["status"] != "active" || num(t, app["schema_revision"]) != 0 || app["dashboard"] != nil {
		t.Fatalf("unexpected new app: %+v", app)
	}

	// List and get.
	list := e.get("/v1/admin/apps", testMaster).expect(t, http.StatusOK).json(t)
	apps := arr(t, list["apps"])
	if len(apps) != 1 || obj(t, apps[0])["id"] != appID {
		t.Fatalf("unexpected list: %+v", list)
	}
	got := e.get("/v1/admin/apps/"+appID, testMaster).expect(t, http.StatusOK).json(t)
	if obj(t, got["app"])["public_key"] != publicKey {
		t.Fatalf("unexpected get: %+v", got)
	}

	// Request validation.
	var res *testResponse
	res = e.do(http.MethodPost, "/v1/admin/apps", testMaster, `{"name":"X","surprise":true}`).expect(t, http.StatusBadRequest)
	if code := res.errorCode(t); code != "invalid_json" {
		t.Fatalf("unknown field code = %q", code)
	}
	res = e.do(http.MethodPost, "/v1/admin/apps", testMaster, map[string]any{"name": "   "}).expect(t, http.StatusUnprocessableEntity)
	if code := res.errorCode(t); code != "invalid_request" {
		t.Fatalf("blank name code = %q", code)
	}
	res = e.do(http.MethodPost, "/v1/admin/apps", testMaster, map[string]any{"name": strings.Repeat("x", 101)}).expect(t, http.StatusUnprocessableEntity)
	if code := res.errorCode(t); code != "invalid_request" {
		t.Fatalf("long name code = %q", code)
	}

	// An application's public key is not an admin credential.
	res = e.do(http.MethodGet, "/v1/admin/apps", publicKey, nil).expect(t, http.StatusUnauthorized)
	if code := res.errorCode(t); code != "invalid_master_key" {
		t.Fatalf("public key admin code = %q", code)
	}

	// Patch name and status.
	patchedRes := e.do(http.MethodPatch, "/v1/admin/apps/"+appID, testMaster, map[string]any{"name": " Aurora Prime ", "status": "disabled"}).expect(t, http.StatusOK).json(t)
	patched := obj(t, patchedRes["app"])
	if patched["name"] != "Aurora Prime" || patched["status"] != "disabled" {
		t.Fatalf("unexpected patched app: %+v", patched)
	}
	for _, body := range []any{
		map[string]any{},
		map[string]any{"status": "paused"},
		map[string]any{"name": ""},
	} {
		e.do(http.MethodPatch, "/v1/admin/apps/"+appID, testMaster, body).expect(t, http.StatusUnprocessableEntity)
	}

	// Re-enable so public endpoints work again.
	e.do(http.MethodPatch, "/v1/admin/apps/"+appID, testMaster, map[string]any{"status": "active"}).expect(t, http.StatusOK)
	if res := e.get("/v1/schema", publicKey).expect(t, http.StatusOK); res.status != http.StatusOK {
		t.Fatalf("re-enabled schema status = %d", res.status)
	}

	// Initial schema state.
	rev, schemaDoc := e.adminSchema(appID)
	if rev != 0 || schemaDoc != nil {
		t.Fatalf("initial schema = rev %d doc %+v", rev, schemaDoc)
	}
	pub := e.get("/v1/schema", publicKey).expect(t, http.StatusOK)
	if revHdr := pub.header.Get("X-Dana-Schema-Revision"); revHdr != "0" {
		t.Fatalf("X-Dana-Schema-Revision = %q", revHdr)
	}
	pubJSON := pub.json(t)
	if num(t, pubJSON["revision"]) != 0 || pubJSON["schema"] != nil {
		t.Fatalf("public initial schema = %+v", pubJSON)
	}

	// Rotate public key: old key stops working immediately.
	rot := e.do(http.MethodPost, "/v1/admin/apps/"+appID+"/public-key/rotate", testMaster, nil).expect(t, http.StatusOK).json(t)
	newKey := str(t, obj(t, rot["app"])["public_key"])
	if newKey == publicKey || !strings.HasPrefix(newKey, "dpk_") {
		t.Fatalf("unexpected rotated key: %q", newKey)
	}
	res = e.get("/v1/schema", publicKey).expect(t, http.StatusUnauthorized)
	if code := res.errorCode(t); code != "invalid_public_key" {
		t.Fatalf("old key code = %q", code)
	}
	e.get("/v1/schema", newKey).expect(t, http.StatusOK)

	// Unknown resources.
	res = e.get("/v1/admin/apps/app_missing", testMaster).expect(t, http.StatusNotFound)
	if code := res.errorCode(t); code != "app_not_found" {
		t.Fatalf("missing app code = %q", code)
	}
	e.do(http.MethodPatch, "/v1/admin/apps/app_missing", testMaster, map[string]any{"name": "x"}).expect(t, http.StatusNotFound)
	e.do(http.MethodPost, "/v1/admin/apps/app_missing/public-key/rotate", testMaster, nil).expect(t, http.StatusNotFound)
}

func TestSchemaPublishingAndPurge(t *testing.T) {
	e := newTestEnv(t, nil)
	appID, publicKey := e.createApp("Aurora Runner")

	// Invalid schema is rejected with structured issues and changes nothing.
	bad := gameSchemaObj(t)
	schemaEvents(t, bad)["fps_typo"] = map[string]any{"fields": map[string]any{"x": map[string]any{"type": "array"}}}
	res := e.previewSchema(appID, 0, bad).expect(t, http.StatusUnprocessableEntity)
	if code := res.errorCode(t); code != "invalid_schema" {
		t.Fatalf("invalid schema code = %q", code)
	}
	issues := arr(t, obj(t, obj(t, res.json(t)["error"])["details"])["issues"])
	if len(issues) == 0 {
		t.Fatal("expected schema validation issues")
	}

	// Initial preview.
	doc := gameSchemaObj(t)
	prev := e.previewSchema(appID, 0, doc).expect(t, http.StatusOK).json(t)
	if num(t, prev["base_revision"]) != 0 || num(t, prev["next_revision"]) != 1 || prev["breaking"] != false {
		t.Fatalf("unexpected initial preview: %+v", prev)
	}
	if num(t, prev["events_kept"]) != 0 || num(t, prev["events_purged"]) != 0 {
		t.Fatalf("unexpected initial counts: %+v", prev)
	}
	fpsPrev := obj(t, obj(t, prev["events"])["fps_sample"])
	if fpsPrev["change"] != "added" {
		t.Fatalf("fps preview = %+v", fpsPrev)
	}
	if changes, ok := fpsPrev["changes"].([]any); !ok || len(changes) != 0 {
		t.Fatalf("added event changes must be an empty array, got %#v", fpsPrev["changes"])
	}

	// Stale base revision.
	res = e.applySchema(appID, 1, doc, false).expect(t, http.StatusConflict)
	if code := res.errorCode(t); code != "revision_conflict" {
		t.Fatalf("stale apply code = %q", code)
	}
	if cur := num(t, obj(t, obj(t, res.json(t)["error"])["details"])["current_revision"]); cur != 0 {
		t.Fatalf("current_revision = %v", cur)
	}

	// Initial apply.
	applied := e.applySchema(appID, 0, doc, false).expect(t, http.StatusOK).json(t)
	if num(t, applied["revision"]) != 1 || applied["breaking"] != false {
		t.Fatalf("initial apply = %+v", applied)
	}
	if num(t, applied["events_kept"]) != 0 || num(t, applied["events_purged"]) != 0 {
		t.Fatalf("initial apply counts = %+v", applied)
	}
	if rev, sc := e.adminSchema(appID); rev != 1 || len(obj(t, sc["events"])) != 4 {
		t.Fatalf("admin schema after apply = rev %d, %+v", rev, sc)
	} else if got := obj(t, obj(t, sc["events"])["fps_sample"])["display_name"]; got != "Frame rate sample" {
		t.Fatalf("stored display_name = %v", got)
	}

	// Ingest: 5 FPS events (3 carry optional level, 2 omit it), 2 quests, 1 flag, 1 timestamp.
	initialEvents := []map[string]any{
		ev("fps_sample", "dev-a", map[string]any{"fps": 58.5, "platform": "windows", "level": "citadel"}),
		ev("fps_sample", "dev-b", map[string]any{"fps": 44.0, "platform": "macos", "level": "frostvault"}),
		ev("fps_sample", "dev-a", map[string]any{"fps": 61.2, "platform": "windows"}),
		ev("fps_sample", "dev-c", map[string]any{"fps": 39.8, "platform": "linux", "level": "citadel"}),
		ev("fps_sample", "dev-b", map[string]any{"fps": 57.4, "platform": "macos"}),
		ev("quest_solved", "dev-a", map[string]any{"quest_id": "ascent", "quests_completed": 3, "platform": "windows"}),
		ev("quest_solved", "dev-b", map[string]any{"quest_id": "ascent", "quests_completed": 1, "platform": "macos"}),
		ev("flag_event", "dev-a", map[string]any{"active": true}),
		ev("timestamp_event", "dev-b", map[string]any{"at": "2026-01-05T14:00:00+02:00"}),
	}
	res = e.ingest(publicKey, initialEvents...).expect(t, http.StatusOK)
	if got := res.header.Get("X-Dana-Schema-Revision"); got != "1" {
		t.Fatalf("ingest schema header = %q", got)
	}
	ing := res.json(t)
	if num(t, ing["schema_revision"]) != 1 || num(t, ing["accepted"]) != 9 || num(t, ing["rejected"]) != 0 {
		t.Fatalf("initial ingest = %+v", ing)
	}
	if n := eventCount(e, ""); n != 9 {
		t.Fatalf("event count = %d, want 9", n)
	}

	// Compatible update: add optional field + new event type. All history kept.
	doc2 := gameSchemaObj(t)
	schemaFields(t, doc2, "fps_sample")["extra"] = map[string]any{"type": "string"}
	schemaEvents(t, doc2)["new_event"] = map[string]any{"fields": map[string]any{}}
	prev2 := e.previewSchema(appID, 1, doc2).expect(t, http.StatusOK).json(t)
	if prev2["breaking"] != false || num(t, prev2["events_kept"]) != 9 || num(t, prev2["events_purged"]) != 0 {
		t.Fatalf("compatible preview = %+v", prev2)
	}
	if got := obj(t, obj(t, prev2["events"])["new_event"]); got["change"] != "added" || num(t, got["events_kept"]) != 0 {
		t.Fatalf("new_event preview = %+v", got)
	}
	app2 := e.applySchema(appID, 1, doc2, false).expect(t, http.StatusOK).json(t)
	if num(t, app2["revision"]) != 2 || app2["breaking"] != false || num(t, app2["events_kept"]) != 9 || num(t, app2["events_purged"]) != 0 {
		t.Fatalf("compatible apply = %+v", app2)
	}
	if n := eventCount(e, ""); n != 9 {
		t.Fatalf("event count after compatible apply = %d, want 9", n)
	}

	// Breaking update: remove optional level while keeping extra and new_event.
	doc3 := gameSchemaObj(t)
	schemaFields(t, doc3, "fps_sample")["extra"] = map[string]any{"type": "string"}
	schemaEvents(t, doc3)["new_event"] = map[string]any{"fields": map[string]any{}}
	delete(schemaFields(t, doc3, "fps_sample"), "level")

	prev3 := e.previewSchema(appID, 2, doc3).expect(t, http.StatusOK).json(t)
	if prev3["breaking"] != true {
		t.Fatalf("breaking preview should be breaking: %+v", prev3)
	}
	if num(t, prev3["events_kept"]) != 6 || num(t, prev3["events_purged"]) != 3 {
		t.Fatalf("breaking preview counts = kept %v purged %v, want 6/3", prev3["events_kept"], prev3["events_purged"])
	}
	evPrev := obj(t, obj(t, prev3["events"])["fps_sample"])
	if evPrev["change"] != "breaking" || num(t, evPrev["events_kept"]) != 2 || num(t, evPrev["events_purged"]) != 3 {
		t.Fatalf("fps breaking preview = %+v", evPrev)
	}
	changes := arr(t, evPrev["changes"])
	if len(changes) != 1 {
		t.Fatalf("fps changes = %+v", changes)
	}
	fc := obj(t, changes[0])
	if fc["field"] != "level" || fc["change"] != "field_removed" || fc["breaking"] != true {
		t.Fatalf("field change = %+v", fc)
	}
	if got := obj(t, obj(t, prev3["events"])["quest_solved"]); got["change"] != "compatible" || num(t, got["events_kept"]) != 2 {
		t.Fatalf("quest preview = %+v", got)
	}

	// Confirmation required: no data or revision changes.
	res = e.applySchema(appID, 2, doc3, false).expect(t, http.StatusConflict)
	if code := res.errorCode(t); code != "breaking_change_requires_confirmation" {
		t.Fatalf("breaking apply code = %q", code)
	}
	details := obj(t, obj(t, res.json(t)["error"])["details"])
	if details["breaking"] != true || num(t, details["events_kept"]) != 6 || num(t, details["events_purged"]) != 3 {
		t.Fatalf("breaking error details = %+v", details)
	}
	if n := eventCount(e, ""); n != 9 {
		t.Fatalf("data changed before confirmation: %d events", n)
	}
	if rev, _ := e.adminSchema(appID); rev != 2 {
		t.Fatalf("revision changed before confirmation: %d", rev)
	}

	// Confirmed apply purges only nonconforming events, atomically.
	app3 := e.applySchema(appID, 2, doc3, true).expect(t, http.StatusOK).json(t)
	if num(t, app3["revision"]) != 3 || app3["breaking"] != true || num(t, app3["events_kept"]) != 6 || num(t, app3["events_purged"]) != 3 {
		t.Fatalf("breaking apply = %+v", app3)
	}
	if n := eventCount(e, ""); n != 6 {
		t.Fatalf("event count after purge = %d, want 6", n)
	}
	if n := eventCount(e, "fps_sample"); n != 2 {
		t.Fatalf("fps count after purge = %d, want 2", n)
	}
	if n := eventCount(e, "quest_solved"); n != 2 {
		t.Fatalf("quest count after purge = %d, want 2", n)
	}
	if n := eventCount(e, "timestamp_event"); n != 1 {
		t.Fatalf("timestamp_event count after purge = %d, want 1", n)
	}
	var tsPayload string
	if err := e.store.DB().QueryRow(`SELECT payload_json FROM events WHERE type = 'timestamp_event'`).Scan(&tsPayload); err != nil {
		t.Fatalf("load timestamp payload: %v", err)
	}
	if !strings.Contains(tsPayload, `"at":"2026-01-05T12:00:00.000000000Z"`) {
		t.Fatalf("timestamp payload was not canonicalized: %s", tsPayload)
	}

	// Old-shape write: rejected with schema_outdated and a clear alert payload.
	res = e.ingest(publicKey, ev("fps_sample", "dev-old", map[string]any{"fps": 55.0, "platform": "windows", "level": "citadel"})).expect(t, http.StatusOK)
	if got := res.header.Get("X-Dana-Schema-Revision"); got != "3" {
		t.Fatalf("schema header = %q", got)
	}
	oldResp := res.json(t)
	if num(t, oldResp["schema_revision"]) != 3 || num(t, oldResp["accepted"]) != 0 || num(t, oldResp["rejected"]) != 1 {
		t.Fatalf("old write response = %+v", oldResp)
	}
	oldResult := obj(t, arr(t, oldResp["results"])[0])
	if oldResult["status"] != "rejected" || oldResult["code"] != "schema_outdated" {
		t.Fatalf("old write result = %+v", oldResult)
	}
	oldDetails := obj(t, oldResult["details"])
	if num(t, oldDetails["current_revision"]) != 3 || str(t, oldDetails["hint"]) == "" {
		t.Fatalf("old write details = %+v", oldDetails)
	}
	oldIssue := obj(t, arr(t, oldDetails["issues"])[0])
	if oldIssue["field"] != "data.level" || oldIssue["code"] != "unknown_field" {
		t.Fatalf("old write issue = %+v", oldIssue)
	}
	if n := eventCount(e, ""); n != 6 {
		t.Fatalf("rejected event was stored: %d events", n)
	}

	// A new-shape write is accepted against revision 3.
	newResp := e.ingest(publicKey, ev("fps_sample", "dev-new", map[string]any{"fps": 55.0, "platform": "windows"})).expect(t, http.StatusOK).json(t)
	if num(t, newResp["accepted"]) != 1 || num(t, newResp["schema_revision"]) != 3 {
		t.Fatalf("new write response = %+v", newResp)
	}
	if n := eventCount(e, ""); n != 7 {
		t.Fatalf("event count = %d, want 7", n)
	}

	// Removing an event type purges all events of that type.
	doc4 := gameSchemaObj(t)
	schemaFields(t, doc4, "fps_sample")["extra"] = map[string]any{"type": "string"}
	schemaEvents(t, doc4)["new_event"] = map[string]any{"fields": map[string]any{}}
	delete(schemaEvents(t, doc4), "quest_solved")
	prev4 := e.previewSchema(appID, 3, doc4).expect(t, http.StatusOK).json(t)
	qPrev := obj(t, obj(t, prev4["events"])["quest_solved"])
	if qPrev["change"] != "removed" || num(t, qPrev["events_purged"]) != 2 || num(t, qPrev["events_kept"]) != 0 {
		t.Fatalf("removed event preview = %+v", qPrev)
	}
	if prev4["breaking"] != true || num(t, prev4["events_kept"]) != 5 || num(t, prev4["events_purged"]) != 2 {
		t.Fatalf("removal preview totals = %+v", prev4)
	}
	e.applySchema(appID, 3, doc4, false).expect(t, http.StatusConflict)
	app4 := e.applySchema(appID, 3, doc4, true).expect(t, http.StatusOK).json(t)
	if num(t, app4["revision"]) != 4 || num(t, app4["events_kept"]) != 5 || num(t, app4["events_purged"]) != 2 {
		t.Fatalf("removal apply = %+v", app4)
	}
	if n := eventCount(e, "quest_solved"); n != 0 {
		t.Fatalf("quest events after type removal = %d, want 0", n)
	}
	if n := eventCount(e, ""); n != 5 {
		t.Fatalf("event count after type removal = %d, want 5", n)
	}

	// Removed event type and unknown event type alerts.
	removed := e.ingest(publicKey, ev("quest_solved", "dev-a", map[string]any{"quest_id": "ascent", "quests_completed": 2, "platform": "windows"})).expect(t, http.StatusOK).json(t)
	removedResult := obj(t, arr(t, removed["results"])[0])
	if removedResult["code"] != "event_type_removed" || num(t, obj(t, removedResult["details"])["current_revision"]) != 4 {
		t.Fatalf("removed-type result = %+v", removedResult)
	}
	unknown := e.ingest(publicKey, ev("never_seen", "dev-a", map[string]any{})).expect(t, http.StatusOK).json(t)
	unknownResult := obj(t, arr(t, unknown["results"])[0])
	if unknownResult["code"] != "unknown_event_type" || num(t, obj(t, unknownResult["details"])["current_revision"]) != 4 {
		t.Fatalf("unknown-type result = %+v", unknownResult)
	}

	// Stale revision conflict after revision 4.
	res = e.previewSchema(appID, 3, doc4).expect(t, http.StatusConflict)
	if code := res.errorCode(t); code != "revision_conflict" {
		t.Fatalf("stale preview code = %q", code)
	}
	if cur := num(t, obj(t, obj(t, res.json(t)["error"])["details"])["current_revision"]); cur != 4 {
		t.Fatalf("stale preview current_revision = %v", cur)
	}

	// Revision history is retained for audit.
	var revisions int
	if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM schema_revisions WHERE app_id = ?`, appID).Scan(&revisions); err != nil {
		t.Fatal(err)
	}
	if revisions != 4 {
		t.Fatalf("schema revisions = %d, want 4", revisions)
	}
}

func TestSchemaTypeChangePurgesFractionalIntegers(t *testing.T) {
	e := newTestEnv(t, nil)
	appID, publicKey := e.createApp("Type Change")
	doc := map[string]any{"events": map[string]any{
		"score": map[string]any{"fields": map[string]any{
			"points": map[string]any{"type": "number", "required": true},
		}},
	}}
	e.applySchema(appID, 0, doc, false).expect(t, http.StatusOK)
	e.ingest(publicKey,
		ev("score", "dev-1", map[string]any{"points": 1.5}),
		ev("score", "dev-2", map[string]any{"points": 2}),
		ev("score", "dev-3", map[string]any{"points": 10.0}),
	).expect(t, http.StatusOK)

	doc2 := map[string]any{"events": map[string]any{
		"score": map[string]any{"fields": map[string]any{
			"points": map[string]any{"type": "integer", "required": true},
		}},
	}}
	prev := e.previewSchema(appID, 1, doc2).expect(t, http.StatusOK).json(t)
	if prev["breaking"] != true || num(t, prev["events_kept"]) != 2 || num(t, prev["events_purged"]) != 1 {
		t.Fatalf("type-change preview = %+v", prev)
	}
	changes := arr(t, obj(t, obj(t, prev["events"])["score"])["changes"])
	if len(changes) != 1 || obj(t, changes[0])["change"] != "type_changed" {
		t.Fatalf("type-change details = %+v", changes)
	}
	applied := e.applySchema(appID, 1, doc2, true).expect(t, http.StatusOK).json(t)
	if num(t, applied["events_kept"]) != 2 || num(t, applied["events_purged"]) != 1 {
		t.Fatalf("type-change apply = %+v", applied)
	}
	var kept int
	if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE type = 'score' AND payload_json LIKE '%1.5%'`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != 0 {
		t.Fatalf("fractional event survived integer conversion: %d", kept)
	}
	if n := eventCount(e, "score"); n != 2 {
		t.Fatalf("score events = %d, want 2", n)
	}
}

func TestSchemaPreviewDoesNotAppearInApplyErrorShape(t *testing.T) {
	// Sanity-check the JSON encoding of empty changes arrays in apply results.
	e := newTestEnv(t, nil)
	appID, _ := e.createApp("Shape")
	doc := map[string]any{"events": map[string]any{"ping": map[string]any{"fields": map[string]any{}}}}
	res := e.applySchema(appID, 0, doc, false).expect(t, http.StatusOK)
	var decoded map[string]any
	if err := json.Unmarshal(res.body, &decoded); err != nil {
		t.Fatal(err)
	}
	ping := obj(t, obj(t, decoded["events"])["ping"])
	if changes, ok := ping["changes"].([]any); !ok || len(changes) != 0 {
		t.Fatalf("apply changes array = %#v", ping["changes"])
	}
}
