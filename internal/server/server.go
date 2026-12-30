// Package server exposes dana's HTTP API, dashboard runtime, and documentation.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/imdonix/dana/internal/auth"
	"github.com/imdonix/dana/internal/config"
	"github.com/imdonix/dana/internal/query"
	"github.com/imdonix/dana/internal/ratelimit"
	"github.com/imdonix/dana/internal/schema"
	"github.com/imdonix/dana/internal/store"
)

type contextKey int

const appContextKey contextKey = iota

// Server wires configuration, persistence, query execution, and static assets.
type Server struct {
	cfg     config.Config
	store   *store.Store
	engine  *query.Engine
	limiter *ratelimit.Limiter
	webFS   fs.FS
	docsFS  fs.FS
	logger  *slog.Logger
	mux     *http.ServeMux
	handler http.Handler
}

// New constructs a Server and registers all routes.
func New(cfg config.Config, st *store.Store, webFS, docsFS fs.FS, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		cfg:   cfg,
		store: st,
		engine: query.New(st.DB(), query.Options{
			MaxRangeDays: cfg.QueryMaxRangeDays,
			MaxRows:      cfg.QueryMaxRows,
			MaxRawRows:   cfg.QueryMaxRawRows,
			MaxScanRows:  cfg.QueryMaxScanRows,
		}),
		limiter: ratelimit.New(cfg.IngestRatePerSec, cfg.IngestBurst),
		webFS:   webFS,
		docsFS:  docsFS,
		logger:  logger,
		mux:     http.NewServeMux(),
	}
	s.routes()

	var h http.Handler = s.mux
	h = s.withCommonHeaders(h)
	h = s.withRecovery(h)
	h = s.withLogging(h)
	s.handler = h
	return s
}

// Handler returns the complete HTTP handler, including middleware.
func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) routes() {
	// Operational probes.
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /readyz", s.handleReady)

	// Master-key admin API.
	s.mux.Handle("POST /v1/admin/apps", s.masterAuth(http.HandlerFunc(s.handleCreateApp)))
	s.mux.Handle("GET /v1/admin/apps", s.masterAuth(http.HandlerFunc(s.handleListApps)))
	s.mux.Handle("GET /v1/admin/apps/{appID}", s.masterAuth(http.HandlerFunc(s.handleGetApp)))
	s.mux.Handle("PATCH /v1/admin/apps/{appID}", s.masterAuth(http.HandlerFunc(s.handlePatchApp)))
	s.mux.Handle("POST /v1/admin/apps/{appID}/public-key/rotate", s.masterAuth(http.HandlerFunc(s.handleRotatePublicKey)))
	s.mux.Handle("GET /v1/admin/apps/{appID}/schema", s.masterAuth(http.HandlerFunc(s.handleAdminGetSchema)))
	s.mux.Handle("POST /v1/admin/apps/{appID}/schema/preview", s.masterAuth(http.HandlerFunc(s.handlePreviewSchema)))
	s.mux.Handle("PUT /v1/admin/apps/{appID}/schema", s.masterAuth(http.HandlerFunc(s.handleApplySchema)))
	s.mux.Handle("PUT /v1/admin/apps/{appID}/dashboard", s.masterAuth(http.HandlerFunc(s.handlePublishDashboard)))
	s.mux.Handle("POST /v1/admin/apps/{appID}/dashboard/rotate-token", s.masterAuth(http.HandlerFunc(s.handleRotateDashboardToken)))

	// Public ingestion and schema discovery.
	s.mux.Handle("OPTIONS /v1/ingest", s.cors(http.HandlerFunc(s.handlePreflight)))
	s.mux.Handle("POST /v1/ingest", s.cors(s.publicAuth(http.HandlerFunc(s.handleIngest))))
	s.mux.Handle("OPTIONS /v1/schema", s.cors(http.HandlerFunc(s.handlePreflight)))
	s.mux.Handle("GET /v1/schema", s.cors(s.publicAuth(http.HandlerFunc(s.handlePublicSchema))))

	// Dashboard read API.
	s.mux.Handle("POST /v1/query", s.readAuth(http.HandlerFunc(s.handleQuery)))
	s.mux.Handle("GET /v1/dashboard/schema", s.readAuth(http.HandlerFunc(s.handleDashboardSchema)))
	s.mux.Handle("POST /v1/dashboard/events/delete", s.readAuth(http.HandlerFunc(s.handleDeleteDashboardEvents)))

	// Dashboard host shell (default page = uploaded dashboard, plus built-in data browsers)
	// and the uploaded dashboard document loaded inside the host frame.
	s.mux.HandleFunc("GET /d/{dashboardID}", s.handleDashboardHost)
	s.mux.HandleFunc("GET /d/{dashboardID}/frame", s.handleDashboardFrame)
	s.mux.HandleFunc("GET /d/{dashboardID}/data", s.handleDashboardHost)
	s.mux.HandleFunc("GET /d/{dashboardID}/data/{eventType}", s.handleDashboardHost)
	s.mux.Handle("GET /assets/", s.staticHandler(true))
	s.mux.Handle("GET /vendor/", s.staticHandler(false))

	// Embedded documentation and UI.
	s.mux.HandleFunc("GET /llms.txt", s.handleLLMs)
	s.mux.HandleFunc("GET /docs/{path...}", s.handleDocsFile)
	s.mux.HandleFunc("GET /", s.handleIndex)
}

