package server

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/my-media-db/internal/db"
)

func setupArtworkSweepJobServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	database, err := db.Open(db.Config{Path: filepath.Join(t.TempDir(), "artwork-job.sqlite")})
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	s := New("v-test", database, WithArtworkSweepJob())
	h, err := s.Handler()
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}
	configurarFilaDeTeste(t, s)
	return s, h
}

func TestWithArtworkSweepJobWiring(t *testing.T) {
	s, h := setupArtworkSweepJobServer(t)
	dispararRun(t, h, "artwork_sweep")
	aguardarJobEstado(t, s, "artwork_sweep", false)

	item := obterJobDaLista(t, h, "artwork_sweep")
	if item.LastStatus == nil || *item.LastStatus != "success" {
		t.Fatalf("last_status = %v, want success", item.LastStatus)
	}
	if item.LastMessage == nil || *item.LastMessage == "" {
		t.Fatal("last_message empty")
	}
	var execs struct {
		Items []struct {
			Status string `json:"status"`
		} `json:"items"`
	}
	rec := do(t, h, http.MethodGet, "/api/v1/jobs/artwork_sweep/executions?limit=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("executions status = %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &execs); err != nil {
		t.Fatalf("decode executions: %v", err)
	}
	if len(execs.Items) != 1 || execs.Items[0].Status != "success" {
		t.Fatalf("executions = %+v, want one success", execs.Items)
	}
}

func TestWithoutArtworkSweepJobReturns503(t *testing.T) {
	_, h := setupJobsServer(t)
	rec := do(t, h, http.MethodPost, "/api/v1/jobs/artwork_sweep/run", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body=%s)", rec.Code, rec.Body.String())
	}
	checkErrorShape(t, rec, "job_handler_unavailable")
}
