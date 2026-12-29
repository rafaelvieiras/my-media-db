package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
)

// seedMinimalEntity creates a bare entity (type/title) for the SQL-level tests.
func seedMinimalEntity(t *testing.T, q *sqlcgen.Queries, id, typ, title string) {
	t.Helper()
	if _, err := q.CriarEntity(context.Background(), sqlcgen.CriarEntityParams{
		ID: id, Type: typ, Title: title,
	}); err != nil {
		t.Fatalf("criar entity %s: %v", id, err)
	}
}

// TestScanDropsMissingMovieSupersededInTheSameSlot: the old file is gone and another
// release of the same movie arrived in the same slot (same entity, no version label).
// At the end of the scan the 'missing' row is deleted -- the new file replaces it,
// it is not a second item (ADR-0060).
func TestScanDropsMissingMovieSupersededInTheSameSlot(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	folder := filepath.Join(root, "Filme (2020)")
	old := filepath.Join(folder, "Filme (2020).mkv")
	escrever(t, old)

	m := managerFake(t, d)
	src := criarSource(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 1: %v", err)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='present'"); n != 1 {
		t.Fatalf("scan 1: present=%d, want 1", n)
	}

	// The old release leaves; the new one arrives with different content and another
	// name in the same slot (" remux" is not a version label).
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	escrever(t, filepath.Join(folder, "Filme (2020) remux.mkv"))
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 2: %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='missing'"); n != 0 {
		t.Errorf("missing after substitution = %d, want 0 (the superseded row collapses)", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file"); n != 1 {
		t.Errorf("media_file = %d, want 1 (the replacement)", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM entity"); n != 1 {
		t.Errorf("entity = %d, want 1 (same identity)", n)
	}
}

// TestScanKeepsMissingMovieWhenOnlyAnotherVersionRemains: the owner deleted the 1080p
// version and kept the 2160p one. The 2160p does NOT replace the 1080p (ADR-0050), so
// the missing row stays.
func TestScanKeepsMissingMovieWhenOnlyAnotherVersionRemains(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	folder := filepath.Join(root, "Movie (2019)")
	kept := filepath.Join(folder, "Movie (2019) - 2160p.mkv")
	gone := filepath.Join(folder, "Movie (2019) - 1080p.mkv")
	escrever(t, kept)
	escrever(t, gone)

	m := managerFake(t, d)
	src := criarSource(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 1: %v", err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 2: %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='missing'"); n != 1 {
		t.Errorf("missing = %d, want 1 (another version does not substitute)", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='present'"); n != 1 {
		t.Errorf("present = %d, want 1", n)
	}
}

// TestScanDropsMissingEpisodeSupersededInTheSameSlot: the episode is still the same
// (same tv_episode link), only the file changed. The old missing row collapses and the
// new file keeps the episode link.
func TestScanDropsMissingEpisodeSupersededInTheSameSlot(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	folder := filepath.Join(root, "Springfield Tales", "Season 01")
	old := filepath.Join(folder, "Springfield Tales S01E01.mkv")
	escrever(t, old)

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 1: %v", err)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='present'"); n != 1 {
		t.Fatalf("scan 1: present=%d, want 1", n)
	}
	ep := epIDPorTmdb(t, d, "101")

	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	escrever(t, filepath.Join(folder, "Springfield Tales - S01E01 - Replacement.mkv"))
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 2: %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='missing'"); n != 0 {
		t.Errorf("missing = %d, want 0 (the episode already has a present file)", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file"); n != 1 {
		t.Errorf("media_file = %d, want 1", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file_entity WHERE entity_id=? AND kind='tv_episode'", ep); n != 1 {
		t.Errorf("episode links = %d, want 1", n)
	}
}

// TestCollapseKeepsGapWhenRangeIsOnlyPartiallyCovered (SQL rule): a range file that
// covers two episodes (E01 and E02) collapses only when ONE present file covers BOTH
// links. If the present one covers only E01, the missing row stays (E02 has no
// replacement).
func TestCollapseKeepsGapWhenRangeIsOnlyPartiallyCovered(t *testing.T) {
	d := abrirDB(t)
	q := sqlcgen.New(d.Write)
	ctx := context.Background()
	src := criarSource(t, d, t.TempDir())
	seedMinimalEntity(t, q, "serie-1", "tv", "Show")
	seedMinimalEntity(t, q, "ep-1", "episode", "Ep 1")
	seedMinimalEntity(t, q, "ep-2", "episode", "Ep 2")

	seedFile := func(id, path, state string) {
		t.Helper()
		if _, err := q.CriarMediaFile(ctx, sqlcgen.CriarMediaFileParams{
			ID: id, EntityID: "serie-1", Path: path, State: state,
		}); err != nil {
			t.Fatalf("criar media_file %s: %v", id, err)
		}
		if _, err := d.Write.ExecContext(ctx, "UPDATE media_file SET library_source_id=? WHERE id=?", src.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	seedFile("mf-range", "/lib/Show/Season 01/Show S01E01-E02.mkv", "missing")
	seedFile("mf-partial", "/lib/Show/Season 01/Show S01E01.mkv", "present")
	for _, l := range []struct{ file, ent, kind string }{
		{"mf-range", "ep-1", "tv_episode"},
		{"mf-range", "ep-2", "tv_episode"},
		{"mf-partial", "ep-1", "tv_episode"},
	} {
		if err := q.CriarVinculoEntidade(ctx, sqlcgen.CriarVinculoEntidadeParams{
			MediaFileID: l.file, EntityID: l.ent, Kind: l.kind, Ordinal: 0,
		}); err != nil {
			t.Fatalf("link %v: %v", l, err)
		}
	}

	n, err := q.CollapseSupersededMissingMediaFiles(ctx, nsOpt(src.ID))
	if err != nil {
		t.Fatalf("collapse: %v", err)
	}
	if n != 0 {
		t.Errorf("collapsed %d row(s) with partial range coverage, want 0", n)
	}
	if c := contar(t, d, "SELECT count(*) FROM media_file WHERE id='mf-range' AND state='missing'"); c != 1 {
		t.Errorf("the missing range row was removed with partial coverage")
	}
}

// TestCollapseIsScopedToTheScannedSource: the rule deletes only 'missing' rows of the
// scanned source; a missing row of another source stays.
func TestCollapseIsScopedToTheScannedSource(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	q := sqlcgen.New(d.Write)
	src := criarSource(t, d, t.TempDir())
	seedMinimalEntity(t, q, "movie-1", "movie", "Movie")

	for _, f := range []struct{ id, path, state string }{
		{"mf-a-missing", "/lib/Film (2020)/old.mkv", "missing"},
		{"mf-a-present", "/lib/Film (2020)/new.mkv", "present"},
		{"mf-b-missing", "/lib/Film (2020)/other.mkv", "missing"},
	} {
		if _, err := q.CriarMediaFile(ctx, sqlcgen.CriarMediaFileParams{
			ID: f.id, EntityID: "movie-1", Path: f.path, State: f.state,
		}); err != nil {
			t.Fatalf("criar %s: %v", f.id, err)
		}
	}
	if _, err := d.Write.ExecContext(ctx,
		"UPDATE media_file SET library_source_id=? WHERE id IN ('mf-a-missing','mf-a-present')", src.ID); err != nil {
		t.Fatal(err)
	}

	n, err := q.CollapseSupersededMissingMediaFiles(ctx, nsOpt(src.ID))
	if err != nil {
		t.Fatalf("collapse: %v", err)
	}
	if n != 1 {
		t.Errorf("collapsed %d, want 1 (only the missing row of the scanned source)", n)
	}
	if c := contar(t, d, "SELECT count(*) FROM media_file WHERE id='mf-b-missing'"); c != 1 {
		t.Errorf("the missing row of another source was deleted")
	}
}
