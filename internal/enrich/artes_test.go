package enrich

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/fake"
)

// fakeArteProvider implements the provider.Provider core as a NO-OP (Nome "fanarttv", like
// the real fanart.tv) PLUS the provider.ArteProvider capability, returning canned artworks. It records
// the ids/type received for the assertions.
type fakeArteProvider struct {
	artes       []provider.Arte
	recebeu     provider.ExternalIDs
	tipo        string
	chamadas    int // counts the BuscarArtes invocations (proves the absence of a double call)
	name        string
	err         error
	unavailable bool
	types       map[string]bool // nil = supports every type
	idsUsable   *bool
}

func (f *fakeArteProvider) Nome() string {
	if f.name != "" {
		return f.name
	}
	return "fanarttv"
}

func (f *fakeArteProvider) SupportsArtworkType(entityType string) bool {
	if f.types == nil {
		return true
	}
	return f.types[entityType]
}

func (f *fakeArteProvider) ArtworkAvailableForType(entityType string) bool {
	return !f.unavailable && f.SupportsArtworkType(entityType)
}

func (f *fakeArteProvider) ArtesDisponiveis() bool { return !f.unavailable }

func (f *fakeArteProvider) ArtworkIDsUsable(context.Context, provider.ExternalIDs, string) bool {
	if f.idsUsable != nil {
		return *f.idsUsable
	}
	return true
}

func (f *fakeArteProvider) Buscar(context.Context, string, string, string) ([]provider.ResultadoExterno, error) {
	return nil, nil
}

func (f *fakeArteProvider) BuscarDetalhe(context.Context, string, string, []string) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (f *fakeArteProvider) MapearDetalhe(json.RawMessage) (map[string]any, error) {
	return map[string]any{}, nil
}

func (f *fakeArteProvider) BuscarArtes(_ context.Context, ids provider.ExternalIDs, tipo string, _ []string) ([]provider.Arte, error) {
	f.chamadas++
	f.recebeu = ids
	f.tipo = tipo
	if f.err != nil {
		return nil, f.err
	}
	return f.artes, nil
}

// lerInventario reads the inventory envelope of fanart.tv (media_external source=fanarttv)
// of an entity and returns the kind->[]ArteInventario map. It fails the test when absent.
func lerInventario(t *testing.T, database *sqlcgen.Queries, entityID string) map[string][]provider.ArteInventario {
	t.Helper()
	row, err := database.ObterMediaExternalPorFonte(context.Background(), sqlcgen.ObterMediaExternalPorFonteParams{
		EntityID: entityID,
		Source:   "fanarttv",
	})
	if err != nil {
		t.Fatalf("inventario fanarttv ausente para %s: %v", entityID, err)
	}
	var env map[string]json.RawMessage
	if err := json.Unmarshal([]byte(row.PayloadJson.String), &env); err != nil {
		t.Fatalf("envelope invalido: %v", err)
	}
	var inv map[string][]provider.ArteInventario
	if err := json.Unmarshal(env[provider.ChaveEnvelopeInventarioArtes], &inv); err != nil {
		t.Fatalf("inventario invalido: %v", err)
	}
	return inv
}

