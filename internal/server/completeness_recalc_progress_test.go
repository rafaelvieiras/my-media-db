package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
)

// registroGravado records the snapshots handed to the queue, so a test can assert
// what a step NARRATES (issue #98: the screen showed a step with no bar because the
// sweep reported a counter without a denominator).
type registroGravado struct {
	progressos []execqueue.Progresso
	eventos    []execqueue.Evento
}

func (r *registroGravado) Progresso(p execqueue.Progresso) { r.progressos = append(r.progressos, p) }
func (r *registroGravado) Evento(e execqueue.Evento)       { r.eventos = append(r.eventos, e) }

// TestRecalcularCompletudeNarraPosicaoETotal covers the denominator of the bar: the
// sweep walks only the non-draft entities of the configured types (drafts and
// unconfigured types are outside both the position and the total), and every snapshot
// carries the total, so the screen can draw a moving bar.
func TestRecalcularCompletudeNarraPosicaoETotal(t *testing.T) {
	h, d := setupEntitiesServer(t)
	corpo := catalogCompletenessSettings{"movie": {Description: true}}
	if rec := do(t, h, http.MethodPut, "/api/v1/settings/catalog-completeness", corpo); rec.Code != http.StatusOK {
		t.Fatalf("PUT settings status = %d (corpo=%s)", rec.Code, rec.Body.String())
	}
	semearEntity(t, d, "m1", "movie", "Sem sinopse")
	semearEntity(t, d, "d1", "movie", "Draft")
	definirStatus(t, d, "d1", "draft")
	semearEntity(t, d, "col1", "collection", "Unconfigured type")

	reg := &registroGravado{}
	avaliados, _, err := New("v-teste", d).RecalcularCompletudeCatalogacao(context.Background(), reg)
	if err != nil {
		t.Fatalf("RecalcularCompletudeCatalogacao: %v", err)
	}
	if avaliados != 1 {
		t.Fatalf("avaliados = %d, want 1 (the draft and the unconfigured type are skipped)", avaliados)
	}
	if len(reg.progressos) != 1 {
		t.Fatalf("progressos = %d, want 1 (only the configured non-draft entity)", len(reg.progressos))
	}
	if reg.progressos[0].Total != 1 {
		t.Errorf("progresso[0].Total = %d, want 1 (denominator of the bar)", reg.progressos[0].Total)
	}
	if reg.progressos[0].Item == "" {
		t.Error("progresso[0].Item is empty, want the entity title")
	}
	if reg.progressos[0].Atual != 1 {
		t.Errorf("progresso[0].Atual = %d, want 1", reg.progressos[0].Atual)
	}
}
