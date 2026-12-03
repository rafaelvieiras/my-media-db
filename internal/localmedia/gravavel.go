package localmedia

// gravavel.go answers ONE question before any write: may this process create a file in
// this directory? It exists because a destination that refuses the write used to be
// indistinguishable from "nothing was missing" (issue #146): the caller downloaded the
// artwork, the write failed, the error was logged and dropped, and the run reported
// success. The answer is an error the caller can test with
// errors.Is(err, ErrDiretorioNaoGravavel).
//
// The check is deliberately NON-DESTRUCTIVE: it never creates the directory and never
// creates a probe file, so asking the question has no side effect on the library.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ErrDiretorioNaoGravavel is the sentinel for "the destination directory exists, but this
// process may not create a file in it" (and for "it does not exist any more"). Callers use
// errors.Is, never a string comparison, so the wrapping stays free.
var ErrDiretorioNaoGravavel = errors.New("localmedia: o diretório de destino não aceita escrita")

// ErroDiretorioNaoGravavel carries the path the write was refused for. The path is what
// makes the failure actionable: the owner reads it and knows which folder to fix.
type ErroDiretorioNaoGravavel struct {
	dir string // directory the write was attempted in
	err error  // the reason (from os.Stat or access(2))
}

func (e *ErroDiretorioNaoGravavel) Error() string {
	return fmt.Sprintf("%s: %q: %v", ErrDiretorioNaoGravavel, e.dir, e.err)
}

// Unwrap exposes BOTH the sentinel and the underlying reason, so errors.Is answers for the
// sentinel and errors.As still reaches the *os.PathError (ENOENT, EACCES, EROFS...).
func (e *ErroDiretorioNaoGravavel) Unwrap() []error { return []error{ErrDiretorioNaoGravavel, e.err} }

// Dir returns the directory the write was refused for.
func (e *ErroDiretorioNaoGravavel) Dir() string { return e.dir }

// erroDeDestino types an error as ErroDiretorioNaoGravavel, keeping it idempotent: an error
// that is already typed is returned untouched, so two layers wrapping the same failure do
// not nest two copies of the same path.
func erroDeDestino(dir string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrDiretorioNaoGravavel) {
		return err
	}
	return &ErroDiretorioNaoGravavel{dir: dir, err: err}
}

// VerificarGravavel answers "may this process create a file at this destination?" — nil
// when it may, an error matching ErrDiretorioNaoGravavel when it may not.
//
// A directory that does not exist YET is not a failure by itself: EscreverArquivoAtomico
// creates the last segment with MkdirAll (a season folder is born with the first episode
// NFO). So the check walks UP to the nearest existing ancestor and asks the permission
// question there — which is exactly the permission MkdirAll needs. Other cases, in order:
// a path component that exists but is NOT a directory (a regular file where a folder should
// be) is refused at once, and a chain with no existing ancestor at all is refused too.
//
// Permission is asked through access(2) instead of a probe file: it answers for the real uid
// of the process, it sees EROFS on a read-only mount, and it leaves nothing behind — the
// check NEVER creates a directory or a file.
//
// A process running as root passes access(2) on a 0555 directory — that is the kernel
// behaving as documented, not a hole here: MyMediaDB is meant to run as the library's owner
// (PUID), and a test that chmods a directory cannot prove anything while running as root.
func VerificarGravavel(dir string) error {
	alvo := filepath.Clean(dir)
	atual := alvo
	for {
		info, err := os.Stat(atual)
		switch {
		case err == nil && !info.IsDir():
			return erroDeDestino(alvo, fmt.Errorf("%q existe mas não é um diretório", atual))
		case err == nil:
			if aerr := unix.Access(atual, unix.W_OK|unix.X_OK); aerr != nil {
				if atual == alvo {
					return erroDeDestino(alvo, aerr)
				}
				return erroDeDestino(alvo, fmt.Errorf("ancestral existente %q: %w", atual, aerr))
			}
			return nil
		case !os.IsNotExist(err):
			return erroDeDestino(alvo, err)
		}
		pai := filepath.Dir(atual)
		if pai == atual {
			return erroDeDestino(alvo, fmt.Errorf("nenhum diretório ancestral de %q existe", alvo))
		}
		atual = pai
	}
}
