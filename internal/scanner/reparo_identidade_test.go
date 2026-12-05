package scanner

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/enrich"
	"github.com/rafaelvieiras/my-media-db/internal/naming"
)

// semearSerieComArvore inserts a RESOLVED series with one season and the episodes `eps`,
// straight in the database: the repair only needs the tree to match the files of the folder
// (it never goes to the provider -- the tree repair is the scan's business, not this one's).
func semearSerieComArvore(t *testing.T, d *db.DB, id, titulo, release string, eps []int) {
	t.Helper()
	ctx := context.Background()
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO entity (id, type, title, release_date, status)
		VALUES (?, 'tv', ?, ?, 'cataloged')`, id, titulo, release); err != nil {
		t.Fatalf("serie %s: %v", id, err)
	}
	tempID := id + "-t1"
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO entity (id, type, title, status)
		VALUES (?, 'season', 'Temporada 1', 'cataloged')`, tempID); err != nil {
		t.Fatalf("temporada %s: %v", id, err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO entity_relation (id, parent_id, child_id, kind, sort_index)
		VALUES (?, ?, ?, 'tv_season', 1)`, id+"-rt", id, tempID); err != nil {
		t.Fatalf("rel temporada %s: %v", id, err)
	}
	for _, n := range eps {
		epID := fmt.Sprintf("%s-e%d", id, n)
		ext := fmt.Sprintf(`{"core.tv@1":{"numbering":{"official":{"season":1,"number":%d}}}}`, n)
		if _, err := d.Write.ExecContext(ctx, `INSERT INTO entity (id, type, title, status, extension_data_json)
			VALUES (?, 'episode', ?, 'cataloged', ?)`, epID, fmt.Sprintf("Episódio %d", n), ext); err != nil {
			t.Fatalf("episódio %s: %v", epID, err)
		}
		if _, err := d.Write.ExecContext(ctx, `INSERT INTO entity_relation (id, parent_id, child_id, kind, sort_index)
			VALUES (?, ?, ?, 'tv_episode', ?)`, epID+"-r", tempID, epID, n); err != nil {
			t.Fatalf("rel episódio %s: %v", epID, err)
		}
	}
}

// importerQueSoConhece is a SerieImporter that answers a FIXED identity only when the folder's
// own year matches: exactly the door the repair goes through, without a provider.
type importerQueSoConhece struct {
	ano  int
	id   string
	veio []enrich.AlvoSerie
}

func (s *importerQueSoConhece) ImportarSeriePorNome(_ context.Context, alvo enrich.AlvoSerie, _ []string, _ string) (string, error) {
	s.veio = append(s.veio, alvo)
	if alvo.Ano != s.ano {
		return "", enrich.ErrSerieNaoEncontrada
	}
	return s.id, nil
}

func (s *importerQueSoConhece) ImportarSeriePorID(_ context.Context, _, _ string, _ []string) (string, error) {
	return "", enrich.ErrSerieNaoEncontrada
}

// TestRepararAttachContraditorioRearquina is the repair of the damage #155 measured: a folder
// that states 1992 keeps its files on the 1964 series. The pass re-reads the folder's own name,
// resolves it again WITH the year, and moves the files to the right series, rebuilding the
// episode links (and dropping the links of the identity that is gone).
func TestRepararAttachContraditorioRearquina(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	pasta := filepath.Join(root, "A Família Addams (1992)")
	arq := filepath.Join(pasta, "Temporada 01", "A Família Addams - S01E01.mkv")
	escrever(t, arq)

	// The wrong identity (1964) owns the file; the right one (1992) exists with its tree.
	semearSerieComArvore(t, d, "serie-1964", "A Família Addams", "1964-09-18", []int{1, 2})
	semearSerieComArvore(t, d, "serie-1992", "A Família Addams", "1992-09-12", []int{1, 2})
	src := criarSourceSerie(t, d, root)
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO media_file (id, entity_id, path, state, match_confidence, library_source_id)
		 VALUES ('mf-1', 'serie-1964', ?, 'present', 100, ?)`, arq, src.ID); err != nil {
		t.Fatalf("media_file: %v", err)
	}
	// The link the old identity derived points at a 1964 episode.
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO media_file_entity (media_file_id, entity_id, kind, ordinal)
		 VALUES ('mf-1', 'serie-1964-e1', 'tv_episode', 0)`); err != nil {
		t.Fatalf("vínculo antigo: %v", err)
	}

	m := managerFake(t, d)
	m.ConfigurarSeries(&importerQueSoConhece{ano: 1992, id: "serie-1992"}, func(context.Context) []string {
		return []string{"en"}
	})

	rep, err := m.RepararAttachContraditorio(ctx, src.ID, []string{"en"})
	if err != nil {
		t.Fatalf("reparo: %v", err)
	}
	if rep.Pastas != 1 || rep.Series != 1 || rep.Arquivos != 1 {
		t.Fatalf("reparo = %+v, quero 1 pasta, 1 série, 1 arquivo", rep)
	}

	if n := contar(t, d, `SELECT count(*) FROM media_file WHERE id='mf-1' AND entity_id='serie-1992'`); n != 1 {
		t.Fatal("o arquivo não foi movido para a série de 1992")
	}
	if n := contar(t, d, `SELECT count(*) FROM media_file_entity WHERE media_file_id='mf-1' AND entity_id='serie-1964-e1'`); n != 0 {
		t.Fatal("o vínculo com o episódio da identidade antiga sobrou")
	}
	if n := contar(t, d, `SELECT count(*) FROM media_file_entity WHERE media_file_id='mf-1' AND entity_id='serie-1992-e1'`); n != 1 {
		t.Fatal("o vínculo com o episódio da identidade NOVA não foi criado")
	}
	// The old identity keeps its own tree: the repair moves FILES, it never deletes a show.
	if n := contar(t, d, `SELECT count(*) FROM entity WHERE id IN ('serie-1964-e1','serie-1964-e2')`); n != 2 {
		t.Fatalf("a árvore da série de 1964 foi alterada (%d episódios restantes)", n)
	}
}

// TestRepararAttachNaoMexeNoQueEstaCerto keeps the pass honest: a folder whose year agrees with
// the entity is not touched, and neither is one that states no year (that is the review finding,
// not a repair).
func TestRepararAttachNaoMexeNoQueEstaCerto(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()

	semearSerieComArvore(t, d, "serie-1964", "A Família Addams", "1964-09-18", []int{1})
	src := criarSourceSerie(t, d, root)

	// Correct folder: same year.
	certo := filepath.Join(root, "A Família Addams (1964)", "Temporada 01", "A Família Addams - S01E01.mkv")
	escrever(t, certo)
	// Yearless folder: nothing contradicts anything.
	semAno := filepath.Join(root, "A Família Addams", "Temporada 01", "A Família Addams - S01E02.mkv")
	escrever(t, semAno)
	for i, p := range []string{certo, semAno} {
		if _, err := d.Write.ExecContext(ctx,
			`INSERT INTO media_file (id, entity_id, path, state, match_confidence, library_source_id)
			 VALUES (?, 'serie-1964', ?, 'present', 100, ?)`, fmt.Sprintf("mf-%d", i), p, src.ID); err != nil {
			t.Fatalf("media_file: %v", err)
		}
	}

	m := managerFake(t, d)
	stub := &importerQueSoConhece{ano: 1992, id: "serie-1992"}
	m.ConfigurarSeries(stub, func(context.Context) []string { return []string{"en"} })

	rep, err := m.RepararAttachContraditorio(ctx, src.ID, []string{"en"})
	if err != nil {
		t.Fatalf("reparo: %v", err)
	}
	if rep.Pastas != 0 || rep.Arquivos != 0 {
		t.Fatalf("reparo = %+v, quero nada tocado", rep)
	}
	if len(stub.veio) != 0 {
		t.Fatalf("o reparo consultou o importador para uma pasta sem contradição: %+v", stub.veio)
	}
	if n := contar(t, d, `SELECT count(*) FROM media_file WHERE entity_id='serie-1964'`); n != 2 {
		t.Fatalf("os arquivos saíram da série certa (%d restantes)", n)
	}
}

// TestRepararAttachRegistraAnoDivergente covers the shape the production scan found on
// 2026-12-05: `As Tartarugas Ninjas (1983)` with 91 files on the 2012 series. The year
// contradicts and the provider settles nothing, so the folder stays where it is -- but it must not
// stay SILENT: the contradiction becomes a finding the review queue can show.
func TestRepararAttachRegistraAnoDivergente(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	arq := filepath.Join(root, "As Tartarugas Ninjas (1983)", "Temporada 01", "As Tartarugas Ninjas - S01E01.mkv")
	escrever(t, arq)

	semearSerieComArvore(t, d, "serie-2012", "As Tartarugas Ninjas", "2012-09-28", []int{1})
	src := criarSourceSerie(t, d, root)
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO media_file (id, entity_id, path, state, match_confidence, library_source_id)
		 VALUES ('mf-1', 'serie-2012', ?, 'present', 100, ?)`, arq, src.ID); err != nil {
		t.Fatalf("media_file: %v", err)
	}

	m := managerFake(t, d)
	// The provider knows the title, but never with the year the folder states.
	m.ConfigurarSeries(&importerQueSoConhece{ano: 1987, id: "serie-1987"}, func(context.Context) []string {
		return []string{"en"}
	})

	rep, err := m.RepararAttachContraditorio(ctx, src.ID, []string{"en"})
	if err != nil {
		t.Fatalf("reparo: %v", err)
	}
	if rep.Pastas != 1 || rep.Series != 0 || rep.Arquivos != 0 {
		t.Fatalf("reparo = %+v, quero 1 pasta contraditória e nada movido", rep)
	}
	var motivo, detalhe string
	if err := d.Read.QueryRowContext(ctx,
		`SELECT reason, coalesce(detail,'') FROM attach_finding WHERE entity_id='serie-2012'`).Scan(&motivo, &detalhe); err != nil {
		t.Fatalf("finding não registrado: %v", err)
	}
	if motivo != motivoAnoDivergente {
		t.Fatalf("motivo = %q, quero %q", motivo, motivoAnoDivergente)
	}
	if !strings.Contains(detalhe, "1983") || !strings.Contains(detalhe, "2012") {
		t.Fatalf("detalhe = %q, quero os dois anos", detalhe)
	}

	// The repair is idempotent, and the finding does not multiply.
	if _, err := m.RepararAttachContraditorio(ctx, src.ID, []string{"en"}); err != nil {
		t.Fatalf("segundo reparo: %v", err)
	}
	if n := contar(t, d, `SELECT count(*) FROM attach_finding WHERE reason='ano_divergente'`); n != 1 {
		t.Fatalf("findings = %d, quero 1", n)
	}
}

