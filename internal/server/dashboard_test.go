package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestDashboardPublishingAndAccess(t *testing.T) {
	e := newTestEnv(t, nil)
	appID, publicKey := e.createApp("Dashboard Test")
	e.publishGameSchema(appID)

	// Unknown app and dashboard rotation before publish.
	res := e.publishDashboard("app_missing", basicDashboardHTML, false).expect(t, http.StatusNotFound)
	if code := res.errorCode(t); code != "app_not_found" {
		t.Fatalf("missing app dashboard code = %q", code)
	}
	res = e.do(http.MethodPost, "/v1/admin/apps/"+appID+"/dashboard/rotate-token", testMaster, nil).expect(t, http.StatusNotFound)
	if code := res.errorCode(t); code != "dashboard_not_found" {
		t.Fatalf("rotate-before-publish code = %q", code)
	}

	// First publish returns 201 plus a token and sharing URL.
	html1 := `<!doctype html><html><head><title>One</title></head><body><div id="root">one</div></body></html>`
	pub := e.publishDashboard(appID, html1, false).expect(t, http.StatusCreated).json(t)
	dash := obj(t, pub["dashboard"])
	dashID := str(t, dash["id"])
	token := str(t, dash["token"])
	path := str(t, dash["path"])
	if !strings.HasPrefix(dashID, "dsh_") || !strings.HasPrefix(token, "drd_") {
		t.Fatalf("dashboard id/token = %q / %q", dashID, token)
	}
	if num(t, dash["version"]) != 1 {
		t.Fatalf("version = %v", dash["version"])
	}
	if path != "/d/"+dashID {
		t.Fatalf("path = %q, want /d/%s", path, dashID)
	}
	if str(t, dash["url"]) != testPublicURL+path+"#k="+token {
		t.Fatalf("url = %q", dash["url"])
	}
	if str(t, dash["updated_at"]) == "" {
		t.Fatal("missing updated_at")
	}

	// The token is not stored in a recoverable form and never appears on GET app.
	appRes := e.get("/v1/admin/apps/"+appID, testMaster).expect(t, http.StatusOK)
	if strings.Contains(string(appRes.body), token) {
		t.Fatal("GET app leaked dashboard token")
	}
	app := obj(t, appRes.json(t)["app"])
	appDash := obj(t, app["dashboard"])
	if appDash["id"] != dashID || num(t, appDash["version"]) != 1 || appDash["path"] != path {
		t.Fatalf("app dashboard metadata = %+v", appDash)
	}
	if _, has := appDash["token"]; has {
		t.Fatal("GET app exposed token")
	}
	if _, has := appDash["url"]; has {
		t.Fatal("GET app exposed sharing URL")
	}

	// The default dashboard route serves dana's host shell (header + dashboard iframe +
	// built-in data browser routes) without auth, with strict host security headers.
	hostRes := e.get(path, "").expect(t, http.StatusOK)
	if ct := hostRes.header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("host Content-Type = %q", ct)
	}
	if !strings.Contains(string(hostRes.body), `id="host-root"`) || !strings.Contains(string(hostRes.body), "/assets/") {
		t.Fatalf("host shell body unexpected: %s", hostRes.body)
	}
	hostCsp := hostRes.header.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "connect-src 'self'", "frame-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'"} {
		if !strings.Contains(hostCsp, want) {
			t.Fatalf("host CSP missing %q: %s", want, hostCsp)
		}
	}
	if strings.Contains(hostCsp, "unsafe-eval") || strings.Contains(hostCsp, "unsafe-inline") && strings.Contains(hostCsp, "script-src 'self' 'unsafe-inline'") {
		t.Fatalf("host CSP must not allow eval/inline scripts: %s", hostCsp)
	}
	for header, want := range map[string]string{
		"Cache-Control":          "no-store",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := hostRes.header.Get(header); got != want {
			t.Fatalf("host %s = %q, want %q", header, got, want)
		}
	}
	// The uploaded dashboard HTML is served in the host's iframe at /d/{id}/frame.
	framePath := path + "/frame"
	frameRes := e.get(framePath, "").expect(t, http.StatusOK)
	if string(frameRes.body) != html1 {
		t.Fatalf("dashboard frame body = %q", frameRes.body)
	}
	if ct := frameRes.header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("frame Content-Type = %q", ct)
	}
	frameCsp := frameRes.header.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self' 'unsafe-inline'", "connect-src 'self'", "frame-ancestors 'self'", "base-uri 'none'", "form-action 'none'"} {
		if !strings.Contains(frameCsp, want) {
			t.Fatalf("frame CSP missing %q: %s", want, frameCsp)
		}
	}
	if strings.Contains(frameCsp, "unsafe-eval") {
		t.Fatalf("frame CSP must not allow eval: %s", frameCsp)
	}
	for header, want := range map[string]string{
		"Cache-Control":          "no-store",
		"X-Frame-Options":        "SAMEORIGIN",
		"Referrer-Policy":        "no-referrer",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := frameRes.header.Get(header); got != want {
			t.Fatalf("frame %s = %q, want %q", header, got, want)
		}
	}
	// Every built-in data-browser URL is served by the same host shell.
	for _, dataPath := range []string{path + "/data", path + "/data/fps_sample"} {
		dataRes := e.get(dataPath, "").expect(t, http.StatusOK)
		if !strings.Contains(string(dataRes.body), `id="host-root"`) {
			t.Fatalf("%s did not serve the host shell", dataPath)
		}
	}
	e.get("/d/dsh_missing", "").expect(t, http.StatusNotFound)
	e.get("/d/dsh_missing/data/fps_sample", "").expect(t, http.StatusNotFound)
	e.get("/d/dsh_missing/frame", "").expect(t, http.StatusNotFound)

	// Read token scope and query auth boundaries.
	if token == testMaster || token == publicKey {
		t.Fatal("test tokens unexpectedly equal")
	}
	e.query("", map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusUnauthorized).errorCode(t)
	for _, wrong := range []string{testMaster, publicKey, "drd_not_a_real_token"} {
		res = e.query(wrong, map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusUnauthorized)
		if code := res.errorCode(t); code != "invalid_read_token" {
			t.Fatalf("wrong token code = %q", code)
		}
		e.get("/v1/dashboard/schema", wrong).expect(t, http.StatusUnauthorized)
	}
	schemaRes := e.get("/v1/dashboard/schema", token).expect(t, http.StatusOK).json(t)
	if num(t, schemaRes["revision"]) != 1 || schemaRes["schema"] == nil {
		t.Fatalf("dashboard schema = %+v", schemaRes)
	}
	if appInfo := obj(t, schemaRes["app"]); appInfo["name"] != "Dashboard Test" || appInfo["id"] != appID {
		t.Fatalf("dashboard schema app info = %+v", schemaRes["app"])
	}
	e.query(token, map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusOK)

	// Update HTML without rotating: link stays valid and response omits token/url.
	html2 := strings.Replace(html1, "one", "two", 1)
	upd := e.publishDashboard(appID, html2, false).expect(t, http.StatusOK).json(t)
	dash = obj(t, upd["dashboard"])
	if num(t, dash["version"]) != 2 || dash["id"] != dashID {
		t.Fatalf("updated dashboard = %+v", dash)
	}
	if _, has := dash["token"]; has {
		t.Fatal("update without rotation unexpectedly returned token")
	}
	if _, has := dash["url"]; has {
		t.Fatal("update without rotation unexpectedly returned url")
	}
	if string(e.get(framePath, "").expect(t, http.StatusOK).body) != html2 {
		t.Fatal("dashboard frame did not update")
	}
	e.query(token, map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusOK)

	// Update with rotate_token rotates and invalidates the old link.
	html3 := strings.Replace(html2, "two", "three", 1)
	updRot := e.publishDashboard(appID, html3, true).expect(t, http.StatusOK).json(t)
	dash = obj(t, updRot["dashboard"])
	newToken := str(t, dash["token"])
	if num(t, dash["version"]) != 3 || newToken == token || !strings.HasPrefix(newToken, "drd_") {
		t.Fatalf("rotated dashboard = %+v", dash)
	}
	if str(t, dash["url"]) != testPublicURL+path+"#k="+newToken {
		t.Fatalf("rotated url = %q", dash["url"])
	}
	oldRes := e.query(token, map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusUnauthorized)
	if code := oldRes.errorCode(t); code != "invalid_read_token" {
		t.Fatalf("old token code = %q", code)
	}
	e.query(newToken, map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusOK)

	// Explicit rotation endpoint keeps version, returns new access, kills previous token.
	rotRes := e.do(http.MethodPost, "/v1/admin/apps/"+appID+"/dashboard/rotate-token", testMaster, nil).expect(t, http.StatusOK).json(t)
	rotDash := obj(t, rotRes["dashboard"])
	latestToken := str(t, rotDash["token"])
	if latestToken == newToken || num(t, rotDash["version"]) != 3 || rotDash["id"] != dashID {
		t.Fatalf("rotate endpoint response = %+v", rotDash)
	}
	e.query(newToken, map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusUnauthorized)
	e.query(latestToken, map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusOK)

	// Empty or oversized HTML validation.
	e.publishDashboard(appID, "   \n", false).expect(t, http.StatusUnprocessableEntity).errorCode(t)
	res = e.publishDashboard(appID, "", false).expect(t, http.StatusUnprocessableEntity)
	if code := res.errorCode(t); code != "invalid_dashboard" {
		t.Fatalf("empty HTML code = %q", code)
	}

	// Disabled application blocks data access but admin management still works; re-enable restores it.
	e.do(http.MethodPatch, "/v1/admin/apps/"+appID, testMaster, map[string]any{"status": "disabled"}).expect(t, http.StatusOK)
	dis := e.query(latestToken, map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusForbidden)
	if code := dis.errorCode(t); code != "app_disabled" {
		t.Fatalf("disabled query code = %q", code)
	}
	e.get("/v1/dashboard/schema", latestToken).expect(t, http.StatusForbidden)
	e.ingest(publicKey, ev("flag_event", "d", map[string]any{"active": true})).expect(t, http.StatusForbidden)
	// Host shell and frame HTML remain available; only data access is blocked.
	e.get(path, "").expect(t, http.StatusOK)
	e.get(framePath, "").expect(t, http.StatusOK)
	e.do(http.MethodPatch, "/v1/admin/apps/"+appID, testMaster, map[string]any{"status": "active"}).expect(t, http.StatusOK)
	e.query(latestToken, map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusOK)

	// Dashboard before schema: schema endpoint says revision 0 / null; query is 409.
	otherID, _ := e.createApp("No Schema Dashboard")
	otherPub := e.publishDashboard(otherID, basicDashboardHTML, false).expect(t, http.StatusCreated).json(t)
	otherToken := str(t, obj(t, otherPub["dashboard"])["token"])
	otherSchema := e.get("/v1/dashboard/schema", otherToken).expect(t, http.StatusOK).json(t)
	if num(t, otherSchema["revision"]) != 0 || otherSchema["schema"] != nil {
		t.Fatalf("dashboard schema before publish = %+v", otherSchema)
	}
	res = e.query(otherToken, map[string]any{"op": "summary", "event": "fps_sample", "metrics": []any{map[string]any{"op": "count"}}}).expect(t, http.StatusConflict)
	if code := res.errorCode(t); code != "schema_not_published" {
		t.Fatalf("query before schema code = %q", code)
	}
}

