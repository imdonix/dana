package server_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestStaticDocumentationAndVendorRoutes(t *testing.T) {
	e := newTestEnv(t, nil)

	// Documentation UI shell.
	indexRes := e.get("/", "")
	indexRes.expect(t, http.StatusOK)
	if ct := indexRes.header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("index Content-Type = %q", ct)
	}
	if csp := indexRes.header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("docs UI CSP = %q", csp)
	}
	if indexRes.header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("index Cache-Control = %q", indexRes.header.Get("Cache-Control"))
	}
	if !strings.Contains(string(indexRes.body), `id="app"`) {
		t.Fatalf("index body missing app root: %s", indexRes.body)
	}
	// Every hashed asset referenced by index.html is embedded and immutable-cacheable.
	assetPattern := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)
	assetMatches := assetPattern.FindAllStringSubmatch(string(indexRes.body), -1)
	if len(assetMatches) < 2 {
		t.Fatalf("expected JS and CSS asset references in index.html, got %v", assetMatches)
	}
	for _, match := range assetMatches {
		assetRes := e.get(match[1], "").expect(t, http.StatusOK)
		if !strings.Contains(assetRes.header.Get("Cache-Control"), "immutable") {
			t.Fatalf("asset %s Cache-Control = %q", match[1], assetRes.header.Get("Cache-Control"))
		}
		if len(assetRes.body) == 0 {
			t.Fatalf("asset %s is empty", match[1])
		}
		switch {
		case strings.HasSuffix(match[1], ".js"):
			if ct := assetRes.header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
				t.Fatalf("JS asset %s Content-Type = %q", match[1], ct)
			}
		case strings.HasSuffix(match[1], ".css"):
			if ct := assetRes.header.Get("Content-Type"); !strings.Contains(ct, "text/css") {
				t.Fatalf("CSS asset %s Content-Type = %q", match[1], ct)
			}
		}
	}

	// Hosted browser modules and UI stylesheet.
	for _, path := range []string{"/vendor/react.js", "/vendor/react-jsx-runtime.js", "/vendor/react-dom-client.js", "/vendor/recharts.js", "/vendor/htm-react.js", "/vendor/dana-dashboard.js", "/vendor/dana-ui.js", "/vendor/dana-ui.css"} {
		res := e.get(path, "").expect(t, http.StatusOK)
		if res.header.Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s Cache-Control = %q", path, res.header.Get("Cache-Control"))
		}
		if len(res.body) == 0 {
			t.Fatalf("%s is empty", path)
		}
	}
	uiCSS := e.get("/vendor/dana-ui.css", "").expect(t, http.StatusOK)
	if ct := uiCSS.header.Get("Content-Type"); !strings.Contains(ct, "text/css") {
		t.Fatalf("dana-ui.css Content-Type = %q", ct)
	}
	if !strings.Contains(string(uiCSS.body), "backdrop-filter") || !strings.Contains(string(uiCSS.body), "data-theme=\"dark\"") {
		t.Fatalf("dana-ui.css does not look like the glass design system")
	}
	reactJS := e.get("/vendor/react.js", "").expect(t, http.StatusOK)
	if ct := reactJS.header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("react.js Content-Type = %q", ct)
	}
	if !strings.Contains(string(reactJS.body), "useState") || !strings.Contains(string(reactJS.body), "export{") {
		t.Fatalf("react.js does not expose ESM exports")
	}
	danaUI := e.get("/vendor/dana-ui.js", "").expect(t, http.StatusOK)
	for _, export := range []string{"ChartCard", "StatCard", "Page", "SegmentedControl", "DataTable", "ThemeToggle", "formatNumber"} {
		if !strings.Contains(string(danaUI.body), export) {
			t.Fatalf("dana-ui.js missing export %s", export)
		}
	}
	if ct := danaUI.header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("dana-ui.js Content-Type = %q", ct)
	}
	e.get("/vendor/missing.js", "").expect(t, http.StatusNotFound)
	e.get("/vendor/", "").expect(t, http.StatusNotFound)
	e.get("/vendor/chunks/", "").expect(t, http.StatusNotFound)

	// Agent documentation is raw Markdown with stable paths.
	llms := e.get("/llms.txt", "").expect(t, http.StatusOK)
	if ct := llms.header.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("llms.txt Content-Type = %q", ct)
	}
	for _, want := range []string{"Five-step agent workflow", "/docs/dashboard.md", "/docs/examples/dashboard.html", "schema_outdated"} {
		if !strings.Contains(string(llms.body), want) {
			t.Fatalf("llms.txt missing %q", want)
		}
	}
	docs := map[string]struct {
		contentType string
		contains    []string
	}{
		"/docs/admin-api.md":            {"text/markdown; charset=utf-8", []string{"breaking_change_requires_confirmation", "allow_breaking", "rotate-token"}},
		"/docs/schemas.md":              {"text/markdown; charset=utf-8", []string{"events_kept", "fps_sample", "never silently drops"}},
		"/docs/ingestion.md":            {"text/markdown; charset=utf-8", []string{"X-Dana-Schema-Revision", "schema_outdated", "device_id"}},
		"/docs/dashboard.md":            {"text/markdown; charset=utf-8", []string{"@dana/ui", "/vendor/react.js", "importmap", "ChartCard"}},
		"/docs/querying.md":             {"text/markdown; charset=utf-8", []string{"query_scan_limit_exceeded", "half-open", "distribution"}},
		"/docs/examples/game.md":        {"text/markdown; charset=utf-8", []string{"Aurora Runner", "evt-fps-1", "schema_outdated", "events_purged"}},
		"/docs/examples/dashboard.html": {"text/plain; charset=utf-8", []string{"@dana/ui", "dana-ui.css", "useDanaQuery", "starter-toolbar"}},
		"/docs/development.md":          {"text/markdown; charset=utf-8", []string{"Architecture", "DANA_MASTER_KEY", "make e2e"}},
	}
	for path, want := range docs {
		res := e.get(path, "").expect(t, http.StatusOK)
		if ct := res.header.Get("Content-Type"); ct != want.contentType {
			t.Fatalf("%s Content-Type = %q, want %q", path, ct, want.contentType)
		}
		if res.header.Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s Cache-Control = %q", path, res.header.Get("Cache-Control"))
		}
		for _, needle := range want.contains {
			if !strings.Contains(string(res.body), needle) {
				t.Fatalf("%s missing %q", path, needle)
			}
		}
	}
	missingDocs := e.get("/docs/missing.md", "").expect(t, http.StatusNotFound)
	if !strings.Contains(missingDocs.header.Get("Content-Type"), "text/plain") {
		t.Fatalf("missing docs Content-Type = %q", missingDocs.header.Get("Content-Type"))
	}
	e.get("/docs/", "").expect(t, http.StatusNotFound)

	// The starter dashboard's import-map targets resolve, and its head contains every required mapping.
	starter := e.get("/docs/examples/dashboard.html", "").expect(t, http.StatusOK)
	for _, module := range []string{"react", "react/jsx-runtime", "react-dom/client", "recharts", "htm/react", "@dana/dashboard", "@dana/ui"} {
		if !strings.Contains(string(starter.body), `"`+module+`": "/vendor/`) {
			t.Fatalf("starter dashboard import map missing %q", module)
		}
	}
	for _, want := range []string{"useDanaQuery", "ChartCard", "StatCard", "DataTable", "SegmentedControl", "starter-toolbar", "ComposedChart"} {
		if !strings.Contains(string(starter.body), want) {
			t.Fatalf("starter dashboard missing %q", want)
		}
	}
	if strings.Contains(string(starter.body), "ThemeToggle") {
		t.Fatal("starter dashboard must not add its own theme toggle; the system header owns light/dark mode")
	}
	// Starter CSS path resolves.
	cssPathPattern := regexp.MustCompile(`href="(/vendor/dana-ui\.css)"`)
	if m := cssPathPattern.FindStringSubmatch(string(starter.body)); m == nil {
		t.Fatal("starter dashboard does not link dana-ui.css")
	} else {
		e.get(m[1], "").expect(t, http.StatusOK)
	}

	// Health endpoints and fallbacks.
	health := e.get("/healthz", "").expect(t, http.StatusOK).json(t)
	if health["status"] != "ok" {
		t.Fatalf("healthz = %+v", health)
	}
	ready := e.get("/readyz", "").expect(t, http.StatusOK).json(t)
	if ready["status"] != "ready" {
		t.Fatalf("readyz = %+v", ready)
	}
	notFound := e.get("/v1/nope", "").expect(t, http.StatusNotFound)
	if notFound.errorCode(t) != "not_found" {
		t.Fatalf("unknown API GET = %s", notFound.body)
	}
	e.get("/nope", "").expect(t, http.StatusNotFound)

	// Common security headers are on API and static responses.
	apiRes := e.get("/v1/admin/apps", testMaster).expect(t, http.StatusOK)
	for _, res := range []*testResponse{apiRes, indexRes} {
		if res.header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("missing nosniff header: %+v", res.header)
		}
		if res.header.Get("Referrer-Policy") != "no-referrer" {
			t.Fatalf("missing referrer policy: %+v", res.header)
		}
	}

	// Readiness fails when the database is unavailable.
	if err := e.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	badReady := e.get("/readyz", "").expect(t, http.StatusServiceUnavailable)
	if badReady.errorCode(t) != "not_ready" {
		t.Fatalf("unavailable readyz = %s", badReady.body)
	}
}