// TestAnoDivergenteSomeQuandoOPortaCorrige is the state rule: the row exists while the
// contradiction exists. Renaming the folder to the entity's year (or dropping the year) removes
// it -- a finding that outlives its condition would make the queue a museum.
func TestAnoDivergenteSomeQuandoOPortaCorrige(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	dir := filepath.Join(root, "As Tartarugas Ninjas (1983)")
	arq := filepath.Join(dir, "Temporada 01", "As Tartarugas Ninjas - S01E01.mkv")
	escrever(t, arq)

	semearSerieComArvore(t, d, "serie-2012", "As Tartarugas Ninjas", "2012-09-28", []int{1})
	src := criarSourceSerie(t, d, root)
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO media_file (id, entity_id, path, state, match_confidence, library_source_id)
		 VALUES ('mf-1', 'serie-2012', ?, 'present', 100, ?)`, arq, src.ID); err != nil {
		t.Fatalf("media_file: %v", err)
	}
	m := managerFake(t, d)
	m.ConfigurarSeries(&importerQueSoConhece{ano: 1987, id: "serie-1987"}, func(context.Context) []string {
		return []string{"en"}
	})
	if _, err := m.RepararAttachContraditorio(ctx, src.ID, []string{"en"}); err != nil {
		t.Fatalf("reparo: %v", err)
	}
	if n := contar(t, d, `SELECT count(*) FROM attach_finding WHERE reason='ano_divergente'`); n != 1 {
		t.Fatalf("o finding inicial não foi registrado (%d)", n)
	}

	// The owner renames the folder so it agrees with the identity; the file moves with it.
	novo := filepath.Join(root, "As Tartarugas Ninjas (2012)", "Temporada 01", "As Tartarugas Ninjas - S01E01.mkv")
	escrever(t, novo)
	if _, err := d.Write.ExecContext(ctx, `UPDATE media_file SET path=? WHERE id='mf-1'`, novo); err != nil {
		t.Fatalf("renomear: %v", err)
	}
	if _, err := m.RepararAttachContraditorio(ctx, src.ID, []string{"en"}); err != nil {
		t.Fatalf("reparo 2: %v", err)
	}
	if n := contar(t, d, `SELECT count(*) FROM attach_finding WHERE reason='ano_divergente'`); n != 0 {
		t.Fatalf("o finding sobreviveu à correção da pasta (%d)", n)
	}
}

// TestScanNaoApagaFindingDeAnoDivergente keeps the two reasons from erasing each other: the scan
// owns `pasta_sem_ano`, the repair owns `ano_divergente`.
func TestScanNaoApagaFindingDeAnoDivergente(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	m := managerFake(t, d)
	// A folder that EXISTS on disk: a finding whose folder is gone is stale for every reason, and
	// the scan drops it -- which is not what this test is about.
	dir := filepath.Join(t.TempDir(), "Some Show (1983)")
	escrever(t, filepath.Join(dir, "Temporada 01", "Some Show - S01E01.mkv"))
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO entity (id, type, title, release_date, status) VALUES ('s','tv','Some Show','2012-09-28','cataloged')`); err != nil {
		t.Fatalf("entity: %v", err)
	}
	// The folder has a real file of the entity: a finding that names an empty folder is stale by
	// its own rule and the scan would rightly drop it.
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO media_file (id, entity_id, path, state) VALUES ('mf-1','s',?, 'present')`,
		filepath.Join(dir, "Temporada 01", "Some Show - S01E01.mkv")); err != nil {
		t.Fatalf("media_file: %v", err)
	}
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO attach_finding (entity_id, dir, reason) VALUES ('s', ?, ?)`, dir, motivoAnoDivergente); err != nil {
		t.Fatalf("finding: %v", err)
	}

	// The scan visits the folder, which DOES state a year.
	r := &scanRun{m: m}
	r.registrarFindingDeAttach(ctx, "s", dir, naming.Info{Title: "Some Show", Year: 1983})

	if n := contar(t, d, `SELECT count(*) FROM attach_finding WHERE reason='ano_divergente'`); n != 1 {
		t.Fatal("o scan apagou o finding de ano divergente, que não é dele")
	}
}

