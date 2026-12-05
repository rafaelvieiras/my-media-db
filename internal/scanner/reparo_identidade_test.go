package scanner

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
	"github.com/rafaelvieiras/my-media-db/internal/enrich"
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
