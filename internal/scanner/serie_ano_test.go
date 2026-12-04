package scanner

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
	"github.com/rafaelvieiras/my-media-db/internal/matching"
)

// semearSerieCatalogada inserts a RESOLVED series (status defaults to 'cataloged' in
// CriarEntity) with a release date, which is what the year invariant reads.
func semearSerieCatalogada(t *testing.T, d *db.DB, id, titulo, releaseDate string) {
	t.Helper()
	ctx := context.Background()
	if _, err := sqlcgen.New(d.Write).CriarEntity(ctx, sqlcgen.CriarEntityParams{
		ID: id, Type: tipoSerieTV, Title: titulo,
	}); err != nil {
		t.Fatalf("criar série catalogada: %v", err)
	}
	if _, err := d.Write.ExecContext(ctx,
		"UPDATE entity SET release_date = ? WHERE id = ?", releaseDate, id); err != nil {
		t.Fatalf("gravar release_date: %v", err)
	}
}

// TestAcharSerieResolvidaPorTituloRespeitaOAno is the regression of issue #155: the
// find-by-title shortcut reused a cataloged series by NAME only, without ever comparing the
// year the folder states with the year the entity has. Measured in production: the folder
// `Series Infantis/A Família Addams (1992)` was attached to the 1964 series, and its 21
// files carry match_confidence = 100 — indistinguishable from a correct attach.
//
// The rule now: the year is an INVARIANT of the attach. A contradiction beyond the slack the
// scoring already uses (matching.ToleranciaAnoSerie) refuses the shortcut, so the caller
// falls through to the provider search, which DOES compare years and can find the right show.
// A folder that states no year cannot contradict anything and keeps the shortcut.
func TestAcharSerieResolvidaPorTituloRespeitaOAno(t *testing.T) {
	d := abrirDB(t)
	semearSerieCatalogada(t, d, "serie-addams-1964", "A Família Addams", "1964-09-18")

	casos := []struct {
		nome       string
		anoDaPasta int
		quero      bool
	}{
		{"mesmo ano", 1964, true},
		{"um ano de folga (dentro da tolerância)", 1965, true},
		{"dois anos de folga (o limite)", 1966, true},
		{"três anos de folga (passa do limite)", 1967, false},
		{"1992 contra 1964: a pasta é outra série", 1992, false},
		{"a pasta não declara ano", 0, true},
	}

	q := sqlcgen.New(d.Read)
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			id, ok := acharSerieResolvidaPorTitulo(context.Background(), q, "A Família Addams", c.anoDaPasta)
			if ok != c.quero {
				t.Fatalf("reutilizou = %v, quero %v (pasta %d vs série %d)", ok, c.quero, c.anoDaPasta, 1964)
			}
			if ok && id != "serie-addams-1964" {
				t.Fatalf("id = %q, quero a série do catálogo", id)
			}
		})
	}

	// The slack is not a magic number invented here: it is the one the scorer already uses.
	if matching.ToleranciaAnoSerie != 2 {
		t.Fatalf("ToleranciaAnoSerie = %d, o teste acima assume 2", matching.ToleranciaAnoSerie)
	}
}

// TestScanNaoAnexaPastaDeAnoContraditorio is the end-to-end shape of the same bug: the
// catalog holds the 1964 series, the folder states 1992. The folder must NOT feed the 1964
// entity — a different identity (or a review draft) has to appear instead.
func TestScanNaoAnexaPastaDeAnoContraditorio(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "A Família Addams (1992)", "Temporada 01", "A Família Addams - S01E01.mkv"))

	semearSerieCatalogada(t, d, "serie-addams-1964", "A Família Addams", "1964-09-18")

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan: %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE entity_id = ?", "serie-addams-1964"); n != 0 {
		t.Fatalf("a série de 1964 recebeu %d arquivo(s) de uma pasta de 1992 -- o ano não foi respeitado", n)
	}

	// The file still has to be anchored SOMEWHERE (never dropped): the draft path is fine,
	// what is forbidden is the contradicting entity.
	if n := contar(t, d, "SELECT count(*) FROM media_file"); n != 1 {
		t.Fatalf("media_file = %d, quero 1 (o arquivo não pode desaparecer)", n)
	}
}

// TestScanAnexaPastaDeMesmoAno keeps the shortcut worth having: when the folder year agrees
// with the entity's, the file goes to the cataloged series and no provider trip is needed.
func TestScanAnexaPastaDeMesmoAno(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "A Família Addams (1964)", "Temporada 01", "A Família Addams - S01E01.mkv"))

	semearSerieCatalogada(t, d, "serie-addams-1964", "A Família Addams", "1964-09-18")

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan: %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE entity_id = ?", "serie-addams-1964"); n != 1 {
		t.Fatalf("a série de 1964 recebeu %d arquivo(s) da pasta de 1964, quero 1", n)
	}
}