// TestReconciliarPastaSemAnoDescartaORuido is the quality of the signal: in a library where
// folders rarely declare a year, "no year" is the normal state. The finding stays only when
// something else already suggests the attach is wrong -- a title that is not the entity's, or a
// folder that holds more files than the show has episodes.
func TestReconciliarPastaSemAnoDescartaORuido(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceSerie(t, d, root)

	// Three series, each with ONE episode in its tree.
	semearSerieComArvore(t, d, "serie-ok", "The Sopranos", "1999-01-10", []int{1})
	semearSerieComArvore(t, d, "serie-vol", "Batman", "2004-09-11", []int{1})
	semearSerieComArvore(t, d, "serie-tit", "Os Padrinhos Mágicos", "2001-03-30", []int{1})

	type caso struct {
		entityID, pasta, arquivo string
		arquivos                 int
	}
	casos := []caso{
		// Boring: exact title, one file, one episode. Nothing to review.
		{"serie-ok", "The Sopranos", "The Sopranos - S01E01.mkv", 1},
		// Suspicious by SIZE: the folder of the 1966 show on the 2004 series (121 > 65 in
		// production; 2 > 1 here).
		{"serie-vol", "Batman", "Batman - S01E01.mkv", 2},
		// Suspicious by TITLE: the folder names something else.
		{"serie-tit", "Padrinhos Mágicos", "Padrinhos Mágicos - S01E01.mkv", 1},
	}
	for _, c := range casos {
		dir := filepath.Join(root, c.pasta)
		for i := 0; i < c.arquivos; i++ {
			p := filepath.Join(dir, "Temporada 01", c.arquivo)
			if i > 0 {
				p = filepath.Join(dir, "Temporada 01", fmt.Sprintf("%s-%d", c.arquivo, i))
			}
			escrever(t, p)
			if _, err := d.Write.ExecContext(ctx,
				`INSERT INTO media_file (id, entity_id, path, state, library_source_id)
				 VALUES (?, ?, ?, 'present', ?)`, fmt.Sprintf("mf-%s-%d", c.entityID, i), c.entityID, p, src.ID); err != nil {
				t.Fatalf("media_file: %v", err)
			}
		}
		if _, err := d.Write.ExecContext(ctx,
			`INSERT INTO attach_finding (entity_id, dir, reason, detail) VALUES (?, ?, ?, 'x')`,
			c.entityID, dir, motivoPastaSemAno); err != nil {
			t.Fatalf("finding: %v", err)
		}
	}

	m := managerFake(t, d)
	m.ConfigurarSeries(&importerQueSoConhece{ano: 1999, id: "serie-ok"}, func(context.Context) []string {
		return []string{"en"}
	})
	if _, err := m.RepararAttachContraditorio(ctx, src.ID, []string{"en"}); err != nil {
		t.Fatalf("reparo: %v", err)
	}

	if n := contar(t, d, `SELECT count(*) FROM attach_finding WHERE reason='pasta_sem_ano' AND entity_id='serie-ok'`); n != 0 {
		t.Fatal("a pasta certa e sem sinal continua na fila (ruído)")
	}
	for _, id := range []string{"serie-vol", "serie-tit"} {
		if n := contar(t, d, `SELECT count(*) FROM attach_finding WHERE reason='pasta_sem_ano' AND entity_id='`+id+`'`); n != 1 {
			t.Fatalf("%s: o finding com sinal foi apagado", id)
		}
	}
	var det string
	if err := d.Read.QueryRowContext(ctx,
		`SELECT coalesce(detail,'') FROM attach_finding WHERE entity_id='serie-vol'`).Scan(&det); err != nil {
		t.Fatalf("detail: %v", err)
	}
	if !strings.Contains(det, "arquivo") || !strings.Contains(det, "episodio") {
		t.Fatalf("detalhe = %q, quero a medida do tamanho", det)
	}
}

