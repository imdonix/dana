package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/imdonix/dana/docs"
	"github.com/imdonix/dana/internal/config"
	"github.com/imdonix/dana/internal/server"
	"github.com/imdonix/dana/internal/store"
	"github.com/imdonix/dana/web"
)

const (
	testMaster    = "test-master-key-that-is-at-least-32-characters"
	testPublicURL = "https://analytics.example.test"
)

type testEnv struct {
	t      *testing.T
	cfg    config.Config
	store  *store.Store
	server *httptest.Server
	client *http.Client
}

type testResponse struct {
	status int
	header http.Header
	body   []byte
}

func newTestEnv(t *testing.T, tweak func(*config.Config)) *testEnv {
	t.Helper()
	cfg := config.Default()
	cfg.MasterKey = testMaster
	cfg.PublicURL = testPublicURL
	cfg.DBPath = filepath.Join(t.TempDir(), "dana.db")
	cfg.IngestRatePerSec = 0
	cfg.IngestBurst = 0
	cfg.QueryTimeout = 5 * time.Second
	if tweak != nil {
		tweak(&cfg)
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	webFS, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		t.Fatalf("web sub: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(cfg, st, webFS, docs.FS, logger)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		_ = st.Close()
	})
	return &testEnv{t: t, cfg: cfg, store: st, server: ts, client: ts.Client()}
}

func (e *testEnv) do(method, path, token string, body any) *testResponse {
	e.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
		reader = nil
	case string:
		reader = strings.NewReader(b)
	case []byte:
		reader = bytes.NewReader(b)
	default:
		encoded, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal request: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		e.t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		e.t.Fatalf("read response: %v", err)
	}
	return &testResponse{status: res.StatusCode, header: res.Header.Clone(), body: data}
}

func (e *testEnv) get(path, token string) *testResponse {
	return e.do(http.MethodGet, path, token, nil)
}

func (r *testResponse) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatalf("decode JSON response (status %d): %v\nbody: %s", r.status, err, r.body)
	}
	return m
}

func (r *testResponse) expect(t *testing.T, status int) *testResponse {
	t.Helper()
	if r.status != status {
		t.Fatalf("status = %d, want %d\nbody: %s", r.status, status, r.body)
	}
	return r
}

func (r *testResponse) errorCode(t *testing.T) string {
	t.Helper()
	m := r.json(t)
	errObj, ok := m["error"].(map[string]any)
	if !ok {
		t.Fatalf("response has no error object: %s", r.body)
		return ""
	}
	code, _ := errObj["code"].(string)
	return code
}

func (e *testEnv) createApp(name string) (id, publicKey string) {
	e.t.Helper()
	res := e.do(http.MethodPost, "/v1/admin/apps", testMaster, map[string]any{"name": name}).expect(e.t, http.StatusCreated).json(e.t)
	app := obj(e.t, res["app"])
	id = str(e.t, app["id"])
	publicKey = str(e.t, app["public_key"])
	if !strings.HasPrefix(id, "app_") {
		e.t.Fatalf("app id %q missing app_ prefix", id)
	}
	if !strings.HasPrefix(publicKey, "dpk_") {
		e.t.Fatalf("public key %q missing dpk_ prefix", publicKey)
	}
	return id, publicKey
}

func obj(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("expected object, got %T (%v)", v, v)
	}
	return m
}

func arr(t *testing.T, v any) []any {
	t.Helper()
	a, ok := v.([]any)
	if !ok {
		t.Fatalf("expected array, got %T (%v)", v, v)
	}
	return a
}

func str(t *testing.T, v any) string {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("expected string, got %T (%v)", v, v)
	}
	return s
}

func num(t *testing.T, v any) float64 {
	t.Helper()
	n, ok := v.(float64)
	if !ok {
		t.Fatalf("expected number, got %T (%v)", v, v)
	}
	return n
}

func eventCount(e *testEnv, eventType string) int {
	e.t.Helper()
	var n int
	query := `SELECT COUNT(*) FROM events`
	var args []any
	if eventType != "" {
		query += ` WHERE type = ?`
		args = append(args, eventType)
	}
	if err := e.store.DB().QueryRow(query, args...).Scan(&n); err != nil {
		e.t.Fatalf("count events: %v", err)
	}
	return n
}

