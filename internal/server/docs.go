package server

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const docsUICSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func (s *Server) staticHandler(immutable bool) http.Handler {
	// webFS is rooted at web/dist, so request paths /assets/... and /vendor/...
	// map directly to embedded files without stripping.
	fileServer := http.FileServer(http.FS(s.webFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		if immutable {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			writeError(w, http.StatusNotFound, "not_found", "no such endpoint", nil)
			return
		}
		http.NotFound(w, r)
		return
	}
	index, err := fs.ReadFile(s.webFS, "index.html")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>dana web UI not built</title><body style="font-family:system-ui;padding:2rem"><h1>dana web UI is not built</h1><p>Run <code>npm run build</code> in <code>web/</code> and rebuild the Go binary. Agent documentation remains available at <a href="/llms.txt">/llms.txt</a> and <a href="/docs/">/docs/</a>.</p></body>`))
		return
	}
	w.Header().Set("Content-Security-Policy", docsUICSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(index)
}

func (s *Server) handleLLMs(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(s.docsFS, "llms.txt")
	if err != nil {
		writeText(w, http.StatusNotFound, "llms.txt is not embedded in this build")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleDocsFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("path")
	if name == "" || !fs.ValidPath(name) || strings.HasSuffix(name, "/") {
		writeText(w, http.StatusNotFound, "documentation file not found")
		return
	}
	info, err := fs.Stat(s.docsFS, name)
	if err != nil || info.IsDir() {
		writeText(w, http.StatusNotFound, "documentation file not found")
		return
	}
	data, err := fs.ReadFile(s.docsFS, name)
	if err != nil {
		writeText(w, http.StatusNotFound, "documentation file not found")
		return
	}
	ext := path.Ext(name)
	contentType := "text/plain; charset=utf-8"
	switch ext {
	case ".md":
		contentType = "text/markdown; charset=utf-8"
	case ".json":
		contentType = "application/json; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func writeText(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(message + "\n"))
}
