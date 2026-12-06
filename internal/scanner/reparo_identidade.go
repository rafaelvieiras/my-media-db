package scanner

// reparo_identidade.go is the SCAN-DRIVEN repair of the attach that a year contradicts (issue
// #155). The year became an invariant of the attach (ADR-0051), which stops NEW damage -- but it
// does not fix what is already in the catalog: a folder that states 1992 is still feeding the
// 1964 series, with every one of its files carrying match_confidence = 100.
//
// The repair re-reads the folder's OWN name (the folder is the authority, ADR-0021), resolves the
// identity again with the year gate, and -- when that names a DIFFERENT series -- repoints the
// folder's present files to it and rebuilds their episode links. It runs as part of the scan job
// (post-scan, per library), so no one has to run a script: the next scan of that library repairs
// it.
//
// What it deliberately does NOT touch:
//   - a folder that states no year (nothing contradicts anything -- that is the review finding,
//     migration 0033, and the owner's decision);
//   - an entity with no year (same: nothing to compare);
//   - a folder whose title resolves to the SAME series (the contradiction was in the title, not
//     in the identity, and guessing is worse than the finding).

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/enrich"
	"github.com/rafaelvieiras/my-media-db/internal/matching"
	"github.com/rafaelvieiras/my-media-db/internal/naming"
	"github.com/rafaelvieiras/my-media-db/internal/tvmatch"
)

// arquivoDeReparo is one media_file of the folder being re-anchored.
type arquivoDeReparo struct{ id, path string }

// ReparoDeIdentidade is what one pass of RepararAttachContraditorio found and did.
type ReparoDeIdentidade struct {
	// Pastas is how many (entity, folder) pairs stated a contradicting year.
	Pastas int
	// Series is how many of them resolved to a DIFFERENT identity (the folder was re-anchored).
	Series int
	// Arquivos is how many media_file rows were repointed.
	Arquivos int
}

// RepararAttachContraditorio re-anchors the folders of ONE library whose stated year contradicts
// the entity they are attached to. Best-effort per folder: a failure to resolve or to write one
// folder is logged and the next one continues -- the scan itself already finished by then.
func (m *Manager) RepararAttachContraditorio(ctx context.Context, sourceID string, langs []string) (ReparoDeIdentidade, error) {
	var res ReparoDeIdentidade
	if sourceID == "" {
		return res, nil
	}

	// The candidates come from the FILES, not from the findings: the damage predates any
	// finding, and this is the only source of truth about which folder claims which year.
	rows, err := m.db.Read.QueryContext(ctx, `
		SELECT mf.id, mf.entity_id, mf.path, e.title, coalesce(e.release_date, '')
		FROM media_file mf
		JOIN entity e ON e.id = mf.entity_id
		WHERE mf.state = 'present' AND e.type = 'tv' AND mf.library_source_id = ?`, sourceID)
	if err != nil {
		return res, err
	}
	defer func() { _ = rows.Close() }()

	type chave struct{ entityID, dir string }
	type grupo struct {
		entityID, titulo, release, dir string
		arquivos                       []arquivoDeReparo
	}
	grupos := map[chave]*grupo{}
	for rows.Next() {
		var id, entityID, path, titulo, release string
		if err := rows.Scan(&id, &entityID, &path, &titulo, &release); err != nil {
			return res, err
		}
		dir := filepath.Dir(path)
		if pasta := filepath.Base(dir); naming.EhPastaTemporada(pasta) {
			dir = filepath.Dir(dir) // the folder that states the year is the SERIES folder
		}
		k := chave{entityID, dir}
		g, ok := grupos[k]
		if !ok {
			g = &grupo{entityID: entityID, titulo: titulo, release: release, dir: dir}
			grupos[k] = g
		}
		g.arquivos = append(g.arquivos, arquivoDeReparo{id: id, path: path})
	}
	if err := rows.Err(); err != nil {
		return res, err
	}

	for _, g := range grupos {
		if ctx.Err() != nil {
			return res, nil
		}
		info := naming.Parse(filepath.Base(g.dir))
		anoDaPasta := info.Year
		anoDaEntidade := matching.AnoDeReleaseDate(g.release)
		// Only a CONTRADICTION is repaired: both sides have to state a year, and the folder's
		// own title has to give the identity a fair chance.
		if anoDaPasta <= 0 || anoDaEntidade <= 0 || anoCompativel(anoDaEntidade, anoDaPasta) {
			continue
		}
		if info.Title == "" {
			continue
		}
		res.Pastas++

		alvo := enrich.AlvoSerie{Nome: info.Title, Ano: anoDaPasta, Arquivos: len(g.arquivos)}
		nova, ok := m.tentarImportarSerie(ctx, alvo, langs, "")
		if !ok || nova.serieID == "" || nova.serieID == g.entityID || nova.emRevisao {
			log.Printf("scanner: reparo de identidade -- a pasta %q (%d) nao resolveu para outra serie que a %q (%d); fica como esta",
				g.dir, anoDaPasta, g.titulo, anoDaEntidade)
			// NOT repaired is not the same as NOT DAMAGED: the folder states a year that the
			// entity contradicts, and the provider cannot settle it. Silence here would leave 91
			// files of the 2012 series sitting in a folder named (1983) -- so the contradiction
			// becomes a FINDING, the same way a folder without a year does.
			m.registrarAnoDivergente(ctx, g.entityID, g.dir, g.titulo, anoDaEntidade, anoDaPasta, len(g.arquivos))
			continue
		}
		idx := m.carregarIndex(ctx, nova.serieID)
		if idx == nil {
			log.Printf("scanner: reparo de identidade -- a serie %s nao carregou indice; %q fica como esta", nova.serieID, g.dir)
			continue
		}
		n, err := m.reancorarPasta(ctx, g.entityID, nova.serieID, idx, g.arquivos)
		if err != nil {
			log.Printf("scanner: reparo de identidade de %q falhou (segue): %v", g.dir, err)
			continue
		}
		res.Series++
		res.Arquivos += n
		log.Printf("scanner: reparo de identidade -- %d arquivo(s) de %q (%d) movidos da serie %s (%d) para a %s",
			n, g.dir, anoDaPasta, g.entityID, anoDaEntidade, nova.serieID)
	}
	m.reconciliarAnoDivergente(ctx)
	m.reconciliarPastaSemAno(ctx, sourceID)
	m.reconciliarTituloAmbiguo(ctx)
	return res, nil
}

