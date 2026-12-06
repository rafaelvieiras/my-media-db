package scanner

// serie.go is the core of the SERIES scanner: when the library is
// `content_type='series'`, every video file is one (or more) episode(s). The flow,
// per file:
//
//  1. it derives the IDENTITY of the series from the name of the series FOLDER
//     (the folder above `Season NN/` when there is one);
//  2. it RESOLVES the entity of the series — embedded external id → catalog by
//     title → provider auto-import (enrich). Ambiguous/not found ⇒ review draft;
//  3. it loads the episode tree of the series ONCE (cache per series) and matches
//     the number of the file to the `episode_id` IN MEMORY (default ordering, with
//     a fallback to the others and to the absolute one);
//  4. it persists the media_file pointing to the SERIES and the N:M links per
//     episode (`media_file_entity`, kind='tv_episode'), ANCHORED on the id
//     (ADR-0021): changing the ordering later re-projects numbers without touching
//     any link.
//
// Everything that WRITES outside the junction (the auto-import, the review draft)
// runs in the facts phase, outside the write transaction of the batch — the enrich
// import uses its own write connection, so there is no nested transaction.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/enrich"
	"github.com/rafaelvieiras/my-media-db/internal/localmedia"
	"github.com/rafaelvieiras/my-media-db/internal/matching"
	"github.com/rafaelvieiras/my-media-db/internal/naming"
	"github.com/rafaelvieiras/my-media-db/internal/tvext"
	"github.com/rafaelvieiras/my-media-db/internal/tvmatch"
)

const (
	// contentTypeSeries is the value of library_source.content_type that turns on
	// the series flow (everything else — including the "movie" default — follows
	// the movie path).
	contentTypeSeries = "series"
	// tipoSerieTV is the entity.type of the series (it mirrors enrich.tipoSerie).
	tipoSerieTV = "tv"
	// kindRelTemporada/kindVinculoEpisodio: the kind of entity_relation
	// series→season and season→episode (enrich) and the kind of the
	// file↔episode link in the media_file_entity junction. The same "tv_episode"
	// label in both roles, on purpose.
	kindRelTemporada    = "tv_season"
	kindVinculoEpisodio = "tv_episode"
	// nsTV is the namespace of the extension_data of the series vertical (it
	// mirrors enrich.nsTV).
	nsTV = "core.tv@1"
	// Confidence of the series path (0–100 scale of confianca()): a number matched
	// without ambiguity ≈ 90; a series resolved by an embedded external id =
	// confIDExterno (100). Without a matched episode (review) it falls to
	// confRevisaoSerie, below the front threshold (70), which throws the media_file
	// into the review queue.
	confSerieEp      = 90
	confRevisaoSerie = 40
	// tipoEntTemporada/tipoEntEpisodio/statusRascunho: database values used only by
	// the provisional episode path.
	tipoEntTemporada = "season"
	tipoEntEpisodio  = "episode"
	statusRascunho   = "draft"
)

// serieResolvida is the result (cached per series in the scan) of resolving the
// entity of a series and loading its episode tree. emRevisao marks the series that
// could not be identified (ambiguous/not found) — a draft, without a tree.
type serieResolvida struct {
	serieID   string
	index     *tvmatch.Index
	conf      float64
	emRevisao bool
}

// factsSerie assembles the facts of a series file: it derives the folder/name of
// the series, resolves the entity of the series (cached) and matches the number of
// the file to the episodes. It does not write the media_file/link (that belongs to
// the batch transaction) — it only resolves and matches.
func (r *scanRun) factsSerie(ctx context.Context, path string) fileFacts {
	base := semExtensao(filepath.Base(path))
	f := fileFacts{path: path, isSerie: true, folderDir: filepath.Dir(path)}

	serieFolder, serieNome, folderInfo := derivarSerie(r.source.Path, path)
	f.rawNome = serieNome

	res := r.resolverSerie(ctx, serieFolder, serieNome, folderInfo)
	f.serieID = res.serieID
	f.serieConf = res.conf
	if res.serieID == "" {
		return f // the resolution failed completely (no entity): the writer skips the file
	}

	ep, ok := naming.ParseEpisode(base)
	if !ok {
		// Fallback that Kodi and Jellyfin both accept: a file named only by its
		// episode number inside a season folder takes the SEASON from the folder.
		ep, ok = episodioPelaPasta(path, base)
	}
	if !ok {
		log.Printf("scanner: %q sem padrão de episódio reconhecível; vai para revisão", path)
		// Without SxxEyy in the name, but the folder may tell the season: the
		// file still becomes a provisional episode.
		f.prov = provisorioDe(path, base)
		if f.prov != nil {
			f.serieConf = res.conf
		}
		return f
	}
	if res.emRevisao || res.index == nil {
		// Series still without identity (no external tree): it does NOT stay flat on the
		// series. The folders and the file names already say the shape, so the provisional
		// tree is built from them -- season from the folder, episode from SxxEyy -- and the
		// file is linked to the episode it names. Before this, 785 files of 16 unmatched
		// series hung directly on the series, with no season and no episode to open.
		f.prov = provisorioDe(path, base)
		if f.prov != nil {
			f.serieConf = res.conf
		}
		return f
	}
	ids, temporadaResolvida, matched := tvmatch.CasarComPasta(res.index, ep, temporadaDaPasta(path), base)
	if matched && ep.IsAbsolute && temporadaResolvida != 0 {
		// The absolute number was placed by an ORDERING of the series. When the season it lands
		// in is not the folder's, the file stays where it is and the NFO carries the season the
		// ordering gives — Kodi/Jellyfin read the NFO, so the display is right; the disagreement
		// is reported here so it is not mistaken for a silent swap.
		if pasta := temporadaDaPasta(path); pasta != 0 && pasta != temporadaResolvida {
			log.Printf("scanner: %q tem número absoluto %v e está na temporada %d da pasta, mas a ordem da série o coloca na temporada %d", path, ep.Absolute, pasta, temporadaResolvida)
		}
	}
	if !matched {
		log.Printf("scanner: episódio de %q não casou na árvore externa; criando provisório: %+v", path, ep)
		f.prov = provisorioDe(path, base)
		f.serieConf = res.conf
		return f
	}
	f.episodeIDs = ids
	return f
}