// TestImportarFilmePersisteInventarioSemBaixar: importing a movie with an ArteProvider
// registered persists the inventory as media_external source=fanarttv (envelope by
// kind, with lang/likes), WITHOUT materializing assets of the artworks (no disc/
// logo binary downloaded). The TMDB poster (primary flow) stays as an asset with origin=external.
func TestImportarFilmePersisteInventarioSemBaixar(t *testing.T) {
	database := setupDB(t)
	ctx := context.Background()
	img := servidorImagem(t, "image/jpeg", []byte("POSTER-TMDB"))

	tmdb := &fakeProvider{
		raw:    json.RawMessage(`{"title":"Matrix"}`),
		campos: map[string]any{"title": "Matrix", "poster_url": img.URL + "/p.jpg"},
	}
	arte := &fakeArteProvider{artes: []provider.Arte{
		{Kind: "poster", URL: "https://assets.fanart.tv/p1.jpg", Lang: "en", Likes: 10},
		{Kind: "logo", URL: "https://assets.fanart.tv/l1.png", Lang: "en", Likes: 5},
		{Kind: "disc", URL: "https://assets.fanart.tv/d1.png", Disc: 1, DiscType: "bluray"},
	}}
	svc := New(database, provider.NovaRegistry(tmdb, arte), t.TempDir())

	id, _, err := svc.Importar(ctx, "tmdb", "603", "movie", []string{"en"})
	if err != nil {
		t.Fatalf("Importar: %v", err)
	}

	// the ArteProvider received the external id of the item and the movie type.
	if arte.recebeu.Tmdb != "603" || arte.tipo != "movie" {
		t.Errorf("BuscarArtes recebeu ids=%+v tipo=%q, quero Tmdb=603 tipo=movie", arte.recebeu, arte.tipo)
	}

	r := sqlcgen.New(database.Read)
	inv := lerInventario(t, r, id)
	assertInventarioFilme(t, inv)

	// LAZY: no logo/disc asset downloaded (only the TMDB poster becomes an asset).
	assets, err := r.ListarAssetsPorEntity(ctx, id)
	if err != nil {
		t.Fatalf("ListarAssetsPorEntity: %v", err)
	}
	assertNenhumAssetDeArteLazy(t, assets)
}

// assertInventarioFilme checks the inventory envelope (poster/logo/disc) of the movie.
func assertInventarioFilme(t *testing.T, inv map[string][]provider.ArteInventario) {
	t.Helper()
	if len(inv["poster"]) != 1 || inv["poster"][0].Lang != "en" || inv["poster"][0].Likes != 10 {
		t.Errorf("poster inventario = %+v, quero 1 en likes=10", inv["poster"])
	}
	if len(inv["logo"]) != 1 {
		t.Errorf("logo inventario = %d, quero 1", len(inv["logo"]))
	}
	if d := inv["disc"]; len(d) != 1 || d[0].Disc != 1 || d[0].DiscType != "bluray" {
		t.Errorf("disc inventario = %+v, quero 1 disc=1 bluray", d)
	}
}

// assertNenhumAssetDeArteLazy proves that no lazy artwork (logo/disc/clearart) became a
// materialized asset — only the poster of the primary flow (TMDB) is downloaded.
func assertNenhumAssetDeArteLazy(t *testing.T, assets []sqlcgen.Asset) {
	t.Helper()
	for _, a := range assets {
		if a.Kind == "logo" || a.Kind == "disc" || a.Kind == "clearart" {
			t.Errorf("asset %q materializado, mas o inventario deve ser LAZY", a.Kind)
		}
	}
}

// TestImportarSerieRoteiaArtesDeTemporada: importing a series with an ArteProvider that
// returns season artworks routes each artwork to the TARGET entity: Season empty/"all" -> series;
// Season "1" -> season 1; Season that does not exist -> discarded.
func TestImportarSerieRoteiaArtesDeTemporada(t *testing.T) {
	database := setupDB(t)
	ctx := context.Background()
	img := servidorImagem(t, "image/png", []byte("PNG"))

	arte := &fakeArteProvider{artes: []provider.Arte{
		{Kind: "poster", URL: "https://assets.fanart.tv/tv.jpg", Lang: "en"},     // series
		{Kind: "poster", URL: "https://assets.fanart.tv/all.jpg", Season: "all"}, // series
		{Kind: "poster", URL: "https://assets.fanart.tv/s1.jpg", Season: "1"},    // season 1
		{Kind: "poster", URL: "https://assets.fanart.tv/s99.jpg", Season: "99"},  // missing -> drop
	}}
	svc := New(database, provider.NovaRegistry(fake.New(img.URL), arte), t.TempDir())

	serieID, _, err := svc.Importar(ctx, "tmdb", fake.SerieFixtureID, "tv", []string{"en"})
	if err != nil {
		t.Fatalf("Importar serie: %v", err)
	}
	if arte.tipo != "tv" {
		t.Errorf("BuscarArtes tipo = %q, quero tv", arte.tipo)
	}

	r := sqlcgen.New(database.Read)
	// series: tv.jpg + all.jpg = 2 posters.
	invSerie := lerInventario(t, r, serieID)
	if len(invSerie["poster"]) != 2 {
		t.Errorf("poster da serie = %d, quero 2 (tv + all)", len(invSerie["poster"]))
	}

	// season 1: s1.jpg = 1 poster.
	temp1 := temporadaComSortIndex(t, r, serieID, 1)
	invTemp := lerInventario(t, r, temp1)
	if len(invTemp["poster"]) != 1 || invTemp["poster"][0].Season != "1" {
		t.Errorf("poster da temporada 1 = %+v, quero 1 com season=1", invTemp["poster"])
	}
}

