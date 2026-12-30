package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/imdonix/dana/internal/schema"
	"github.com/imdonix/dana/internal/store"
)

const maxAppNameRunes = 100

type createAppRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleCreateApp(w http.ResponseWriter, r *http.Request) {
	var req createAppRequest
	if !s.decodeBody(w, r, 16*1024, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > maxAppNameRunes {
		writeError(w, http.StatusUnprocessableEntity, "invalid_request", "name is required and must be at most 100 characters", nil)
		return
	}
	app, err := s.store.CreateApp(r.Context(), name)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"app": app})
}

func (s *Server) handleListApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.store.ListApps(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

func (s *Server) handleGetApp(w http.ResponseWriter, r *http.Request) {
	app, err := s.store.GetApp(r.Context(), r.PathValue("appID"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "app_not_found", "application not found", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": app})
}

type patchAppRequest struct {
	Name   *string `json:"name"`
	Status *string `json:"status"`
}

func (s *Server) handlePatchApp(w http.ResponseWriter, r *http.Request) {
	var req patchAppRequest
	if !s.decodeBody(w, r, 16*1024, &req) {
		return
	}
	if req.Name == nil && req.Status == nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_request", "provide at least one of name or status", nil)
		return
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || utf8.RuneCountInString(name) > maxAppNameRunes {
			writeError(w, http.StatusUnprocessableEntity, "invalid_request", "name must be between 1 and 100 characters", nil)
			return
		}
		req.Name = &name
	}
	if req.Status != nil {
		switch *req.Status {
		case store.StatusActive, store.StatusDisabled:
		default:
			writeError(w, http.StatusUnprocessableEntity, "invalid_request", "status must be active or disabled", nil)
			return
		}
	}
	app, err := s.store.UpdateApp(r.Context(), r.PathValue("appID"), req.Name, req.Status)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "app_not_found", "application not found", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": app})
}

func (s *Server) handleRotatePublicKey(w http.ResponseWriter, r *http.Request) {
	app, err := s.store.RotatePublicKey(r.Context(), r.PathValue("appID"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "app_not_found", "application not found", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": app})
}

func (s *Server) handleAdminGetSchema(w http.ResponseWriter, r *http.Request) {
	appID := r.PathValue("appID")
	sc, rev, err := s.store.GetCurrentSchema(r.Context(), appID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "app_not_found", "application not found", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revision": rev, "schema": sc})
}

type schemaPreviewRequest struct {
	BaseRevision int             `json:"base_revision"`
	Schema       json.RawMessage `json:"schema"`
}

type schemaApplyRequest struct {
	BaseRevision  int             `json:"base_revision"`
	Schema        json.RawMessage `json:"schema"`
	AllowBreaking bool            `json:"allow_breaking,omitempty"`
}

func (s *Server) handlePreviewSchema(w http.ResponseWriter, r *http.Request) {
	var req schemaPreviewRequest
	limit := int64(s.cfg.MaxSchemaBytes)*6 + 64*1024
	if !s.decodeBody(w, r, limit, &req) {
		return
	}
	proposed, ok := s.parseSchemaRequest(w, req.BaseRevision, req.Schema)
	if !ok {
		return
	}
	preview, err := s.store.PreviewSchema(r.Context(), r.PathValue("appID"), req.BaseRevision, proposed)
	s.writeSchemaError(w, r, err)
	if err != nil {
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleApplySchema(w http.ResponseWriter, r *http.Request) {
	var req schemaApplyRequest
	limit := int64(s.cfg.MaxSchemaBytes)*6 + 64*1024
	if !s.decodeBody(w, r, limit, &req) {
		return
	}
	proposed, ok := s.parseSchemaRequest(w, req.BaseRevision, req.Schema)
	if !ok {
		return
	}
	result, err := s.store.ApplySchema(r.Context(), r.PathValue("appID"), req.BaseRevision, proposed, req.AllowBreaking)
	s.writeSchemaError(w, r, err)
	if err != nil {
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) parseSchemaRequest(w http.ResponseWriter, baseRevision int, raw json.RawMessage) (*schema.Schema, bool) {
	if baseRevision < 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid_request", "base_revision must be zero or a positive revision number", nil)
		return nil, false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_schema", "schema is required", map[string]any{
			"issues": []schema.Issue{{Path: "$.schema", Message: "schema is required"}},
		})
		return nil, false
	}
	if len(trimmed) > s.cfg.MaxSchemaBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "schema exceeds the allowed size", nil)
		return nil, false
	}
	proposed, err := schema.Parse(trimmed)
	if err != nil {
		var verr *schema.ValidationError
		if errors.As(err, &verr) {
			writeError(w, http.StatusUnprocessableEntity, "invalid_schema", verr.Error(), map[string]any{"issues": verr.Issues})
			return nil, false
		}
		writeError(w, http.StatusUnprocessableEntity, "invalid_schema", err.Error(), nil)
		return nil, false
	}
	return proposed, true
}

func (s *Server) writeSchemaError(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		return
	}
	var conflict *store.RevisionConflictError
	if errors.As(err, &conflict) {
		writeError(w, http.StatusConflict, "revision_conflict", conflict.Error(), map[string]any{"current_revision": conflict.CurrentRevision})
		return
	}
	var breaking *store.BreakingChangeError
	if errors.As(err, &breaking) {
		writeError(w, http.StatusConflict, "breaking_change_requires_confirmation",
			"schema contains breaking changes; resubmit with allow_breaking=true to apply and purge nonconforming events",
			breaking.Preview)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "app_not_found", "application not found", nil)
		return
	}
	s.internalError(w, r, err)
}

type publishDashboardRequest struct {
	HTML        string `json:"html"`
	RotateToken bool   `json:"rotate_token,omitempty"`
}

type dashboardAPI struct {
	ID        string `json:"id"`
	Version   int    `json:"version"`
	Path      string `json:"path"`
	UpdatedAt string `json:"updated_at"`
	Token     string `json:"token,omitempty"`
	URL       string `json:"url,omitempty"`
}

func (s *Server) dashboardView(d store.Dashboard, token string) dashboardAPI {
	view := dashboardAPI{ID: d.ID, Version: d.Version, Path: d.Path, UpdatedAt: d.UpdatedAt}
	if token != "" {
		view.Token = token
		view.URL = s.publicURL(d.Path + "#k=" + token)
	}
	return view
}

func (s *Server) handlePublishDashboard(w http.ResponseWriter, r *http.Request) {
	var req publishDashboardRequest
	limit := int64(s.cfg.MaxDashboardBytes)*6 + 64*1024
	if !s.decodeBody(w, r, limit, &req) {
		return
	}
	if strings.TrimSpace(req.HTML) == "" {
		writeError(w, http.StatusUnprocessableEntity, "invalid_dashboard", "html is required", nil)
		return
	}
	if len(req.HTML) > s.cfg.MaxDashboardBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "dashboard HTML exceeds the allowed size", nil)
		return
	}
	result, err := s.store.PublishDashboard(r.Context(), r.PathValue("appID"), req.HTML, req.RotateToken)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "app_not_found", "application not found", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"dashboard": s.dashboardView(result.Dashboard, result.Token)})
}

func (s *Server) handleRotateDashboardToken(w http.ResponseWriter, r *http.Request) {
	result, err := s.store.RotateDashboardToken(r.Context(), r.PathValue("appID"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "dashboard_not_found", "application or dashboard not found", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dashboard": s.dashboardView(result.Dashboard, result.Token)})
}
