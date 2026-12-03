package localmedia

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestVerificarGravavelDiretorioGravavel is the happy path: a directory this
// process can write into answers nil.
func TestVerificarGravavelDiretorioGravavel(t *testing.T) {
	if err := VerificarGravavel(t.TempDir()); err != nil {
		t.Fatalf("VerificarGravavel em um diretório gravável: %v", err)
	}
}

// TestVerificarGravavelDirQueAindaNaoExiste: a season folder is born with the first
// episode NFO (EscreverArquivoAtomico does MkdirAll), so a destination that does not
// exist yet is NOT a failure while its nearest existing ancestor accepts the write.
func TestVerificarGravavelDirQueAindaNaoExiste(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Serie", "Season 01")
	if err := VerificarGravavel(dir); err != nil {
		t.Fatalf("VerificarGravavel em um destino ainda inexistente sob ancestral gravável: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("a checagem CRIOU o diretório %q (deve ser somente leitura)", dir)
	}
}

// TestVerificarGravavelCaminhoNaoEhDiretorio: a regular file sitting where a folder
// should be would make every write fail one layer deeper, so it is refused here, with
// the sentinel. Root-safe by construction — no chmod involved.
func TestVerificarGravavelCaminhoNaoEhDiretorio(t *testing.T) {
	base := t.TempDir()
	arquivo := filepath.Join(base, "arquivo")
	if err := os.WriteFile(arquivo, []byte("x"), 0o664); err != nil {
		t.Fatalf("preparar arquivo: %v", err)
	}
	err := VerificarGravavel(arquivo)
	if !errors.Is(err, ErrDiretorioNaoGravavel) {
		t.Fatalf("erro = %v, quero algo que satisfaça ErrDiretorioNaoGravavel", err)
	}
	// The same failure one level down (the destination itself does not exist, the
	// ancestor is a file) must be reported for the DESTINATION, so the message names
	// the folder the owner tried to write into.
	destino := filepath.Join(arquivo, "Filme (1999)")
	err = VerificarGravavel(destino)
	if !errors.Is(err, ErrDiretorioNaoGravavel) {
		t.Fatalf("erro = %v para destino sob arquivo, quero o sentinela", err)
	}
	var tipado *ErroDiretorioNaoGravavel
	if !errors.As(err, &tipado) {
		t.Fatalf("erro = %v, quero *ErroDiretorioNaoGravavel", err)
	}
	if tipado.Dir() != destino {
		t.Errorf("Dir() = %q, quero %q (o destino pedido, não o ancestral)", tipado.Dir(), destino)
	}
}

// TestVerificarGravavelSemPermissao covers the case the whole issue is about: a
// directory that exists and refuses a new file — both directly and as the ancestor of
// a destination that does not exist yet.
//
// The test is skipped as root on purpose: access(2) answers for the REAL uid, and root
// passes on a 0555 directory by design — a root-run assertion here would be green for
// the wrong reason (see the comment on VerificarGravavel). CI runs as a regular user,
// where the case is exercised for real.
func TestVerificarGravavelSemPermissao(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root passa em access(2) sobre um diretório 0555 -- rode como usuário comum")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if err := VerificarGravavel(dir); !errors.Is(err, ErrDiretorioNaoGravavel) {
		t.Errorf("diretório existente e sem escrita: erro = %v, quero o sentinela", err)
	}
	abaixo := filepath.Join(dir, "Season 01")
	if err := VerificarGravavel(abaixo); !errors.Is(err, ErrDiretorioNaoGravavel) {
		t.Errorf("destino inexistente sob ancestral sem escrita: erro = %v, quero o sentinela", err)
	}
}

// TestEscreverArquivoAtomicoDestinoNaoGravavel pins the second half of #146: the
// writer itself types the failure, so the HTTP layer can answer "the destination cannot
// be written" instead of a generic 500. A regular file in the middle of the path is the
// root-safe way to make MkdirAll fail — no chmod involved.
func TestEscreverArquivoAtomicoDestinoNaoGravavel(t *testing.T) {
	base := t.TempDir()
	arquivo := filepath.Join(base, "nao-eh-pasta")
	if err := os.WriteFile(arquivo, []byte("x"), 0o664); err != nil {
		t.Fatalf("preparar arquivo: %v", err)
	}
	destino := filepath.Join(arquivo, "poster.jpg")
	err := EscreverArquivoAtomico(destino, []byte("bytes"))
	if !errors.Is(err, ErrDiretorioNaoGravavel) {
		t.Fatalf("erro = %v, quero algo que satisfaça ErrDiretorioNaoGravavel", err)
	}
	var tipado *ErroDiretorioNaoGravavel
	if !errors.As(err, &tipado) {
		t.Fatalf("erro = %v, quero *ErroDiretorioNaoGravavel", err)
	}
	if tipado.Dir() != arquivo {
		t.Errorf("Dir() = %q, quero %q", tipado.Dir(), arquivo)
	}
}