// derivarSerie decides the folder and the name of the series of a file. If the
// file is in a season folder ("Season 01"), the series is the folder ABOVE it;
// otherwise it is the immediate folder. The name comes from naming.Parse (clean
// title + embedded external id). A file loose at the root falls back to its own
// file name (a poorly identified series → review).
func derivarSerie(root, path string) (serieFolder, serieNome string, info naming.Info) {
	dir := filepath.Dir(path)
	base := filepath.Base(dir)
	if dir != root && naming.EhPastaTemporada(base) {
		if parent := filepath.Dir(dir); parent != "." && parent != string(filepath.Separator) {
			serieFolder = parent
		} else {
			serieFolder = dir
		}
	} else {
		serieFolder = dir
	}

	nomeBase := filepath.Base(serieFolder)
	if serieFolder == root {
		nomeBase = semExtensao(filepath.Base(path))
	}
	info = naming.Parse(nomeBase)
	serieNome = info.Title
	if serieNome == "" {
		serieNome = nomeBase
	}
	return serieFolder, serieNome, info
}

// resolverSerie returns the resolution of the series, from the scan cache when
// already seen. Key = folder of the series, so that every file of that series
// reuses the same entity and the same index without re-fetching/re-importing.
func (r *scanRun) resolverSerie(ctx context.Context, serieFolder, serieNome string, folderInfo naming.Info) serieResolvida {
	if v, ok := r.serieCache[serieFolder]; ok {
		return v
	}
	res := r.resolverSerieMiss(ctx, serieFolder, serieNome, folderInfo)
	r.serieCache[serieFolder] = res
	return res
}

// resolverSerieMiss resolves a series missing from the cache. Order: embedded
// external id (type=tv) → catalog by title (type=tv) → auto-import by name.
// Success loads the episode index. Ambiguous/not found/import off → review draft
// (find-or-create by title), WITHOUT a tree.
func (r *scanRun) resolverSerieMiss(ctx context.Context, serieFolder, serieNome string, folderInfo naming.Info) serieResolvida {
	res := r.resolverSerieMissSemFinding(ctx, serieFolder, serieNome, folderInfo)
	// The attach is done; what it could NOT prove is recorded (issue #155, migration 0033). A
	// draft is already in review and has no identity to check against, so it is skipped.
	if !res.emRevisao && res.serieID != "" {
		r.registrarFindingDeAttach(ctx, res.serieID, serieFolder, folderInfo)
	}
	return res
}

// registrarFindingDeAttach persists the evidence the attach did NOT have (issue #155).
//
// A folder that states no year cannot contradict anything, so the year rule of ADR-0051 never
// fires -- and that is exactly how `Series/Batman` (1966) stayed attached to the catalogued
// *Batman* of 2004 with match_confidence = 100: the folder says nothing, the entity says 2004,
// and no comparison is possible. Rather than guess, the attach records that it compared
// nothing, and the item shows up in the review queue.
//
// It is a FINDING, not an action: nothing is undone here, and there is no dismissal -- when the
// folder gains a year (or the identity is corrected) the row disappears on the next scan.
// Best-effort: a failure to record never aborts the scan.
func (r *scanRun) registrarFindingDeAttach(ctx context.Context, serieID, serieFolder string, folderInfo naming.Info) {
	if serieFolder == "" {
		return
	}
	// The finding is STATE, so every visit either writes it or removes it -- a row that
	// outlives the condition would turn the queue into a museum. There is ONE row per (entity,
	// folder) and the two reasons are mutually exclusive (a folder either states no year or states
	// a contradicting one), so this is not about coexistence: it is about the scan not erasing
	// evidence it does not own -- `ano_divergente` belongs to the repair pass, which runs after
	// this and would have to write it again.
	apagar := func(motivo string) {
		q := sqlcgen.New(r.m.db.Write)
		if err := q.DeletarAttachFindingDoMotivo(ctx, sqlcgen.DeletarAttachFindingDoMotivoParams{
			EntityID: serieID, Dir: serieFolder, Reason: motivo,
		}); err != nil {
			log.Printf("scanner: falha ao remover o finding de attach de %q (segue): %v", serieFolder, err)
		}
		// A row that names a folder which no longer holds a file of this entity is stale: the
		// folder was renamed, moved, or the files were re-anchored on the right identity.
		if err := q.DeletarAttachFindingsSemArquivos(ctx, serieID); err != nil {
			log.Printf("scanner: falha ao limpar findings obsoletos de %s (segue): %v", serieID, err)
		}
		// The rename case needs the filesystem: the old folder is GONE, while its media_file rows
		// can still be 'present' until the scan reconciles them.
		if restantes, err := q.ListarAttachFindingsDoEntity(ctx, serieID); err == nil {
			for _, f := range restantes {
				if _, statErr := os.Stat(f.Dir); os.IsNotExist(statErr) {
					_ = q.DeletarAttachFinding(ctx, sqlcgen.DeletarAttachFindingParams{
						EntityID: serieID, Dir: f.Dir,
					})
				}
			}
		}
	}
	if folderInfo.Year > 0 {
		// The folder states a year: the "no year" evidence is gone. Whatever the year says about
		// the identity is the repair pass' business, not this one's.
		apagar(motivoPastaSemAno)
		return
	}
	ent, err := sqlcgen.New(r.m.db.Read).ObterEntity(ctx, serieID)
	if err != nil {
		return
	}
	anoDaEntidade := matching.AnoDeReleaseDate(ent.ReleaseDate.String)
	if anoDaEntidade <= 0 {
		// Nothing to compare on either side: no evidence is missing -- and a year contradiction
		// is impossible without a year on the entity, so that row is stale too.
		apagar(motivoPastaSemAno)
		apagar(motivoAnoDivergente)
		return
	}
	det := fmt.Sprintf("a pasta nao declara ano; a entidade %q e de %d", ent.Title, anoDaEntidade)
	if err := sqlcgen.New(r.m.db.Write).UpsertAttachFinding(ctx, sqlcgen.UpsertAttachFindingParams{
		EntityID: serieID,
		Dir:      serieFolder,
		Reason:   motivoPastaSemAno,
		Detail:   sql.NullString{String: det, Valid: true},
	}); err != nil {
		log.Printf("scanner: falha ao registrar o finding de attach de %q (segue): %v", serieFolder, err)
	}
}

// motivoPastaSemAno is the `attach_finding.reason` of a folder that states no year and was
// attached to an entity that does. Kept as a constant so the review screen and the tests name
// the same string.
const motivoPastaSemAno = "pasta_sem_ano"

// motivoAnoDivergente is the `attach_finding.reason` of a folder whose stated year CONTRADICTS
// the entity it is attached to and that the repair pass could not re-anchor on another identity
// (the provider answers nothing for that title+year, or answers the same series). Without this
// row the damage would be silent: a folder that states a year is not "a folder without a year",
// so the scan has nothing to say about it.
const motivoAnoDivergente = "ano_divergente"