// registrarAnoDivergente records the contradiction the provider could not settle. Detail carries
// the measure in words, because the review screen shows it as-is: two years, which side says
// what, and how many files are on the wrong identity.
func (m *Manager) registrarAnoDivergente(ctx context.Context, entityID, dir, titulo string, anoDaEntidade, anoDaPasta, arquivos int) {
	det := fmt.Sprintf("a pasta diz %d e a entidade %q e de %d (%d arquivo(s)); o provider nao resolveu outra serie",
		anoDaPasta, titulo, anoDaEntidade, arquivos)
	if err := sqlcgen.New(m.db.Write).UpsertAttachFinding(ctx, sqlcgen.UpsertAttachFindingParams{
		EntityID: entityID,
		Dir:      dir,
		Reason:   motivoAnoDivergente,
		Detail:   sql.NullString{String: det, Valid: true},
	}); err != nil {
		log.Printf("scanner: falha ao registrar o ano divergente de %q (segue): %v", dir, err)
	}
}

// reconciliarAnoDivergente is the state rule for the reason THIS pass owns: a row goes when the
// condition is gone -- the folder was renamed to agree, lost its year, disappeared, or no longer
// holds a file of that entity. The repair only visits the folders that still contradict, so
// without this sweep a fixed folder would keep its row forever.
func (m *Manager) reconciliarAnoDivergente(ctx context.Context) {
	q := sqlcgen.New(m.db.Write)
	rows, err := q.ListarAttachFindingsPorMotivo(ctx, motivoAnoDivergente)
	if err != nil {
		return
	}
	for _, f := range rows {
		if ctx.Err() != nil {
			return
		}
		apagar := func() {
			if err := q.DeletarAttachFindingDoMotivo(ctx, sqlcgen.DeletarAttachFindingDoMotivoParams{
				EntityID: f.EntityID, Dir: f.Dir, Reason: motivoAnoDivergente,
			}); err != nil {
				log.Printf("scanner: falha ao remover o ano divergente de %q (segue): %v", f.Dir, err)
			}
		}
		anoDaPasta := naming.Parse(filepath.Base(f.Dir)).Year
		ent, err := q.ObterEntity(ctx, f.EntityID)
		if err != nil || anoDaPasta <= 0 || matching.AnoDeReleaseDate(ent.ReleaseDate.String) <= 0 ||
			anoCompativel(matching.AnoDeReleaseDate(ent.ReleaseDate.String), anoDaPasta) {
			apagar() // the contradiction is gone (or the folder/entity no longer states a year)
			continue
		}
		if _, statErr := os.Stat(f.Dir); os.IsNotExist(statErr) {
			apagar()
			continue
		}
		// The folder still states the contradiction, but the entity may not hold a file there
		// anymore (it was renamed and rescanned, or re-anchored): the same rule the scan uses.
		if err := q.DeletarAttachFindingsSemArquivos(ctx, f.EntityID); err != nil {
			log.Printf("scanner: falha ao limpar findings sem arquivo de %s (segue): %v", f.EntityID, err)
		}
	}
}