// TestEnriquecerFilmeForaDoImportPersisteInventarioArtes (cause 1): a movie
// enriched through Enriquecer (not Importar -- the auto-match/retroactive/
// Corrigir/Confirmar candidato/POST /entities/{id}/enrich path) now has the fanart.tv
// inventory written, just like the manual import. Repeating the call does not duplicate the
// row (UPSERT by entity_id+source; ObterMediaExternalPorFonte is :one -- it would fail if it
// duplicated).
func TestEnriquecerFilmeForaDoImportPersisteInventarioArtes(t *testing.T) {
	database := setupDB(t)
	ctx := context.Background()
	img := servidorImagem(t, "image/jpeg", []byte("POSTER"))

	w := sqlcgen.New(database.Write)
	if _, err := w.CriarEntity(ctx, sqlcgen.CriarEntityParams{ID: "e1", Type: "movie", Title: "arquivo.mkv"}); err != nil {
		t.Fatalf("CriarEntity: %v", err)
	}

	tmdb := &fakeProvider{
		raw:    json.RawMessage(`{"title":"Matrix"}`),
		campos: map[string]any{"title": "Matrix", "poster_url": img.URL + "/p.jpg"},
	}
	arte := &fakeArteProvider{artes: []provider.Arte{
		{Kind: "poster", URL: "https://assets.fanart.tv/p1.jpg", Lang: "en"},
	}}
	svc := New(database, provider.NovaRegistry(tmdb, arte), t.TempDir())

	for i := 0; i < 2; i++ {
		if err := svc.Enriquecer(ctx, "e1", "tmdb", "603", "movie", []string{"en"}, false); err != nil {
			t.Fatalf("Enriquecer #%d: %v", i, err)
		}
	}

	r := sqlcgen.New(database.Read)
	inv := lerInventario(t, r, "e1") // :one -- it only passes when it did not duplicate
	if len(inv["poster"]) != 1 {
		t.Errorf("poster inventario = %d, quero 1", len(inv["poster"]))
	}
	if arte.recebeu.Tmdb != "603" || arte.tipo != "movie" {
		t.Errorf("BuscarArtes recebeu ids=%+v tipo=%q, quero Tmdb=603 tipo=movie", arte.recebeu, arte.tipo)
	}
}

