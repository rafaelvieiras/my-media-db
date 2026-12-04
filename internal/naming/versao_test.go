package naming

import "testing"

// VersaoDoArquivo is the rule of the Jellyfin standard: the file name starts with
// the folder name and the label comes after a separator. Everything the rule does
// NOT accept is here too, because that is where the damage would be -- a space, an
// extra, or a name that only shares the first letters must never become a version.
func TestVersaoDoArquivo(t *testing.T) {
	casos := []struct {
		nome    string
		pasta   string
		arquivo string
		quer    string
	}{
		{"hifen colado", "Movie (2019)", "Movie (2019)-2160p", "2160p"},
		{"hifen com espacos", "Movie (2019)", "Movie (2019) - 2160p", "2160p"},
		{"ponto", "Movie (2019)", "Movie (2019).1080p", "1080p"},
		{"sublinhado", "Movie (2019)", "Movie (2019)_Director's Cut", "Director's Cut"},
		{"colchetes", "Movie (2019)", "Movie (2019) [1080p]", "1080p"},
		{"rotulo composto", "Movie (2019)", "Movie (2019) - 2160p - HDR", "2160p - HDR"},
		{"caixa diferente", "Movie (2019)", "movie (2019) - 720p", "720p"},
		{"acento preservado", "Órfãos (2019)", "Órfãos (2019) - 1080p", "1080p"},

		{"arquivo e a propria pasta", "Movie (2019)", "Movie (2019)", ""},
		{"sem prefixo", "Movie (2019)", "Other Movie (2019) - 2160p", ""},
		{"espaco nao e separador", "Movie (2019)", "Movie (2019) remux", ""},
		{"letras iguais no comeco", "Movie (2019)", "Movie (2019)r", ""},
		{"pasta vazia", "", "Movie (2019) - 2160p", ""},
		{"so separadores", "Movie (2019)", "Movie (2019) - . _", ""},
	}

	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			if got := VersaoDoArquivo(c.pasta, c.arquivo); got != c.quer {
				t.Fatalf("VersaoDoArquivo(%q, %q) = %q; quer %q", c.pasta, c.arquivo, got, c.quer)
			}
		})
	}
}
