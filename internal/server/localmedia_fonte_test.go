package server

// localmedia_fonte_test.go is the server-level regression of issue #165: the destination of a
// work that lives in TWO library sources used to be "/media" (the mount root, the common prefix
// of two trees) and every write was refused. These tests seed two real sources and check where
// the file actually lands.

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
)

// envelhecerArquivo backdates a media_file: created_at decides which file names the artwork
// (and, therefore, which tree holds the destination).
func envelhecerArquivo(t *testing.T, d *db.DB, mediaFileID, quando string) {
	t.Helper()
	if _, err := d.Write.ExecContext(context.Background(),
		"UPDATE media_file SET created_at = ? WHERE id = ?", quando, mediaFileID); err != nil {
		t.Fatalf("envelhecer %s: %v", mediaFileID, err)
	}
}

// TestMaterializeObraEmDuasFontesGravaNaFonteDoArquivoPrimario reproduz o defeito medido em
// produção: a série catalogada no share legado E no novo. O prefixo comum das pastas era o pai
// dos dois ("/media"), a gravação era recusada e o job contava a entity como falha em toda
// execução. Depois da correção a arte vai para a pasta da obra, dentro da fonte que guarda o
// arquivo mais antigo, e a outra árvore não é tocada.
func TestMaterializeObraEmDuasFontesGravaNaFonteDoArquivoPrimario(t *testing.T) {
	h, d, _ := setupAssetsServer(t)
	base := t.TempDir()
	legado := filepath.Join(base, "legado")
	novo := filepath.Join(base, "novo")
	semearSource(t, d, "src-legado", legado)
	semearSource(t, d, "src-novo", novo)

	semearEntity(t, d, "serie1", "tv", "Show")
	semearFile(t, d, "mf-velho", "serie1",
		filepath.Join(legado, "Show", "Season 01", "S01E01.mkv"), "present", 1.0, "")
	semearFile(t, d, "mf-novo", "serie1",
		filepath.Join(novo, "Show", "Season 01", "S01E01.mkv"), "present", 1.0, "")
	// The oldest file has to be the legacy one: it is the file that names the artwork.
	envelhecerArquivo(t, d, "mf-velho", "2023-01-01T00:00:00.000Z")

	a := decodeAsset(t, postAsset(t, h, "serie1", "poster", pngPayload(64)))
	rec := do(t, h, http.MethodPost, "/api/v1/entities/serie1/assets/"+a.ID+"/materialize", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}

	quero := filepath.Join(legado, "Show", "poster.png")
	if _, err := os.Stat(quero); err != nil {
		t.Fatalf("arte ausente em %s: %v", quero, err)
	}
	got := decodeAsset(t, rec)
	if got.LocalPath == nil || *got.LocalPath != quero {
		t.Fatalf("local_path = %v, quero %q", got.LocalPath, quero)
	}
	// The other tree is NOT touched: one artwork file belongs in one folder.
	if _, err := os.Stat(filepath.Join(novo, "Show", "poster.png")); !os.IsNotExist(err) {
		t.Fatalf("a árvore secundária não deveria receber a arte (err=%v)", err)
	}
	// And nothing was written at the parent of the two sources.
	if _, err := os.Stat(filepath.Join(base, "poster.png")); !os.IsNotExist(err) {
		t.Fatalf("nada deveria ser escrito no pai das fontes (err=%v)", err)
	}
}

