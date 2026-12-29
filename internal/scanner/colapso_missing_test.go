package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
)

// semearEntidadeMin cria uma entity minima (type/title) para os testes de SQL direto.
func semearEntidadeMin(t *testing.T, q *sqlcgen.Queries, id, typ, title string) {
	t.Helper()
	if _, err := q.CriarEntity(context.Background(), sqlcgen.CriarEntityParams{
		ID: id, Type: typ, Title: title,
	}); err != nil {
		t.Fatalf("criar entity %s: %v", id, err)
	}
}

// TestColapsoMissingFilmeSubstituido: o arquivo antigo sumiu e outro release do mesmo
// filme chegou na mesma vaga (mesma entity, sem rotulo de versao). No fim do scan a
// linha 'missing' e apagada -- o arquivo novo e o substituto, nao um segundo item
// (ADR-0060).
func TestColapsoMissingFilmeSubstituido(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	pasta := filepath.Join(root, "Filme (2020)")
	antigo := filepath.Join(pasta, "Filme (2020).mkv")
	escrever(t, antigo)

	m := managerFake(t, d)
	src := criarSource(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 1: %v", err)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='present'"); n != 1 {
		t.Fatalf("scan 1: present=%d, quero 1", n)
	}

	// O release antigo sai; o novo chega com outro conteudo e outro nome, mesma vaga
	// (sem rotulo de versao: " remux" nao e versao).
	if err := os.Remove(antigo); err != nil {
		t.Fatal(err)
	}
	escrever(t, filepath.Join(pasta, "Filme (2020) remux.mkv"))
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 2: %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='missing'"); n != 0 {
		t.Errorf("missing após substituição = %d, quero 0 (a linha substituída colapsa)", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file"); n != 1 {
		t.Errorf("media_file = %d, quero 1 (o substituto)", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM entity"); n != 1 {
		t.Errorf("entity = %d, quero 1 (a identidade é a mesma)", n)
	}
}

// TestColapsoNaoAconteceEntreVersoesDiferentes: o dono apagou a versao 1080p e manteve
// a 2160p. A 2160p NAO substitui a 1080p (ADR-0050): a linha missing fica.
func TestColapsoNaoAconteceEntreVersoesDiferentes(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	pasta := filepath.Join(root, "Movie (2019)")
	ficou := filepath.Join(pasta, "Movie (2019) - 2160p.mkv")
	sumiu := filepath.Join(pasta, "Movie (2019) - 1080p.mkv")
	escrever(t, ficou)
	escrever(t, sumiu)

	m := managerFake(t, d)
	src := criarSource(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 1: %v", err)
	}
	if err := os.Remove(sumiu); err != nil {
		t.Fatal(err)
	}
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 2: %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='missing'"); n != 1 {
		t.Errorf("missing = %d, quero 1 (versão diferente não substitui)", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='present'"); n != 1 {
		t.Errorf("present = %d, quero 1", n)
	}
}

// TestColapsoMissingEpisodioSubstituido: o episódio continua o mesmo (mesmo vínculo
// tv_episode), só mudou o arquivo. A linha missing antiga colapsa e o vínculo do
// arquivo novo com o episódio permanece.
func TestColapsoMissingEpisodioSubstituido(t *testing.T) {
	d := abrirDB(t)
	root := t.TempDir()
	pasta := filepath.Join(root, "Springfield Tales", "Season 01")
	antigo := filepath.Join(pasta, "Springfield Tales S01E01.mkv")
	escrever(t, antigo)

	m := managerSerieAutoImport(t, d)
	src := criarSourceSerie(t, d, root)
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 1: %v", err)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='present'"); n != 1 {
		t.Fatalf("scan 1: present=%d, quero 1", n)
	}
	ep := epIDPorTmdb(t, d, "101")

	if err := os.Remove(antigo); err != nil {
		t.Fatal(err)
	}
	escrever(t, filepath.Join(pasta, "Springfield Tales - S01E01 - Replacement.mkv"))
	if err := scanSync(t, m, src); err != nil {
		t.Fatalf("scan 2: %v", err)
	}

	if n := contar(t, d, "SELECT count(*) FROM media_file WHERE state='missing'"); n != 0 {
		t.Errorf("missing = %d, quero 0 (o episódio já tem arquivo presente)", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file"); n != 1 {
		t.Errorf("media_file = %d, quero 1", n)
	}
	if n := contar(t, d, "SELECT count(*) FROM media_file_entity WHERE entity_id=? AND kind='tv_episode'", ep); n != 1 {
		t.Errorf("vínculos com o episódio = %d, quero 1", n)
	}
}

// TestColapsoRangeParcialNaoColapsa (regra do SQL): um arquivo de range que cobre dois
// episódios (E01 e E02) só colapsa quando UM arquivo presente cobre os DOIS vínculos.
// Se o presente cobre só E01, o missing fica (E02 não tem substituto).
func TestColapsoRangeParcialNaoColapsa(t *testing.T) {
	d := abrirDB(t)
	q := sqlcgen.New(d.Write)
	ctx := context.Background()
	src := criarSource(t, d, t.TempDir())
	semearEntidadeMin(t, q, "serie-1", "tv", "Show")
	semearEntidadeMin(t, q, "ep-1", "episode", "Ep 1")
	semearEntidadeMin(t, q, "ep-2", "episode", "Ep 2")

	mk := func(id, path, state, mtime string) {
		t.Helper()
		if _, err := q.CriarMediaFile(ctx, sqlcgen.CriarMediaFileParams{
			ID: id, EntityID: "serie-1", Path: path, State: state,
		}); err != nil {
			t.Fatalf("criar media_file %s: %v", id, err)
		}
	}
	mk("mf-range", "/lib/Show/Season 01/Show S01E01-E02.mkv", "missing", "")
	mk("mf-parcial", "/lib/Show/Season 01/Show S01E01.mkv", "present", "")
	mk("mf-completo", "/lib/Show/Season 01/Show S01E01-E02 v2.mkv", "present", "")
	if _, err := d.Write.ExecContext(ctx,
		"UPDATE media_file SET library_source_id=? WHERE id IN ('mf-range','mf-parcial','mf-completo')", src.ID); err != nil {
		t.Fatal(err)
	}
	for _, l := range []struct{ file, ent, kind string }{
		{"mf-range", "ep-1", "tv_episode"},
		{"mf-range", "ep-2", "tv_episode"},
		{"mf-parcial", "ep-1", "tv_episode"},
		{"mf-completo", "ep-1", "tv_episode"},
		{"mf-completo", "ep-2", "tv_episode"},
	} {
		if err := q.CriarVinculoEntidade(ctx, sqlcgen.CriarVinculoEntidadeParams{
			MediaFileID: l.file, EntityID: l.ent, Kind: l.kind, Ordinal: 0,
		}); err != nil {
			t.Fatalf("vínculo %v: %v", l, err)
		}
	}

	// Remove o vínculo "completo" para testar só o parcial: o range não pode colapsar
	// enquanto o único presente cobrir apenas E01.
	if _, err := d.Write.ExecContext(ctx, "DELETE FROM media_file_entity WHERE media_file_id='mf-completo'"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, "DELETE FROM media_file WHERE id='mf-completo'"); err != nil {
		t.Fatal(err)
	}
	n, err := q.ColapsarMissingSubstituidos(ctx, nsOpt(src.ID))
	if err != nil {
		t.Fatalf("colapsar: %v", err)
	}
	if n != 0 {
		t.Errorf("colapsou %d linha(s) com cobertura parcial de range, quero 0", n)
	}
	if c := contar(t, d, "SELECT count(*) FROM media_file WHERE id='mf-range' AND state='missing'"); c != 1 {
		t.Errorf("o range missing sumiu com cobertura parcial")
	}
}

// TestColapsoEscopoDaFonte: a regra só apaga 'missing' da fonte escaneada; um missing
// de outra fonte com vaga presente fica (cada fonte cuida do próprio fechamento).
func TestColapsoEscopoDaFonte(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	q := sqlcgen.New(d.Write)
	src := criarSource(t, d, t.TempDir())
	semearEntidadeMin(t, q, "movie-1", "movie", "Movie")

	for _, f := range []struct{ id, path, state string }{
		{"mf-a-missing", "/lib/Filme (2020)/old.mkv", "missing"},
		{"mf-a-present", "/lib/Filme (2020)/new.mkv", "present"},
		{"mf-b-missing", "/lib/Filme (2020)/other.mkv", "missing"},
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

	n, err := q.ColapsarMissingSubstituidos(ctx, nsOpt(src.ID))
	if err != nil {
		t.Fatalf("colapsar: %v", err)
	}
	if n != 1 {
		t.Errorf("colapsou %d, quero 1 (só o missing da fonte escaneada)", n)
	}
	if c := contar(t, d, "SELECT count(*) FROM media_file WHERE id='mf-b-missing'"); c != 1 {
		t.Errorf("o missing de outra fonte foi apagado")
	}
}