// motivoTituloAmbiguo is the `attach_finding.reason` of a folder whose name matches TWO OR
// MORE catalogued series and that nothing in the folder separates (no year on disk, or two
// candidates of compatible years). It is the shape no year rule reaches (ADR-0051) and that
// the title rule cannot reach either, because both titles ARE the folder's title (ADR-0052).
//
// The row is written on the DRAFT that anchors the files, and its detail names every
// candidate with its year: the review queue shows an item the owner can decide in one look,
// instead of a silent attach to whichever row the query returned first.
const motivoTituloAmbiguo = "titulo_ambiguo"

// registrarFindingDeTituloAmbiguo records the tie. Best-effort, like every other finding:
// failing to record never aborts the scan. It returns nothing because the caller already
// decided (review), and the finding is the explanation, not the decision.
func (r *scanRun) registrarFindingDeTituloAmbiguo(ctx context.Context, entityID, dir string, candidatas []sqlcgen.Entity) {
	if entityID == "" || dir == "" {
		return
	}
	nomes := make([]string, 0, len(candidatas))
	for _, c := range candidatas {
		ano := matching.AnoDeReleaseDate(c.ReleaseDate.String)
		if ano > 0 {
			nomes = append(nomes, fmt.Sprintf("%q (%d)", c.Title, ano))
			continue
		}
		nomes = append(nomes, fmt.Sprintf("%q (sem ano)", c.Title))
	}
	det := fmt.Sprintf("o nome da pasta casa com %d series do catalogo: %s", len(candidatas), strings.Join(nomes, ", "))
	if err := sqlcgen.New(r.m.db.Write).UpsertAttachFinding(ctx, sqlcgen.UpsertAttachFindingParams{
		EntityID: entityID,
		Dir:      dir,
		Reason:   motivoTituloAmbiguo,
		Detail:   sql.NullString{String: det, Valid: true},
	}); err != nil {
		log.Printf("scanner: falha ao registrar o finding de titulo ambiguo de %q (segue): %v", dir, err)
	}
}

func (r *scanRun) resolverSerieMissSemFinding(ctx context.Context, serieFolder, serieNome string, folderInfo naming.Info) serieResolvida {
	q := sqlcgen.New(r.m.db.Read)

	if id, ok := acharSeriePorIDExterno(ctx, q, folderInfo); ok {
		return serieResolvida{serieID: id, index: r.m.carregarIndex(ctx, id), conf: confIDExterno}
	}
	// The folder NAMES the item by id and the catalog has no entity for it yet: import by
	// THAT id. This is the door that makes a typo in the folder name harmless -- the title
	// search is never asked, so "2 Broken Girls [tmdbid-39340]" resolves to the right
	// series even though /search/multi answers zero for the misspelled name.
	if res, ok := r.m.tentarImportarSeriePorID(ctx, folderInfo, r.langsPermitidos(ctx)); ok {
		return res
	}
	// The catalog by name. ONE candidate: reuse it (unchanged). TWO OR MORE: the folder and
	// the catalog together do not name the show, so the provider is not asked either -- it
	// would only add a third guess -- and the folder goes to review with both candidates
	// named (ADR-0053).
	switch candidatas := acharSeriesResolvidasPorTitulo(ctx, q, serieNome, folderInfo.Year); len(candidatas) {
	case 1:
		id := candidatas[0].ID
		return serieResolvida{serieID: id, index: r.m.carregarIndex(ctx, id), conf: confSerieEp}
	case 0:
		// nothing in the catalog: the provider search below is the next door
	default:
		log.Printf("scanner: a pasta %q casa com %d series do catalogo pelo nome %q -- empate sem evidencia, vai para revisao",
			serieFolder, len(candidatas), serieNome)
		id := r.acharOuCriarDraftSerie(ctx, serieNome)
		r.registrarFindingDeTituloAmbiguo(ctx, id, serieFolder, candidatas)
		return serieResolvida{serieID: id, conf: confRevisaoSerie, emRevisao: true}
	}

	alvo := enrich.AlvoSerie{Nome: serieNome, Ano: folderInfo.Year, Arquivos: r.arquivosNaSerie(serieFolder)}
	if res, ok := r.m.tentarImportarSerie(ctx, alvo, r.langsPermitidos(ctx), r.preferredLangDaFonte()); ok {
		return res
	}

	// The name found nothing anywhere. The item goes to review as before; the "did you mean
	// this?" hint is computed LATER, when the owner opens the item (server side), so a scan
	// with hundreds of drafts never fires the cheaper-variant queries in a burst.
	return serieResolvida{serieID: r.acharOuCriarDraftSerie(ctx, serieNome), conf: confRevisaoSerie, emRevisao: true}
}

// tentarImportarSerie tries the auto-import of a series by NAME: extracted from
// resolverSerieMiss so it can be reused by the reconciliation of draft series
// (reconciliar.go), which needs the SAME import attempt outside the context of a
// scanRun. ok=false on any degradation/failure -- no SerieImporter configured,
// an empty name, or the import failed (ambiguous/not found/network error) -- with
// the SAME 3 logs as always. Success: it fires the optional automatic
// materialization (best-effort, it never aborts the resolution) and returns the
// serieResolvida already with the episode index loaded.
func (m *Manager) tentarImportarSerie(ctx context.Context, alvo enrich.AlvoSerie, langs []string, preferredLang string) (serieResolvida, bool) {
	serieNome := alvo.Nome
	if m.serieImporter == nil || serieNome == "" {
		return serieResolvida{}, false
	}
	id, err := m.serieImporter.ImportarSeriePorNome(ctx, alvo, langs, preferredLang)
	if err != nil {
		if errors.Is(err, enrich.ErrSerieIdentidadeIncompativel) {
			log.Printf("scanner: série %q -- a entrada do provider não comporta a pasta (%v) — vai para revisão", serieNome, err)
		} else if errors.Is(err, enrich.ErrSerieAmbigua) {
			log.Printf("scanner: série %q ambígua no provider — vai para revisão", serieNome)
		} else if errors.Is(err, enrich.ErrSerieNaoEncontrada) {
			log.Printf("scanner: série %q não encontrada no provider — vai para revisão", serieNome)
		} else {
			log.Printf("scanner: auto-import da série %q falhou (%v) — vai para revisão", serieNome, err)
		}
		return serieResolvida{}, false
	}
	// Optional automatic materialization (0089): best-effort, it never aborts the
	// resolution -- the series was already imported successfully.
	if m.materializador != nil {
		if merr := m.materializador.MaterializarSeAutoDownloadLigado(ctx, id); merr != nil {
			log.Printf("scanner: materialização automática da série %q falhou (%v)", serieNome, merr)
		}
	}
	return serieResolvida{serieID: id, index: m.carregarIndex(ctx, id), conf: confSerieEp}, true
}

