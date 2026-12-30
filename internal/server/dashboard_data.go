package server

import (
	"errors"
	"net/http"
	"regexp"
	"unicode/utf8"

	"github.com/imdonix/dana/internal/store"
)

const maxDeleteEvents = 100

var eventIDPattern = regexp.MustCompile(`^evt_[a-f0-9]{1,64}$`)

type deleteEventsRequest struct {
	Event string   `json:"event"`
	IDs   []string `json:"ids"`
}

// handleDeleteDashboardEvents permanently deletes one or more records of a
// single event type. It is authenticated with the dashboard token and is what
// powers the delete action in dana's built-in data browser.
func (s *Server) handleDeleteDashboardEvents(w http.ResponseWriter, r *http.Request) {
	app := appFromContext(r.Context())
	var req deleteEventsRequest
	if !s.decodeBody(w, r, 64*1024, &req) {
		return
	}

	if req.Event == "" || utf8.RuneCountInString(req.Event) > 64 {
		writeError(w, http.StatusUnprocessableEntity, "invalid_request", "event is required", map[string]any{"field": "event"})
		return
	}
	if len(req.IDs) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid_request", "ids must contain at least one event id", map[string]any{"field": "ids"})
		return
	}
	if len(req.IDs) > maxDeleteEvents {
		writeError(w, http.StatusUnprocessableEntity, "invalid_request", "too many event ids in one request", map[string]any{"field": "ids", "max_ids": maxDeleteEvents, "received": len(req.IDs)})
		return
	}
	seen := make(map[string]struct{}, len(req.IDs))
	for _, id := range req.IDs {
		if !eventIDPattern.MatchString(id) {
			writeError(w, http.StatusUnprocessableEntity, "invalid_request", "ids contains an invalid event id", map[string]any{"field": "ids", "value": id})
			return
		}
		if _, dup := seen[id]; dup {
			writeError(w, http.StatusUnprocessableEntity, "invalid_request", "ids must not contain duplicates", map[string]any{"field": "ids", "value": id})
			return
		}
		seen[id] = struct{}{}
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
	if _, ok := sc.Events[req.Event]; !ok {
		writeError(w, http.StatusUnprocessableEntity, "invalid_request", "event type is not defined by the current schema", map[string]any{"field": "event", "value": req.Event})
		return
	}

	deleted, err := s.store.DeleteEvents(r.Context(), app.ID, req.Event, req.IDs)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "application not found", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"event":     req.Event,
		"requested": len(req.IDs),
		"deleted":   deleted,
	})
}
