package server

import (
	"context"
	"log"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
)

// This file implements the REPROCESSING OF MISSING ARTWORK, a complement to the
// retroactive enrichment: an entity that ALREADY has external_ids (resolved identity,
// straight at import or via retroactive) may still never have gained the artwork
// inventory of any ArteProvider (fanart.tv etc.) -- the real case that motivated this:
// the provider was configured (API key registered) AFTER most artists/movies/series had
// already been imported, and there was no automatic mechanism to go back and try again
// (only the manual "Download Missing Artwork" button per item). This step closes that
// gap in batch, with the SAME throttle/days of the retroactive enrichment.

// pausaEntreArtesPorExecucao is the pause between two items of the artwork sweep.
//
// ADR-0057 removed the old ceiling of 15 items per run (it turned a 1 663-item backlog
// into a 3-month wait) and replaced the throttle with POLITENESS: fanart.tv publishes no
// hard limit and answers 429 with Retry-After when pushed, so the sweep walks the whole
// eligible set, one item at a time, at 300 ms — about three requests per second, the pace
// the community clients use. A var (not a const) so the tests can set it to zero.
var pausaEntreArtesPorExecucao = 300 * time.Millisecond

// ReprocessarArtesFaltantes sweeps the batch of ALREADY IDENTIFIED entities (top
// types, with ownership, respecting the per-item throttle) whose artwork inventory
// has never been checked and tries to fetch it again across every registered ArteProvider
// (AtualizarInventarioArtes -- best-effort, it never fails by itself: without an
// ArteProvider, without a usable id or without a match, it degrades silently). It satisfies
// libraryhealth.Matcher (called by the saude_biblioteca job, AFTER the
// retroactive enrichment). err is ONLY a real database error in the LISTING; a failure
// in an individual item is absorbed (best-effort, it logs and moves on).
func (s *Server) ReprocessarArtesFaltantes(ctx context.Context, registro execqueue.Registro) (processados int, err error) {
	registro = orNullRegistry(registro)
	// Without enrich configured, AtualizarInventarioArtes would not even exist to
	// call -- same guard as EnriquecerRetroativo, it avoids stamping
	// last_external_match_attempt_at on items never actually checked.
	if s.enrich == nil {
		return 0, nil
	}
	// The provider EXISTS in the registry but has no credential right now (the key is
	// resolved per call, ADR-0056): asking 1 663 items would answer nothing and still STAMP
	// every one of them as "verified", burning the retry window for the whole library — so
	// when the key finally arrives, nothing is eligible until the window passes again.
	// Skipping is the honest answer: no key, nothing verified.
	if !s.enrich.TemArteProviderAtivo() {
		log.Printf("saude_biblioteca: reprocessamento de artes pulado (nenhum provedor de arte com credencial configurada)")
		return 0, nil
	}

	cfgRetry, err := s.obterRetroactiveEnrichmentSettings(ctx)
	if err != nil {
		return 0, err
	}
	langCfg, err := s.obterLanguageSettings(ctx)
	if err != nil {
		return 0, err
	}
	// The LIMIT is the count of every eligible row: the sweep runs to the end and the
	// politeness lives in the pause between items, not in a cap that hides the backlog.
	total, err := s.leitura().ContarElegiveisReprocessamentoArtes(ctx, int64(cfgRetry.RetryDays))
	if err != nil {
		return 0, err
	}
	rows, err := s.leitura().ListarElegiveisReprocessamentoArtes(ctx, sqlcgen.ListarElegiveisReprocessamentoArtesParams{
		DiasGlobal: int64(cfgRetry.RetryDays),
		Limite:     total,
	})
	if err != nil {
		return 0, err
	}

	for i, row := range rows {
		if i > 0 && pausaEntreArtesPorExecucao > 0 {
			select {
			case <-ctx.Done():
				return processados, ctx.Err()
			case <-time.After(pausaEntreArtesPorExecucao):
			}
		}
		// The owner watches ONE bar: "which item of this step" (ADR-0040). Without these
		// two lines the step had no counters at all, so the queue screen showed no bar and
		// kept the item of the previous step.
		registro.Progresso(execqueue.Progresso{Item: row.ID, Atual: i, Total: len(rows)})
		if err := s.enrich.AtualizarInventarioArtes(ctx, row.ID, row.Type, langCfg.Allowed); err != nil {
			log.Printf("saude_biblioteca: reprocessamento de artes falhou para %s (best-effort, ignorado): %v", row.ID, err)
		}
		// Always STAMPED (same pattern as EnriquecerRetroativo/
		// carimbarTentativaExterna): the item was actually checked in this
		// run, even if no ArteProvider found anything -- otherwise the
		// next batch would try again the next day, without respecting the
		// throttle.
		if werr := s.carimbarTentativaExterna(ctx, row.ID); werr != nil {
			log.Printf("saude_biblioteca: gravar tentativa de reprocessamento de artes falhou para %s: %v", row.ID, werr)
		}
		processados++
	}
	registro.Progresso(execqueue.Progresso{Atual: len(rows), Total: len(rows)})
	return processados, nil
}
