package server

// Tests of the report and of the recovery of a scan that could not index every
// file (issue #139): the failed files are readable after a restart, the status
// carries the count, and the owner can free a path from the UI.

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
)

// semearEvento inserts one row of the trail of a queue item.
func semearEvento(t *testing.T, s *Server, id, itemID string, seq int, status, label, detalhe string) {
	t.Helper()
	if _, err := s.db.Write.ExecContext(context.Background(), `
		INSERT INTO queue_item_event (id, queue_item_id, seq, status, label, detail)
		VALUES (?, ?, ?, ?, ?, ?)`,
		id, itemID, seq, status, label, nullSeVazio(detalhe)); err != nil {
		t.Fatalf("inserir evento %q: %v", id, err)
	}
}

// TestGetScanProblemsLeOTrilhoDoUltimoScan: the report comes from the persisted
// trail of the LAST scan of the library -- other items, older scans and successful
// events stay out of it.
func TestGetScanProblemsLeOTrilhoDoUltimoScan(t *testing.T) {
	s, h := setupScanServer(t)
	dir := t.TempDir()
	id := criarSourceHTTP(t, h, dir)

	// An OLDER scan with a failure of its own: it must not show up.
	semearItemDaFila(t, s, "scan-velho", execqueue.KindScan, id, execqueue.StatusSuccess,
		10, 10, "", 0, 0, "", 9, 1)
	// An earlier moment than the item below: the query orders by enqueued_at.
	if _, err := s.db.Write.ExecContext(context.Background(),
		"UPDATE queue_item SET enqueued_at = '2026-11-18T10:00:00.000Z' WHERE id = 'scan-velho'"); err != nil {
		t.Fatalf("recuar o item antigo: %v", err)
	}
	semearEvento(t, s, "ev-velho", "scan-velho", 1, execqueue.EventoErro, "Antigo/01.mkv", "erro antigo")

	// The LAST scan, with two failures and one success.
	semearItemDaFila(t, s, "scan-novo", execqueue.KindScan, id, execqueue.StatusSuccess,
		20, 20, "", 0, 0, "", 18, 2)
	semearEvento(t, s, "ev-1", "scan-novo", 1, execqueue.EventoErro, "Miami Vice/Temporada 01/01.mkv",
		"UNIQUE constraint failed: media_file.path (2067)")
	semearEvento(t, s, "ev-2", "scan-novo", 2, execqueue.EventoOK, "Miami Vice/Temporada 01/02.mkv", "")
	semearEvento(t, s, "ev-3", "scan-novo", 3, execqueue.EventoErro, "Mega Fábricas/Temporada 6/02.mkv",
		"UNIQUE constraint failed: media_file.path (2067)")

	rec := do(t, h, http.MethodGet, "/api/v1/library/"+id+"/scan/problems", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}
	var got scanProblemsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decodificar: %v", err)
	}
	if len(got.Items) != 2 {
		t.Fatalf("itens = %d, quero 2 (só os erros do último scan): %+v", len(got.Items), got.Items)
	}
	// Newest first (seq DESC), so the report opens with the most recent problem.
	if got.Items[0].Path != "Mega Fábricas/Temporada 6/02.mkv" {
		t.Errorf("primeiro item = %q, quero o mais recente", got.Items[0].Path)
	}
	if got.Items[1].Reason == "" {
		t.Error("o motivo do problema veio vazio")
	}
}

// TestGetScanStatusTrazContagemDeFalhas: the status exposes how many files did not
// enter the catalog, which is what makes the library screen show the report.
func TestGetScanStatusTrazContagemDeFalhas(t *testing.T) {
	s, h := setupScanServer(t)
	dir := t.TempDir()
	id := criarSourceHTTP(t, h, dir)
	semearItemDaFila(t, s, "scan-com-falhas", execqueue.KindScan, id, execqueue.StatusSuccess,
		20, 20, "", 0, 0, "", 18, 2)

	rec := do(t, h, http.MethodGet, "/api/v1/library/"+id+"/scan", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}
	var got scanStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decodificar: %v", err)
	}
	if got.Failed != 2 {
		t.Errorf("failed = %d, quero 2", got.Failed)
	}
}