// tentarImportarSeriePorID resolves the series BY the id the folder names, asked of the
// importer directly -- no title search at all (a misspelled folder name is invisible to
// it). It returns ok=false whenever there is nothing to do or the import failed, so the
// caller keeps the normal chain (catalog by title, then import by name, then draft).
//
// The confidence is confIDExterno: the identity came from an id the owner wrote, the same
// trust as an id already present in the catalog.
func (m *Manager) tentarImportarSeriePorID(ctx context.Context, folderInfo naming.Info, langs []string) (serieResolvida, bool) {
	fonte, idExterno, ok := referenciaDaPasta(folderInfo)
	if !ok || m.serieImporter == nil {
		return serieResolvida{}, false
	}
	id, err := m.serieImporter.ImportarSeriePorID(ctx, fonte, idExterno, langs)
	if err != nil {
		log.Printf("scanner: import da série por id (%s:%s) falhou (%v) — segue pelo nome", fonte, idExterno, err)
		return serieResolvida{}, false
	}
	// Optional automatic materialization (0089): best-effort, same as the import by name.
	if m.materializador != nil {
		if merr := m.materializador.MaterializarSeAutoDownloadLigado(ctx, id); merr != nil {
			log.Printf("scanner: materialização automática da série %s:%s falhou (%v)", fonte, idExterno, merr)
		}
	}
	return serieResolvida{serieID: id, index: m.carregarIndex(ctx, id), conf: confIDExterno}, true
}

// langsPermitidos returns the allowed languages (settings) for the auto-import, or
// nil when the scanner runs without that source (the provider falls back to the
// default language).
func (r *scanRun) langsPermitidos(ctx context.Context) []string {
	if r.m.idiomas == nil {
		return nil
	}
	return r.m.idiomas(ctx)
}

// preferredLangDaFonte returns the preferred language of the library_source that
// triggered this scan, or "" when the source has no defined preference -- in that
// case the SerieImporter falls back to the global language
// (langsPermitidos/Manager.idiomas), the same behavior as before.
func (r *scanRun) preferredLangDaFonte() string {
	if r.source.PreferredLanguage == nil {
		return ""
	}
	return *r.source.PreferredLanguage
}

// acharSeriePorIDExterno looks the series up by the id embedded in the folder name
// (tmdb has priority over imdb), FILTERING type='tv' — a numeric id equal to that
// of a movie must not match the series.
// acharSeriePorIDExterno looks the series up by the id embedded in the folder name
// (tmdb has priority over imdb), TYPE-SCOPED to 'tv': the external id is only unique
// within a type, and a numeric tmdb id equal to that of a movie or an episode must not
// match the series.
func acharSeriePorIDExterno(ctx context.Context, q *sqlcgen.Queries, info naming.Info) (string, bool) {
	if info.TMDBID != "" {
		e, err := q.ObterEntityPorTmdbTipo(ctx, sqlcgen.ObterEntityPorTmdbTipoParams{
			ExternalIDTmdb: nsOpt(info.TMDBID), Type: tipoSerieTV,
		})
		if err == nil {
			return e.ID, true
		}
	}
	if info.TVDBID != "" {
		e, err := q.ObterEntityPorTvdbTipo(ctx, sqlcgen.ObterEntityPorTvdbTipoParams{
			ExternalIDTvdb: nsOpt(info.TVDBID), Type: tipoSerieTV,
		})
		if err == nil {
			return e.ID, true
		}
	}
	if info.IMDBID != "" {
		e, err := q.ObterEntityPorImdbTipo(ctx, sqlcgen.ObterEntityPorImdbTipoParams{
			ExternalIDImdb: nsOpt(info.IMDBID), Type: tipoSerieTV,
		})
		if err == nil {
			return e.ID, true
		}
	}
	return "", false
}

// referenciaDaPasta returns the id the FOLDER NAMES, in priority order: tmdb, tvdb, imdb.
// TMDb comes first because it is the source the import goes through (the tree of a TVDB
// id is crossed to TMDb anyway), so the id the user pastes most is also the cheapest.
func referenciaDaPasta(info naming.Info) (fonte, id string, ok bool) {
	switch {
	case info.TMDBID != "":
		return "tmdb", info.TMDBID, true
	case info.TVDBID != "":
		return "tvdb", info.TVDBID, true
	case info.IMDBID != "":
		return "imdb", info.IMDBID, true
	}
	return "", "", false
}

// acharDraftSeriePorTitulo looks the DRAFT series up in the catalog by the pair (type='tv',
// title). Used EXCLUSIVELY by acharOuCriarDraftSerie (find-or-create of the review draft),
// which needs to keep finding the SAME draft already created so as not to duplicate it on
// every scan — so there is deliberately NO year filter here: a draft has no identity, hence no
// year to contradict.
//
// It does filter by STATUS, and that is the fix of issue #155: the resolution path
// (acharSerieResolvidaPorTitulo) is not the only door that answers by title, and this one used
// to hand back a catalogued series as if it were the anchor of an unresolved folder.
func acharDraftSeriePorTitulo(ctx context.Context, q *sqlcgen.Queries, nome string) (string, bool) {
	if nome == "" {
		return "", false
	}
	es, err := q.ListarEntitiesPorTituloTipo(ctx, sqlcgen.ListarEntitiesPorTituloTipoParams{Type: tipoSerieTV, Title: nome})
	if err != nil {
		return "", false
	}
	for _, e := range es {
		if e.Status == "draft" {
			return e.ID, true
		}
	}
	return "", false
}

// acharSeriesResolvidasPorTitulo returns EVERY resolved series that the folder can be
// attached to without contradicting the year (the year is an invariant of the attach,
// ADR-0051). Drafts are never here: a draft has no identity to compare against.
//
// It returns the WHOLE list, and not the first row, because the number of candidates is
// itself evidence (ADR-0053): when two catalogued series answer to the same name and the
// folder does not separate them, there is no answer -- the caller sends the folder to
// review instead of taking the row that the query happened to put first.
func acharSeriesResolvidasPorTitulo(ctx context.Context, q *sqlcgen.Queries, nome string, anoDaPasta int) []sqlcgen.Entity {
	if nome == "" {
		return nil
	}
	es, err := q.ListarEntitiesPorTituloTipo(ctx, sqlcgen.ListarEntitiesPorTituloTipoParams{Type: tipoSerieTV, Title: nome})
	if err != nil {
		return nil
	}
	compativeis := make([]sqlcgen.Entity, 0, len(es))
	for _, e := range es {
		if e.Status == "draft" {
			continue
		}
		if anoDaPasta > 0 {
			anoDaEntidade := matching.AnoDeReleaseDate(e.ReleaseDate.String)
			if anoDaEntidade > 0 && !anoCompativel(anoDaEntidade, anoDaPasta) {
				log.Printf("scanner: a pasta declara %d e a serie %q do catalogo e de %d -- nao reutiliza pelo titulo, vai buscar de novo",
					anoDaPasta, e.Title, anoDaEntidade)
				continue
			}
		}
		compativeis = append(compativeis, e)
	}
	return compativeis
}

