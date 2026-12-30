package db

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/rafaelvieiras/my-media-db/internal/db/sqlcgen"
)

func TestMigration0035ArtworkStatusAndSweepJob(t *testing.T) {
	d := openTest(t)
	ctx := context.Background()
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var statusVal sql.NullString
	var checked sql.NullString
	if err := d.Read.QueryRowContext(ctx,
		`SELECT artwork_status, artwork_checked_at FROM entity LIMIT 1`).Scan(&statusVal, &checked); err != nil && err != sql.ErrNoRows {
		t.Fatalf("artwork columns missing: %v", err)
	}

	if _, err := d.Write.ExecContext(ctx,
		`INSERT INTO entity (id, type, title) VALUES ('e1', 'movie', 'T')`); err != nil {
		t.Fatalf("insert entity: %v", err)
	}
	// CHECK rejects values outside found/empty/error and accepts the three.
	if _, err := d.Write.ExecContext(ctx,
		`UPDATE entity SET artwork_status = 'bogus' WHERE id = 'e1'`); err == nil {
		t.Error("invalid artwork_status should fail CHECK")
	}
	for _, status := range []string{"found", "empty", "error"} {
		if _, err := d.Write.ExecContext(ctx,
			`UPDATE entity SET artwork_status = ? WHERE id = 'e1'`, status); err != nil {
			t.Errorf("valid artwork_status %q failed: %v", status, err)
		}
	}

	var name, description, cron, config string
	var enabled int64
	var nextRunAt sql.NullString
	if err := d.Read.QueryRowContext(ctx,
		`SELECT nome, descricao, enabled, schedule_cron, config_json, next_run_at FROM job_definition WHERE id = 'artwork_sweep'`).
		Scan(&name, &description, &enabled, &cron, &config, &nextRunAt); err != nil {
		t.Fatalf("artwork_sweep seed missing: %v", err)
	}
	if enabled != 1 || cron != "30 4 * * *" || config != "{}" {
		t.Errorf("seed = enabled %d cron %q config %q", enabled, cron, config)
	}
	if name == "" || description == "" {
		t.Error("artwork_sweep name/description must be filled")
	}
	if !nextRunAt.Valid || nextRunAt.String == "" {
		t.Fatal("artwork_sweep next_run_at must be seeded (scheduler requires next_run_at <= now)")
	}
	next, err := time.Parse(time.RFC3339, nextRunAt.String)
	if err != nil {
		t.Fatalf("parse seeded next_run_at %q: %v", nextRunAt.String, err)
	}
	next = next.UTC()
	if next.Hour() != 4 || next.Minute() != 30 || next.Second() != 0 {
		t.Errorf("seeded next_run_at = %s, want 04:30:00 UTC", nextRunAt.String)
	}
	if next.Before(time.Now().UTC().Add(-time.Minute)) {
		t.Errorf("seeded next_run_at = %s, want the next future 04:30 UTC", nextRunAt.String)
	}

	q := sqlcgen.New(d.Read)
	before := next.Add(-time.Second).Format(time.RFC3339)
	early, err := q.ListarJobDefinitionsAgendaveis(ctx, sql.NullString{String: before, Valid: true})
	if err != nil {
		t.Fatalf("ListarJobDefinitionsAgendaveis before due: %v", err)
	}
	if containsJob(early, "artwork_sweep") {
		t.Errorf("artwork_sweep should not be schedulable before %s", nextRunAt.String)
	}
	due, err := q.ListarJobDefinitionsAgendaveis(ctx, sql.NullString{String: nextRunAt.String, Valid: true})
	if err != nil {
		t.Fatalf("ListarJobDefinitionsAgendaveis at due time: %v", err)
	}
	if !containsJob(due, "artwork_sweep") {
		t.Errorf("artwork_sweep must be schedulable once due at %s", nextRunAt.String)
	}
}

func containsJob(defs []sqlcgen.JobDefinition, id string) bool {
	for _, def := range defs {
		if def.ID == id {
			return true
		}
	}
	return false
}
