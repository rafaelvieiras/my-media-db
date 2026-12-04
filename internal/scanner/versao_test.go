package scanner

import (
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/naming"
)

// Which files are VERSIONS of the movie in the folder (issue #152). The label alone is
// not enough: an extra and a part also follow a separator, and neither is a version of
// the work.
func TestRotuloDeVersao(t *testing.T) {
	casos := []struct {
		nome  string
		pasta string
		base  string // file name without extension
		quer  string
	}{
		{"versão por resolução", "Movie (2019)", "Movie (2019) - 2160p", "2160p"},
		{"versão por corte", "Movie (2019)", "Movie (2019)_Director's Cut", "Director's Cut"},
		{"arquivo simples", "Movie (2019)", "Movie (2019)", ""},
		{"extra: trailer", "Movie (2019)", "Movie (2019) - trailer", ""},
		{"extra: featurette", "Movie (2019)", "Movie (2019) - featurette", ""},
		{"parte: CD1", "Movie (2019)", "Movie (2019) - CD1", ""},
		{"outro nome", "Movie (2019)", "Another Movie (2019) - 2160p", ""},
	}

	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			arquivo := naming.Parse(c.base)
			if got := rotuloDeVersao(c.pasta, c.base, arquivo); got != c.quer {
				t.Fatalf("rotuloDeVersao(%q, %q) = %q; quer %q", c.pasta, c.base, got, c.quer)
			}
		})
	}
}

// montarFacts is where the library ROOT is known, and that is exactly why the label is
// read here (migration 0032): a loose file at the root of a source is not a version of a
// folder called like the source.
func TestMontarFactsVersao(t *testing.T) {
	root := "/lib/Filmes"

	f := montarFacts(root, root+"/Movie (2019)/Movie (2019) - 2160p.mkv")
	if f.versao != "2160p" {
		t.Fatalf("versao = %q, quer %q", f.versao, "2160p")
	}
	if f.entidade.Title != "Movie" {
		t.Fatalf("a versão não pode mexer na identidade da obra: título = %q", f.entidade.Title)
	}

	// The plain file of the same folder: same work, no label.
	if f := montarFacts(root, root+"/Movie (2019)/Movie (2019).mkv"); f.versao != "" {
		t.Fatalf("arquivo simples virou versão: %q", f.versao)
	}

	// A loose file AT the root: no folder names a work, so nothing can be a version.
	if f := montarFacts(root, root+"/Filmes - 2160p.mkv"); f.versao != "" {
		t.Fatalf("arquivo solto na raiz virou versão: %q", f.versao)
	}

	// An episode inside a season folder does not start with the folder name, so it is not
	// a version of "Temporada 1" -- episode versions are a different question (#148).
	if f := montarFacts("/lib/Series", "/lib/Series/Show/Temporada 1/Show - S01E01.mkv"); f.versao != "" {
		t.Fatalf("episódio virou versão: %q", f.versao)
	}
}
