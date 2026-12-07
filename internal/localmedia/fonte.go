package localmedia

// fonte.go answers WHERE the artwork of a work belongs when the work lives in more than one
// library source (issue #165).
//
// DiretorioDestino used to return the COMMON PATH PREFIX of the folders of every present
// media_file. For a work confined to one tree that is the work's folder, and the series-root
// rule (ADR-0021) fixes the season-folder case on top of it. For a work that legitimately
// lives in TWO trees -- the same show catalogued under the legacy share and under the new one
// -- the common prefix of `/media/antigo/Videos/Seriados/Show/...` and
// `/media/videos/Series/Show/...` is `/media`: the MOUNT ROOT. The prefix is above every
// library source, so "is it writable?" answered no and the entity failed on every run
// (measured in production on 06/dec/2026: 13 failures of the `midias_faltantes` job, 12 of
// them the seasons of the same series, all of them with destination exactly "/media").
//
// Two rules came out of that measurement:
//
//  1. the destination must sit INSIDE one library source, never above all of them. A folder
//     that no source owns is not the work's folder -- it is the mount, and writing there is a
//     bug even when it succeeds;
//  2. when the files span sources, the destination is computed INSIDE the source that holds
//     the file naming the artwork (the oldest present one, the same file
//     `resolverDestino`/`NomeBaseVideo` uses for poster.jpg). One artwork file belongs in one
//     folder, and the name and the folder then come from the same file.
//
// A destination still outside every source after that is an ERROR, not a no-op: the library
// says the file exists and no source claims it (a share removed from the config while its
// files stayed, say). Silently succeeding there is what issue #146 was about.
//
// The same applies to a destination that IS a source root: the root of a library is not a
// work's folder. Two works in different folders of the same source have that root as their
// common prefix, which is how `poster.jpg` for one work ended up in
// `/media/videos/Series Infantis` (measured on 06/dec/2026: 6 files in that source root and 9
// in the share root `/media/videos`, both left by entities whose files spanned two sibling
// folders -- wrong merges that the catalog has to fix, not the writer).

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ErrDestinoForaDaBiblioteca is the sentinel for "the computed destination is not inside any
// registered library source" -- the work's folder cannot be attributed to a source, so no
// artwork may be written. Callers use errors.Is, never a string comparison.
var ErrDestinoForaDaBiblioteca = errors.New("localmedia: o diretório de destino não pertence a nenhuma fonte de biblioteca")

// ErroDestinoForaDaBiblioteca carries what the owner needs to fix the problem: the computed
// destination, the file the destination was derived from and the sources that were compared.
type ErroDestinoForaDaBiblioteca struct {
	dir    string   // destination computed from the files (above every source)
	origem string   // present media_file the computation started from
	raizes []string // library source roots known at the time
}

func (e *ErroDestinoForaDaBiblioteca) Error() string {
	return fmt.Sprintf("%s: %q (calculado a partir de %q; fontes: %s)",
		ErrDestinoForaDaBiblioteca, e.dir, e.origem, strings.Join(e.raizes, ", "))
}

// Unwrap exposes the sentinel, so errors.Is(err, ErrDestinoForaDaBiblioteca) answers.
func (e *ErroDestinoForaDaBiblioteca) Unwrap() error { return ErrDestinoForaDaBiblioteca }

// Dir returns the destination the computation produced.
func (e *ErroDestinoForaDaBiblioteca) Dir() string { return e.dir }

// ErrDestinoEhRaizDaFonte is the sentinel for "the computed destination IS a library source
// root" -- the root of a library is not a work's folder, so nothing may be written there.
var ErrDestinoEhRaizDaFonte = errors.New("localmedia: o diretório de destino é a raiz da fonte de biblioteca, não a pasta da obra")

// ErroDestinoEhRaizDaFonte carries the root that was hit and the file the computation started
// from. It is the sibling of ErroDestinoForaDaBiblioteca: one is "no source owns this folder",
// the other is "this folder is the whole source".
//
// `origem` is empty when the target has no present file to name the artwork (a season whose
// series has none, say) -- the message then says so instead of quoting an empty path.
type ErroDestinoEhRaizDaFonte struct {
	dir    string // the source root that came out as the destination
	origem string // present media_file the computation started from (may be empty)
	raiz   string // the source that owns `dir` (equal to it)
}

func (e *ErroDestinoEhRaizDaFonte) Error() string {
	if e.origem == "" {
		return fmt.Sprintf("%s: %q é a raiz da fonte %q (sem arquivo presente para nomear a arte)",
			ErrDestinoEhRaizDaFonte, e.dir, e.raiz)
	}
	return fmt.Sprintf("%s: %q é a raiz da fonte %q (calculado a partir de %q)",
		ErrDestinoEhRaizDaFonte, e.dir, e.raiz, e.origem)
}

