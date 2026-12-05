package scanner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/library"
	"github.com/rafaelvieiras/my-media-db/internal/naming"
)

// criarSourceFilme creates a movie library rooted at dir.
func criarSourceFilme(t *testing.T, d *db.DB, dir string) library.Source {
	t.Helper()
	src, err := library.New(d).Criar(context.Background(), dir, "movie", "", nil, nil)
	if err != nil {
		t.Fatalf("criar source: %v", err)
	}
	if _, err := d.Write.ExecContext(context.Background(),
		"UPDATE library_source SET content_type='movies' WHERE id=?", src.ID); err != nil {
		t.Fatalf("marcar movies: %v", err)
	}
	src2, err := library.New(d).Obter(context.Background(), src.ID)
	if err != nil {
		t.Fatalf("reobter source: %v", err)
	}
	return src2
}

func criarFilme(t *testing.T, d *db.DB, id, titulo, release string) {
	t.Helper()
	if _, err := d.Write.ExecContext(context.Background(),
		`INSERT INTO entity (id, type, title, release_date, status) VALUES (?, 'movie', ?, ?, 'cataloged')`,
		id, titulo, release); err != nil {
		t.Fatalf("criar filme %q: %v", titulo, err)
	}
}

func semearArquivoFilme(t *testing.T, d *db.DB, id, entityID, path, sourceID string) {
	t.Helper()
	escrever(t, path)
	if _, err := d.Write.ExecContext(context.Background(),
		`INSERT INTO media_file (id, entity_id, path, state, library_source_id, match_confidence)
		 VALUES (?, ?, ?, 'present', ?, 100)`, id, entityID, path, sourceID); err != nil {
		t.Fatalf("semear media_file %q: %v", path, err)
	}
}

func contarFindingsMotivo(t *testing.T, d *db.DB, motivo string) int {
	t.Helper()
	var n int
	if err := d.Read.QueryRowContext(context.Background(),
		`SELECT count(*) FROM attach_finding WHERE reason = ?`, motivo).Scan(&n); err != nil {
		t.Fatalf("contar findings: %v", err)
	}
	return n
}

// TestRepararObraDivergenteReancora is the production shape measured on 2026-12-05: thirteen
// unrelated movie folders sat on the same entity with match_confidence = 100, the year gate blind
// to all of them because the year was never the problem. When the catalog already holds the work
// the folder names, the sweep repoints the files and clears the finding.
func TestRepararObraDivergenteReancora(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceFilme(t, d, root)

	criarFilme(t, d, "errada", "A Múmia", "1999-04-16")
	criarFilme(t, d, "certa", "RoboCop 3", "1993-01-01")
	semearArquivoFilme(t, d, "f1", "errada", filepath.Join(root, "RoboCop 3 (1993)", "RoboCop 3 (1993) 1080p.mkv"), src.ID)

	m := managerFake(t, d)
	res, err := m.RepararObraDivergente(ctx, src.ID)
	if err != nil {
		t.Fatalf("reparo: %v", err)
	}
	if res.Pastas != 1 || res.Reancoradas != 1 || res.Arquivos != 1 {
		t.Fatalf("resumo = %+v, quero 1 pasta reancorada com 1 arquivo", res)
	}
	var entityID string
	if err := d.Read.QueryRowContext(ctx, `SELECT entity_id FROM media_file WHERE id = 'f1'`).Scan(&entityID); err != nil {
		t.Fatalf("ler arquivo: %v", err)
	}
	if entityID != "certa" {
		t.Fatalf("entity do arquivo = %q, quero a obra que a pasta nomeia", entityID)
	}
	if n := contarFindingsMotivo(t, d, motivoObraDivergente); n != 0 {
		t.Fatalf("findings de obra divergente = %d, quero 0 (o catálogo resolveu)", n)
	}
}

