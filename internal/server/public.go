package server

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/imdonix/dana/internal/store"
)

func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	app := appFromContext(r.Context())
	if allowed, retryAfter := s.limiter.Allow(app.ID); !allowed {
		seconds := int(math.Ceil(retryAfter.Seconds()))
		if seconds < 1 {
			seconds = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "ingestion rate limit exceeded for this application", map[string]any{"retry_after_seconds": seconds})
		return
	}

	var req store.IngestRequest
	if !s.decodeBody(w, r, s.cfg.MaxIngestBytes, &req) {
		return
	}
	if len(req.Events) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid_request", "events must contain at least one event", nil)
		return
	}
	if len(req.Events) > s.cfg.MaxIngestBatch {
		writeError(w, http.StatusUnprocessableEntity, "batch_too_large", "too many events in one batch", map[string]any{"max_batch": s.cfg.MaxIngestBatch, "received": len(req.Events)})
		return
	}

	resp, err := s.store.Ingest(r.Context(), app.ID, req.Events, time.Now(), store.IngestOptions{
		MaxFutureSkew: s.cfg.MaxFutureSkew,
		MaxEventAge:   s.cfg.MaxEventAge,
	})
	if errors.Is(err, store.ErrSchemaNotPublished) {
		writeError(w, http.StatusConflict, "schema_not_published", "this application has no published schema yet", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}

	w.Header().Set("X-Dana-Schema-Revision", strconv.Itoa(resp.SchemaRevision))
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePublicSchema(w http.ResponseWriter, r *http.Request) {
	app := appFromContext(r.Context())
	sc, rev, err := s.store.GetCurrentSchema(r.Context(), app.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	etag := `"schema-` + strconv.Itoa(rev) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Dana-Schema-Revision", strconv.Itoa(rev))
	w.Header().Set("Cache-Control", "no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revision": rev, "schema": sc})
}

func etagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == etag || part == "*" || strings.TrimPrefix(part, "W/") == etag {
			return true
		}
	}
	return false
}