// acharSerieResolvidaPorTitulo is the by-name shortcut with a single answer: it returns the
// series ONLY when exactly one candidate survives the year gate. A tie is not an answer --
// two catalogued series answer to the folder's name and nothing in the folder says which one
// (ADR-0053), so the shortcut refuses and the caller decides with the whole list.
//
// THE YEAR IS AN INVARIANT OF THE ATTACH (issue #155). This shortcut reuses a cataloged
// series by NAME alone, without asking any provider -- and it used to do that even when the
// folder stated a year the entity contradicts. Measured in production: folder
// `Series Infantis/A Família Addams (1992)` was attached to the 1964 series, and every one of
// its 21 files carries match_confidence = 100. A folder whose year differs from the entity's
// by more than matching.ToleranciaAnoSerie (the same slack the scoring uses) is NOT reused.
func acharSerieResolvidaPorTitulo(ctx context.Context, q *sqlcgen.Queries, nome string, anoDaPasta int) (string, bool) {
	candidatas := acharSeriesResolvidasPorTitulo(ctx, q, nome, anoDaPasta)
	if len(candidatas) != 1 {
		return "", false
	}
	return candidatas[0].ID, true
}

// anoCompativel is the year invariant of the attach (issue #155): two years agree when they
// differ by no more than the slack the SCORING already uses (matching.ToleranciaAnoSerie).
// One rule, one source -- the guard must not be stricter nor looser than the scorer.
func anoCompativel(anoDaEntidade, anoDaPasta int) bool {
	diferenca := anoDaEntidade - anoDaPasta
	return diferenca <= matching.ToleranciaAnoSerie && diferenca >= -matching.ToleranciaAnoSerie
}

// acharOuCriarDraftSerie is the review FALLBACK: it reuses (find) the DRAFT series by title
// or creates an entity type='tv' status='draft' (unidentified, visible in the review/orphan
// queue — 0018). It is the NOT NULL anchor of the media_file when the series could not be
// resolved; it is NOT a "ghost" series with invented episodes. "" only when not even that
// could be created (the writer then skips the file).
//
// ONLY A DRAFT is reused (issue #155). It used to accept a RESOLVED series with the same title,
// and that is how a folder whose identity could not be resolved still fed a catalogued series:
// folder `Series Infantis/A Família Addams (1992)` failed the title shortcut (contradicting
// year) and then anchored its 21 files on the 1964 series through this very function. A draft
// has no identity at all, so it can never contradict a folder; a resolved series is not a
// draft anchor by definition.
func (r *scanRun) acharOuCriarDraftSerie(ctx context.Context, nome string) string {
	if id, ok := acharDraftSeriePorTitulo(ctx, sqlcgen.New(r.m.db.Read), nome); ok {
		return id
	}
	titulo := nome
	if titulo == "" {
		titulo = "Série não identificada"
	}
	q := sqlcgen.New(r.m.db.Write)
	id := r.m.novoID()
	if _, err := q.CriarEntity(ctx, sqlcgen.CriarEntityParams{ID: id, Type: tipoSerieTV, Title: titulo}); err != nil {
		log.Printf("scanner: falha ao criar série rascunho %q: %v", titulo, err)
		return ""
	}
	if _, err := q.AtualizarEntity(ctx, sqlcgen.AtualizarEntityParams{
		ID: id, Type: tipoSerieTV, Title: titulo, Status: "draft",
	}); err != nil {
		log.Printf("scanner: falha ao rebaixar série rascunho %q para draft: %v", titulo, err)
	}
	return id
}

// carregarIndex assembles the number→episode_id index of a series, reading the
// series (for the orderings) and each episode (numbering + absolute_number in the
// extension_data). It is the SINGLE read per series of the scan; the in-memory
// matching (internal/tvmatch) comes after, without SQL. A Manager method (not
// scanRun) so it can be reused outside a scan (reconciliar.go,
// tentarImportarSerie) -- it uses no scanRun-specific state.
func (m *Manager) carregarIndex(ctx context.Context, serieID string) *tvmatch.Index {
	q := sqlcgen.New(m.db.Read)
	idx := tvmatch.NovoIndex()

	serie, err := q.ObterEntity(ctx, serieID)
	if err != nil {
		log.Printf("scanner: série %s ilegível ao montar índice: %v", serieID, err)
		return idx
	}
	idx.PreencherOrdenacoes(extrairTVNS(serie.ExtensionDataJson))
	// The owner order lives in the OVERRIDE layer (ADR-0033): a re-enrich rewrites
	// extension_data, the owner's numbering must survive it.
	if ov, err := q.ObterMediaOverride(ctx, serieID); err == nil {
		idx.AplicarOrdemDoDono(tvext.OrdemDoDonoDoOverride(ov.OverrideJson))
	}

	temps, err := q.ListarRelacoesFilhas(ctx, serieID)
	if err != nil {
		log.Printf("scanner: temporadas da série %s ilegíveis: %v", serieID, err)
		return idx
	}
	for _, t := range temps {
		if t.Kind != kindRelTemporada {
			continue
		}
		m.indexarTemporada(ctx, q, idx, t.ChildID)
	}
	return idx
}

// indexarTemporada walks the episodes of ONE season and inserts them into the
// index. An unreadable season is skipped (it degrades without taking down the rest
// of the index).
func (m *Manager) indexarTemporada(ctx context.Context, q *sqlcgen.Queries, idx *tvmatch.Index, tempID string) {
	eps, err := q.ListarRelacoesFilhas(ctx, tempID)
	if err != nil {
		return
	}
	for _, e := range eps {
		if e.Kind != kindVinculoEpisodio {
			continue
		}
		m.indexarEpisodio(ctx, q, idx, e.ChildID)
	}
}

// indexarEpisodio reads the extension_data of an episode and delegates the in-memory
// assembly (numbering + absolute_number) to internal/tvmatch. An unreadable episode
// is skipped.
func (m *Manager) indexarEpisodio(ctx context.Context, q *sqlcgen.Queries, idx *tvmatch.Index, epID string) {
	ent, err := q.ObterEntity(ctx, epID)
	if err != nil {
		return
	}
	// The title goes into the index: it is the only evidence the FILE carries about which
	// episode an absolute number points at (#105).
	idx.IndexarEpisodioComTitulo(epID, ent.Title, extrairTVNS(ent.ExtensionDataJson))
}

