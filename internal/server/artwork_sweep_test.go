package server

// Tests of the dedicated artwork sweep (ADR-0064): the server refresh path
// marks artwork_checked_at/artwork_status independently from the metadata
// match attempts, filters providers by their artwork type capability, and the
// due query only visits entities whose artwork check is due.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
)

// artworkProviderFake is a configurable artwork provider for the sweep tests.
type artworkProviderFake struct {
	name           string
	supportedTypes map[string]bool // nil = every type
	unavailable    bool
	artworks       []provider.Arte
	artworksByID   map[string][]provider.Arte
	err            error
	errorsByID     map[string]error
	calls          int
	lastType       string
}

func (f *artworkProviderFake) Nome() string {
	if f.name == "" {
		return "fanarttv"
	}
	return f.name
}

func (f *artworkProviderFake) Buscar(context.Context, string, string, string) ([]provider.ResultadoExterno, error) {
	return nil, nil
}

func (f *artworkProviderFake) BuscarDetalhe(context.Context, string, string, []string) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (f *artworkProviderFake) MapearDetalhe(json.RawMessage) (map[string]any, error) {
	return map[string]any{}, nil
}

func (f *artworkProviderFake) SupportsArtworkType(entityType string) bool {
	if f.supportedTypes == nil {
		return true
	}
	return f.supportedTypes[entityType]
}

func (f *artworkProviderFake) ArtworkAvailableForType(entityType string) bool {
	return !f.unavailable && f.SupportsArtworkType(entityType)
}

func (f *artworkProviderFake) ArtesDisponiveis() bool { return !f.unavailable }

func (f *artworkProviderFake) BuscarArtes(_ context.Context, ids provider.ExternalIDs, entityType string, _ []string) ([]provider.Arte, error) {
	f.calls++
	f.lastType = entityType
	key := ids.Tmdb
	if key == "" {
		key = ids.Mbid
	}
	if err, ok := f.errorsByID[key]; ok {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	if f.artworksByID != nil {
		return f.artworksByID[key], nil
	}
	return f.artworks, nil
}

func setupArtworkSweepServer(t *testing.T, provs ...provider.Provider) (*Server, *db.DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "artwork-sweep.sqlite")
	database, err := db.Open(db.Config{Path: dbPath})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	opts := []Option{WithAssetsDir(t.TempDir())}
	if len(provs) > 0 {
		opts = append(opts, WithSearchProvider(provs...))
	}
	return New("v-test", database, opts...), database
}

// seedIdentifiedEntity creates an entity with external ids and one present file.
func seedIdentifiedEntity(t *testing.T, d *db.DB, id, entityType, title, externalIDs string) {
	t.Helper()
	semearEntity(t, d, id, entityType, title)
	if err := escrita(t, d).AtualizarExternalIds(context.Background(), sqlcgen.AtualizarExternalIdsParams{
		ExternalIdsJson: nsOf(externalIDs), ID: id,
	}); err != nil {
		t.Fatalf("AtualizarExternalIds(%s): %v", id, err)
	}
	semearFile(t, d, "mf-"+id, id, "/lib/"+id+".mkv", "present", 0, "")
}

func seedEntityWithMbid(t *testing.T, d *db.DB, id, entityType, title, mbid string) {
	t.Helper()
	seedIdentifiedEntity(t, d, id, entityType, title, fmt.Sprintf(`{"mbid":%q}`, mbid))
}

func readArtworkEntity(t *testing.T, d *db.DB, id string) sqlcgen.Entity {
	t.Helper()
	ent, err := escrita(t, d).ObterEntity(context.Background(), id)
	if err != nil {
		t.Fatalf("ObterEntity(%s): %v", id, err)
	}
	return ent
}