func (s *Server) masterAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := auth.Bearer(r)
		if !ok || !auth.VerifyMaster(token, s.cfg.MasterKey) {
			writeError(w, http.StatusUnauthorized, "invalid_master_key", "a valid master key is required in Authorization: Bearer <master key>", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) publicAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := auth.Bearer(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_public_key", "a valid application public key is required in Authorization: Bearer <public key>", nil)
			return
		}
		app, err := s.store.GetAppByPublicKey(r.Context(), token)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "invalid_public_key", "a valid application public key is required in Authorization: Bearer <public key>", nil)
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if app.Status != store.StatusActive {
			writeError(w, http.StatusForbidden, "app_disabled", "this application is disabled", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), appContextKey, app)))
	})
}

func (s *Server) readAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := auth.Bearer(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_read_token", "a valid dashboard read token is required in Authorization: Bearer <read token>", nil)
			return
		}
		app, err := s.store.GetAppByReadTokenHash(r.Context(), auth.Hash(token))
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "invalid_read_token", "a valid dashboard read token is required in Authorization: Bearer <read token>", nil)
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if app.Status != store.StatusActive {
			writeError(w, http.StatusForbidden, "app_disabled", "this application is disabled", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), appContextKey, app)))
	})
}

func appFromContext(ctx context.Context) *store.App {
	app, _ := ctx.Value(appContextKey).(*store.App)
	return app
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		h.Set("Access-Control-Max-Age", "86400")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handlePreflight(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) withCommonHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
		r.ResponseWriter.WriteHeader(status)
	}
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		// Only the path is logged; query strings, bodies, and headers are never logged.
		s.logger.Info("http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", float64(time.Since(start).Microseconds())/1000.0,
			"bytes", rec.bytes,
		)
	})
}

func (s *Server) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("panic while handling request", "method", r.Method, "path", r.URL.Path, "panic", rec)
				writeError(w, http.StatusInternalServerError, "internal_error", "an internal error occurred", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type apiErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

type apiErrorEnvelope struct {
	Error apiErrorBody `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string, details any) {
	writeJSON(w, status, apiErrorEnvelope{Error: apiErrorBody{Code: code, Message: message, Details: details}})
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "an internal error occurred", nil)
}

// decodeBody reads a bounded body and strictly decodes it into dst. It writes an
// error response and returns false on failure.
func (s *Server) decodeBody(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds the allowed size", nil)
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "could not read request body", nil)
		return false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body is required", nil)
		return false
	}
	if err := schema.DecodeStrict(body, dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error(), nil)
		return false
	}
	return true
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		s.logger.Error("readiness check failed", "error", err)
		writeError(w, http.StatusServiceUnavailable, "not_ready", "database is unavailable", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// publicURL turns an absolute path into an absolute URL when DANA_PUBLIC_URL is set.
func (s *Server) publicURL(path string) string {
	if s.cfg.PublicURL == "" {
		return path
	}
	return strings.TrimRight(s.cfg.PublicURL, "/") + path
}