const gameSchemaJSON = `{
  "events": {
    "fps_sample": {
      "display_name": "Frame rate sample",
      "description": "A sampled frame rate.",
      "fields": {
        "fps": {"type": "number", "required": true, "min": 0, "max": 1000, "unit": "fps"},
        "platform": {"type": "string", "required": true, "enum": ["windows", "macos", "linux"]},
        "level": {"type": "string", "max_length": 64}
      }
    },
    "quest_solved": {
      "fields": {
        "quest_id": {"type": "string", "required": true, "max_length": 64},
        "quests_completed": {"type": "integer", "required": true, "min": 1},
        "platform": {"type": "string", "required": true, "enum": ["windows", "macos", "linux"]}
      }
    },
    "flag_event": {
      "fields": {
        "active": {"type": "boolean", "required": true}
      }
    },
    "timestamp_event": {
      "fields": {
        "at": {"type": "timestamp", "required": true},
        "label": {"type": "string"}
      }
    }
  }
}`

func gameSchemaObj(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(gameSchemaJSON), &m); err != nil {
		t.Fatalf("game schema fixture: %v", err)
	}
	return m
}

func schemaEvents(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	return obj(t, doc["events"])
}

func schemaFields(t *testing.T, doc map[string]any, event string) map[string]any {
	t.Helper()
	return obj(t, obj(t, schemaEvents(t, doc)[event])["fields"])
}

func (e *testEnv) previewSchema(appID string, base int, schemaDoc any) *testResponse {
	e.t.Helper()
	return e.do(http.MethodPost, "/v1/admin/apps/"+appID+"/schema/preview", testMaster, map[string]any{
		"base_revision": base,
		"schema":        schemaDoc,
	})
}

func (e *testEnv) applySchema(appID string, base int, schemaDoc any, allowBreaking bool) *testResponse {
	e.t.Helper()
	body := map[string]any{"base_revision": base, "schema": schemaDoc}
	if allowBreaking {
		body["allow_breaking"] = true
	}
	return e.do(http.MethodPut, "/v1/admin/apps/"+appID+"/schema", testMaster, body)
}

func (e *testEnv) publishGameSchema(appID string) {
	e.t.Helper()
	e.applySchema(appID, 0, gameSchemaObj(e.t), false).expect(e.t, http.StatusOK)
}

func (e *testEnv) adminSchema(appID string) (revision int, schema map[string]any) {
	e.t.Helper()
	res := e.get("/v1/admin/apps/"+appID+"/schema", testMaster).expect(e.t, http.StatusOK).json(e.t)
	revision = int(num(e.t, res["revision"]))
	if res["schema"] == nil {
		return revision, nil
	}
	return revision, obj(e.t, res["schema"])
}

func (e *testEnv) ingest(publicKey string, events ...map[string]any) *testResponse {
	e.t.Helper()
	return e.do(http.MethodPost, "/v1/ingest", publicKey, map[string]any{"events": events})
}

func ev(eventType, deviceID string, data map[string]any) map[string]any {
	return map[string]any{"type": eventType, "device_id": deviceID, "data": data}
}

func evAt(id, eventType, deviceID, occurredAt string, data map[string]any) map[string]any {
	e := ev(eventType, deviceID, data)
	if id != "" {
		e["id"] = id
	}
	if occurredAt != "" {
		e["occurred_at"] = occurredAt
	}
	return e
}

func (e *testEnv) publishDashboard(appID, htmlStr string, rotate bool) *testResponse {
	e.t.Helper()
	body := map[string]any{"html": htmlStr}
	if rotate {
		body["rotate_token"] = true
	}
	return e.do(http.MethodPut, "/v1/admin/apps/"+appID+"/dashboard", testMaster, body)
}

const basicDashboardHTML = `<!doctype html><html><head><title>Basic</title></head><body><div id="root"></div></body></html>`

func (e *testEnv) query(token string, body any) *testResponse {
	e.t.Helper()
	return e.do(http.MethodPost, "/v1/query", token, body)
}

func mustNotContain(t *testing.T, haystack []byte, needle string) {
	t.Helper()
	if strings.Contains(string(haystack), needle) {
		t.Fatalf("response unexpectedly contains %q: %s", needle, haystack)
	}
}

func fmtAny(v any) string { return fmt.Sprintf("%v", v) }