// TestRepararObraDivergenteRegistraOFinding keeps the damage visible when the catalog cannot fix
// it: the folder names a work the catalog does not hold, so the sweep leaves the row (with the
// measure) instead of guessing.
func TestRepararObraDivergenteRegistraOFinding(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceFilme(t, d, root)

	criarFilme(t, d, "errada", "A Múmia", "1999-04-16")
	semearArquivoFilme(t, d, "f1", "errada", filepath.Join(root, "Django Livre (2012)", "Django_Livre_2012_720p.mp4"), src.ID)

	m := managerFake(t, d)
	res, err := m.RepararObraDivergente(ctx, src.ID)
	if err != nil {
		t.Fatalf("reparo: %v", err)
	}
	if res.Pastas != 1 || res.Reancoradas != 0 {
		t.Fatalf("resumo = %+v, quero 1 pasta divergente e nenhuma reancorada", res)
	}
	var dir, motivo, detalhe string
	if err := d.Read.QueryRowContext(ctx,
		`SELECT dir, reason, detail FROM attach_finding`).Scan(&dir, &motivo, &detalhe); err != nil {
		t.Fatalf("ler finding: %v", err)
	}
	if motivo != motivoObraDivergente {
		t.Fatalf("reason = %q, quero %q", motivo, motivoObraDivergente)
	}
	if dir != filepath.Join(root, "Django Livre (2012)") {
		t.Fatalf("dir = %q", dir)
	}
	if detalhe == "" {
		t.Fatal("o finding ficou sem a medida (título da pasta, entidade, similaridade)")
	}
}