// gravarArquivoSerie persists the series file: the media_file points to the SERIES
// (the work), and the per-episode links live in the N:M junction. Idempotent: dedup
// by content_hash (rename/move) and a clean re-scan of the links by kind before
// recreating — the ids re-projected in the current scan, never numbers. Without a
// matched episode, the media_file enters with review confidence (it shows up as
// pending in the queue).
func (r *scanRun) gravarArquivoSerie(ctx context.Context, q *sqlcgen.Queries, f fileFacts) error {
	if f.serieID == "" {
		log.Printf("scanner: pulando %q: série não resolvível e sem rascunho", f.path)
		return nil
	}

	// The external tree did not have the episode, but the file declares the
	// numbering: it creates the provisional one and continues as a normal link.
	if len(f.episodeIDs) == 0 && f.prov != nil {
		ids, perr := r.acharOuCriarProvisorios(ctx, q, f.serieID, *f.prov)
		if perr != nil {
			log.Printf("scanner: falha ao criar o episódio provisório de %q (fica em revisão): %v", f.path, perr)
		} else {
			f.episodeIDs = ids
		}
	}

	matchConf := float64(confRevisaoSerie)
	if len(f.episodeIDs) > 0 {
		matchConf = f.serieConf
	}

	mediaFileID, err := r.upsertMediaFileSerie(ctx, q, f, matchConf)
	if err != nil {
		return err
	}

	// Clean re-scan of the episode links of this file (it does not touch other
	// kinds) and recreation from the ids matched now — the ADR-0021 anchor.
	if err := q.RemoverVinculosDoArquivoPorKind(ctx, sqlcgen.RemoverVinculosDoArquivoPorKindParams{
		MediaFileID: mediaFileID,
		Kind:        kindVinculoEpisodio,
	}); err != nil {
		return err
	}
	for i, epID := range f.episodeIDs {
		if err := q.CriarVinculoEntidade(ctx, sqlcgen.CriarVinculoEntidadeParams{
			MediaFileID: mediaFileID,
			EntityID:    epID,
			Kind:        kindVinculoEpisodio,
			Ordinal:     int64(i),
		}); err != nil {
			return err
		}
	}
	return nil
}

// upsertMediaFileSerie creates the media_file row of a series file, or finds it
// again and updates it. It returns the media_file id for the episode links.
//
// The lookup order is PATH first, then content_hash, and the order carries the
// whole point (issue #139): media_file.path is UNIQUE and the disk is the only
// authority over what lives at a path. Asking the path first answers every state
// a re-scan can find, and leaves no branch that blindly INSERTs over a path that
// is already taken:
//
//	path known, same hash     the file did not change
//	path known, other hash    the content was replaced in place (reencode, a
//	                          swapped file, a rename that landed here); the row is
//	                          updated in place, keeping id and entity_id
//	path unknown, hash known  rename/move: the row follows the file
//	neither                   new file: INSERT
//
// Before, it looked up ONLY by content_hash. With a stale hash, the hash lookup
// missed and the INSERT hit SQLITE_CONSTRAINT_UNIQUE (2067) on the occupied
// path, and that error took the whole library scan down. The movie flow
// (match.go) and the music flow (musica.go) always had the path fallback; the
// series flow is the only one that writes several files per entity, so it is the
// most exposed to renames and in-place replacements.
func (r *scanRun) upsertMediaFileSerie(ctx context.Context, q *sqlcgen.Queries, f fileFacts, matchConf float64) (string, error) {
	hash := nsOpt(f.hash)

	// 1. The path is the identity of the row.
	porPath, err := q.ObterMediaFilePorPath(ctx, f.path)
	switch {
	case err == nil:
		if porPath.ContentHash == hash {
			_, uerr := q.AtualizarMediaFileVisto(ctx, sqlcgen.AtualizarMediaFileVistoParams{
				Path:            f.path,
				Size:            niInt(f.size),
				Mtime:           nsOpt(f.mtime),
				LastSeen:        nsOpt(r.scanTS),
				LibrarySourceID: nsOpt(r.source.ID),
				ID:              porPath.ID,
			})
			return porPath.ID, uerr
		}
		// `edition`/`part_no` are preserved: the series flow never sets them
		// (they come from the naming of the movie file), so erasing them here
		// would destroy data the owner may have written.
		_, uerr := q.AtualizarMediaFileConteudoMudou(ctx, sqlcgen.AtualizarMediaFileConteudoMudouParams{
			ContentHash:     hash,
			Size:            niInt(f.size),
			Mtime:           nsOpt(f.mtime),
			Edition:         porPath.Edition,
			PartNo:          porPath.PartNo,
			MatchConfidence: nfFloat(matchConf),
			MediainfoJson:   nsBytes(f.mediainfo),
			LastSeen:        nsOpt(r.scanTS),
			LibrarySourceID: nsOpt(r.source.ID),
			ID:              porPath.ID,
		})
		return porPath.ID, uerr
	case !errors.Is(err, sql.ErrNoRows):
		return "", err
	}

	// 2. The same content under another path is a rename/move: the row follows it.
	existente, err := q.ObterMediaFilePorContentHash(ctx, hash)
	if err == nil {
		_, uerr := q.AtualizarMediaFileVisto(ctx, sqlcgen.AtualizarMediaFileVistoParams{
			Path:            f.path,
			Size:            niInt(f.size),
			Mtime:           nsOpt(f.mtime),
			LastSeen:        nsOpt(r.scanTS),
			LibrarySourceID: nsOpt(r.source.ID),
			ID:              existente.ID,
		})
		return existente.ID, uerr
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}

	// 3. Neither the path nor the content is known: a new file.
	id := r.m.novoID()
	_, cerr := q.CriarMediaFile(ctx, sqlcgen.CriarMediaFileParams{
		ID:              id,
		EntityID:        f.serieID,
		Path:            f.path,
		ContentHash:     nsOpt(f.hash),
		Size:            niInt(f.size),
		Mtime:           nsOpt(f.mtime),
		MatchConfidence: nfFloat(matchConf),
		MediainfoJson:   nsBytes(f.mediainfo),
		State:           "present",
		LastSeen:        nsOpt(r.scanTS),
		LibrarySourceID: nsOpt(r.source.ID),
	})
	return id, cerr
}

// extrairTVNS extracts the object of the core.tv@1 namespace from the
// extension_data. nil when absent/unreadable (the caller degrades — a series/episode
// without numbering is not indexed). It delegates to the single parser of tvext (the
// same namespace→object envelope reused by the server); kept as a local name for the
// clarity of the scanner callers.
func extrairTVNS(raw sql.NullString) map[string]any {
	return tvext.Namespace(raw, nsTV)
}