func TestArtworkSweepMarksFoundAndNeverStampsMatchAttempt(t *testing.T) {
	prov := &artworkProviderFake{artworks: []provider.Arte{
		{Kind: "poster", URL: "https://assets.example/poster.jpg"},
	}}
	s, d := setupArtworkSweepServer(t, prov)
	seedIdentifiedEntity(t, d, "m1", "movie", "Matrix", `{"tmdb":"603"}`)

	res, err := s.RefreshArtworkInventory(context.Background(), nil)
	if err != nil {
		t.Fatalf("RefreshArtworkInventory: %v", err)
	}
	if res.Processed != 1 || res.Found != 1 || res.Empty != 0 || res.Error != 0 {
		t.Fatalf("result = %+v, want processed=1 found=1", res)
	}
	if prov.calls != 1 || prov.lastType != "movie" {
		t.Errorf("provider calls=%d type=%q, want 1 movie", prov.calls, prov.lastType)
	}
	ent := readArtworkEntity(t, d, "m1")
	if !ent.ArtworkCheckedAt.Valid || ent.ArtworkStatus.String != "found" {
		t.Errorf("artwork status=%v checked=%v, want found + checked", ent.ArtworkStatus, ent.ArtworkCheckedAt)
	}
	if ent.LastExternalMatchAttemptAt.Valid {
		t.Error("last_external_match_attempt_at must not be stamped by the artwork sweep")
	}
	if _, err := escrita(t, d).ObterMediaExternalPorFonte(context.Background(), sqlcgen.ObterMediaExternalPorFonteParams{
		EntityID: "m1", Source: "fanarttv",
	}); err != nil {
		t.Fatalf("inventory envelope missing: %v", err)
	}

	// The recent successful check makes the entity not due on the next sweep.
	res2, err := s.RefreshArtworkInventory(context.Background(), nil)
	if err != nil {
		t.Fatalf("second sweep: %v", err)
	}
	if res2.Processed != 0 || prov.calls != 1 {
		t.Errorf("second sweep = %+v calls=%d, want 0 and still 1", res2, prov.calls)
	}
}

func TestArtworkSweepMarksEmpty(t *testing.T) {
	prov := &artworkProviderFake{}
	s, d := setupArtworkSweepServer(t, prov)
	seedIdentifiedEntity(t, d, "m1", "movie", "Matrix", `{"tmdb":"603"}`)

	res, err := s.RefreshArtworkInventory(context.Background(), nil)
	if err != nil {
		t.Fatalf("RefreshArtworkInventory: %v", err)
	}
	if res.Processed != 1 || res.Empty != 1 || res.Found != 0 || res.Error != 0 {
		t.Fatalf("result = %+v, want processed=1 empty=1", res)
	}
	ent := readArtworkEntity(t, d, "m1")
	if !ent.ArtworkCheckedAt.Valid || ent.ArtworkStatus.String != "empty" {
		t.Errorf("artwork status=%v checked=%v, want empty + checked", ent.ArtworkStatus, ent.ArtworkCheckedAt)
	}
	if ent.LastExternalMatchAttemptAt.Valid {
		t.Error("last_external_match_attempt_at must not be stamped on empty artwork")
	}
}

func TestArtworkSweepMarksError(t *testing.T) {
	prov := &artworkProviderFake{err: errors.New("provider down")}
	s, d := setupArtworkSweepServer(t, prov)
	seedIdentifiedEntity(t, d, "m1", "movie", "Matrix", `{"tmdb":"603"}`)

	res, err := s.RefreshArtworkInventory(context.Background(), nil)
	if err != nil {
		t.Fatalf("RefreshArtworkInventory: %v", err)
	}
	if res.Processed != 1 || res.Error != 1 || res.Found != 0 || res.Empty != 0 {
		t.Fatalf("result = %+v, want processed=1 error=1", res)
	}
	ent := readArtworkEntity(t, d, "m1")
	if !ent.ArtworkCheckedAt.Valid || ent.ArtworkStatus.String != "error" {
		t.Errorf("artwork status=%v checked=%v, want error + checked", ent.ArtworkStatus, ent.ArtworkCheckedAt)
	}
	if ent.LastExternalMatchAttemptAt.Valid {
		t.Error("last_external_match_attempt_at must not be stamped on error artwork")
	}
}

func TestArtworkSweepSkipsRowWithoutSupportingProvider(t *testing.T) {
	prov := &artworkProviderFake{supportedTypes: map[string]bool{"tv": true}}
	s, d := setupArtworkSweepServer(t, prov)
	seedIdentifiedEntity(t, d, "m1", "movie", "Matrix", `{"tmdb":"603"}`)

	res, err := s.RefreshArtworkInventory(context.Background(), nil)
	if err != nil {
		t.Fatalf("RefreshArtworkInventory: %v", err)
	}
	if res.Processed != 0 || prov.calls != 0 {
		t.Fatalf("result = %+v calls=%d, want skipped", res, prov.calls)
	}
	ent := readArtworkEntity(t, d, "m1")
	if ent.ArtworkCheckedAt.Valid || ent.ArtworkStatus.Valid {
		t.Errorf("skipped row must stay unmarked, got status=%v checked=%v", ent.ArtworkStatus, ent.ArtworkCheckedAt)
	}
}