// TestImportarFilmeNaoDuplicaChamadaDeArtes: the fix reuses the sincronizarArvore parameter
// so as NOT to fire enriquecerArtes from inside enriquecerBase when the
// call comes from importarItemBase (sincronizarArvore=false) -- the one that fires is
// importarItem itself, explicitly, a single time per Importar call (either creating or
// reusing an existing item). Without that guard, importing an ALREADY EXISTING movie
// would call BuscarArtes TWICE (one from the reused enriquecerBase, one from the
// importarItem trigger).
func TestImportarFilmeNaoDuplicaChamadaDeArtes(t *testing.T) {
	database := setupDB(t)
	ctx := context.Background()
	img := servidorImagem(t, "image/png", []byte("PNG"))

	tmdb := &fakeProvider{
		raw:    json.RawMessage(`{"title":"Matrix"}`),
		campos: map[string]any{"title": "Matrix", "poster_url": img.URL + "/p.png"},
	}
	arte := &fakeArteProvider{artes: []provider.Arte{
		{Kind: "poster", URL: "https://assets.fanart.tv/p1.jpg"},
	}}
	svc := New(database, provider.NovaRegistry(tmdb, arte), t.TempDir())

	// #1: create the movie -- BuscarArtes must be called exactly 1 time (not 0, not 2).
	id1, criada1, err := svc.Importar(ctx, "tmdb", "603", "movie", []string{"en"})
	if err != nil || !criada1 {
		t.Fatalf("Importar #1: id=%s criada=%v err=%v", id1, criada1, err)
	}
	if arte.chamadas != 1 {
		t.Errorf("chamadas apos import #1 = %d, quero 1", arte.chamadas)
	}

	// #2: reuse the SAME movie (dedup by external_id_tmdb) -- it goes through the
	// reuse branch of importarItemBase (enriquecerBase with sincronizarArvore=false). Even so
	// it must add only +1 call (made by the explicit trigger of importarItem), not +2.
	id2, criada2, err := svc.Importar(ctx, "tmdb", "603", "movie", []string{"en"})
	if err != nil || criada2 || id2 != id1 {
		t.Fatalf("Importar #2: id=%s criada=%v err=%v, quero reuso de %s", id2, criada2, err, id1)
	}
	if arte.chamadas != 2 {
		t.Errorf("chamadas apos import #2 = %d, quero 2 (1 por chamada de Importar, sem duplicar)", arte.chamadas)
	}
}

// TestEnriquecerArtistaForaDoImportPersisteInventarioArtesEChaveMbid:
// it mirrors TestEnriquecerFilmeForaDoImportPersisteInventarioArtes for the music
// vertical -- a LEGACY artist (without external_ids, created before MusicBrainz existed)
// that gains the identity through Enriquecer (the generic path of auto-match/retroactive/
// "Corrigir"/"Confirmar candidato", never importarArtista/ImportarFaixaPossuida) now
// has the fanart.tv inventory written, just like the tree import. It also proves that the
// identity stays under the "mbid" key (musicext.ChaveExternalIDMbid) -- not under the
// literal source name "musicbrainz" -- which is the key that idsExternosDe/ObterEntityPorMbid
// really read. Repeating the call does not duplicate the inventory (same proof as
// TestEnriquecerFilmeForaDoImportPersisteInventarioArtes, ObterMediaExternalPorFonte is
// :one).
func TestEnriquecerArtistaForaDoImportPersisteInventarioArtesEChaveMbid(t *testing.T) {
	database := setupDB(t)
	ctx := context.Background()

	w := sqlcgen.New(database.Write)
	if _, err := w.CriarEntity(ctx, sqlcgen.CriarEntityParams{ID: "a1", Type: tipoArtista, Title: "Nome Legado"}); err != nil {
		t.Fatalf("CriarEntity: %v", err)
	}

	arte := &fakeArteProvider{artes: []provider.Arte{
		{Kind: "artistthumb", URL: "https://assets.fanart.tv/thumb.jpg"},
	}}
	svc := New(database, provider.NovaRegistry(fakeMusicaProvider{}, arte), t.TempDir())

	for i := 0; i < 2; i++ {
		if err := svc.Enriquecer(ctx, "a1", "musicbrainz", mbidArtistaFixture, tipoArtista, []string{"en"}, false); err != nil {
			t.Fatalf("Enriquecer #%d: %v", i, err)
		}
	}

	if arte.recebeu.Mbid != mbidArtistaFixture || arte.tipo != tipoArtista {
		t.Errorf("BuscarArtes recebeu ids=%+v tipo=%q, quero Mbid=%s tipo=%s", arte.recebeu, arte.tipo, mbidArtistaFixture, tipoArtista)
	}

	r := sqlcgen.New(database.Read)
	inv := lerInventario(t, r, "a1") // :one -- it only passes when it did not duplicate
	if len(inv["artistthumb"]) != 1 {
		t.Errorf("artistthumb inventario = %d, quero 1", len(inv["artistthumb"]))
	}

	ent, err := r.ObterEntity(ctx, "a1")
	if err != nil {
		t.Fatalf("ObterEntity: %v", err)
	}
	var ids map[string]string
	if err := json.Unmarshal([]byte(ent.ExternalIdsJson.String), &ids); err != nil {
		t.Fatalf("external_ids invalido: %v", err)
	}
	if ids["mbid"] != mbidArtistaFixture {
		t.Errorf(`external_ids["mbid"] = %q, quero %q`, ids["mbid"], mbidArtistaFixture)
	}
	if _, ok := ids["musicbrainz"]; ok {
		t.Errorf(`external_ids nao deveria ter a chave "musicbrainz" (so "mbid")`)
	}
}