// TestExcessoPorTemporada catches the flagship damage and spares the near-miss. Production
// measured both shapes on 2026-12-05: `Series/Batman/Temporada 0` holds 121 files of the 1966
// show while the 2004 series has 13 specials (per-season overflow: another work), and four
// folders hold exactly one file above the tree (an extra file, not another show).
func TestExcessoPorTemporada(t *testing.T) {
	d := abrirDB(t)
	ctx := context.Background()
	root := t.TempDir()
	src := criarSourceSerie(t, d, root)

	// The tree of the 2004-style series: season 0 with 13 specials, season 1 with 20 episodes.
	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO entity (id, type, title, release_date, status) VALUES ('serie-2004','tv','Batman','2004-09-11','cataloged')`); err != nil {
		t.Fatalf("serie: %v", err)
	}
	for _, temp := range []struct {
		id     string
		season int
		eps    int
	}{{"t0", 0, 13}, {"t1", 1, 20}} {
		if _, err := d.Write.ExecContext(ctx,
			`INSERT INTO entity (id, type, title, status) VALUES (?, 'season', ?, 'cataloged')`,
			"serie-2004-"+temp.id, "Temporada "+temp.id); err != nil {
			t.Fatalf("temporada: %v", err)
		}
		if _, err := d.Write.ExecContext(ctx,
			`INSERT INTO entity_relation (id, parent_id, child_id, kind, sort_index) VALUES (?, 'serie-2004', ?, 'tv_season', ?)`,
			"rel-"+temp.id, "serie-2004-"+temp.id, temp.season); err != nil {
			t.Fatalf("rel temporada: %v", err)
		}
		for i := 0; i < temp.eps; i++ {
			id := fmt.Sprintf("ep-%s-%d", temp.id, i)
			if _, err := d.Write.ExecContext(ctx,
				`INSERT INTO entity (id, type, title, status) VALUES (?, 'episode', 'Ep', 'cataloged')`, id); err != nil {
				t.Fatalf("episodio: %v", err)
			}
			if _, err := d.Write.ExecContext(ctx,
				`INSERT INTO entity_relation (id, parent_id, child_id, kind, sort_index) VALUES (?, ?, ?, 'tv_episode', ?)`,
				id+"-r", "serie-2004-"+temp.id, id, i); err != nil {
				t.Fatalf("rel episodio: %v", err)
			}
		}
	}

	semearArquivos := func(dir string, season, n int) {
		for i := 0; i < n; i++ {
			p := filepath.Join(dir, fmt.Sprintf("Temporada %d", season), fmt.Sprintf("Batman - %02d.mkv", i))
			escrever(t, p)
			if _, err := d.Write.ExecContext(ctx,
				`INSERT INTO media_file (id, entity_id, path, state, library_source_id) VALUES (?, 'serie-2004', ?, 'present', ?)`,
				fmt.Sprintf("%s-%d-%d", filepath.Base(dir), season, i), p, src.ID); err != nil {
				t.Fatalf("media_file: %v", err)
			}
		}
	}

	// A: 20 files in the specials folder, against 13 specials in the tree.
	dirA := filepath.Join(root, "Batman")
	semearArquivos(dirA, 0, 20)
	// B: the near-miss -- season 1 with 21 files against 20 episodes (5%, inside the slack).
	dirB := filepath.Join(root, "Batman Quase")
	semearArquivos(dirB, 1, 21)

	m := managerFake(t, d)
	if got := m.excessoPorTemporada(ctx, "serie-2004", dirA); got == "" {
		t.Fatal("a pasta com 20 arquivos na temporada 0 não foi sinalizada")
	} else if !strings.Contains(got, "temporada 0") || !strings.Contains(got, "13 episodio") {
		t.Fatalf("medida = %q, quero a temporada e os episódios", got)
	}
	if got := m.excessoPorTemporada(ctx, "serie-2004", dirB); got != "" {
		t.Fatalf("a pasta quase certa foi sinalizada: %q", got)
	}
}