func TestArtworkSweepSkipsWithoutFanartKeyEvenWithMusicBrainz(t *testing.T) {
	fanart := &artworkProviderFake{name: "fanarttv", unavailable: true}
	mb := &artworkProviderFake{name: "musicbrainz", supportedTypes: map[string]bool{"album": true}}
	s, d := setupArtworkSweepServer(t, fanart, mb)
	seedIdentifiedEntity(t, d, "m1", "movie", "Matrix", `{"tmdb":"603"}`)

	if s.enrich.HasActiveArtworkProvider("movie") {
		t.Fatal("MusicBrainz must not count as an active artwork provider for movie")
	}
	if !s.enrich.HasActiveArtworkProvider("album") {
		t.Fatal("MusicBrainz should be active for album")
	}
	res, err := s.RefreshArtworkInventory(context.Background(), nil)
	if err != nil {
		t.Fatalf("RefreshArtworkInventory: %v", err)
	}
	if res.Processed != 0 || fanart.calls != 0 || mb.calls != 0 {
		t.Fatalf("result=%+v fanartCalls=%d mbCalls=%d, want nothing", res, fanart.calls, mb.calls)
	}
	ent := readArtworkEntity(t, d, "m1")
	if ent.ArtworkCheckedAt.Valid || ent.ArtworkStatus.Valid || ent.LastExternalMatchAttemptAt.Valid {
		t.Errorf("row must stay unmarked, got checked=%v status=%v match=%v",
			ent.ArtworkCheckedAt, ent.ArtworkStatus, ent.LastExternalMatchAttemptAt)
	}
}

func TestArtworkSweepCountsMixedOutcomes(t *testing.T) {
	prov := &artworkProviderFake{
		supportedTypes: map[string]bool{"movie": true},
		artworksByID: map[string][]provider.Arte{
			"1": {{Kind: "poster", URL: "https://assets.example/1.jpg"}},
		},
		errorsByID: map[string]error{
			"3": errors.New("boom"),
		},
	}
	s, d := setupArtworkSweepServer(t, prov)
	seedIdentifiedEntity(t, d, "found", "movie", "Found", `{"tmdb":"1"}`)
	seedIdentifiedEntity(t, d, "empty", "movie", "Empty", `{"tmdb":"2"}`)
	seedIdentifiedEntity(t, d, "error", "movie", "Error", `{"tmdb":"3"}`)
	// Unsupported type: excluded by the due queries and never processed.
	seedIdentifiedEntity(t, d, "col", "collection", "Collection", `{"tmdb":"4"}`)

	due, err := escrita(t, d).ContarElegiveisReprocessamentoArtes(context.Background(), 15)
	if err != nil {
		t.Fatalf("ContarElegiveisReprocessamentoArtes: %v", err)
	}
	if due != 3 {
		t.Fatalf("due count = %d, want 3 (collection excluded)", due)
	}

	res, err := s.RefreshArtworkInventory(context.Background(), nil)
	if err != nil {
		t.Fatalf("RefreshArtworkInventory: %v", err)
	}
	if res.Processed != 3 || res.Found != 1 || res.Empty != 1 || res.Error != 1 {
		t.Fatalf("result = %+v, want processed=3 found=1 empty=1 error=1", res)
	}
	if prov.calls != 3 {
		t.Errorf("provider calls = %d, want 3", prov.calls)
	}
	if got := readArtworkEntity(t, d, "found").ArtworkStatus.String; got != "found" {
		t.Errorf("found status = %q", got)
	}
	if got := readArtworkEntity(t, d, "empty").ArtworkStatus.String; got != "empty" {
		t.Errorf("empty status = %q", got)
	}
	if got := readArtworkEntity(t, d, "error").ArtworkStatus.String; got != "error" {
		t.Errorf("error status = %q", got)
	}
	col := readArtworkEntity(t, d, "col")
	if col.ArtworkCheckedAt.Valid || col.ArtworkStatus.Valid {
		t.Errorf("collection must stay unmarked, got status=%v checked=%v", col.ArtworkStatus, col.ArtworkCheckedAt)
	}
}