// TestGetScanProblemsNaoEncontrado: unknown library keeps the standard not_found.
func TestGetScanProblemsNaoEncontrado(t *testing.T) {
	_, h := setupScanServer(t)
	rec := do(t, h, http.MethodGet, "/api/v1/library/inexistente/scan/problems", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, quero 404", rec.Code)
	}
	checkErrorShape(t, rec, "not_found")
}

// TestForgetFileLiberaOPath: the owner's recovery action drops the row that
// occupies a path (and its episode links), leaving the entities in the catalog.
// The relative path of the report resolves inside the source.
func TestForgetFileLiberaOPath(t *testing.T) {
	s, h := setupScanServer(t)
	dir := t.TempDir()
	escreverDummy(t, filepath.Join(dir, "Filme (2000)", "Filme (2000).mkv"))
	id := criarSourceHTTP(t, h, dir)

	if rec := do(t, h, http.MethodPost, "/api/v1/library/"+id+"/scan", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("disparar scan: status %d (corpo=%s)", rec.Code, rec.Body.String())
	}
	esperarStatus(t, h, id, func(st scanStatusResponse) bool { return !st.Running })

	rel := filepath.Join("Filme (2000)", "Filme (2000).mkv")
	rec := do(t, h, http.MethodPost, "/api/v1/library/"+id+"/scan/forget",
		map[string]string{"path": rel})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}
	var got forgetFileResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decodificar: %v", err)
	}
	if got.Deleted != 1 {
		t.Fatalf("deleted = %d, quero 1", got.Deleted)
	}

	// The entity survives: only the cache of the disk state went away.
	var arquivos, entidades int
	if err := s.db.Read.QueryRowContext(context.Background(),
		"SELECT count(*) FROM media_file").Scan(&arquivos); err != nil {
		t.Fatalf("contar media_file: %v", err)
	}
	if arquivos != 0 {
		t.Errorf("media_file = %d depois do forget, quero 0", arquivos)
	}
	if err := s.db.Read.QueryRowContext(context.Background(),
		"SELECT count(*) FROM entity WHERE type = 'movie'").Scan(&entidades); err != nil {
		t.Fatalf("contar entidades: %v", err)
	}
	if entidades != 1 {
		t.Errorf("entidades = %d, quero 1 (a entidade não é apagada)", entidades)
	}
	// Asking again is not an error: the path is free, which is what was asked.
	rec = do(t, h, http.MethodPost, "/api/v1/library/"+id+"/scan/forget",
		map[string]string{"path": rel})
	if rec.Code != http.StatusOK {
		t.Fatalf("segunda chamada: status %d, quero 200", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decodificar: %v", err)
	}
	if got.Deleted != 0 {
		t.Errorf("deleted = %d na segunda chamada, quero 0", got.Deleted)
	}
}

// TestForgetFileRecusaPathForaDaBiblioteca: the endpoint is scoped to one library,
// so a path elsewhere (or a traversal) is refused.
func TestForgetFileRecusaPathForaDaBiblioteca(t *testing.T) {
	_, h := setupScanServer(t)
	dir := t.TempDir()
	id := criarSourceHTTP(t, h, dir)

	for _, caminho := range []string{"/etc/passwd", filepath.Join("..", "outro", "Filme.mkv"), "  "} {
		rec := do(t, h, http.MethodPost, "/api/v1/library/"+id+"/scan/forget",
			map[string]string{"path": caminho})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("path %q: status = %d, quero 422 (corpo=%s)", caminho, rec.Code, rec.Body.String())
			continue
		}
		checkErrorShape(t, rec, "invalid_path")
	}
}
