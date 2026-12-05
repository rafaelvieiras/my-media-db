package scanner

// reparo_obra.go is the movie counterpart of reparo_identidade.go (issue #155, the "same year,
// different work" item).
//
// The year being an invariant of the attach (ADR-0051) settles the folders that CONTRADICT the
// entity's year. It settles nothing when the year agrees and the WORK does not: two different
// works of the same year share the title for a while (a live-action film and its animated
// namesake), and the folder of one ends up feeding the entity of the other with
// match_confidence = 100.
//
// The signal that separates them is the TITLE, and it is measured, not guessed: on the production
// library (2026-12-05) 15 of 1387 movie folders had a folder title below 80 against their entity's
// title, and NOT ONE landed between 70 and 85 -- the gap is wide, so the threshold is the same
// one the owner's review already uses (matching.LimiarSugestao).
//
// The repair is a sweep of the scan job (like the year one), for two reasons: the damage predates
// any finding, so the candidates have to come from the FILES; and the fix has to survive the
// owner renaming a folder by hand, which is the other way the condition goes away.

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"path/filepath"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/matching"
	"github.com/rafaelvieiras/my-media-db/internal/naming"
)

// motivoObraDivergente is the reason of the finding this pass owns. The year repair owns
// ano_divergente and the scan owns pasta_sem_ano: one reason, one owner, and the delete is always
// scoped by reason (DeletarAttachFindingDoMotivo).
const motivoObraDivergente = "obra_divergente"

// ReparoDeObra is what one pass of RepararObraDivergente found and did.
type ReparoDeObra struct {
	// Pastas is how many (entity, folder) pairs had a folder title that disagrees with the
	// entity's title.
	Pastas int
	// Reancoradas is how many of them were repointed to an entity already in the catalog.
	Reancoradas int
	// Arquivos is how many media_file rows moved.
	Arquivos int
}

// obraDeFilme is one (entity, folder) pair of the sweep.
type obraDeFilme struct {
	entityID    string
	entityTitle string
	dir         string
	arquivos    []arquivoDeReparo
}

// RepararObraDivergente re-anchors the movie folders of ONE library whose own title disagrees
// with the title of the entity they are attached to. Best-effort per folder: a failure on one is
// logged and the next continues -- the scan itself already finished by then.
func (m *Manager) RepararObraDivergente(ctx context.Context, sourceID string) (ReparoDeObra, error) {
	var res ReparoDeObra
	if sourceID == "" {
		return res, nil
	}

	obras, err := m.pastasDeFilme(ctx, sourceID)
	if err != nil {
		return res, err
	}
	// A file loose at the library root has no folder naming a work: the root itself is not a
	// folder of the library, it IS the library.
	raiz := m.raizDaBiblioteca(ctx, sourceID)
	for _, o := range obras {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if raiz != "" && filepath.Clean(o.dir) == raiz {
			continue
		}
		info := naming.Parse(filepath.Base(o.dir))
		if info.Title == "" {
			continue
		}
		sim := matching.SimilaridadeNormalizada(info.Title, o.entityTitle)
		if sim >= matching.LimiarSugestao {
			// The condition is gone (the owner renamed the folder, or the entity was fixed).
			m.apagarObraDivergente(ctx, o.entityID, o.dir)
			continue
		}
		res.Pastas++
		if m.reancorarObra(ctx, o, info) {
			res.Reancoradas++
			res.Arquivos += len(o.arquivos)
			continue
		}
		m.registrarObraDivergente(ctx, o, info.Title, sim)
	}
	return res, nil
}

// raizDaBiblioteca reads the root of the source ("" when it cannot): it is the one folder of the
// sweep that never names a work.
func (m *Manager) raizDaBiblioteca(ctx context.Context, sourceID string) string {
	var raiz string
	if err := m.db.Read.QueryRowContext(ctx,
		`SELECT path FROM library_source WHERE id = ?`, sourceID).Scan(&raiz); err != nil {
		return ""
	}
	return filepath.Clean(raiz)
}