func TestDashboardDeleteEvents(t *testing.T) {
	e := newTestEnv(t, nil)
	appID, publicKey := e.createApp("Delete Test")
	e.publishGameSchema(appID)

	// Seed records across four event types; remember server event IDs by idempotency id.
	ingestEvents := []map[string]any{
		evAt("keep-a", "flag_event", "dev-1", "", map[string]any{"active": true}),
		evAt("keep-b", "flag_event", "dev-2", "", map[string]any{"active": false}),
		evAt("fps-1", "fps_sample", "dev-1", "", map[string]any{"fps": 60, "platform": "windows"}),
		evAt("quest-1", "quest_solved", "dev-2", "", map[string]any{"quest_id": "q1", "quests_completed": 1, "platform": "windows"}),
	}
	ing := e.ingest(publicKey, ingestEvents...).expect(t, http.StatusOK).json(t)
	if num(t, ing["accepted"]) != 4 {
		t.Fatalf("seed ingest = %+v", ing)
	}
	eventIDs := map[string]string{}
	for i, result := range arr(t, ing["results"]) {
		eventIDs[ingestEvents[i]["id"].(string)] = str(t, obj(t, result)["event_id"])
	}
	dashToken := e.dashboardToken(appID)
	deletePath := "/v1/dashboard/events/delete"

	// Credential scoping: only the dashboard token may delete.
	for _, token := range []string{"", testMaster, publicKey, "drd_not_a_real_token"} {
		res := e.do(http.MethodPost, deletePath, token, map[string]any{"event": "flag_event", "ids": []any{eventIDs["keep-a"]}}).expect(t, http.StatusUnauthorized)
		if code := res.errorCode(t); code != "invalid_read_token" {
			t.Fatalf("delete with token %q code = %q", token, code)
		}
	}

	// Request validation.
	invalid := []struct {
		name string
		body any
		want string
	}{
		{"empty ids", map[string]any{"event": "flag_event", "ids": []any{}}, "invalid_request"},
		{"missing event", map[string]any{"ids": []any{eventIDs["keep-a"]}}, "invalid_request"},
		{"unknown event", map[string]any{"event": "not_in_schema", "ids": []any{eventIDs["keep-a"]}}, "invalid_request"},
		{"malformed id", map[string]any{"event": "flag_event", "ids": []any{"not-an-event-id"}}, "invalid_request"},
		{"duplicate ids", map[string]any{"event": "flag_event", "ids": []any{eventIDs["keep-a"], eventIDs["keep-a"]}}, "invalid_request"},
		{"too many ids", map[string]any{"event": "flag_event", "ids": manyIDs(101)}, "invalid_request"},
	}
	for _, tc := range invalid {
		res := e.do(http.MethodPost, deletePath, dashToken, tc.body).expect(t, http.StatusUnprocessableEntity)
		if code := res.errorCode(t); code != tc.want {
			t.Fatalf("%s: code = %q, want %q", tc.name, code, tc.want)
		}
	}
	res := e.do(http.MethodPost, deletePath, dashToken, `{"event":"flag_event","ids":["evt_"],"surprise":true}`).expect(t, http.StatusBadRequest)
	if code := res.errorCode(t); code != "invalid_json" {
		t.Fatalf("unknown delete field code = %q", code)
	}

	// Delete one flag event; the other events stay.
	del := e.do(http.MethodPost, deletePath, dashToken, map[string]any{"event": "flag_event", "ids": []any{eventIDs["keep-a"]}}).expect(t, http.StatusOK).json(t)
	if del["event"] != "flag_event" || num(t, del["requested"]) != 1 || num(t, del["deleted"]) != 1 {
		t.Fatalf("delete response = %+v", del)
	}
	if n := eventCount(e, "flag_event"); n != 1 {
		t.Fatalf("flag events after delete = %d, want 1", n)
	}
	if n := eventCount(e, "fps_sample"); n != 1 {
		t.Fatalf("unrelated fps events changed: %d", n)
	}

	// Deleting again is harmless (deleted 0); deleting an ID of another type is scoped to the named type.
	again := e.do(http.MethodPost, deletePath, dashToken, map[string]any{"event": "flag_event", "ids": []any{eventIDs["keep-a"]}}).expect(t, http.StatusOK).json(t)
	if num(t, again["requested"]) != 1 || num(t, again["deleted"]) != 0 {
		t.Fatalf("repeat delete = %+v", again)
	}
	wrongType := e.do(http.MethodPost, deletePath, dashToken, map[string]any{"event": "flag_event", "ids": []any{eventIDs["fps-1"]}}).expect(t, http.StatusOK).json(t)
	if num(t, wrongType["deleted"]) != 0 || eventCount(e, "fps_sample") != 1 {
		t.Fatalf("delete with mismatched event type deleted data: %+v", wrongType)
	}

	// Multi-ID delete: one real ID plus one valid-format missing ID.
	missingID := "evt_" + strings.Repeat("0", 32)
	multi := e.do(http.MethodPost, deletePath, dashToken, map[string]any{"event": "flag_event", "ids": []any{eventIDs["keep-b"], missingID}}).expect(t, http.StatusOK).json(t)
	if num(t, multi["requested"]) != 2 || num(t, multi["deleted"]) != 1 || eventCount(e, "flag_event") != 0 {
		t.Fatalf("multi delete = %+v (events %d)", multi, eventCount(e, "flag_event"))
	}

	// Deleted records disappear from the query API and counted totals.
	queryRes := e.query(dashToken, map[string]any{
		"op": "summary", "event": "flag_event", "range": map[string]any{"all": true}, "metrics": []any{map[string]any{"op": "count"}},
	}).expect(t, http.StatusOK)
	if v := queryRes.json(t)["data"].(map[string]any)["values"].(map[string]any)["count"]; num(t, v) != 0 {
		t.Fatalf("post-delete flag count = %v", v)
	}
	remainingRows := e.query(dashToken, map[string]any{
		"op": "rows", "event": "fps_sample", "range": map[string]any{"all": true},
	}).expect(t, http.StatusOK).json(t)
	if len(arr(t, obj(t, remainingRows["data"])["rows"])) != 1 {
		t.Fatalf("remaining fps rows = %+v", remainingRows)
	}

	// Deleting an ID from another application leaves that application's event intact.
	otherID, otherKey := e.createApp("Other App")
	e.publishGameSchema(otherID)
	otherIng := e.ingest(otherKey, evAt("other-1", "flag_event", "dev-9", "", map[string]any{"active": true})).expect(t, http.StatusOK).json(t)
	otherEventID := str(t, obj(t, arr(t, otherIng["results"])[0])["event_id"])
	cross := e.do(http.MethodPost, deletePath, dashToken, map[string]any{"event": "flag_event", "ids": []any{otherEventID}}).expect(t, http.StatusOK).json(t)
	var firstAppFlagCount int
	if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE app_id = ? AND type = 'flag_event'`, appID).Scan(&firstAppFlagCount); err != nil {
		t.Fatal(err)
	}
	if num(t, cross["deleted"]) != 0 || firstAppFlagCount != 0 {
		t.Fatalf("cross-application delete affected data: %+v (first app flag count %d)", cross, firstAppFlagCount)
	}
	var otherCount int
	if err := e.store.DB().QueryRow(`SELECT COUNT(*) FROM events WHERE app_id = ?`, otherID).Scan(&otherCount); err != nil {
		t.Fatal(err)
	}
	if otherCount != 1 {
		t.Fatalf("other application event count = %d, want 1", otherCount)
	}

	// Disabled applications cannot delete; re-enabling restores the token scope.
	e.do(http.MethodPatch, "/v1/admin/apps/"+appID, testMaster, map[string]any{"status": "disabled"}).expect(t, http.StatusOK)
	disabled := e.do(http.MethodPost, deletePath, dashToken, map[string]any{"event": "fps_sample", "ids": []any{eventIDs["fps-1"]}}).expect(t, http.StatusForbidden)
	if code := disabled.errorCode(t); code != "app_disabled" {
		t.Fatalf("disabled delete code = %q", code)
	}
	e.do(http.MethodPatch, "/v1/admin/apps/"+appID, testMaster, map[string]any{"status": "active"}).expect(t, http.StatusOK)
	fpsDel := e.do(http.MethodPost, deletePath, dashToken, map[string]any{"event": "fps_sample", "ids": []any{eventIDs["fps-1"]}}).expect(t, http.StatusOK).json(t)
	if num(t, fpsDel["deleted"]) != 1 || eventCount(e, "fps_sample") != 0 {
		t.Fatalf("re-enabled delete = %+v", fpsDel)
	}

	// Applications without a published schema reject deletion with 409.
	noSchemaID, _ := e.createApp("No Schema Delete")
	noSchemaToken := e.dashboardToken(noSchemaID)
	noSchema := e.do(http.MethodPost, deletePath, noSchemaToken, map[string]any{"event": "flag_event", "ids": []any{otherEventID}}).expect(t, http.StatusConflict)
	if code := noSchema.errorCode(t); code != "schema_not_published" {
		t.Fatalf("no-schema delete code = %q", code)
	}
}

func manyIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("evt_%032x", i+1)
	}
	return ids
}