// reancorarPasta moves the present files of ONE folder to the series that the folder really
// names, and rebuilds their episode links from that series' tree. A file whose episode is not in
// the tree keeps a provisional episode (the same rule the scan uses), so no file is left
// linkless.
func (m *Manager) reancorarPasta(ctx context.Context, entityAntiga, serieNova string, idx *tvmatch.Index, arquivos []arquivoDeReparo) (int, error) {
	q := sqlcgen.New(m.db.Write)
	r := &scanRun{m: m, scanTS: m.agora().Format(carimboFormato)}
	movidos := 0
	for _, a := range arquivos {
		base := filepath.Base(a.path)
		conf := float64(confRevisaoSerie)
		var episodios []string
		ep, ok := naming.ParseEpisode(base)
		if !ok {
			ep, ok = episodioPelaPasta(a.path, base)
		}
		if ok {
			if ids, _, casou := tvmatch.CasarComPasta(idx, ep, temporadaDaPasta(a.path), base); casou {
				episodios, conf = ids, float64(confSerieEp)
			}
		}
		if len(episodios) == 0 {
			if prov := provisorioDe(a.path, base); prov != nil {
				if ids, err := r.acharOuCriarProvisorios(ctx, q, serieNova, *prov); err == nil {
					episodios = ids
				}
			}
		}

		if err := q.AtualizarMediaFileEntityID(ctx, sqlcgen.AtualizarMediaFileEntityIDParams{
			EntityID:        serieNova,
			MatchConfidence: nfFloat(conf),
			ID:              a.id,
		}); err != nil {
			return movidos, err
		}
		// The links of the OLD identity are gone with it: they point at episodes of a series this
		// file no longer belongs to (a change of identity invalidates what the previous identity
		// derived).
		if err := q.RemoverVinculosDoArquivoPorKind(ctx, sqlcgen.RemoverVinculosDoArquivoPorKindParams{
			MediaFileID: a.id, Kind: kindVinculoEpisodio,
		}); err != nil {
			return movidos, err
		}
		for i, epID := range episodios {
			if err := q.CriarVinculoEntidade(ctx, sqlcgen.CriarVinculoEntidadeParams{
				MediaFileID: a.id, EntityID: epID, Kind: kindVinculoEpisodio, Ordinal: int64(i),
			}); err != nil {
				return movidos, err
			}
		}
		movidos++
	}

	// The folder proved its year, so whatever finding it had is gone. The dir the finding names
	// is the SERIES folder, not the season one.
	if len(arquivos) > 0 {
		dir := filepath.Dir(arquivos[0].path)
		if pasta := filepath.Base(dir); naming.EhPastaTemporada(pasta) {
			dir = filepath.Dir(dir)
		}
		if err := q.DeletarAttachFinding(ctx, sqlcgen.DeletarAttachFindingParams{
			EntityID: entityAntiga, Dir: dir,
		}); err != nil {
			log.Printf("scanner: reparo de identidade -- falha ao limpar o finding antigo (segue): %v", err)
		}
	}
	return movidos, nil
}

// limiarTituloConfiavel is where "the folder names the entity" ends and "the folder names
// something else" begins. It is the auto-match threshold, so the two rules cannot drift apart.
const limiarTituloConfiavel = matching.LimiarAutoMatch

