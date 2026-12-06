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
	// The season bump can climb out of the source (a source root whose last segment IS a
	// season folder). The invariant is checked again after the correction, never assumed.
	if _, dentro := raizQueContem(reduzido, raizes); !dentro {
		return "", false, &ErroDestinoForaDaBiblioteca{dir: reduzido, origem: primario.Path, raizes: raizes}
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