// pastasDeFilme groups the present movie files of the source by (entity, folder). The entity's
// title comes from the same row, so the sweep never needs a second lookup per folder.
func (m *Manager) pastasDeFilme(ctx context.Context, sourceID string) ([]obraDeFilme, error) {
	rows, err := m.db.Read.QueryContext(ctx, `
		SELECT mf.id, mf.entity_id, mf.path, e.title
		FROM media_file mf
		JOIN entity e ON e.id = mf.entity_id
		WHERE mf.state = 'present' AND e.type = 'movie' AND mf.library_source_id = ?
		ORDER BY mf.entity_id, mf.path`, sourceID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var obras []obraDeFilme
	indice := map[string]int{}
	for rows.Next() {
		var id, entityID, path, titulo string
		if err := rows.Scan(&id, &entityID, &path, &titulo); err != nil {
			return nil, err
		}
		dir := filepath.Dir(path)
		k := entityID + "\x00" + dir
		if i, ok := indice[k]; ok {
			obras[i].arquivos = append(obras[i].arquivos, arquivoDeReparo{id: id, path: path})
			continue
		}
		indice[k] = len(obras)
		obras = append(obras, obraDeFilme{
			entityID:    entityID,
			entityTitle: titulo,
			dir:         dir,
			arquivos:    []arquivoDeReparo{{id: id, path: path}},
		})
	}
	return obras, rows.Err()
}

// reancorarObra repoints the folder's files to the entity that the CATALOG already holds under the
// folder's own title and year. It returns false -- leaving the finding for the owner -- when the
// catalog has no such entity: resolving it against the provider is the next step, and inventing a
// work here would be the same guess that caused the damage.
func (m *Manager) reancorarObra(ctx context.Context, o obraDeFilme, info naming.Info) bool {
	if info.Year <= 0 {
		return false
	}
	alvo, err := sqlcgen.New(m.db.Read).ObterEntityPorTituloAno(ctx, sqlcgen.ObterEntityPorTituloAnoParams{
		Type:        "movie",
		Title:       info.Title,
		ReleaseDate: sql.NullString{String: fmt.Sprintf("%04d-01-01", info.Year), Valid: true},
	})
	// A title that agrees cannot reach here (the similarity check above would have skipped the
	// folder), so there is no "the target is the current entity" case to guard.
	if err != nil || alvo.ID == "" {
		return false
	}
	escrita := sqlcgen.New(m.db.Write)
	for _, a := range o.arquivos {
		if err := escrita.AtualizarMediaFileEntityID(ctx, sqlcgen.AtualizarMediaFileEntityIDParams{
			EntityID:        alvo.ID,
			MatchConfidence: nfFloat(confTituloAno),
			ID:              a.id,
		}); err != nil {
			log.Printf("scanner: falha ao reancorar %q para %q (segue): %v", a.path, alvo.Title, err)
			return false
		}
	}
	m.apagarObraDivergente(ctx, o.entityID, o.dir)
	log.Printf("scanner: obra divergente reancorada: %q (%d arquivo(s)) -> %q", filepath.Base(o.dir), len(o.arquivos), alvo.Title)
	return true
}

// registrarObraDivergente writes the finding that keeps the damage visible when the catalog
// cannot fix it. "Not repaired" is not "not damaged".
func (m *Manager) registrarObraDivergente(ctx context.Context, o obraDeFilme, tituloPasta string, sim float64) {
	det := fmt.Sprintf("o titulo da pasta %q difere do da entidade %q (similaridade %.1f, %d arquivo(s)); o catalogo nao tem outra obra com esse titulo e ano",
		tituloPasta, o.entityTitle, sim, len(o.arquivos))
	if err := sqlcgen.New(m.db.Write).UpsertAttachFinding(ctx, sqlcgen.UpsertAttachFindingParams{
		EntityID: o.entityID,
		Dir:      o.dir,
		Reason:   motivoObraDivergente,
		Detail:   sql.NullString{String: det, Valid: true},
	}); err != nil {
		log.Printf("scanner: falha ao registrar a obra divergente de %q (segue): %v", o.dir, err)
	}
}

// apagarObraDivergente removes the row of THIS reason for one (entity, folder). Scoped by reason
// on purpose: the other reasons belong to other passes.
func (m *Manager) apagarObraDivergente(ctx context.Context, entityID, dir string) {
	if err := sqlcgen.New(m.db.Write).DeletarAttachFindingDoMotivo(ctx, sqlcgen.DeletarAttachFindingDoMotivoParams{
		EntityID: entityID, Dir: dir, Reason: motivoObraDivergente,
	}); err != nil {
		log.Printf("scanner: falha ao limpar a obra divergente de %q (segue): %v", dir, err)
	}
}
