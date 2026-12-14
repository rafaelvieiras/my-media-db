package server

// Tests of ADR-0055 ("a file that is gone is not an asset") on the WRITE side: the sweep
// drops the stale origin='local' rows and materializes the artwork that still exists,
// instead of renaming a path that only lives in the database. The production shape
// (measured 5/dec/2026) was a job that ran every day and reported "0 artes materializadas,
// 17 falhas (primeira: … poster: rename /media/antigo/…: no such file or directory)".

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
)

// artesDaEntity lists the asset ids of a kind (helper for the assertions below).
func artesDaEntity(t *testing.T, d *db.DB, entityID, kind string) []sqlcgen.Asset {
	t.Helper()
	assets, err := sqlcgen.New(d.Read).ListarAssetsPorEntity(context.Background(), entityID)
	if err != nil {
		t.Fatalf("ListarAssetsPorEntity: %v", err)
	}
	var out []sqlcgen.Asset
	for _, a := range assets {
		if a.Kind == kind {
			out = append(out, a)
		}
	}
	return out
}

// TestSweepDescartaArteLocalMortoEMaterializaAExterna: the entity has a stale
// origin='local' poster (its folder was deleted) and a healthy origin='external' one in
// the assets dir. The sweep must DROP the stale row (it is not an asset anymore) and write
// the external binary into the folder under the canonical name.
func TestSweepDescartaArteLocalMortoEMaterializaAExterna(t *testing.T) {
	srv, _, d := setupMidiasFaltantesServer(t)
	semearEntity(t, d, "e1", "movie", "GoldenEye")
	libDir := libDirComVideo(t, d, "e1", "mf1", "GoldenEye.1995.mkv")

	// A pasta antiga não existe mais; o binário baixado continua no cache.
	semearAssetOrigin(t, d, "a-local", "e1", kindPoster, originLocal,
		filepath.Join(libDir, "pasta-apagada", "poster.jpg"), "")
	caminhoCache := filepath.Join(srv.assetsDir, "poster.png")
	if err := os.WriteFile(caminhoCache, pngPayload(64), 0o644); err != nil {
		t.Fatalf("WriteFile cache: %v", err)
	}
	semearAssetOrigin(t, d, "a-ext", "e1", kindPoster, originExternal, caminhoCache, "")

	artes, _, err := srv.MaterializarMidiasFaltantes(context.Background(), "e1")
	if err != nil {
		t.Fatalf("MaterializarMidiasFaltantes: %v", err)
	}
	if len(artes) != 1 || artes[0] != kindPoster {
		t.Fatalf("artesBaixadas = %v, quero [poster] (o externo vivo tem de ser materializado)", artes)
	}
	if _, err := os.Stat(filepath.Join(libDir, "poster.png")); err != nil {
		t.Errorf("pôster não foi escrito na pasta atual (%s): %v", libDir, err)
	}

	restantes := artesDaEntity(t, d, "e1", kindPoster)
	if len(restantes) != 1 || restantes[0].Origin != originExternal {
		t.Fatalf("assets de poster = %v, quero só o externo (o local morto é lixo)", restantes)
	}
}

// TestSweepReescreveArteQueSumiuDaPastaSemRenomearFantasma covers the second half: an
// origin='external' asset whose local_path points at a FOLDER THAT MOVED (the current
// destination is another directory). The sweep used to call os.Rename on the vanished
// source and fail; now it writes the binary at the current canonical destination and
// updates local_path.
func TestSweepReescreveArteQueSumiuDaPastaSemRenomearFantasma(t *testing.T) {
	srv, _, d := setupMidiasFaltantesServer(t)
	semearEntity(t, d, "e1", "movie", "GoldenEye")
	libDir := libDirComVideo(t, d, "e1", "mf1", "GoldenEye.1995.mkv")

	caminhoCache := filepath.Join(srv.assetsDir, "poster.png")
	if err := os.WriteFile(caminhoCache, pngPayload(64), 0o644); err != nil {
		t.Fatalf("WriteFile cache: %v", err)
	}
	// local_path na pasta ANTIGA (outra raiz, não a do media_file presente).
	antiga := filepath.Join(t.TempDir(), "poster.png")
	q := escrita(t, d)
	if _, err := q.CriarAsset(context.Background(), sqlcgen.CriarAssetParams{
		ID:        "a-poster",
		EntityID:  "e1",
		Kind:      kindPoster,
		Origin:    originExternal,
		PathOrUri: caminhoCache,
	}); err != nil {
		t.Fatalf("CriarAsset: %v", err)
	}
	if err := q.AtualizarAssetLocalPath(context.Background(), sqlcgen.AtualizarAssetLocalPathParams{
		LocalPath: nsOf(antiga),
		ID:        "a-poster",
	}); err != nil {
		t.Fatalf("AtualizarAssetLocalPath: %v", err)
	}
	if err := q.MarcarAssetPrincipal(context.Background(), "a-poster"); err != nil {
		t.Fatalf("MarcarAssetPrincipal: %v", err)
	}

	artes, _, err := srv.MaterializarMidiasFaltantes(context.Background(), "e1")
	if err != nil {
		t.Fatalf("MaterializarMidiasFaltantes: %v (renomear o fantasma era o bug)", err)
	}
	if len(artes) != 1 || artes[0] != kindPoster {
		t.Fatalf("artesBaixadas = %v, quero [poster]", artes)
	}
	quer := filepath.Join(libDir, "poster.png")
	if _, err := os.Stat(quer); err != nil {
		t.Errorf("pôster não reescrito na pasta atual (%s): %v", quer, err)
	}
	atual, err := sqlcgen.New(d.Read).ObterAsset(context.Background(), "a-poster")
	if err != nil {
		t.Fatalf("ObterAsset: %v", err)
	}
	if atual.LocalPath.String != quer {
		t.Fatalf("local_path = %q, quero %q", atual.LocalPath.String, quer)
	}
}
