package server

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
)

// A version label belongs to the DISK and to the API. It must never reach the NFO
// (ADR-0050): Kodi has no version model, and the only hook would be <edition>, which
// already means the CUT a provider declares -- two sources in one field (#94).
//
// So: a movie with two versioned files writes an NFO with no version text at all, and an
// entity that declares no cut keeps <edition> empty.
func TestVersaoNaoEntraNoNFO(t *testing.T) {
	srv, _, d := setupMidiasFaltantesServer(t)
	semearEntity(t, d, "e1", "movie", "Matrix")

	// Two files of the SAME movie in one folder, each one a version.
	dir := t.TempDir()
	semearFileComVersao(t, d, "mf1", "e1", filepath.Join(dir, "Matrix (1999) - 1080p.mkv"), "1080p")
	semearFileComVersao(t, d, "mf2", "e1", filepath.Join(dir, "Matrix (1999) - 2160p.mkv"), "2160p")

	artes, nfoGravado, err := srv.MaterializarMidiasFaltantes(context.Background(), "e1")
	if err != nil {
		t.Fatalf("MaterializarMidiasFaltantes: %v", err)
	}
	if len(artes) != 0 {
		t.Fatalf("artes = %v, quero [] (a entity não tem arte resolvida)", artes)
	}
	if !nfoGravado {
		t.Fatal("nfoGravado = false, quero true")
	}

	ent, err := sqlcgen.New(d.Read).ObterEntity(context.Background(), "e1")
	if err != nil {
		t.Fatalf("ObterEntity: %v", err)
	}
	if !ent.NfoPath.Valid {
		t.Fatal("entidade sem nfo_path depois de materializar")
	}

	bruto, err := os.ReadFile(ent.NfoPath.String)
	if err != nil {
		t.Fatalf("ler o NFO (%s): %v", ent.NfoPath.String, err)
	}
	nfo := string(bruto)

	for _, proibido := range []string{"1080p", "2160p", "version_label", "version_rank"} {
		if strings.Contains(nfo, proibido) {
			t.Fatalf("o NFO carrega %q, e a versão é do disco, não do catálogo:\n%s", proibido, nfo)
		}
	}
	if strings.Contains(nfo, "<edition>") {
		t.Fatalf("a entidade não declara corte e o NFO ganhou <edition>:\n%s", nfo)
	}
}

// semearFileComVersao seeds a media_file with the version label the scanner would write.
func semearFileComVersao(t *testing.T, d *db.DB, id, entityID, path, rotulo string) {
	t.Helper()
	_, err := escrita(t, d).CriarMediaFile(context.Background(), sqlcgen.CriarMediaFileParams{
		ID:              id,
		EntityID:        entityID,
		Path:            path,
		State:           "present",
		VersionLabel:    sql.NullString{Valid: true, String: rotulo},
		MatchConfidence: sql.NullFloat64{Float64: 1, Valid: true},
	})
	if err != nil {
		t.Fatalf("CriarMediaFile(%s): %v", id, err)
	}
}
