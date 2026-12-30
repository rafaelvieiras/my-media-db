package server

// Negative-path tests of the post-scan artwork sweep trigger (ADR-0064) and of
// the sweep-supported type restriction in the due queries.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
	"github.com/rafaelvieiras/my-media-db/internal/provider"
	"github.com/rafaelvieiras/my-media-db/internal/provider/fake"
)

func setupArtworkEnqueueServer(t *testing.T, provs ...provider.Provider) (*Server, *db.DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "artwork-enqueue.sqlite")
	database, err := db.Open(db.Config{Path: dbPath})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	opts := []Option{WithAssetsDir(t.TempDir()), WithArtworkSweepJob()}
	if len(provs) > 0 {
		opts = append(opts, WithSearchProvider(provs...))
	}
	s := New("v-test", database, opts...)
	fila := execqueue.NewManager(s.db)
	s.fila = fila
	s.jobs.ConfigurarFila(fila)
	return s, database
}

func countArtworkSweepQueueItems(t *testing.T, d *db.DB) int {
	t.Helper()
	var n int
	if err := d.Read.QueryRowContext(context.Background(),
		`SELECT count(*) FROM queue_item WHERE kind = 'job' AND ref_id = 'artwork_sweep'`).Scan(&n); err != nil {
		t.Fatalf("count queue_item: %v", err)
	}
	return n
}

func TestEnqueueArtworkSweepAfterScanDisabledJob(t *testing.T) {
	prov := &artworkProviderFake{}
	s, d := setupArtworkEnqueueServer(t, prov)
	seedIdentifiedEntity(t, d, "m1", "movie", "Matrix", `{"tmdb":"603"}`)
	if _, err := d.Write.ExecContext(context.Background(),
		`UPDATE job_definition SET enabled = 0 WHERE id = 'artwork_sweep'`); err != nil {
		t.Fatalf("disable artwork_sweep: %v", err)
	}
	s.enqueueArtworkSweepAfterScan(context.Background())
	if n := countArtworkSweepQueueItems(t, d); n != 0 {
		t.Fatalf("queue items = %d, want 0 for a disabled job", n)
	}
}

func TestEnqueueArtworkSweepAfterScanNoProvider(t *testing.T) {
	t.Run("no enrich service", func(t *testing.T) {
		s, d := setupArtworkEnqueueServer(t)
		seedIdentifiedEntity(t, d, "m1", "movie", "Matrix", `{"tmdb":"603"}`)
		s.enqueueArtworkSweepAfterScan(context.Background())
		if n := countArtworkSweepQueueItems(t, d); n != 0 {
			t.Fatalf("queue items = %d, want 0 without enrich", n)
		}
	})
	t.Run("no active artwork provider", func(t *testing.T) {
		s, d := setupArtworkEnqueueServer(t, fake.New(""))
		seedIdentifiedEntity(t, d, "m1", "movie", "Matrix", `{"tmdb":"603"}`)
		s.enqueueArtworkSweepAfterScan(context.Background())
		if n := countArtworkSweepQueueItems(t, d); n != 0 {
			t.Fatalf("queue items = %d, want 0 without an active artwork provider", n)
		}
	})
}

func TestEnqueueArtworkSweepAfterScanZeroDue(t *testing.T) {
	prov := &artworkProviderFake{}
	s, d := setupArtworkEnqueueServer(t, prov)
	s.enqueueArtworkSweepAfterScan(context.Background())
	if n := countArtworkSweepQueueItems(t, d); n != 0 {
		t.Fatalf("queue items = %d, want 0 without due entities", n)
	}
}

func TestEnqueueArtworkSweepAfterScanAlreadyRunning(t *testing.T) {
	prov := &artworkProviderFake{}
	s, d := setupArtworkEnqueueServer(t, prov)
	seedIdentifiedEntity(t, d, "m1", "movie", "Matrix", `{"tmdb":"603"}`)
	if _, err := s.jobs.Executar(context.Background(), "artwork_sweep", execqueue.TriggerManual); err != nil {
		t.Fatalf("pre-enqueue artwork_sweep: %v", err)
	}
	if n := countArtworkSweepQueueItems(t, d); n != 1 {
		t.Fatalf("precondition queue items = %d, want 1", n)
	}
	// The second trigger hits job.ErrJobEmExecucao, which must be ignored
	// silently by the best-effort post-scan hook.
	s.enqueueArtworkSweepAfterScan(context.Background())
	if n := countArtworkSweepQueueItems(t, d); n != 1 {
		t.Fatalf("queue items = %d, want 1 (no duplicate on ErrJobEmExecucao)", n)
	}
}

func TestEnqueueArtworkSweepAfterScanLookupError(t *testing.T) {
	prov := &artworkProviderFake{}
	s, d := setupArtworkEnqueueServer(t, prov)
	seedIdentifiedEntity(t, d, "m1", "movie", "Matrix", `{"tmdb":"603"}`)
	if _, err := d.Write.ExecContext(context.Background(), `DROP TABLE job_definition`); err != nil {
		t.Fatalf("drop job_definition: %v", err)
	}
	s.enqueueArtworkSweepAfterScan(context.Background())
	if n := countArtworkSweepQueueItems(t, d); n != 0 {
		t.Fatalf("queue items = %d, want 0 on job lookup error", n)
	}
}

// TestArtworkSweepCollectionOnlyHasNoDueAndNoEnqueue proves the due queries are
// restricted to the sweep-supported types (movie, tv, artista): a collection
// with a present file and identity is never due, and the post-scan hook does
// not enqueue the job for it.
func TestArtworkSweepCollectionOnlyHasNoDueAndNoEnqueue(t *testing.T) {
	prov := &artworkProviderFake{}
	s, d := setupArtworkEnqueueServer(t, prov)
	seedIdentifiedEntity(t, d, "col", "collection", "Collection", `{"tmdb":"500"}`)

	ctx := context.Background()
	due, err := escrita(t, d).ContarElegiveisReprocessamentoArtes(ctx, 15)
	if err != nil {
		t.Fatalf("ContarElegiveisReprocessamentoArtes: %v", err)
	}
	if due != 0 {
		t.Fatalf("due count = %d, want 0 for collection-only library", due)
	}
	rows, err := escrita(t, d).ListarElegiveisReprocessamentoArtes(ctx, sqlcgen.ListarElegiveisReprocessamentoArtesParams{
		DiasGlobal: 15,
		Limite:     100,
	})
	if err != nil {
		t.Fatalf("ListarElegiveisReprocessamentoArtes: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("due rows = %+v, want none for collection-only library", rows)
	}

	s.enqueueArtworkSweepAfterScan(ctx)
	if n := countArtworkSweepQueueItems(t, d); n != 0 {
		t.Fatalf("queue items = %d, want 0 for collection-only library", n)
	}
}