// temporadaComSortIndex finds the id of the season entity with the given sort_index under the series.
func temporadaComSortIndex(t *testing.T, r *sqlcgen.Queries, serieID string, idx int) string {
	t.Helper()
	rels, err := r.ListarRelacoesFilhas(context.Background(), serieID)
	if err != nil {
		t.Fatalf("ListarRelacoesFilhas: %v", err)
	}
	for _, rel := range rels {
		if rel.Kind == relacaoTemporada && rel.SortIndex.Valid && int(rel.SortIndex.Int64) == idx {
			return rel.ChildID
		}
	}
	t.Fatalf("temporada sort_index=%d nao encontrada", idx)
	return ""
}

// TestArtworkRefreshStatusMarking covers the status contract after a real
// artwork attempt: found, empty, error, and the unmarked cases (no external ids,
// no active provider for the type).
func TestArtworkRefreshStatusMarking(t *testing.T) {
	cases := []struct {
		name       string
		artworks   []provider.Arte
		err        error
		types      map[string]bool
		noIDs      bool
		wantStatus string
	}{
		{name: "found", artworks: []provider.Arte{{Kind: "poster", URL: "https://x/p.jpg"}}, wantStatus: ArtworkStatusFound},
		{name: "empty", wantStatus: ArtworkStatusEmpty},
		{name: "error", err: errors.New("source error"), wantStatus: ArtworkStatusError},
		{name: "no provider for type", artworks: []provider.Arte{{Kind: "poster", URL: "https://x/p.jpg"}}, types: map[string]bool{"tv": true}, wantStatus: ""},
		{name: "no external ids", artworks: []provider.Arte{{Kind: "poster", URL: "https://x/p.jpg"}}, noIDs: true, wantStatus: ""},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database := setupDB(t)
			ctx := context.Background()
			prov := &fakeArteProvider{artes: tc.artworks, err: tc.err, types: tc.types}
			svc := New(database, provider.NovaRegistry(prov), t.TempDir())
			id := "e" + strconv.Itoa(i) + "-" + tc.name
			params := sqlcgen.CriarEntityParams{ID: id, Type: "movie", Title: "Movie"}
			if !tc.noIDs {
				params.ExternalIdsJson = nsValid(`{"tmdb":"603"}`)
			}
			if _, err := enrichWriteQueries(database).CriarEntity(ctx, params); err != nil {
				t.Fatalf("CriarEntity: %v", err)
			}
			res := svc.RefreshArtworkInventory(ctx, id, "movie", nil)
			if tc.wantStatus == "" {
				if res.Attempted {
					t.Errorf("Attempted = true, want false")
				}
				if prov.chamadas != 0 {
					t.Errorf("provider called %d times, want 0", prov.chamadas)
				}
			} else if !res.Attempted || res.Status != tc.wantStatus {
				t.Fatalf("result = %+v, want attempted %q", res, tc.wantStatus)
			}
			ent, err := enrichWriteQueries(database).ObterEntity(ctx, id)
			if err != nil {
				t.Fatalf("ObterEntity: %v", err)
			}
			if tc.wantStatus == "" {
				if ent.ArtworkCheckedAt.Valid || ent.ArtworkStatus.Valid {
					t.Errorf("unmarked case got checked=%v status=%v", ent.ArtworkCheckedAt, ent.ArtworkStatus)
				}
				return
			}
			if !ent.ArtworkCheckedAt.Valid || ent.ArtworkStatus.String != tc.wantStatus {
				t.Errorf("status=%v checked=%v, want %q + checked", ent.ArtworkStatus, ent.ArtworkCheckedAt, tc.wantStatus)
			}
		})
	}
}

