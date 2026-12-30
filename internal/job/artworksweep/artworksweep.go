// Package artworksweep implements the Handler of the `artwork_sweep` job
// (ADR-0064): it is the dedicated periodic sweep that fetches the artwork
// inventory of identified entities that are due for a check. The Handler owns
// no artwork logic: it delegates the whole sweep to the server's existing
// artwork refresh path (the same path used on import/enrich), narrates the
// single step and formats the result counts.
package artworksweep

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
	"github.com/rafaelvieiras/my-media-db/internal/job"
)

// JobID is the stable slug seeded in job_definition by migration 0035.
const JobID = "artwork_sweep"

// Result holds the counts of one sweep. Processed is the number of entities
// that received a real artwork attempt (Found + Empty + Error); entities
// skipped because no active provider supports their type are not counted.
type Result struct {
	Processed int
	Found     int
	Empty     int
	Error     int
}

// Refresher is the subset of *server.Server that the Handler consumes: run the
// artwork sweep and return its counts. A small interface so a fake can be
// injected in tests without a database.
type Refresher interface {
	RefreshArtworkInventory(ctx context.Context, recorder execqueue.Registro) (Result, error)
}

// Handler is the Handler of the artwork_sweep job.
type Handler struct {
	refresher Refresher
}

// New creates the Handler from the artwork refresher.
func New(refresher Refresher) *Handler {
	return &Handler{refresher: refresher}
}

// Nome returns the stable slug of the job.
func (h *Handler) Nome() string { return JobID }

// Compile-time proof that the optional narration capability is implemented.
var _ job.HandlerComProgresso = (*Handler)(nil)

// Executar is the plain entry point: without a queue behind it the narration
// is discarded and the pipeline is the same method.
func (h *Handler) Executar(ctx context.Context, cfg json.RawMessage) (string, error) {
	return h.run(ctx, cfg, job.NovoProgresso(nil))
}

// ExecutarComProgresso implements job.HandlerComProgresso.
func (h *Handler) ExecutarComProgresso(ctx context.Context, cfg json.RawMessage, p *job.Progresso) (string, error) {
	return h.run(ctx, cfg, p)
}

func (h *Handler) run(ctx context.Context, _ json.RawMessage, p *job.Progresso) (string, error) {
	p.Etapa(1, 1, "refresh artwork inventory")
	res, err := h.refresher.RefreshArtworkInventory(ctx, p.Registro())
	if err != nil {
		return "", fmt.Errorf("artwork sweep: %w", err)
	}
	return formatSummary(res), nil
}

// formatSummary composes the final summary of the sweep.
func formatSummary(res Result) string {
	return fmt.Sprintf("%s checked: %d found, %d empty, %d error",
		job.Plural(res.Processed, "entity", "entities"),
		res.Found, res.Empty, res.Error)
}
