package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/rafaelvieiras/my-media-db/internal/pluginapi"
)

// This file implements the server-side plugin management HTTP API (ADR-0062):
//
//	GET    /api/v1/plugins                  -> plugin inventory (ListResult)
//	GET    /api/v1/plugins/{id}             -> plugin detail (Detail)
//	POST   /api/v1/plugins/{id}/install     -> install/re-pin (Detail)
//	DELETE /api/v1/plugins/{id}             -> uninstall (204)
//	PUT    /api/v1/plugins/{id}/enabled     -> set enabled flag (Detail)
//	PUT    /api/v1/plugins/{id}/config      -> partial config write (Detail)
//	POST   /api/v1/system/restart           -> ask the main loop to restart (202)
//
// All plugin routes depend on pluginapi.Manager injected via WithPluginManager.
// Without it they degrade with 503 unavailable. Manager sentinel errors map to
// HTTP via errors.Is: ErrNotFound -> 404, ErrInvalid -> 422, ErrConflict -> 409.
// Every other error is logged and answered as 500 internal.

// pluginsUnavailable writes the 503 envelope when no plugin manager was
// injected, reporting whether the handler must stop.
func (s *Server) pluginsUnavailable(w http.ResponseWriter) bool {
	if s.plugins == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "plugin manager unavailable")
		return true
	}
	return false
}

// writePluginError translates a pluginapi.Manager error into the standard
// error envelope. Unknown errors are logged with log.Printf and answered as
// 500 internal so internal details are not leaked to the client.
func writePluginError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, pluginapi.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, pluginapi.ErrInvalid):
		writeError(w, http.StatusUnprocessableEntity, "invalid_request", err.Error())
	case errors.Is(err, pluginapi.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	default:
		log.Printf("plugins: manager error: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "plugin manager internal error")
	}
}

// listPlugins handles GET /api/v1/plugins.
func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) {
	if s.pluginsUnavailable(w) {
		return
	}
	result, err := s.plugins.List(r.Context())
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// getPlugin handles GET /api/v1/plugins/{id}.
func (s *Server) getPlugin(w http.ResponseWriter, r *http.Request) {
	if s.pluginsUnavailable(w) {
		return
	}
	detail, err := s.plugins.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// installPlugin handles POST /api/v1/plugins/{id}/install.
func (s *Server) installPlugin(w http.ResponseWriter, r *http.Request) {
	if s.pluginsUnavailable(w) {
		return
	}
	detail, err := s.plugins.Install(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// uninstallPlugin handles DELETE /api/v1/plugins/{id}. On success it answers
// 204 No Content, with no response body.
func (s *Server) uninstallPlugin(w http.ResponseWriter, r *http.Request) {
	if s.pluginsUnavailable(w) {
		return
	}
	if err := s.plugins.Uninstall(r.Context(), chi.URLParam(r, "id")); err != nil {
		writePluginError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setPluginEnabledRequest is the body of PUT /api/v1/plugins/{id}/enabled. A
// pointer distinguishes a missing field from false.
type setPluginEnabledRequest struct {
	Enabled *bool `json:"enabled"`
}

// setPluginEnabled handles PUT /api/v1/plugins/{id}/enabled.
func (s *Server) setPluginEnabled(w http.ResponseWriter, r *http.Request) {
	if s.pluginsUnavailable(w) {
		return
	}
	var body setPluginEnabledRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid JSON body")
		return
	}
	if body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "invalid_body", `field "enabled" is required`)
		return
	}
	detail, err := s.plugins.SetEnabled(r.Context(), chi.URLParam(r, "id"), *body.Enabled)
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// putPluginConfigRequest is the body of PUT /api/v1/plugins/{id}/config. A
// null value in the JSON becomes a nil pointer and removes the key; absent
// keys are untouched.
type putPluginConfigRequest struct {
	Values map[string]*string `json:"values"`
}

// putPluginConfig handles PUT /api/v1/plugins/{id}/config.
func (s *Server) putPluginConfig(w http.ResponseWriter, r *http.Request) {
	if s.pluginsUnavailable(w) {
		return
	}
	var body putPluginConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid JSON body")
		return
	}
	if len(body.Values) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "invalid_body",
			"values must contain at least one key")
		return
	}
	detail, err := s.plugins.PutConfig(r.Context(), chi.URLParam(r, "id"), body.Values)
	if err != nil {
		writePluginError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// postSystemRestart handles POST /api/v1/system/restart. It writes the 202
// response first and only then asks the main loop to restart, so the client
// sees the acknowledgement even if the restart drains connections immediately.
func (s *Server) postSystemRestart(w http.ResponseWriter, r *http.Request) {
	trigger := s.restartRequest
	if trigger == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "restart unavailable")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "restarting"})
	trigger()
}
