package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
	"github.com/rafaelvieiras/my-media-db/internal/scanner"
)

// Limits of the problems report of a scan (issue #139). The persisted trail of an
// item is already capped at write time (execqueue.maxEventosPorItem), so the
// ceiling here only bounds what one HTTP call brings back.
const (
	scanProblemsDefaultLimit = 200
	scanProblemsMaxLimit     = 500
)

// startScanResponse is the body of the 202 of POST /api/v1/library/{id}/scan.
type startScanResponse struct {
	JobID  string `json:"job_id"`
	Status string `json:"status"`
}

// scanStatusResponse is the body of GET /api/v1/library/{id}/scan. StartedAt and
// LastError are pointers so they come out as null/omitted when absent.
type scanStatusResponse struct {
	Running    bool    `json:"running"`
	FilesSeen  int     `json:"files_seen"`
	FilesTotal int     `json:"files_total"`
	StartedAt  *string `json:"started_at"`
	// Failed counts the files that did NOT enter the catalog in the last run
	// (issue #139). A scan with failures finishes as success and stamps
	// last_scan; this number and the problems report are the trace of it.
	Failed    int     `json:"failed"`
	LastError *string `json:"last_error,omitempty"`
	// Observability of the run (ADR-0040): the file being processed right now,
	// the post-scan stage, how long it waited in the queue and how long it has
	// been running. Same numbers the queue screen shows.
	CurrentItem *string `json:"current_item"`
	StepLabel   *string `json:"step_label"`
	WaitMS      *int64  `json:"wait_ms"`
	ElapsedMS   *int64  `json:"elapsed_ms"`
}

// startScan handles POST /api/v1/library/{id}/scan: it triggers the scan in the
// background. 202 with the job id; 404 if the datasource does not exist; 409 if there is
// already a scan running or if the datasource is offline.
func (s *Server) startScan(w http.ResponseWriter, r *http.Request) {
	if s.libraryUnavailable(w) {
		return
	}
	id := chi.URLParam(r, "id")
	src, err := s.library.Obter(r.Context(), id)
	if err != nil {
		respondLibraryError(w, err) // 404 not_found when the id does not exist
		return
	}

	jobID, err := s.scanner.Start(src, scanner.TriggerManual)
	if err != nil {
		respondScanError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, startScanResponse{JobID: jobID, Status: "accepted"})
}

