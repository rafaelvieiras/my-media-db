package scanner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
)

// Two series of the SAME name, both resolved, is the shape the year gate cannot settle and
// the title gate cannot settle either: both titles ARE the folder's title (issue #155,
// ADR-0053). Measured in the production catalog on 2026-12-06: `A Família Addams` exists as
// the 1964 series and as the 1992 one, so a folder that states no year used to be attached to
// whichever row the query returned first (created_at order), with match_confidence = 100.
func TestScanPastaSemAnoComDuasSeriesDoMesmoNomeVaiParaRevisao(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "A Família Addams", "Temporada 01", "A Família Addams - S01E01.mkv"))

	semearSerieCatalogada(t, d, "serie-addams-1964", "A Família Addams", "1964-09-18")
	semearSerieCatalogada(t, d, "serie-addams-1992", "A Família Addams", "1992-09-18")

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan: %v", err)
	}

	// Neither catalogued series gets the file: the scan does not choose on a tie.
	for _, id := range []string{"serie-addams-1964", "serie-addams-1992"} {
		if n := contar(t, d, "SELECT count(*) FROM media_file WHERE entity_id = ?", id); n != 0 {
			t.Fatalf("a serie %s recebeu %d arquivo(s), quero 0 (o empate nao se decide no chute)", id, n)
		}
	}

	// The file is anchored on a DRAFT (the review anchor) and the tie is recorded there, with
	// both candidates named: the owner decides in one look.
	var draftID, status string
	if err := d.Read.QueryRowContext(context.Background(),
		`SELECT m.entity_id, e.status FROM media_file m JOIN entity e ON e.id = m.entity_id
		 WHERE m.path LIKE ?`, filepath.Join(root, "A Família Addams", "%")).
		Scan(&draftID, &status); err != nil {
		t.Fatalf("o arquivo nao foi ancorado em rascunho nenhum: %v", err)
	}
	if status != "draft" {
		t.Fatalf("status da entidade do arquivo = %q, quero draft (vai para revisao)", status)
	}

	var reason, detail, dir string
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT reason, detail, dir FROM attach_finding WHERE entity_id = ?", draftID).
		Scan(&reason, &detail, &dir); err != nil {
		t.Fatalf("o finding do empate nao foi gravado: %v", err)
	}
	if reason != motivoTituloAmbiguo {
		t.Fatalf("reason = %q, quero %q", reason, motivoTituloAmbiguo)
	}
	if filepath.Base(dir) != "A Família Addams" {
		t.Fatalf("dir = %q, quero a pasta da serie", dir)
	}
	// The detail is what the review screen shows as-is: it has to name BOTH years.
	for _, ano := range []string{"1964", "1992"} {
		if !strings.Contains(detail, ano) {
			t.Fatalf("detail = %q, quero as duas candidatas com o ano (%s faltando)", detail, ano)
		}
	}
}

// The other side of the same coin: when the folder STATES the year, the year gate separates the
// two same-named series and the tie never happens. This is the regression of the three
// multi-source entities that are correct (ADR-0051) -- the fix must not turn them into review.
func TestScanPastaComAnoDesempataAsDuasSeriesDoMesmoNome(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "A Família Addams (1992)", "Temporada 01", "A Família Addams - S01E01.mkv"))

	semearSerieCatalogada(t, d, "serie-addams-1964", "A Família Addams", "1964-09-18")
	semearSerieCatalogada(t, d, "serie-addams-1992", "A Família Addams", "1992-09-18")

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan: %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE entity_id = 'serie-addams-1992'"); n != 1 {
		t.Fatalf("a serie de 1992 recebeu %d arquivo(s), quero 1", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE entity_id = 'serie-addams-1964'"); n != 0 {
		t.Fatalf("a serie de 1964 recebeu %d arquivo(s), quero 0", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM attach_finding WHERE reason = ?", motivoTituloAmbiguo); n != 0 {
		t.Fatalf("attach_finding(titulo_ambiguo) = %d, quero 0 (o ano desempatou)", n)
	}
}