func enrichWriteQueries(database *db.DB) *sqlcgen.Queries { return sqlcgen.New(database.Write) }

// TestArtworkRefreshSkipsProviderWithoutUsableIDs proves the provider contract:
// when the provider needs an external id the entity does not have (for example a
// tv entity without tvdb), it is not called; artwork_checked_at is recorded while
// artwork_status stays NULL so the entity is not falsely empty and is not due on
// every sweep.
func TestArtworkRefreshSkipsProviderWithoutUsableIDs(t *testing.T) {
	database := setupDB(t)
	ctx := context.Background()
	noIDs := false
	prov := &fakeArteProvider{artes: []provider.Arte{{Kind: "poster", URL: "https://x/p.jpg"}}, idsUsable: &noIDs}
	svc := New(database, provider.NovaRegistry(prov), t.TempDir())
	if _, err := enrichWriteQueries(database).CriarEntity(ctx, sqlcgen.CriarEntityParams{
		ID: "tv-no-tvdb", Type: "tv", Title: "Serie", ExternalIdsJson: nsValid(`{"tmdb":"3370"}`),
	}); err != nil {
		t.Fatalf("CriarEntity: %v", err)
	}
	res := svc.RefreshArtworkInventory(ctx, "tv-no-tvdb", "tv", nil)
	if res.Attempted {
		t.Errorf("Attempted = true, want false when provider has no usable id")
	}
	if prov.chamadas != 0 {
		t.Errorf("provider called %d times, want 0", prov.chamadas)
	}
	ent, err := enrichWriteQueries(database).ObterEntity(ctx, "tv-no-tvdb")
	if err != nil {
		t.Fatalf("ObterEntity: %v", err)
	}
	if !ent.ArtworkCheckedAt.Valid {
		t.Error("skipped artwork evaluation should record artwork_checked_at")
	}
	if ent.ArtworkStatus.Valid {
		t.Errorf("skipped artwork status = %v, want NULL (never false empty)", ent.ArtworkStatus)
	}
}

// TestArtworkRefreshFiltersProvidersByTypeAndAvailability proves that only
// providers that support the entity type and are available are called.
func TestArtworkRefreshFiltersProvidersByTypeAndAvailability(t *testing.T) {
	database := setupDB(t)
	ctx := context.Background()
	movieOnly := &fakeArteProvider{name: "movie-source", types: map[string]bool{"movie": true}, artes: []provider.Arte{{Kind: "poster", URL: "https://x/p.jpg"}}}
	tvOnly := &fakeArteProvider{name: "tv-source", types: map[string]bool{"tv": true}}
	unavailable := &fakeArteProvider{name: "unavailable-source", unavailable: true}
	svc := New(database, provider.NovaRegistry(movieOnly, tvOnly, unavailable), t.TempDir())
	if _, err := enrichWriteQueries(database).CriarEntity(ctx, sqlcgen.CriarEntityParams{
		ID: "m1", Type: "movie", Title: "Movie", ExternalIdsJson: nsValid(`{"tmdb":"603"}`),
	}); err != nil {
		t.Fatalf("CriarEntity: %v", err)
	}
	res := svc.RefreshArtworkInventory(ctx, "m1", "movie", nil)
	if !res.Attempted || res.Status != ArtworkStatusFound {
		t.Fatalf("result = %+v, want found", res)
	}
	if movieOnly.chamadas != 1 {
		t.Errorf("movie provider calls = %d, want 1", movieOnly.chamadas)
	}
	if tvOnly.chamadas != 0 {
		t.Errorf("tv provider calls = %d, want 0 for a movie", tvOnly.chamadas)
	}
	if unavailable.chamadas != 0 {
		t.Errorf("unavailable provider calls = %d, want 0", unavailable.chamadas)
	}
	if !svc.HasActiveArtworkProvider("movie") || svc.HasActiveArtworkProvider("album") {
		t.Errorf("active provider filtering wrong: movie=%v album=%v",
			svc.HasActiveArtworkProvider("movie"), svc.HasActiveArtworkProvider("album"))
	}
}