// TestMaterializeArquivoForaDeTodaFonte409: quando nenhuma fonte registrada contém o arquivo
// (share removido da configuração com os arquivos no lugar), a resposta é 409 com código
// próprio e a pasta calculada na mensagem -- nunca uma gravação silenciosa nem um 500.
func TestMaterializeArquivoForaDeTodaFonte409(t *testing.T) {
	h, d, _ := setupAssetsServer(t)
	base := t.TempDir()
	semearSource(t, d, "src-filmes", filepath.Join(base, "filmes"))

	semearEntity(t, d, "filme1", "movie", "Filme")
	semearFile(t, d, "mf1", "filme1", filepath.Join(base, "fora", "Filme (1999)", "a.mkv"), "present", 1.0, "")

	a := decodeAsset(t, postAsset(t, h, "filme1", "poster", pngPayload(64)))
	rec := do(t, h, http.MethodPost, "/api/v1/entities/filme1/assets/"+a.ID+"/materialize", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, quero 409 (corpo=%s)", rec.Code, rec.Body.String())
	}
	checkErrorShape(t, rec, "destino_fora_da_biblioteca")
	if _, err := os.Stat(filepath.Join(base, "fora", "Filme (1999)", "poster.png")); !os.IsNotExist(err) {
		t.Fatalf("nada deveria ser escrito fora das fontes (err=%v)", err)
	}
}

// TestMaterializeEntityComArquivoMissingNaoTentaNada covers criterion 2 of issue #165: the
// entity HAS a media_file row, but it is 'missing'. There is no destination, so nothing is
// downloaded and nothing is written, and the answer says why (404 "sem arquivo presente") --
// the case is a legitimate no-op, never a failure of the job.
func TestMaterializeEntityComArquivoMissingNaoTentaNada(t *testing.T) {
	h, d, _ := setupAssetsServer(t)
	base := t.TempDir()
	semearSource(t, d, "src-filmes", filepath.Join(base, "filmes"))
	semearEntity(t, d, "filme1", "movie", "Filme")
	semearFile(t, d, "mf1", "filme1",
		filepath.Join(base, "filmes", "Filme (1999)", "a.mkv"), "missing", 1.0, "")

	a := decodeAsset(t, postAsset(t, h, "filme1", "poster", pngPayload(64)))
	rec := do(t, h, http.MethodPost, "/api/v1/entities/filme1/assets/"+a.ID+"/materialize", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, quero 404 (corpo=%s)", rec.Code, rec.Body.String())
	}
	checkErrorShape(t, rec, "not_found")
	if _, err := os.Stat(filepath.Join(base, "filmes", "Filme (1999)")); !os.IsNotExist(err) {
		t.Fatalf("nenhuma pasta deveria nascer de um arquivo 'missing' (err=%v)", err)
	}
}

// TestMaterializeObraEmDuasPastasDaMesmaFonte409 covers the other shape of issue #165 found in
// production: two files in SIBLING folders of the same source have the source ROOT as their
// common prefix. That root is writable, so the old code happily wrote one work's poster into
// the root of the whole library (measured: 6 files in /media/videos/Series Infantis and 9 in
// /media/videos). Now it is a 409 that names the root, and nothing is written.
func TestMaterializeObraEmDuasPastasDaMesmaFonte409(t *testing.T) {
	h, d, _ := setupAssetsServer(t)
	raiz := filepath.Join(t.TempDir(), "Filmes")
	semearSource(t, d, "src-filmes", raiz)
	semearEntity(t, d, "filme1", "movie", "Loucademia de Polícia 4")
	semearFile(t, d, "mf1", "filme1", filepath.Join(raiz, "Loucademia 4", "a.mkv"), "present", 1.0, "")
	semearFile(t, d, "mf2", "filme1", filepath.Join(raiz, "Loucademia 6", "b.mkv"), "present", 1.0, "")

	a := decodeAsset(t, postAsset(t, h, "filme1", "poster", pngPayload(64)))
	rec := do(t, h, http.MethodPost, "/api/v1/entities/filme1/assets/"+a.ID+"/materialize", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, quero 409 (corpo=%s)", rec.Code, rec.Body.String())
	}
	checkErrorShape(t, rec, "destino_na_raiz_da_fonte")
	if !strings.Contains(rec.Body.String(), raiz) {
		t.Errorf("corpo %s deveria nomear a raiz da fonte %q", rec.Body.String(), raiz)
	}
	if _, err := os.Stat(filepath.Join(raiz, "poster.png")); !os.IsNotExist(err) {
		t.Fatalf("nada deveria ser escrito na raiz da fonte (err=%v)", err)
	}
}