// reconciliarPastaSemAno keeps the FIRST reason honest (issue #155, quality of the signal).
//
// In a library where most folders never declare a year, "the folder states no year" is not the
// exception -- it is the normal state. Queueing every one of them produced 119 items of noise,
// with the one real damage buried among them. The missing year only matters when something else
// already says the attach may be wrong, and there are two local, measurable signs of that:
//
//   - the folder's TITLE is not the entity's title (the year was not the only difference), or
//   - the folder holds MORE files than the entity has episodes: a folder cannot have more
//     episodes of a show than the show has (that is how 121 files of the 1966 *Batman* sit on
//     the 2004 series, whose tree has 65).
//
// A finding that shows neither goes: it is a folder with no year on the right entity, which is
// the library's normal state and not a review item.
func (m *Manager) reconciliarPastaSemAno(ctx context.Context, sourceID string) {
	q := sqlcgen.New(m.db.Write)
	rows, err := q.ListarAttachFindingsPorMotivo(ctx, motivoPastaSemAno)
	if err != nil {
		return
	}
	for _, f := range rows {
		if ctx.Err() != nil {
			return
		}
		if !m.findingTemArquivoDaFonte(ctx, f.EntityID, f.Dir, sourceID) {
			continue // another library's business (or already stale: the scan's rule handles it)
		}
		ent, err := q.ObterEntity(ctx, f.EntityID)
		if err != nil || ent.Type != tipoSerieTV {
			continue
		}
		info := naming.Parse(filepath.Base(f.Dir))
		titulo := info.Title
		if titulo == "" {
			titulo = filepath.Base(f.Dir)
		}
		sim := matching.SimilaridadeNormalizada(titulo, ent.Title)

		motivo := ""
		if sim < limiarTituloConfiavel {
			motivo = fmt.Sprintf("o titulo da pasta difere do da entidade (similaridade %.1f)", sim)
		} else if m := m.excessoPorTemporada(ctx, f.EntityID, f.Dir); m != "" {
			motivo = m
		}
		if motivo == "" {
			// Nothing else flags it: the attach has a missing year and nothing more.
			if err := q.DeletarAttachFindingDoMotivo(ctx, sqlcgen.DeletarAttachFindingDoMotivoParams{
				EntityID: f.EntityID, Dir: f.Dir, Reason: motivoPastaSemAno,
			}); err != nil {
				log.Printf("scanner: falha ao remover o finding sem sinal de %q (segue): %v", f.Dir, err)
			}
			continue
		}
		// It IS suspicious: the detail now carries the evidence the review screen shows.
		det := fmt.Sprintf("a pasta nao declara ano; a entidade %q e de %d; %s",
			ent.Title, matching.AnoDeReleaseDate(ent.ReleaseDate.String), motivo)
		if err := q.UpsertAttachFinding(ctx, sqlcgen.UpsertAttachFindingParams{
			EntityID: f.EntityID,
			Dir:      f.Dir,
			Reason:   motivoPastaSemAno,
			Detail:   sql.NullString{String: det, Valid: true},
		}); err != nil {
			log.Printf("scanner: falha ao atualizar o finding de %q (segue): %v", f.Dir, err)
		}
	}
}

// findingTemArquivoDaFonte tells whether the finding's entity holds a present file under that
// folder in THIS library -- the findings of another library are another scan's business.
func (m *Manager) findingTemArquivoDaFonte(ctx context.Context, entityID, dir, sourceID string) bool {
	var n int
	err := m.db.Read.QueryRowContext(ctx, `
		SELECT count(*) FROM media_file
		WHERE entity_id = ? AND library_source_id = ? AND state = 'present'
		  AND substr(path, 1, length(?) + 1) = ? || '/'`, entityID, sourceID, dir, dir).Scan(&n)
	return err == nil && n > 0
}

