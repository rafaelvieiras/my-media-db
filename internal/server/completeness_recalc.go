package server

import (
	"context"
	"encoding/json"
	"log"
	"sort"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
	"github.com/rafaelvieiras/my-media-db/internal/resolver"
)

// This file implements the BATCH PATH of catalog completeness:
// RecalcularCompletudeCatalogacao is called by the `saude_biblioteca` job
// (internal/job/libraryhealth) at the end of each run, and recalculates the persisted
// CACHE (entity_catalog_completeness) that the listing/`/members` read -- see the long
// note in completeness.go on why the listing does NOT compute live per item (the
// detail page computes, this file does not).

// completenessSweepPageSize is the page size used when sweeping the entities of each
// configured type (ListNonDraftEntitiesByType, LIMIT/OFFSET): large enough for few
// round trips to the database, small enough not to hold a giant page in memory at
// once. It is an INTERNAL pagination step of the job, which is why it does not reuse
// limitMaximo (entities.go) -- that one is an HTTP response ceiling, this one is just
// the sweeper step.
const completenessSweepPageSize = 200

// RecalcularCompletudeCatalogacao sweeps only the NON-DRAFT entities whose type is
// present in the configured catalog completeness ruler, evaluates each one against
// that ruler, and persists the outcome in entity_catalog_completeness. It satisfies
// libraryhealth.CompletenessRecalculator (injected in server.WithLibraryHealthJob)
// so the `saude_biblioteca` job can call this step at the end of each run.
//
// Only configured types are evaluated and persisted: an unconfigured type (episode,
// faixa, season under the default movie/tv ruler) has "nothing required", so it needs
// neither a resolver pass nor a cache row. Cache rows that no longer match an active
// configured entity (a type that left the ruler, an entity that became a draft, or an
// orphan row) are removed before the sweep so a stale incomplete result can never keep
// showing in the listing (the card queries read the cache through a LEFT JOIN; a
// missing row serializes as null and the UI treats null as no alert, exactly like
// complete).
//
// An error on ONE item (e.g. sql.ErrNoRows on an entity purged between the listing and
// the processing, or a draft transitioned after the page query) does NOT abort the
// others -- best-effort, the same spirit as escanearTodas/autoMatchLote: it only logs
// and moves on to the next one. Writes are batched in one transaction per page to avoid
// one commit per row; if that page transaction fails, it is rolled back and each item is
// retried in its own transaction, so only the bad row is skipped. Only a listing/cleanup
// or transaction-level write failure interrupts the sweep.
func (s *Server) RecalcularCompletudeCatalogacao(ctx context.Context, registro execqueue.Registro) (evaluated, incomplete int, err error) {
	registro = orNullRegistry(registro)
	cfg, err := s.obterCatalogCompletenessSettings(ctx)
	if err != nil {
		return 0, 0, err
	}

	configuredTypes := sortedCompletenessTypes(cfg)
	if err := s.deleteStaleCompletenessRows(ctx, configuredTypes); err != nil {
		return 0, 0, err
	}

	read := s.leitura()
	// The denominator of the progress bar: the non-draft entities of the configured
	// types. Measured once, before the first page, so the bar has a fixed total.
	typeCounts := make(map[string]int64, len(configuredTypes))
	var total int64
	for _, entityType := range configuredTypes {
		n, err := read.CountNonDraftEntitiesByType(ctx, entityType)
		if err != nil {
			return 0, 0, err
		}
		typeCounts[entityType] = n
		total += n
	}

	var langCfg languageSettings
	if total > 0 {
		langCfg, err = s.obterLanguageSettings(ctx)
		if err != nil {
			return 0, 0, err
		}
	}

	var position int64
	for _, entityType := range configuredTypes {
		if typeCounts[entityType] == 0 {
			continue
		}
		var offset int64
		for {
			rows, err := read.ListNonDraftEntitiesByType(ctx, sqlcgen.ListNonDraftEntitiesByTypeParams{
				Type:   entityType,
				Limit:  completenessSweepPageSize,
				Offset: offset,
			})
			if err != nil {
				return evaluated, incomplete, err
			}
			if len(rows) == 0 {
				break
			}

			batch := make([]completenessUpsert, 0, len(rows))
			for _, row := range rows {
				position++
				registro.Progresso(execqueue.Progresso{Item: row.Title, Atual: int(position), Total: int(total)})

				result, ok, itemErr := s.evaluateCatalogCompleteness(ctx, cfg, langCfg, row.ID)
				if itemErr != nil {
					log.Printf("saude_biblioteca: catalog completeness recalculation failed for %s (best-effort, ignored): %v", row.ID, itemErr)
					continue
				}
				if !ok {
					// Entity became a draft between the page query and the reload: do
					// not write a cache row for it.
					continue
				}
				missingJSON, marshalErr := json.Marshal(result.Missing)
				if marshalErr != nil {
					log.Printf("saude_biblioteca: catalog completeness serialization failed for %s (best-effort, ignored): %v", row.ID, marshalErr)
					continue
				}
				complete := int64(0)
				if result.Complete {
					complete = 1
				}
				batch = append(batch, completenessUpsert{
					params: sqlcgen.UpsertEntityCatalogCompletenessParams{
						EntityID:    row.ID,
						Complete:    complete,
						MissingJson: string(missingJSON),
					},
					complete: result.Complete,
				})
			}

			if len(batch) > 0 {
				written, writtenIncomplete, writeErr := s.writeCompletenessBatch(ctx, batch)
				evaluated += written
				incomplete += writtenIncomplete
				if writeErr != nil {
					return evaluated, incomplete, writeErr
				}
			}

			if len(rows) < completenessSweepPageSize {
				break
			}
			offset += completenessSweepPageSize
		}
	}
	return evaluated, incomplete, nil
}