// provisorioEpisodio is the numbering that the FILE declares and the external tree
// does not have: season + numbers read from the name, or only the season of the
// folder when the name does not carry SxxEyy. titulo is the file name without
// extension, used as the title of the provisional episode.
type provisorioEpisodio struct {
	season  int
	numeros []int
	titulo  string
	arquivo string // file name without extension: dedup key when there is no number
}

// episodioPelaPasta is the fallback both Kodi and Jellyfin accept: a file named
// only by its episode number ("01 - O Doutor Fanático.mkv", "Episódio 16 - O Trem
// do Terror.mkv", "14.mkv") inside a season folder takes the SEASON from the
// folder. Without a season folder there is nothing reliable to anchor it on, so it
// stays unrecognized and goes to review.
func episodioPelaPasta(path, base string) (naming.EpisodeInfo, bool) {
	season, ok := naming.NumeroDaPastaTemporada(filepath.Base(filepath.Dir(path)))
	if !ok {
		return naming.EpisodeInfo{}, false
	}
	n, ok := naming.NumeroEpisodioInicial(base)
	if !ok {
		return naming.EpisodeInfo{}, false
	}
	return naming.EpisodeInfo{Season: season, Episodes: []int{n}}, true
}

// temporadaDaPasta returns the season the FOLDER declares, or 0 when the folder is not a
// season one. It is the hint an absolute number needs: the number alone has no season.
func temporadaDaPasta(path string) int {
	n, ok := naming.NumeroDaPastaTemporada(filepath.Base(filepath.Dir(path)))
	if !ok {
		return 0
	}
	return n
}

// provisorioDe assembles the provisional one from the parse of the file name or,
// without SxxEyy, from the season folder it lives in. It returns nil when there is
// no reliable season (a file loose at the root, a folder that is not a season one).
func provisorioDe(path, base string) *provisorioEpisodio {
	if ep, ok := naming.ParseEpisode(base); ok && len(ep.Episodes) > 0 && !ep.IsAbsolute {
		return &provisorioEpisodio{season: ep.Season, numeros: ep.Episodes, titulo: tituloDoArquivo(base), arquivo: base}
	}
	if n, ok := naming.NumeroDaPastaTemporada(filepath.Base(filepath.Dir(path))); ok {
		// A SPECIALS folder (season 0) declares by itself that the material IS special:
		// the extra-word filter would drop exactly the items the folder exists for --
		// commercials, bumpers, interviews recorded by hand -- and those are the ones the
		// owner wants listed under the series to match by hand. Inside a real season the
		// filter stays: a "featurette bonus.mkv" is not an episode.
		if n == 0 {
			return &provisorioEpisodio{season: 0, titulo: tituloDoArquivo(base), arquivo: base}
		}
		if pareceExtra(base) {
			// Extras (featurette, sample, trailer...) live in the season folders and
			// are not episodes: they only become provisional when the name states the
			// number.
			return nil
		}
		return &provisorioEpisodio{season: n, titulo: tituloDoArquivo(base), arquivo: base}
	}
	// No season folder: a loose file only becomes provisional when the name states the
	// numbering (handled above), never from an extra word.
	return nil
}

// tituloDoArquivo cleans the file name so it can serve as the title of the
// provisional episode (it removes technical tokens such as resolution and source).
// The episode number, when it exists, enters the title through the caller
// ("Episódio N"), the same pattern the enrichment uses when the source gives no
// title — the raw file name stays in media_file.path anyway.
func tituloDoArquivo(base string) string {
	if t := naming.Parse(base).Title; t != "" {
		return t
	}
	return base
}

// pareceExtra tells whether the file name marks extra material inside a season
// folder (a "Season 01/featurette bonus.mkv" must not become a provisional
// episode — that would be a lie about the library). The word list lives in
// localmedia.ExtraWords, ONE list for the whole codebase: the same marks
// decide which file NAMES an entity when it exports its NFO and artwork
// (localmedia.ArquivoMaisAntigo, issue #96), and two lists would drift.
func pareceExtra(base string) bool {
	return localmedia.IsExtraFileName(base)
}