func TestArtworkSweepHasNoFifteenItemCap(t *testing.T) {
	old := artworkSweepPause
	artworkSweepPause = 0
	t.Cleanup(func() { artworkSweepPause = old })

	prov := &artworkProviderFake{}
	s, d := setupArtworkSweepServer(t, prov)

	const total = 18
	for i := 0; i < total; i++ {
		id := "art" + strconv.Itoa(i)
		alb := "alb" + strconv.Itoa(i)
		fx := "fx" + strconv.Itoa(i)
		seedEntityWithMbid(t, d, id, "artista", "Artist "+strconv.Itoa(i), "mbid-"+strconv.Itoa(i))
		semearEntity(t, d, alb, "album", "Album "+strconv.Itoa(i))
		semearEntity(t, d, fx, "faixa", "Track "+strconv.Itoa(i))
		ligarFilhoOrdenado(t, d, "r-"+id, id, alb, "music_artista_principal", 0)
		ligarFilhoOrdenado(t, d, "r-"+alb, alb, fx, "music_album", 1)
		semearFile(t, d, "f-"+fx, fx, "/lib/music/"+id+"/01.flac", "present", 1, "")
	}

	res, err := s.RefreshArtworkInventory(context.Background(), nil)
	if err != nil {
		t.Fatalf("RefreshArtworkInventory: %v", err)
	}
	if res.Processed != total {
		t.Fatalf("processed = %d, want %d (no 15-item cap)", res.Processed, total)
	}
}

func TestArtworkSweepWithoutEnrichDegrades(t *testing.T) {
	s, _ := setupArtworkSweepServer(t)
	res, err := s.RefreshArtworkInventory(context.Background(), nil)
	if err != nil {
		t.Fatalf("RefreshArtworkInventory: %v", err)
	}
	if res.Processed != 0 {
		t.Errorf("processed = %d, want 0", res.Processed)
	}
}