// excessoPorTemporada compares the folder with the entity's tree ONE SEASON AT A TIME, and
// returns the measure when a season of the folder overflows the season of the series.
//
// Per season, not in total, on purpose: the total hides the damage (a folder with 121 files of
// the 1966 *Batman* fits inside the 159 episodes of the 2004 series), while the season shows it
// (`Temporada 0` alone holds 121 files against 13 specials). It also keeps the honest
// near-misses out: a season one file above the tree is an extra file, not another show.
//
// Only files INSIDE a season folder are compared: a flat series folder (no `Season NN`) says
// nothing about which season its files are, and guessing there is how a false positive is born.
func (m *Manager) excessoPorTemporada(ctx context.Context, entityID, dir string) string {
	daPasta := map[int]int{}
	rows, err := m.db.Read.QueryContext(ctx, `
		SELECT path FROM media_file
		WHERE entity_id = ? AND state = 'present'
		  AND substr(path, 1, length(?) + 1) = ? || '/'`, entityID, dir, dir)
	if err != nil {
		return ""
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return ""
		}
		seasonFolder := filepath.Dir(p)
		if !naming.EhPastaTemporada(filepath.Base(seasonFolder)) {
			continue
		}
		daPasta[temporadaDaPasta(p)]++
	}
	if len(daPasta) == 0 {
		return ""
	}

	daSerie := map[int]int{}
	eps, err := m.db.Read.QueryContext(ctx, `
		SELECT s.sort_index, count(r.child_id)
		FROM entity_relation s
		LEFT JOIN entity_relation r ON r.parent_id = s.child_id AND r.kind = 'tv_episode'
		WHERE s.parent_id = ? AND s.kind = 'tv_season'
		GROUP BY s.sort_index`, entityID)
	if err != nil {
		return ""
	}
	defer func() { _ = eps.Close() }()
	for eps.Next() {
		var season, n int
		if err := eps.Scan(&season, &n); err != nil {
			return ""
		}
		daSerie[season] = n
	}

	temporadas := make([]int, 0, len(daPasta))
	for season := range daPasta {
		temporadas = append(temporadas, season)
	}
	sort.Ints(temporadas)
	for _, season := range temporadas {
		arquivos, episodios := daPasta[season], daSerie[season]
		// 20% of slack: an extra file or two per season is an extra, not another work.
		if episodios > 0 && arquivos > episodios && arquivos*5 > episodios*6 {
			return fmt.Sprintf("a temporada %d da pasta tem %d arquivo(s) e a serie tem %d episodio(s) nela",
				season, arquivos, episodios)
		}
	}
	return ""
}

// reconciliarTituloAmbiguo is the state rule of the tie (motivoTituloAmbiguo, ADR-0053). The row
// lives on the DRAFT that anchors the files of an ambiguous folder, so nothing else sweeps it: the
// draft stops being scanned the moment the folder resolves, and its row would outlive the
// condition forever.
//
// Three ways for the tie to be gone, all cheap and all local:
//
//  1. the folder no longer holds a present file of that entity (the owner re-anchored the files,
//     or a later scan did) -- the generic rule, reused verbatim;
//  2. the folder disappeared (renamed/moved) -- the draft dies with it;
//  3. the catalog no longer has two compatible candidates for that name (the owner merged or
//     renamed an entity) -- the tie stopped existing.
func (m *Manager) reconciliarTituloAmbiguo(ctx context.Context) {
	q := sqlcgen.New(m.db.Write)
	rows, err := q.ListarAttachFindingsPorMotivo(ctx, motivoTituloAmbiguo)
	if err != nil {
		return
	}
	for _, f := range rows {
		if ctx.Err() != nil {
			return
		}
		apagar := func() {
			if err := q.DeletarAttachFindingDoMotivo(ctx, sqlcgen.DeletarAttachFindingDoMotivoParams{
				EntityID: f.EntityID, Dir: f.Dir, Reason: motivoTituloAmbiguo,
			}); err != nil {
				log.Printf("scanner: falha ao remover o titulo ambiguo de %q (segue): %v", f.Dir, err)
			}
		}
		if _, statErr := os.Stat(f.Dir); os.IsNotExist(statErr) {
			apagar()
			continue
		}
		// A folder that now states a year may DISAMBIGUATE the catalog: it is the year gate, not
		// the tie, that decides from now on. The finding goes; the next scan re-attaches.
		anoDaPasta := naming.Parse(filepath.Base(f.Dir)).Year
		nome := naming.Parse(filepath.Base(f.Dir)).Title
		if len(acharSeriesResolvidasPorTitulo(ctx, q, nome, anoDaPasta)) < 2 {
			apagar()
			continue
		}
		if err := q.DeletarAttachFindingsSemArquivos(ctx, f.EntityID); err != nil {
			log.Printf("scanner: falha ao limpar findings sem arquivo de %s (segue): %v", f.EntityID, err)
		}
	}
}
