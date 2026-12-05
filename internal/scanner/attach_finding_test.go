package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestScanRegistraFindingDePastaSemAno is the case a year rule cannot reach (issue #155): the
// folder states no year, so nothing contradicts the entity -- and nothing confirms it either.
// The attach happens (the title matches a catalogued series), and the missing evidence is
// RECORDED, which is what puts the item in the review queue.
//
// Measured in production: `Series/Batman` (1966, no year on disk) is attached to the catalogued
// *Batman* of 2004 with match_confidence = 100 and 121 files.
func TestScanRegistraFindingDePastaSemAno(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "Batman", "Season 01", "Batman S01E01.mkv"))

	semearSerieCatalogada(t, d, "serie-batman-2004", "Batman", "2004-09-11")

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan: %v", err)
	}

	// The attach itself is unchanged: the folder still feeds the catalogued series (nothing
	// contradicted it, and guessing otherwise would be worse).
	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE entity_id = ?", "serie-batman-2004"); n != 1 {
		t.Fatalf("a série catalogada recebeu %d arquivo(s), quero 1 (o attach continua)", n)
	}

	var reason, detail, dir string
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT reason, detail, dir FROM attach_finding WHERE entity_id = ?", "serie-batman-2004").
		Scan(&reason, &detail, &dir); err != nil {
		t.Fatalf("o finding da pasta sem ano não foi gravado: %v", err)
	}
	if reason != motivoPastaSemAno {
		t.Fatalf("reason = %q, quero %q", reason, motivoPastaSemAno)
	}
	if filepath.Base(dir) != "Batman" {
		t.Fatalf("dir = %q, quero a pasta da série", dir)
	}
	if detail == "" {
		t.Fatal("detail vazio: o finding tem de explicar o que faltou (o ano da pasta)")
	}
}

// TestScanNaoRegistraFindingQuandoOPastaTemAno keeps the finding meaningful: a folder that
// states a year which AGREES with the entity proved the identity, so there is nothing to
// record. (A folder that contradicts is refused before this point -- ADR-0051.)
func TestScanNaoRegistraFindingQuandoOPastaTemAno(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "A Família Addams (1964)", "Temporada 01", "A Família Addams - S01E01.mkv"))

	semearSerieCatalogada(t, d, "serie-addams-1964", "A Família Addams", "1964-09-18")

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan: %v", err)
	}
	if n := contar(t, d, "SELECT count(*) FROM attach_finding"); n != 0 {
		t.Fatalf("attach_finding = %d, quero 0 (a pasta declarou o ano)", n)
	}
}

// TestScanNaoRegistraFindingQuandoAEntidadeNaoTemAno is the other side of the comparison: with
// no year on EITHER side there is nothing missing -- both are silent, and a finding here would
// be noise on every undated folder of the library.
func TestScanNaoRegistraFindingQuandoAEntidadeNaoTemAno(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "Série Sem Ano", "Season 01", "Série Sem Ano S01E01.mkv"))

	semearSerieCatalogada(t, d, "serie-sem-ano", "Série Sem Ano", "")

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan: %v", err)
	}
	if n := contar(t, d, "SELECT count(*) FROM attach_finding"); n != 0 {
		t.Fatalf("attach_finding = %d, quero 0 (nenhum dos dois lados tem ano)", n)
	}
}

// TestScanRecontaOAttemptsDoFinding proves the row is STATE, not a log: a second scan of the
// same folder in the same condition increments `attempts` and keeps `first_seen`, instead of
// piling up rows.
func TestScanRecontaOAttemptsDoFinding(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "Batman", "Season 01", "Batman S01E01.mkv"))

	semearSerieCatalogada(t, d, "serie-batman-2004", "Batman", "2004-09-11")

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	for i := 1; i <= 2; i++ {
		if err := scanSync(t, m, src); err != nil {
			t.Fatalf("scan %d: %v", i, err)
		}
	}

	if n := contar(t, d, "SELECT count(*) FROM attach_finding"); n != 1 {
		t.Fatalf("attach_finding = %d linhas, quero 1 (uma por entidade e pasta)", n)
	}
	if n := contar(t, d, "SELECT attempts FROM attach_finding"); n != 2 {
		t.Fatalf("attempts = %d, quero 2", n)
	}
}

// TestScanRemoveFindingQuandoOPastaGanhaAno proves the finding is STATE: the folder is renamed
// with the year it was missing, the next scan re-evaluates the attach, and the row disappears.
// A finding that outlived its condition would turn the review queue into a museum.
func TestScanRemoveFindingQuandoOPastaGanhaAno(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	escrever(t, filepath.Join(root, "Batman", "Season 01", "Batman S01E01.mkv"))

	semearSerieCatalogada(t, d, "serie-batman-2004", "Batman", "2004-09-11")

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 1: %v", err)
	}
	if n := contar(t, d, "SELECT count(*) FROM attach_finding"); n != 1 {
		t.Fatalf("attach_finding = %d depois do primeiro scan, quero 1", n)
	}

	// The owner renames the SERIES folder with the year it always had. The path on disk is read
	// from the catalog, because the scan is what decides where the library root lands.
	var caminho string
	if err := d.Read.QueryRowContext(context.Background(),
		"SELECT path FROM media_file WHERE state = 'present'").Scan(&caminho); err != nil {
		t.Fatalf("ler o caminho do arquivo: %v", err)
	}
	pastaAntiga := filepath.Dir(filepath.Dir(caminho)) // <raiz>/Batman
	pastaNova := pastaAntiga + " (2004)"
	if err := os.Rename(pastaAntiga, pastaNova); err != nil {
		t.Fatalf("renomear a pasta da série: %v", err)
	}
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 2: %v", err)
	}
	if n := contar(t, d, "SELECT count(*) FROM attach_finding"); n != 0 {
		t.Fatalf("attach_finding = %d depois de a pasta declarar o ano, quero 0", n)
	}
}
