package scanner

// Tests of the per-file error isolation of the scan (issue #139).
//
// Three promises, one test each:
//   - a rename that swaps two cataloged paths does not abort the scan (the
//     UNIQUE constraint on media_file.path that killed the whole library);
//   - a file whose facts cannot be read is reported and the scan goes on;
//   - a file whose WRITE fails is reported and does not take the rest of its
//     batch down.

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
	"github.com/rafaelvieiras/my-media-db/internal/library"
)

// scanSyncComRegistro is scanSync with a recording Registro, so a test can assert
// what the run REPORTED (the failed files) instead of only what it wrote.
func scanSyncComRegistro(t *testing.T, m *Manager, src library.Source, reg execqueue.Registro) error {
	t.Helper()
	m.ConfigurarLibrary(libraryGetterFake{source: src})
	_, err := m.Executar(context.Background(), src.ID, TriggerManual, reg)
	return err
}

// lastScanOf reads library_source.last_scan ("" when never stamped).
func lastScanOf(t *testing.T, d *db.DB, sourceID string) string {
	t.Helper()
	var carimbo sql.NullString
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT last_scan FROM library_source WHERE id = ?", sourceID).Scan(&carimbo); err != nil {
		t.Fatalf("ler last_scan: %v", err)
	}
	return carimbo.String
}

// TestScanSerieSobreviveTrocaDeNomes is the regression of issue #139: two cataloged
// episodes exchange names on disk, so every row still holds its content_hash but
// none holds its own path any more. The hash lookup then points at the OTHER row
// and moving that row onto the walked path collides with the row that still owns
// it -- `UNIQUE constraint failed: media_file.path`. Before the fix the error took
// the whole scan down, files_seen froze and last_scan was never stamped.
func TestScanSerieSobreviveTrocaDeNomes(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	pasta := filepath.Join(root, "Springfield Tales", "Season 01")
	ep1 := filepath.Join(pasta, "Springfield Tales S01E01.mkv")
	ep2 := filepath.Join(pasta, "Springfield Tales S01E02.mkv")
	escrever(t, ep1)
	escrever(t, ep2)

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("primeiro scan: %v", err)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file"); n != 2 {
		t.Fatalf("media_file = %d, quero 2 antes da troca", n)
	}

	// The swap: the content that was at path 1 lives at path 2 now, and the other
	// way round.
	meio := ep1 + ".tmp"
	if err := os.Rename(ep1, meio); err != nil {
		t.Fatalf("renomear para o temporário: %v", err)
	}
	if err := os.Rename(ep2, ep1); err != nil {
		t.Fatalf("renomear sobre o primeiro: %v", err)
	}
	if err := os.Rename(meio, ep2); err != nil {
		t.Fatalf("renomear o temporário: %v", err)
	}

	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("segundo scan abortou (issue #139): %v", err)
	}

	// One row per path, all present: the swap rewrote the content of both rows
	// instead of creating copies or losing one.
	if n := contar(t, d, "SELECT count(*) FROM media_file"); n != 2 {
		t.Errorf("media_file = %d, quero 2 depois da troca", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state = 'present'"); n != 2 {
		t.Errorf("media_file present = %d, quero 2", n)
	}
	if n := contar(t, d, `SELECT count(*) FROM media_file mf
		JOIN media_file_entity mfe ON mfe.media_file_id = mf.id
		WHERE mfe.kind = 'tv_episode'`); n != 2 {
		t.Errorf("vínculos tv_episode = %d, quero 2", n)
	}
	// The scan closed the lifecycle: last_scan stamped (the fields that "looked
	// like the scan never ran").
	if carimbo := lastScanOf(t, d, src.ID); carimbo == "" {
		t.Error("last_scan ficou vazio: o scan não fechou o ciclo de vida")
	}
}