// sortedCompletenessTypes returns the configured entity types in a deterministic
// order (progress and pagination stay stable across runs).
func sortedCompletenessTypes(cfg catalogCompletenessSettings) []string {
	types := make([]string, 0, len(cfg))
	for entityType := range cfg {
		types = append(types, entityType)
	}
	sort.Strings(types)
	return types
}

// deleteStaleCompletenessRows removes cached rows that no longer match an active
// configured entity: types that left the ruler, entities that became drafts, and
// orphan rows. With an empty ruler every cached row is stale and is removed through
// the dedicated query (NOT IN cannot be expressed with an empty slice).
func (s *Server) deleteStaleCompletenessRows(ctx context.Context, configuredTypes []string) error {
	write := sqlcgen.New(s.db.Write)
	if len(configuredTypes) == 0 {
		return write.DeleteAllEntityCatalogCompleteness(ctx)
	}
	return write.DeleteStaleEntityCatalogCompleteness(ctx, configuredTypes)
}

// evaluateCatalogCompleteness evaluates ONE entity against the configured ruler using
// only the resolution pieces that feed completeness: base row, language chain, files
// (ownership), assets (artwork), override, external layers, plus the same
// tree-ownership completion as resolverEntity. It deliberately skips the detail-only
// annotations (ancestors, aggregated ownership, orderings, still, fanart inheritance,
// person/collection internal ids, credit proxying) because none of them affect the
// evaluated fields. The rule itself stays in avaliarCompletude (completeness.go).
//
// The entity is reloaded by id; if it became a draft in the meantime, `evaluated` is
// false and no result is returned, so the sweep writes no cache row for it. The caller
// loads the language settings once per sweep and passes them in.
func (s *Server) evaluateCatalogCompleteness(ctx context.Context, cfg catalogCompletenessSettings, langCfg languageSettings, entityID string) (resultadoCompletude, bool, error) {
	ent, err := s.leitura().ObterEntity(ctx, entityID)
	if err != nil {
		return resultadoCompletude{}, false, err
	}
	if ehDraft(ent.Status) {
		return resultadoCompletude{}, false, nil
	}

	lang := langCfg.Primary
	cadeia := langCfg.cadeiaDeIdiomas(lang, ent.OriginalLanguage)

	files, err := s.listarFilesDaEntity(ctx, ent)
	if err != nil {
		return resultadoCompletude{}, false, err
	}
	assets, err := s.leitura().ListarAssetsPorEntity(ctx, entityID)
	if err != nil {
		return resultadoCompletude{}, false, err
	}
	override, err := s.carregarOverride(ctx, entityID)
	if err != nil {
		return resultadoCompletude{}, false, err
	}
	externo, err := s.montarExterno(ctx, entityID)
	if err != nil {
		return resultadoCompletude{}, false, err
	}

	resolved := resolver.Resolver(resolver.Camadas{
		Entity:          ent,
		Files:           files,
		Override:        override,
		Externo:         externo,
		LangPedido:      lang,
		Cadeia:          cadeia,
		IdiomaPrincipal: langCfg.Primary,
	})
	// Same tree-ownership completion resolverEntity applies before completeness:
	// an item owned only through a descendant counts as having a media file.
	if !resolved.Owned {
		if ownedInTree, err := s.leitura().EntityTemPosseNaArvore(ctx, entityID); err == nil && ownedInTree {
			resolved.Owned = true
		}
	}

	typeCfg, found := cfg[ent.Type]
	return avaliarCompletude(typeCfg, found, dadosCompletudeDeEntidade(resolved, assets)), true, nil
}