// acharSeriesResolvidasPorTitulo is the door the decision reads: it returns EVERY compatible
// candidate, in the catalog order, and the folder's year filters them (the same slack the
// scoring uses).
func TestAcharSeriesResolvidasPorTituloDevolveTodasAsCandidatas(t *testing.T) {
	d := abrirDB(t)
	semearSerieCatalogada(t, d, "serie-addams-1964", "A Família Addams", "1964-09-18")
	semearSerieCatalogada(t, d, "serie-addams-1992", "A Família Addams", "1992-09-18")
	// A draft of the same name is never a candidate (no identity to compare against).
	semearSerieDraft(t, d, "serie-addams-draft", "A Família Addams")

	q := sqlcgen.New(d.Read)
	casos := []struct {
		nome       string
		anoDaPasta int
		quero      []string
	}{
		{"sem ano: as duas", 0, []string{"serie-addams-1964", "serie-addams-1992"}},
		{"1964: so a de 1964", 1964, []string{"serie-addams-1964"}},
		{"1992: so a de 1992", 1992, []string{"serie-addams-1992"}},
		{"1966 cai na folga de 2 anos da de 1964", 1966, []string{"serie-addams-1964"}},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			ids := make([]string, 0, 2)
			for _, e := range acharSeriesResolvidasPorTitulo(context.Background(), q, "A Família Addams", c.anoDaPasta) {
				ids = append(ids, e.ID)
			}
			if len(ids) != len(c.quero) {
				t.Fatalf("candidatas = %v, quero %v", ids, c.quero)
			}
			for i := range c.quero {
				if ids[i] != c.quero[i] {
					t.Fatalf("candidatas = %v, quero %v", ids, c.quero)
				}
			}
		})
	}

	// The single-answer shortcut refuses a tie: two candidates is not an answer.
	if _, ok := acharSerieResolvidaPorTitulo(context.Background(), q, "A Família Addams", 0); ok {
		t.Fatal("acharSerieResolvidaPorTitulo aceitou um empate, quero recusa")
	}
}

// semearSerieDraft inserts a series in 'draft' status (unidentified anchor).
func semearSerieDraft(t *testing.T, d *db.DB, id, titulo string) {
	t.Helper()
	if _, err := sqlcgen.New(d.Write).CriarEntity(context.Background(), sqlcgen.CriarEntityParams{
		ID: id, Type: tipoSerieTV, Title: titulo,
	}); err != nil {
		t.Fatalf("criar serie draft: %v", err)
	}
	if _, err := d.Write.ExecContext(context.Background(),
		"UPDATE entity SET status = 'draft' WHERE id = ?", id); err != nil {
		t.Fatalf("marcar draft: %v", err)
	}
}

// The sweep of the tie follows the same state rule as every other reason: the row lives while
// the condition does. A folder that later states a year makes the tie disappear -- the finding
// goes, and the next scan lets the year gate decide.
func TestReconciliarTituloAmbiguoApagaQuandoOFolderGanhaAno(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	pasta := filepath.Join(root, "A Família Addams")
	escrever(t, filepath.Join(pasta, "Temporada 01", "A Família Addams - S01E01.mkv"))

	semearSerieCatalogada(t, d, "serie-addams-1964", "A Família Addams", "1964-09-18")
	semearSerieCatalogada(t, d, "serie-addams-1992", "A Família Addams", "1992-09-18")

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan: %v", err)
	}
	if n := contar(t, d, "SELECT count(*) FROM attach_finding WHERE reason = ?", motivoTituloAmbiguo); n != 1 {
		t.Fatalf("attach_finding(titulo_ambiguo) = %d, quero 1", n)
	}

	// The owner renames the folder to state the year; the sweep sees a name with a year that no
	// longer matches two candidates and drops the row.
	pastaComAno := filepath.Join(root, "A Família Addams (1992)")
	if err := os.Rename(pasta, pastaComAno); err != nil {
		t.Fatalf("renomear: %v", err)
	}
	m.reconciliarTituloAmbiguo(context.Background())
	if n := contar(t, d, "SELECT count(*) FROM attach_finding WHERE reason = ?", motivoTituloAmbiguo); n != 0 {
		t.Fatalf("attach_finding(titulo_ambiguo) = %d, quero 0 (a pasta declarou o ano)", n)
	}
}
