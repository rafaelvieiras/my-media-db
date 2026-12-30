package artworksweep

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/execqueue"
	"github.com/rafaelvieiras/my-media-db/internal/job"
)

type refresherFake struct {
	result Result
	err    error
	calls  int
}

func (f *refresherFake) RefreshArtworkInventory(_ context.Context, _ execqueue.Registro) (Result, error) {
	f.calls++
	return f.result, f.err
}

func TestJobName(t *testing.T) {
	h := New(&refresherFake{})
	if h.Nome() != "artwork_sweep" {
		t.Errorf("Nome() = %q, want artwork_sweep", h.Nome())
	}
}

func TestExecutarFormatsCounts(t *testing.T) {
	ref := &refresherFake{result: Result{Processed: 4, Found: 2, Empty: 1, Error: 1}}
	h := New(ref)
	msg, err := h.Executar(context.Background(), nil)
	if err != nil {
		t.Fatalf("Executar: %v", err)
	}
	for _, want := range []string{"4 entities", "2 found", "1 empty", "1 error"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q does not contain %q", msg, want)
		}
	}
	if ref.calls != 1 {
		t.Errorf("refresher calls = %d, want 1", ref.calls)
	}
}

func TestExecutarPropagatesError(t *testing.T) {
	h := New(&refresherFake{err: errors.New("database down")})
	if _, err := h.Executar(context.Background(), nil); err == nil {
		t.Fatal("expected error to propagate")
	}
}

func TestExecutarComProgressoNarratesStep(t *testing.T) {
	recorder := execqueue.NovoRegistroGravador()
	p := job.NovoProgresso(recorder)
	h := New(&refresherFake{result: Result{Processed: 1, Found: 1}})
	if _, err := h.ExecutarComProgresso(context.Background(), nil, p); err != nil {
		t.Fatalf("ExecutarComProgresso: %v", err)
	}
	progress := recorder.Progressos()
	if len(progress) == 0 {
		t.Fatal("no progress reported")
	}
	first := progress[0]
	if first.Etapa != "refresh artwork inventory" || first.EtapaIndice != 1 || first.EtapaTotal != 1 {
		t.Errorf("first progress = %+v, want step 1/1 refresh artwork inventory", first)
	}
}

func TestExecutarComProgressoPropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	recorder := execqueue.NovoRegistroGravador()
	p := job.NovoProgresso(recorder)
	h := New(&refresherFake{err: context.Canceled})
	_, err := h.ExecutarComProgresso(ctx, nil, p)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ExecutarComProgresso error = %v, want context.Canceled", err)
	}
	if len(recorder.Progressos()) != 1 {
		t.Errorf("progress reports = %d, want the step report even on cancellation", len(recorder.Progressos()))
	}
}