// completenessUpsert is one item of a page write: the sqlc params plus the
// completeness outcome the sweep counters need.
type completenessUpsert struct {
	params   sqlcgen.UpsertEntityCatalogCompletenessParams
	complete bool
}

// writeCompletenessBatch persists one page of results in a single transaction, so
// the sweep pays one commit per page instead of one per row. If the batch transaction
// fails, it is rolled back and every item is retried individually (same fallback as
// scanner's escreverLote/escreverLoteIsolado): a single bad row (e.g. an entity
// purged after evaluation -> FK error) is logged and skipped without aborting the
// sweep or losing the other rows of the page. Only a transaction-level failure
// (BeginTx/commit infrastructure error or context cancellation) is returned.
// Returns the number of rows actually persisted and how many of those are incomplete.
func (s *Server) writeCompletenessBatch(ctx context.Context, batch []completenessUpsert) (written, incomplete int, err error) {
	if len(batch) == 0 {
		return 0, 0, nil
	}

	tx, err := s.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	queries := sqlcgen.New(tx)
	for _, item := range batch {
		if err := queries.UpsertEntityCatalogCompleteness(ctx, item.params); err != nil {
			_ = tx.Rollback()
			if cerr := ctx.Err(); cerr != nil {
				return 0, 0, cerr
			}
			return s.writeCompletenessIndividually(ctx, batch)
		}
	}
	if err := tx.Commit(); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return 0, 0, cerr
		}
		return s.writeCompletenessIndividually(ctx, batch)
	}

	for _, item := range batch {
		written++
		if !item.complete {
			incomplete++
		}
	}
	return written, incomplete, nil
}

// writeCompletenessIndividually is the fallback of writeCompletenessBatch: the same
// items, one transaction each. A failed item is logged and skipped, and the rest keep
// committing. Only a transaction-level failure (could not begin a transaction or the
// context was cancelled) escapes.
func (s *Server) writeCompletenessIndividually(ctx context.Context, batch []completenessUpsert) (written, incomplete int, err error) {
	for _, item := range batch {
		if cerr := ctx.Err(); cerr != nil {
			return written, incomplete, cerr
		}
		writeErr, fatal := s.writeCompletenessItem(ctx, item.params)
		if fatal != nil {
			return written, incomplete, fatal
		}
		if writeErr != nil {
			log.Printf("saude_biblioteca: catalog completeness write failed for %s (best-effort, ignored): %v", item.params.EntityID, writeErr)
			continue
		}
		written++
		if !item.complete {
			incomplete++
		}
	}
	return written, incomplete, nil
}

// writeCompletenessItem writes ONE item in its own transaction. An item-level error
// (write or commit) is returned as writeErr so the caller logs and continues; a
// transaction-level error (could not begin, or context cancelled) is returned as fatal.
func (s *Server) writeCompletenessItem(ctx context.Context, params sqlcgen.UpsertEntityCatalogCompletenessParams) (writeErr, fatal error) {
	tx, err := s.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	queries := sqlcgen.New(tx)
	if err := queries.UpsertEntityCatalogCompleteness(ctx, params); err != nil {
		_ = tx.Rollback()
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return err, nil
	}
	if err := tx.Commit(); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return err, nil
	}
	return nil, nil
}