// TestObraDivergenteSomeQuandoOPortaConcorda is the STATE rule: a row goes when the condition is
// gone, which here is the owner renaming the folder to agree -- no dismissal, no museum.
func TestObraDivergenteSomeQuandoOPortaConcorda(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceFilme(t, d, root)

	criarFilme(t, d, "ent", "A Múmia", "1999-04-16")
	// A folder that ALREADY agrees: no finding may be born, and a stale row must be removed.
	dir := filepath.Join(root, "A Múmia (1999)")
	semearArquivoFilme(t, d, "f1", "ent", filepath.Join(dir, "The.Mummy.720p.mkv"), src.ID)
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO attach_finding (entity_id, dir, reason, detail) VALUES ('ent', ?, ?, 'velho')`,
		dir, motivoObraDivergente); err != nil {
		t.Fatalf("semear finding: %v", err)
	}

	m := managerFake(t, d)
	if _, err := m.RepararObraDivergente(ctx, src.ID); err != nil {
		t.Fatalf("reparo: %v", err)
	}
	if n := contarFindingsMotivo(t, d, motivoObraDivergente); n != 0 {
		t.Fatalf("findings = %d, quero 0 (a pasta concorda com a entidade)", n)
	}
}

// TestObraDivergenteNaoMarcaPastaQueSoDifereNaPontuacao is the false-positive guard: a folder that
// carries the same work with a subtitle separator, an article or an accent must NOT be flagged.
// The production gap was wide (nothing between 70 and 85), so 80 is a safe floor.
func TestObraDivergenteNaoMarcaPastaQueSoDifereNaPontuacao(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceFilme(t, d, root)

	criarFilme(t, d, "ent", "O Senhor dos Anéis: O Retorno do Rei", "2003-12-17")
	semearArquivoFilme(t, d, "f1", "ent",
		filepath.Join(root, "O Senhor dos Anéis - O Retorno do Rei (2003)", "lotr3.mkv"), src.ID)

	m := managerFake(t, d)
	res, err := m.RepararObraDivergente(ctx, src.ID)
	if err != nil {
		t.Fatalf("reparo: %v", err)
	}
	if res.Pastas != 0 {
		t.Fatalf("resumo = %+v, a pasta é a mesma obra e não pode ser sinalizada", res)
	}
	if n := contarFindingsMotivo(t, d, motivoObraDivergente); n != 0 {
		t.Fatalf("findings = %d, quero 0", n)
	}
}

// TestRepararObraDivergenteCobreOsCaminhos exercises the paths the happy ones skip: the empty
// source, a folder whose name says nothing (nothing to compare), a folder of the same work but
// with no year in its name (there is nothing to look up in the catalog, so it stays a finding),
// and two files of one folder being moved together.
func TestRepararObraDivergenteCobreOsCaminhos(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceFilme(t, d, root)

	m := managerFake(t, d)
	if res, err := m.RepararObraDivergente(ctx, ""); err != nil || res.Pastas != 0 {
		t.Fatalf("source vazio = %+v, %v; quero nada", res, err)
	}

	criarFilme(t, d, "ent", "A Múmia", "1999-04-16")
	// A loose file in the root: the folder name is the root, which parses to no title.
	semearArquivoFilme(t, d, "solto", "ent", filepath.Join(root, "solto.mkv"), src.ID)
	// Two files of the same divergent folder, with no year in the name.
	dir := filepath.Join(root, "Django Livre")
	semearArquivoFilme(t, d, "f1", "ent", filepath.Join(dir, "parte1.mkv"), src.ID)
	semearArquivoFilme(t, d, "f2", "ent", filepath.Join(dir, "parte2.mkv"), src.ID)

	res, err := m.RepararObraDivergente(ctx, src.ID)
	if err != nil {
		t.Fatalf("reparo: %v", err)
	}
	if res.Pastas != 1 || res.Reancoradas != 0 || res.Arquivos != 0 {
		t.Fatalf("resumo = %+v, quero 1 pasta sinalizada e nada reancorado", res)
	}
	var detalhe string
	if err := d.Read.QueryRowContext(ctx, `SELECT detail FROM attach_finding WHERE reason = ?`,
		motivoObraDivergente).Scan(&detalhe); err != nil {
		t.Fatalf("ler finding: %v", err)
	}
	if !strings.Contains(detalhe, "2 arquivo(s)") {
		t.Fatalf("detalhe = %q, quero a contagem dos dois arquivos", detalhe)
	}
}

// TestRepararObraDivergenteLimpaOFindingDeObraQueJaNaoExiste covers the two cleanup branches: a
// row of a folder that no longer holds a file of that entity (the folder is gone) and a folder
// that now resolves to the very work the catalog holds (alvo == the current entity, nothing to
// repoint, only the row to clear).
func TestRepararObraDivergenteLimpaOFindingDeObraQueJaNaoExiste(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceFilme(t, d, root)

	criarFilme(t, d, "ent", "A Múmia", "1999-04-16")
	criarFilme(t, d, "outra", "Django Livre", "2012-01-01")
	// The folder names the work the entity ALREADY is: only the stale row has to go.
	dir := filepath.Join(root, "Django Livre (2012)")
	semearArquivoFilme(t, d, "f1", "outra", filepath.Join(dir, "django.mkv"), src.ID)
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO attach_finding (entity_id, dir, reason, detail) VALUES ('outra', ?, ?, 'velho')`,
		dir, motivoObraDivergente); err != nil {
		t.Fatalf("semear finding: %v", err)
	}
	// A row of a folder that no longer exists in this library.
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO attach_finding (entity_id, dir, reason, detail) VALUES ('ent', '/nao/existe/A Múmia', ?, 'orfao')`,
		motivoObraDivergente); err != nil {
		t.Fatalf("semear finding orfao: %v", err)
	}

	m := managerFake(t, d)
	res, err := m.RepararObraDivergente(ctx, src.ID)
	if err != nil {
		t.Fatalf("reparo: %v", err)
	}
	if res.Pastas != 0 {
		t.Fatalf("resumo = %+v, nenhuma pasta diverge", res)
	}
	var n int
	if err := d.Read.QueryRowContext(ctx,
		`SELECT count(*) FROM attach_finding WHERE dir = ?`, dir).Scan(&n); err != nil {
		t.Fatalf("contar: %v", err)
	}
	if n != 0 {
		t.Fatalf("a linha da pasta que concorda ficou: %d", n)
	}
}

// TestRepararObraDivergenteSemBiblioteca covers the missing-root branch: a source id that the
// library table does not know still sweeps (raizDaBiblioteca returns "") without panicking.
func TestRepararObraDivergenteSemBiblioteca(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	m := managerFake(t, d)
	if _, err := m.RepararObraDivergente(ctx, "00000000-0000-0000-0000-000000000000"); err != nil {
		t.Fatalf("reparo com fonte desconhecida: %v", err)
	}
}

// TestRepararObraDivergenteBestEffort proves the contract that the repair is best-effort: with the
// finding table unusable, the sweep still walks every folder and returns no error -- a failure to
// record the damage never undoes the repair of the next folder, and never breaks the post-scan.
func TestRepararObraDivergenteBestEffort(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceFilme(t, d, root)

	criarFilme(t, d, "ent", "A Múmia", "1999-04-16")
	semearArquivoFilme(t, d, "f1", "ent", filepath.Join(root, "RoboCop 3 (1993)", "robo.mkv"), src.ID)
	if _, err := d.Write.ExecContext(ctx, `DROP TABLE attach_finding`); err != nil {
		t.Fatalf("derrubar a tabela: %v", err)
	}

	m := managerFake(t, d)
	res, err := m.RepararObraDivergente(ctx, src.ID)
	if err != nil {
		t.Fatalf("o reparo não pode falhar quando só o registro falha: %v", err)
	}
	if res.Pastas != 1 {
		t.Fatalf("resumo = %+v, quero a pasta visitada mesmo sem a tabela", res)
	}
}

// TestRepararObraDivergenteLimpezaBestEffort is the same contract on the delete side: a folder that
// now agrees has its stale row removed, and an unusable table only logs.
func TestRepararObraDivergenteLimpezaBestEffort(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceFilme(t, d, root)

	criarFilme(t, d, "ent", "A Múmia", "1999-04-16")
	semearArquivoFilme(t, d, "f1", "ent", filepath.Join(root, "A Múmia (1999)", "mumia.mkv"), src.ID)
	if _, err := d.Write.ExecContext(ctx, `DROP TABLE attach_finding`); err != nil {
		t.Fatalf("derrubar a tabela: %v", err)
	}
	m := managerFake(t, d)
	if res, err := m.RepararObraDivergente(ctx, src.ID); err != nil || res.Pastas != 0 {
		t.Fatalf("resumo = %+v, %v; quero a pasta que concorda sem erro", res, err)
	}
}

// TestRepararObraDivergenteSemLeitura returns the read error instead of pretending the library is
// clean: without the files there is nothing to sweep, and silence would look like success.
func TestRepararObraDivergenteSemLeitura(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceFilme(t, d, root)
	if _, err := d.Write.ExecContext(ctx, `DROP TABLE media_file`); err != nil {
		t.Fatalf("derrubar a tabela: %v", err)
	}
	m := managerFake(t, d)
	if _, err := m.RepararObraDivergente(ctx, src.ID); err == nil {
		t.Fatal("sem a tabela de arquivos o reparo tem de devolver o erro")
	}
}

// TestReancorarObraBestEffort: if the repoint fails, the folder is not claimed as repaired -- it
// falls through to the finding, so the damage stays visible instead of quietly "fixed".
func TestReancorarObraBestEffort(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceFilme(t, d, root)

	criarFilme(t, d, "errada", "A Múmia", "1999-04-16")
	criarFilme(t, d, "certa", "RoboCop 3", "1993-01-01")
	semearArquivoFilme(t, d, "f1", "errada", filepath.Join(root, "RoboCop 3 (1993)", "robo.mkv"), src.ID)
	if _, err := d.Write.ExecContext(ctx, `DROP TABLE media_file`); err != nil {
		t.Fatalf("derrubar a tabela: %v", err)
	}

	m := managerFake(t, d)
	o := obraDeFilme{entityID: "errada", entityTitle: "A Múmia", dir: filepath.Join(root, "RoboCop 3 (1993)"),
		arquivos: []arquivoDeReparo{{id: "f1", path: filepath.Join(root, "RoboCop 3 (1993)", "robo.mkv")}}}
	if m.reancorarObra(ctx, o, naming.Info{Title: "RoboCop 3", Year: 1993}) {
		t.Fatal("sem conseguir gravar, o reparo não pode dizer que reancorou")
	}
}