// TestScanArquivoIlegivelNaoAborta: a file whose content cannot be read (the facts
// phase) is reported as a problem and the scan still indexes the others and closes
// the lifecycle.
func TestScanArquivoIlegivelNaoAborta(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lê qualquer arquivo; o caso não se reproduz")
	}
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "Filme Bom (2001)", "Filme Bom (2001).mkv"))
	ruim := filepath.Join(root, "Filme Ruim (2002)", "Filme Ruim (2002).mkv")
	escrever(t, ruim)
	if err := os.Chmod(ruim, 0o000); err != nil {
		t.Fatalf("tornar ilegível: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(ruim, 0o644) })

	m := managerFake(t, d)
	src := criarSource(t, d, root)
	reg := execqueue.NovoRegistroGravador()
	if err := scanSyncComRegistro(t, m, src, reg); err != nil {
		t.Fatalf("o arquivo ilegível derrubou o scan (issue #139): %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file"); n != 1 {
		t.Errorf("media_file = %d, quero 1 (só o arquivo bom)", n)
	}
	if carimbo := lastScanOf(t, d, src.ID); carimbo == "" {
		t.Error("last_scan não foi carimbado: o scan com problema não fechou o ciclo de vida")
	}
	eventos := reg.Eventos()
	achou := false
	for _, ev := range eventos {
		if ev.Status == execqueue.EventoErro && strings.Contains(ev.Label, "Filme Ruim") {
			achou = true
			if ev.Detail == "" {
				t.Error("o problema foi reportado sem motivo")
			}
		}
	}
	if !achou {
		t.Fatalf("o arquivo ilegível não apareceu no relatório: %+v", eventos)
	}
}

// TestEscreverLoteIsolaFalhaDeEscrita: one file that cannot be written (a series id
// that does not exist, hence a foreign key failure) is recorded as a problem while
// the other file of the SAME batch commits. The scan itself does not fail.
func TestEscreverLoteIsolaFalhaDeEscrita(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	// A real scan first, only to have a genuine series entity in the catalog.
	escrever(t, filepath.Join(root, "Springfield Tales", "Season 01", "Springfield Tales S01E01.mkv"))
	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan de preparação: %v", err)
	}
	var serieID string
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT entity_id FROM media_file LIMIT 1").Scan(&serieID); err != nil {
		t.Fatalf("ler a série do arquivo catalogado: %v", err)
	}

	reg := execqueue.NovoRegistroGravador()
	r := &scanRun{
		m:                m,
		source:           src,
		scanTS:           "2026-11-30T00:00:00.000000000Z",
		progresso:        reg,
		cache:            make(map[string]string),
		serieCache:       make(map[string]serieResolvida),
		arquivosPorSerie: make(map[string]int),
		albuns:           novoCacheDeAlbuns(),
	}
	fatos := []fileFacts{
		{path: filepath.Join(root, "Springfield Tales", "Season 01", "Springfield Tales S01E02.mkv"),
			isSerie: true, serieID: serieID, serieConf: 100, hash: "hash-bom", size: 10, mtime: "2026-11-30T00:00:00Z"},
		{path: filepath.Join(root, "Springfield Tales", "Season 01", "Springfield Tales S01E03.mkv"),
			isSerie: true, serieID: "serie-que-nao-existe", serieConf: 100, hash: "hash-ruim", size: 10, mtime: "2026-11-30T00:00:00Z"},
	}
	if err := r.escreverLote(context.Background(), fatos); err != nil {
		t.Fatalf("a falha de um arquivo derrubou o lote (issue #139): %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file"); n != 2 {
		t.Errorf("media_file = %d, quero 2 (o do primeiro scan + o bom do lote)", n)
	}
	if r.problemas != 1 {
		t.Errorf("problemas = %d, quero 1", r.problemas)
	}
	achou := false
	for _, ev := range reg.Eventos() {
		if ev.Status == execqueue.EventoErro && strings.Contains(ev.Label, "S01E03") {
			achou = true
		}
	}
	if !achou {
		t.Fatalf("a falha de escrita não foi reportada: %+v", reg.Eventos())
	}
}