// TestArtworkSweepProgressAndCancellation covers the progress reports per row
// and the cancellation path of the sweep loop.
func TestArtworkSweepProgressAndCancellation(t *testing.T) {
	old := artworkSweepPause
	artworkSweepPause = 0
	t.Cleanup(func() { artworkSweepPause = old })

	prov := &artworkProviderFake{artworks: []provider.Arte{{Kind: "poster", URL: "https://assets.example/p.jpg"}}}
	s, d := setupArtworkSweepServer(t, prov)
	seedIdentifiedEntity(t, d, "m1", "movie", "Alpha", `{"tmdb":"1"}`)
	seedIdentifiedEntity(t, d, "m2", "movie", "Beta", `{"tmdb":"2"}`)

	recorder := execqueue.NovoRegistroGravador()
	res, err := s.RefreshArtworkInventory(context.Background(), recorder)
	if err != nil {
		t.Fatalf("RefreshArtworkInventory: %v", err)
	}
	if res.Processed != 2 {
		t.Fatalf("processed = %d, want 2", res.Processed)
	}
	progress := recorder.Progressos()
	if len(progress) != 3 {
		t.Fatalf("progress reports = %d, want 3 (two rows + final)", len(progress))
	}
	if progress[0].Item != "Alpha" || progress[0].Atual != 0 || progress[0].Total != 2 {
		t.Errorf("first progress = %+v, want Alpha 0/2", progress[0])
	}
	if progress[1].Item != "Beta" || progress[1].Atual != 1 || progress[1].Total != 2 {
		t.Errorf("second progress = %+v, want Beta 1/2", progress[1])
	}
	if progress[2].Atual != 2 || progress[2].Total != 2 {
		t.Errorf("final progress = %+v, want 2/2", progress[2])
	}

	// Cancellation stops the sweep before touching the next due entity.
	seedIdentifiedEntity(t, d, "m3", "movie", "Gamma", `{"tmdb":"3"}`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.RefreshArtworkInventory(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled sweep error = %v, want context.Canceled", err)
	}
	if prov.calls != 2 {
		t.Errorf("provider calls = %d, want 2 (cancelled sweep must not call)", prov.calls)
	}
	if ent := readArtworkEntity(t, d, "m3"); ent.ArtworkCheckedAt.Valid || ent.ArtworkStatus.Valid {
		t.Errorf("cancelled row must stay unmarked, got checked=%v status=%v", ent.ArtworkCheckedAt, ent.ArtworkStatus)
	}
}

// TestArtworkSweepDueSelectionUsesArtworkColumns locks the due selection to
// artwork_checked_at/artwork_status and away from the metadata match timestamp.
func TestArtworkSweepDueSelectionUsesArtworkColumns(t *testing.T) {
	_, d := setupEntitiesServer(t)
	ctx := context.Background()
	now := time.Now().UTC()

	setArtwork := func(id, status string, when time.Time) {
		t.Helper()
		var checked any
		var st any
		if status != "" {
			checked = when.Format("2006-01-02T15:04:05.000Z")
			st = status
		}
		if _, err := d.Write.ExecContext(ctx,
			`UPDATE entity SET artwork_checked_at = ?, artwork_status = ? WHERE id = ?`,
			checked, st, id); err != nil {
			t.Fatalf("setArtwork(%s): %v", id, err)
		}
	}
	seedMovie := func(id string) {
		t.Helper()
		seedIdentifiedEntity(t, d, id, "movie", id, `{"tmdb":"`+id+`"}`)
		// reset the match attempt so each case controls only what it tests
		if _, err := d.Write.ExecContext(ctx,
			`UPDATE entity SET last_external_match_attempt_at = NULL WHERE id = ?`, id); err != nil {
			t.Fatalf("reset match(%s): %v", id, err)
		}
	}

	seedMovie("never-checked")
	if _, err := d.Write.ExecContext(ctx,
		`UPDATE entity SET last_external_match_attempt_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE id = 'never-checked'`); err != nil {
		t.Fatalf("set recent match attempt: %v", err)
	}
	seedMovie("found-recent")
	setArtwork("found-recent", "found", now.Add(-1*time.Hour))
	seedMovie("found-old")
	setArtwork("found-old", "found", now.Add(-16*24*time.Hour))
	seedMovie("found-not-due")
	setArtwork("found-not-due", "found", now.Add(-10*24*time.Hour))
	seedMovie("error-recent")
	setArtwork("error-recent", "error", now.Add(-2*time.Hour))
	seedMovie("error-old")
	setArtwork("error-old", "error", now.Add(-25*time.Hour))

	// Per-library override: 2-day retry makes a 3-day-old found entity due.
	two := 2
	semearLibrarySourceComRetroDays(t, d, "src-2d", "/lib/2d", &two)
	seedMovie("found-override")
	setArtwork("found-override", "found", now.Add(-3*24*time.Hour))
	if _, err := d.Write.ExecContext(ctx,
		`UPDATE media_file SET library_source_id = 'src-2d' WHERE id = 'mf-found-override'`); err != nil {
		t.Fatalf("link override source: %v", err)
	}

	rows, err := escrita(t, d).ListarElegiveisReprocessamentoArtes(ctx, sqlcgen.ListarElegiveisReprocessamentoArtesParams{
		DiasGlobal: 15,
		Limite:     100,
	})
	if err != nil {
		t.Fatalf("ListarElegiveisReprocessamentoArtes: %v", err)
	}
	got := map[string]bool{}
	for _, r := range rows {
		got[r.ID] = true
	}
	want := map[string]bool{
		"never-checked":  true,
		"found-old":      true,
		"error-old":      true,
		"found-override": true,
	}
	if len(got) != len(want) {
		t.Fatalf("due rows = %v, want %v", got, want)
	}
	for id := range want {
		if !got[id] {
			t.Errorf("due selection missing %q", id)
		}
	}
	count, err := escrita(t, d).ContarElegiveisReprocessamentoArtes(ctx, 15)
	if err != nil {
		t.Fatalf("ContarElegiveisReprocessamentoArtes: %v", err)
	}
	if int(count) != len(want) {
		t.Errorf("due count = %d, want %d", count, len(want))
	}
}

// TestPosScanEnqueuesArtworkSweepWhenDue covers the automatic trigger after a
// library scan: an enabled job, at least one due entity and an active provider
// for a sweep type enqueue the dedicated job.
func TestPosScanEnqueuesArtworkSweepWhenDue(t *testing.T) {
	prov := &artworkProviderFake{}
	dbPath := filepath.Join(t.TempDir(), "posscan-art.sqlite")
	database, err := db.Open(db.Config{Path: dbPath})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s := New("v-test", database, WithAssetsDir(t.TempDir()), WithSearchProvider(prov), WithArtworkSweepJob())
	fila := execqueue.NewManager(s.db)
	s.fila = fila
	s.jobs.ConfigurarFila(fila)

	src := criarSourceTeste(t, database, filepath.Join(t.TempDir(), "filmes"), "movie")
	seedIdentifiedEntity(t, database, "m1", "movie", "Matrix", `{"tmdb":"603"}`)
	apontarMediaFileParaFonte(t, database, "mf-m1", src)

	if err := s.ProcessarPosScan(context.Background(), src); err != nil {
		t.Fatalf("ProcessarPosScan: %v", err)
	}
	if got := countArtworkSweepQueueItems(t, database); got != 1 {
		t.Fatalf("artwork_sweep queue items = %d, want 1", got)
	}
}
