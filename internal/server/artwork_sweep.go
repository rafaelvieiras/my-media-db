package server

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/enrich"
	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
	"github.com/rafaelvieiras/my-media-db/internal/job"
	"github.com/rafaelvieiras/my-media-db/internal/job/artworksweep"
)

// This file implements the artwork inventory sweep (ADR-0064), the dedicated
// job that replaces the step formerly embedded in saude_biblioteca. It walks
// the entities that are DUE for an artwork check, reuses the enrichment artwork
// fetch path (which records artwork_checked_at/artwork_status per entity) and
// never touches last_external_match_attempt_at, which belongs to metadata match
// attempts.

// artworkSweepTypes are the top-level entity types a sweep provider can serve.
// The due query already excludes the sub-node types (season, episode, album,
// faixa); this list is used by the pre-check and by the post-scan trigger.
var artworkSweepTypes = []string{"movie", "tv", "artista"}

// artworkSweepPause is the pause between two artwork requests in the sweep.
// It is a var (not a const) so tests can set it to zero. ADR-0057 keeps the
// 300 ms politeness pause (~3 requests per second) instead of a hard cap.
var artworkSweepPause = 300 * time.Millisecond

// RefreshArtworkInventory sweeps the due artwork entities: top-level entities
// with external identity, ownership and a due artwork check (see
// ListarElegiveisReprocessamentoArtes). For each row, it first checks whether
// an active artwork provider supports the row type; rows without one are
// skipped without marking. Rows that do receive a real attempt are counted as
// processed and as found, empty or error according to the status written by the
// shared enrichment path. err is only a real database/config error in the
// listing; per-row failures are absorbed best-effort.
func (s *Server) RefreshArtworkInventory(ctx context.Context, recorder execqueue.Registro) (artworksweep.Result, error) {
	var result artworksweep.Result
	recorder = orNullRegistry(recorder)
	if s.enrich == nil {
		return result, nil
	}
	// Precompute the active type availability ONCE per sweep run: the provider
	// availability check may be an RPC across the plugin boundary, and the
	// sweep must not pay it per row. When no sweep type has an active provider
	// (e.g. only MusicBrainz is registered, which serves albums only), skip
	// before listing or marking anything, so the retry window is not burned
	// with no key.
	activeTypes := make(map[string]bool, len(artworkSweepTypes))
	anyActive := false
	for _, entityType := range artworkSweepTypes {
		active := s.enrich.HasActiveArtworkProvider(entityType)
		activeTypes[entityType] = active
		anyActive = anyActive || active
	}
	if !anyActive {
		log.Printf("artwork_sweep: skipped (no active artwork provider for a sweep type)")
		return result, nil
	}

	cfgRetry, err := s.obterRetroactiveEnrichmentSettings(ctx)
	if err != nil {
		return result, err
	}
	langCfg, err := s.obterLanguageSettings(ctx)
	if err != nil {
		return result, err
	}
	// The limit is the count of every due row: the sweep runs to the end and
	// politeness lives in the pause between requests, not in a cap that hides
	// the backlog (ADR-0057).
	total, err := s.leitura().ContarElegiveisReprocessamentoArtes(ctx, int64(cfgRetry.RetryDays))
	if err != nil {
		return result, err
	}
	if total == 0 {
		return result, nil
	}
	rows, err := s.leitura().ListarElegiveisReprocessamentoArtes(ctx, sqlcgen.ListarElegiveisReprocessamentoArtesParams{
		DiasGlobal: int64(cfgRetry.RetryDays),
		Limite:     total,
	})
	if err != nil {
		return result, err
	}

	attempted := 0
	for i, row := range rows {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		label := row.Title
		if label == "" {
			label = row.ID
		}
		recorder.Progresso(execqueue.Progresso{Item: label, Atual: i, Total: len(rows)})
		// Per-row type gate (from the precomputed map): no active provider for
		// this type -> skip without marking (the entity stays eligible for when
		// a provider/key appears).
		if !activeTypes[row.Type] {
			continue
		}
		if attempted > 0 && artworkSweepPause > 0 {
			select {
			case <-ctx.Done():
				return result, ctx.Err()
			case <-time.After(artworkSweepPause):
			}
		}
		res := s.enrich.RefreshArtworkInventory(ctx, row.ID, row.Type, langCfg.Allowed)
		if !res.Attempted {
			continue
		}
		attempted++
		result.Processed++
		switch res.Status {
		case enrich.ArtworkStatusFound:
			result.Found++
		case enrich.ArtworkStatusEmpty:
			result.Empty++
		case enrich.ArtworkStatusError:
			result.Error++
		}
	}
	recorder.Progresso(execqueue.Progresso{Atual: len(rows), Total: len(rows)})
	return result, nil
}

// enqueueArtworkSweepAfterScan is the best-effort automatic trigger at the end
// of ProcessarPosScan: when the artwork_sweep job exists and is enabled, at
// least one entity is due, and an active provider serves a sweep type, it
// enqueues the same job for the due/new items. job.ErrJobEmExecucao (an
// execution already queued/running) is expected and ignored; other failures
// are only logged so they never fail the scan.
func (s *Server) enqueueArtworkSweepAfterScan(ctx context.Context) {
	if s.jobs == nil || s.enrich == nil {
		return
	}
	def, err := s.jobs.Obter(ctx, artworksweep.JobID)
	if err != nil {
		if !errors.Is(err, job.ErrJobNaoEncontrado) {
			log.Printf("pos-scan: artwork_sweep job lookup failed (ignored): %v", err)
		}
		return
	}
	if def.Enabled != 1 {
		return
	}
	if !s.enrich.HasActiveArtworkProviderForAnyType(artworkSweepTypes...) {
		return
	}
	cfgRetry, err := s.obterRetroactiveEnrichmentSettings(ctx)
	if err != nil {
		log.Printf("pos-scan: artwork_sweep retry settings failed (ignored): %v", err)
		return
	}
	due, err := s.leitura().ContarElegiveisReprocessamentoArtes(ctx, int64(cfgRetry.RetryDays))
	if err != nil {
		log.Printf("pos-scan: artwork_sweep due count failed (ignored): %v", err)
		return
	}
	if due == 0 {
		return
	}
	if _, err := s.jobs.Executar(ctx, artworksweep.JobID, execqueue.TriggerSchedule); err != nil && !errors.Is(err, job.ErrJobEmExecucao) {
		log.Printf("pos-scan: artwork_sweep enqueue failed (ignored): %v", err)
	}
}
