package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/imdonix/dana/internal/query"
)

func (s *Server) handleQuery(w http.ResponseWriter, r *http.Request) {
	app := appFromContext(r.Context())
	var req query.Request
	if !s.decodeBody(w, r, 64*1024, &req) {
		return
	}

	sc, rev, err := s.store.GetCurrentSchema(r.Context(), app.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if rev == 0 || sc == nil {
		writeError(w, http.StatusConflict, "schema_not_published", "this application has no published schema yet", nil)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.QueryTimeout)
	defer cancel()
	resp, err := s.engine.Query(ctx, app.ID, rev, sc, req)
	if err != nil {
		var verr *query.ValidationError
		if errors.As(err, &verr) {
			writeError(w, http.StatusUnprocessableEntity, "invalid_query", verr.Error(), map[string]any{"issues": verr.Issues})
			return
		}
		var limitErr *query.ScanLimitError
		if errors.As(err, &limitErr) {
			writeError(w, http.StatusUnprocessableEntity, "query_scan_limit_exceeded", limitErr.Error(),
				map[string]any{"scanned": limitErr.Scanned, "limit": limitErr.Limit})
			return
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "query_timeout", "query exceeded the server time limit; narrow the range or add filters", nil)
			return
		}
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDashboardSchema(w http.ResponseWriter, r *http.Request) {
	app := appFromContext(r.Context())
	sc, rev, err := s.store.GetCurrentSchema(r.Context(), app.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"revision": rev,
		"schema":   sc,
		"app":      map[string]any{"id": app.ID, "name": app.Name},
	})
}
