package server

import (
	"context"
	"net/http"
	"testing"
)

// A tie between two works of the catalog is not an answer (issue #155, ADR-0053). The local
// auto-match used to MERGE the draft into the highest-scored candidate, and a merge is not
// undone by the next scan: it hands the files of one work to the other, with confidence 100.
//
// Measured in production on 2026-12-06: the live-action *Mortal Kombat* (1995) and the animated
// *Mortal Kombat A Jornada Começa* (1995) both accept a folder named `Mortal Kombat - O Filme
// (1995)` above LimiarAutoMatch, and the year gate cannot separate them (both 1995).
func TestAutoMatchLocalComEmpateNaoFunde(t *testing.T) {
	h, d := setupEntitiesServer(t)
	// Two catalogued movies, both plausible for the folder's name, years compatible.
	semearEntityComAno(t, d, "e-kombat", "movie", "Mortal Kombat", "1995-08-18")
	semearEntityComAno(t, d, "e-jornada", "movie", "Mortal Kombat - A Jornada Começa", "1995-10-01")
	semearEntity(t, d, "e-draft", "movie", "Mortal Kombat - O Filme")
	definirStatus(t, d, "e-draft", "draft")
	semearFile(t, d, "f-draft", "e-draft", "/lib/Mortal Kombat - O Filme (1995)/Mortal Kombat - O Filme (1995).mkv", "present", 0, "")

	rec := do(t, h, http.MethodPost, "/api/v1/entities/e-draft/auto-match", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}
	got := decodeAutoMatch(t, rec)
	if got.Resolved || got.Method != "none" {
		t.Fatalf("resultado = %+v, quero resolved:false method:none (empate acima do corte)", got)
	}

	// Nothing merged: the draft keeps the file, and BOTH candidates are intact.
	for _, id := range []string{"e-kombat", "e-jornada", "e-draft"} {
		if _, err := escrita(t, d).ObterEntity(context.Background(), id); err != nil {
			t.Errorf("%s deveria continuar intacta: %v", id, err)
		}
	}
	arquivo, err := escrita(t, d).ObterMediaFile(context.Background(), "f-draft")
	if err != nil {
		t.Fatalf("ObterMediaFile(f-draft): %v", err)
	}
	if arquivo.EntityID != "e-draft" {
		t.Errorf("f-draft.entity_id = %q, quero e-draft (o empate nao move arquivo)", arquivo.EntityID)
	}
}

// The regression of the single-candidate path: one plausible candidate is still applied on its
// own (the tie rule must not turn the common case into review).
func TestAutoMatchLocalComCandidatoUnicoAindaFunde(t *testing.T) {
	h, d := setupEntitiesServer(t)
	semearEntityComAno(t, d, "e-kombat", "movie", "Mortal Kombat", "1995-08-18")
	semearEntity(t, d, "e-draft", "movie", "Mortal Kombat - O Filme")
	definirStatus(t, d, "e-draft", "draft")
	semearFile(t, d, "f-draft", "e-draft", "/lib/Mortal Kombat - O Filme (1995)/Mortal Kombat - O Filme (1995).mkv", "present", 0, "")

	rec := do(t, h, http.MethodPost, "/api/v1/entities/e-draft/auto-match", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200 (corpo=%s)", rec.Code, rec.Body.String())
	}
	got := decodeAutoMatch(t, rec)
	if !got.Resolved || got.Method != "local" {
		t.Fatalf("resultado = %+v, quero resolved:true method:local", got)
	}
	if got.Target == nil || got.Target.ID != "e-kombat" {
		t.Fatalf("target = %+v, quero id=e-kombat", got.Target)
	}
}

// The finder counts the candidates the cut would accept: that number is the evidence the
// decision reads, so it is asserted directly.
func TestMelhorCandidatoLocalMarcaEmpate(t *testing.T) {
	_, d := setupEntitiesServer(t)
	s := New("v-teste", d)
	semearEntityComAno(t, d, "e-kombat", "movie", "Mortal Kombat", "1995-08-18")
	semearEntityComAno(t, d, "e-jornada", "movie", "Mortal Kombat - A Jornada Começa", "1995-10-01")

	candidatos, err := s.buscarLocal(context.Background(), "Mortal Kombat", "movie", nil)
	if err != nil {
		t.Fatalf("buscarLocal: %v", err)
	}
	if len(candidatos) < 2 {
		t.Fatalf("buscarLocal devolveu %d candidata(s), quero as duas", len(candidatos))
	}
	melhor, achou := s.melhorCandidatoLocal(context.Background(), candidatos, "", "Mortal Kombat", 1995)
	if !achou {
		t.Fatal("achou = false, quero ao menos uma candidata")
	}
	if melhor.Score < LimiarAutoMatch {
		t.Fatalf("score do melhor = %.1f, quero >= %.0f (o teste pressupõe empate acima do corte)", melhor.Score, LimiarAutoMatch)
	}
	if !melhor.Empate {
		t.Fatalf("Empate = false com duas candidatas acima do corte; candidatos = %+v", melhor)
	}
}