// acharOuCriarProvisorios returns the ids of the provisional episodes for the file:
// one per number read from the name, or a single one without numbering (dedup by
// title inside the season). It creates the season when it does not exist in the
// series either. Idempotent: a re-scan finds what was already created.
func (r *scanRun) acharOuCriarProvisorios(ctx context.Context, q *sqlcgen.Queries, serieID string, prov provisorioEpisodio) ([]string, error) {
	tempID, err := r.acharOuCriarTemporadaProvisoria(ctx, q, serieID, prov.season)
	if err != nil {
		return nil, err
	}
	if len(prov.numeros) == 0 {
		id, err := r.acharOuCriarEpisodioProvisorio(ctx, q, tempID, prov.season, 0, false, prov.titulo, prov.arquivo)
		if err != nil {
			return nil, err
		}
		return []string{id}, nil
	}
	ids := make([]string, 0, len(prov.numeros))
	for _, n := range prov.numeros {
		id, err := r.acharOuCriarEpisodioProvisorio(ctx, q, tempID, prov.season, n, true, fmt.Sprintf("Episódio %d", n), prov.arquivo)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// acharOuCriarTemporadaProvisoria does the find-or-create of the season by
// sort_index inside the series (the same key the enrich uses in
// acharOuCriarTemporada, without a source id).
func (r *scanRun) acharOuCriarTemporadaProvisoria(ctx context.Context, q *sqlcgen.Queries, serieID string, season int) (string, error) {
	rels, err := q.ListarRelacoesFilhas(ctx, serieID)
	if err != nil {
		return "", err
	}
	for _, rel := range rels {
		if rel.Kind == kindRelTemporada && rel.SortIndex.Valid && int(rel.SortIndex.Int64) == season {
			return rel.ChildID, nil
		}
	}
	id := r.m.novoID()
	if _, err := q.CriarEntity(ctx, sqlcgen.CriarEntityParams{
		ID:    id,
		Type:  tipoEntTemporada,
		Title: tituloTemporadaProvisoria(season),
	}); err != nil {
		return "", err
	}
	if _, err := q.CriarEntityRelation(ctx, sqlcgen.CriarEntityRelationParams{
		ID:        r.m.novoID(),
		ParentID:  serieID,
		ChildID:   id,
		Kind:      kindRelTemporada,
		SortIndex: sql.NullInt64{Int64: int64(season), Valid: true},
	}); err != nil {
		return "", err
	}
	return id, nil
}

// acharOuCriarEpisodioProvisorio does the find-or-create of the episode in the
// season: with a number, the key is the sort_index of the relation (the way the
// enrich links); without a number, it is the exact title inside the season. The
// provisional one is born status='draft' and marks the origin in the extension_data,
// so the UI and the reconciliation know that the number came from the file.
func (r *scanRun) acharOuCriarEpisodioProvisorio(ctx context.Context, q *sqlcgen.Queries, tempID string, season, number int, comNumero bool, titulo, arquivo string) (string, error) {
	rels, err := q.ListarRelacoesFilhas(ctx, tempID)
	if err != nil {
		return "", err
	}
	for _, rel := range rels {
		if rel.Kind != kindVinculoEpisodio {
			continue
		}
		if comNumero {
			if rel.SortIndex.Valid && int(rel.SortIndex.Int64) == number {
				r.atualizarTituloDoProvisorio(ctx, q, rel.ChildID, titulo)
				return rel.ChildID, nil
			}
			continue
		}
		// Without a number the key is the FILE NAME stored in the extension_data,
		// not the title: the title is a presentation rule and may change from one
		// version to another (that was what created duplicate provisional episodes
		// in the first round).
		existente, oerr := q.ObterEntity(ctx, rel.ChildID)
		if oerr == nil && arquivoDoProvisorio(existente.ExtensionDataJson.String) == arquivo {
			return rel.ChildID, nil
		}
	}
	id := r.m.novoID()
	if _, err := q.CriarEntity(ctx, sqlcgen.CriarEntityParams{
		ID:                id,
		Type:              tipoEntEpisodio,
		Title:             titulo,
		ExtensionDataJson: nsBytes(extensionProvisorio(season, number, comNumero, arquivo)),
	}); err != nil {
		return "", err
	}
	// CriarEntity does not take a status; the provisional one is born 'draft' in an
	// UPDATE, the same path the music draft track uses (musica.go).
	if _, err := q.AtualizarEntity(ctx, sqlcgen.AtualizarEntityParams{
		ID:                id,
		Type:              tipoEntEpisodio,
		Title:             titulo,
		Status:            statusRascunho,
		ExtensionDataJson: nsBytes(extensionProvisorio(season, number, comNumero, arquivo)),
	}); err != nil {
		return "", err
	}
	if _, err := q.CriarEntityRelation(ctx, sqlcgen.CriarEntityRelationParams{
		ID:        r.m.novoID(),
		ParentID:  tempID,
		ChildID:   id,
		Kind:      kindVinculoEpisodio,
		SortIndex: sql.NullInt64{Int64: int64(number), Valid: true},
	}); err != nil {
		return "", err
	}
	log.Printf("scanner: episódio provisório %q -> S%02dE%02d (a árvore externa não tem esse episódio)", titulo, season, number)
	return id, nil
}

// atualizarTituloDoProvisorio keeps the title of an already created provisional
// episode up to date with the current rule, without touching an episode that came
// from the source (the `provisorio` mark in the extension_data is what distinguishes
// the two). An error is logged and ignored: a stale title cannot take the scan down.
func (r *scanRun) atualizarTituloDoProvisorio(ctx context.Context, q *sqlcgen.Queries, epID, titulo string) {
	ep, err := q.ObterEntity(ctx, epID)
	if err != nil || ep.Title == titulo {
		return
	}
	if !strings.Contains(ep.ExtensionDataJson.String, `"provisorio"`) {
		return
	}
	if _, err := q.AtualizarEntity(ctx, sqlcgen.AtualizarEntityParams{
		ID:                epID,
		Type:              ep.Type,
		Title:             titulo,
		Status:            ep.Status,
		ExtensionDataJson: ep.ExtensionDataJson,
	}); err != nil {
		log.Printf("scanner: falha ao atualizar o título do episódio provisório %q: %v", epID, err)
	}
}

// tituloTemporadaProvisoria names the season created by the scanner with the same
// convention as the enrich ("Especiais" for 0).
func tituloTemporadaProvisoria(season int) string {
	if season == 0 {
		return "Especiais"
	}
	return fmt.Sprintf("Temporada %d", season)
}

// extensionProvisorio assembles the core.tv@1 of the provisional episode: the
// official numbering and the mark that it came from the file, not from the external
// source.
func extensionProvisorio(season, number int, comNumero bool, arquivo string) []byte {
	numero := map[string]any{"season": season}
	if comNumero {
		numero["number"] = number
	}
	doc := map[string]any{
		nsTV: map[string]any{
			"numbering":  map[string]any{"official": numero},
			"provisorio": map[string]any{"origem": "arquivo", "arquivo": arquivo},
		},
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return nil
	}
	return b
}

// arquivoDoProvisorio returns the file name the extension_data records for a provisional
// episode, or "" when it is not one. It DECODES the JSON instead of looking for the raw
// substring: json.Marshal escapes "&" (and "<", ">") as \u0026, so a comparison against the
// literal name never matched a file called "Beavis & Butt-Head ..." -- every re-scan created
// ANOTHER provisional episode of the same file (10 copies of one title measured, 213
// duplicates in production).
func arquivoDoProvisorio(extensao string) string {
	if extensao == "" {
		return ""
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(extensao), &doc); err != nil {
		return ""
	}
	ns, ok := doc[nsTV].(map[string]any)
	if !ok {
		return ""
	}
	prov, ok := ns["provisorio"].(map[string]any)
	if !ok {
		return ""
	}
	arquivo, _ := prov["arquivo"].(string)
	return arquivo
}

// arquivosNaSerie counts the video files under the series folder -- the SIZE EVIDENCE the
// identity check needs (a folder with 26 files cannot be a show with 3 episodes).
//
// Cached per scan: the count is asked once per series even when the folder holds hundreds of
// files, and a failure to read degrades to 0 (no size evidence, never a failed scan). The
// extension filter is the SAME one the scan uses, so the count and the scanned files agree.
func (r *scanRun) arquivosNaSerie(serieFolder string) int {
	if n, ok := r.arquivosPorSerie[serieFolder]; ok {
		return n
	}
	total := 0
	err := filepath.WalkDir(serieFolder, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // a subfolder nobody can read is not a reason to abort the count
		}
		if d.IsDir() {
			return nil
		}
		if extensoesVideo[strings.ToLower(filepath.Ext(d.Name()))] {
			total++
		}
		return nil
	})
	if err != nil {
		log.Printf("scanner: contar arquivos de %q falhou (%v) -- sem evidencia de tamanho para a identidade", serieFolder, err)
		total = 0
	}
	r.arquivosPorSerie[serieFolder] = total
	return total
}
