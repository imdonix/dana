package server

import (
	"errors"
	"io/fs"
	"net/http"

	"github.com/imdonix/dana/internal/store"
)

// dashboardFrameCSP applies to the uploaded dashboard document loaded in the host shell's iframe.
const dashboardFrameCSP = "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"

// hostCSP applies to dana's built-in dashboard host shell and data browser UI.
const hostCSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; frame-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// handleDashboardHost serves dana's host shell for the default dashboard page
// (/d/{id}) and the built-in per-data-type browser (/d/{id}/data[/{eventType}]).
func (s *Server) handleDashboardHost(w http.ResponseWriter, r *http.Request) {
	dashboardID := r.PathValue("dashboardID")
	if err := s.store.DashboardExists(r.Context(), dashboardID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			w.Header().Set("Content-Security-Policy", hostCSP)
			w.Header().Set("Cache-Control", "no-store")
			writeText(w, http.StatusNotFound, "Dashboard not found")
			return
		}
		s.logger.Error("check dashboard failed", "error", err)
		writeText(w, http.StatusInternalServerError, "Dashboard could not be loaded")
		return
	}
	hostHTML, err := fs.ReadFile(s.webFS, "host.html")
	if err != nil {
		s.logger.Error("embedded host shell missing", "error", err)
		writeText(w, http.StatusServiceUnavailable, "dana host UI is not built; run npm run build in web/ and rebuild the Go binary")
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", hostCSP)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(hostHTML)
}

// handleDashboardFrame serves the uploaded dashboard HTML document that the
// host shell embeds in an iframe. The dashboard reads its read-only token from
// the iframe URL fragment (#k=...), which never reaches the server.
func (s *Server) handleDashboardFrame(w http.ResponseWriter, r *http.Request) {
	html, err := s.store.GetDashboardHTML(r.Context(), r.PathValue("dashboardID"))
	if errors.Is(err, store.ErrNotFound) {
		w.Header().Set("Content-Security-Policy", dashboardFrameCSP)
		w.Header().Set("Cache-Control", "no-store")
		writeText(w, http.StatusNotFound, "Dashboard not found")
		return
	}
	if err != nil {
		s.logger.Error("load dashboard failed", "error", err)
		writeText(w, http.StatusInternalServerError, "Dashboard could not be loaded")
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", dashboardFrameCSP)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(html))
}