// getScanStatus handles GET /api/v1/library/{id}/scan: it returns the job
// progress. 404 if the datasource does not exist.
func (s *Server) getScanStatus(w http.ResponseWriter, r *http.Request) {
	if s.libraryUnavailable(w) {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := s.library.Obter(r.Context(), id); err != nil {
		respondLibraryError(w, err)
		return
	}

	st := s.scanner.Status(id)
	resp := scanStatusResponse{
		Running:    st.Running,
		FilesSeen:  st.FilesSeen,
		FilesTotal: st.FilesTotal,
		Failed:     st.Failed,
	}
	if st.Existe {
		iso := st.StartedAt.UTC().Format(time.RFC3339)
		resp.StartedAt = &iso
	}
	if st.LastError != "" {
		resp.LastError = &st.LastError
	}
	if st.CurrentItem != "" {
		resp.CurrentItem = &st.CurrentItem
	}
	if st.StepLabel != "" {
		resp.StepLabel = &st.StepLabel
	}
	if st.Wait > 0 {
		ms := st.Wait.Milliseconds()
		resp.WaitMS = &ms
	}
	if st.Elapsed > 0 {
		ms := st.Elapsed.Milliseconds()
		resp.ElapsedMS = &ms
	}
	writeJSON(w, http.StatusOK, resp)
}

// scanProblemDTO is one file that did NOT enter the catalog, with the reason the
// scan gave. Path is relative to the source root, the same label the queue trail
// and the scan progress use.
type scanProblemDTO struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// scanProblemsResponse is the body of GET /api/v1/library/{id}/scan/problems.
type scanProblemsResponse struct {
	Items []scanProblemDTO `json:"items"`
}

// getScanProblems handles GET /api/v1/library/{id}/scan/problems: the files the
// LAST scan of this library could not index, and why (issue #139). It reads the
// persisted trail of the queue item, so the report is still there after a
// restart -- the previous design kept the only evidence in memory and a container
// restart erased it.
func (s *Server) getScanProblems(w http.ResponseWriter, r *http.Request) {
	if s.libraryUnavailable(w) {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := s.library.Obter(r.Context(), id); err != nil {
		respondLibraryError(w, err)
		return
	}

	limite := int64(scanProblemsDefaultLimit)
	if bruto := r.URL.Query().Get("limit"); bruto != "" {
		if n, err := strconv.Atoi(bruto); err == nil && n > 0 && n <= scanProblemsMaxLimit {
			limite = int64(n)
		}
	}

	linhas, err := s.leitura().ListarEventosErroDoUltimoScan(r.Context(), sqlcgen.ListarEventosErroDoUltimoScanParams{
		Kind:  execqueue.KindScan,
		RefID: id,
		Limit: limite,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error",
			"erro ao ler os problemas do scan")
		return
	}
	itens := make([]scanProblemDTO, 0, len(linhas))
	for _, l := range linhas {
		itens = append(itens, scanProblemDTO{Path: l.Label, Reason: l.Detail.String})
	}
	writeJSON(w, http.StatusOK, scanProblemsResponse{Items: itens})
}

// forgetFileRequest is the body of POST /api/v1/library/{id}/scan/forget.
type forgetFileRequest struct {
	Path string `json:"path"`
}

// forgetFileResponse is the answer: how many rows were dropped. 0 means the path
// had no row to begin with, which is not an error -- the owner asked for the path
// to be free, and it is.
type forgetFileResponse struct {
	Deleted int64 `json:"deleted"`
}

// forgetFile handles POST /api/v1/library/{id}/scan/forget: it drops the
// media_file row that occupies a path, so the next scan inserts a clean row for
// whatever is on disk now (issue #139).
//
// This is the owner's way out of a conflict without opening SQLite. A row
// pointing at a path is a CACHE of the disk state, not owner data -- deleting it
// does not lose the catalog entity, nor an override, nor an artwork: the
// media_file_entity links cascade away and the next scan recreates them. The path
// must live inside the source; anything else is refused.
func (s *Server) forgetFile(w http.ResponseWriter, r *http.Request) {
	if s.libraryUnavailable(w) {
		return
	}
	id := chi.URLParam(r, "id")
	src, err := s.library.Obter(r.Context(), id)
	if err != nil {
		respondLibraryError(w, err)
		return
	}

	var req forgetFileRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body",
			"corpo da requisição inválido: "+err.Error())
		return
	}
	alvo := strings.TrimSpace(req.Path)
	if alvo == "" {
		writeError(w, http.StatusUnprocessableEntity, "invalid_path", "path é obrigatório")
		return
	}
	// The report lists paths RELATIVE to the source (that is what the trail and
	// the progress show); the database stores the absolute path the walk found.
	if !filepath.IsAbs(alvo) {
		alvo = filepath.Join(src.Path, alvo)
	}
	if rel, rerr := filepath.Rel(src.Path, alvo); rerr != nil || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_path",
			"o path não pertence a esta biblioteca")
		return
	}

	linhas, err := sqlcgen.New(s.db.Write).ApagarMediaFilePorPathDaFonte(r.Context(), sqlcgen.ApagarMediaFilePorPathDaFonteParams{
		LibrarySourceID: sql.NullString{String: src.ID, Valid: true},
		Path:            alvo,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error",
			"erro ao esquecer o arquivo: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, forgetFileResponse{Deleted: linhas})
}

// respondScanError maps the scanner errors to the standard envelope.
func respondScanError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, scanner.ErrScanEmAndamento):
		writeError(w, http.StatusConflict, "scan_in_progress", err.Error())
	case errors.Is(err, scanner.ErrSourceOffline):
		writeError(w, http.StatusConflict, "source_offline", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal_error",
			"erro interno ao iniciar o scan")
	}
}
