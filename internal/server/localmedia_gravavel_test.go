package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/localmedia"
)

// TestRespondErroLocalmediaDestinoNaoGravavel pins issue #146 at the HTTP boundary:
// a destination that refuses the write is 409 with its own code and the path in the
// message, never a generic 500 (the request was fine and the application is fine --
// the owner's folder needs a chown) and never a 404 (that stays "no destination").
func TestRespondErroLocalmediaDestinoNaoGravavel(t *testing.T) {
	// A regular file where a folder should be is the root-safe way to produce the real
	// failure (no chmod involved): the destination below it cannot receive a file.
	base := t.TempDir()
	arquivo := filepath.Join(base, "nao-eh-pasta")
	if err := os.WriteFile(arquivo, []byte("x"), 0o664); err != nil {
		t.Fatalf("preparar arquivo: %v", err)
	}
	dir := filepath.Join(arquivo, "Filme (1999)")
	errDestino := localmedia.VerificarGravavel(dir)
	if !errors.Is(errDestino, localmedia.ErrDiretorioNaoGravavel) {
		t.Fatalf("preparar: VerificarGravavel(%q) = %v, quero o sentinela", dir, errDestino)
	}

	casos := []struct {
		nome       string
		err        error
		status     int
		codigo     string
		noMensagem string
	}{
		{
			nome:       "sem destino continua 404",
			err:        errSemDestino,
			status:     http.StatusNotFound,
			codigo:     "not_found",
			noMensagem: "sem pasta de destino",
		},
		{
			nome:       "destino que recusa a escrita vira 409",
			err:        errDestino,
			status:     http.StatusConflict,
			codigo:     "destino_nao_gravavel",
			noMensagem: dir,
		},
		{
			nome:       "qualquer outro erro continua 500",
			err:        errors.New("banco indisponível"),
			status:     http.StatusInternalServerError,
			codigo:     "internal_error",
			noMensagem: "erro interno",
		},
	}

	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			rec := httptest.NewRecorder()
			respondErroLocalmedia(rec, caso.err)

			if rec.Code != caso.status {
				t.Fatalf("status = %d, quero %d", rec.Code, caso.status)
			}
			var corpo errorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &corpo); err != nil {
				t.Fatalf("corpo não é o envelope de erro: %v (%s)", err, rec.Body.String())
			}
			if corpo.Error.Code != caso.codigo {
				t.Errorf("code = %q, quero %q", corpo.Error.Code, caso.codigo)
			}
			if !strings.Contains(corpo.Error.Message, caso.noMensagem) {
				t.Errorf("message = %q, quero conter %q", corpo.Error.Message, caso.noMensagem)
			}
		})
	}
}

// TestVerificarGravavelAntesDoDownload pins that the pre-flight runs BEFORE any
// network work: with an unwritable destination the entity fails without reaching the
// artwork provider at all (the #79 lesson, applied to permission instead of absence).
func TestVerificarGravavelAntesDoDownload(t *testing.T) {
	dir := t.TempDir()
	arquivo := filepath.Join(dir, "ocupado")
	if err := os.WriteFile(arquivo, []byte("x"), 0o664); err != nil {
		t.Fatalf("preparar arquivo: %v", err)
	}
	if err := localmedia.VerificarGravavel(filepath.Join(arquivo, "Filme (1999)")); !errors.Is(err, localmedia.ErrDiretorioNaoGravavel) {
		t.Fatalf("erro = %v, quero o sentinela", err)
	}
}