// Unwrap exposes the sentinel, so errors.Is(err, ErrDestinoEhRaizDaFonte) answers.
func (e *ErroDestinoEhRaizDaFonte) Unwrap() error { return ErrDestinoEhRaizDaFonte }

// Dir returns the destination the computation produced (a source root).
func (e *ErroDestinoEhRaizDaFonte) Dir() string { return e.dir }

// validarDestino guarantees the computed folder is a WORK folder inside a source: not above
// every source, and not the source root — UNLESS the files themselves live in that root, which
// is the flat-movie layout (one `Movie (1999).mkv` after the other, artwork next to the video).
// There the root IS the work's folder. `dirs` are the directories the prefix came from and
// `origem` is the file the computation started from (empty when there is none).
func validarDestino(destino string, dirs []string, origem string, raizes []string) error {
	raiz, dentro := raizQueContem(destino, raizes)
	if !dentro {
		return &ErroDestinoForaDaBiblioteca{dir: destino, origem: origem, raizes: raizes}
	}
	if filepath.Clean(destino) == raiz && !todosOsArquivosNaPasta(dirs, destino) {
		return &ErroDestinoEhRaizDaFonte{dir: destino, origem: origem, raiz: raiz}
	}
	return nil
}

// todosOsArquivosNaPasta answers "is every file of the target directly inside `dir`?". True for
// the flat library (the folder of each work IS the library root) and false when the prefix
// climbed above real work folders — the wrong-merge case that used to paint the library root.
func todosOsArquivosNaPasta(dirs []string, destino string) bool {
	alvo := filepath.Clean(destino)
	for _, d := range dirs {
		if filepath.Clean(d) != alvo {
			return false
		}
	}
	return len(dirs) > 0
}

// atribuirAFonte returns the destination AND guarantees it belongs to one library source.
//
// `dirs` are the directories of the present files of the target and `destino` is what the
// common-prefix rule (plus the season bump) produced. `raizes` are the registered sources; an
// EMPTY list means the caller could not read them, and the old rule stands untouched -- a
// degraded config must not start refusing every folder of the library.
func atribuirAFonte(entity Entity, mediaFiles []MediaFile, ancestors []Entity, dirs []string, destino string, raizes []string) (string, bool, error) {
	if len(raizes) == 0 {
		return destino, true, nil
	}
	if _, dentro := raizQueContem(destino, raizes); dentro {
		// Inside a source: either the work's folder or the flat-library case (the files live
		// in the root itself). Both are answers; the second only when it is really the files'
		// folder, never when the prefix climbed above two sibling work folders.
		origem := ""
		if primario, ok := ArquivoMaisAntigo(entity, mediaFiles, ancestors); ok {
			origem = primario.Path
		}
		if err := validarDestino(destino, dirs, origem, raizes); err != nil {
			return "", false, err
		}
		return destino, true, nil
	}

	// The prefix fell above every source: the work lives in more than one tree.
	primario, ok := ArquivoMaisAntigo(entity, mediaFiles, ancestors)
	if !ok {
		return destino, true, nil
	}
	raiz, dentro := raizQueContem(filepath.Dir(primario.Path), raizes)
	if !dentro {
		return "", false, &ErroDestinoForaDaBiblioteca{dir: destino, origem: primario.Path, raizes: raizes}
	}

	reduzido := prefixoComumDeDiretorios(filtrarPorRaiz(dirs, raiz))
	if entity.Type == TipoSerie || entity.Type == TipoTemporada {
		reduzido = subirEnquantoPastaDeTemporada(reduzido)
	}
	// The correction can still leave the source (a source root whose last segment IS a season
	// folder, or a season bump that climbs to the root). The invariant is checked again after
	// it, never assumed.
	if err := validarDestino(reduzido, filtrarPorRaiz(dirs, raiz), primario.Path, raizes); err != nil {
		return "", false, err
	}
	return reduzido, true, nil
}

// raizQueContem returns the LONGEST library source that contains `dir` (or is `dir`). Longest
// wins so a source registered inside another source still answers for its own tree.
func raizQueContem(dir string, raizes []string) (string, bool) {
	alvo := filepath.Clean(dir)
	melhor := ""
	for _, r := range raizes {
		if r == "" {
			continue
		}
		limpa := filepath.Clean(r)
		if alvo != limpa && !strings.HasPrefix(alvo, limpa+string(filepath.Separator)) {
			continue
		}
		if len(limpa) > len(melhor) {
			melhor = limpa
		}
	}
	return melhor, melhor != ""
}

// filtrarPorRaiz keeps the directories inside `raiz`, preserving the order. The caller has
// already established that at least one of them is inside it.
func filtrarPorRaiz(dirs []string, raiz string) []string {
	dentro := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if _, ok := raizQueContem(d, []string{raiz}); ok {
			dentro = append(dentro, d)
		}
	}
	return dentro
}
